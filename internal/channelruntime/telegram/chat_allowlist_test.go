package telegram

import (
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/testhttp"
)

// allowed_chat_ids applies to every sender alike: an agent's private chat that is not on the
// list gets no answer, and neither does a "/pair" sent from one.
func TestTelegramAllowlistAppliesToPrivateAgentChats(t *testing.T) {
	for _, text := range []string{"hello", "/pair @agent_a"} {
		t.Run(text, func(t *testing.T) {
			requestCount := 0
			server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requestCount++
				_, _ = w.Write([]byte(`{"ok":true}`))
			}))
			state := &telegramRuntimeState{
				logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
				api:              newTelegramAPI(server.Client, server.URL, "token"),
				allowedChatIDs:   map[int64]bool{99: true},
				botUser:          "agent_a",
				botID:            1001,
				groupTriggerMode: "strict",
			}

			state.handleUpdate(telegramUpdate{Message: &telegramMessage{
				MessageID: 1,
				Chat:      &telegramChat{ID: 2002, Type: "private"},
				From:      &telegramUser{ID: 2002, IsBot: true, Username: "agent_b"},
				Text:      text,
			}})

			if requestCount != 0 {
				t.Fatalf("Telegram API request count = %d, want 0", requestCount)
			}
		})
	}
}
