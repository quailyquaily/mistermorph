package statecmd

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
	"github.com/spf13/viper"
)

func TestStateCompactCommandNoOpOnEmptyStateDir(t *testing.T) {
	prevStateDir := viper.GetString("file_state_dir")
	t.Cleanup(func() { viper.Set("file_state_dir", prevStateDir) })

	stateDir := t.TempDir()
	viper.Set("file_state_dir", stateDir)

	cmd := New()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"compact"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("state compact Execute() error = %v", err)
	}
	if !strings.Contains(out.String(), "compacted "+stateDir) {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestStateCompactCommandRejectsInvalidFlags(t *testing.T) {
	for _, args := range [][]string{
		{"compact", "--cold-snapshot-days", "-1"},
		{"compact", "--bus-retention-days", "-1"},
		{"compact", "--vacuum-min-free-ratio", "-0.1"},
		{"compact", "--vacuum-min-free-ratio", "1.5"},
		{"compact", "--vacuum-min-free-ratio", "NaN"},
	} {
		cmd := New()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Fatalf("args %v: expected error, got nil", args)
		}
	}
}

func TestBuildCompactOptionsVacuumRatioAndByteThreshold(t *testing.T) {
	// Default (0.20) keeps both the 20% ratio trigger and the 4 MiB byte trigger.
	defOpts, err := buildCompactOptions(0, 30, 7, 0, sqlitedb.DefaultVacuumMinFreeRatio, false)
	if err != nil {
		t.Fatalf("buildCompactOptions(default) error = %v", err)
	}
	if defOpts.Vacuum.MinFreeRatio != sqlitedb.DefaultVacuumMinFreeRatio ||
		defOpts.Vacuum.MinFreeBytes != sqlitedb.DefaultVacuumMinFreeBytes {
		t.Fatalf("default Vacuum = %#v, want ratio=%v bytes=%d",
			defOpts.Vacuum, sqlitedb.DefaultVacuumMinFreeRatio, sqlitedb.DefaultVacuumMinFreeBytes)
	}

	// Custom ratio keeps the 4 MiB byte trigger.
	customOpts, err := buildCompactOptions(0, 30, 7, 0, 0.50, false)
	if err != nil {
		t.Fatalf("buildCompactOptions(0.50) error = %v", err)
	}
	if customOpts.Vacuum.MinFreeRatio != 0.50 ||
		customOpts.Vacuum.MinFreeBytes != sqlitedb.DefaultVacuumMinFreeBytes {
		t.Fatalf("custom Vacuum = %#v, want ratio=0.50 bytes=%d",
			customOpts.Vacuum, sqlitedb.DefaultVacuumMinFreeBytes)
	}

	// Zero explicitly disables the ratio trigger (-1) while keeping the 4 MiB byte trigger.
	zeroOpts, err := buildCompactOptions(0, 30, 7, 0, 0, false)
	if err != nil {
		t.Fatalf("buildCompactOptions(0) error = %v", err)
	}
	if zeroOpts.Vacuum.MinFreeRatio >= 0 ||
		zeroOpts.Vacuum.MinFreeBytes != sqlitedb.DefaultVacuumMinFreeBytes {
		t.Fatalf("zero Vacuum = %#v, want ratio<0 bytes=%d",
			zeroOpts.Vacuum, sqlitedb.DefaultVacuumMinFreeBytes)
	}

	// NaN is rejected.
	if _, err := buildCompactOptions(0, 30, 7, 0, math.NaN(), false); err == nil {
		t.Fatalf("expected error for NaN --vacuum-min-free-ratio")
	}
}

func TestStateCompactVacuumMinFreeRatioEndToEnd(t *testing.T) {
	prevStateDir := viper.GetString("file_state_dir")
	t.Cleanup(func() { viper.Set("file_state_dir", prevStateDir) })

	// Helper seeds an agent.db where expired outbox rows free ~freeBytes out of ~totalBytes.
	seedAgentDB := func(t *testing.T, stateDir string, expiredRows, keptRows, rowBytes int) {
		t.Helper()
		ctx := context.Background()
		adb, err := agentdb.OpenWithoutImports(ctx, filepath.Join(stateDir, statepaths.AgentDBFilename))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = adb.Close() }()

		oldTS := agentdb.FormatTimePrecise(time.Now().UTC().Add(-30 * 24 * time.Hour))
		freshTS := agentdb.FormatTimePrecise(time.Now().UTC())
		blob := bytes.Repeat([]byte("Z"), rowBytes)

		tx, err := adb.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < expiredRows; i++ {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO contact_bus_outbox (channel, idempotency_key, status, payload, created_at, updated_at)
				VALUES ('telegram', ?, 'sent', ?, ?, ?)`,
				fmt.Sprintf("old_%d", i), blob, oldTS, oldTS); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < keptRows; i++ {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO contact_bus_outbox (channel, idempotency_key, status, payload, created_at, updated_at)
				VALUES ('telegram', ?, 'pending', ?, ?, ?)`,
				fmt.Sprintf("keep_%d", i), blob, freshTS, freshTS); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}

	runCompact := func(t *testing.T, stateDir string, extraArgs ...string) string {
		t.Helper()
		viper.Set("file_state_dir", stateDir)
		cmd := New()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"compact"}, extraArgs...))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("compact %v error = %v (output=%q)", extraArgs, err, out.String())
		}
		return out.String()
	}

	// Case 1: High free ratio (~80%) but small free bytes (< 4 MiB):
	//   --vacuum-min-free-ratio 0 disables the ratio trigger -> vacuumed=false.
	//   Next run with --vacuum-min-free-ratio 0.20 (or default) -> vacuumed=true.
	smallDir := t.TempDir()
	seedAgentDB(t, smallDir, 8, 2, 32*1024) // ~256 KiB freed out of ~320 KiB (~80% ratio, < 4 MiB)
	outZero := runCompact(t, smallDir, "--vacuum-min-free-ratio", "0")
	if !strings.Contains(outZero, "agent.db:") || !strings.Contains(outZero, "vacuumed=false") {
		t.Fatalf("expected --vacuum-min-free-ratio 0 to skip vacuum below 4 MiB, got:\n%s", outZero)
	}
	outDefault := runCompact(t, smallDir)
	if !strings.Contains(outDefault, "agent.db:") || !strings.Contains(outDefault, "vacuumed=true") {
		t.Fatalf("expected default compact to vacuum at ~80%% free ratio, got:\n%s", outDefault)
	}

	// Case 2: Free bytes >= 4 MiB (~5 MiB) but low free ratio (< 20%, ~5 MiB / ~35 MiB ≈ 14%):
	//   Setting --vacuum-min-free-ratio 0.20 (the displayed default) MUST still keep the 4 MiB byte trigger -> vacuumed=true.
	largeDir := t.TempDir()
	seedAgentDB(t, largeDir, 20, 120, 256*1024) // ~5 MiB freed, ~30 MiB kept (~14% ratio, > 4 MiB)
	outExplicit := runCompact(t, largeDir, "--vacuum-min-free-ratio", "0.20")
	if !strings.Contains(outExplicit, "agent.db:") || !strings.Contains(outExplicit, "vacuumed=true") {
		t.Fatalf("expected --vacuum-min-free-ratio 0.20 to keep 4 MiB byte trigger, got:\n%s", outExplicit)
	}
}
