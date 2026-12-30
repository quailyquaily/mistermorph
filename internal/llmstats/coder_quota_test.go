package llmstats

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

// The coder quota table is no migration step: usage.db keeps the schema version a build without
// it knows, so going back to such a build still opens the file.
func TestCoderQuotaKeepsSchemaVersion(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "usage.db")

	// A usage.db an older build made: its migrations, no coder_quota table.
	db, err := sqlitedb.Open(ctx, path, UsageMigrations(filepath.Dir(path), DefaultPricing))
	if err != nil {
		t.Fatalf("open as an older build: %v", err)
	}
	_ = db.Close()

	store, err := OpenUsageStore(ctx, path, UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore: %v", err)
	}
	observed := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	if err := store.PutCoderQuota(ctx, "codex", observed, []byte(`{"backend":"codex"}`)); err != nil {
		t.Fatalf("PutCoderQuota: %v", err)
	}
	var version int
	if err := store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatalf("user_version: %v", err)
	}
	if want := len(UsageMigrations("", DefaultPricing)); version != want {
		t.Fatalf("user_version = %d, want %d", version, want)
	}
	_ = store.Close()

	// Opening again finds the table and the row.
	store, err = OpenUsageStore(ctx, path, UsageStoreOptions{})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store.Close()
	rows, err := store.CoderQuotas(ctx)
	if err != nil || len(rows) != 1 || rows[0].Backend != "codex" || !rows[0].ObservedAt.Equal(observed) {
		t.Fatalf("CoderQuotas = %+v, %v", rows, err)
	}
}

func TestUpdateCoderQuotaAtomicReadModifyWrite(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "usage.db")
	store, err := OpenUsageStore(ctx, path, UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore: %v", err)
	}
	defer store.Close()

	baseAt := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	if err := store.UpdateCoderQuota(ctx, "claude", func(existing *CoderQuotaRow) ([]byte, time.Time, bool, error) {
		if existing != nil {
			t.Fatalf("expected nil existing row, got %+v", existing)
		}
		return []byte(`{"seen":["seed"]}`), baseAt, true, nil
	}); err != nil {
		t.Fatalf("seed UpdateCoderQuota: %v", err)
	}

	// write=false leaves existing row untouched.
	if err := store.UpdateCoderQuota(ctx, "claude", func(existing *CoderQuotaRow) ([]byte, time.Time, bool, error) {
		if existing == nil || !existing.ObservedAt.Equal(baseAt) {
			t.Fatalf("unexpected existing row: %+v", existing)
		}
		return nil, time.Time{}, false, nil
	}); err != nil {
		t.Fatalf("noop UpdateCoderQuota: %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sink := NewUsageSink(path, nil)
			defer func() { _ = sink.Close() }()
			obs := baseAt.Add(time.Duration(idx+1) * time.Second)
			sink.UpdateCoderQuota(ctx, "claude", func(existing *CoderQuotaRow) ([]byte, time.Time, bool, error) {
				var doc struct {
					Seen []string `json:"seen"`
				}
				if existing != nil {
					if err := json.Unmarshal(existing.Data, &doc); err != nil {
						return nil, time.Time{}, false, err
					}
				}
				doc.Seen = append(doc.Seen, fmt.Sprintf("w-%d", idx))
				nextObserved := obs
				if existing != nil && existing.ObservedAt.After(nextObserved) {
					nextObserved = existing.ObservedAt
				}
				raw, err := json.Marshal(doc)
				return raw, nextObserved, true, err
			})
		}(i)
	}
	wg.Wait()

	rows, err := store.CoderQuotas(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("CoderQuotas = %+v, %v", rows, err)
	}
	var finalDoc struct {
		Seen []string `json:"seen"`
	}
	if err := json.Unmarshal(rows[0].Data, &finalDoc); err != nil {
		t.Fatalf("unmarshal final quota: %v", err)
	}
	if len(finalDoc.Seen) != 1+workers {
		t.Fatalf("seen count = %d (%v), want %d (no lost concurrent updates)", len(finalDoc.Seen), finalDoc.Seen, 1+workers)
	}
	wantObserved := baseAt.Add(workers * time.Second)
	if !rows[0].ObservedAt.Equal(wantObserved) {
		t.Fatalf("ObservedAt = %v, want %v", rows[0].ObservedAt, wantObserved)
	}
}
