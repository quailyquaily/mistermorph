// Package userwait tracks wall-clock intervals spent waiting on interactive human input
// and provides context deadlines that count only active (non-waiting) execution time.
package userwait

import (
	"context"
	"sync"
	"time"
)

type trackerContextKey struct{}

// Tracker counts overlapping interactive user-wait intervals on a shared clock.
// All methods are safe for concurrent use by multiple goroutines.
type Tracker struct {
	now func() time.Time

	mu          sync.Mutex
	active      int
	waitStart   time.Time
	accumulated time.Duration
	notify      chan struct{}
}

// NewTracker constructs a Tracker backed by time.Now.
func NewTracker() *Tracker {
	return &Tracker{now: time.Now}
}

func newTrackerWithClock(now func() time.Time) *Tracker {
	if now == nil {
		now = time.Now
	}
	return &Tracker{now: now}
}

// WithTracker attaches t to ctx (creating a new Tracker if t is nil).
func WithTracker(ctx context.Context, t *Tracker) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if t == nil {
		t = NewTracker()
	}
	return context.WithValue(ctx, trackerContextKey{}, t)
}

// TrackerFromContext returns the Tracker stored on ctx, or nil if none is present.
func TrackerFromContext(ctx context.Context) *Tracker {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(trackerContextKey{}).(*Tracker)
	return t
}

// Begin starts a user-wait interval on the Tracker carried by ctx and returns an
// idempotent end function suitable for `defer userwait.Begin(ctx)()`.
// If ctx carries no Tracker, Begin returns a no-op function.
func Begin(ctx context.Context) (end func()) {
	return TrackerFromContext(ctx).BeginWait()
}

// BeginWait increments the active wait reference count and returns an idempotent
// sync.Once-protected function that decrements it and records elapsed wait time
// when the count returns to zero.
func (t *Tracker) BeginWait() (end func()) {
	if t == nil {
		return func() {}
	}
	t.mu.Lock()
	if t.active == 0 {
		t.waitStart = t.now()
		t.broadcastLocked()
	}
	t.active++
	t.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			t.active--
			if t.active == 0 {
				if elapsed := t.now().Sub(t.waitStart); elapsed > 0 {
					t.accumulated += elapsed
				}
				t.waitStart = time.Time{}
				t.broadcastLocked()
			}
			t.mu.Unlock()
		})
	}
}

// Waiting reports whether at least one user-wait interval is currently active.
func (t *Tracker) Waiting() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.active > 0
}

// WaitDuration returns the total wall-clock time spent waiting on user input so far,
// including any wait interval currently in progress.
func (t *Tracker) WaitDuration() time.Duration {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.totalWaitLocked()
}

func (t *Tracker) totalWaitLocked() time.Duration {
	total := t.accumulated
	if t.active > 0 {
		if current := t.now().Sub(t.waitStart); current > 0 {
			total += current
		}
	}
	return total
}

func (t *Tracker) state() (waiting bool, totalWait time.Duration, changed <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.notify == nil {
		t.notify = make(chan struct{})
	}
	return t.active > 0, t.totalWaitLocked(), t.notify
}

func (t *Tracker) broadcastLocked() {
	if t.notify != nil {
		close(t.notify)
		t.notify = nil
	}
}

// WithActiveTimeout returns a derived context that expires with context.DeadlineExceeded
// after timeout of active (non-waiting) time has elapsed.
//
// Any user-wait duration accrued while armed extends and re-arms the timer; firing is paused
// while Tracker.Waiting() is true; cancellation of parent propagates immediately even while waiting.
// If parent does not already carry a Tracker, WithActiveTimeout attaches a new one to the returned context.
func WithActiveTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	tracker := TrackerFromContext(parent)
	if tracker == nil {
		tracker = NewTracker()
		parent = WithTracker(parent, tracker)
	}

	now := tracker.now()
	waiting, baseWait, _ := tracker.state()

	c := &activeTimeoutCtx{
		parent:    parent,
		tracker:   tracker,
		createdAt: now,
		baseWait:  baseWait,
		timeout:   timeout,
		done:      make(chan struct{}),
	}

	if err := parent.Err(); err != nil {
		c.finish(err)
		return c, func() {}
	}
	if timeout <= 0 && !waiting {
		c.finish(context.DeadlineExceeded)
		return c, func() {}
	}

	c.mu.Lock()
	c.stopParent = context.AfterFunc(parent, func() {
		c.finish(parent.Err())
	})
	c.mu.Unlock()
	go c.watch()

	return c, func() {
		c.finish(context.Canceled)
	}
}

type activeTimeoutCtx struct {
	parent    context.Context
	tracker   *Tracker
	createdAt time.Time
	baseWait  time.Duration
	timeout   time.Duration

	mu             sync.Mutex
	done           chan struct{}
	err            error
	frozenDeadline time.Time
	hasFrozen      bool
	stopParent     func() bool
}

func (c *activeTimeoutCtx) Deadline() (time.Time, bool) {
	c.mu.Lock()
	if c.hasFrozen {
		dl := c.frozenDeadline
		c.mu.Unlock()
		if pDL, ok := c.parent.Deadline(); ok && pDL.Before(dl) {
			return pDL, true
		}
		return dl, true
	}
	c.mu.Unlock()

	waitAccrued := max(time.Duration(0), c.tracker.WaitDuration()-c.baseWait)
	own := c.createdAt.Add(c.timeout + waitAccrued)
	if pDL, ok := c.parent.Deadline(); ok && pDL.Before(own) {
		return pDL, true
	}
	return own, true
}

func (c *activeTimeoutCtx) Done() <-chan struct{} {
	return c.done
}

func (c *activeTimeoutCtx) Err() error {
	c.mu.Lock()
	err := c.err
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if pErr := c.parent.Err(); pErr != nil {
		c.finish(pErr)
		return pErr
	}
	return nil
}

func (c *activeTimeoutCtx) Value(key any) any {
	if key == (trackerContextKey{}) {
		return c.tracker
	}
	return c.parent.Value(key)
}

func (c *activeTimeoutCtx) finish(err error) {
	if err == nil {
		err = context.Canceled
	}
	var stop func() bool
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	waitAccrued := max(time.Duration(0), c.tracker.WaitDuration()-c.baseWait)
	c.frozenDeadline = c.createdAt.Add(c.timeout + waitAccrued)
	c.hasFrozen = true
	stop = c.stopParent
	c.stopParent = nil
	close(c.done)
	c.mu.Unlock()

	if stop != nil {
		stop()
	}
}

func (c *activeTimeoutCtx) watch() {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		waiting, totalWait, changed := c.tracker.state()
		if waiting {
			select {
			case <-c.done:
				return
			case <-c.parent.Done():
				c.finish(c.parent.Err())
				return
			case <-changed:
				continue
			}
		}

		waitAccrued := max(time.Duration(0), totalWait-c.baseWait)
		wallElapsed := max(time.Duration(0), c.tracker.now().Sub(c.createdAt))
		activeElapsed := wallElapsed - waitAccrued
		remaining := c.timeout - activeElapsed
		if remaining <= 0 {
			if c.tracker.Waiting() {
				continue
			}
			c.finish(context.DeadlineExceeded)
			return
		}

		if timer == nil {
			timer = time.NewTimer(remaining)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(remaining)
		}

		select {
		case <-c.done:
			return
		case <-c.parent.Done():
			c.finish(c.parent.Err())
			return
		case <-changed:
			continue
		case <-timer.C:
			continue
		}
	}
}
