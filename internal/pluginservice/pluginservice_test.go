package pluginservice

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestServiceSupervisorStartRestartRetryAndTeardown(t *testing.T) {
	origInit, origMin := InitialBackoff, MinRetryAfter
	InitialBackoff = 30 * time.Millisecond
	MinRetryAfter = 25 * time.Millisecond
	t.Cleanup(func() {
		InitialBackoff = origInit
		MinRetryAfter = origMin
	})

	ctx := context.Background()
	state := t.TempDir()
	src := filepath.Join(t.TempDir(), "poller")
	writeFile(t, filepath.Join(src, plugins.NativeManifest), `{
  "name": "poller",
  "config": [
    { "key": "label", "type": "string", "default": "v1" }
  ],
  "canvas": { "entry": "canvas/index.html" },
  "service": { "entry": "service.js" }
}`)
	writeFile(t, filepath.Join(src, "canvas", "index.html"), "<!doctype html>")
	writeFile(t, filepath.Join(src, "service.js"), `
export async function run(host, signal) {
  const runs = ((await host.storage.get("runs")) || 0) + 1;
  await host.storage.set("runs", runs);
  await host.canvas.writeState({
    label: host.config.label,
    runs,
    aborted: signal.aborted,
  });
  if (runs === 1) {
    // Return custom retryAfterMs to test supervisor retry loop.
    return { retryAfterMs: 30 };
  }
  while (!signal.aborted) {
    await host.sleep(60000);
  }
  await host.storage.set("clean_shutdown", signal.aborted);
}
`)

	store := plugins.NewStore(state)
	// Linked install (local folder) so signature updates on config or file changes.
	if _, err := store.Install(ctx, plugins.InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}

	mgr := For(state)
	t.Cleanup(mgr.Close)
	mgr.Reconcile(ctx, slog.Default())

	stateFile := filepath.Join(store.DataDir("poller"), plugins.CanvasStateFile)
	waitForState := func(wantLabel string, minRuns int) {
		t.Helper()
		for deadline := time.Now().Add(4 * time.Second); ; time.Sleep(15 * time.Millisecond) {
			if raw, err := os.ReadFile(stateFile); err == nil {
				var st struct {
					Label string `json:"label"`
					Runs  int    `json:"runs"`
				}
				if json.Unmarshal(raw, &st) == nil && st.Label == wantLabel && st.Runs >= minRuns {
					return
				}
			}
			if time.Now().After(deadline) {
				raw, _ := os.ReadFile(stateFile)
				t.Fatalf("timed out waiting for canvas state label=%q runs>=%d; last=%s", wantLabel, minRuns, string(raw))
			}
		}
	}

	// 1. Service starts, writes canvas state, returns {retryAfterMs: 30}, and restarts to run #2.
	waitForState("v1", 2)

	// 2. Config change restarts the service with new host.config.label.
	if err := store.SetConfig(ctx, "poller", plugins.ConfigUpdate{
		Values: map[string]any{"label": "v2"},
	}); err != nil {
		t.Fatal(err)
	}
	mgr.Reconcile(ctx, slog.Default())
	waitForState("v2", 3)

	// 3. Disabling the plugin tears down the running service cleanly (signal.aborted flips true).
	if err := store.SetEnabled("poller", false); err != nil {
		t.Fatal(err)
	}
	mgr.Reconcile(ctx, slog.Default())
	if running := mgr.Running(); len(running) != 0 {
		t.Fatalf("expected 0 running services after disable, got %v", running)
	}
	storageBytes, err := os.ReadFile(filepath.Join(store.DataDir("poller"), "service_state.json"))
	if err != nil || !strings.Contains(string(storageBytes), `"clean_shutdown": true`) {
		t.Fatalf("service_state.json after teardown = %q, %v", string(storageBytes), err)
	}
}

func TestServiceSupervisorCrashBackoffAndMissingConfig(t *testing.T) {
	origInit, origMax := InitialBackoff, MaxBackoff
	InitialBackoff = 20 * time.Millisecond
	MaxBackoff = 60 * time.Millisecond
	t.Cleanup(func() {
		InitialBackoff = origInit
		MaxBackoff = origMax
	})

	ctx := context.Background()
	state := t.TempDir()

	// 1. Plugin with missing required config does not start until configured.
	needsCfg := filepath.Join(t.TempDir(), "needscfg")
	writeFile(t, filepath.Join(needsCfg, plugins.NativeManifest), `{
  "name": "needscfg",
  "config": [{ "key": "endpoint", "type": "string", "required": true }],
  "service": { "entry": "service.js" }
}`)
	writeFile(t, filepath.Join(needsCfg, "service.js"), `
export async function run(host, signal) {
  await host.canvas.writeState({ endpoint: host.config.endpoint });
  while (!signal.aborted) { await host.sleep(60000); }
}
`)

	// 2. Plugin whose service throws on first attempt, then recovers on retry after backoff.
	flaky := filepath.Join(t.TempDir(), "flaky")
	writeFile(t, filepath.Join(flaky, plugins.NativeManifest), `{
  "name": "flaky",
  "service": { "entry": "service.js" }
}`)
	writeFile(t, filepath.Join(flaky, "service.js"), `
export async function run(host, signal) {
  const attempts = ((await host.storage.get("attempts")) || 0) + 1;
  await host.storage.set("attempts", attempts);
  if (attempts < 2) {
    throw new Error("transient failure");
  }
  await host.canvas.writeState({ recovered: true, attempts });
  while (!signal.aborted) { await host.sleep(60000); }
}
`)

	store := plugins.NewStore(state)
	if _, err := store.Install(ctx, plugins.InstallOptions{Source: needsCfg, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Install(ctx, plugins.InstallOptions{Source: flaky, FromPerson: true}); err != nil {
		t.Fatal(err)
	}

	mgr := For(state)
	t.Cleanup(mgr.Close)
	mgr.Reconcile(ctx, slog.Default())

	// needscfg must not be running while endpoint is missing.
	for _, name := range mgr.Running() {
		if name == "needscfg" {
			t.Fatal("needscfg started despite missing required config")
		}
	}

	// flaky recovers on attempt 2 after bounded backoff.
	flakyState := filepath.Join(store.DataDir("flaky"), plugins.CanvasStateFile)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if b, err := os.ReadFile(flakyState); err == nil && strings.Contains(string(b), `"recovered":true`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("flaky service did not recover after throw backoff")
		}
	}

	// Setting required config starts needscfg on next Reconcile.
	if err := store.SetConfig(ctx, "needscfg", plugins.ConfigUpdate{
		Values: map[string]any{"endpoint": "https://api.example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	mgr.Reconcile(ctx, slog.Default())
	cfgState := filepath.Join(store.DataDir("needscfg"), plugins.CanvasStateFile)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if b, err := os.ReadFile(cfgState); err == nil && strings.Contains(string(b), `"https://api.example.com"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("needscfg service did not start after required setting was configured")
		}
	}

	// Removing plugin tears down its service.
	if err := store.Remove("flaky"); err != nil {
		t.Fatal(err)
	}
	mgr.Reconcile(ctx, slog.Default())
	for _, name := range mgr.Running() {
		if name == "flaky" {
			t.Fatal("flaky service still running after plugin removal")
		}
	}
}

func TestServiceExampleModuleContract(t *testing.T) {
	ctx := context.Background()
	schemaDir := filepath.Join("..", "..", "assets", "schema")
	module, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-service.example.js"))
	if err != nil {
		t.Fatal(err)
	}
	declared, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-service.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(declared), "export function run(host: Host, signal: ServiceSignal)") {
		t.Fatalf("morph-plugin-service.d.ts missing run(host, signal)")
	}
	if !strings.Contains(string(module), "export async function run(host, signal)") {
		t.Fatalf("morph-plugin-service.example.js missing run(host, signal)")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_, _ = io.WriteString(w, `{"healthy":true,"updated_at":"2026-12-28T00:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	src := filepath.Join(t.TempDir(), "exsvc")
	writeFile(t, filepath.Join(src, plugins.NativeManifest), `{
  "name": "exsvc",
  "config": [
    { "key": "server_url", "type": "string", "required": true },
    { "key": "poll_ms", "type": "number", "default": 5000 }
  ],
  "service": { "entry": "service.js" }
}`)
	writeFile(t, filepath.Join(src, "service.js"), string(module))
	state := t.TempDir()
	store := plugins.NewStore(state)
	if _, err := store.Install(ctx, plugins.InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetConfig(ctx, "exsvc", plugins.ConfigUpdate{
		Values: map[string]any{"server_url": srv.URL},
	}); err != nil {
		t.Fatal(err)
	}

	mgr := For(state)
	t.Cleanup(mgr.Close)
	mgr.Reconcile(ctx, slog.Default())

	stateFile := filepath.Join(store.DataDir("exsvc"), plugins.CanvasStateFile)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if b, err := os.ReadFile(stateFile); err == nil && strings.Contains(string(b), `"healthy":true`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("morph-plugin-service.example.js did not poll status into state.json")
		}
	}
}
