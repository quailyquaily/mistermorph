package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The WeCom channel's identity is the built-in channel-wecom plugin's alone. It declares the
// channel and contact prefixes WeCom always had, is marked as run by its own host, has no
// settings of its own, and is not a channel of the plugin list: Settings has one WeCom entry.
func TestWeComChannelBelongsToTheBuiltinPlugin(t *testing.T) {
	if ValidChannelID("wecom") {
		t.Fatal(`ValidChannelID("wecom") = true: a plugin runtime could be named for it`)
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
	if p.Channel.ID != "wecom" || strings.Join(p.Channel.ContactProtocols, ",") != "wecom,wecom_user" || !p.Channel.HostManaged {
		t.Fatalf("channel = %+v, want wecom with wecom and wecom_user, run by its host", p.Channel)
	}
	if !strings.HasPrefix(p.Channel.IconDataURL, "data:image/svg+xml;base64,") {
		t.Fatalf("icon = %q", p.Channel.IconDataURL)
	}
	if len(p.Config) != 0 || p.Channel.Login != nil {
		t.Fatalf("the plugin has settings of its own (%+v) or a sign-in: WeCom is configured in one place", p.Config)
	}
	for _, capability := range p.Channel.Capabilities {
		if capability != ChannelCapDM {
			t.Errorf("capability %q: the channel is private chats only", capability)
		}
	}

	// The plugin list names the plugin and no channel.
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
		if len(item.Channel) != 0 || len(item.ConfigFields) != 0 {
			t.Errorf("the plugin list gives channel-wecom a channel (%s) or settings (%s)", item.Channel, item.ConfigFields)
		}
	}
	if !listed {
		t.Fatalf("channel-wecom is not in the plugin list: %s", rec.Body.String())
	}

	// Nobody else can take the channel or either of its contact prefixes, whatever they name
	// their plugin, and the same folder loaded as anything but the built-in has no channel.
	root := t.TempDir()
	for name, tc := range map[string]struct {
		channel  string
		prefixes []string
		problem  string
	}{
		"same-id":     {channel: "wecom", prefixes: []string{"mine:"}, problem: `channel.id "wecom" is reserved by a built-in channel`},
		"chat-prefix": {channel: "mine", prefixes: []string{"mine:", "wecom:"}, problem: `channel contact prefix "wecom" is reserved by a built-in channel`},
		"user-prefix": {channel: "mine_too", prefixes: []string{"wecom_user:"}, problem: `channel contact prefix "wecom_user" is reserved by a built-in channel`},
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
