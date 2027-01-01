package plugins

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// teamPlugin writes a native plugin with agent files and offered jobs.
func teamPlugin(t *testing.T, manifest string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "team")
	if manifest == "" {
		manifest = `{"name":"team","version":"0.1.0","jobs":[
			{"name":"sweep","title":"Team sweep","description":"Looks at the ledger.","cron":"*/30  * * * *","file":"jobs/sweep.md"},
			{"name":"digest","cron":"0 9 * * 1","tz":"Asia/Tokyo","content":"RUN: digest","enabled":false}]}`
	}
	writeFile(t, filepath.Join(root, ".morph-plugin", "plugin.json"), manifest)
	writeFile(t, filepath.Join(root, "jobs", "sweep.md"), "RUN: sweep\nLook at the ledger.\n")
	writeFile(t, filepath.Join(root, "agents", "auditor.md"), "---\nname: Quality Auditor\ndescription: \"Reviews a finished diff. Read-only.\"\ntools: Read, Grep, Bash(git diff *)\nmodel: opus\n---\nChange nothing.\n")
	writeFile(t, filepath.Join(root, "agents", "builder.md"), "---\nname: builder\ndescription: Builds.\ntools: [Read, Write, Edit, Bash, Task]\nmodel_profile: fast\n---\nKeep the tests green.\n")
	writeFile(t, filepath.Join(root, "agents", "plain.md"), "Just a body.\n")
	writeFile(t, filepath.Join(root, "agents", "notes.txt"), "not an agent")
	return root
}

func TestPluginAgents(t *testing.T) {
	root := teamPlugin(t, "")
	writeFile(t, filepath.Join(root, "agents", "broken.md"), "---\nname: broken\ndescription: Use for: things\n---\nBody.\n")
	writeFile(t, filepath.Join(root, "agents", "twin.md"), "---\nname: Builder\n---\nAnother builder.\n")
	p, err := Load(root, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, agent := range p.Agents {
		got = append(got, agent.ID+"="+strings.Join(agent.Tools, "+"))
	}
	want := "quality-auditor=read_file+Grep+bash builder=read_file+write_file+edit_file+bash+spawn plain="
	if strings.Join(got, " ") != want {
		t.Fatalf("agents = %q, want %q", strings.Join(got, " "), want)
	}
	auditor := p.Agents[0]
	if auditor.Name != "Quality Auditor" || auditor.Description != "Reviews a finished diff. Read-only." || auditor.Prompt != "Change nothing." || auditor.ModelProfile != "" {
		t.Fatalf("auditor = %+v", auditor)
	}
	if p.Agents[1].ModelProfile != "fast" || p.Agents[2].Prompt != "Just a body." || p.Agents[2].Name != "plain" {
		t.Fatalf("agents = %+v", p.Agents)
	}
	problems := strings.Join(p.AgentProblems, "\n")
	if len(p.AgentProblems) != 2 || !strings.Contains(problems, "agents/broken.md: its frontmatter is not valid YAML") || !strings.Contains(problems, `agents/twin.md: another agent is already named "builder"`) {
		t.Fatalf("problems = %q", problems)
	}
	if len(p.AgentNotes) != 1 || !strings.Contains(p.AgentNotes[0], "agents/auditor.md: no tool here is named Grep") {
		t.Fatalf("notes = %q", p.AgentNotes)
	}
	for _, skipped := range p.Skipped {
		if skipped == "agents" {
			t.Fatal("the agents are still reported as not used")
		}
	}
	if RoleSetID(p.Name) != "plugin:team" {
		t.Fatalf("RoleSetID = %q", RoleSetID(p.Name))
	}
}

func TestPluginAgentsFromTheManifest(t *testing.T) {
	root := filepath.Join(t.TempDir(), "roles")
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"roles","agents":["./team/lead.md","./more","../outside.md"]}`)
	writeFile(t, filepath.Join(root, "team", "lead.md"), "---\nname: lead\n---\nLead.\n")
	writeFile(t, filepath.Join(root, "team", "ignored.md"), "---\nname: ignored\n---\nNot listed.\n")
	writeFile(t, filepath.Join(root, "more", "scout.md"), "---\nname: scout\n---\nScout.\n")
	p, err := Load(root, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Agents) != 2 || p.Agents[0].ID != "lead" || p.Agents[1].ID != "scout" {
		t.Fatalf("agents = %+v", p.Agents)
	}
	if len(p.AgentProblems) != 1 || !strings.Contains(p.AgentProblems[0], "not inside the plugin") {
		t.Fatalf("problems = %q", p.AgentProblems)
	}
}

func TestToolNameHere(t *testing.T) {
	for in, want := range map[string]string{
		"Read": "read_file", "Edit": "write_file", " bash ": "bash", "Bash(git *)": "bash", "WebFetch": "url_fetch",
		"Agent": "spawn", "Grep": "Grep", "contacts_send": "contacts_send", "mcp__x__y": "mcp__x__y",
	} {
		if got := ToolNameHere(in); got != want {
			t.Errorf("ToolNameHere(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NormalizeToolList([]string{"Read", "read_file", "", "Edit", "Write"}); strings.Join(got, ",") != "read_file,write_file,edit_file" {
		t.Fatalf("NormalizeToolList = %v", got)
	}
	// Write alone is write_file alone; Edit, which write_file also stands in for, is both.
	if got := NormalizeToolList([]string{"Write", "edit_file"}); strings.Join(got, ",") != "write_file,edit_file" {
		t.Fatalf("NormalizeToolList = %v", got)
	}
	if got := NormalizeToolList([]string{"Write"}); strings.Join(got, ",") != "write_file" {
		t.Fatalf("NormalizeToolList = %v", got)
	}
	if got := NormalizeDisabledTools([]string{"MultiEdit(src/*)"}); strings.Join(got, ",") != "write_file,edit_file" {
		t.Fatalf("NormalizeDisabledTools = %v", got)
	}
}

func TestPluginJobs(t *testing.T) {
	p, err := Load(teamPlugin(t, ""), LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p.JobsProblem != "" || len(p.Jobs) != 2 {
		t.Fatalf("jobs = %+v, problem %q", p.Jobs, p.JobsProblem)
	}
	sweep, digest := p.Jobs[0], p.Jobs[1]
	if sweep.Name != "sweep" || sweep.Title != "Team sweep" || sweep.Cron != "*/30 * * * *" || sweep.Content != "RUN: sweep\nLook at the ledger." || sweep.Disabled {
		t.Fatalf("sweep = %+v", sweep)
	}
	if digest.Title != "digest" || digest.TZ != "Asia/Tokyo" || !digest.Disabled || digest.Content != "RUN: digest" {
		t.Fatalf("digest = %+v", digest)
	}
	if JobID("Team", "sweep") != "plugin-team-sweep" {
		t.Fatalf("JobID = %q", JobID("Team", "sweep"))
	}

	// A malformed block is skipped whole, and the rest of the plugin loads.
	for name, tc := range map[string]struct{ jobs, want string }{
		"not a list":   {`{"name":"x"}`, "must be a list"},
		"bad name":     {`[{"name":"Sweep It","cron":"* * * * *","content":"x"}]`, "must be lower-case"},
		"twice":        {`[{"name":"a","cron":"* * * * *","content":"x"},{"name":"a","cron":"* * * * *","content":"y"}]`, "listed twice"},
		"bad cron":     {`[{"name":"a","cron":"every day","content":"x"}]`, "five fields"},
		"no content":   {`[{"name":"a","cron":"* * * * *"}]`, "needs content"},
		"both":         {`[{"name":"a","cron":"* * * * *","content":"x","file":"jobs/sweep.md"}]`, "not both"},
		"file outside": {`[{"name":"a","cron":"* * * * *","file":"../x.md"}]`, "not inside the plugin"},
		"file missing": {`[{"name":"a","cron":"* * * * *","file":"jobs/none.md"}]`, "does not exist"},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := Load(teamPlugin(t, `{"name":"team","jobs":`+tc.jobs+`}`), LoadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Jobs) != 0 || !strings.Contains(p.JobsProblem, tc.want) {
				t.Fatalf("jobs = %+v, problem %q, want %q", p.Jobs, p.JobsProblem, tc.want)
			}
			if len(p.Agents) == 0 {
				t.Fatal("the plugin's agents were lost with its jobs")
			}
		})
	}

	// Claude Code's manifest offers no jobs here.
	root := filepath.Join(t.TempDir(), "cc")
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"cc","jobs":[{"name":"a","cron":"* * * * *","content":"x"}]}`)
	if p, err := Load(root, LoadOptions{}); err != nil || len(p.Jobs) != 0 || p.JobsProblem != "" {
		t.Fatalf("Load = %+v, %v", p, err)
	}
}

func TestPreviewShowsAgentsAndJobs(t *testing.T) {
	store := NewStore(t.TempDir())
	preview, err := store.Preview(context.Background(), InstallOptions{Source: teamPlugin(t, ""), FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	if preview.RoleSet != "plugin:team" || len(preview.Agents) != 3 || len(preview.Jobs) != 2 {
		t.Fatalf("preview = %+v", preview)
	}
	raw, _ := json.Marshal(preview)
	if strings.Contains(string(raw), "Change nothing.") {
		t.Fatal("the preview's JSON carries a role's prompt")
	}
	if !strings.Contains(string(raw), `"content":"RUN: digest"`) {
		t.Fatalf("the preview's JSON lacks the job's prompt: %s", raw)
	}
}

func TestValidate(t *testing.T) {
	t.Run("a sound plugin", func(t *testing.T) {
		report := Validate(teamPlugin(t, ""))
		if !report.OK() || report.Plugin == nil || report.Plugin.Name != "team" {
			t.Fatalf("report = %+v", report)
		}
		if notes := strings.Join(report.Notes, "\n"); !strings.Contains(notes, "no tool here is named Grep") || !strings.Contains(notes, "agents/plain.md has no description") {
			t.Fatalf("notes = %q", notes)
		}
	})
	t.Run("problems", func(t *testing.T) {
		root := teamPlugin(t, `{"name":"team","jobs":[{"name":"a","cron":"daily","content":"x"}],
			"config":{"fields":"nope"},
			"hooks":{"hooks":{"PreToolUse":[{"matcher":"Bash(","hooks":[{"type":"command","command":"python3 \"${MORPH_PLUGIN_ROOT}/scripts/gate.py\" && \"$MORPH_PLUGIN_ROOT/bin/ok\""}]}]}}}`)
		writeFile(t, filepath.Join(root, "bin", "ok"), "#!/bin/sh\n")
		writeFile(t, filepath.Join(root, "skills", "bad", "SKILL.md"), "---\nname: bad\ndescription: Use when: it breaks\n---\nBody.\n")
		writeFile(t, filepath.Join(root, "skills", "bare", "SKILL.md"), "Body only.\n")
		report := Validate(root)
		problems := strings.Join(report.Problems, "\n")
		for _, want := range []string{
			"jobs: ", "five fields",
			"config: ",
			`the PreToolUse matcher "Bash(" is not a regular expression`,
			"names scripts/gate.py, which the plugin does not have",
			"skills/bad/SKILL.md: its frontmatter is not valid YAML",
		} {
			if !strings.Contains(problems, want) {
				t.Errorf("problems lack %q:\n%s", want, problems)
			}
		}
		if strings.Contains(problems, "bin/ok") {
			t.Errorf("a file the plugin has is reported missing:\n%s", problems)
		}
		if notes := strings.Join(report.Notes, "\n"); !strings.Contains(notes, "skills/bare/SKILL.md has no description") {
			t.Errorf("notes = %q", notes)
		}
		if report.OK() {
			t.Fatal("OK with problems")
		}
	})
	t.Run("a folder that does not load", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "x")
		writeFile(t, filepath.Join(root, ".morph-plugin", "plugin.json"), `{"name":`)
		report := Validate(root)
		if report.OK() || report.Plugin != nil || len(report.Problems) != 1 {
			t.Fatalf("report = %+v", report)
		}
	})
}

func TestToolHooksAreToldTheSubagent(t *testing.T) {
	state := t.TempDir()
	store := NewStore(state)
	installTestPlugin(t, store, "watcher", map[string]any{
		"PreToolUse": []any{map[string]any{"hooks": []any{
			map[string]any{"type": "command", "command": `cat > "$CLAUDE_PLUGIN_DATA/pre.json"`},
		}}},
		"PostToolUse": []any{map[string]any{"hooks": []any{
			map[string]any{"type": "command", "command": `cat > "$CLAUDE_PLUGIN_DATA/post.json"`},
		}}},
	}, nil)
	run := For(state).Begin(slog.Default(), "console:sub-1", t.TempDir())
	if run == nil {
		t.Fatal("expected active plugin run")
	}
	call := func(ctx context.Context) (map[string]any, map[string]any) {
		t.Helper()
		if res := run.BeforeToolInput(ctx, "bash", "t1", map[string]any{"cmd": "ls"}, ToolInputMapper{}); res.Refusal != "" {
			t.Fatalf("BeforeToolInput = %+v", res)
		}
		run.AfterToolInput(ctx, "bash", "t1", map[string]any{"cmd": "ls"}, ToolInputMapper{}, "ok", nil)
		return recordedForPlugin(t, store, "watcher", "pre"), recordedForPlugin(t, store, "watcher", "post")
	}

	// The run's own call names no subagent.
	for _, input := range func() []map[string]any { pre, post := call(context.Background()); return []map[string]any{pre, post} }() {
		if _, ok := input["agent_id"]; ok {
			t.Fatalf("the run's own call names a subagent: %v", input)
		}
	}
	// A subagent's call says which, and its role, before the tool and after it.
	pre, post := call(WithSubagent(context.Background(), Subagent{ID: "sub_1", Type: "auditor"}))
	for _, input := range []map[string]any{pre, post} {
		if input["agent_id"] != "sub_1" || input["agent_type"] != "auditor" {
			t.Fatalf("input = %v", input)
		}
	}
	// Without a role, only the id.
	pre, post = call(WithSubagent(context.Background(), Subagent{ID: "sub_2"}))
	for _, input := range []map[string]any{pre, post} {
		if _, ok := input["agent_type"]; ok || input["agent_id"] != "sub_2" {
			t.Fatalf("input = %v", input)
		}
	}
}
