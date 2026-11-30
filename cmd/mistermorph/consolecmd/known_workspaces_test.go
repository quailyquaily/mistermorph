package consolecmd

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

// The Console's list of known workspaces over the runtime's HTTP API, for the Console that reads it
// in this process and for the one that reads it through the proxy: what is added stays, of no topic,
// and what is forgotten takes nothing else with it.
func TestKnownWorkspacesOverHTTP(t *testing.T) {
	h := newSoloHarness(t)
	added, attached := t.TempDir(), t.TempDir()
	kindsOf := func(list []daemonruntime.KnownWorkspace, dir string) []string {
		for _, w := range list {
			if w.Path == dir {
				return w.Kinds
			}
		}
		return nil
	}
	listed := func() []daemonruntime.KnownWorkspace {
		t.Helper()
		var out struct {
			Workspaces []daemonruntime.KnownWorkspace `json:"workspaces"`
		}
		h.client.ok("GET", "/workspace/known", nil, &out)
		return out.Workspaces
	}
	var topic daemonruntime.TopicInfo
	h.client.ok("POST", "/topics", map[string]string{"title": "API"}, &topic)
	h.client.ok("PUT", "/workspace", map[string]string{"topic_id": topic.ID, "workspace_dir": attached}, nil)

	var change daemonruntime.KnownWorkspaceChange
	h.client.ok("POST", "/workspace/known", map[string]string{"path": added}, &change)
	if !change.Changed || !slices.Equal(kindsOf(change.Workspaces, added), []string{"recent"}) {
		t.Fatalf("added = %+v", change)
	}
	h.client.ok("POST", "/workspace/known", map[string]string{"path": attached}, &change)
	if got := kindsOf(listed(), attached); !slices.Equal(got, []string{"attached", "recent"}) {
		t.Fatalf("attached = %v", got)
	}
	var page struct {
		Items []daemonruntime.TopicInfo `json:"items"`
	}
	h.client.ok("GET", "/topics", nil, &page)
	for _, item := range page.Items {
		var ws daemonruntime.WorkspaceResolution
		h.client.ok("GET", "/workspace?topic_id="+url.QueryEscape(item.ID), nil, &ws)
		if want := map[bool]string{true: attached}[item.ID == topic.ID]; ws.WorkspaceDir != want && ws.Source == "attachment" {
			t.Fatalf("topic %s works in %+v", item.ID, ws)
		}
	}

	for _, dir := range []string{added, attached} {
		h.client.ok("DELETE", "/workspace/known?path="+url.QueryEscape(dir), nil, &change)
		if !change.Changed {
			t.Fatalf("forgot %+v", change)
		}
		if _, err := os.Stat(dir); err != nil {
			t.Fatal(err)
		}
	}
	list := listed()
	if kindsOf(list, added) != nil || !slices.Equal(kindsOf(list, attached), []string{"attached"}) {
		t.Fatalf("left = %+v", list)
	}
	var ws daemonruntime.WorkspaceResolution
	h.client.ok("GET", "/workspace?topic_id="+topic.ID, nil, &ws)
	if ws.WorkspaceDir != attached {
		t.Fatalf("attachment = %+v", ws)
	}
	if status := h.client.request("POST", "/workspace/known", map[string]string{"path": filepath.Join(added, "missing")}, nil); status != 400 {
		t.Fatalf("a missing folder: %d", status)
	}
}
