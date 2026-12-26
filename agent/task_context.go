package agent

import (
	"context"
	"time"

	"github.com/quailyquaily/mistermorph/internal/userwait"
)

type taskTimeoutParentKey struct{}

// WithTaskTimeout sets the execution deadline while retaining the parent's
// cancellation signal for a partial summary after that deadline. Cancel the
// parent to stop both execution and any summary request. Interactive user-wait
// intervals tracked via internal/userwait pause and extend the execution timeout.
func WithTaskTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return userwait.WithActiveTimeout(context.WithValue(parent, taskTimeoutParentKey{}, parent), timeout)
}
