package runtimecontrol

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultSteerReplyTimeout     = 60 * time.Second
	defaultSteerReplyConcurrency = 4
)

// SteerReplyStatus says what a SteerReply tells.
type SteerReplyStatus string

const (
	// SteerReplied: a model's reply to input that reached the run.
	SteerReplied SteerReplyStatus = "replied"
	// SteerReplyFailed: input reached the run, but no reply could be written to it.
	SteerReplyFailed SteerReplyStatus = "reply_failed"
	// SteerNotQueued: input did not reach the run (finishing, stopping, or too many waiting).
	SteerNotQueued SteerReplyStatus = "not_queued"
	// SteerNotApplied: input was queued, but the run ended or was stopped before it took it in.
	SteerNotApplied SteerReplyStatus = "not_applied"
)

// SteerReply is the reply to one input steered into an active run.
type SteerReply struct {
	TaskID string
	Input  string
	Text   string
	Status SteerReplyStatus
	// Followup is set on the notice given when a run drops input after its reply was delivered.
	Followup bool
	Err      error
}

// SteerDeliverFunc shows reply to the person who sent the input.
type SteerDeliverFunc func(ctx context.Context, reply SteerReply) error

type SteerResponderOptions struct {
	Logger *slog.Logger
	// Timeout bounds writing one reply; 0 is 60s.
	Timeout time.Duration
	// Concurrency bounds the replies written at once across conversations; 0 is 4.
	Concurrency int
}

// SteerResponder replies to input steered into active runs: the input reaches the run, and the
// person gets a reply written by a model. The reply is written by the run's SteerRunner when the
// run has bound one: on the run's own cached prefix, with a few safe tools. Input queued in flight
// (RunControl.SteerForReply) is then settled with what the reply did, and only then taken in by
// the run. Without a runner the reply is written by the responder's SteerReplyFunc from the run's
// task, conversation and progress, and the run takes the input in as it came.
// Replies to one conversation are written and delivered one at a time, in the order the inputs
// came; each input gets one reply. The reply says what happened to input that did not reach the
// run, or that a reply could not be written, instead of an emoji.
type SteerResponder struct {
	ctx         context.Context
	generate    SteerReplyFunc
	logger      *slog.Logger
	timeout     time.Duration
	concurrency chan struct{}

	mu    sync.Mutex
	lanes map[runKey]*steerLane
	// work counts replies not yet delivered; watchers, inputs replied to that a run may still drop.
	work     sync.WaitGroup
	watchers sync.WaitGroup
}

type steerLane struct {
	jobs []steerJob
}

type steerJob struct {
	result  SteerResult
	deliver SteerDeliverFunc
}

// NewSteerResponder returns a responder that writes replies with generate until ctx ends.
func NewSteerResponder(ctx context.Context, generate SteerReplyFunc, opts SteerResponderOptions) *SteerResponder {
	if ctx == nil {
		ctx = context.Background()
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultSteerReplyTimeout
	}
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = defaultSteerReplyConcurrency
	}
	return &SteerResponder{
		ctx:         ctx,
		generate:    generate,
		logger:      logger,
		timeout:     timeout,
		concurrency: make(chan struct{}, concurrency),
		lanes:       map[runKey]*steerLane{},
	}
}

// Respond replies to the input result tells of, through deliver, in the background. It returns
// ErrNoActiveRun for a result that found no active run, and ErrSteerInputEmpty for one without
// input: such input was not steered, and the caller handles it as before.
func (r *SteerResponder) Respond(result SteerResult, deliver SteerDeliverFunc) error {
	if !result.Found || result.entry == nil {
		result.Abandon()
		return ErrNoActiveRun
	}
	if strings.TrimSpace(result.input) == "" {
		result.Abandon()
		return ErrSteerInputEmpty
	}
	if deliver == nil {
		// No reply will be written: the run takes the input as it came.
		result.Abandon()
		return errSteerResponderMissing
	}
	if r == nil {
		// Without a responder there is no model to write the reply: say so instead.
		r = NewSteerResponder(context.Background(), nil, SteerResponderOptions{})
	}
	key := runKey{runtime: result.entry.Runtime, conversationKey: result.entry.ConversationKey}
	r.mu.Lock()
	lane := r.lanes[key]
	start := lane == nil
	if start {
		lane = &steerLane{}
		r.lanes[key] = lane
	}
	lane.jobs = append(lane.jobs, steerJob{result: result, deliver: deliver})
	r.work.Add(1)
	r.mu.Unlock()
	if start {
		go r.runLane(key, lane)
	}
	return nil
}

// Wait waits until the replies to the inputs given to Respond so far are delivered. A notice of
// input a run drops later comes after it.
func (r *SteerResponder) Wait() {
	if r != nil {
		r.work.Wait()
	}
}

func (r *SteerResponder) runLane(key runKey, lane *steerLane) {
	for {
		r.mu.Lock()
		if len(lane.jobs) == 0 {
			delete(r.lanes, key)
			r.mu.Unlock()
			return
		}
		// Inputs are numbered as they reach the run; answer them in that order.
		sort.SliceStable(lane.jobs, func(i, j int) bool { return lane.jobs[i].result.seq < lane.jobs[j].result.seq })
		job := lane.jobs[0]
		lane.jobs = lane.jobs[1:]
		r.mu.Unlock()
		r.handle(job)
	}
}

func (r *SteerResponder) handle(job steerJob) {
	defer r.work.Done()
	result := job.result
	// Whatever becomes of the reply, the input is settled when this returns: the run never
	// waits for a reply nobody writes.
	defer result.Abandon()
	reply := SteerReply{TaskID: result.TaskID, Input: result.input}
	// pending is what a steer run leaves the input, settled once its reply is delivered.
	var pending *SteerSettlement
	switch {
	case !result.Queued:
		reply.Status, reply.Text = SteerNotQueued, SteerRejectedText(result.Reason)
	case dropped(result.ticket):
		reply.Status, reply.Text = SteerNotApplied, steerNotAppliedText(result.ticket.Outcome())
	default:
		reply, pending = r.write(result)
		outcome := result.ticket.Outcome()
		// A reply that answered or dispatched the input in full holds though the run ended.
		full := pending != nil && pending.Disposition == SteerContinue && reply.Status == SteerReplied
		switch {
		case reply.Status == SteerReplied && dropped(result.ticket) && (!full || outcome == SteerStopped):
			// The run ended while the reply was written: the reply would promise what will not happen.
			reply.Status, reply.Text = SteerNotApplied, steerNotAppliedText(outcome)
		case reply.Status == SteerReplyFailed && outcome == SteerStopped:
			// The stop ended the reply too: it is the stop that is told, not a reply that failed.
			reply.Status, reply.Text, reply.Err = SteerNotApplied, steerNotAppliedText(outcome), nil
		}
	}
	if pending != nil {
		// The run waits for the delivery as it waited for the reply.
		result.handle.begin(r.timeout + steerSettleGrace)
	}
	delivered := r.deliver(job.deliver, reply)
	// handled is set when the reply answered or dispatched the input in full and reached the
	// person: it holds whether or not the run takes the input in.
	handled := r.settle(result, pending, delivered && reply.Status == SteerReplied)
	if !delivered {
		return
	}
	if reply.Status == SteerReplied || reply.Status == SteerReplyFailed {
		if reply.Status == SteerReplied {
			result.control.recordSteerExchange(result.entry, result.input, reply.Text)
		}
		// The run may have dropped the input while the reply was delivered: the watcher then sends
		// the follow-up at once, as its ticket is already done.
		if result.ticket != nil && !handled {
			if outcome := result.ticket.Outcome(); outcome == SteerPending || outcome == SteerDropped {
				r.watchers.Add(1)
				go r.watch(job, reply)
			}
		}
	}
}

// settle settles in-flight input with what its steer run left it, now that the reply's delivery
// is known, and reports whether the reply handled the input in full. Only a reply the person got
// counts: one that was not delivered (the channel refused it, the Console could not store it)
// answered nothing, so the input is left to the running task (SteerApply) with the tools the
// steer run used and no reply.
func (r *SteerResponder) settle(result SteerResult, pending *SteerSettlement, replied bool) (handled bool) {
	if pending == nil {
		return false
	}
	settlement := *pending
	if !replied {
		settlement.Reply, settlement.Disposition = "", SteerApply
	}
	settled := result.handle.Settle(settlement)
	// A reply that settled late (the run took the input as it came) handled nothing for the run.
	return settlement.Disposition == SteerContinue && (settled || result.ticket.Outcome() == SteerDropped)
}

// watch tells the person when a run that got a reply's input drops it, instead of taking it in.
func (r *SteerResponder) watch(job steerJob, replied SteerReply) {
	defer r.watchers.Done()
	select {
	case <-job.result.ticket.Done():
	case <-r.ctx.Done():
		return
	}
	if job.result.ticket.Outcome() != SteerDropped {
		// Taken in; or stopped, which the stop's own reply already tells.
		return
	}
	r.deliver(job.deliver, SteerReply{
		TaskID:   replied.TaskID,
		Input:    replied.Input,
		Text:     steerNotAppliedFollowupText(replied.Input),
		Status:   SteerNotApplied,
		Followup: true,
	})
}

// write writes the reply to queued input. pending is what a steer run leaves input in flight: the
// input is settled with it once the reply is delivered (settle). It is nil when there is nothing
// left to settle: the plain reply, whose input the run takes as it came, and an answer.
func (r *SteerResponder) write(result SteerResult) (reply SteerReply, pending *SteerSettlement) {
	reply = SteerReply{TaskID: result.TaskID, Input: result.input}
	fail := func(err error) SteerReply {
		r.logger.Warn("steer_reply_failed", "task_id", result.TaskID, "answered", result.Answered, "error", err.Error())
		reply.Status, reply.Err, reply.Text = SteerReplyFailed, err, steerReplyFailedText(result.Answered, err)
		return reply
	}
	// The run's own runner writes the reply to an answer, and to input still in flight. Input the
	// run takes as it came (Steer, or in flight past its deadline) gets the plain reply: a steer
	// run with tools would act beside a run that acts on the same words.
	var runner SteerRunner
	if result.entry != nil && (result.Answered || result.handle != nil) {
		runner = result.entry.SteerQueue.steerRunner()
	}
	if runner == nil && r.generate == nil {
		return fail(errSteerReplyUnavailable), nil
	}
	if runner == nil {
		result.Abandon()
	}
	select {
	case r.concurrency <- struct{}{}:
	case <-r.ctx.Done():
		return fail(r.ctx.Err()), nil
	}
	defer func() { <-r.concurrency }()
	ctx, cancel := context.WithTimeout(r.ctx, r.timeout)
	defer cancel()
	req := result.control.steerReplyRequest(result)
	if runner != nil && (result.Answered || result.handle.begin(r.timeout+steerSettleGrace)) {
		run, err := runSteer(ctx, runner, req)
		if !errors.Is(err, ErrSteerRunnerClosed) {
			return r.runSettlement(result, reply, run, err, fail)
		}
	}
	// The plain reply: the run takes the input in as it came.
	result.Abandon()
	if r.generate == nil {
		return fail(errSteerReplyUnavailable), nil
	}
	text, err := generateSteerReply(ctx, r.generate, req)
	if err != nil {
		return fail(err), nil
	}
	// A plain replier is told of no header, but one a model wrote all the same is not shown.
	_, text = ParseSteerDisposition(text)
	text, err = MeaningfulSteerReply(text)
	if err != nil {
		return fail(err), nil
	}
	reply.Status, reply.Text = SteerReplied, text
	return reply, nil
}

// runSettlement turns a steer run's result into the reply and what the input settles with. The
// safe settlement is SteerApply: a run that failed, wrote no usable reply, left the header out or
// tried a tool it may not use leaves the input to the running task.
func (r *SteerResponder) runSettlement(result SteerResult, reply SteerReply, run SteerRunResult, runErr error, fail func(error) SteerReply) (SteerReply, *SteerSettlement) {
	settlement := &SteerSettlement{Tools: run.Tools, Disposition: SteerApply, Replied: true}
	if result.Answered {
		// An answer went to the question, not the queue: there is nothing to settle.
		settlement = nil
	}
	disposition, text := ParseSteerDisposition(run.Text)
	if runErr == nil {
		text, runErr = MeaningfulSteerReply(text)
	}
	if runErr != nil {
		return fail(runErr), settlement
	}
	if run.Blocked {
		disposition = SteerApply
	}
	if settlement != nil {
		settlement.Reply, settlement.Disposition = text, disposition
	}
	reply.Status, reply.Text = SteerReplied, text
	return reply, settlement
}

func runSteer(ctx context.Context, runner SteerRunner, req SteerReplyRequest) (run SteerRunResult, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("steer run panicked: %v", recovered)
		}
	}()
	return runner.RunSteer(ctx, req)
}

func generateSteerReply(ctx context.Context, generate SteerReplyFunc, req SteerReplyRequest) (text string, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("steer reply panicked: %v", recovered)
		}
	}()
	return generate(ctx, req)
}

func (r *SteerResponder) deliver(deliver SteerDeliverFunc, reply SteerReply) bool {
	if r.ctx.Err() != nil {
		r.logger.Info("steer_reply_dropped", "task_id", reply.TaskID, "reason", "runtime closed")
		return false
	}
	ctx, cancel := context.WithTimeout(r.ctx, r.timeout)
	defer cancel()
	if err := deliver(ctx, reply); err != nil {
		r.logger.Warn("steer_reply_deliver_failed", "task_id", reply.TaskID, "status", string(reply.Status), "error", err.Error())
		return false
	}
	return true
}

func dropped(ticket *SteerTicket) bool {
	outcome := ticket.Outcome()
	return outcome == SteerDropped || outcome == SteerStopped
}

var (
	errSteerReplyUnavailable = errors.New("no model is available to write it")
	errSteerResponderMissing = errors.New("steer deliver func is nil")
)

func (c *RunControl) steerReplyRequest(result SteerResult) SteerReplyRequest {
	entry := result.entry
	req := SteerReplyRequest{
		TaskID:   result.TaskID,
		Input:    result.input,
		Answered: result.Answered,
		Question: result.question,
		Applied:  result.ticket.Outcome() == SteerApplied,
	}
	if entry == nil {
		return req
	}
	req.Runtime, req.ConversationKey = entry.Runtime, entry.ConversationKey
	req.Task = entry.Task
	req.Conversation = append([]ConversationLine(nil), entry.Conversation...)
	if !entry.startedAt.IsZero() {
		req.Elapsed = time.Since(entry.startedAt)
	}
	req.Progress = snapshotFor(entry)
	if c != nil {
		c.mu.Lock()
		req.Earlier = append([]SteerExchange(nil), entry.steerLog...)
		c.mu.Unlock()
	}
	return req
}

func (c *RunControl) recordSteerExchange(entry *activeRun, input string, reply string) {
	if c == nil || entry == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry.steerLog = append(entry.steerLog, SteerExchange{Message: input, Reply: reply})
	if len(entry.steerLog) > steerReplyExchangeLimit {
		entry.steerLog = append([]SteerExchange(nil), entry.steerLog[len(entry.steerLog)-steerReplyExchangeLimit:]...)
	}
}
