package plugins

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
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
