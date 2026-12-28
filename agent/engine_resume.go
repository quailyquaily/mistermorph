package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
	"github.com/quailyquaily/mistermorph/llm"
)

func (e *Engine) Resume(ctx context.Context, approvalRequestID string) (*Final, *Context, error) {
	return e.resume(ctx, approvalRequestID, RunOptions{})
}

func (e *Engine) ResumeWithOptions(ctx context.Context, approvalRequestID string, opts RunOptions) (*Final, *Context, error) {
	return e.resume(ctx, approvalRequestID, opts)
}

func (e *Engine) resume(ctx context.Context, approvalRequestID string, opts RunOptions) (*Final, *Context, error) {
	ctx, procs := proctrack.Default.Begin(ctx)
	final, agentCtx, err := e.resumeRun(ctx, approvalRequestID, opts)
	procs.End(isPending(final))
	return final, agentCtx, err
}

func (e *Engine) resumeRun(ctx context.Context, approvalRequestID string, opts RunOptions) (*Final, *Context, error) {
	// Approvals can come from an approvals-only guard (forced-approval tools), so resuming needs
	// the approval store, not an enabled guard.
	if e == nil || !e.guard.ApprovalsAvailable() {
		return nil, nil, fmt.Errorf("approvals are unavailable")
	}
	if err := e.config.ContextCompaction.Validate(); err != nil {
		return nil, nil, err
	}
	id := strings.TrimSpace(approvalRequestID)
	if id == "" {
		return nil, nil, fmt.Errorf("missing approval_request_id")
	}

	rec, ok, err := e.guard.GetApproval(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, fmt.Errorf("approval not found: %s", id)
	}
	if rec.ConsumedAt != nil {
		return nil, nil, guard.ErrApprovalAlreadyConsumed
	}
	if time.Now().UTC().After(rec.ExpiresAt) {
		return nil, nil, fmt.Errorf("approval is expired: %s", id)
	}
	if rec.Status != guard.ApprovalApproved {
		return &Final{
			Output: PendingOutput{
				Status:            "pending",
				ApprovalRequestID: id,
				Message:           fmt.Sprintf("Approval is not approved yet (status=%s).", rec.Status),
			},
		}, nil, nil
	}
	if len(rec.ResumeState) == 0 {
		return nil, nil, fmt.Errorf("approval has no resume_state: %s", id)
	}

	rs, err := unmarshalResumeState(rec.ResumeState)
	if err != nil {
		return nil, nil, err
	}

	ctx = llmstats.WithRunID(ctx, rs.RunID)
	ctx = restoreWorkspaceSwitch(ctx, rs.Workspace)
	proctrack.Attach(ctx, rs.RunID)
	// One worker scope for the resumed run, as Run has, continuing the names and profile images given
	// out before the pause, from the name set the task started with.
	ctx = withResumedWorkerScope(ctx, rs.WorkersAllocated, rs.WorkerSeed, rs.WorkerNameSet, e.engineToolsConfig.WorkerNameSet)
	// The roles too: each role's prompt and model profile as they were when the task began.
	ctx = withResumedWorkerRoles(ctx, rs.WorkerRoleSet)
	// And the snapshotted worker concurrency limit, so changing config mid-pause does not resize the task.
	resumedConcurrency := rs.AgentMaxConcurrency
	if resumedConcurrency <= 0 {
		resumedConcurrency = e.engineToolsConfig.AgentMaxConcurrency
	}
	ctx = withTaskAgentMaxConcurrency(ctx, resumedConcurrency)

	// Verify action hash binding.
	h, err := guard.ActionHash(guard.Action{
		Type:       guard.ActionToolCallPre,
		Identity:   rs.PendingTool.ApprovalIdentity,
		ToolName:   rs.PendingTool.ToolCall.Name,
		ToolParams: rs.PendingTool.ToolCall.Params,
	})
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(rec.ActionHash) == "" {
		return nil, nil, fmt.Errorf("approval has no action_hash: %s", id)
	}
	if strings.TrimSpace(rec.ActionHash) != h {
		return nil, nil, fmt.Errorf("approval action_hash mismatch (expected %s)", rec.ActionHash)
	}

	agentCtx := contextFromSnapshot(rs.AgentCtx)
	agentCtx.RunID = rs.RunID
	// Restore what was visible at the pause, not a fresh search; older records use the run's
	// initial set.
	var visibleNames []string
	if e.toolSearch != nil {
		visibleNames = rs.VisibleTools
		if len(visibleNames) == 0 {
			visibleNames = e.toolSearch.Visible
		}
	}
	search := e.startToolSearch(ctx, visibleNames, rs.FoundTools)
	if search != nil {
		agentCtx.FoundTools = search.conversationTools()
	}
	log := e.log.With("run_id", rs.RunID, "model", rs.Model)
	toolLog := e.log.With("run_id", rs.RunID)
	checkpointStore := opts.ContextCheckpointStore
	checkpoint := rs.Checkpoint
	hasCheckpoint := rs.HasCheckpoint
	if checkpointStore == nil {
		localStore := newRunLocalCheckpointStore()
		if hasCheckpoint {
			cloned := cloneContextCheckpoint(checkpoint)
			localStore.checkpoint = &cloned
		}
		checkpointStore = localStore
	} else {
		loaded, found, loadErr := checkpointStore.Load(ctx)
		if loadErr != nil {
			return nil, agentCtx, fmt.Errorf("load context checkpoint: %w", loadErr)
		}
		if found != hasCheckpoint || (found && loaded.Revision != checkpoint.Revision) {
			return nil, agentCtx, fmt.Errorf("%w: checkpoint changed while approval was pending", ErrContextCheckpointRevisionConflict)
		}
		if found {
			checkpoint = loaded
		}
	}
	contextWindowTokens := opts.ContextWindowTokens
	if contextWindowTokens <= 0 {
		contextWindowTokens = rs.ContextWindowTokens
	}
	if contextWindowTokens <= 0 {
		if entry, ok := llm.ResolveModelContextWindow(rs.Model); ok {
			contextWindowTokens = entry.ContextWindowTokens
		}
	}
	fixedMessageCount := rs.FixedMessageCount
	if fixedMessageCount <= 0 && len(rs.Messages) > 0 && normalizedMessageRole(rs.Messages[0].Role) == "system" {
		fixedMessageCount = 1
	}
	if opts.SteerSource != nil {
		defer opts.SteerSource.Close()
	}
	if err := ctx.Err(); err != nil {
		return nil, agentCtx, err
	}
	if _, err := e.guard.ConsumeApproval(ctx, id); err != nil {
		return nil, agentCtx, err
	}

	loopState := &engineLoopState{
		sessionID:               rs.SessionID,
		runID:                   rs.RunID,
		model:                   rs.Model,
		scene:                   rs.Scene,
		log:                     log,
		toolLog:                 toolLog,
		messages:                rs.Messages,
		agentCtx:                agentCtx,
		extraParams:             rs.ExtraParams,
		tools:                   e.llmToolsForRun(search),
		search:                  search,
		planRequired:            rs.PlanRequired,
		reasoningDetails:        opts.ReasoningDetails,
		onStream:                opts.OnStream,
		steerSource:             opts.SteerSource,
		parseFailures:           rs.ParseFailures,
		requestedWrites:         ExtractFileWritePaths(agentCtx.Task),
		fileWrite:               cloneFileWriteGuardState(rs.FileWriteGuard),
		reacted:                 rs.Reacted,
		stopHookContinues:       rs.StopHookContinues,
		insightSilentSteps:      rs.InsightSilentSteps,
		insightReminded:         rs.InsightReminded,
		pendingTool:             &rs.PendingTool,
		approvedActionIdentity:  rs.PendingTool.ApprovalIdentity,
		nextStep:                rs.Step,
		fixedMessageCount:       fixedMessageCount,
		metaMessageIndex:        rs.MetaMessageIndex,
		contextMessageCount:     rs.ContextMessageCount,
		messageBoundaries:       cloneMessageBoundaries(rs.MessageBoundaries),
		checkpointStore:         checkpointStore,
		checkpoint:              checkpoint,
		hasCheckpoint:           hasCheckpoint,
		contextCompaction:       resolveContextCompactionConfig(e.config.ContextCompaction, opts.DisableContextCompaction),
		contextWindowTokens:     contextWindowTokens,
		protectedMessageIndexes: cloneIndexSet(rs.ProtectedMessageIndexes),
		lastMainInputTokens:     rs.LastMainInputTokens,
		lastMainMessageCount:    rs.LastMainMessageCount,
		hasLastMainInputTokens:  rs.HasLastMainInputTokens,
		wireRatio:               rs.WireRatio,
		wireRatioSourceModel:    rs.WireRatioSourceModel,
		modelFamilySwitched:     rs.ModelFamilySwitched,
		thrashState:             rs.ThrashState,
		suspendedAtTokens:       rs.SuspendedAtTokens,
	}
	syncCompactionModelFamily(loopState)
	return e.runLoop(ctx, loopState)
}

func cloneIndexSet(indexes map[int]struct{}) map[int]struct{} {
	if len(indexes) == 0 {
		return nil
	}
	out := make(map[int]struct{}, len(indexes))
	for index := range indexes {
		out[index] = struct{}{}
	}
	return out
}

func cloneMessageBoundaries(boundaries map[int]string) map[int]string {
	if len(boundaries) == 0 {
		return make(map[int]string)
	}
	out := make(map[int]string, len(boundaries))
	for index, boundary := range boundaries {
		out[index] = boundary
	}
	return out
}
