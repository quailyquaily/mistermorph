package plugins

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// docs/plugins.md: "A local folder is linked, not copied: it is read in place, changes to it apply
// at once". A change inside a linked folder does not touch the index, so the Runtime also watches
// what it read the linked plugins from: the next run of a running agent has the folder as it is.
func TestInsight_LinkedPluginChangeNotSeenByRuntime(t *testing.T) {
	root := fixture(t)
	state := t.TempDir()
	if _, err := NewStore(state).Install(context.Background(), InstallOptions{Source: root}); err != nil {
		t.Fatal(err)
	}
	names := func() string {
		run := For(state).Begin(slog.Default(), "console:t1", "")
		if run == nil {
			t.Fatal("no plugins for the run")
		}
		var out []string
		for _, s := range run.Skills() {
			out = append(out, s.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(); got != "demo:greet demo:plain" {
		t.Fatalf("skills = %q", got)
	}

	// The linked folder gets a new skill.
	writeFile(t, filepath.Join(root, "skills", "added", "SKILL.md"), "---\nname: added\ndescription: New.\n---\nNew.\n")

	// A fresh read of the folder sees it...
	records, err := NewStore(state).List()
	if err != nil || len(records) != 1 {
		t.Fatalf("records = %+v, %v", records, err)
	}
	p, err := NewStore(state).Load(records[0])
	if err != nil || len(p.Skills) != 3 {
		t.Fatalf("a fresh Load sees %d skills, %v", len(p.Skills), err)
	}
	// ...and so must the next run of a running agent.
	if got := names(); !strings.Contains(got, "demo:added") {
		t.Fatalf("skills of the next run = %q: the linked folder's new skill is not there", got)
	}

	// So are a changed hooks file and a changed skill.
	writeFile(t, filepath.Join(root, "hooks", "hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"true"}]}]}}`)
	writeFile(t, filepath.Join(root, "skills", "greet", "SKILL.md"), "---\nname: hello\ndescription: Renamed.\n---\nHello.\n")
	run := For(state).Begin(slog.Default(), "console:t1", "")
	if run == nil || len(run.plugins) != 1 {
		t.Fatalf("run = %+v", run)
	}
	if hooks := run.plugins[0].Hooks; len(hooks) != 1 || len(hooks[EventStop]) != 1 {
		t.Fatalf("hooks of the next run = %+v, want the changed file's one Stop hook", hooks)
	}
	if got := names(); !strings.Contains(got, "demo:hello") || strings.Contains(got, "demo:greet") {
		t.Fatalf("skills of the next run = %q, want the renamed skill", got)
	}
}

// While neither the index nor a linked folder changes, runs share the plugins as they were read:
// nothing is parsed again, and the conversations' sessions are kept.
func TestRuntimeKeepsPluginsWhileNothingChanges(t *testing.T) {
	root := fixture(t)
	state := t.TempDir()
	if _, err := NewStore(state).Install(context.Background(), InstallOptions{Source: root}); err != nil {
		t.Fatal(err)
	}
	rt := For(state)
	first := rt.Begin(slog.Default(), "console:t1", "")
	if first == nil || len(first.plugins) != 1 {
		t.Fatalf("run = %+v", first)
	}
	state1 := rt.session("console:t1")
	second := rt.Begin(slog.Default(), "console:t1", "")
	if second == nil || len(second.plugins) != 1 || second.plugins[0] != first.plugins[0] {
		t.Fatal("the plugin was read again though nothing changed")
	}
	if rt.session("console:t1") != state1 {
		t.Fatal("the conversation's session was started again though nothing changed")
	}

	// A linked plugin that stops loading is gone from the next run, and back once it is mended.
	manifest := filepath.Join(root, ".claude-plugin", "plugin.json")
	writeFile(t, manifest, `{"name":`)
	if run := rt.Begin(slog.Default(), "console:t1", ""); run != nil {
		t.Fatalf("a plugin with a broken manifest reached a run: %+v", run.plugins)
	}
	writeFile(t, manifest, `{"name":"demo","version":"1.2.4"}`)
	if run := rt.Begin(slog.Default(), "console:t1", ""); run == nil || len(run.plugins) != 1 || run.plugins[0].Version != "1.2.4" {
		t.Fatalf("the mended plugin did not come back: %+v", run)
	}
}
