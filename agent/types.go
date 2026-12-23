package agent

import (
	"encoding/json"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

const (
	TypeToolCall    = "tool_call"
	TypePlan        = "plan"
	TypeFinal       = "final"
	TypeFinalAnswer = "final_answer"
)

type ToolCall struct {
	ID               string         `json:"tool_call_id,omitempty"`
	Type             string         `json:"tool_call_type,omitempty"`
	Thought          string         `json:"thought"`
	Name             string         `json:"tool_name"`
	Params           map[string]any `json:"tool_params"`
	RawArguments     string         `json:"raw_arguments,omitempty"`
	ThoughtSignature string         `json:"thought_signature,omitempty"`
	// ParentID is the activity ID of the codemode call that made this call from a script; empty
	// for a call the model made. It is never sent to the provider.
	ParentID string `json:"parent_tool_call_id,omitempty"`
}

type PlanStep struct {
	Step   string `json:"step"`
	Status string `json:"status,omitempty"` // pending|in_progress|completed
	// Note is what the step produced, in the agent's words: the text it wrote with its tool calls
	// when the step was done. It is sent to the user as a message.
	Note string `json:"note,omitempty"`
	// ToolCalls counts the tool calls made while the step was in progress. A step closes only
	// after it has made one, so a line announcing the step's work does not close it.
	ToolCalls int `json:"tool_calls,omitempty"`
}

type PlanSteps []PlanStep

func (s *PlanSteps) UnmarshalJSON(data []byte) error {
	// Accept both:
	//  - ["step 1", "step 2"]
	//  - [{"step":"step 1","status":"pending"}, ...]
	var asStrings []string
	if err := json.Unmarshal(data, &asStrings); err == nil {
		out := make([]PlanStep, 0, len(asStrings))
		for _, v := range asStrings {
			out = append(out, PlanStep{Step: v})
		}
		*s = out
		return nil
	}

	var asSteps []PlanStep
	if err := json.Unmarshal(data, &asSteps); err != nil {
		return err
	}
	*s = asSteps
	return nil
}

type Plan struct {
	Thought string    `json:"reasoning,omitempty"`
	Steps   PlanSteps `json:"steps,omitempty"`
}

type PlanStepUpdate struct {
	CompletedIndex int
	CompletedStep  string
	// CompletedNote is what the completed step produced, for the user; empty when it had none.
	CompletedNote string
	StartedIndex  int
	StartedStep   string
	Reason        string
}

type Final struct {
	Thought       string `json:"reasoning,omitempty"`
	Output        any    `json:"output,omitempty"`
	Plan          *Plan  `json:"plan,omitempty"`
	Reaction      string `json:"reaction,omitempty"`
	IsLightweight bool   `json:"is_lightweight,omitempty"`
}

type SteerSource interface {
	Drain() []string
	DrainAndClose() []string
	Close()
}

type AgentResponse struct {
	Type           string          `json:"type"`
	ToolCall       *ToolCall       `json:"tool_call,omitempty"`
	ToolCalls      []ToolCall      `json:"tool_calls,omitempty"`
	Plan           *Plan           `json:"plan,omitempty"`
	Final          *Final          `json:"final,omitempty"`
	FinalAnswer    *Final          `json:"final_answer,omitempty"`
	RawFinalAnswer json.RawMessage `json:"-"`
}

func (r *AgentResponse) FinalPayload() *Final {
	if r.Final != nil {
		return r.Final
	}
	return r.FinalAnswer
}

func (r *AgentResponse) PlanPayload() *Plan {
	return r.Plan
}

type Step struct {
	StepNumber     int
	Thought        string
	Action         string
	ActionInput    map[string]any
	InputUpdatedBy []string
	Observation    string
	Error          error
	Duration       time.Duration
}

type RunOptions struct {
	// SessionID identifies the conversation for provider caching across runs.
	SessionID string
	Model     string
	Scene     string
	History   []llm.Message
	Meta      map[string]any
	// AfterHistoryNotes are per-run user-role context messages appended immediately after
	// mister_morph_meta (alongside WithRunContext notes) and before CurrentMessage or task.
	// They sit after the history cache marker and are excluded from compaction summaries.
	AfterHistoryNotes []string
	// CurrentMessage, when set, is appended as the final user turn after meta and history.
	CurrentMessage *llm.Message
	// OnStream receives provider stream events for each model call in this run.
	OnStream llm.StreamHandler
	// ReasoningDetails requests readable reasoning from providers that support it.
	ReasoningDetails bool
	// SteerSource provides user input that arrived while this run was active.
	// Items are injected at safe checkpoints before model calls.
	SteerSource SteerSource
	// SkipTaskMessage suppresses appending task as a trailing user message.
	// Useful when the current user input is represented elsewhere and no raw task fallback should be added.
	SkipTaskMessage bool
	// ContextWindowTokens is resolved from the route selected for this run.
	ContextWindowTokens int64
	// ContextCheckpointStore persists the checkpoint for this conversation. A
	// run-local store is used when this is nil.
	ContextCheckpointStore ContextCheckpointStore
	// HistoryBoundaries aligns with History and identifies the external item
	// covered when that rendered history message is compacted.
	HistoryBoundaries []string
	// CurrentMessageBoundary identifies the current external inbound message.
	CurrentMessageBoundary string
	// DisableContextCompaction explicitly disables active and passive compaction
	// for this run. Awareness uses this option.
	DisableContextCompaction bool
	// ContextCompactionOnly forces one checkpoint compaction and returns without
	// making a main-loop model request. Conversation runtimes use it for
	// /ctx compact.
	ContextCompactionOnly bool
}
