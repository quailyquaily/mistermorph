package taskdomain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
)

const (
	JournalDomain = "task"

	JournalTypeTaskUpsert = "task_upsert"
	JournalTypeTaskUpdate = "task_update"
	// JournalTypeTaskReplace records an edited message: in one event, the task that replaces the
	// edited one (Task) and every task of the topic it drops, the edited one and all after it
	// (RemovedTaskIDs). A reader that does not know the type skips the whole event.
	JournalTypeTaskReplace = "task_replace"

	JournalTypeTopicUpsert       = "topic_upsert"
	JournalTypeTopicTitleUpdated = "topic_title_updated"
	JournalTypeTopicTagsUpdated  = "topic_tags_updated"
	// JournalTypeTopicPluginsUpdated records the plugins loaded in a topic. A reader that does
	// not know the type skips the event.
	JournalTypeTopicPluginsUpdated = "topic_plugins_updated"
	// JournalTypeTopicCoderUpdated records direct-coder session state updates for a topic.
	JournalTypeTopicCoderUpdated = "topic_coder_updated"
	JournalTypeTopicDeleted      = "topic_deleted"
)

type JournalPayload struct {
	At      time.Time    `json:"at"`
	Target  string       `json:"target,omitempty"`
	Trigger *TaskTrigger `json:"trigger,omitempty"`
	Task    *TaskInfo    `json:"task,omitempty"`
	Topic   *TopicInfo   `json:"topic,omitempty"`
	// RemovedTaskIDs are the tasks a task_replace event drops.
	RemovedTaskIDs []string `json:"removed_task_ids,omitempty"`
}

func NewJournal(dir string) (*domainjournal.Journal, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, fmt.Errorf("journal dir is required")
	}
	return domainjournal.New(domainjournal.JournalOptions{
		Dir:           dir,
		SyncEachWrite: true,
	})
}

func AppendJournalEvent(journal *domainjournal.Journal, target string, eventType string, now time.Time, trigger TaskTrigger, task *TaskInfo, topic *TopicInfo) (domainjournal.Cursor, error) {
	return appendJournalEvent(journal, target, eventType, now, trigger, task, topic, nil)
}

// AppendTaskReplaceEvent records, as one event, task replacing the tasks named in removed
// (JournalTypeTaskReplace): either all of it is written or none of it.
func AppendTaskReplaceEvent(journal *domainjournal.Journal, target string, now time.Time, trigger TaskTrigger, task TaskInfo, topic *TopicInfo, removed []string) (domainjournal.Cursor, error) {
	return appendJournalEvent(journal, target, JournalTypeTaskReplace, now, trigger, &task, topic, removed)
}

func appendJournalEvent(journal *domainjournal.Journal, target string, eventType string, now time.Time, trigger TaskTrigger, task *TaskInfo, topic *TopicInfo, removed []string) (domainjournal.Cursor, error) {
	if journal == nil {
		return domainjournal.Cursor{}, nil
	}
	target = strings.TrimSpace(target)
	payload := JournalPayload{At: now.UTC(), Target: target}
	for _, id := range removed {
		if id = strings.TrimSpace(id); id != "" {
			payload.RemovedTaskIDs = append(payload.RemovedTaskIDs, id)
		}
	}
	if HasTaskTrigger(trigger) {
		trigger = NormalizeTaskTrigger(trigger)
		payload.Trigger = &trigger
	}
	if task != nil {
		copy := normalizeJournalTask(*task, now)
		payload.Task = &copy
	}
	if topic != nil {
		copy := normalizeJournalTopic(*topic)
		payload.Topic = &copy
	}
	payloadRaw, err := json.Marshal(payload)
	if err != nil {
		return domainjournal.Cursor{}, fmt.Errorf("encode task journal payload: %w", err)
	}
	trace := domainjournal.Trace{
		TraceID: strings.TrimSpace(trigger.TraceID),
		Runtime: target,
		Target:  target,
	}
	if trace.TraceID == "" && payload.Task != nil {
		trace.TraceID = payload.Task.ID
	}
	if payload.Task != nil {
		trace.TaskID = payload.Task.ID
		trace.TopicID = payload.Task.TopicID
	}
	if trace.TopicID == "" && payload.Topic != nil {
		trace.TopicID = payload.Topic.ID
	}
	// A task is heard by its conversation's audience. Topics, and tasks without one, are the
	// owner's: the journal treats an empty audience as the owner.
	audience := ""
	if payload.Task != nil && payload.Task.Conversation != nil {
		audience = payload.Task.Conversation.Audience
	}
	return journal.Append(domainjournal.Event{
		ID:            "evt_" + uuid.NewString(),
		Time:          now.UTC().Format(time.RFC3339Nano),
		Domain:        JournalDomain,
		Type:          strings.TrimSpace(eventType),
		SchemaVersion: 1,
		Trace:         trace,
		Audience:      audience,
		Payload:       payloadRaw,
	})
}

func normalizeJournalTask(task TaskInfo, now time.Time) TaskInfo {
	task.ID = strings.TrimSpace(task.ID)
	task.Task = strings.TrimSpace(task.Task)
	task.Model = strings.TrimSpace(task.Model)
	task.LLMProfile = strings.TrimSpace(task.LLMProfile)
	task.Timeout = strings.TrimSpace(task.Timeout)
	task.Error = strings.TrimSpace(task.Error)
	task.TopicID = strings.TrimSpace(task.TopicID)
	task.SteerTargetTaskID = strings.TrimSpace(task.SteerTargetTaskID)
	task.Conversation = NormalizeTaskConversation(task.Conversation)
	if task.CreatedAt.IsZero() {
		task.CreatedAt = now.UTC()
	} else {
		task.CreatedAt = task.CreatedAt.UTC()
	}
	for _, value := range []**time.Time{
		&task.StartedAt,
		&task.PendingAt,
		&task.ResumedAt,
		&task.FinishedAt,
	} {
		if *value != nil {
			normalized := (**value).UTC()
			*value = &normalized
		}
	}
	return task
}

func normalizeJournalTopic(topic TopicInfo) TopicInfo {
	topic.ID = strings.TrimSpace(topic.ID)
	topic.JobID = strings.TrimSpace(topic.JobID)
	topic.Title = strings.TrimSpace(topic.Title)
	topic.StartedFrom = strings.TrimSpace(topic.StartedFrom)
	topic.ModelProfile = strings.TrimSpace(topic.ModelProfile)
	if norm, err := NormalizeTopicCoder(topic.Coder); err == nil {
		topic.Coder = norm
	} else {
		topic.Coder = nil
	}
	if !topic.CreatedAt.IsZero() {
		topic.CreatedAt = topic.CreatedAt.UTC()
	}
	if !topic.UpdatedAt.IsZero() {
		topic.UpdatedAt = topic.UpdatedAt.UTC()
	}
	for _, value := range []**time.Time{&topic.LLMTitleGeneratedAt, &topic.DeletedAt} {
		if *value != nil {
			normalized := (**value).UTC()
			*value = &normalized
		}
	}
	return topic
}

func DecodeJournalPayload(raw json.RawMessage) (JournalPayload, error) {
	var payload JournalPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return JournalPayload{}, fmt.Errorf("decode task journal payload: %w", err)
	}
	return payload, nil
}
