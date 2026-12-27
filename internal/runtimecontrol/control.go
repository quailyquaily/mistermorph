package runtimecontrol

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/userwait"
)

var ErrStoppedByUser = errors.New("stopped by user")

// steerSeq numbers steered inputs in the order they reach their runs, across run controls, so
// replies keep that order even when a conversation's run moves to another control.
var steerSeq atomic.Uint64

const (
	FeedbackNoActiveRun = "🤔"
	FeedbackStopped     = "👌"
)

// Why input steered into an active run was not queued (SteerResult.Reason).
const (
	SteerRejectedFinishing = "finishing"
	SteerRejectedStopping  = "stopping"
	SteerRejectedFull      = "full"
)

type ActiveRun struct {
	Runtime         string
	ConversationKey string
	TopicID         string
	TaskID          string
	RunID           string
	Cancel          context.CancelCauseFunc
	Snapshot        func() string
	SteerQueue      *SteerQueue
	EventSink       agent.EventSink
	// Task is the request the run works on; Conversation is the conversation before it. Replies
	// to steered input are written with both.
	Task         string
	Conversation []ConversationLine
	// Children keeps the steer queues of the children the run starts with spawn (SteerChild); the
	// run's context must carry it (agent.WithChildSteerHub). Start makes one when nil; StartLease
	// puts it in the lease's context.
	Children *ChildSteering
}

type StopResult struct {
	Found    bool   `json:"found"`
	Progress string `json:"progress,omitempty"`
}

type SteerResult struct {
	Found  bool `json:"found"`
	Queued bool `json:"queued"`
	// Answered is set when the input answered the question the run was waiting on instead of
	// steering it; Queued is set too.
	Answered bool   `json:"answered,omitempty"`
	TaskID   string `json:"task_id,omitempty"`
	// Reason says why found input was not queued: SteerRejectedFinishing, Stopping or Full.
	Reason string `json:"reason,omitempty"`

	// What a SteerResponder needs to reply to the input.
	control *RunControl
	entry   *activeRun
	input   string
	seq     uint64
	ticket  *SteerTicket
	// handle settles input queued in flight (SteerForReply); nil for input queued settled.
	handle   *SteerHandle
	question string
}

// Input is the steered input, trimmed.
func (r SteerResult) Input() string {
	return r.input
}

// Ticket follows a queued input; it is nil for an answer and for input that was not queued.
func (r SteerResult) Ticket() *SteerTicket {
	return r.ticket
}

// Abandon settles input queued by SteerForReply that no reply will be written for after all: the
// run takes it in as it came. It does nothing for input already settled.
func (r SteerResult) Abandon() {
	r.handle.SettleAsIs()
}

type RunControl struct {
	mu     sync.Mutex
	active map[runKey]*activeRun
}

type runKey struct {
	runtime         string
	conversationKey string
}

type activeRun struct {
	Runtime         string
	ConversationKey string
	TopicID         string
	TaskID          string
	RunID           string
	Cancel          context.CancelCauseFunc
	Snapshot        func() string
	SteerQueue      *SteerQueue
	EventSink       agent.EventSink
	Task            string
	Conversation    []ConversationLine
	Children        *ChildSteering
	startedAt       time.Time

	// steerLog keeps the replies given to inputs steered into the run.
	steerLog []SteerExchange

	stopRequested bool
	stopReason    string
	// questions are the questions the run waits on an answer to, in open order.
	questions []*openQuestion
}

type RunLease struct {
	Context    context.Context
	SteerQueue *SteerQueue
	// Children keeps the steer queues of the run's children; Context carries it.
	Children *ChildSteering

	control         *RunControl
	runtime         string
	conversationKey string
	taskID          string
	stopCtx         context.Context
	stopCancel      context.CancelCauseFunc
	timeoutCancel   context.CancelFunc
	finished        bool
}

func New() *RunControl {
	return &RunControl{
		active: map[runKey]*activeRun{},
	}
}

func (c *RunControl) StartLease(parent context.Context, timeout time.Duration, run ActiveRun) (*RunLease, error) {
	if parent == nil {
		parent = context.Background()
	}
	stopCtx, stopCancel := context.WithCancelCause(parent)
	runCtx := stopCtx
	timeoutCancel := context.CancelFunc(func() {})
	if timeout > 0 {
		runCtx, timeoutCancel = agent.WithTaskTimeout(stopCtx, timeout)
	} else if userwait.TrackerFromContext(runCtx) == nil {
		runCtx = userwait.WithTracker(runCtx, nil)
	}
	queue := run.SteerQueue
	if queue == nil {
		queue = NewSteerQueue(0)
	}
	if run.Children == nil {
		run.Children = NewChildSteering()
	}
	run.Cancel = stopCancel
	run.SteerQueue = queue
	if err := c.Start(run); err != nil {
		timeoutCancel()
		stopCancel(nil)
		return nil, err
	}
	return &RunLease{
		Context:         agent.WithChildSteerHub(runCtx, run.Children),
		SteerQueue:      queue,
		Children:        run.Children,
		control:         c,
		runtime:         strings.TrimSpace(run.Runtime),
		conversationKey: strings.TrimSpace(run.ConversationKey),
		taskID:          strings.TrimSpace(run.TaskID),
		stopCtx:         stopCtx,
		stopCancel:      stopCancel,
		timeoutCancel:   timeoutCancel,
	}, nil
}

func (l *RunLease) UserStopped() bool {
	if l == nil {
		return false
	}
	if l.stopCtx != nil && errors.Is(context.Cause(l.stopCtx), ErrStoppedByUser) {
		return true
	}
	return errors.Is(context.Cause(l.Context), ErrStoppedByUser)
}

func (l *RunLease) Finish() bool {
	if l == nil || l.finished {
		return false
	}
	l.finished = true
	if l.timeoutCancel != nil {
		l.timeoutCancel()
	}
	if l.stopCancel != nil {
		l.stopCancel(nil)
	}
	if l.control == nil {
		return false
	}
	return l.control.Finish(l.runtime, l.conversationKey, l.taskID)
}

func (c *RunControl) Start(run ActiveRun) error {
	if c == nil {
		return fmt.Errorf("run control is nil")
	}
	key, err := keyFrom(run.Runtime, run.ConversationKey)
	if err != nil {
		return err
	}
	taskID := strings.TrimSpace(run.TaskID)
	if taskID == "" {
		return fmt.Errorf("task id is required")
	}
	entry := &activeRun{
		Runtime:         key.runtime,
		ConversationKey: key.conversationKey,
		TopicID:         strings.TrimSpace(run.TopicID),
		TaskID:          taskID,
		RunID:           strings.TrimSpace(run.RunID),
		Cancel:          run.Cancel,
		Snapshot:        run.Snapshot,
		SteerQueue:      run.SteerQueue,
		EventSink:       run.EventSink,
		Task:            strings.TrimSpace(run.Task),
		Conversation:    append([]ConversationLine(nil), run.Conversation...),
		Children:        run.Children,
		startedAt:       time.Now(),
	}
	if entry.SteerQueue == nil {
		entry.SteerQueue = NewSteerQueue(0)
	}
	if entry.Children == nil {
		entry.Children = NewChildSteering()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.active[key]; exists {
		return fmt.Errorf("active run already exists for runtime %q conversation %q", key.runtime, key.conversationKey)
	}
	c.active[key] = entry
	return nil
}

func (c *RunControl) Stop(runtime string, conversationKey string, reason string) StopResult {
	key, err := keyFrom(runtime, conversationKey)
	if c == nil || err != nil {
		return StopResult{}
	}
	return c.stopByKey(key, reason, "")
}

func (c *RunControl) StopTask(runtime string, taskID string, reason string) StopResult {
	runtime = strings.TrimSpace(runtime)
	taskID = strings.TrimSpace(taskID)
	if c == nil || runtime == "" || taskID == "" {
		return StopResult{}
	}

	c.mu.Lock()
	var key runKey
	found := false
	for candidate, entry := range c.active {
		if candidate.runtime == runtime && entry != nil && strings.TrimSpace(entry.TaskID) == taskID {
			key = candidate
			found = true
			break
		}
	}
	c.mu.Unlock()
	if !found {
		return StopResult{}
	}
	return c.stopByKey(key, reason, taskID)
}

func (c *RunControl) Finish(runtime string, conversationKey string, taskID string) bool {
	key, err := keyFrom(runtime, conversationKey)
	if c == nil || err != nil {
		return false
	}
	taskID = strings.TrimSpace(taskID)
	c.mu.Lock()
	entry := c.active[key]
	if entry == nil || strings.TrimSpace(entry.TaskID) != taskID {
		c.mu.Unlock()
		return false
	}
	wasStopped := entry.stopRequested
	if entry.SteerQueue != nil {
		entry.SteerQueue.Close()
	}
	delete(c.active, key)
	c.mu.Unlock()

	if wasStopped {
		emitControlEvent(entry, agent.EventKindRunStopped, entry.stopReason, "")
	}
	return true
}

// Steerable reports whether the conversation has a run in progress that Steer would hand an
// input to. It hands nothing over.
func (c *RunControl) Steerable(runtime string, conversationKey string) bool {
	key, err := keyFrom(runtime, conversationKey)
	if c == nil || err != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.active[key]
	return entry != nil && entry.SteerQueue != nil
}

// Steer hands input to the conversation's run, which takes it in as it is at its next checkpoint.
// It is for input nothing replies to (an Agent Link peer's answer, a direct caller): the input is
// queued settled, so the run never waits for it.
func (c *RunControl) Steer(runtime string, conversationKey string, input string) SteerResult {
	return c.steer(runtime, conversationKey, input, false)
}

// SteerForReply hands input to the conversation's run like Steer, for a caller that gives the
// result to a SteerResponder at once. The input is queued in flight, under the queue's lock: the
// run takes it in only once its steer reply has settled it (SteerHandle), with what the reply did.
// The responder settles it whatever happens to the reply; a caller that will not respond calls
// SteerResult.Abandon, and input neither settled nor abandoned settles itself at its deadline.
func (c *RunControl) SteerForReply(runtime string, conversationKey string, input string) SteerResult {
	return c.steer(runtime, conversationKey, input, true)
}

func (c *RunControl) steer(runtime string, conversationKey string, input string, inFlight bool) SteerResult {
	key, err := keyFrom(runtime, conversationKey)
	input = strings.TrimSpace(input)
	if c == nil || err != nil || input == "" {
		return SteerResult{}
	}

	c.mu.Lock()
	entry := c.active[key]
	if entry == nil || entry.SteerQueue == nil {
		c.mu.Unlock()
		return SteerResult{}
	}
	result := SteerResult{
		Found:   true,
		TaskID:  strings.TrimSpace(entry.TaskID),
		control: c,
		entry:   entry,
		input:   input,
		seq:     steerSeq.Add(1),
	}
	if len(entry.questions) == 1 && !entry.questions[0].choicesOnly && !entry.stopRequested {
		result.question = entry.questions[0].prompt
		answerLocked(entry, 0, Answer{Text: input, Option: -1})
		c.mu.Unlock()
		result.Queued, result.Answered = true, true
		return result
	}
	if entry.stopRequested {
		c.mu.Unlock()
		result.Reason = SteerRejectedStopping
		return result
	}
	ticket, handle, _, pushErr := entry.SteerQueue.push(input, inFlight)
	if pushErr != nil {
		c.mu.Unlock()
		result.Reason = SteerRejectedFinishing
		if errors.Is(pushErr, ErrSteerQueueFull) {
			result.Reason = SteerRejectedFull
		}
		return result
	}
	c.mu.Unlock()
	emitControlEvent(entry, agent.EventKindSteerQueued, "", input)
	result.Queued, result.ticket, result.handle = true, ticket, handle
	return result
}

func (c *RunControl) stopByKey(key runKey, reason string, expectedTaskID string) StopResult {
	reason = strings.TrimSpace(reason)
	expectedTaskID = strings.TrimSpace(expectedTaskID)
	c.mu.Lock()
	entry := c.active[key]
	if entry == nil || (expectedTaskID != "" && strings.TrimSpace(entry.TaskID) != expectedTaskID) {
		c.mu.Unlock()
		return StopResult{}
	}
	shouldCancel := !entry.stopRequested
	if shouldCancel {
		entry.stopRequested = true
		entry.stopReason = reason
		if entry.SteerQueue != nil {
			entry.SteerQueue.closeAs(SteerStopped)
		}
	}
	c.mu.Unlock()

	if shouldCancel {
		emitControlEvent(entry, agent.EventKindRunStopRequested, reason, "")
		if entry.Cancel != nil {
			entry.Cancel(ErrStoppedByUser)
		}
	}
	return StopResult{
		Found:    true,
		Progress: snapshotFor(entry),
	}
}

func keyFrom(runtime string, conversationKey string) (runKey, error) {
	key := runKey{
		runtime:         strings.TrimSpace(runtime),
		conversationKey: strings.TrimSpace(conversationKey),
	}
	if key.runtime == "" {
		return runKey{}, fmt.Errorf("runtime is required")
	}
	if key.conversationKey == "" {
		return runKey{}, fmt.Errorf("conversation key is required")
	}
	return key, nil
}

func snapshotFor(entry *activeRun) string {
	if entry == nil || entry.Snapshot == nil {
		return ""
	}
	return strings.TrimSpace(entry.Snapshot())
}

func emitControlEvent(entry *activeRun, kind string, reason string, text string) {
	if entry == nil || entry.EventSink == nil {
		return
	}
	agent.EmitEvent(context.Background(), entry.EventSink, agent.Event{
		Kind:            kind,
		RunID:           entry.RunID,
		TaskID:          entry.TaskID,
		ConversationKey: entry.ConversationKey,
		TopicID:         entry.TopicID,
		Reason:          strings.TrimSpace(reason),
		Text:            strings.TrimSpace(text),
	})
}

func StopFeedback(found bool) string {
	if !found {
		return FeedbackNoActiveRun
	}
	return FeedbackStopped
}
