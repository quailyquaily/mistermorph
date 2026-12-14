package sqlitedb

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestVacuumIfNeededThresholdsAndReclamation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := Open(ctx, path, []Migration{{
		Name: "create kv",
		SQL:  `CREATE TABLE kv (id INTEGER PRIMARY KEY, body TEXT NOT NULL);`,
	}})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() { _ = db.Close() }()

	// Empty / no freelist pages: should be a no-op.
	res, err := VacuumIfNeeded(ctx, db, VacuumOptions{})
	if err != nil {
		t.Fatalf("VacuumIfNeeded(empty) error = %v", err)
	}
	if res.Vacuumed {
		t.Fatalf("VacuumIfNeeded(empty).Vacuumed = true, want false")
	}

	// Insert enough data to allocate many pages, then delete most rows to create a large freelist.
	blob := strings.Repeat("x", 3000)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := tx.ExecContext(ctx, `INSERT INTO kv (body) VALUES (?)`, blob); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM kv WHERE id > 10`); err != nil {
		t.Fatal(err)
	}

	// Threshold above actual free ratio (e.g. 0.99) skips VACUUM.
	skipRes, err := VacuumIfNeeded(ctx, db, VacuumOptions{MinFreeRatio: 0.99, MinFreeBytes: -1})
	if err != nil {
		t.Fatalf("VacuumIfNeeded(high threshold) error = %v", err)
	}
	if skipRes.Vacuumed {
		t.Fatalf("VacuumIfNeeded(high threshold).Vacuumed = true, want false (ratio=%.2f)", skipRes.FreeRatio)
	}
	if skipRes.FreelistCount <= 0 {
		t.Fatalf("expected freelist pages > 0 before VACUUM, got %d", skipRes.FreelistCount)
	}

	// Default threshold (20%) triggers VACUUM and reclaims free pages.
	vacRes, err := VacuumIfNeeded(ctx, db, VacuumOptions{})
	if err != nil {
		t.Fatalf("VacuumIfNeeded(default) error = %v", err)
	}
	if !vacRes.Vacuumed {
		t.Fatalf("VacuumIfNeeded(default).Vacuumed = false, want true (ratio=%.2f, free=%d)", vacRes.FreeRatio, vacRes.FreeBytes)
	}

	var afterPages, afterFree int64
	if err := db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&afterPages); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&afterFree); err != nil {
		t.Fatal(err)
	}
	if afterFree != 0 {
		t.Fatalf("freelist_count after VACUUM = %d, want 0", afterFree)
	}
	if afterPages >= vacRes.PageCount {
		t.Fatalf("page_count after VACUUM = %d, want < %d", afterPages, vacRes.PageCount)
	}

	// Byte threshold alone triggers VACUUM when ratio threshold is disabled.
	if _, err := db.ExecContext(ctx, `DELETE FROM kv`); err != nil {
		t.Fatal(err)
	}
	byteRes, err := VacuumIfNeeded(ctx, db, VacuumOptions{MinFreeRatio: -1, MinFreeBytes: 1})
	if err != nil {
		t.Fatalf("VacuumIfNeeded(bytes) error = %v", err)
	}
	if !byteRes.Vacuumed {
		t.Fatalf("VacuumIfNeeded(bytes).Vacuumed = false, want true")
	}

	// Force always runs VACUUM even with zero freelist pages.
	forceRes, err := VacuumIfNeeded(ctx, db, VacuumOptions{Force: true})
	if err != nil {
		t.Fatalf("VacuumIfNeeded(force) error = %v", err)
	}
	if !forceRes.Vacuumed {
		t.Fatalf("VacuumIfNeeded(force).Vacuumed = false, want true")
	}
}
