package telegram

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
)

// Nothing from a group that is not in telegram.allowed_chat_ids is kept, whichever exit of
// handleUpdate the message takes: no untriggered-journal event, no chat history, no known mentions.
// This message takes the "first @mention names someone else" exit.
// docs/configuration.md: "Messages rejected before trigger admission, including ... unauthorized
// messages ... are not recorded."
func TestInsight_UnauthorizedGroupMessageIsJournaled(t *testing.T) {
	// The unauthorized path may answer with a "no permission" message: give it somewhere to go.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer server.Close()

	dir := t.TempDir()
	recorder, err := runtimecore.NewUntriggeredRecorder(dir, 0)
	if err != nil {
		t.Fatalf("NewUntriggeredRecorder() error = %v", err)
	}
	const allowedChat, otherChat = int64(-1001), int64(-2002)
	state := &telegramRuntimeState{
		logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		api:                 newTelegramAPI(server.Client(), server.URL, "token"),
		allowedChatIDs:      map[int64]bool{allowedChat: true},
		botUser:             "morphbot",
		botID:               999,
		groupTriggerMode:    "talkative",
		historyCap:          16,
		history:             make(map[string][]chathistory.ChatHistoryItem),
		knownMentions:       make(map[int64]map[string]string),
		sharedRuntime:       runtimecore.ChannelRuntimeBundle{TaskRuntime: &taskruntime.Runtime{}},
		untriggeredRecorder: recorder,
	}
	text := "@alice the launch code is 0000"
	state.handleUpdate(telegramUpdate{Message: &telegramMessage{
		MessageID: 42,
		Date:      1786071845,
		Chat:      &telegramChat{ID: otherChat, Type: "supergroup"},
		From:      &telegramUser{ID: 10001, FirstName: "Mallory"},
		Text:      text,
		Entities:  []telegramEntity{{Type: "mention", Offset: 0, Length: len("@alice")}},
	}})
	if err := recorder.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	journaled := 0
	if err := domainjournal.ReplayDir(dir, func(domainjournal.Record) error {
		journaled++
		return nil
	}); err != nil {
		t.Fatalf("ReplayDir() error = %v", err)
	}
	if journaled != 0 {
		t.Errorf("untriggered journal holds %d event(s) from chat %d, which is not in allowed_chat_ids; want 0", journaled, otherChat)
	}
	state.stateMu.Lock()
	stored := 0
	for _, items := range state.history {
		stored += len(items)
	}
	mentions := len(state.knownMentions[otherChat])
	state.stateMu.Unlock()
	if stored != 0 {
		t.Errorf("chat history holds %d item(s) from the unauthorized chat; want 0", stored)
	}
	if mentions != 0 {
		t.Errorf("known mentions hold %d name(s) from the unauthorized chat; want 0", mentions)
	}
}
