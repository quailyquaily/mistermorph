package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The WeCom channel is served by the built-in channel-wecom plugin on the generic plugin channel
// runtime. It declares the wecom channel, wecom/wecom_user contact prefixes, and its own config
// fields, while preventing any installed plugin from claiming the channel or its prefixes.
func TestWeComChannelBelongsToTheBuiltinPlugin(t *testing.T) {
	if !ValidChannelID("wecom") {
		t.Fatal(`ValidChannelID("wecom") = false: the built-in plugin could not serve it`)
	}
	if name := BuiltinChannelPlugin("wecom"); name != "channel-wecom" {
		t.Fatalf("BuiltinChannelPlugin(wecom) = %q, want channel-wecom", name)
	}
	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })

	stateDir := t.TempDir()
	store := NewStore(stateDir)
	p, err := store.LoadBuiltin("channel-wecom")
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	if !p.Builtin || p.ChannelProblem != "" || p.Channel == nil {
		t.Fatalf("builtin=%v channel=%+v problem=%q", p.Builtin, p.Channel, p.ChannelProblem)
	}
	if p.Channel.ID != "wecom" || strings.Join(p.Channel.ContactProtocols, ",") != "wecom,wecom_user" {
		t.Fatalf("channel = %+v, want wecom with wecom and wecom_user", p.Channel)
	}
	if !strings.HasPrefix(p.Channel.IconDataURL, "data:image/svg+xml;base64,") {
		t.Fatalf("icon = %q", p.Channel.IconDataURL)
	}
	if len(p.Config) < 4 {
		t.Fatalf("config fields = %+v, want bot_id, bot_secret, owner_user_ids, allowed_chat_ids", p.Config)
	}

	// The plugin list exposes channel-wecom's channel block and config fields for Settings > Channels.
	rec := httptest.NewRecorder()
	NewHTTPHandler(HTTPHandlerOptions{StateDir: stateDir}).List(rec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
	var list struct {
		Items []struct {
			Name         string          `json:"name"`
			Channel      json.RawMessage `json:"channel"`
			ConfigFields json.RawMessage `json:"config_fields"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("plugin list: %v\n%s", err, rec.Body.String())
	}
	listed := false
	for _, item := range list.Items {
		if item.Name != "channel-wecom" {
			continue
		}
		listed = true
		if len(item.Channel) == 0 || string(item.Channel) == "null" || len(item.ConfigFields) == 0 || string(item.ConfigFields) == "null" {
			t.Errorf("the plugin list omits channel-wecom's channel (%s) or settings (%s)", item.Channel, item.ConfigFields)
		}
	}
	if !listed {
		t.Fatalf("channel-wecom is not in the plugin list: %s", rec.Body.String())
	}

	// Nobody else can take the channel or either of its contact prefixes.
	root := t.TempDir()
	for name, tc := range map[string]struct {
		channel  string
		prefixes []string
		problem  string
	}{
		"same-id":     {channel: "wecom", prefixes: []string{"mine:"}, problem: `channel.id "wecom" is provided by the built-in plugin "channel-wecom"`},
		"chat-prefix": {channel: "mine", prefixes: []string{"mine:", "wecom:"}, problem: `channel contact prefix "wecom" is held by the built-in plugin "channel-wecom"`},
		"user-prefix": {channel: "mine_too", prefixes: []string{"wecom_user:"}, problem: `channel contact prefix "wecom_user" is held by the built-in plugin "channel-wecom"`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeChannelPluginDir(t, root, "claim-"+name, tc.channel, tc.prefixes, "")
			record, err := store.Install(context.Background(), InstallOptions{Source: dir, FromPerson: true})
			if err != nil {
				t.Fatalf("install: %v", err)
			}
			got, err := store.Load(record)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.Channel != nil || !strings.Contains(got.ChannelProblem, tc.problem) {
				t.Fatalf("channel=%+v problem=%q, want no channel and %q", got.Channel, got.ChannelProblem, tc.problem)
			}
		})
	}
	copyOfBuiltin, err := store.LoadDir(store.Root(Record{Name: "channel-wecom", Builtin: true}), "channel-wecom")
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	if copyOfBuiltin.Channel != nil || copyOfBuiltin.ChannelProblem == "" {
		t.Fatalf("the built-in's folder loaded as a folder has channel %+v", copyOfBuiltin.Channel)
	}
	own := writeChannelPluginDir(t, root, "channel-wecom", "wecom", []string{"wecom:"}, "")
	if _, err := store.Install(context.Background(), InstallOptions{Source: own, FromPerson: true}); err == nil {
		if shadowed, loadErr := store.LoadBuiltin("channel-wecom"); loadErr == nil {
			t.Fatalf("a plugin installed as channel-wecom is loaded as the built-in: %+v", shadowed.Channel)
		}
	}
}
