//go:build !windows

package skillscmd

import (
	"errors"
	"testing"
	"time"

	"github.com/creack/pty"
)

// The skill picker reads keys from the terminal and decodes escape sequences by hand. A sequence
// cut short (ESC O with no third byte: Alt+Shift+O, or an SS3 arrow key delivered in two reads) is
// an escape sequence the picker does not know: it cancels the selection like any other, and never
// reads past the bytes that arrived.
func TestInsight_SkillPickerSurvivesShortEscapeSequence(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer master.Close()
	defer slave.Close()
	// Drain what the picker draws so its writes never block.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := master.Read(buf); err != nil {
				return
			}
		}
	}()

	type outcome struct {
		selected []string
		err      error
		panicked any
	}
	done := make(chan outcome, 1)
	go func() {
		var out outcome
		defer func() {
			out.panicked = recover()
			done <- out
		}()
		out.selected, out.err = selectBuiltInSkillsInteractive(slave, []builtInSkillInfo{{Name: "alpha"}, {Name: "beta"}})
	}()

	time.Sleep(200 * time.Millisecond) // the picker is in raw mode and waiting for a key
	if _, err := master.Write([]byte{0x1b, 'O'}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	_, _ = master.Write([]byte{'\r'}) // confirm, if the picker is still there

	select {
	case out := <-done:
		if out.panicked != nil {
			t.Fatalf("the picker panicked on the two-byte input ESC O: %v", out.panicked)
		}
		if out.err != nil && !errors.Is(out.err, errSelectionCancelled) {
			t.Fatalf("picker error = %v", out.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the picker did not return after ESC O and Enter")
	}
}
