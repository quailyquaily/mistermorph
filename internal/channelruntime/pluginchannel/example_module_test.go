package pluginchannel

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// The functions the runtime calls on a channel module. A function added to the runtime is added
// to the declaration file (assets/schema/morph-plugin-channel.d.ts) too.
var channelModuleFunctions = []string{"run", "sendText", "editText", "deleteMessage", "sendFile", "sendTyping", "addReaction",
	"fetchMedia", "replyMention", "sendProactive", "notifyTargets", "sendApproval", "updateApproval", "sendQuestion", "updateQuestion", "createPost", "onWebhook"}

// The functions of a channel's interactive sign-in (the manifest's channel.login). They are called
// on a host of their own, by internal/plugins/channel_login.go, and not by the channel's runtime.
var channelLoginFunctions = []string{"loginStart", "loginPoll", "loginLogout"}

// The declaration file names every function the runtime calls and no other, and the module to
// start from (morph-plugin-channel.example.js) runs as it is written: it hands over the messages
// that come in, goes on after a restart from where it was, and sends.
func TestChannelExampleModule(t *testing.T) {
	schemaDir := filepath.Join("..", "..", "..", "assets", "schema")
	declared, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-channel.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, line := range strings.Split(string(declared), "\n") {
		if rest, ok := strings.CutPrefix(line, "export function "); ok {
			name, _, _ := strings.Cut(rest, "(")
			got = append(got, name)
		}
	}
	if want := append(append([]string(nil), channelModuleFunctions...), channelLoginFunctions...); !reflect.DeepEqual(got, want) {
		t.Errorf("the declaration file declares %v\nthe runtime calls %v", got, want)
	}
	loginSource, err := os.ReadFile(filepath.Join("..", "..", "plugins", "channel_login.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range channelLoginFunctions {
		if !strings.Contains(string(loginSource), `"`+name+`"`) {
			t.Errorf("the sign-in does not call %s", name)
		}
	}
	runtimeSource, err := os.ReadFile("runtime.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range channelModuleFunctions {
		if !strings.Contains(string(runtimeSource), `"`+name+`"`) {
			t.Errorf("the runtime does not call %s", name)
		}
	}
	for _, line := range strings.Split(string(runtimeSource), "\n") {
		for _, call := range []string{`CallHook(`, `HasHook(`} {
			_, rest, ok := strings.Cut(line, call)
			if !ok {
				continue
			}
			parts := strings.SplitN(rest, `"`, 3)
			if len(parts) == 3 && !strings.Contains(" "+strings.Join(channelModuleFunctions, " ")+" ", " "+parts[1]+" ") {
				t.Errorf("the runtime calls %s, which the declaration file does not have", parts[1])
			}
		}
	}

	module, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-channel.example.js"))
	if err != nil {
		t.Fatal(err)
	}
	type sent struct {
		Method, Path, Auth string
		Body               map[string]any
	}
	var mu sync.Mutex
	var requests []sent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := sent{Method: r.Method, Path: r.URL.RequestURI(), Auth: r.Header.Get("Authorization")}
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &req.Body)
		mu.Lock()
		requests = append(requests, req)
		mu.Unlock()
		switch {
		case r.URL.Path == "/me":
			_, _ = io.WriteString(w, `{"name":"notes-bot"}`)
		case r.URL.Path == "/updates" && r.URL.Query().Get("after") == "":
			_, _ = io.WriteString(w, `{"messages":[{"id":7,"chat":"c1","from":"u1","name":"Ada","username":"ada","text":"hello"},{"id":8,"chat":"g1","group":true,"from":"u2","text":"@bot hi","mentions_me":true},{"id":9,"chat":"c1","from":"u1","pressed":"q0:1"}]}`)
		case r.URL.Path == "/updates":
			_, _ = io.WriteString(w, `{"messages":[]}`)
		case r.URL.Path == "/messages":
			_, _ = io.WriteString(w, `{"id":"m1"}`)
		case r.URL.Path == "/login/start":
			_, _ = io.WriteString(w, `{"ticket":"t-1","url":"https://notes.example/device","code":"NOTE-42","expires_in":300}`)
		case r.URL.Path == "/login/poll" && req.Body["ticket"] != "t-1":
			_, _ = io.WriteString(w, `{"status":"failed","error":"no such ticket"}`)
		case r.URL.Path == "/login/poll" && req.Body["code"] == nil:
			_, _ = io.WriteString(w, `{"status":"code_required"}`)
		case r.URL.Path == "/login/poll":
			_, _ = io.WriteString(w, `{"status":"ok","name":"notes-bot","token":"nt_new"}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer server.Close()

	plugin, _ := writeTestPlugin(t, `{"name":"notes","title":"Notes Chat",
  "channel":{"id":"notes_chat","entry":"channel.js","contact_prefixes":["noteschat:"],"max_text_length":4000,"capabilities":["dm","group","edit","typing","questions"]},
  "config":[{"key":"server_url","type":"string","required":true},{"key":"bot_token","type":"secret","required":true}]}`,
		map[string]string{"channel.js": string(module)})

	clicks := make(chan QuestionClickEvent, 8)
	start := func(t *testing.T) (*jsHost, chan InboundEvent, chan StatusReport) {
		t.Helper()
		events, statuses := make(chan InboundEvent, 8), make(chan StatusReport, 8)
		host, err := startJSHost(context.Background(), jsHostOptions{
			Plugin:        plugin,
			Config:        map[string]any{"server_url": server.URL + "/", "bot_token": "nt_123", "owner_chat": "c1"},
			RedactSecrets: []string{"nt_123"},
			FileCacheDir:  t.TempDir(),
			Logger:        slog.Default(),
			OnDeliver: func(_ context.Context, ev InboundEvent) error {
				events <- ev
				return nil
			},
			// The question the button belongs to is closed.
			OnQuestionClick: func(_ context.Context, ev QuestionClickEvent) (QuestionClickResult, error) {
				clicks <- ev
				return QuestionClickResult{Answered: false}, nil
			},
			OnStatus: func(st StatusReport) { statuses <- st },
		})
		if err != nil {
			t.Fatal(err)
		}
		return host, events, statuses
	}
	next := func(t *testing.T, events chan InboundEvent) InboundEvent {
		t.Helper()
		select {
		case ev := <-events:
			return ev
		case <-time.After(10 * time.Second):
			t.Fatal("no message was handed over")
			return InboundEvent{}
		}
	}

	host, events, statuses := start(t)
	for _, name := range []string{"run", "sendText", "editText", "sendTyping", "sendQuestion", "updateQuestion", "notifyTargets", "onWebhook"} {
		if !host.HasHook(context.Background(), name) {
			t.Errorf("the example does not export %s", name)
		}
	}
	runCtx, stopRun := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = host.CallHook(runCtx, "run", nil, nil)
	}()
	first, second := next(t, events), next(t, events)
	if first.ChatID != "c1" || first.ChatType != "dm" || first.MessageID != "7" || first.SenderID != "u1" || first.SenderName != "Ada" || first.SenderUsername != "ada" || first.Text != "hello" || first.MentionedSelf {
		t.Errorf("first message = %+v", first)
	}
	if second.ChatID != "g1" || second.ChatType != "group" || second.MessageID != "8" || !second.MentionedSelf {
		t.Errorf("second message = %+v", second)
	}
	// A press of a button is handed over as one, and a press on a closed question is told so.
	select {
	case click := <-clicks:
		if click.QuestionID != "q0" || click.OptionIndex != 1 || click.UserID != "u1" || click.ChatID != "c1" {
			t.Errorf("press = %+v", click)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no press was handed over")
	}
	if st := <-statuses; st.State != "connecting" {
		t.Errorf("first status = %+v", st)
	}
	if st := <-statuses; st.State != "online" || st.Account != "notes-bot" {
		t.Errorf("second status = %+v", st)
	}

	// The runtime sends while run goes on receiving.
	ctx := context.Background()
	var res SendTextResult
	if err := host.CallHook(ctx, "sendText", SendTextRequest{ChatID: "c1", Text: "hi Ada", ReplyTo: "7"}, &res); err != nil || res.MessageID != "m1" {
		t.Fatalf("sendText = %+v, %v", res, err)
	}
	if err := host.CallHook(ctx, "editText", EditTextRequest{ChatID: "c1", MessageID: "m1", Text: "hi, Ada"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := host.CallHook(ctx, "sendTyping", TypingRequest{ChatID: "c1"}, nil); err != nil {
		t.Fatal(err)
	}
	var asked SendTextResult
	if err := host.CallHook(ctx, "sendQuestion", QuestionPromptRequest{ChatID: "c1", ReplyTo: "7", QuestionID: "q1", Text: "Tea or coffee?",
		Options: []QuestionOption{{Index: 0, Label: "Tea"}, {Index: 1, Label: "Coffee"}}}, &asked); err != nil || asked.MessageID != "m1" {
		t.Fatalf("sendQuestion = %+v, %v", asked, err)
	}
	chosen := 1
	if err := host.CallHook(ctx, "updateQuestion", QuestionUpdateRequest{ChatID: "c1", MessageID: "m1", QuestionID: "q1", Answered: true,
		SelectedIndex: &chosen, AnswerText: "Coffee", Outcome: "Answer: Coffee"}, nil); err != nil {
		t.Fatal(err)
	}
	var targets []string
	if err := host.CallHook(ctx, "notifyTargets", nil, &targets); err != nil || !reflect.DeepEqual(targets, []string{"notes_chat:c1"}) {
		t.Fatalf("notifyTargets = %v, %v", targets, err)
	}
	// With the "webhook" capability its onWebhook would be given the service's requests.
	var refused, taken WebhookResponse
	hook := WebhookRequest{Method: http.MethodPost, Headers: map[string]string{"x-notes-token": "wrong"}, Body: `{"id":9,"chat":"c1","from":"u1","text":"by webhook"}`}
	if err := host.CallHook(ctx, "onWebhook", hook, &refused); err != nil || refused.Status != http.StatusUnauthorized {
		t.Fatalf("onWebhook with a wrong token = %+v, %v", refused, err)
	}
	hook.Headers["x-notes-token"] = "nt_123"
	if err := host.CallHook(ctx, "onWebhook", hook, &taken); err != nil || taken.Status != 0 || taken.Body != nil {
		t.Fatalf("onWebhook = %+v, %v", taken, err)
	}
	if ev := next(t, events); ev.MessageID != "9" || ev.ChatID != "c1" || ev.Text != "by webhook" {
		t.Errorf("message by webhook = %+v", ev)
	}

	// The sign-in: a link and a code, then the code the service asks for, then the token.
	for _, name := range channelLoginFunctions {
		if !host.HasHook(ctx, name) {
			t.Errorf("the example does not export %s", name)
		}
	}
	var started struct {
		State        map[string]any `json:"state"`
		AuthURL      string         `json:"authUrl"`
		UserCode     string         `json:"userCode"`
		ExpiresInSec int            `json:"expiresInSec"`
	}
	if err := host.CallHook(ctx, "loginStart", nil, &started); err != nil || started.AuthURL != "https://notes.example/device" || started.UserCode != "NOTE-42" || started.ExpiresInSec != 300 || started.State["ticket"] != "t-1" {
		t.Fatalf("loginStart = %+v, %v", started, err)
	}
	type polled struct {
		Status  string            `json:"status"`
		Account string            `json:"account"`
		Secrets map[string]string `json:"secrets"`
	}
	var needCode, confirmed polled
	if err := host.CallHook(ctx, "loginPoll", map[string]any{"state": started.State}, &needCode); err != nil || needCode.Status != "need_code" {
		t.Fatalf("loginPoll = %+v, %v", needCode, err)
	}
	if err := host.CallHook(ctx, "loginPoll", map[string]any{"state": started.State, "verifyCode": "1234"}, &confirmed); err != nil ||
		confirmed.Status != "confirmed" || confirmed.Account != "notes-bot" || confirmed.Secrets["bot_token"] != "nt_new" {
		t.Fatalf("loginPoll with the code = %+v, %v", confirmed, err)
	}
	if err := host.CallHook(ctx, "loginLogout", nil, nil); err != nil {
		t.Fatal(err)
	}
	stopRun()
	host.Close()
	<-done

	mu.Lock()
	var sends, notices []sent
	for _, r := range requests {
		if r.Auth != "Bearer nt_123" {
			t.Errorf("%s %s was sent with %q", r.Method, r.Path, r.Auth)
		}
		switch {
		case r.Path == "/notices":
			notices = append(notices, r)
		case r.Method != http.MethodGet:
			sends = append(sends, r)
		}
	}
	requests = nil
	mu.Unlock()
	if len(notices) != 1 || notices[0].Body["chat"] != "c1" || notices[0].Body["text"] != "This question is closed." {
		t.Errorf("notices = %+v", notices)
	}
	// The sign-in's four requests come after the five sends.
	if len(sends) != 9 || sends[5].Path != "/login/start" || sends[6].Path != "/login/poll" || sends[7].Body["code"] != "1234" || sends[8].Path != "/logout" {
		t.Errorf("sent = %+v", sends)
	}
	if len(sends) > 5 {
		sends = sends[:5]
	}
	if len(sends) == 5 {
		buttons, _ := sends[3].Body["buttons"].([]any)
		second, _ := buttons[len(buttons)-1].(map[string]any)
		if sends[3].Path != "/messages" || sends[3].Body["text"] != "Tea or coffee?" || len(buttons) != 2 || second["text"] != "Coffee" || second["data"] != "q1:1" {
			t.Errorf("question = %+v", sends[3])
		}
		if left, _ := sends[4].Body["buttons"].([]any); sends[4].Method != http.MethodPatch || sends[4].Path != "/messages/m1" || sends[4].Body["text"] != "Answer: Coffee" || len(left) != 0 {
			t.Errorf("settled question = %+v", sends[4])
		}
	}
	if len(sends) != 5 || sends[0].Path != "/messages" || sends[0].Body["chat"] != "c1" || sends[0].Body["text"] != "hi Ada" || sends[0].Body["reply_to"] != "7" ||
		sends[1].Method != http.MethodPatch || sends[1].Path != "/messages/m1" || sends[1].Body["text"] != "hi, Ada" || sends[2].Path != "/typing" {
		t.Errorf("sent = %+v", sends)
	}

	// Started again, it asks for what came after the last message it handed over.
	host, events, _ = start(t)
	defer host.Close()
	runCtx, stopRun = context.WithCancel(context.Background())
	defer stopRun()
	go func() { _ = host.CallHook(runCtx, "run", nil, nil) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		var asked string
		for _, r := range requests {
			if strings.HasPrefix(r.Path, "/updates") {
				asked = r.Path
				break
			}
		}
		mu.Unlock()
		if asked != "" {
			if asked != "/updates?after=9" {
				t.Errorf("after a restart it asked for %s", asked)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("after a restart it did not ask for messages")
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case ev := <-events:
		t.Errorf("a message was handed over twice: %+v", ev)
	default:
	}
}
