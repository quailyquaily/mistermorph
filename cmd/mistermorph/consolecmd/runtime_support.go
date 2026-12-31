package consolecmd

import (
	"context"
	"fmt"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

type consoleSharedMCPHost struct {
	host *mcphost.Host
	mu   sync.Mutex
	refs int
}

func newConsoleSharedMCPHost(host *mcphost.Host) *consoleSharedMCPHost {
	if host == nil {
		return nil
	}
	return &consoleSharedMCPHost{host: host, refs: 1}
}

func (s *consoleSharedMCPHost) acquire() *consoleSharedMCPHost {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs <= 0 {
		return nil
	}
	s.refs++
	return s
}

func (s *consoleSharedMCPHost) release() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.refs <= 0 {
		s.mu.Unlock()
		return nil
	}
	s.refs--
	shouldClose := s.refs == 0
	host := s.host
	s.mu.Unlock()
	if shouldClose && host != nil {
		return host.Close()
	}
	return nil
}

func (s *consoleSharedMCPHost) rawHost() *mcphost.Host {
	if s == nil {
		return nil
	}
	return s.host
}

func registerSharedMCPHostTools(host *mcphost.Host, reg *tools.Registry) error {
	if host == nil {
		return nil
	}
	registered := make([]string, 0, len(host.Tools()))
	for _, tool := range host.Tools() {
		if err := reg.Register(tool); err != nil {
			for _, name := range registered {
				reg.Remove(name)
			}
			return fmt.Errorf("register MCP tool: %w", err)
		}
		registered = append(registered, tool.Name())
	}
	return nil
}

func buildConsoleRegistriesFromReader(ctx context.Context, logger *slog.Logger, r *viper.Viper) (*tools.Registry, *tools.Registry, *mcphost.Host, error) {
	baseRegistry, awarenessRegistry, shared, err := buildConsoleRegistriesWithSharedMCP(ctx, logger, r, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	return baseRegistry, awarenessRegistry, shared.rawHost(), nil
}

func buildConsoleRegistriesWithSharedMCP(
	ctx context.Context,
	logger *slog.Logger,
	r *viper.Viper,
	shared *consoleSharedMCPHost,
) (*tools.Registry, *tools.Registry, *consoleSharedMCPHost, error) {
	if logger == nil {
		logger = slog.Default()
	}
	cfg, err := toolsutil.StaticRegistryConfigFromReader(r)
	if err != nil {
		return nil, nil, nil, err
	}
	// The Console's reader does not carry the config path; config_get and config_set work on the
	// config the Console's settings pages save.
	if strings.TrimSpace(cfg.Config.ConfigPath) == "" {
		if path, pathErr := resolveConsoleConfigPath(); pathErr == nil {
			cfg.Config.ConfigPath = path
		}
	}
	baseRegistry := tools.NewRegistry()
	awarenessRegistry := tools.NewRegistry()
	toolsutil.RegisterStaticTools(baseRegistry, cfg, nil, nil)
	cfg.Common.Awareness = true
	toolsutil.RegisterStaticTools(awarenessRegistry, cfg, nil, nil)

	owned := shared.acquire()
	if owned == nil {
		host, err := mcphost.Connect(ctx, mcphost.MCPConfigFromReader(r), logger)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("register console MCP tools: %w", err)
		}
		owned = newConsoleSharedMCPHost(host)
	}
	if err := registerSharedMCPHostTools(owned.rawHost(), baseRegistry); err != nil {
		_ = owned.release()
		return nil, nil, nil, fmt.Errorf("register console MCP tools: %w", err)
	}
	if err := registerSharedMCPHostTools(owned.rawHost(), awarenessRegistry); err != nil {
		_ = owned.release()
		return nil, nil, nil, fmt.Errorf("register console awareness MCP tools: %w", err)
	}
	return baseRegistry, awarenessRegistry, owned, nil
}

func consoleEngineToolsConfigFromReader(r interface {
	Get(string) any
	GetBool(string) bool
	GetInt(string) int
	GetString(string) string
	GetStringSlice(string) []string
}) agent.EngineToolsConfig {
	if r == nil {
		return agent.EngineToolsConfig{}
	}
	return agent.EngineToolsConfig{
		SpawnEnabled: r.GetBool("tools.spawn.enabled"),
		CoderEnabled: r.GetBool("tools.coder.enabled"),
		CoderEnv:     shellenv.CoderEnvFromConfig(r),
		CoderBypassApprovals: map[string]bool{
			"codex":   r.GetBool("tools.coder.bypass_approvals.codex"),
			"claude":  r.GetBool("tools.coder.bypass_approvals.claude"),
			"agy":     r.GetBool("tools.coder.bypass_approvals.agy"),
			"grok":    r.GetBool("tools.coder.bypass_approvals.grok"),
			"copilot": r.GetBool("tools.coder.bypass_approvals.copilot"),
			"muse":    r.GetBool("tools.coder.bypass_approvals.muse"),
		},
		CoderIdleSleepTimeout: codersessions.IdleSleepTimeoutFromReader(r),
		WorkerNameSet:         agent.NormalizeWorkerNameSet(r.GetString("tools.agent_name_set")),
		WorkerRoles:           rolesets.WorkerRoles(r),
		AgentMaxConcurrency:   agent.NormalizeAgentMaxConcurrency(r.GetInt("tools.agent_max_concurrency")),
	}
}

func consoleContactsFailureCooldownFromReader(r *viper.Viper) time.Duration {
	if r == nil {
		return 72 * time.Hour
	}
	if r.IsSet("contacts.proactive.failure_cooldown") {
		if v := r.GetDuration("contacts.proactive.failure_cooldown"); v > 0 {
			return v
		}
	}
	return 72 * time.Hour
}
