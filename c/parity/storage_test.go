//go:build morph_c

package parity

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/configstore"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/memories"
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
	"gopkg.in/yaml.v3"
)

func runState(t *testing.T, root string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("MORPH_C_BIN"), append([]string{"--state-dir", root}, args...)...)
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "MISTER_MORPH_FILE_STATE_DIR=" + root}
	out, err := cmd.Output()
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			t.Fatalf("%v: %v %s", args, err, e.Stderr)
		}
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestCParityStorage(t *testing.T) {
	const catalog = "SELECT group_concat(type||':'||name,',') FROM (SELECT type,name FROM sqlite_schema ORDER BY type,name)"
	for _, first := range []string{"Go", "C", "upgrade"} {
		t.Run(first, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("HOME", root)
			t.Setenv("MISTER_MORPH_FILE_STATE_DIR", root)
			defer agentdb.CachedStateDir(root).Close()
			schemas := map[string][]sqlitedb.Migration{
				"agent.db":           agentdb.Migrations(),
				"journal/journal.db": domainjournal.Migrations(filepath.Join(root, "journal")),
				"memory.db":          memories.Migrations(),
				"usage.db":           llmstats.UsageMigrations(root, nil),
			}
			if first != "C" {
				for name, ms := range schemas {
					if first == "upgrade" {
						ms = ms[:len(ms)-1]
					}
					db, err := sqlitedb.Open(context.Background(), filepath.Join(root, name), ms)
					if err != nil {
						t.Fatal(err)
					}
					db.Close()
				}
			}
			path := configstore.DBConfigPath(root)
			if first == "Go" {
				if err := configstore.WriteFile(path, []byte(`llm:
  model: fixture
  request_timeout: 17s
  routes:
    main_loop: fast
  profiles:
    fast:
      model: mini
      temperature: 0.25
      request_timeout: 5s
auth_profiles:
  custom:
    credential:
      kind: api_key
      secret: test-only
console:
  password: local-fixture
  endpoints:
    - name: laptop
      url: https://example.invalid
mcp:
  servers:
    - name: local
      command: fixture
      enable: false
      extra: test-value
logging:
  level: ""
`)); err != nil {
					t.Fatal(err)
				}
			}
			runState(t, root, "chat", "--model", "fixture")
			snapshot := t.TempDir()
			runState(t, root, "state", "snapshot", snapshot)
			for name, ms := range schemas {
				// Usage creates quota and pricing objects after the versioned migrations.
				path := filepath.Join(t.TempDir(), name)
				var objects string
				if name == "usage.db" {
					store, err := llmstats.OpenUsageStore(context.Background(), path, llmstats.UsageStoreOptions{})
					if err != nil {
						t.Fatal(err)
					}
					defer store.Close()
					err = store.DB().QueryRow(catalog).Scan(&objects)
					if err != nil {
						t.Fatal(err)
					}
				} else {
					ref, err := sqlitedb.Open(context.Background(), path, ms)
					if err != nil {
						t.Fatal(err)
					}
					defer ref.Close()
					if err := ref.QueryRow(catalog).Scan(&objects); err != nil {
						t.Fatal(err)
					}
				}
				for _, dir := range []string{root, snapshot} {
					file := filepath.Join(dir, name)
					if _, err := os.Stat(file); err != nil {
						t.Fatal(err)
					}
					db, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
					if err != nil {
						t.Fatal(err)
					}
					defer db.Close()
					for query, want := range map[string]any{
						catalog:               objects,
						"PRAGMA user_version": int64(len(ms)),
						"PRAGMA quick_check":  "ok",
						"SELECT count(*) FROM pragma_foreign_key_check": int64(0),
					} {
						var got any
						if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
							t.Fatalf("%s %s: got %v want %v (%v)", file, query, got, want, err)
						}
					}
				}
			}
			if first == "Go" {
				for key, want := range map[string]string{
					"console.password":                     "local-fixture",
					"console.endpoints.0.name":             "laptop",
					"mcp.servers.0.name":                   "local",
					"mcp.servers.0.enable":                 "false",
					"mcp.servers.0.extra":                  "test-value",
					"auth_profiles.custom.credential.kind": "api_key",
					"llm.routes.main_loop":                 "fast",
					"llm.profiles.fast.temperature":        "0.25",
					"llm.model":                            "fixture", "llm.request_timeout": "17s", "llm.profiles.fast.request_timeout": "5s"} {
					if got := runState(t, root, "config", "get", key); got != want {
						t.Fatalf("%s=%q", key, got)
					}
				}
			}
			runState(t, root, "config", "set", "llm.request_timeout", "28s")
			runState(t, root, "config", "set", "llm.profiles.fast.request_timeout", "8s")
			if first == "Go" {
				runState(t, root, "config", "set", "console.password", "updated-test-value")
				if got := runState(t, root, "config", "get", "console.password"); got != "updated-test-value" {
					t.Fatal("password update failed")
				}
			} else {
				runState(t, root, "config", "set", "max_steps", "23")
			}
			raw, err := configstore.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var cfg struct {
				MCP struct{ Servers []struct{ Name string } }
				LLM struct {
					Timeout  string `yaml:"request_timeout"`
					Routes   map[string]string
					Profiles map[string]map[string]any
				}
			}
			if err := yaml.Unmarshal(raw, &cfg); err != nil || cfg.LLM.Timeout != "28s" || cfg.LLM.Profiles["fast"]["request_timeout"] != "8s" {
				t.Fatalf("Go read: %s (%v)", raw, err)
			}
			if first == "Go" && (cfg.LLM.Routes["main_loop"] != "fast" || cfg.LLM.Profiles["fast"]["temperature"] != 0.25 || len(cfg.MCP.Servers) != 1 || cfg.MCP.Servers[0].Name != "local") {
				t.Fatalf("lost settings: %s", raw)
			}
		})
	}
}

func TestCParityLegacySegments(t *testing.T) {
	root := t.TempDir()
	journal := filepath.Join(root, "journal")
	stats := filepath.Join(root, "stats", "llm_usage")
	for _, dir := range []string{journal, stats} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const stamp = "2026-01-02T03:04:05.987654321+09:00"
	for i, id := range []string{"one", "two"} {
		ev := domainjournal.Event{ID: id, Time: stamp, Domain: "task", Type: "task_upsert", SchemaVersion: 1, Trace: domainjournal.Trace{Target: "console", TopicID: "notes", TaskID: id}, Payload: JSON(t, map[string]any{"task": map[string]string{"id": id, "task": "silver " + id}})}
		rec := llmstats.RequestRecord{TS: stamp, Provider: "OpenAI", APIBase: "https://example.invalid:8443/v1/?hidden=x", Model: "fixture", RunID: id, InputTokens: 11, OutputTokens: 3, CachedInputTokens: 5, CostCurrency: "usd", TotalCost: 0.25}
		for name, data := range map[string][]byte{filepath.Join(journal, fmt.Sprintf("events.%018d.jsonl", i+1)): JSON(t, ev), filepath.Join(stats, fmt.Sprintf("since-2026-01-02-%04d.jsonl", i+1)): JSON(t, rec)} {
			if err := os.WriteFile(name, append([]byte("malformed\n\n"), data...), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A non-regular segment must not cause partial commits or advance the version.
	blocked := filepath.Join(journal, "events.000000000000000003.jsonl")
	if err := os.Symlink("events.000000000000000001.jsonl", blocked); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Getenv("MORPH_C_BIN"), "chat", "--model", "fixture", "--state-dir", root)
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + root, "MISTER_MORPH_FILE_STATE_DIR=" + root}
	if err := cmd.Run(); err == nil {
		t.Fatal("accepted symlink")
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(journal, "journal.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow("pragma user_version").Scan(&version); err != nil || version != 0 {
		t.Fatalf("rollback: %d %v", version, err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		runState(t, root, "chat", "--model", "fixture")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM journal_import_rejects WHERE line=1").Scan(&count); err != nil || count != 2 {
		t.Fatalf("rejects: %d %v", count, err)
	}
	j, err := domainjournal.New(domainjournal.JournalOptions{Dir: journal})
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	var ids []string
	if err := j.Replay(func(r domainjournal.Record) error { ids = append(ids, r.Event.ID); return nil }); err != nil || strings.Join(ids, ",") != "one,two" {
		t.Fatalf("replay %v %v", ids, err)
	}
	if hits, _, err := j.Search(domainjournal.SearchOptions{Query: "silver", AllAudiences: true}); err != nil || len(hits) != 2 {
		t.Fatalf("search: %v %v", hits, err)
	}
	ctx := context.Background()
	store, err := llmstats.OpenUsageStore(ctx, filepath.Join(root, "usage.db"), llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, err := store.Records(ctx, 0)
	if err != nil || len(rows) != 2 || rows[0].TotalTokens != 14 || rows[0].APIHost != "example.invalid" || rows[0].APIBase != "https://example.invalid:8443/v1" || rows[0].TotalCost != 0.25 {
		t.Fatalf("usage: %+v %v", rows, err)
	}
	bad, err := store.ImportRejects(ctx)
	if err != nil || bad.Count != 2 || len(bad.Rejects) != 2 {
		t.Fatalf("rejects: %+v %v", bad, err)
	}
}

func TestCParityStateFiles(t *testing.T) {
	src := t.TempDir()
	files := map[string]string{
		"persona/identity.yaml": "name: Fixture\nname_alts: [Alice, Bob]\n",
		"persona/soul.md":       "Example soul\n",
		"HEARTBEAT.md":          "# Heartbeat Checklist\n\n## [off] Review\n\nRead notes\n",
		"contacts/ACTIVE.md":    "# Active Contacts\n\n```yaml\ncontact_id: test_user\nnickname: Pat\n```\n",
		"cron.yaml":             "version: 1\ntasks:\n  - id: daily\n    cron: '0 10 * * *'\n    content: Check inbox\n",
	}
	for name, body := range files {
		path := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for round := 0; round < 2; round++ {
		root, dst := t.TempDir(), t.TempDir()
		runState(t, root, "state", "import", src)
		runState(t, root, "state", "export", dst)
		for name, want := range map[string]string{"persona/identity.yaml": "Bob", "persona/soul.md": "Example soul", "HEARTBEAT.md": "[off] Review", "contacts/ACTIVE.md": "test_user", "cron.yaml": "Check inbox"} {
			b, err := os.ReadFile(filepath.Join(dst, name))
			if err != nil || strings.Count(string(b), want) < 1 {
				t.Fatalf("round %d %s: %v %q", round, name, err, b)
			}
			if round > 0 {
				prev, err := os.ReadFile(filepath.Join(src, name))
				if err != nil || string(prev) != string(b) {
					t.Fatalf("%s changed on reimport: %v %q -> %q", name, err, prev, b)
				}
			}
		}
		src = dst
	}
}
