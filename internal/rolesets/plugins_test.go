package rolesets

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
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

// installTeam installs a plugin with two agent files into state and returns its folder.
func installTeam(t *testing.T, state string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "team")
	writePluginFile(t, filepath.Join(root, ".morph-plugin", "plugin.json"), `{"name":"team"}`)
	writePluginFile(t, filepath.Join(root, "agents", "auditor.md"), "---\nname: Auditor\ndescription: Reviews. Read-only.\ntools: Read\n---\nChange nothing.\n")
	writePluginFile(t, filepath.Join(root, "agents", "builder.md"), "---\nname: Builder\ndescription: Builds.\nmodel_profile: fast\n---\nKeep the tests green.\n")
	if _, err := plugins.NewStore(state).Install(context.Background(), plugins.InstallOptions{Source: root, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestPluginAgentsAreARoleSet(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()
	store := ForStateDir(state)
	before, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	installTeam(t, state)

	// The plugin's set is listed after the templates, without a database.
	sets, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != len(before)+1 {
		t.Fatalf("sets = %s", ids(sets))
	}
	set, ok, err := store.Get(ctx, "plugin:team")
	if err != nil || !ok {
		t.Fatalf("Get = %v, %v", ok, err)
	}
	if set.Plugin != "team" || set.Name != "team" || !IsPluginSet(set) || roleIDs(set) != "auditor,builder" {
		t.Fatalf("set = %+v", set)
	}
	auditor, builder := set.Roles[0], set.Roles[1]
	if auditor.Name != "Auditor" || auditor.UseWhen != "Reviews. Read-only." || auditor.Prompt != "Change nothing." || strings.Join(auditor.Tools, ",") != "read_file" {
		t.Fatalf("auditor = %+v", auditor)
	}
	if builder.ModelProfile != "fast" || len(builder.Tools) != 0 {
		t.Fatalf("builder = %+v", builder)
	}

	// The engine takes it like any other set, tools included.
	pick := Pick{ID: "plugin:team", StateDir: state}
	worker := ToWorkerRoles(pick.Set())
	if worker == nil || worker.ID != "plugin:team" || len(worker.Roles) != 2 || !worker.Roles[0].LimitsTools() || worker.Roles[1].LimitsTools() {
		t.Fatalf("worker roles = %+v", worker)
	}

	// A save neither stores nor removes the plugin's set, whether or not it lists it.
	own := Set{Name: "Mine", Roles: []Role{{Name: "Scout", Tools: []string{"Read", "web_search", "read_file"}}}}
	saved, err := store.Replace(ctx, append(append([]Set{}, sets...), own))
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(saved); !strings.HasSuffix(got, ",mine,plugin:team") {
		t.Fatalf("after a save that lists it: %s", got)
	}
	saved, err = store.Replace(ctx, []Set{own})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(saved); got != "mine,plugin:team" {
		t.Fatalf("after a save that leaves it out: %s", got)
	}
	if normalized, err := Normalize([]Set{set, own}); err != nil || ids(normalized) != "mine" {
		t.Fatalf("Normalize = %s, %v", ids(normalized), err)
	}

	// The owner's roles keep their tools, by this runtime's names.
	mine, _, _ := store.Get(ctx, "mine")
	if got := strings.Join(mine.Roles[0].Tools, ","); got != "read_file,web_search" {
		t.Fatalf("stored tools = %q", got)
	}

	// A disabled plugin's set is gone, and a pick of it reads as none.
	if err := plugins.NewStore(state).SetEnabled("team", false); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Get(ctx, "plugin:team"); ok {
		t.Fatal("a disabled plugin still has a role set")
	}
	if pick.Set() != nil {
		t.Fatal("a pick of a disabled plugin's set still gives roles")
	}
}

func TestRoleToolsAreChecked(t *testing.T) {
	for name, tools := range map[string][]string{
		"a list in one name": {"read_file, bash"},
		"a name with spaces": {"read file"},
		"too long":           {strings.Repeat("x", 200)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Normalize([]Set{{Name: "Team", Roles: []Role{{Name: "Scout", Tools: tools}}}}); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	many := make([]string, 0, 70)
	for i := 0; i < 70; i++ {
		many = append(many, "tool_"+strings.Repeat("a", i+1))
	}
	if _, err := Normalize([]Set{{Name: "Team", Roles: []Role{{Name: "Scout", Tools: many}}}}); err == nil {
		t.Fatal("70 tools accepted")
	}
	// A template the owner only gives tools to is the owner's from then on.
	tpl := Templates()[0]
	tpl.Roles[0].Tools = []string{"Read"}
	out, err := Normalize([]Set{tpl})
	if err != nil || out[0].Builtin || out[0].Roles[0].Tools[0] != "read_file" {
		t.Fatalf("Normalize = %+v, %v", out, err)
	}
	if again := Templates()[0]; len(again.Roles[0].Tools) != 0 {
		t.Fatal("the template itself was changed")
	}
}

// A plugin's agent file can put its role on a coding agent the way the owner's role can:
// "coder:<backend>" as its model_profile, which the engine reads as that agent.
func TestPluginAgentOnACodingAgent(t *testing.T) {
	state := t.TempDir()
	root := filepath.Join(t.TempDir(), "coders")
	writePluginFile(t, filepath.Join(root, ".morph-plugin", "plugin.json"), `{"name":"coders"}`)
	writePluginFile(t, filepath.Join(root, "agents", "builder.md"), "---\nname: Builder\ndescription: Builds.\nmodel_profile: coder:claude\n---\nKeep the tests green.\n")
	if _, err := plugins.NewStore(state).Install(context.Background(), plugins.InstallOptions{Source: root, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	set := Pick{ID: "plugin:coders", StateDir: state}.Set()
	if set == nil || len(set.Roles) != 1 || set.Roles[0].ModelProfile != "coder:claude" {
		t.Fatalf("set = %+v", set)
	}
	if got := ToWorkerRoles(set).Roles[0].CoderBackend(); got != "claude" {
		t.Fatalf("coding agent = %q", got)
	}
}
