package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChannelIconValidationAndHTTPView(t *testing.T) {
	t.Run("valid SVG icon produces data URL and appears in HTTP view", func(t *testing.T) {
		pluginDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(pluginDir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{
  "name": "chan-icon-ok",
  "description": "Channel with SVG icon",
  "channel": {
    "id": "icon_ok_js",
    "title": "Icon OK",
    "entry": "channel.js",
    "icon": "icon.svg",
    "contact_prefixes": ["icon_ok_js:"],
    "capabilities": ["dm"]
  }
}`
		if err := os.WriteFile(filepath.Join(pluginDir, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pluginDir, "channel.js"), []byte(`export default { async run(h) {}, async sendText(h, r) { return {}; } };`), 0o644); err != nil {
			t.Fatal(err)
		}
		svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><circle cx="16" cy="16" r="14" fill="#4466ee"/></svg>`
		if err := os.WriteFile(filepath.Join(pluginDir, "icon.svg"), []byte(svg), 0o644); err != nil {
			t.Fatal(err)
		}

		rep := Validate(pluginDir)
		if !rep.OK() {
			t.Fatalf("Validate() problems = %v", rep.Problems)
		}
		if rep.Plugin == nil || rep.Plugin.Channel == nil || !strings.HasPrefix(rep.Plugin.Channel.IconDataURL, "data:image/svg+xml;base64,") {
			t.Fatalf("expected SVG data URL on preview, got %+v", rep.Plugin)
		}

		stateDir := t.TempDir()
		onChangeCalls := 0
		h := NewHTTPHandler(HTTPHandlerOptions{
			StateDir: stateDir,
			OnChange: func() { onChangeCalls++ },
		})

		// Preview and install via HTTP handler, then inspect GET /settings/plugins.
		prevBody, _ := json.Marshal(map[string]any{"source": pluginDir})
		prevRec := httptest.NewRecorder()
		h.Preview(prevRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/preview", bytes.NewReader(prevBody)))
		if prevRec.Code != http.StatusOK {
			t.Fatalf("Preview status = %d: %s", prevRec.Code, prevRec.Body.String())
		}
		var prevResp struct {
			Preview Preview `json:"preview"`
		}
		_ = json.Unmarshal(prevRec.Body.Bytes(), &prevResp)

		instBody, _ := json.Marshal(map[string]any{
			"preview_id": prevResp.Preview.ID,
			"name":       prevResp.Preview.Name,
			"source":     prevResp.Preview.Source.URL,
			"commit":     prevResp.Preview.Source.Commit,
		})
		instRec := httptest.NewRecorder()
		h.Install(instRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/install", bytes.NewReader(instBody)))
		if instRec.Code != http.StatusOK {
			t.Fatalf("Install status = %d: %s", instRec.Code, instRec.Body.String())
		}
		if onChangeCalls != 1 {
			t.Fatalf("onChangeCalls = %d, want 1", onChangeCalls)
		}

		listRec := httptest.NewRecorder()
		h.List(listRec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
		var listResp struct {
			Items []View `json:"items"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
			t.Fatal(err)
		}
		var found *View
		for i := range listResp.Items {
			if listResp.Items[i].Name == "chan-icon-ok" {
				found = &listResp.Items[i]
				break
			}
		}
		if found == nil || found.Channel == nil || found.Channel.ID != "icon_ok_js" || !strings.HasPrefix(found.Channel.IconDataURL, "data:image/svg+xml;base64,") {
			t.Fatalf("expected channel + icon_data_url in View, got %+v", found)
		}
	})

	t.Run("SVG with script, namespaced active tags, event handlers, or directives is rejected", func(t *testing.T) {
		for _, badSVG := range []string{
			`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:svg="http://www.w3.org/2000/svg"><svg:script>alert(1)</svg:script></svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xhtml="http://www.w3.org/1999/xhtml"><xhtml:foreignObject><xhtml:iframe src="https://evil.example"/></xhtml:foreignObject></svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:ev="http://www.w3.org/2001/xml-events" ev:onload="alert(1)"></svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg"><a href="java&#x09;script:alert(1)"><rect width="10" height="10"/></a></svg>`,
			`<?xml-stylesheet type="text/xsl" href="evil.xsl"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`,
			`<!DOCTYPE svg [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><svg xmlns="http://www.w3.org/2000/svg"></svg>`,
			`<not-svg xmlns="http://www.w3.org/2000/svg"><svg/></not-svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg"><unclosed></svg>`,
		} {
			pluginDir := t.TempDir()
			_ = os.MkdirAll(filepath.Join(pluginDir, ".morph-plugin"), 0o755)
			_ = os.WriteFile(filepath.Join(pluginDir, ".morph-plugin", "plugin.json"), []byte(`{
  "name": "bad-svg",
  "channel": { "id": "bad_svg_js", "entry": "channel.js", "icon": "icon.svg" }
}`), 0o644)
			_ = os.WriteFile(filepath.Join(pluginDir, "channel.js"), []byte(`export default { async run() {} };`), 0o644)
			_ = os.WriteFile(filepath.Join(pluginDir, "icon.svg"), []byte(badSVG), 0o644)

			rep := Validate(pluginDir)
			if rep.OK() {
				t.Fatalf("expected bad SVG %q to fail validation", badSVG)
			}
		}
	})

	t.Run("config_missing respects env-var fallback in HTTP view and snapshot", func(t *testing.T) {
		t.Setenv("TEST_ENV_CHAN_TOKEN", "env-secret-token")
		t.Setenv("TEST_ENV_CHAN_CLIENT_ID", "env-client-123")

		pluginDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(pluginDir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{
  "name": "chan-env-only",
  "description": "Channel configured only via env vars",
  "channel": {
    "id": "env_only_js",
    "entry": "channel.js",
    "contact_prefixes": ["env_only_js:"],
    "capabilities": ["dm"]
  },
  "config": [
    { "key": "bot_token", "type": "secret", "required": true, "env": "TEST_ENV_CHAN_TOKEN" },
    { "key": "client_id", "type": "string", "required": true, "env": "TEST_ENV_CHAN_CLIENT_ID" }
  ]
}`
		if err := os.WriteFile(filepath.Join(pluginDir, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pluginDir, "channel.js"), []byte(`export default { async run() {} };`), 0o644); err != nil {
			t.Fatal(err)
		}

		stateDir := t.TempDir()
		h := NewHTTPHandler(HTTPHandlerOptions{StateDir: stateDir})
		prevBody, _ := json.Marshal(map[string]any{"source": pluginDir})
		prevRec := httptest.NewRecorder()
		h.Preview(prevRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/preview", bytes.NewReader(prevBody)))
		if prevRec.Code != http.StatusOK {
			t.Fatalf("Preview status = %d: %s", prevRec.Code, prevRec.Body.String())
		}
		var prevResp struct {
			Preview Preview `json:"preview"`
		}
		_ = json.Unmarshal(prevRec.Body.Bytes(), &prevResp)

		instBody, _ := json.Marshal(map[string]any{
			"preview_id": prevResp.Preview.ID,
			"name":       prevResp.Preview.Name,
			"source":     prevResp.Preview.Source.URL,
			"commit":     prevResp.Preview.Source.Commit,
		})
		instRec := httptest.NewRecorder()
		h.Install(instRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/install", bytes.NewReader(instBody)))
		if instRec.Code != http.StatusOK {
			t.Fatalf("Install status = %d: %s", instRec.Code, instRec.Body.String())
		}

		listRec := httptest.NewRecorder()
		h.List(listRec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
		var listResp struct {
			Items []View `json:"items"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
			t.Fatal(err)
		}
		if len(listResp.Items) != 1 {
			t.Fatalf("expected 1 item, got %d", len(listResp.Items))
		}
		item := listResp.Items[0]
		if len(item.ConfigMissing) != 0 {
			t.Fatalf("expected no config_missing when env vars are set, got %v", item.ConfigMissing)
		}
		sec := item.ConfigSecrets["bot_token"]
		if !sec.Configured || sec.Source != "env" {
			t.Fatalf("expected bot_token secret configured via env, got %+v", sec)
		}
		if item.Config["client_id"] != "env-client-123" {
			t.Fatalf("expected client_id from env, got %v", item.Config["client_id"])
		}
	})
}

func TestBuiltinChannelPlugins(t *testing.T) {
	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })

	store := NewStore(t.TempDir())
	records, err := store.List()
	if err != nil {
		t.Fatalf("store.List(): %v", err)
	}

	byName := map[string]Record{}
	for _, r := range records {
		byName[r.Name] = r
	}

	for _, tc := range []struct {
		name      string
		channelID string
		protocols []string
	}{
		{name: "channel-bluesky", channelID: "bluesky", protocols: []string{"bluesky", "bluesky_user"}},
		{name: "channel-discord", channelID: "discord", protocols: []string{"discord", "discord_user"}},
		{name: "channel-line", channelID: "line", protocols: []string{"line", "line_user"}},
		{name: "channel-telegram", channelID: "telegram", protocols: []string{"tg"}},
		{name: "channel-whatsapp", channelID: "whatsapp", protocols: []string{"whatsapp", "whatsapp_user"}},
		{name: "channel-wechat", channelID: "wechat", protocols: []string{"wechat", "wechat_user"}},
		{name: "channel-slack", channelID: "slack", protocols: []string{"slack"}},
		{name: "channel-mixin", channelID: "mixin", protocols: []string{"mixin"}},
		{name: "channel-x", channelID: "x", protocols: []string{"x", "x_user"}},
	} {
		rec, ok := byName[tc.name]
		if !ok {
			t.Fatalf("missing built-in plugin %s in %+v", tc.name, records)
		}
		if !rec.Builtin || !rec.Enabled || rec.Source != BuiltinSource {
			t.Fatalf("unexpected built-in record for %s: %+v", tc.name, rec)
		}
		p, err := store.Load(rec)
		if err != nil {
			t.Fatalf("store.Load(%s): %v", tc.name, err)
		}
		if p.Channel == nil || p.Channel.ID != tc.channelID {
			t.Fatalf("%s channel = %+v, want %s", tc.name, p.Channel, tc.channelID)
		}
		if !strings.HasPrefix(p.Channel.IconDataURL, "data:image/svg+xml;base64,") {
			t.Fatalf("%s missing SVG icon_data_url: %q", tc.name, p.Channel.IconDataURL)
		}
		if strings.Join(p.Channel.ContactProtocols, ",") != strings.Join(tc.protocols, ",") {
			t.Fatalf("%s protocols = %v, want %v", tc.name, p.Channel.ContactProtocols, tc.protocols)
		}
		if len(p.Config) == 0 || p.Config[0].Placeholder == "" {
			t.Fatalf("%s expected config fields with placeholder, got %+v", tc.name, p.Config)
		}
	}
}

// writeChannelPlugin writes a plugin that serves a channel into a new folder.
func writeChannelPlugin(t *testing.T, name, channelID string, prefixes ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{
		"name":        name,
		"description": "A channel.",
		"channel": map[string]any{
			"id":               channelID,
			"entry":            "channel.js",
			"contact_prefixes": prefixes,
			"capabilities":     []string{"dm"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, NativeManifest), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "channel.js"), []byte(`export default { async run(h) {}, async sendText(h, r) { return {}; } };`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Telegram is a channel a plugin serves, so "telegram" and "tg" are names a manifest may use: the
// built-in plugin's does. An installed plugin still cannot take the channel, or its contacts.
func TestTelegramChannelBelongsToTheBuiltinPlugin(t *testing.T) {
	for _, id := range []string{"telegram", "wecom"} {
		if !ValidChannelID(id) {
			t.Fatalf("ValidChannelID(%q) = false: the built-in plugin could not serve it", id)
		}
	}
	for _, id := range []string{"console", "agentlink"} {
		if ValidChannelID(id) {
			t.Fatalf("ValidChannelID(%q) = true, want it reserved", id)
		}
	}

	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })
	withoutSelfCallback(t)

	for _, tc := range []struct {
		name, channelID string
		prefixes        []string
		wantProblem     string
	}{
		{name: "takes-id", channelID: "telegram", prefixes: []string{"mine:"}, wantProblem: `channel.id "telegram" is provided by the built-in plugin "channel-telegram"`},
		{name: "takes-prefix", channelID: "mine", prefixes: []string{"mine:", "tg:"}, wantProblem: `channel contact prefix "tg" is held by the built-in plugin "channel-telegram"`},
		{name: "takes-discord", channelID: "discord", wantProblem: `channel.id "discord" is provided by the built-in plugin "channel-discord"`},
		{name: "own-channel", channelID: "mine", prefixes: []string{"mine:"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewStore(t.TempDir())
			rec, err := store.Install(context.Background(), InstallOptions{Source: writeChannelPlugin(t, tc.name, tc.channelID, tc.prefixes...), FromPerson: true})
			if err != nil {
				t.Fatal(err)
			}
			p, err := store.Load(rec)
			if err != nil {
				t.Fatal(err)
			}
			if p.ChannelProblem != tc.wantProblem || (p.Channel == nil) != (tc.wantProblem != "") {
				t.Fatalf("channel = %+v, problem = %q; want problem %q", p.Channel, p.ChannelProblem, tc.wantProblem)
			}

			// The built-in plugin still serves it.
			records, err := store.List()
			if err != nil {
				t.Fatal(err)
			}
			served := ""
			for _, r := range records {
				if loaded, err := store.Load(r); err == nil && loaded.Channel != nil && loaded.Channel.ID == "telegram" {
					served = loaded.Name
				}
			}
			if served != "channel-telegram" {
				t.Fatalf("telegram is served by %q, want channel-telegram", served)
			}
		})
	}
}

// StoredConfig is what the owner saved, and nothing the manifest or the environment would add.
func TestStoredConfig(t *testing.T) {
	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })
	withoutSelfCallback(t)
	t.Setenv("TELEGRAM_BOT_TOKEN", "token-from-env")

	store := NewStore(t.TempDir())
	ctx := context.Background()
	if got, err := store.StoredConfig(ctx, "channel-telegram", "bot_token"); err != nil || len(got) != 0 {
		t.Fatalf("StoredConfig() before any save = %#v, %v; want empty", got, err)
	}
	if err := store.SetConfig(ctx, "channel-telegram", ConfigUpdate{
		Values:  map[string]any{"allowed_chat_ids": "1,2", "base_url": "  ", "poll_timeout_seconds": 20},
		Secrets: map[string]string{"bot_token": "saved-token"},
	}); err != nil {
		t.Fatalf("SetConfig() error = %v", err)
	}
	got, err := store.StoredConfig(ctx, "channel-telegram", "bot_token")
	if err != nil {
		t.Fatalf("StoredConfig() error = %v", err)
	}
	if got["bot_token"] != "saved-token" || got["allowed_chat_ids"] != "1,2" {
		t.Fatalf("StoredConfig() = %#v", got)
	}
	if _, ok := got["base_url"]; ok {
		t.Fatalf("an empty saved value was returned: %#v", got)
	}
	if _, ok := got["group_trigger_mode"]; ok {
		t.Fatalf("a manifest default was returned: %#v", got)
	}
	if seconds, ok := got["poll_timeout_seconds"]; !ok || !strings.HasPrefix(strings.TrimSpace(fmtAny(seconds)), "20") {
		t.Fatalf("poll_timeout_seconds = %#v", seconds)
	}
}

func fmtAny(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

// A built-in channel's id and contact prefixes are its own: contacts, saved conversations and
// console.managed_runtimes name the channel by them, so a plugin somebody installs cannot answer
// for Bluesky (or Discord, or X), whatever its name.
func TestInstalledPluginCannotClaimBuiltinChannel(t *testing.T) {
	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })

	write := func(t *testing.T, name, channel string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"name":"` + name + `","version":"1.0.0","channel":` + channel + `}`
		if err := os.WriteFile(filepath.Join(dir, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "channel.js"), []byte("export default { async run() {}, async sendText() { return {}; } };\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	for _, tc := range []struct {
		name    string
		channel string
		want    string
	}{
		{name: "the channel id", channel: `{"id":"bluesky","title":"Sky","entry":"channel.js"}`, want: `channel.id "bluesky" is provided by the built-in plugin "channel-bluesky"`},
		{name: "the chat prefix", channel: `{"id":"sky","title":"Sky","entry":"channel.js","contact_prefixes":["bluesky"]}`, want: `channel contact prefix "bluesky" is held by the built-in plugin "channel-bluesky"`},
		{name: "the user prefix", channel: `{"id":"sky","title":"Sky","entry":"channel.js","contact_prefixes":["sky","bluesky_user:"]}`, want: `channel contact prefix "bluesky_user" is held by the built-in plugin "channel-bluesky"`},
		{name: "another built-in's id", channel: `{"id":"discord","title":"Chat","entry":"channel.js"}`, want: `is provided by the built-in plugin "channel-discord"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewStore(t.TempDir())
			rec, err := store.Install(context.Background(), InstallOptions{Source: write(t, "sky", tc.channel), FromPerson: true})
			if err != nil {
				t.Fatal(err)
			}
			p, err := store.Load(rec)
			if err != nil {
				t.Fatal(err)
			}
			if p.Channel != nil || !strings.Contains(p.ChannelProblem, tc.want) {
				t.Fatalf("channel = %+v, problem = %q; want no channel and %q", p.Channel, p.ChannelProblem, tc.want)
			}
		})
	}

	// A channel of its own installs beside the built-in ones, and the built-in one is still Bluesky.
	store := NewStore(t.TempDir())
	if _, err := store.Install(context.Background(), InstallOptions{Source: write(t, "sky", `{"id":"sky","title":"Sky","entry":"channel.js"}`), FromPerson: true}); err != nil {
		t.Fatalf("Install of a plugin with its own channel: %v", err)
	}
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	owners := map[string]string{}
	for _, rec := range records {
		p, err := store.Load(rec)
		if err != nil {
			t.Fatalf("Load(%s): %v", rec.Name, err)
		}
		if p.Channel != nil {
			owners[p.Channel.ID] = rec.Name
		}
	}
	if owners["bluesky"] != "channel-bluesky" || owners["sky"] != "sky" {
		t.Fatalf("channels = %v, want bluesky by channel-bluesky and sky by sky", owners)
	}
}

// LoadBuiltin gives the plugin the program carries, by its name alone: an installed plugin that
// answers to another name is not asked, and a built-in that is switched off is not run.
func TestLoadBuiltinIsBoundToTheProgramsPlugin(t *testing.T) {
	store := NewStore(t.TempDir())
	if _, err := store.LoadBuiltin("channel-bluesky"); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("LoadBuiltin with the built-ins off = %v, want no such plugin", err)
	}
	BuiltinsForTest(t)

	p, err := store.LoadBuiltin("channel-bluesky")
	if err != nil {
		t.Fatalf("LoadBuiltin(channel-bluesky): %v", err)
	}
	if p.Name != "channel-bluesky" || p.Channel == nil || p.Channel.ID != "bluesky" {
		t.Fatalf("LoadBuiltin = %s with channel %+v, want channel-bluesky serving bluesky", p.Name, p.Channel)
	}
	if !strings.HasPrefix(p.Root, store.builtinDir()+string(filepath.Separator)) {
		t.Fatalf("root = %q, want the built-in's own folder under %q", p.Root, store.builtinDir())
	}
	for _, name := range []string{"bluesky", "channel-nothing", ""} {
		if _, err := store.LoadBuiltin(name); err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("LoadBuiltin(%q) = %v, want no such plugin", name, err)
		}
	}

	if err := store.SetEnabled("channel-bluesky", false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if _, err := store.LoadBuiltin("channel-bluesky"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("LoadBuiltin of a disabled built-in = %v, want it refused", err)
	}

	// An index that holds somebody's plugin under the built-in's name: the built-in is not in use,
	// and theirs is not run in its place.
	shadowed := NewStore(t.TempDir())
	if err := shadowed.save([]Record{{Name: "channel-bluesky", Source: "/somewhere/else", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := shadowed.LoadBuiltin("channel-bluesky"); err == nil || !strings.Contains(err.Error(), "shadowed by an installed plugin") {
		t.Fatalf("LoadBuiltin under a same-named installed plugin = %v, want it refused", err)
	}
}

// A plugin read from a folder is checked like an installed one.
func TestCheckBuiltinChannelClaim(t *testing.T) {
	BuiltinsForTest(t)
	for _, tc := range []struct {
		name    string
		channel *ChannelSpec
		want    string
	}{
		{name: "no channel"},
		{name: "a channel of its own", channel: &ChannelSpec{ID: "sky", ContactProtocols: []string{"sky", "sky_user"}}},
		{name: "the id", channel: &ChannelSpec{ID: "bluesky"}, want: "channel.id \"bluesky\" is provided by the built-in plugin \"channel-bluesky\""},
		{name: "a prefix", channel: &ChannelSpec{ID: "sky", ContactProtocols: []string{"bluesky_user"}}, want: "channel contact prefix \"bluesky_user\" is held by the built-in plugin \"channel-bluesky\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := builtinChannelClaim(tc.channel); got != tc.want {
				t.Fatalf("builtinChannelClaim = %q, want %q", got, tc.want)
			}
		})
	}
}
