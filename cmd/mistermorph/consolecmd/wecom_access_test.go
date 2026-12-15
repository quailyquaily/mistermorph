package consolecmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/spf13/viper"
)

// Exercise the signed-in status handler before pairing. Use only temporary
// folders with no network connection or live credentials.
func TestWeComOwnerAccessStatus(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(folder, alias); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"active", "empty-workspace", "no-host", "no-shell", "no-approvals", "state", "cache", "missing", "no-guard", "no-redaction", "chat", "standard"} {
		t.Run(name, func(t *testing.T) {
			v := viper.New()
			state, cache := t.TempDir(), t.TempDir()
			v.Set("file_state_dir", state)
			v.Set("file_cache_dir", cache)
			v.Set("workspace_dir", t.TempDir())
			v.Set("wecom.confirmed_owner", name != "standard")
			v.Set("wecom.confirmed_chat", name == "chat")
			v.Set("guard.enabled", name != "no-guard")
			v.Set("guard.redaction.enabled", name != "no-redaction")
			v.Set("guard.approvals.enabled", name != "no-approvals")
			v.Set("wecom.host_actions", name != "no-host")
			v.Set("tools.bash.enabled", name != "no-shell")
			workspace := alias
			switch name {
			case "state":
				workspace = state
			case "cache":
				workspace = cache
			case "missing":
				workspace = filepath.Join(folder, "missing")
			case "empty-workspace":
				workspace = ""
			}
			v.Set("wecom.owner_workspace", workspace)
			r := prepareWeCom(v, true)
			s := &server{cfg: serveConfig{password: "fixture"}, managed: &managedRuntimeSupervisor{wecom: r}}
			w := httptest.NewRecorder()
			s.handleWeCom(w, httptest.NewRequest(http.MethodGet, "/settings/wecom", nil))
			var view wecom.Status
			if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || json.Unmarshal(w.Body.Bytes(), &view) != nil {
				t.Fatal("unexpected status", w.Code)
			}
			for _, private := range []string{state, cache, alias, "fixture"} {
				if strings.Contains(w.Body.String(), private) {
					t.Fatal("raw or private settings exposed")
				}
			}
			access := view.OwnerAccess
			switch name {
			case "chat", "standard", "state", "cache", "missing", "no-guard", "no-redaction":
				if access != nil || strings.Contains(w.Body.String(), "owner_access") || strings.Contains(w.Body.String(), folder) {
					t.Fatal("reported grants outside a valid owner policy")
				}
				return
			}
			if access == nil || !view.ConfirmedOwner {
				t.Fatal("incomplete status for known grants")
			}
			wantDir := folder
			if workspace == "" {
				wantDir = ""
			}
			if access.Workspace != wantDir || access.Commands != (name == "active") {
				t.Fatal("incorrect file or command gate", access)
			}
			if !view.DelayedDelivery {
				t.Fatal("expected delayed delivery in owner mode")
			}
		})
	}
}
