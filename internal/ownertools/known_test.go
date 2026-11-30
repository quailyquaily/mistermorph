package ownertools

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

func knownPaths(list []daemonruntime.KnownWorkspace) []string {
	var paths []string
	for _, w := range list {
		paths = append(paths, w.Path)
	}
	return paths
}

func knownAt(t *testing.T, list []daemonruntime.KnownWorkspace, path string) daemonruntime.KnownWorkspace {
	t.Helper()
	for _, w := range list {
		if w.Path == path {
			return w
		}
	}
	t.Fatalf("%s is not listed in %v", path, knownPaths(list))
	return daemonruntime.KnownWorkspace{}
}

// isBadRequest reports whether err is one the HTTP route answers with 400.
func isBadRequest(err error) bool {
	return reflect.TypeOf(err) == reflect.TypeOf(daemonruntime.BadRequest(""))
}

func TestKnownWorkspacesListsEveryEntryOfNoRun(t *testing.T) {
	f := newFixture(t)
	def := mustMkdir(t, filepath.Join(f.root, "default"))
	api := mustMkdir(t, filepath.Join(f.root, "proj", "api"))
	gone := filepath.Join(f.root, "gone")
	f.deps.DefaultWorkspaceDir = def + "/"
	now := time.Now()
	f.attach(f.topic("API work"), api)
	f.attach(f.topic("API bugs"), api+"/")
	for i := range 12 {
		f.attach(f.topic(fmt.Sprintf("More %02d", i)), api)
	}
	deleted := f.topic("Old")
	f.attach(deleted, filepath.Join(f.root, "deleted"))
	if _, err := f.topics.DeleteTopic(deleted); err != nil {
		t.Fatal(err)
	}
	// More than the tool lists at once.
	for i := range workspaceListMax + 20 {
		dir := mustMkdir(t, filepath.Join(f.root, "many", fmt.Sprintf("w%03d", i)))
		if err := f.ws.RecordUse(dir, now.Add(-time.Duration(i+1)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for dir, at := range map[string]time.Time{api: now.Add(2 * time.Hour), gone: now.Add(time.Hour), def: now.Add(-1000 * time.Hour)} {
		if err := f.ws.RecordUse(dir, at); err != nil {
			t.Fatal(err)
		}
	}

	list, err := KnownWorkspaces(f.deps)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != workspaceListMax+20+3 {
		t.Fatalf("listed %d: %v", len(list), knownPaths(list))
	}
	if list[0].Path != api || list[1].Path != gone || list[2].Path != filepath.Join(f.root, "many", "w000") || list[len(list)-1].Path != def {
		t.Fatalf("order = %v", knownPaths(list))
	}
	// The run's own workspace (the fixture's switch) is no part of it.
	if slices.Contains(knownPaths(list), f.topicWS) {
		t.Fatalf("a run's workspace is listed: %v", knownPaths(list))
	}
	if w := list[0]; !slices.Equal(w.Kinds, []string{"attached", "recent"}) || w.Display != "~/proj/api" || !w.Exists ||
		len(w.Topics) != workspaceTopicsMax || w.TopicsMore != 14-workspaceTopicsMax {
		t.Fatalf("attached = %+v", w)
	}
	if w := list[1]; w.Exists || !slices.Equal(w.Kinds, []string{"recent"}) {
		t.Fatalf("missing = %+v", w)
	}
	if w := list[len(list)-1]; !slices.Equal(w.Kinds, []string{"recent", "default"}) {
		t.Fatalf("default = %+v", w)
	}
	// The same entries, in the same order, as the agent is listed.
	var tool []string
	for _, w := range workspacesOf(t, f.mustCall(WorkspaceListName, map[string]any{"limit": 50.0})) {
		if path := w["path"].(string); path != f.topicWS {
			tool = append(tool, path)
		}
	}
	if !slices.Equal(tool, knownPaths(list)[:len(tool)]) {
		t.Fatalf("the tool lists %v", tool)
	}
}

func TestRememberWorkspace(t *testing.T) {
	f := newFixture(t)
	dir := mustMkdir(t, filepath.Join(f.root, "new"))
	before := time.Now()
	change, err := RememberWorkspace(f.deps, " "+dir+"/ ")
	if err != nil || !change.Changed || change.Path != dir {
		t.Fatalf("change = %+v, %v", change, err)
	}
	if w := knownAt(t, change.Workspaces, dir); !slices.Equal(w.Kinds, []string{"recent"}) || len(w.Topics) != 0 {
		t.Fatalf("remembered = %+v", w)
	}
	// Of no topic.
	if attached, err := f.ws.ListAttachments(""); err != nil || len(attached) != 0 {
		t.Fatalf("attachments = %+v, %v", attached, err)
	}
	if topics := f.topics.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 10}); len(topics) != 0 {
		t.Fatalf("topics = %+v", topics)
	}
	// It is there for another reader of the same state, and for the agent.
	other := f.deps
	other.Workspaces = workspace.NewStore(filepath.Join(f.state, "workspace_attachments.json"))
	list, err := KnownWorkspaces(other)
	if err != nil || len(list) != 1 || list[0].Path != dir {
		t.Fatalf("read again = %v, %v", knownPaths(list), err)
	}
	if out := f.mustCall(WorkspaceUseName, map[string]any{"path": dir}); out["workspace_dir"] != dir {
		t.Fatalf("workspace_use = %v", out)
	}
	uses, _ := f.ws.RecentUses(0)
	if len(uses) != 1 || uses[0].UsedAt.Before(before.Add(-time.Second)) {
		t.Fatalf("uses = %+v", uses)
	}

	// Once more: one entry still, and its time is a real use's.
	again, err := RememberWorkspace(f.deps, dir)
	if err != nil || again.Changed || len(again.Workspaces) != 1 {
		t.Fatalf("again = %+v, %v", again, err)
	}
	if now, _ := f.ws.RecentUses(0); len(now) != 1 || !now[0].UsedAt.Equal(uses[0].UsedAt) {
		t.Fatalf("uses = %+v, was %+v", now, uses)
	}

	// One known from a topic is remembered besides; it is not another entry.
	api := mustMkdir(t, filepath.Join(f.root, "api"))
	f.attach(f.topic("API"), api)
	change, err = RememberWorkspace(f.deps, api)
	if err != nil || change.Changed || len(change.Workspaces) != 2 {
		t.Fatalf("attached = %+v, %v", change, err)
	}
	if w := knownAt(t, change.Workspaces, api); !slices.Equal(w.Kinds, []string{"attached", "recent"}) {
		t.Fatalf("attached = %+v", w)
	}
}

func TestRememberWorkspaceKeepsThePathChecks(t *testing.T) {
	f := newFixture(t)
	secret := mustMkdir(t, filepath.Join(f.root, "secrets"))
	f.deps.DenyPaths = []string{"secrets"}
	link := filepath.Join(f.root, "innocent")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.root, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ path, want string }{
		"blank":              {" ", "path is required"},
		"relative":           {"proj", "not absolute"},
		"missing":            {filepath.Join(f.root, "missing"), "does not exist"},
		"a file":             {file, "not a directory"},
		"denied":             {secret, "denied"},
		"denied by a link":   {link, "denied"},
		"the state folder":   {f.state, "state folder"},
		"in the state":       {mustMkdir(t, filepath.Join(f.state, "in")), "state folder"},
		"a blank ~ relative": {"./x", "not absolute"},
	} {
		if _, err := RememberWorkspace(f.deps, c.path); err == nil || !strings.Contains(err.Error(), c.want) || !isBadRequest(err) {
			t.Errorf("%s: error = %v, want %q", name, err, c.want)
		}
	}
	if list, err := KnownWorkspaces(f.deps); err != nil || len(list) != 0 {
		t.Fatalf("listed = %v, %v", knownPaths(list), err)
	}
	f.deps.Workspaces = nil
	if _, err := RememberWorkspace(f.deps, f.topicWS); err == nil {
		t.Fatal("remembered with nowhere to")
	}
	if _, err := ForgetWorkspace(f.deps, f.topicWS); err == nil {
		t.Fatal("forgot with nowhere to")
	}
}

func TestForgetWorkspaceDropsTheRecentRecordOnly(t *testing.T) {
	f := newFixture(t)
	recent := mustMkdir(t, filepath.Join(f.root, "recent"))
	if err := os.WriteFile(filepath.Join(recent, "kept.txt"), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(f.root, "gone")
	api := mustMkdir(t, filepath.Join(f.root, "api"))
	def := mustMkdir(t, filepath.Join(f.root, "default"))
	f.deps.DefaultWorkspaceDir = def
	topicID := f.topic("API")
	f.attach(topicID, api)
	// A record may be in other words than the list's path.
	for _, dir := range []string{recent, recent + "/", gone, api, def} {
		if err := f.ws.RecordUse(dir, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{recent, gone, api, def} {
		change, err := ForgetWorkspace(f.deps, dir)
		if err != nil || !change.Changed || change.Path != dir {
			t.Fatalf("forget %s = %+v, %v", dir, change, err)
		}
	}
	list, err := KnownWorkspaces(f.deps)
	if err != nil || len(list) != 2 {
		t.Fatalf("left = %v, %v", knownPaths(list), err)
	}
	if w := knownAt(t, list, api); !slices.Equal(w.Kinds, []string{"attached"}) || len(w.Topics) != 1 {
		t.Fatalf("attached = %+v", w)
	}
	if w := knownAt(t, list, def); !slices.Equal(w.Kinds, []string{"default"}) {
		t.Fatalf("default = %+v", w)
	}
	if dir, err := workspace.LookupWorkspaceDir(f.ws, ConsoleScopePrefix+topicID); err != nil || dir != api {
		t.Fatalf("attachment = %q, %v", dir, err)
	}
	if raw, err := os.ReadFile(filepath.Join(recent, "kept.txt")); err != nil || string(raw) != "kept" {
		t.Fatalf("file = %q, %v", raw, err)
	}

	// Nothing to forget: attached only, default only, unknown.
	for _, dir := range []string{api, def, recent} {
		change, err := ForgetWorkspace(f.deps, dir)
		if err != nil || change.Changed || len(change.Workspaces) != 2 {
			t.Fatalf("forget %s again = %+v, %v", dir, change, err)
		}
	}
	for _, bad := range []string{"", "api"} {
		if _, err := ForgetWorkspace(f.deps, bad); !isBadRequest(err) {
			t.Fatalf("forget %q: %v", bad, err)
		}
	}
}
