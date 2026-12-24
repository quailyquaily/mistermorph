package taskruntime

import (
	"context"
	"log/slog"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/tools"
)

// PluginMCP is what a run has of the enabled plugins' MCP servers.
type PluginMCP struct {
	// Servers are the servers' statuses, to add to the configured servers' for tool search and
	// LoadReferencedPluginMCP.
	Servers []mcphost.ServerStatus
	// SteerTools are the names of the tools a steer run may call besides its own.
	SteerTools map[string]bool
}

// AttachPluginMCP puts the tools of the enabled plugins' MCP servers in a run's registry. configured are the servers of the owner's configuration, whose names a
// plugin's server cannot take. A plugin server that does not connect is logged and left out: it
// never fails the run. Call it before the run's referenced servers are loaded, so tool search
// hides these tools like those of a server connected at startup.
func AttachPluginMCP(ctx context.Context, paths runtimepaths.Paths, configured []mcphost.ServerStatus, reg *tools.Registry, logger *slog.Logger) PluginMCP {
	stateDir := strings.TrimSpace(paths.StateDir)
	if reg == nil || stateDir == "" || strings.TrimSpace(paths.PluginsDir) == "" {
		return PluginMCP{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	taken := make(map[string]bool, len(configured))
	for _, status := range configured {
		taken[strings.ToLower(strings.TrimSpace(status.Config.Name))] = true
	}
	pluginTools, statuses, steerTools := plugins.For(stateDir).MCP(ctx, logger, taken)
	for _, tool := range pluginTools {
		if err := reg.Register(tool); err != nil {
			logger.Warn("plugin_mcp_tool_not_registered", "tool", tool.Name(), "error", err.Error())
		}
	}
	return PluginMCP{Servers: statuses, SteerTools: steerTools}
}

// LoadReferencedPluginMCP connects, for one run, the on-demand plugin servers that text references
// with $mcp_<name>, and registers their tools in reg. The returned function closes them when the
// run ends; it is never nil.
func LoadReferencedPluginMCP(ctx context.Context, text string, servers []mcphost.ServerStatus, reg *tools.Registry, logger *slog.Logger) (func() error, error) {
	noop := func() error { return nil }
	if len(servers) == 0 {
		return noop, nil
	}
	host, err := mcphost.LoadReferenced(ctx, text, servers, nil, reg, logger)
	if err != nil {
		return noop, err
	}
	return host.Close, nil
}
