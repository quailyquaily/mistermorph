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

	"github.com/gorilla/websocket"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/relaye2e"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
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
				Addrs: []netip.Prefix{netip.MustParsePrefix("192.168.1.50/24")},
			},
			{
				Name:  "docker0",
				Flags: net.FlagUp,
				Addrs: []netip.Prefix{netip.MustParsePrefix("172.17.0.1/16")},
			},
			{
				Name:  "tailscale0",
				Flags: net.FlagUp,
				Addrs: []netip.Prefix{netip.MustParsePrefix("100.90.1.2/32")},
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
	wsRelay, _, err := websocket.DefaultDialer.Dial(relayClientURL, nil)
	if err != nil {
		t.Fatalf("phone dial relay E2EE: %v", err)
	}
	phoneConn, err := relaye2e.ClientHandshake(context.Background(), relaye2e.NewWSFrameConn(wsRelay, relaye2e.WSOptions{}), target.ConnectCode)
	if err != nil {
		t.Fatalf("phone handshake: %v", err)
	}
	phoneSess := relaye2e.NewClientSession(phoneConn)
	defer phoneSess.Close()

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

	// Re-dialing with the same revoked device client_id under the unrotated code is refused on login!
	wsLanRev, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/__morph_e2e__?rid=%s", st.LANPort, rid), nil)
	if err != nil {
		t.Fatal(err)
	}
	revConn, err := relaye2e.ClientHandshake(context.Background(), relaye2e.NewWSFrameConn(wsLanRev, relaye2e.WSOptions{}), target.ConnectCode)
	if err != nil {
		t.Fatal(err)
	}
	revSess := relaye2e.NewClientSession(revConn)
	loginReq2, _ := http.NewRequest(http.MethodPost, "http://morph.e2e/api/auth/login", strings.NewReader(loginBody))
	loginResp2, err := revSess.DoHTTP(loginReq2)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(loginResp2.Body)
	_ = loginResp2.Body.Close()
	if loginResp2.StatusCode != http.StatusForbidden {
		t.Fatalf("revoked device re-login status = %d, want 403", loginResp2.StatusCode)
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

	wsOldLAN, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/__morph_e2e__?rid=%s", st.LANPort, oldRID), nil)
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
