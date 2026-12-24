package consolecmd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type trustTestConsole struct {
	t        *testing.T
	srv      *server
	h        http.Handler
	sessions *sessionStore
	clock    *controlledClock
}

func newTrustTestConsole(t *testing.T) *trustTestConsole {
	t.Helper()
	stateDir := t.TempDir()
	clock := newControlledClock(time.Now().UTC().Truncate(time.Second))
	sessions := newSessionStore(stateDir)
	sessions.now = clock.Now
	t.Cleanup(func() { _ = sessions.Close() })
	password, err := newPasswordVerifier("secret", "")
	if err != nil {
		t.Fatal(err)
	}
	challenges := newTrustChallenges()
	challenges.now = clock.Now
	limiter := newLoginLimiter()
	limiter.delayMin, limiter.delayMax = 0, 0
	srv := &server{
		cfg:             serveConfig{basePath: "/", sessionTTL: time.Hour, stateDir: stateDir, password: "secret"},
		password:        password,
		sessions:        sessions,
		limiter:         limiter,
		trustChallenges: challenges,
	}
	return &trustTestConsole{t: t, srv: srv, h: srv.handler(), sessions: sessions, clock: clock}
}

func (c *trustTestConsole) do(method, path, body, token string) (int, map[string]any) {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (c *trustTestConsole) passwordLogin(clientID string) string {
	c.t.Helper()
	code, out := c.do(http.MethodPost, "/api/auth/login", `{"password":"secret","device":{"id":"`+clientID+`","platform":"android"}}`, "")
	token, _ := out["access_token"].(string)
	if code != http.StatusOK || token == "" {
		c.t.Fatalf("login = %d %v", code, out)
	}
	return token
}

type trustTestKey struct {
	private *ecdsa.PrivateKey
	public  string
}

func newTrustTestKey(t *testing.T) trustTestKey {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return trustTestKey{private: private, public: base64.StdEncoding.EncodeToString(der)}
}

func (k trustTestKey) sign(t *testing.T, serverID, clientID, challenge string) string {
	t.Helper()
	digest := sha256.Sum256(trustMessage(serverID, clientID, challenge))
	sig, err := ecdsa.SignASN1(rand.Reader, k.private, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(sig)
}

// trust makes the device of token a trusted one and returns the console's id.
func (c *trustTestConsole) trust(token string, key trustTestKey) string {
	c.t.Helper()
	code, out := c.do(http.MethodPost, "/api/auth/devices/trust", `{"password":"secret","public_key":"`+key.public+`"}`, token)
	if code != http.StatusOK || out["trusted"] != true || out["trust_expires_at"] == "" {
		c.t.Fatalf("trust = %d %v", code, out)
	}
	return out["server_id"].(string)
}

func (c *trustTestConsole) challenge(clientID string) (string, string) {
	c.t.Helper()
	code, out := c.do(http.MethodPost, "/api/auth/trust/challenge", `{"device_id":"`+clientID+`"}`, "")
	if code != http.StatusOK || out["challenge"] == "" {
		c.t.Fatalf("challenge = %d %v", code, out)
	}
	return out["challenge"].(string), out["server_id"].(string)
}

func (c *trustTestConsole) trustLogin(clientID, challenge, signature string) (int, map[string]any) {
	c.t.Helper()
	return c.do(http.MethodPost, "/api/auth/trust/login", `{"device":{"id":"`+clientID+`","platform":"android"},"challenge":"`+challenge+`","signature":"`+signature+`"}`, "")
}

func TestTrustedDeviceLogsInWithItsKey(t *testing.T) {
	t.Parallel()
	c := newTrustTestConsole(t)
	key := newTrustTestKey(t)
	token := c.passwordLogin(testPhoneID)
	serverID := c.trust(token, key)

	// Its session ends; the device is still listed, trusted and logged out.
	c.clock.Advance(2 * time.Hour)
	if code, _ := c.do(http.MethodGet, "/api/auth/me", "", token); code != http.StatusUnauthorized {
		t.Fatalf("the expired session = %d, want 401", code)
	}
	challenge, saidServer := c.challenge(testPhoneID)
	if saidServer != serverID {
		t.Fatalf("the console named itself %q, then %q", serverID, saidServer)
	}
	code, out := c.trustLogin(testPhoneID, challenge, key.sign(t, serverID, testPhoneID, challenge))
	fresh, _ := out["access_token"].(string)
	if code != http.StatusOK || fresh == "" {
		t.Fatalf("trusted login = %d %v", code, out)
	}
	if code, _ := c.do(http.MethodGet, "/api/auth/me", "", fresh); code != http.StatusOK {
		t.Fatalf("the trusted device's session = %d, want 200", code)
	}
	// The same device as before, not a second one.
	_, list := c.do(http.MethodGet, "/api/auth/devices", "", fresh)
	items := list["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("devices = %v, want the phone alone", items)
	}
	if item := items[0].(map[string]any); item["trusted"] != true || item["logged_in"] != true || item["current"] != true {
		t.Fatalf("the phone = %v", item)
	}
	// The answer was good once.
	if code, out := c.trustLogin(testPhoneID, challenge, key.sign(t, serverID, testPhoneID, challenge)); code != http.StatusUnauthorized || out["code"] != authTrustRejectedCode {
		t.Fatalf("the challenge answered twice = %d %v, want a refusal", code, out)
	}
}

func TestTrustedDeviceLoginRefusals(t *testing.T) {
	t.Parallel()
	for name, attempt := range map[string]func(t *testing.T, c *trustTestConsole, key trustTestKey, serverID string) (string, string, string){
		"another key": func(t *testing.T, c *trustTestConsole, _ trustTestKey, serverID string) (string, string, string) {
			challenge, _ := c.challenge(testPhoneID)
			return testPhoneID, challenge, newTrustTestKey(t).sign(t, serverID, testPhoneID, challenge)
		},
		"another device's challenge": func(t *testing.T, c *trustTestConsole, key trustTestKey, serverID string) (string, string, string) {
			challenge, _ := c.challenge(testLaptopID)
			return testPhoneID, challenge, key.sign(t, serverID, testPhoneID, challenge)
		},
		"a challenge of its own making": func(t *testing.T, _ *trustTestConsole, key trustTestKey, serverID string) (string, string, string) {
			return testPhoneID, "made-up", key.sign(t, serverID, testPhoneID, "made-up")
		},
		"a challenge answered too late": func(t *testing.T, c *trustTestConsole, key trustTestKey, serverID string) (string, string, string) {
			challenge, _ := c.challenge(testPhoneID)
			c.clock.Advance(trustChallengeTTL + time.Second)
			return testPhoneID, challenge, key.sign(t, serverID, testPhoneID, challenge)
		},
		"a signature for another console": func(t *testing.T, c *trustTestConsole, key trustTestKey, _ string) (string, string, string) {
			challenge, _ := c.challenge(testPhoneID)
			return testPhoneID, challenge, key.sign(t, "another-console", testPhoneID, challenge)
		},
		"a device that is not trusted": func(t *testing.T, c *trustTestConsole, key trustTestKey, serverID string) (string, string, string) {
			c.passwordLogin(testLaptopID)
			challenge, _ := c.challenge(testLaptopID)
			return testLaptopID, challenge, key.sign(t, serverID, testLaptopID, challenge)
		},
		"not a signature": func(_ *testing.T, c *trustTestConsole, _ trustTestKey, _ string) (string, string, string) {
			challenge, _ := c.challenge(testPhoneID)
			return testPhoneID, challenge, "AAAA"
		},
		"a trust that ran out": func(t *testing.T, c *trustTestConsole, key trustTestKey, serverID string) (string, string, string) {
			c.clock.Advance(deviceTrustMaxAge + time.Minute)
			challenge, _ := c.challenge(testPhoneID)
			return testPhoneID, challenge, key.sign(t, serverID, testPhoneID, challenge)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newTrustTestConsole(t)
			key := newTrustTestKey(t)
			serverID := c.trust(c.passwordLogin(testPhoneID), key)
			clientID, challenge, signature := attempt(t, c, key, serverID)
			code, out := c.trustLogin(clientID, challenge, signature)
			if code != http.StatusUnauthorized || out["code"] != authTrustRejectedCode || out["access_token"] != nil {
				t.Fatalf("login = %d %v, want the one refusal", code, out)
			}
		})
	}
}

func TestTrustEndsWithTheDeviceThePasswordAndTheLogout(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(c *trustTestConsole, phone, laptop string){
		"logged out from the list": func(c *trustTestConsole, phone, laptop string) {
			if code, _ := c.do(http.MethodPost, "/api/auth/devices/revoke", `{"id":"`+c.sessions.DeviceOf(phone)+`"}`, laptop); code != http.StatusOK {
				c.t.Fatalf("revoke = %d", code)
			}
		},
		"the other devices logged out": func(c *trustTestConsole, _, laptop string) {
			if code, _ := c.do(http.MethodPost, "/api/auth/devices/revoke", `{"others":true}`, laptop); code != http.StatusOK {
				c.t.Fatalf("revoke = %d", code)
			}
		},
		"its own logout": func(c *trustTestConsole, phone, _ string) {
			if code, _ := c.do(http.MethodPost, "/api/auth/logout", "", phone); code != http.StatusOK {
				c.t.Fatalf("logout = %d", code)
			}
		},
		"its trust ended from the list": func(c *trustTestConsole, phone, laptop string) {
			if code, _ := c.do(http.MethodPost, "/api/auth/devices/trust", `{"trusted":false,"id":"`+c.sessions.DeviceOf(phone)+`"}`, laptop); code != http.StatusOK {
				c.t.Fatalf("untrust = %d", code)
			}
		},
		"a new password, set from another device": func(c *trustTestConsole, _, laptop string) {
			req := httptest.NewRequest(http.MethodPut, "/api/console/settings", nil)
			req.Header.Set("Authorization", "Bearer "+laptop)
			c.srv.endSessionsForPasswordChange(req, "$2a$10$newhash", false)
		},
		"a new password, set from the phone itself": func(c *trustTestConsole, phone, _ string) {
			req := httptest.NewRequest(http.MethodPut, "/api/console/settings", nil)
			req.Header.Set("Authorization", "Bearer "+phone)
			c.srv.endSessionsForPasswordChange(req, "$2a$10$newhash", false)
			// It stays logged in.
			if code, _ := c.do(http.MethodGet, "/api/auth/me", "", phone); code != http.StatusOK {
				c.t.Fatalf("the phone that set the password = %d, want 200", code)
			}
		},
		"a new password, found at a start": func(c *trustTestConsole, _, _ string) {
			if _, err := c.sessions.SyncPasswordMark("first"); err != nil {
				c.t.Fatal(err)
			}
			if _, err := c.sessions.SyncPasswordMark("second"); err != nil {
				c.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newTrustTestConsole(t)
			key := newTrustTestKey(t)
			phone := c.passwordLogin(testPhoneID)
			serverID := c.trust(phone, key)
			laptop := c.passwordLogin(testLaptopID)
			end(c, phone, laptop)
			challenge, _ := c.challenge(testPhoneID)
			if code, out := c.trustLogin(testPhoneID, challenge, key.sign(t, serverID, testPhoneID, challenge)); code != http.StatusUnauthorized {
				t.Fatalf("the phone logged in after its trust ended: %d %v", code, out)
			}
		})
	}
}

func TestTrustingADeviceAsksForThePasswordAndAGoodKey(t *testing.T) {
	t.Parallel()
	c := newTrustTestConsole(t)
	key := newTrustTestKey(t)
	token := c.passwordLogin(testPhoneID)

	if code, _ := c.do(http.MethodPost, "/api/auth/devices/trust", `{"password":"secret","public_key":"`+key.public+`"}`, ""); code != http.StatusUnauthorized {
		t.Fatalf("trust without a session = %d, want 401", code)
	}
	// A wrong password is refused without ending the session it came with.
	if code, _ := c.do(http.MethodPost, "/api/auth/devices/trust", `{"password":"wrong","public_key":"`+key.public+`"}`, token); code != http.StatusForbidden {
		t.Fatalf("trust with a wrong password = %d, want 403", code)
	}
	if code, _ := c.do(http.MethodGet, "/api/auth/me", "", token); code != http.StatusOK {
		t.Fatalf("the session after a wrong password = %d, want 200", code)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaDER, _ := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	p384DER, _ := x509.MarshalPKIXPublicKey(&p384.PublicKey)
	for name, bad := range map[string]string{"none": "", "not base64": "!!!", "not a key": "AAAA", "RSA": base64.StdEncoding.EncodeToString(rsaDER), "P-384": base64.StdEncoding.EncodeToString(p384DER)} {
		if code, _ := c.do(http.MethodPost, "/api/auth/devices/trust", `{"password":"secret","public_key":"`+bad+`"}`, token); code != http.StatusBadRequest {
			t.Fatalf("trust with %s as the key = %d, want 400", name, code)
		}
	}
	// A login that named no id is no device to trust: nothing would tell it from another at its next.
	code, out := c.do(http.MethodPost, "/api/auth/login", `{"password":"secret"}`, "")
	if code != http.StatusOK {
		t.Fatalf("login = %d", code)
	}
	if code, _ := c.do(http.MethodPost, "/api/auth/devices/trust", `{"password":"secret","public_key":"`+key.public+`"}`, out["access_token"].(string)); code != http.StatusBadRequest {
		t.Fatalf("trust of a device without an id = %d, want 400", code)
	}
}

func TestTrustIsRefusedWhereTheConsoleCannotVouchForIt(t *testing.T) {
	t.Parallel()
	key := newTrustTestKey(t)
	bodies := map[string]string{
		"/api/auth/trust/challenge": `{"device_id":"` + testPhoneID + `"}`,
		"/api/auth/trust/login":     `{"device":{"id":"` + testPhoneID + `"},"challenge":"x","signature":"AAAA"}`,
		"/api/auth/devices/trust":   `{"password":"secret","public_key":"` + key.public + `"}`,
	}
	// A console that cannot read its saved password: a device trusted before must not get in.
	locked := newTrustTestConsole(t)
	token := locked.passwordLogin(testPhoneID)
	locked.trust(token, key)
	locked.srv.cfg.authUnavailable = "console.password_hash cannot be read"
	for path, body := range bodies {
		if code, out := locked.do(http.MethodPost, path, body, token); code != http.StatusServiceUnavailable || out["code"] != authConfigUnavailableCode {
			t.Fatalf("locked console, %s = %d %v, want 503 %s", path, code, out, authConfigUnavailableCode)
		}
	}
	// A console without a password trusts no device.
	open := newTrustTestConsole(t)
	open.srv.cfg.password, open.srv.password = "", nil
	for path, body := range bodies {
		if code, _ := open.do(http.MethodPost, path, body, ""); code != http.StatusConflict {
			t.Fatalf("console without a password, %s = %d, want 409", path, code)
		}
	}
}

func TestTrustChallengesAreBounded(t *testing.T) {
	t.Parallel()
	challenges := newTrustChallenges()
	first, err := challenges.Issue(testPhoneID)
	if err != nil {
		t.Fatal(err)
	}
	for range trustChallengeLimit {
		if _, err := challenges.Issue(testLaptopID); err != nil {
			t.Fatal(err)
		}
	}
	if len(challenges.pending) > trustChallengeLimit {
		t.Fatalf("challenges held = %d, want at most %d", len(challenges.pending), trustChallengeLimit)
	}
	if challenges.Take(first, testPhoneID) {
		t.Fatal("the oldest challenge outlived the limit")
	}
}
