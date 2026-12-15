package consolecmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configsettings"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/spf13/viper"
)

func TestWeComOwnerModeOptIn(t *testing.T) {
	fields := configsettings.ConsoleFields()
	set := func(key string) ([]byte, error) {
		return configsettings.Apply(nil, configsettings.Update{Changes: map[string]json.RawMessage{key: json.RawMessage("true")}}, fields)
	}
	raw, err := set("wecom.confirmed_owner")
	if err != nil {
		t.Fatal(err)
	}
	view, err := configsettings.View(raw, fields)
	if err != nil || view.Values["wecom.confirmed_owner"] != true {
		t.Fatal("owner mode not exposed", err)
	}
	for _, path := range []string{"wecom.hands_free_text_shares", "wecom.hands_free_time_verified", "wecom.owner_workspace", "wecom.host_actions", "wecom.allowed_peers", "wecom.freshness_verified", "wecom.verified_proactive_limit", "wecom.heartbeat"} {
		if _, ok := view.Values[path]; ok {
			t.Fatal("exposed unrelated permission", path)
		}
	}
	for _, tc := range []struct {
		before, after string
		changed       bool
	}{
		{"", string(raw), true}, {string(raw), "wecom: {confirmed_chat: true}", true}, {string(raw), "wecom: {confirmed_owner: true}", false}, {"wecom: {confirmed_owner: false}", "", false},
	} {
		got, err := wecomChatChanged([]byte(tc.before), []byte(tc.after))
		if err != nil || got != tc.changed {
			t.Error("mode transition", tc, err)
		}
	}
}

func TestWeComOwnerToolPolicy(t *testing.T) {
	root, workspace := t.TempDir(), t.TempDir()
	for _, name := range []string{"chat", "missing-guard", "missing-redaction", "no-delivery", "no-approval", "no-host", "no-shell", "overlap", "enabled"} {
		t.Run(name, func(t *testing.T) {
			v := viper.New()
			v.Set("file_state_dir", root)
			v.Set("wecom.confirmed_owner", true)
			v.Set("wecom.confirmed_chat", name == "chat")
			v.Set("wecom.freshness_verified", true)
			v.Set("guard.enabled", name != "missing-guard")
			v.Set("guard.redaction.enabled", name != "missing-redaction")
			v.Set("guard.approvals.enabled", name != "no-approval")
			v.Set("wecom.host_actions", name != "no-host")
			v.Set("tools.bash.enabled", name != "no-shell")
			v.Set("tools.bash.elevation.enabled", true)
			if name != "no-delivery" {
				v.Set("wecom.verified_proactive_limit", 512)
			}
			r := prepareWeCom(v, true, nil)
			if r.ConfirmedOwner() != (name != "chat") {
				t.Fatal("effective owner mode")
			}
			dir := workspace
			if name == "overlap" {
				dir = root
			}
			reg, err := wecomTools(v, runtimepaths.Paths{StateDir: root}, dir, r, wecom.Request{})
			if err != nil {
				t.Fatal(err)
			}
			if name == "chat" || name == "missing-guard" || name == "missing-redaction" || name == "overlap" {
				if len(reg.All()) != 0 {
					t.Fatal("unexpected tool")
				}
				return
			}
			read, ok := reg.Get("read_file")
			if !ok {
				t.Fatal("missing workspace reader")
			}
			if _, err := read.Execute(context.Background(), map[string]any{"path": "../other"}); err == nil {
				t.Fatal("read outside workspace")
			}
			shell, ok := reg.Get("bash")
			if ok != (name == "enabled") {
				t.Fatal("wrong command gate")
			}
			if !ok {
				return
			}
			scoped := shell.(scopedWeComBash)
			if scoped.tool.Elevation.Enabled || len(scoped.tool.InjectedEnvVars) != 0 {
				t.Fatal("unexpected shell privileges")
			}
			if _, err := shell.Execute(context.Background(), map[string]any{"cmd": "pwd"}); err == nil {
				t.Fatal("unapproved command")
			}
			if _, err := scoped.ApprovalPreview(context.Background(), map[string]any{"cmd": "pwd", "keep_running": true}); err == nil {
				t.Fatal("unexpected command parameters")
			}
		})
	}
}

func TestWeComWorkspaceIsolation(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{root, root}, {root, child}, {child, root}, {alias, root}, {alias, child}, {root, filepath.Join(root, "missing")}} {
		if wecomSeparateDirs(pair[0], pair[1]) {
			t.Fatal("overlapping folders accepted", pair)
		}
	}
	if !wecomSeparateDirs(root, t.TempDir()) {
		t.Fatal("separate workspace disabled")
	}
}

func TestWeComOwnerSeparateWorkspace(t *testing.T) {
	paths := runtimepaths.Paths{StateDir: t.TempDir(), CacheDir: t.TempDir()}
	v := viper.New()
	v.Set("workspace_dir", t.TempDir())
	if dir, err := wecomOwnerWorkspace(v, paths); err != nil || dir != "" {
		t.Fatal("implicit workspace")
	}
	for _, dir := range []string{"relative", paths.StateDir, filepath.Dir(paths.StateDir), paths.CacheDir} {
		v.Set("wecom.owner_workspace", dir)
		if _, err := wecomOwnerWorkspace(v, paths); err == nil {
			t.Fatal("unsafe owner workspace")
		}
	}
	v.Set("wecom.owner_workspace", t.TempDir())
	dir, err := wecomOwnerWorkspace(v, paths)
	if err != nil || dir == "" {
		t.Fatal(err)
	}
	tool := scopedWeComBash{root: dir, runtime: wecom.NewRuntime(t.TempDir(), wecom.Config{ConfirmedOwner: true}, nil)}
	for _, cmd := range []string{"pwd\npwd", " pwd", "cd workspace_dir", "pwd\u202e"} {
		if _, err := tool.ApprovalPreview(context.Background(), map[string]any{"cmd": cmd}); err == nil {
			t.Fatal("unsafe preview")
		}
	}
	if preview, err := tool.ApprovalPreview(context.Background(), map[string]any{"cmd": "pwd"}); err != nil || preview.Summary != "Working directory: "+dir+"\nCommand: pwd" {
		t.Fatal("incomplete preview")
	}
}
