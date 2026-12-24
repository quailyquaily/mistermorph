package consolecmd

import (
	"log/slog"
	"strings"

	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/imageinput"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/llm"
)

// The short requests beside a run go by the last few turns of the topic. A run's own history is
// the whole conversation (chathistory.BuildRunTaskHistory).
const (
	consoleHistoryRestoreTaskLimit = 6
	consoleHistoryRestoreScanLimit = 200
)

// loadConsoleTopicHistory is what was said in the topic just before job: for the short requests
// beside a run (the lightweight decision, a steer's reply), which go by the recent conversation
// alone, so that the small models that answer them stay fast and cheap.
func (r *consoleLocalRuntime) loadConsoleTopicHistory(job consoleLocalTaskJob) []chathistory.ChatHistoryItem {
	if r == nil || r.store == nil {
		return nil
	}
	tasks := r.store.List(daemonruntime.TaskListOptions{
		TopicID: consoleHistoryTopicID(job),
		Limit:   consoleHistoryRestoreScanLimit,
	})
	return chathistory.BuildTaskHistory(tasks, daemonruntime.TaskInfo{ID: job.TaskID, CreatedAt: job.CreatedAt}, consoleHistoryRestoreTaskLimit)
}

// loadConsoleRunHistory is the history a run starts from: the conversation since its latest
// /clear, and with each finished turn a record of the tool calls the agent made in it
// (chathistory.TaskToolRecord), so it can answer from what its tools returned and does not take an
// earlier turn for one without calls. It is append-only: a turn does not leave it because newer
// ones arrived, so the run's first history message is the same from turn to turn until context
// compaction folds the older turns (whose checkpoint then stands for them).
func (r *consoleLocalRuntime) loadConsoleRunHistory(job consoleLocalTaskJob) []chathistory.ChatHistoryItem {
	if r == nil || r.store == nil {
		return nil
	}
	topicID := consoleHistoryTopicID(job)
	tasks := chathistory.TasksSinceClear(func(cursor string, limit int) []daemonruntime.TaskInfo {
		return r.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Limit: limit, Cursor: cursor})
	})
	return chathistory.BuildRunTaskHistory(tasks, daemonruntime.TaskInfo{ID: job.TaskID, CreatedAt: job.CreatedAt}, true)
}

func consoleHistoryTopicID(job consoleLocalTaskJob) string {
	if topicID := strings.TrimSpace(job.TopicID); topicID != "" {
		return topicID
	}
	return daemonruntime.ConsoleDefaultTopicID
}

func renderConsolePromptMessages(history []chathistory.ChatHistoryItem, job consoleLocalTaskJob, model string, supportsImageParts *bool, imagePaths []string, logger *slog.Logger) ([]llm.Message, *llm.Message, error) {
	historyMsgs := chathistory.RenderHistoryMessages(history)
	currentRaw := chathistory.RenderCurrentMessage(newConsoleInboundHistoryItem(job))
	currentMsg, err := imageinput.BuildUserMessage(currentRaw, model, imagePaths, imageinput.MessageOptions{
		MaxImages:          consoleLLMMaxImages,
		MaxBytes:           consoleLLMMaxImageBytes,
		SupportsImageParts: supportsImageParts,
		Logger:             logger,
		LogPrefix:          "console",
	})
	if err != nil {
		return nil, nil, err
	}
	return historyMsgs, &currentMsg, nil
}

func buildConsoleTopicHistory(tasks []daemonruntime.TaskInfo, job consoleLocalTaskJob, limit int) []chathistory.ChatHistoryItem {
	return chathistory.BuildTaskHistory(tasks, daemonruntime.TaskInfo{ID: job.TaskID, CreatedAt: job.CreatedAt}, limit)
}

func newConsoleInboundHistoryItem(job consoleLocalTaskJob) chathistory.ChatHistoryItem {
	info := daemonruntime.TaskInfo{ID: job.TaskID, TopicID: job.TopicID, Task: job.Task, CreatedAt: job.CreatedAt}
	if name := strings.TrimSpace(job.UserDisplayName); name != "" {
		info.Conversation = runtimecore.BuildTaskConversation(job.ConversationKey, "private", consoleParticipantKey, name, "", nil)
	}
	return chathistory.TaskInbound(info)
}
