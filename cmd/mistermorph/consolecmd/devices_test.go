package consolecmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	testPhoneID  = "phone-install-id-0001"
	testLaptopID = "laptop-install-id-0001"
)

func newDeviceTestStore(t *testing.T) (*sessionStore, *controlledClock) {
	t.Helper()
	clock := newControlledClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	store := newSessionStore(t.TempDir())
	store.now = clock.Now
	t.Cleanup(func() { _ = store.Close() })
	return store, clock
}

func deviceIDs(t *testing.T, store *sessionStore) []string {
	t.Helper()
	records, err := store.Devices()
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(records))
	for _, rec := range records {
		ids = append(ids, rec.ID)
	}
	return ids
}

func TestSessionStoreKeepsOneDevicePerClient(t *testing.T) {
	t.Parallel()
	store, clock := newDeviceTestStore(t)
	login := func(dev sessionDevice) string {
		t.Helper()
		token, _, err := store.CreateFor(time.Hour, dev)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	phone := login(sessionDevice{ClientID: testPhoneID, Name: "Pixel", Platform: "android", IP: "10.0.0.2"})
	clock.Advance(time.Minute)
	laptop := login(sessionDevice{ClientID: testLaptopID, Platform: "web", UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/130.0 Safari/537.36"})
	clock.Advance(time.Minute)
	// The phone logs in again: the same device, renamed, and now the one last seen.
	phoneAgain := login(sessionDevice{ClientID: testPhoneID, Name: "Pixel 9", Platform: "android", IP: "10.0.0.3"})
	// A client that names no id is a device of its own each time.
	curlOne, curlTwo := login(sessionDevice{}), login(sessionDevice{ClientID: "short"})

	records, err := store.Devices()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 4 {
		t.Fatalf("devices = %d, want the phone, the laptop and two nameless ones", len(records))
	}
	phoneID := store.DeviceOf(phone)
	if phoneID == "" || phoneID != store.DeviceOf(phoneAgain) || phoneID == store.DeviceOf(laptop) || store.DeviceOf(curlOne) == store.DeviceOf(curlTwo) {
		t.Fatal("a client with an id must stay one device, and one without be a device per login")
	}
	for _, rec := range records {
		if rec.ID == phoneID && (rec.Name != "Pixel 9" || rec.LastIP != "10.0.0.3" || rec.Platform != "android" || !rec.LastSeenAt.After(rec.CreatedAt)) {
			t.Fatalf("the phone was not brought up to date: %+v", rec)
		}
	}

	// Ending the phone ends both its sessions and no other.
	if found, err := store.RevokeDevice(phoneID); err != nil || !found {
		t.Fatalf("RevokeDevice() = %v, %v", found, err)
	}
	for name, token := range map[string]string{"first": phone, "second": phoneAgain} {
		if _, ok := store.Validate(token); ok {
			t.Fatalf("the phone's %s session outlived its device", name)
		}
	}
	if _, ok := store.Validate(laptop); !ok {
		t.Fatal("ending the phone ended the laptop")
	}
	if found, _ := store.RevokeDevice(phoneID); found {
		t.Fatal("a device ended twice")
	}

	// All but the laptop.
	laptopID := store.DeviceOf(laptop)
	if ended, err := store.RevokeAllExcept(laptopID); err != nil || ended != 2 {
		t.Fatalf("RevokeAllExcept() = %d, %v; want the two nameless devices", ended, err)
	}
	if ids := deviceIDs(t, store); len(ids) != 1 || ids[0] != laptopID {
		t.Fatalf("devices left = %v, want the laptop alone", ids)
	}
	if _, ok := store.Validate(curlOne); ok {
		t.Fatal("another device's session outlived RevokeAllExcept")
	}

	// A logout forgets the device; so does its last session running out.
	store.Delete(laptop)
	if ids := deviceIDs(t, store); len(ids) != 0 {
		t.Fatalf("devices after the logout = %v", ids)
	}
	expiring := login(sessionDevice{ClientID: testPhoneID})
	clock.Advance(2 * time.Hour)
	if _, ok := store.Validate(expiring); ok {
		t.Fatal("a session outlived its expiry")
	}
	if ids := deviceIDs(t, store); len(ids) != 0 {
		t.Fatalf("devices after the expiry = %v", ids)
	}
}

func TestSessionStoreRenewMarksTheDeviceSeen(t *testing.T) {
	t.Parallel()
	store, clock := newDeviceTestStore(t)
	token, _, err := store.CreateFor(2*time.Hour, sessionDevice{ClientID: testPhoneID})
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Hour)
	if _, renewed, ok := store.Renew(token, 2*time.Hour); !ok || !renewed {
		t.Fatalf("Renew() renewed %v, ok %v", renewed, ok)
	}
	records, err := store.Devices()
	if err != nil || len(records) != 1 {
		t.Fatalf("Devices() = %v, %v", records, err)
	}
	if got := records[0].LastSeenAt.Sub(records[0].CreatedAt); got != time.Hour {
		t.Fatalf("last seen %v after the login, want 1h", got)
	}
}

func TestPasswordMarkEndsSessionsMadeUnderAnotherPassword(t *testing.T) {
	t.Parallel()
	store, _ := newDeviceTestStore(t)
	token, _, err := store.Create(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	first, changed := consolePasswordMark("", "$2a$10$first"), consolePasswordMark("", "$2a$10$second")
	if first == "" || first == changed || consolePasswordMark("", "") != "" || consolePasswordMark("pw", "") == consolePasswordMark("", "pw") {
		t.Fatal("a mark must tell passwords apart, and be empty for none")
	}
	// The first start that records a mark keeps the sessions it finds; so does the same password.
	for range 2 {
		if ended, err := store.SyncPasswordMark(first); err != nil || ended != 0 {
			t.Fatalf("SyncPasswordMark(same) = %d, %v", ended, err)
		}
	}
	if _, ok := store.Validate(token); !ok {
		t.Fatal("a session ended without a password change")
	}
	if ended, err := store.SyncPasswordMark(changed); err != nil || ended != 1 {
		t.Fatalf("SyncPasswordMark(changed) = %d, %v; want the one device", ended, err)
	}
	if _, ok := store.Validate(token); ok {
		t.Fatal("a session outlived a password change")
	}
}

func TestAuthDevicesEndpoints(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	sessions := newSessionStore(stateDir)
	defer func() { _ = sessions.Close() }()
	password, err := newPasswordVerifier("secret", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := &server{
		cfg:      serveConfig{basePath: "/", sessionTTL: time.Hour, stateDir: stateDir, password: "secret"},
		password: password,
		sessions: sessions,
		limiter:  newLoginLimiter(),
	}
	h := srv.handler()
	do := func(method, path, body, token, userAgent string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if userAgent != "" {
			req.Header.Set("User-Agent", userAgent)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	login := func(body, userAgent string) string {
		t.Helper()
		code, out := do(http.MethodPost, "/api/auth/login", body, "", userAgent)
		token, _ := out["access_token"].(string)
		if code != http.StatusOK || token == "" {
			t.Fatalf("login %s = %d %v", body, code, out)
		}
		return token
	}
	list := func(token string) []map[string]any {
		t.Helper()
		code, out := do(http.MethodGet, "/api/auth/devices", "", token, "")
		if code != http.StatusOK || out["managed"] != true {
			t.Fatalf("GET /auth/devices = %d %v", code, out)
		}
		var items []map[string]any
		for _, item := range out["items"].([]any) {
			items = append(items, item.(map[string]any))
		}
		return items
	}

	if code, _ := do(http.MethodGet, "/api/auth/devices", "", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("GET /auth/devices without a session = %d, want 401", code)
	}
	if code, _ := do(http.MethodPost, "/api/auth/devices/revoke", `{"others":true}`, "", ""); code != http.StatusUnauthorized {
		t.Fatalf("POST /auth/devices/revoke without a session = %d, want 401", code)
	}

	phone := login(`{"password":"secret","device":{"id":"`+testPhoneID+`","name":"Pixel 9","platform":"android"}}`, "Mozilla/5.0 (Linux; Android 15) Chrome/130.0 Mobile Safari/537.36")
	browser := login(`{"password":"secret","device":{"id":"`+testLaptopID+`","platform":"web"}}`, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15")
	old := login(`{"password":"secret"}`, "")

	items := list(browser)
	if len(items) != 3 {
		t.Fatalf("devices = %d, want 3: %v", len(items), items)
	}
	byName := map[string]map[string]any{}
	currents := 0
	for _, item := range items {
		byName[item["platform"].(string)] = item
		if item["current"] == true {
			currents++
		}
		for _, key := range []string{"id", "created_at", "last_seen_at", "expires_at"} {
			if item[key] == "" {
				t.Fatalf("device without %s: %v", key, item)
			}
		}
	}
	if currents != 1 || byName["web"]["current"] != true {
		t.Fatalf("the caller's own device must be the one marked: %v", items)
	}
	if got := byName["android"]; got["name"] != "Pixel 9" || got["system"] != "Android" || got["browser"] != "Chrome" {
		t.Fatalf("the phone = %v", got)
	}
	if got := byName["web"]; got["system"] != "macOS" || got["browser"] != "Safari" || got["name"] != "" {
		t.Fatalf("the browser = %v", got)
	}

	for _, body := range []string{`{}`, `{"id":"x","others":true}`, `not json`} {
		if code, _ := do(http.MethodPost, "/api/auth/devices/revoke", body, browser, ""); code != http.StatusBadRequest {
			t.Fatalf("revoke %s = %d, want 400", body, code)
		}
	}
	if code, _ := do(http.MethodPost, "/api/auth/devices/revoke", `{"id":"nothing"}`, browser, ""); code != http.StatusNotFound {
		t.Fatalf("revoke of an unknown device = %d, want 404", code)
	}
	phoneID := byName["android"]["id"].(string)
	if code, out := do(http.MethodPost, "/api/auth/devices/revoke", `{"id":"`+phoneID+`"}`, browser, ""); code != http.StatusOK || out["revoked"] != float64(1) {
		t.Fatalf("revoke of the phone = %d %v", code, out)
	}
	if code, _ := do(http.MethodGet, "/api/auth/me", "", phone, ""); code != http.StatusUnauthorized {
		t.Fatalf("the phone after its revoke = %d, want 401", code)
	}
	if code, out := do(http.MethodPost, "/api/auth/devices/revoke", `{"others":true}`, browser, ""); code != http.StatusOK || out["revoked"] != float64(1) {
		t.Fatalf("revoke of the others = %d %v", code, out)
	}
	if code, _ := do(http.MethodGet, "/api/auth/me", "", old, ""); code != http.StatusUnauthorized {
		t.Fatalf("another device after the revoke of the others = %d, want 401", code)
	}
	if items := list(browser); len(items) != 1 || items[0]["current"] != true {
		t.Fatalf("devices left = %v, want the caller's alone", items)
	}

	// A new password logs out every device but the one that set it, and a restart keeps that one.
	other := login(`{"password":"secret"}`, "")
	req := httptest.NewRequest(http.MethodPut, "/api/console/settings", nil)
	req.Header.Set("Authorization", "Bearer "+browser)
	srv.endSessionsForPasswordChange(req, "$2a$10$newhash", false)
	if code, _ := do(http.MethodGet, "/api/auth/me", "", other, ""); code != http.StatusUnauthorized {
		t.Fatalf("another device after a password change = %d, want 401", code)
	}
	if ended, err := sessions.SyncPasswordMark(consolePasswordMark("", "$2a$10$newhash")); err != nil || ended != 0 {
		t.Fatalf("the restart under the new password ended %d devices, %v", ended, err)
	}
	if code, _ := do(http.MethodGet, "/api/auth/me", "", browser, ""); code != http.StatusOK {
		t.Fatalf("the device that changed the password = %d, want 200", code)
	}
}

func TestAuthDevicesWithoutAPassword(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	sessions := newSessionStore(stateDir)
	defer func() { _ = sessions.Close() }()
	srv := &server{cfg: serveConfig{basePath: "/", sessionTTL: time.Hour, stateDir: stateDir}, sessions: sessions, limiter: newLoginLimiter()}
	h := srv.handler()
	list := httptest.NewRecorder()
	h.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/auth/devices", nil))
	var out map[string]any
	_ = json.Unmarshal(list.Body.Bytes(), &out)
	if list.Code != http.StatusOK || out["managed"] != false {
		t.Fatalf("GET /auth/devices = %d %v, want managed false", list.Code, out)
	}
	revoke := httptest.NewRecorder()
	h.ServeHTTP(revoke, httptest.NewRequest(http.MethodPost, "/api/auth/devices/revoke", strings.NewReader(`{"others":true}`)))
	if revoke.Code != http.StatusConflict {
		t.Fatalf("POST /auth/devices/revoke = %d, want 409", revoke.Code)
	}
}
