//go:build linux

package builtin

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
)

// startTimedOutCommand runs a command that outlasts its short timeout through the bash tool and
// returns the call's result and the pid of the process it started (a session and group leader).
// The process is killed with its group when the test ends.
func startTimedOutCommand(t *testing.T, ctx context.Context, keep bool, body string) (out string, err error, pid int, took time.Duration) {
	t.Helper()
	tool := NewBashTool(true, 30*time.Second, 4096, pathroots.PathRoots{})
	pidFile := filepath.Join(t.TempDir(), "pid")
	params := map[string]any{
		"command":         "echo $$ > " + pidFile + "; echo started; " + body,
		"timeout_seconds": 0.4,
	}
	if keep {
		params["keep_running"] = true
	}
	begun := time.Now()
	out, err = tool.Execute(ctx, params)
	took = time.Since(begun)
	b, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("the command did not start: %v (out=%q, err=%v)", readErr, out, err)
	}
	pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	if pid <= 1 {
		t.Fatalf("pid file holds %q", b)
	}
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	return out, err, pid, took
}

func waitStopped(pid int) bool {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if !running(pid) {
			return true
		}
	}
	return false
}

// A keep_running command is asked to outlive the turn, so its timeout ends the call and leaves the
// command running; without keep_running the timeout kills it, as before.
func TestShellTimeoutLeavesAKeptCommandRunning(t *testing.T) {
	t.Run("keep_running", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		out, err, pid, took := startTimedOutCommand(t, ctx, true, "sleep 30")
		if err != nil {
			t.Fatalf("Execute() error = %v, want none (out=%q)", err, out)
		}
		if took > 5*time.Second {
			t.Fatalf("Execute() took %s, want a return at the 0.4s timeout", took)
		}
		if !strings.Contains(out, shellLeftRunningLine) || !strings.Contains(out, "exit_code: -1\n") {
			t.Fatalf("observation does not say the command was left running: %q", out)
		}
		got, ok := ParseShellObservation(out, "")
		if !ok || !got.LeftRunning || got.Stdout != "started\n" {
			t.Fatalf("ParseShellObservation() = %#v, %t", got, ok)
		}
		if !running(pid) {
			t.Fatalf("the kept command %d was stopped at its timeout", pid)
		}
		// Nor does the end of the turn (its context) stop it afterwards.
		cancel()
		time.Sleep(400 * time.Millisecond)
		if !running(pid) {
			t.Fatalf("the kept command %d was stopped when the call's context ended", pid)
		}
	})

	t.Run("without keep_running", func(t *testing.T) {
		out, err, pid, took := startTimedOutCommand(t, context.Background(), false, "sleep 30")
		if err == nil || !strings.Contains(err.Error(), "bash timed out after") {
			t.Fatalf("Execute() error = %v, want a timeout (out=%q)", err, out)
		}
		if took > 5*time.Second {
			t.Fatalf("Execute() took %s", took)
		}
		if strings.Contains(out, "left_running") {
			t.Fatalf("observation says left running: %q", out)
		}
		if !waitStopped(pid) {
			t.Fatalf("the command %d survived its timeout", pid)
		}
	})

	// The command's children are in its group: they are left running with it, or killed with it.
	t.Run("keep_running leaves the process group", func(t *testing.T) {
		childFile := filepath.Join(t.TempDir(), "child")
		_, err, pid, _ := startTimedOutCommand(t, context.Background(), true, "sleep 30 & echo $! > "+childFile+"; wait")
		if err != nil {
			t.Fatal(err)
		}
		b, readErr := os.ReadFile(childFile)
		if readErr != nil {
			t.Fatal(readErr)
		}
		child, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		if !running(pid) || !running(child) {
			t.Fatalf("shell %d running=%t, child %d running=%t; want both left running", pid, running(pid), child, running(child))
		}
	})
}

// After the call has returned, a kept command can go on printing: nothing reads the capture the
// call returned, and the command is not blocked by a full pipe or stopped by a closed one.
func TestShellKeptCommandKeepsPrintingAfterItsTimeout(t *testing.T) {
	// ~128KB a round is more than a pipe holds (64KB): an undrained pipe would stop the loop.
	progress := filepath.Join(t.TempDir(), "rounds")
	body := "n=0; while :; do head -c 131072 /dev/zero | tr '\\0' x; echo err >&2; n=$((n+1)); echo $n > " + progress + "; sleep 0.05; done"
	out, err, pid, _ := startTimedOutCommand(t, context.Background(), true, body)
	if err != nil {
		t.Fatalf("Execute() error = %v (out=%q)", err, out)
	}
	if got, ok := ParseShellObservation(out, ""); !ok || !got.LeftRunning || !got.StdoutTruncated {
		t.Fatalf("ParseShellObservation() = LeftRunning %t, StdoutTruncated %t, ok %t", got.LeftRunning, got.StdoutTruncated, ok)
	}
	rounds := func() int {
		b, _ := os.ReadFile(progress)
		n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		return n
	}
	before := rounds()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && rounds() < before+5; time.Sleep(20 * time.Millisecond) {
	}
	if after := rounds(); after < before+5 {
		t.Fatalf("the kept command stopped printing after the call returned: %d rounds, then %d", before, after)
	}
	if !running(pid) {
		t.Fatalf("the kept command %d is gone", pid)
	}
}

// Cancelling the run while the call still waits stops a kept command like any other.
func TestShellCancelStopsAKeptCommandBeforeItsTimeout(t *testing.T) {
	tool := NewBashTool(true, 30*time.Second, 4096, pathroots.PathRoots{})
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if b, err := os.ReadFile(pidFile); err == nil && strings.TrimSpace(string(b)) != "" {
				break
			}
		}
		cancel()
	}()
	begun := time.Now()
	out, err := tool.Execute(ctx, map[string]any{"command": "echo $$ > " + pidFile + "; sleep 30", "keep_running": true})
	if err == nil {
		t.Fatalf("Execute() error = nil, want the cancelled call to fail (out=%q)", out)
	}
	if strings.Contains(out, "left_running") {
		t.Fatalf("a cancelled call reported the command left running: %q", out)
	}
	if took := time.Since(begun); took > 10*time.Second {
		t.Fatalf("Execute() took %s", took)
	}
	b, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatal(readErr)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	if !waitStopped(pid) {
		t.Fatalf("the kept command %d survived the cancelled run", pid)
	}
}

// A kept command that ends within its timeout reports its exit like any other.
func TestShellKeptCommandThatEndsInTimeReportsItsExit(t *testing.T) {
	tool := NewBashTool(true, 30*time.Second, 4096, pathroots.PathRoots{})
	out, err := tool.Execute(context.Background(), map[string]any{"command": "echo done; exit 3", "keep_running": true})
	if err == nil || !strings.Contains(err.Error(), "bash exited with code 3") {
		t.Fatalf("Execute() error = %v, want exit code 3", err)
	}
	got, ok := ParseShellObservation(out, err.Error())
	if !ok || got.LeftRunning || got.ExitCode != 3 || got.Stdout != "done\n" {
		t.Fatalf("ParseShellObservation() = %#v, %t", got, ok)
	}
	out, err = tool.Execute(context.Background(), map[string]any{"command": "echo fine", "keep_running": true})
	if err != nil || !strings.Contains(out, "exit_code: 0\n") || strings.Contains(out, "left_running") {
		t.Fatalf("Execute() = %q, %v", out, err)
	}
}
