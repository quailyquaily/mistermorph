//go:build unix

package tui

import (
	"context"

	"golang.org/x/sys/unix"
)

func enableOutput(int) (func(), error) { return func() {}, nil }

func waitInput(ctx context.Context, fd int) error {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for ctx.Err() == nil {
		n, err := unix.Poll(fds, 100)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n > 0 {
			return err
		}
	}
	return ctx.Err()
}
