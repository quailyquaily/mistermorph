package contactsruntime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/livesend"
)

// A message for a LINE contact goes through the LINE channel when one runs in this process, and
// is pushed over HTTP when none does: with the credentials the built-in plugin has of its own,
// asked at the push, before the ones the sender was made with.
func TestSendToLineLiveThenHTTPPush(t *testing.T) {
	var mu sync.Mutex
	type push struct{ auth, to, text string }
	var pushes []push
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			To       string `json:"to"`
			Messages []struct {
				Text string `json:"text"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &body)
		text := ""
		if len(body.Messages) > 0 {
			text = body.Messages[0].Text
		}
		mu.Lock()
		pushes = append(pushes, push{auth: r.Header.Get("Authorization"), to: body.To, text: text})
		mu.Unlock()
		if r.URL.Path != "/v2/bot/message/push" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	asked := 0
	sender := newFileSender(t, SenderOptions{
		LineChannelToken: "legacy-token", LineBaseURL: "http://127.0.0.1:1",
		LineCredentials: func() (string, string) {
			asked++
			return "own-token", srv.URL
		},
	})
	user := contacts.Contact{ContactID: "line_user:U1", Channel: contacts.ChannelLine, LineUserID: "U1", LineChatIDs: []string{"Cteam"}}

	// No channel runs: an HTTP push, with the plugin's own token and address.
	if _, _, err := sender.Send(context.Background(), user, fileDecision(user.ContactID, nil, "pushed over HTTP")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	mu.Lock()
	got := append([]push(nil), pushes...)
	mu.Unlock()
	if len(got) != 1 || got[0] != (push{auth: "Bearer own-token", to: "U1", text: "pushed over HTTP"}) || asked != 1 {
		t.Fatalf("pushes = %+v, credentials asked %d times", got, asked)
	}

	// The channel runs: it sends, to the user and to a group the contact was met in.
	live := &liveRecorder{}
	defer livesend.Register("line", live)()
	if _, _, err := sender.Send(context.Background(), user, fileDecision(user.ContactID, nil, "through the channel")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	group := fileDecision(user.ContactID, nil, "to the team")
	group.ChatID = "line:Cteam"
	if _, _, err := sender.Send(context.Background(), user, group); err != nil {
		t.Fatalf("Send() to the group error = %v", err)
	}
	if len(live.sent) != 2 || live.sent[0] != "line_user:U1|through the channel" || live.sent[1] != "line:Cteam|to the team" {
		t.Fatalf("sent through the channel: %q", live.sent)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pushes) != 1 {
		t.Fatalf("pushes over HTTP while the channel runs: %+v", pushes)
	}
}
