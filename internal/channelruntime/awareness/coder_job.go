package awareness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/coderusage"
	cronstore "github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/jobrefs"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
	"github.com/quailyquaily/mistermorph/internal/promptprofile"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/quailyquaily/mistermorph/llm"
)

const directCoderJobReplySnapshotInterval = 40 * time.Millisecond

// resolveAwarenessCoderCommand resolves the CLI binary and base environment for a direct-coder job.
// Tests replace it to run hermetic fake CLI scripts.
var resolveAwarenessCoderCommand = func(coderEnv shellenv.CoderEnv, backend string) (string, []string, error) {
	return coderEnv.Command(backend)
}

type directTextProgress interface {
	DirectTextSnapshot(text string)
}

func coderBackendDisplayName(backend string) string {
	switch backend {
	case taskdomain.TopicCoderCodex:
		return "Codex"
	case taskdomain.TopicCoderClaude:
		return "Claude Code"
	case taskdomain.TopicCoderAgy:
		return "Antigravity CLI"
	case taskdomain.TopicCoderGrok:
		return "Grok Build"
	case taskdomain.TopicCoderCopilot:
		return "GitHub Copilot CLI"
	case taskdomain.TopicCoderMuse:
		return "Muse Code"
	default:
		return backend
	}
}

func resolveAwarenessCoderWorkspaceDir(d Dependencies, opts awarenessTaskOptions) (string, os.FileInfo, error) {
	if explicit := strings.TrimSpace(opts.WorkspaceDir); explicit != "" {
		validated, err := workspace.ValidateDir(explicit, nil)
		if err != nil {
			return "", nil, err
		}
		resolved, evalErr := filepath.EvalSymlinks(validated)
		if evalErr != nil {
			resolved = validated
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil {
			return "", nil, statErr
		}
		if !info.IsDir() {
			return "", nil, fmt.Errorf("workspace_dir is not a directory: %s", explicit)
		}
		return resolved, info, nil
	}

	candidates := make([]string, 0, 3)
	if globalDir := strings.TrimSpace(firstNonEmpty(opts.EngineToolsConfig.PathRoots.WorkspaceDir, d.DefaultWorkspaceDir)); globalDir != "" {
		candidates = append(candidates, globalDir)
	}
	stateDir := strings.TrimSpace(firstNonEmpty(d.RuntimePaths.StateDir, opts.EngineToolsConfig.PathRoots.FileStateDir))
	if stateDir == "" && strings.TrimSpace(opts.CronPath) != "" {
		stateDir = filepath.Dir(strings.TrimSpace(opts.CronPath))
	}
	if stateDir != "" {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			return "", nil, fmt.Errorf("prepare file_state_dir for direct coder job: %w", err)
		}
		candidates = append(candidates, stateDir)
	}

	for _, candidate := range candidates {
		validated, err := workspace.ValidateDir(candidate, nil)
		if err != nil {
			continue
		}
		resolved, evalErr := filepath.EvalSymlinks(validated)
		if evalErr != nil {
			resolved = validated
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil || !info.IsDir() {
			continue
		}
		return resolved, info, nil
	}
	return "", nil, fmt.Errorf("no working directory is available for direct coder job")
}

func buildDirectCoderJobPrompt(task string, jobReferences *jobrefs.Resolved, opts awarenessTaskOptions) string {
	parts := []string{strings.TrimSpace(task)}
	if jobReferences != nil && !jobReferences.Empty() {
		if note := strings.TrimSpace(jobReferences.ContextNote()); note != "" {
			parts = append(parts, note)
		}
	}
	var dataSpec agent.PromptSpec
	if opts.Job != nil {
		promptprofile.AppendJobStartDataBlock(&dataSpec, promptprofile.JobStartData{
			Cause:     opts.JobCause.Kind,
			JobID:     opts.Job.ID,
			JobTitle:  opts.Job.Title,
			TriggerID: opts.JobCause.TriggerID,
			Input:     opts.SourceData,
		})
	} else {
		promptprofile.AppendWakeSignalBlock(&dataSpec, opts.SourceData)
	}
	for _, block := range dataSpec.Blocks {
		if content := strings.TrimSpace(block.Content); content != "" {
			parts = append(parts, content)
		}
	}
	return strings.Join(parts, "\n\n")
}

func mergeCoderEnvSlice(base []string, overlays ...map[string]string) []string {
	out := make([]string, 0, len(base))
	indexByKey := make(map[string]int, len(base))
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || strings.TrimSpace(key) == "" {
			continue
		}
		if idx, exists := indexByKey[key]; exists {
			out[idx] = entry
			continue
		}
		indexByKey[key] = len(out)
		out = append(out, entry)
	}
	for _, overlay := range overlays {
		if len(overlay) == 0 {
			continue
		}
		keys := make([]string, 0, len(overlay))
		for k := range overlay {
			if strings.TrimSpace(k) != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			entry := k + "=" + overlay[k]
			if idx, exists := indexByKey[k]; exists {
				out[idx] = entry
			} else {
				indexByKey[k] = len(out)
				out = append(out, entry)
			}
		}
	}
	return out
}

func parseDirectCoderJobToolArgs(raw string) map[string]any {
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

type awarenessCoderUsageWriter struct {
	path   string
	logger *slog.Logger
	mu     sync.Mutex
	rec    *coderusage.Recorder
	closed bool
}

func (w *awarenessCoderUsageWriter) saveQuota(ctx context.Context, quota coderusage.Quota) {
	if w == nil || strings.TrimSpace(w.path) == "" || strings.TrimSpace(quota.Backend) == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		recordAwarenessCoderUsage(ctx, w.path, w.logger, coderusage.Run{}, &quota)
		return
	}
	if w.rec == nil {
		w.rec = coderusage.NewRecorder(w.path, w.logger)
	}
	if w.rec != nil {
		w.rec.SaveQuota(ctx, quota)
	}
}

func (w *awarenessCoderUsageWriter) recordTurn(ctx context.Context, run coderusage.Run, quota *coderusage.Quota) {
	if w == nil || strings.TrimSpace(w.path) == "" || (run.Empty() && quota == nil) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		recordAwarenessCoderUsage(ctx, w.path, w.logger, run, quota)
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

func (w *awarenessCoderUsageWriter) close() {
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

func recordAwarenessCoderUsage(ctx context.Context, usageDBPath string, logger *slog.Logger, run coderusage.Run, quota *coderusage.Quota) {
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

func runDirectCoderAwarenessTask(ctx context.Context, d Dependencies, opts awarenessTaskOptions) (summary string, runErr error) {
	backend, ok := taskdomain.ValidTopicCoderBackend(opts.Coder)
	if !ok {
		return "", fmt.Errorf("unsupported coder %q", strings.TrimSpace(opts.Coder))
	}
	task := strings.TrimSpace(opts.Task)
	if thinkTask, hasThink := chatcommands.ExtractThinkTask(task); hasThink {
		task = strings.TrimSpace(thinkTask)
	}
	if task == "" {
		return "", fmt.Errorf("awareness task is empty")
	}

	cwd, cwdInfo, err := resolveAwarenessCoderWorkspaceDir(d, opts)
	if err != nil {
		return "", err
	}
	ctx = pathroots.WithWorkspaceDir(ctx, cwd)
	if opts.ContextScope.ConversationKey != "" {
		ctx = topiccontext.WithScope(ctx, opts.ContextScope)
	}

	displayModel := coderBackendDisplayName(backend)
	recordOpts := opts
	recordOpts.Model = displayModel
	if err := recordAwarenessTaskStart(recordOpts, task, time.Now().UTC()); err != nil {
		return "", fmt.Errorf("record awareness task start: %w", err)
	}
	if topicID := strings.TrimSpace(opts.TopicID); topicID != "" && opts.TopicRunStarted != nil {
		opts.TopicRunStarted(TopicRun{
			TopicID:      topicID,
			Task:         task,
			WorkspaceDir: strings.TrimSpace(opts.WorkspaceDir),
			Provider:     "",
			Model:        displayModel,
			Coder:        backend,
		})
	}

	var progress TaskProgress
	if opts.TaskProgress != nil && opts.TaskStore != nil && strings.TrimSpace(opts.TaskRunID) != "" {
		progress = opts.TaskProgress(strings.TrimSpace(opts.TaskRunID), cwd, opts.Logger)
	}
	agentCtx := &agent.Context{}
	taskRecordFinished := false
	defer func() {
		if taskRecordFinished {
			return
		}
		taskRecordFinished = true
		var extra map[string]any
		if progress != nil {
			extra = progress.Result(nil, agentCtx)
		}
		finishErr := runErr
		if finishErr != nil && errors.Is(context.Cause(ctx), cronstore.ErrRunStopped) {
			finishErr = cronstore.ErrRunStopped
		}
		if err := recordAwarenessTaskFinish(recordOpts, summary, extra, finishErr, time.Now().UTC()); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("record awareness task finish: %w", err))
		}
		if progress != nil {
			progress.Close(summary, finishErr)
		}
	}()

	jobReferences, err := awarenessJobReferences(ctx, opts, task, 0)
	if err != nil {
		return "", err
	}

	var injectedBashEnv map[string]string
	if len(opts.BashEnv) > 0 {
		resolvedVars, resolveErr := cronstore.ResolveBashEnvRefsWithOptions(opts.BashEnv, cronstore.BashEnvResolveOptions{
			Warnf: func(format string, args ...any) {
				if opts.Logger != nil {
					opts.Logger.Warn("cron_bash_env_secret_ref_warning", "warning", fmt.Sprintf(format, args...))
				}
			},
		})
		if resolveErr != nil {
			return "", resolveErr
		}
		injectedBashEnv = make(map[string]string, len(resolvedVars))
		for _, item := range resolvedVars {
			if name := strings.TrimSpace(item.Name); name != "" {
				injectedBashEnv[name] = item.Value
			}
		}
	}
	toolEnv := awarenessToolEnv(d, opts)

	command, baseEnv, err := resolveAwarenessCoderCommand(opts.EngineToolsConfig.CoderEnv, backend)
	if err != nil {
		return "", err
	}
	env := mergeCoderEnvSlice(baseEnv, toolEnv, injectedBashEnv)
	prompt := buildDirectCoderJobPrompt(task, jobReferences, opts)

	runCtx := ctx
	cancel := func() {}
	if opts.TaskTimeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, opts.TaskTimeout)
	}
	defer cancel()

	taskID := strings.TrimSpace(opts.TaskRunID)
	if taskID != "" {
		runCtx = llmstats.WithRunID(runCtx, taskID)
	}
	runCtx, procs := proctrack.Default.Begin(runCtx)
	defer procs.End(false)
	if taskID != "" {
		proctrack.Attach(runCtx, taskID)
	}
	if progress != nil {
		runCtx = progress.Context(runCtx)
	}
	eventSink, _ := agent.EventSinkFromContext(runCtx)
	directProgress, hasDirectProgress := progress.(directTextProgress)

	usageWriter := &awarenessCoderUsageWriter{
		path:   d.RuntimePaths.UsageDBPath,
		logger: opts.Logger,
	}
	defer usageWriter.close()

	var (
		coderSessions  codersessions.Sessions
		streamMu       sync.Mutex
		streamedText   strings.Builder
		lastSnapshotAt time.Time
		toolSeq        int
		usageRun       coderusage.Run
		usageQuota     *coderusage.Quota
		turnRan        bool
	)
	defer coderSessions.Close()

	sessReq := codersessions.Request{
		Backend:         backend,
		Command:         command,
		Env:             env,
		CWD:             cwd,
		CWDInfo:         cwdInfo,
		Task:            prompt,
		BypassApprovals: true,
		CanAsk:          false,
		Process: func(pid int) {
			proctrack.AddRoot(runCtx, proctrack.Root{PID: pid, Kind: proctrack.KindCoder, Program: backend})
		},
		Quota: func(quota coderusage.Quota) {
			usageWriter.saveQuota(runCtx, quota)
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
						eventSink.HandleEvent(runCtx, agent.Event{
							Kind:       agent.EventKindToolOutput,
							RunID:      taskID,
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
				var sendSnapshot bool
				streamMu.Lock()
				streamedText.WriteString(ev.Text)
				if hasDirectProgress && (lastSnapshotAt.IsZero() || now.Sub(lastSnapshotAt) >= directCoderJobReplySnapshotInterval) {
					snapshot = streamedText.String()
					lastSnapshotAt = now
					sendSnapshot = true
				}
				streamMu.Unlock()
				if sendSnapshot {
					directProgress.DirectTextSnapshot(snapshot)
				} else if !hasDirectProgress && progress != nil {
					_ = progress.OnStream(llm.StreamEvent{Delta: ev.Text})
				}
			case codersessions.EventThinkingDelta:
				if ev.Text == "" || ev.Subagent || progress == nil {
					return
				}
				_ = progress.OnStream(llm.StreamEvent{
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
				eventSink.HandleEvent(runCtx, agent.Event{
					Kind:             agent.EventKindToolStart,
					RunID:            taskID,
					ActivityID:       activityID,
					ParentActivityID: strings.TrimSpace(ev.ParentToolUseID),
					ToolName:         toolName,
					Summary:          strings.TrimSpace(ev.Title),
					Status:           "running",
					Args:             parseDirectCoderJobToolArgs(ev.Input),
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
				eventSink.HandleEvent(runCtx, agent.Event{
					Kind:             agent.EventKindToolDone,
					RunID:            taskID,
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
				if progress != nil {
					progress.PlanStepUpdate(planCopy, agent.PlanStepUpdate{})
				}
			}
		},
	}

	scope := "cron_coder:" + firstNonEmpty(taskID, backend)
	output, err := coderSessions.Run(runCtx, scope, sessReq)
	usageRun.Backend = backend
	if turnRan && !coderSessions.IsClosed() && usageQuota == nil && !usageRun.NotSignedIn &&
		runCtx.Err() == nil && !errors.Is(err, context.Canceled) &&
		!errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, codersessions.ErrScopeBusy) {
		switch backend {
		case coderusage.BackendAgy:
			if read, quotaErr := coderusage.ReadAgyQuota(context.WithoutCancel(runCtx), command, env); quotaErr == nil {
				usageQuota = &read
			}
		case coderusage.BackendCopilot:
			if read, quotaErr := coderusage.ReadCopilotQuota(context.WithoutCancel(runCtx), command, env); quotaErr == nil {
				usageQuota = &read
			}
		case coderusage.BackendMuse:
			// No quota is read after a Muse Code run: its allowance is not read yet
			// (coderusage.ReadMuseQuota), so the read would only start a process.
		}
	}
	usageWriter.recordTurn(runCtx, usageRun, usageQuota)

	if err != nil {
		return "", err
	}

	streamMu.Lock()
	summary = strings.TrimSpace(streamedText.String())
	finalPlan := agentCtx.Plan
	streamMu.Unlock()
	if summary == "" {
		summary = strings.TrimSpace(output)
	}
	if opts.SharedGuard != nil && opts.SharedGuard.Enabled() {
		summary, _ = opts.SharedGuard.RedactString(summary)
	}

	final := &agent.Final{
		Output: summary,
		Plan:   finalPlan,
	}
	taskRecordFinished = true
	var extra map[string]any
	if progress != nil {
		extra = progress.Result(final, agentCtx)
	}
	recordErr := recordAwarenessTaskFinish(recordOpts, summary, extra, nil, time.Now().UTC())
	if progress != nil {
		progress.Close(summary, recordErr)
	}
	if recordErr != nil {
		return "", fmt.Errorf("record awareness task finish: %w", recordErr)
	}
	return summary, nil
}
