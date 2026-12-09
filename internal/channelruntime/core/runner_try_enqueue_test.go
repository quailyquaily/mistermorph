package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TryEnqueue never waits: with the conversation's queue full it refuses at once, and it accepts
// again as soon as the worker has taken a job.
func TestConversationRunnerTryEnqueueRefusesWhenQueueIsFull(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan int, 8)
	release := make(chan struct{})
	runner := NewConversationRunner[string, int](ctx, make(chan struct{}, 1), 2, func(_ context.Context, _ string, job int) {
		started <- job
		<-release
	}, ConversationRunnerOptions[string, int]{})
	defer func() {
		cancel()
		runner.WaitClosed()
	}()
	enqueue := func(job int) error {
		return runner.TryEnqueue("chat", func(uint64) int { return job })
	}

	if err := enqueue(1); err != nil {
		t.Fatalf("TryEnqueue(1) error = %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("job 1 did not start")
	}
	for job := 2; job <= 3; job++ {
		if err := enqueue(job); err != nil {
			t.Fatalf("TryEnqueue(%d) error = %v, want room in a queue of 2", job, err)
		}
	}
	done := make(chan error, 1)
	go func() { done <- enqueue(4) }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrConversationQueueFull) {
			t.Fatalf("TryEnqueue on a full queue = %v, want ErrConversationQueueFull", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("TryEnqueue waited on a full queue")
	}
	// Another conversation is not affected.
	if err := runner.TryEnqueue("other", func(uint64) int { return 9 }); err != nil {
		t.Fatalf("TryEnqueue for another conversation error = %v", err)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if err := enqueue(5); err == nil {
			break
		} else if !errors.Is(err, ErrConversationQueueFull) {
			t.Fatalf("TryEnqueue after the queue drained = %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatal("TryEnqueue still refuses after the worker took its jobs")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestConversationRunnerTryEnqueueRejectsAfterClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	runner := NewConversationRunner[string, int](ctx, make(chan struct{}, 1), 1, func(context.Context, string, int) {}, ConversationRunnerOptions[string, int]{})
	cancel()
	runner.WaitClosed()
	err := runner.TryEnqueue("chat", func(uint64) int { return 1 })
	if err == nil || errors.Is(err, ErrConversationQueueFull) {
		t.Fatalf("TryEnqueue after close = %v, want the runner's close error", err)
	}
	if err := runner.TryEnqueue("chat", nil); err == nil {
		t.Fatal("TryEnqueue(nil builder) error = nil")
	}
}
