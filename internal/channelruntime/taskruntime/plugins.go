package taskruntime

import (
	"context"
	"log/slog"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
)

// beginPlugins returns the installed plugins for a task's own run, nil when there are none or
// plugins are off. Subtasks run without them: plugins speak to the agent the person talks to.
func (rt *Runtime) beginPlugins(ctx context.Context, logger *slog.Logger, req RunRequest) *plugins.Run {
	if req.DisableRuntimeTools || agent.SubtaskDepthFromContext(ctx) > 0 {
		return nil
	}
	stateDir := strings.TrimSpace(rt.commonDeps.RuntimePaths.StateDir)
	if stateDir == "" || rt.commonDeps.RuntimePaths.PluginsDir == "" {
		return nil
	}
	key := strings.TrimSpace(req.SessionID)
	if scope, ok := topiccontext.ScopeFromContext(ctx); ok {
		key = scope.ConversationKey
	}
	projectDir, _ := pathroots.WorkspaceDirFromContext(ctx)
	if projectDir == "" {
		projectDir = rt.commonDeps.DefaultWorkspaceDir
	}
	return plugins.For(stateDir).Begin(logger, key, projectDir)
}

// pluginEngineOptions connect a run to its plugins' hooks.
func pluginEngineOptions(run *plugins.Run) []agent.Option {
	return []agent.Option{
		agent.WithToolEnv(run.Env()),
		agent.WithRunContext(func(ctx context.Context, in agent.RunInput) []string {
			return run.PromptContext(ctx, in.Task)
		}),
		agent.WithToolHooks(agent.ToolHooks{
			BeforeInput: func(ctx context.Context, tc agent.ToolCall, mapper agent.ToolInputMapper) agent.ToolHookBeforeResult {
				res := run.BeforeToolInput(ctx, tc.Name, tc.ID, tc.Params, plugins.ToolInputMapper{
					ToHookInput:  mapper.ToHookInput,
					Canonicalize: mapper.Canonicalize,
				})
				return agent.ToolHookBeforeResult{
					Refusal:   res.Refusal,
					Updated:   res.Updated,
					Params:    res.Params,
					UpdatedBy: res.UpdatedBy,
				}
			},
			AfterInput: func(ctx context.Context, tc agent.ToolCall, mapper agent.ToolInputMapper, observation string, err error) string {
				return run.AfterToolInput(ctx, tc.Name, tc.ID, tc.Params, plugins.ToolInputMapper{
					ToHookInput:  mapper.ToHookInput,
					Canonicalize: mapper.Canonicalize,
				}, observation, err)
			},
		}),
		agent.WithStopHook(run.Stop),
	}
}
