package consolecmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/pagination"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

const (
	orchestrationLastReplyMaxRunes = 1500
	orchestrationAskSummaryRunes   = 500
	orchestrationMessageMaxRunes   = 4000
	orchestrationGitTimeout        = 15 * time.Second
)

var defaultOrchestrationRedactor = guard.NewRedactor(guard.RedactionConfig{Enabled: true})

func (r *consoleLocalRuntime) nowOrchestration() time.Time {
	if r != nil && r.orchestrationNow != nil {
		return r.orchestrationNow().UTC()
	}
	return time.Now().UTC()
}

// observeOrchestrationTaskSettled records the latest terminal task completion timestamp for a topic
// in consoleLocalRuntime.settledAtByTopic as tasks finish. This in-memory record is also seeded
// lazily from persisted TaskInfo.FinishedAt records in r.store when queried.
func (r *consoleLocalRuntime) observeOrchestrationTaskSettled(previous, next daemonruntime.TaskInfo) {
	if r == nil {
		return
	}
	topicID := strings.TrimSpace(next.TopicID)
	if topicID == "" || isSyntheticSoloRecordTask(next.ID) {
		return
	}
	if !isTerminalOrchestrationTaskStatus(next.Status) {
		return
	}
	if isTerminalOrchestrationTaskStatus(previous.Status) && next.FinishedAt == nil {
		return
	}
	at := r.nowOrchestration()
	if next.FinishedAt != nil && !next.FinishedAt.IsZero() {
		at = next.FinishedAt.UTC()
	}
	r.noteTopicSettled(topicID, at)
}

func isTerminalOrchestrationTaskStatus(status daemonruntime.TaskStatus) bool {
	switch status {
	case daemonruntime.TaskDone, daemonruntime.TaskFailed, daemonruntime.TaskCanceled:
		return true
	default:
		return false
	}
}

func isSyntheticSoloRecordTask(taskID string) bool {
	id := strings.TrimSpace(taskID)
	return strings.HasPrefix(id, "solo_card_") || strings.HasPrefix(id, "solo_summary_")
}

func (r *consoleLocalRuntime) noteTopicSettled(topicID string, at time.Time) {
	topicID = strings.TrimSpace(topicID)
	if r == nil || topicID == "" || at.IsZero() {
		return
	}
	at = at.UTC()
	r.settledMu.Lock()
	if r.settledAtByTopic == nil {
		r.settledAtByTopic = map[string]time.Time{}
	}
	if prev, ok := r.settledAtByTopic[topicID]; !ok || at.After(prev) {
		r.settledAtByTopic[topicID] = at
	}
	r.settledMu.Unlock()
}

func (r *consoleLocalRuntime) forgetTopicSettledAt(topicID string) {
	if r == nil {
		return
	}
	r.settledMu.Lock()
	delete(r.settledAtByTopic, strings.TrimSpace(topicID))
	r.settledMu.Unlock()
}

// topicSettledAt returns the last finished-task time for topicID. Source: consoleLocalRuntime's
// in-memory settledAtByTopic map (updated live via ConsoleFileStoreOptions.OnTaskUpdate), seeded
// on demand from the most recent finished task records in r.store so restarts and unit-test
// fixtures without live callbacks remain accurate.
func (r *consoleLocalRuntime) topicSettledAt(topicID string) (time.Time, bool) {
	topicID = strings.TrimSpace(topicID)
	if r == nil || topicID == "" {
		return time.Time{}, false
	}
	var latest time.Time
	r.settledMu.RLock()
	if at, ok := r.settledAtByTopic[topicID]; ok {
		latest = at
	}
	r.settledMu.RUnlock()

	if r.store != nil {
		for _, task := range r.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Limit: 20}) {
			if isSyntheticSoloRecordTask(task.ID) || !isTerminalOrchestrationTaskStatus(task.Status) {
				continue
			}
			var finished time.Time
			if task.FinishedAt != nil && !task.FinishedAt.IsZero() {
				finished = task.FinishedAt.UTC()
			} else if !task.CreatedAt.IsZero() {
				finished = task.CreatedAt.UTC()
			}
			if !finished.IsZero() && finished.After(latest) {
				latest = finished
			}
			break
		}
	}
	if latest.IsZero() {
		return time.Time{}, false
	}
	r.noteTopicSettled(topicID, latest)
	return latest, true
}

func (r *consoleLocalRuntime) orchestrationPluginStoreEnv(generation *consoleLocalRuntimeGeneration) (stateDir, pluginsEnabled string) {
	if generation != nil {
		stateDir = strings.TrimSpace(generation.paths.StateDir)
		if generation.reader != nil {
			pluginsEnabled = generation.reader.GetString("plugins.enabled")
		}
	}
	if stateDir == "" && r != nil {
		stateDir = strings.TrimSpace(r.runtimePaths.StateDir)
	}
	return stateDir, pluginsEnabled
}

func (r *consoleLocalRuntime) checkOrchestrationPlugin(generation *consoleLocalRuntimeGeneration, pluginName string) (*plugins.Plugin, error) {
	stateDir, pluginsEnabled := r.orchestrationPluginStoreEnv(generation)
	return plugins.CheckOrchestrationCapability(stateDir, pluginsEnabled, pluginName)
}

func (r *consoleLocalRuntime) verifyAttachedOrchestrationPlugins(generation *consoleLocalRuntimeGeneration, pluginNames []string) error {
	stateDir, pluginsEnabled := r.orchestrationPluginStoreEnv(generation)
	return plugins.VerifyInstalledAndEnabledPlugins(stateDir, pluginsEnabled, pluginNames)
}

func parseOrchestrationSessionID(raw string) (topicID, sessionID string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	rest, hasPrefix := strings.CutPrefix(trimmed, "console:")
	if !hasPrefix {
		return "", "", false
	}
	topicID = strings.TrimSpace(rest)
	if topicID == "" || strings.Contains(topicID, "/") || strings.ContainsAny(topicID, " \t\r\n") {
		return "", "", false
	}
	return topicID, "console:" + topicID, true
}

func parseOptionalOriginTopicID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if rest, ok := strings.CutPrefix(trimmed, "console:"); ok {
		id := strings.TrimSpace(rest)
		if id == "" || strings.Contains(id, "/") {
			return "", daemonruntime.BadRequest(fmt.Sprintf("invalid origin_session %q", raw))
		}
		return id, nil
	}
	if strings.Contains(trimmed, ":") || strings.Contains(trimmed, "/") {
		return "", daemonruntime.BadRequest(fmt.Sprintf("invalid origin_session %q: expected console:<topic_id>", raw))
	}
	return trimmed, nil
}

// createTopicWithRequest handles POST /topics when optional role, coder, model_profile, or
// workspace_dir fields are provided.
func (r *consoleLocalRuntime) createTopicWithRequest(ctx context.Context, generation *consoleLocalRuntimeGeneration, req daemonruntime.CreateTopicRequest) (daemonruntime.TopicInfo, error) {
	if r == nil || r.store == nil {
		return daemonruntime.TopicInfo{}, fmt.Errorf("console runtime is not initialized")
	}
	title := sanitizeConsoleTopicTitle(req.Title)
	hasExtra := strings.TrimSpace(req.Role) != "" || strings.TrimSpace(req.Coder) != "" ||
		strings.TrimSpace(req.ModelProfile) != "" || strings.TrimSpace(req.WorkspaceDir) != ""
	if !hasExtra {
		return r.store.CreateNamedTopic(title)
	}
	if generation == nil {
		var err error
		generation, err = r.captureGeneration()
		if err != nil {
			return daemonruntime.TopicInfo{}, err
		}
		defer generation.release()
	}
	resolvedRole, err := resolveExplicitTopicRole(ctx, generation, req.Role, req.Coder, req.ModelProfile)
	if err != nil {
		return daemonruntime.TopicInfo{}, err
	}
	resolvedWorkspace := ""
	if resolvedRole.Coder != "" {
		dir, _, dirErr := r.resolveDirectCoderWorkspaceDir(generation, "", req.WorkspaceDir)
		if dirErr != nil {
			return daemonruntime.TopicInfo{}, dirErr
		}
		resolvedWorkspace = dir
	} else if rawDir := strings.TrimSpace(req.WorkspaceDir); rawDir != "" {
		dir, valErr := workspace.ValidateDir(rawDir, nil)
		if valErr != nil {
			return daemonruntime.TopicInfo{}, daemonruntime.BadRequest(strings.TrimSpace(valErr.Error()))
		}
		resolvedWorkspace = dir
	}
	opts := daemonruntime.TopicCreateOptions{
		Title:           title,
		TitleCustomized: title != "",
		ModelProfile:    resolvedRole.ModelProfile,
		RoleSetID:       resolvedRole.SetID,
		Role:            resolvedRole.AvatarRole,
	}
	if resolvedRole.Coder != "" {
		opts.Coder = &daemonruntime.TopicCoder{
			Backend:         resolvedRole.Coder,
			WorkspaceDir:    resolvedWorkspace,
			BypassApprovals: consoleDefaultCoderBypassApprovals(generation.reader, resolvedRole.Coder),
			RoleGiven:       resolvedRole.AvatarRole != nil,
		}
	}
	topic, err := r.store.CreateTopicWithOptions(opts)
	if err != nil {
		return daemonruntime.TopicInfo{}, err
	}
	if resolvedRole.Coder == "" && resolvedWorkspace != "" {
		if wsStore := r.currentWorkspaceStore(); wsStore != nil {
			if _, _, wsErr := wsStore.Set(buildConsoleConversationKey(topic.ID), workspace.Attachment{WorkspaceDir: resolvedWorkspace}); wsErr != nil {
				_, _ = r.deleteTopic(topic.ID)
				return daemonruntime.TopicInfo{}, wsErr
			}
		}
		r.recordWorkspaceUse(resolvedWorkspace)
	}
	return topic, nil
}

func provisionOrchestrationGitWorktree(ctx context.Context, baseDir, stateDir, topicID string) (string, func(), error) {
	if strings.TrimSpace(baseDir) == "" {
		return "", nil, daemonruntime.BadRequest(`workspace is required when worktree is "new"`)
	}
	if strings.TrimSpace(stateDir) == "" {
		return "", nil, fmt.Errorf("file_state_dir is not configured")
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return "", nil, fmt.Errorf("git is not installed: %w", err)
	}
	gitCtx, cancel := context.WithTimeout(ctx, orchestrationGitTimeout)
	defer cancel()

	gitEnv := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	topCmd := exec.CommandContext(gitCtx, gitPath, "-C", baseDir, "rev-parse", "--show-toplevel")
	topCmd.Env = gitEnv
	var topOut, topErr bytes.Buffer
	topCmd.Stdout = &topOut
	topCmd.Stderr = &topErr
	if err := topCmd.Run(); err != nil {
		return "", nil, daemonruntime.BadRequest(fmt.Sprintf("workspace %q is not a git repository", baseDir))
	}
	repoRoot := strings.TrimSpace(topOut.String())
	if repoRoot == "" {
		return "", nil, daemonruntime.BadRequest(fmt.Sprintf("workspace %q is not a git repository", baseDir))
	}

	worktreesRoot := filepath.Join(filepath.Clean(stateDir), "worktrees")
	if err := os.MkdirAll(worktreesRoot, 0o700); err != nil {
		return "", nil, fmt.Errorf("create worktrees directory: %w", err)
	}
	worktreeDir := filepath.Join(worktreesRoot, topicID)

	addCmd := exec.CommandContext(gitCtx, gitPath, "-C", repoRoot, "worktree", "add", "--detach", worktreeDir, "HEAD")
	addCmd.Env = gitEnv
	var addStderr bytes.Buffer
	addCmd.Stderr = &addStderr
	if err := addCmd.Run(); err != nil {
		reason := strings.TrimSpace(addStderr.String())
		if reason == "" {
			reason = err.Error()
		}
		return "", nil, daemonruntime.BadRequest(fmt.Sprintf("git worktree add failed: %s", reason))
	}

	resolvedWorktreeDir := worktreeDir
	if eval, evalErr := filepath.EvalSymlinks(worktreeDir); evalErr == nil && strings.TrimSpace(eval) != "" {
		resolvedWorktreeDir = eval
	}
	cleanup := func() {
		rmCtx, rmCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer rmCancel()
		rmCmd := exec.CommandContext(rmCtx, gitPath, "-C", repoRoot, "worktree", "remove", "--force", worktreeDir)
		rmCmd.Env = gitEnv
		_ = rmCmd.Run()
		_ = os.RemoveAll(worktreeDir)
	}
	return resolvedWorktreeDir, cleanup, nil
}

func newOrchestrationTopicID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

// CreateTopic implements plugins.Orchestrator (POST /plugins/orchestration/topics).
func (r *consoleLocalRuntime) CreateTopic(ctx context.Context, req plugins.OrchestrationCreateRequest) (plugins.OrchestrationCreateResponse, error) {
	if r == nil || r.store == nil {
		return plugins.OrchestrationCreateResponse{}, fmt.Errorf("console runtime is not initialized")
	}
	generation, err := r.captureGeneration()
	if err != nil {
		return plugins.OrchestrationCreateResponse{}, err
	}
	releaseGeneration := true
	defer func() {
		if releaseGeneration {
			generation.release()
		}
	}()

	plugin, err := r.checkOrchestrationPlugin(generation, req.Plugin)
	if err != nil {
		return plugins.OrchestrationCreateResponse{}, err
	}

	title := sanitizeConsoleTopicTitle(req.Title)
	if title == "" {
		return plugins.OrchestrationCreateResponse{}, daemonruntime.BadRequest("title is required")
	}

	worktreeMode := strings.ToLower(strings.TrimSpace(req.Worktree))
	switch worktreeMode {
	case "", plugins.OrchestrationWorktreeInherit:
		worktreeMode = plugins.OrchestrationWorktreeInherit
	case plugins.OrchestrationWorktreeNew:
	default:
		return plugins.OrchestrationCreateResponse{}, daemonruntime.BadRequest(fmt.Sprintf("invalid worktree %q: expected \"inherit\" or \"new\"", req.Worktree))
	}

	originTopicID, err := parseOptionalOriginTopicID(req.OriginSession)
	if err != nil {
		return plugins.OrchestrationCreateResponse{}, err
	}
	if originTopicID != "" {
		if daemonruntime.IsSoloTopicID(originTopicID) {
			r.ensureSoloTopic()
		}
		if err := r.store.ValidateThreadOrigin(originTopicID); err != nil {
			return plugins.OrchestrationCreateResponse{}, err
		}
	}

	var attachedPlugins []string
	if len(req.AttachPlugins) > 0 {
		attachedPlugins, err = taskdomain.NormalizeTopicPlugins(req.AttachPlugins)
		if err != nil {
			return plugins.OrchestrationCreateResponse{}, daemonruntime.BadRequest(err.Error())
		}
		if err := r.verifyAttachedOrchestrationPlugins(generation, attachedPlugins); err != nil {
			return plugins.OrchestrationCreateResponse{}, daemonruntime.BadRequest(fmt.Sprintf("attach_plugins: %s", err.Error()))
		}
	}

	resolvedRole, err := resolveExplicitTopicRole(ctx, generation, req.Role, req.Coder, req.ModelProfile)
	if err != nil {
		return plugins.OrchestrationCreateResponse{}, err
	}
	effectiveCoder := resolvedRole.Coder
	effectiveProfile := resolvedRole.ModelProfile
	if effectiveCoder == "" && effectiveProfile == "" && originTopicID != "" {
		effectiveProfile = r.inheritedThreadModelProfile(generation, originTopicID, "")
	}

	defaultWorkspaceDir := ""
	if generation.reader != nil {
		defaultWorkspaceDir = strings.TrimSpace(generation.reader.GetString("workspace_dir"))
	}

	baseWorkspaceDir := ""
	explicitWorkspace := strings.TrimSpace(req.Workspace) != ""
	if explicitWorkspace {
		validated, valErr := workspace.ValidateDir(req.Workspace, nil)
		if valErr != nil {
			return plugins.OrchestrationCreateResponse{}, daemonruntime.BadRequest(strings.TrimSpace(valErr.Error()))
		}
		if eval, evalErr := filepath.EvalSymlinks(validated); evalErr == nil && strings.TrimSpace(eval) != "" {
			validated = eval
		}
		baseWorkspaceDir = validated
	} else if originTopicID != "" {
		if res, wsErr := r.workspaceForTopic(ctx, originTopicID, defaultWorkspaceDir); wsErr == nil && strings.TrimSpace(res.WorkspaceDir) != "" {
			if validated, valErr := workspace.ValidateDir(res.WorkspaceDir, nil); valErr == nil {
				if eval, evalErr := filepath.EvalSymlinks(validated); evalErr == nil && strings.TrimSpace(eval) != "" {
					validated = eval
				}
				baseWorkspaceDir = validated
			}
		}
	}
	if baseWorkspaceDir == "" && defaultWorkspaceDir != "" {
		if validated, valErr := workspace.ValidateDir(defaultWorkspaceDir, nil); valErr == nil {
			if eval, evalErr := filepath.EvalSymlinks(validated); evalErr == nil && strings.TrimSpace(eval) != "" {
				validated = eval
			}
			baseWorkspaceDir = validated
		}
	}

	topicID := newOrchestrationTopicID()
	effectiveWorkspaceDir := baseWorkspaceDir
	var cleanupWorktree func()

	if worktreeMode == plugins.OrchestrationWorktreeNew {
		stateDir := strings.TrimSpace(generation.paths.StateDir)
		if stateDir == "" {
			stateDir = strings.TrimSpace(r.runtimePaths.StateDir)
		}
		wtDir, wtCleanup, wtErr := provisionOrchestrationGitWorktree(ctx, baseWorkspaceDir, stateDir, topicID)
		if wtErr != nil {
			return plugins.OrchestrationCreateResponse{}, wtErr
		}
		cleanupWorktree = wtCleanup
		effectiveWorkspaceDir = wtDir
	} else if effectiveCoder != "" && effectiveWorkspaceDir == "" {
		dir, _, dirErr := r.resolveDirectCoderWorkspaceDir(generation, "", "")
		if dirErr != nil {
			return plugins.OrchestrationCreateResponse{}, dirErr
		}
		effectiveWorkspaceDir = dir
	}

	createOpts := daemonruntime.TopicCreateOptions{
		ID:              topicID,
		Title:           title,
		TitleCustomized: true,
		StartedFrom:     originTopicID,
		ModelProfile:    effectiveProfile,
		Plugins:         attachedPlugins,
		RoleSetID:       resolvedRole.SetID,
		Role:            resolvedRole.AvatarRole,
	}
	if effectiveCoder != "" {
		createOpts.Coder = &daemonruntime.TopicCoder{
			Backend:         effectiveCoder,
			WorkspaceDir:    effectiveWorkspaceDir,
			BypassApprovals: consoleDefaultCoderBypassApprovals(generation.reader, effectiveCoder),
			RoleGiven:       resolvedRole.AvatarRole != nil,
		}
	}

	topic, err := r.store.CreateTopicWithOptions(createOpts)
	if err != nil {
		if cleanupWorktree != nil {
			cleanupWorktree()
		}
		return plugins.OrchestrationCreateResponse{}, err
	}

	// Persist effectiveWorkspaceDir on the topic at creation for both initial-task and taskless
	// creates (including workspace derived from origin_session), so the workspace_dir returned at
	// create is always the workspace stored on the topic and used by subsequent send/status calls.
	if effectiveCoder == "" && effectiveWorkspaceDir != "" {
		if wsStore := r.currentWorkspaceStore(); wsStore != nil {
			if _, _, wsErr := wsStore.Set(buildConsoleConversationKey(topic.ID), workspace.Attachment{WorkspaceDir: effectiveWorkspaceDir}); wsErr != nil {
				_, _ = r.deleteTopic(topic.ID)
				if cleanupWorktree != nil {
					cleanupWorktree()
				}
				return plugins.OrchestrationCreateResponse{}, wsErr
			}
		}
		r.recordWorkspaceUse(effectiveWorkspaceDir)
	} else if effectiveCoder != "" && effectiveWorkspaceDir != "" {
		r.recordWorkspaceUse(effectiveWorkspaceDir)
	}

	out := plugins.OrchestrationCreateResponse{
		TopicID:      topic.ID,
		SessionID:    buildConsoleConversationKey(topic.ID),
		WorkspaceDir: effectiveWorkspaceDir,
	}

	taskText := strings.TrimSpace(req.Task)
	if taskText == "" {
		return out, nil
	}

	trigger := daemonruntime.TaskTrigger{
		Source: "plugin",
		Event:  consolePluginOrchestrationTriggerEvent,
		Ref:    "plugin:" + plugin.Name,
	}

	r.orchestrationMu.Lock()
	generation.acquire()
	submitResp, submitErr := r.submitTaskWithGeneration(ctx, generation, daemonruntime.SubmitTaskRequest{
		Task:         taskText,
		LLMProfile:   effectiveProfile,
		TopicID:      topic.ID,
		WorkspaceDir: effectiveWorkspaceDir,
		Trigger:      &trigger,
	})
	r.orchestrationMu.Unlock()
	if submitErr != nil {
		_, _ = r.deleteTopic(topic.ID)
		if cleanupWorktree != nil {
			cleanupWorktree()
		}
		return plugins.OrchestrationCreateResponse{}, submitErr
	}
	out.TaskID = submitResp.ID
	return out, nil
}

// SendMessage implements plugins.Orchestrator (POST /plugins/orchestration/send) with atomic
// idle-doorbell check-and-submit under orchestrationMu.
func (r *consoleLocalRuntime) SendMessage(ctx context.Context, req plugins.OrchestrationSendRequest) (plugins.OrchestrationSendResponse, error) {
	if r == nil || r.store == nil {
		return plugins.OrchestrationSendResponse{}, fmt.Errorf("console runtime is not initialized")
	}
	generation, err := r.captureGeneration()
	if err != nil {
		return plugins.OrchestrationSendResponse{}, err
	}
	defer generation.release()

	plugin, err := r.checkOrchestrationPlugin(generation, req.Plugin)
	if err != nil {
		return plugins.OrchestrationSendResponse{}, err
	}

	topicID, sessionID, ok := parseOrchestrationSessionID(req.SessionID)
	if !ok {
		return plugins.OrchestrationSendResponse{}, daemonruntime.BadRequest(fmt.Sprintf("invalid session_id %q: expected console:<topic_id>", req.SessionID))
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return plugins.OrchestrationSendResponse{}, daemonruntime.BadRequest("text is required")
	}
	if req.OnlyIfIdleMS < 0 {
		return plugins.OrchestrationSendResponse{}, daemonruntime.BadRequest("only_if_idle_ms must not be negative")
	}

	r.orchestrationMu.Lock()
	defer r.orchestrationMu.Unlock()

	if daemonruntime.IsSoloTopicID(topicID) {
		r.ensureSoloTopic()
	}
	topic, exists := r.store.GetTopic(topicID)
	if !exists || topic == nil || topic.DeletedAt != nil {
		return plugins.OrchestrationSendResponse{}, daemonruntime.ErrTopicNotFound
	}

	if req.OnlyIfIdleMS > 0 {
		state, _, _ := r.topicExecutionState(ctx, generation, topicID)
		switch state {
		case "waiting":
			return plugins.OrchestrationSendResponse{
				Delivered: false,
				Reason:    "waiting",
				State:     "waiting",
			}, nil
		case "running":
			return plugins.OrchestrationSendResponse{
				Delivered: false,
				Reason:    "running",
				State:     "running",
			}, nil
		}
		if settledAt, hasSettled := r.topicSettledAt(topicID); hasSettled {
			window := time.Duration(req.OnlyIfIdleMS) * time.Millisecond
			if r.nowOrchestration().Sub(settledAt) < window {
				return plugins.OrchestrationSendResponse{
					Delivered: false,
					Reason:    "settling",
					State:     state,
				}, nil
			}
		}
	}

	trigger := daemonruntime.TaskTrigger{
		Source: "plugin",
		Event:  consolePluginOrchestrationTriggerEvent,
		Ref:    "plugin:" + plugin.Name,
	}
	generation.acquire()
	submitResp, submitErr := r.submitTaskWithGeneration(ctx, generation, daemonruntime.SubmitTaskRequest{
		Task:    text,
		TopicID: topicID,
		Trigger: &trigger,
	})
	if submitErr != nil {
		return plugins.OrchestrationSendResponse{}, submitErr
	}
	return plugins.OrchestrationSendResponse{
		Delivered: true,
		TaskID:    submitResp.ID,
		SessionID: sessionID,
	}, nil
}

// topicExecutionState classifies a topic's live execution state ("idle" | "running" | "waiting" |
// "done" | "error"), along with waiting_kind ("approval" | "question") and unredacted ask_summary
// when waiting.
func (r *consoleLocalRuntime) topicExecutionState(ctx context.Context, generation *consoleLocalRuntimeGeneration, topicID string) (state, waitingKind, askSummary string) {
	if r == nil || r.store == nil {
		return "idle", "", ""
	}
	// 1. Check pending guard approvals first.
	pendingTasks := r.store.List(daemonruntime.TaskListOptions{
		TopicID: topicID,
		Status:  daemonruntime.TaskPending,
		Limit:   5,
	})
	if len(pendingTasks) > 0 {
		summary := ""
		if approvalID := strings.TrimSpace(pendingTasks[0].ApprovalRequestID); approvalID != "" {
			if info, found, err := r.getApproval(ctx, approvalID); err == nil && found {
				summary = strings.TrimSpace(info.ActionSummaryRedacted)
				if summary == "" {
					summary = strings.TrimSpace(info.ToolName)
				}
			}
		}
		return "waiting", "approval", summary
	}

	// 2. Check running tasks for open elevations (approval) or open user questions (question).
	runningTasks := r.store.List(daemonruntime.TaskListOptions{
		TopicID: topicID,
		Status:  daemonruntime.TaskRunning,
		Limit:   5,
	})
	for _, task := range runningTasks {
		if cmd, ok := r.openElevationCommand(task.ID); ok {
			summary := "elevated command"
			if cmd != "" {
				summary = "sudo: " + cmd
			}
			return "waiting", "approval", summary
		}
		if r.runControl != nil && r.runControl.AwaitingAnswer("console", task.ID) {
			return "waiting", "question", r.openQuestionSummary(task.ID)
		}
	}
	if len(runningTasks) > 0 {
		return "running", "", ""
	}

	// 3. Check queued tasks or active steerable lease.
	queuedTasks := r.store.List(daemonruntime.TaskListOptions{
		TopicID: topicID,
		Status:  daemonruntime.TaskQueued,
		Limit:   1,
	})
	if len(queuedTasks) > 0 {
		return "running", "", ""
	}
	if r.runControl != nil && r.runControl.Steerable("console", buildConsoleConversationKey(topicID)) {
		return "running", "", ""
	}

	// 4. Inspect latest non-synthetic task.
	for _, task := range r.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Limit: 20}) {
		if isSyntheticSoloRecordTask(task.ID) {
			continue
		}
		switch task.Status {
		case daemonruntime.TaskDone:
			return "done", "", ""
		case daemonruntime.TaskFailed:
			return "error", "", ""
		case daemonruntime.TaskCanceled:
			return "idle", "", ""
		case daemonruntime.TaskQueued, daemonruntime.TaskRunning:
			return "running", "", ""
		case daemonruntime.TaskPending:
			return "waiting", "approval", ""
		}
	}
	_ = generation
	return "idle", "", ""
}

func (r *consoleLocalRuntime) openElevationCommand(taskID string) (string, bool) {
	if r == nil {
		return "", false
	}
	if r.elevations != nil {
		r.elevations.mu.Lock()
		for _, pending := range r.elevations.open {
			if pending != nil && pending.taskID == taskID {
				cmd := strings.TrimSpace(pending.command)
				r.elevations.mu.Unlock()
				return cmd, true
			}
		}
		r.elevations.mu.Unlock()
	}
	if live := r.liveTaskResult(taskID); len(live) > 0 {
		if cards, ok := live["elevations"].([]consoleElevation); ok {
			for i := len(cards) - 1; i >= 0; i-- {
				if cards[i].Status == consoleElevationOpen {
					return strings.TrimSpace(cards[i].Command), true
				}
			}
		}
	}
	return "", false
}

func (r *consoleLocalRuntime) openQuestionSummary(taskID string) string {
	live := r.liveTaskResult(taskID)
	if len(live) == 0 {
		return ""
	}
	questions, ok := live["questions"].([]consoleQuestion)
	if !ok {
		return ""
	}
	for i := len(questions) - 1; i >= 0; i-- {
		if questions[i].Status == consoleQuestionOpen {
			return strings.TrimSpace(questions[i].Text)
		}
	}
	return ""
}

// buildOrchestrationSecretReplacer gathers known runtime and plugin secrets so outbound status and
// transcript excerpts never leak configured credentials even when guard.enabled is false.
func (r *consoleLocalRuntime) buildOrchestrationSecretReplacer(ctx context.Context, generation *consoleLocalRuntimeGeneration) *strings.Replacer {
	seen := map[string]bool{}
	var secrets []string
	addSecret := func(s string) {
		s = strings.TrimSpace(s)
		if len(s) < 4 || seen[s] {
			return
		}
		seen[s] = true
		secrets = append(secrets, s)
	}
	if r != nil {
		addSecret(r.currentAuthToken())
	}
	stateDir := ""
	if generation != nil {
		stateDir = strings.TrimSpace(generation.paths.StateDir)
		addSecret(generation.llmValues.APIKey)
		addSecret(generation.llmValues.CloudflareAPIToken)
		for _, prof := range generation.llmValues.Profiles {
			addSecret(prof.APIKey)
		}
		if generation.reader != nil {
			addSecret(generation.reader.GetString("llm.api_key"))
			addSecret(generation.reader.GetString("console.password"))
		}
	}
	if stateDir == "" && r != nil {
		stateDir = strings.TrimSpace(r.runtimePaths.StateDir)
	}
	if stateDir != "" {
		store := plugins.NewStore(stateDir)
		if records, err := store.List(); err == nil {
			for _, rec := range records {
				if p, loadErr := store.Load(rec); loadErr == nil && len(p.Config) > 0 {
					if _, plugSecrets, _, cfgErr := store.ResolveRuntimeConfig(ctx, p); cfgErr == nil {
						for _, sec := range plugSecrets {
							addSecret(sec)
						}
					}
				}
			}
		}
	}
	if len(secrets) == 0 {
		return nil
	}
	sort.Slice(secrets, func(i, j int) bool {
		if len(secrets[i]) != len(secrets[j]) {
			return len(secrets[i]) > len(secrets[j])
		}
		return secrets[i] < secrets[j]
	})
	pairs := make([]string, 0, len(secrets)*2)
	for _, sec := range secrets {
		pairs = append(pairs, sec, "[REDACTED]")
	}
	return strings.NewReplacer(pairs...)
}

func (r *consoleLocalRuntime) sanitizeOrchestrationText(text string, generation *consoleLocalRuntimeGeneration, replacer *strings.Replacer, maxRunes int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if replacer != nil {
		text = replacer.Replace(text)
	}
	if outputGuard := approvalGuardForGeneration(generation); outputGuard != nil && outputGuard.Enabled() {
		text, _ = outputGuard.RedactString(text)
	}
	if defaultOrchestrationRedactor != nil {
		text, _ = defaultOrchestrationRedactor.RedactString(text)
	}
	if maxRunes > 0 && utf8.RuneCountInString(text) > maxRunes {
		runes := []rune(text)
		text = string(runes[:maxRunes])
	}
	return text
}

func (r *consoleLocalRuntime) latestTopicReply(topicID string) string {
	if r == nil || r.store == nil {
		return ""
	}
	var (
		latestReply string
		latestAt    time.Time
		hasLatest   bool
	)
	for _, task := range r.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Limit: 50}) {
		if isSyntheticSoloRecordTask(task.ID) || strings.TrimSpace(task.SteerTargetTaskID) != "" {
			continue
		}
		outbound, ok := chathistory.TaskOutbound(task)
		if !ok {
			continue
		}
		reply := strings.TrimSpace(outbound.Text)
		if reply == "" {
			continue
		}
		if !hasLatest || outbound.SentAt.After(latestAt) {
			latestReply = reply
			latestAt = outbound.SentAt
			hasLatest = true
		}
	}
	return latestReply
}

func (r *consoleLocalRuntime) loadTopicUsageByTopics(ctx context.Context, generation *consoleLocalRuntimeGeneration, topicIDs []string) map[string]*plugins.OrchestrationUsage {
	if r == nil || r.store == nil || len(topicIDs) == 0 {
		return nil
	}
	usageDBPath := ""
	if generation != nil {
		usageDBPath = strings.TrimSpace(generation.paths.UsageDBPath)
	}
	if usageDBPath == "" {
		usageDBPath = strings.TrimSpace(r.runtimePaths.UsageDBPath)
	}
	if usageDBPath == "" {
		return nil
	}
	if _, err := os.Stat(usageDBPath); err != nil {
		return nil
	}

	const usageTaskPageSize = 200
	taskIDsByTopic := make(map[string][]string, len(topicIDs))
	var allRunIDs []string
	for _, topicID := range topicIDs {
		cursor := ""
		for {
			tasks := r.store.List(daemonruntime.TaskListOptions{
				TopicID: topicID,
				Limit:   usageTaskPageSize,
				Cursor:  cursor,
			})
			for _, task := range tasks {
				if isSyntheticSoloRecordTask(task.ID) {
					continue
				}
				id := strings.TrimSpace(task.ID)
				if id == "" {
					continue
				}
				taskIDsByTopic[topicID] = append(taskIDsByTopic[topicID], id)
				allRunIDs = append(allRunIDs, id)
			}
			if len(tasks) < usageTaskPageSize {
				break
			}
			last := tasks[len(tasks)-1]
			next := pagination.EncodeKeysetCursor(last.CreatedAt, last.ID)
			if next == "" || next == cursor {
				break
			}
			cursor = next
		}
	}
	if len(allRunIDs) == 0 {
		return nil
	}

	store, err := llmstats.OpenUsageStore(ctx, usageDBPath, llmstats.UsageStoreOptions{Logger: r.currentLogger()})
	if err != nil {
		return nil
	}
	defer func() { _ = store.Close() }()

	byRun, err := store.TotalsByRunIDs(ctx, allRunIDs)
	if err != nil || len(byRun) == 0 {
		return nil
	}

	out := make(map[string]*plugins.OrchestrationUsage, len(topicIDs))
	for _, topicID := range topicIDs {
		var (
			requests     int64
			inputTokens  int64
			outputTokens int64
			totalTokens  int64
			costUSD      float64
		)
		for _, runID := range taskIDsByTopic[topicID] {
			tot, ok := byRun[runID]
			if !ok || tot.Requests <= 0 {
				continue
			}
			requests += tot.Requests
			inputTokens += tot.InputTokens
			outputTokens += tot.OutputTokens
			totalTokens += tot.TotalTokens
			if tot.CostCurrency == "" || strings.EqualFold(tot.CostCurrency, "USD") {
				costUSD += tot.TotalCost
			}
		}
		if requests > 0 {
			if totalTokens == 0 && (inputTokens > 0 || outputTokens > 0) {
				totalTokens = inputTokens + outputTokens
			}
			out[topicID] = &plugins.OrchestrationUsage{
				InputTokens:  int(inputTokens),
				OutputTokens: int(outputTokens),
				TotalTokens:  int(totalTokens),
				CostUSD:      costUSD,
			}
		}
	}
	return out
}

// Status implements plugins.Orchestrator (POST /plugins/orchestration/status).
func (r *consoleLocalRuntime) Status(ctx context.Context, req plugins.OrchestrationStatusRequest) (plugins.OrchestrationStatusResponse, error) {
	if r == nil || r.store == nil {
		return plugins.OrchestrationStatusResponse{}, fmt.Errorf("console runtime is not initialized")
	}
	generation, err := r.captureGeneration()
	if err != nil {
		return plugins.OrchestrationStatusResponse{}, err
	}
	defer generation.release()

	if _, err := r.checkOrchestrationPlugin(generation, req.Plugin); err != nil {
		return plugins.OrchestrationStatusResponse{}, err
	}
	if len(req.Sessions) > plugins.OrchestrationMaxStatusBatch {
		return plugins.OrchestrationStatusResponse{}, daemonruntime.BadRequest("sessions exceeds maximum batch size of 128")
	}

	defaultWorkspaceDir := ""
	if generation.reader != nil {
		defaultWorkspaceDir = strings.TrimSpace(generation.reader.GetString("workspace_dir"))
	}
	replacer := r.buildOrchestrationSecretReplacer(ctx, generation)

	type resolvedSession struct {
		key     string
		topicID string
		topic   *daemonruntime.TopicInfo
	}
	resolved := make([]resolvedSession, 0, len(req.Sessions))
	var existingTopicIDs []string
	seenTopics := map[string]bool{}

	for _, rawKey := range req.Sessions {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		topicID, _, ok := parseOrchestrationSessionID(key)
		if !ok {
			resolved = append(resolved, resolvedSession{key: rawKey})
			continue
		}
		topic, found := r.store.GetTopic(topicID)
		if !found || topic == nil || topic.DeletedAt != nil {
			resolved = append(resolved, resolvedSession{key: rawKey})
			continue
		}
		resolved = append(resolved, resolvedSession{key: rawKey, topicID: topicID, topic: topic})
		if !seenTopics[topicID] {
			seenTopics[topicID] = true
			existingTopicIDs = append(existingTopicIDs, topicID)
		}
	}

	usageByTopic := r.loadTopicUsageByTopics(ctx, generation, existingTopicIDs)
	out := make(map[string]plugins.OrchestrationSessionStatus, len(req.Sessions))

	for _, item := range resolved {
		if item.topic == nil {
			out[item.key] = plugins.OrchestrationSessionStatus{Exists: false}
			continue
		}
		state, waitingKind, askSummary := r.topicExecutionState(ctx, generation, item.topicID)
		st := plugins.OrchestrationSessionStatus{
			Exists: true,
			State:  state,
		}
		if !item.topic.UpdatedAt.IsZero() {
			st.UpdatedAt = item.topic.UpdatedAt.UTC().Format(time.RFC3339Nano)
		}
		if settledAt, ok := r.topicSettledAt(item.topicID); ok {
			st.SettledAt = settledAt.UTC().Format(time.RFC3339Nano)
		}
		if state == "waiting" {
			st.WaitingKind = waitingKind
			st.AskSummary = r.sanitizeOrchestrationText(askSummary, generation, replacer, orchestrationAskSummaryRunes)
		}
		if lastReply := r.latestTopicReply(item.topicID); lastReply != "" {
			st.LastReply = r.sanitizeOrchestrationText(lastReply, generation, replacer, orchestrationLastReplyMaxRunes)
		}
		if ws, wsErr := r.workspaceForTopic(ctx, item.topicID, defaultWorkspaceDir); wsErr == nil && strings.TrimSpace(ws.WorkspaceDir) != "" {
			st.WorkspaceDir = strings.TrimSpace(ws.WorkspaceDir)
		}
		if coder := r.topicCoderOf(item.topicID); coder != nil {
			st.Coder = coder.Backend
		}
		if usage := usageByTopic[item.topicID]; usage != nil {
			cp := *usage
			st.Usage = &cp
		}
		out[item.key] = st
	}
	return plugins.OrchestrationStatusResponse{Sessions: out}, nil
}

// ReadMessages implements plugins.Orchestrator (GET /plugins/orchestration/messages).
func (r *consoleLocalRuntime) ReadMessages(ctx context.Context, req plugins.OrchestrationReadRequest) (plugins.OrchestrationReadResponse, error) {
	if r == nil || r.store == nil {
		return plugins.OrchestrationReadResponse{}, fmt.Errorf("console runtime is not initialized")
	}
	generation, err := r.captureGeneration()
	if err != nil {
		return plugins.OrchestrationReadResponse{}, err
	}
	defer generation.release()

	if _, err := r.checkOrchestrationPlugin(generation, req.Plugin); err != nil {
		return plugins.OrchestrationReadResponse{}, err
	}

	topicID, sessionID, ok := parseOrchestrationSessionID(req.SessionID)
	if !ok {
		return plugins.OrchestrationReadResponse{}, daemonruntime.BadRequest(fmt.Sprintf("invalid session_id %q: expected console:<topic_id>", req.SessionID))
	}
	topic, exists := r.store.GetTopic(topicID)
	if !exists || topic == nil || topic.DeletedAt != nil {
		return plugins.OrchestrationReadResponse{}, daemonruntime.ErrTopicNotFound
	}

	limit := req.Limit
	if limit == 0 {
		limit = plugins.OrchestrationDefaultReadLim
	} else if limit < 0 {
		return plugins.OrchestrationReadResponse{}, daemonruntime.BadRequest("invalid limit")
	} else if limit > plugins.OrchestrationMaxReadLim {
		limit = plugins.OrchestrationMaxReadLim
	}

	replacer := r.buildOrchestrationSecretReplacer(ctx, generation)
	tasksNewestFirst := chathistory.TasksSinceClear(func(cursor string, pageLimit int) []daemonruntime.TaskInfo {
		return r.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Limit: pageLimit, Cursor: cursor})
	})

	// TasksSinceClear returns newest-first; reverse to chronological (oldest first, newest last).
	for i, j := 0, len(tasksNewestFirst)-1; i < j; i, j = i+1, j-1 {
		tasksNewestFirst[i], tasksNewestFirst[j] = tasksNewestFirst[j], tasksNewestFirst[i]
	}

	type timedMessage struct {
		sentAt time.Time
		msg    plugins.OrchestrationMessage
	}
	timed := make([]timedMessage, 0, min(len(tasksNewestFirst)*2, limit*2))
	for _, task := range tasksNewestFirst {
		if isSyntheticSoloRecordTask(task.ID) {
			continue
		}
		if inbound := chathistory.TaskInbound(task); strings.TrimSpace(inbound.Text) != "" {
			timed = append(timed, timedMessage{
				sentAt: inbound.SentAt,
				msg: plugins.OrchestrationMessage{
					Role:      "user",
					Text:      r.sanitizeOrchestrationText(inbound.Text, generation, replacer, orchestrationMessageMaxRunes),
					CreatedAt: inbound.SentAt.UTC().Format(time.RFC3339Nano),
				},
			})
		}
		if strings.TrimSpace(task.SteerTargetTaskID) == "" {
			if outbound, hasOut := chathistory.TaskOutbound(task); hasOut && strings.TrimSpace(outbound.Text) != "" {
				timed = append(timed, timedMessage{
					sentAt: outbound.SentAt,
					msg: plugins.OrchestrationMessage{
						Role:      "assistant",
						Text:      r.sanitizeOrchestrationText(outbound.Text, generation, replacer, orchestrationMessageMaxRunes),
						CreatedAt: outbound.SentAt.UTC().Format(time.RFC3339Nano),
					},
				})
			}
		}
	}
	sort.SliceStable(timed, func(left, right int) bool {
		leftAt := timed[left].sentAt
		rightAt := timed[right].sentAt
		if leftAt.Equal(rightAt) {
			return false
		}
		if leftAt.IsZero() {
			return true
		}
		if rightAt.IsZero() {
			return false
		}
		return leftAt.Before(rightAt)
	})
	if len(timed) > limit {
		timed = timed[len(timed)-limit:]
	}
	messages := make([]plugins.OrchestrationMessage, len(timed))
	for i, item := range timed {
		messages[i] = item.msg
	}
	return plugins.OrchestrationReadResponse{
		SessionID: sessionID,
		Messages:  messages,
	}, nil
}

// StopTopic implements plugins.Orchestrator (POST /plugins/orchestration/stop).
func (r *consoleLocalRuntime) StopTopic(ctx context.Context, req plugins.OrchestrationStopRequest) (plugins.OrchestrationStopResponse, error) {
	if r == nil || r.store == nil {
		return plugins.OrchestrationStopResponse{}, fmt.Errorf("console runtime is not initialized")
	}
	generation, err := r.captureGeneration()
	if err != nil {
		return plugins.OrchestrationStopResponse{}, err
	}
	defer generation.release()

	plugin, err := r.checkOrchestrationPlugin(generation, req.Plugin)
	if err != nil {
		return plugins.OrchestrationStopResponse{}, err
	}

	topicID, _, ok := parseOrchestrationSessionID(req.SessionID)
	if !ok {
		return plugins.OrchestrationStopResponse{}, daemonruntime.BadRequest(fmt.Sprintf("invalid session_id %q: expected console:<topic_id>", req.SessionID))
	}
	topic, exists := r.store.GetTopic(topicID)
	if !exists || topic == nil || topic.DeletedAt != nil {
		return plugins.OrchestrationStopResponse{}, daemonruntime.ErrTopicNotFound
	}

	stopResp, err := r.stopTask(ctx, daemonruntime.StopTaskRequest{
		TopicID: topicID,
		Reason:  "plugin:" + plugin.Name + ":stop",
	})
	if err != nil {
		return plugins.OrchestrationStopResponse{}, err
	}
	stopped := stopResp.Found

	// Also cancel any paused tool-approval tasks in the topic so waiting runs stop cleanly.
	for _, pending := range r.store.List(daemonruntime.TaskListOptions{
		TopicID: topicID,
		Status:  daemonruntime.TaskPending,
		Limit:   10,
	}) {
		if approvalID := strings.TrimSpace(pending.ApprovalRequestID); approvalID != "" {
			if _, denyErr := r.denyApproval(ctx, daemonruntime.ApprovalDecisionRequest{
				ApprovalRequestID: approvalID,
				Actor:             "plugin:" + plugin.Name,
				Note:              "stopped via plugin orchestration",
			}); denyErr == nil {
				stopped = true
			}
		}
	}

	return plugins.OrchestrationStopResponse{Stopped: stopped}, nil
}
