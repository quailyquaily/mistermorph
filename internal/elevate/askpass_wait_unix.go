//go:build linux || darwin

package elevate

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/quailyquaily/mistermorph/internal/userwait"
)

// AskpassWait tracks user-wait intervals for an external SUDO_ASKPASS program so only
// the time sudo actually spends waiting on the password helper (and never the elevated
// command's own execution time or a no-prompt NOPASSWD run) pauses active timers.
type AskpassWait struct {
	dir     string
	reqFile *os.File
	ackFile *os.File

	mu        sync.Mutex
	endWait   func()
	stopTimer *time.Timer
	closed    bool

	endOnce sync.Once
	wg      sync.WaitGroup
}

// WrapAskpassEnv replaces SUDO_ASKPASS in env with a per-invocation wrapper script that
// signals AskpassWait right before and right after executing the configured askpass program.
func WrapAskpassEnv(ctx context.Context, env []string, deadline time.Time) (*AskpassWait, []string, error) {
	askpassIdx := -1
	realAskpass := ""
	for i, entry := range env {
		if val, ok := strings.CutPrefix(entry, "SUDO_ASKPASS="); ok {
			askpassIdx = i
			realAskpass = strings.TrimSpace(val)
		}
	}
	if askpassIdx < 0 || realAskpass == "" {
		return nil, env, nil
	}

	dir, err := socketDir()
	if err != nil {
		return nil, nil, fmt.Errorf("create askpass wait directory: %w", err)
	}
	reqPath := filepath.Join(dir, "req.fifo")
	ackPath := filepath.Join(dir, "ack.fifo")
	if err := syscall.Mkfifo(reqPath, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("create askpass request fifo: %w", err)
	}
	if err := syscall.Mkfifo(ackPath, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("create askpass ack fifo: %w", err)
	}

	reqFile, err := os.OpenFile(reqPath, os.O_RDWR, 0o600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("open askpass request fifo: %w", err)
	}
	ackFile, err := os.OpenFile(ackPath, os.O_RDWR, 0o600)
	if err != nil {
		_ = reqFile.Close()
		_ = os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("open askpass ack fifo: %w", err)
	}

	wrapperPath := filepath.Join(dir, "askpass")
	script := "#!/bin/sh\n" +
		"{\n" +
		"  printf 'begin\\n' >&3\n" +
		"  IFS= read -r _ <&4 || true\n" +
		"  " + shQuote(realAskpass) + " \"$@\" 3>&- 4<&-\n" +
		"  mm_rc=$?\n" +
		"  printf 'end\\n' >&3\n" +
		"  IFS= read -r _ <&4 || true\n" +
		"  exit \"$mm_rc\"\n" +
		"} 3>" + shQuote(reqPath) + " 4<" + shQuote(ackPath) + "\n"
	if err := os.WriteFile(wrapperPath, []byte(script), 0o700); err != nil {
		_ = reqFile.Close()
		_ = ackFile.Close()
		_ = os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("write askpass wrapper: %w", err)
	}

	w := &AskpassWait{
		dir:     dir,
		reqFile: reqFile,
		ackFile: ackFile,
	}
	w.wg.Add(1)
	go w.serve(ctx, deadline)

	wrapped := append([]string(nil), env...)
	wrapped[askpassIdx] = "SUDO_ASKPASS=" + wrapperPath
	return w, wrapped, nil
}

func (w *AskpassWait) serve(ctx context.Context, deadline time.Time) {
	defer w.wg.Done()
	reader := bufio.NewReader(w.reqFile)
	for {
		line, err := reader.ReadString('\n')
		cmd := strings.TrimSpace(line)
		switch cmd {
		case "begin":
			w.beginWait(ctx, deadline)
			_, _ = w.ackFile.WriteString("ok\n")
		case "end":
			w.finishCurrentWait()
			_, _ = w.ackFile.WriteString("ok\n")
		case "quit":
			w.finishCurrentWait()
			return
		}
		if err != nil {
			w.finishCurrentWait()
			return
		}
	}
}

func (w *AskpassWait) beginWait(ctx context.Context, deadline time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || w.endWait != nil {
		return
	}
	if !deadline.IsZero() {
		rem := time.Until(deadline)
		if rem <= 0 {
			return
		}
		w.endWait = userwait.Begin(ctx)
		w.stopTimer = time.AfterFunc(rem, w.finishCurrentWait)
		return
	}
	w.endWait = userwait.Begin(ctx)
}

func (w *AskpassWait) finishCurrentWait() {
	w.mu.Lock()
	stopTimer := w.stopTimer
	w.stopTimer = nil
	end := w.endWait
	w.endWait = nil
	w.mu.Unlock()

	if stopTimer != nil {
		stopTimer.Stop()
	}
	if end != nil {
		end()
	}
}

// End stops tracking, ends any in-flight wait interval, and removes the temporary wrapper directory.
func (w *AskpassWait) End() {
	if w == nil {
		return
	}
	w.endOnce.Do(func() {
		w.mu.Lock()
		w.closed = true
		w.mu.Unlock()

		_, _ = w.reqFile.WriteString("quit\n")
		_, _ = w.ackFile.WriteString("ok\n")
		w.wg.Wait()
		w.finishCurrentWait()
		_ = w.reqFile.Close()
		_ = w.ackFile.Close()
		_ = os.RemoveAll(w.dir)
	})
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
