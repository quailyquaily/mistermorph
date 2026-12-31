package chatcmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/pagination"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

type localTopicsMsg struct {
	items         []taskdomain.TopicInfo
	scope, cursor string
	more          bool
}

type localHistoryMsg struct {
	topic  taskdomain.TopicInfo
	tasks  []taskdomain.TaskInfo
	cursor string
	more   bool
	status chatSessionStatus
}

type localDeleteConfirmMsg struct{ id string }

func (s *chatSession) topicsCommand(cursor string) (*chatcommands.Result, error) {
	if s.sharedTopics == nil {
		return nil, fmt.Errorf("topic store is unavailable")
	}
	var items []taskdomain.TopicInfo
	start := cursor
	for len(items) < 50 {
		batch := s.sharedTopics.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 50, Cursor: cursor})
		if err := s.sharedTopics.ProjectionError(); err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			cursor = ""
			break
		}
		for _, topic := range batch {
			cursor = pagination.EncodeKeysetCursor(topic.UpdatedAt, topic.ID)
			resolved, err := workspace.Resolve(s.sharedWorkspaces, "console:"+topic.ID, s.defaultWorkspaceDir)
			if err != nil {
				return nil, err
			}
			if resolved.WorkspaceDir == s.workspaceDir {
				items = append(items, topic)
			}
			if len(items) == 50 {
				break
			}
		}
		if len(items) == 50 {
			break
		}
		if len(batch) < 50 {
			cursor = ""
			break
		}
	}
	if s.sendMsg != nil {
		s.sendMsg(localTopicsMsg{items: items, scope: s.workspaceDir, cursor: cursor, more: start != ""})
	}
	return &chatcommands.Result{}, nil
}

func (s *chatSession) localHistory(cursor string) (localHistoryMsg, error) {
	r := localHistoryMsg{more: cursor != "", status: chatSessionStatusFromSession(s)}
	if s.topicID == "" {
		return r, nil
	}
	topic, ok := s.sharedTopics.GetTopic(s.topicID)
	if !ok || topic.DeletedAt != nil {
		return r, fmt.Errorf("topic %q not found", s.topicID)
	}
	r.topic = *topic
	items := s.sharedTopics.List(daemonruntime.TaskListOptions{TopicID: s.topicID, Limit: 51, Cursor: cursor})
	if err := s.sharedTopics.ProjectionError(); err != nil {
		return r, err
	}
	page := pagination.PageFromLookahead(items, 50, func(t taskdomain.TaskInfo) string { return pagination.EncodeKeysetCursor(t.CreatedAt, t.ID) })
	r.tasks, r.cursor = page.Items, page.NextCursor
	return r, nil
}

// chatSoloCommand opens Solo, the owner's one conversation with the agent, as the Console's
// mode menu does; `/topic _solo` opens it too.
const (
	chatSoloCommand = "/solo"
)

// soloCommand switches the chat to Solo, making it first if the agent has none yet.
func (s *chatSession) soloCommand() (*chatcommands.Result, error) {
	if s.sharedTopics == nil {
		return nil, fmt.Errorf("topic store is unavailable")
	}
	if err := s.selectLocalTopic(daemonruntime.ConsoleSoloTopicID); err != nil {
		return nil, err
	}
	r, err := s.localHistory("")
	if err != nil {
		return nil, err
	}
	if s.sendMsg != nil {
		s.sendMsg(r)
	}
	return &chatcommands.Result{Reply: chatLocalSoloNote}, nil
}

// chatLocalSoloNote says what Solo in the terminal chat on its own does not do: a work thread runs
// in the background, which a terminal that may close cannot keep.
const chatLocalSoloNote = "Solo: work threads start from the Console (or a chat with --runtime-url); here the work runs in this chat."

func (s *chatSession) topicCommand(ctx context.Context, name, args string) (*chatcommands.Result, error) {
	if s.sharedTopics == nil {
		return nil, fmt.Errorf("topic store is unavailable")
	}
	action := strings.TrimPrefix(name, "/")
	arg := strings.TrimSpace(args)
	if name == "/topic" {
		switch {
		case arg == "delete" || strings.HasPrefix(arg, "delete confirm "):
			action = "delete"
			arg = strings.TrimSpace(strings.TrimPrefix(arg, "delete"))
		case arg == "retitle":
			action = "retitle"
		case arg != "" && !strings.ContainsAny(arg, " \t\n"):
			action = "switch"
		default:
			return nil, fmt.Errorf("usage: /topic [list|<id>|retitle|delete]")
		}
	}
	switch action {
	case "new":
		if arg != "" {
			return nil, fmt.Errorf("usage: /new")
		}
		if err := s.selectLocalTopic(""); err != nil {
			return nil, err
		}
	case "switch":
		if err := s.selectLocalTopic(arg); err != nil {
			return nil, err
		}
	case "history":
		if s.topicID == "" {
			return &chatcommands.Result{Reply: "Send a message first to create a topic."}, nil
		}
	case "delete":
		if s.topicID == "" {
			return &chatcommands.Result{Reply: "Send a message first to create a topic."}, nil
		}
		if arg != "confirm "+s.topicID {
			if s.sendMsg != nil {
				s.sendMsg(localDeleteConfirmMsg{id: s.topicID})
			}
			return &chatcommands.Result{}, nil
		}
		if _, err := s.sharedTopics.DeleteTopic(s.topicID); err != nil {
			return nil, err
		}
		key := s.conversationKey()
		s.setTopicID("")
		if _, _, err := s.sharedWorkspaces.Delete(key); err != nil {
			return nil, err
		}
		if err := contextcheckpoint.Reset(ctx, s.contextCheckpointRoot(), key); err != nil {
			return nil, err
		}
	case "retitle":
		if err := s.regenerateLocalTopicTitle(ctx); err != nil {
			return nil, err
		}
	}
	cursor := ""
	if action == "history" && arg != "" {
		if !strings.HasPrefix(arg, "more ") {
			return nil, fmt.Errorf("usage: /history [more]")
		}
		cursor = strings.TrimSpace(strings.TrimPrefix(arg, "more "))
	}
	r, err := s.localHistory(cursor)
	if err != nil {
		return nil, err
	}
	if s.sendMsg != nil {
		s.sendMsg(r)
	}
	return &chatcommands.Result{}, nil
}
