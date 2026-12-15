package consolecmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/spf13/viper"
)

// Exercise the signed-in status handler before pairing. Use only temporary
// folders and a local node with no network connection or live credentials.
func TestWeComOwnerAccessStatus(t *testing.T) {
	// Isolate fallback paths, too, if a setting is ever renamed or misspelled.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	node, err := agentlink.NewNode(agentlink.Options{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	const instance = "inst_1234567890abcdef1234567890abcdef"
	const other = "inst_0123456789abcdef0123456789abcdef"
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(folder, alias); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"passive-empty", "passive-reads", "invalid-limit", "active", "empty-workspace", "no-node", "no-host", "no-shell", "no-approvals", "state", "cache", "missing", "no-guard", "no-redaction", "chat", "legacy"} {
		t.Run(name, func(t *testing.T) {
			v := viper.New()
			state, cache := t.TempDir(), t.TempDir()
			v.Set("file_state_dir", state)
			v.Set("file_cache_dir", cache)
			v.Set("workspace_dir", t.TempDir())
			v.Set("wecom.confirmed_owner", name != "legacy")
			v.Set("wecom.confirmed_chat", name == "chat")
			v.Set("guard.enabled", name != "no-guard")
			v.Set("guard.redaction.enabled", name != "no-redaction")
			v.Set("guard.approvals.enabled", name != "no-approvals")
			v.Set("wecom.host_actions", name != "no-host")
			v.Set("tools.bash.enabled", name != "no-shell")
			v.Set("wecom.allowed_peers", []string{"Sam=" + instance, "Ada=" + other, "Self=" + node.InstanceID(), "bad name=" + other, "Conflict=" + instance, "Conflict=" + other, "Missing=bad"})
			v.Set("wecom.verified_proactive_limit", 512)
			if strings.HasPrefix(name, "passive-") {
				v.Set("wecom.verified_proactive_limit", 0)
			} else if name == "invalid-limit" {
				v.Set("wecom.verified_proactive_limit", 20481)
			}
			workspace := alias
			switch name {
			case "state":
				workspace = state
			case "cache":
				workspace = cache
			case "missing":
				workspace = filepath.Join(folder, "missing")
			case "empty-workspace", "passive-empty":
				workspace = ""
			}
			v.Set("wecom.owner_workspace", workspace)
			peerNode := node
			if name == "no-node" {
				peerNode = nil
			}
			r := prepareWeCom(v, true, peerNode)
			s := &server{cfg: serveConfig{password: "fixture"}, managed: &managedRuntimeSupervisor{wecom: r}}
			w := httptest.NewRecorder()
			s.handleWeCom(w, httptest.NewRequest(http.MethodGet, "/settings/wecom", nil))
			var view wecom.Status
			if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || json.Unmarshal(w.Body.Bytes(), &view) != nil {
				t.Fatal("unexpected status", w.Code)
			}
			for _, private := range []string{state, cache, alias, "inst_", "fixture"} {
				if strings.Contains(w.Body.String(), private) {
					t.Fatal("raw or private settings exposed")
				}
			}
			access := view.OwnerAccess
			switch name {
			case "chat", "legacy", "state", "cache", "missing", "no-guard", "no-redaction":
				if access != nil || strings.Contains(w.Body.String(), "owner_access") || strings.Contains(w.Body.String(), folder) {
					t.Fatal("reported grants outside a valid owner policy")
				}
				return
			}
			if access == nil || access.Peers == nil || !view.ConfirmedOwner {
				t.Fatal("incomplete status for known grants")
			}
			wantDir := folder
			if workspace == "" {
				wantDir = ""
			}
			if access.Workspace != wantDir || access.Commands != (name == "active" || name == "no-node") {
				t.Fatal("incorrect file or command gate", access)
			}
			delayed := !strings.HasPrefix(name, "passive-") && name != "invalid-limit"
			var peers []string
			if delayed && name != "no-node" {
				peers = []string{"Ada", "Sam"}
			}
			if view.DelayedDelivery != delayed || !slices.Equal(access.Peers, peers) {
				t.Fatal("incorrect delivery or peer gate", access)
			}
		})
	}
}
