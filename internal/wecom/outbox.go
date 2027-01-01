package wecom

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sort"
	"time"
	"unicode/utf8"
)

var errNotWritten = errors.New("WeCom frame was not written")

type attempt struct {
	Generation, Command, Request, State string
	Started                             time.Time
	Part                                int
}

type delivery struct {
	Scope                      authorization
	Final, Content, State      string
	Wire                       string
	NextAttempt                time.Time
	Generation, Request        string
	Expires                    time.Time
	SendBy                     time.Time
	Parts                      []string
	AcceptedParts              int
	Attempts                   []attempt
	ManualSpent, DuplicateRisk bool
	Notice                     bool
	NoHistory                  bool
	Job                        string
	Purpose                    string
	TransientFailures          int
}

func (s *store) completePassive(ctx context.Context, id, content string, now time.Time) error {
	return s.completeResult(ctx, id, content, now, 0, false, false)
}

func (s *store) complete(ctx context.Context, id, content string, now time.Time, proactiveLimit int) error {
	return s.completeResult(ctx, id, content, now, proactiveLimit, true, false)
}

func (s *store) completeResult(ctx context.Context, id, content string, now time.Time, proactiveLimit int, label, noHistory bool) error {
	return s.update(ctx, func(state *installationState) error {
		t, ok := state.Tasks[id]
		if !ok || t.State != "running" || !state.authorized(t.Scope) || !now.Before(t.Created.Add(time.Hour)) {
			return errScope
		}
		d := delivery{
			Scope: t.Scope, Final: randomToken(), Content: content, State: "pending",
			Generation: t.Generation, Request: t.Request, Expires: now.Add(24 * time.Hour),
			NoHistory: noHistory,
		}
		d.Wire = content
		if label {
			d.Wire = taskLabel(id) + content
			d.SendBy = t.Created.Add(ackBudget)
		}
		if (t.Delayed || (label && now.Sub(t.Created) >= ackBudget)) && proactiveLimit == 0 {
			return errFrame
		}
		if _, err := finishedReply(t.Request, d.Final, d.Wire); err != nil && proactiveLimit == 0 {
			return err
		}
		if proactiveLimit > 0 && (t.Delayed || now.Sub(t.Created) >= 2*time.Second || len(d.Wire) > passiveLimit || len(d.Wire) > proactiveLimit) {
			parts, err := planParts(taskLabel(id), content, proactiveLimit)
			if err != nil {
				return err
			}
			d.Parts = parts
			d.Generation, d.Request, d.Wire, d.SendBy = "", "", "", time.Time{}
			if !t.Delayed && now.Sub(t.Created) < ackBudget {
				state.Deliveries[id+":status"] = statusDelivery(t, now)
			}
		}
		state.Deliveries[id] = d
		t.State = "completed"
		state.Tasks[id] = t
		return nil
	}, nil)
}

func taskLabel(id string) string {
	return "[" + id + "] "
}

// The part count can change the label width. Reserve enough space for the
// maximum number of parts and reject results outside that bounded plan.
func planParts(label, text string, limit int) ([]string, error) {
	if text == "" || !utf8.ValidString(text) {
		return nil, errFrame
	}
	if len(label)+len(text) <= limit {
		return []string{label + text}, nil
	}
	budget := limit - len(label) - len("part 99/99\n")
	if budget < utf8.UTFMax {
		return nil, errFrame
	}
	var parts []string
	for len(text) > budget {
		end := budget
		for !utf8.RuneStart(text[end]) {
			end--
		}
		parts = append(parts, text[:end])
		if len(parts) == 99 {
			return nil, errFrame
		}
		text = text[end:]
	}
	parts = append(parts, text)
	for i := range parts {
		parts[i] = fmt.Sprintf("%spart %d/%d\n%s", label, i+1, len(parts), parts[i])
	}
	return parts, nil
}

func (s *store) writePassive(ctx context.Context, id, generation string, now time.Time, write func(outbound) error) error {
	return s.writeDelivery(ctx, id, generation, now, 0, nil, write)
}

type resend struct {
	final string
	part  int
}

// writeDelivery is called exclusively by the subscribed connection's owner. The
// authorization check and durable attempt precede the externally visible write.
func (s *store) writeDelivery(ctx context.Context, id, generation string, now time.Time, limit int, retry *resend, write func(outbound) error) error {
	var next outbound
	err := s.update(ctx, func(state *installationState) error {
		d, ok := state.Deliveries[id]
		if !ok || !state.authorized(d.Scope) || generation == "" || !now.Before(d.Expires) {
			return errScope
		}
		if retry == nil && (d.State != "pending" || now.Before(d.NextAttempt)) {
			return errScope
		}
		if retry != nil && (retry.final != d.Final || retry.part != d.AcceptedParts+1 || d.State != "unknown" || d.ManualSpent || d.Notice) {
			return errScope
		}
		var err error
		if retry != nil || len(d.Parts) != 0 {
			if limit <= 0 || !state.Binding.Eligible {
				return errScope
			}
			content := d.wireContent()
			if len(d.Parts) > 0 && d.AcceptedParts < len(d.Parts) {
				content = d.Parts[d.AcceptedParts]
			}
			if content == "" || len(content) > limit {
				return errFrame
			}
			next = outbound{Command: send, Request: randomToken(), Recipient: state.Binding.User, Content: content}
		} else {
			if d.Generation != generation || (!d.SendBy.IsZero() && !now.Before(d.SendBy)) {
				return errScope
			}
			next, err = passiveReply(d.Request, d.Final, d.wireContent())
			if err != nil {
				return err
			}
		}
		for _, other := range state.Deliveries {
			for _, previous := range other.Attempts {
				if previous.Generation == generation && previous.Request == next.Request {
					return errScope
				}
			}
		}
		d.ManualSpent = d.ManualSpent || retry != nil
		d.Attempts = append(d.Attempts, attempt{
			Generation: generation, Command: next.Command, Request: next.Request,
			State: "attempting", Started: now, Part: d.AcceptedParts,
		})
		d.State = "attempting"
		state.Deliveries[id] = d
		return nil
	}, func() error { return write(next) })
	if errors.Is(err, errNotWritten) {
		_ = s.recordNonWrite(ctx, id, next, now, retry == nil)
	}
	return err
}

func (d delivery) wireContent() string {
	if d.Wire != "" {
		return d.Wire
	}
	return d.Content
}

func (s *store) recordNonWrite(ctx context.Context, id string, written outbound, now time.Time, automatic bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ackBudget)
	defer cancel()
	return s.update(ctx, func(state *installationState) error {
		d, found := state.Deliveries[id]
		if !found || !state.authorized(d.Scope) || d.State != "attempting" || len(d.Attempts) == 0 {
			return errScope
		}
		last := &d.Attempts[len(d.Attempts)-1]
		if last.Request != written.Request || last.State != "attempting" {
			return errScope
		}
		last.State, d.State = "not_written", "failed"
		failures := 0
		for _, attempt := range d.Attempts {
			if attempt.Part == last.Part && attempt.State == "not_written" {
				failures++
			}
		}
		delays := [...]time.Duration{2 * time.Second, 10 * time.Second, time.Minute}
		if automatic && written.Command == send && failures <= len(delays) {
			delay := delays[failures-1]
			d.State, d.NextAttempt = "pending", now.Add(delay+rand.N(delay/4+1))
		} else if !automatic {
			d.State = "unknown"
		}
		state.Deliveries[id] = d
		return nil
	}, nil)
}

func statusDelivery(t task, now time.Time) delivery {
	return delivery{
		Scope: t.Scope, Final: randomToken(), Content: "Working on " + taskLabel(t.ID),
		State: "pending", Generation: t.Generation, Request: t.Request,
		Expires: now.Add(ackBudget), Notice: true,
	}
}

func (s *store) settlePassive(ctx context.Context, generation string, f frame, now time.Time) error {
	if f.Command != "" && f.Command != respond {
		return errFrame
	}
	return s.settle(ctx, generation, f, now)
}

func (s *store) settle(ctx context.Context, generation string, f frame, now time.Time) error {
	result, err := ackFrom(f)
	if err != nil {
		return err
	}
	return s.acknowledge(ctx, generation, result, now)
}

// acknowledge maps a transport's answer onto the attempt it names. A definite
// answer may still arrive for an attempt that already went uncertain; it
// counts once.
func (s *store) acknowledge(ctx context.Context, generation string, f ack, now time.Time) error {
	if generation == "" || (f.Command != "" && f.Command != respond && f.Command != send) ||
		(f.Result != ackAccepted && f.Result != ackRejected && f.Result != ackUncertain) {
		return errFrame
	}
	return s.update(ctx, func(state *installationState) error {
		var id string
		var index int
		for key, d := range state.Deliveries {
			for i, a := range d.Attempts {
				if a.Generation != generation || a.Request != f.Request {
					continue
				}
				if id != "" || (f.Command != "" && f.Command != a.Command) {
					return errFrame
				}
				id, index = key, i
			}
		}
		d, ok := state.Deliveries[id]
		if !ok || !state.authorized(d.Scope) || !now.Before(d.Expires) {
			return errScope
		}
		a := &d.Attempts[index]
		if a.State != "attempting" && a.State != "unknown" {
			return errScope
		}
		if f.Result == ackUncertain {
			// The same step a missed deadline takes in reconcileDeliveries.
			if a.State != "attempting" {
				return errScope
			}
			a.State = "unknown"
			if a.Part == d.AcceptedParts && d.State == "attempting" {
				d.State = "unknown"
			}
		} else if f.Result == ackAccepted {
			a.State = "accepted"
			for i, prior := range d.Attempts {
				if i != index && prior.Part == a.Part && prior.State != "failed" && prior.State != "not_written" {
					d.DuplicateRisk = true
				}
			}
			if a.Part == d.AcceptedParts {
				d.AcceptedParts++
				if d.AcceptedParts == max(1, len(d.Parts)) {
					d.State = "accepted"
					if !d.Notice && !d.NoHistory {
						state.addTurn(Turn{ID: d.Final, Role: "assistant", Text: d.Content, At: now})
					}
				} else {
					d.State = "pending"
				}
			}
		} else {
			wasAttempting := a.State == "attempting"
			a.State = "failed"
			if wasAttempting && a.Part == d.AcceptedParts && index == len(d.Attempts)-1 {
				d.State = "failed"
				for _, prior := range d.Attempts[:index] {
					if prior.Part == a.Part && prior.State == "unknown" {
						d.State = "unknown"
					}
				}
			}
		}
		state.Deliveries[id] = d
		return nil
	}, nil)
}

func (s *store) reconcileDeliveries(ctx context.Context, liveGeneration string, now time.Time) error {
	return s.update(ctx, func(state *installationState) error {
		changed := false
		for id, d := range state.Deliveries {
			dirty := false
			for i := range d.Attempts {
				a := &d.Attempts[i]
				if a.State == "attempting" && (a.Generation != liveGeneration || !now.Before(a.Started.Add(ackBudget))) {
					a.State = "unknown"
					if a.Part == d.AcceptedParts && d.State == "attempting" {
						d.State = "unknown"
					}
					dirty = true
				}
			}
			if d.State == "pending" && len(d.Parts) == 0 && (d.Generation != liveGeneration || (!d.SendBy.IsZero() && !now.Before(d.SendBy))) {
				d.State = "expired"
				dirty = true
			}
			if !now.Before(d.Expires) && d.Content != "" {
				d.Content, d.Wire, d.Parts = "", "", nil
				if d.State == "pending" || d.State == "unknown" {
					d.State = "expired"
				}
				dirty = true
			}
			if dirty {
				state.Deliveries[id], changed = d, true
			}
		}
		if !changed {
			return errNoChange
		}
		return nil
	}, nil)
}

func (s *store) terminateDelivery(ctx context.Context, id string, pendingOnly bool) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), ackBudget)
	defer cancel()
	_ = s.update(cleanup, func(state *installationState) error {
		d, ok := state.Deliveries[id]
		if !ok || d.State == "accepted" || d.State == "expired" {
			return errNoChange
		}
		if pendingOnly && d.State != "pending" {
			return errNoChange
		}
		d.State = "expired"
		d.Content, d.Wire, d.Parts = "", "", nil
		state.Deliveries[id] = d
		return nil
	}, nil)
}

func (s *store) backoffDelivery(ctx context.Context, id string, now time.Time, minDelay time.Duration) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), ackBudget)
	defer cancel()
	_ = s.update(cleanup, func(state *installationState) error {
		d, ok := state.Deliveries[id]
		if !ok || d.State != "pending" {
			return errNoChange
		}
		d.TransientFailures++
		delays := [...]time.Duration{2 * time.Second, 10 * time.Second, time.Minute}
		idx := min(d.TransientFailures-1, len(delays)-1)
		delay := max(delays[idx], minDelay)
		d.NextAttempt = now.Add(delay + rand.N(delay/4+1))
		state.Deliveries[id] = d
		return nil
	}, nil)
}

func pendingDeliveries(state *installationState, generation string, now time.Time, proactive bool) []string {
	var ids []string
	for id, d := range state.Deliveries {
		if d.State == "pending" && now.Before(d.Expires) && !now.Before(d.NextAttempt) &&
			(d.Generation == generation || (proactive && len(d.Parts) > 0)) {
			if d.Job != "" {
				if run, ok := state.Jobs[d.Job]; ok && run.Once && !run.Retired {
					continue
				}
			}
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		return state.Deliveries[ids[i]].Expires.Before(state.Deliveries[ids[j]].Expires)
	})
	return ids
}
