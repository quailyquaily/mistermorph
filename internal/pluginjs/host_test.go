package pluginjs

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

	// 5. Oversize rejection (> 256 KB).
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
	for _, want := range []string{"readonly config:", "fetch(", "readonly storage:", "readonly canvas:", "readState():", "writeState(", "readonly crypto:", "sleep("} {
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
