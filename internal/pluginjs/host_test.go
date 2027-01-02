package pluginjs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

func writeTestPluginFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHostCanvasReadWriteAndAtomicity(t *testing.T) {
	root := filepath.Join(t.TempDir(), "notes")
	dataDir := filepath.Join(t.TempDir(), "data")
	writeTestPluginFile(t, filepath.Join(root, plugins.NativeManifest), `{
  "name": "notes",
  "canvas": { "entry": "canvas/index.html" }
}`)
	writeTestPluginFile(t, filepath.Join(root, "canvas", "index.html"), "<!doctype html><title>Notes</title>")
	writeTestPluginFile(t, filepath.Join(root, "canvas", "state.json"), `{"items":["seed"]}`)
	writeTestPluginFile(t, filepath.Join(root, "mod.js"), `
export async function read(host) {
  return await host.canvas.readState();
}
export async function write(host, val) {
  return await host.canvas.writeState(val);
}
export async function writeUndefined(host) {
  return await host.canvas.writeState(undefined);
}
`)

	p, err := plugins.Load(root, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	host, err := Start(ctx, Options{
		Plugin:    p,
		Entry:     "mod.js",
		StateFile: "test_state.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()

	// 1. Seed fallback before state.json exists in DataDir.
	var initial map[string]any
	if err := host.CallHook(ctx, "read", nil, &initial); err != nil {
		t.Fatalf("read seed state: %v", err)
	}
	items, _ := initial["items"].([]any)
	if len(items) != 1 || items[0] != "seed" {
		t.Fatalf("seed state = %#v, want [seed]", initial)
	}

	// 2. Write -> read round-trip and revision match.
	var writeRes struct {
		Revision string `json:"revision"`
	}
	if err := host.CallHook(ctx, "write", map[string]any{"count": 42, "items": []string{"a", "b"}}, &writeRes); err != nil {
		t.Fatalf("writeState: %v", err)
	}
	if len(writeRes.Revision) != 64 {
		t.Fatalf("revision = %q, want 64-char sha256 hex", writeRes.Revision)
	}
	diskBytes, err := os.ReadFile(filepath.Join(dataDir, plugins.CanvasStateFile))
	if err != nil {
		t.Fatalf("read state.json on disk: %v", err)
	}
	if gotRev := CanvasRevision(diskBytes); gotRev != writeRes.Revision {
		t.Fatalf("disk revision = %q, returned = %q", gotRev, writeRes.Revision)
	}

	var updated map[string]any
	if err := host.CallHook(ctx, "read", nil, &updated); err != nil {
		t.Fatalf("read updated state: %v", err)
	}
	if updated["count"] != float64(42) {
		t.Fatalf("updated state = %#v", updated)
	}

	// 3. write(undefined) writes "null".
	var nullRes struct {
		Revision string `json:"revision"`
	}
	if err := host.CallHook(ctx, "writeUndefined", nil, &nullRes); err != nil {
		t.Fatalf("writeUndefined: %v", err)
	}
	if nullRes.Revision == writeRes.Revision {
		t.Fatalf("expected revision to change after writing null")
	}
	rawRead, err := host.CallHookRaw(ctx, "read", nil)
	if err != nil || string(rawRead) != "null" {
		t.Fatalf("read after writeUndefined = %q, %v", string(rawRead), err)
	}

	// 4. Concurrent reads while writing never observe partial JSON.
	stopReaders := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, 4)
	stateFile := filepath.Join(dataDir, plugins.CanvasStateFile)
	for r := 0; r < 2; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
				}
				b, rErr := os.ReadFile(stateFile)
				if rErr != nil {
					continue
				}
				if !json.Valid(b) {
					errCh <- os.ErrInvalid
					return
				}
			}
		}()
	}
	for i := 0; i < 25; i++ {
		payload := map[string]any{
			"seq":  i,
			"blob": strings.Repeat("x", 4096),
		}
		if err := host.CallHook(ctx, "write", payload, nil); err != nil {
			close(stopReaders)
			wg.Wait()
			t.Fatalf("write %d: %v", i, err)
		}
	}
	close(stopReaders)
	wg.Wait()
	select {
	case rErr := <-errCh:
		t.Fatalf("concurrent reader observed partial/invalid JSON: %v", rErr)
	default:
	}

	// 5. Oversize rejection (> 1 MB).
	oversize := map[string]any{"big": strings.Repeat("a", MaxCanvasStateBytes+10)}
	if err := host.CallHook(ctx, "write", oversize, nil); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected oversize write rejection, got: %v", err)
	}

	// 6. Corrupt state file returns error to JS.
	if err := os.WriteFile(stateFile, []byte("{corrupt-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := host.CallHook(ctx, "read", nil, nil); err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Fatalf("expected corrupt state read error, got: %v", err)
	}
}

func TestHostServiceSignalAndHostContract(t *testing.T) {
	// Verify morph-plugin-host.d.ts declares canvas alongside config, fetch, storage, crypto, sleep.
	hostDTS, err := os.ReadFile(filepath.Join("..", "..", "assets", "schema", "morph-plugin-host.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"readonly config:", "fetch(", "readonly storage:", "readonly canvas:", "readState():", "writeState(", "readonly crypto:", "readonly models:", "catalog():", "readonly image:", "generate(", "edit(", "sleep(",
		"sha256Base64URL(", "randomHex(", "sha256Hex(", "md5Hex(", "hmacSha256Hex(", "hmacSha256Base64(",
		"gzipBase64(", "gunzipBase64(", "gunzipText(", "aesEncryptBase64(", "aesDecryptBase64(",
		"aesEncryptCacheFile(", "aesDecryptCacheFile(", "ed25519SignBase64(", "ed25519PrivateToX25519Base64(",
		"ed25519PublicToX25519Base64(", "x25519SharedKeyBase64(",
		"export type CryptoInput", "export type AESAlgorithm", "export interface AESBufferRequest",
		"export interface AESCacheFileRequest", "export interface ProcessedCacheFile",
	} {
		if !strings.Contains(string(hostDTS), want) {
			t.Errorf("morph-plugin-host.d.ts missing %q", want)
		}
	}

	root := filepath.Join(t.TempDir(), "svc")
	dataDir := filepath.Join(t.TempDir(), "data")
	writeTestPluginFile(t, filepath.Join(root, plugins.NativeManifest), `{"name":"svc"}`)
	writeTestPluginFile(t, filepath.Join(root, "service.js"), `
export const tools = [{ name: "ping", description: "Ping" }];

export async function run(host, signal) {
  await host.canvas.writeState({ started: true, aborted: signal.aborted });
  while (!signal.aborted) {
    await host.sleep(60000);
  }
  await host.storage.set("aborted_on_exit", signal.aborted);
  return { retryAfterMs: 250 };
}
`)

	p, err := plugins.Load(root, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	host, err := Start(context.Background(), Options{
		Plugin:       p,
		Entry:        "service.js",
		RequiredHook: "run",
		StateFile:    "service_state.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()

	var exported []map[string]any
	if err := host.ReadExport(context.Background(), "tools", &exported); err != nil || len(exported) != 1 || exported[0]["name"] != "ping" {
		t.Fatalf("ReadExport(tools) = %#v, %v", exported, err)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- host.RunService(runCtx, nil)
	}()

	stateFile := filepath.Join(dataDir, plugins.CanvasStateFile)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(stateFile); err == nil && strings.Contains(string(b), `"started":true`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("service did not write initial canvas state")
		}
	}

	// AbortService flips signal.aborted and wakes host.sleep(60000) immediately.
	host.AbortService()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunService returned error on graceful abort: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunService did not wake from host.sleep after AbortService")
	}

	storageBytes, err := os.ReadFile(filepath.Join(dataDir, "service_state.json"))
	if err != nil || !strings.Contains(string(storageBytes), `"aborted_on_exit": true`) {
		t.Fatalf("service_state.json = %q, %v", string(storageBytes), err)
	}
}

func TestHostModuleInitBoundedByTimeoutAndCancellation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "loopinit")
	dataDir := filepath.Join(t.TempDir(), "data")
	writeTestPluginFile(t, filepath.Join(root, plugins.NativeManifest), `{"name":"loopinit"}`)
	writeTestPluginFile(t, filepath.Join(root, "loop.js"), `
while (true) {}
export function run() {}
`)
	p, err := plugins.Load(root, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Bounded by InitTimeout even when parent is context.Background().
	started := time.Now()
	_, err = Start(context.Background(), Options{
		Plugin:       p,
		Entry:        "loop.js",
		RequiredHook: "run",
		InitTimeout:  80 * time.Millisecond,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Start with top-level infinite loop err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("Start took %v, expected bounded interruption", elapsed)
	}

	// 2. Bounded by InitContext cancellation.
	initCtx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	_, err = Start(context.Background(), Options{
		Plugin:       p,
		Entry:        "loop.js",
		RequiredHook: "run",
		InitContext:  initCtx,
		InitTimeout:  5 * time.Second,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start with canceled InitContext err = %v, want context.Canceled", err)
	}
}

func TestHostCallCancellationStopsSubsequentOperationsAndPreservesVM(t *testing.T) {
	var leakedHTTP atomic.Int32
	slowGate := make(chan struct{})
	defer close(slowGate)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			select {
			case <-r.Context().Done():
				return
			case <-slowGate:
				_, _ = w.Write([]byte("slow-ok"))
				return
			}
		}
		leakedHTTP.Add(1)
		_, _ = w.Write([]byte("leaked"))
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "canceltest")
	dataDir := filepath.Join(t.TempDir(), "data")
	writeTestPluginFile(t, filepath.Join(root, plugins.NativeManifest), `{"name":"canceltest"}`)
	writeTestPluginFile(t, filepath.Join(root, "tools.js"), `
export async function afterSleep(host, req) {
  setTimeout(() => {
    host.canvas.writeState({ leaked_from: "setTimeout" });
    host.fetch(req.leakUrl);
  }, 80);
  await host.sleep(80);
  await host.canvas.writeState({ leaked_from: "sleep" });
  await host.storage.set("leaked", true);
  await host.fetch(req.leakUrl);
  return "done";
}

export async function afterFetch(host, req) {
  try {
    await host.fetch(req.slowUrl);
  } catch (_) {
    await host.canvas.writeState({ leaked_from: "fetch_catch" });
    await host.fetch(req.leakUrl);
  }
  return "done";
}

export async function cpuLoop(host, req) {
  if (req && req.afterAwait) {
    await host.sleep(10);
  }
  while (true) {}
}

export async function healthy(host, req) {
  await host.canvas.writeState({ ok: req.tag });
  return { ok: req.tag };
}
`)

	p, err := plugins.Load(root, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	host, err := Start(context.Background(), Options{
		Plugin:    p,
		Entry:     "tools.js",
		StateFile: "tools_state.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()

	// 1. Cancel while awaiting host.sleep + pending setTimeout.
	sleepCtx, cancelSleep := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancelSleep()
	err = host.CallHook(sleepCtx, "afterSleep", map[string]any{"leakUrl": srv.URL + "/leak"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("afterSleep err = %v, want context.DeadlineExceeded", err)
	}

	// 2. Cancel while awaiting host.fetch (with catch block attempting post-cancel writes).
	fetchCtx, cancelFetch := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancelFetch()
	err = host.CallHook(fetchCtx, "afterFetch", map[string]any{
		"slowUrl": srv.URL + "/slow",
		"leakUrl": srv.URL + "/leak",
	}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("afterFetch err = %v, want context.DeadlineExceeded", err)
	}

	// Wait past the 80ms sleep/timer window to verify neither call performed side effects.
	time.Sleep(150 * time.Millisecond)
	stateFile := filepath.Join(dataDir, plugins.CanvasStateFile)
	if b, err := os.ReadFile(stateFile); err == nil {
		t.Fatalf("canceled tool calls wrote Canvas state: %s", string(b))
	}
	if b, err := os.ReadFile(filepath.Join(dataDir, "tools_state.json")); err == nil && strings.Contains(string(b), "leaked") {
		t.Fatalf("canceled tool call wrote storage state: %s", string(b))
	}
	if got := leakedHTTP.Load(); got != 0 {
		t.Fatalf("canceled tool calls sent %d leaked HTTP requests", got)
	}

	// 3. Synchronous CPU loops (both immediate and post-await) are interrupted cleanly.
	for _, afterAwait := range []bool{false, true} {
		loopCtx, cancelLoop := context.WithTimeout(context.Background(), 35*time.Millisecond)
		err = host.CallHook(loopCtx, "cpuLoop", map[string]any{"afterAwait": afterAwait}, nil)
		cancelLoop()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cpuLoop(afterAwait=%v) err = %v, want context.DeadlineExceeded", afterAwait, err)
		}
	}

	// 4. Long-lived VM remains healthy for subsequent calls.
	var okOut map[string]any
	if err := host.CallHook(context.Background(), "healthy", map[string]any{"tag": "still-alive"}, &okOut); err != nil {
		t.Fatalf("subsequent healthy call failed: %v", err)
	}
	if okOut["ok"] != "still-alive" {
		t.Fatalf("healthy output = %#v", okOut)
	}
}

func BenchmarkJSHostShortLivedVsLongLived(b *testing.B) {
	root := filepath.Join(b.TempDir(), "bench")
	dataDir := filepath.Join(b.TempDir(), "data")
	if err := os.MkdirAll(filepath.Join(root, ".morph-plugin"), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, plugins.NativeManifest), []byte(`{"name":"bench"}`), 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mod.js"), []byte(`export function onHook(host, input) { return { ok: true, n: input.n }; }`), 0o644); err != nil {
		b.Fatal(err)
	}
	p, err := plugins.Load(root, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()

	b.Run("ShortLived", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			h, err := Start(ctx, Options{Plugin: p, Entry: "mod.js", RequiredHook: "onHook", StateFile: "bench.json"})
			if err != nil {
				b.Fatal(err)
			}
			var out map[string]any
			if err := h.CallHook(ctx, "onHook", map[string]any{"n": i}, &out); err != nil {
				h.Close()
				b.Fatal(err)
			}
			h.Close()
		}
	})

	b.Run("LongLived", func(b *testing.B) {
		h, err := Start(ctx, Options{Plugin: p, Entry: "mod.js", RequiredHook: "onHook", StateFile: "bench.json"})
		if err != nil {
			b.Fatal(err)
		}
		defer h.Close()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			var out map[string]any
			if err := h.CallHook(ctx, "onHook", map[string]any{"n": i}, &out); err != nil {
				b.Fatal(err)
			}
		}
	})
}
