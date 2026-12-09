package runtimecontrol

import (
	"context"
	"testing"
)

// A run that was asked to stop takes no more input: Steer refuses with SteerRejectedStopping,
// AwaitingAnswer reports false, and a button press (Choose) or a typed answer (AnswerText) for the
// question it had open is refused, so the person is not told an answer was taken.
func TestInsight_QuestionAnsweredAfterStop(t *testing.T) {
	control := New()
	lease, err := control.StartLease(context.Background(), 0, ActiveRun{Runtime: "console", ConversationKey: "conv", TaskID: "task-1"})
	if err != nil {
		t.Fatalf("StartLease() error = %v", err)
	}
	defer lease.Finish()

	question, err := lease.OpenQuestion("q-1", []string{"Yes", "No"}, false)
	if err != nil {
		t.Fatalf("OpenQuestion() error = %v", err)
	}
	defer question.Close()

	if !control.Stop("console", "conv", "user stop").Found {
		t.Fatal("Stop() found no run")
	}
	if control.AwaitingAnswer("console", "task-1") {
		t.Fatal("AwaitingAnswer() = true after the stop")
	}
	if steer := control.Steer("console", "conv", "typed after stop"); steer.Answered || steer.Reason != SteerRejectedStopping {
		t.Fatalf("Steer() after the stop = answered %v reason %q, want refused as stopping", steer.Answered, steer.Reason)
	}

	if label, ok := control.Choose("console", "q-1", 0); ok {
		t.Errorf("Choose() after the stop = (%q, true): the stopped run's question took an answer", label)
	}
	if control.AnswerText("console", "q-1", "typed answer") {
		t.Errorf("AnswerText() after the stop = true: the stopped run's question took an answer")
	}
}
