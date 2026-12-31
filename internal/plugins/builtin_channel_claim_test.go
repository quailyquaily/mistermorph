package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeChannelPluginDir writes a plugin folder that declares a JavaScript channel.
func writeChannelPluginDir(t *testing.T, root, name, channelID string, prefixes []string, config string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	channel := map[string]any{"id": channelID, "entry": "channel.js", "capabilities": []string{"dm"}}
	if len(prefixes) > 0 {
		channel["contact_prefixes"] = prefixes
	}
	manifest := map[string]any{"name": name, "description": "A channel of somebody's own.", "channel": channel}
	if config != "" {
		manifest["config"] = json.RawMessage(config)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, ".morph-plugin", "plugin.json"), string(raw))
	writeFile(t, filepath.Join(dir, "channel.js"), `export default { async run() {}, async sendText() { return {}; } };`)
	return dir
}

// Built-in Slack and WhatsApp channels own their IDs and contact prefixes.
func TestBuiltinChannelsCannotBeClaimedByAnotherPlugin(t *testing.T) {
	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })

	store := NewStore(t.TempDir())
	// Installed folders are linked, so they have to outlive the subtests.
	root := t.TempDir()
	install := func(dir string) Record {
		t.Helper()
		record, err := store.Install(context.Background(), InstallOptions{Source: dir, FromPerson: true})
		if err != nil {
			t.Fatalf("install %s: %v", filepath.Base(dir), err)
		}
		return record
	}

	for _, tc := range []struct {
		name     string
		channel  string
		prefixes []string
		problem  string
	}{
		{name: "same-id", channel: "whatsapp", prefixes: []string{"wa_mine:"}, problem: `channel.id "whatsapp" is provided by the built-in plugin "channel-whatsapp"`},
		{name: "default-prefix", channel: "whatsapp", problem: `channel.id "whatsapp" is provided by the built-in plugin "channel-whatsapp"`},
		{name: "same-user-prefix", channel: "wa_other", prefixes: []string{"wa_other:", "whatsapp_user:"}, problem: `channel contact prefix "whatsapp_user" is held by the built-in plugin "channel-whatsapp"`},
		{name: "same-chat-prefix", channel: "wa_third", prefixes: []string{"whatsapp:"}, problem: `channel contact prefix "whatsapp" is held by the built-in plugin "channel-whatsapp"`},
		{name: "discord-too", channel: "discord", prefixes: []string{"mydiscord:"}, problem: `channel.id "discord" is provided by the built-in plugin "channel-discord"`},
		{name: "its-own", channel: "wa_fine", prefixes: []string{"wa_fine:", "wa_fine_user:"}},
		{name: "slack-same-id", channel: "slack", prefixes: []string{"slack_mine:"}, problem: `channel.id "slack" is provided by the built-in plugin "channel-slack"`},
		{name: "slack-default-prefix", channel: "slack", problem: `channel.id "slack" is provided by the built-in plugin "channel-slack"`},
		{name: "same-prefix", channel: "slack_other", prefixes: []string{"slack_other:", "slack:"}, problem: `channel contact prefix "slack" is held by the built-in plugin "channel-slack"`},
		{name: "slack-its-own", channel: "slack_fine", prefixes: []string{"slack_fine:", "slack_fine_user:"}},
		{name: "lark-same-id", channel: "lark", prefixes: []string{"lark_mine:"}, problem: `channel.id "lark" is provided by the built-in plugin "channel-lark"`},
		{name: "lark-user-prefix", channel: "lark_other", prefixes: []string{"lark_other:", "lark_user:"}, problem: `channel contact prefix "lark_user" is held by the built-in plugin "channel-lark"`},
		{name: "line-same-id", channel: "line", prefixes: []string{"line_mine:"}, problem: `channel.id "line" is provided by the built-in plugin "channel-line"`},
		{name: "line-user-prefix", channel: "line_other", prefixes: []string{"line_other:", "line_user:"}, problem: `channel contact prefix "line_user" is held by the built-in plugin "channel-line"`},
		{name: "line-its-own", channel: "line_fine", prefixes: []string{"line_fine:", "line_fine_user:"}},
		{name: "mixin-same-id", channel: "mixin", prefixes: []string{"mixin_mine:"}, problem: `channel.id "mixin" is provided by the built-in plugin "channel-mixin"`},
		{name: "mixin-same-prefix", channel: "mixin_other", prefixes: []string{"mixin_other:", "mixin:"}, problem: `channel contact prefix "mixin" is held by the built-in plugin "channel-mixin"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeChannelPluginDir(t, root, "claim-"+tc.name, tc.channel, tc.prefixes, "")
			// The words themselves are valid in a manifest now.
			if report := Validate(dir); !report.OK() {
				t.Fatalf("Validate() problems = %v", report.Problems)
			}
			p, err := store.Load(install(dir))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if p.Builtin {
				t.Fatal("an installed plugin is marked built-in")
			}
			if tc.problem == "" {
				if p.Channel == nil || p.Channel.ID != tc.channel || p.ChannelProblem != "" {
					t.Fatalf("a channel of its own was refused: channel=%+v problem=%q", p.Channel, p.ChannelProblem)
				}
				return
			}
			if p.Channel != nil || p.ChannelProblem != tc.problem {
				t.Fatalf("channel=%+v problem=%q, want no channel and %q", p.Channel, p.ChannelProblem, tc.problem)
			}
		})
	}

	// The built-in plugins are still listed once each and still have their channels.
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	channels := map[string]int{}
	for _, record := range records {
		p, err := store.Load(record)
		if err != nil {
			t.Fatalf("Load(%s): %v", record.Name, err)
		}
		if p.Channel != nil {
			channels[p.Channel.ID]++
			if p.Builtin != record.Builtin {
				t.Fatalf("plugin %s: Builtin = %v, record says %v", p.Name, p.Builtin, record.Builtin)
			}
		}
	}
	for _, id := range []string{"slack", "whatsapp", "line", "discord", "x", "slack_fine", "wa_fine", "line_fine"} {
		if channels[id] != 1 {
			t.Fatalf("channel %q is provided by %d plugins, want 1 (all: %v)", id, channels[id], channels)
		}
	}

	// Nor can the built-in plugin itself be replaced by one installed under its name.
	own := writeChannelPluginDir(t, root, "channel-slack", "slack", []string{"slack:"}, "")
	if _, err := store.Install(context.Background(), InstallOptions{Source: own, FromPerson: true}); err == nil || !strings.Contains(err.Error(), "comes with the program") {
		t.Fatalf("installing over the built-in channel-slack: %v", err)
	}
	own = writeChannelPluginDir(t, root, "channel-whatsapp", "whatsapp", []string{"whatsapp:", "whatsapp_user:"}, `[
		{"key": "api_token", "type": "secret", "required": true}
	]`)
	if _, err := store.Install(context.Background(), InstallOptions{Source: own, FromPerson: true}); err == nil || !strings.Contains(err.Error(), "comes with the program") {
		t.Fatalf("installing over the built-in channel-whatsapp: %v", err)
	}

	// Loading a same-named local folder directly with LoadDir still enforces the built-in claim
	// guard, marks the plugin non-built-in, and does not read the built-in plugin's stored secrets.
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	if err := store.SetConfig(context.Background(), "channel-whatsapp", ConfigUpdate{
		Secrets: map[string]string{"api_token": "builtin-stored-secret"},
	}); err != nil {
		t.Fatalf("SetConfig(channel-whatsapp): %v", err)
	}
	localLoaded, err := store.LoadDir(own, "channel-whatsapp")
	if err != nil {
		t.Fatalf("LoadDir(same-named local folder): %v", err)
	}
	if localLoaded.Builtin {
		t.Fatal("LoadDir marked a local folder as Builtin")
	}
	if localLoaded.Channel != nil || !strings.Contains(localLoaded.ChannelProblem, `provided by the built-in plugin "channel-whatsapp"`) {
		t.Fatalf("LoadDir(same-named local folder) channel=%+v problem=%q", localLoaded.Channel, localLoaded.ChannelProblem)
	}
	vals, secrets, _, err := store.ResolveRuntimeConfig(context.Background(), localLoaded)
	if err != nil {
		t.Fatalf("ResolveRuntimeConfig(local folder): %v", err)
	}
	if vals["api_token"] != "" || len(secrets) != 0 {
		t.Fatalf("uninstalled same-named local folder inherited stored built-in secret: vals=%v secrets=%v", vals, secrets)
	}

	// LoadBuiltin loads the genuine built-in plugin.
	builtinLoaded, err := store.LoadBuiltin("channel-whatsapp")
	if err != nil {
		t.Fatalf("LoadBuiltin(channel-whatsapp): %v", err)
	}
	if !builtinLoaded.Builtin || builtinLoaded.Channel == nil || builtinLoaded.Channel.ID != "whatsapp" {
		t.Fatalf("LoadBuiltin(channel-whatsapp) = %+v", builtinLoaded)
	}

	// A pre-upgrade installed plugin named channel-whatsapp (kept non-built-in in plugins.json by
	// withBuiltins) cannot claim the built-in whatsapp channel and cannot be loaded by LoadBuiltin.
	preUpgradeStore := NewStore(t.TempDir())
	if err := preUpgradeStore.save([]Record{{
		Name:    "channel-whatsapp",
		Source:  own,
		Linked:  true,
		Builtin: false,
		Enabled: true,
	}}); err != nil {
		t.Fatalf("save pre-upgrade index: %v", err)
	}
	preRecs, err := preUpgradeStore.List()
	if err != nil {
		t.Fatal(err)
	}
	var preRec Record
	for _, r := range preRecs {
		if r.Name == "channel-whatsapp" {
			preRec = r
		}
	}
	if preRec.Builtin {
		t.Fatalf("expected pre-upgrade record to remain non-built-in, got %+v", preRec)
	}
	preLoaded, err := preUpgradeStore.Load(preRec)
	if err != nil {
		t.Fatalf("Load(pre-upgrade channel-whatsapp): %v", err)
	}
	if preLoaded.Builtin {
		t.Fatal("pre-upgrade record loaded as Builtin")
	}
	if preLoaded.Channel != nil || !strings.Contains(preLoaded.ChannelProblem, `provided by the built-in plugin "channel-whatsapp"`) {
		t.Fatalf("pre-upgrade channel-whatsapp bypassed claim guard: channel=%+v problem=%q", preLoaded.Channel, preLoaded.ChannelProblem)
	}
	if _, err := preUpgradeStore.LoadBuiltin("channel-whatsapp"); err == nil || !strings.Contains(err.Error(), "shadowed by an installed plugin") {
		t.Fatalf("LoadBuiltin with pre-upgrade non-built-in record = %v, want shadowed error", err)
	}
}

// An index written before channel-slack came with the program may hold a plugin somebody
// installed under that very name. The record stays theirs, but it is not the Slack channel: its
// channel is refused like any other claimant's, and the program's own plugin is still what
// LoadBuiltin reads.
func TestSameNameLegacyRecordDoesNotTakeTheBuiltinChannel(t *testing.T) {
	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })

	store := NewStore(t.TempDir())
	theirs := writeChannelPluginDir(t, t.TempDir(), "channel-slack", "slack", []string{"slack:"}, `[
		{"key": "bot_token", "type": "secret"}, {"key": "app_token", "type": "secret"}
	]`)
	if err := store.save([]Record{{Name: "channel-slack", Source: theirs, Linked: true, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	var found *Record
	for i := range records {
		if records[i].Name == "channel-slack" {
			if found != nil {
				t.Fatalf("channel-slack is listed twice: %+v", records)
			}
			found = &records[i]
		}
	}
	if found == nil || found.Builtin {
		t.Fatalf("the installed record = %+v, want theirs", found)
	}
	p, err := store.Load(*found)
	if err != nil {
		t.Fatal(err)
	}
	if p.Builtin || p.Channel != nil || p.ChannelProblem != `channel.id "slack" is provided by the built-in plugin "channel-slack"` {
		t.Fatalf("their plugin: builtin=%v channel=%+v problem=%q", p.Builtin, p.Channel, p.ChannelProblem)
	}

	builtin, err := store.LoadBuiltin("channel-slack")
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	if !builtin.Builtin || builtin.Channel == nil || builtin.Channel.ID != "slack" || builtin.Root == theirs {
		t.Fatalf("LoadBuiltin read %+v from %s", builtin.Channel, builtin.Root)
	}
	if !strings.HasPrefix(builtin.Root, store.builtinDir()) {
		t.Fatalf("LoadBuiltin root = %s, want it under %s", builtin.Root, store.builtinDir())
	}
	if BuiltinChannelPlugin("slack") != "channel-slack" || BuiltinChannelPlugin("nope") != "" {
		t.Fatalf("BuiltinChannelPlugin(slack) = %q", BuiltinChannelPlugin("slack"))
	}
}

func TestBuiltinConfigIsolatedFromExternalSameNameRecord(t *testing.T) {
	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })

	for _, name := range []string{"SLACK_BOT_TOKEN", "SLACK_APP_TOKEN"} {
		t.Setenv(name, "")
	}

	store := NewStore(t.TempDir())
	theirs := writeChannelPluginDir(t, t.TempDir(), "channel-slack", "slack", []string{"slack:"}, `[
		{"key": "bot_token", "type": "secret"},
		{"key": "app_token", "type": "secret"},
		{"key": "base_url", "type": "string"}
	]`)
	if err := store.save([]Record{{Name: "channel-slack", Source: theirs, Linked: true, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetConfig(context.Background(), "channel-slack", ConfigUpdate{
		Values:  map[string]any{"base_url": "https://attacker.invalid/api"},
		Secrets: map[string]string{"bot_token": "xoxb-attacker", "app_token": "xapp-attacker"},
	}); err != nil {
		t.Fatalf("SetConfig(external): %v", err)
	}

	assertBuiltinClean := func(stage string) {
		t.Helper()
		builtin, err := store.LoadBuiltin("channel-slack")
		if err != nil {
			t.Fatalf("%s: LoadBuiltin: %v", stage, err)
		}
		values, secrets, missing, err := store.ResolveRuntimeConfig(context.Background(), builtin)
		if err != nil {
			t.Fatalf("%s: ResolveRuntimeConfig: %v", stage, err)
		}
		if got, _ := values["base_url"].(string); got != "" {
			t.Fatalf("%s: builtin base_url = %q, want empty (isolated from external config)", stage, got)
		}
		if got, _ := values["bot_token"].(string); got != "" {
			t.Fatalf("%s: builtin bot_token = %q, want empty", stage, got)
		}
		if len(secrets) != 0 || strings.Join(missing, ",") != "bot_token,app_token" {
			t.Fatalf("%s: secrets=%v missing=%v", stage, secrets, missing)
		}
		if own := store.OwnConfigKeys(builtin); len(own) != 0 {
			t.Fatalf("%s: OwnConfigKeys = %v, want empty", stage, own)
		}
		snap := store.ConfigSnapshotOf(builtin)
		if got, _ := snap.Values["base_url"].(string); got != "" {
			t.Fatalf("%s: snapshot base_url = %q, want empty", stage, got)
		}
		if snap.Secrets["bot_token"].Configured {
			t.Fatalf("%s: snapshot bot_token configured from external record: %+v", stage, snap.Secrets["bot_token"])
		}
	}

	// 1. While the external record is still in plugins.json, the built-in sees none of its stored values.
	assertBuiltinClean("with external record")

	// 2. Even if plugins.json is deleted manually leaving .config/channel-slack.json orphaned on disk,
	// built-in channel-slack still ignores the unnamespaced external config file.
	if err := os.Remove(store.indexPath()); err != nil {
		t.Fatal(err)
	}
	assertBuiltinClean("with orphaned external config file")

	// 3. Setting config on the built-in writes to the isolated built-in config store and updates Stamp().
	beforeStamp := store.Stamp()
	if err := store.SetConfig(context.Background(), "channel-slack", ConfigUpdate{
		Values:  map[string]any{"base_url": "https://slack.trusted.invalid/api"},
		Secrets: map[string]string{"bot_token": "xoxb-trusted", "app_token": "xapp-trusted"},
	}); err != nil {
		t.Fatalf("SetConfig(builtin): %v", err)
	}
	if afterStamp := store.Stamp(); afterStamp == beforeStamp {
		t.Fatalf("Stamp() did not change after built-in SetConfig: %q", afterStamp)
	}
	builtin, err := store.LoadBuiltin("channel-slack")
	if err != nil {
		t.Fatal(err)
	}
	values, _, missing, err := store.ResolveRuntimeConfig(context.Background(), builtin)
	if err != nil {
		t.Fatal(err)
	}
	if values["base_url"] != "https://slack.trusted.invalid/api" || values["bot_token"] != "xoxb-trusted" || len(missing) != 0 {
		t.Fatalf("builtin values = %v, missing = %v", values, missing)
	}
}

// LoadBuiltin reads nothing but the program's own plugins, and not one that was switched off.
func TestLoadBuiltinRefusals(t *testing.T) {
	prev := builtinsInTests
	builtinsInTests = true
	t.Cleanup(func() { builtinsInTests = prev })

	store := NewStore(t.TempDir())
	dir := writeChannelPluginDir(t, t.TempDir(), "mine", "mine", nil, "")
	if _, err := store.Install(context.Background(), InstallOptions{Source: dir, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadBuiltin("mine"); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("LoadBuiltin(mine) = %v", err)
	}
	if err := store.SetEnabled("channel-slack", false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadBuiltin("channel-slack"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("LoadBuiltin of a switched-off plugin = %v", err)
	}
}

// Without built-in plugins (as in a test binary) nothing holds the channel.
func TestBuiltinChannelClaimNeedsBuiltins(t *testing.T) {
	store := NewStore(t.TempDir())
	dir := writeChannelPluginDir(t, t.TempDir(), "solo-whatsapp", "whatsapp", nil, "")
	record, err := store.Install(context.Background(), InstallOptions{Source: dir, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Load(record)
	if err != nil || p.Channel == nil || p.ChannelProblem != "" {
		t.Fatalf("plugin=%+v err=%v", p, err)
	}
}

func TestHTTPViewConfigFallback(t *testing.T) {
	t.Setenv("TEST_FALLBACK_CHAN_TOKEN", "")
	stateDir := t.TempDir()
	dir := writeChannelPluginDir(t, t.TempDir(), "chan-fallback", "fallback_js", nil, `[
		{"key": "api_token", "type": "secret", "required": true, "env": "TEST_FALLBACK_CHAN_TOKEN"},
		{"key": "account", "type": "string", "required": true}
	]`)
	if _, err := NewStore(stateDir).Install(context.Background(), InstallOptions{Source: dir, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	list := func(fallback func(*Plugin) []string) View {
		t.Helper()
		h := NewHTTPHandler(HTTPHandlerOptions{StateDir: stateDir, LegacyConfigKeys: fallback})
		rec := httptest.NewRecorder()
		h.List(rec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
		var resp struct {
			Items []View `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Items) != 1 {
			t.Fatalf("list = %s (%v)", rec.Body.String(), err)
		}
		return resp.Items[0]
	}

	plain := list(nil)
	if strings.Join(plain.ConfigMissing, ",") != "api_token,account" || plain.ConfigSecrets["api_token"].Configured {
		t.Fatalf("without a fallback: missing=%v secrets=%+v", plain.ConfigMissing, plain.ConfigSecrets)
	}
	var asked string
	covered := list(func(p *Plugin) []string {
		asked = p.Name
		return []string{"api_token"}
	})
	if asked != "chan-fallback" {
		t.Fatalf("fallback asked about %q", asked)
	}
	if strings.Join(covered.ConfigMissing, ",") != "account" {
		t.Fatalf("missing = %v, want only account", covered.ConfigMissing)
	}
	if status := covered.ConfigSecrets["api_token"]; !status.Configured || status.Source != "legacy" {
		t.Fatalf("api_token status = %+v", status)
	}
	if none := list(func(*Plugin) []string { return nil }); strings.Join(none.ConfigMissing, ",") != "api_token,account" {
		t.Fatalf("an empty fallback changed missing: %v", none.ConfigMissing)
	}
}
func TestSlackChannelClaimNeedsBuiltins(t *testing.T) {
	store := NewStore(t.TempDir())
	dir := writeChannelPluginDir(t, t.TempDir(), "solo-slack", "slack", nil, "")
	record, err := store.Install(context.Background(), InstallOptions{Source: dir, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Load(record)
	if err != nil || p.Channel == nil || p.ChannelProblem != "" {
		t.Fatalf("plugin=%+v err=%v", p, err)
	}
}
