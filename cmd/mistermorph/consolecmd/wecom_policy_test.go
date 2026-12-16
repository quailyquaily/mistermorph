package consolecmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/wecom"
)

// Use a real Console session, settings serializer and config writer. Missing
// fixture bot credentials let Run initialize locally without opening a socket.
func TestWeComSignedInPolicySave(t *testing.T) {
	for _, tc := range []struct {
		name, auth, body string
		pause            bool
	}{
		{"clear", "password: fixture", `{"clear_password":true}`, true},
		{"clear hash", "password_hash: fixture", `{"clear_password":true}`, true},
		{"reset", "password: fixture", `{"reset":["console.password"]}`, true},
		{"guard", "password: fixture", `{"guard":{"enabled":false}}`, true},
		{"redaction", "password: fixture", `{"guard":{"redaction":{"enabled":false}}}`, true},
		{"config guard", "password: fixture", `{"config_changes":{"guard.enabled":false}}`, true},
		{"config redaction", "password: fixture", `{"config_changes":{"guard.redaction.enabled":false}}`, true},
		{"rotate", "password: fixture", `{"new_password":"new-fixture"}`, false},
		{"unchanged defaults", "password: fixture", `{"guard":{"enabled":true}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			path := consoleUserYAMLConfig(t, "console:\n  managed_runtimes: [wecom]\n  "+tc.auth+"\nwecom: {confirmed_owner: true}\n")
			ch := wecom.NewRuntime(t.TempDir(), wecom.Config{Enabled: true, ConfirmedOwner: true}, nil)
			if err := ch.Run(ctx); err != nil {
				t.Fatal(err)
			}
			srv := &server{cfg: serveConfig{configPath: path, password: "fixture"}, sessions: newSessionStore(""), managed: &managedRuntimeSupervisor{wecom: ch}}
			defer srv.sessions.Close()
			token, _, err := srv.sessions.Create(time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			put := func(auth bool) int {
				req := httptest.NewRequest(http.MethodPut, "/api/settings/console", strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
				if auth {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				w := httptest.NewRecorder()
				srv.withAuth(srv.handleConsoleSettings)(w, req)
				return w.Code
			}
			check := func(paused bool) {
				t.Helper()
				v, e := ch.View(ctx)
				if e != nil || (v.Connection == "disabled") != paused || srv.wecomPolicyPending != paused {
					t.Fatalf("unexpected fence: status=%s pending=%v err=%v", v.Connection, srv.wecomPolicyPending, e)
				}
			}
			if put(false) != http.StatusUnauthorized {
				t.Fatal("accepted anonymous write")
			}
			check(false)
			if code := put(true); code != http.StatusOK {
				t.Fatalf("settings save failed: %d", code)
			}
			check(tc.pause) // No poller; this must already have happened.
			if !tc.pause {
				return
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(data, []byte("\nworkspace_dir: relative-path\n")...), 0600); err != nil {
				t.Fatal(err)
			}
			if srv.reloadRuntimeConfig() == nil {
				t.Fatal("invalid reload unexpectedly succeeded")
			}
			srv.reloadManagedRuntimesForLogin()
			if srv.managed.pendingPrepared != nil {
				t.Fatal("restarted stale config")
			}
			check(true)
		})
	}
}

func TestWeComConsoleRequiresLiveAuthentication(t *testing.T) {
	r, _, _, _, _ := newConsoleLifecyclePersistenceTestRuntime(t)
	defer r.consoleExecutionState.close()
	r.runner = runtimecore.NewConversationRunner(r.workersCtx, make(chan struct{}, 1), 1, func(context.Context, string, consoleLocalTaskJob) { t.Error("unexpected launch") }, runtimecore.ConversationRunnerOptions[string, consoleLocalTaskJob]{})
	v := r.generation.reader
	v.Set("console.password", "fixture")
	for _, k := range []string{"guard.enabled", "guard.redaction.enabled"} {
		v.Set(k, true)
	}
	if r.weComBridge(v) != nil {
		t.Fatal("saved password alone enabled an unauthenticated process")
	}
	r.wecomAuthActive = true
	if r.weComBridge(v) == nil {
		t.Fatal("protected bridge unavailable")
	}
	for _, k := range []string{"guard.enabled", "guard.redaction.enabled", "console.password"} {
		old := v.Get(k)
		v.Set(k, "")
		if r.weComBridge(v) != nil {
			t.Fatalf("bridge without %s", k)
		}
		v.Set(k, old)
	}
}

func TestWeComFileReloadRevokesBeforeOtherRuntimePrepareFails(t *testing.T) {
	for _, tc := range []struct {
		name           string
		initialConfig  wecom.Config
		updatedYAML    string
		wantDisabled   bool
		wantPending    bool
		wantKeepActive bool
	}{
		{
			name:          "remove wecom while another runtime fails prepare",
			initialConfig: wecom.Config{Enabled: true, Bot: "", Secret: "", Heartbeat: true},
			updatedYAML:   "console:\n  managed_runtimes: [unsupported_channel]\n  password: fixture\nwecom:\n  heartbeat: true\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "rotate secret while another runtime fails prepare",
			initialConfig: wecom.Config{Enabled: true, Bot: "", Secret: ""},
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nwecom:\n  bot_secret: rotated-secret\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "switch standard to chat-only while another runtime fails prepare",
			initialConfig: wecom.Config{Enabled: true, Bot: "", Secret: ""},
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nwecom:\n  confirmed_chat: true\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "switch confirmed_owner to chat-only while another runtime fails prepare",
			initialConfig: wecom.Config{Enabled: true, ConfirmedOwner: true, Bot: "", Secret: ""},
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nwecom:\n  confirmed_owner: true\n  confirmed_chat: true\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "disable heartbeat while another runtime fails prepare",
			initialConfig: wecom.Config{Enabled: true, Heartbeat: true, Bot: "", Secret: ""},
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nwecom:\n  heartbeat: false\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:           "unchanged wecom when another runtime fails prepare",
			initialConfig:  wecom.Config{Enabled: true, Bot: "", Secret: ""},
			updatedYAML:    "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\n",
			wantDisabled:   false,
			wantPending:    false,
			wantKeepActive: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			path := consoleUserYAMLConfig(t, tc.updatedYAML)
			ch := wecom.NewRuntime(t.TempDir(), tc.initialConfig, nil)
			if err := ch.Run(ctx); err != nil {
				t.Fatal(err)
			}
			vBefore, err := ch.View(ctx)
			if err != nil || vBefore.Connection == "disabled" {
				t.Fatalf("expected active initial runtime, got status=%s err=%v", vBefore.Connection, err)
			}
			srv := &server{
				cfg:     serveConfig{configPath: path, password: "fixture"},
				managed: &managedRuntimeSupervisor{wecom: ch},
			}
			if err := srv.reloadRuntimeConfig(); err == nil {
				t.Fatal("expected reloadRuntimeConfig to fail on unsupported_channel")
			}
			vAfter, err := ch.View(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if (vAfter.Connection == "disabled") != tc.wantDisabled || srv.wecomPolicyPending != tc.wantPending {
				t.Fatalf("after failed reload: status=%s pending=%v, want disabled=%v pending=%v",
					vAfter.Connection, srv.wecomPolicyPending, tc.wantDisabled, tc.wantPending)
			}
		})
	}
}

func TestWeComConfigLoadFailureDisablesAllModes(t *testing.T) {
	for _, tc := range []struct {
		name               string
		initialConfig      wecom.Config
		yamlForNonexistent func(missingWorkspace string) string
		wantOwnerSuspended bool
	}{
		{
			name:          "standard mode with wecom removed and nonexistent workspace",
			initialConfig: wecom.Config{Enabled: true},
			yamlForNonexistent: func(missing string) string {
				return "console:\n  managed_runtimes: []\n  password: fixture\nworkspace_dir: " + missing + "\n"
			},
		},
		{
			name:          "standard mode with invalid yaml",
			initialConfig: wecom.Config{Enabled: true},
			yamlForNonexistent: func(string) string {
				return "console: [\n"
			},
		},
		{
			name:          "confirmed_chat mode with nonexistent workspace",
			initialConfig: wecom.Config{Enabled: true, ConfirmedChat: true},
			yamlForNonexistent: func(missing string) string {
				return "console:\n  managed_runtimes: []\n  password: fixture\nworkspace_dir: " + missing + "\n"
			},
		},
		{
			name:          "confirmed_owner mode with nonexistent workspace",
			initialConfig: wecom.Config{Enabled: true, ConfirmedOwner: true},
			yamlForNonexistent: func(missing string) string {
				return "console:\n  managed_runtimes: []\n  password: fixture\nworkspace_dir: " + missing + "\n"
			},
			wantOwnerSuspended: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			missingWorkspace := filepath.Join(t.TempDir(), "does-not-exist")
			path := consoleUserYAMLConfig(t, tc.yamlForNonexistent(missingWorkspace))
			ch := wecom.NewRuntime(t.TempDir(), tc.initialConfig, nil)
			if err := ch.Run(ctx); err != nil {
				t.Fatal(err)
			}
			vBefore, err := ch.View(ctx)
			if err != nil || vBefore.Connection == "disabled" {
				t.Fatalf("expected active initial runtime, got status=%s err=%v", vBefore.Connection, err)
			}
			srv := &server{
				cfg:     serveConfig{configPath: path, password: "fixture"},
				managed: &managedRuntimeSupervisor{wecom: ch},
			}
			if err := srv.reloadRuntimeConfig(); err == nil {
				t.Fatal("expected reloadRuntimeConfig to fail")
			}
			vAfter, err := ch.View(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if vAfter.Connection != "disabled" || !srv.wecomPolicyPending {
				t.Fatalf("after config load failure: status=%s pending=%v, want disabled and pending=true",
					vAfter.Connection, srv.wecomPolicyPending)
			}
			if ch.OwnerSuspended() != tc.wantOwnerSuspended {
				t.Fatalf("OwnerSuspended()=%v, want %v", ch.OwnerSuspended(), tc.wantOwnerSuspended)
			}
			srv.reloadManagedRuntimesForLogin()
			if srv.managed.pendingPrepared != nil {
				t.Fatal("login reload restarted stale config while wecomPolicyPending was set")
			}
		})
	}
}

func TestWeComFileReloadRevokesWorkspaceAndReadFilePolicyChanges(t *testing.T) {
	wsA := t.TempDir()
	wsB := t.TempDir()
	for _, tc := range []struct {
		name          string
		initialConfig wecom.Config
		initialYAML   string
		updatedYAML   string
		wantDisabled  bool
		wantPending   bool
	}{
		{
			name:          "standard mode default workspace cleared",
			initialConfig: wecom.Config{Enabled: true},
			initialYAML:   "console:\n  managed_runtimes: [wecom]\n  password: fixture\nworkspace_dir: " + wsA + "\n",
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "standard mode workspace changed",
			initialConfig: wecom.Config{Enabled: true},
			initialYAML:   "console:\n  managed_runtimes: [wecom]\n  password: fixture\nworkspace_dir: " + wsA + "\n",
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nworkspace_dir: " + wsB + "\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "standard mode read_file deny_paths narrowed",
			initialConfig: wecom.Config{Enabled: true},
			initialYAML:   "console:\n  managed_runtimes: [wecom]\n  password: fixture\nworkspace_dir: " + wsA + "\n",
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nworkspace_dir: " + wsA + "\ntools:\n  read_file:\n    deny_paths: [config.yaml, .env]\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "standard mode read_file max_bytes narrowed",
			initialConfig: wecom.Config{Enabled: true},
			initialYAML:   "console:\n  managed_runtimes: [wecom]\n  password: fixture\nworkspace_dir: " + wsA + "\n",
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nworkspace_dir: " + wsA + "\ntools:\n  read_file:\n    max_bytes: 1024\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "standard mode bash deny_paths narrowed",
			initialConfig: wecom.Config{Enabled: true},
			initialYAML:   "console:\n  managed_runtimes: [wecom]\n  password: fixture\nworkspace_dir: " + wsA + "\n",
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nworkspace_dir: " + wsA + "\ntools:\n  bash:\n    deny_paths: [/etc/shadow]\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "confirmed_owner mode read_file deny_paths narrowed",
			initialConfig: wecom.Config{Enabled: true, ConfirmedOwner: true},
			initialYAML:   "console:\n  managed_runtimes: [wecom]\n  password: fixture\nwecom:\n  confirmed_owner: true\n",
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nwecom:\n  confirmed_owner: true\ntools:\n  read_file:\n    deny_paths: [config.yaml, secrets]\n",
			wantDisabled:  true,
			wantPending:   true,
		},
		{
			name:          "standard mode workspace and read_file unchanged",
			initialConfig: wecom.Config{Enabled: true},
			initialYAML:   "console:\n  managed_runtimes: [wecom]\n  password: fixture\nworkspace_dir: " + wsA + "\n",
			updatedYAML:   "console:\n  managed_runtimes: [wecom, unsupported_channel]\n  password: fixture\nworkspace_dir: " + wsA + "\n",
			wantDisabled:  false,
			wantPending:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			path := consoleUserYAMLConfig(t, tc.initialYAML)
			oldReader, err := loadConsoleRuntimeConfig(path, nil)
			if err != nil {
				t.Fatalf("load initial config: %v", err)
			}
			ch := wecom.NewRuntime(t.TempDir(), tc.initialConfig, nil)
			if err := ch.Run(ctx); err != nil {
				t.Fatal(err)
			}
			vBefore, err := ch.View(ctx)
			if err != nil || vBefore.Connection == "disabled" {
				t.Fatalf("expected active initial runtime, got status=%s err=%v", vBefore.Connection, err)
			}
			if err := os.WriteFile(path, []byte(tc.updatedYAML), 0o600); err != nil {
				t.Fatal(err)
			}
			srv := &server{
				cfg:     serveConfig{configPath: path, password: "fixture"},
				managed: &managedRuntimeSupervisor{wecom: ch, configReader: oldReader},
			}
			if err := srv.reloadRuntimeConfig(); err == nil {
				t.Fatal("expected reloadRuntimeConfig to fail on unsupported_channel")
			}
			vAfter, err := ch.View(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if (vAfter.Connection == "disabled") != tc.wantDisabled || srv.wecomPolicyPending != tc.wantPending {
				t.Fatalf("after failed reload: status=%s pending=%v, want disabled=%v pending=%v",
					vAfter.Connection, srv.wecomPolicyPending, tc.wantDisabled, tc.wantPending)
			}
		})
	}
}
