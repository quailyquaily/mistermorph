package consolecmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// liveAuthServer is a console that started with the password the config at path saves.
func liveAuthServer(t *testing.T, path, password string) *server {
	t.Helper()
	cfg := serveConfig{configPath: path, password: password, sessionTTL: time.Hour}
	srv := &server{cfg: cfg, sessions: newSessionStore(""), limiter: newLoginLimiter()}
	if password != "" {
		verifier, err := newPasswordVerifier(password, "")
		if err != nil {
			t.Fatal(err)
		}
		srv.password = verifier
	}
	t.Cleanup(func() { srv.sessions.Close() })
	return srv
}

func liveAuthSave(t *testing.T, srv *server, token, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/console/settings", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.withAuth(srv.handleConsoleSettings)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save %s: status = %d: %s", body, rec.Code, rec.Body.String())
	}
}

func liveAuthPasswordRequired(t *testing.T, srv *server) (required, unavailable bool) {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.handleAuthConfig(rec, httptest.NewRequest(http.MethodGet, "/api/auth/config", nil))
	var out struct {
		PasswordRequired  bool `json:"password_required"`
		ConfigUnavailable bool `json:"config_unavailable"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out.PasswordRequired, out.ConfigUnavailable
}

// liveAuthLogin logs in and gives the status and the session's token.
func liveAuthLogin(t *testing.T, srv *server, body string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.handleLogin(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body)))
	var out struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.NewDecoder(rec.Body).Decode(&out)
	return rec.Code, out.AccessToken
}

func liveAuthGuarded(srv *server, token string) int {
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.withAuth(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"ok": true}) })(rec, req)
	return rec.Code
}

// A password cleared or set in Settings is the running console's login at once, not at a restart.
func TestSettingsPasswordChangeIsLiveAtOnce(t *testing.T) {
	path := consoleUserYAMLConfig(t, "console:\n  password: old-password\n")
	srv := liveAuthServer(t, path, "old-password")
	srv.limiter.delayMin, srv.limiter.delayMax = 0, 0

	status, token := liveAuthLogin(t, srv, `{"password":"old-password"}`)
	if status != http.StatusOK || token == "" {
		t.Fatalf("login with the starting password: status = %d", status)
	}
	if required, _ := liveAuthPasswordRequired(t, srv); !required {
		t.Fatal("password_required = false at the start")
	}
	if got := liveAuthGuarded(srv, ""); got != http.StatusUnauthorized {
		t.Fatalf("no token at the start: status = %d, want 401", got)
	}

	liveAuthSave(t, srv, token, `{"clear_password":true}`)
	if required, unavailable := liveAuthPasswordRequired(t, srv); required || unavailable {
		t.Fatalf("after clearing: password_required = %v, config_unavailable = %v; want false, false", required, unavailable)
	}
	if got := liveAuthGuarded(srv, ""); got != http.StatusOK {
		t.Fatalf("no token after clearing: status = %d, want 200", got)
	}
	if status, token := liveAuthLogin(t, srv, `{}`); status != http.StatusOK || token == "" {
		t.Fatalf("login without a password after clearing: status = %d", status)
	}
	if !srv.authState().disabled() || srv.authState().verifier != nil {
		t.Fatalf("after clearing: %+v", srv.authState())
	}

	// An open console takes the save without a token.
	liveAuthSave(t, srv, "", `{"new_password":"new-password"}`)
	if required, unavailable := liveAuthPasswordRequired(t, srv); !required || unavailable {
		t.Fatalf("after setting: password_required = %v, config_unavailable = %v; want true, false", required, unavailable)
	}
	if got := liveAuthGuarded(srv, ""); got != http.StatusUnauthorized {
		t.Fatalf("no token after setting: status = %d, want 401", got)
	}
	for _, wrong := range []string{`{"password":"old-password"}`, `{}`} {
		if status, _ := liveAuthLogin(t, srv, wrong); status != http.StatusUnauthorized {
			t.Fatalf("login %s after setting: status = %d, want 401", wrong, status)
		}
	}
	status, token = liveAuthLogin(t, srv, `{"password":"new-password"}`)
	if status != http.StatusOK || token == "" {
		t.Fatalf("login with the new password: status = %d", status)
	}
	if got := liveAuthGuarded(srv, token); got != http.StatusOK {
		t.Fatalf("the new session: status = %d, want 200", got)
	}

	// And once more: the new password replaces a password set live, not only the starting one.
	liveAuthSave(t, srv, token, `{"new_password":"third-password"}`)
	if status, _ := liveAuthLogin(t, srv, `{"password":"new-password"}`); status != http.StatusUnauthorized {
		t.Fatalf("login with the replaced password: status = %d, want 401", status)
	}
	if status, _ := liveAuthLogin(t, srv, `{"password":"third-password"}`); status != http.StatusOK {
		t.Fatalf("login with the third password: status = %d", status)
	}
}

// A save that changes no password leaves the login the console started with as it is.
func TestSettingsSaveWithoutPasswordKeepsStartingAuth(t *testing.T) {
	path := consoleUserYAMLConfig(t, "console:\n  password: old-password\n")
	srv := liveAuthServer(t, path, "old-password")
	_, token := liveAuthLogin(t, srv, `{"password":"old-password"}`)
	liveAuthSave(t, srv, token, `{"guard":{"enabled":true}}`)
	if srv.liveAuth.Load() != nil {
		t.Fatalf("live auth was replaced: %+v", srv.authState())
	}
}

func TestSyncAuthFromSavedConfig(t *testing.T) {
	const hash = "$2a$10$abcdefghijklmnopqrstuuJ8Qy1h2uQ0b3wq6pH8m5c8mJ0m1m2m3"
	for _, tc := range []struct {
		name string
		// start is the policy the console started with; saved the config as it is now.
		start        serveConfig
		saved        string
		env          map[string]string
		wantErr      bool
		wantDisabled bool
		wantLocked   bool
		wantPassword string
		wantHash     string
	}{
		{name: "cleared", start: serveConfig{password: "old"}, saved: "console:\n  listen: 127.0.0.1:1\n", wantDisabled: true},
		{name: "set", start: serveConfig{password: "old"}, saved: "console:\n  password_hash: \"" + hash + "\"\n", wantHash: hash},
		{name: "a locked console whose saved password still cannot be read stays locked", start: serveConfig{authUnavailable: "unset"},
			saved: "console:\n  password: \"${FT349_CONSOLE_PW_UNSET}\"\n", wantLocked: true},
		{name: "a password that turns unreadable locks, and does not open", start: serveConfig{password: "old"},
			saved: "console:\n  password: \"${FT349_CONSOLE_PW_UNSET}\"\n", wantLocked: true},
		{name: "a locked console is unlocked into the password now saved", start: serveConfig{authUnavailable: "unset"},
			saved: "console:\n  password_hash: \"" + hash + "\"\n", wantHash: hash},
		{name: "a locked console is opened by a config that saves no password", start: serveConfig{authUnavailable: "unset"},
			saved: "console:\n  listen: 127.0.0.1:1\n", wantDisabled: true},
		{name: "a config that cannot be parsed locks", start: serveConfig{password: "old"}, saved: "console: [\n", wantLocked: true},
		{name: "a password from the environment", start: serveConfig{authUnavailable: "unset"},
			saved: "console:\n  password: \"${FT349_CONSOLE_PW}\"\n", env: map[string]string{"FT349_CONSOLE_PW": "from-env"}, wantPassword: "from-env"},
		{name: "a hash no verifier can be made of keeps the policy in force", start: serveConfig{password: "old"},
			saved: "console:\n  password_hash: not-bcrypt\n", wantErr: true, wantPassword: "old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writePolicyConfig(t, tc.saved)
			tc.start.configPath = path
			srv := &server{cfg: tc.start}
			if tc.start.password != "" {
				srv.password, _ = newPasswordVerifier(tc.start.password, "")
			}
			err := srv.syncAuthFromSavedConfig(context.Background(), path, &policySecretSource{env: tc.env})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			got := srv.authState()
			if got.disabled() != tc.wantDisabled || got.locked() != tc.wantLocked {
				t.Fatalf("disabled, locked = %v, %v; want %v, %v (%+v)", got.disabled(), got.locked(), tc.wantDisabled, tc.wantLocked, got)
			}
			if got.password != tc.wantPassword || got.passwordHash != tc.wantHash {
				t.Fatalf("password, hash = %q, %q; want %q, %q", got.password, got.passwordHash, tc.wantPassword, tc.wantHash)
			}
			if wantVerifier := !tc.wantDisabled && !tc.wantLocked; (got.verifier != nil) != wantVerifier {
				t.Fatalf("verifier = %v, want one: %v", got.verifier, wantVerifier)
			}
			if tc.wantPassword != "" && !got.verifier.Verify(tc.wantPassword) {
				t.Fatalf("the verifier does not take %q", tc.wantPassword)
			}
		})
	}
}

// Logins and guarded requests go on while passwords are saved: for the race detector.
func TestLiveAuthIsReadWhileSaved(t *testing.T) {
	path := consoleUserYAMLConfig(t, "console:\n  password: old-password\n")
	srv := liveAuthServer(t, path, "old-password")
	srv.limiter.delayMin, srv.limiter.delayMax = 0, 0
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for i := 0; i < 4; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				liveAuthGuarded(srv, "")
				rec := httptest.NewRecorder()
				srv.handleAuthConfig(rec, httptest.NewRequest(http.MethodGet, "/api/auth/config", nil))
				_ = srv.authState().verifier.Verify("x")
			}
		}()
	}
	for i := 0; i < 3; i++ {
		if err := srv.syncAuthFromSavedConfig(context.Background(), path, nil); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPut, "/api/console/settings", strings.NewReader(`{"clear_password":true}`))
		srv.handleConsoleSettings(httptest.NewRecorder(), req)
	}
	close(stop)
	readers.Wait()
	if !srv.authState().disabled() {
		t.Fatalf("after clearing: %+v", srv.authState())
	}
}
