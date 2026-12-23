package runtimecontrol

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
)

// steerWith sends a person's message to the run, with the reply delivered through deliver.
func (r *settlementRun) steerWith(text string, deliver SteerDeliverFunc) SteerResult {
	r.t.Helper()
	result := r.control.SteerForReply("telegram", "chat:1", text)
	if !result.Found || !result.Queued {
		r.t.Fatalf("SteerForReply(%q) = %+v, want queued", text, result)
	}
	if err := r.responder.Respond(result, deliver); err != nil {
		r.t.Fatalf("Respond() error = %v", err)
	}
	return result
}

// A reply counts as given once the person has it. The input is settled after the delivery, so the
// run at its answer waits for it; a CONTINUE reply that could not be delivered (the channel
// refused the post, the Console could not store it) handled nothing: the run takes the input in,
// told what the steer run did and that no answer reached the person.
func TestSteerSettlementFollowsTheReplysDelivery(t *testing.T) {
	continueRunner := steerRunnerFunc(func(context.Context, SteerReplyRequest) (SteerRunResult, error) {
		return SteerRunResult{
			Text:  "[MAIN_TASK:CONTINUE]\nThe deadline in the brief is Friday.",
			Tools: []SteerToolUse{{Name: "read_file", Outcome: "done: brief.md"}},
		}, nil
	})

	t.Run("a delivered CONTINUE reply settles only once it is delivered", func(t *testing.T) {
		r := newSettlementRun(t, continueRunner, settlementFinal)
		var result SteerResult
		var mu sync.Mutex
		var settledAtDelivery, deliveries int
		r.onCall = func(call int) {
			if call != 1 {
				return
			}
			started := make(chan struct{})
			var once sync.Once
			queued := r.steerWith("when is the deadline again?", func(ctx context.Context, reply SteerReply) error {
				once.Do(func() { close(started) })
				// The run is at its answer by now, and waits.
				time.Sleep(200 * time.Millisecond)
				mu.Lock()
				deliveries++
				if result.handle.Settled() {
					settledAtDelivery++
				}
				mu.Unlock()
				return r.log.deliver(ctx, reply)
			})
			mu.Lock()
			result = queued
			mu.Unlock()
			<-started
		}
		final, err := r.run()
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		r.lease.Finish()
		r.responder.Wait()
		r.responder.watchers.Wait()
		mu.Lock()
		defer mu.Unlock()
		if deliveries != 1 || settledAtDelivery != 0 {
			t.Fatalf("deliveries = %d, of which with the input already settled = %d; want 1 and 0", deliveries, settledAtDelivery)
		}
		if calls := r.requests(); len(calls) != 1 || final == nil || final.Output != "The report is written." {
			t.Fatalf("model calls = %d, final = %+v; want the answer given, without another call", len(calls), final)
		}
		if outcome := result.Ticket().Outcome(); outcome != SteerApplied {
			t.Fatalf("ticket outcome = %v, want applied", outcome)
		}
		if replies := r.log.all(); len(replies) != 1 || replies[0].Status != SteerReplied {
			t.Fatalf("replies = %+v, want the one reply and no follow-up", replies)
		}
	})

	t.Run("a CONTINUE reply that was not delivered leaves the input to the task", func(t *testing.T) {
		r := newSettlementRun(t, continueRunner, settlementFinal, `{"type":"final","output":"The report is written. The deadline is Friday."}`)
		var result SteerResult
		var mu sync.Mutex
		var attempts []SteerReply
		r.onCall = func(call int) {
			if call != 1 {
				return
			}
			started := make(chan struct{})
			var once sync.Once
			result = r.steerWith("when is the deadline again?", func(_ context.Context, reply SteerReply) error {
				once.Do(func() { close(started) })
				time.Sleep(150 * time.Millisecond)
				mu.Lock()
				attempts = append(attempts, reply)
				mu.Unlock()
				return errors.New("telegram: sendMessage failed: 502 Bad Gateway")
			})
			<-started
		}
		final, err := r.run()
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		r.lease.Finish()
		r.responder.Wait()
		r.responder.watchers.Wait()
		mu.Lock()
		defer mu.Unlock()
		if len(attempts) != 1 || attempts[0].Status != SteerReplied {
			t.Fatalf("delivery attempts = %+v, want the one reply (and no follow-up to a person who got none)", attempts)
		}
		calls := r.requests()
		if len(calls) != 2 {
			t.Fatalf("model calls = %d, want 2: the task answers the message nobody answered", len(calls))
		}
		if final == nil || final.Output != "The report is written. The deadline is Friday." {
			t.Fatalf("final = %+v, want the task's second answer", final)
		}
		note := calls[1].Messages[len(calls[1].Messages)-1].Content
		for _, want := range []string{"[[ Runtime Steer ]]", "when is the deadline again?", "read_file: done: brief.md", "no answer of it reached the user", "No steer reply reached the user"} {
			if !strings.Contains(note, want) {
				t.Errorf("the task's steer note misses %q:\n%s", want, note)
			}
		}
		for _, unwanted := range []string{"Already Handled", "already answered the user", "The deadline in the brief is Friday.", "MAIN_TASK"} {
			if strings.Contains(note, unwanted) {
				t.Errorf("the task's steer note carries %q:\n%s", unwanted, note)
			}
		}
		if outcome := result.Ticket().Outcome(); outcome != SteerApplied {
			t.Fatalf("ticket outcome = %v, want applied", outcome)
		}
		for _, event := range r.events.kinds(agent.EventKindSteerApplied) {
			if _, handled := event.Args["handled_by_steer_reply"]; handled {
				t.Fatalf("steer_applied event = %+v: the input is told as handled by a reply nobody got", event)
			}
		}
		// A reply nobody got is not part of the exchange the next steer reply is told of.
		r.control.mu.Lock()
		logged := len(result.entry.steerLog)
		r.control.mu.Unlock()
		if logged != 0 {
			t.Fatalf("steer log has %d exchanges, want none", logged)
		}
	})

	t.Run("mid-run, an undelivered reply's tools are told and the input applied", func(t *testing.T) {
		r := newSettlementRun(t, continueRunner, settlementPlan, settlementFinal)
		r.onCall = func(call int) {
			if call == 1 {
				r.steerWith("when is the deadline again?", func(context.Context, SteerReply) error {
					return errors.New("console: the reply could not be stored")
				})
			}
		}
		if _, err := r.run(); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		r.lease.Finish()
		r.responder.Wait()
		calls := r.requests()
		if len(calls) != 2 {
			t.Fatalf("model calls = %d, want 2", len(calls))
		}
		text := requestText(calls[1])
		for _, want := range []string{"[[ Runtime Steer ]]", "read_file: done: brief.md", "No steer reply reached the user"} {
			if !strings.Contains(text, want) {
				t.Errorf("the task's second request misses %q", want)
			}
		}
		if strings.Contains(text, "Already Handled") {
			t.Fatal("the input is told as handled by a reply nobody got")
		}
	})
}

// A stop ends the steer run too, which then returns an error. The person is told of the stop, not
// that a reply failed and the task will take the message in at its next step.
func TestSteerStopOfARunWhoseSteerRunFailsTellsTheStop(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	runner := steerRunnerFunc(func(context.Context, SteerReplyRequest) (SteerRunResult, error) {
		close(entered)
		<-release
		// What taskruntime's runner returns for a steer run its task's end canceled.
		return SteerRunResult{Tools: []SteerToolUse{{Name: "read_file", Outcome: "done"}}}, context.Canceled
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
	close(release)
	r.responder.Wait()
	r.responder.watchers.Wait()
	if outcome := result.Ticket().Outcome(); outcome != SteerStopped {
		t.Fatalf("ticket outcome = %v, want stopped", outcome)
	}
	replies := r.log.all()
	if len(replies) != 1 || replies[0].Status != SteerNotApplied || !strings.Contains(replies[0].Text, "stopped") || replies[0].Err != nil {
		t.Fatalf("replies = %+v, want the stopped notice alone", replies)
	}
	if strings.Contains(replies[0].Text, "next step") || strings.Contains(replies[0].Text, "could not write") {
		t.Fatalf("reply = %q: it promises what a stopped task will not do", replies[0].Text)
	}
}
