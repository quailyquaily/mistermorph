package codersessions

import (
	"context"
	"runtime"
	"testing"
	"time"
)

// Sessions.mu guards the map of every scope's session and is never held while a server is closed:
// closing waits for the process (a Grok Build session up to grokExitGrace), and a reset or a
// changed folder in one conversation must not hold up the coder sessions of the others.
func TestInsight_ClosingOneSessionBlocksOtherScopes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sleep as the server")
	}
	var sessions Sessions
	defer sessions.Close()

	// An idle Grok Build session whose process takes its time to exit after its input ends (the
	// real one takes about 1.5 s, see grokExitGrace).
	slow, err := startProcess(Request{Command: "sleep", CWD: t.TempDir()}, false, "30")
	if err != nil {
		t.Fatal(err)
	}
	slow.grace = grokExitGrace
	cwd := t.TempDir()
	sessions.mu.Lock()
	sessions.items = map[key]*session{{"chat-a", "grok", cwd}: {rpc: slow, cwd: cwd}}
	sessions.mu.Unlock()

	reset := make(chan struct{})
	go func() { sessions.Reset("chat-a"); close(reset) }()
	time.Sleep(200 * time.Millisecond) // the reset is closing the session now

	// Another conversation runs a task with its own coder.
	started := time.Now()
	if out, err := sessions.Run(context.Background(), "chat-b", fakeRequest(t, "codex", "hello")); err != nil || out != "done" {
		t.Fatalf("Run(chat-b) = %q, %v", out, err)
	}
	waited := time.Since(started)
	<-reset
	if waited > time.Second {
		t.Fatalf("a task in chat-b took %s: it waited for chat-a's session to be closed (Sessions.mu is held across rpc.close)", waited.Round(10*time.Millisecond))
	}
}
