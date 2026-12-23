package runtimecontrol

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// steerRunnerFunc is a SteerRunner of a test.
type steerRunnerFunc func(ctx context.Context, req SteerReplyRequest) (SteerRunResult, error)

func (f steerRunnerFunc) RunSteer(ctx context.Context, req SteerReplyRequest) (SteerRunResult, error) {
	return f(ctx, req)
}

// settlementRun is a task's run with a steer runner bound, whose model calls a test scripts.
type settlementRun struct {
	t         *testing.T
	control   *RunControl
	lease     *RunLease
	responder *SteerResponder
	log       *steerReplyLog
	events    *settlementEvents

	mu    sync.Mutex
	calls []llm.Request
	// onCall is run inside each of the task's model calls, before its answer is given.
	onCall func(call int)
	// answers are the task's model answers, in order; the last repeats.
	answers []string
}

type settlementEvents struct {
	mu     sync.Mutex
	events []agent.Event
}

func (s *settlementEvents) HandleEvent(_ context.Context, event agent.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
}

func (s *settlementEvents) kinds(kind string) []agent.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []agent.Event
	for _, event := range s.events {
		if event.Kind == kind {
			out = append(out, event)
		}
	}
	return out
}

func newSettlementRun(t *testing.T, runner SteerRunner, answers ...string) *settlementRun {
	t.Helper()
	r := &settlementRun{t: t, control: New(), log: &steerReplyLog{}, events: &settlementEvents{}, answers: answers}
	r.lease = startSteerTestLease(t, r.control, ActiveRun{Task: "Write the report", EventSink: r.events})
	if runner != nil {
		t.Cleanup(r.lease.SteerQueue.BindSteerRunner(runner))
	}
	r.responder = NewSteerResponder(context.Background(), func(context.Context, SteerReplyRequest) (string, error) {
		return "Plain reply: the task will take your message in.", nil
	}, SteerResponderOptions{Timeout: 5 * time.Second})
	return r
}

func (r *settlementRun) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	r.mu.Lock()
	r.calls = append(r.calls, req)
	call := len(r.calls)
	onCall := r.onCall
	answer := r.answers[min(call, len(r.answers))-1]
	r.mu.Unlock()
	if onCall != nil {
		onCall(call)
	}
	return llm.Result{Text: answer}, nil
}

func (r *settlementRun) requests() []llm.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]llm.Request(nil), r.calls...)
}

// steer sends a person's message to the run, as a channel does.
func (r *settlementRun) steer(text string) SteerResult {
	r.t.Helper()
	result := r.control.SteerForReply("telegram", "chat:1", text)
	if !result.Found || !result.Queued {
		r.t.Fatalf("SteerForReply(%q) = %+v, want queued", text, result)
	}
	if err := r.responder.Respond(result, r.log.deliver); err != nil {
		r.t.Fatalf("Respond() error = %v", err)
	}
	return result
}

// run runs the task's engine on the lease, as a runtime does.
func (r *settlementRun) run() (*agent.Final, error) {
	engine := agent.New(r, tools.NewRegistry(), agent.Config{MaxSteps: 6}, agent.DefaultPromptSpec())
	ctx := agent.WithEventSinkContext(r.lease.Context, r.events)
	final, _, err := engine.Run(ctx, "Write the report", agent.RunOptions{SteerSource: r.lease.SteerQueue})
	return final, err
}

func requestText(req llm.Request) string {
	var b strings.Builder
	for _, message := range req.Messages {
		b.WriteString(message.Content)
		b.WriteString("\n")
	}
	return b.String()
}

const (
	settlementPlan  = `{"type":"plan","steps":["draft the report"]}`
	settlementFinal = `{"type":"final","output":"The report is written."}`
)

func assertNoSteerHeader(t *testing.T, what string, text string) {
	t.Helper()
	if strings.Contains(text, "MAIN_TASK") {
		t.Fatalf("%s carries the disposition header: %q", what, text)
	}
}

func TestSteerSettlementMidStepWaitsAndTellsWhatTheReplyDid(t *testing.T) {
	started := make(chan struct{})
	runner := steerRunnerFunc(func(_ context.Context, req SteerReplyRequest) (SteerRunResult, error) {
		close(started)
		// The task is past its model call and waits at its next checkpoint by now.
		time.Sleep(150 * time.Millisecond)
		return SteerRunResult{
			Text:  "[MAIN_TASK:APPLY] I read the outline; the task will add the pricing section.",
			Tools: []SteerToolUse{{Name: "read_file", Outcome: "done: outline.md, 40 lines"}, {Name: "work_thread", Outcome: "done: started topic 0193-abc \"Pricing research\""}},
		}, nil
	})
	r := newSettlementRun(t, runner, settlementPlan, settlementFinal)
	r.onCall = func(call int) {
		if call == 1 {
			r.steer("also add a pricing section")
			<-started
		}
	}
	if _, err := r.run(); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	r.responder.Wait()
	requests := r.requests()
	if len(requests) != 2 {
		t.Fatalf("model calls = %d, want 2", len(requests))
	}
	second := requestText(requests[1])
	for _, want := range []string{
		"[[ Runtime Steer ]]", "also add a pricing section",
		"read_file: done: outline.md, 40 lines", `work_thread: done: started topic 0193-abc "Pricing research"`,
		"I read the outline; the task will add the pricing section.", "do not repeat the actions it already completed",
	} {
		if !strings.Contains(second, want) {
			t.Errorf("the step after the checkpoint misses %q:\n%s", want, second)
		}
	}
	assertNoSteerHeader(t, "the task's messages", second)
	replies := r.log.all()
	if len(replies) != 1 || replies[0].Status != SteerReplied || replies[0].Text != "I read the outline; the task will add the pricing section." {
		t.Fatalf("replies = %+v", replies)
	}
}

func TestSteerSettlementFinalWithContinueEndsWithoutAnotherModelCall(t *testing.T) {
	runner := steerRunnerFunc(func(context.Context, SteerReplyRequest) (SteerRunResult, error) {
		time.Sleep(150 * time.Millisecond)
		return SteerRunResult{Text: "[MAIN_TASK:CONTINUE]\nThe deadline in the brief is Friday."}, nil
	})
	r := newSettlementRun(t, runner, settlementFinal)
	var result SteerResult
	r.onCall = func(call int) {
		if call == 1 {
			result = r.steer("when is the deadline again?")
		}
	}
	final, err := r.run()
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if final == nil || final.Output != "The report is written." {
		t.Fatalf("final = %+v, want the answer already given", final)
	}
	r.lease.Finish()
	r.responder.Wait()
	r.responder.watchers.Wait()
	if calls := r.requests(); len(calls) != 1 {
		t.Fatalf("model calls = %d, want 1: an input its steer reply handled starts no step", len(calls))
	}
	if outcome := result.Ticket().Outcome(); outcome != SteerApplied {
		t.Fatalf("ticket outcome = %v, want applied", outcome)
	}
	applied := r.events.kinds(agent.EventKindSteerApplied)
	if len(applied) != 1 || applied[0].Text != "when is the deadline again?" {
		t.Fatalf("steer_applied events = %+v", applied)
	}
	replies := r.log.all()
	if len(replies) != 1 || replies[0].Status != SteerReplied || replies[0].Text != "The deadline in the brief is Friday." {
		t.Fatalf("replies = %+v, want the one reply and no not-applied follow-up", replies)
	}
	// The next steer reply is told of the exchange, without the header.
	r.control.mu.Lock()
	entry := result.entry
	log := append([]SteerExchange(nil), entry.steerLog...)
	r.control.mu.Unlock()
	if len(log) != 1 {
		t.Fatalf("steer log = %+v", log)
	}
	assertNoSteerHeader(t, "the steer log", log[0].Reply)
}

func TestSteerSettlementFinalAppliesWhatTheReplyLeavesToTheTask(t *testing.T) {
	cases := []struct {
		name string
		run  SteerRunResult
		err  error
		// wantReply is the status of the reply the person gets.
		wantReply SteerReplyStatus
		wantNote  []string
	}{
		{
			name:      "apply header",
			run:       SteerRunResult{Text: "[MAIN_TASK:APPLY] Understood, the task will use metric units."},
			wantReply: SteerReplied,
			wantNote:  []string{"use metric units", "Understood, the task will use metric units."},
		},
		{
			name:      "no header",
			run:       SteerRunResult{Text: "Understood, metric units it is."},
			wantReply: SteerReplied,
			wantNote:  []string{"use metric units", "Understood, metric units it is."},
		},
		{
			name:      "blocked tool overrides continue",
			run:       SteerRunResult{Text: "[MAIN_TASK:CONTINUE] Done.", Blocked: true, Tools: []SteerToolUse{{Name: "bash", Blocked: true}}},
			wantReply: SteerReplied,
			wantNote:  []string{"use metric units", "bash: blocked, not run"},
		},
		{
			name:      "failed run keeps the tools it used",
			run:       SteerRunResult{Tools: []SteerToolUse{{Name: "memory_save", Outcome: "done: saved"}}},
			err:       errors.New("upstream error"),
			wantReply: SteerReplyFailed,
			wantNote:  []string{"use metric units", "memory_save: done: saved", "No steer reply reached the user"},
		},
		{
			name:      "reply without words",
			run:       SteerRunResult{Text: "[MAIN_TASK:CONTINUE] 👍"},
			wantReply: SteerReplyFailed,
			wantNote:  []string{"use metric units"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := steerRunnerFunc(func(context.Context, SteerReplyRequest) (SteerRunResult, error) {
				time.Sleep(100 * time.Millisecond)
				return tc.run, tc.err
			})
			r := newSettlementRun(t, runner, settlementFinal, `{"type":"final","output":"The report is written, in metric units."}`)
			var result SteerResult
			r.onCall = func(call int) {
				if call == 1 {
					result = r.steer("use metric units")
				}
			}
			final, err := r.run()
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			r.lease.Finish()
			r.responder.Wait()
			r.responder.watchers.Wait()
			requests := r.requests()
			if len(requests) != 2 {
				t.Fatalf("model calls = %d, want 2: the task acts on the input", len(requests))
			}
			if final == nil || final.Output != "The report is written, in metric units." {
				t.Fatalf("final = %+v", final)
			}
			second := requestText(requests[1])
			if !strings.Contains(second, "The report is written.") || !strings.Contains(second, "[[ Runtime Steer ]]") || strings.Contains(second, "Already Handled") {
				t.Fatalf("the step after the answer is not one that applies the input:\n%s", second)
			}
			for _, want := range tc.wantNote {
				if !strings.Contains(second, want) {
					t.Errorf("the step misses %q:\n%s", want, second)
				}
			}
			assertNoSteerHeader(t, "the task's messages", second)
			if outcome := result.Ticket().Outcome(); outcome != SteerApplied {
				t.Fatalf("ticket outcome = %v, want applied", outcome)
			}
			replies := r.log.all()
			if len(replies) != 1 || replies[0].Status != tc.wantReply {
				t.Fatalf("replies = %+v, want one %s", replies, tc.wantReply)
			}
			assertNoSteerHeader(t, "the reply", replies[0].Text)
		})
	}
}

func TestSteerSettlementStopEndsTheWaitAtOnce(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	runner := steerRunnerFunc(func(context.Context, SteerReplyRequest) (SteerRunResult, error) {
		close(entered)
		<-release
		return SteerRunResult{Text: "[MAIN_TASK:CONTINUE] All good."}, nil
	})
	r := newSettlementRun(t, runner, settlementFinal)
	var result SteerResult
	r.onCall = func(call int) {
		if call == 1 {
			result = r.steer("one more thing")
			<-entered
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = r.run()
	}()
	// The run is at its answer, waiting for the reply being written.
	select {
	case <-done:
		t.Fatal("the run ended under a steer reply being written")
	case <-time.After(200 * time.Millisecond):
	}
	if stopped := r.control.Stop("telegram", "chat:1", "user"); !stopped.Found {
		t.Fatal("Stop() found no run")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a stop did not end the wait for the steer reply")
	}
	if outcome := result.Ticket().Outcome(); outcome != SteerStopped {
		t.Fatalf("ticket outcome = %v, want stopped", outcome)
	}
	close(release)
	r.responder.Wait()
	replies := r.log.all()
	if len(replies) != 1 || replies[0].Status != SteerNotApplied || !strings.Contains(replies[0].Text, "stopped") {
		t.Fatalf("replies = %+v, want the stopped notice", replies)
	}
	if calls := r.requests(); len(calls) != 1 {
		t.Fatalf("model calls = %d, want 1", len(calls))
	}
}

func TestSteerQueueInFlightStateMachine(t *testing.T) {
	t.Run("in flight is not drained until settled", func(t *testing.T) {
		queue := NewSteerQueue(0)
		_, handle, _, err := queue.PushInFlight("first")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := queue.Push("second"); err != nil {
			t.Fatal(err)
		}
		// The settled input behind it keeps its place: nothing is taken out of order.
		if got := queue.Drain(); len(got) != 0 {
			t.Fatalf("Drain() = %#v, want nothing before the first input settles", got)
		}
		if !handle.Settle(SteerSettlement{Reply: "ok", Disposition: SteerContinue, Replied: true}) {
			t.Fatal("Settle() = false")
		}
		if handle.Settle(SteerSettlement{Reply: "again", Replied: true}) || handle.SettleAsIs() {
			t.Fatal("an input settled twice")
		}
		items := queue.DrainSettled(context.Background(), agent.SteerCheckpointStep)
		if len(items) != 2 || items[0].Input != "first" || !items[0].Sidecar || !items[0].Handled || items[0].Reply != "ok" || items[1].Input != "second" || items[1].Sidecar {
			t.Fatalf("DrainSettled() = %+v", items)
		}
	})

	t.Run("fire and forget never blocks", func(t *testing.T) {
		queue := NewSteerQueue(0)
		if _, err := queue.Push("peer answered"); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		items := queue.DrainSettled(context.Background(), agent.SteerCheckpointFinal)
		if len(items) != 1 || items[0].Input != "peer answered" || items[0].Sidecar || items[0].Handled {
			t.Fatalf("DrainSettled() = %+v", items)
		}
		if waited := time.Since(start); waited > 500*time.Millisecond {
			t.Fatalf("DrainSettled() waited %v for settled input", waited)
		}
		control := New()
		lease := startSteerTestLease(t, control, ActiveRun{})
		if result := control.Steer("telegram", "chat:1", "direct"); !result.Queued || result.handle != nil {
			t.Fatalf("Steer() = %+v, want settled input", result)
		}
		if got := lease.SteerQueue.DrainSettled(context.Background(), agent.SteerCheckpointStep); len(got) != 1 || got[0].Sidecar {
			t.Fatalf("DrainSettled() = %+v", got)
		}
	})

	t.Run("no responder: the deadline settles the input as it came", func(t *testing.T) {
		queue := NewSteerQueue(0)
		queue.settleTimeout = 80 * time.Millisecond
		ticket, handle, _, err := queue.PushInFlight("nobody replies")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		items := queue.DrainSettled(context.Background(), agent.SteerCheckpointStep)
		if waited := time.Since(start); waited < 50*time.Millisecond || waited > 2*time.Second {
			t.Fatalf("DrainSettled() waited %v, want about the settle timeout", waited)
		}
		if len(items) != 1 || items[0].Input != "nobody replies" || items[0].Sidecar || items[0].Handled {
			t.Fatalf("DrainSettled() = %+v", items)
		}
		if ticket.Outcome() != SteerApplied || !handle.Settled() {
			t.Fatalf("outcome = %v, settled = %v", ticket.Outcome(), handle.Settled())
		}
	})

	t.Run("a step waits for what was queued, the answer for everything", func(t *testing.T) {
		queue := NewSteerQueue(0)
		_, first, _, _ := queue.PushInFlight("first")
		var second *SteerHandle
		go func() {
			time.Sleep(40 * time.Millisecond)
			_, second, _, _ = queue.PushInFlight("second")
			first.Settle(SteerSettlement{Reply: "one", Replied: true})
			time.Sleep(80 * time.Millisecond)
			second.Settle(SteerSettlement{Reply: "two", Replied: true})
		}()
		if items := queue.DrainSettled(context.Background(), agent.SteerCheckpointStep); len(items) != 1 || items[0].Input != "first" {
			t.Fatalf("step checkpoint = %+v, want only the input queued before it", items)
		}
		if items := queue.DrainSettled(context.Background(), agent.SteerCheckpointFinal); len(items) != 1 || items[0].Reply != "two" {
			t.Fatalf("final checkpoint = %+v, want the second input settled", items)
		}
	})

	t.Run("a canceled run stops waiting, a closing one takes the input as it came", func(t *testing.T) {
		queue := NewSteerQueue(0)
		ticket, handle, _, _ := queue.PushInFlight("late")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		start := time.Now()
		if items := queue.DrainSettled(ctx, agent.SteerCheckpointFinal); len(items) != 0 {
			t.Fatalf("DrainSettled() on a canceled run = %+v", items)
		}
		if ticket.Outcome() != SteerPending {
			t.Fatalf("outcome = %v, want still pending", ticket.Outcome())
		}
		items := queue.DrainSettled(ctx, agent.SteerCheckpointClose)
		if time.Since(start) > time.Second {
			t.Fatal("a canceled run waited")
		}
		if len(items) != 1 || items[0].Input != "late" || items[0].Sidecar || ticket.Outcome() != SteerApplied {
			t.Fatalf("closing drain = %+v, outcome %v", items, ticket.Outcome())
		}
		if handle.Settle(SteerSettlement{Reply: "too late", Replied: true}) {
			t.Fatal("an input the run took was settled again")
		}
		if _, _, _, err := queue.PushInFlight("after close"); !errors.Is(err, ErrSteerQueueClosed) {
			t.Fatalf("PushInFlight() after close error = %v", err)
		}
	})

	t.Run("closing the queue ends the wait", func(t *testing.T) {
		queue := NewSteerQueue(0)
		ticket, _, _, _ := queue.PushInFlight("dropped")
		go func() {
			time.Sleep(40 * time.Millisecond)
			queue.Close()
		}()
		start := time.Now()
		if items := queue.DrainSettled(context.Background(), agent.SteerCheckpointFinal); len(items) != 0 {
			t.Fatalf("DrainSettled() = %+v", items)
		}
		if time.Since(start) > time.Second || ticket.Outcome() != SteerDropped {
			t.Fatalf("waited %v, outcome %v", time.Since(start), ticket.Outcome())
		}
	})
}

func TestSteerResponderSettlesWhateverBecomesOfTheReply(t *testing.T) {
	t.Run("a refused Respond settles the input", func(t *testing.T) {
		control := New()
		lease := startSteerTestLease(t, control, ActiveRun{})
		responder := NewSteerResponder(context.Background(), nil, SteerResponderOptions{})
		result := control.SteerForReply("telegram", "chat:1", "hello there")
		if err := responder.Respond(result, nil); err == nil {
			t.Fatal("Respond() without a deliver func error = nil")
		}
		if items := lease.SteerQueue.Drain(); len(items) != 1 || items[0] != "hello there" {
			t.Fatalf("Drain() = %#v, want the input as it came", items)
		}
	})

	t.Run("a panicking runner settles the input", func(t *testing.T) {
		runner := steerRunnerFunc(func(context.Context, SteerReplyRequest) (SteerRunResult, error) { panic("boom") })
		r := newSettlementRun(t, runner, settlementFinal)
		result := r.steer("hello there")
		r.responder.Wait()
		if !result.handle.Settled() {
			t.Fatal("the input is still in flight")
		}
		items := r.lease.SteerQueue.DrainSettled(context.Background(), agent.SteerCheckpointStep)
		if len(items) != 1 || items[0].Handled || items[0].Reply != "" {
			t.Fatalf("DrainSettled() = %+v, want the input for the task to apply", items)
		}
		if replies := r.log.all(); len(replies) != 1 || replies[0].Status != SteerReplyFailed {
			t.Fatalf("replies = %+v", replies)
		}
	})

	t.Run("a runner whose run ended falls back to the plain reply", func(t *testing.T) {
		runner := steerRunnerFunc(func(context.Context, SteerReplyRequest) (SteerRunResult, error) {
			return SteerRunResult{}, ErrSteerRunnerClosed
		})
		r := newSettlementRun(t, runner, settlementFinal)
		r.steer("hello there")
		r.responder.Wait()
		items := r.lease.SteerQueue.DrainSettled(context.Background(), agent.SteerCheckpointStep)
		if len(items) != 1 || items[0].Sidecar {
			t.Fatalf("DrainSettled() = %+v, want the input as it came", items)
		}
		if replies := r.log.all(); len(replies) != 1 || replies[0].Status != SteerReplied || !strings.HasPrefix(replies[0].Text, "Plain reply") {
			t.Fatalf("replies = %+v", replies)
		}
	})

	t.Run("no runner: the input settles before the plain reply is written", func(t *testing.T) {
		control := New()
		lease := startSteerTestLease(t, control, ActiveRun{})
		release := make(chan struct{})
		responder := NewSteerResponder(context.Background(), func(context.Context, SteerReplyRequest) (string, error) {
			<-release
			return "[MAIN_TASK:CONTINUE] Noted, the task will take it in.", nil
		}, SteerResponderOptions{})
		log := &steerReplyLog{}
		result := control.SteerForReply("telegram", "chat:1", "hello there")
		if err := responder.Respond(result, log.deliver); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		items := lease.SteerQueue.DrainSettled(context.Background(), agent.SteerCheckpointStep)
		if len(items) != 1 || items[0].Sidecar || time.Since(start) > 2*time.Second {
			t.Fatalf("DrainSettled() = %+v after %v, want the input at once", items, time.Since(start))
		}
		close(release)
		responder.Wait()
		replies := log.all()
		if len(replies) != 1 || replies[0].Text != "Noted, the task will take it in." {
			t.Fatalf("replies = %+v", replies)
		}
	})

	t.Run("an answer to the task's question goes to the question, its reply through the runner", func(t *testing.T) {
		var got SteerReplyRequest
		runner := steerRunnerFunc(func(_ context.Context, req SteerReplyRequest) (SteerRunResult, error) {
			got = req
			return SteerRunResult{Text: "[MAIN_TASK:CONTINUE] Got it: Oslo. The task goes on with that."}, nil
		})
		r := newSettlementRun(t, runner, settlementFinal)
		question, err := r.lease.OpenQuestionText("q1", "Which city?", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		defer question.Close()
		result := r.control.SteerForReply("telegram", "chat:1", "Oslo")
		if !result.Answered || result.Ticket() != nil || result.handle != nil {
			t.Fatalf("SteerForReply() = %+v, want an answer outside the queue", result)
		}
		if err := r.responder.Respond(result, r.log.deliver); err != nil {
			t.Fatal(err)
		}
		r.responder.Wait()
		if answer, err := question.Wait(context.Background()); err != nil || answer.Text != "Oslo" {
			t.Fatalf("answer = %+v, %v", answer, err)
		}
		if r.lease.SteerQueue.Len() != 0 {
			t.Fatal("an answer entered the steer queue")
		}
		if !got.Answered || got.Question != "Which city?" {
			t.Fatalf("runner request = %+v", got)
		}
		if replies := r.log.all(); len(replies) != 1 || replies[0].Text != "Got it: Oslo. The task goes on with that." {
			t.Fatalf("replies = %+v", replies)
		}
	})
}

func TestParseSteerDisposition(t *testing.T) {
	cases := []struct {
		in   string
		want SteerDisposition
		text string
	}{
		{"[MAIN_TASK:CONTINUE] It is Friday.", SteerContinue, "It is Friday."},
		{"  [main_task: continue]\nIt is Friday.", SteerContinue, "It is Friday."},
		{"[MAIN_TASK:APPLY] I'll switch to metric.", SteerApply, "I'll switch to metric."},
		{"It is Friday.", SteerApply, "It is Friday."},
		{"It is Friday. [MAIN_TASK:CONTINUE]", SteerApply, "It is Friday."},
		{"[MAIN_TASK:WHATEVER] hm", SteerApply, "hm"},
		{"[MAIN_TASK:CONTINUE]", SteerContinue, ""},
	}
	for _, tc := range cases {
		got, text := ParseSteerDisposition(tc.in)
		if got != tc.want || text != tc.text {
			t.Errorf("ParseSteerDisposition(%q) = %v, %q; want %v, %q", tc.in, got, text, tc.want, tc.text)
		}
	}
}

func TestSteerRunNotesTellTheTaskStateAndTheRole(t *testing.T) {
	notes := SteerRunNotes(SteerReplyRequest{
		Task:     "Write the report",
		Progress: "Step 2 of 3: drafting",
		Elapsed:  90 * time.Second,
		Earlier:  []SteerExchange{{Message: "use metric", Reply: "Will do."}},
		Input:    "when is the deadline?",
	}, SteerRunTools{Allowed: []string{"read_file", "work_thread"}, WorkThread: true})
	if len(notes) != 2 {
		t.Fatalf("notes = %d, want the state and the role", len(notes))
	}
	for _, want := range []string{"Write the report", "Step 2 of 3: drafting", "1m30s", "use metric", "Will do."} {
		if !strings.Contains(notes[0], want) {
			t.Errorf("state note misses %q:\n%s", want, notes[0])
		}
	}
	for _, want := range []string{SteerHeaderContinue, SteerHeaderApply, "read_file, work_thread", "language of the user's message", "Never say that file edits", "separate work_thread"} {
		if !strings.Contains(notes[1], want) {
			t.Errorf("role note misses %q:\n%s", want, notes[1])
		}
	}
	if strings.Contains(notes[0], "when is the deadline?") || strings.Contains(notes[1], "when is the deadline?") {
		t.Fatal("the steered input belongs to the current message, not the notes")
	}
	answered := SteerRunNotes(SteerReplyRequest{Answered: true, Question: "Which city?", Input: "Oslo"}, SteerRunTools{})
	if !strings.Contains(answered[0], "Which city?") || !strings.Contains(answered[1], "answer to the question") || strings.Contains(answered[1], "work_thread") {
		t.Fatalf("notes for an answer = %q", answered)
	}
}
