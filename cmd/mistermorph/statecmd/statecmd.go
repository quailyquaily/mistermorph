// Package statecmd is `morph state`: commands over the state folder as a whole.
package statecmd

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configstore"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
	"github.com/quailyquaily/mistermorph/internal/statecompact"
	"github.com/quailyquaily/mistermorph/internal/statefiles"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
	"github.com/quailyquaily/mistermorph/internal/statesnapshot"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// New returns the `state` command.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Snapshot, compact, export and import the agent's state",
	}
	cmd.AddCommand(newSnapshotCmd(), newCompactCmd(), newExportCmd(), newImportCmd())
	return cmd
}

// locations is where the state is, after the root preflight loaded the config.
func locations() statefiles.Locations {
	paths := runtimepaths.FromReader(viper.GetViper())
	configPath := strings.TrimSpace(viper.GetString("config"))
	if configPath == "" {
		configPath = configstore.DBConfigPath(paths.StateDir)
	}
	return statefiles.Locations{
		ConfigPath:  configPath,
		StateDir:    paths.StateDir,
		ContactsDir: paths.ContactsDir,
		CronPath:    paths.CronPath,
	}
}

func newExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "export <dir>",
		Short: "Write the state as the files it was: config.yaml, persona/identity.yaml, persona/soul.md, HEARTBEAT.md, contacts and cron.yaml",
		Long: "Write the config, the identity and soul, the heartbeat workflows, the contacts and the TODO list into " +
			"<dir> as the files they were before agent.db, to edit them by hand or keep them in git. " +
			"morph state import <dir> reads them back.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := statefiles.Export(cmd.Context(), locations(), args[0])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "exported %s: %s\n", args[0], strings.Join(result.Files, ", "))
			return nil
		},
	}
}

func newImportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "import <dir>",
		Short: "Read the files morph state export writes back into the state",
		Long: "Read config.yaml, persona/identity.yaml, persona/soul.md, HEARTBEAT.md, contacts/ACTIVE.md, " +
			"contacts/INACTIVE.md and cron.yaml from <dir> back into the state. Each file replaces its part " +
			"of the state in one transaction; a file that is not there leaves its part as it is. Every file is " +
			"parsed before anything is saved.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := statefiles.Import(cmd.Context(), locations(), args[0])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "imported %s: %s\n", args[0], strings.Join(result.Files, ", "))
			return nil
		},
	}
}

func newSnapshotCmd() *cobra.Command {
	var skip []string
	cmd := &cobra.Command{
		Use:   "snapshot <dir>",
		Short: "Copy the state folder into <dir> consistently, while the agent runs",
		Long: "Copy the state folder into <dir>, which must not exist or be empty. Each SQLite database " +
			"(journal/journal.db, memory.db, agent.db, usage.db) is copied with VACUUM INTO, so the copy is " +
			"consistent even while the agent writes to it; every other file is copied as it is. " +
			"Back up the snapshot rather than the live folder.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			stateDir := statepaths.FileStateDir()
			result, err := statesnapshot.Take(cmd.Context(), stateDir, args[0], statesnapshot.Options{Skip: skip})
			if err != nil {
				return err
			}
			dbs := "none"
			if len(result.Databases) > 0 {
				dbs = strings.Join(result.Databases, ", ")
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "snapshot of %s in %s: databases %s; %d other files\n",
				stateDir, args[0], dbs, result.Files)
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&skip, "skip", nil, "Databases to leave out: journal, memory, agent, usage (repeatable or comma-separated).")
	return cmd
}

func buildCompactOptions(
	untriggeredRetention time.Duration,
	coldSnapshotDays int,
	busRetentionDays int,
	usageRetentionDays int,
	vacuumMinFreeRatio float64,
	forceVacuum bool,
) (statecompact.Options, error) {
	if untriggeredRetention < 0 {
		return statecompact.Options{}, fmt.Errorf("--untriggered-retention must be >= 0")
	}
	if coldSnapshotDays < 0 {
		return statecompact.Options{}, fmt.Errorf("--cold-snapshot-days must be >= 0")
	}
	if busRetentionDays < 0 {
		return statecompact.Options{}, fmt.Errorf("--bus-retention-days must be >= 0")
	}
	if math.IsNaN(vacuumMinFreeRatio) || vacuumMinFreeRatio < 0 || vacuumMinFreeRatio > 1 {
		return statecompact.Options{}, fmt.Errorf("--vacuum-min-free-ratio must be between 0 and 1")
	}

	minRatio := vacuumMinFreeRatio
	if minRatio == 0 {
		minRatio = -1
	}

	opts := statecompact.Options{
		UntriggeredInboundRetention: untriggeredRetention,
		UsageRetentionDays:          max(usageRetentionDays, 0),
		Vacuum: sqlitedb.VacuumOptions{
			MinFreeRatio: minRatio,
			MinFreeBytes: sqlitedb.DefaultVacuumMinFreeBytes,
			Force:        forceVacuum,
		},
	}
	if coldSnapshotDays == 0 {
		opts.ColdSnapshotRetention = -1
	} else {
		opts.ColdSnapshotRetention = time.Duration(coldSnapshotDays) * 24 * time.Hour
	}
	if busRetentionDays == 0 {
		opts.BusInboxRetention = -1
		opts.BusOutboxRetention = -1
	} else {
		window := time.Duration(busRetentionDays) * 24 * time.Hour
		opts.BusInboxRetention = window
		opts.BusOutboxRetention = window
	}
	return opts, nil
}

func newCompactCmd() *cobra.Command {
	var (
		untriggeredRetention time.Duration
		coldSnapshotDays     int
		busRetentionDays     int
		vacuumMinFreeRatio   float64
		forceVacuum          bool
	)
	cmd := &cobra.Command{
		Use:   "compact",
		Short: "Compact the state databases in place and reclaim free pages",
		Long: "Compact the SQLite databases under the state folder (journal/journal.db, agent.db, usage.db): " +
			"fold intermediate snapshots of finished tasks, purge deleted topics and history before task_replace tombstones, " +
			"drop superseded topic metadata, remove orphaned topic contexts, null cold snapshot request payloads, " +
			"prune expired contact bus inbox/outbox rows, and run VACUUM when free pages exceed the threshold.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts, err := buildCompactOptions(
				untriggeredRetention,
				coldSnapshotDays,
				busRetentionDays,
				viper.GetInt(llmstats.RetentionDaysKey),
				vacuumMinFreeRatio,
				forceVacuum,
			)
			if err != nil {
				return err
			}

			stateDir := statepaths.FileStateDir()
			res, err := statecompact.Run(cmd.Context(), stateDir, opts)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "compacted %s\n", stateDir)
			if res.JournalPresent {
				_, _ = fmt.Fprintf(out, "  journal.db: deleted %d rows (folded=%d, deleted_topics=%d, replaced_tasks=%d, topic_metadata=%d, untriggered=%d), vacuumed=%v\n",
					res.Journal.TotalDeleted(),
					res.Journal.FoldedTaskUpdates,
					res.Journal.PurgedDeletedTopics,
					res.Journal.PurgedReplacedTasks,
					res.Journal.PurgedTopicMetadata,
					res.Journal.PrunedUntriggered,
					res.Journal.Vacuumed,
				)
			}
			if res.AgentPresent {
				_, _ = fmt.Fprintf(out, "  agent.db: topic_contexts=%d, topic_context_snapshots=%d, cold_requests_nulled=%d, bus_inbox=%d, bus_outbox=%d, vacuumed=%v\n",
					res.Agent.DeletedTopicContexts,
					res.Agent.DeletedTopicContextSnapshots,
					res.Agent.NulledColdSnapshotRequests,
					res.Agent.PrunedBusInbox,
					res.Agent.PrunedBusOutbox,
					res.Agent.Vacuumed,
				)
			}
			if res.UsagePresent {
				_, _ = fmt.Fprintf(out, "  usage.db: purged_requests=%d, vacuumed=%v\n",
					res.Usage.PurgedRequests,
					res.Usage.Vacuumed,
				)
			}
			return nil
		},
	}
	cmd.Flags().DurationVar(&untriggeredRetention, "untriggered-retention", 0, "Delete conversation/untriggered_inbound rows older than this duration (0 keeps all).")
	cmd.Flags().IntVar(&coldSnapshotDays, "cold-snapshot-days", 30, "Null topic_context_snapshots.request payloads older than this many days (0 keeps all).")
	cmd.Flags().IntVar(&busRetentionDays, "bus-retention-days", 7, "Delete contact_bus_inbox and sent/failed contact_bus_outbox rows older than this many days (0 keeps all).")
	cmd.Flags().Float64Var(&vacuumMinFreeRatio, "vacuum-min-free-ratio", sqlitedb.DefaultVacuumMinFreeRatio, "Minimum free-page ratio (0..1) that triggers VACUUM alongside the 4 MiB free-byte threshold (0 disables the ratio trigger).")
	cmd.Flags().BoolVar(&forceVacuum, "force-vacuum", false, "Run VACUUM on present databases regardless of free-page threshold.")
	return cmd
}
