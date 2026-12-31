package consolecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentlink"
	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/spf13/viper"
)

func TestConsoleRelayDynamicActivationAndInternalTokenRejection(t *testing.T) {
	relaySrv, err := relaytunnel.NewServer(relaytunnel.ServerOptions{Token: "relay-reg-token"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relaySrv.Close() })
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	t.Cleanup(relayHTTP.Close)

	stateDir := t.TempDir()
	reader := viper.New()
	reader.Set("server.auth_token", "")
	localRuntime := &consoleLocalRuntime{
		generation: &consoleLocalRuntimeGeneration{reader: reader},
		// Simulate the internal local-only token minted when server.auth_token is unset.
		authToken: "ephemeral-internal-only-token",
		handler: daemonruntime.NewHandler(daemonruntime.RoutesOptions{
			Mode:          "console",
			AgentName:     "Relayed Morph",
			AuthToken:     "ephemeral-internal-only-token",
			HealthEnabled: true,
		}),
	}
	srv := &server{
		cfg:          serveConfig{basePath: "/", stateDir: stateDir},
		localRuntime: localRuntime,
	}
	handler := srv.handler()

	// Before server.auth_token is configured, /runtime/* must 404 even if someone sends the internal token.
	req := httptest.NewRequest(http.MethodGet, "/runtime/settings/agent", nil)
	req.Header.Set("Authorization", "Bearer ephemeral-internal-only-token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("runtime route before server.auth_token status = %d, want 404", rec.Code)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		srv.endpointWorkersWG.Wait()
	})
	srv.relayTunnel = relaytunnel.NewSupervisor(srv.incomingRuntimeHandler(), nil, relaytunnel.SupervisorOptions{
		RetryMin: 20 * time.Millisecond,
		RetryMax: 100 * time.Millisecond,
	})
	srv.startRelayTunnel(runCtx)

	// Enabling relay without server.auth_token refuses to connect.
	reader.Set("server.relay.enabled", true)
	reader.Set("server.relay.url", relayHTTP.URL)
	reader.Set("server.relay.token", "relay-reg-token")
	srv.syncRelayTunnel(reader)
	if st := srv.relayTunnel.Status(); st.State != relaytunnel.StateError || !strings.Contains(st.Error, "server.auth_token") {
		t.Fatalf("relay status without server.auth_token = %+v, want error", st)
	}

	// Simulate dynamic settings reload setting server.auth_token: /runtime and relay tunnel come up without restart.
	nextReader := viper.New()
	nextReader.Set("server.auth_token", "configured-remote-token")
	nextReader.Set("server.relay.enabled", true)
	nextReader.Set("server.relay.url", relayHTTP.URL)
	nextReader.Set("server.relay.token", "relay-reg-token")
	localRuntime.generation = &consoleLocalRuntimeGeneration{reader: nextReader}
	localRuntime.authToken = "configured-remote-token"
	localRuntime.handler = daemonruntime.NewHandler(daemonruntime.RoutesOptions{
		Mode:          "console",
		AgentName:     "Relayed Morph",
		AuthToken:     "configured-remote-token",
		HealthEnabled: true,
	})
	srv.syncRelayTunnel(nextReader)

	deadline := time.Now().Add(4 * time.Second)
	var st relaytunnel.Status
	for {
		st = srv.relayTunnel.Status()
		if st.State == relaytunnel.StateConnected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for relay tunnel to connect: %+v", st)
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !strings.HasPrefix(st.InstanceID, "inst_") || st.EndpointID != st.InstanceID {
		t.Fatalf("default endpoint_id = %q, want instance_id %q", st.EndpointID, st.InstanceID)
	}

	// Internal token is still rejected; configured server.auth_token succeeds over the relay.
	badReq, _ := http.NewRequest(http.MethodGet, st.EndpointURL+"/overview", nil)
	badReq.Header.Set("Authorization", "Bearer ephemeral-internal-only-token")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("relayed request with internal token: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("internal token status = %d, want 401", badResp.StatusCode)
	}

	goodReq, _ := http.NewRequest(http.MethodGet, st.EndpointURL+"/overview", nil)
	goodReq.Header.Set("Authorization", "Bearer configured-remote-token")
	goodResp, err := http.DefaultClient.Do(goodReq)
	if err != nil {
		t.Fatalf("relayed request with configured token: %v", err)
	}
	_ = goodResp.Body.Close()
	if goodResp.StatusCode != http.StatusOK {
		t.Fatalf("configured token status = %d, want 200", goodResp.StatusCode)
	}
}

func TestTwoConsolesConnectEndToEndAcrossRelay(t *testing.T) {
	const (
		relayRegToken = "shared-relay-token"
		remoteAuthTok = "morph-b-runtime-token"
		taskID        = "task_relayed_1"
	)

	// 1. Start the stateless relay server.
	relaySrv, err := relaytunnel.NewServer(relaytunnel.ServerOptions{Token: relayRegToken})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relaySrv.Close() })
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	t.Cleanup(relayHTTP.Close)

	// 2. Start Morph B behind "NAT" (no HTTP listener opened at all — outbound relay tunnel only!).
	stateDirB := t.TempDir()
	uploadDirB := filepath.Join(stateDirB, "workspace")
	if err := os.MkdirAll(uploadDirB, 0o755); err != nil {
		t.Fatal(err)
	}
	readerB := viper.New()
	readerB.Set("server.auth_token", remoteAuthTok)
	readerB.Set("contacts.agent_link.enabled", true)
	readerB.Set("server.relay.enabled", true)
	readerB.Set("server.relay.url", relayHTTP.URL)
	readerB.Set("server.relay.token", relayRegToken)
	readerB.Set("server.relay.endpoint_id", "morph-b")

	runtimeB := &consoleLocalRuntime{
		generation: &consoleLocalRuntimeGeneration{reader: readerB},
		authToken:  remoteAuthTok,
		streamHub:  newConsoleStreamHub(),
	}
	runtimeB.streamHub.PublishReasoning(taskID, "hello through relay")
	runtimeB.handler = daemonruntime.NewHandler(daemonruntime.RoutesOptions{
		Mode:          "console",
		AgentName:     "Morph B",
		AuthToken:     remoteAuthTok,
		HealthEnabled: true,
		RuntimePaths: runtimepaths.Paths{
			StateDir: stateDirB,
			CacheDir: filepath.Join(stateDirB, "cache"),
		},
		Workspace: daemonruntime.WorkspaceRoutes{
			DefaultDir: uploadDirB,
		},
		TaskTopic: daemonruntime.TaskTopicRoutes{
			Submit: func(_ context.Context, req daemonruntime.SubmitTaskRequest) (daemonruntime.SubmitTaskResponse, error) {
				return daemonruntime.SubmitTaskResponse{ID: taskID, Status: daemonruntime.TaskRunning}, nil
			},
			TaskReader: daemonruntime.NewMemoryStore(10),
		},
	})
	consoleB := &server{
		cfg:          serveConfig{basePath: "/", stateDir: stateDirB},
		localRuntime: runtimeB,
	}
	consoleB.agentLink = newAgentLinkSupervisor(consoleB)
	receivedOnB := make(chan agentlink.Message, 1)
	consoleB.agentLink.node.SetHandler(func(_ context.Context, msg agentlink.Message) error {
		select {
		case receivedOnB <- msg:
		default:
		}
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		consoleB.webSockets.CloseAndWait()
		consoleB.endpointWorkersWG.Wait()
	})
	consoleB.agentLink.start(ctx)
	consoleB.relayTunnel = relaytunnel.NewSupervisor(consoleB.incomingRuntimeHandler(), nil, relaytunnel.SupervisorOptions{
		RetryMin: 20 * time.Millisecond,
		RetryMax: 100 * time.Millisecond,
	})
	consoleB.startRelayTunnel(ctx)

	deadline := time.Now().Add(4 * time.Second)
	for consoleB.relayTunnel.Status().State != relaytunnel.StateConnected {
		if time.Now().After(deadline) {
			t.Fatalf("Morph B relay tunnel failed to connect: %+v", consoleB.relayTunnel.Status())
		}
		time.Sleep(15 * time.Millisecond)
	}
	relayedEndpointURL := consoleB.relayTunnel.Status().EndpointURL

	// 3. Start Morph A's Console and point its endpoint at Morph B's relayed URL.
	stateDirA := t.TempDir()
	readerA := viper.New()
	readerA.Set("contacts.agent_link.enabled", true)
	runtimeA := &consoleLocalRuntime{
		generation: &consoleLocalRuntimeGeneration{reader: readerA},
		streamHub:  newConsoleStreamHub(),
		handler:    daemonruntime.NewHandler(daemonruntime.RoutesOptions{Mode: "console", AgentName: "Morph A", HealthEnabled: true}),
	}
	epRef := "ep_morph_b"
	remoteEndpoint := runtimeEndpoint{
		Ref:    epRef,
		Name:   "Morph B via Relay",
		URL:    relayedEndpointURL,
		Client: newDaemonTaskClient(relayedEndpointURL, remoteAuthTok),
	}
	consoleA := &server{
		cfg:           serveConfig{basePath: "/", stateDir: stateDirA},
		localRuntime:  runtimeA,
		streamTickets: newSessionStore(""),
		endpoints:     []runtimeEndpoint{remoteEndpoint},
		endpointByRef: map[string]runtimeEndpoint{epRef: remoteEndpoint},
	}
	consoleA.agentLink = newAgentLinkSupervisor(consoleA)
	consoleAHTTP := httptest.NewServer(consoleA.handler())
	t.Cleanup(func() {
		cancel()
		consoleA.webSockets.CloseAndWait()
		consoleAHTTP.Close()
		consoleA.endpointWorkersWG.Wait()
	})
	consoleA.agentLink.start(ctx)
	consoleA.agentLink.sync(ctx, consoleA.endpoints)

	// (a) Endpoint validation passes with valid token and fails with wrong token.
	if err := consoleA.validateConsoleEndpointConnections(ctx, []runtimeEndpointConfig{
		{Name: "Morph B via Relay", URL: relayedEndpointURL, AuthToken: remoteAuthTok},
	}); err != nil {
		t.Fatalf("validateConsoleEndpointConnections valid token: %v", err)
	}
	if err := consoleA.validateConsoleEndpointConnections(ctx, []runtimeEndpointConfig{
		{Name: "Morph B via Relay", URL: relayedEndpointURL, AuthToken: "wrong-token"},
	}); err == nil {
		t.Fatal("expected validateConsoleEndpointConnections with wrong token to fail")
	}

	// (b) Submit task via Console A's remote client.
	status, body, err := remoteEndpoint.Client.Proxy(ctx, http.MethodPost, "/tasks", []byte(`{"task":"hi"}`), "application/json")
	if err != nil || status != http.StatusOK || !strings.Contains(string(body), taskID) {
		t.Fatalf("relayed task submit = (%d, %s, %v)", status, string(body), err)
	}

	// (c) Stream live task events (/stream/ws) from Morph B through Relay -> Console A -> WebSocket client.
	ticket, _, err := consoleA.streamTickets.Create(time.Minute)
	if err != nil {
		t.Fatalf("create stream ticket: %v", err)
	}
	streamWSURL := "ws" + strings.TrimPrefix(consoleAHTTP.URL, "http") + "/api/stream/ws?ticket=" + ticket + "&endpoint=" + epRef + "&task_id=" + taskID
	streamConn, _, err := websocket.DefaultDialer.DialContext(context.Background(), streamWSURL, http.Header{"Origin": []string{consoleAHTTP.URL}})
	if err != nil {
		t.Fatalf("dial Console A stream proxy: %v", err)
	}
	defer streamConn.Close()
	_ = streamConn.SetReadDeadline(time.Now().Add(4 * time.Second))
	var frame consoleStreamFrame
	if err := streamConn.ReadJSON(&frame); err != nil {
		t.Fatalf("read relayed stream frame: %v", err)
	}
	if frame.TaskID != taskID || frame.Reasoning != "hello through relay" {
		t.Fatalf("relayed stream frame = %#v", frame)
	}

	// (d) Upload file (/files/upload) across the relay.
	var uploadBuf bytes.Buffer
	mw := multipart.NewWriter(&uploadBuf)
	part, err := mw.CreateFormFile("files", "hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("relayed file contents"))
	_ = mw.Close()
	upReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, relayedEndpointURL+"/files/upload", &uploadBuf)
	upReq.Header.Set("Authorization", "Bearer "+remoteAuthTok)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		t.Fatalf("relayed file upload: %v", err)
	}
	var upPayload map[string]any
	_ = json.NewDecoder(upResp.Body).Decode(&upPayload)
	_ = upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("relayed file upload status = %d, payload = %+v", upResp.StatusCode, upPayload)
	}

	// (e) Agent Link (/agentlink/ws) discovery & message delivery across the relay!
	instanceB := consoleB.agentLink.node.InstanceID()
	deadline = time.Now().Add(5 * time.Second)
	for {
		peers := consoleA.agentLink.node.Peers()
		found := false
		for _, p := range peers {
			if p.InstanceID == instanceB {
				found = true
				break
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Agent A did not discover Agent B (%s) across relay; peers = %+v", instanceB, peers)
		}
		time.Sleep(25 * time.Millisecond)
	}

	delivStatus, sendErr := consoleA.agentLink.node.Send(ctx, instanceB, busruntime.MessageEnvelope{
		MessageID: "msg_across_relay_1",
		Text:      "hello Morph B across the relay!",
		SentAt:    time.Now().UTC().Format(time.RFC3339),
		SessionID: "sess_relay_1",
	}, 1, 5*time.Second)
	if sendErr != nil || delivStatus.Status != agentlink.StatusDelivered {
		t.Fatalf("Agent Link send across relay = (%+v, %v), want delivered", delivStatus, sendErr)
	}
	select {
	case msg := <-receivedOnB:
		if msg.Envelope.Text != "hello Morph B across the relay!" {
			t.Fatalf("Agent B received text = %q", msg.Envelope.Text)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for Agent B to receive Agent Link message across relay")
	}
}

// A save that corrects the relay token at the same URL must answer for the saved settings: the
// old token's error belongs to the config it replaced.
func TestConsoleSettingsSaveDoesNotReportReplacedRelayConfigError(t *testing.T) {
	relaySrv, err := relaytunnel.NewServer(relaytunnel.ServerOptions{Token: "relay-reg-token"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relaySrv.Close() })
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	t.Cleanup(relayHTTP.Close)

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	config := "server:\n  auth_token: runtime-token\n  relay:\n    enabled: true\n    url: " + relayHTTP.URL +
		"\n    token: wrong-token\n    endpoint_id: home-mac\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	prevConfig, hadConfig := viper.Get("config"), viper.IsSet("config")
	viper.Set("config", configPath)
	t.Cleanup(func() {
		if hadConfig {
			viper.Set("config", prevConfig)
		} else {
			viper.Set("config", nil)
		}
	})

	srv := &server{cfg: serveConfig{basePath: "/", stateDir: t.TempDir(), configPath: configPath}}
	// A retry far beyond the test: the wrong token's error stays until the config changes.
	srv.relayTunnel = relaytunnel.NewSupervisor(http.NotFoundHandler(), nil, relaytunnel.SupervisorOptions{
		RetryMin: time.Hour,
		RetryMax: time.Hour,
	})
	t.Cleanup(srv.relayTunnel.Close)
	srv.syncRelayTunnelFromSavedConfig()

	waitForState := func(want string) relaytunnel.Status {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for {
			rec := httptest.NewRecorder()
			srv.handleConsoleRelayStatus(rec, httptest.NewRequest(http.MethodGet, "/api/settings/console/relay-status", nil))
			var st relaytunnel.Status
			if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
				t.Fatalf("relay-status body %q: %v", rec.Body.String(), err)
			}
			if st.State == want {
				return st
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for relay state %q: %+v", want, st)
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	if st := waitForState(relaytunnel.StateError); !strings.Contains(st.Error, "401") {
		t.Fatalf("wrong token status = %+v, want a 401 rejection", st)
	}

	req := httptest.NewRequest(http.MethodPut, "/api/settings/console",
		strings.NewReader(`{"config_changes":{"server.relay.token":"relay-reg-token"}}`))
	rec := httptest.NewRecorder()
	srv.handleConsoleSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		RelayStatus relaytunnel.Status `json:"relay_status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	saved := payload.RelayStatus
	if saved.State == relaytunnel.StateError || saved.Error != "" {
		t.Fatalf("save response relay_status = %+v, want the new config's state without the old error", saved)
	}
	if saved.State != relaytunnel.StateConnecting && saved.State != relaytunnel.StateConnected {
		t.Fatalf("save response relay_status state = %q, want connecting or connected", saved.State)
	}
	if want := relayHTTP.URL + "/e/home-mac/runtime"; saved.EndpointURL != want {
		t.Fatalf("save response endpoint_url = %q, want %q", saved.EndpointURL, want)
	}
	waitForState(relaytunnel.StateConnected)
}
