package consolecmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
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
			path := consoleUserYAMLConfig(t, "console:\n  managed_runtimes: [wecom]\n  "+tc.auth+"\nwecom: {confirmed_owner: true, hands_free: true}\n")
			ch := wecom.NewRuntime(t.TempDir(), wecom.Config{Enabled: true, ConfirmedOwner: true, HandsFree: true}, nil)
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
	if !weComMacSupported {
		t.Skip("Mac bridge")
	}
	r, _, _, _, _ := newConsoleLifecyclePersistenceTestRuntime(t)
	defer r.consoleExecutionState.close()
	r.runner = runtimecore.NewConversationRunner(r.workersCtx, make(chan struct{}, 1), 1, func(context.Context, string, consoleLocalTaskJob) { t.Error("unexpected launch") }, runtimecore.ConversationRunnerOptions[string, consoleLocalTaskJob]{})
	v := r.generation.reader
	v.Set("console.password", "fixture")
	for _, k := range []string{"guard.enabled", "guard.redaction.enabled", "memories.enabled"} {
		v.Set(k, true)
	}
	if r.weComBridge(v) != nil {
		t.Fatal("saved password alone enabled an unauthenticated process")
	}
	r.wecomAuthActive = true
	if r.weComBridge(v) == nil {
		t.Fatal("protected bridge unavailable")
	}
	for _, k := range []string{"guard.enabled", "guard.redaction.enabled", "memories.enabled", "console.password"} {
		old := v.Get(k)
		v.Set(k, "")
		if r.weComBridge(v) != nil {
			t.Fatalf("bridge without %s", k)
		}
		v.Set(k, old)
	}
}
