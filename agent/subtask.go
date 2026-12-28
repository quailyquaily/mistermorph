package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/textutil"
	"github.com/quailyquaily/mistermorph/tools"
)

const (
	SubtaskStatusDone   = "done"
	SubtaskStatusFailed = "failed"

	SubagentOutcomeDone      = "done"
	SubagentOutcomeError     = "error"
	SubagentOutcomeCancelled = "cancelled"

	SubtaskOutputKindText = "text"
	SubtaskOutputKindJSON = "json"

	subtaskSummaryMaxChars = 160

	// SubtaskMaxDepth is the deepest level a subtask may run at. The main task is depth 0, so the
	// main task and its subtasks may start subtasks, and a subtask at this depth may not.
	SubtaskMaxDepth = 2
)

type SubtaskRequest struct {
	Task string
	// ModelProfile names the model profile the subtask runs on. Empty keeps the configuration the
	// parent task already selected.
	ModelProfile string
	// Role is the role the subtask's worker took (worker_roles.go), nil without one. Its prompt
	// joins the subtask's system prompt, and its model profile is used when ModelProfile is
	// empty; a role profile that cannot be resolved leaves the subtask on the parent's model.
	Role *WorkerRole
	// AllowSpawn gives the subtask its own spawn tool, so it can start subtasks with tools from
	// its registry. The runner drops it when the subtask would run at SubtaskMaxDepth.
	AllowSpawn     bool
	OutputSchema   string
	ObserveProfile ObserveProfile
	Registry       *tools.Registry
	Meta           map[string]any
	RunFunc        SubtaskFunc
}

type SubtaskResult struct {
	Worker       *WorkerMetadata `json:"worker,omitempty"`
	TaskID       string          `json:"task_id"`
	Status       string          `json:"status"`
	Summary      string          `json:"summary"`
	OutputKind   string          `json:"output_kind"`
	OutputSchema string          `json:"output_schema"`
	Output       any             `json:"output"`
	Error        string          `json:"error"`
	// Usage is what a coder run used and its coder's remaining quota, in a line.
	Usage string `json:"usage,omitempty"`
	// UserMessages are the messages the person sent the subtask directly while it ran, which it
	// took in, in order; Note then tells the agent that started it how to read the result
	// (MarkRedirectedSubtaskResult).
	UserMessages []string `json:"user_messages,omitempty"`
	Note         string   `json:"note,omitempty"`
}

type SubtaskRunner interface {
	RunSubtask(ctx context.Context, req SubtaskRequest) (*SubtaskResult, error)
}

type SubtaskFunc func(ctx context.Context) (*SubtaskResult, error)

// SubagentUsage reports token counts and USD cost for a finished in-process sub-agent.
type SubagentUsage struct {
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
	CostUSD      float64
}

// SubagentStartInfo describes an in-process sub-agent starting via spawn.
type SubagentStartInfo struct {
	AgentID   string
	AgentType string
	Task      string
}

// SubagentEndInfo describes an in-process sub-agent finishing via spawn.
type SubagentEndInfo struct {
	AgentID     string
	AgentType   string
	Outcome     string
	LastMessage string
	Error       string
	Usage       *SubagentUsage
}

// SubagentHooks observe start and end boundaries of in-process sub-agents (spawn).
type SubagentHooks struct {
	OnStart func(ctx context.Context, info SubagentStartInfo)
	OnEnd   func(ctx context.Context, info SubagentEndInfo)
}

type inheritedSubagentHooksKey struct{}

type inheritedSubagentHooksHolder struct {
	hooks []SubagentHooks
}

func withInheritedSubagentHooks(ctx context.Context, hooks []SubagentHooks) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, inheritedSubagentHooksKey{}, inheritedSubagentHooksHolder{
		hooks: append([]SubagentHooks(nil), hooks...),
	})
}

func inheritedSubagentHooks(ctx context.Context) ([]SubagentHooks, bool) {
	if ctx == nil {
		return nil, false
	}
	holder, ok := ctx.Value(inheritedSubagentHooksKey{}).(inheritedSubagentHooksHolder)
	return holder.hooks, ok
}

// NotifySubagentStart invokes active SubagentHooks.OnStart callbacks from ctx (or fallback when ctx
// carries no engine-inherited hooks).
func NotifySubagentStart(ctx context.Context, fallback []SubagentHooks, info SubagentStartInfo) {
	hooks, ok := inheritedSubagentHooks(ctx)
	if !ok {
		hooks = fallback
	}
	for _, h := range hooks {
		if h.OnStart != nil {
			h.OnStart(ctx, info)
		}
	}
}

// NotifySubagentEnd invokes active SubagentHooks.OnEnd callbacks from ctx (or fallback when ctx
// carries no engine-inherited hooks).
func NotifySubagentEnd(ctx context.Context, fallback []SubagentHooks, info SubagentEndInfo) {
	hooks, ok := inheritedSubagentHooks(ctx)
	if !ok {
		hooks = fallback
	}
	for _, h := range hooks {
		if h.OnEnd != nil {
			h.OnEnd(ctx, info)
		}
	}
}

// SubagentTypeOf resolves the sub-agent's role identifier, when one is assigned.
func SubagentTypeOf(runCtx context.Context, role *WorkerRole) string {
	if worker := WorkerFromContext(runCtx); worker != nil {
		if id := strings.TrimSpace(worker.Role); id != "" {
			return id
		}
	}
	if role != nil {
		return strings.TrimSpace(role.ID)
	}
	return ""
}

// SubagentOutcomeOf classifies a finished sub-agent into "done", "error", or "cancelled".
func SubagentOutcomeOf(ctx context.Context, result *SubtaskResult, runErr error) string {
	if result != nil && strings.TrimSpace(result.Status) == SubtaskStatusDone && runErr == nil {
		return SubagentOutcomeDone
	}
	if (ctx != nil && ctx.Err() != nil) || errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) {
		return SubagentOutcomeCancelled
	}
	return SubagentOutcomeError
}

// SubagentOutputText extracts the sub-agent's final assistant message for SubagentEnd hooks.
func SubagentOutputText(result *SubtaskResult) string {
	if result == nil || strings.TrimSpace(result.Status) != SubtaskStatusDone || result.Output == nil {
		return ""
	}
	if s, ok := result.Output.(string); ok {
		return strings.TrimSpace(s)
	}
	b, err := json.Marshal(result.Output)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// SubagentUsageFromContext converts an agent.Context's recorded LLM metrics into SubagentUsage, or
// nil when no LLM rounds were recorded.
func SubagentUsageFromContext(agentCtx *Context) *SubagentUsage {
	if agentCtx == nil || agentCtx.Metrics == nil || agentCtx.Metrics.LLMRounds <= 0 {
		return nil
	}
	in := int64(max(0, agentCtx.Metrics.InputTokens))
	out := int64(max(0, agentCtx.Metrics.OutputTokens))
	tot := int64(max(0, agentCtx.Metrics.TotalTokens))
	if tot == 0 {
		tot = in + out
	}
	return &SubagentUsage{
		InputTokens:  in,
		OutputTokens: out,
		TotalTokens:  tot,
		CostUSD:      max(0.0, agentCtx.Metrics.TotalCostUSD),
	}
}

type subtaskRunnerContextKey struct{}
type subtaskDepthContextKey struct{}

func WithSubtaskRunnerContext(ctx context.Context, runner SubtaskRunner) context.Context {
	if runner == nil {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, subtaskRunnerContextKey{}, runner)
}

func SubtaskRunnerFromContext(ctx context.Context) (SubtaskRunner, bool) {
	if ctx == nil {
		return nil, false
	}
	runner, ok := ctx.Value(subtaskRunnerContextKey{}).(SubtaskRunner)
	return runner, ok && runner != nil
}

func WithSubtaskDepth(ctx context.Context, depth int) context.Context {
	if depth <= 0 {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, subtaskDepthContextKey{}, depth)
}

func SubtaskDepthFromContext(ctx context.Context) int {
	if ctx == nil {
		return 0
	}
	v, _ := ctx.Value(subtaskDepthContextKey{}).(int)
	if v < 0 {
		return 0
	}
	return v
}

// SubtaskProfileError reports why a subtask could not run on the model profile it selected, and
// tells the model what it can do instead.
func SubtaskProfileError(profile string, err error) error {
	return fmt.Errorf("model_profile %q: %w. Choose another profile, or omit model_profile to use the current model", strings.TrimSpace(profile), err)
}

// ValidateSubtaskStart reports an error when a run at ctx's depth may not start a subtask.
func ValidateSubtaskStart(ctx context.Context) error {
	if !CanStartSubtask(ctx) {
		return fmt.Errorf("subtask depth limit reached (max=%d)", SubtaskMaxDepth)
	}
	return nil
}

// CanStartSubtask reports whether a run at ctx's depth may start a subtask.
func CanStartSubtask(ctx context.Context) bool {
	return SubtaskDepthFromContext(ctx) < SubtaskMaxDepth
}

// SubtaskCanSpawn reports whether a subtask running with runCtx (the context from
// PrepareSubtaskContext) gets a spawn tool for req.
func SubtaskCanSpawn(runCtx context.Context, req SubtaskRequest) bool {
	return req.AllowSpawn && req.RunFunc == nil && CanStartSubtask(runCtx)
}

func BuildSubtaskTask(task string, outputSchema string) string {
	task = strings.TrimSpace(task)
	outputSchema = strings.TrimSpace(outputSchema)
	if outputSchema == "" {
		return task
	}
	var b strings.Builder
	b.WriteString(task)
	if task != "" {
		b.WriteString("\n\n")
	}
	b.WriteString("Final output requirement:\n")
	b.WriteString("- Your final answer MUST set `output` to a JSON value.\n")
	b.WriteString("- That JSON value must match `output_schema=")
	b.WriteString(outputSchema)
	b.WriteString("`.\n")
	b.WriteString("- Do not wrap the JSON value again.\n")
	return b.String()
}

// ErrSubtaskNeedsApproval ends a subtask whose tool call needs the user's approval: a subtask
// cannot pause for one.
var ErrSubtaskNeedsApproval = errors.New("a subtask cannot ask for the user's approval: the tool call needs it and did not run; call that tool directly from the parent task")

func SubtaskResultFromFinal(taskID string, outputSchema string, final *Final) *SubtaskResult {
	// A paused run is not a finished one.
	if isPending(final) {
		return FailedSubtaskResult(taskID, ErrSubtaskNeedsApproval)
	}
	outputSchema = strings.TrimSpace(outputSchema)
	if outputSchema != "" {
		return structuredSubtaskResultFromFinal(taskID, outputSchema, final)
	}

	result := &SubtaskResult{
		TaskID:       strings.TrimSpace(taskID),
		Status:       SubtaskStatusDone,
		Summary:      "subtask completed",
		OutputKind:   SubtaskOutputKindText,
		OutputSchema: "",
		Output:       "",
		Error:        "",
	}
	if final == nil || final.Output == nil {
		return result
	}

	switch v := final.Output.(type) {
	case string:
		out := strings.TrimSpace(v)
		result.OutputKind = SubtaskOutputKindText
		result.Output = out
		if summary := summarizeSubtaskText(out); summary != "" {
			result.Summary = summary
		}
	default:
		result.OutputKind = SubtaskOutputKindJSON
		result.OutputSchema = strings.TrimSpace(outputSchema)
		result.Output = v
		result.Summary = "subtask completed with structured output"
	}
	return result
}

func structuredSubtaskResultFromFinal(taskID string, outputSchema string, final *Final) *SubtaskResult {
	if final == nil || final.Output == nil {
		result := FailedSubtaskResult(taskID, fmt.Errorf("subtask output_schema %q requires JSON output", outputSchema))
		result.OutputSchema = outputSchema
		return result
	}

	value, err := normalizeStructuredSubtaskOutput(final.Output)
	if err != nil {
		result := FailedSubtaskResult(taskID, err)
		result.OutputSchema = outputSchema
		return result
	}

	return &SubtaskResult{
		TaskID:       strings.TrimSpace(taskID),
		Status:       SubtaskStatusDone,
		Summary:      "subtask completed with structured output",
		OutputKind:   SubtaskOutputKindJSON,
		OutputSchema: outputSchema,
		Output:       value,
		Error:        "",
	}
}

func FailedSubtaskResult(taskID string, err error) *SubtaskResult {
	msg := ""
	if err != nil {
		msg = strings.TrimSpace(err.Error())
	}
	summary := "subtask failed"
	if msg != "" {
		summary = textutil.TruncateRunes(msg, subtaskSummaryMaxChars)
	}
	return &SubtaskResult{
		TaskID:       strings.TrimSpace(taskID),
		Status:       SubtaskStatusFailed,
		Summary:      summary,
		OutputKind:   SubtaskOutputKindText,
		OutputSchema: "",
		Output:       "",
		Error:        msg,
	}
}

func summarizeSubtaskText(out string) string {
	out = strings.TrimSpace(out)
	if out == "" {
		return ""
	}
	line := out
	if idx := strings.IndexAny(line, "\r\n"); idx >= 0 {
		line = line[:idx]
	}
	return textutil.TruncateRunes(strings.TrimSpace(line), subtaskSummaryMaxChars)
}

func normalizeStructuredSubtaskOutput(raw any) (any, error) {
	if raw == nil {
		return nil, fmt.Errorf("subtask structured output is empty")
	}
	s, ok := raw.(string)
	if !ok {
		return raw, nil
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("subtask structured output is empty")
	}
	var value any
	if err := json.Unmarshal([]byte(s), &value); err != nil {
		return nil, fmt.Errorf("subtask output_schema requires JSON output, got non-JSON string")
	}
	return value, nil
}
