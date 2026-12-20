package taskdomain

import (
	"context"
	"errors"
	"strings"
	"time"
)

type TaskStatus string

const (
	TaskQueued   TaskStatus = "queued"
	TaskRunning  TaskStatus = "running"
	TaskPending  TaskStatus = "pending"
	TaskDone     TaskStatus = "done"
	TaskFailed   TaskStatus = "failed"
	TaskCanceled TaskStatus = "canceled"
)

type FileReference struct {
	DirName string `json:"dir_name"`
	Path    string `json:"path"`
}

type TaskConversation struct {
	ConversationID   string            `json:"conversation_id,omitempty"`
	ConversationType string            `json:"conversation_type,omitempty"`
	Participants     []TaskParticipant `json:"participants,omitempty"`
	// Audience is who could hear the task, in audience.Audience's stored form. The journal records
	// it, so journal search can show a task only to those who could hear it.
	Audience string `json:"audience,omitempty"`
}

type TaskParticipant struct {
	ID       string `json:"id"`
	Nickname string `json:"nickname,omitempty"`
}

func EndedByCancellation(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	message := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(message, "context deadline exceeded") || strings.Contains(message, "context canceled")
}

// FileAttachment refers to durable received content without exposing its source path.
type FileAttachment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type"`
}

type TaskInfo struct {
	Attachments       []FileAttachment  `json:"attachments,omitempty"`
	ID                string            `json:"id"`
	Status            TaskStatus        `json:"status"`
	Task              string            `json:"task"`
	Model             string            `json:"model"`
	LLMProfile        string            `json:"llm_profile,omitempty"`
	Timeout           string            `json:"timeout"`
	CreatedAt         time.Time         `json:"created_at"`
	StartedAt         *time.Time        `json:"started_at,omitempty"`
	PendingAt         *time.Time        `json:"pending_at,omitempty"`
	ResumedAt         *time.Time        `json:"resumed_at,omitempty"`
	FinishedAt        *time.Time        `json:"finished_at,omitempty"`
	ApprovalRequestID string            `json:"approval_request_id,omitempty"`
	Error             string            `json:"error,omitempty"`
	Result            any               `json:"result,omitempty"`
	TopicID           string            `json:"topic_id,omitempty"`
	SteerTargetTaskID string            `json:"steer_target_task_id,omitempty"`
	FileReferences    []FileReference   `json:"file_references,omitempty"`
	Conversation      *TaskConversation `json:"conversation,omitempty"`
	// UserReaction is the Console agent's single reaction to this task's originating message.
	UserReaction string `json:"user_reaction,omitempty"`
	// AwaitingAnswer is set on a running task whose run waits on the person's answer to a question
	// it asked (ask_user). The task routes fill it in from the live run; it is never stored.
	AwaitingAnswer bool `json:"awaiting_answer,omitempty"`
}

type TaskTrigger struct {
	Source  string `json:"source,omitempty"`
	Event   string `json:"event,omitempty"`
	Ref     string `json:"ref,omitempty"`
	TraceID string `json:"trace_id,omitempty"`
}

type TopicInfo struct {
	ID              string `json:"id"`
	Title           string `json:"title,omitempty"`
	Icon            string `json:"icon,omitempty"`
	TitleCustomized bool   `json:"title_customized,omitempty"`
	// JobID is the job whose runs the topic holds (a TODO item's topic), and "" for any other
	// topic. The topic keeps its own ID and each run its own task ID; the job's ID is only this
	// link. A topic recorded before the link existed gets it from its "_cron_<job id>" ID.
	JobID string `json:"job_id,omitempty"`
	// StartedFrom is the topic whose run started this one as a work thread (the Solo topic,
	// "_solo"), and "" for a topic a person started.
	StartedFrom string `json:"started_from,omitempty"`
	// ModelProfile is the LLM profile assigned to a work thread when Solo started it, and ""
	// when none was assigned. Every task in the thread that names no profile of its own runs on
	// it while the config still has it as a text-capable profile.
	ModelProfile string `json:"model_profile,omitempty"`
	// Incognito marks a Console topic that leaves nothing behind: it is kept in memory only, out
	// of the journal, and goes with its history when it is left (daemonruntime's
	// console_store_incognito.go).
	Incognito bool `json:"incognito,omitempty"`
	// Avatar is who works in the topic: the agent's avatar there, with its name and profile image
	// (topic_avatar.go). A topic recorded before avatars gets the one its ID gives.
	Avatar *TopicAvatar `json:"avatar,omitempty"`
	Tags   []string     `json:"tags,omitempty"`
	// Plugins are the plugins loaded in the topic, by name, in the order they were loaded: the
	// ones whose pages the Console offers beside the conversation (topic_plugins.go). A topic whose
	// list was never set has none (nil, left out); one whose plugins were all unloaded has an
	// empty list, so a reader can tell the two apart.
	Plugins []string `json:"plugins,omitzero"`
	// Coder binds the topic to a direct coding-CLI session (codex, claude, agy, grok) when non-nil.
	Coder               *TopicCoder `json:"coder,omitempty"`
	TitleRevision       uint64      `json:"title_revision,omitempty"`
	LLMTitleGeneratedAt *time.Time  `json:"llm_title_generated_at,omitempty"`
	// LLMProvider and LLMModel are what a TODO item's latest run used, kept here because a one-time
	// item is gone once it has run.
	LLMProvider string     `json:"llm_provider,omitempty"`
	LLMModel    string     `json:"llm_model,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	DeletedAt   *time.Time `json:"deleted_at,omitempty"`
}

func ParseTaskStatus(raw string) (TaskStatus, bool) {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "":
		return "", true
	case string(TaskQueued):
		return TaskQueued, true
	case string(TaskRunning):
		return TaskRunning, true
	case string(TaskPending):
		return TaskPending, true
	case string(TaskDone):
		return TaskDone, true
	case string(TaskFailed):
		return TaskFailed, true
	case string(TaskCanceled):
		return TaskCanceled, true
	default:
		return "", false
	}
}

func NormalizeTaskTrigger(trigger TaskTrigger) TaskTrigger {
	return TaskTrigger{
		Source:  strings.TrimSpace(trigger.Source),
		Event:   strings.TrimSpace(trigger.Event),
		Ref:     strings.TrimSpace(trigger.Ref),
		TraceID: strings.TrimSpace(trigger.TraceID),
	}
}

func HasTaskTrigger(trigger TaskTrigger) bool {
	return strings.TrimSpace(trigger.Source) != "" ||
		strings.TrimSpace(trigger.Event) != "" ||
		strings.TrimSpace(trigger.Ref) != "" ||
		strings.TrimSpace(trigger.TraceID) != ""
}

func NormalizeTaskConversation(conversation *TaskConversation) *TaskConversation {
	if conversation == nil {
		return nil
	}
	normalized := &TaskConversation{
		ConversationID:   strings.TrimSpace(conversation.ConversationID),
		ConversationType: strings.ToLower(strings.TrimSpace(conversation.ConversationType)),
		Audience:         strings.TrimSpace(conversation.Audience),
	}
	seen := make(map[string]bool, len(conversation.Participants))
	for _, participant := range conversation.Participants {
		participant.ID = strings.TrimSpace(participant.ID)
		participant.Nickname = strings.TrimSpace(participant.Nickname)
		if participant.ID == "" || seen[participant.ID] {
			continue
		}
		seen[participant.ID] = true
		normalized.Participants = append(normalized.Participants, participant)
	}
	if normalized.ConversationID == "" && normalized.ConversationType == "" && len(normalized.Participants) == 0 && normalized.Audience == "" {
		return nil
	}
	return normalized
}
