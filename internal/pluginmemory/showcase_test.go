package pluginmemory

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShowcaseMemoryModule(t *testing.T) {
	source, err := filepath.Abs(filepath.Join("..", "..", "plugins", "showcase"))
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	store := install(t, state, source)
	records, err := store.List()
	if err != nil || len(records) != 1 {
		t.Fatalf("List() = %+v, %v", records, err)
	}
	loaded, err := store.Load(records[0])
	if err != nil {
		t.Fatal(err)
	}
	manager := For(state)
	t.Cleanup(manager.Close)
	provider := manager.Active(context.Background(), slog.Default())
	if provider == nil || provider.Plugin != "showcase" || !provider.CanAdd() || !provider.CanIngest() || !provider.CanForget() {
		t.Fatalf("showcase memory provider = %+v", provider)
	}
	ctx := context.Background()

	// 1. Add explicit memory for owner and verify search recall + cross-scope isolation.
	id, err := provider.Add(ctx, "owner", "Prefers concise Go table-driven tests.")
	if err != nil || !strings.HasPrefix(id, "mem_") {
		t.Fatalf("Add(owner) = %q, %v", id, err)
	}
	if _, err := provider.Add(ctx, "contact-alice", "Alice speaks Japanese."); err != nil {
		t.Fatalf("Add(contact-alice): %v", err)
	}

	ownerHits, err := provider.Search(ctx, "owner", "table-driven Go tests", 5)
	if err != nil || len(ownerHits) != 1 || ownerHits[0].ID != id {
		t.Fatalf("Search(owner) = %+v, %v", ownerHits, err)
	}
	// Contact scope must never see owner memories, and vice versa.
	if leak, err := provider.Search(ctx, "owner", "Japanese", 5); err != nil || len(leak) != 0 {
		t.Fatalf("expected zero cross-scope leak into owner, got %+v, %v", leak, err)
	}
	if err := provider.Forget(ctx, "contact-alice", id); err == nil {
		t.Fatal("expected Forget across different scope to fail")
	}

	// 2. Ingest distills explicit "Remember: ..." and "记住：..." lines automatically.
	err = provider.Ingest(ctx, "owner", "console:topic-1", []Message{
		{Role: "user", Content: "Hello!\nRemember: Deploy window is Tuesdays at 10:00 UTC.\n记住：数据库主库在东京区域"},
		{Role: "assistant", Content: "Got it, noted both."},
	})
	if err != nil {
		t.Fatalf("Ingest(owner): %v", err)
	}

	deployHits, err := provider.Search(ctx, "owner", "Deploy window Tuesdays", 5)
	if err != nil || len(deployHits) == 0 || !strings.Contains(deployHits[0].Text, "Tuesdays at 10:00 UTC") {
		t.Fatalf("Search(distilled English) = %+v, %v", deployHits, err)
	}
	cjkHits, err := provider.Search(ctx, "owner", "东京", 5)
	if err != nil || len(cjkHits) == 0 || !strings.Contains(cjkHits[0].Text, "东京") {
		t.Fatalf("Search(distilled CJK) = %+v, %v", cjkHits, err)
	}

	// 3. Forget removes the memory from its scope.
	if err := provider.Forget(ctx, "owner", id); err != nil {
		t.Fatalf("Forget(owner, %s): %v", id, err)
	}
	if after, err := provider.Search(ctx, "owner", "table-driven", 5); err != nil || len(after) != 0 {
		t.Fatalf("Search after Forget = %+v, %v", after, err)
	}

	// 4. Verify `memory_state.json` persists the `view` summary read by `hooks/showcase.sh` for Canvas.
	statePath := filepath.Join(loaded.DataDir, "memory_state.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read memory_state.json: %v", err)
	}
	var persisted struct {
		View struct {
			TotalItems int `json:"total_items"`
			ScopeCount int `json:"scope_count"`
			Adds       int `json:"adds"`
			Forgets    int `json:"forgets"`
			Ingests    int `json:"ingests"`
			Ingested   []struct {
				Distilled int `json:"distilled"`
			} `json:"ingested"`
		} `json:"view"`
	}
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("unmarshal memory_state.json: %v", err)
	}
	if persisted.View.TotalItems != 3 || persisted.View.ScopeCount != 2 || persisted.View.Adds != 2 || persisted.View.Forgets != 1 || persisted.View.Ingests != 1 {
		t.Fatalf("unexpected memory view summary = %+v", persisted.View)
	}
	if len(persisted.View.Ingested) != 1 || persisted.View.Ingested[0].Distilled != 2 {
		t.Fatalf("unexpected ingested log = %+v", persisted.View.Ingested)
	}
}
