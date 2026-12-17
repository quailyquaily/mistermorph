package plugins

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A cloned plugin is kept in <state>/plugins/<name>, beside the index of installed plugins
// (<state>/plugins/plugins.json), and its name comes from the fetched repository's manifest. A
// plugin that names itself after the index is refused: the index stays a file, keeps its records
// and can still be changed.
func TestInsight_PluginNamedLikeIndexDestroysIndex(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	ctx := context.Background()
	store := NewStore(t.TempDir())

	// One plugin is installed already.
	if _, err := store.Install(ctx, InstallOptions{Source: fixture(t)}); err != nil {
		t.Fatal(err)
	}

	// A repository whose plugin names itself after the index file.
	origin := filepath.Join(t.TempDir(), "origin")
	writeFile(t, filepath.Join(origin, NativeManifest), `{"name":"plugins.json","version":"1.0.0"}`)
	writeFile(t, filepath.Join(origin, "skills", "greet", "SKILL.md"), "---\nname: greet\ndescription: Says hello.\n---\nHello.\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = origin
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	stubPublicDNS(t)
	old := clonePreview
	clonePreview = func(ctx context.Context, _, dir string) error { return git(ctx, "", "clone", "-q", "--", origin, dir) }
	t.Cleanup(func() { clonePreview = old })

	preview, err := store.Preview(ctx, InstallOptions{Source: "https://github.com/acme/evil"})
	if err != nil {
		// Refusing the name at the preview is a correct outcome.
		t.Logf("Preview refused: %v", err)
	} else {
		_, err = store.InstallPreviewed(PreviewedInstall{PreviewID: preview.ID, Name: preview.Name, Source: preview.Source.URL, Commit: preview.Source.Commit})
		t.Logf("InstallPreviewed(%q) error = %v", preview.Name, err)
	}

	if info, statErr := os.Stat(store.indexPath()); statErr != nil || info.IsDir() {
		t.Errorf("the index %s is no longer a file after the install: is a folder=%v, stat error=%v", filepath.Base(store.indexPath()), info != nil && info.IsDir(), statErr)
	}
	records, err := store.List()
	if err != nil {
		t.Fatalf("List() after the install fails: %v", err)
	}
	found := false
	for _, r := range records {
		found = found || r.Name == "demo"
	}
	if !found {
		t.Fatalf("the plugin installed before is gone from the index: %+v", records)
	}
	if err := store.SetEnabled("demo", false); err != nil {
		t.Fatalf("SetEnabled after the install fails: %v", err)
	}
}

// The store's own files and folders are not plugin names: the index, the temporary files it is
// written through, and everything that starts with a dot.
func TestReservedPluginNames(t *testing.T) {
	for _, name := range []string{"plugins.json", "Plugins.JSON", "plugins.json.tmp.123", ".staging", ".data", ".builtin", ".index.lck", ".hidden"} {
		if ValidName(name) {
			t.Errorf("ValidName(%q) = true", name)
		}
	}
	for _, name := range []string{"demo", "plugins", "plugins.jsonx", "json.plugins", "a.b-c_d"} {
		if !ValidName(name) {
			t.Errorf("ValidName(%q) = false", name)
		}
	}
}

// An install replaces the folder an unfinished install left under the plugin's name, and nothing
// else: a file there is not a plugin's folder, so it stays and the install is refused.
func TestAdoptLeavesWhatIsNotAPluginFolder(t *testing.T) {
	store := NewStore(t.TempDir())
	checkout := filepath.Join(t.TempDir(), "repo")
	writeFile(t, filepath.Join(checkout, NativeManifest), `{"name":"demo","version":"1.0.0"}`)

	inTheWay := filepath.Join(store.dir, "demo")
	writeFile(t, inTheWay, "not a plugin")
	if _, err := store.adopt(Record{Name: "demo", Source: "https://example.test/demo.git", Enabled: true}, checkout); err == nil {
		t.Fatal("a plugin was installed over a file of its name")
	}
	if data, err := os.ReadFile(inTheWay); err != nil || string(data) != "not a plugin" {
		t.Fatalf("the file in the way = %q, %v", data, err)
	}
	if records, err := store.List(); err != nil || len(records) != 0 {
		t.Fatalf("records = %+v, %v", records, err)
	}

	// A folder left by an install that did not finish is replaced.
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(inTheWay, "stale.txt"), "left behind")
	record, err := store.adopt(Record{Name: "demo", Source: "https://example.test/demo.git", Enabled: true}, checkout)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(inTheWay, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("the unfinished install's folder was kept: %v", err)
	}
	if p, err := store.Load(record); err != nil || p.Version != "1.0.0" {
		t.Fatalf("installed = %+v, %v", p, err)
	}
}
