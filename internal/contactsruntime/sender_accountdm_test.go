package contactsruntime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/livesend"
)

type liveRecorder struct{ sent []string }

func (l *liveRecorder) SendText(_ context.Context, peerID, text string) error {
	l.sent = append(l.sent, peerID+"|"+text)
	return nil
}

func (l *liveRecorder) SendFile(_ context.Context, peerID, path, filename, caption string) error {
	l.sent = append(l.sent, peerID+"|file:"+path+"|"+filename+"|"+caption)
	return nil
}

func (l *liveRecorder) NotifyTargets() []string { return nil }

func TestSendToWeChatGoesThroughTheRunningRuntime(t *testing.T) {
	sender, err := NewRoutingSender(context.Background(), SenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	envelope, _ := json.Marshal(map[string]any{"message_id": "m1", "text": "the report is ready", "sent_at": "2026-10-01T10:00:00Z", "session_id": uuid.Must(uuid.NewV7()).String()})
	contact := contacts.Contact{ContactID: "wechat_user:o9u@im.wechat", Channel: contacts.ChannelWeChat, WeChatUserID: "o9u@im.wechat"}
	decision := contacts.ShareDecision{ContactID: contact.ContactID, ContentType: "application/json", PayloadBase64: base64.RawURLEncoding.EncodeToString(envelope), IdempotencyKey: "manual:wechat:1"}
	if _, _, err := sender.Send(context.Background(), contact, decision); !errors.Is(err, livesend.ErrNotRunning) {
		t.Fatalf("Send with no WeChat runtime = %v", err)
	}
	live := &liveRecorder{}
	defer livesend.Register("wechat", live)()
	accepted, _, err := sender.Send(context.Background(), contact, decision)
	if err != nil || !accepted || len(live.sent) != 1 || live.sent[0] != "wechat:o9u@im.wechat|the report is ready" {
		t.Fatalf("Send() = %v, %v; sent %q", accepted, err, live.sent)
	}
	decision.ChatID = "wechat:someone-else@im.wechat"
	if _, _, err := sender.Send(context.Background(), contact, decision); err == nil {
		t.Fatal("sent to a chat_id that is not the contact's")
	}
}

func newAuthRecordingProxy(t *testing.T, targetURL string, headers *[]string) *httptest.Server {
	t.Helper()
	u, err := url.Parse(targetURL)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	proxy := httputil.NewSingleHostReverseProxy(u)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*headers = append(*headers, r.Header.Get("Authorization"))
		mu.Unlock()
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func joinStrings(items []string) string { return strings.Join(items, ",") }

func TestSendToSlackPrefersLiveSendAndFallsBackToHTTP(t *testing.T) {
	platform := &fakePlatform{}
	var srvURL string
	var authHeaders []string
	platform.reply = func(path string) (int, string) {
		switch path {
		case "/auth.test":
			return 200, `{"ok":true,"team_id":"T1"}`
		case "/conversations.open":
			return 200, `{"ok":true,"channel":{"id":"D77"}}`
		case "/files.getUploadURLExternal":
			return 200, `{"ok":true,"upload_url":"` + srvURL + `/upload","file_id":"F77"}`
		case "/chat.postMessage":
			return 200, `{"ok":true,"ts":"1700000000.000100"}`
		default:
			return 200, `{"ok":true}`
		}
	}
	baseSrv := platform.serve(t)
	srv := newAuthRecordingProxy(t, baseSrv.URL, &authHeaders)
	srvURL = srv.URL

	sender, err := NewRoutingSender(context.Background(), SenderOptions{
		SlackBotToken: "xoxb-legacy",
		SlackBaseURL:  "http://127.0.0.1:1/unused",
		SlackCredentials: func() (string, string) {
			return "xoxb-plugin", srv.URL
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()

	envelope, _ := json.Marshal(map[string]any{
		"message_id": "m-slack-1",
		"text":       "hello slack",
		"sent_at":    "2026-10-01T10:00:00Z",
		"session_id": uuid.Must(uuid.NewV7()).String(),
	})
	userContact := contacts.Contact{ContactID: "slack:T1:U77", Channel: contacts.ChannelSlack}
	textDecision := contacts.ShareDecision{
		ContactID:      userContact.ContactID,
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString(envelope),
		IdempotencyKey: "manual:slack:1",
	}

	// 1. While Slack runs in-process, both text and file sends go through livesend.
	live := &liveRecorder{}
	unregister := livesend.Register("slack", live)
	if accepted, _, err := sender.Send(context.Background(), userContact, textDecision); err != nil || !accepted {
		t.Fatalf("live text Send() = %v, %v", accepted, err)
	}
	threadText := textDecision
	threadText.ChatID = "slack:T1:C1/1700000000.000100"
	threadText.IdempotencyKey = "manual:slack:2"
	if accepted, _, err := sender.Send(context.Background(), userContact, threadText); err != nil || !accepted {
		t.Fatalf("live thread Send() = %v, %v", accepted, err)
	}
	shareFile := writeShareFile(t, "live-bytes")
	liveFile := fileDecision(userContact.ContactID, shareFile, "caption")
	liveFile.ChatID = "slack:T1:C1/1700000000.000100"
	if accepted, _, err := sender.Send(context.Background(), userContact, liveFile); err != nil || !accepted {
		t.Fatalf("live file Send() = %v, %v", accepted, err)
	}
	unregister()

	if len(live.sent) != 3 ||
		live.sent[0] != "slack:T1:U77|hello slack" ||
		live.sent[1] != "slack:T1:C1/1700000000.000100|hello slack" ||
		live.sent[2] != "slack:T1:C1/1700000000.000100|file:"+shareFile.Path+"|weekly-report.pdf|caption" {
		t.Fatalf("live.sent = %#v", live.sent)
	}
	if len(platform.paths()) != 0 {
		t.Fatalf("HTTP client was called while livesend was active: %v", platform.paths())
	}

	// 2. Offline fallback uses SlackCredentials (plugin token + base URL) over legacy settings,
	// preserves thread_ts on chat.postMessage, and opens a DM channel before uploading a file to a user ID.
	offlineThread := textDecision
	offlineThread.ChatID = "slack:T1:C1/1700000000.000500"
	offlineThread.IdempotencyKey = "manual:slack:3"
	if accepted, _, err := sender.Send(context.Background(), userContact, offlineThread); err != nil || !accepted {
		t.Fatalf("offline text Send() = %v, %v", accepted, err)
	}
	offlineFile := fileDecision(userContact.ContactID, writeShareFile(t, "offline-bytes"), "dm file")
	if accepted, _, err := sender.Send(context.Background(), userContact, offlineFile); err != nil || !accepted {
		t.Fatalf("offline file Send() = %v, %v", accepted, err)
	}
	offlineDMText := textDecision
	offlineDMText.IdempotencyKey = "manual:slack:4"
	if accepted, _, err := sender.Send(context.Background(), userContact, offlineDMText); err != nil || !accepted {
		t.Fatalf("offline DM text Send() = %v, %v", accepted, err)
	}

	wantPaths := "/auth.test,/chat.postMessage,/conversations.open,/files.getUploadURLExternal,/upload,/files.completeUploadExternal,/chat.postMessage"
	if got := joinStrings(platform.paths()); got != wantPaths {
		t.Fatalf("offline HTTP paths = %q, want %q", got, wantPaths)
	}
	platform.mu.Lock()
	postJSON := platform.requests[1].json
	openJSON := platform.requests[2].json
	completeJSON := platform.requests[5].json
	dmPostJSON := platform.requests[6].json
	platform.mu.Unlock()
	if postJSON["channel"] != "C1" || postJSON["thread_ts"] != "1700000000.000500" {
		t.Fatalf("chat.postMessage json = %v", postJSON)
	}
	if openJSON["users"] != "U77" || completeJSON["channel_id"] != "D77" || dmPostJSON["channel"] != "D77" {
		t.Fatalf("open=%v complete=%v dmPost=%v", openJSON, completeJSON, dmPostJSON)
	}
	for _, h := range authHeaders {
		if h != "" && h != "Bearer xoxb-plugin" {
			t.Fatalf("Authorization = %q, want plugin token", h)
		}
	}

	// 3. Cross-workspace DM, channel, and user targets are rejected before any open, post, or upload.
	beforeCount := len(platform.paths())
	for i, badTarget := range []string{"slack:T2:D77", "slack:T2:C1", "slack:T2:U77"} {
		badText := textDecision
		badText.ChatID = badTarget
		badText.IdempotencyKey = fmt.Sprintf("manual:slack:bad:%d", i)
		if _, _, err := sender.Send(context.Background(), userContact, badText); err == nil || !strings.Contains(err.Error(), "not in this bot's workspace") {
			t.Fatalf("cross-workspace text Send(%s) = %v, want workspace mismatch error", badTarget, err)
		}
		badFile := fileDecision(userContact.ContactID, writeShareFile(t, "nope"), "nope")
		badFile.ChatID = badTarget
		badFile.IdempotencyKey = fmt.Sprintf("manual:slack:badfile:%d", i)
		if _, _, err := sender.Send(context.Background(), userContact, badFile); err == nil || !strings.Contains(err.Error(), "not in this bot's workspace") {
			t.Fatalf("cross-workspace file Send(%s) = %v, want workspace mismatch error", badTarget, err)
		}
	}
	if got := len(platform.paths()); got != beforeCount {
		t.Fatalf("cross-workspace sends made %d HTTP calls, want 0: %v", got-beforeCount, platform.paths()[beforeCount:])
	}
}

// While the Lark channel runs in this process a send goes through it, to the person or the chat
// the plugin knows by "lark_user:" / "lark:"; with no channel running the Open API is called with
// the plugin's own credentials before the legacy ones.
func TestSendToLarkPrefersLiveSendAndFallsBackToHTTP(t *testing.T) {
	var appIDs []string
	platform := &fakePlatform{reply: func(path string) (int, string) {
		switch path {
		case "/auth/v3/tenant_access_token/internal":
			return http.StatusOK, `{"code":0,"tenant_access_token":"tok","expire":7200}`
		case "/im/v1/files":
			return http.StatusOK, `{"code":0,"data":{"file_key":"fk1"}}`
		}
		return http.StatusOK, `{"code":0}`
	}}
	srv := platform.serve(t)
	asked := 0
	sender, err := NewRoutingSender(context.Background(), SenderOptions{
		LarkAppID:     "cli_legacy",
		LarkAppSecret: "legacy-secret",
		LarkBaseURL:   "http://127.0.0.1:1/unused",
		LarkCredentials: func() (string, string, string) {
			asked++
			return "cli_plugin", "plugin-secret", srv.URL
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()

	envelope, _ := json.Marshal(map[string]any{
		"message_id": "m-lark-1",
		"text":       "hello lark",
		"sent_at":    "2026-10-01T10:00:00Z",
		"session_id": uuid.Must(uuid.NewV7()).String(),
	})
	// A contact as the plugin channel records it: no lark_open_id, the ID says who.
	person := contacts.Contact{ContactID: "lark_user:ou_77", Channel: contacts.ChannelLark}
	text := contacts.ShareDecision{
		ContactID:      person.ContactID,
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString(envelope),
		IdempotencyKey: "manual:lark:1",
	}

	live := &liveRecorder{}
	unregister := livesend.Register("lark", live)
	if accepted, _, err := sender.Send(context.Background(), person, text); err != nil || !accepted {
		t.Fatalf("live text Send() = %v, %v", accepted, err)
	}
	group := contacts.Contact{ContactID: "lark_user:ou_77", Channel: contacts.ChannelLark, LarkOpenID: "ou_77", LarkChatIDs: []string{"oc_team"}}
	groupText := text
	groupText.ChatID = "lark:oc_team"
	groupText.IdempotencyKey = "manual:lark:2"
	if accepted, _, err := sender.Send(context.Background(), group, groupText); err != nil || !accepted {
		t.Fatalf("live group Send() = %v, %v", accepted, err)
	}
	file := fileDecision(person.ContactID, writeShareFile(t, "lark-bytes"), "caption")
	if accepted, _, err := sender.Send(context.Background(), person, file); err != nil || !accepted {
		t.Fatalf("live file Send() = %v, %v", accepted, err)
	}
	if len(live.sent) != 3 ||
		live.sent[0] != "lark_user:ou_77|hello lark" ||
		!strings.HasPrefix(live.sent[1], "lark:oc_team|") || !strings.Contains(live.sent[1], "hello lark") ||
		live.sent[2] != "lark_user:ou_77|file:"+file.File.Path+"|weekly-report.pdf|caption" {
		t.Fatalf("live sends = %q", live.sent)
	}
	if got := platform.paths(); len(got) != 0 || asked != 0 {
		t.Fatalf("the Open API was called while the channel ran: %v (credentials asked %d times)", got, asked)
	}

	// No channel running: the Open API, with the plugin's credentials.
	unregister()
	offline := text
	offline.IdempotencyKey = "manual:lark:3"
	if accepted, _, err := sender.Send(context.Background(), person, offline); err != nil || !accepted {
		t.Fatalf("offline Send() = %v, %v", accepted, err)
	}
	for _, req := range platform.requests {
		if req.path == "/auth/v3/tenant_access_token/internal" {
			appIDs = append(appIDs, fmt.Sprint(req.json["app_id"]))
		}
	}
	if got := platform.paths(); joinStrings(got) != "/auth/v3/tenant_access_token/internal,/im/v1/messages" {
		t.Fatalf("offline requests = %v", got)
	}
	if len(appIDs) != 1 || appIDs[0] != "cli_plugin" || asked != 1 {
		t.Fatalf("token asked with %v (credentials asked %d times), want the plugin's once", appIDs, asked)
	}
	if msg := platform.requests[1].json; msg["receive_id"] != "ou_77" || !strings.Contains(fmt.Sprint(msg["content"]), "hello lark") {
		t.Fatalf("offline message = %v", msg)
	}
}
