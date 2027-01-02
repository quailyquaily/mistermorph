package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestShowcaseChecklist(t *testing.T) {
	withShowcaseHelperBin(t)
	ctx := context.Background()
	root, err := filepath.Abs("../../plugins/showcase")
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(t.TempDir())
	if _, err := store.Install(ctx, InstallOptions{Source: root, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	view, err := store.Canvas("showcase")
	if err != nil {
		t.Fatal(err)
	}
	if view.ID != "showcase" || view.Type != CanvasTypeNative || view.Entry != "canvas/Page.tsx" || view.HTML != "" || view.CSP != "" || view.Surface != "both" || len(view.Actions) != 9 {
		t.Fatal("missing checklist or actions")
	}
	for _, step := range []struct{ name, args string }{
		{"add", `{"title":"Try it"}`}, {"set_done", `{"id":"add","done":true}`}, {"clear_done", `{}`}, {"sync_state", `{}`},
	} {
		if _, err := store.CanvasAction(ctx, CanvasActionRequest{Name: view.ID, Action: step.name, Args: json.RawMessage(step.args)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	state, err := store.CanvasState(view.ID)
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Items []struct{ Title string }
	}
	if err := json.Unmarshal(state.State, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 3 || list.Items[0].Title != "Try it" {
		t.Fatalf("unexpected state %s", state.State)
	}
}

func TestNativeCanvasModule(t *testing.T) {
	if os.Getenv("MISTER_MORPH_PLUGIN_COMPILER") == "" {
		t.Skip("set MISTER_MORPH_PLUGIN_COMPILER to test the standalone compiler")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, NativeManifest), `{"schema_version":2,"name":"independent","canvas":{"type":"native","entry":"Page.tsx"}}`)
	page := filepath.Join(root, "Page.tsx")
	writeFile(t, page, `import {mount,Text} from "nsh"; mount(() => <Text>First</Text>);`)
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: root, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(store.dir, ".canvas-cache", "independent.js")
	before, err := os.Stat(cache)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHTTPHandler(HTTPHandlerOptions{StateDir: state}).Routes()["/settings/plugins/canvas"]
	read := func() CanvasView {
		t.Helper()
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest("GET", "/settings/plugins/canvas?name=independent&native="+nativeCanvasRuntime, nil))
		var view CanvasView
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &view) != nil || view.Runtime != nativeCanvasRuntime || view.HTML != "" {
			t.Fatalf("invalid native response: %d %s", rec.Code, rec.Body.String())
		}
		return view
	}
	if first := read(); !strings.Contains(first.Module, "First") || strings.Contains(first.Module, "<Text>") {
		t.Fatal("expected compiled module")
	}
	if hit, err := os.Stat(cache); err != nil || !os.SameFile(before, hit) {
		t.Fatal("cache was replaced on a hit")
	}
	writeFile(t, page, `import {mount,Text} from "nsh"; mount(() => <Text>Second</Text>);`)
	if !strings.Contains(read().Module, "Second") {
		t.Fatal("stale module")
	}
	writeFile(t, page, `import {helper} from "./helper"; helper();`)
	if _, err := store.canvasView(context.Background(), "independent", nativeCanvasRuntime); err == nil {
		t.Fatal("unexpected local import")
	}
}

func TestNativeCanvasUIContractAndPrecompiledBundles(t *testing.T) {
	repoRoot := filepath.Join("..", "..")

	dtsRaw, err := os.ReadFile(filepath.Join(repoRoot, "assets", "schema", "morph-plugin-ui.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	mainRS, err := os.ReadFile(filepath.Join(repoRoot, "cmd", "morph-plugin-compiler", "src", "main.rs"))
	if err != nil {
		t.Fatal(err)
	}
	uiTSX, err := os.ReadFile(filepath.Join(repoRoot, "cmd", "morph-plugin-compiler", "src", "ui.tsx"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. morph-plugin-ui.d.ts exported values.
	dtsFnRe := regexp.MustCompile(`(?m)^\s*export\s+(?:function|const)\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	var dtsExports []string
	for _, m := range dtsFnRe.FindAllStringSubmatch(string(dtsRaw), -1) {
		dtsExports = append(dtsExports, m[1])
	}
	sort.Strings(dtsExports)

	// 2. main.rs morph/ui allowlist inside matches!(name.name.as_str(), ...).
	allowBlockRe := regexp.MustCompile(`(?s)matches!\(\s*name\.name\.as_str\(\),\s*(.*?)\)\s*\{`)
	allowBlock := allowBlockRe.FindStringSubmatch(string(mainRS))
	if len(allowBlock) != 2 {
		t.Fatal("could not locate morph/ui allowlist in cmd/morph-plugin-compiler/src/main.rs")
	}
	quotedRe := regexp.MustCompile(`"([A-Za-z_][A-Za-z0-9_]*)"`)
	var allowExports []string
	for _, m := range quotedRe.FindAllStringSubmatch(allowBlock[1], -1) {
		allowExports = append(allowExports, m[1])
	}
	sort.Strings(allowExports)

	// 3. ui.tsx __morphUI returned object keys.
	returnBlockRe := regexp.MustCompile(`(?s)return\s*\{([^}]*)\};\s*\}\)\(\);`)
	returnBlock := returnBlockRe.FindStringSubmatch(string(uiTSX))
	if len(returnBlock) != 2 {
		t.Fatal("could not locate __morphUI return object in cmd/morph-plugin-compiler/src/ui.tsx")
	}
	var uiExports []string
	for _, part := range strings.Split(returnBlock[1], ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		key, _, _ := strings.Cut(entry, ":")
		key = strings.TrimSpace(key)
		if key != "" {
			uiExports = append(uiExports, key)
		}
	}
	sort.Strings(uiExports)

	if !reflect.DeepEqual(dtsExports, allowExports) {
		t.Fatalf("morph-plugin-ui.d.ts exports %v != main.rs allowlist %v", dtsExports, allowExports)
	}
	if !reflect.DeepEqual(uiExports, allowExports) {
		t.Fatalf("ui.tsx exports %v != main.rs allowlist %v", uiExports, allowExports)
	}

	// 4. Verify all precompiled builtin native Canvas bundles are up to date.
	BuiltinsForTest(t)
	ctx := context.Background()
	store := NewStore(t.TempDir())
	t.Setenv("MISTER_MORPH_PLUGIN_COMPILER", "")

	var compilerBin string
	for _, candidate := range []string{
		os.Getenv("MISTER_MORPH_PLUGIN_COMPILER"),
		filepath.Join(repoRoot, "bin", "morph-plugin-compiler"),
		filepath.Join(repoRoot, "cmd", "morph-plugin-compiler", "target", "release", "morph-plugin-compiler"),
		filepath.Join(repoRoot, "cmd", "morph-plugin-compiler", "target", "debug", "morph-plugin-compiler"),
	} {
		if candidate == "" {
			continue
		}
		if abs, err := filepath.Abs(candidate); err == nil {
			if info, statErr := os.Stat(abs); statErr == nil && !info.IsDir() {
				compilerBin = abs
				break
			}
		}
	}

	for _, name := range []string{"models", "image-studio"} {
		pagePath := filepath.Join(repoRoot, "internal", "plugins", "builtin", name, "canvas", "Page.tsx")
		bundlePath := pagePath + ".js"
		source, err := os.ReadFile(pagePath)
		if err != nil {
			t.Fatalf("read %s: %v", pagePath, err)
		}
		bundle, err := os.ReadFile(bundlePath)
		if err != nil {
			t.Fatalf("read %s: %v", bundlePath, err)
		}
		wantHeader := precompiledBuiltinHeader(source)
		if !bytes.HasPrefix(bundle, []byte(wantHeader)) {
			gotLine, _, _ := strings.Cut(string(bundle), "\n")
			t.Fatalf("%s header = %q, want %q (regenerate precompiled bundle)", bundlePath, gotLine, strings.TrimSuffix(wantHeader, "\n"))
		}
		if name == "models" {
			for _, glyph := range []string{"⌕", "✕", "▾"} {
				if bytes.Contains(source, []byte(glyph)) || bytes.Contains(bundle, []byte(glyph)) {
					t.Errorf("models Canvas still contains hand-rolled glyph %q", glyph)
				}
			}
		}
		view, err := store.canvasView(ctx, name, nativeCanvasRuntime)
		if err != nil {
			t.Fatalf("canvasView(%s) precompiled fallback: %v", name, err)
		}
		wantBody := string(bundle[len(wantHeader):])
		if view.Module != wantBody {
			t.Fatalf("canvasView(%s) module length %d != bundle body length %d", name, len(view.Module), len(wantBody))
		}
		if compilerBin != "" {
			cmd := exec.CommandContext(ctx, compilerBin)
			cmd.Stdin = bytes.NewReader(source)
			compiled, err := cmd.Output()
			if err != nil {
				t.Fatalf("compile %s with %s: %v", pagePath, compilerBin, err)
			}
			if string(compiled) != wantBody {
				t.Fatalf("%s body does not match morph-plugin-compiler output (recompile bundle)", bundlePath)
			}
		}
	}
}
