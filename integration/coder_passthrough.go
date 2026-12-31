package integration

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/textutil"
)

// CoderEventKind identifies the kind of live event emitted during RunCoderTurn.
type CoderEventKind string

const (
	CoderEventTextDelta     CoderEventKind = "text_delta"
	CoderEventThinkingDelta CoderEventKind = "thinking_delta"
	CoderEventToolCall      CoderEventKind = "tool_call"
	CoderEventToolResult    CoderEventKind = "tool_result"
	CoderEventPlan          CoderEventKind = "plan"
)

// CoderPlanStep is one item in a coder plan update.
type CoderPlanStep struct {
	Step   string `json:"step"`
	Status string `json:"status,omitempty"`
}

// CoderEvent is a structured live event streamed during RunCoderTurn.
type CoderEvent struct {
	Kind            CoderEventKind  `json:"kind"`
	Text            string          `json:"text,omitempty"`
	ID              string          `json:"id,omitempty"`
	Name            string          `json:"name,omitempty"`
	Title           string          `json:"title,omitempty"`
	Status          string          `json:"status,omitempty"`
	Input           string          `json:"input,omitempty"`
	Output          string          `json:"output,omitempty"`
	IsError         bool            `json:"is_error,omitempty"`
	Plan            []CoderPlanStep `json:"plan,omitempty"`
	ParentToolUseID string          `json:"parent_tool_use_id,omitempty"`
	Subagent        bool            `json:"subagent,omitempty"`
}

// CoderQuestion is an interactive approval prompt or question raised by a coding CLI.
type CoderQuestion struct {
	Text        string   `json:"text"`
	Options     []string `json:"options,omitempty"`
	ChoicesOnly bool     `json:"choices_only,omitempty"`
}

// CoderAnswer is the host's answer to a CoderQuestion.
type CoderAnswer struct {
	Option int    `json:"option"` // Negative for a free-text answer.
	Text   string `json:"text,omitempty"`
}

// CoderModelUsage is normalized token and list-price usage for one model in a coder turn.
type CoderModelUsage struct {
	Model                    string           `json:"model"`
	InputTokens              int64            `json:"input_tokens"`
	CachedInputTokens        int64            `json:"cached_input_tokens,omitempty"`
	CacheCreationInputTokens int64            `json:"cache_creation_input_tokens,omitempty"`
	OutputTokens             int64            `json:"output_tokens"`
	ReasoningTokens          int64            `json:"reasoning_tokens,omitempty"`
	CostUSD                  float64          `json:"cost_usd,omitempty"`
	CacheDetails             map[string]int64 `json:"cache_details,omitempty"`
}

// CoderUsage is normalized usage for a direct passthrough coder turn.
type CoderUsage struct {
	Backend     string            `json:"backend"`
	Models      []CoderModelUsage `json:"models,omitempty"`
	Turns       int               `json:"turns,omitempty"`
	DurationMs  int64             `json:"duration_ms,omitempty"`
	NotSignedIn bool              `json:"not_signed_in,omitempty"`
	Summary     string            `json:"summary,omitempty"`
}

// CoderQuotaWindow is one subscription quota window reported by a coding CLI.
type CoderQuotaWindow struct {
	Kind          string   `json:"kind"`
	Group         string   `json:"group,omitempty"`
	WindowMinutes int64    `json:"window_minutes,omitempty"`
	UsedPercent   *float64 `json:"used_percent,omitempty"`
	ResetsAt      string   `json:"resets_at,omitempty"`
	Status        string   `json:"status,omitempty"`
}

// CoderQuotaGroup is a group of models that share quota windows.
type CoderQuotaGroup struct {
	Name   string   `json:"name"`
	Models []string `json:"models,omitempty"`
}

// CoderQuota is normalized subscription quota reported by a coding CLI.
type CoderQuota struct {
	Backend    string             `json:"backend"`
	Plan       string             `json:"plan,omitempty"`
	Status     string             `json:"status,omitempty"`
	Windows    []CoderQuotaWindow `json:"windows,omitempty"`
	Groups     []CoderQuotaGroup  `json:"groups,omitempty"`
	ObservedAt string             `json:"observed_at,omitempty"`
	Source     string             `json:"source,omitempty"`
}

// CoderTurnRequest configures one direct passthrough turn against a local coding CLI.
type CoderTurnRequest struct {
	// Backend selects the CLI: "codex", "claude", "agy", "grok", "copilot", or "muse".
	Backend string
	// Prompt is the user prompt sent directly to the CLI.
	Prompt string
	// TopicID scopes the warm session by (TopicID, Backend). When empty, an ephemeral
	// scope is created and reset as soon as the turn finishes.
	TopicID string
	// TaskID is optional; empty generates a synthetic integration task ID.
	TaskID string
	// TraceID is optional; recorded on journal triggers when PersistTask is true.
	TraceID string
	// CWD is optional; defaults to DefaultWorkspaceDir and is validated against configured
	// PathRoots. Changing CWD restarts the backend session.
	CWD string
	// SessionID optionally seeds a cold backend session (for example after a host restart).
	SessionID string
	// Env optionally overrides or adds environment variables on top of configured tools.coder.env.
	Env map[string]string
	// BypassApprovals skips CLI approval prompts when true. Changing it restarts the session.
	BypassApprovals bool
	// PersistTask writes task_upsert and task_update events into journal.db.
	PersistTask bool
	// Ask answers interactive permission prompts and CLI questions. Setting Ask enables CanAsk.
	Ask func(context.Context, CoderQuestion) (CoderAnswer, error)
	// OnEvent receives live structured events during the turn.
	OnEvent func(CoderEvent)
	// OnProcess reports the OS PID of the CLI child process.
	OnProcess func(int)
}

// CoderTurnResult is the outcome of a direct passthrough coder turn.
type CoderTurnResult struct {
	Output           string      `json:"output"`
	BackendSessionID string      `json:"backend_session_id,omitempty"`
	TaskID           string      `json:"task_id"`
	TopicID          string      `json:"topic_id,omitempty"`
	Usage            CoderUsage  `json:"usage"`
	Quota            *CoderQuota `json:"quota,omitempty"`
}

// coderTopicScope namespaces persistent topic sessions separately from ephemeral turns
// ("ephemeral:<uuid>") and taskruntime's internal "run:<uuid>" scopes so no TopicID value
// can collide with an ephemeral turn.
func coderTopicScope(topicID string) string {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return ""
	}
	return "topic:" + topicID
}

// ResetCoderSession closes and clears every coding CLI session scoped to topicID.
func (rt *Runtime) ResetCoderSession(topicID string) {
	if rt == nil {
		return
	}
	scope := coderTopicScope(topicID)
	if scope == "" {
		return
	}
	rt.coderSessions.Reset(scope)
}

// RunCoderTurn drives a local coding CLI (codex, claude, agy, grok, copilot, muse) directly without invoking
// agent.Engine or any outer LLM client, reusing the runtime's persistent sessions per (TopicID, Backend).
func (rt *Runtime) RunCoderTurn(ctx context.Context, req CoderTurnRequest) (CoderTurnResult, error) {
	if err := rt.Err(); err != nil {
		return CoderTurnResult{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	backend := strings.ToLower(strings.TrimSpace(req.Backend))
	switch backend {
	case coderusage.BackendCodex, coderusage.BackendClaude, coderusage.BackendAgy, coderusage.BackendGrok, coderusage.BackendCopilot, coderusage.BackendMuse:
	case "":
		return CoderTurnResult{}, fmt.Errorf("coder backend is required")
	default:
		return CoderTurnResult{}, fmt.Errorf("unsupported coder: %s", backend)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return CoderTurnResult{}, fmt.Errorf("coder prompt is required")
	}

	snap := rt.snapshot()
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		taskID = llmstats.NewSyntheticRunID(defaultIntegrationTaskTarget)
	}
	topicID := strings.TrimSpace(req.TopicID)
	traceID := strings.TrimSpace(req.TraceID)
	result := CoderTurnResult{
		TaskID:  taskID,
		TopicID: topicID,
		Usage:   CoderUsage{Backend: backend},
	}

	roots := snap.StaticRegistry.Common.PathRoots.WithWorkspaceDir(snap.DefaultWorkspaceDir)
	cwd, cwdInfo, err := resolveCoderTurnCWD(ctx, roots, req.CWD)
	if err != nil {
		return result, err
	}

	env := mergeCoderEnv(snap.Registry.ToolsCoderEnv.Env(), snap.Registry.ToolsCoderExtraEnv, req.Env)
	command, err := resolveCoderCommand(backend, env)
	if err != nil {
		return result, err
	}

	ctx = llmstats.WithRunID(ctx, taskID)
	scope := coderTopicScope(topicID)
	if scope == "" {
		scope = "ephemeral:" + uuid.NewString()
		defer rt.coderSessions.Reset(scope)
	}

	var taskJournal *domainjournal.Journal
	var taskTrigger taskdomain.TaskTrigger
	var taskInfo taskdomain.TaskInfo
	if req.PersistTask {
		taskJournal, err = rt.newIntegrationTaskJournal()
		if err != nil {
			return result, err
		}
		defer func() {
			_ = taskJournal.Close()
		}()
		taskTrigger = taskdomain.TaskTrigger{
			Source:  defaultIntegrationTaskTarget,
			Event:   "run_coder_turn",
			Ref:     taskID,
			TraceID: traceID,
		}
		now := time.Now().UTC()
		taskInfo = taskdomain.TaskInfo{
			ID:        taskID,
			Status:    taskdomain.TaskQueued,
			Task:      prompt,
			Model:     backend,
			CreatedAt: now,
			TopicID:   topicID,
			// Store backend/session metadata in TaskInfo.Result to avoid a journal schema change;
			// this payload is the persisted record of the coder session in journal.db.
			Result: coderJournalResult("", backend, strings.TrimSpace(req.SessionID)),
		}
		if _, err := taskdomain.AppendJournalEvent(taskJournal, defaultIntegrationTaskTarget, taskdomain.JournalTypeTaskUpsert, now, taskTrigger, &taskInfo, nil); err != nil {
			return result, err
		}
		next, err := appendIntegrationTaskRunning(taskJournal, taskTrigger, taskInfo)
		if err != nil {
			return result, err
		}
		taskInfo = next
	}

	var (
		backendSessionID string
		usageRun         coderusage.Run
		usageQuota       *coderusage.Quota
		turnRan          bool
	)
	sessReq := codersessions.Request{
		Backend:         backend,
		Command:         command,
		Env:             env,
		CWD:             cwd,
		CWDInfo:         cwdInfo,
		Task:            prompt,
		SessionID:       strings.TrimSpace(req.SessionID),
		BypassApprovals: req.BypassApprovals,
		CanAsk:          req.Ask != nil,
		Process:         req.OnProcess,
		Session: func(id string) {
			if id = strings.TrimSpace(id); id != "" {
				backendSessionID = id
			}
		},
		Quota: func(q coderusage.Quota) {
			rt.recordCoderQuota(ctx, snap, q)
		},
		Report: func(r coderusage.Run, q *coderusage.Quota) {
			turnRan = true
			usageRun = r
			usageQuota = q
		},
	}
	if req.Ask != nil {
		sessReq.Ask = func(askCtx context.Context, q codersessions.Question) (codersessions.Answer, error) {
			ans, askErr := req.Ask(askCtx, CoderQuestion{
				Text:        q.Text,
				Options:     append([]string(nil), q.Options...),
				ChoicesOnly: q.ChoicesOnly,
			})
			return codersessions.Answer{Option: ans.Option, Text: ans.Text}, askErr
		}
	}
	if req.OnEvent != nil {
		sessReq.Stream = func(ev codersessions.Event) {
			req.OnEvent(mapCoderEvent(ev))
		}
	}

	output, runErr := rt.coderSessions.Run(ctx, scope, sessReq)
	if runErr == nil && backendSessionID == "" {
		backendSessionID = rt.coderSessions.SessionID(scope, backend)
	}
	usageRun.Backend = backend
	if turnRan && !rt.coderSessions.IsClosed() && usageQuota == nil && !usageRun.NotSignedIn &&
		ctx.Err() == nil && !errors.Is(runErr, context.Canceled) &&
		!errors.Is(runErr, context.DeadlineExceeded) && !errors.Is(runErr, codersessions.ErrScopeBusy) {
		switch backend {
		case coderusage.BackendAgy:
			if read, err := coderusage.ReadAgyQuota(context.WithoutCancel(ctx), command, env); err == nil {
				usageQuota = &read
			}
		case coderusage.BackendCopilot:
			if read, err := coderusage.ReadCopilotQuota(context.WithoutCancel(ctx), command, env); err == nil {
				usageQuota = &read
			}
		case coderusage.BackendMuse:
			// No quota is read after a Muse Code run: its allowance is not read yet
			// (coderusage.ReadMuseQuota), so the read would only start a process.
		}
	}
	result.Output = output
	result.BackendSessionID = backendSessionID
	result.Usage = mapCoderUsage(usageRun)
	result.Quota = mapCoderQuota(usageQuota)

	rt.recordCoderTurnUsage(ctx, snap, usageRun, usageQuota)

	if taskJournal != nil {
		if len(usageRun.Models) > 0 && strings.TrimSpace(usageRun.Models[0].Model) != "" {
			taskInfo.Model = strings.TrimSpace(usageRun.Models[0].Model)
		}
		taskInfo.Result = coderJournalResult(output, backend, backendSessionID)
		if runErr != nil {
			runErr = errors.Join(runErr, appendIntegrationTaskFailed(taskJournal, taskTrigger, taskInfo, runErr, taskdomain.EndedByCancellation(ctx, runErr)))
		} else {
			finishedAt := time.Now().UTC()
			taskInfo.Status = taskdomain.TaskDone
			taskInfo.FinishedAt = &finishedAt
			if _, err := taskdomain.AppendJournalEvent(taskJournal, defaultIntegrationTaskTarget, taskdomain.JournalTypeTaskUpdate, finishedAt, taskTrigger, &taskInfo, nil); err != nil {
				return result, err
			}
		}
	}

	return result, runErr
}

func (rt *Runtime) recordCoderQuota(ctx context.Context, snap runtimeSnapshot, quota coderusage.Quota) {
	rt.recordCoderTurnUsage(ctx, snap, coderusage.Run{}, &quota)
}

func (rt *Runtime) recordCoderTurnUsage(ctx context.Context, snap runtimeSnapshot, run coderusage.Run, quota *coderusage.Quota) {
	if run.Empty() && quota == nil {
		return
	}
	rt.coderUsageMu.Lock()
	defer rt.coderUsageMu.Unlock()
	if rt.coderUsageClosed {
		rec := coderusage.NewRecorder(snap.Paths.UsageDBPath, snap.Logger)
		if rec == nil {
			return
		}
		defer func() { _ = rec.Close() }()
		rec.RecordRun(ctx, run)
		if quota != nil {
			rec.SaveQuota(ctx, *quota)
		}
		return
	}
	if rt.coderUsageRecorder == nil {
		rt.coderUsageRecorder = coderusage.NewRecorder(snap.Paths.UsageDBPath, snap.Logger)
	}
	if rt.coderUsageRecorder == nil {
		return
	}
	rt.coderUsageRecorder.RecordRun(ctx, run)
	if quota != nil {
		rt.coderUsageRecorder.SaveQuota(ctx, *quota)
	}
}

func coderJournalResult(output, backend, sessionID string) map[string]any {
	res := map[string]any{
		"coder_backend": backend,
	}
	if strings.TrimSpace(sessionID) != "" {
		res["coder_session_id"] = strings.TrimSpace(sessionID)
	}
	if strings.TrimSpace(output) != "" {
		res["final"] = map[string]any{
			"output": textutil.TruncateRunes(strings.TrimSpace(output), 4000),
		}
	}
	return res
}

func mapCoderEvent(ev codersessions.Event) CoderEvent {
	out := CoderEvent{
		Kind:            CoderEventKind(ev.Kind),
		Text:            ev.Text,
		ID:              ev.ID,
		Name:            ev.Name,
		Title:           ev.Title,
		Status:          ev.Status,
		Input:           ev.Input,
		Output:          ev.Output,
		IsError:         ev.IsError,
		ParentToolUseID: ev.ParentToolUseID,
		Subagent:        ev.Subagent,
	}
	if len(ev.Plan) > 0 {
		out.Plan = make([]CoderPlanStep, len(ev.Plan))
		for i, step := range ev.Plan {
			out.Plan[i] = CoderPlanStep{Step: step.Step, Status: step.Status}
		}
	}
	return out
}

func mapCoderUsage(run coderusage.Run) CoderUsage {
	out := CoderUsage{
		Backend:     run.Backend,
		Turns:       run.Turns,
		DurationMs:  run.DurationMs,
		NotSignedIn: run.NotSignedIn,
		Summary:     run.Summary(),
	}
	if len(run.Models) > 0 {
		out.Models = make([]CoderModelUsage, len(run.Models))
		for i, m := range run.Models {
			model := CoderModelUsage{
				Model:                    m.Model,
				InputTokens:              m.InputTokens,
				CachedInputTokens:        m.CachedInputTokens,
				CacheCreationInputTokens: m.CacheCreationInputTokens,
				OutputTokens:             m.OutputTokens,
				ReasoningTokens:          m.ReasoningTokens,
				CostUSD:                  m.CostUSD,
			}
			if len(m.CacheDetails) > 0 {
				model.CacheDetails = maps.Clone(m.CacheDetails)
			}
			out.Models[i] = model
		}
	}
	return out
}

func mapCoderQuota(q *coderusage.Quota) *CoderQuota {
	if q == nil {
		return nil
	}
	out := &CoderQuota{
		Backend:    q.Backend,
		Plan:       q.Plan,
		Status:     q.Status,
		ObservedAt: q.ObservedAt,
		Source:     q.Source,
	}
	if len(q.Windows) > 0 {
		out.Windows = make([]CoderQuotaWindow, len(q.Windows))
		for i, w := range q.Windows {
			win := CoderQuotaWindow{
				Kind:          w.Kind,
				Group:         w.Group,
				WindowMinutes: w.WindowMinutes,
				ResetsAt:      w.ResetsAt,
				Status:        w.Status,
			}
			if w.UsedPercent != nil {
				v := *w.UsedPercent
				win.UsedPercent = &v
			}
			out.Windows[i] = win
		}
	}
	if len(q.Groups) > 0 {
		out.Groups = make([]CoderQuotaGroup, len(q.Groups))
		for i, g := range q.Groups {
			out.Groups[i] = CoderQuotaGroup{
				Name:   g.Name,
				Models: append([]string(nil), g.Models...),
			}
		}
	}
	return out
}

func resolveCoderTurnCWD(ctx context.Context, roots pathroots.PathRoots, raw string) (string, os.FileInfo, error) {
	roots = pathroots.Resolve(ctx, roots)
	cwd := strings.TrimSpace(raw)
	if cwd == "" {
		if workspaceDir := strings.TrimSpace(roots.WorkspaceDir); workspaceDir != "" {
			cwd = workspaceDir
		} else {
			// Fall back to the process working directory when neither CWD nor WorkspaceDir is set;
			// the resolved absolute path is still validated against configured PathRoots below.
			cwd = "."
		}
	}
	cwd = pathutil.ExpandHomePath(cwd)
	alias, rest := detectCoderTurnPathAlias(cwd)
	var abs string
	var err error
	if alias != "" {
		abs, err = resolveCoderTurnAliasedCWD(roots, alias, rest)
	} else if filepath.IsAbs(cwd) {
		abs, err = filepath.Abs(filepath.Clean(cwd))
	} else if workspaceDir := strings.TrimSpace(roots.WorkspaceDir); workspaceDir != "" {
		abs, err = filepath.Abs(filepath.Join(pathutil.ExpandHomePath(workspaceDir), cwd))
	} else {
		abs, err = filepath.Abs(cwd)
	}
	if err != nil {
		return "", nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	realCWD, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	realCWD, err = filepath.Abs(filepath.Clean(realCWD))
	if err != nil {
		return "", nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	linfo, err := os.Lstat(realCWD)
	if err != nil {
		return "", nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return "", nil, fmt.Errorf("coder cwd %q changed during resolution", realCWD)
	}
	if !linfo.IsDir() {
		return "", nil, fmt.Errorf("coder cwd %q is not a directory", realCWD)
	}
	if err := validateCoderCWDPathRoots(realCWD, roots); err != nil {
		return "", nil, err
	}
	resolvedAgain, err := filepath.EvalSymlinks(realCWD)
	if err != nil {
		return "", nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	resolvedAgain, err = filepath.Abs(filepath.Clean(resolvedAgain))
	if err != nil {
		return "", nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	info, err := os.Stat(realCWD)
	if err != nil {
		return "", nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	if resolvedAgain != realCWD || !info.IsDir() || !os.SameFile(linfo, info) {
		return "", nil, fmt.Errorf("coder cwd %q changed during validation", realCWD)
	}
	return realCWD, info, nil
}

func validateCoderCWDPathRoots(candReal string, roots pathroots.PathRoots) error {
	allowed := roots.AllowedBaseDirs()
	if len(allowed) == 0 {
		return nil
	}
	for _, base := range allowed {
		baseAbs, err := filepath.Abs(pathutil.ExpandHomePath(base))
		if err != nil {
			continue
		}
		baseReal, err := filepath.EvalSymlinks(baseAbs)
		if err != nil {
			continue
		}
		baseReal, err = filepath.Abs(filepath.Clean(baseReal))
		if err != nil {
			continue
		}
		if isSameOrWithinDir(baseReal, candReal) {
			return nil
		}
	}
	return fmt.Errorf("coder cwd %q is outside configured path roots", candReal)
}

func isSameOrWithinDir(baseAbs, candAbs string) bool {
	baseAbs = filepath.Clean(baseAbs)
	candAbs = filepath.Clean(candAbs)
	if baseAbs == candAbs {
		return true
	}
	return pathutil.IsWithinDir(baseAbs, candAbs)
}

func detectCoderTurnPathAlias(userPath string) (string, string) {
	trimmed := strings.TrimLeft(userPath, "/\\")
	lower := strings.ToLower(trimmed)
	prefixes := []struct {
		alias  string
		prefix string
	}{
		{alias: "workspace_dir", prefix: "workspace_dir/"},
		{alias: "workspace_dir", prefix: "workspace_dir\\"},
		{alias: "file_cache_dir", prefix: "file_cache_dir/"},
		{alias: "file_cache_dir", prefix: "file_cache_dir\\"},
		{alias: "file_state_dir", prefix: "file_state_dir/"},
		{alias: "file_state_dir", prefix: "file_state_dir\\"},
	}
	switch lower {
	case "workspace_dir", "file_cache_dir", "file_state_dir":
		return lower, ""
	}
	for _, item := range prefixes {
		if !strings.HasPrefix(lower, item.prefix) {
			continue
		}
		return item.alias, strings.TrimLeft(trimmed[len(item.prefix):], "/\\")
	}
	return "", userPath
}

func resolveCoderTurnAliasedCWD(roots pathroots.PathRoots, alias string, rest string) (string, error) {
	base := strings.TrimSpace(roots.BaseDir(alias))
	if base == "" {
		return "", fmt.Errorf("base dir %s is not configured", alias)
	}
	baseAbs, err := filepath.Abs(pathutil.ExpandHomePath(base))
	if err != nil {
		return "", err
	}
	rest = strings.TrimLeft(strings.TrimSpace(rest), "/\\")
	if rest == "" {
		return baseAbs, nil
	}
	candAbs, err := filepath.Abs(filepath.Join(baseAbs, rest))
	if err != nil {
		return "", err
	}
	if !isSameOrWithinDir(baseAbs, candAbs) {
		return "", fmt.Errorf("refusing to access outside allowed base dir %s", alias)
	}
	baseReal, err := filepath.EvalSymlinks(baseAbs)
	if err != nil {
		return "", err
	}
	candReal, err := filepath.EvalSymlinks(candAbs)
	if err != nil {
		return "", err
	}
	if !isSameOrWithinDir(baseReal, candReal) {
		return "", fmt.Errorf("refusing to access outside allowed base dir %s", alias)
	}
	return candReal, nil
}

func parseCoderExtraEnv(raw any) map[string]string {
	if raw == nil {
		return nil
	}
	out := map[string]string{}
	addKV := func(k, v string) {
		k = strings.TrimSpace(k)
		if k == "" || strings.ContainsRune(k, '=') {
			return
		}
		out[k] = v
	}
	switch v := raw.(type) {
	case map[string]string:
		for k, val := range v {
			addKV(k, val)
		}
	case map[string]any:
		for k, val := range v {
			if val == nil {
				addKV(k, "")
			} else {
				addKV(k, fmt.Sprint(val))
			}
		}
	case map[any]any:
		for k, val := range v {
			ks, ok := k.(string)
			if !ok {
				continue
			}
			if val == nil {
				addKV(ks, "")
			} else {
				addKV(ks, fmt.Sprint(val))
			}
		}
	case []string:
		for _, item := range v {
			if k, val, ok := strings.Cut(item, "="); ok {
				addKV(k, val)
			}
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				if k, val, ok := strings.Cut(s, "="); ok {
					addKV(k, val)
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeCoderEnv(base []string, layers ...map[string]string) []string {
	overrides := map[string]string{}
	canonical := map[string]string{}
	keyNorm := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}
	for _, layer := range layers {
		for k, v := range layer {
			k = strings.TrimSpace(k)
			if k == "" || strings.ContainsRune(k, '=') {
				continue
			}
			nk := keyNorm(k)
			overrides[nk] = v
			canonical[nk] = k
		}
	}
	if len(overrides) == 0 {
		return append([]string(nil), base...)
	}
	out := make([]string, 0, len(base)+len(overrides))
	seen := map[string]bool{}
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			out = append(out, entry)
			continue
		}
		nk := keyNorm(k)
		if val, replaced := overrides[nk]; replaced {
			if !seen[nk] {
				out = append(out, canonical[nk]+"="+val)
				seen[nk] = true
			}
			continue
		}
		out = append(out, entry)
	}
	var extraKeys []string
	for nk := range overrides {
		if !seen[nk] {
			extraKeys = append(extraKeys, nk)
		}
	}
	sort.Strings(extraKeys)
	for _, nk := range extraKeys {
		out = append(out, canonical[nk]+"="+overrides[nk])
	}
	return out
}

func resolveCoderCommand(name string, env []string) (string, error) {
	return resolveCoderCommandForOS(name, env, runtime.GOOS)
}

func resolveCoderCommandForOS(name string, env []string, goos string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("coder command is empty")
	}
	if strings.ContainsAny(name, `/\`) {
		return name, nil
	}
	values := map[string]string{}
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			if goos == "windows" {
				k = strings.ToUpper(k)
			}
			values[k] = v
		}
	}
	names := coderExecutableNames(name, goos, values["PATHEXT"])
	for _, dir := range filepath.SplitList(values["PATH"]) {
		if dir = strings.TrimSpace(dir); !filepath.IsAbs(dir) {
			continue
		}
		for _, candidate := range names {
			path := filepath.Join(dir, candidate)
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if goos == "windows" || info.Mode().Perm()&0o111 != 0 {
				return path, nil
			}
		}
	}
	return "", shellenv.MissingCoderError(name)
}

func coderExecutableNames(command, goos, pathExt string) []string {
	if goos != "windows" || strings.Contains(filepath.Base(command), ".") {
		return []string{command}
	}
	if strings.TrimSpace(pathExt) == "" {
		pathExt = ".COM;.EXE;.BAT;.CMD"
	}
	var out []string
	for _, ext := range strings.Split(pathExt, ";") {
		ext = strings.TrimSpace(ext)
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		out = append(out, command+ext)
	}
	return append(out, command)
}
