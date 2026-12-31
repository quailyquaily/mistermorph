package consolecmd

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/spf13/viper"
)

type consoleLifecycleAuditSink struct {
	closeCalls int
}

func (*consoleLifecycleAuditSink) Emit(context.Context, guard.AuditEvent) error {
	return nil
}

func (s *consoleLifecycleAuditSink) Close() error {
	s.closeCalls++
	return nil
}

func TestConsoleAwarenessRegistryUsesAwarenessStaticTools(t *testing.T) {
	reader := viper.New()
	reader.Set("file_state_dir", t.TempDir())
	reader.Set("tools.contacts_send.enabled", true)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	baseRegistry, awarenessRegistry, mcpHost, err := buildConsoleRegistriesFromReader(context.Background(), logger, reader)
	if err != nil {
		t.Fatalf("buildConsoleRegistriesFromReader() error = %v", err)
	}
	if mcpHost != nil {
		t.Cleanup(func() { _ = mcpHost.Close() })
	}

	if _, ok := baseRegistry.Get(toolsutil.BuiltinContactsSend); ok {
		t.Fatalf("base registry includes %q, want excluded outside awareness", toolsutil.BuiltinContactsSend)
	}
	if _, ok := awarenessRegistry.Get(toolsutil.BuiltinContactsSend); !ok {
		t.Fatalf("awareness registry missing %q", toolsutil.BuiltinContactsSend)
	}
}

func TestManagedRuntimeDepsExposeConsoleAwarenessRegistry(t *testing.T) {
	reader := viper.New()
	reader.Set("file_state_dir", t.TempDir())
	reader.Set("guard.enabled", true)
	reader.Set("tools.contacts_send.enabled", true)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	deps, cleanup, err := buildManagedRuntimeDepsFromReader(logger, reader)
	if err != nil {
		t.Fatalf("buildManagedRuntimeDepsFromReader() error = %v", err)
	}
	t.Cleanup(cleanup)

	if deps.AwarenessRegistry == nil {
		t.Fatal("AwarenessRegistry = nil")
	}
	if _, ok := deps.Registry().Get(toolsutil.BuiltinContactsSend); ok {
		t.Fatalf("base registry includes %q, want excluded outside awareness", toolsutil.BuiltinContactsSend)
	}
	if _, ok := deps.AwarenessRegistry().Get(toolsutil.BuiltinContactsSend); !ok {
		t.Fatalf("awareness registry missing %q", toolsutil.BuiltinContactsSend)
	}
	firstGuard, err := deps.Guard(logger)
	if err != nil {
		t.Fatalf("first Guard() error = %v", err)
	}
	secondGuard, err := deps.Guard(logger)
	if err != nil {
		t.Fatalf("second Guard() error = %v", err)
	}
	if firstGuard == nil || secondGuard == nil {
		t.Fatal("Guard() returned nil for enabled guard")
	}
	defer func() {
		_ = firstGuard.Close()
		_ = secondGuard.Close()
	}()
	if firstGuard == secondGuard {
		t.Fatal("Guard() returned one shared instance, want caller-owned instances")
	}
}

func TestConsoleEngineToolsConfigReadsCoderBypassApprovals(t *testing.T) {
	reader := viper.New()
	if cfg := consoleEngineToolsConfigFromReader(reader); cfg.CoderBypassApprovals["codex"] || cfg.CoderBypassApprovals["claude"] || cfg.CoderBypassApprovals["grok"] || cfg.CoderBypassApprovals["copilot"] {
		t.Fatalf("bypass on by default: %v", cfg.CoderBypassApprovals)
	}
	reader.Set("tools.coder.bypass_approvals.codex", true)
	cfg := consoleEngineToolsConfigFromReader(reader)
	if !cfg.CoderBypassApprovals["codex"] || cfg.CoderBypassApprovals["claude"] || cfg.CoderBypassApprovals["grok"] || cfg.CoderBypassApprovals["copilot"] {
		t.Fatalf("bypass = %v, want codex only", cfg.CoderBypassApprovals)
	}
	reader.Set("tools.coder.bypass_approvals.grok", true)
	if cfg = consoleEngineToolsConfigFromReader(reader); !cfg.CoderBypassApprovals["grok"] {
		t.Fatalf("bypass = %v, want grok too", cfg.CoderBypassApprovals)
	}
	reader.Set("tools.coder.bypass_approvals.copilot", true)
	if cfg = consoleEngineToolsConfigFromReader(reader); !cfg.CoderBypassApprovals["copilot"] {
		t.Fatalf("bypass = %v, want copilot too", cfg.CoderBypassApprovals)
	}
	if cfg.CoderBypassApprovals["muse"] {
		t.Fatalf("bypass = %v, want muse still asking", cfg.CoderBypassApprovals)
	}
	reader.Set("tools.coder.bypass_approvals.muse", true)
	if cfg = consoleEngineToolsConfigFromReader(reader); !cfg.CoderBypassApprovals["muse"] {
		t.Fatalf("bypass = %v, want muse too", cfg.CoderBypassApprovals)
	}
}

func TestConsoleEngineToolsConfigReadsAgentMaxConcurrency(t *testing.T) {
	reader := viper.New()
	if got := consoleEngineToolsConfigFromReader(reader).AgentMaxConcurrency; got != agent.DefaultAgentMaxConcurrency {
		t.Fatalf("unset AgentMaxConcurrency = %d, want %d", got, agent.DefaultAgentMaxConcurrency)
	}
	for _, tc := range []struct {
		in   int
		want int
	}{
		{in: 0, want: 4},
		{in: -3, want: 4},
		{in: 1, want: 1},
		{in: 2, want: 2},
		{in: 6, want: 6},
	} {
		reader.Set("tools.agent_max_concurrency", tc.in)
		if got := consoleEngineToolsConfigFromReader(reader).AgentMaxConcurrency; got != tc.want {
			t.Fatalf("AgentMaxConcurrency(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
