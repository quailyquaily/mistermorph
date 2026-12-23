package runtimecontrol

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
)

const (
	defaultSteerQueueLimit = 32
	// steerSettleGrace is what an in-flight input's settlement may take beyond the time its
	// reply is given, before the run stops waiting for it.
	steerSettleGrace = 2 * time.Second
)

var (
	ErrSteerInputEmpty  = errors.New("steer input is empty")
	ErrSteerQueueClosed = errors.New("steer queue is closed")
	ErrSteerQueueFull   = errors.New("steer queue is full")
)

// SteerOutcome is what became of one queued steer input.
type SteerOutcome int

const (
	// SteerPending: the input waits in the queue for the run's next checkpoint.
	SteerPending SteerOutcome = iota
	// SteerApplied: the run took the input in.
	SteerApplied
	// SteerDropped: the run ended before it took the input in.
	SteerDropped
	// SteerStopped: the run was stopped before it took the input in.
	SteerStopped
)

// SteerTicket follows one queued input until the run takes it in or drops it.
type SteerTicket struct {
	mu      sync.Mutex
	outcome SteerOutcome
	done    chan struct{}
}

func newSteerTicket() *SteerTicket {
	return &SteerTicket{done: make(chan struct{})}
}

// Outcome is the input's outcome so far.
func (t *SteerTicket) Outcome() SteerOutcome {
	if t == nil {
		return SteerPending
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.outcome
}

// Done is closed once the input is applied or dropped.
func (t *SteerTicket) Done() <-chan struct{} {
	if t == nil {
		return nil
	}
	return t.done
}

func (t *SteerTicket) resolve(outcome SteerOutcome) {
	if t == nil || outcome == SteerPending {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.outcome != SteerPending {
		return
	}
	t.outcome = outcome
	close(t.done)
}

// SteerDisposition is what the running task still owes a steered input once the input is settled.
type SteerDisposition int

const (
	// SteerApply: the task must take the input in and act on it. It is the safe default.
	SteerApply SteerDisposition = iota
	// SteerContinue: the steer reply answered or dispatched the input in full; the task goes on
	// as it was, and gets the input for continuity only.
	SteerContinue
)

// SteerToolUse is one tool call a steer reply made, as the running task is told of it.
type SteerToolUse struct {
	Name string
	// Outcome is a short summary of the result: a work thread's topic, a failure, a refusal.
	Outcome string
	// Blocked is set for a call the steer run was not allowed to make.
	Blocked bool
}

// SteerSettlement is what a steer reply leaves the running task: the input, what the reply did
// about it, and what the task still has to do.
type SteerSettlement struct {
	Input string
	// Reply is the reply the person got, without the disposition header; empty when none was
	// written.
	Reply       string
	Tools       []SteerToolUse
	Disposition SteerDisposition
	// Replied is set when a steer reply ran for the input (it may have failed); it is false for
	// input the run takes as it came.
	Replied bool
}

// A queued input is in one of two states:
//
//   - settled: the run may take it in. Push and PushTicket queue input settled (SteerApply, as it
//     came), so input nothing replies to never holds the run up.
//   - in flight: a steer reply is being written for it. PushInFlight queues input in this state
//     under the queue's lock, so no drain can see it settled before its reply is. It becomes
//     settled exactly once: by SteerHandle.Settle, by its deadline passing, or by the queue
//     closing. DrainSettled waits for it until then.
type steerItem struct {
	text       string
	ticket     *SteerTicket
	settled    bool
	settlement SteerSettlement
	// deadline is when an in-flight item is settled as it came, without its reply.
	deadline time.Time
}

// SteerHandle settles one in-flight input.
type SteerHandle struct {
	queue *SteerQueue
	item  *steerItem
}

// Settle settles the input with what its reply did, and reports whether it did: an input settles
// once, and one already settled (its deadline passed, the run stopped or ended) stays as it is.
func (h *SteerHandle) Settle(settlement SteerSettlement) bool {
	if h == nil || h.queue == nil || h.item == nil {
		return false
	}
	q := h.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if h.item.settled {
		return false
	}
	settlement.Input = h.item.text
	h.item.settled, h.item.settlement = true, settlement
	q.broadcastLocked()
	return true
}

// SettleAsIs settles the input as it came, for the run to apply: what Push would have queued.
func (h *SteerHandle) SettleAsIs() bool {
	return h.Settle(SteerSettlement{Disposition: SteerApply})
}

// Settled reports whether the input is settled.
func (h *SteerHandle) Settled() bool {
	if h == nil || h.queue == nil || h.item == nil {
		return true
	}
	h.queue.mu.Lock()
	defer h.queue.mu.Unlock()
	return h.item.settled
}

// begin gives an unsettled input until wait from now to settle, and reports whether it is still
// unsettled.
func (h *SteerHandle) begin(wait time.Duration) bool {
	if h == nil || h.queue == nil || h.item == nil {
		return false
	}
	h.queue.mu.Lock()
	defer h.queue.mu.Unlock()
	if h.item.settled {
		return false
	}
	h.item.deadline = time.Now().Add(wait)
	h.queue.broadcastLocked()
	return true
}

type SteerQueue struct {
	mu     sync.Mutex
	limit  int
	items  []*steerItem
	closed bool
	// changed is closed, and replaced, whenever an item settles or the queue closes.
	changed chan struct{}
	// settleTimeout is how long an in-flight input waits for its reply to begin.
	settleTimeout time.Duration
	// runner writes the replies to input steered into the run that drains this queue.
	runner           SteerRunner
	runnerGeneration uint64
}

func NewSteerQueue(limit int) *SteerQueue {
	if limit <= 0 {
		limit = defaultSteerQueueLimit
	}
	return &SteerQueue{limit: limit, changed: make(chan struct{}), settleTimeout: defaultSteerReplyTimeout + steerSettleGrace}
}

func (q *SteerQueue) broadcastLocked() {
	close(q.changed)
	q.changed = make(chan struct{})
}

func (q *SteerQueue) Push(input string) (int, error) {
	_, n, err := q.PushTicket(input)
	return n, err
}

// PushTicket queues input like Push and returns the ticket that tells whether the run took it in.
// The input is settled: the run takes it in as it is at its next checkpoint.
func (q *SteerQueue) PushTicket(input string) (*SteerTicket, int, error) {
	ticket, _, n, err := q.push(input, false)
	return ticket, n, err
}

// PushInFlight queues input a steer reply is about to be written for. The run waits for the
// returned handle to settle it (see steerItem) before it takes the input in.
func (q *SteerQueue) PushInFlight(input string) (*SteerTicket, *SteerHandle, int, error) {
	return q.push(input, true)
}

func (q *SteerQueue) push(input string, inFlight bool) (*SteerTicket, *SteerHandle, int, error) {
	if q == nil {
		return nil, nil, 0, fmt.Errorf("steer queue is nil")
	}
	input = strings.TrimSpace(input)
	if input == "" {
		return nil, nil, q.Len(), ErrSteerInputEmpty
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return nil, nil, len(q.items), ErrSteerQueueClosed
	}
	if q.limit > 0 && len(q.items) >= q.limit {
		return nil, nil, len(q.items), ErrSteerQueueFull
	}
	item := &steerItem{text: input, ticket: newSteerTicket()}
	var handle *SteerHandle
	if inFlight {
		item.deadline = time.Now().Add(q.settleTimeout)
		handle = &SteerHandle{queue: q, item: item}
	} else {
		item.settled = true
		item.settlement = SteerSettlement{Input: input, Disposition: SteerApply}
	}
	q.items = append(q.items, item)
	return item.ticket, handle, len(q.items), nil
}

// Close closes the queue; inputs still in it are dropped.
func (q *SteerQueue) Close() {
	q.closeAs(SteerDropped)
}

func (q *SteerQueue) closeAs(outcome SteerOutcome) {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.closed = true
	items := q.items
	q.items = nil
	for _, item := range items {
		// Nothing waits for an input that left the queue.
		if !item.settled {
			item.settled, item.settlement = true, SteerSettlement{Input: item.text, Disposition: SteerApply}
		}
	}
	q.broadcastLocked()
	q.mu.Unlock()
	for _, item := range items {
		item.ticket.resolve(outcome)
	}
}

// DrainAndClose closes the queue and returns everything in it, without waiting: input still in
// flight is taken as it came.
func (q *SteerQueue) DrainAndClose() []string {
	return steerTexts(q.drain(nil, agent.SteerCheckpointClose))
}

// Drain returns the settled inputs at the head of the queue, without waiting for one in flight.
func (q *SteerQueue) Drain() []string {
	return steerTexts(q.drain(nil, agent.SteerCheckpointStep))
}

// DrainSettled is the run's checkpoint (agent.SettledSteerSource): it waits for the inputs in
// flight to settle, then returns the settled ones with what their replies did. Before a step it
// waits for the inputs queued by then; at the run's final answer, for every input in flight, so
// the run does not end under a reply being written; on closing, it closes the queue first. The
// wait ends at once when ctx ends (a stop, a deadline) and at each input's own deadline: no reply,
// no wait.
func (q *SteerQueue) DrainSettled(ctx context.Context, at agent.SteerCheckpoint) []agent.SteerItem {
	if ctx == nil {
		ctx = context.Background()
	}
	settlements := q.drain(ctx, at)
	if len(settlements) == 0 {
		return nil
	}
	out := make([]agent.SteerItem, len(settlements))
	for i, s := range settlements {
		item := agent.SteerItem{Input: s.Input}
		if s.Replied {
			item.Sidecar = true
			item.Handled = s.Disposition == SteerContinue
			item.Reply = s.Reply
			for _, use := range s.Tools {
				item.Tools = append(item.Tools, use.summary())
			}
		}
		out[i] = item
	}
	return out
}

func (u SteerToolUse) summary() string {
	name := strings.TrimSpace(u.Name)
	outcome := strings.TrimSpace(u.Outcome)
	switch {
	case u.Blocked:
		return name + ": blocked, not run"
	case outcome == "":
		return name
	default:
		return name + ": " + outcome
	}
}

func steerTexts(settlements []SteerSettlement) []string {
	if len(settlements) == 0 {
		return nil
	}
	out := make([]string, len(settlements))
	for i, s := range settlements {
		out[i] = s.Input
	}
	return out
}

// drain takes inputs out of the queue. With a nil ctx it does not wait.
func (q *SteerQueue) drain(ctx context.Context, at agent.SteerCheckpoint) []SteerSettlement {
	if q == nil {
		return nil
	}
	closing := at == agent.SteerCheckpointClose
	q.mu.Lock()
	if closing {
		q.closed = true
	}
	// Before a step, only the inputs queued by now are waited for.
	waitFor := q.items
	if at != agent.SteerCheckpointStep {
		waitFor = nil
	}
	aborted := false
	for ctx != nil {
		scope := waitFor
		if at != agent.SteerCheckpointStep {
			scope = q.items
		}
		now := time.Now()
		var next time.Time
		for _, item := range scope {
			if item.settled {
				continue
			}
			if !item.deadline.After(now) {
				// No reply in time: the run takes the input as it came.
				item.settled, item.settlement = true, SteerSettlement{Input: item.text, Disposition: SteerApply}
				continue
			}
			if next.IsZero() || item.deadline.Before(next) {
				next = item.deadline
			}
		}
		if next.IsZero() {
			break
		}
		if ctx.Err() != nil {
			aborted = true
			break
		}
		changed := q.changed
		q.mu.Unlock()
		timer := time.NewTimer(time.Until(next))
		select {
		case <-changed:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		q.mu.Lock()
	}
	var taken []*steerItem
	switch {
	case closing:
		taken, q.items = q.items, nil
		for _, item := range taken {
			if !item.settled {
				item.settled, item.settlement = true, SteerSettlement{Input: item.text, Disposition: SteerApply}
			}
		}
		q.broadcastLocked()
	case aborted:
		// The run is ending: what is queued stays, for the stop or the end to resolve.
	default:
		n := 0
		for n < len(q.items) && q.items[n].settled {
			n++
		}
		taken = q.items[:n:n]
		q.items = append([]*steerItem(nil), q.items[n:]...)
	}
	q.mu.Unlock()
	if len(taken) == 0 {
		return nil
	}
	out := make([]SteerSettlement, len(taken))
	for i, item := range taken {
		out[i] = item.settlement
		item.ticket.resolve(SteerApplied)
	}
	return out
}

// BindSteerRunner makes runner the writer of the replies to input steered into the run that
// drains this queue, until the returned func is called. Each binding is a generation of its own:
// the func unbinds only the binding it came from, so a late call cannot take a newer runner away.
func (q *SteerQueue) BindSteerRunner(runner SteerRunner) (unbind func()) {
	if q == nil || runner == nil {
		return func() {}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.runnerGeneration++
	generation := q.runnerGeneration
	q.runner = runner
	return func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.runnerGeneration == generation {
			q.runner = nil
		}
	}
}

func (q *SteerQueue) steerRunner() SteerRunner {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.runner
}

func (q *SteerQueue) Len() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}
