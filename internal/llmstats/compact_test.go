package llmstats

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

func TestUsageStoreCompactPurgesAndVacuums(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "usage.db")
	store, err := OpenUsageStore(ctx, dbPath, UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore() error = %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }

	oldTS := now.AddDate(0, 0, -40)
	freshTS := now.AddDate(0, 0, -2)
	longModel := "gpt-test-" + strings.Repeat("a", 200)

	for i := 0; i < 120; i++ {
		if err := store.AppendContext(ctx, RequestRecord{
			TS:           oldTS.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
			RunID:        fmt.Sprintf("run_old_%d", i),
			Provider:     "openai",
			APIHost:      "api.openai.com",
			Model:        longModel,
			Operation:    "chat",
			InputTokens:  100,
			OutputTokens: 50,
			TotalTokens:  150,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AppendContext(ctx, RequestRecord{
		TS:           freshTS.Format(time.RFC3339Nano),
		RunID:        "run_fresh",
		Provider:     "openai",
		APIHost:      "api.openai.com",
		Model:        "gpt-5.2",
		Operation:    "chat",
		InputTokens:  10,
		OutputTokens: 5,
		TotalTokens:  15,
	}); err != nil {
		t.Fatal(err)
	}

	// Purge rows older than 30 days and VACUUM when free pages exceed 20%.
	res, err := store.Compact(ctx, UsageCompactOptions{
		RetentionDays: 30,
		Vacuum:        sqlitedb.VacuumOptions{MinFreeRatio: 0.20},
	})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if res.PurgedRequests != 120 {
		t.Fatalf("PurgedRequests = %d, want 120", res.PurgedRequests)
	}
	if !res.Vacuumed {
		t.Fatalf("Vacuumed = false, want true")
	}

	var remaining int
	if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM llm_requests`).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("remaining llm_requests = %d, err = %v; want 1", remaining, err)
	}

	// Second run is a no-op.
	res2, err := store.Compact(ctx, UsageCompactOptions{RetentionDays: 30})
	if err != nil {
		t.Fatalf("second Compact() error = %v", err)
	}
	if res2.PurgedRequests != 0 || res2.Vacuumed {
		t.Fatalf("second Compact() = %#v, want 0 purged and Vacuumed=false", res2)
	}
}
