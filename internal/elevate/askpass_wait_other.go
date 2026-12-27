//go:build !linux && !darwin

package elevate

import (
	"context"
	"time"
)

// AskpassWait is a no-op stub on platforms that do not elevate through sudo.
type AskpassWait struct{}

func WrapAskpassEnv(_ context.Context, env []string, _ time.Time) (*AskpassWait, []string, error) {
	return nil, env, nil
}

func (w *AskpassWait) End() {}
