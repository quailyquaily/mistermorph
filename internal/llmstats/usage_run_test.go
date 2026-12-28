package llmstats

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestReadRunUsageAggregatesTokensAndUSDCostOnly(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "usage.db")

	// Non-existent usage.db returns ok=false without creating the file on disk.
	if _, ok, err := ReadRunUsage(ctx, dbPath, "run-1"); err != nil || ok {
		t.Fatalf("ReadRunUsage on missing db = (%v, %v), want (false, nil)", ok, err)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("ReadRunUsage created missing db file unexpectedly: err=%v", err)
	}

	store, err := OpenUsageStore(ctx, dbPath, UsageStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	records := []RequestRecord{
		{
			TS:           "2026-12-28T00:00:01Z",
			RunID:        "run-1",
			Provider:     "custom",
			APIHost:      "api.example.com",
			Model:        "custom-model-a",
			Operation:    "chat",
			InputTokens:  120,
			OutputTokens: 30,
			TotalTokens:  150,
			CostCurrency: "USD",
			TotalCost:    0.015,
		},
		{
			TS:           "2026-12-28T00:00:02Z",
			RunID:        "run-1",
			Provider:     "custom",
			APIHost:      "api.example.com",
			Model:        "custom-model-b",
			Operation:    "chat",
			InputTokens:  80,
			OutputTokens: 20,
			TotalTokens:  100,
			CostCurrency: "EUR",
			TotalCost:    9.99,
		},
		{
			TS:           "2026-12-28T00:00:03Z",
			RunID:        "run-other",
			Provider:     "custom",
			APIHost:      "api.example.com",
			Model:        "custom-model-a",
			Operation:    "chat",
			InputTokens:  999,
			OutputTokens: 999,
			TotalTokens:  1998,
			CostCurrency: "USD",
			TotalCost:    5.0,
		},
	}
	for _, rec := range records {
		if err := store.AppendContext(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}

	got, ok, err := ReadRunUsage(ctx, dbPath, "run-1")
	if err != nil || !ok {
		t.Fatalf("ReadRunUsage(run-1) = (%+v, %v, %v)", got, ok, err)
	}
	if got.Requests != 2 || got.InputTokens != 200 || got.OutputTokens != 50 || got.TotalTokens != 250 {
		t.Fatalf("ReadRunUsage(run-1) tokens = %+v, want requests=2 in=200 out=50 total=250", got)
	}
	if math.Abs(got.CostUSD-0.015) > 1e-9 {
		t.Fatalf("ReadRunUsage(run-1) CostUSD = %v, want 0.015 (non-USD excluded)", got.CostUSD)
	}

	if _, ok, err := ReadRunUsage(ctx, dbPath, "run-missing"); err != nil || ok {
		t.Fatalf("ReadRunUsage(run-missing) = (%v, %v), want (false, nil)", ok, err)
	}
}
