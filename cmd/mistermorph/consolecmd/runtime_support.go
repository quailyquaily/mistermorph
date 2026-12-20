package consolecmd

import (
	"context"
	"fmt"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"log/slog"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

func buildConsoleRegistriesFromReader(ctx context.Context, logger *slog.Logger, r *viper.Viper) (*tools.Registry, *tools.Registry, *mcphost.Host, error) {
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

	host, err := mcphost.RegisterTools(ctx, mcphost.MCPConfigFromReader(r), baseRegistry, logger)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("register console MCP tools: %w", err)
	}
	if err := mcphost.RegisterHostTools(host, awarenessRegistry); err != nil {
		return nil, nil, nil, fmt.Errorf("register console awareness MCP tools: %w", err)
	}
	return baseRegistry, awarenessRegistry, host, nil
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
			"codex":  r.GetBool("tools.coder.bypass_approvals.codex"),
			"claude": r.GetBool("tools.coder.bypass_approvals.claude"),
			"agy":    r.GetBool("tools.coder.bypass_approvals.agy"),
			"grok":   r.GetBool("tools.coder.bypass_approvals.grok"),
		},
		WorkerNameSet:       agent.NormalizeWorkerNameSet(r.GetString("tools.agent_name_set")),
		WorkerRoles:         rolesets.WorkerRoles(r),
		AgentMaxConcurrency: agent.NormalizeAgentMaxConcurrency(r.GetInt("tools.agent_max_concurrency")),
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
