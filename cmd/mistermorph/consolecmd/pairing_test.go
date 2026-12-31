package consolecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/relaye2e"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/spf13/viper"
)

func TestConsolePairingDisabledDefaultLANUpgradeDeviceRevokeRotateAnd4000Reconnect(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")

	// 1. Start stateless relay server.
	relaySrv, err := relaytunnel.NewServer(relaytunnel.ServerOptions{Token: "relay-reg-token"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relaySrv.Close() })
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	t.Cleanup(relayHTTP.Close)

	// 2. Start Console server (even on loopback-only 127.0.0.1:<random> with NO password, like MrMorph Desktop!).
	stateDir := t.TempDir()
	configPath := filepath.Join(stateDir, "config.yaml")
	initialCfg := fmt.Sprintf("file_state_dir: %q\nfile_cache_dir: %q\nconsole:\n  listen: 127.0.0.1:0\n", stateDir, filepath.Join(stateDir, "cache"))
	if err := os.WriteFile(configPath, []byte(initialCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	prevCfg, hadCfg := viper.Get("config"), viper.IsSet("config")
	viper.Set("config", configPath)
	t.Cleanup(func() {
		if hadCfg {
			viper.Set("config", prevCfg)
		} else {
			viper.Set("config", nil)
		}
	})

	reader := viper.New()
	localRuntime := &consoleLocalRuntime{
		generation: &consoleLocalRuntimeGeneration{reader: reader},
		streamHub:  newConsoleStreamHub(),
		handler: daemonruntime.NewHandler(daemonruntime.RoutesOptions{
			Mode:          "console",
			AgentName:     "Desktop Morph",
			HealthEnabled: true,
		}),
	}
	srv := &server{
		cfg: serveConfig{
			listen:     "127.0.0.1:0",
			basePath:   "/",
			stateDir:   stateDir,
			configPath: configPath,
			sessionTTL: time.Hour,
		},
		sessions:      newSessionStore(stateDir),
		streamTickets: newSessionStore(""),
		localRuntime:  localRuntime,
	}
	t.Cleanup(func() {
		srv.webSockets.CloseAndWait()
		_ = srv.sessions.Close()
		if srv.pairing != nil {
			srv.pairing.Close()
		}
	})

	srv.pairing = newConsolePairingManager(srv, relaytunnel.SupervisorOptions{
		RetryMin: 20 * time.Millisecond,
		RetryMax: 80 * time.Millisecond,
	})
	srv.pairing.lanBindHost = "127.0.0.1"
	srv.pairing.discoverLAN = func(port int) relaye2e.LANCandidates {
		return relaye2e.FilterLANCandidates(port, "desktop-mac.local", []relaye2e.InterfaceInfo{
			{
				Name:  "en0",
				Flags: net.FlagUp,
				Addrs: []relaye2e.InterfaceAddr{{Addr: netip.MustParseAddr("192.168.1.50"), Bits: 24}},
			},
			{
				Name:  "docker0",
				Flags: net.FlagUp,
				Addrs: []relaye2e.InterfaceAddr{{Addr: netip.MustParseAddr("172.17.0.1"), Bits: 16}},
			},
			{
				Name:  "tailscale0",
				Flags: net.FlagUp,
				Addrs: []relaye2e.InterfaceAddr{{Addr: netip.MustParseAddr("100.90.1.2"), Bits: 32}},
			},
		})
	}

	// Default disabled: no LAN listener, pairing_status.enabled == false, /__morph_lan__ 404 on normal HTTP.
	st0 := srv.pairing.Status()
	if st0.Enabled || st0.State != PairingStateDisabled || st0.PairingURI != "" || srv.pairing.boundLANPort() != 0 {
		t.Fatalf("default disabled pairing status = %+v, boundPort=%d", st0, srv.pairing.boundLANPort())
	}
	plainLANRec := httptest.NewRecorder()
	srv.handler().ServeHTTP(plainLANRec, httptest.NewRequest(http.MethodGet, "/__morph_lan__", nil))
	if plainLANRec.Code == http.StatusOK {
		t.Fatalf("plaintext /__morph_lan__ on main console handler must not return 200")
	}

	// 3. Enable pairing + relay via PUT /api/settings/console (using dynamic port 0 so test never collides).
	putBody := fmt.Sprintf(`{"config_changes":{"console.pairing.enabled":true,"console.pairing.lan_direct":true,"console.pairing.lan_port":0,"server.relay.enabled":true,"server.relay.url":%q,"server.relay.token":"relay-reg-token"}}`, relayHTTP.URL)
	putRec := httptest.NewRecorder()
	srv.handleConsoleSettings(putRec, httptest.NewRequest(http.MethodPut, "/api/settings/console", strings.NewReader(putBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings/console = %d: %s", putRec.Code, putRec.Body.String())
	}
	if strings.Contains(putRec.Body.String(), `"console.pairing.code"`) {
		t.Fatal("connectCode must never appear in config_values")
	}

	// Wait for Relay E2EE connection to establish.
	deadline := time.Now().Add(4 * time.Second)
	var st consolePairingStatus
	for {
		st = srv.pairing.Status()
		if st.State == PairingStateConnectedRelay && st.LANPort > 0 && st.PairingURI != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for pairing relay+LAN ready: %+v", st)
		}
		time.Sleep(15 * time.Millisecond)
	}

	target, err := relaye2e.ParsePairingURI(st.PairingURI)
	if err != nil {
		t.Fatalf("ParsePairingURI(%q): %v", st.PairingURI, err)
	}
	rid, _ := relaye2e.DeriveRoutingID(target.ConnectCode)

	// Plaintext HTTP against the LAN port is rejected (403 on /, 426 on /__morph_e2e__).
	resp403, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/auth/config", st.LANPort))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp403.Body.Close()
	if resp403.StatusCode != http.StatusForbidden {
		t.Fatalf("LAN plaintext /api/auth/config = %d, want 403", resp403.StatusCode)
	}

	// 4. Phone connects via zero-knowledge Relay E2EE (without relay_token!), exchanges a device session
	// recorded in console_devices, reads /__morph_lan__ inside the tunnel, and streams /api/stream/ws!
	relayClientURL, err := relaytunnel.E2EClientWebSocketURL(target.RelayURL, rid)
	if err != nil {
		t.Fatal(err)
	}
	wsRelay, _, err := websocket.DefaultDialer.DialContext(context.Background(), relayClientURL, nil)
	if err != nil {
		t.Fatalf("phone dial relay E2EE: %v", err)
	}
	phoneConn, err := relaye2e.ClientHandshake(context.Background(), relaye2e.NewWSFrameConn(wsRelay, relaye2e.WSOptions{}), target.ConnectCode)
	if err != nil {
		t.Fatalf("phone handshake: %v", err)
	}
	phoneSess := relaye2e.NewClientSession(phoneConn)
	defer phoneSess.Close()

	// Inside tunnel BEFORE device login: bootstrap allowlist succeeds, protected & legacy endpoints fail closed (401/403) even on passwordless Desktop!
	for _, blocked := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/api/settings/console", http.StatusUnauthorized},
		{http.MethodGet, "/api/settings/console/pairing-status", http.StatusUnauthorized},
		{http.MethodGet, "/api/endpoints", http.StatusUnauthorized},
		{http.MethodPost, "/api/pairing/reconnect", http.StatusUnauthorized},
		{http.MethodPost, "/api/auth/renew", http.StatusUnauthorized},
		{http.MethodGet, "/runtime/settings/console", http.StatusForbidden},
	} {
		reqBlocked, _ := http.NewRequest(blocked.method, "http://morph.e2e"+blocked.path, nil)
		respBlocked, bErr := phoneSess.DoHTTP(reqBlocked)
		if bErr != nil {
			t.Fatalf("pre-login %s %s: %v", blocked.method, blocked.path, bErr)
		}
		_, _ = io.ReadAll(respBlocked.Body)
		_ = respBlocked.Body.Close()
		if respBlocked.StatusCode != blocked.want {
			t.Fatalf("pre-login %s %s status = %d, want %d", blocked.method, blocked.path, respBlocked.StatusCode, blocked.want)
		}
	}

	// Inside tunnel: GET /__morph_lan__ returns filtered physical hosts + tailnet!
	lanReq, _ := http.NewRequest(http.MethodGet, "http://morph.e2e/__morph_lan__", nil)
	lanResp, err := phoneSess.DoHTTP(lanReq)
	if err != nil {
		t.Fatal(err)
	}
	var cands relaye2e.LANCandidates
	_ = json.NewDecoder(lanResp.Body).Decode(&cands)
	_ = lanResp.Body.Close()
	if cands.Port != st.LANPort || fmt.Sprint(cands.Hosts) != "[desktop-mac.local 192.168.1.50]" || fmt.Sprint(cands.Tailnet) != "[100.90.1.2]" {
		t.Fatalf("/__morph_lan__ = %+v", cands)
	}

	// Inside tunnel: POST /api/auth/login records phone in console_devices even on passwordless Desktop!
	loginBody := `{"device":{"id":"0123456789abcdef0123456789abcdef","name":"Pixel 9","platform":"android"}}`
	loginReq, _ := http.NewRequest(http.MethodPost, "http://morph.e2e/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := phoneSess.DoHTTP(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	var loginPayload struct {
		AccessToken string `json:"access_token"`
		DeviceID    string `json:"device_id"`
	}
	_ = json.NewDecoder(loginResp.Body).Decode(&loginPayload)
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK || loginPayload.AccessToken == "" || loginPayload.DeviceID == "" {
		t.Fatalf("paired login = %d %+v", loginResp.StatusCode, loginPayload)
	}

	// Stream /api/stream/ws over the inner E2EE WebSocket multiplexer!
	localRuntime.streamHub.PublishReasoning("task_e2e_1", "encrypted thought over relay")
	ticketReq, _ := http.NewRequest(http.MethodPost, "http://morph.e2e/api/stream/ticket", strings.NewReader(`{}`))
	ticketReq.Header.Set("Authorization", "Bearer "+loginPayload.AccessToken)
	ticketResp, err := phoneSess.DoHTTP(ticketReq)
	if err != nil {
		t.Fatal(err)
	}
	var ticketPayload struct {
		Ticket string `json:"ticket"`
	}
	_ = json.NewDecoder(ticketResp.Body).Decode(&ticketPayload)
	_ = ticketResp.Body.Close()
	if ticketPayload.Ticket == "" {
		t.Fatalf("empty stream ticket")
	}

	innerWS, err := phoneSess.OpenWebSocket(context.Background(), "/api/stream/ws?ticket="+ticketPayload.Ticket+"&task_id=task_e2e_1", nil)
	if err != nil {
		t.Fatalf("OpenWebSocket /api/stream/ws: %v", err)
	}
	_, frameRaw, err := innerWS.ReadMessage(context.Background())
	_ = innerWS.Close()
	if err != nil || !strings.Contains(string(frameRaw), "encrypted thought over relay") {
		t.Fatalf("stream WS frame = (%q, %v)", string(frameRaw), err)
	}

	// 5. Desktop Settings -> Console Devices lists "Pixel 9" (paired: true) and revoking it terminates phoneSess!
	devRec := httptest.NewRecorder()
	srv.handleAuthDevices(devRec, httptest.NewRequest(http.MethodGet, "/api/auth/devices", nil))
	if !strings.Contains(devRec.Body.String(), `"Pixel 9"`) || !strings.Contains(devRec.Body.String(), `"paired":true`) {
		t.Fatalf("GET /api/auth/devices = %s", devRec.Body.String())
	}

	revRec := httptest.NewRecorder()
	srv.handleAuthDevicesRevoke(revRec, httptest.NewRequest(http.MethodPost, "/api/auth/devices/revoke",
		strings.NewReader(fmt.Sprintf(`{"id":%q}`, loginPayload.DeviceID))))
	if revRec.Code != http.StatusOK {
		t.Fatalf("revoke device = %d: %s", revRec.Code, revRec.Body.String())
	}
	select {
	case <-phoneSess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("revoking device in ConsoleDevicesPanel did not terminate active E2EE session")
	}

	// Re-dialing with the same revoked device client_id under the unrotated code is refused on login AND cannot reach protected handlers with or without Bearer!
	wsLanRev, _, err := websocket.DefaultDialer.DialContext(context.Background(), fmt.Sprintf("ws://127.0.0.1:%d/__morph_e2e__?rid=%s", st.LANPort, rid), nil)
	if err != nil {
		t.Fatal(err)
	}
	revConn, err := relaye2e.ClientHandshake(context.Background(), relaye2e.NewWSFrameConn(wsLanRev, relaye2e.WSOptions{}), target.ConnectCode)
	if err != nil {
		t.Fatal(err)
	}
	revSess := relaye2e.NewClientSession(revConn)
	for _, attempt := range []struct {
		name   string
		method string
		path   string
		token  string
		body   string
		want   int
	}{
		{"protected without bearer", http.MethodGet, "/api/settings/console", "", "", http.StatusUnauthorized},
		{"protected with revoked bearer", http.MethodGet, "/api/settings/console", loginPayload.AccessToken, "", http.StatusUnauthorized},
		{"endpoints without bearer", http.MethodGet, "/api/endpoints", "", "", http.StatusUnauthorized},
		{"renew without bearer", http.MethodPost, "/api/auth/renew", "", "{}", http.StatusUnauthorized},
		{"renew with revoked bearer", http.MethodPost, "/api/auth/renew", loginPayload.AccessToken, "{}", http.StatusUnauthorized},
		{"login without device id", http.MethodPost, "/api/auth/login", "", `{}`, http.StatusBadRequest},
		{"login with revoked device id", http.MethodPost, "/api/auth/login", "", loginBody, http.StatusForbidden},
	} {
		var bodyReader io.Reader
		if attempt.body != "" {
			bodyReader = strings.NewReader(attempt.body)
		}
		reqAttempt, _ := http.NewRequest(attempt.method, "http://morph.e2e"+attempt.path, bodyReader)
		if attempt.body != "" {
			reqAttempt.Header.Set("Content-Type", "application/json")
		}
		if attempt.token != "" {
			reqAttempt.Header.Set("Authorization", "Bearer "+attempt.token)
		}
		respAttempt, aErr := revSess.DoHTTP(reqAttempt)
		if aErr != nil {
			t.Fatalf("%s: %v", attempt.name, aErr)
		}
		_, _ = io.ReadAll(respAttempt.Body)
		_ = respAttempt.Body.Close()
		if respAttempt.StatusCode != attempt.want {
			t.Fatalf("%s: status = %d, want %d", attempt.name, respAttempt.StatusCode, attempt.want)
		}
	}

	// 6. Rotating pairing code terminates active sessions AND old code receives verified HMAC pairing-replaced proof on LAN & Relay!
	oldCode := target.ConnectCode
	oldRID := rid
	rotRec := httptest.NewRecorder()
	srv.handleConsolePairingRotate(rotRec, httptest.NewRequest(http.MethodPost, "/api/settings/console/pairing/rotate", nil))
	if rotRec.Code != http.StatusOK {
		t.Fatalf("rotate = %d: %s", rotRec.Code, rotRec.Body.String())
	}
	select {
	case <-revSess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("rotating pairing code did not terminate active E2EE session")
	}

	wsOldLAN, _, err := websocket.DefaultDialer.DialContext(context.Background(), fmt.Sprintf("ws://127.0.0.1:%d/__morph_e2e__?rid=%s", st.LANPort, oldRID), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, oldErr := relaye2e.ClientHandshake(context.Background(), relaye2e.NewWSFrameConn(wsOldLAN, relaye2e.WSOptions{}), oldCode)
	var repErr *relaye2e.PairingReplacedError
	if !errors.As(oldErr, &repErr) || !repErr.Verified {
		t.Fatalf("LAN retired code handshake = %v, want verified PairingReplacedError", oldErr)
	}

	// 7. Takeover stand-down (4000 "replaced") and POST /api/pairing/reconnect!
	var rotStatus consolePairingStatus
	_ = json.Unmarshal(rotRec.Body.Bytes(), &rotStatus)
	newTarget, _ := relaye2e.ParsePairingURI(rotStatus.PairingURI)
	newRID, _ := relaye2e.DeriveRoutingID(newTarget.ConnectCode)

	otherHost := relaytunnel.NewE2EHostSupervisor(func(ws *websocket.Conn, _ string) { _ = ws.Close() }, nil)
	t.Cleanup(otherHost.Close)
	otherHost.Update(relaytunnel.E2EHostConfig{
		Enabled:         true,
		RelayURL:        relayHTTP.URL,
		RelayToken:      "relay-reg-token",
		ActiveRoutingID: newRID,
	})

	deadline = time.Now().Add(4 * time.Second)
	for srv.pairing.Status().State != PairingStateReplaced {
		if time.Now().After(deadline) {
			t.Fatalf("expected srv.pairing to enter replaced state, got %+v", srv.pairing.Status())
		}
		time.Sleep(15 * time.Millisecond)
	}

	// POST /api/pairing/reconnect ("Use this computer") reclaims the relay registration!
	recReconnect := httptest.NewRecorder()
	srv.handler().ServeHTTP(recReconnect, httptest.NewRequest(http.MethodPost, "/api/pairing/reconnect", nil))
	if recReconnect.Code != http.StatusOK {
		t.Fatalf("POST /api/pairing/reconnect = %d: %s", recReconnect.Code, recReconnect.Body.String())
	}
	deadline = time.Now().Add(4 * time.Second)
	for srv.pairing.Status().State != PairingStateConnectedRelay {
		if time.Now().After(deadline) {
			t.Fatalf("expected srv.pairing to reconnect after POST /api/pairing/reconnect, got %+v", srv.pairing.Status())
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestLegacyRuntimeRedactsPairingSecretsAndBasePathAndLANDisable(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")

	relaySrv, err := relaytunnel.NewServer(relaytunnel.ServerOptions{Token: "relay-reg-token"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relaySrv.Close() })
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	t.Cleanup(relayHTTP.Close)

	stateDir := t.TempDir()
	configPath := filepath.Join(stateDir, "config.yaml")
	initialCfg := fmt.Sprintf(
		"file_state_dir: %q\nfile_cache_dir: %q\nserver:\n  auth_token: %q\n  relay:\n    enabled: true\n    url: %q\n    token: %q\n    endpoint_id: %q\nconsole:\n  listen: 127.0.0.1:0\n  base_path: /console\n  pairing:\n    enabled: true\n    lan_direct: true\n    lan_port: 0\n",
		stateDir, filepath.Join(stateDir, "cache"), "legacy-runtime-secret", relayHTTP.URL, "relay-reg-token", "ep_legacy_test",
	)
	if err := os.WriteFile(configPath, []byte(initialCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	prevCfg, hadCfg := viper.Get("config"), viper.IsSet("config")
	viper.Set("config", configPath)
	t.Cleanup(func() {
		if hadCfg {
			viper.Set("config", prevCfg)
		} else {
			viper.Set("config", nil)
		}
	})

	reader, err := loadConsoleRuntimeConfig(configPath, consoleRuntimeOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	localRuntime := &consoleLocalRuntime{
		generation: &consoleLocalRuntimeGeneration{reader: reader},
		streamHub:  newConsoleStreamHub(),
		handler: daemonruntime.NewHandler(daemonruntime.RoutesOptions{
			Mode:          "console",
			AgentName:     "BasePath Morph",
			HealthEnabled: true,
		}),
	}
	srv := &server{
		cfg: serveConfig{
			listen:     "127.0.0.1:0",
			basePath:   "/console",
			stateDir:   stateDir,
			configPath: configPath,
			sessionTTL: time.Hour,
		},
		sessions:      newSessionStore(stateDir),
		streamTickets: newSessionStore(""),
		localRuntime:  localRuntime,
		endpoints: []runtimeEndpoint{
			{Ref: consoleLocalEndpointRef, Name: "Console", URL: consoleLocalEndpointURL},
		},
		endpointByRef: map[string]runtimeEndpoint{
			consoleLocalEndpointRef: {Ref: consoleLocalEndpointRef, Name: "Console", URL: consoleLocalEndpointURL},
		},
	}
	t.Cleanup(func() {
		srv.webSockets.CloseAndWait()
		_ = srv.sessions.Close()
		if srv.pairing != nil {
			srv.pairing.Close()
		}
		if srv.relayTunnel != nil {
			srv.relayTunnel.Close()
		}
	})

	srv.relayTunnel = relaytunnel.NewSupervisor(srv.incomingRuntimeHandler(), srv.logger())
	srv.syncRelayTunnel(reader)
	srv.pairing = newConsolePairingManager(srv, relaytunnel.SupervisorOptions{
		RetryMin: 20 * time.Millisecond,
		RetryMax: 80 * time.Millisecond,
	})
	srv.pairing.lanBindHost = "127.0.0.1"
	srv.syncPairing(reader)

	deadline := time.Now().Add(4 * time.Second)
	var st consolePairingStatus
	for {
		st = srv.pairing.Status()
		if st.State == PairingStateConnectedRelay && st.LANPort > 0 && st.PairingURI != "" && srv.relayTunnel.Status().State == relaytunnel.StateConnected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for relay+pairing ready: pairing=%+v relay=%+v", st, srv.relayTunnel.Status())
		}
		time.Sleep(15 * time.Millisecond)
	}
	parsedURI, err := relaye2e.ParsePairingURI(st.PairingURI)
	if err != nil {
		t.Fatal(err)
	}
	rid, _ := relaye2e.DeriveRoutingID(parsedURI.ConnectCode)

	// 1. Direct Console GET /console/api/settings/console includes full pairing_uri.
	directRec := httptest.NewRecorder()
	srv.handler().ServeHTTP(directRec, httptest.NewRequest(http.MethodGet, "/console/api/settings/console", nil))
	if directRec.Code != http.StatusOK || !strings.Contains(directRec.Body.String(), parsedURI.ConnectCode) {
		t.Fatalf("direct Console /console/api/settings/console expected full pairing_uri, got %d %s", directRec.Code, directRec.Body.String())
	}

	// 2. Legacy /runtime (both mounted at /console/runtime/... and over outbound relay /e/ep_legacy_test/runtime/...):
	// pairing-status/rotate/reconnect are NOT mounted (404), and GET+PUT /settings/console redact pairing_uri/connectCode!
	for _, path := range []string{
		"/settings/console/pairing-status",
		"/settings/console/pairing/rotate",
		"/settings/console/pairing/reconnect",
	} {
		method := http.MethodGet
		if !strings.HasSuffix(path, "pairing-status") {
			method = http.MethodPost
		}
		reqLocal := httptest.NewRequest(method, "/console/runtime"+path, nil)
		reqLocal.Header.Set("Authorization", "Bearer legacy-runtime-secret")
		recLocal := httptest.NewRecorder()
		srv.handler().ServeHTTP(recLocal, reqLocal)
		if recLocal.Code != http.StatusNotFound {
			t.Fatalf("legacy /console/runtime%s = %d, want 404", path, recLocal.Code)
		}

		reqRelay, _ := http.NewRequest(method, relayHTTP.URL+"/e/ep_legacy_test/runtime"+path, nil)
		reqRelay.Header.Set("Authorization", "Bearer legacy-runtime-secret")
		respRelay, rErr := http.DefaultClient.Do(reqRelay)
		if rErr != nil {
			t.Fatal(rErr)
		}
		_ = respRelay.Body.Close()
		if respRelay.StatusCode != http.StatusNotFound {
			t.Fatalf("relay legacy /runtime%s = %d, want 404", path, respRelay.StatusCode)
		}
	}

	reqRelaySettings, _ := http.NewRequest(http.MethodGet, relayHTTP.URL+"/e/ep_legacy_test/runtime/settings/console", nil)
	reqRelaySettings.Header.Set("Authorization", "Bearer legacy-runtime-secret")
	respRelaySettings, err := http.DefaultClient.Do(reqRelaySettings)
	if err != nil {
		t.Fatal(err)
	}
	relaySettingsBytes, _ := io.ReadAll(respRelaySettings.Body)
	_ = respRelaySettings.Body.Close()
	if respRelaySettings.StatusCode != http.StatusOK {
		t.Fatalf("relay GET /settings/console = %d: %s", respRelaySettings.StatusCode, string(relaySettingsBytes))
	}
	if strings.Contains(string(relaySettingsBytes), parsedURI.ConnectCode) || strings.Contains(string(relaySettingsBytes), "morph://connect") {
		t.Fatalf("legacy relay /settings/console leaked pairing URI or connectCode: %s", string(relaySettingsBytes))
	}

	putRelaySettings, _ := http.NewRequest(http.MethodPut, relayHTTP.URL+"/e/ep_legacy_test/runtime/settings/console",
		strings.NewReader(`{"config_changes":{"console.user_name":"Alice"}}`))
	putRelaySettings.Header.Set("Authorization", "Bearer legacy-runtime-secret")
	putRelaySettings.Header.Set("Content-Type", "application/json")
	respPutRelay, err := http.DefaultClient.Do(putRelaySettings)
	if err != nil {
		t.Fatal(err)
	}
	putRelayBytes, _ := io.ReadAll(respPutRelay.Body)
	_ = respPutRelay.Body.Close()
	if respPutRelay.StatusCode != http.StatusOK {
		t.Fatalf("relay PUT /settings/console = %d: %s", respPutRelay.StatusCode, string(putRelayBytes))
	}
	if strings.Contains(string(putRelayBytes), parsedURI.ConnectCode) || strings.Contains(string(putRelayBytes), "morph://connect") {
		t.Fatalf("legacy relay PUT /settings/console leaked pairing URI or connectCode: %s", string(putRelayBytes))
	}

	// 3. Paired client over LAN E2EE works seamlessly even with console.base_path = "/console",
	// and disabling console.pairing.lan_direct immediately closes the open LAN E2EE WebSocket!
	wsLAN, _, err := websocket.DefaultDialer.DialContext(context.Background(), fmt.Sprintf("ws://127.0.0.1:%d/__morph_e2e__?rid=%s", st.LANPort, rid), nil)
	if err != nil {
		t.Fatal(err)
	}
	lanConn, err := relaye2e.ClientHandshake(context.Background(), relaye2e.NewWSFrameConn(wsLAN, relaye2e.WSOptions{}), parsedURI.ConnectCode)
	if err != nil {
		t.Fatal(err)
	}
	lanSess := relaye2e.NewClientSession(lanConn)
	defer lanSess.Close()

	cfgReq, _ := http.NewRequest(http.MethodGet, "http://morph.e2e/api/auth/config", nil)
	cfgResp, err := lanSess.DoHTTP(cfgReq)
	if err != nil {
		t.Fatal(err)
	}
	cfgBody, _ := io.ReadAll(cfgResp.Body)
	_ = cfgResp.Body.Close()
	if cfgResp.StatusCode != http.StatusOK || !strings.Contains(string(cfgBody), `"e2e_paired":true`) {
		t.Fatalf("base_path=/console E2EE GET /api/auth/config = %d %s", cfgResp.StatusCode, string(cfgBody))
	}

	loginReq, _ := http.NewRequest(http.MethodPost, "http://morph.e2e/api/auth/login",
		strings.NewReader(`{"device":{"id":"fedcba9876543210fedcba9876543210","name":"iPhone","platform":"ios"}}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := lanSess.DoHTTP(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	var loginOut struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.NewDecoder(loginResp.Body).Decode(&loginOut)
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK || loginOut.AccessToken == "" {
		t.Fatalf("base_path=/console E2EE POST /api/auth/login = %d", loginResp.StatusCode)
	}

	epReq, _ := http.NewRequest(http.MethodGet, "http://morph.e2e/api/endpoints", nil)
	epReq.Header.Set("Authorization", "Bearer "+loginOut.AccessToken)
	epResp, err := lanSess.DoHTTP(epReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(epResp.Body)
	_ = epResp.Body.Close()
	if epResp.StatusCode != http.StatusOK {
		t.Fatalf("base_path=/console E2EE GET /api/endpoints = %d", epResp.StatusCode)
	}

	// Disable console.pairing.lan_direct -> open LAN E2EE session closes immediately!
	disableLANRec := httptest.NewRecorder()
	srv.handleConsoleSettings(disableLANRec, httptest.NewRequest(http.MethodPut, "/console/api/settings/console",
		strings.NewReader(`{"config_changes":{"console.pairing.lan_direct":false}}`)))
	if disableLANRec.Code != http.StatusOK {
		t.Fatalf("disable lan_direct = %d: %s", disableLANRec.Code, disableLANRec.Body.String())
	}
	select {
	case <-lanSess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("disabling console.pairing.lan_direct did not close active LAN E2EE WebSocket")
	}
}
