package pluginchannel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/contactsruntime"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// The built-in channel-line plugin against a stand-in for the LINE Messaging API. Webhook
// requests are signed here as LINE signs them; nothing leaves this machine.

const (
	lineTestToken  = "line-test-access-token-0123456789"
	lineTestSecret = "line-test-channel-secret-abcdef"
	lineBotUserID  = "Ubot000000000000000000000000000001"
)

// lineOut is one call of the reply or the push endpoint.
type lineOut struct {
	via      string // "reply" or "push"
	to       string // the chat: of a reply, the one its token was issued for
	token    string
	retryKey string
	status   int
	messages []map[string]any
	raw      string
}

func (o lineOut) texts() []string {
	var out []string
	for _, m := range o.messages {
		if m["type"] == "text" {
			out = append(out, asStr(m["text"]))
		}
	}
	return out
}

type lineContent struct {
	data []byte
	mime string
}

type lineDownload struct {
	id, auth string
}

// lineMock is the Messaging API (under /api) and the content API (under /data).
type lineMock struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// tokenChats says which chat a reply token was issued for; a token is taken out once used.
	tokenChats map[string]string
	deadTokens map[string]bool
	usedTokens map[string]bool
	// pushFailures is how many of the next pushes are answered 500.
	pushFailures int
	// infoStatus, when set, answers GET /v2/bot/info.
	infoStatus int
	// profilesFail answers every profile lookup 500.
	profilesFail bool
	names        map[string]string
	content      map[string]lineContent

	infoCalls int
	out       []lineOut
	loading   []string
	lookups   []string
	downloads []lineDownload
	nextID    int
}

func newLineMock(t *testing.T) *lineMock {
	t.Helper()
	m := &lineMock{
		t: t, tokenChats: map[string]string{}, deadTokens: map[string]bool{}, usedTokens: map[string]bool{},
		names: map[string]string{}, content: map[string]lineContent{},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *lineMock) apiBase() string  { return m.srv.URL + "/api" }
func (m *lineMock) dataBase() string { return m.srv.URL + "/data" }

func (m *lineMock) fail(w http.ResponseWriter, status int, message string, details ...map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]any{"message": message}
	if len(details) > 0 {
		body["details"] = details
	}
	_ = json.NewEncoder(w).Encode(body)
}

func (m *lineMock) serve(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	if path := strings.TrimPrefix(r.URL.Path, "/data"); path != r.URL.Path {
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/v2/bot/message/"), "/content")
		m.mu.Lock()
		m.downloads = append(m.downloads, lineDownload{id: id, auth: auth})
		item, ok := m.content[id]
		m.mu.Unlock()
		if auth != "Bearer "+lineTestToken {
			m.fail(w, http.StatusUnauthorized, "Authentication failed")
			return
		}
		if !ok {
			m.fail(w, http.StatusNotFound, "Not found")
			return
		}
		w.Header().Set("Content-Type", item.mime)
		_, _ = w.Write(item.data)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api")
	if path == r.URL.Path {
		http.NotFound(w, r)
		return
	}
	if auth != "Bearer "+lineTestToken {
		m.mu.Lock()
		if path == "/v2/bot/info" {
			m.infoCalls++
		}
		m.mu.Unlock()
		m.fail(w, http.StatusUnauthorized, "Authentication failed. Confirm that the access token in the authorization header is valid.")
		return
	}
	ok := func(body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	switch {
	case r.Method == http.MethodGet && path == "/v2/bot/info":
		m.mu.Lock()
		m.infoCalls++
		status := m.infoStatus
		m.mu.Unlock()
		if status != 0 {
			m.fail(w, status, "Forbidden")
			return
		}
		ok(map[string]any{"userId": lineBotUserID, "basicId": "@morphbot", "displayName": "Morph Bot"})
	case r.Method == http.MethodGet && (strings.HasPrefix(path, "/v2/bot/profile/") || strings.HasPrefix(path, "/v2/bot/group/") || strings.HasPrefix(path, "/v2/bot/room/")):
		userID := path[strings.LastIndex(path, "/")+1:]
		m.mu.Lock()
		m.lookups = append(m.lookups, path)
		name, known := m.names[userID]
		failing := m.profilesFail
		m.mu.Unlock()
		if failing {
			m.fail(w, http.StatusInternalServerError, "Internal error")
			return
		}
		if !known {
			m.fail(w, http.StatusNotFound, "Not found")
			return
		}
		ok(map[string]any{"userId": userID, "displayName": name})
	case r.Method == http.MethodPost && path == "/v2/bot/chat/loading/start":
		var body struct {
			ChatID string `json:"chatId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.Lock()
		m.loading = append(m.loading, body.ChatID)
		m.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "{}")
	case r.Method == http.MethodPost && (path == "/v2/bot/message/reply" || path == "/v2/bot/message/push"):
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			ReplyToken string           `json:"replyToken"`
			To         string           `json:"to"`
			Messages   []map[string]any `json:"messages"`
		}
		_ = json.Unmarshal(raw, &body)
		call := lineOut{via: "push", to: body.To, token: body.ReplyToken, retryKey: r.Header.Get("X-Line-Retry-Key"), messages: body.Messages, raw: string(raw), status: http.StatusOK}
		m.mu.Lock()
		message := ""
		var details []map[string]string
		if path == "/v2/bot/message/reply" {
			call.via, call.to = "reply", m.tokenChats[body.ReplyToken]
			if m.deadTokens[body.ReplyToken] || m.usedTokens[body.ReplyToken] || call.to == "" {
				call.status, message = http.StatusBadRequest, "Invalid reply token"
			}
			m.usedTokens[body.ReplyToken] = true
		} else if m.pushFailures > 0 {
			m.pushFailures--
			call.status, message = http.StatusInternalServerError, "Internal error"
		}
		if call.status == http.StatusOK && strings.Contains(string(raw), "REJECT-ME") {
			call.status, message = http.StatusBadRequest, "The request body has 1 error(s)"
			details = []map[string]string{{"message": "May not be empty", "property": "messages[0].text"}}
		}
		var sent []map[string]any
		if call.status == http.StatusOK {
			for range body.Messages {
				m.nextID++
				sent = append(sent, map[string]any{"id": fmt.Sprintf("sent-%d", m.nextID), "quoteToken": "q"})
			}
		}
		m.out = append(m.out, call)
		m.mu.Unlock()
		if call.status != http.StatusOK {
			m.fail(w, call.status, message, details...)
			return
		}
		ok(map[string]any{"sentMessages": sent})
	default:
		http.NotFound(w, r)
	}
}

func (m *lineMock) calls() []lineOut {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]lineOut(nil), m.out...)
}

// sentTexts is every text that reached chat, in order, by reply or by push.
func (m *lineMock) sentTexts(chat string) []string {
	var out []string
	for _, call := range m.calls() {
		if call.status == http.StatusOK && call.to == chat {
			out = append(out, call.texts()...)
		}
	}
	return out
}

func lineSign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func lineUser(userID string) map[string]any {
	return map[string]any{"type": "user", "userId": userID}
}

func lineGroup(groupID, userID string) map[string]any {
	return map[string]any{"type": "group", "groupId": groupID, "userId": userID}
}

type lineRun struct {
	t        *testing.T
	mock     *lineMock
	cacheDir string
	stateDir string
	paths    runtimepaths.Paths
	logs     *syncBuffer
	ctx      context.Context
	stop     func()
	seq      int

	mu       sync.Mutex
	prompts  []string
	images   []int
	heard    []llm.TranscriptionRequest
	statuses []StatusReport
}

type lineRunOptions struct {
	transcript string
	config     map[string]any
	groupMode  string
	// offline starts a channel that is not expected to go online.
	offline bool
}

// startLine runs the built-in plugin against the mock, with a model that does what the message
// says and answers anything else at once.
func startLine(t *testing.T, mock *lineMock, opts lineRunOptions) *lineRun {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-line"))
	if err != nil {
		t.Fatal(err)
	}
	if report := plugins.Validate(root); !report.OK() {
		t.Fatalf("plugins.Validate(channel-line): %v", report.Problems)
	}
	run := &lineRun{t: t, mock: mock, cacheDir: t.TempDir(), stateDir: t.TempDir(), logs: &syncBuffer{}}
	plugin, err := plugins.Load(root, plugins.LoadOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("plugins.Load: %v", err)
	}
	if plugin.Channel == nil || plugin.Channel.ID != "line" {
		t.Fatalf("channel = %+v", plugin.Channel)
	}
	run.paths = runtimepaths.FromReader(mapReader{"file_state_dir": run.stateDir, "file_cache_dir": run.cacheDir})

	model := llmClientFunc(func(_ context.Context, req llm.Request) (llm.Result, error) {
		var all strings.Builder
		userText, toolResult := "", ""
		images := 0
		for _, m := range req.Messages {
			all.WriteString(m.Content + "\n")
			switch m.Role {
			case "user":
				userText, toolResult, images = m.Content, "", 0
				for _, p := range m.Parts {
					if p.DataBase64 != "" || p.URL != "" {
						images++
					}
				}
			case "tool":
				toolResult += m.Content + "\n"
			}
		}
		run.mu.Lock()
		run.prompts = append(run.prompts, all.String())
		run.images = append(run.images, images)
		run.mu.Unlock()
		final := func(text string) (llm.Result, error) {
			out, _ := json.Marshal(map[string]any{"type": "final", "output": text})
			return llm.Result{Text: string(out)}, nil
		}
		call := func(name string, args map[string]any) (llm.Result, error) {
			return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-" + name, Name: name, Arguments: args}}}, nil
		}
		switch {
		case toolResult != "" && strings.Contains(userText, "run guarded curl"):
			return final("approved command finished")
		case toolResult != "":
			return final("done: " + strings.TrimSpace(toolResult))
		case strings.Contains(userText, "run guarded curl"):
			return call("bash", map[string]any{"command": "curl -s https://example.com/hook"})
		case strings.Contains(userText, "ask me plainly"):
			return call("ask_user", map[string]any{"question": "Tea or coffee?", "options": []any{map[string]any{"label": "Tea"}, map[string]any{"label": "Coffee"}}})
		case strings.Contains(userText, "ask me in detail"):
			return call("ask_user", map[string]any{"question": "Which plan?", "options": []any{
				map[string]any{"label": "Small", "description": "One seat"}, map[string]any{"label": "Large", "description": "Ten seats"},
			}})
		case strings.Contains(userText, "write a long answer"):
			return final(strings.TrimSpace(strings.Repeat("word ", 1500)))
		case strings.Contains(userText, "answer with REJECT-ME"):
			return final("REJECT-ME")
		}
		return final(fmt.Sprintf("line reply ok (images=%d)", images))
	})

	guardDir := filepath.Join(run.stateDir, "guard")
	_ = os.MkdirAll(guardDir, 0o755)
	approvalStore, err := guard.NewFileApprovalStore(filepath.Join(guardDir, "approvals.json"), filepath.Join(guardDir, "locks"))
	if err != nil {
		t.Fatal(err)
	}
	g := guard.New(guard.Config{Enabled: true, Approvals: guard.ApprovalsConfig{Enabled: true}}, nil, approvalStore)
	logger := slog.New(slog.NewTextHandler(run.logs, nil))
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return logger, nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return model, nil },
		CreateTranscriptionClient: func() (llm.TranscriptionClient, error) {
			if opts.transcript == "" {
				return nil, nil
			}
			return transcriberFunc(func(_ context.Context, req llm.TranscriptionRequest) (llm.TranscriptionResult, error) {
				run.mu.Lock()
				run.heard = append(run.heard, req)
				run.mu.Unlock()
				return llm.TranscriptionResult{Text: opts.transcript}, nil
			}), nil
		},
		Registry: func() *tools.Registry {
			reg := tools.NewRegistry()
			reg.Register(stubGuardedBashTool{})
			return reg
		},
		Guard: func(*slog.Logger) (*guard.Guard, error) { return g, nil },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: run.paths,
	}}

	config := map[string]any{
		"channel_access_token": lineTestToken, "channel_secret": lineTestSecret,
		"base_url": mock.apiBase() + "/", "data_base_url": mock.dataBase(),
	}
	for key, value := range opts.config {
		config[key] = value
	}
	ctx, cancel := context.WithCancel(context.Background())
	run.ctx = ctx
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin: plugin, Config: config, RedactSecrets: []string{lineTestToken, lineTestSecret}, FileCacheDir: run.cacheDir,
			GroupTriggerMode: opts.groupMode,
			OnStatusChange: func(st StatusReport) {
				run.mu.Lock()
				run.statuses = append(run.statuses, st)
				run.mu.Unlock()
			},
		})
	}()
	var once sync.Once
	run.stop = func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil && !opts.offline {
					t.Errorf("Run returned %v", err)
				}
			case <-time.After(20 * time.Second):
				t.Error("the channel did not stop")
			}
		})
	}
	t.Cleanup(run.stop)
	if !opts.offline {
		run.wait("the channel to be online", func() bool { return run.status().State == "online" })
	}
	return run
}

func (r *lineRun) wait(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	var calls []string
	for _, call := range r.mock.calls() {
		calls = append(calls, fmt.Sprintf("%s to %q (%d): %s", call.via, call.to, call.status, call.raw))
	}
	r.t.Fatalf("timed out waiting for %s\ncalls:\n%s\nlogs:\n%s", what, strings.Join(calls, "\n"), r.logs.String())
}

func (r *lineRun) status() StatusReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.statuses) == 0 {
		return StatusReport{}
	}
	return r.statuses[len(r.statuses)-1]
}

func (r *lineRun) wasOnline() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, st := range r.statuses {
		if st.State == "online" {
			return true
		}
	}
	return false
}

// prompt is the last prompt the model was given that holds containing, or "".
func (r *lineRun) prompt(containing string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.prompts) - 1; i >= 0; i-- {
		if strings.Contains(r.prompts[i], containing) {
			return r.prompts[i]
		}
	}
	return ""
}

func (r *lineRun) promptCount(containing string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.prompts {
		if strings.Contains(p, containing) {
			n++
		}
	}
	return n
}

// request sends one webhook request as it is, and returns the answer.
func (r *lineRun) request(method string, body []byte, signature string) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequest(method, "/webhooks/channel/line", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	if signature != "" {
		req.Header.Set("X-Line-Signature", signature)
	}
	rec := httptest.NewRecorder()
	WebhookHTTPHandler().ServeHTTP(rec, req)
	return rec
}

// event is a webhook event from source; a reply token is issued for its chat.
func (r *lineRun) event(kind string, source map[string]any, more map[string]any) map[string]any {
	r.seq++
	token := fmt.Sprintf("reply-token-%d", r.seq)
	chat := asStr(source["userId"])
	for _, key := range []string{"groupId", "roomId"} {
		if id := asStr(source[key]); id != "" {
			chat = id
		}
	}
	r.mock.mu.Lock()
	r.mock.tokenChats[token] = chat
	r.mock.mu.Unlock()
	ev := map[string]any{
		"type": kind, "mode": "active", "timestamp": time.Now().UnixMilli(), "source": source,
		"webhookEventId": fmt.Sprintf("01LINEEVENT%06d", r.seq), "deliveryContext": map[string]any{"isRedelivery": false},
		"replyToken": token,
	}
	for key, value := range more {
		ev[key] = value
	}
	return ev
}

func (r *lineRun) text(source map[string]any, id, text string, more map[string]any) map[string]any {
	message := map[string]any{"type": "text", "id": id, "text": text, "quoteToken": "qt-" + id}
	for key, value := range more {
		message[key] = value
	}
	return r.event("message", source, map[string]any{"message": message})
}

func (r *lineRun) postback(source map[string]any, data string) map[string]any {
	return r.event("postback", source, map[string]any{"postback": map[string]any{"data": data}})
}

// post delivers events in one signed webhook request, which must be answered 200 {}.
func (r *lineRun) post(events ...map[string]any) {
	r.t.Helper()
	body, err := json.Marshal(map[string]any{"destination": lineBotUserID, "events": events})
	if err != nil {
		r.t.Fatal(err)
	}
	if rec := r.request(http.MethodPost, body, lineSign(lineTestSecret, body)); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{}" {
		r.t.Fatalf("a signed webhook request was answered %d %q", rec.Code, rec.Body.String())
	}
}

func (r *lineRun) noSecretsInLogs() {
	r.t.Helper()
	if logs := r.logs.String(); strings.Contains(logs, lineTestToken) || strings.Contains(logs, lineTestSecret) {
		r.t.Fatalf("the logs show a credential:\n%s", logs)
	}
}

// The webhook answers only what LINE signed: any other request is refused before anything is
// read from it, and nothing of it reaches the agent.
func TestLinePluginWebhookSignature(t *testing.T) {
	mock := newLineMock(t)
	mock.names["U100"] = "Ada"
	run := startLine(t, mock, lineRunOptions{})
	if st := run.status(); st.Account != "Morph Bot" {
		t.Fatalf("status = %+v, want the bot's display name as the account", st)
	}

	forged := run.text(lineUser("U100"), "m-forged", "forged-message please answer", nil)
	body, _ := json.Marshal(map[string]any{"destination": lineBotUserID, "events": []any{forged}})
	good := lineSign(lineTestSecret, body)
	for _, tc := range []struct {
		name, method, signature string
		body                    []byte
		want                    int
	}{
		{"GET", http.MethodGet, good, body, http.StatusMethodNotAllowed},
		{"PUT", http.MethodPut, good, body, http.StatusMethodNotAllowed},
		{"no signature", http.MethodPost, "", body, http.StatusUnauthorized},
		{"signed with another secret", http.MethodPost, lineSign("another-secret", body), body, http.StatusUnauthorized},
		{"signature of another body", http.MethodPost, lineSign(lineTestSecret, []byte(`{"events":[]}`)), body, http.StatusUnauthorized},
		{"signature cut short", http.MethodPost, good[:len(good)-2], body, http.StatusUnauthorized},
		{"signature with more after it", http.MethodPost, good + "AA", body, http.StatusUnauthorized},
		{"not base64", http.MethodPost, "not a signature", body, http.StatusUnauthorized},
		{"body changed after signing", http.MethodPost, good, append(append([]byte(nil), body...), ' '), http.StatusUnauthorized},
		{"unsigned bad JSON", http.MethodPost, "", []byte(`{"events":`), http.StatusUnauthorized},
	} {
		if rec := run.request(tc.method, tc.body, tc.signature); rec.Code != tc.want {
			t.Fatalf("%s: answered %d, want %d", tc.name, rec.Code, tc.want)
		}
	}

	// Signed, and not JSON: refused, since LINE never sends that.
	bad := []byte(`{"events":[`)
	if rec := run.request(http.MethodPost, bad, lineSign(lineTestSecret, bad)); rec.Code != http.StatusBadRequest {
		t.Fatalf("signed bad JSON was answered %d, want 400", rec.Code)
	}
	// LINE's check of the webhook URL: signed, with no events.
	empty := []byte(`{"destination":"` + lineBotUserID + `","events":[]}`)
	if rec := run.request(http.MethodPost, empty, lineSign(lineTestSecret, empty)); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{}" {
		t.Fatalf("a signed request without events was answered %d %q", rec.Code, rec.Body.String())
	}

	// A signed message is answered, with the reply token it came with.
	hello := run.text(lineUser("U100"), "m-1", "hello-from-ada", nil)
	run.post(hello)
	run.wait("the reply", func() bool { return len(mock.sentTexts("U100")) == 1 })
	calls := mock.calls()
	if len(calls) != 1 || calls[0].via != "reply" || calls[0].token != hello["replyToken"] || !strings.HasPrefix(calls[0].texts()[0], "line reply ok") {
		t.Fatalf("calls = %+v", calls)
	}
	if n := run.promptCount("forged-message"); n != 0 {
		t.Fatalf("a refused request reached the model %d times", n)
	}
	// The sender is named to the agent, and is a contact now.
	if prompt := run.prompt("hello-from-ada"); !strings.Contains(prompt, "Ada") {
		t.Fatalf("the sender's name did not reach the model:\n%s", prompt)
	}
	svc := contacts.NewService(contacts.NewStoreInStateDir(run.paths.StateDir, run.paths.ContactsDir))
	if contact, ok, err := svc.GetContact(run.ctx, "line_user:U100"); err != nil || !ok || contact.LineUserID != "U100" || contact.ContactNickname != "Ada" {
		t.Fatalf("contact = %+v, %v, %v", contact, ok, err)
	}
	// The loading animation was asked for the chat with the user.
	run.wait("the loading animation", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return len(mock.loading) > 0 && mock.loading[0] == "U100"
	})

	// LINE sends an event again when it is not sure it arrived: it is handled once. An event in
	// standby mode is another module's to answer; an event this bot has no use for is dropped.
	standby := run.text(lineUser("U100"), "m-standby", "standby-message", nil)
	standby["mode"] = "standby"
	follow := run.event("follow", lineUser("U100"), nil)
	sticker := run.event("message", lineUser("U100"), map[string]any{"message": map[string]any{"type": "sticker", "id": "m-sticker", "packageId": "1", "stickerId": "2"}})
	again := run.text(lineUser("U100"), "m-2", "second-from-ada", nil)
	run.post(hello, standby, follow, sticker, again)
	run.post(again)
	run.wait("the second reply", func() bool { return len(mock.sentTexts("U100")) == 2 })
	time.Sleep(300 * time.Millisecond)
	if texts := mock.sentTexts("U100"); len(texts) != 2 {
		t.Fatalf("texts = %q, want two", texts)
	}
	if run.promptCount("standby-message") != 0 {
		t.Fatal("an event in standby mode reached the model")
	}
	// A reply token was never used twice.
	seen := map[string]bool{}
	for _, call := range mock.calls() {
		if call.via != "reply" {
			continue
		}
		if seen[call.token] || call.status != http.StatusOK {
			t.Fatalf("reply call = %+v", call)
		}
		seen[call.token] = true
	}
	// The profile was asked once and remembered.
	mock.mu.Lock()
	lookups := append([]string(nil), mock.lookups...)
	mock.mu.Unlock()
	if len(lookups) != 1 || lookups[0] != "/v2/bot/profile/U100" {
		t.Fatalf("profile lookups = %v", lookups)
	}
	run.noSecretsInLogs()

	// A stopped channel takes no webhook requests.
	run.stop()
	if rec := run.request(http.MethodPost, empty, lineSign(lineTestSecret, empty)); rec.Code != http.StatusNotFound {
		t.Fatalf("a stopped channel's webhook was answered %d, want 404", rec.Code)
	}
}

// A reply goes out with the event's reply token, which is good once: what the token cannot carry
// (a token LINE no longer takes, the later parts of a long reply) is pushed.
func TestLinePluginReplyTokenAndPushFallback(t *testing.T) {
	mock := newLineMock(t)
	mock.profilesFail = true
	run := startLine(t, mock, lineRunOptions{})

	// The token has expired: LINE answers 400, and the same text is pushed. That the sender's
	// name cannot be looked up does not hold the message back.
	expired := run.text(lineUser("U200"), "m-1", "token-expired-message", nil)
	mock.mu.Lock()
	mock.deadTokens[asStr(expired["replyToken"])] = true
	mock.mu.Unlock()
	run.post(expired)
	run.wait("the pushed reply", func() bool { return len(mock.sentTexts("U200")) == 1 })
	calls := mock.calls()
	if len(calls) != 2 || calls[0].via != "reply" || calls[0].status != http.StatusBadRequest || calls[1].via != "push" || calls[1].to != "U200" {
		t.Fatalf("calls = %+v", calls)
	}
	if calls[0].raw == "" || calls[0].texts()[0] != calls[1].texts()[0] {
		t.Fatalf("the push carried %q, the reply %q", calls[1].texts(), calls[0].texts())
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(calls[1].retryKey) {
		t.Fatalf("X-Line-Retry-Key = %q, want a UUID", calls[1].retryKey)
	}

	// A long answer: the first part is the reply, the rest is pushed, in order.
	before := len(mock.calls())
	run.post(run.text(lineUser("U200"), "m-2", "write a long answer", nil))
	run.wait("the long answer", func() bool { return len(mock.sentTexts("U200")) == 3 })
	calls = mock.calls()[before:]
	if len(calls) != 2 || calls[0].via != "reply" || calls[1].via != "push" {
		t.Fatalf("calls = %+v", calls)
	}
	parts := mock.sentTexts("U200")[1:]
	for _, part := range parts {
		if n := len([]rune(part)); n > 4500 {
			t.Fatalf("a part has %d characters, over 4500", n)
		}
	}
	if got, want := strings.Join(strings.Fields(parts[0]+" "+parts[1]), " "), strings.TrimSpace(strings.Repeat("word ", 1500)); got != want {
		t.Fatalf("the long answer arrived as %d and %d characters, not whole", len(parts[0]), len(parts[1]))
	}

	// A push LINE fails with 5xx is sent again under the same retry key.
	doomed := run.text(lineUser("U200"), "m-3", "retry-this-push", nil)
	mock.mu.Lock()
	mock.deadTokens[asStr(doomed["replyToken"])] = true
	mock.pushFailures = 2
	mock.mu.Unlock()
	before = len(mock.calls())
	run.post(doomed)
	run.wait("the retried push", func() bool { return len(mock.sentTexts("U200")) == 4 })
	calls = mock.calls()[before:]
	if len(calls) != 4 || calls[1].status != 500 || calls[2].status != 500 || calls[3].status != 200 {
		t.Fatalf("calls = %+v", calls)
	}
	if calls[1].retryKey == "" || calls[1].retryKey != calls[2].retryKey || calls[2].retryKey != calls[3].retryKey {
		t.Fatalf("retry keys = %q, %q, %q", calls[1].retryKey, calls[2].retryKey, calls[3].retryKey)
	}

	// A message LINE refuses for what it says is not sent again, and the channel stays up.
	before = len(mock.calls())
	run.post(run.text(lineUser("U200"), "m-4", "answer with REJECT-ME", nil))
	run.wait("the refused reply", func() bool { return len(mock.calls()) > before })
	time.Sleep(300 * time.Millisecond)
	if calls = mock.calls()[before:]; len(calls) != 1 || calls[0].via != "reply" || calls[0].status != http.StatusBadRequest {
		t.Fatalf("calls = %+v", calls)
	}
	run.post(run.text(lineUser("U200"), "m-5", "still-there?", nil))
	run.wait("a reply after the refused one", func() bool { return len(mock.sentTexts("U200")) == 5 })
	if st := run.status(); st.State != "online" {
		t.Fatalf("status = %+v", st)
	}
	run.noSecretsInLogs()
}

// In a group the bot answers when it is mentioned (strict, the default), only in the groups it
// is allowed in, and never shows the loading animation, which LINE has for one-to-one chats only.
func TestLinePluginGroups(t *testing.T) {
	mock := newLineMock(t)
	mock.names["U300"] = "Grace"
	run := startLine(t, mock, lineRunOptions{config: map[string]any{"allowed_group_ids": "Callowed, line:Csecond\nRroom1"}})

	mention := func(text, name string, self bool, userID string) map[string]any {
		mentionee := map[string]any{"index": strings.Index(text, name), "length": len(name), "type": "user"}
		if self {
			mentionee["isSelf"] = true
		}
		if userID != "" {
			mentionee["userId"] = userID
		}
		return map[string]any{"mention": map[string]any{"mentionees": []any{mentionee}}}
	}

	// Not mentioned: not answered. A group that is not allowed: dropped, mention or not.
	run.post(run.text(lineGroup("Callowed", "U300"), "g-1", "chatter-nobody-asked", nil))
	shut := "@Morph Bot let-me-in"
	run.post(run.text(lineGroup("Cforbidden", "U300"), "g-2", shut, mention(shut, "@Morph Bot", true, lineBotUserID)))
	// Mentioned, as LINE marks it (isSelf) and by the bot's user id.
	first := "@Morph Bot what-is-up"
	firstEvent := run.text(lineGroup("Callowed", "U300"), "g-3", first, mention(first, "@Morph Bot", true, ""))
	run.post(firstEvent)
	run.wait("the reply to the mention", func() bool { return len(mock.sentTexts("Callowed")) == 1 })
	second := "hey @Morph Bot by-user-id"
	run.post(run.text(lineGroup("Csecond", "U300"), "g-4", second, mention(second, "@Morph Bot", false, lineBotUserID)))
	run.wait("the reply to the mention by id", func() bool { return len(mock.sentTexts("Csecond")) == 1 })
	// A mention of somebody else is not one of the bot.
	other := "@Linus other-person-mentioned"
	run.post(run.text(lineGroup("Callowed", "U300"), "g-5", other, mention(other, "@Linus", false, "Uother")))
	// A room is a group chat too.
	inRoom := "@Morph Bot in-the-room"
	run.post(run.text(map[string]any{"type": "room", "roomId": "Rroom1", "userId": "U300"}, "g-6", inRoom, mention(inRoom, "@Morph Bot", true, "")))
	run.wait("the reply in the room", func() bool { return len(mock.sentTexts("Rroom1")) == 1 })

	time.Sleep(300 * time.Millisecond)
	if n := len(mock.sentTexts("Callowed")); n != 1 {
		t.Fatalf("%d texts to the allowed group, want 1", n)
	}
	if texts := mock.sentTexts("Cforbidden"); len(texts) != 0 {
		t.Fatalf("texts to a group that is not allowed = %q", texts)
	}
	for _, unwanted := range []string{"chatter-nobody-asked", "let-me-in", "other-person-mentioned"} {
		if run.promptCount(unwanted) != 0 {
			t.Fatalf("%q reached the model", unwanted)
		}
	}
	// The mention itself is taken out of what the agent reads.
	prompt := run.prompt("what-is-up")
	if prompt == "" || strings.Contains(prompt, "@Morph Bot what-is-up") || !strings.Contains(prompt, "Grace") {
		t.Fatalf("prompt for the mention:\n%s", prompt)
	}
	// The mention was answered with its own reply token.
	for _, call := range mock.calls() {
		if call.to == "Callowed" && (call.via != "reply" || call.token != firstEvent["replyToken"]) {
			t.Fatalf("call to the group = %+v", call)
		}
	}
	// The name came from the group's and the room's member lists.
	mock.mu.Lock()
	lookups, loading := strings.Join(mock.lookups, " "), append([]string(nil), mock.loading...)
	mock.mu.Unlock()
	if !strings.Contains(lookups, "/v2/bot/group/Callowed/member/U300") {
		t.Fatalf("lookups = %s", lookups)
	}
	if len(loading) != 0 {
		t.Fatalf("the loading animation was asked for %v", loading)
	}
	// The contact knows the groups its user was met in, for a later send there.
	svc := contacts.NewService(contacts.NewStoreInStateDir(run.paths.StateDir, run.paths.ContactsDir))
	contact, ok, err := svc.GetContact(run.ctx, "line_user:U300")
	if err != nil || !ok || !slicesContain(contact.LineChatIDs, "Callowed") || !slicesContain(contact.LineChatIDs, "Rroom1") {
		t.Fatalf("contact = %+v, %v, %v", contact, ok, err)
	}
	run.noSecretsInLogs()
}

// An image and an audio message are fetched from LINE's content API with the access token, kept
// in the file cache, and given to the agent: the image to look at, the audio as its transcript.
// A file LINE does not give is no reason to lose the message.
func TestLinePluginInboundImageAndAudio(t *testing.T) {
	mock := newLineMock(t)
	image, audio := []byte("\xff\xd8\xff\xe0JPEG_BYTES_FROM_THE_USER"), []byte("M4A_BYTES_FROM_THE_USER")
	mock.content["img-1"] = lineContent{data: image, mime: "image/jpeg"}
	mock.content["aud-1"] = lineContent{data: audio, mime: "audio/x-m4a"}
	run := startLine(t, mock, lineRunOptions{transcript: "remember to buy milk"})

	replies := 0
	deliver := func(what string, message map[string]any) {
		t.Helper()
		run.post(run.event("message", lineUser("U400"), map[string]any{"message": message}))
		replies++
		run.wait("the reply to "+what, func() bool { return len(mock.sentTexts("U400")) >= replies })
	}
	deliver("the image", map[string]any{"type": "image", "id": "img-1", "contentProvider": map[string]any{"type": "line"}})
	// The model of this test takes no pictures: the agent is told where the file is.
	if prompt := run.prompt("_line_img-1.jpg"); !strings.Contains(prompt, "file_cache_dir/line/") {
		t.Fatalf("the image did not reach the model:\n%s", run.logs.String())
	}
	deliver("the audio", map[string]any{"type": "audio", "id": "aud-1", "duration": 4000, "contentProvider": map[string]any{"type": "line"}})
	voicePrompt := run.prompt("remember to buy milk")
	if voicePrompt == "" || !strings.Contains(voicePrompt, "[attached file: line_aud-1.m4a") {
		t.Fatalf("the audio's transcript and file did not reach the model:\n%s", run.logs.String())
	}
	run.mu.Lock()
	heard := len(run.heard)
	run.mu.Unlock()
	if heard != 1 {
		t.Fatalf("transcription was asked %d times, want once (the audio only)", heard)
	}
	// LINE no longer has the content: the message is delivered all the same.
	deliver("the image that is gone", map[string]any{"type": "image", "id": "img-gone", "contentProvider": map[string]any{"type": "line"}})
	if prompt := run.prompt("line_img-gone.jpg"); prompt == "" {
		t.Fatalf("the message whose image could not be fetched did not reach the model:\n%s", run.logs.String())
	}

	mock.mu.Lock()
	downloads := append([]lineDownload(nil), mock.downloads...)
	mock.mu.Unlock()
	if len(downloads) != 3 || downloads[0].id != "img-1" || downloads[1].id != "aud-1" || downloads[2].id != "img-gone" {
		t.Fatalf("downloads = %+v", downloads)
	}
	for _, download := range downloads {
		if download.auth != "Bearer "+lineTestToken {
			t.Fatalf("download of %s had Authorization %q", download.id, download.auth)
		}
	}
	cached := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(run.cacheDir, "line"))
	if err != nil {
		t.Fatalf("file cache: %v", err)
	}
	for _, entry := range entries {
		data, _ := os.ReadFile(filepath.Join(run.cacheDir, "line", entry.Name()))
		cached[string(data)] = true
	}
	if len(entries) != 2 || !cached[string(image)] || !cached[string(audio)] {
		t.Fatalf("the file cache holds %d files, want the image and the audio", len(entries))
	}
	run.noSecretsInLogs()
}

// An approval and a question are asked with buttons, and a press comes back as a postback event.
func TestLinePluginApprovalAndQuestionPostbacks(t *testing.T) {
	mock := newLineMock(t)
	run := startLine(t, mock, lineRunOptions{})
	user := lineUser("U500")
	find := func(pattern *regexp.Regexp) (lineOut, string) {
		for _, call := range mock.calls() {
			if match := pattern.FindStringSubmatch(call.raw); match != nil && call.status == http.StatusOK {
				return call, match[1]
			}
		}
		return lineOut{}, ""
	}

	// The approval: a Buttons template with Approve and Deny, sent as the reply to the message.
	ask := run.text(user, "m-1", "run guarded curl", nil)
	run.post(ask)
	approvalData := regexp.MustCompile(`"data":"ap:([^"]+):1"`)
	var approval lineOut
	var approvalID string
	run.wait("the approval buttons", func() bool { approval, approvalID = find(approvalData); return approvalID != "" })
	if approval.via != "reply" || approval.token != ask["replyToken"] || !strings.Contains(approval.raw, `"type":"buttons"`) ||
		!strings.Contains(approval.raw, `"label":"Approve"`) || !strings.Contains(approval.raw, `"label":"Deny"`) || !strings.Contains(approval.raw, `"data":"ap:`+approvalID+`:0"`) {
		t.Fatalf("approval = %+v", approval)
	}
	// A press by somebody else, in another chat, approves nothing; neither does a postback that
	// is not one of this bot's buttons.
	run.post(run.postback(lineUser("U599"), "ap:"+approvalID+":1"), run.postback(user, "richmenu:open"), run.postback(user, "ap:"+approvalID+":7"))
	time.Sleep(400 * time.Millisecond)
	// What needs approval is too long for the template's own text: it is a text message above
	// the buttons, and the only one so far.
	if texts := mock.sentTexts("U500"); len(texts) != 1 || !strings.Contains(texts[0], "curl -s https://example.com/hook") || len(approval.messages) != 2 {
		t.Fatalf("texts before the approval = %q", texts)
	}
	run.post(run.postback(user, "ap:"+approvalID+":1"))
	run.wait("the run to go on after the approval", func() bool {
		texts := mock.sentTexts("U500")
		return len(texts) > 0 && texts[len(texts)-1] == "approved command finished"
	})
	// The message's token went with the buttons, so the answer was pushed.
	calls := mock.calls()
	if last := calls[len(calls)-1]; last.via != "push" || last.to != "U500" {
		t.Fatalf("the answer after the approval = %+v", last)
	}

	// A denial ends the run without the command.
	run.post(run.text(user, "m-2", "run guarded curl again", nil))
	var denyID string
	run.wait("the second approval", func() bool {
		for _, call := range mock.calls() {
			if match := approvalData.FindStringSubmatch(call.raw); match != nil && match[1] != approvalID {
				denyID = match[1]
				return true
			}
		}
		return false
	})
	deny := run.postback(user, "ap:"+denyID+":0")
	run.post(deny)
	run.wait("the denial to be answered", func() bool {
		calls := mock.calls()
		last := calls[len(calls)-1]
		return last.via == "reply" && last.token == deny["replyToken"] && strings.Contains(last.raw, "Denied.")
	})
	time.Sleep(300 * time.Millisecond)
	finished := 0
	for _, text := range mock.sentTexts("U500") {
		if text == "approved command finished" {
			finished++
		}
	}
	if finished != 1 {
		t.Fatalf("the command finished %d times, want once (the approved one): %q", finished, mock.sentTexts("U500"))
	}

	// A question with short choices: a button each.
	run.post(run.text(user, "m-3", "ask me plainly", nil))
	questionData := regexp.MustCompile(`"data":"aq:([^":]+):1"`)
	var question lineOut
	var questionID string
	run.wait("the question buttons", func() bool { question, questionID = find(questionData); return questionID != "" })
	if !strings.Contains(question.raw, `"type":"buttons"`) || !strings.Contains(question.raw, "Tea or coffee?") ||
		!strings.Contains(question.raw, `"label":"Tea"`) || !strings.Contains(question.raw, `"label":"Coffee"`) {
		t.Fatalf("question = %s", question.raw)
	}
	run.post(run.postback(user, "aq:"+questionID+":1"))
	run.wait("the answer to be used", func() bool {
		texts := mock.sentTexts("U500")
		return strings.HasPrefix(texts[len(texts)-1], "done:") && strings.Contains(texts[len(texts)-1], "Coffee")
	})
	// A second press on the same buttons: the question is closed, said with the press's token.
	late := run.postback(user, "aq:"+questionID+":0")
	run.post(late)
	run.wait("the note that the question is closed", func() bool {
		calls := mock.calls()
		last := calls[len(calls)-1]
		return last.via == "reply" && last.token == late["replyToken"] && strings.Contains(last.raw, "This question is closed.")
	})

	// Choices with a description: listed in the text, with a quick reply each.
	run.post(run.text(user, "m-4", "ask me in detail", nil))
	detailData := regexp.MustCompile(`"data":"aq:([^":]+):0"`)
	var detail lineOut
	var detailID string
	run.wait("the question with quick replies", func() bool {
		for _, call := range mock.calls() {
			if match := detailData.FindStringSubmatch(call.raw); match != nil && match[1] != questionID && call.status == http.StatusOK {
				detail, detailID = call, match[1]
				return true
			}
		}
		return false
	})
	if !strings.Contains(detail.raw, `"quickReply"`) || !strings.Contains(detail.raw, "Which plan?") || !strings.Contains(detail.raw, "1. Small — One seat") || !strings.Contains(detail.raw, "2. Large — Ten seats") {
		t.Fatalf("question = %s", detail.raw)
	}
	run.post(run.postback(user, "aq:"+detailID+":0"))
	run.wait("the second answer to be used", func() bool {
		texts := mock.sentTexts("U500")
		return strings.HasPrefix(texts[len(texts)-1], "done:") && strings.Contains(texts[len(texts)-1], "Small")
	})
	run.noSecretsInLogs()
}

// contacts_send and notifications go out through the running channel, as pushes.
func TestLinePluginProactiveContactsSend(t *testing.T) {
	mock := newLineMock(t)
	mock.names["U600"] = "Ada"
	run := startLine(t, mock, lineRunOptions{groupMode: "talkative", config: map[string]any{"owner_user_ids": "U600, line_user:U601"}})
	run.post(run.text(lineUser("U600"), "m-1", "hello there", nil))
	run.wait("the reply", func() bool { return len(mock.sentTexts("U600")) == 1 })
	if !livesend.Running("line") {
		t.Fatal("the running channel does not take live sends")
	}

	sender, err := contactsruntime.NewRoutingSender(run.ctx, contactsruntime.SenderOptions{
		LineCredentials: func() (string, string) {
			t.Error("the HTTP push was prepared while the channel runs")
			return "", ""
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	svc := contacts.NewService(contacts.NewStoreInStateDir(run.paths.StateDir, run.paths.ContactsDir))
	now := time.Now().UTC()
	send := func(key string, decision contacts.ShareDecision, text string) (contacts.ShareOutcome, error) {
		decision.ItemID, decision.IdempotencyKey = "item-"+key, "idem-"+key
		decision.ContentType = "application/json"
		payload, _ := json.Marshal(map[string]string{"text": text})
		decision.PayloadBase64 = base64.RawURLEncoding.EncodeToString(payload)
		return svc.SendDecision(run.ctx, now, decision, sender)
	}

	// The contact the channel recorded when the user wrote.
	if outcome, err := send("known", contacts.ShareDecision{ContactID: "line_user:U600"}, "a note for Ada"); err != nil || !outcome.Accepted {
		t.Fatalf("send to line_user:U600: %+v, %v", outcome, err)
	}
	// A contact as the Go runtime stored it, never seen by this run, and a group it was met in.
	if _, err := svc.UpsertContact(run.ctx, contacts.Contact{
		ContactID: "line_user:U777", Kind: contacts.KindHuman, Channel: contacts.ChannelLine, LineUserID: "U777", LineChatIDs: []string{"Cteam"},
		ContactNickname: "Grace", LastInteractionAt: &now,
	}, now); err != nil {
		t.Fatal(err)
	}
	if outcome, err := send("legacy", contacts.ShareDecision{ContactID: "line_user:U777"}, "a note for Grace"); err != nil || !outcome.Accepted {
		t.Fatalf("send to line_user:U777: %+v, %v", outcome, err)
	}
	if outcome, err := send("group", contacts.ShareDecision{ContactID: "line_user:U777", ChatID: "line:Cteam"}, "a note for the team"); err != nil || !outcome.Accepted {
		t.Fatalf("send to chat line:Cteam: %+v, %v", outcome, err)
	}
	if texts := mock.sentTexts("U600"); len(texts) != 2 || texts[1] != "a note for Ada" {
		t.Fatalf("texts to U600 = %q", texts)
	}
	if texts := mock.sentTexts("U777"); len(texts) != 1 || texts[0] != "a note for Grace" {
		t.Fatalf("texts to U777 = %q", texts)
	}
	if texts := mock.sentTexts("Cteam"); len(texts) != 1 || texts[0] != "a note for the team" {
		t.Fatalf("texts to Cteam = %q", texts)
	}
	for _, call := range mock.calls()[1:] {
		if call.via != "push" || call.retryKey == "" {
			t.Fatalf("a proactive send went as %+v", call)
		}
	}

	// A text over 4500 characters goes as two messages.
	long := strings.TrimSpace(strings.Repeat("word ", 1200))
	if outcome, err := send("long", contacts.ShareDecision{ContactID: "line_user:U777"}, long); err != nil || !outcome.Accepted {
		t.Fatalf("long send: %+v, %v", outcome, err)
	}
	parts := mock.sentTexts("U777")[1:]
	if len(parts) != 2 || len([]rune(parts[0])) > 4500 || parts[0]+parts[1] != long {
		t.Fatalf("the long text went as %d parts", len(parts))
	}

	// A file cannot be sent on LINE, and the caller is told.
	filePath := filepath.Join(run.cacheDir, "report.txt")
	if err := os.WriteFile(filePath, []byte("REPORT"), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, err := send("file", contacts.ShareDecision{ContactID: "line_user:U600", File: &contacts.ShareFile{Path: filePath, Filename: "report.txt"}}, "the report")
	failure := outcome.Error
	if err != nil {
		failure = err.Error()
	}
	if outcome.Accepted || !strings.Contains(failure, "file") {
		t.Fatalf("a file send: %+v, %v", outcome, err)
	}

	// A notification (a heartbeat's, say) goes to the owners.
	if err := livesend.Notify(run.ctx, "line", "heartbeat note"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if texts := mock.sentTexts("U600"); texts[len(texts)-1] != "heartbeat note" {
		t.Fatalf("texts to U600 after the notification = %q", texts)
	}
	if texts := mock.sentTexts("U601"); len(texts) != 1 || texts[0] != "heartbeat note" {
		t.Fatalf("texts to U601 after the notification = %q", texts)
	}

	// A send LINE refuses is the caller's to see, without the token in it.
	outcome, err = send("rejected", contacts.ShareDecision{ContactID: "line_user:U600"}, "REJECT-ME please")
	failure = outcome.Error
	if err != nil {
		failure = err.Error()
	}
	if outcome.Accepted || !strings.Contains(failure, "400") || strings.Contains(failure, lineTestToken) {
		t.Fatalf("outcome = %+v, err = %v, want a failure that names HTTP 400", outcome, err)
	}
	if st := run.status(); st.State != "online" {
		t.Fatalf("status after a refused send = %+v", st)
	}
	run.noSecretsInLogs()
}

// Without its credentials, or with a token LINE refuses, the channel is not online: it says what
// is wrong, and its webhook delivers nothing.
func TestLinePluginNotConfiguredAndRefused(t *testing.T) {
	for _, tc := range []struct {
		name       string
		config     map[string]any
		infoStatus int
		wantWords  string
		wantInfo   bool
	}{
		{name: "no token", config: map[string]any{"channel_access_token": ""}, wantWords: "channel access token"},
		{name: "no secret", config: map[string]any{"channel_secret": " "}, wantWords: "channel secret"},
		{name: "wrong token", config: map[string]any{"channel_access_token": "not-the-token"}, wantWords: "rejected the channel access token", wantInfo: true},
		{name: "forbidden token", infoStatus: http.StatusForbidden, wantWords: "rejected the channel access token", wantInfo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newLineMock(t)
			mock.infoStatus = tc.infoStatus
			run := startLine(t, mock, lineRunOptions{config: tc.config, offline: true})
			run.wait("the offline status", func() bool { return run.status().State == "offline" })
			if st := run.status(); !strings.Contains(st.Detail, tc.wantWords) || strings.Contains(st.Detail, lineTestToken) {
				t.Fatalf("status = %+v", st)
			}
			time.Sleep(300 * time.Millisecond)
			if run.wasOnline() {
				t.Fatal("the channel was online")
			}
			mock.mu.Lock()
			infoCalls := mock.infoCalls
			mock.mu.Unlock()
			if tc.wantInfo != (infoCalls > 0) || infoCalls > 2 {
				t.Fatalf("GET /v2/bot/info was called %d times", infoCalls)
			}
			if calls := mock.calls(); len(calls) != 0 {
				t.Fatalf("calls = %+v", calls)
			}
		})
	}
}
