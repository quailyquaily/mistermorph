//go:build darwin || linux

package coderusage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
	"golang.org/x/sys/unix"
)

const grokDashboardTimeout = 12 * time.Second

// Grok 1.0.104 documents /usage in the dashboard dispatch box. Unlike an interactive coding
// session, the dashboard's modal has only the account allowance, with no active session.
func readGrokDashboardUsage(ctx context.Context, command string, env []string) (Quota, error) {
	ctx, cancel := context.WithTimeout(ctx, grokDashboardTimeout)
	defer cancel()
	dir, err := os.MkdirTemp("", "morph-grok-")
	if err != nil {
		return Quota{}, fmt.Errorf("grok usage: create private terminal directory: %w", err)
	}
	defer os.RemoveAll(dir)

	// The socket is private even if the user's Grok config enables a shared leader. No
	// initial prompt, session ID, resume, or workspace is passed. Do not answer trust,
	// sign-in, or other onboarding dialogs. UTC makes the CLI's yearless reset unambiguous.
	cmd := exec.Command(command, "--no-memory", "--leader-socket", filepath.Join(dir, "leader.sock"), "dashboard")
	cmd.Env = env
	cmd.Env = append(cmd.Environ(), "TERM=xterm-256color", "TZ=UTC")
	for _, entry := range cmd.Env {
		if key, value, ok := strings.Cut(entry, "="); ok && key == "HOME" {
			cmd.Dir = value
		}
	}
	if !filepath.IsAbs(cmd.Dir) {
		return Quota{}, ErrGrokNoUsageHere
	}
	if ctx.Err() != nil {
		return Quota{}, ctx.Err()
	}
	const cols, rows = 112, 36
	pt, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return Quota{}, fmt.Errorf("grok usage: open private terminal: %w", err)
	}
	defer func() {
		// StartWithSize creates its own session/process group. Do not signal any existing
		// Grok (or this Console); reap this child on success, timeout and cancellation.
		_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		_ = pt.Close()
		_ = cmd.Wait()
	}()
	fd := int(pt.Fd())
	if err := unix.SetNonblock(fd, true); err != nil {
		return Quota{}, fmt.Errorf("grok usage: set up private terminal: %w", err)
	}

	view := vt10x.New(vt10x.WithSize(cols, rows))
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	// A noisy or changed CLI must not keep us working past the deadline or collect a transcript.
	const maxOutput = 256 << 10
	const usageCommand = "/usage"
	var buf [8192]byte
	var total, pending int
	var typed, submitted bool
	var previousFrame string
	for total < maxOutput {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				if !submitted {
					return Quota{}, ErrGrokNoUsageHere
				}
				return Quota{}, errors.New("grok usage: dashboard did not report the plan limit; check sign-in and network access in Grok")
			}
			return Quota{}, err
		}
		// Wait briefly so a partially painted screen is not mistaken for a complete one.
		// The limit modal replaces its loading screen; use only the latest visible frame.
		n, err := unix.Poll(poll, 50)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return Quota{}, fmt.Errorf("grok usage: read private terminal: %w", err)
		}
		if n != 0 {
			n, err = unix.Read(fd, buf[pending:])
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil && !errors.Is(err, unix.EIO) {
				return Quota{}, fmt.Errorf("grok usage: read private terminal: %w", err)
			}
			if n <= 0 {
				if !submitted {
					return Quota{}, ErrGrokNoUsageHere
				}
				return Quota{}, fmt.Errorf("grok usage: dashboard closed before reporting the plan limit")
			}
			total += n
			end := pending + n
			complete := grokDashboardCompleteUTF8(buf[:end])
			if _, err := view.Write(buf[:complete]); err != nil {
				return Quota{}, fmt.Errorf("grok usage: decode private terminal: %w", err)
			}
			pending = copy(buf[:], buf[complete:end])
			continue
		}
		screen := view.String()
		switch {
		case submitted:
			now := time.Now()
			q, err := parseGrokDashboardUsage(screen, now)
			if errors.Is(err, errGrokDashboardIncomplete) {
				previousFrame = ""
				continue
			}
			// Give a split redraw a chance to settle before accepting its account fields.
			if previousFrame != screen {
				previousFrame = screen
				continue
			}
			return q, err
		case typed:
			// Only submit once the dashboard offers the built-in, not arbitrary text
			// from a prompt, dialog, or a session routed to a model.
			if !strings.Contains(screen, "+ New Agent") || !strings.Contains(screen, "/usage View usage") {
				continue
			}
			if err := writeGrokDashboardKey(fd, "\r"); err != nil {
				return Quota{}, err
			}
			submitted = true
		default:
			if !strings.Contains(screen, "+ New Agent") || !strings.Contains(screen, "Resume Session") {
				continue
			}
			if err := writeGrokDashboardKey(fd, usageCommand); err != nil {
				return Quota{}, err
			}
			typed = true
		}
	}
	return Quota{}, fmt.Errorf("grok usage: dashboard output exceeded the read limit")
}

// A PTY read can split the box drawing characters. The emulator's Write does not keep
// incomplete runes between calls, so leave a partial character for the next read.
func grokDashboardCompleteUTF8(p []byte) int {
	for i := len(p) - 1; i >= 0 && len(p)-i < utf8.UTFMax; i-- {
		if utf8.RuneStart(p[i]) {
			if !utf8.FullRune(p[i:]) {
				return i
			}
			break
		}
	}
	return len(p)
}

func writeGrokDashboardKey(fd int, key string) error {
	n, err := unix.Write(fd, []byte(key))
	if err == nil && n != len(key) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return fmt.Errorf("grok usage: write private terminal: %w", err)
	}
	return nil
}
