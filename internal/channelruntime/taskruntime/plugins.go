package taskruntime

import (
	"context"
	"log/slog"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
)

// beginPlugins returns the installed plugins for a task's own run, nil when there are none or
// plugins are off. A subtask begins none: plugins speak to the agent the person talks to. Its tool
// calls still go through the tool hooks of the run that started it (agent.ToolHooks).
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
	run := plugins.For(stateDir).Begin(logger, key, projectDir)
	run.SetAudience(pluginAudience(audience.FromContext(ctx)))
	return run
}

// pluginAudience is the run's audience as plugin hooks are told it.
func pluginAudience(who audience.Audience) plugins.Audience {
	return plugins.Audience{
		Kind:           string(who.Kind),
		ID:             who.ID,
		Speaker:        who.Speaker,
		SpeakerIsOwner: who.SpeakerIsOwner,
	}
}

// pluginEngineOptions connect a run to its plugins' hooks.
func pluginEngineOptions(run *plugins.Run) []agent.Option {
	return []agent.Option{
		agent.WithToolEnv(run.Env()),
		agent.WithRunContext(func(ctx context.Context, in agent.RunInput) []string {
			return run.PromptContext(ctx, in.Task)
		}),
		agent.WithToolHooks(PluginToolHooks(run)),
		agent.WithStopHook(run.Stop),
	}
}

// PluginToolHooks are a run's plugin tool hooks as the engine takes them. The engine runs them
// around the run's own tool calls and around those of the subagents it starts; for the latter the
// hooks are told which subagent it is.
func PluginToolHooks(run *plugins.Run) agent.ToolHooks {
	return agent.ToolHooks{
		BeforeInput: func(ctx context.Context, tc agent.ToolCall, mapper agent.ToolInputMapper) agent.ToolHookBeforeResult {
			res := run.BeforeToolInput(pluginToolContext(ctx), tc.Name, tc.ID, tc.Params, plugins.ToolInputMapper{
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
			return run.AfterToolInput(pluginToolContext(ctx), tc.Name, tc.ID, tc.Params, plugins.ToolInputMapper{
				ToHookInput:  mapper.ToHookInput,
				Canonicalize: mapper.Canonicalize,
			}, observation, err)
		},
	}
}

func pluginToolContext(ctx context.Context) context.Context {
	if agent.SubtaskDepthFromContext(ctx) == 0 {
		return ctx
	}
	sub := plugins.Subagent{ID: strings.TrimSpace(llmstats.RunIDFromContext(ctx))}
	if worker := agent.WorkerFromContext(ctx); worker != nil {
		sub.Type = worker.Role
	}
	return plugins.WithSubagent(ctx, sub)
}
