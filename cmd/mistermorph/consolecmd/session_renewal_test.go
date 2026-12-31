package consolecmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/websocket"
)

type controlledClock struct {
	mu  sync.Mutex
	now time.Time
}

func newControlledClock(start time.Time) *controlledClock {
	return &controlledClock{now: start.UTC()}
}

func (c *controlledClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *controlledClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

func (c *controlledClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t.UTC()
}

func TestSessionStoreRenewSlidingInactivityAndThrottle(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		persistent bool
	}{
		{name: "sqlite", persistent: true},
		{name: "memory", persistent: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
			stateDir := ""
			if tc.persistent {
				stateDir = t.TempDir()
			}
			store := newSessionStore(stateDir)
			store.now = clock.Now
			defer func() { _ = store.Close() }()

			ttl := 7 * 24 * time.Hour
			token, initialExpiry, err := store.Create(ttl)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			wantInitial := clock.Now().Add(ttl)
			if !initialExpiry.Equal(wantInitial) {
				t.Fatalf("initial expiry = %s, want %s", initialExpiry, wantInitial)
			}

			// Rapid activity within the 10-minute write-throttle window must not write or move expiry.
			for _, delta := range []time.Duration{time.Minute, 4 * time.Minute, 4*time.Minute + 59*time.Second} {
				clock.Advance(delta)
				exp, renewed, ok := store.Renew(token, ttl)
				if !ok {
					t.Fatalf("Renew at %s unexpectedly failed", clock.Now())
				}
				if renewed {
					t.Fatalf("Renew at %s wrote inside throttle window (exp=%s)", clock.Now(), exp)
				}
				if !exp.Equal(initialExpiry) {
					t.Fatalf("expiry changed inside throttle window: got=%s want=%s", exp, initialExpiry)
				}
			}

			// Crossing the 10-minute threshold persists a new expiry.
			clock.Advance(time.Second)
			exp1, renewed, ok := store.Renew(token, ttl)
			if !ok || !renewed {
				t.Fatalf("Renew at 10m = (%s, %v, %v), want renewed=true, ok=true", exp1, renewed, ok)
			}
			if want := clock.Now().Add(ttl); !exp1.Equal(want) {
				t.Fatalf("renewed expiry = %s, want %s", exp1, want)
			}

			// Continued periodic activity across 20 days keeps the same token live well past the original 7-day expiry.
			lastExp := exp1
			for i := 0; i < 6; i++ {
				clock.Advance(3 * 24 * time.Hour)
				exp, didRenew, valid := store.Renew(token, ttl)
				if !valid || !didRenew {
					t.Fatalf("day %d renew = (%s, %v, %v), want valid & renewed", (i+1)*3, exp, didRenew, valid)
				}
				if !exp.After(lastExp) {
					t.Fatalf("expiry did not advance monotonically: prev=%s got=%s", lastExp, exp)
				}
				lastExp = exp
			}

			// Just before the inactivity window ends, the session is still valid without renewing.
			clock.Set(lastExp.Add(-time.Second))
			if got, ok := store.Validate(token); !ok || !got.Equal(lastExp) {
				t.Fatalf("Validate 1s before expiry = (%s, %v), want (%s, true)", got, ok, lastExp)
			}

			// At exact expiry timestamp, session expires and Renew must never revive it.
			clock.Set(lastExp)
			if _, ok := store.Validate(token); ok {
				t.Fatal("Validate succeeded at exact expiry")
			}
			if _, renewed, ok := store.Renew(token, ttl); ok || renewed {
				t.Fatalf("Renew revived expired session: renewed=%v ok=%v", renewed, ok)
			}
			if store.db != nil {
				var rows int
				if err := store.db.QueryRow(`SELECT COUNT(*) FROM console_sessions`).Scan(&rows); err != nil || rows != 0 {
					t.Fatalf("expired row left in agent.db: rows=%d err=%v", rows, err)
				}
			}
		})
	}
}

func TestSessionStoreRenewConfiguredTTLsAndMonotonicity(t *testing.T) {
	t.Parallel()

	t.Run("short_ttl_keeps_active_user_logged_in", func(t *testing.T) {
		t.Parallel()
		clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
		store := newSessionStore(t.TempDir())
		store.now = clock.Now
		defer func() { _ = store.Close() }()

		ttl := 20 * time.Second
		token, exp, err := store.Create(ttl)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		// minStep for 20s is 4s. Activity every 5s for a full minute (3x TTL) keeps session alive.
		for i := 0; i < 12; i++ {
			clock.Advance(5 * time.Second)
			nextExp, renewed, ok := store.Renew(token, ttl)
			if !ok || !renewed {
				t.Fatalf("step %d: Renew = (%s, %v, %v), want renewed=true ok=true", i, nextExp, renewed, ok)
			}
			if !nextExp.After(exp) {
				t.Fatalf("step %d: expiry did not advance: prev=%s next=%s", i, exp, nextExp)
			}
			exp = nextExp
		}
		// Inactivity for full TTL expires it.
		clock.Advance(ttl)
		if _, _, ok := store.Renew(token, ttl); ok {
			t.Fatal("expired short-TTL session was revived")
		}
	})

	t.Run("lowered_ttl_is_monotonic_and_raised_ttl_extends", func(t *testing.T) {
		t.Parallel()
		clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
		stateDir := t.TempDir()

		store1 := newSessionStore(stateDir)
		store1.now = clock.Now
		token, exp7d, err := store1.Create(7 * 24 * time.Hour)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		_ = store1.Close()

		// Restart with shorter TTL (24h): renewing 1 hour later must never shorten the 7-day expiry.
		clock.Advance(time.Hour)
		store2 := newSessionStore(stateDir)
		store2.now = clock.Now
		gotExp, renewed, ok := store2.Renew(token, 24*time.Hour)
		if !ok {
			t.Fatal("existing session rejected after TTL lowered")
		}
		if renewed || !gotExp.Equal(exp7d) {
			t.Fatalf("lowered TTL shortened/modified expiry: got=%s renewed=%v want=%s", gotExp, renewed, exp7d)
		}
		_ = store2.Close()

		// Restart with longer TTL (14d): renewing extends to now + 14d and persists.
		clock.Advance(time.Hour)
		store3 := newSessionStore(stateDir)
		store3.now = clock.Now
		got14d, renewed, ok := store3.Renew(token, 14*24*time.Hour)
		if !ok || !renewed {
			t.Fatalf("raised TTL Renew = (%s, %v, %v), want renewed=true ok=true", got14d, renewed, ok)
		}
		if want := clock.Now().Add(14 * 24 * time.Hour); !got14d.Equal(want) {
			t.Fatalf("raised TTL expiry = %s, want %s", got14d, want)
		}
		_ = store3.Close()

		// Verify persisted across restart.
		store4 := newSessionStore(stateDir)
		store4.now = clock.Now
		defer func() { _ = store4.Close() }()
		if persisted, valid := store4.Validate(token); !valid || !persisted.Equal(got14d) {
			t.Fatalf("persisted expiry after restart = (%s, %v), want (%s, true)", persisted, valid, got14d)
		}
	})
}

func TestSessionStoreRenewAlreadyIssuedAndLegacyImportedAcrossRestart(t *testing.T) {
	t.Parallel()

	stateDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(stateDir, "console"), 0o700); err != nil {
		t.Fatal(err)
	}
	baseNow := time.Now().UTC().Truncate(time.Second)
	legacyExpiry := baseNow.Add(2 * time.Hour)
	raw := `{"version":1,"sessions":{"` + tokenHash("legacy-live-token") + `":"` + legacyExpiry.Format(time.RFC3339Nano) + `"}}`
	if err := os.WriteFile(filepath.Join(stateDir, "console", "sessions.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	clock := newControlledClock(baseNow.Add(30 * time.Minute))
	store1 := newSessionStore(stateDir)
	store1.now = clock.Now
	exp, renewed, ok := store1.Renew("legacy-live-token", 7*24*time.Hour)
	if !ok || !renewed {
		t.Fatalf("legacy imported session Renew = (%s, %v, %v), want ok & renewed", exp, renewed, ok)
	}
	if want := clock.Now().Add(7 * 24 * time.Hour); !exp.Equal(want) {
		t.Fatalf("renewed legacy expiry = %s, want %s", exp, want)
	}
	_ = store1.Close()

	// Reopen store to verify persisted renewal survives restart.
	store2 := newSessionStore(stateDir)
	store2.now = clock.Now
	defer func() { _ = store2.Close() }()
	if got, valid := store2.Validate("legacy-live-token"); !valid || !got.Equal(exp) {
		t.Fatalf("after restart Validate = (%s, %v), want (%s, true)", got, valid, exp)
	}
}

func TestSessionStoreRenewNeverRevivesInvalidOrDeleted(t *testing.T) {
	t.Parallel()

	clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	store := newSessionStore(t.TempDir())
	store.now = clock.Now
	defer func() { _ = store.Close() }()

	if _, renewed, ok := store.Renew("", time.Hour); ok || renewed {
		t.Fatalf("empty token Renew = (%v, %v), want false", renewed, ok)
	}
	if _, renewed, ok := store.Renew("unknown-token", time.Hour); ok || renewed {
		t.Fatalf("unknown token Renew = (%v, %v), want false", renewed, ok)
	}

	token, _, err := store.Create(time.Hour)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	store.Delete(token)
	clock.Advance(20 * time.Minute)
	if _, renewed, ok := store.Renew(token, time.Hour); ok || renewed {
		t.Fatalf("deleted token revived by Renew: renewed=%v ok=%v", renewed, ok)
	}
	var rows int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM console_sessions`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("unexpected rows after invalid/deleted Renew: %d, %v", rows, err)
	}
}

func TestSessionStoreRenewConcurrencyAndLogoutRace(t *testing.T) {
	t.Parallel()

	clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	store := newSessionStore(t.TempDir())
	store.now = clock.Now
	defer func() { _ = store.Close() }()

	ttl := time.Hour
	token, initialExp, err := store.Create(ttl)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Phase 1: concurrent Renew + Validate while clock advances monotonically.
	var wg sync.WaitGroup
	var maxObserved atomic.Int64
	maxObserved.Store(initialExp.Unix())
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var prev time.Time
			for i := 0; i < 20; i++ {
				if id == 0 {
					clock.Advance(2 * time.Minute)
				}
				if exp, _, ok := store.Renew(token, ttl); ok {
					if !prev.IsZero() && exp.Before(prev) {
						t.Errorf("non-monotonic Renew expiry: prev=%s got=%s", prev, exp)
					}
					prev = exp
					for {
						cur := maxObserved.Load()
						if exp.Unix() <= cur || maxObserved.CompareAndSwap(cur, exp.Unix()) {
							break
						}
					}
				}
				_, _ = store.Validate(token)
			}
		}(g)
	}
	wg.Wait()

	finalExp, ok := store.Validate(token)
	if !ok {
		t.Fatal("active token expired during concurrent renewals")
	}
	if finalExp.Unix() < maxObserved.Load() {
		t.Fatalf("final persisted expiry %d < max observed %d", finalExp.Unix(), maxObserved.Load())
	}

	// Phase 2: concurrent Renew vs Delete (logout). Once Delete returns, token must never revive.
	var deleted atomic.Bool
	wg.Add(1)
	go func() {
		defer wg.Done()
		store.Delete(token)
		deleted.Store(true)
	}()
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if deleted.Load() {
					// After Delete completed, any subsequent Renew must fail.
					if _, _, ok := store.Renew(token, ttl); ok {
						t.Errorf("Renew succeeded after Delete completed")
					}
					continue
				}
				_, _, _ = store.Renew(token, ttl)
			}
		}()
	}
	wg.Wait()

	if _, ok := store.Validate(token); ok {
		t.Fatal("token revived after concurrent Delete + Renew")
	}
	if _, _, ok := store.Renew(token, ttl); ok {
		t.Fatal("Renew succeeded after concurrent Delete + Renew")
	}
}

func TestAuthRenewHTTPEndpointAndSecurityBoundaries(t *testing.T) {
	t.Parallel()

	clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	stateDir := t.TempDir()
	sessions := newSessionStore(stateDir)
	sessions.now = clock.Now
	defer func() { _ = sessions.Close() }()

	password, err := newPasswordVerifier("secret", "")
	if err != nil {
		t.Fatalf("newPasswordVerifier: %v", err)
	}
	srv := &server{
		cfg: serveConfig{
			basePath:   "/",
			password:   "secret",
			sessionTTL: 2 * time.Hour,
			stateDir:   stateDir,
		},
		password:      password,
		sessions:      sessions,
		streamTickets: newSessionStore(""),
		limiter:       newLoginLimiter(),
	}
	h := srv.handler()

	// Login to obtain a real session token.
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"secret"}`)))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d (%s)", loginRec.Code, loginRec.Body.String())
	}
	var loginPayload struct {
		AccessToken string `json:"access_token"`
		ExpiresAt   string `json:"expires_at"`
	}
	if err := json.NewDecoder(loginRec.Body).Decode(&loginPayload); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	token := loginPayload.AccessToken
	initialExp, err := time.Parse(time.RFC3339, loginPayload.ExpiresAt)
	if err != nil {
		t.Fatalf("parse login expires_at: %v", err)
	}

	// Unauthenticated POST & GET -> 401.
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/api/auth/renew", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s /api/auth/renew status = %d, want 401", method, rec.Code)
		}
	}

	// Token in URL query string (no Authorization header) must be rejected (no credentials in URL).
	clock.Advance(30 * time.Minute)
	urlCredRec := httptest.NewRecorder()
	h.ServeHTTP(urlCredRec, httptest.NewRequest(http.MethodPost, "/api/auth/renew?token="+token, nil))
	if urlCredRec.Code != http.StatusUnauthorized {
		t.Fatalf("query token status = %d, want 401", urlCredRec.Code)
	}

	// Authenticated GET /api/auth/renew -> 405 and must NOT renew.
	getReq := httptest.NewRequest(http.MethodGet, "/api/auth/renew", nil)
	getReq.Header.Set("Authorization", "Bearer "+token)
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("authenticated GET /api/auth/renew status = %d, want 405", getRec.Code)
	}
	if got, ok := sessions.Validate(token); !ok || !got.Equal(initialExp) {
		t.Fatalf("GET /api/auth/renew mutated session expiry: got=%s want=%s", got, initialExp)
	}

	// Authenticated POST /api/auth/renew extends expiry, preserves token, sets no-store, never echoes token.
	renewReq := httptest.NewRequest(http.MethodPost, "/api/auth/renew", nil)
	renewReq.Header.Set("Authorization", "Bearer "+token)
	renewRec := httptest.NewRecorder()
	h.ServeHTTP(renewRec, renewReq)
	if renewRec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/renew status = %d (%s)", renewRec.Code, renewRec.Body.String())
	}
	if cc := renewRec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	if vary := renewRec.Header().Get("Vary"); vary != "Authorization" {
		t.Fatalf("Vary = %q, want Authorization", vary)
	}
	if strings.Contains(renewRec.Body.String(), token) {
		t.Fatal("renew response leaked bearer token")
	}
	var renewPayload struct {
		OK            bool   `json:"ok"`
		Authenticated bool   `json:"authenticated"`
		ExpiresAt     string `json:"expires_at"`
	}
	if err := json.NewDecoder(renewRec.Body).Decode(&renewPayload); err != nil {
		t.Fatalf("decode renew: %v", err)
	}
	renewedExp, err := time.Parse(time.RFC3339, renewPayload.ExpiresAt)
	if err != nil {
		t.Fatalf("parse renewed expires_at: %v", err)
	}
	if !renewPayload.OK || !renewPayload.Authenticated || !renewedExp.Equal(clock.Now().Add(2*time.Hour)) {
		t.Fatalf("unexpected renew payload: %+v (want %s)", renewPayload, clock.Now().Add(2*time.Hour))
	}

	// Spoofed X-Console-Token-Expires-At header on /api/auth/me is overwritten with true expiry.
	meReq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+token)
	meReq.Header.Set("X-Console-Token-Expires-At", "2099-01-01T00:00:00Z")
	meRec := httptest.NewRecorder()
	h.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/me status = %d", meRec.Code)
	}
	var mePayload struct {
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.NewDecoder(meRec.Body).Decode(&mePayload); err != nil {
		t.Fatalf("decode /auth/me: %v", err)
	}
	if mePayload.ExpiresAt != renewedExp.Format(time.RFC3339) {
		t.Fatalf("/auth/me expires_at = %q, want %q", mePayload.ExpiresAt, renewedExp.Format(time.RFC3339))
	}

	// Logout revokes token; subsequent renew returns 401 and never revives.
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+token)
	logoutRec := httptest.NewRecorder()
	h.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout status = %d", logoutRec.Code)
	}
	afterLogoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/renew", nil)
	afterLogoutReq.Header.Set("Authorization", "Bearer "+token)
	afterLogoutRec := httptest.NewRecorder()
	h.ServeHTTP(afterLogoutRec, afterLogoutReq)
	if afterLogoutRec.Code != http.StatusUnauthorized {
		t.Fatalf("renew after logout status = %d, want 401", afterLogoutRec.Code)
	}
	if _, valid := sessions.Validate(token); valid {
		t.Fatal("logged-out token revived")
	}
}

func TestAuthRenewPassivePollingAndWebSocketsDoNotExtendSession(t *testing.T) {
	t.Parallel()

	clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	sessions := newSessionStore(t.TempDir())
	sessions.now = clock.Now
	defer func() { _ = sessions.Close() }()

	streamTickets := newSessionStore("")
	streamTickets.now = clock.Now

	password, err := newPasswordVerifier("secret", "")
	if err != nil {
		t.Fatalf("newPasswordVerifier: %v", err)
	}
	srv := &server{
		cfg: serveConfig{
			basePath:   "/",
			password:   "secret",
			sessionTTL: 30 * time.Minute,
		},
		password:         password,
		sessions:         sessions,
		streamTickets:    streamTickets,
		artifactPreviews: newArtifactPreviewStore(),
		limiter:          newLoginLimiter(),
		localRuntime: &consoleLocalRuntime{
			streamHub:       newConsoleStreamHub(),
			notificationHub: newConsoleNotificationHub(),
		},
	}

	httpServer := httptest.NewServer(srv.handler())
	defer func() {
		srv.webSockets.CloseAndWait()
		httpServer.Close()
	}()

	client := httpServer.Client()
	loginResp, err := client.Post(httpServer.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"secret"}`))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	var loginPayload struct {
		AccessToken string `json:"access_token"`
		ExpiresAt   string `json:"expires_at"`
	}
	if err := json.NewDecoder(loginResp.Body).Decode(&loginPayload); err != nil {
		_ = loginResp.Body.Close()
		t.Fatalf("decode login: %v", err)
	}
	_ = loginResp.Body.Close()
	token := loginPayload.AccessToken
	initialExp, _ := time.Parse(time.RFC3339, loginPayload.ExpiresAt)

	doAuth := func(method, path string) *http.Response {
		req, err := http.NewRequest(method, httpServer.URL+path, nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Do %s %s: %v", method, path, err)
		}
		return resp
	}

	// Advance past the write-throttle threshold (6m for 30m TTL) without explicit renewal.
	clock.Advance(20 * time.Minute)

	// 1. Passive polling endpoints must succeed but NOT extend the session.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/auth/me"},
		{http.MethodGet, "/api/endpoints"},
		{http.MethodGet, "/api/notifications/events?wait=0"},
	} {
		resp := doAuth(tc.method, tc.path)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s %s status = %d, want 200", tc.method, tc.path, resp.StatusCode)
		}
		if got, ok := sessions.Validate(token); !ok || !got.Equal(initialExp) {
			t.Fatalf("%s %s extended session expiry: got=%s want=%s", tc.method, tc.path, got, initialExp)
		}
	}

	// 2. Acquiring stream tickets and holding live WebSockets open must NOT extend the session.
	openWS := func(wsPath string) *websocket.Conn {
		tResp := doAuth(http.MethodPost, "/api/stream/ticket")
		var tp struct {
			Ticket string `json:"ticket"`
		}
		if err := json.NewDecoder(tResp.Body).Decode(&tp); err != nil {
			_ = tResp.Body.Close()
			t.Fatalf("decode stream ticket: %v", err)
		}
		_ = tResp.Body.Close()
		if tResp.StatusCode != http.StatusOK || tp.Ticket == "" {
			t.Fatalf("stream ticket status=%d ticket=%q", tResp.StatusCode, tp.Ticket)
		}
		wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http") + wsPath + tp.Ticket
		conn, _, err := websocket.DefaultDialer.DialContext(context.Background(), wsURL, nil)
		if err != nil {
			t.Fatalf("dial %s: %v", wsPath, err)
		}
		return conn
	}

	notifyConn := openWS("/api/notifications/ws?ticket=")
	defer func() { _ = notifyConn.Close() }()
	streamConn := openWS("/api/stream/ws?task_id=task-1&ticket=")
	defer func() { _ = streamConn.Close() }()

	if got, ok := sessions.Validate(token); !ok || !got.Equal(initialExp) {
		t.Fatalf("WebSocket ticket/connect extended session expiry: got=%s want=%s", got, initialExp)
	}

	// 3. Advance to the end of the 30-minute inactivity window while sockets remain open.
	clock.Advance(10 * time.Minute)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/auth/me"},
		{http.MethodGet, "/api/notifications/events?wait=0"},
		{http.MethodPost, "/api/stream/ticket"},
		{http.MethodPost, "/api/auth/renew"},
	} {
		resp := doAuth(tc.method, tc.path)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("after inactivity %s %s status = %d, want 401", tc.method, tc.path, resp.StatusCode)
		}
	}
}

func TestAuthRenewPasswordDisabledMode(t *testing.T) {
	t.Parallel()

	clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	stateDir := t.TempDir()
	sessions := newSessionStore(stateDir)
	sessions.now = clock.Now
	defer func() { _ = sessions.Close() }()

	srv := &server{
		cfg: serveConfig{
			basePath:   "/",
			sessionTTL: 2 * time.Hour,
			stateDir:   stateDir,
		},
		sessions: sessions,
		limiter:  newLoginLimiter(),
	}
	h := srv.handler()

	// Without a token, password-disabled renew succeeds without creating a session.
	noTokRec := httptest.NewRecorder()
	h.ServeHTTP(noTokRec, httptest.NewRequest(http.MethodPost, "/api/auth/renew", nil))
	if noTokRec.Code != http.StatusOK {
		t.Fatalf("tokenless renew in password-disabled mode = %d, want 200", noTokRec.Code)
	}
	var noTokPayload struct {
		OK        bool   `json:"ok"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.NewDecoder(noTokRec.Body).Decode(&noTokPayload); err != nil {
		t.Fatalf("decode tokenless renew: %v", err)
	}
	if !noTokPayload.OK || noTokPayload.ExpiresAt != "" {
		t.Fatalf("unexpected tokenless renew payload: %+v", noTokPayload)
	}

	// Automatic client login still issues a real persisted session.
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{}`)))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("password-disabled login status = %d", loginRec.Code)
	}
	var loginPayload struct {
		AccessToken string `json:"access_token"`
		ExpiresAt   string `json:"expires_at"`
	}
	if err := json.NewDecoder(loginRec.Body).Decode(&loginPayload); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	token := loginPayload.AccessToken

	// Advance past throttle window and renew with the bearer token.
	clock.Advance(30 * time.Minute)
	renewReq := httptest.NewRequest(http.MethodPost, "/api/auth/renew", nil)
	renewReq.Header.Set("Authorization", "Bearer "+token)
	renewRec := httptest.NewRecorder()
	h.ServeHTTP(renewRec, renewReq)
	if renewRec.Code != http.StatusOK {
		t.Fatalf("password-disabled renew with token status = %d (%s)", renewRec.Code, renewRec.Body.String())
	}
	var renewPayload struct {
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.NewDecoder(renewRec.Body).Decode(&renewPayload); err != nil {
		t.Fatalf("decode renew: %v", err)
	}
	wantExp := clock.Now().Add(2 * time.Hour).Format(time.RFC3339)
	if renewPayload.ExpiresAt != wantExp {
		t.Fatalf("renewed expires_at = %q, want %q", renewPayload.ExpiresAt, wantExp)
	}

	// GET /api/auth/me with the token reports the renewed expiry (and ignores spoofed header).
	meReq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+token)
	meReq.Header.Set("X-Console-Token-Expires-At", "2099-01-01T00:00:00Z")
	meRec := httptest.NewRecorder()
	h.ServeHTTP(meRec, meReq)
	var mePayload struct {
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.NewDecoder(meRec.Body).Decode(&mePayload); err != nil {
		t.Fatalf("decode /auth/me: %v", err)
	}
	if mePayload.ExpiresAt != wantExp {
		t.Fatalf("password-disabled /auth/me expires_at = %q, want %q", mePayload.ExpiresAt, wantExp)
	}

	// Revoked or unknown token must return 401 on /api/auth/renew even when password is disabled.
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+token)
	logoutRec := httptest.NewRecorder()
	h.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout status = %d", logoutRec.Code)
	}

	for _, badToken := range []string{token, "forged-token"} {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/renew", nil)
		req.Header.Set("Authorization", "Bearer "+badToken)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("password-disabled renew with bad/revoked token status = %d, want 401", rec.Code)
		}
	}
}
