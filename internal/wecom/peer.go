package wecom

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/bus"
)

const peerTextLimit = 8000

type peerAsk struct {
	Task, Peer, Local, Conversation, Session  string
	Scope                                     authorization
	Deadline, Started                         time.Time
	State, Prompt, Findings, Question, Answer string
	ReplyID, ReplyFingerprint                 string
	Lease                                     string
}

type PeerResult struct {
	Request, Findings, UntrustedAnswer, Disposition string
}

type PeerOptions struct {
	Node *agentlink.Node
	// Allowed maps owner-configured names to verified Agent Link instance IDs.
	Allowed     map[string]string
	Synthesize  func(context.Context, PeerResult) (string, error)
	CheckOutput func(context.Context, string) (string, error)
}

func (r *Runtime) SetPeerOptions(options PeerOptions) {
	r.peer = options
}

func (r *Runtime) PeerNames() []string {
	if r.proactiveLimit() == 0 || r.peer.Node == nil {
		return nil
	}
	var names []string
	for name, instance := range r.peer.Allowed {
		// Match the exact-address requirement in PeerQuestion.
		if r.ConfirmedOwner() && (!identifier(name) || r.peer.Node.InstanceID() == "") {
			continue
		}
		if name != "" && agentlink.ValidInstanceID(instance) && instance != r.peer.Node.InstanceID() {
			names = append(names, name)
		}
	}
	return names
}

func (r *Runtime) Consult(ctx context.Context, request Request, name, question, findings string) error {
	peer, local := "", ""
	if r.peer.Node != nil {
		peer, local = r.peer.Allowed[name], r.peer.Node.InstanceID()
	}
	if r.proactiveLimit() == 0 || local == "" || !agentlink.ValidInstanceID(peer) || peer == local ||
		name == "" || !strings.Contains(request.Text, name) || strings.TrimSpace(question) == "" ||
		len(question) > peerTextLimit || len(findings) > peerTextLimit || !utf8.ValidString(question+findings) {
		return errScope
	}
	if r.ConfirmedOwner() {
		exact, err := r.PeerQuestion(request, name, question)
		if err != nil || exact != question {
			return errScope
		}
	}
	session, err := uuid.NewV7()
	if err != nil {
		return err
	}
	now, askID := time.Now(), agentlink.WeComAskPrefix+randomToken()
	err = r.store.update(ctx, func(state *installationState) error {
		t, ok := state.Tasks[request.ID]
		if !ok || t.State != "running" || !state.authorized(t.Scope) || !state.Binding.Eligible {
			return errScope
		}
		if r.ConfirmedOwner() && !r.ownerRequest(state, t, request) {
			return errScope
		}
		deadline := t.Created.Add(45 * time.Minute)
		if !now.Before(deadline) || len(state.Asks) >= 512 {
			return errScope
		}
		if state.Asks == nil {
			state.Asks = make(map[string]peerAsk)
		}
		t.State, t.Delayed = "peer_wait", true
		state.Tasks[t.ID] = t
		state.Asks[askID] = peerAsk{
			Task: t.ID, Peer: peer, Local: local, Scope: t.Scope, Deadline: deadline,
			Conversation: request.Conversation, Session: session.String(), State: "open", Prompt: request.Text,
			Findings: findings, Question: question,
		}
		if _, exists := state.Deliveries[t.ID+":status"]; !exists {
			state.Deliveries[t.ID+":status"] = statusDelivery(t, now)
		}
		return nil
	}, nil)
	if err != nil {
		return err
	}
	_, sendErr := r.peer.Node.Send(ctx, peer, bus.MessageEnvelope{
		MessageID: askID, Text: question, SessionID: session.String(),
	}, 1, 0)
	if sendErr != nil {
		_ = r.store.update(ctx, func(state *installationState) error {
			ask := state.Asks[askID]
			if ask.State != "open" || !state.authorized(ask.Scope) {
				return errScope
			}
			ask.State, ask.Question = "dispatch_failed", ""
			state.Asks[askID] = ask
			return nil
		}, nil)
	}
	return nil
}

func (r *Runtime) dispatchPeer(message agentlink.Message, send func() bool) bool {
	started := false
	_ = r.store.access(context.Background(), func(state *installationState) error {
		ask, ok := state.Asks[message.MessageID]
		if r.ConfirmedOwner() && !r.ownerLive(state.Tasks[ask.Task]) {
			return errScope
		}
		if !ok || ask.State != "open" || !state.authorized(ask.Scope) ||
			state.Tasks[ask.Task].State != "peer_wait" || message.To != ask.Peer || message.From != ask.Local ||
			message.Envelope.MessageID != message.MessageID || message.Envelope.Text != ask.Question ||
			message.Envelope.SessionID != ask.Session || !time.Now().Before(ask.Deadline) {
			return errScope
		}
		return nil
	}, func() error {
		started = send()
		return nil
	}, false)
	return started
}

func (r *Runtime) receivePeer(ctx context.Context, message agentlink.Message) string {
	if !strings.HasPrefix(message.Envelope.ReplyTo, agentlink.WeComAskPrefix) ||
		message.Envelope.MessageID != message.MessageID || !identifier(message.MessageID) || message.Hop > 2 ||
		len(message.Envelope.Text) > peerTextLimit || len(message.Attachments) != 0 ||
		strings.TrimSpace(message.Envelope.Text) == "" || !utf8.ValidString(message.Envelope.Text) {
		return agentlink.StatusRejected
	}
	status := agentlink.StatusRejected
	err := r.store.update(ctx, func(state *installationState) error {
		id := message.Envelope.ReplyTo
		ask, ok := state.Asks[id]
		if !ok || message.From != ask.Peer || message.To != ask.Local ||
			message.Envelope.SessionID != ask.Session {
			return errNoChange
		}
		fp := fingerprint(state.Key, message.Envelope.Text)
		if ask.ReplyID == message.MessageID && ask.ReplyFingerprint == fp {
			status = agentlink.StatusAccepted
			return errNoChange
		}
		if ask.State != "open" || !state.authorized(ask.Scope) || state.Tasks[ask.Task].State != "peer_wait" ||
			!time.Now().Before(ask.Deadline) {
			return errNoChange
		}
		ask.State, ask.Answer, ask.Question = "answered", message.Envelope.Text, ""
		ask.ReplyID, ask.ReplyFingerprint = message.MessageID, fp
		state.Asks[id] = ask
		status = agentlink.StatusAccepted
		return nil
	}, nil)
	if err != nil {
		return agentlink.StatusUnreachable
	}
	return status
}

func (r *Runtime) advancePeer(ctx context.Context, now time.Time) {
	if r.peer.Synthesize == nil || r.peer.CheckOutput == nil {
		return
	}
	var selected peerAsk
	var selectedID string
	err := r.store.update(ctx, func(state *installationState) error {
		changed := false
		for id, ask := range state.Asks {
			t, ok := state.Tasks[ask.Task]
			if !ok || (r.ConfirmedOwner() && !r.ownerLive(t)) || t.State != "peer_wait" || !state.authorized(ask.Scope) || !now.Before(t.Created.Add(time.Hour)) {
				if ask.Prompt != "" || ask.Answer != "" || ask.Question != "" || ask.Findings != "" {
					ask.Prompt, ask.Answer, ask.Question, ask.Findings = "", "", "", ""
					ask.State = "closed"
					state.Asks[id], changed = ask, true
				}
				if ok && t.State == "peer_wait" {
					t.State = "expired"
					state.Tasks[t.ID], changed = t, true
				}
				if now.After(ask.Deadline.Add(7 * 24 * time.Hour)) {
					delete(state.Asks, id)
					changed = true
				}
				continue
			}
			if ask.State == "open" && !now.Before(ask.Deadline) {
				ask.State, ask.Question = "peer_timeout", ""
				state.Asks[id], changed = ask, true
			}
			if selectedID != "" || len(r.active) >= 2 || r.active[ask.Task] != nil {
				continue
			}
			switch ask.State {
			case "answered", "dispatch_failed", "peer_timeout", "recover":
				selectedID, selected = id, ask
				ask.State, ask.Lease, ask.Started = "synthesizing", randomToken(), now
				selected.Lease = ask.Lease
				state.Asks[id], changed = ask, true
			}
		}
		if !changed {
			return errNoChange
		}
		return nil
	}, nil)
	if err != nil || selectedID == "" {
		return
	}
	taskCtx, cancel := context.WithCancel(ctx)
	r.active[selected.Task] = cancel
	r.workers.Add(1)
	go r.finishPeer(taskCtx, selectedID, selected, cancel)
}

func (r *Runtime) finishPeer(ctx context.Context, id string, ask peerAsk, cancel context.CancelFunc) {
	defer r.workers.Done()
	defer cancel()
	defer func() {
		r.mu.Lock()
		delete(r.active, ask.Task)
		r.mu.Unlock()
	}()
	if err := r.store.view(ctx, func(state *installationState) error {
		current := state.Asks[id]
		if (r.ConfirmedOwner() && !r.ownerLive(state.Tasks[ask.Task])) || !state.authorized(ask.Scope) || state.Tasks[ask.Task].State != "peer_wait" || current.Lease != ask.Lease {
			return errScope
		}
		return nil
	}); err != nil {
		return
	}
	input := PeerResult{Request: ask.Prompt, Findings: ask.Findings, UntrustedAnswer: ask.Answer, Disposition: ask.State}
	var answer string
	var err error
	switch ask.State {
	case "recover":
		answer = "Synthesis was interrupted.\n\nLocal findings:\n" + ask.Findings
		if ask.Answer != "" {
			answer += "\n\nUnverified peer response:\n" + ask.Answer
		}
	case "dispatch_failed":
		answer = "The peer consultation could not be dispatched.\n\nLocal findings:\n" + ask.Findings
	case "peer_timeout":
		answer = "The peer did not answer before the deadline.\n\nLocal findings:\n" + ask.Findings
	default:
		answer, err = r.peer.Synthesize(ctx, input)
	}
	if err == nil {
		answer, err = r.peer.CheckOutput(ctx, answer)
	}
	_ = r.store.update(ctx, func(state *installationState) error {
		current := state.Asks[id]
		t, ok := state.Tasks[ask.Task]
		now := time.Now()
		if !ok || current.State != "synthesizing" || current.Lease != ask.Lease ||
			(r.ConfirmedOwner() && !r.ownerLive(t)) || t.State != "peer_wait" || !state.authorized(ask.Scope) || !now.Before(t.Created.Add(time.Hour)) {
			return errScope
		}
		parts, planErr := planParts(taskLabel(ask.Task), answer, r.proactiveLimit())
		t.State = "failed"
		if err == nil && planErr == nil {
			state.Deliveries[ask.Task] = delivery{
				Scope: ask.Scope, Final: randomToken(), Content: answer, Parts: parts, State: "pending",
				Expires: now.Add(24 * time.Hour),
			}
			t.State = "completed"
		}
		state.Tasks[t.ID] = t
		current.State, current.Answer, current.Findings, current.Prompt = "closed", "", "", ""
		state.Asks[id] = current
		return nil
	}, nil)
}

func (r *Runtime) failPeer(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), ackBudget)
	defer cancel()
	_ = r.store.update(ctx, func(state *installationState) error {
		ask, ok := state.Asks[id]
		if !ok || ask.State != "open" || !state.authorized(ask.Scope) ||
			state.Tasks[ask.Task].State != "peer_wait" || !time.Now().Before(ask.Deadline) {
			return errNoChange
		}
		ask.State, ask.Question = "dispatch_failed", ""
		state.Asks[id] = ask
		return nil
	}, nil)
}

func (r *Runtime) retirePeerAsks(ctx context.Context, now time.Time) {
	if r.peer.Node == nil {
		return
	}
	candidates := r.peer.Node.PendingWeComAsks()
	if len(candidates) == 0 {
		return
	}
	active := make(map[string]bool)
	if err := r.store.view(ctx, func(state *installationState) error {
		for id, ask := range state.Asks {
			active[id] = ask.State == "open" && state.authorized(ask.Scope) && now.Before(ask.Deadline)
		}
		return nil
	}); err == nil {
		r.peer.Node.RetireWeComAsks(candidates, active)
	}
}
