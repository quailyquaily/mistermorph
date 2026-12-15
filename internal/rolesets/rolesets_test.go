package rolesets

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

func ids(sets []Set) string {
	out := make([]string, 0, len(sets))
	for _, set := range sets {
		out = append(out, set.ID)
	}
	return strings.Join(out, ",")
}

func roleIDs(set Set) string {
	out := make([]string, 0, len(set.Roles))
	for _, role := range set.Roles {
		out = append(out, role.ID)
	}
	return strings.Join(out, ",")
}

func mustFind(t *testing.T, sets []Set, id string) Set {
	t.Helper()
	set, ok := Find(sets, id)
	if !ok {
		t.Fatalf("no set %q in %s", id, ids(sets))
	}
	return set
}

// The templates: engineering first, with the spec's six roles, and none naming a model profile.
func TestTemplates(t *testing.T) {
	templates := Templates()
	if ids(templates) != "engineering,research,writing" {
		t.Fatalf("templates = %s", ids(templates))
	}
	engineering := templates[0]
	if engineering.Name != "Engineering Team" || roleIDs(engineering) != "lead,architect,builder,runner,ops,reviewer" {
		t.Fatalf("engineering = %q %s", engineering.Name, roleIDs(engineering))
	}
	for _, set := range templates {
		if !set.Builtin || set.Template != set.ID || !ValidID(set.ID) || len(set.Roles) == 0 {
			t.Fatalf("template %+v", set)
		}
		for _, role := range set.Roles {
			if !ValidID(role.ID) || role.Name == "" || role.UseWhen == "" || role.Prompt == "" || role.ModelProfile != "" {
				t.Fatalf("%s role %+v", set.ID, role)
			}
			if strings.Contains(role.Prompt, "\n") {
				t.Fatalf("%s/%s prompt is folded badly: %q", set.ID, role.ID, role.Prompt)
			}
		}
	}
	// A caller cannot change them.
	templates[0].Roles[0].Name = "changed"
	if Templates()[0].Roles[0].Name != "Lead" {
		t.Fatal("Templates returned its own list")
	}
}

// Reading the sets of a state folder without a database gives the templates and writes nothing.
func TestListWithoutADatabase(t *testing.T) {
	dir := t.TempDir()
	sets, err := ForStateDir(dir).List(context.Background())
	if err != nil || ids(sets) != "engineering,research,writing" {
		t.Fatalf("List = %s, %v", ids(sets), err)
	}
	if _, err := os.Stat(filepath.Join(dir, statepaths.AgentDBFilename)); !os.IsNotExist(err) {
		t.Fatalf("reading made agent.db: %v", err)
	}
	if _, ok, err := ForStateDir(dir).Get(context.Background(), "engineering"); err != nil || !ok {
		t.Fatalf("Get(engineering) = %v, %v", ok, err)
	}
	if _, ok, _ := ForStateDir(dir).Get(context.Background(), "nope"); ok {
		t.Fatal("Get found a set that is not there")
	}
	if sets, err := ForStateDir("").List(context.Background()); err != nil || len(sets) != 3 {
		t.Fatalf("List without a state folder = %s, %v", ids(sets), err)
	}
	if _, err := ForStateDir("").Replace(context.Background(), Templates()); err == nil {
		t.Fatal("saving without a state folder worked")
	}
}

// The owner's sets are kept in agent.db: IDs are made from names once and stay, and the list keeps
// its order.
func TestStoreKeepsTheOwnersSets(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := ForStateDir(dir)
	list := append(Templates(), Set{Name: "  Design   Team ", Roles: []Role{
		{Name: "Sketcher", UseWhen: " Rough\nideas. ", Prompt: "Draw fast.\n\nThen pick one.", ModelProfile: " cheap "},
		{Name: "Sketcher"},
		{Name: "评审"},
	}})
	saved, err := store.Replace(ctx, list)
	if err != nil {
		t.Fatal(err)
	}
	if ids(saved) != "engineering,research,writing,design-team" {
		t.Fatalf("saved = %s", ids(saved))
	}
	design := mustFind(t, saved, "design-team")
	if design.Name != "Design Team" || design.Builtin || design.Template != "" || roleIDs(design) != "sketcher,sketcher-2,role" {
		t.Fatalf("design = %+v", design)
	}
	if role := design.Roles[0]; role.UseWhen != "Rough ideas." || role.Prompt != "Draw fast.\n\nThen pick one." || role.ModelProfile != "cheap" {
		t.Fatalf("role = %+v", role)
	}
	// Nothing of an unchanged template is stored.
	db, err := agentdb.OpenStateDir(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	count := func(query string) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM role_sets`); n != 1 {
		t.Fatalf("role_sets rows = %d", n)
	}
	if n := count(`SELECT count(*) FROM roles WHERE set_id = 'design-team'`); n != 3 {
		t.Fatalf("roles rows = %d", n)
	}

	// A rename keeps the IDs; a new role with a used name gets its own.
	design.Name = "Studio"
	design.Roles[0].Name = "Illustrator"
	design.Roles = append(design.Roles, Role{Name: "Sketcher"})
	next, err := store.Replace(ctx, []Set{design, saved[0], saved[1], saved[2]})
	if err != nil {
		t.Fatal(err)
	}
	// The templates come first in the list, then the owner's own.
	if ids(next) != "engineering,research,writing,design-team" {
		t.Fatalf("after rename = %s", ids(next))
	}
	design = mustFind(t, next, "design-team")
	if design.Name != "Studio" || roleIDs(design) != "sketcher,sketcher-2,role,sketcher-3" || design.Roles[0].Name != "Illustrator" {
		t.Fatalf("design = %+v", design)
	}
	if got, ok, err := ForStateDir(dir).Get(ctx, "design-team"); err != nil || !ok || got.Name != "Studio" {
		t.Fatalf("Get = %+v, %v, %v", got, ok, err)
	}
}

// A changed template is the owner's own set under the same ID and name; changing it back, or
// deleting it, is kept too.
func TestStoreTemplates(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := ForStateDir(dir)
	list := Templates()
	list[0].Roles[2].Prompt = "Build it my way."
	list[0].Roles[2].ModelProfile = "reasoning"
	saved, err := store.Replace(ctx, list)
	if err != nil {
		t.Fatal(err)
	}
	engineering := mustFind(t, saved, "engineering")
	if engineering.Builtin || engineering.Template != "engineering" || engineering.Name != "Engineering Team" || len(engineering.Roles) != 6 {
		t.Fatalf("engineering = %+v", engineering)
	}
	if role := engineering.Roles[2]; role.ID != "builder" || role.Prompt != "Build it my way." || role.ModelProfile != "reasoning" {
		t.Fatalf("builder = %+v", role)
	}
	if research := mustFind(t, saved, "research"); !research.Builtin {
		t.Fatalf("research = %+v", research)
	}

	// Deleting a template keeps it gone, and the others in place.
	saved, err = store.Replace(ctx, []Set{engineering, mustFind(t, saved, "writing")})
	if err != nil || ids(saved) != "engineering,writing" {
		t.Fatalf("after delete = %s, %v", ids(saved), err)
	}
	if listed, err := ForStateDir(dir).List(ctx); err != nil || ids(listed) != "engineering,writing" {
		t.Fatalf("List = %s, %v", ids(listed), err)
	}

	// Putting the templates back as they ship stores nothing of them.
	saved, err = store.Replace(ctx, Templates())
	if err != nil || ids(saved) != "engineering,research,writing" {
		t.Fatalf("after restore = %s, %v", ids(saved), err)
	}
	for _, set := range saved {
		if !set.Builtin {
			t.Fatalf("%s is still the owner's: %+v", set.ID, set)
		}
	}
	db, err := agentdb.OpenStateDir(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var rows int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM role_sets) + (SELECT count(*) FROM roles)`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows = %d, %v", rows, err)
	}
}

func TestNormalizeRefuses(t *testing.T) {
	long := strings.Repeat("x", 81)
	cases := map[string][]Set{
		"a set without a name":       {{Name: " "}},
		"a long set name":            {{Name: long}},
		"a role without a name":      {{Name: "A", Roles: []Role{{Name: ""}}}},
		"a bad set id":               {{ID: "Bad ID", Name: "A"}},
		"a bad role id":              {{Name: "A", Roles: []Role{{ID: "x y", Name: "X"}}}},
		"a set id used twice":        {{ID: "a", Name: "A"}, {ID: "a", Name: "B"}},
		"a role id used twice":       {{Name: "A", Roles: []Role{{ID: "x", Name: "X"}, {ID: "x", Name: "Y"}}}},
		"a name set's id":            {{ID: "scientists", Name: "A"}},
		"a long use when line":       {{Name: "A", Roles: []Role{{Name: "X", UseWhen: strings.Repeat("y", 301)}}}},
		"too many roles":             {{Name: "A", Roles: make([]Role, MaxRoles+1)}},
		"too many sets":              make([]Set, MaxSets+1),
		"a long prompt":              {{Name: "A", Roles: []Role{{Name: "X", Prompt: strings.Repeat("p", 20001)}}}},
		"a long role name":           {{Name: "A", Roles: []Role{{Name: long}}}},
		"a role id that is too long": {{Name: "A", Roles: []Role{{ID: strings.Repeat("a", 49), Name: "X"}}}},
	}
	for name, sets := range cases {
		t.Run(name, func(t *testing.T) {
			if out, err := Normalize(sets); err == nil {
				t.Fatalf("Normalize accepted it: %+v", out)
			}
		})
	}
	// A set named like a name set gets an ID of its own.
	out, err := Normalize([]Set{{Name: "Scientists"}, {Name: "Rare"}, {Name: "Rare"}})
	if err != nil || ids(out) != "scientists-2,rare-2,rare-3" {
		t.Fatalf("Normalize = %s, %v", ids(out), err)
	}
	if Slug("  Lead Engineer (v2)! ", "role") != "lead-engineer-v2" || Slug("评审", "role") != "role" {
		t.Fatalf("Slug = %q, %q", Slug("  Lead Engineer (v2)! ", "role"), Slug("评审", "role"))
	}
}

// An agent.db from before role sets gets the two tables when it is next opened, and keeps the rest.
func TestMigrationAddsTheTables(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, statepaths.AgentDBFilename)
	db, err := agentdb.OpenWithoutImports(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO workspace_uses (workspace_dir, used_at) VALUES ('/kept', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// What the version before left: no role tables, and none of the steps after them (the API base
	// beside the models last set per provider; the route table made again, which changes nothing
	// when it runs a second time).
	raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`DROP TABLE roles`, `DROP TABLE role_sets`, `ALTER TABLE llm_provider_models DROP COLUMN api_base`,
		`PRAGMA user_version = ` + strconv.Itoa(version-3),
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = raw.Close()

	store := ForStateDir(dir)
	saved, err := store.Replace(ctx, append(Templates(), Set{Name: "Mine", Roles: []Role{{Name: "Doer"}}}))
	if err != nil {
		t.Fatalf("Replace on a database from before role sets: %v", err)
	}
	if mine := mustFind(t, saved, "mine"); roleIDs(mine) != "doer" {
		t.Fatalf("mine = %+v", mine)
	}
	check, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = check.Close() }()
	var got, kept int
	if err := check.QueryRow(`PRAGMA user_version`).Scan(&got); err != nil || got != version {
		t.Fatalf("user_version = %d, want %d (%v)", got, version, err)
	}
	if err := check.QueryRow(`SELECT count(*) FROM workspace_uses WHERE workspace_dir = '/kept'`).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("kept rows = %d, %v", kept, err)
	}
}
