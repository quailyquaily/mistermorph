package telegram

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/testhttp"
)

func TestTelegramClearCommand(t *testing.T) {
	var replies []string
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		replies = append(replies, request.Text)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	taskRuntime := &taskruntime.Runtime{}
	taskRuntime.EngineToolsConfig.PathRoots.FileStateDir = t.TempDir()
	state := &telegramRuntimeState{
		logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		api:                newTelegramAPI(server.Client, server.URL, "token"),
		allowedChatIDs:     map[int64]bool{11: true},
		botUser:            "morphbot",
		botID:              999,
		groupTriggerMode:   "strict",
		history:            map[string][]chathistory.ChatHistoryItem{},
		stickySkillsByChat: map[string][]string{},
		sharedRuntime:      runtimecore.ChannelRuntimeBundle{TaskRuntime: taskRuntime},
		runner: runtimecore.NewConversationRunner[string, telegramJob](context.Background(), make(chan struct{}, 1), 1,
			func(context.Context, string, telegramJob) {}, runtimecore.ConversationRunnerOptions[string, telegramJob]{}),
	}
	send := func(text string) string {
		replies = nil
		state.handleUpdate(telegramUpdate{Message: &telegramMessage{
			MessageID: 1, Chat: &telegramChat{ID: 11, Type: "private"}, From: &telegramUser{ID: 11, FirstName: "Ada"}, Text: text,
		}})
		return strings.Join(replies, "\n")
	}
	for _, text := range []string{"/clear", "/CLEAR@morphbot", "/reset"} {
		state.history["tg:11"] = []chathistory.ChatHistoryItem{{Text: "old"}}
		state.stickySkillsByChat["tg:11"] = []string{"imagegen"}
		if reply := send(text); reply != "ok (reset)" {
			t.Fatalf("%s reply = %q", text, reply)
		}
		if len(state.history) != 0 || len(state.stickySkillsByChat) != 0 {
			t.Fatalf("%s left history %v, skills %v", text, state.history, state.stickySkillsByChat)
		}
	}
	if help := send("/help"); !strings.Contains(help, "/clear") || strings.Contains(help, "/reset") {
		t.Fatalf("/help = %q, want /clear and not /reset", help)
	}
}
