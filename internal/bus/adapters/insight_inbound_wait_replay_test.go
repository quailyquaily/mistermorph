package adapters

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/contacts"
	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
)

// PublishValidatedInboundAndWait returns its context's error when the context ends while the
// handler runs (the transport's deadline, a dropped webhook request, a stop), but the message is on
// the bus and its handler runs to the end. The rule: when that handler succeeds the message is
// recorded as seen all the same, so the transport's replay of it is dropped. A handler that fails
// leaves no record, and the replay is handled.
func TestInsight_InboundWaitGivesUpThenReplayRunsTwice(t *testing.T) {
	store := contacts.NewStore(filepath.Join(t.TempDir(), "contacts"))
	if err := store.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() error = %v", err)
	}
	b, err := busruntime.NewInproc(busruntime.InprocOptions{MaxInFlight: 8, Logger: newTestLogger()})
	if err != nil {
		t.Fatalf("NewInproc() error = %v", err)
	}
	defer b.Close()

	var handled atomic.Int32
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	if err := b.Subscribe(busruntime.TopicChatMessage, func(context.Context, busruntime.BusMessage) error {
		started <- struct{}{}
		<-release // the handler is slow: it records a task, asks a model, waits for a queue
		handled.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	flow, err := NewInboundFlow(InboundFlowOptions{Bus: b, Store: store, Channel: "telegram"})
	if err != nil {
		t.Fatalf("NewInboundFlow() error = %v", err)
	}
	msg := validInboundMessage(t)

	// First delivery: the caller stops waiting while the handler runs.
	ctx, cancel := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, err := flow.PublishValidatedInboundAndWait(ctx, "msg-2002", msg)
		firstErr <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler never started")
	}
	cancel()
	if err := <-firstErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("first PublishValidatedInboundAndWait() error = %v, want context.Canceled", err)
	}
	// The handler finishes successfully: the message was accepted.
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for handled.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("first handler run did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}

	for {
		if _, seen, err := store.GetBusInboxRecord(context.Background(), "telegram", "msg-2002"); err != nil {
			t.Fatalf("GetBusInboxRecord() error = %v", err)
		} else if seen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the handler succeeded after its waiter left, and no seen record was written")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// The transport delivers the same platform message again.
	accepted, err := flow.PublishValidatedInboundAndWait(context.Background(), "msg-2002", msg)
	if err != nil {
		t.Fatalf("replay PublishValidatedInboundAndWait() error = %v", err)
	}
	if accepted || handled.Load() != 1 {
		t.Fatalf("replay of a message whose handler already succeeded was accepted=%v and the handler ran %d times; want it deduped and 1 run",
			accepted, handled.Load())
	}
}

// A handler that fails after its waiter left leaves no seen record: the replay is handled.
func TestInsight_InboundWaitGivesUpThenHandlerFailsReplayIsHandled(t *testing.T) {
	store := contacts.NewStore(filepath.Join(t.TempDir(), "contacts"))
	if err := store.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() error = %v", err)
	}
	b, err := busruntime.NewInproc(busruntime.InprocOptions{MaxInFlight: 8, Logger: newTestLogger()})
	if err != nil {
		t.Fatalf("NewInproc() error = %v", err)
	}
	defer b.Close()

	var runs atomic.Int32
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	finished := make(chan struct{}, 4)
	if err := b.Subscribe(busruntime.TopicChatMessage, func(context.Context, busruntime.BusMessage) error {
		defer func() { finished <- struct{}{} }()
		if runs.Add(1) == 1 {
			started <- struct{}{}
			<-release
			return errors.New("handoff failed")
		}
		return nil
	}); err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	flow, err := NewInboundFlow(InboundFlowOptions{Bus: b, Store: store, Channel: "telegram"})
	if err != nil {
		t.Fatalf("NewInboundFlow() error = %v", err)
	}
	msg := validInboundMessage(t)

	ctx, cancel := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, err := flow.PublishValidatedInboundAndWait(ctx, "msg-2002", msg)
		firstErr <- err
	}()
	<-started
	cancel()
	if err := <-firstErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("first PublishValidatedInboundAndWait() error = %v, want context.Canceled", err)
	}
	close(release)
	<-finished

	accepted, err := flow.PublishValidatedInboundAndWait(context.Background(), "msg-2002", msg)
	if err != nil || !accepted || runs.Load() != 2 {
		t.Fatalf("replay after a failed handler: accepted=%v err=%v runs=%d; want it handled", accepted, err, runs.Load())
	}
}
