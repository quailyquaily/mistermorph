package daemonruntime

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
)

type TaskStatus = taskdomain.TaskStatus

const (
	TaskQueued   = taskdomain.TaskQueued
	TaskRunning  = taskdomain.TaskRunning
	TaskPending  = taskdomain.TaskPending
	TaskDone     = taskdomain.TaskDone
	TaskFailed   = taskdomain.TaskFailed
	TaskCanceled = taskdomain.TaskCanceled
)

// OperationRequest carries task options for topic clear, compact and workspace init.
// Only workspace init accepts topic_id, workspace_dir and force.
type OperationRequest struct {
	TopicID      string       `json:"topic_id,omitempty"`
	WorkspaceDir string       `json:"workspace_dir,omitempty"`
	Force        bool         `json:"force,omitempty"`
	Model        string       `json:"model,omitempty"`
	LLMProfile   string       `json:"llm_profile,omitempty"`
	Timeout      string       `json:"timeout,omitempty"`
	Trigger      *TaskTrigger `json:"trigger,omitempty"`
}

type SubmitTaskRequest struct {
	Task           string          `json:"task"`
	Model          string          `json:"model,omitempty"`
	LLMProfile     string          `json:"llm_profile,omitempty"`
	Timeout        string          `json:"timeout,omitempty"` // time.ParseDuration; optional
	TopicID        string          `json:"topic_id,omitempty"`
	TopicTitle     string          `json:"topic_title,omitempty"`
	WorkspaceDir   string          `json:"workspace_dir,omitempty"`
	FileReferences []FileReference `json:"file_references,omitempty"`
	Trigger        *TaskTrigger    `json:"trigger,omitempty"`
	// SteerTargetChildID sends Task to a child the topic's running task started with spawn (its
	// worker ID, such as "worker-2", or its subtask ID), at any depth, instead of to the task: the
	// child takes it in at its next step. A child that cannot take it is refused with a
	// SteerRejectedError, and nothing is sent.
	SteerTargetChildID string `json:"steer_target_child_id,omitempty"`
	// Incognito starts the new topic this task brings into being (no TopicID) as an incognito
	// one: kept in memory only, out of the journal and the memories, on the `privacy` route's
	// model, and gone with its history when it is left. It changes nothing in an existing topic.
	Incognito bool `json:"incognito,omitempty"`
	// Coder starts a new topic (when TopicID is empty) as a direct coding-CLI session
	// ("codex", "claude", "agy", or "grok") without outer LLM turns.
	Coder string `json:"coder,omitempty"`
	// CoderBypassApprovals optionally overrides the initial approval policy of a new direct-coder topic.
	CoderBypassApprovals *bool `json:"coder_bypass_approvals,omitempty"`
	// StartedFrom marks a new topic (when TopicID is empty) as a work thread started from that
	// origin topic (Solo "_solo" or an ordinary topic).
	StartedFrom string `json:"started_from,omitempty"`
	// Role assigns an explicit role (including qualified "<set>/<role>" such as "plugin:<plugin>/<role>")
	// when creating a new topic (TopicID is empty).
	Role string `json:"role,omitempty"`

	Think bool `json:"think,omitempty"`
	// Operation is set by dedicated routes and never decoded from user JSON.
	Operation chatcommands.TaskOperation `json:"-"`
}

type FileReference = taskdomain.FileReference

type SubmitTaskResponse struct {
	ID                string     `json:"id"`
	Status            TaskStatus `json:"status"`
	TopicID           string     `json:"topic_id,omitempty"`
	SteerTargetTaskID string     `json:"steer_target_task_id,omitempty"`
	// For a message sent to a child (SubmitTaskRequest.SteerTargetChildID): ID is the running
	// task's, SteerTargetChildID the child's worker ID, SteerTargetChildTaskID its subtask ID, and
	// SteerStatus "queued" (the live stream reports it applied).
	SteerTargetChildID     string `json:"steer_target_child_id,omitempty"`
	SteerTargetChildTaskID string `json:"steer_target_child_task_id,omitempty"`
	SteerTargetChildName   string `json:"steer_target_child_name,omitempty"`
	SteerStatus            string `json:"steer_status,omitempty"`
}

// SteerRejectedError refuses a message sent to a child of a running task: Code says why
// (no_active_run, child_not_found, child_finished, child_unsupported, stopping, full, empty). The
// routes answer it with 409 and {"error", "code", "task_id", "child_id", "child_name"}.
type SteerRejectedError struct {
	Code      string `json:"code"`
	Message   string `json:"error"`
	TaskID    string `json:"task_id,omitempty"`
	ChildID   string `json:"child_id,omitempty"`
	ChildName string `json:"child_name,omitempty"`
}

func (e *SteerRejectedError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// ReplaceTaskRequest edits the person's message TaskID of topic TopicID: Task is the new text,
// which runs in place of the message and everything after it. The message's attached files go
// with the new text; the other fields are a submission's (SubmitTaskRequest).
type ReplaceTaskRequest struct {
	TaskID     string       `json:"-"`
	Task       string       `json:"task"`
	TopicID    string       `json:"topic_id"`
	Model      string       `json:"model,omitempty"`
	LLMProfile string       `json:"llm_profile,omitempty"`
	Timeout    string       `json:"timeout,omitempty"`
	Trigger    *TaskTrigger `json:"trigger,omitempty"`
}

// ReplaceTaskResponse is the task that runs the edited message (ID), and the tasks the edit
// dropped: the edited message's own (ReplacedTaskID) and every later one (RemovedTaskIDs, newest
// first, the edited one included).
type ReplaceTaskResponse struct {
	ID             string     `json:"id"`
	Status         TaskStatus `json:"status"`
	TopicID        string     `json:"topic_id"`
	ReplacedTaskID string     `json:"replaced_task_id"`
	RemovedTaskIDs []string   `json:"removed_task_ids"`
}

type CreateTopicRequest struct {
	Title        string `json:"title,omitempty"`
	Role         string `json:"role,omitempty"`
	Coder        string `json:"coder,omitempty"`
	ModelProfile string `json:"model_profile,omitempty"`
	WorkspaceDir string `json:"workspace_dir,omitempty"`
}

type UpdateTopicCoderRequest struct {
	BypassApprovals *bool `json:"bypass_approvals,omitempty"`
	ResetSession    bool  `json:"reset_session,omitempty"`
}

type StopTaskRequest struct {
	TaskID  string `json:"task_id,omitempty"`
	TopicID string `json:"topic_id,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// AnswerQuestionRequest answers question QuestionID of task TaskID: with typed Text when set,
// otherwise with its choice at Option.
type AnswerQuestionRequest struct {
	TaskID     string `json:"-"`
	QuestionID string `json:"question_id"`
	Option     int    `json:"option"`
	Text       string `json:"text,omitempty"`
}

// AnswerElevationRequest answers approval ElevationID of task TaskID: a decline, or the sudo
// password (docs/tools.md). The password is protected by
// the connection alone: HTTPS, loopback, an SSH tunnel or a VPN.
type AnswerElevationRequest struct {
	TaskID      string `json:"-"`
	ElevationID string `json:"elevation_id"`
	Decline     bool   `json:"decline,omitempty"`
	Password    string `json:"password,omitempty"`
	// Client is "web", "desktop" or "chat", as the client says, for the audit log.
	Client string `json:"client,omitempty"`
	// Remote is the client's address, for the audit log. The server sets it, never the client.
	Remote string `json:"-"`
}

type AnswerElevationResponse struct {
	// Accepted is false when the approval is no longer open: answered, expired, or its task ended.
	Accepted bool `json:"accepted"`
}

type AnswerQuestionResponse struct {
	// Answered is false when the question is no longer open: answered, expired, or its task ended.
	Answered bool   `json:"answered"`
	Answer   string `json:"answer,omitempty"`
}

type StopTaskResponse struct {
	Status   string `json:"status"`
	Found    bool   `json:"found"`
	TaskID   string `json:"task_id,omitempty"`
	TopicID  string `json:"topic_id,omitempty"`
	Progress string `json:"progress,omitempty"`
	Message  string `json:"message,omitempty"`
}

type ApprovalListFunc func(ctx context.Context, req ApprovalListRequest) (ApprovalListResponse, error)
type ApprovalGetFunc func(ctx context.Context, approvalRequestID string) (ApprovalInfo, bool, error)
type ApprovalDecisionFunc func(ctx context.Context, req ApprovalDecisionRequest) (ApprovalDecisionResponse, error)

type ApprovalListRequest struct {
	Status string
	Limit  int
}

type ApprovalInfo struct {
	ApprovalRequestID     string         `json:"approval_request_id"`
	TaskID                string         `json:"task_id,omitempty"`
	RunID                 string         `json:"run_id,omitempty"`
	Status                string         `json:"status"`
	ToolName              string         `json:"tool_name,omitempty"`
	ToolParams            map[string]any `json:"tool_params,omitempty"`
	InputUpdatedBy        []string       `json:"input_updated_by,omitempty"`
	ActionSummaryRedacted string         `json:"action_summary_redacted,omitempty"`
	Reasons               []string       `json:"reasons,omitempty"`
	Runtime               string         `json:"runtime,omitempty"`
	Target                string         `json:"target,omitempty"`
	TopicID               string         `json:"topic_id,omitempty"`
	CreatedAt             time.Time      `json:"created_at"`
	ExpiresAt             time.Time      `json:"expires_at"`
	PendingAt             *time.Time     `json:"pending_at,omitempty"`
	// SkillPreview is, for a skill_install call, the preview it would install (skillinstall.Preview):
	// source, review, every risk and the files. Absent when that preview has expired.
	SkillPreview json.RawMessage `json:"skill_preview,omitempty"`
	// PluginPreview is, for a plugin_install call, the preview it would install (plugins.Preview):
	// source, skills and every hook command. Absent when that preview has expired.
	PluginPreview json.RawMessage `json:"plugin_preview,omitempty"`
}

type ApprovalListResponse struct {
	Items []ApprovalInfo `json:"items"`
	Limit int            `json:"limit,omitempty"`
}

type ApprovalDecisionRequest struct {
	ApprovalRequestID string `json:"approval_request_id,omitempty"`
	Actor             string `json:"actor,omitempty"`
	Note              string `json:"note,omitempty"`
}

type ApprovalDecisionResponse struct {
	ApprovalRequestID string `json:"approval_request_id"`
	TaskID            string `json:"task_id,omitempty"`
	Status            string `json:"status"`
	Resumed           bool   `json:"resumed"`
	Error             string `json:"error,omitempty"`
}

type TaskInfo = taskdomain.TaskInfo

type TaskTrigger = taskdomain.TaskTrigger

type TopicInfo = taskdomain.TopicInfo

// TopicAvatar is who works in a topic (taskdomain.TopicAvatar).
type TopicAvatar = taskdomain.TopicAvatar

// TopicCoder binds a topic directly to a coding CLI session (taskdomain.TopicCoder).
type TopicCoder = taskdomain.TopicCoder

const (
	ConsoleDefaultTopicID      = "default"
	ConsoleDefaultTopicTitle   = "Default"
	ConsoleAwarenessTopicID    = "_awareness"
	ConsoleAwarenessTopicTitle = "Awareness"
	// ConsoleSoloTopicID is the Solo conversation: the owner's one pinned conversation of the
	// agent, which answers there and starts work threads (ordinary topics) for longer work.
	ConsoleSoloTopicID    = "_solo"
	ConsoleSoloTopicTitle = "Solo"
	// AgentLinkTopicPrefix starts the ID of the topic that holds what another agent sends this one
	// over Agent Link: one topic per agent, named after it, kept apart from the person's own topics.
	AgentLinkTopicPrefix = "_agentlink_"
	// CronTopicPrefix starts the ID of a TODO item's topic, which holds that item's runs.
	CronTopicPrefix = "_cron_"
)

// CronTopicID is the topic of the TODO (cron) item with this ID.
func CronTopicID(taskID string) string {
	return CronTopicPrefix + strings.TrimSpace(taskID)
}

// CronTopicJobID is the ID of the job whose topic is id, or "" when id is not a job's topic.
func CronTopicJobID(id string) string {
	if !IsCronTopicID(id) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(id), CronTopicPrefix))
}

// IsCronTopicID reports whether id is a TODO item's topic.
func IsCronTopicID(id string) bool {
	id = strings.TrimSpace(id)
	return strings.HasPrefix(id, CronTopicPrefix) && len(id) > len(CronTopicPrefix)
}

const (
	// CronRunTriggerEvent is the trigger event of a TODO (cron) item's run.
	CronRunTriggerEvent = "awareness_cron"
	// CronRunTriggerRefSchedule and CronRunTriggerRefManual tell, in a TODO item's run's trigger,
	// whether its schedule fired the run or a person asked for it to run now.
	CronRunTriggerRefSchedule = "schedule"
	CronRunTriggerRefManual   = "manual"
)

// IsCronRunTrigger reports whether trigger is that of a TODO item's run, scheduled or manual.
func IsCronRunTrigger(trigger TaskTrigger) bool {
	return strings.TrimSpace(trigger.Event) == CronRunTriggerEvent
}

// AgentLinkTopicID is the topic of the agent with this Agent Link instance ID.
func AgentLinkTopicID(instanceID string) string {
	return AgentLinkTopicPrefix + strings.TrimSpace(instanceID)
}

// IsAgentLinkTopicID reports whether id is an Agent Link agent's topic.
func IsAgentLinkTopicID(id string) bool {
	id = strings.TrimSpace(id)
	return strings.HasPrefix(id, AgentLinkTopicPrefix) && len(id) > len(AgentLinkTopicPrefix)
}

// TopicTitleSuggestion is a generated title (and the icon generated with it) that nothing has saved.
type TopicTitleSuggestion struct {
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
}

// TopicRenamable reports whether a person can name a topic themselves: their own topics only. The
// reserved topics keep the runtime's titles, and a TODO item's topic follows the item's title.
func TopicRenamable(id string) bool {
	id = strings.TrimSpace(id)
	return id != "" && !IsReservedTopicID(id)
}

// TopicNameRegenerable reports whether a topic's generated naming can be redone: any topic of the
// person's, and a TODO item's, where it is the icon alone (see CompleteTopicTitleRegeneration).
func TopicNameRegenerable(id string) bool {
	return !IsReservedTopicID(id) || IsCronTopicID(id)
}

// IsReservedTopicID reports whether id is a topic the runtime keeps for itself: the default topic,
// Awareness, Solo, the Agent Link agents' topics and the TODO items' topics. Their titles are fixed (a
// TODO item's topic follows the item's title), and a person does not start chats in the Agent
// Link ones.
func IsReservedTopicID(id string) bool {
	id = strings.TrimSpace(id)
	return id == ConsoleDefaultTopicID || id == ConsoleAwarenessTopicID || id == ConsoleSoloTopicID || IsAgentLinkTopicID(id) || IsCronTopicID(id)
}

// IsSoloTopicID reports whether id is the Solo conversation.
func IsSoloTopicID(id string) bool {
	return strings.TrimSpace(id) == ConsoleSoloTopicID
}

const (
	// TaskOutcomeResult, TaskOutcomeNothing and TaskOutcomeProblem are what a scheduled TODO run
	// that ended done came to, as the decision route judged it: it did or found something, it found
	// nothing to do, or it could not do its job. A task's result keeps the answer under
	// TaskResultOutcomeKey, beside "final"; a run that was not checked has none.
	TaskOutcomeResult  = "result"
	TaskOutcomeNothing = "nothing"
	TaskOutcomeProblem = "problem"

	TaskResultOutcomeKey = "outcome"
)

// TaskOutcome returns the outcome recorded in a task's result, or "" when it has none.
func TaskOutcome(info TaskInfo) string {
	result, ok := info.Result.(map[string]any)
	if !ok {
		return ""
	}
	outcome, _ := result[TaskResultOutcomeKey].(string)
	switch outcome = strings.TrimSpace(outcome); outcome {
	case TaskOutcomeResult, TaskOutcomeNothing, TaskOutcomeProblem:
		return outcome
	}
	return ""
}

// IsQuietTask reports whether the task is a run that ended done and found nothing to do. Such a
// run is kept and shown folded: it does not move its topic up, mark it unread or notify.
func IsQuietTask(info TaskInfo) bool {
	return info.Status == TaskDone && TaskOutcome(info) == TaskOutcomeNothing
}

// isScheduledCronRunTrigger reports whether trigger is that of a run a TODO item's schedule fired.
func isScheduledCronRunTrigger(trigger TaskTrigger) bool {
	return IsCronRunTrigger(trigger) && strings.TrimSpace(trigger.Ref) == CronRunTriggerRefSchedule
}
