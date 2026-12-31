package relaytunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/relaye2e"
	"github.com/quailyquaily/mistermorph/internal/websocket"
)

func TestRelayE2EZeroKnowledgeConcurrentClientsRetiredCodeAnd4000StandDown(t *testing.T) {
	relay, err := NewServer(ServerOptions{Token: "relay-reg-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	relayHTTP := httptest.NewServer(relay.Handler())
	t.Cleanup(relayHTTP.Close)

	activeCode, err := relaye2e.GenerateConnectCode()
	if err != nil {
		t.Fatal(err)
	}
	activeRID, _ := relaye2e.DeriveRoutingID(activeCode)

	retiredCode, err := relaye2e.GenerateConnectCode()
	if err != nil {
		t.Fatal(err)
	}
	retiredRID, _ := relaye2e.DeriveRoutingID(retiredCode)

	snap := relaye2e.CodeSnapshot{
		Active:  &relaye2e.CodeRecord{Code: activeCode, RoutingID: activeRID},
		Retired: []relaye2e.CodeRecord{{Code: retiredCode, RoutingID: retiredRID, Retired: true}},
	}

	makeStreamHandler := func(hostLabel string) E2EStreamHandler {
		mux := http.NewServeMux()
		mux.HandleFunc("/api/whoami", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"host":%q,"client":%q}`, hostLabel, r.URL.Query().Get("c"))
		})
		return func(ws *websocket.Conn, rid string) {
			fc := relaye2e.NewWSFrameConn(ws, relaye2e.WSOptions{})
			defer fc.Close()
			conn, err := relaye2e.ServerHandshake(context.Background(), fc, rid, snap.Matcher())
			if err != nil {
				return
			}
			sess := relaye2e.NewServerSession(conn, mux)
			<-sess.Done()
		}
	}

	// 1. Offline client request returns 503 without needing relay_token.
	clientURL, err := E2EClientWebSocketURL(relayHTTP.URL, activeRID)
	if err != nil {
		t.Fatal(err)
	}
	wsOff, respOff, dialErr := websocket.DefaultDialer.DialContext(context.Background(), clientURL, nil)
	if wsOff != nil {
		_ = wsOff.Close()
		t.Fatal("expected offline E2EE client dial to fail")
	}
	if dialErr == nil || respOff == nil || respOff.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("offline client dial = (%v, %v), want 503", dialErr, respOff)
	}
	_ = respOff.Body.Close()

	// 2. Host 1 registers active + retired routingIDs using relay_token.
	opts := SupervisorOptions{
		RetryMin: 20 * time.Millisecond,
		RetryMax: 80 * time.Millisecond,
	}
	host1 := NewE2EHostSupervisor(makeStreamHandler("host-1"), nil, opts)
	t.Cleanup(host1.Close)
	host1.Update(E2EHostConfig{
		Enabled:           true,
		RelayURL:          relayHTTP.URL,
		RelayToken:        "relay-reg-secret",
		ActiveRoutingID:   activeRID,
		RetiredRoutingIDs: []string{retiredRID},
	})
	waitForE2EHostState(t, host1, StateConnected)

	// 3. Multiple concurrent phones connect WITHOUT relay_token and run multiplexed HTTP simultaneously!
	const numClients = 5
	errCh := make(chan error, numClients)
	var wg sync.WaitGroup
	for i := 0; i < numClients; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ws, _, err := websocket.DefaultDialer.DialContext(context.Background(), clientURL, nil) // NO relay_token!
			if err != nil {
				errCh <- fmt.Errorf("client %d dial: %w", idx, err)
				return
			}
			fc := relaye2e.NewWSFrameConn(ws, relaye2e.WSOptions{})
			conn, err := relaye2e.ClientHandshake(context.Background(), fc, activeCode)
			if err != nil {
				errCh <- fmt.Errorf("client %d handshake: %w", idx, err)
				return
			}
			sess := relaye2e.NewClientSession(conn)
			defer sess.Close()

			req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://morph.e2e/api/whoami?c=phone-%d", idx), nil)
			resp, err := sess.DoHTTP(req)
			if err != nil {
				errCh <- fmt.Errorf("client %d DoHTTP: %w", idx, err)
				return
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			want := fmt.Sprintf(`{"host":"host-1","client":"phone-%d"}`, idx)
			if strings.TrimSpace(string(body)) != want {
				errCh <- fmt.Errorf("client %d body = %q, want %q", idx, string(body), want)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// 4. Phone dialing retired routingID over the relay receives verified HMAC pairing-replaced proof!
	retiredClientURL, _ := E2EClientWebSocketURL(relayHTTP.URL, retiredRID)
	// Wait briefly if retired listener goroutine is still finishing handshake.
	var retiredDialWS *websocket.Conn
	deadline := time.Now().Add(3 * time.Second)
	for {
		ws, resp, dErr := websocket.DefaultDialer.DialContext(context.Background(), retiredClientURL, nil)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if dErr == nil {
			retiredDialWS = ws
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("retired routingID never became reachable on relay: %v", dErr)
		}
		time.Sleep(15 * time.Millisecond)
	}
	_, retErr := relaye2e.ClientHandshake(context.Background(), relaye2e.NewWSFrameConn(retiredDialWS, relaye2e.WSOptions{}), retiredCode)
	var repErr *relaye2e.PairingReplacedError
	if !errors.As(retErr, &repErr) || !repErr.Verified {
		t.Fatalf("retired relay client handshake = %v, want verified PairingReplacedError", retErr)
	}

	// 5. Takeover arbitration (CloseCode 4000 "replaced"): Host 2 registers the same activeRID.
	// Host 1 transitions to StateReplaced and DOES NOT auto-reconnect (no reconnect war!).
	host2 := NewE2EHostSupervisor(makeStreamHandler("host-2"), nil, opts)
	t.Cleanup(host2.Close)
	host2.Update(E2EHostConfig{
		Enabled:         true,
		RelayURL:        relayHTTP.URL,
		RelayToken:      "relay-reg-secret",
		ActiveRoutingID: activeRID,
	})
	waitForE2EHostState(t, host2, StateConnected)
	waitForE2EHostState(t, host1, StateReplaced)

	// Wait > 4x RetryMax to prove host1 remains in StateReplaced and does NOT steal registration back from host2!
	time.Sleep(160 * time.Millisecond)
	if st1 := host1.Status(); st1.State != StateReplaced {
		t.Fatalf("host1 did not stay in StateReplaced: %+v", st1)
	}
	if st2 := host2.Status(); st2.State != StateConnected {
		t.Fatalf("host2 was displaced by reconnect war: %+v", st2)
	}

	// Calling Reconnect() ("Use this computer") on host1 reclaims activeRID and puts host2 into StateReplaced!
	host1.Reconnect()
	waitForE2EHostState(t, host1, StateConnected)
	waitForE2EHostState(t, host2, StateReplaced)
}

func TestLegacyTunnel4000StandDownAndReconnect(t *testing.T) {
	relay, err := NewServer(ServerOptions{Token: "relay-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	relayHTTP := httptest.NewServer(relay.Handler())
	t.Cleanup(relayHTTP.Close)

	opts := SupervisorOptions{
		RetryMin: 20 * time.Millisecond,
		RetryMax: 60 * time.Millisecond,
	}
	cfg := Config{
		Enabled:               true,
		RelayURL:              relayHTTP.URL,
		RelayToken:            "relay-secret",
		EndpointID:            "shared-slug",
		RuntimeAuthConfigured: true,
	}

	sup1 := NewSupervisor(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "sup1")
	}), nil, opts)
	t.Cleanup(sup1.Close)
	sup1.Update(cfg)
	waitForSupervisorState(t, sup1, StateConnected)

	sup2 := NewSupervisor(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "sup2")
	}), nil, opts)
	t.Cleanup(sup2.Close)
	sup2.Update(cfg)
	waitForSupervisorState(t, sup2, StateConnected)
	waitForSupervisorState(t, sup1, StateReplaced)

	// Verify sup1 does not fight sup2.
	time.Sleep(150 * time.Millisecond)
	if sup1.Status().State != StateReplaced || sup2.Status().State != StateConnected {
		t.Fatalf("unexpected tunnel states: sup1=%+v sup2=%+v", sup1.Status(), sup2.Status())
	}

	// Explicit Reconnect() on sup1 reclaims shared-slug and puts sup2 into StateReplaced.
	sup1.Reconnect()
	waitForSupervisorState(t, sup1, StateConnected)
	waitForSupervisorState(t, sup2, StateReplaced)
}

func waitForE2EHostState(t *testing.T, sup *E2EHostSupervisor, want string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		if sup.Status().State == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("E2EHostSupervisor status = %+v, want %q", sup.Status(), want)
		}
		time.Sleep(15 * time.Millisecond)
	}
}
