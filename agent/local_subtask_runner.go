package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
)

type localSubtaskRunner struct {
	engine *Engine
}

func (r *localSubtaskRunner) RunSubtask(ctx context.Context, req SubtaskRequest) (*SubtaskResult, error) {
	if r == nil || r.engine == nil {
		return nil, fmt.Errorf("subtask runner is unavailable")
	}
	if err := ValidateSubtaskStart(ctx); err != nil {
		return FailedSubtaskResult("", err), nil
	}
	target, profile, err := r.subtaskTarget(ctx, req)
	if err != nil {
		return FailedSubtaskResult("", err), nil
	}
	req.ModelProfile = profile
	if target.Close != nil {
		defer target.Close()
	}

	taskID, runCtx, meta := PrepareSubtaskContext(ctx, req.Meta)
	log := r.engine.log
	EmitEvent(ctx, nil, Event{
		Kind:       EventKindSubtaskStart,
		Worker:     WorkerFromContext(runCtx),
		ActivityID: taskID,
		TaskID:     taskID,
		Mode:       localSubtaskMode(req),
		Profile:    string(NormalizeObserveProfile(string(req.ObserveProfile))),
		Status:     "running",
		Text:       req.Task,
		Model:      target.Model,
	})
	if log != nil {
		log.Info("subtask_start", "task_id", taskID, "mode", localSubtaskMode(req), "output_schema", strings.TrimSpace(req.OutputSchema),
			"model_profile", strings.TrimSpace(req.ModelProfile), "model", target.Model)
	}
	agentType := SubagentTypeOf(runCtx, req.Role)
	if req.RunFunc == nil {
		NotifySubagentStart(ctx, r.engine.subagentHooks, SubagentStartInfo{
			AgentID:   taskID,
			AgentType: agentType,
			Task:      strings.TrimSpace(req.Task),
		})
	}

	steerSource, finishSteer := OpenSubtaskSteer(runCtx, taskID, meta, req)
	var (
		result      *SubtaskResult
		subAgentCtx *Context
		subErr      error
	)
	if req.RunFunc != nil {
		directResult, err := req.RunFunc(runCtx)
		subErr = err
		if err != nil {
			result = FailedSubtaskResult(taskID, err)
		} else {
			result = NormalizeDirectSubtaskResult(taskID, req.OutputSchema, directResult)
		}
	} else {
		result, subAgentCtx, subErr = r.runAgentSubtask(runCtx, meta, taskID, req, target, steerSource)
	}
	finishSteer(result)

	if result != nil {
		result.Worker = WorkerFromContext(runCtx)
	}
	if log != nil && result != nil {
		log.Info("subtask_done", "task_id", taskID, "status", result.Status, "output_kind", result.OutputKind)
	}
	if result != nil {
		EmitEventDetached(ctx, nil, Event{
			Kind:       EventKindSubtaskDone,
			Worker:     result.Worker,
			ActivityID: taskID,
			TaskID:     taskID,
			Status:     strings.TrimSpace(result.Status),
			Summary:    strings.TrimSpace(result.Summary),
			OutputKind: strings.TrimSpace(result.OutputKind),
			Error:      strings.TrimSpace(result.Error),
		})
	}
	if req.RunFunc == nil {
		errText := ""
		if result != nil {
			errText = strings.TrimSpace(result.Error)
		}
		if errText == "" && subErr != nil {
			errText = strings.TrimSpace(subErr.Error())
		}
		NotifySubagentEnd(ctx, r.engine.subagentHooks, SubagentEndInfo{
			AgentID:     taskID,
			AgentType:   agentType,
			Outcome:     SubagentOutcomeOf(runCtx, result, subErr),
			LastMessage: SubagentOutputText(result),
			Error:       errText,
			Usage:       SubagentUsageFromContext(subAgentCtx),
		})
	}
	return result, nil
}

// subtaskTarget picks the client a subtask runs on: the parent's, or the selected profile's.
// The second result is the profile it runs on, "" for the parent's. The call's own model_profile
// comes first, then its role's; a role's profile that cannot be used (the config no longer has it)
// leaves the subtask on the parent's client, where the call's own fails the call.
func (r *localSubtaskRunner) subtaskTarget(ctx context.Context, req SubtaskRequest) (SubtaskProfile, string, error) {
	parent := SubtaskProfile{
		Client:                   r.engine.client,
		Model:                    strings.TrimSpace(r.engine.config.DefaultModel),
		SystemPromptCacheControl: r.engine.systemPromptCacheControl,
	}
	profile := strings.TrimSpace(req.ModelProfile)
	fromRole := false
	if profile == "" && req.Role != nil && req.RunFunc == nil {
		// A role on a coding agent names no model profile: the value is never resolved as one.
		if err := SpawnRoleError(req.Role); err != nil {
			return SubtaskProfile{}, "", err
		}
		profile, fromRole = strings.TrimSpace(req.Role.ModelProfile), true
	}
	if profile == "" {
		return parent, "", nil
	}
	fail := func(err error) (SubtaskProfile, string, error) {
		if fromRole {
			if r.engine.log != nil {
				r.engine.log.Warn("subtask_role_model_profile_unavailable", "role", req.Role.ID, "model_profile", profile, "error", err.Error())
			}
			return parent, "", nil
		}
		return SubtaskProfile{}, "", SubtaskProfileError(profile, err)
	}
	if r.engine.subtaskProfileResolver == nil {
		return fail(fmt.Errorf("model profiles are not supported by this runtime"))
	}
	target, err := r.engine.subtaskProfileResolver(ctx, profile)
	if err != nil {
		return fail(err)
	}
	if target.Client == nil {
		if target.Close != nil {
			target.Close()
		}
		return fail(fmt.Errorf("no client for this profile"))
	}
	target.Model = strings.TrimSpace(target.Model)
	return target, profile, nil
}

func (r *localSubtaskRunner) runAgentSubtask(ctx context.Context, meta map[string]any, taskID string, req SubtaskRequest, target SubtaskProfile, steerSource SteerSource) (*SubtaskResult, *Context, error) {
	subOpts := []Option{WithLogger(r.engine.log)}
	if r.engine.guard != nil {
		subOpts = append(subOpts, WithGuard(r.engine.guard))
	}
	if target.SystemPromptCacheControl != nil {
		subOpts = append(subOpts, WithSystemPromptCacheControl(target.SystemPromptCacheControl))
	}
	canSpawn := SubtaskCanSpawn(ctx, req)
	if canSpawn {
		// A subtask's own subtasks select model profiles the same way the parent's do.
		if r.engine.subtaskProfileResolver != nil {
			subOpts = append(subOpts, WithSubtaskProfileResolver(r.engine.subtaskProfileResolver))
		}
		if r.engine.modelProfiles != nil {
			subOpts = append(subOpts, WithModelProfiles(currentModelProfileLister(r.engine.modelProfiles, req.ModelProfile)))
		}
	}

	// The role's prompt joins the subagent's system prompt; it adds no tool.
	spec := r.engine.spec
	if req.Role != nil {
		if block := RolePromptBlock(req.Role.Name, req.Role.Prompt); block.Content != "" {
			spec.Blocks = append(append([]PromptBlock(nil), spec.Blocks...), block)
		}
	}
	subEngine := New(target.Client, req.Registry, Config{
		MaxSteps:          r.engine.config.MaxSteps,
		MaxTokenBudget:    r.engine.config.MaxTokenBudget,
		ParseRetries:      r.engine.config.ParseRetries,
		ToolRepeatLimit:   r.engine.config.ToolRepeatLimit,
		DefaultModel:      target.Model,
		ToolCallTimeout:   r.engine.config.ToolCallTimeout,
		ContextCompaction: r.engine.config.ContextCompaction,
	}, spec, append(subOpts, WithEngineToolsConfig(EngineToolsConfig{
		SpawnEnabled:        canSpawn,
		CoderEnabled:        false,
		CoderEnv:            r.engine.engineToolsConfig.CoderEnv,
		WorkerNameSet:       r.engine.engineToolsConfig.WorkerNameSet,
		WorkerRoles:         r.engine.engineToolsConfig.WorkerRoles,
		AgentMaxConcurrency: r.engine.engineToolsConfig.AgentMaxConcurrency,
	}))...)

	final, subAgentCtx, err := subEngine.Run(ctx, BuildSubtaskTask(req.Task, req.OutputSchema), RunOptions{
		SessionID: taskID,
		Model:     target.Model,
		Scene:     "spawn.subtask",
		Meta:      meta,
		// Messages the person sends this subtask directly reach it at its next step.
		SteerSource: steerSource,
	})
	if err != nil {
		return FailedSubtaskResult(taskID, err), subAgentCtx, err
	}
	return SubtaskResultFromFinal(taskID, req.OutputSchema, final), subAgentCtx, nil
}

// currentModelProfileLister lists the parent's profiles for a subtask, with `current` on the
// profile the subtask runs on. An empty profile keeps the parent's.
func currentModelProfileLister(list ModelProfileLister, profile string) ModelProfileLister {
	profile = strings.TrimSpace(profile)
	if list == nil || profile == "" {
		return list
	}
	return func(ctx context.Context) ([]ModelProfile, error) {
		profiles, err := list(ctx)
		if err != nil {
			return profiles, err
		}
		out := make([]ModelProfile, len(profiles))
		for i, p := range profiles {
			p.Current = p.Name == profile
			out[i] = p
		}
		return out, nil
	}
}

func PrepareSubtaskContext(ctx context.Context, meta map[string]any) (string, context.Context, map[string]any) {
	// A spawn call runs in its task's scope, so the task's name set applies; only a caller
	// outside any task gets the default set.
	ctx = withWorkerScope(ctx, DefaultWorkerNameSet)
	taskID := llmstats.NewSyntheticRunID("sub")
	call, _ := ctx.Value(toolActivityContextKey{}).(toolActivity)
	scope := ctx.Value(workerScopeKey{}).(*workerScope)
	scope.mu.Lock()
	worker := scope.calls[workerCallKey(ctx, call.id)]
	scope.mu.Unlock()
	if worker == nil {
		worker = allocateWorker(ctx, taskID)
	}
	ctx = context.WithValue(ctx, workerContextKey{}, worker)
	runCtx := llmstats.WithRunID(ctx, taskID)
	runCtx = WithSubtaskDepth(runCtx, SubtaskDepthFromContext(runCtx)+1)
	// A subtask works in the workspace its parent uses when it starts, fixed: it gets no part in
	// the parent's workspace switch, which only the parent may move (and spawn itself asks before
	// it starts in a switched workspace).
	if _, switched := pathroots.WorkspaceSwitchFromContext(runCtx); switched {
		dir, _ := pathroots.WorkspaceDirFromContext(runCtx)
		runCtx = pathroots.WithWorkspaceDir(runCtx, dir)
	}

	outMeta := cloneSubtaskMeta(meta)
	outMeta["trigger"] = "subtask.spawn"
	outMeta["subtask_task_id"] = taskID
	if parentRunID := strings.TrimSpace(llmstats.RunIDFromContext(ctx)); parentRunID != "" {
		outMeta["subtask_parent_run_id"] = parentRunID
	}
	return taskID, runCtx, outMeta
}

func cloneSubtaskMeta(meta map[string]any) map[string]any {
	if len(meta) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(meta))
	for k, v := range meta {
		out[k] = v
	}
	return out
}

func localSubtaskMode(req SubtaskRequest) string {
	if req.RunFunc != nil {
		return "direct"
	}
	return "agent"
}

func NormalizeDirectSubtaskResult(taskID string, outputSchema string, result *SubtaskResult) *SubtaskResult {
	if result == nil {
		return FailedSubtaskResult(taskID, fmt.Errorf("subtask returned nil result"))
	}
	out := *result
	if strings.TrimSpace(out.TaskID) == "" {
		out.TaskID = strings.TrimSpace(taskID)
	}
	if strings.TrimSpace(out.Status) == "" {
		out.Status = SubtaskStatusDone
	}
	if strings.TrimSpace(out.OutputKind) == "" {
		switch out.Output.(type) {
		case string:
			out.OutputKind = SubtaskOutputKindText
		default:
			out.OutputKind = SubtaskOutputKindJSON
		}
	}
	if strings.TrimSpace(out.OutputSchema) == "" && strings.TrimSpace(outputSchema) != "" && out.OutputKind == SubtaskOutputKindJSON {
		out.OutputSchema = strings.TrimSpace(outputSchema)
	}
	if strings.TrimSpace(out.Summary) == "" {
		if out.Status == SubtaskStatusFailed {
			out.Summary = "subtask failed"
		} else if out.OutputKind == SubtaskOutputKindJSON {
			out.Summary = "subtask completed with structured output"
		} else if s, ok := out.Output.(string); ok {
			out.Summary = summarizeSubtaskText(s)
		}
		if strings.TrimSpace(out.Summary) == "" && out.Status != SubtaskStatusFailed {
			out.Summary = "subtask completed"
		}
	}
	return &out
}
