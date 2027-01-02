package consolecmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/outputfmt"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/userwait"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/viper"
)

const (
	consoleWorkspaceSourceCoder     = "coder"
	consoleCoderTopicWorkspaceFixed = "a direct coder topic's workspace is fixed to its session"
)

// resolveConsoleCoderCommand resolves the CLI executable and environment for a direct-coder turn.
// Tests replace it to run hermetic fake CLI binaries.
var resolveConsoleCoderCommand = func(reader *viper.Viper, backend string) (string, []string, error) {
	return shellenv.CoderEnvFromConfig(reader).Command(backend)
}

func directCoderTopicScope(topicID string) string {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return ""
	}
	return "direct_coder:" + topicID
}

func consoleDefaultCoderBypassApprovals(reader *viper.Viper, backend string) bool {
	if reader == nil {
		return false
	}
	normalized, ok := taskdomain.ValidTopicCoderBackend(backend)
	if !ok {
		return false
	}
	return reader.GetBool("tools.coder.bypass_approvals." + normalized)
}

func (r *consoleLocalRuntime) topicCoderOf(topicID string) *daemonruntime.TopicCoder {
	if r == nil || r.store == nil {
		return nil
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil
	}
	topic, ok := r.store.GetTopic(topicID)
	if !ok || topic == nil || topic.DeletedAt != nil {
		return nil
	}
	return taskdomain.CloneTopicCoder(topic.Coder)
}

func (r *consoleLocalRuntime) isDirectCoderTopic(topicID string) bool {
	return r.topicCoderOf(topicID) != nil
}

// resolveDirectCoderWorkspaceDir resolves a direct-coder topic's working directory following the
// fallback rule: explicit workspace -> attached topic workspace -> global workspace_dir -> file_state_dir.
func (r *consoleLocalRuntime) resolveDirectCoderWorkspaceDir(generation *consoleLocalRuntimeGeneration, topicID string, explicitDir string) (string, os.FileInfo, error) {
	candidates := make([]string, 0, 4)
	if dir := strings.TrimSpace(explicitDir); dir != "" {
		candidates = append(candidates, dir)
	}
	if coder := r.topicCoderOf(topicID); coder != nil && strings.TrimSpace(coder.WorkspaceDir) != "" {
		candidates = append(candidates, strings.TrimSpace(coder.WorkspaceDir))
	}
	if wsStore := r.currentWorkspaceStore(); wsStore != nil && strings.TrimSpace(topicID) != "" {
		if dir, err := workspace.LookupWorkspaceDir(wsStore, buildConsoleConversationKey(topicID)); err == nil && strings.TrimSpace(dir) != "" {
			candidates = append(candidates, strings.TrimSpace(dir))
		}
	}
	if generation != nil && generation.reader != nil {
		if dir := strings.TrimSpace(generation.reader.GetString("workspace_dir")); dir != "" {
			candidates = append(candidates, dir)
		}
	}
	stateDir := ""
	if generation != nil {
		stateDir = strings.TrimSpace(generation.paths.StateDir)
	}
	if stateDir == "" && r != nil {
		stateDir = strings.TrimSpace(r.runtimePaths.StateDir)
	}
	if stateDir != "" {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			return "", nil, fmt.Errorf("prepare file_state_dir for coder topic: %w", err)
		}
		candidates = append(candidates, stateDir)
	}

	for _, candidate := range candidates {
		validated, err := workspace.ValidateDir(candidate, nil)
		if err != nil {
			if strings.TrimSpace(explicitDir) != "" && candidate == strings.TrimSpace(explicitDir) {
				return "", nil, daemonruntime.BadRequest(strings.TrimSpace(err.Error()))
			}
			continue
		}
		resolved, err := filepath.EvalSymlinks(validated)
		if err != nil {
			resolved = validated
		}
		info, err := os.Stat(resolved)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			continue
		}
		return resolved, info, nil
	}
	return "", nil, daemonruntime.BadRequest("no working directory is available for direct coder topic")
}

func (r *consoleLocalRuntime) updateTopicCoder(topicID string, req daemonruntime.UpdateTopicCoderRequest) (daemonruntime.TopicInfo, error) {
	if r == nil || r.store == nil {
		return daemonruntime.TopicInfo{}, fmt.Errorf("console runtime is not initialized")
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return daemonruntime.TopicInfo{}, daemonruntime.BadRequest("topic_id is required")
	}
	topic, ok := r.store.GetTopic(topicID)
	if !ok || topic == nil || topic.DeletedAt != nil {
		return daemonruntime.TopicInfo{}, daemonruntime.ErrTopicNotFound
	}
	if topic.Coder == nil {
		return daemonruntime.TopicInfo{}, daemonruntime.BadRequest("topic is not a direct coder topic")
	}
	next := *topic.Coder
	bypassChanged := false
	if req.BypassApprovals != nil && *req.BypassApprovals != next.BypassApprovals {
		next.BypassApprovals = *req.BypassApprovals
		bypassChanged = true
	}
	if req.ResetSession || bypassChanged {
		if r.topicHasUnfinishedTasks(topicID) {
			return daemonruntime.TopicInfo{}, daemonruntime.ErrTopicRunning
		}
	}
	if req.ResetSession {
		next.SessionID = ""
	}
	updated, err := r.store.UpdateTopicCoder(topicID, func(c *daemonruntime.TopicCoder) error {
		c.BypassApprovals = next.BypassApprovals
		if req.ResetSession {
			c.SessionID = ""
		}
		return nil
	})
	if err != nil {
		return daemonruntime.TopicInfo{}, err
	}
	if req.ResetSession || bypassChanged {
		r.coderSessions.Reset(directCoderTopicScope(topicID))
	}
	return updated, nil
}

func (r *consoleLocalRuntime) topicHasUnfinishedTasks(topicID string) bool {
	if r == nil || r.store == nil {
		return false
	}
	if r.runControl != nil && r.runControl.Steerable("console", buildConsoleConversationKey(topicID)) {
		return true
	}
	for _, status := range []daemonruntime.TaskStatus{daemonruntime.TaskQueued, daemonruntime.TaskRunning, daemonruntime.TaskPending} {
		if len(r.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Status: status, Limit: 1})) > 0 {
			return true
		}
	}
	return false
}

func newDirectCoderQuestionID() string {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("q_%d", time.Now().UnixNano())
	}
	return "q_" + hex.EncodeToString(raw[:])
}

func directCoderAskDedupKey(ctx context.Context, q codersessions.Question) string {
	if id := codersessions.AskIDFromContext(ctx); id != "" {
		return "id:" + id
	}
	var b strings.Builder
	if q.ChoicesOnly {
		b.WriteString("q:1\x00")
	} else {
		b.WriteString("q:0\x00")
	}
	b.WriteString(strings.TrimSpace(q.Text))
	for _, opt := range q.Options {
		b.WriteByte('\x00')
		b.WriteString(strings.TrimSpace(opt))
	}
	return b.String()
}

func formatDirectCoderPromptWithFiles(prompt string, references []daemonruntime.FileReference, workspaceDir string, fileCacheDir string) (string, error) {
	prompt = strings.TrimSpace(prompt)
	if len(references) == 0 {
		return prompt, nil
	}
	lines := make([]string, 0, len(references))
	for index, reference := range references {
		rootDir := ""
		switch strings.TrimSpace(reference.DirName) {
		case "workspace_dir":
			rootDir = strings.TrimSpace(workspaceDir)
		case "file_cache_dir":
			rootDir = strings.TrimSpace(fileCacheDir)
		default:
			return "", fmt.Errorf("file_references[%d]: invalid dir_name", index)
		}
		resolvedPath, err := daemonruntime.ResolveFileReferencePath(rootDir, reference.Path)
		if err != nil {
			return "", fmt.Errorf("resolve file_references[%d]: %w", index, err)
		}
		lines = append(lines, "- "+resolvedPath)
	}
	if len(lines) == 0 {
		return prompt, nil
	}
	attached := "Attached local files:\n" + strings.Join(lines, "\n")
	if prompt == "" {
		return attached, nil
	}
	return prompt + "\n\n" + attached, nil
}

func parseCoderToolInputArgs(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil && len(parsed) > 0 {
		return parsed
	}
	return map[string]any{"input": raw}
}

func (r *consoleLocalRuntime) runDirectCoderTask(
	ctx context.Context,
	job consoleLocalTaskJob,
	coder daemonruntime.TopicCoder,
	replySink *consoleReplySink,
	onStream llm.StreamHandler,
	askUser taskruntime.AskUserFunc,
	planStepUpdate func(*agent.Context, agent.PlanStepUpdate),
) (*agent.Final, *agent.Context, error) {
	if r == nil {
		return nil, nil, fmt.Errorf("console runtime is not initialized")
	}
	if job.Generation == nil {
		return nil, nil, fmt.Errorf("console task generation is not initialized")
	}
	generation := job.Generation
	backend, validBackend := taskdomain.ValidTopicCoderBackend(coder.Backend)
	if !validBackend {
		return nil, nil, fmt.Errorf("unsupported coder backend %q", coder.Backend)
	}

	taskText := strings.TrimSpace(job.Task)
	op := job.operation()
	if op.Kind == chatcommands.Clear {
		r.coderSessions.Reset(directCoderTopicScope(job.TopicID))
		if current := r.topicCoderOf(job.TopicID); current != nil && current.SessionID != "" {
			if _, err := r.store.UpdateTopicCoder(job.TopicID, func(c *daemonruntime.TopicCoder) error {
				c.SessionID = ""
				return nil
			}); err != nil && generation.logger != nil {
				generation.logger.Warn("console_coder_topic_clear_session_failed", "topic_id", job.TopicID, "error", err.Error())
			}
		}
		if _, err := r.store.ClearTopicTasks(job.TaskID); err != nil {
			return nil, nil, err
		}
		r.clearTopicRecaps(job.TopicID)
		return &agent.Final{Output: "Session reset."}, nil, nil
	}
	if op.Kind == chatcommands.Think {
		taskText = op.Input
	}
	if taskText == "" && len(job.FileReferences) == 0 {
		return nil, nil, fmt.Errorf("empty console task")
	}

	cwd, cwdInfo, err := r.resolveDirectCoderWorkspaceDir(generation, job.TopicID, coder.WorkspaceDir)
	if err != nil {
		return nil, nil, err
	}
	r.recordWorkspaceUse(cwd)
	if coder.WorkspaceDir != cwd {
		coder.WorkspaceDir = cwd
		if updated, updateErr := r.store.UpdateTopicCoder(job.TopicID, func(c *daemonruntime.TopicCoder) error {
			c.WorkspaceDir = cwd
			return nil
		}); updateErr == nil && updated.Coder != nil {
			coder = *updated.Coder
		}
	}

	fileCacheDir := consoleFileCacheDir(generation.reader)
	validatedFileReferences, err := validateConsoleFileReferences(job.FileReferences, cwd, fileCacheDir)
	if err != nil {
		return nil, nil, err
	}
	if taskText == "" && len(validatedFileReferences) == 0 {
		return nil, nil, fmt.Errorf("empty console task")
	}
	// The role's prompt goes in after /clear and /think are handled, so they still work in a role's
	// thread, and before the attached files, which stay at the end of what the CLI reads. The task
	// kept in the topic's history is the person's own text.
	prompt, err := formatDirectCoderPromptWithFiles(r.directCoderRoleTask(generation, job.TopicID, coder, taskText), validatedFileReferences, cwd, fileCacheDir)
	if err != nil {
		return nil, nil, err
	}

	command, env, err := resolveConsoleCoderCommand(generation.reader, backend)
	if err != nil {
		return nil, nil, err
	}

	ctx = llmstats.WithRunID(ctx, job.TaskID)
	ctx, procs := proctrack.Default.Begin(ctx)
	defer procs.End(false)
	proctrack.Attach(ctx, job.TaskID)

	eventSink, _ := agent.EventSinkFromContext(ctx)
	scope := directCoderTopicScope(job.TopicID)
	canAsk := askUser != nil

	var pluginRun *plugins.Run
	if stateDir := strings.TrimSpace(generation.paths.StateDir); stateDir != "" && strings.TrimSpace(generation.paths.PluginsDir) != "" {
		sessionKey := buildConsoleConversationKey(job.TopicID)
		pluginRun = plugins.For(stateDir).Begin(generation.logger, sessionKey, cwd)
		if pluginRun != nil {
			pluginRun.SetSessionID(sessionKey)
			pluginRun.SetAudience(plugins.Audience{Kind: "owner"})
		}
	}

	var (
		streamMu         sync.Mutex
		streamedText     strings.Builder
		lastSnapshotAt   time.Time
		agentCtx         = &agent.Context{}
		toolSeq          int
		backendSessionID = strings.TrimSpace(coder.SessionID)
		usageRun         coderusage.Run
		usageQuota       *coderusage.Quota
		turnRan          bool
	)

	persistSessionID := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		streamMu.Lock()
		changed := id != backendSessionID
		backendSessionID = id
		streamMu.Unlock()
		if !changed {
			return
		}
		current := r.topicCoderOf(job.TopicID)
		if current == nil || current.SessionID == id {
			return
		}
		if _, updateErr := r.store.UpdateTopicCoder(job.TopicID, func(c *daemonruntime.TopicCoder) error {
			c.SessionID = id
			return nil
		}); updateErr != nil && generation.logger != nil {
			generation.logger.Warn("console_coder_topic_session_persist_failed", "topic_id", job.TopicID, "error", updateErr.Error())
		}
	}

	usageWriter := &directCoderUsageWriter{
		path:   generation.paths.UsageDBPath,
		logger: generation.logger,
	}
	defer usageWriter.close()

	sessReq := codersessions.Request{
		Backend:         backend,
		Command:         command,
		Env:             env,
		CWD:             cwd,
		CWDInfo:         cwdInfo,
		Task:            prompt,
		SessionID:       backendSessionID,
		BypassApprovals: !canAsk || coder.BypassApprovals,
		CanAsk:          canAsk,
		Process: func(pid int) {
			proctrack.AddRoot(ctx, proctrack.Root{PID: pid, Kind: proctrack.KindCoder, Program: backend})
		},
		Session: persistSessionID,
		Quota: func(quota coderusage.Quota) {
			usageWriter.saveQuota(ctx, quota)
		},
		Report: func(run coderusage.Run, quota *coderusage.Quota) {
			turnRan = true
			usageRun = run
			usageQuota = quota
		},
		Stream: func(ev codersessions.Event) {
			switch ev.Kind {
			case codersessions.EventTextDelta:
				if ev.Text == "" {
					return
				}
				if ev.Subagent {
					if eventSink != nil && strings.TrimSpace(ev.ParentToolUseID) != "" {
						eventSink.HandleEvent(ctx, agent.Event{
							Kind:       agent.EventKindToolOutput,
							RunID:      job.TaskID,
							ActivityID: strings.TrimSpace(ev.ParentToolUseID),
							Stream:     backend,
							Text:       ev.Text,
							Status:     "running",
						})
					}
					return
				}
				now := time.Now()
				var snapshot string
				var send bool
				streamMu.Lock()
				streamedText.WriteString(ev.Text)
				if replySink != nil && (lastSnapshotAt.IsZero() || now.Sub(lastSnapshotAt) >= consoleReplySnapshotInterval) {
					snapshot = streamedText.String()
					lastSnapshotAt = now
					send = true
				}
				streamMu.Unlock()
				if send {
					_ = replySink.Update(ctx, snapshot)
				}
			case codersessions.EventThinkingDelta:
				if ev.Text == "" || ev.Subagent || onStream == nil {
					return
				}
				_ = onStream(llm.StreamEvent{
					ReasoningDelta: &llm.ReasoningDelta{
						Delta: ev.Text,
						Type:  llm.ReasoningDeltaThinking,
					},
				})
			case codersessions.EventToolCall:
				if eventSink == nil {
					return
				}
				activityID := strings.TrimSpace(ev.ID)
				if activityID == "" {
					streamMu.Lock()
					toolSeq++
					activityID = fmt.Sprintf("coder_tool_%d", toolSeq)
					streamMu.Unlock()
				}
				toolName := strings.TrimSpace(ev.Name)
				if toolName == "" {
					toolName = backend
				}
				eventSink.HandleEvent(ctx, agent.Event{
					Kind:             agent.EventKindToolStart,
					RunID:            job.TaskID,
					ActivityID:       activityID,
					ParentActivityID: strings.TrimSpace(ev.ParentToolUseID),
					ToolName:         toolName,
					Summary:          strings.TrimSpace(ev.Title),
					Status:           "running",
					Args:             parseCoderToolInputArgs(ev.Input),
				})
			case codersessions.EventToolResult:
				if eventSink == nil {
					return
				}
				activityID := strings.TrimSpace(ev.ID)
				toolName := strings.TrimSpace(ev.Name)
				if toolName == "" {
					toolName = backend
				}
				status := "done"
				errText := ""
				if ev.IsError {
					status = "error"
					errText = strings.TrimSpace(ev.Output)
				}
				eventSink.HandleEvent(ctx, agent.Event{
					Kind:             agent.EventKindToolDone,
					RunID:            job.TaskID,
					ActivityID:       activityID,
					ParentActivityID: strings.TrimSpace(ev.ParentToolUseID),
					ToolName:         toolName,
					Summary:          strings.TrimSpace(ev.Title),
					Status:           status,
					Text:             ev.Output,
					Error:            errText,
				})
			case codersessions.EventPlan:
				steps := make([]agent.PlanStep, 0, len(ev.Plan))
				for _, item := range ev.Plan {
					step := strings.TrimSpace(item.Step)
					if step == "" {
						continue
					}
					steps = append(steps, agent.PlanStep{
						Step:   step,
						Status: strings.TrimSpace(item.Status),
					})
				}
				streamMu.Lock()
				agentCtx.Plan = &agent.Plan{Steps: steps}
				planCopy := &agent.Context{Plan: &agent.Plan{Steps: append([]agent.PlanStep(nil), steps...)}}
				streamMu.Unlock()
				if planStepUpdate != nil {
					planStepUpdate(planCopy, agent.PlanStepUpdate{})
				}
			}
		},
	}

	if canAsk {
		var seenQuestions sync.Map
		sessReq.Ask = func(askCtx context.Context, q codersessions.Question) (codersessions.Answer, error) {
			waitCtx := askCtx
			if userwait.TrackerFromContext(waitCtx) == nil {
				waitCtx = ctx
			}
			defer userwait.Begin(waitCtx)()
			question := taskruntime.UserQuestion{
				ID:          newDirectCoderQuestionID(),
				Text:        q.Text,
				ChoicesOnly: q.ChoicesOnly,
			}
			for _, option := range q.Options {
				question.Options = append(question.Options, taskruntime.UserQuestionOption{Label: option})
			}
			if pluginRun.HasTurnEnd() {
				dedupKey := directCoderAskDedupKey(askCtx, q)
				if _, loaded := seenQuestions.LoadOrStore(dedupKey, true); !loaded {
					askSummary := plugins.RedactTurnText(approvalGuardForGeneration(generation), q.Text)
					waitingKind := taskruntime.ClassifyQuestionWaitingKind(q.ChoicesOnly, q.Options)
					go pluginRun.TurnEndWith(context.WithoutCancel(askCtx), taskText, nil, "", plugins.TurnEndEvent{
						Outcome:     plugins.TurnOutcomeWaiting,
						RunSource:   plugins.RunSourceChat,
						Engine:      plugins.TurnEngineCoder,
						Coder:       backend,
						WaitingKind: waitingKind,
						AskSummary:  askSummary,
					})
				}
			}
			ans, askErr := askUser(askCtx, question)
			return codersessions.Answer{Option: ans.Option, Text: ans.Text}, askErr
		}
	}

	output, runErr := r.coderSessions.Run(ctx, scope, sessReq)
	if resolvedID := r.coderSessions.SessionID(scope, backend); resolvedID != "" {
		persistSessionID(resolvedID)
	}
	usageRun.Backend = backend
	if turnRan && !r.coderSessions.IsClosed() && usageQuota == nil && !usageRun.NotSignedIn &&
		ctx.Err() == nil && !errors.Is(runErr, context.Canceled) &&
		!errors.Is(runErr, context.DeadlineExceeded) && !errors.Is(runErr, codersessions.ErrScopeBusy) {
		switch backend {
		case coderusage.BackendAgy:
			if read, quotaErr := coderusage.ReadAgyQuota(context.WithoutCancel(ctx), command, env); quotaErr == nil {
				usageQuota = &read
			}
		case coderusage.BackendCopilot:
			if read, quotaErr := coderusage.ReadCopilotQuota(context.WithoutCancel(ctx), command, env); quotaErr == nil {
				usageQuota = &read
			}
		case coderusage.BackendMuse:
			// No quota is read after a Muse Code run: its allowance is not read
			// (coderusage.ReadMuseQuota says why), so there is nothing to ask for.
		}
	}
	usageWriter.recordTurn(ctx, usageRun, usageQuota)

	var turnUsage *plugins.Usage
	if !usageRun.Empty() {
		totals := usageRun.Total()
		turnUsage = &plugins.Usage{
			InputTokens:  totals.InputTokens,
			OutputTokens: totals.OutputTokens,
			TotalTokens:  totals.InputTokens + totals.OutputTokens,
			CostUSD:      usageRun.Cost(),
		}
	}

	if runErr != nil {
		if pluginRun.HasTurnEnd() {
			outcome := plugins.TurnOutcomeError
			errSummary := ""
			if taskdomain.EndedByCancellation(ctx, runErr) {
				outcome = plugins.TurnOutcomeCancelled
			} else {
				errSummary = strings.TrimSpace(outputfmt.FormatErrorForDisplay(runErr))
				if errSummary == "" {
					errSummary = strings.TrimSpace(runErr.Error())
				}
				errSummary = plugins.RedactTurnText(approvalGuardForGeneration(generation), errSummary)
			}
			go pluginRun.TurnEndWith(context.WithoutCancel(ctx), taskText, nil, "", plugins.TurnEndEvent{
				Outcome:   outcome,
				RunSource: plugins.RunSourceChat,
				Engine:    plugins.TurnEngineCoder,
				Coder:     backend,
				Error:     errSummary,
				Usage:     turnUsage,
			})
		}
		return nil, agentCtx, runErr
	}

	streamMu.Lock()
	finalText := strings.TrimSpace(streamedText.String())
	finalPlan := agentCtx.Plan
	streamMu.Unlock()
	if finalText == "" {
		finalText = strings.TrimSpace(output)
	}
	if outputGuard := approvalGuardForGeneration(generation); outputGuard != nil && outputGuard.Enabled() {
		finalText, _ = outputGuard.RedactString(finalText)
	}
	final := &agent.Final{
		Output: finalText,
		Plan:   finalPlan,
	}
	if reply := outputfmt.FormatFinalOutput(final); reply != "" && pluginRun.HasTurnEnd() {
		go pluginRun.TurnEndWith(context.WithoutCancel(ctx), taskText, nil, reply, plugins.TurnEndEvent{
			Outcome:   plugins.TurnOutcomeDone,
			RunSource: plugins.RunSourceChat,
			Engine:    plugins.TurnEngineCoder,
			Coder:     backend,
			Usage:     turnUsage,
		})
	}
	return final, agentCtx, nil
}

type directCoderUsageWriter struct {
	path   string
	logger *slog.Logger
	mu     sync.Mutex
	rec    *coderusage.Recorder
	closed bool
}

func (w *directCoderUsageWriter) saveQuota(ctx context.Context, quota coderusage.Quota) {
	if w == nil || strings.TrimSpace(w.path) == "" || strings.TrimSpace(quota.Backend) == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		recordDirectCoderUsage(ctx, w.path, w.logger, coderusage.Run{}, &quota)
		return
	}
	if w.rec == nil {
		w.rec = coderusage.NewRecorder(w.path, w.logger)
	}
	if w.rec != nil {
		w.rec.SaveQuota(ctx, quota)
	}
}

func (w *directCoderUsageWriter) recordTurn(ctx context.Context, run coderusage.Run, quota *coderusage.Quota) {
	if w == nil || strings.TrimSpace(w.path) == "" || (run.Empty() && quota == nil) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		recordDirectCoderUsage(ctx, w.path, w.logger, run, quota)
		return
	}
	if w.rec == nil {
		w.rec = coderusage.NewRecorder(w.path, w.logger)
	}
	if w.rec == nil {
		return
	}
	if !run.Empty() {
		w.rec.RecordRun(ctx, run)
	}
	if quota != nil {
		w.rec.SaveQuota(ctx, *quota)
	}
}

func (w *directCoderUsageWriter) close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.closed = true
	rec := w.rec
	w.rec = nil
	w.mu.Unlock()
	if rec != nil {
		_ = rec.Close()
	}
}

func recordDirectCoderUsage(ctx context.Context, usageDBPath string, logger *slog.Logger, run coderusage.Run, quota *coderusage.Quota) {
	if strings.TrimSpace(usageDBPath) == "" || (run.Empty() && quota == nil) {
		return
	}
	rec := coderusage.NewRecorder(usageDBPath, logger)
	if rec == nil {
		return
	}
	defer func() { _ = rec.Close() }()
	if !run.Empty() {
		rec.RecordRun(ctx, run)
	}
	if quota != nil {
		rec.SaveQuota(ctx, *quota)
	}
}
