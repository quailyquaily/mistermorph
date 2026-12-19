package pluginscmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cronstore "github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

func writePluginFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func teamPlugin(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "team")
	writePluginFile(t, filepath.Join(root, ".morph-plugin", "plugin.json"), `{"name":"team","version":"0.1.0","jobs":[
		{"name":"sweep","title":"Team sweep","description":"Looks at the ledger.","cron":"*/30 * * * *","content":"RUN: sweep"},
		{"name":"digest","title":"Weekly digest","cron":"0 9 * * 1","tz":"Asia/Tokyo","file":"digest.md","enabled":false}]}`)
	writePluginFile(t, filepath.Join(root, "digest.md"), "RUN: digest\nCONTACT: fill me in\n")
	writePluginFile(t, filepath.Join(root, "agents", "auditor.md"), "---\nname: auditor\ndescription: Reviews.\ntools: Read\n---\nChange nothing.\n")
	return root
}

// run runs `plugins <args>` on the state folder and returns its output and error.
func run(t *testing.T, state string, args ...string) (string, error) {
	t.Helper()
	t.Setenv(plugins.EnvStateDir, state)
	cmd := New()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func TestJobsAreOfferedAndAddedOnlyWhenAsked(t *testing.T) {
	state := t.TempDir()
	root := teamPlugin(t)
	out, err := run(t, state, "install", root, "--yes")
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Offers 2 scheduled job(s); none is added until you add it (plugins jobs add team <job>)") ||
		!strings.Contains(out, `Roles (1): the role set "plugin:team"`) || !strings.Contains(out, "[only: read_file]") {
		t.Fatalf("the install preview:\n%s", out)
	}
	store := cronstore.NewStore(filepath.Join(state, statepaths.CronFilename))
	if tasks, err := store.Tasks(context.Background()); err != nil || len(tasks) != 0 {
		t.Fatalf("installing added jobs: %+v, %v", tasks, err)
	}

	out, err = run(t, state, "jobs", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var views []jobOfferView
	if err := json.Unmarshal([]byte(out), &views); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(views) != 2 || views[0].Added || views[0].JobID != "plugin-team-sweep" || !views[0].Enabled || views[1].Enabled {
		t.Fatalf("offers = %+v", views)
	}

	out, err = run(t, state, "jobs", "add", "team", "sweep", "--chat-id", "tg:-100123")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if !strings.Contains(out, `Added plugin-team-sweep (Team sweep): cron "*/30 * * * *", switched on, results to tg:-100123.`) {
		t.Fatalf("add said:\n%s", out)
	}
	if out, err = run(t, state, "jobs", "add", "team", "digest", "--cron", "0 8 * * 1"); err != nil {
		t.Fatalf("add digest: %v\n%s", err, out)
	}
	tasks, err := store.Tasks(context.Background())
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	sweep, digest := tasks[0], tasks[1]
	if sweep.ID != "plugin-team-sweep" || sweep.Content != "RUN: sweep" || sweep.Cron != "*/30 * * * *" || sweep.ChatID != "tg:-100123" || !cronstore.TaskEnabled(sweep) {
		t.Fatalf("sweep = %+v", sweep)
	}
	if digest.Cron != "0 8 * * 1" || digest.TZ != "Asia/Tokyo" || digest.ChatID != cronstore.ConsoleNotificationChatID ||
		cronstore.TaskEnabled(digest) || digest.Content != "RUN: digest\nCONTACT: fill me in" {
		t.Fatalf("digest = %+v", digest)
	}

	if out, err = run(t, state, "jobs", "add", "team", "sweep"); err == nil || !strings.Contains(err.Error(), "added already") {
		t.Fatalf("a second add: %v\n%s", err, out)
	}
	if _, err = run(t, state, "jobs", "add", "team", "nope"); err == nil || !strings.Contains(err.Error(), "it offers: sweep, digest") {
		t.Fatalf("an unknown job: %v", err)
	}
	if _, err = run(t, state, "jobs", "add", "nobody", "sweep"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("an unknown plugin: %v", err)
	}
	if _, err = run(t, state, "jobs", "add", "team", "sweep", "--cron", "whenever"); err == nil {
		t.Fatal("a bad schedule was accepted")
	}

	out, err = run(t, state, "jobs", "team")
	if err != nil || !strings.Contains(out, "added, switched off") || !strings.Contains(out, `cron="0 8 * * 1"`) {
		t.Fatalf("jobs team: %v\n%s", err, out)
	}
	out, _ = run(t, state, "list")
	if !strings.Contains(out, "roles=1") || !strings.Contains(out, "jobs-offered=2") {
		t.Fatalf("list:\n%s", out)
	}

	// Removing the plugin leaves the owner's jobs.
	if _, err := run(t, state, "remove", "team"); err != nil {
		t.Fatal(err)
	}
	if tasks, _ := store.Tasks(context.Background()); len(tasks) != 2 {
		t.Fatalf("removing the plugin removed jobs: %+v", tasks)
	}
}

func TestValidateCommand(t *testing.T) {
	state := t.TempDir()
	root := teamPlugin(t)
	out, err := run(t, state, "validate", root)
	if err != nil || !strings.Contains(out, "OK: the plugin loads.") || !strings.Contains(out, "team 0.1.0") || strings.Contains(out, "From:") {
		t.Fatalf("validate: %v\n%s", err, out)
	}
	if records, _ := plugins.NewStore(state).List(); len(records) != 0 {
		t.Fatalf("validate installed something: %+v", records)
	}

	// A schedule with five fields that the job store still refuses is a problem.
	writePluginFile(t, filepath.Join(root, ".morph-plugin", "plugin.json"), `{"name":"team","jobs":[{"name":"a","cron":"99 * * * *","content":"x"}]}`)
	writePluginFile(t, filepath.Join(root, "agents", "broken.md"), "---\nname: broken\ndescription: Use for: things\n---\nBody.\n")
	out, err = run(t, state, "validate", root, "--json")
	if err == nil || ExitCode(err) != 1 {
		t.Fatalf("validate of a broken plugin: %v", err)
	}
	var report plugins.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	problems := strings.Join(report.Problems, "\n")
	if !strings.Contains(problems, `jobs: "a" cannot be added`) || !strings.Contains(problems, "agents/broken.md") {
		t.Fatalf("problems = %q", problems)
	}

	if _, err := run(t, state, "validate", filepath.Join(t.TempDir(), "missing")); err == nil || ExitCode(err) != 1 {
		t.Fatalf("validate of no folder: %v", err)
	}
}
