package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/llm"
)

type resumeState struct {
	Version int `json:"v"`

	SessionID string `json:"session_id,omitempty"`
	RunID     string `json:"run_id"`
	Model     string `json:"model"`
	Scene     string `json:"scene,omitempty"`
	Step      int    `json:"step"`

	PlanRequired  bool `json:"plan_required"`
	ParseFailures int  `json:"parse_failures"`
	// FileWriteGuard keeps the requested-file completion guard's reminder counts across an
	// approval pause. Absent in older states, which resume with a fresh budget.
	FileWriteGuard fileWriteGuardState `json:"file_write_guard,omitzero"`

	// Reacted, StopHookContinues, InsightSilentSteps and InsightReminded keep the run's own
	// progress flags across an approval pause: that it reacted (so it may end with an empty
	// final), how often stop hooks kept it going, and its insight reminder. Absent in older
	// states, which resume with them unset.
	Reacted            bool `json:"reacted,omitempty"`
	StopHookContinues  int  `json:"stop_hook_continues,omitempty"`
	InsightSilentSteps int  `json:"insight_silent_steps,omitempty"`
	InsightReminded    bool `json:"insight_reminded,omitempty"`

	Messages    []llm.Message   `json:"messages"`
	ExtraParams map[string]any  `json:"extra_params,omitempty"`
	AgentCtx    contextSnapshot `json:"agent_ctx"`

	MetaMessageIndex        *int              `json:"meta_message_index,omitempty"`
	ContextMessageCount     int               `json:"context_message_count,omitempty"`
	FixedMessageCount       int               `json:"fixed_message_count,omitempty"`
	MessageBoundaries       map[int]string    `json:"message_boundaries,omitempty"`
	Checkpoint              ContextCheckpoint `json:"checkpoint,omitempty"`
	HasCheckpoint           bool              `json:"has_checkpoint,omitempty"`
	ContextWindowTokens     int64             `json:"context_window_tokens,omitempty"`
	ProtectedMessageIndexes map[int]struct{}  `json:"protected_message_indexes,omitempty"`
	LastMainInputTokens     int               `json:"last_main_input_tokens,omitempty"`
	LastMainMessageCount    int               `json:"last_main_message_count,omitempty"`
	HasLastMainInputTokens  bool              `json:"has_last_main_input_tokens,omitempty"`
	WireRatio               float64           `json:"wire_ratio,omitempty"`
	WireRatioSourceModel    string            `json:"wire_ratio_source_model,omitempty"`
	ModelFamilySwitched     bool              `json:"model_family_switched,omitempty"`
	ThrashState             string            `json:"thrash_state,omitempty"`
	SuspendedAtTokens       int               `json:"suspended_at_tokens,omitempty"`

	PendingTool pendingToolSnapshot `json:"pending_tool"`

	// VisibleTools and FoundTools keep tool search's state across an approval pause.
	VisibleTools []string `json:"visible_tools,omitempty"`
	FoundTools   []string `json:"found_tools,omitempty"`

	// WorkersAllocated counts the worker names given out before the pause, so workers
	// started after it get new names.
	WorkersAllocated int `json:"workers_allocated,omitempty"`
	// WorkerSeed is the seed the task's worker names and profile images come from, so workers
	// started after the pause continue the same random order. Absent in older states.
	WorkerSeed uint64 `json:"worker_seed,omitempty"`
	// WorkerNameSet is the name set the task's workers come from, so workers started after
	// the pause keep it even if the preference changed meanwhile. Absent in older states.
	WorkerNameSet string `json:"worker_name_set,omitempty"`
	// WorkerRoleSet is the role set the task's workers take their roles from, whole: each role's
	// prompt and model profile as they were when the task began, so workers started after the
	// pause get them even if the owner changed or deleted the set meanwhile. Absent for a task
	// on a name set, and in older states.
	WorkerRoleSet *WorkerRoleSet `json:"worker_role_set,omitempty"`
	// AgentMaxConcurrency is the task's snapshotted per-task worker concurrency limit, so a
	// resumed run keeps the limit it started with even if tools.agent_max_concurrency changed.
	AgentMaxConcurrency int `json:"agent_max_concurrency,omitempty"`
	// Workspace keeps the workspace the run switched to (workspace_use), so the resumed run goes
	// on there. Absent when the run never switched. Older states may also list "approved"
	// workspaces; that list is ignored.
	Workspace *pathroots.WorkspaceSwitchState `json:"workspace,omitempty"`
}

type pendingToolSnapshot struct {
	AssistantText      string     `json:"assistant_text"`
	AssistantTextAdded bool       `json:"assistant_text_added,omitempty"`
	ApprovalIdentity   string     `json:"approval_identity,omitempty"`
	ToolCall           ToolCall   `json:"tool_call"`
	RemainingToolCalls []ToolCall `json:"remaining_tool_calls,omitempty"`
	// Display is what an approval card lists instead of ToolCall's parameters, when the tool
	// described its approval (tools.ApprovalPreviewer).
	Display map[string]any `json:"display,omitempty"`
	// InputUpdatedBy preserves ordered plugin attribution when PreToolUse hooks updated ToolCall.Params.
	InputUpdatedBy []string `json:"input_updated_by,omitempty"`
}

type contextSnapshot struct {
	Task     string         `json:"task"`
	MaxSteps int            `json:"max_steps"`
	Plan     *Plan          `json:"plan,omitempty"`
	Metrics  *Metrics       `json:"metrics,omitempty"`
	Steps    []stepSnapshot `json:"steps,omitempty"`
	Insights []string       `json:"insights,omitempty"`
}

type stepSnapshot struct {
	StepNumber     int            `json:"step"`
	Thought        string         `json:"thought,omitempty"`
	Action         string         `json:"action,omitempty"`
	ActionInput    map[string]any `json:"action_input,omitempty"`
	InputUpdatedBy []string       `json:"input_updated_by,omitempty"`
	Observation    string         `json:"observation,omitempty"`
	Error          string         `json:"error,omitempty"`
	DurationMs     int64          `json:"duration_ms,omitempty"`
}

func snapshotFromContext(c *Context) contextSnapshot {
	if c == nil {
		return contextSnapshot{}
	}
	out := contextSnapshot{
		Task:     c.Task,
		MaxSteps: c.MaxSteps,
		Plan:     c.Plan,
		Metrics:  c.Metrics,
		Insights: append([]string(nil), c.Insights...),
	}
	if len(c.Steps) == 0 {
		return out
	}
	steps := make([]stepSnapshot, 0, len(c.Steps))
	for _, s := range c.Steps {
		var errStr string
		if s.Error != nil {
			errStr = s.Error.Error()
		}
		steps = append(steps, stepSnapshot{
			StepNumber:     s.StepNumber,
			Thought:        s.Thought,
			Action:         s.Action,
			ActionInput:    s.ActionInput,
			InputUpdatedBy: append([]string(nil), s.InputUpdatedBy...),
			Observation:    s.Observation,
			Error:          errStr,
			DurationMs:     s.Duration.Milliseconds(),
		})
	}
	out.Steps = steps
	return out
}

func contextFromSnapshot(s contextSnapshot) *Context {
	c := NewContext(s.Task, s.MaxSteps)
	c.Plan = s.Plan
	c.Insights = append([]string(nil), s.Insights...)
	if s.Metrics != nil {
		c.Metrics = s.Metrics
	}
	for _, ss := range s.Steps {
		var err error
		if ss.Error != "" {
			err = errors.New(ss.Error)
		}
		c.Steps = append(c.Steps, Step{
			StepNumber:     ss.StepNumber,
			Thought:        ss.Thought,
			Action:         ss.Action,
			ActionInput:    ss.ActionInput,
			InputUpdatedBy: append([]string(nil), ss.InputUpdatedBy...),
			Observation:    ss.Observation,
			Error:          err,
			Duration:       time.Duration(ss.DurationMs) * time.Millisecond,
		})
	}
	return c
}

// finishedResumeState is what stays of a resume state once its approval can no longer be resumed:
// the invocation an approval card lists (PendingApprovalToolFromResumeState), without the paused
// run. Parameters the tool described for the card (Display) stand in for the real ones.
func finishedResumeState(rs resumeState) resumeState {
	kept := pendingToolSnapshot{
		ToolCall:       ToolCall{Name: rs.PendingTool.ToolCall.Name},
		Display:        rs.PendingTool.Display,
		InputUpdatedBy: append([]string(nil), rs.PendingTool.InputUpdatedBy...),
	}
	if kept.Display == nil {
		kept.ToolCall.Params = rs.PendingTool.ToolCall.Params
	}
	return resumeState{RunID: rs.RunID, Model: rs.Model, PendingTool: kept}
}

func marshalResumeState(st resumeState) ([]byte, error) {
	st.Version = 2
	return json.Marshal(st)
}

func unmarshalResumeState(b []byte) (resumeState, error) {
	var st resumeState
	if err := json.Unmarshal(b, &st); err != nil {
		return resumeState{}, err
	}
	if st.Version < 0 || st.Version > 2 {
		return resumeState{}, fmt.Errorf("unsupported resume_state version: %d", st.Version)
	}
	if st.Version < 2 {
		st.MetaMessageIndex = nil
		st.ContextMessageCount = 0
	} else {
		if st.FixedMessageCount < 0 || st.FixedMessageCount > len(st.Messages) {
			return resumeState{}, fmt.Errorf("invalid fixed message count")
		}
		if err := validateMetaMessageIndex(st.Messages, st.FixedMessageCount, st.MetaMessageIndex); err != nil {
			return resumeState{}, err
		}
		if err := validateContextMessages(st.Messages, st.MetaMessageIndex, st.ContextMessageCount); err != nil {
			return resumeState{}, err
		}
		for index := range st.MessageBoundaries {
			if index < 0 || index >= len(st.Messages) {
				return resumeState{}, fmt.Errorf("invalid history boundary index %d", index)
			}
		}
		for index := range st.ProtectedMessageIndexes {
			if index < 0 || index >= len(st.Messages) {
				return resumeState{}, fmt.Errorf("invalid protected message index %d", index)
			}
		}
	}
	return st, nil
}

// validateContextMessages checks that the count messages after the metadata are context messages:
// user messages with text and nothing else.
func validateContextMessages(messages []llm.Message, meta *int, count int) error {
	if count == 0 {
		return nil
	}
	if count < 0 || meta == nil || *meta+count >= len(messages) {
		return fmt.Errorf("invalid context message count %d", count)
	}
	for i := *meta + 1; i <= *meta+count; i++ {
		m := messages[i]
		if m.Role != "user" || m.Content == "" || len(m.Parts) != 0 || len(m.ToolCalls) != 0 || m.ToolCallID != "" {
			return fmt.Errorf("invalid context message at %d", i)
		}
	}
	return nil
}

func validateMetaMessageIndex(messages []llm.Message, fixed int, index *int) error {
	if index == nil {
		return nil
	}
	if *index < fixed || *index >= len(messages) || *index < 1 {
		return fmt.Errorf("invalid runtime metadata index %d", *index)
	}
	m := messages[*index]
	if m.Role != "user" || m.Content == "" || len(m.Parts) != 0 || len(m.ToolCalls) != 0 || m.ToolCallID != "" {
		return fmt.Errorf("invalid runtime metadata message at %d", *index)
	}
	return nil
}
