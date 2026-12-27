package taskruntime

import (
	"context"
	"log/slog"
	"os"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/plugintools"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/tools"
)

// AttachPluginTools registers the embedded moejs tools of all enabled plugins declaring "tools"
// into a run's registry as plugin_<plugin>__<tool>. A plugin tools module that fails to start is
// logged and skipped without failing the run.
func AttachPluginTools(ctx context.Context, paths runtimepaths.Paths, sessionKey, defaultWorkspaceDir string, reg *tools.Registry, logger *slog.Logger) {
	stateDir := strings.TrimSpace(paths.StateDir)
	if reg == nil || stateDir == "" {
		return
	}
	if strings.TrimSpace(paths.PluginsDir) == "" {
		plugintools.For(stateDir).Close()
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	key := strings.TrimSpace(sessionKey)
	if scope, ok := topiccontext.ScopeFromContext(ctx); ok && strings.TrimSpace(scope.ConversationKey) != "" {
		key = strings.TrimSpace(scope.ConversationKey)
	}
	sessionID := ""
	if key != "" {
		sessionID = plugins.SessionID(key)
	}

	cwd, _ := pathroots.WorkspaceDirFromContext(ctx)
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		cwd = strings.TrimSpace(defaultWorkspaceDir)
	}
	if cwd == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cwd = home
		}
	}

	callCtx := plugintools.CallContext{
		SessionID: sessionID,
		CWD:       cwd,
		Audience:  pluginAudience(audience.FromContext(ctx)),
	}
	for _, provider := range plugintools.For(stateDir).Active(ctx, logger) {
		for _, tool := range provider.Tools(callCtx) {
			if err := reg.Register(tool); err != nil {
				logger.Warn("plugin_js_tool_not_registered", "plugin", provider.Plugin, "tool", tool.Name(), "error", err.Error())
			}
		}
	}
}

// ReferencedPluginTools returns the registered JS plugin tool names referenced in text via
// $plugin_<plugin> or $plugin_<plugin>__<tool>, so tool_search exposes them from the first turn.
func ReferencedPluginTools(text string, reg *tools.Registry) []string {
	return plugintools.ReferencedToolNames(text, reg)
}
