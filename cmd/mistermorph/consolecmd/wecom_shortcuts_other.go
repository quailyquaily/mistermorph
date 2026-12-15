//go:build !darwin

package consolecmd

import (
	"context"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
)

const weComMacSupported = false

func validSharePath(string) bool { return false }

func startMacShortcut(context.Context, runtimepaths.Paths, weComShortcut, weComShares) (string, func() error, error) {
	return "", nil, errShortcut
}

func startWeComChrome(context.Context, string) (func() error, error) { return nil, errShortcut }
