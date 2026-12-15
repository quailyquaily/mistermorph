package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/bus"
	"github.com/quailyquaily/mistermorph/internal/cron"
)

func eventually(t *testing.T, f func() bool) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}

func syntheticText(request, message, text, user string, created time.Time) frame {
	return command(messageCallback, request, map[string]any{
		"aibotid": "fixture-bot", "chattype": "single", "from": map[string]string{"userid": user},
		"msgid": message, "msgtype": "text", "text": map[string]string{"content": text}, "create_time": created.Unix(),
	})
}

func loadState(t *testing.T, s *store) installationState {
	t.Helper()
	var result installationState
	if err := s.view(context.Background(), func(state *installationState) error {
		result = *state
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestManagedPrivateRuntimePairAnswerHistoryAndRevoke(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var starts atomic.Int32
	requests := make(chan Request, 4)
	config := Config{Bot: "fixture-bot", Secret: "placeholder", Enabled: true, FreshnessVerified: true}
	run := func() (*Runtime, *fakeSocket, context.CancelFunc) {
		r := NewRuntime(root, config, func(_ context.Context, req Request) (string, error) {
			starts.Add(1)
			requests <- req
			return "已检查 ✅", nil
		})
		ws := &fakeSocket{in: make(chan []byte, 8), out: make(chan frame, 8), done: make(chan struct{})}
		r.dial = func(context.Context) (socket, error) { return ws, nil }
		rctx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- r.Run(rctx) }()
		subscription := takeFrame(t, ctx, ws)
		ackFrame(t, ws, subscription)
		eventually(t, func() bool {
			view, _ := r.View(ctx)
			return view.Connection == "unpaired" || view.Connection == "ready"
		})
		return r, ws, func() {
			stop()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("runtime exit: %v", err)
			}
		}
	}

	r, ws, stop := run()
	var code string
	eventually(t, func() bool { code, _ = r.BeginPairing(ctx); return code != "" })
	pushFrame(t, ws, syntheticText("pair", "pair-msg", "/pair "+code, "owner", time.Now()))
	var owner Candidate
	eventually(t, func() bool {
		view, _ := r.View(ctx)
		if view.Candidate == nil {
			return false
		}
		owner = *view.Candidate
		return true
	})
	other := owner
	other.User = "outsider"
	if r.Confirm(ctx, other, false) == nil {
		t.Fatal("confirmed a different candidate")
	}
	if err := r.Confirm(ctx, owner, false); err != nil {
		t.Fatal(err)
	}
	waitFreshSecond := func() {
		now := time.Now()
		time.Sleep(now.Truncate(time.Second).Add(time.Second + 10*time.Millisecond).Sub(now))
	}
	waitFreshSecond()
	pushFrame(t, ws, syntheticText("outsider", "outsider", "ignored", "outsider", time.Now()))
	incoming := syntheticText("authorized", "authorized-msg", "检查 build", "owner", time.Now())
	pushFrame(t, ws, incoming)
	pushFrame(t, ws, incoming)
	answer := takeFrame(t, ctx, ws)
	if answer.Command != respond || answer.Headers.RequestID != "authorized" ||
		!strings.Contains(string(answer.Body), `"finish":true`) || !strings.Contains(string(answer.Body), "已检查") {
		t.Fatalf("finished answer = %+v", answer)
	}
	ackFrame(t, ws, answer)
	eventually(t, func() bool { return len(loadState(t, r.store).Turns) == 2 })
	if starts.Load() != 1 {
		t.Fatal("duplicate or outsider reached the model")
	}
	<-requests
	stop()
	r, ws, stop = run()
	defer stop()
	pushFrame(t, ws, incoming)
	pushFrame(t, ws, syntheticText("followup", "followup-msg", "What did you find?", "owner", time.Now()))
	select {
	case req := <-requests:
		if len(req.History) != 2 || req.History[0].Text != "检查 build" || req.History[1].Text != "已检查 ✅" {
			t.Fatalf("wrong restored turns: %+v", req.History)
		}
	case <-ctx.Done():
		t.Fatal("no follow-up")
	}
	if err := r.Control(ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	state := loadState(t, r.store)
	if state.Binding != nil || len(state.Turns) != 0 || len(state.Tasks) != 0 {
		t.Fatal("unpair retained active private state")
	}
}

func pushFrame(t *testing.T, ws *fakeSocket, value frame) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	ws.in <- raw
}

func takeFrame(t *testing.T, ctx context.Context, ws *fakeSocket) frame {
	t.Helper()
	select {
	case output := <-ws.out:
		return output
	case <-ctx.Done():
		t.Fatal("missing socket write")
		return frame{}
	}
}

func ackFrame(t *testing.T, ws *fakeSocket, outbound frame) {
	t.Helper()
	code := 0
	ack := command("", outbound.Headers.RequestID, nil)
	ack.Code = &code
	pushFrame(t, ws, ack)
}

func scopedFixture(t *testing.T) (*Runtime, task, time.Time) {
	t.Helper()
	ctx := context.Background()
	r := NewRuntime(t.TempDir(), Config{
		Bot: "fixture-bot", Secret: "placeholder", Enabled: true, FreshnessVerified: true, ProactiveLimit: 100,
	}, nil)
	now := time.Now().Truncate(time.Second)
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.store.bind(ctx, candidate{Bot: "fixture-bot", User: "fixture-user"}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	message := readCallback(t, fixture(t, "text"))
	info, err := r.store.admit(ctx, message, "generation", now, now)
	if err != nil || info.ID == "" {
		t.Fatalf("admission: %v", err)
	}
	if err := r.store.startTask(ctx, info.ID, now, func(task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	return r, info, now
}

func TestOrderedPartsLateAcknowledgmentAndSingleResend(t *testing.T) {
	ctx := context.Background()
	for _, lateFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(lateFirst), func(t *testing.T) {
			r, info, now := scopedFixture(t)
			content := strings.Repeat("你🙂", 30)
			if err := r.store.complete(ctx, info.ID, content, now, 100); err != nil {
				t.Fatal(err)
			}
			state := loadState(t, r.store)
			final := state.Deliveries[info.ID].Final
			var frames []frame
			write := func(f frame) error {
				if f.Command != send || !strings.Contains(string(f.Body), `"chatid":"fixture-user"`) {
					t.Fatal("wrong proactive recipient")
				}
				frames = append(frames, f)
				return nil
			}
			attempt := func(now time.Time, retry *resend) error {
				return r.store.writeDelivery(ctx, info.ID, "generation", now, 100, retry, write)
			}
			settle := func(f frame) error {
				code := 0
				f.Code = &code
				return r.store.settle(ctx, "generation", f, now.Add(6*time.Second))
			}
			if err := attempt(now, nil); err != nil {
				t.Fatal(err)
			}
			if err := r.store.reconcileDeliveries(ctx, "generation", now.Add(6*time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := attempt(now.Add(6*time.Second), nil); !errors.Is(err, errScope) {
				t.Fatal("unknown part advanced automatically")
			}
			if lateFirst {
				if err := settle(frames[0]); err != nil {
					t.Fatal(err)
				}
			}
			err := attempt(now.Add(6*time.Second), &resend{final: final, part: 1})
			if lateFirst != errors.Is(err, errScope) {
				t.Fatalf("resend result: %v", err)
			}
			if !lateFirst {
				if frames[0].Headers.RequestID == frames[1].Headers.RequestID || string(frames[0].Body) != string(frames[1].Body) {
					t.Fatal("resend changed the planned part or reused its request")
				}
				if err := settle(frames[0]); err != nil {
					t.Fatal(err)
				}
				if err := settle(frames[1]); err != nil {
					t.Fatal(err)
				}
			}
			if attempt(now.Add(6*time.Second), &resend{final: final, part: 1}) == nil {
				t.Fatal("accepted a second confirmation")
			}
			for range len(state.Deliveries[info.ID].Parts) - 1 {
				if err := attempt(now.Add(6*time.Second), nil); err != nil {
					t.Fatal(err)
				}
				if err := settle(frames[len(frames)-1]); err != nil {
					t.Fatal(err)
				}
			}
			state = loadState(t, r.store)
			if d := state.Deliveries[info.ID]; d.State != "accepted" || d.DuplicateRisk == lateFirst || len(state.Turns) != 2 || state.Turns[1].Text != content {
				t.Fatalf("invalid final state: %+v", d)
			}
		})
	}
}

func TestApprovalBoundToTaskAndConsumedOnce(t *testing.T) {
	ctx := context.Background()
	r, info, now := scopedFixture(t)
	state := loadState(t, r.store)
	req := Request{ID: info.ID, Conversation: state.conversation(info)}
	approvals := r.Approvals(req)
	id, err := approvals.Create(ctx, guard.ApprovalRecord{
		ActionHash: "fixture-action", ToolName: "bash", Status: guard.ApprovalPending, ExpiresAt: now.Add(5 * time.Minute),
		ResumeState: []byte("fixture"), FinishedState: []byte("safe"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Decide(ctx, id, true, "console:owner"); err != nil {
		t.Fatal(err)
	}
	if r.Decide(ctx, id, false, "console:owner") == nil {
		t.Fatal("decision replay accepted")
	}
	if err := r.store.startTask(ctx, info.ID, now, func(task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	foreign := req
	foreign.Conversation = "wecom:bogus:bogus"
	if _, err := r.Approvals(foreign).ConsumeApproved(ctx, id); err == nil {
		t.Fatal("foreign scope consumed grant")
	}
	rec, err := approvals.ConsumeApproved(ctx, id)
	if err != nil || rec.Actor != "wecom_user:"+info.Scope.Binding {
		t.Fatalf("approval consumption actor=%q err=%v", rec.Actor, err)
	}
	if _, err := approvals.ConsumeApproved(ctx, id); err == nil {
		t.Fatal("grant consumed twice")
	}
	if err := r.Disable(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := r.StartAction(ctx, req, func() error { t.Fatal("action started after disable"); return nil }); err == nil {
		t.Fatal("stale task authorized")
	}
}

func TestReservedPeerCommitDuplicateAndRestartRecovery(t *testing.T) {
	ctx := context.Background()
	r, info, now := scopedFixture(t)
	id := agentlink.WeComAskPrefix + randomToken()
	const peer = "inst_1234567890abcdef1234567890abcdef"
	const local = "inst_abc4567890abcdef1234567890abcdef"
	var conversation string
	if err := r.store.update(ctx, func(state *installationState) error {
		t := state.Tasks[info.ID]
		t.State = "peer_wait"
		state.Tasks[t.ID] = t
		conversation = state.conversation(t)
		state.Asks = map[string]peerAsk{id: {Task: t.ID, Scope: t.Scope, Peer: peer, Local: local, Conversation: conversation, Session: conversation,
			State: "open", Deadline: now.Add(45 * time.Minute), Prompt: "request", Findings: "checked locally",
		}}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	message := agentlink.Message{MessageID: "reply", From: peer, To: local, Hop: 1,
		Envelope: bus.MessageEnvelope{MessageID: "reply", ReplyTo: id, Text: "unverified", SessionID: conversation}}
	wrong := message
	wrong.From = local
	if r.receivePeer(ctx, wrong) != agentlink.StatusRejected || r.receivePeer(ctx, message) != agentlink.StatusAccepted ||
		r.receivePeer(ctx, message) != agentlink.StatusAccepted {
		t.Fatal("peer authorization or replay handling failed")
	}
	wrong = message
	wrong.Envelope.Text = "collision"
	if r.receivePeer(ctx, wrong) != agentlink.StatusRejected {
		t.Fatal("colliding peer reply accepted")
	}
	if err := r.store.update(ctx, func(state *installationState) error {
		ask := state.Asks[id]
		ask.State, ask.Lease = "synthesizing", "dead-lease"
		state.Asks[id] = ask
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.SetPeerOptions(PeerOptions{
		CheckOutput: func(_ context.Context, output string) (string, error) { return output, nil },
		Synthesize: func(context.Context, PeerResult) (string, error) {
			t.Error("recovery ran a second synthesis")
			return "", nil
		},
	})
	r.advancePeer(ctx, now)
	r.workers.Wait()
	state := loadState(t, r.store)
	if d := state.Deliveries[info.ID]; d.State != "pending" || !strings.Contains(d.Content, "Synthesis was interrupted") ||
		!strings.Contains(d.Content, "Unverified peer response") || state.Asks[id].Answer != "" {
		t.Fatal("recovery failed to save one labeled final and purge continuation content")
	}
}

func TestPrivateOneTimeReminderSaveBeforeRetirement(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, _, now := scopedFixture(t)
	r.lifetime = ctx
	store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	job, err := store.AddOnce(cron.Task{
		ID: "reminder", Title: "Reminder", Content: "喝水", At: now.UTC().Format(cron.TimestampLayout), TZ: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	r.SetJobOptions(JobOptions{Store: store, Answer: func(_ context.Context, task cron.Task) (string, error) { return task.Content, nil }})
	b := loadState(t, r.store).Binding
	if err := r.SelectJob(ctx, job.Task.ID, "wecom:"+b.Handle); err != nil {
		t.Fatal(err)
	}
	current, found, err := store.FindByID(job.Task.ID)
	if !found || err != nil {
		t.Fatalf("job missing: %v", err)
	}
	trigger := current.Triggers[0]
	due := cron.DueTask{Task: current, ScheduledAtUTC: now, RunID: "scheduled", Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: trigger.ID}}
	if err := r.RunJob(ctx, due); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.FindByID(job.Task.ID); found || err != nil {
		t.Fatalf("one-time reminder not retired: %v", err)
	}
	if r.RunJob(ctx, due) == nil {
		t.Fatal("same reminder ran twice")
	}
	state := loadState(t, r.store)
	if len(state.Jobs) != 1 || len(state.Deliveries) != 1 {
		t.Fatal("missing or duplicate reminder ledger")
	}
	for _, run := range state.Jobs {
		if err := r.writeDelivery(ctx, run.ID, "new", time.Now(), nil, func(f frame) error {
			if f.Command != send || !strings.Contains(string(f.Body), "喝水") {
				t.Fatalf("wrong reminder: %+v", f)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWeComRestoredStateCannotRollBackRevocation(t *testing.T) {
	ctx := context.Background()
	r, _, _ := scopedFixture(t)
	old := loadState(t, r.store)
	if err := r.Disable(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := r.store.save(r.store.path, old); err != nil {
		t.Fatal(err)
	}
	reopened := newStore(filepath.Dir(r.store.path))
	if err := reopened.view(ctx, func(*installationState) error { return nil }); !errors.Is(err, errState) {
		t.Fatalf("restored state passed revision gate: %v", err)
	}
}
