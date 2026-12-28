package taskruntime

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/outputfmt"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/pluginservice"
	"github.com/quailyquaily/mistermorph/internal/plugintools"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/tools"
)

// beginPlugins returns the installed plugins for a task's own run, nil when there are none or
// plugins are off. A subtask begins none: plugins speak to the agent the person talks to. Its tool
// calls still go through the tool hooks of the run that started it (agent.ToolHooks).
func (rt *Runtime) beginPlugins(ctx context.Context, logger *slog.Logger, req RunRequest) *plugins.Run {
	if req.DisableRuntimeTools || agent.SubtaskDepthFromContext(ctx) > 0 {
		return nil
	}
	stateDir := strings.TrimSpace(rt.commonDeps.RuntimePaths.StateDir)
	if stateDir == "" {
		return nil
	}
	if strings.TrimSpace(rt.commonDeps.RuntimePaths.PluginsDir) == "" {
		pluginservice.For(stateDir).Close()
		plugintools.For(stateDir).Close()
		return nil
	}
	pluginservice.For(stateDir).Reconcile(ctx, logger)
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
	return pluginEngineOptionsWithUsage(run, "", nil)
}

func pluginEngineOptionsWithUsage(run *plugins.Run, usageDBPath string, sharedGuard *guard.Guard) []agent.Option {
	opts := []agent.Option{
		agent.WithToolEnv(run.Env()),
		agent.WithRunContext(func(ctx context.Context, in agent.RunInput) []string {
			return run.PromptContext(ctx, in.Task)
		}),
		agent.WithToolHooks(PluginToolHooks(run)),
		agent.WithStopHook(run.Stop),
	}
	if disabled := run.DisabledTools(); len(disabled) > 0 {
		opts = append(opts, agent.WithDisabledTools(disabled))
	}
	if run.HasSubagentHooks() {
		opts = append(opts, agent.WithSubagentHooks(PluginSubagentHooks(run, usageDBPath, sharedGuard)))
	}
	return opts
}

// PluginSubagentHooks bridges agent sub-agent start/end boundaries to a plugin run's SubagentStart
// and SubagentEnd hooks.
func PluginSubagentHooks(run *plugins.Run, usageDBPath string, sharedGuard *guard.Guard) agent.SubagentHooks {
	return agent.SubagentHooks{
		OnStart: func(ctx context.Context, info agent.SubagentStartInfo) {
			run.SubagentStart(ctx, plugins.SubagentStartEvent{
				AgentID:   info.AgentID,
				AgentType: info.AgentType,
				Task:      info.Task,
			})
		},
		OnEnd: func(ctx context.Context, info agent.SubagentEndInfo) {
			var usage *plugins.Usage
			if dbUsage, ok, err := llmstats.ReadRunUsage(context.WithoutCancel(ctx), usageDBPath, info.AgentID); err == nil && ok {
				usage = &plugins.Usage{
					InputTokens:  dbUsage.InputTokens,
					OutputTokens: dbUsage.OutputTokens,
					TotalTokens:  dbUsage.TotalTokens,
					CostUSD:      dbUsage.CostUSD,
				}
			} else if info.Usage != nil {
				usage = &plugins.Usage{
					InputTokens:  info.Usage.InputTokens,
					OutputTokens: info.Usage.OutputTokens,
					TotalTokens:  info.Usage.TotalTokens,
					CostUSD:      info.Usage.CostUSD,
				}
			}
			run.SubagentEnd(ctx, plugins.SubagentEndEvent{
				AgentID:     info.AgentID,
				AgentType:   info.AgentType,
				Outcome:     info.Outcome,
				LastMessage: info.LastMessage,
				Error:       redactWithGuard(sharedGuard, info.Error),
				Usage:       usage,
			})
		},
	}
}

// RemoveDisabledTools removes canonicalized disabled tools from reg before system prompts,
// tool_search catalogs, or codemode bindings are built. Mandatory engine security/approval guards
// and PreToolUse hooks live outside reg and remain enforced.
func RemoveDisabledTools(reg *tools.Registry, disabled []string) {
	if reg == nil || len(disabled) == 0 {
		return
	}
	for _, raw := range disabled {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if t, ok := reg.Get(name); ok && t != nil {
			reg.Remove(t.Name())
		}
		reg.Remove(name)
	}
}

func filterDisabledToolNames(names, disabled []string) []string {
	if len(names) == 0 || len(disabled) == 0 {
		return names
	}
	deny := make(map[string]bool, len(disabled))
	for _, d := range disabled {
		if d = strings.TrimSpace(d); d != "" {
			deny[d] = true
		}
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if !deny[strings.TrimSpace(n)] {
			out = append(out, n)
		}
	}
	return out
}

// ClassifyQuestionWaitingKind classifies an interactive prompt into "approval" when its choices
// represent an allow/approve vs deny/reject decision, or "question" otherwise.
func ClassifyQuestionWaitingKind(choicesOnly bool, options []string) string {
	_ = choicesOnly
	if len(options) == 0 {
		return plugins.TurnWaitingQuestion
	}
	hasAllow := false
	hasDeny := false
	for _, opt := range options {
		for _, word := range strings.FieldsFunc(strings.ToLower(opt), func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < '0' || r > '9')
		}) {
			switch word {
			case "allow", "approve", "permit", "accept":
				hasAllow = true
			case "deny", "reject", "decline":
				hasDeny = true
			}
		}
	}
	if hasAllow && hasDeny {
		return plugins.TurnWaitingApproval
	}
	return plugins.TurnWaitingQuestion
}

func redactWithGuard(g *guard.Guard, s string) string {
	return plugins.RedactTurnText(g, s)
}

func resolvePluginTurnUsage(ctx context.Context, usageDBPath string, runCtx *agent.Context) *plugins.Usage {
	runID := ""
	if runCtx != nil {
		runID = strings.TrimSpace(runCtx.RunID)
	}
	if runID == "" {
		runID = strings.TrimSpace(llmstats.RunIDFromContext(ctx))
	}
	if dbUsage, ok, err := llmstats.ReadRunUsage(context.WithoutCancel(ctx), usageDBPath, runID); err == nil && ok {
		return &plugins.Usage{
			InputTokens:  dbUsage.InputTokens,
			OutputTokens: dbUsage.OutputTokens,
			TotalTokens:  dbUsage.TotalTokens,
			CostUSD:      dbUsage.CostUSD,
		}
	}
	if subUsage := agent.SubagentUsageFromContext(runCtx); subUsage != nil {
		return &plugins.Usage{
			InputTokens:  subUsage.InputTokens,
			OutputTokens: subUsage.OutputTokens,
			TotalTokens:  subUsage.TotalTokens,
			CostUSD:      subUsage.CostUSD,
		}
	}
	return nil
}

type askTurnEndTracker struct {
	mu          sync.Mutex
	pluginRun   *plugins.Run
	steer       *steerRunner
	task        string
	usageDBPath string
	guard       *guard.Guard
	seen        map[string]bool
	seq         atomic.Uint64
}

func (t *askTurnEndTracker) setPluginRun(run *plugins.Run) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.pluginRun = run
	t.mu.Unlock()
}

func (t *askTurnEndTracker) setSteerRunner(steer *steerRunner) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.steer = steer
	t.mu.Unlock()
}

func (t *askTurnEndTracker) notifyWaiting(ctx context.Context, q UserQuestion) {
	if t == nil {
		return
	}
	t.mu.Lock()
	run := t.pluginRun
	steer := t.steer
	if !run.HasTurnEnd() {
		t.mu.Unlock()
		return
	}
	key := strings.TrimSpace(q.ID)
	if key == "" {
		key = fmt.Sprintf("anon_%d", t.seq.Add(1))
	}
	if t.seen == nil {
		t.seen = make(map[string]bool)
	}
	if t.seen[key] {
		t.mu.Unlock()
		return
	}
	t.seen[key] = true
	task := t.task
	usageDBPath := t.usageDBPath
	g := t.guard
	t.mu.Unlock()

	labels := make([]string, 0, len(q.Options))
	for _, opt := range q.Options {
		labels = append(labels, opt.Label)
	}
	waitingKind := ClassifyQuestionWaitingKind(q.ChoicesOnly, labels)
	askSummary := redactWithGuard(g, q.Text)
	steers := steer.replied()
	usage := resolvePluginTurnUsage(ctx, usageDBPath, nil)
	go run.TurnEndWith(context.WithoutCancel(ctx), task, steers, "", plugins.TurnEndEvent{
		Outcome:     plugins.TurnOutcomeWaiting,
		Engine:      plugins.TurnEngineMorph,
		WaitingKind: waitingKind,
		AskSummary:  askSummary,
		Usage:       usage,
	})
}

func wrapAskUserTurnEnd(ask AskUserFunc, tracker *askTurnEndTracker) AskUserFunc {
	if ask == nil || tracker == nil {
		return ask
	}
	return func(ctx context.Context, q UserQuestion) (runtimecontrol.Answer, error) {
		tracker.notifyWaiting(ctx, q)
		return ask(ctx, q)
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

// turnEnd tells the plugins' TurnEnd hooks and memory module of a turn's outcome (done, waiting,
// error, or cancelled). Memory ingestion stays strictly gated on interactive chat runs with
// outcome == "done" and a non-empty reply, so failed, waiting, cancelled, cron, or poke turns never
// pollute memories. TurnEnd hooks run in the background and outlive the run's context.
func (p preparedRuntimeRun) turnEnd(ctx context.Context, steer *steerRunner, final *agent.Final, err error) {
	p.turnEndWithContext(ctx, steer, nil, final, err)
}

func (p preparedRuntimeRun) turnEndWithContext(ctx context.Context, steer *steerRunner, runCtx *agent.Context, final *agent.Final, err error) {
	hasTurnEnd := p.pluginRun.HasTurnEnd()
	if !hasTurnEnd && p.pluginMemory == nil {
		return
	}
	if final == nil && err == nil {
		return
	}

	if err != nil {
		if !hasTurnEnd {
			return
		}
		steer.close()
		steers := steer.replied()
		outcome := plugins.TurnOutcomeError
		errSummary := ""
		if taskdomain.EndedByCancellation(ctx, err) {
			outcome = plugins.TurnOutcomeCancelled
		} else {
			errSummary = strings.TrimSpace(outputfmt.FormatErrorForDisplay(err))
			if errSummary == "" {
				errSummary = strings.TrimSpace(err.Error())
			}
			errSummary = redactWithGuard(p.guard, errSummary)
		}
		usage := resolvePluginTurnUsage(ctx, p.usageDBPath, runCtx)
		run, task := p.pluginRun, p.task
		go run.TurnEndWith(context.WithoutCancel(ctx), task, steers, "", plugins.TurnEndEvent{
			Outcome: outcome,
			Engine:  plugins.TurnEngineMorph,
			Error:   errSummary,
			Usage:   usage,
		})
		return
	}

	var (
		isWaiting  bool
		pendingMsg string
	)
	switch v := final.Output.(type) {
	case agent.PendingOutput:
		isWaiting = true
		pendingMsg = v.Message
	case *agent.PendingOutput:
		isWaiting = true
		if v != nil {
			pendingMsg = v.Message
		}
	}
	if isWaiting {
		if !hasTurnEnd {
			return
		}
		steer.close()
		steers := steer.replied()
		askSummary := redactWithGuard(p.guard, pendingMsg)
		usage := resolvePluginTurnUsage(ctx, p.usageDBPath, runCtx)
		run, task := p.pluginRun, p.task
		go run.TurnEndWith(context.WithoutCancel(ctx), task, steers, "", plugins.TurnEndEvent{
			Outcome:     plugins.TurnOutcomeWaiting,
			Engine:      plugins.TurnEngineMorph,
			WaitingKind: plugins.TurnWaitingApproval,
			AskSummary:  askSummary,
			Usage:       usage,
		})
		return
	}

	reply := outputfmt.FormatFinalOutput(final)
	if reply == "" {
		return
	}
	// The steer runs still at work are ended here, as they are when the run returns.
	steer.close()
	steers := steer.replied()
	// Memory ingestion is strictly limited to completed interactive chat turns with a non-empty reply.
	if p.pluginRun.RunSource() == plugins.RunSourceChat {
		p.pluginMemory.ingest(ctx, p.logger, p.task, steers, reply)
	}
	if hasTurnEnd {
		usage := resolvePluginTurnUsage(ctx, p.usageDBPath, runCtx)
		run, task := p.pluginRun, p.task
		go run.TurnEndWith(context.WithoutCancel(ctx), task, steers, reply, plugins.TurnEndEvent{
			Outcome: plugins.TurnOutcomeDone,
			Engine:  plugins.TurnEngineMorph,
			Usage:   usage,
		})
	}
}

// FireAwarenessTurnEnd dispatches background TurnEnd hooks for cron and poke awareness runs without
// invoking memory ingestion.
func FireAwarenessTurnEnd(ctx context.Context, run *plugins.Run, usageDBPath string, sharedGuard *guard.Guard, task string, final *agent.Final, runCtx *agent.Context, err error) {
	if !run.HasTurnEnd() {
		return
	}
	p := preparedRuntimeRun{
		pluginRun:   run,
		task:        task,
		usageDBPath: usageDBPath,
		guard:       sharedGuard,
	}
	p.turnEndWithContext(ctx, nil, runCtx, final, err)
}
