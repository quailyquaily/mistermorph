package accountdm

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHandleCommandClear(t *testing.T) {
	run := func(text string, reset func(context.Context) error) (string, bool) {
		return handleCommand(context.Background(), Dependencies{}, nil, "wechat:peer", Inbound{PeerID: "peer", Text: text}, "wechat", nil, reset)
	}
	for _, text := range []string{"/clear", "/CLEAR now", "/reset"} {
		calls := 0
		reply, handled := run(text, func(context.Context) error { calls++; return nil })
		if !handled || reply != "ok (reset)" || calls != 1 {
			t.Fatalf("%s: reply = %q, handled = %v, resets = %d", text, reply, handled, calls)
		}
	}
	if reply, handled := run("/clear", func(context.Context) error { return errors.New("busy") }); !handled || reply != "error: busy" {
		t.Fatalf("failed clear: reply = %q, handled = %v", reply, handled)
	}
	help, _ := run("/help", nil)
	if !strings.Contains(help, "/clear") || strings.Contains(help, "/reset") {
		t.Fatalf("/help = %q, want /clear and not /reset", help)
	}
}
