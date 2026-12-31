package relaytunnel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/websocket"
)

func TestURLHelpers(t *testing.T) {
	tests := []struct {
		name     string
		rawURL   string
		id       string
		wantNorm string
		wantWS   string
		wantExt  string
		wantErr  bool
	}{
		{
			name:     "https root",
			rawURL:   "https://relay.example.com/",
			id:       "inst_0123456789abcdef0123456789abcdef",
			wantNorm: "https://relay.example.com",
			wantWS:   "wss://relay.example.com/v1/tunnel?endpoint_id=inst_0123456789abcdef0123456789abcdef",
			wantExt:  "https://relay.example.com/e/inst_0123456789abcdef0123456789abcdef/runtime",
		},
		{
			name:     "ws scheme with base path",
			rawURL:   "ws://127.0.0.1:9090/subpath/",
			id:       "home-mac",
			wantNorm: "http://127.0.0.1:9090/subpath",
			wantWS:   "ws://127.0.0.1:9090/subpath/v1/tunnel?endpoint_id=home-mac",
			wantExt:  "http://127.0.0.1:9090/subpath/e/home-mac/runtime",
		},
		{
			name:    "reject embedded credentials",
			rawURL:  "https://user:pass@relay.example.com",
			id:      "home-mac",
			wantErr: true,
		},
		{
			name:    "reject bad scheme",
			rawURL:  "ftp://relay.example.com",
			id:      "home-mac",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			norm, err := NormalizeRelayURL(tc.rawURL)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeRelayURL(%q) = %q, want error", tc.rawURL, norm)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeRelayURL(%q) error = %v", tc.rawURL, err)
			}
			if norm != tc.wantNorm {
				t.Fatalf("NormalizeRelayURL(%q) = %q, want %q", tc.rawURL, norm, tc.wantNorm)
			}
			wsURL, err := TunnelWebSocketURL(tc.rawURL, tc.id)
			if err != nil || wsURL != tc.wantWS {
				t.Fatalf("TunnelWebSocketURL = (%q, %v), want (%q, nil)", wsURL, err, tc.wantWS)
			}
			extURL, err := ExternalRuntimeURL(tc.rawURL, tc.id)
			if err != nil || extURL != tc.wantExt {
				t.Fatalf("ExternalRuntimeURL = (%q, %v), want (%q, nil)", extURL, err, tc.wantExt)
			}
		})
	}
}

func TestRelayServerAuthValidationAndOffline(t *testing.T) {
	relay, err := NewServer(ServerOptions{Token: "relay-secret"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	httpSrv := httptest.NewServer(relay.Handler())
	t.Cleanup(httpSrv.Close)

	// Health endpoint works without auth.
	resp, err := http.Get(httpSrv.URL + "/health")
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200", resp.StatusCode)
	}

	// Missing / wrong token on /v1/tunnel returns 401.
	wsBase := "ws" + strings.TrimPrefix(httpSrv.URL, "http")
	for _, hdr := range []string{"", "Bearer wrong"} {
		h := http.Header{}
		if hdr != "" {
			h.Set("Authorization", hdr)
		}
		ws, wsResp, dialErr := websocket.DefaultDialer.DialContext(context.Background(), wsBase+"/v1/tunnel?endpoint_id=ep1", h)
		if ws != nil {
			_ = ws.Close()
			t.Fatal("expected tunnel dial without valid token to fail")
		}
		if dialErr == nil || wsResp == nil || wsResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("tunnel dial auth = (%v, %v), want 401", dialErr, wsResp)
		}
		_ = wsResp.Body.Close()
	}

	// Invalid endpoint_id returns 400.
	validHdr := http.Header{"Authorization": []string{"Bearer relay-secret"}}
	ws, wsResp, dialErr := websocket.DefaultDialer.DialContext(context.Background(), wsBase+"/v1/tunnel?endpoint_id=bad/id", validHdr)
	if ws != nil {
		_ = ws.Close()
		t.Fatal("expected invalid endpoint_id to fail")
	}
	if dialErr == nil || wsResp == nil || wsResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("tunnel dial bad id = (%v, %v), want 400", dialErr, wsResp)
	}
	_ = wsResp.Body.Close()

	// Offline endpoint returns 503.
	offResp, err := http.Get(httpSrv.URL + "/e/ep_offline/runtime/health")
	if err != nil {
		t.Fatalf("GET offline endpoint: %v", err)
	}
	defer offResp.Body.Close()
	if offResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("offline status = %d, want 503", offResp.StatusCode)
	}
}

func TestRelayEndToEndHTTPWebSocketLargeStreamAndReplacement(t *testing.T) {
	relay, err := NewServer(ServerOptions{Token: "relay-secret"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	relayHTTP := httptest.NewServer(relay.Handler())
	t.Cleanup(relayHTTP.Close)

	makeRuntimeHandler := func(label string) http.Handler {
		mux := http.NewServeMux()
		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"mode":"console","label":"`+label+`"}`)
		})
		mux.HandleFunc("/tasks", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer runtime-secret" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[],"label":"`+label+`"}`)
		})
		mux.HandleFunc("/files/upload", func(w http.ResponseWriter, r *http.Request) {
			h := sha256.New()
			n, copyErr := io.Copy(h, r.Body)
			if copyErr != nil {
				http.Error(w, copyErr.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("X-Upload-Bytes", http.CanonicalHeaderKey(""))
			_, _ = w.Write(h.Sum(nil))
			_ = n
		})
		mux.HandleFunc("/stream/ws", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer runtime-secret" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			ws, upErr := upgrader.Upgrade(w, r)
			if upErr != nil {
				return
			}
			defer ws.Close()
			for {
				mt, msg, readErr := ws.ReadMessage()
				if readErr != nil {
					return
				}
				if writeErr := ws.WriteMessage(mt, append([]byte(label+":"), msg...)); writeErr != nil {
					return
				}
			}
		})
		return mux
	}

	opts := SupervisorOptions{
		RetryMin: 20 * time.Millisecond,
		RetryMax: 100 * time.Millisecond,
	}

	// Guardrail: refuses to connect when RuntimeAuthConfigured is false.
	sup1 := NewSupervisor(makeRuntimeHandler("first"), nil, opts)
	t.Cleanup(sup1.Close)
	sup1.Update(Config{
		Enabled:               true,
		RelayURL:              relayHTTP.URL,
		RelayToken:            "relay-secret",
		DefaultEndpointID:     "inst_0123456789abcdef0123456789abcdef",
		RuntimeAuthConfigured: false,
	})
	if st := sup1.Status(); st.State != StateError || !strings.Contains(st.Error, "server.auth_token") {
		t.Fatalf("status without runtime auth = %+v, want error mentioning server.auth_token", st)
	}

	// Connect first runtime.
	sup1.Update(Config{
		Enabled:               true,
		RelayURL:              relayHTTP.URL,
		RelayToken:            "relay-secret",
		EndpointID:            "home-box",
		DefaultEndpointID:     "inst_0123456789abcdef0123456789abcdef",
		RuntimeAuthConfigured: true,
	})
	waitForSupervisorState(t, sup1, StateConnected)

	extURL := relayHTTP.URL + "/e/home-box/runtime"

	// 1. Unauthenticated /health succeeds; /tasks checks runtime's own server.auth_token.
	resp, err := http.Get(extURL + "/health")
	if err != nil {
		t.Fatalf("relayed /health: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"label":"first"`) {
		t.Fatalf("relayed /health = %d %s", resp.StatusCode, string(body))
	}

	unauthResp, err := http.Get(extURL + "/tasks")
	if err != nil {
		t.Fatalf("relayed unauth /tasks: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("relayed unauth /tasks = %d, want 401", unauthResp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, extURL+"/tasks", nil)
	req.Header.Set("Authorization", "Bearer runtime-secret")
	authResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("relayed auth /tasks: %v", err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("relayed auth /tasks = %d, want 200", authResp.StatusCode)
	}

	// 2. WebSocket echo through /stream/ws works end-to-end.
	wsExtURL := "ws" + strings.TrimPrefix(extURL, "http") + "/stream/ws"
	wsClient, _, err := websocket.DefaultDialer.DialContext(context.Background(), wsExtURL, http.Header{
		"Authorization": []string{"Bearer runtime-secret"},
	})
	if err != nil {
		t.Fatalf("relayed ws dial: %v", err)
	}
	if err := wsClient.WriteMessage(websocket.TextMessage, []byte("ping")); err != nil {
		t.Fatalf("relayed ws write: %v", err)
	}
	_, echoed, err := wsClient.ReadMessage()
	_ = wsClient.Close()
	if err != nil || string(echoed) != "first:ping" {
		t.Fatalf("relayed ws read = (%q, %v), want first:ping", string(echoed), err)
	}

	// 3. Large multi-megabyte upload streams cleanly across chunked WS frames.
	payload := make([]byte, (2<<20)+12345) // > 2 MiB
	_, _ = rand.Read(payload)
	wantSum := sha256.Sum256(payload)
	upResp, err := http.Post(extURL+"/files/upload", "application/octet-stream", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("relayed upload: %v", err)
	}
	gotSum, _ := io.ReadAll(upResp.Body)
	_ = upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK || !bytes.Equal(gotSum, wantSum[:]) {
		t.Fatalf("relayed upload sum mismatch (status %d)", upResp.StatusCode)
	}

	// 4. Reconnect replacement: second supervisor with the same endpoint_id replaces the first.
	// Disable sup1 reconnects after closing or spin up sup2 and shut sup1 down once displaced.
	sup2 := NewSupervisor(makeRuntimeHandler("second"), nil, opts)
	t.Cleanup(sup2.Close)
	sup2.Update(Config{
		Enabled:               true,
		RelayURL:              relayHTTP.URL,
		RelayToken:            "relay-secret",
		EndpointID:            "home-box",
		RuntimeAuthConfigured: true,
	})
	waitForSupervisorState(t, sup2, StateConnected)
	sup1.Close()

	deadline := time.Now().Add(3 * time.Second)
	for {
		r2, err := http.Get(extURL + "/health")
		if err == nil {
			b2, _ := io.ReadAll(r2.Body)
			_ = r2.Body.Close()
			if r2.StatusCode == http.StatusOK && strings.Contains(string(b2), `"label":"second"`) {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for second tunnel session to serve /health")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Disabling disconnects cleanly and relay immediately returns 503.
	sup2.Update(Config{Enabled: false})
	deadline = time.Now().Add(2 * time.Second)
	for {
		off, err := http.Get(extURL + "/health")
		if err == nil {
			_ = off.Body.Close()
			if off.StatusCode == http.StatusServiceUnavailable {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for disabled tunnel to report 503")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitForSupervisorState(t *testing.T, sup *Supervisor, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		st := sup.Status()
		if st.State == want {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("supervisor state = %+v, want %q", sup.Status(), want)
}

func TestEndpointIDWithSurroundingWhitespaceIsRejected(t *testing.T) {
	for _, id := range []string{" ep1", "ep1 ", "\tep1", "ep1\n", " "} {
		if ValidEndpointID(id) {
			t.Errorf("ValidEndpointID(%q) = true, want false", id)
		}
		if _, err := TunnelWebSocketURL("https://relay.example.com", id); err == nil {
			t.Errorf("TunnelWebSocketURL accepted endpoint id %q", id)
		}
		if _, err := ExternalRuntimeURL("https://relay.example.com", id); err == nil {
			t.Errorf("ExternalRuntimeURL accepted endpoint id %q", id)
		}
	}
	// Settings input is typed by a person: it is trimmed, then checked.
	if got, err := NormalizeEndpointID("  home-mac "); err != nil || got != "home-mac" {
		t.Fatalf("NormalizeEndpointID = (%q, %v), want home-mac", got, err)
	}

	relay, err := NewServer(ServerOptions{Token: "relay-secret"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	httpSrv := httptest.NewServer(relay.Handler())
	t.Cleanup(httpSrv.Close)
	wsBase := "ws" + strings.TrimPrefix(httpSrv.URL, "http")
	hdr := http.Header{"Authorization": []string{"Bearer relay-secret"}}
	for _, raw := range []string{"%20ep1", "ep1%20", "ep1%0A"} {
		ws, resp, dialErr := websocket.DefaultDialer.DialContext(context.Background(), wsBase+"/v1/tunnel?endpoint_id="+raw, hdr)
		if ws != nil {
			_ = ws.Close()
			t.Fatalf("tunnel dial with endpoint_id=%s succeeded", raw)
		}
		if dialErr == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("tunnel dial endpoint_id=%s = (%v, %v), want 400", raw, dialErr, resp)
		}
		_ = resp.Body.Close()
	}
}
