package chathistory

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/consoleuser"
	"github.com/quailyquaily/mistermorph/internal/pagination"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
)

func BuildTaskHistory(tasks []taskdomain.TaskInfo, job taskdomain.TaskInfo, limit int) []ChatHistoryItem {
	return buildTaskHistory(tasks, job, limit, false)
}

// BuildTaskHistoryWithToolRecords is BuildTaskHistory with, before each finished turn's messages
// from the agent, a record of the tool calls it made in that turn (TaskToolRecord).
func BuildTaskHistoryWithToolRecords(tasks []taskdomain.TaskInfo, job taskdomain.TaskInfo, limit int) []ChatHistoryItem {
	return buildTaskHistory(tasks, job, limit, true)
}

// Limits of a conversation's main-loop history, which is append-only: turns are never dropped one
// at a time from its front, since that would move the first history message on every turn, and
// with it everything the provider has cached of the conversation. Older turns leave the prompt
// when context compaction folds them into a checkpoint. A conversation that outgrows
// TaskHistoryMaxTasks anyway (compaction off, say) loses its oldest turns TaskHistoryChunk at a
// time, so the history's start still holds for that many turns.
const (
	TaskHistoryMaxTasks = 600
	TaskHistoryChunk    = 100
	// taskHistoryPageSize is how many tasks TasksSinceClear asks for at a time.
	taskHistoryPageSize = 200
)

// BuildRunTaskHistory is the history a run's main loop starts from: every turn of the conversation
// before job, back to its latest /clear, with each finished turn's tool record when toolRecords is
// set. tasks is the conversation's tasks, newest first, back to that /clear (TasksSinceClear).
// Past TaskHistoryMaxTasks turns the oldest are left out, TaskHistoryChunk at a time.
func BuildRunTaskHistory(tasks []taskdomain.TaskInfo, job taskdomain.TaskInfo, toolRecords bool) []ChatHistoryItem {
	prior := priorTasks(tasks, job, 0)
	return taskHistoryItems(prior[ChunkedOverflow(len(prior), TaskHistoryMaxTasks, TaskHistoryChunk):], toolRecords)
}

// ChunkedOverflow is how many of count items, kept oldest first, to drop from the front so that at
// most max remain, dropping only in multiples of chunk: 0 up to max, then chunk until count
// passes max+chunk, and so on. The first item kept stays the same for chunk appends in a row.
func ChunkedOverflow(count, max, chunk int) int {
	if max <= 0 || chunk <= 0 || count <= max {
		return 0
	}
	return (count - max + chunk - 1) / chunk * chunk
}

// TasksSinceClear is a conversation's tasks, newest first, back to its latest finished /clear (or
// its start), for BuildRunTaskHistory. page returns up to limit of the conversation's tasks,
// newest first, after the task at cursor ("" for the newest), as a task store's List does.
func TasksSinceClear(page func(cursor string, limit int) []taskdomain.TaskInfo) []taskdomain.TaskInfo {
	var out []taskdomain.TaskInfo
	cursor := ""
	for {
		tasks := page(cursor, taskHistoryPageSize)
		for _, task := range tasks {
			out = append(out, task)
			if taskClearsHistory(task) {
				return out
			}
		}
		if len(tasks) < taskHistoryPageSize {
			return out
		}
		last := tasks[len(tasks)-1]
		next := pagination.EncodeKeysetCursor(last.CreatedAt, last.ID)
		if next == "" || next == cursor {
			return out
		}
		cursor = next
	}
}

func taskClearsHistory(task taskdomain.TaskInfo) bool {
	command, _ := chatcommands.ParseCommand(task.Task)
	return chatcommands.IsClearCommand(command) && task.Status == taskdomain.TaskDone
}

func buildTaskHistory(tasks []taskdomain.TaskInfo, job taskdomain.TaskInfo, limit int, toolRecords bool) []ChatHistoryItem {
	if limit <= 0 || len(tasks) == 0 {
		return nil
	}
	return taskHistoryItems(priorTasks(tasks, job, limit), toolRecords)
}

// priorTasks is the tasks (given newest first) whose turns come before job in its conversation,
// oldest first: those since the latest finished /clear that said anything, and at most the limit
// newest of them (all with limit 0).
func priorTasks(tasks []taskdomain.TaskInfo, job taskdomain.TaskInfo, limit int) []taskdomain.TaskInfo {
	var prior []taskdomain.TaskInfo
	for _, task := range tasks {
		if !taskPrecedes(task, job) {
			continue
		}
		if taskClearsHistory(task) {
			break
		}
		if chatcommands.IsContextCompactCommand(task.Task) {
			continue
		}
		userText := strings.TrimSpace(task.Task)
		replyText := TaskReplyText(task)
		if userText == "" && replyText == "" {
			continue
		}
		prior = append(prior, task)
		if limit > 0 && len(prior) == limit {
			break
		}
	}
	for left, right := 0, len(prior)-1; left < right; left, right = left+1, right-1 {
		prior[left], prior[right] = prior[right], prior[left]
	}
	return prior
}

// taskHistoryItems is the history items of tasks' turns, given oldest first.
func taskHistoryItems(prior []taskdomain.TaskInfo, toolRecords bool) []ChatHistoryItem {
	if len(prior) == 0 {
		return nil
	}
	history := make([]ChatHistoryItem, 0, len(prior)*2)
	for _, task := range prior {
		if inbound := TaskInbound(task); strings.TrimSpace(inbound.Text) != "" {
			history = append(history, inbound)
		}
		if strings.TrimSpace(task.SteerTargetTaskID) == "" {
			// What the agent did and told the user while working comes before the reply; items with
			// the same time keep this order when sorted below.
			if toolRecords {
				if record, ok := TaskToolRecord(task); ok {
					history = append(history, record)
				}
			}
			history = append(history, TaskStepMessages(task)...)
			// What the person sent its subagents while it ran, at the times they sent it.
			history = append(history, TaskChildMessageItems(task)...)
			if outbound, ok := TaskOutbound(task); ok {
				history = append(history, outbound)
			}
		}
	}
	sort.SliceStable(history, func(left, right int) bool {
		leftAt := history[left].SentAt
		rightAt := history[right].SentAt
		if leftAt.Equal(rightAt) {
			return false
		}
		if leftAt.IsZero() {
			return true
		}
		if rightAt.IsZero() {
			return false
		}
		return leftAt.Before(rightAt)
	})
	return history
}

func taskPrecedes(task taskdomain.TaskInfo, job taskdomain.TaskInfo) bool {
	taskID := strings.TrimSpace(task.ID)
	if taskID == "" || taskID == strings.TrimSpace(job.ID) {
		return false
	}
	if job.CreatedAt.IsZero() {
		return true
	}
	if task.CreatedAt.IsZero() {
		return false
	}
	return task.CreatedAt.UTC().Before(job.CreatedAt.UTC())
}

// taskConsoleUserName is the name the task recorded for the Console's human when it was accepted.
// A task from before names could be saved recorded the default, and one with no record gets it.
func taskConsoleUserName(task taskdomain.TaskInfo) string {
	if task.Conversation != nil {
		for _, participant := range task.Conversation.Participants {
			if !strings.EqualFold(strings.TrimSpace(participant.ID), consoleuser.ParticipantKey) {
				continue
			}
			if name := strings.TrimSpace(participant.Nickname); name != "" {
				return name
			}
		}
	}
	return consoleuser.DefaultDisplayName
}

// TaskInbound is the person's message of a Console task, from the person as the task recorded
// them: the stable console:user and console, and the name they had then.
func TaskInbound(task taskdomain.TaskInfo) ChatHistoryItem {
	return ChatHistoryItem{
		Channel:   "console",
		Kind:      KindInboundUser,
		ChatID:    "console:" + task.TopicID,
		ChatType:  "private",
		MessageID: strings.TrimSpace(task.ID),
		SentAt:    taskInboundSentAt(task),
		Sender: ChatHistorySender{
			UserID:     consoleuser.ParticipantKey,
			Username:   consoleuser.Username,
			Nickname:   taskConsoleUserName(task),
			DisplayRef: consoleuser.ParticipantKey,
		},
		Text: strings.TrimSpace(task.Task),
	}
}

func TaskOutbound(task taskdomain.TaskInfo) (ChatHistoryItem, bool) {
	text := TaskReplyText(task)
	if text == "" {
		return ChatHistoryItem{}, false
	}
	return taskOutboundItem(task, text), true
}

// taskOutboundItem is one message from the agent in a task's topic, sent when the task finished.
func taskOutboundItem(task taskdomain.TaskInfo, text string) ChatHistoryItem {
	return ChatHistoryItem{
		Channel:          "console",
		Kind:             KindOutboundAgent,
		ChatID:           "console:" + task.TopicID,
		ChatType:         "private",
		ReplyToMessageID: strings.TrimSpace(task.ID),
		SentAt:           taskOutboundSentAt(task),
		Sender: ChatHistorySender{
			UserID:     "0",
			Username:   "agent",
			Nickname:   "MisterMorph",
			IsBot:      true,
			DisplayRef: "agent",
		},
		Text: text,
	}
}

// TaskStepMessages are the messages the agent sent before its reply: its insights, then each
// completed plan step's note, in order.
func TaskStepMessages(task taskdomain.TaskInfo) []ChatHistoryItem {
	notes := taskStepNotes(task.Result)
	if len(notes) == 0 {
		return nil
	}
	out := make([]ChatHistoryItem, 0, len(notes))
	for _, note := range notes {
		out = append(out, taskOutboundItem(task, note))
	}
	return out
}

func taskStepNotes(result any) []string {
	if result == nil {
		return nil
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil
	}
	var decoded struct {
		Insights []string    `json:"insights"`
		Plan     *agent.Plan `json:"plan"`
		Final    *struct {
			Plan *agent.Plan `json:"plan"`
		} `json:"final"`
	}
	if json.Unmarshal(data, &decoded) != nil {
		return nil
	}
	plan := decoded.Plan
	if plan == nil && decoded.Final != nil {
		plan = decoded.Final.Plan
	}
	var notes []string
	for _, text := range decoded.Insights {
		if text = strings.TrimSpace(text); text != "" {
			notes = append(notes, text)
		}
	}
	return append(notes, agent.PlanNotes(plan)...)
}

func taskInboundSentAt(task taskdomain.TaskInfo) time.Time {
	sentAt := task.CreatedAt.UTC()
	if sentAt.IsZero() {
		return time.Now().UTC()
	}
	return sentAt
}

func taskOutboundSentAt(task taskdomain.TaskInfo) time.Time {
	if task.FinishedAt != nil && !task.FinishedAt.IsZero() {
		return task.FinishedAt.UTC()
	}
	if task.ResumedAt != nil && !task.ResumedAt.IsZero() {
		return task.ResumedAt.UTC()
	}
	if task.PendingAt != nil && !task.PendingAt.IsZero() {
		return task.PendingAt.UTC()
	}
	if task.StartedAt != nil && !task.StartedAt.IsZero() {
		return task.StartedAt.UTC()
	}
	return taskInboundSentAt(task)
}

func TaskReplyText(task taskdomain.TaskInfo) string {
	if text := TaskResultOutput(task.Result); text != "" {
		return text
	}
	return strings.TrimSpace(task.Error)
}

func TaskResultOutput(result any) string {
	switch value := result.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(value)
	case agent.Final:
		return stringifyTaskResultValue(value.Output)
	case *agent.Final:
		if value == nil {
			return ""
		}
		return stringifyTaskResultValue(value.Output)
	case map[string]any:
		if nested, ok := value["final"]; ok {
			if text := TaskResultOutput(nested); text != "" {
				return text
			}
		}
		if output, ok := value["output"]; ok {
			return stringifyTaskResultValue(output)
		}
	}
	return ""
}

func stringifyTaskResultValue(value any) string {
	switch raw := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(raw)
	default:
		data, err := json.Marshal(raw)
		if err != nil {
			return strings.TrimSpace(fmt.Sprint(raw))
		}
		return strings.TrimSpace(string(data))
	}
}
