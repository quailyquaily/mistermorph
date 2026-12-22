package agentsettings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
)

type roleSetsFixture struct {
	t          *testing.T
	configPath string
	stateDir   string
}

func newRoleSetsFixture(t *testing.T, extra string) *roleSetsFixture {
	t.Helper()
	dir := t.TempDir()
	f := &roleSetsFixture{t: t, configPath: filepath.Join(dir, "config.yaml"), stateDir: filepath.Join(dir, "state")}
	config := "llm:\n  provider: openai\n  model: gpt-test\nfile_state_dir: " + f.stateDir + "\n" + extra
	if err := os.WriteFile(f.configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *roleSetsFixture) owner() *FileOwner {
	return NewFileOwner(FileOwnerOptions{ConfigPath: f.configPath, Reader: readFileOwnerTestConfig(f.t, f.configPath)})
}

func (f *roleSetsFixture) config() string {
	raw, err := os.ReadFile(f.configPath)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(raw)
}

// put saves body and returns the view, or the HTTP status the save was refused with.
func (f *roleSetsFixture) put(body string) (AgentSettingsView, int) {
	f.t.Helper()
	var update AgentSettingsUpdate
	if err := json.Unmarshal([]byte(body), &update); err != nil {
		f.t.Fatalf("body %s: %v", body, err)
	}
	view, err := f.owner().Update(context.Background(), update)
	if err != nil {
		var status *StatusError
		if errors.As(err, &status) {
			return AgentSettingsView{}, status.Status
		}
		f.t.Fatalf("Update(%s): %v", body, err)
	}
	return view, http.StatusOK
}

func (f *roleSetsFixture) view() AgentSettingsView {
	f.t.Helper()
	view, err := f.owner().View(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return view
}

func setIDs(sets []rolesets.Set) string {
	out := make([]string, 0, len(sets))
	for _, set := range sets {
		out = append(out, set.ID)
	}
	return strings.Join(out, ",")
}

// refused checks that a save is turned down with 400 and writes nothing.
func (f *roleSetsFixture) refused(body string) {
	f.t.Helper()
	before, sets := f.config(), setIDs(f.view().RoleSets)
	if _, code := f.put(body); code != http.StatusBadRequest {
		f.t.Fatalf("PUT %s = %d, want 400", body, code)
	}
	if after := f.config(); after != before {
		f.t.Fatalf("PUT %s changed the config:\n%s", body, after)
	}
	if after := setIDs(f.view().RoleSets); after != sets {
		f.t.Fatalf("PUT %s changed the role sets: %s", body, after)
	}
}

// With no role set picked the settings read as before, with the templates on offer.
func TestRoleSetsViewDefaults(t *testing.T) {
	f := newRoleSetsFixture(t, "")
	view := f.view()
	if setIDs(view.RoleSets) != "engineering,research,writing" || !view.RoleSets[0].Builtin {
		t.Fatalf("role sets = %+v", view.RoleSets)
	}
	if view.Tools.AgentRoleSet != "" || view.Avatars.RoleSet != "" || view.Tools.AgentNameSet != "scientists" || view.Avatars.NameSet != "rare" {
		t.Fatalf("picks = %+v %+v", view.Tools, view.Avatars)
	}
	raw, err := json.Marshal(view)
	if err != nil || !strings.Contains(string(raw), `"role_sets":[`) || !strings.Contains(string(raw), `"agent_role_set":""`) || !strings.Contains(string(raw), `"role_set":""`) {
		t.Fatalf("view JSON = %s, %v", raw, err)
	}
	// Viewing made no database.
	if _, err := os.Stat(filepath.Join(f.stateDir, "agent.db")); !os.IsNotExist(err) {
		t.Fatalf("viewing made agent.db: %v", err)
	}
}

// A pick is refused unless it names a set that is there; both kinds may be on one role set; and a
// role set key leaves the kind's name set key as it was.
func TestRoleSetPicks(t *testing.T) {
	f := newRoleSetsFixture(t, "tools:\n  agent_name_set: musicians\n")
	for _, body := range []string{
		`{"tools":{"agent_role_set":"nope"}}`,
		`{"avatars":{"role_set":"nope"}}`,
		`{"avatars":{"role_set":"scientists"}}`,
		`{"config_changes":{"tools.agent_role_set":"nope"}}`,
		`{"tools":{"agent_role_set":"engineering"},"avatars":{"role_set":"gone"}}`,
	} {
		f.refused(body)
	}

	view, code := f.put(`{"tools":{"agent_role_set":" engineering "},"avatars":{"role_set":"engineering"}}`)
	if code != http.StatusOK || view.Tools.AgentRoleSet != "engineering" || view.Avatars.RoleSet != "engineering" {
		t.Fatalf("both on one role set = %d %+v %+v", code, view.Tools, view.Avatars)
	}
	// The name set keys keep their values for when the owner goes back to names.
	if view.Tools.AgentNameSet != "musicians" || view.Avatars.NameSet != "rare" {
		t.Fatalf("name sets = %q %q", view.Tools.AgentNameSet, view.Avatars.NameSet)
	}
	config := f.config()
	for _, want := range []string{"agent_role_set: engineering", "role_set: engineering", "agent_name_set: musicians"} {
		if !strings.Contains(config, want) {
			t.Fatalf("config lacks %q:\n%s", want, config)
		}
	}
	if got := f.view(); got.Tools.AgentRoleSet != "engineering" || got.Avatars.RoleSet != "engineering" {
		t.Fatalf("view after save = %+v %+v", got.Tools, got.Avatars)
	}
	// The runtime reads the same picks.
	reader := readFileOwnerTestConfig(t, f.configPath)
	if set := rolesets.PickFrom(reader, rolesets.WorkerConfigKey).Set(); set == nil || set.ID != "engineering" || len(set.Roles) != 6 {
		t.Fatalf("runtime pick = %+v", set)
	}
	if roles := rolesets.WorkerRoles(reader); roles == nil || roles() == nil || roles().Roles[2].ID != "builder" {
		t.Fatal("the engine does not get the picked set")
	}

	// Back to names for one kind.
	view, code = f.put(`{"avatars":{"role_set":""}}`)
	if code != http.StatusOK || view.Avatars.RoleSet != "" || view.Avatars.NameSet != "rare" || view.Tools.AgentRoleSet != "engineering" {
		t.Fatalf("back to names = %d %+v %+v", code, view.Tools, view.Avatars)
	}
	if rolesets.WorkerRoles(readFileOwnerTestConfig(t, f.configPath)) == nil {
		t.Fatal("the subagents lost their role set")
	}
	if set := rolesets.PickFrom(readFileOwnerTestConfig(t, f.configPath), rolesets.AvatarConfigKey).Set(); set != nil {
		t.Fatalf("avatars still on %+v", set)
	}
}

// Name sets are still never shared by the two kinds, but only kinds on a name set count.
func TestRoleSetsAndTheNameSetRule(t *testing.T) {
	f := newRoleSetsFixture(t, "")
	// Both on names: the same set is refused, from either side.
	f.refused(`{"avatars":{"name_set":"scientists"}}`)
	f.refused(`{"tools":{"agent_name_set":"rare"}}`)

	// The avatars on a role set: the subagents may take the name set the avatars' key keeps.
	if _, code := f.put(`{"avatars":{"role_set":"research"}}`); code != http.StatusOK {
		t.Fatalf("avatars on research = %d", code)
	}
	view, code := f.put(`{"tools":{"agent_name_set":"rare"}}`)
	if code != http.StatusOK || view.Tools.AgentNameSet != "rare" || view.Avatars.NameSet != "rare" || view.Avatars.RoleSet != "research" {
		t.Fatalf("subagents on the avatars' kept name set = %d %+v %+v", code, view.Tools, view.Avatars)
	}
	// Going back to names would make the two share one: refused, until the avatars take another.
	f.refused(`{"avatars":{"role_set":""}}`)
	view, code = f.put(`{"avatars":{"role_set":"","name_set":"artists"}}`)
	if code != http.StatusOK || view.Avatars.RoleSet != "" || view.Avatars.NameSet != "artists" || view.Tools.AgentNameSet != "rare" {
		t.Fatalf("back to names with another set = %d %+v %+v", code, view.Tools, view.Avatars)
	}
}

// The role sets save with the picks, in the one call: a new set can be picked as it is made, a set
// in use cannot be deleted or emptied, and a changed template is the owner's set from then on.
func TestRoleSetsSave(t *testing.T) {
	f := newRoleSetsFixture(t, "")
	templates, _ := json.Marshal(rolesets.Templates())
	withSets := func(extra string) string {
		return strings.TrimSuffix(string(templates), "]") + extra + "]"
	}

	view, code := f.put(`{"role_sets":` + withSets(`,{"id":"design-team","name":"Design Team","roles":[{"name":"Sketcher","use_when":"Rough ideas.","prompt":"Draw fast.","model_profile":"cheap"}]}`) + `,"tools":{"agent_role_set":"design-team"}}`)
	if code != http.StatusOK || setIDs(view.RoleSets) != "engineering,research,writing,design-team" || view.Tools.AgentRoleSet != "design-team" {
		t.Fatalf("save with a new set = %d %s %q", code, setIDs(view.RoleSets), view.Tools.AgentRoleSet)
	}
	design := view.RoleSets[3]
	if design.Builtin || len(design.Roles) != 1 || design.Roles[0].ID != "sketcher" || design.Roles[0].ModelProfile != "cheap" {
		t.Fatalf("design = %+v", design)
	}
	if !view.RoleSets[0].Builtin {
		t.Fatalf("an unchanged template became the owner's: %+v", view.RoleSets[0])
	}

	// In use: it cannot go, nor lose its last role.
	f.refused(`{"role_sets":` + string(templates) + `}`)
	f.refused(`{"role_sets":` + withSets(`,{"id":"design-team","name":"Design Team","roles":[]}`) + `}`)
	// A set without roles cannot be picked either.
	if _, code := f.put(`{"role_sets":` + withSets(`,{"id":"design-team","name":"Design Team","roles":[{"id":"sketcher","name":"Sketcher"}]},{"name":"Empty"}`) + `}`); code != http.StatusOK {
		t.Fatalf("adding an empty set = %d", code)
	}
	f.refused(`{"avatars":{"role_set":"empty"}}`)
	// What a save refuses for the sets themselves.
	f.refused(`{"role_sets":[{"name":""}]}`)
	f.refused(`{"role_sets":[{"id":"rare","name":"Rare"}]}`)

	// Unpicked in the same save, it goes.
	view, code = f.put(`{"role_sets":` + string(templates) + `,"tools":{"agent_role_set":""}}`)
	if code != http.StatusOK || setIDs(view.RoleSets) != "engineering,research,writing" || view.Tools.AgentRoleSet != "" {
		t.Fatalf("delete with the pick cleared = %d %s", code, setIDs(view.RoleSets))
	}

	// A changed template: the owner's own set, under the same ID and name.
	changed := rolesets.Templates()
	changed[0].Roles[0].Prompt = "Lead my way."
	body, _ := json.Marshal(map[string]any{"role_sets": changed})
	view, code = f.put(string(body))
	if code != http.StatusOK || view.RoleSets[0].ID != "engineering" || view.RoleSets[0].Name != "Engineering Team" || view.RoleSets[0].Builtin ||
		view.RoleSets[0].Template != "engineering" || view.RoleSets[0].Roles[0].Prompt != "Lead my way." || !view.RoleSets[1].Builtin {
		t.Fatalf("changed template = %d %+v", code, view.RoleSets[0])
	}
	// A save that says nothing of the sets leaves them alone.
	view, code = f.put(`{"tools":{"bash":{"enabled":false}}}`)
	if code != http.StatusOK || view.RoleSets[0].Roles[0].Prompt != "Lead my way." {
		t.Fatalf("a save of something else = %d %+v", code, view.RoleSets[0].Roles[0])
	}
}

// A config that names a set that is not there reads as no pick, in the view and in the runtime,
// and does not get in the way of other saves.
func TestRoleSetPickThatNamesNothing(t *testing.T) {
	f := newRoleSetsFixture(t, "tools:\n  agent_role_set: vanished\navatars:\n  role_set: vanished\n")
	view := f.view()
	if view.Tools.AgentRoleSet != "" || view.Avatars.RoleSet != "" {
		t.Fatalf("picks = %q %q", view.Tools.AgentRoleSet, view.Avatars.RoleSet)
	}
	reader := readFileOwnerTestConfig(t, f.configPath)
	if roles := rolesets.WorkerRoles(reader); roles == nil || roles() != nil {
		t.Fatal("the runtime took a set that is not there")
	}
	if set := rolesets.PickFrom(reader, rolesets.AvatarConfigKey).Set(); set != nil {
		t.Fatalf("avatars on %+v", set)
	}
	if _, code := f.put(`{"tools":{"bash":{"enabled":false}}}`); code != http.StatusOK {
		t.Fatalf("another save = %d", code)
	}
	if view, code := f.put(`{"tools":{"agent_role_set":"writing"}}`); code != http.StatusOK || view.Tools.AgentRoleSet != "writing" || view.Avatars.RoleSet != "" {
		t.Fatalf("a real pick = %d %+v", code, view.Tools)
	}
}

// A role's model_profile keeps a coding agent choice ("coder:<backend>", what the Console's
// picker gives one) as it keeps a profile's name: saved, read back, changed and cleared, with the
// role's other fields and the other roles as they were. Neither is checked against what the
// config or the machine has now: a profile or a coding agent that is gone stays the role's choice.
func TestRoleSetsSaveKeepsACodingAgentChoice(t *testing.T) {
	f := newRoleSetsFixture(t, "")
	templates, _ := json.Marshal(rolesets.Templates())
	save := func(builder, sketcher string) rolesets.Set {
		t.Helper()
		roles, _ := json.Marshal([]map[string]any{
			{"id": "builder", "name": "Builder", "use_when": "Structured changes.", "prompt": "Keep the tests green.", "model_profile": builder, "tools": []string{}},
			{"id": "sketcher", "name": "Sketcher", "use_when": "Rough ideas.", "prompt": "Draw fast.", "model_profile": sketcher, "tools": []string{"read_file"}},
		})
		_, code := f.put(`{"role_sets":` + strings.TrimSuffix(string(templates), "]") + `,{"id":"crew","name":"Crew","roles":` + string(roles) + `}]}`)
		if code != http.StatusOK {
			t.Fatalf("save = %d", code)
		}
		// What a reload reads.
		set, ok, err := rolesets.ForStateDir(f.stateDir).Get(context.Background(), "crew")
		if err != nil || !ok || len(set.Roles) != 2 {
			t.Fatalf("crew = %+v, %v, %v", set, ok, err)
		}
		if b, s := set.Roles[0], set.Roles[1]; b.Prompt != "Keep the tests green." || b.UseWhen != "Structured changes." || s.Prompt != "Draw fast." || strings.Join(s.Tools, ",") != "read_file" {
			t.Fatalf("the roles' other fields changed: %+v", set.Roles)
		}
		return set
	}
	for _, tc := range []struct{ builder, sketcher string }{
		{"coder:codex", "cheap"},
		{"coder:claude", "cheap"},
		{"reasoning", "coder:grok"},
		{"coder:cobol", "gone-profile"},
		{"", ""},
	} {
		set := save(tc.builder, tc.sketcher)
		if set.Roles[0].ModelProfile != tc.builder || set.Roles[1].ModelProfile != tc.sketcher {
			t.Fatalf("saved %q, %q; read %q, %q", tc.builder, tc.sketcher, set.Roles[0].ModelProfile, set.Roles[1].ModelProfile)
		}
		worker := rolesets.ToWorkerRoles(&set)
		backend, _ := agent.RoleProfileCoder(tc.builder)
		if got := worker.Roles[0].CoderBackend(); got != backend {
			t.Fatalf("the engine reads %q as the coding agent %q, want %q", tc.builder, got, backend)
		}
	}
}
