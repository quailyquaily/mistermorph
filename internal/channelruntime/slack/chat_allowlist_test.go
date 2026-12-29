package slack

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/testhttp"
)

// allowed_team_ids and allowed_channel_ids apply to every sender alike: a direct message that is
// not on the lists gets no answer and no identity lookup, from a person or from another agent,
// and "/pair" is not a command that runs before them.
func TestSlackAllowlistsApplyToDirectMessages(t *testing.T) {
	for _, test := range []struct {
		name  string
		event map[string]any
	}{
		{name: "agent", event: map[string]any{"type": "message", "subtype": "bot_message", "bot_id": "B234", "text": "hello", "channel": "D11", "channel_type": "im", "ts": "1.0"}},
		{name: "pair command", event: map[string]any{"type": "message", "user": "U11", "text": "/pair <@U234>", "channel": "D11", "channel_type": "im", "ts": "1.0"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var paths []string
			server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				_, _ = w.Write([]byte(`{"ok":true}`))
			}))
			state := &slackRuntimeState{
				logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
				api:             newSlackAPI(server.Client, server.URL, "bot-token", "app-token"),
				botUserID:       "U100",
				botID:           "B100",
				allowedTeams:    map[string]bool{"T999": true},
				allowedChannels: map[string]bool{"C999": true},
			}
			payload, err := json.Marshal(map[string]any{"team_id": "T123", "event_id": "Ev1", "event_time": 1786932000, "event": test.event})
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			if err := state.handleSocketEnvelope(context.Background(), slackSocketEnvelope{Type: "events_api", Payload: payload}); err != nil {
				t.Fatalf("handleSocketEnvelope() error = %v", err)
			}
			if len(paths) != 0 {
				t.Fatalf("Slack API requests = %v, want none", paths)
			}
		})
	}
}
