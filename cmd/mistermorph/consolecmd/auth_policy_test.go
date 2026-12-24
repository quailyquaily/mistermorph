package consolecmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/spf13/viper"
)

const testPasswordSecretID = "console_password_secret_0001"

// policySecretSource is a secret source whose OS store can be switched off, like a locked keychain.
type policySecretSource struct {
	env         map[string]string
	osSecrets   map[string]string
	unavailable bool
}

func (s *policySecretSource) LookupEnv(name string) (string, bool) {
	value, ok := s.env[name]
	return value, ok
}

func (s *policySecretSource) GetAWSSecretString(context.Context, string) (string, error) {
	return "", secref.ErrAWSSecretNotFound
}

func (s *policySecretSource) GetOSSecretString(_ context.Context, id string) (string, error) {
	if s.unavailable {
		return "", secref.ErrOSStoreUnavailable
	}
	value, ok := s.osSecrets[id]
	if !ok {
		return "", secref.ErrOSSecretNotFound
	}
	return value, nil
}

func writePolicyConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveConsoleAuthPolicy(t *testing.T) {
	t.Parallel()
	const brokenOther = "telegram:\n  bot_token: \"${secret:another_secret_that_is_gone_01}\"\n"
	source := func() *policySecretSource {
		return &policySecretSource{
			env:       map[string]string{"CONSOLE_PW": "from-env"},
			osSecrets: map[string]string{testPasswordSecretID: "$2a$10$fromthekeychain"},
		}
	}
	for _, tc := range []struct {
		name         string
		config       string
		missing      bool
		loaded       [2]string
		unavailable  bool
		wantPassword string
		wantHash     string
		wantLocked   bool
	}{
		{name: "the loaded password is used as it is", config: "console:\n  password: other\n", loaded: [2]string{"loaded", ""}, wantPassword: "loaded"},
		{name: "a saved password survives a setting that does not resolve", config: "console:\n  password: hunter2\n" + brokenOther, wantPassword: "hunter2"},
		{name: "a saved hash survives a setting that does not resolve", config: "console:\n  password_hash: \"$2a$10$saved\"\n" + brokenOther, wantHash: "$2a$10$saved"},
		{name: "a password from the environment", config: "console:\n  password: \"${CONSOLE_PW}\"\n" + brokenOther, wantPassword: "from-env"},
		{name: "a password from an unset environment variable locks", config: "console:\n  password: \"${CONSOLE_PW_UNSET}\"\n", wantLocked: true},
		{name: "a hash in the OS secret store", config: "console:\n  password_hash: \"${secret:" + testPasswordSecretID + "}\"\n" + brokenOther, wantHash: "$2a$10$fromthekeychain"},
		{name: "a hash in an OS secret store that is unavailable locks", config: "console:\n  password_hash: \"${secret:" + testPasswordSecretID + "}\"\n", unavailable: true, wantLocked: true},
		{name: "a hash whose secret is gone locks", config: "console:\n  password_hash: \"${secret:console_password_secret_gone}\"\n", wantLocked: true},
		{name: "a config that does not parse locks", config: "console: [oops\n", wantLocked: true},
		{name: "no saved password is an open console, whatever else is broken", config: brokenOther},
		{name: "a blank saved password is an open console", config: "console:\n  password: \"\"\n  password_hash: \"  \"\n"},
		{name: "no saved config is a first run", missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "absent.yaml")
			if !tc.missing {
				path = writePolicyConfig(t, tc.config)
			}
			src := source()
			src.unavailable = tc.unavailable
			got := resolveConsoleAuthPolicy(context.Background(), path, tc.loaded[0], tc.loaded[1], src)
			if (got.unavailable != "") != tc.wantLocked {
				t.Fatalf("unavailable = %q, want locked %v", got.unavailable, tc.wantLocked)
			}
			if got.password != tc.wantPassword || got.passwordHash != tc.wantHash {
				t.Fatalf("password, hash = %q, %q; want %q, %q", got.password, got.passwordHash, tc.wantPassword, tc.wantHash)
			}
			cfg := serveConfig{password: got.password, passwordHash: got.passwordHash, authUnavailable: got.unavailable}
			wantOpen := !tc.wantLocked && tc.wantPassword == "" && tc.wantHash == ""
			if cfg.authDisabled() != wantOpen {
				t.Fatalf("authDisabled() = %v, want %v", cfg.authDisabled(), wantOpen)
			}
		})
	}
}

// A console that had a password keeps it when its config stops loading at a start (the OS secret
// store is unavailable for another setting), and is as it was once the config loads again.
func TestLoadServeConfigKeepsThePasswordWhenTheConfigDoesNotLoad(t *testing.T) {
	path := writePolicyConfig(t, "console:\n  password: hunter2\ntelegram:\n  bot_token: \"${secret:another_secret_that_is_gone_01}\"\n")
	t.Setenv("HOME", t.TempDir())
	for _, loaded := range []bool{false, true} {
		viper.Reset()
		t.Cleanup(viper.Reset)
		viper.Set("config", path)
		viper.Set("file_state_dir", t.TempDir())
		if loaded {
			viper.Set("console.password", "hunter2")
		}
		// Not loaded: the console is on defaults only, as in repair mode.
		cfg, err := loadServeConfig(newServeCmd())
		if err != nil {
			t.Fatalf("loadServeConfig() error = %v", err)
		}
		if cfg.authDisabled() || cfg.authLocked() || cfg.password != "hunter2" {
			t.Fatalf("loaded %v: authDisabled %v, authLocked %v, password %q; want the saved password", loaded, cfg.authDisabled(), cfg.authLocked(), cfg.password)
		}
		srv, err := newServer(cfg)
		if err != nil {
			t.Fatalf("newServer() error = %v", err)
		}
		t.Cleanup(func() {
			srv.localRuntime.Close()
			_ = srv.sessions.Close()
		})
		h := srv.handler()
		me := httptest.NewRecorder()
		h.ServeHTTP(me, httptest.NewRequest(http.MethodGet, "/api/auth/me", nil))
		if me.Code != http.StatusUnauthorized {
			t.Fatalf("loaded %v: /auth/me without a session = %d, want 401", loaded, me.Code)
		}
		login := httptest.NewRecorder()
		h.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"hunter2"}`)))
		if login.Code != http.StatusOK {
			t.Fatalf("loaded %v: login with the saved password = %d, want 200", loaded, login.Code)
		}
	}
}

func TestLockedConsoleTakesNoLoginAndKeepsSessions(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	sessions := newSessionStore(stateDir)
	defer func() { _ = sessions.Close() }()
	srv := &server{
		cfg: serveConfig{
			basePath:        "/",
			sessionTTL:      time.Hour,
			stateDir:        stateDir,
			authUnavailable: "console.password_hash cannot be read: os secret store unavailable",
		},
		sessions: sessions,
		limiter:  newLoginLimiter(),
	}
	h := srv.handler()
	do := func(method, path, body, token string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}

	if rec, _ := do(http.MethodGet, "/api/auth/me", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("/auth/me without a session = %d, want 401", rec.Code)
	}
	if rec, _ := do(http.MethodPost, "/api/auth/renew", "", ""); rec.Code == http.StatusOK {
		t.Fatalf("/auth/renew without a session = %d, want a refusal", rec.Code)
	}
	rec, out := do(http.MethodGet, "/api/auth/config", "", "")
	if rec.Code != http.StatusOK || out["password_required"] != true || out["config_unavailable"] != true {
		t.Fatalf("/auth/config = %d %v, want password_required and config_unavailable", rec.Code, out)
	}
	for _, body := range []string{`{}`, `{"password":""}`, `{"password":"anything"}`} {
		rec, out := do(http.MethodPost, "/api/auth/login", body, "")
		if rec.Code != http.StatusServiceUnavailable || out["code"] != authConfigUnavailableCode || out["access_token"] != nil {
			t.Fatalf("login %s = %d %v, want 503 %s", body, rec.Code, out, authConfigUnavailableCode)
		}
	}
	// A session from before the config stopped loading still works, so its owner can repair it.
	token, _, err := sessions.Create(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec, _ := do(http.MethodGet, "/api/auth/me", "", token); rec.Code != http.StatusOK {
		t.Fatalf("/auth/me with an earlier session = %d, want 200", rec.Code)
	}
}
