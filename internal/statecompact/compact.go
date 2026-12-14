// Package statecompact orchestrates in-place compaction and page reclamation across the SQLite
// databases in the state directory (journal/journal.db, agent.db, usage.db).
package statecompact

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

// Options configures a state compaction pass.
type Options struct {
	// Now overrides the clock used to compute retention cutoffs (defaults to time.Now).
	Now time.Time
	// UntriggeredInboundRetention, when > 0, prunes conversation/untriggered_inbound journal rows
	// older than this duration. Zero (the default) disables pruning.
	UntriggeredInboundRetention time.Duration
	// ColdSnapshotRetention nulls topic_context_snapshots.request older than this duration.
	// Zero uses agentdb.DefaultColdSnapshotRetention (30 days); negative disables.
	ColdSnapshotRetention time.Duration
	// BusInboxRetention deletes contact_bus_inbox rows older than this duration.
	// Zero uses agentdb.DefaultBusRetention (7 days); negative disables.
	BusInboxRetention time.Duration
	// BusOutboxRetention deletes terminal (sent/failed) contact_bus_outbox rows older than this
	// duration. Zero uses agentdb.DefaultBusRetention (7 days); negative disables.
	BusOutboxRetention time.Duration
	// UsageRetentionDays, when > 0, purges expired llm_requests rows older than this many days
	// before checking usage.db free pages for VACUUM. Zero leaves usage rows intact.
	UsageRetentionDays int
	// Vacuum controls post-compaction SQLite VACUUM thresholds for every database.
	Vacuum sqlitedb.VacuumOptions
}

// Result reports what Run compacted across the state directory's databases.
type Result struct {
	JournalPresent bool
	Journal        domainjournal.CompactResult
	AgentPresent   bool
	Agent          agentdb.CompactResult
	UsagePresent   bool
	Usage          llmstats.UsageCompactResult
}

// Run compacts every existing SQLite state database under stateDir (journal/journal.db, agent.db,
// usage.db). Missing state folders or missing database files are safe no-ops and are never created.
func Run(ctx context.Context, stateDir string, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	stateDir = filepath.Clean(strings.TrimSpace(stateDir))
	if stateDir == "" || stateDir == "." {
		return Result{}, fmt.Errorf("state folder is required")
	}
	if info, err := os.Stat(stateDir); err != nil {
		if os.IsNotExist(err) {
			return Result{}, nil
		}
		return Result{}, err
	} else if !info.IsDir() {
		return Result{}, fmt.Errorf("%s is not a folder", stateDir)
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()

	var result Result

	// 1. Journal database: <stateDir>/journal/journal.db
	journalDir := filepath.Join(stateDir, statepaths.JournalDirName)
	journalDBPath := filepath.Join(journalDir, domainjournal.DBFilename)
	if exists, err := regularFileExists(journalDBPath); err != nil {
		return result, err
	} else if exists {
		journal, err := domainjournal.New(domainjournal.JournalOptions{
			Dir:           journalDir,
			SyncEachWrite: true,
		})
		if err != nil {
			return result, err
		}
		var untriggeredBefore time.Time
		if opts.UntriggeredInboundRetention > 0 {
			untriggeredBefore = now.Add(-opts.UntriggeredInboundRetention)
		}
		jRes, compactErr := journal.Compact(ctx, domainjournal.CompactOptions{
			UntriggeredInboundBefore: untriggeredBefore,
			Vacuum:                   opts.Vacuum,
		})
		closeErr := journal.Close()
		if compactErr != nil {
			return result, compactErr
		}
		if closeErr != nil {
			return result, closeErr
		}
		result.JournalPresent = true
		result.Journal = jRes
	}

	// 2. Agent database: <stateDir>/agent.db
	agentDBPath := filepath.Join(stateDir, statepaths.AgentDBFilename)
	if exists, err := regularFileExists(agentDBPath); err != nil {
		return result, err
	} else if exists {
		db, err := agentdb.OpenWithoutImports(ctx, agentDBPath)
		if err != nil {
			return result, err
		}
		deletedTopics := make([]agentdb.DeletedTopic, 0, len(result.Journal.DeletedTopicIDs))
		for _, item := range result.Journal.DeletedTopicIDs {
			deletedTopics = append(deletedTopics, agentdb.DeletedTopic{
				Target:  item.Target,
				TopicID: item.TopicID,
			})
		}
		aRes, compactErr := db.Compact(ctx, agentdb.CompactOptions{
			Now:                   now,
			DeletedTopicIDs:       deletedTopics,
			ColdSnapshotRetention: opts.ColdSnapshotRetention,
			BusInboxRetention:     opts.BusInboxRetention,
			BusOutboxRetention:    opts.BusOutboxRetention,
			Vacuum:                opts.Vacuum,
		})
		closeErr := db.Close()
		if compactErr != nil {
			return result, compactErr
		}
		if closeErr != nil {
			return result, closeErr
		}
		result.AgentPresent = true
		result.Agent = aRes
	}

	// 3. Usage database: <stateDir>/usage.db
	usageDBPath := filepath.Join(stateDir, statepaths.UsageDBFilename)
	if exists, err := regularFileExists(usageDBPath); err != nil {
		return result, err
	} else if exists {
		store, err := llmstats.OpenUsageStore(ctx, usageDBPath, llmstats.UsageStoreOptions{})
		if err != nil {
			return result, err
		}
		uRes, compactErr := store.Compact(ctx, llmstats.UsageCompactOptions{
			RetentionDays: opts.UsageRetentionDays,
			Vacuum:        opts.Vacuum,
		})
		closeErr := store.Close()
		if compactErr != nil {
			return result, compactErr
		}
		if closeErr != nil {
			return result, closeErr
		}
		result.UsagePresent = true
		result.Usage = uRes
	}

	return result, nil
}

func regularFileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return !info.IsDir(), nil
}
