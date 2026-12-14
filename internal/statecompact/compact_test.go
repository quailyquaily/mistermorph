package statecompact

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

func TestRunMissingStateDirAndMissingDatabasesAreNoOps(t *testing.T) {
	ctx := context.Background()

	// Missing state directory itself is a no-op and creates nothing.
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	res, err := Run(ctx, missing, Options{})
	if err != nil {
		t.Fatalf("Run(missing dir) error = %v", err)
	}
	if res.JournalPresent || res.AgentPresent || res.UsagePresent {
		t.Fatalf("Run(missing dir) = %#v, want all Present=false", res)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("Run(missing dir) should not create directory, stat err = %v", err)
	}

	// Empty state directory is a no-op and creates no database files.
	empty := t.TempDir()
	res, err = Run(ctx, empty, Options{})
	if err != nil {
		t.Fatalf("Run(empty dir) error = %v", err)
	}
	if res.JournalPresent || res.AgentPresent || res.UsagePresent {
		t.Fatalf("Run(empty dir) = %#v, want all Present=false", res)
	}
	for _, rel := range []string{
		filepath.Join(statepaths.JournalDirName, domainjournal.DBFilename),
		statepaths.AgentDBFilename,
		statepaths.UsageDBFilename,
	} {
		if _, err := os.Stat(filepath.Join(empty, rel)); !os.IsNotExist(err) {
			t.Fatalf("Run(empty dir) created unexpected file %s", rel)
		}
	}
}

func TestRunCompactsJournalAgentAndUsageDatabases(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	// 1. Seed journal.db with a deleted topic on target "console" + large payloads, AND a live
	//    topic with the SAME topic_id on target "integration" to verify target-scoped compaction.
	journalDir := filepath.Join(stateDir, statepaths.JournalDirName)
	j, err := domainjournal.New(domainjournal.JournalOptions{Dir: journalDir, SyncEachWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	blob := strings.Repeat("journal-payload-data-", 150)
	for i := 0; i < 40; i++ {
		raw, _ := json.Marshal(map[string]any{
			"task": map[string]any{"id": fmt.Sprintf("td_%d", i), "topic_id": "topic_deleted_1", "status": "done", "task": fmt.Sprintf("prompt-%d %s", i, blob)},
		})
		if _, err := j.Append(domainjournal.Event{
			ID: fmt.Sprintf("evt_d_%d", i), Time: now.Add(-time.Hour).Format(time.RFC3339Nano),
			Domain: "task", Type: "task_upsert", SchemaVersion: 1,
			Trace:   domainjournal.Trace{Runtime: "console", Target: "console", TopicID: "topic_deleted_1", TaskID: fmt.Sprintf("td_%d", i)},
			Payload: raw,
		}); err != nil {
			t.Fatal(err)
		}
	}
	delRaw, _ := json.Marshal(map[string]any{
		"topic": map[string]any{"id": "topic_deleted_1", "deleted_at": now.Format(time.RFC3339)},
	})
	if _, err := j.Append(domainjournal.Event{
		ID: "evt_del_tombstone", Time: now.Format(time.RFC3339Nano),
		Domain: "task", Type: "topic_deleted", SchemaVersion: 1,
		Trace: domainjournal.Trace{Runtime: "console", Target: "console", TopicID: "topic_deleted_1"}, Payload: delRaw,
	}); err != nil {
		t.Fatal(err)
	}
	intRaw, _ := json.Marshal(map[string]any{
		"topic": map[string]any{"id": "topic_deleted_1", "title": "Integration Alive"},
		"task":  map[string]any{"id": "int_task_1", "topic_id": "topic_deleted_1", "status": "done", "task": "integration shared topic stays alive"},
	})
	if _, err := j.Append(domainjournal.Event{
		ID: "evt_int_alive", Time: now.Format(time.RFC3339Nano),
		Domain: "task", Type: "task_upsert", SchemaVersion: 1,
		Trace: domainjournal.Trace{Runtime: "integration", Target: "integration", TopicID: "topic_deleted_1", TaskID: "int_task_1"}, Payload: intRaw,
	}); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. Seed agent.db with orphaned console topic_contexts/snapshots, live integration rows for
	//    the SAME topic_id, cold snapshot request, and expired bus rows.
	adb, err := agentdb.OpenWithoutImports(ctx, filepath.Join(stateDir, statepaths.AgentDBFilename))
	if err != nil {
		t.Fatal(err)
	}
	bigReq := bytes.Repeat([]byte("A"), 64*1024)
	if _, err := adb.ExecContext(ctx, `
		INSERT INTO topic_contexts (conversation_key, topic_id, runtime, model, used_input_tokens, updated_at)
		VALUES ('console:topic_deleted_1', 'topic_deleted_1', 'console', 'gpt-test', 100, ?),
		       ('integration:topic_deleted_1', 'topic_deleted_1', 'integration', 'gpt-test', 150, ?),
		       ('console:topic_live_cold', 'topic_live_cold', 'console', 'gpt-test', 200, ?)`,
		agentdb.FormatTime(now), agentdb.FormatTime(now), agentdb.FormatTime(now.Add(-40*24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if _, err := adb.ExecContext(ctx, `
		INSERT INTO topic_context_snapshots (conversation_key, topic_id, run_id, model, captured_at, snapshot, request)
		VALUES ('console:topic_deleted_1', 'topic_deleted_1', 'r1', 'gpt-test', ?, '{}', ?),
		       ('integration:topic_deleted_1', 'topic_deleted_1', 'r_int', 'gpt-test', ?, '{}', ?),
		       ('console:topic_live_cold', 'topic_live_cold', 'r2', 'gpt-test', ?, '{}', ?)`,
		agentdb.FormatTime(now), bigReq, agentdb.FormatTime(now), []byte("keep-int"), agentdb.FormatTime(now.Add(-40*24*time.Hour)), bigReq); err != nil {
		t.Fatal(err)
	}
	oldBus := agentdb.FormatTimePrecise(now.Add(-10 * 24 * time.Hour))
	if _, err := adb.ExecContext(ctx, `
		INSERT INTO contact_bus_inbox (channel, platform_message_id, conversation_key, seen_at)
		VALUES ('telegram', 'm_old', 'tg:1', ?)`, oldBus); err != nil {
		t.Fatal(err)
	}
	if _, err := adb.ExecContext(ctx, `
		INSERT INTO contact_bus_outbox (channel, idempotency_key, status, payload, created_at, updated_at)
		VALUES ('telegram', 'o_sent', 'sent', ?, ?, ?),
		       ('telegram', 'o_pending', 'pending', ?, ?, ?)`,
		bigReq, oldBus, oldBus, []byte("keep"), oldBus, oldBus); err != nil {
		t.Fatal(err)
	}
	if err := adb.Close(); err != nil {
		t.Fatal(err)
	}

	// 3. Seed usage.db with expired rows.
	usageStore, err := llmstats.OpenUsageStore(ctx, filepath.Join(stateDir, statepaths.UsageDBFilename), llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	oldUsageTS := time.Now().UTC().AddDate(0, 0, -60)
	for i := 0; i < 80; i++ {
		if err := usageStore.AppendContext(ctx, llmstats.RequestRecord{
			TS:           oldUsageTS.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
			RunID:        fmt.Sprintf("u_%d", i),
			Provider:     "openai",
			APIHost:      "api.openai.com",
			Model:        "gpt-test-" + strings.Repeat("m", 200),
			Operation:    "chat",
			InputTokens:  10,
			OutputTokens: 5,
			TotalTokens:  15,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := usageStore.Close(); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, stateDir, Options{
		Now:                now,
		UsageRetentionDays: 30,
		Vacuum:             sqlitedb.VacuumOptions{MinFreeRatio: 0.20},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if !res.JournalPresent || res.Journal.PurgedDeletedTopics != 40 || !res.Journal.Vacuumed {
		t.Fatalf("Journal result = %#v, want Present=true, PurgedDeletedTopics=40, Vacuumed=true", res.Journal)
	}
	if !res.AgentPresent || res.Agent.DeletedTopicContexts != 1 || res.Agent.DeletedTopicContextSnapshots != 1 ||
		res.Agent.NulledColdSnapshotRequests != 1 || res.Agent.PrunedBusInbox != 1 || res.Agent.PrunedBusOutbox != 1 || !res.Agent.Vacuumed {
		t.Fatalf("Agent result = %#v, unexpected counts/vacuum", res.Agent)
	}
	if !res.UsagePresent || res.Usage.PurgedRequests != 80 || !res.Usage.Vacuumed {
		t.Fatalf("Usage result = %#v, want Present=true, PurgedRequests=80, Vacuumed=true", res.Usage)
	}

	// Verify integration's rows for the shared topic_id survived in agent.db while console's were removed.
	verifyDB, err := agentdb.OpenWithoutImports(ctx, filepath.Join(stateDir, statepaths.AgentDBFilename))
	if err != nil {
		t.Fatal(err)
	}
	var intCtxCount, intSnapCount int
	if err := verifyDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM topic_contexts WHERE conversation_key = 'integration:topic_deleted_1'`).Scan(&intCtxCount); err != nil || intCtxCount != 1 {
		t.Fatalf("integration topic_contexts count = %d, err = %v; want 1", intCtxCount, err)
	}
	if err := verifyDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM topic_context_snapshots WHERE conversation_key = 'integration:topic_deleted_1'`).Scan(&intSnapCount); err != nil || intSnapCount != 1 {
		t.Fatalf("integration topic_context_snapshots count = %d, err = %v; want 1", intSnapCount, err)
	}
	if err := verifyDB.Close(); err != nil {
		t.Fatal(err)
	}

	// Second run is idempotent.
	res2, err := Run(ctx, stateDir, Options{
		Now:                now,
		UsageRetentionDays: 30,
	})
	if err != nil {
		t.Fatalf("second Run() error = %v", err)
	}
	if res2.Journal.TotalDeleted() != 0 || res2.Journal.Vacuumed ||
		res2.Agent.TotalAffected() != 0 || res2.Agent.Vacuumed ||
		res2.Usage.PurgedRequests != 0 || res2.Usage.Vacuumed {
		t.Fatalf("second Run() should be no-op, got %#v", res2)
	}
}
