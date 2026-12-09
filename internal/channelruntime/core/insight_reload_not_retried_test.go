package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
)

// A saved config whose reload fails is tried again until it loads: one failure that passes (an MCP
// server not reachable yet, a secret store briefly unavailable) must not leave the runtime on the
// old config until someone saves a second time.
func TestInsight_FailedReloadIsNeverRetried(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("model: old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := &generationTestSource{
		current:    generationTestReader("old-model"),
		candidate:  generationTestReader("new-model"),
		configPath: configPath,
	}
	var candidateBuilds atomic.Int32
	manager, err := NewRuntimeGenerationManager(context.Background(), RuntimeGenerationManagerOptions{
		Source:       source,
		PollInterval: 10 * time.Millisecond,
		Build: func(_ context.Context, reader agentsettings.Reader) (ChannelRuntimeBundle, error) {
			if reader.GetString("llm.model") == "new-model" && candidateBuilds.Add(1) == 1 {
				return ChannelRuntimeBundle{}, errors.New("mcp server is not reachable yet")
			}
			return ChannelRuntimeBundle{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	manager.Start(context.Background())

	time.Sleep(30 * time.Millisecond)
	// One save. Its first build fails; any later build of the same config succeeds.
	if err := os.WriteFile(configPath, []byte("model: new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second) // 200 poll intervals
	for time.Now().Before(deadline) {
		lease, captureErr := manager.Capture()
		if captureErr != nil {
			t.Fatal(captureErr)
		}
		model := lease.generation.reader.GetString("llm.model")
		lease.Release()
		if model == "new-model" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("2s (200 polls) after the save the runtime still runs the old config: the candidate was built %d time(s) and its failed reload was not tried again", candidateBuilds.Load())
}

// A config that keeps failing is retried with a growing wait, not on every poll, and the current
// generation keeps serving meanwhile.
func TestFailedReloadBacksOffAndKeepsCurrentGeneration(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("model: old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := &generationTestSource{
		current:    generationTestReader("old-model"),
		candidate:  generationTestReader("broken-model"),
		configPath: configPath,
	}
	var candidateBuilds atomic.Int32
	manager, err := NewRuntimeGenerationManager(context.Background(), RuntimeGenerationManagerOptions{
		Source:       source,
		PollInterval: 5 * time.Millisecond,
		Build: func(_ context.Context, reader agentsettings.Reader) (ChannelRuntimeBundle, error) {
			if reader.GetString("llm.model") == "broken-model" {
				candidateBuilds.Add(1)
				return ChannelRuntimeBundle{}, errors.New("invalid candidate")
			}
			return ChannelRuntimeBundle{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	manager.Start(context.Background())
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(configPath, []byte("model: broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 400ms is 80 polls; waits of 5, 10, 20, 40, 80, 160ms allow about 7 tries.
	time.Sleep(400 * time.Millisecond)
	builds := candidateBuilds.Load()
	if builds < 2 || builds > 12 {
		t.Fatalf("a failing config was built %d times in 80 polls; want a few retries with a growing wait", builds)
	}
	lease, err := manager.Capture()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if got := lease.generation.reader.GetString("llm.model"); got != "old-model" {
		t.Fatalf("current model while the new config fails = %q, want old-model", got)
	}
}

func TestNextRuntimeGenerationReloadBackoff(t *testing.T) {
	wait := time.Duration(0)
	for i := 0; i < 20; i++ {
		next := nextRuntimeGenerationReloadBackoff(wait, time.Second)
		if next < wait || next > maxRuntimeGenerationReloadBackoff {
			t.Fatalf("backoff after %s = %s", wait, next)
		}
		wait = next
	}
	if wait != maxRuntimeGenerationReloadBackoff {
		t.Fatalf("backoff settles at %s, want %s", wait, maxRuntimeGenerationReloadBackoff)
	}
}
