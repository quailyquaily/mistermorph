package consolecmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/configsettings"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/viper"
)

func TestWeComChatSettingsAndNoRedundantFlags(t *testing.T) {
	fields := configsettings.ConsoleFields()
	set := func(path string) ([]byte, error) {
		return configsettings.Apply(nil, configsettings.Update{Changes: map[string]json.RawMessage{path: json.RawMessage("true")}}, fields)
	}
	raw, err := set("wecom.confirmed_chat")
	if err != nil {
		t.Fatal(err)
	}
	view, err := configsettings.View(raw, fields)
	if err != nil || view.Values["wecom.confirmed_chat"] != true {
		t.Fatal("chat opt-in missing", err)
	}
	for _, key := range []string{
		"wecom.confirmed_owner",
		"wecom.owner_workspace",
		"wecom.host_actions",
		"wecom.heartbeat",
		"wecom.freshness_verified",
	} {
		if _, err := set(key); err == nil {
			t.Fatal("exposed removed flag", key)
		}
		if _, ok := view.Values[key]; ok {
			t.Fatal("view exposed removed flag", key)
		}
	}
	reader := viper.New()
	reader.Set("wecom.confirmed_chat", true)
	reader.Set("tools.bash.enabled", true)
	reader.Set("guard.enabled", true)
	reader.Set("guard.approvals.enabled", true)
	r := prepareWeCom(reader, true, nil)
	if !r.ConfirmedChat() || r.DelayedDeliveryAvailable() {
		t.Fatal("wrong effective mode")
	}
	reg, err := wecomTools(reader, runtimepaths.Paths{StateDir: t.TempDir()}, t.TempDir(), r, wecom.Request{})
	if err != nil || len(reg.All()) != 0 {
		t.Fatal("tool registered in confirmed chat")
	}
}

type chatStub func(context.Context, llm.Request) (llm.Result, error)

func (f chatStub) Chat(ctx context.Context, req llm.Request) (llm.Result, error) { return f(ctx, req) }

func TestWeComChatHasNoToolsAndRejectsUnexpectedToolCalls(t *testing.T) {
	req := wecom.Request{Text: "private question", History: []wecom.Turn{{Role: "user", Text: strings.Repeat("a", 32<<10)}, {Role: "system", Text: "not a valid turn"}, {Role: "assistant", Text: "prior"}}}
	policy := guard.New(guard.Config{Enabled: true}, nil, nil)
	result := llm.Result{Text: "reply"}
	client := chatStub(func(ctx context.Context, got llm.Request) (llm.Result, error) {
		if len(got.Tools) != 0 || len(got.Messages) != 3 || got.Messages[1].Content != "prior" || got.Messages[2].Content != req.Text || got.MaxRetries != 1 {
			t.Fatal("unexpected model input")
		}
		return result, nil
	})
	run := func() (string, error) { return replyConfirmedChat(context.Background(), client, "model", policy, req) }
	if text, err := run(); err != nil || text != "reply" {
		t.Fatal("plain reply blocked", err)
	}
	result.ToolCalls = []llm.ToolCall{{Name: "read_file"}}
	if text, err := run(); err == nil || text != "" {
		t.Fatal("tool response accepted")
	}
}

func TestWeComChatModeTransitions(t *testing.T) {
	for _, tc := range []struct {
		before, after string
		changed       bool
	}{
		{"", "wecom: {confirmed_chat: true}", true},
		{"wecom: {confirmed_chat: !!bool true}", "wecom: {}", true},
		{"wecom: {}", "wecom: {confirmed_chat: false}", false},
		{"wecom: {confirmed_chat: true}", "wecom:\n  confirmed_chat: !!bool true", false},
	} {
		if got, err := wecomChatChanged([]byte(tc.before), []byte(tc.after)); err != nil || got != tc.changed {
			t.Fatalf("%+v: got %v, %v", tc, got, err)
		}
	}
}
