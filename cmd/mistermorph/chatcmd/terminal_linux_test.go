package chatcmd

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/quailyquaily/mistermorph/internal/tui"
	"golang.org/x/term"
)

func TestChatTerminal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	master, slave, err := pty.Open()
	if err != nil {
		t.Skip(err)
	}
	defer master.Close()
	defer slave.Close()
	if err := pty.Setsize(slave, &pty.Winsize{Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	fd := int(slave.Fd())
	original, err := term.GetState(fd)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	m := newChatModel(nil)
	p := tui.NewProgram(ctx, m, slave, slave)
	done := make(chan error, 1)
	go func() { done <- p.Run() }()
	output := make(chan string)
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := master.Read(b)
			if err != nil {
				return
			}
			select {
			case output <- string(b[:n]):
			case <-ctx.Done():
				return
			}
		}
	}()
	wait := func(want string) {
		t.Helper()
		var buf strings.Builder
		for !strings.Contains(buf.String(), want) {
			select {
			case s := <-output:
				buf.WriteString(s)
			case <-ctx.Done():
				t.Fatalf("missing %q in %q", want, buf.String())
			}
		}
	}
	send := func(s string) {
		t.Helper()
		if _, err := io.WriteString(master, s); err != nil {
			t.Fatal(err)
		}
	}
	wait("❯ ")
	send("甲\x1b[13;2u👩‍💻\x7f\x1b[200~乙\n")
	send("丙\x1b[201~")
	wait("[Pasted text")
	p.Send(tuiOutputMsg{output: "streamed reply"})
	wait("streamed reply")
	send("\r")
	select {
	case got := <-m.submitted:
		if got != "甲\n乙\n丙" {
			t.Fatalf("submitted %q", got)
		}
	case <-ctx.Done():
		t.Fatal("no submission")
	}
	send("\x07")
	wait("\x1b[?1049h")
	send("\x1b")
	wait("\x1b[?1049l")
	if err := pty.Setsize(slave, &pty.Winsize{Rows: 12, Cols: 40}); err != nil {
		t.Fatal(err)
	}
	wait(strings.Repeat("─", 39) + "\x1b[0m")
	send("\x04")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wait("\x1b[?25h")
	restored, err := term.GetState(fd)
	if err != nil || *original != *restored {
		t.Fatalf("terminal state not restored: %v", err)
	}
}
