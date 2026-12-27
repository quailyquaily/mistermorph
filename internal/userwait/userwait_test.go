package userwait

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestTrackerRefCountSyncOnceAndOverlap(t *testing.T) {
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}
	readNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	tr := newTrackerWithClock(readNow)
	ctx := WithTracker(context.Background(), tr)
	if TrackerFromContext(ctx) != tr {
		t.Fatal("TrackerFromContext did not return attached tracker")
	}
	if tr.Waiting() || tr.WaitDuration() != 0 {
		t.Fatalf("initial state: waiting=%v duration=%v", tr.Waiting(), tr.WaitDuration())
	}

	end1 := Begin(ctx)
	if !tr.Waiting() {
		t.Fatal("expected Waiting() == true after Begin")
	}
	advance(3 * time.Second)
	if got := tr.WaitDuration(); got != 3*time.Second {
		t.Fatalf("in-flight WaitDuration() = %v, want 3s", got)
	}

	// Overlapping second wait must not double-count shared wall-clock time.
	end2 := tr.BeginWait()
	advance(5 * time.Second)
	end1()
	// Calling end1 a second time must be a no-op (sync.Once).
	end1()
	if !tr.Waiting() {
		t.Fatal("expected Waiting() == true while second wait remains open")
	}
	advance(2 * time.Second)
	end2()
	end2()

	if tr.Waiting() {
		t.Fatal("expected Waiting() == false after all waits ended")
	}
	if got := tr.WaitDuration(); got != 10*time.Second {
		t.Fatalf("WaitDuration() = %v, want 10s (3+5+2 without double-counting)", got)
	}

	// Active non-waiting time does not add to WaitDuration.
	advance(30 * time.Second)
	if got := tr.WaitDuration(); got != 10*time.Second {
		t.Fatalf("WaitDuration() after active work = %v, want 10s", got)
	}
}

func TestWithActiveTimeoutExtendsAndPausesWhileWaiting(t *testing.T) {
	tr := NewTracker()
	parent := WithTracker(context.Background(), tr)
	ctx, cancel := WithActiveTimeout(parent, 80*time.Millisecond)
	defer cancel()

	// Burn 25ms of active time, then enter user wait for 120ms (well past original 80ms wall deadline).
	time.Sleep(25 * time.Millisecond)
	endWait := Begin(ctx)
	time.Sleep(120 * time.Millisecond)

	// Must NOT have expired while Waiting() is true!
	select {
	case <-ctx.Done():
		t.Fatalf("context expired while Waiting() was true: %v", ctx.Err())
	default:
	}

	endWait()

	// Right after ending wait, ~55ms of active budget remains; must still be alive immediately.
	select {
	case <-ctx.Done():
		t.Fatalf("context expired immediately upon leaving wait instead of extending by accrued wait: %v", ctx.Err())
	default:
	}

	// Wait for remaining active budget to expire.
	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatalf("ctx.Err() = %v, want DeadlineExceeded", ctx.Err())
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("active timeout did not fire after remaining active budget elapsed")
	}
}

func TestWithActiveTimeoutParentCancelImmediateDuringWait(t *testing.T) {
	customCause := errors.New("stopped by user")
	parent, cancelParent := context.WithCancelCause(context.Background())
	ctx, cancel := WithActiveTimeout(parent, 10*time.Second)
	defer cancel()

	endWait := Begin(ctx)
	defer endWait()

	cancelParent(customCause)

	select {
	case <-ctx.Done():
	case <-time.After(200 * time.Millisecond):
		t.Fatal("parent cancellation did not propagate immediately while waiting")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("ctx.Err() = %v, want Canceled", ctx.Err())
	}
	if !errors.Is(context.Cause(ctx), customCause) {
		t.Fatalf("context.Cause(ctx) = %v, want %v", context.Cause(ctx), customCause)
	}
}

func TestWithActiveTimeoutConcurrentParentCancelRace(t *testing.T) {
	for range 300 {
		parent, cancelParent := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			cancelParent()
		}()
		ctx, cancel := WithActiveTimeout(parent, time.Second)
		wg.Wait()
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
			cancel()
			t.Fatal("cancelled parent did not propagate to activeTimeoutCtx")
		}
		cancel()
	}
}
