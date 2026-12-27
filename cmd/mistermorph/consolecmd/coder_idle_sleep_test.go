package consolecmd

import (
	"log/slog"
	"testing"
	"time"

	"github.com/spf13/viper"
)

func TestConsoleLocalRuntimeCoderIdleSleepTimeoutLiveReload(t *testing.T) {
	stateDir, cacheDir, workspaceDir := t.TempDir(), t.TempDir(), t.TempDir()
	makeReader := func(val any) *viper.Viper {
		reader := consoleRuntimeBoundaryReader(stateDir, cacheDir)
		reader.Set("workspace_dir", workspaceDir)
		reader.Set("llm.endpoint", "http://127.0.0.1:1/v1")
		reader.Set("llm.api_key", "fake-key")
		reader.Set("logging.file.enabled", false)
		if val != nil {
			reader.Set("tools.coder.idle_sleep_timeout", val)
		}
		return reader
	}

	oldLogger := slog.Default()
	rt, err := newConsoleLocalRuntime(serveConfig{}, makeReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rt.Close()
		slog.SetDefault(oldLogger)
	})

	check := func(want time.Duration) {
		t.Helper()
		if got := rt.coderSessions.IdleSleepTimeout(); got != want {
			t.Fatalf("rt.coderSessions.IdleSleepTimeout() = %v, want %v", got, want)
		}
		gen := rt.currentGeneration()
		if gen == nil || gen.bundle == nil || gen.bundle.taskRuntime == nil {
			t.Fatal("missing active generation taskRuntime")
		}
		if got := gen.bundle.taskRuntime.CoderSessions.IdleSleepTimeout(); got != want {
			t.Fatalf("taskRuntime.CoderSessions.IdleSleepTimeout() = %v, want %v", got, want)
		}
	}

	// Default 30m.
	check(30 * time.Minute)

	for _, tc := range []struct {
		raw  any
		want time.Duration
	}{
		{"12m", 12 * time.Minute},
		{"off", 0},
		{"45m", 45 * time.Minute},
		{"0s", 0},
		{"0", 0},
		{"20m", 20 * time.Minute},
	} {
		gen, err := rt.prepareGeneration(makeReader(tc.raw))
		if err != nil {
			t.Fatalf("prepareGeneration(%v) error = %v", tc.raw, err)
		}
		if err := rt.applyPreparedGeneration(gen); err != nil {
			gen.cleanupNow()
			t.Fatalf("applyPreparedGeneration(%v) error = %v", tc.raw, err)
		}
		check(tc.want)
	}
}
