package agent

import (
	"context"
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

// SteerCheckpoint says where a run stands when it takes steered input in.
type SteerCheckpoint int

const (
	// SteerCheckpointStep: before a step's model request.
	SteerCheckpointStep SteerCheckpoint = iota
	// SteerCheckpointFinal: the model gave its final answer.
	SteerCheckpointFinal
	// SteerCheckpointClose: the run takes its last input; the source closes.
	SteerCheckpointClose
)

// SteerItem is one steered input as a run takes it in.
type SteerItem struct {
	Input string
	// Sidecar is set when a steer reply was already written to the person for the input, by a
	// run beside this one. Reply is that reply, and Tools what it did (one summary per call).
	Sidecar bool
	Reply   string
	Tools   []string
	// Handled is set when the steer reply answered or dispatched the input in full: this run is
	// told of it for continuity only, and must not answer it or repeat its actions.
	Handled bool
}

// SettledSteerSource is a SteerSource whose inputs may still have a steer reply being written for
// them. DrainSettled waits for those to settle (until ctx ends, or the source gives up on them),
// then returns the settled inputs; at SteerCheckpointClose it also closes the source. A run asks
// it instead of Drain and DrainAndClose.
type SettledSteerSource interface {
	SteerSource
	DrainSettled(ctx context.Context, at SteerCheckpoint) []SteerItem
}

// RunPrefix is the cached prefix of a run's requests: what its first model request really sends
// before mister_morph_meta (the system prompt, the checkpoint and the history, as compacted for
// that request) and its tools, with the
// request fields a provider's cache key is derived from. A run started with RunOptions.Prefix
// sends the same bytes there.
type RunPrefix struct {
	SessionID        string
	Model            string
	Scene            string
	Messages         []llm.Message
	Tools            []llm.Tool
	ReasoningDetails bool
	// ContextWindowTokens is the window of the run's route.
	ContextWindowTokens int64

	fixedMessageCount int
	hasCheckpoint     bool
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
	// OnPrefix, when set, is given the run's cached prefix as its first model request sends it,
	// just before that request: after the hooks and any compaction of the context that come
	// first. It is called again when that first request is sent again after a compaction.
	OnPrefix func(RunPrefix)
	// Prefix, when set, is another run's cached prefix this run starts from instead of building
	// its own system prompt, checkpoint, history and tools: Model, Scene, SessionID, History and
	// ContextCheckpointStore are not read, and the context is not compacted. Meta, the engine's
	// context notes (WithRunContext, found with the prefix's history), AfterHistoryNotes and
	// CurrentMessage follow it as in any run.
	Prefix *RunPrefix
	// NoApprovals refuses a tool call that needs the user's approval instead of pausing the run
	// for it.
	NoApprovals bool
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
