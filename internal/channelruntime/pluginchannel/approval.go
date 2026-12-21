package pluginchannel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

type approvalMessageRef struct {
	ChatID    string
	MessageID string
}

type approvalManager struct {
	channel        string
	sendPrompt     func(ctx context.Context, req ApprovalPromptRequest) (string, error)
	updatePrompt   func(ctx context.Context, req ApprovalUpdateRequest) error
	store          daemonruntime.TaskView
	workersCtx     context.Context
	logger         *slog.Logger
	runner         *runtimecore.ConversationRunner[string, pluginJob]
	pending        *runtimecore.PendingApprovalRegistry[pluginJob]
	generations    *runtimecore.RuntimeGenerationManager
	promptMsgMu    sync.Mutex
	promptMessages map[string]approvalMessageRef
}

func newApprovalManager(
	channel string,
	sendPrompt func(ctx context.Context, req ApprovalPromptRequest) (string, error),
	updatePrompt func(ctx context.Context, req ApprovalUpdateRequest) error,
	store daemonruntime.TaskView,
	generations *runtimecore.RuntimeGenerationManager,
	workersCtx context.Context,
	logger *slog.Logger,
) *approvalManager {
	if logger == nil {
		logger = slog.Default()
	}
	m := &approvalManager{
		channel:        channel,
		sendPrompt:     sendPrompt,
		updatePrompt:   updatePrompt,
		store:          store,
		generations:    generations,
		workersCtx:     workersCtx,
		logger:         logger,
		promptMessages: map[string]approvalMessageRef{},
	}
	m.pending = runtimecore.NewPendingApprovalRegistry(func(claim runtimecore.PendingApprovalClaim[pluginJob]) {
		job := claim.Job
		retainGeneration := false
		defer func() {
			if !retainGeneration {
				job.releaseGeneration()
			}
		}()
		err := runtimecore.ExpirePendingApproval(context.Background(), job.approvalGuard(), store, claim.ID, job.TaskID, m.channel+":expiry")
		if errors.Is(err, runtimecore.ErrApprovalCommitIndeterminate) || errors.Is(err, runtimecore.ErrApprovalTaskFinalizationFailed) {
			if restoreErr := m.pending.RestoreClaim(claim, time.Now().Add(runtimecore.PendingApprovalRetryDelay)); restoreErr == nil {
				retainGeneration = true
				return
			}
		}
		if err != nil && !errors.Is(err, guard.ErrApprovalNotPending) {
			logger.Error("approval_expiry_error", "approval_request_id", claim.ID, "task_id", job.TaskID, "error", err.Error())
		}
		m.notifyOutcome(context.Background(), claim.ID, false, "expired", "Approval expired. Task canceled.")
	})
	return m
}

func (m *approvalManager) close() {
	if m == nil || m.pending == nil {
		return
	}
	for _, claim := range m.pending.Close() {
		claim.Job.releaseGeneration()
	}
}

func (m *approvalManager) captureRuntimeGeneration() (*runtimecore.RuntimeGenerationLease, *runtimecore.ChannelRuntimeBundle, error) {
	if m == nil || m.generations == nil {
		return nil, nil, fmt.Errorf("runtime generation is unavailable")
	}
	lease, err := m.generations.Capture()
	if err != nil {
		return nil, nil, err
	}
	bundle := lease.Bundle()
	if bundle == nil || bundle.TaskRuntime == nil {
		lease.Release()
		return nil, nil, fmt.Errorf("runtime generation is unavailable")
	}
	return lease, bundle, nil
}

func (m *approvalManager) listApprovals(ctx context.Context, req daemonruntime.ApprovalListRequest) (daemonruntime.ApprovalListResponse, error) {
	lease, bundle, err := m.captureRuntimeGeneration()
	if err != nil {
		return daemonruntime.ApprovalListResponse{}, err
	}
	defer lease.Release()
	return runtimecore.ListPendingApprovals(ctx, m.store, bundle.TaskRuntime.SharedGuard, req, m.channel)
}

func (m *approvalManager) getApproval(ctx context.Context, approvalID string) (daemonruntime.ApprovalInfo, bool, error) {
	lease, bundle, err := m.captureRuntimeGeneration()
	if err != nil {
		return daemonruntime.ApprovalInfo{}, false, err
	}
	defer lease.Release()
	return runtimecore.GetApprovalInfo(ctx, bundle.TaskRuntime.SharedGuard, approvalID, m.channel)
}

func (m *approvalManager) approve(ctx context.Context, req daemonruntime.ApprovalDecisionRequest) (daemonruntime.ApprovalDecisionResponse, error) {
	taskID, resumed, err := m.apply(ctx, req.ApprovalRequestID, true, strings.TrimSpace(req.Actor), nil)
	if err != nil {
		if taskID != "" {
			return daemonruntime.ApprovalDecisionResponse{
				ApprovalRequestID: strings.TrimSpace(req.ApprovalRequestID),
				TaskID:            taskID,
				Status:            string(guard.ApprovalApproved),
				Error:             strings.TrimSpace(err.Error()),
			}, nil
		}
		return daemonruntime.ApprovalDecisionResponse{}, err
	}
	return daemonruntime.ApprovalDecisionResponse{
		ApprovalRequestID: strings.TrimSpace(req.ApprovalRequestID),
		Status:            string(guard.ApprovalApproved),
		TaskID:            taskID,
		Resumed:           resumed,
	}, nil
}

func (m *approvalManager) deny(ctx context.Context, req daemonruntime.ApprovalDecisionRequest) (daemonruntime.ApprovalDecisionResponse, error) {
	taskID, resumed, err := m.apply(ctx, req.ApprovalRequestID, false, strings.TrimSpace(req.Actor), nil)
	if err != nil {
		return daemonruntime.ApprovalDecisionResponse{}, err
	}
	return daemonruntime.ApprovalDecisionResponse{
		ApprovalRequestID: strings.TrimSpace(req.ApprovalRequestID),
		Status:            string(guard.ApprovalDenied),
		TaskID:            taskID,
		Resumed:           resumed,
	}, nil
}

func approvalRequestText(rec guard.ApprovalRecord) string {
	parts := []string{"Approval required"}
	if toolName := strings.TrimSpace(rec.ToolName); toolName != "" {
		parts = append(parts, "Tool: "+toolName)
	}
	if len(rec.Reasons) > 0 {
		parts = append(parts, "Reasons:")
		for _, reason := range rec.Reasons {
			if reason = strings.TrimSpace(reason); reason != "" {
				parts = append(parts, "- "+reason)
			}
		}
	}
	if summary := strings.TrimSpace(rec.ActionSummaryRedacted); summary != "" {
		parts = append(parts, "Action: "+summary)
	}
	params := runtimecore.ApprovalToolParams(rec)
	if len(params) > 0 {
		parts = append(parts, "Parameters:")
		keys := make([]string, 0, len(params))
		for key := range params {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			parts = append(parts, fmt.Sprintf("- %s: %v", key, params[key]))
		}
	}
	if id := strings.TrimSpace(rec.ID); id != "" {
		parts = append(parts, "", "/approve "+id, "/deny "+id)
	}
	return strings.Join(parts, "\n")
}

func (m *approvalManager) register(approvalID string, job pluginJob) error {
	g := job.approvalGuard()
	if g == nil {
		return fmt.Errorf("approvals are unavailable")
	}
	rec, found, err := g.GetApproval(context.Background(), strings.TrimSpace(approvalID))
	if err != nil {
		return err
	}
	if !found {
		return guard.ErrApprovalNotFound
	}
	displaced, replaced, err := m.pending.Register(rec.ID, job, rec.ExpiresAt)
	if replaced {
		displaced.releaseGeneration()
	}
	return err
}

func (m *approvalManager) notify(ctx context.Context, approvalID string, j pluginJob) error {
	g := j.approvalGuard()
	if g == nil {
		return fmt.Errorf("approvals are unavailable")
	}
	rec, found, err := g.GetApproval(ctx, strings.TrimSpace(approvalID))
	if err != nil {
		return err
	}
	if !found {
		return guard.ErrApprovalNotFound
	}
	prompt := approvalRequestText(rec)
	exp := ""
	if !rec.ExpiresAt.IsZero() {
		exp = rec.ExpiresAt.UTC().Format(time.RFC3339)
	}
	msgID, err := m.sendPrompt(ctx, ApprovalPromptRequest{
		ChatID:     j.ChatID,
		ReplyTo:    j.MessageID,
		ApprovalID: rec.ID,
		ToolName:   rec.ToolName,
		Text:       prompt,
		ExpiresAt:  exp,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(msgID) != "" {
		m.promptMsgMu.Lock()
		m.promptMessages[rec.ID] = approvalMessageRef{ChatID: j.ChatID, MessageID: strings.TrimSpace(msgID)}
		m.promptMsgMu.Unlock()
	}
	return nil
}

func (m *approvalManager) notifyOutcome(ctx context.Context, approvalID string, approved bool, actor, outcome string) {
	if m.updatePrompt == nil {
		return
	}
	m.promptMsgMu.Lock()
	ref, ok := m.promptMessages[approvalID]
	delete(m.promptMessages, approvalID)
	m.promptMsgMu.Unlock()
	if !ok || ref.MessageID == "" {
		return
	}
	_ = m.updatePrompt(ctx, ApprovalUpdateRequest{
		ChatID:     ref.ChatID,
		MessageID:  ref.MessageID,
		ApprovalID: approvalID,
		Approved:   approved,
		Actor:      actor,
		Outcome:    outcome,
	})
}

func (m *approvalManager) apply(ctx context.Context, approvalID string, approved bool, actor string, authorize func(pluginJob) bool) (string, bool, error) {
	approvalID = strings.TrimSpace(approvalID)
	if approvalID == "" {
		return "", false, daemonruntime.BadRequest("approval_request_id is required")
	}
	claim, state, err := m.pending.Claim(approvalID)
	if err != nil {
		return "", false, err
	}
	if state == runtimecore.PendingApprovalClaimInFlight {
		return claim.Job.TaskID, false, runtimecore.ErrPendingApprovalClaimInFlight
	}
	if state == runtimecore.PendingApprovalClaimMissing {
		return "", false, daemonruntime.BadRequest("approval is not pending")
	}
	job := claim.Job
	retainGeneration := false
	defer func() {
		if !retainGeneration {
			job.releaseGeneration()
		}
	}()
	defer m.pending.CompleteClaim(claim)

	g := job.approvalGuard()
	if g == nil {
		return job.TaskID, false, fmt.Errorf("approvals are unavailable")
	}
	rec, found, err := g.GetApproval(ctx, approvalID)
	if err != nil || !found {
		if err == nil {
			err = guard.ErrApprovalNotFound
		}
		return job.TaskID, false, err
	}
	if authorize != nil && !authorize(job) {
		if restoreErr := m.pending.RestoreClaim(claim, rec.ExpiresAt); restoreErr != nil {
			return job.TaskID, false, errors.Join(daemonruntime.BadRequest("approval sender is not authorized"), restoreErr)
		}
		retainGeneration = true
		return job.TaskID, false, daemonruntime.BadRequest("approval sender is not authorized")
	}
	if rec.Status != guard.ApprovalPending {
		return job.TaskID, false, daemonruntime.BadRequest("approval is not pending")
	}
	status := guard.ApprovalDenied
	if approved {
		status = guard.ApprovalApproved
	}
	commit, pendingRec, resolveErr := runtimecore.ResolveApprovalCommit(ctx, g, approvalID, status, strings.TrimSpace(actor), "")
	if resolveErr != nil {
		if commit == runtimecore.ApprovalCommitPending {
			if restoreErr := m.pending.RestoreClaim(claim, pendingRec.ExpiresAt); restoreErr == nil {
				retainGeneration = true
				return job.TaskID, false, resolveErr
			}
		}
		_, _ = runtimecore.FailPendingApprovalTask(m.store, job.TaskID, approvalID, "approval resume failed: "+resolveErr.Error())
		return job.TaskID, false, resolveErr
	}
	if !approved {
		finishedAt := time.Now().UTC()
		_ = m.store.Update(job.TaskID, func(info *daemonruntime.TaskInfo) {
			info.Status = daemonruntime.TaskCanceled
			info.Error = "approval denied"
			info.FinishedAt = &finishedAt
		})
		m.notifyOutcome(ctx, approvalID, false, actor, "Approval denied. Task canceled.")
		return job.TaskID, false, nil
	}

	m.notifyOutcome(ctx, approvalID, true, actor, "Approved. Resuming task.")
	resumedJob := job
	resumedJob.ResumeApprovalID = approvalID
	if err := m.runner.Enqueue(m.workersCtx, job.ConversationKey, func(version uint64) pluginJob {
		j := resumedJob
		j.Version = version
		return j
	}); err != nil {
		_, _ = runtimecore.FailPendingApprovalTask(m.store, job.TaskID, approvalID, "approval resume enqueue failed: "+err.Error())
		return job.TaskID, false, err
	}
	retainGeneration = true
	return job.TaskID, true, nil
}
