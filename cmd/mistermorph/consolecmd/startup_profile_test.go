package consolecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/startupprofile"
)

// lockedBuffer collects the startup report, which the server writes from a background goroutine
// while the test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestServeStartupProfileOutputsTimingsAndMilestones(t *testing.T) {
	stateDir := t.TempDir()
	configPath := filepath.Join(stateDir, "config.yaml")
	if err := os.WriteFile(configPath, []byte("llm:\n  provider: openai\n  model: gpt-5.2\n  api_key: test-key\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config.yaml) error = %v", err)
	}

	var report lockedBuffer
	prof := startupprofile.New(time.Now().Add(-2*time.Millisecond), &report)
	prof.RecordBootSpan("cli.init")

	ctx, cancel := context.WithCancel(startupprofile.WithContext(context.Background(), prof))
	defer cancel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	errCh := make(chan error, 1)
	go func() {
		errCh <- runConsole(ctx, serveConfig{
			listen:     addr,
			basePath:   "/",
			sessionTTL: time.Hour,
			stateDir:   stateDir,
			configPath: configPath,
		})
	}()

	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/api/endpoints")
		if err == nil {
			var body bytes.Buffer
			_, _ = body.ReadFrom(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.Contains(body.String(), `"health_pending":false`) {
				ready = true
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ready {
		cancel()
		t.Fatal("local endpoint did not become ready in time")
	}

	// Wait briefly for the initial background health check to finish emitting the profile.
	waitDeadline := time.Now().Add(time.Second)
	for time.Now().Before(waitDeadline) && !strings.Contains(report.String(), "=== Morph Console Startup Profile ===") {
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("runConsole() error = %v", err)
	}

	out := report.String()
	for _, want := range []string{
		"=== Morph Console Startup Profile ===",
		"cli.init",
		"console.runtime_config",
		"console.local_runtime",
		"local_runtime.prepare_generation",
		"local_runtime.task_store",
		"http_listening",
		"local_endpoint_ready",
		"all_endpoints_checked",
		"heap_live=",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("startup profile missing %q:\n%s", want, out)
		}
	}
}

func TestNewServerPrimesLocalEndpointReadyBeforeBackgroundRefresh(t *testing.T) {
	stateDir := t.TempDir()
	configPath := filepath.Join(stateDir, "config.yaml")
	if err := os.WriteFile(configPath, []byte("llm:\n  provider: openai\n  model: gpt-5.2\n  api_key: test-key\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config.yaml) error = %v", err)
	}
	srv, err := newServer(serveConfig{
		listen:     "127.0.0.1:0",
		basePath:   "/",
		sessionTTL: time.Hour,
		stateDir:   stateDir,
		configPath: configPath,
		endpoints: []runtimeEndpointConfig{
			{Ref: "ep_remote", Name: "Remote", URL: "http://127.0.0.1:1", AuthToken: "tok"},
		},
	})
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	defer srv.localRuntime.Close()
	defer func() { _ = srv.sessions.Close() }()
	defer srv.managed.Close()

	req := httptest.NewRequest(http.MethodGet, "/api/endpoints", nil)
	rec := httptest.NewRecorder()
	srv.handleEndpoints(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	var payload struct {
		Items []struct {
			Ref           string `json:"endpoint_ref"`
			Connected     bool   `json:"connected"`
			CanSubmit     bool   `json:"can_submit"`
			HealthPending bool   `json:"health_pending"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if len(payload.Items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(payload.Items))
	}
	local := payload.Items[0]
	if local.Ref != consoleLocalEndpointRef || !local.Connected || !local.CanSubmit || local.HealthPending {
		t.Fatalf("local endpoint = %+v, want connected+can_submit without health_pending", local)
	}
	remote := payload.Items[1]
	if remote.Ref != "ep_remote" || remote.Connected || !remote.HealthPending {
		t.Fatalf("remote endpoint = %+v, want pending before background probe", remote)
	}
}
