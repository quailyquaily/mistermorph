package agentdb

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

// The route table used to list its purposes; rows written then must survive the step that drops
// the list, and the table must take the purposes it used to refuse.
func TestRouteTableKeepsItsRowsAndTakesEveryPurpose(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "agent.db")
	all := migrations()
	step := -1
	for i, m := range all {
		if m.SQL == openRoutePurposesSQL {
			step = i
		}
	}
	if step < 0 {
		t.Fatal("the step is not in the list")
	}

	old, err := sqlitedb.Open(ctx, path, all[:step])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO llm_routes (purpose, profile, updated_at) VALUES ('privacy', 'local', 'now')`); err == nil {
		t.Fatal("the old table took the privacy route; this test no longer checks anything")
	}
	if _, err := old.Exec(`INSERT INTO llm_routes (purpose, profile, fallback_profiles, updated_at, updated_by) VALUES ('main_loop', '', '["cheap"]', 't1', 'me')`); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO llm_route_candidates (purpose, position, profile, weight) VALUES ('main_loop', 0, 'fast', 3)`); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	db, err := sqlitedb.Open(ctx, path, all)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	var fallbacks, by, profile string
	var weight int
	if err := db.QueryRow(`SELECT fallback_profiles, updated_by FROM llm_routes WHERE purpose = 'main_loop'`).Scan(&fallbacks, &by); err != nil || fallbacks != `["cheap"]` || by != "me" {
		t.Fatalf("route = %q %q (%v)", fallbacks, by, err)
	}
	if err := db.QueryRow(`SELECT profile, weight FROM llm_route_candidates WHERE purpose = 'main_loop'`).Scan(&profile, &weight); err != nil || profile != "fast" || weight != 3 {
		t.Fatalf("candidate = %q %d (%v)", profile, weight, err)
	}
	for _, purpose := range []string{"privacy", "speech"} {
		if _, err := db.Exec(`INSERT INTO llm_routes (purpose, profile, updated_at) VALUES (?, 'p', 'now')`, purpose); err != nil {
			t.Fatalf("%s route: %v", purpose, err)
		}
	}
	// The candidates still belong to their route: an unknown purpose is refused, and they go
	// with it.
	if _, err := db.Exec(`INSERT INTO llm_route_candidates (purpose, position, profile) VALUES ('nothing', 0, 'p')`); err == nil {
		t.Fatal("a candidate without a route was taken")
	}
	if _, err := db.Exec(`DELETE FROM llm_routes WHERE purpose = 'main_loop'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.QueryRow(`SELECT count(*) FROM llm_route_candidates`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("candidates left = %d (%v)", left, err)
	}
}
