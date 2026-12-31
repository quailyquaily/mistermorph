package pluginchannel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/runtimetest"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

const (
	slackTestBotToken = "xoxb-test-bot-token"
	slackTestAppToken = "xapp-test-app-token"
)

// slackCall is one Web API call the plugin made.
type slackCall struct {
	Method string
	Auth   string
	Args   map[string]any
	Raw    string
}

// slackMock is Slack as the plugin sees it, on this machine: the Web API methods it calls, a
// Socket Mode endpoint, the upload URL of the external upload flow and a private file to download.
type slackMock struct {
	t        *testing.T
	srv      *httptest.Server
	upgrader websocket.Upgrader

	mu          sync.Mutex
	calls       []slackCall
	acks        map[string]bool
	connections int
	uploads     map[string]string // file id -> bytes received
	downloads   []string          // Authorization of each private file download
	failMethod  map[string]string // method -> error code to answer with
	nextTS      int
	envelopeSeq int

	wsMu   sync.Mutex
	wsConn *websocket.Conn
}

func newSlackMock(t *testing.T) *slackMock {
	t.Helper()
	m := &slackMock{
		t:          t,
		upgrader:   websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }},
		acks:       map[string]bool{},
		uploads:    map[string]string{},
		failMethod: map[string]string{},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(func() {
		m.wsMu.Lock()
		if m.wsConn != nil {
			_ = m.wsConn.Close()
		}
		m.wsMu.Unlock()
		m.srv.Close()
	})
	return m
}

func (m *slackMock) apiURL() string { return m.srv.URL + "/api" }

func (m *slackMock) handle(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/socket":
		m.serveSocket(w, r)
	case strings.HasPrefix(path, "/upload/"):
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.uploads[strings.TrimPrefix(path, "/upload/")] = string(body)
		m.mu.Unlock()
		_, _ = w.Write([]byte("OK - " + fmt.Sprint(len(body))))
	case strings.HasPrefix(path, "/files/"):
		m.mu.Lock()
		m.downloads = append(m.downloads, r.Header.Get("Authorization"))
		m.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+slackTestBotToken {
			// Slack answers a download without the token with its sign-in page.
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>sign in</html>"))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nfake-image"))
	case strings.HasPrefix(path, "/api/"):
		m.serveAPI(w, r, strings.TrimPrefix(path, "/api/"))
	default:
		http.NotFound(w, r)
	}
}

func (m *slackMock) serveAPI(w http.ResponseWriter, r *http.Request, method string) {
	raw, _ := io.ReadAll(r.Body)
	args := map[string]any{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		form, _ := url.ParseQuery(string(raw))
		for key := range form {
			args[key] = form.Get(key)
		}
	} else if len(raw) > 0 {
		_ = json.Unmarshal(raw, &args)
	}
	m.mu.Lock()
	m.calls = append(m.calls, slackCall{Method: method, Auth: r.Header.Get("Authorization"), Args: args, Raw: string(raw)})
	fail := m.failMethod[method]
	m.nextTS++
	ts := fmt.Sprintf("1800000000.%06d", m.nextTS)
	m.mu.Unlock()

	answer := func(v map[string]any) {
		v["ok"] = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	w.Header().Set("Content-Type", "application/json")
	if fail != "" {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": fail})
		return
	}
	wantAuth := "Bearer " + slackTestBotToken
	if method == "apps.connections.open" {
		wantAuth = "Bearer " + slackTestAppToken
	}
	if r.Header.Get("Authorization") != wantAuth {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid_auth"})
		return
	}
	switch method {
	case "auth.test":
		answer(map[string]any{"user_id": "UBOT", "bot_id": "BBOT", "team_id": "T1", "user": "morphbot"})
	case "apps.connections.open":
		answer(map[string]any{"url": "ws" + strings.TrimPrefix(m.srv.URL, "http") + "/socket"})
	case "users.info":
		user := asStr(args["user"])
		answer(map[string]any{"user": map[string]any{"id": user, "name": "name-" + strings.ToLower(user), "profile": map[string]any{"display_name": "Display " + user}}})
	case "bots.info":
		answer(map[string]any{"bot": map[string]any{"id": asStr(args["bot"]), "name": "otherbot", "user_id": "UOTHERBOT"}})
	case "conversations.open":
		answer(map[string]any{"channel": map[string]any{"id": "D" + strings.TrimPrefix(asStr(args["users"]), "U")}})
	case "chat.postMessage":
		answer(map[string]any{"ts": ts, "channel": args["channel"]})
	case "chat.update", "chat.delete", "reactions.add", "files.completeUploadExternal":
		answer(map[string]any{})
	case "files.info":
		answer(map[string]any{"file": map[string]any{"id": args["file"], "url_private_download": m.srv.URL + "/files/late.png"}})
	case "files.getUploadURLExternal":
		id := "F" + strings.ReplaceAll(ts, ".", "")
		answer(map[string]any{"upload_url": m.srv.URL + "/upload/" + id, "file_id": id})
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "unknown_method"})
	}
}

func (m *slackMock) serveSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := m.upgrader.Upgrade(w, r)
	if err != nil {
		return
	}
	m.wsMu.Lock()
	m.wsConn = conn
	_ = conn.WriteJSON(map[string]any{"type": "hello"})
	m.wsMu.Unlock()
	m.mu.Lock()
	m.connections++
	m.mu.Unlock()
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var ack struct {
			EnvelopeID string `json:"envelope_id"`
		}
		if json.Unmarshal(raw, &ack) == nil && ack.EnvelopeID != "" {
			m.mu.Lock()
			m.acks[ack.EnvelopeID] = true
			m.mu.Unlock()
		}
	}
}

// envelope sends one Socket Mode envelope and returns its ID.
func (m *slackMock) envelope(kind string, payload map[string]any) string {
	m.t.Helper()
	m.mu.Lock()
	m.envelopeSeq++
	id := fmt.Sprintf("env-%d", m.envelopeSeq)
	m.mu.Unlock()
	m.wsMu.Lock()
	defer m.wsMu.Unlock()
	if m.wsConn == nil {
		m.t.Fatal("no socket is open")
	}
	if err := m.wsConn.WriteJSON(map[string]any{"envelope_id": id, "type": kind, "payload": payload, "accepts_response_payload": false}); err != nil {
		m.t.Fatalf("write envelope: %v", err)
	}
	return id
}

// message sends a message event of team in channel and returns the envelope's ID.
func (m *slackMock) message(team, channel, user, ts, text string, more map[string]any) string {
	ev := map[string]any{"type": "message", "channel": channel, "user": user, "ts": ts, "text": text}
	if strings.HasPrefix(channel, "D") {
		ev["channel_type"] = "im"
	} else {
		ev["channel_type"] = "channel"
	}
	for k, v := range more {
		ev[k] = v
	}
	return m.envelope("events_api", map[string]any{"team_id": team, "event_id": "Ev" + ts, "type": "event_callback", "event": ev})
}

func (m *slackMock) press(channel, user, messageTS, actionID, value string) string {
	return m.envelope("interactive", map[string]any{
		"type":    "block_actions",
		"team":    map[string]any{"id": "T1"},
		"user":    map[string]any{"id": user},
		"channel": map[string]any{"id": channel},
		"message": map[string]any{"ts": messageTS},
		"actions": []map[string]any{{"action_id": actionID, "value": value}},
	})
}

func (m *slackMock) callsOf(method string) []slackCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []slackCall
	for _, c := range m.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// posted is the chat.postMessage calls to channel whose text contains containing.
func (m *slackMock) posted(channel, containing string) []slackCall {
	var out []slackCall
	for _, c := range m.callsOf("chat.postMessage") {
		if asStr(c.Args["channel"]) == channel && strings.Contains(asStr(c.Args["text"]), containing) {
			out = append(out, c)
		}
	}
	return out
}

func (m *slackMock) acked(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.acks[id]
}

func (m *slackMock) connectionCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connections
}

// slackTestLLM answers like a model would for each of the test's messages, and remembers the
// order it saw them in.
type slackTestLLM struct {
	fileToSend string
	mu         sync.Mutex
	seen       []string
}

func (l *slackTestLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	var userText, toolResult string
	images := 0
	for _, msg := range req.Messages {
		switch msg.Role {
		case "user":
			userText = msg.Content
			images = 0
			for _, p := range msg.Parts {
				if p.DataBase64 != "" || p.URL != "" {
					images++
				}
			}
		case "tool":
			toolResult = msg.Content
		}
	}
	l.mu.Lock()
	l.seen = append(l.seen, userText)
	l.mu.Unlock()

	final := func(text string) (llm.Result, error) {
		out, _ := json.Marshal(map[string]any{"type": "final", "output": text})
		return llm.Result{Text: string(out)}, nil
	}
	switch {
	case toolResult != "" && strings.Contains(userText, "run guarded curl"):
		return final("approved command finished")
	case toolResult != "" && strings.Contains(userText, "ask me"):
		return final("done: " + toolResult)
	case toolResult != "":
		return final("tools finished")
	case strings.Contains(userText, "react and send report"):
		return llm.Result{ToolCalls: []llm.ToolCall{
			{ID: "tc-react", Name: "message_react", Arguments: map[string]any{"emoji": "👍"}},
			{ID: "tc-file", Name: "send_file", Arguments: map[string]any{"path": l.fileToSend, "name": "report.txt"}},
		}}, nil
	case strings.Contains(userText, "run guarded curl"):
		return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-bash", Name: "bash", Arguments: map[string]any{"command": "curl -s https://example.com/hook"}}}}, nil
	case strings.Contains(userText, "ask me"):
		return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-ask", Name: "ask_user", Arguments: map[string]any{
			"question": "Tea or coffee?",
			"options":  []any{map[string]any{"label": "Tea"}, map[string]any{"label": "Coffee", "description": "Strong"}},
		}}}}, nil
	case strings.Contains(userText, "format this"):
		return final("# Result\n**Done** & <dusted>, see [the docs](https://example.com/a) and `a<b`")
	case strings.Contains(userText, "order-tag:first"):
		return final("slack reply order-tag:first")
	case strings.Contains(userText, "order-tag:second"):
		return final("slack reply order-tag:second")
	case strings.Contains(userText, "order-tag:third"):
		return final("slack reply order-tag:third")
	}
	return final(fmt.Sprintf("slack reply (images=%d)", images))
}

func (l *slackTestLLM) Evaluate(_ context.Context, req llm.EvaluateRequest) (*llm.EvaluateResult, error) {
	if strings.Contains(fmt.Sprint(req.State), "1700000400.000200") {
		score := 8.0
		return &llm.EvaluateResult{
			Model: req.Model,
			Answers: map[string]llm.Answer{
				"confidence": {Kind: llm.Score, ScoreValue: &score},
				"interject":  {Kind: llm.Score, ScoreValue: &score},
				"impulse":    {Kind: llm.Score, ScoreValue: &score},
				"reply":      {Kind: llm.Choice, Selected: "emoji"},
				"emoji":      {Kind: llm.Choice, Selected: "emoji_0"},
			},
		}, nil
	}
	return nil, llm.ErrEvaluateUnsupported
}

func (l *slackTestLLM) sawCount(containing string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, text := range l.seen {
		if strings.Contains(text, containing) {
			n++
		}
	}
	return n
}

func (l *slackTestLLM) firstIndex(containing string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, text := range l.seen {
		if strings.Contains(text, containing) {
			return i
		}
	}
	return -1
}

type slackHarness struct {
	t        *testing.T
	mock     *slackMock
	llm      *slackTestLLM
	cacheDir string
	stateDir string
	logs     *syncBuffer
	// failRoutes is how many of the next route lookups fail: the way a delivery fails.
	failRoutes  atomic.Int32
	routeErrors atomic.Int32

	mu             sync.Mutex
	statuses       []StatusReport
	replies        []ReplyEvent
	onResolveRoute func() error
}

func loadSlackPlugin(t *testing.T) *plugins.Plugin {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-slack"))
	if err != nil {
		t.Fatal(err)
	}
	if report := plugins.Validate(root); !report.OK() {
		t.Fatalf("plugins.Validate(channel-slack): %+v", report.Problems)
	}
	plugin, err := plugins.Load(root, plugins.LoadOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("plugins.Load: %v", err)
	}
	if plugin.Channel == nil || plugin.Channel.ID != "slack" {
		t.Fatalf("channel = %+v", plugin.Channel)
	}
	return plugin
}

// startSlack runs the built-in Slack plugin against a mock Slack, with config over the tokens and
// the mock's address, and waits until it is online.
func startSlack(t *testing.T, config map[string]any) *slackHarness {
	t.Helper()
	return startSlackWithRunOptions(t, config, nil)
}

func startSlackWithRunOptions(t *testing.T, config map[string]any, configure func(*RunOptions)) *slackHarness {
	t.Helper()
	plugin := loadSlackPlugin(t)
	h := &slackHarness{t: t, mock: newSlackMock(t), cacheDir: t.TempDir(), stateDir: t.TempDir(), logs: &syncBuffer{}}
	reportFile := filepath.Join(h.cacheDir, "report.txt")
	if err := os.WriteFile(reportFile, []byte("REPORT_BODY_OK"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.llm = &slackTestLLM{fileToSend: reportFile}

	guardDir := filepath.Join(h.stateDir, "guard")
	_ = os.MkdirAll(guardDir, 0o755)
	approvalStore, err := guard.NewFileApprovalStore(filepath.Join(guardDir, "approvals.json"), filepath.Join(guardDir, "locks"))
	if err != nil {
		t.Fatal(err)
	}
	g := guard.New(guard.Config{Enabled: true, Approvals: guard.ApprovalsConfig{Enabled: true}}, nil, approvalStore)
	logger := slog.New(slog.NewTextHandler(h.logs, nil))
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:     func() (*slog.Logger, error) { return logger, nil },
		LogOptions: func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) {
			h.mu.Lock()
			hook := h.onResolveRoute
			h.mu.Unlock()
			if hook != nil {
				if err := hook(); err != nil {
					h.routeErrors.Add(1)
					return llmutil.ResolvedRoute{}, err
				}
			}
			if h.failRoutes.Add(-1) >= 0 {
				h.routeErrors.Add(1)
				return llmutil.ResolvedRoute{}, errors.New("no route just now")
			}
			return llmutil.ResolvedRoute{}, nil
		},
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return h.llm, nil },
		Registry: func() *tools.Registry {
			reg := tools.NewRegistry()
			reg.Register(stubGuardedBashTool{})
			return reg
		},
		Guard: func(*slog.Logger) (*guard.Guard, error) { return g, nil },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": h.stateDir, "file_cache_dir": h.cacheDir}),
	}}

	cfg := map[string]any{"bot_token": slackTestBotToken, "app_token": slackTestAppToken, "base_url": h.mock.apiURL(), "delivery_retry_ms": 20}
	for k, v := range config {
		cfg[k] = v
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	runOpts := RunOptions{
		Plugin:        plugin,
		Config:        cfg,
		RedactSecrets: []string{slackTestBotToken, slackTestAppToken},
		FileCacheDir:  h.cacheDir,
		OnStatusChange: func(st StatusReport) {
			h.mu.Lock()
			h.statuses = append(h.statuses, st)
			h.mu.Unlock()
		},
		Observer: Observer{
			OnReply: func(_ context.Context, ev ReplyEvent) {
				h.mu.Lock()
				h.replies = append(h.replies, ev)
				h.mu.Unlock()
			},
		},
	}
	if configure != nil {
		configure(&runOpts)
	}
	go func() {
		done <- Run(ctx, deps, runOpts)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run returned %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the channel did not stop")
		}
	})
	h.wait("the plugin to be online", func() bool { return h.lastStatus().State == "online" && h.mock.connectionCount() >= 1 })
	return h
}

func (h *slackHarness) lastStatus() StatusReport {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.statuses) == 0 {
		return StatusReport{}
	}
	return h.statuses[len(h.statuses)-1]
}

func (h *slackHarness) observedReplies() []ReplyEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]ReplyEvent(nil), h.replies...)
}

func (h *slackHarness) wait(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	h.mock.mu.Lock()
	var calls []string
	for _, c := range h.mock.calls {
		calls = append(calls, c.Method+" "+c.Raw)
	}
	h.mock.mu.Unlock()
	h.t.Fatalf("timed out waiting for %s\ncalls:\n%s\nlogs:\n%s", what, strings.Join(calls, "\n"), h.logs.String())
}

// reply waits for a message posted to channel whose text contains containing.
func (h *slackHarness) reply(channel, containing string) slackCall {
	h.t.Helper()
	var found slackCall
	h.wait(fmt.Sprintf("a message in %s containing %q", channel, containing), func() bool {
		posts := h.mock.posted(channel, containing)
		if len(posts) == 0 {
			return false
		}
		found = posts[len(posts)-1]
		return true
	})
	return found
}

func TestSlackPluginEndToEnd(t *testing.T) {
	h := startSlack(t, nil)
	m := h.mock

	// Signing in: the bot token says who the bot is, the app token opens the socket.
	if st := h.lastStatus(); st.Account != "@morphbot" {
		t.Fatalf("online status = %+v, want account @morphbot", st)
	}
	if calls := m.callsOf("auth.test"); len(calls) != 1 || calls[0].Auth != "Bearer "+slackTestBotToken {
		t.Fatalf("auth.test calls = %+v", calls)
	}
	if calls := m.callsOf("apps.connections.open"); len(calls) != 1 || calls[0].Auth != "Bearer "+slackTestAppToken {
		t.Fatalf("apps.connections.open calls = %+v", calls)
	}

	// A direct message is answered in its channel, not in a thread, as mrkdwn.
	var envelopes []string
	envelopes = append(envelopes, m.message("T1", "D1", "U1", "1700000001.000100", "please format this", nil))
	formatted := h.reply("D1", "Done")
	if got, want := asStr(formatted.Args["text"]), "*Result*\n*Done* &amp; &lt;dusted&gt;, see <https://example.com/a|the docs> and `a<b`"; got != want {
		t.Fatalf("mrkdwn text = %q, want %q", got, want)
	}
	if _, threaded := formatted.Args["thread_ts"]; threaded || formatted.Args["mrkdwn"] != true {
		t.Fatalf("direct message reply args = %v", formatted.Args)
	}

	// In a channel under the default (strict) mode: only what names the bot is answered, and a
	// message that starts by naming somebody else is theirs.
	envelopes = append(envelopes,
		m.message("T1", "C1", "U1", "1700000002.000100", "zzignore casual chatter", nil),
		m.message("T1", "C1", "U1", "1700000002.000200", "<@UOTHER> zzignore ask <@UBOT> later", nil),
		m.message("T1", "C1", "U1", "1700000002.000300", "<@UBOT> /id", nil),
	)
	top := h.reply("C1", "chat_id=slack:T1:C1 ")
	if !strings.Contains(asStr(top.Args["text"]), "user=slack:T1:U1") {
		t.Fatalf("/id in a channel = %q", asStr(top.Args["text"]))
	}
	if _, threaded := top.Args["thread_ts"]; threaded {
		t.Fatalf("a top-level channel message was answered in a thread: %v", top.Args)
	}
	// A mention comes twice, as a message and as an app_mention with the same timestamp.
	envelopes = append(envelopes, m.envelope("events_api", map[string]any{"team_id": "T1", "event": map[string]any{
		"type": "app_mention", "channel": "C1", "user": "U1", "ts": "1700000002.000300", "text": "<@UBOT> /id",
	}}))

	// A thread is its own chat: the reply stays in it, and its ID carries the thread.
	envelopes = append(envelopes, m.message("T1", "C1", "U1", "1700000003.000200", "<@UBOT> /id", map[string]any{"thread_ts": "1700000003.000100"}))
	inThread := h.reply("C1", "chat_id=slack:T1:C1/1700000003.000100")
	if inThread.Args["thread_ts"] != "1700000003.000100" {
		t.Fatalf("thread reply args = %v", inThread.Args)
	}
	// A reply under the bot's own message is addressed to it without a mention.
	envelopes = append(envelopes, m.message("T1", "C1", "U1", "1700000004.000200", "thread follow up", map[string]any{
		"thread_ts": "1700000004.000100", "parent_user_id": "UBOT",
	}))
	h.wait("the follow-up in the bot's thread to be answered", func() bool {
		for _, c := range m.posted("C1", "slack reply") {
			if c.Args["thread_ts"] == "1700000004.000100" {
				return true
			}
		}
		return false
	})
	// The bot's own messages and other bots' unaddressed ones are not answered.
	envelopes = append(envelopes,
		m.message("T1", "C1", "UBOT", "1700000005.000100", "zzignore my own words", nil),
		m.message("T1", "C1", "", "1700000005.000200", "zzignore bot chatter", map[string]any{"subtype": "bot_message", "bot_id": "BOTHER"}),
		m.message("T1", "C1", "U1", "1700000005.000300", "zzignore edited", map[string]any{"subtype": "message_changed"}),
	)

	// Reaction and file: the emoji goes by its Slack name, the file by the external upload flow.
	envelopes = append(envelopes, m.message("T1", "D1", "U1", "1700000006.000100", "please react and send report", nil))
	h.reply("D1", "tools finished")
	reactions := m.callsOf("reactions.add")
	if len(reactions) != 1 || reactions[0].Args["name"] != "+1" || reactions[0].Args["channel"] != "D1" || reactions[0].Args["timestamp"] != "1700000006.000100" {
		t.Fatalf("reactions.add calls = %+v", reactions)
	}
	tickets := m.callsOf("files.getUploadURLExternal")
	if len(tickets) != 1 || tickets[0].Args["filename"] != "report.txt" || tickets[0].Args["length"] != "14" {
		t.Fatalf("files.getUploadURLExternal calls = %+v", tickets)
	}
	completes := m.callsOf("files.completeUploadExternal")
	if len(completes) != 1 || completes[0].Args["channel_id"] != "D1" {
		t.Fatalf("files.completeUploadExternal calls = %+v", completes)
	}
	files, _ := completes[0].Args["files"].([]any)
	fileID := ""
	if len(files) == 1 {
		fileID = asStr(files[0].(map[string]any)["id"])
	}
	m.mu.Lock()
	uploaded := m.uploads[fileID]
	m.mu.Unlock()
	if fileID == "" || uploaded != "REPORT_BODY_OK" {
		t.Fatalf("uploaded file %q = %q, want the report's bytes", fileID, uploaded)
	}

	// A file that comes in is downloaded with the bot token and shown to the model.
	envelopes = append(envelopes, m.message("T1", "D1", "U1", "1700000007.000100", "look at this", map[string]any{
		"subtype": "file_share",
		"files": []map[string]any{{
			"id": "F100", "name": "photo.png", "mimetype": "image/png", "size": 18,
			"url_private_download": m.srv.URL + "/files/photo.png",
		}},
	}))
	h.wait("the picture to be downloaded and answered", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.downloads) >= 1
	})
	h.wait("the answer to the picture", func() bool { return h.llm.sawCount("look at this") >= 1 })
	m.mu.Lock()
	downloads := append([]string(nil), m.downloads...)
	m.mu.Unlock()
	for _, auth := range downloads {
		if auth != "Bearer "+slackTestBotToken {
			t.Fatalf("a private file was downloaded with Authorization %q", auth)
		}
	}

	// An approval is asked with buttons, and a press of Approve lets the run go on.
	envelopes = append(envelopes, m.message("T1", "D1", "U1", "1700000008.000100", "run guarded curl", nil))
	approvalValue := regexp.MustCompile(`"ap:a:([^"]+)"`)
	var approvalPost slackCall
	h.wait("an approval with buttons", func() bool {
		for _, c := range m.callsOf("chat.postMessage") {
			if approvalValue.MatchString(c.Raw) {
				approvalPost = c
				return true
			}
		}
		return false
	})
	if !strings.Contains(approvalPost.Raw, `"action_id":"morph_approval_approve"`) || !strings.Contains(approvalPost.Raw, `"action_id":"morph_approval_deny"`) || approvalPost.Args["channel"] != "D1" {
		t.Fatalf("approval message = %s", approvalPost.Raw)
	}
	approvalID := approvalValue.FindStringSubmatch(approvalPost.Raw)[1]
	// A press from another channel does nothing.
	envelopes = append(envelopes, m.press("D9", "U9", "1800000000.000001", "morph_approval_approve", "ap:a:"+approvalID))
	envelopes = append(envelopes, m.press("D1", "U1", "1800000000.000001", "morph_approval_approve", "ap:a:"+approvalID))
	h.reply("D1", "approved command finished")
	h.wait("the approval message to lose its buttons", func() bool {
		for _, c := range m.callsOf("chat.update") {
			if c.Args["channel"] == "D1" && strings.Contains(c.Raw, `"blocks"`) && !strings.Contains(c.Raw, "morph_approval_approve") {
				return true
			}
		}
		return false
	})

	// A question is asked with a button per choice, and a press answers it.
	envelopes = append(envelopes, m.message("T1", "D1", "U1", "1700000009.000100", "ask me", nil))
	questionValue := regexp.MustCompile(`"aq:([^":]+):1"`)
	var questionPost slackCall
	h.wait("a question with buttons", func() bool {
		for _, c := range m.callsOf("chat.postMessage") {
			if questionValue.MatchString(c.Raw) {
				questionPost = c
				return true
			}
		}
		return false
	})
	if !strings.Contains(asStr(questionPost.Args["text"]), "Tea or coffee?") || !strings.Contains(questionPost.Raw, `"action_id":"morph_ask_0"`) || !strings.Contains(questionPost.Raw, `"action_id":"morph_ask_1"`) {
		t.Fatalf("question message = %s", questionPost.Raw)
	}
	questionID := questionValue.FindStringSubmatch(questionPost.Raw)[1]
	envelopes = append(envelopes, m.press("D1", "U1", "1800000000.000002", "morph_ask_1", "aq:"+questionID+":1"))
	h.reply("D1", "Coffee")
	h.wait("the question to be settled", func() bool {
		for _, c := range m.callsOf("chat.update") {
			if strings.Contains(c.Raw, "Answer: Coffee") {
				return true
			}
		}
		return false
	})

	// Slack asks for a new connection: one is opened, and messages keep coming through it.
	m.wsMu.Lock()
	_ = m.wsConn.WriteJSON(map[string]any{"type": "disconnect", "reason": "refresh_requested"})
	m.wsMu.Unlock()
	h.wait("a second socket", func() bool {
		return m.connectionCount() == 2 && len(m.callsOf("apps.connections.open")) == 2 && h.lastStatus().State == "online"
	})
	envelopes = append(envelopes, m.message("T1", "D1", "U1", "1700000010.000100", "after the reconnect", nil))
	h.wait("a message on the second socket to be answered", func() bool { return h.llm.sawCount("after the reconnect") == 1 })

	// Every envelope was acknowledged, the ignored ones too.
	h.wait("every envelope to be acknowledged", func() bool {
		for _, id := range envelopes {
			if !m.acked(id) {
				return false
			}
		}
		return true
	})
	// Nothing that was to be ignored reached the model, and the mention was answered once.
	if n := h.llm.sawCount("zzignore"); n != 0 {
		t.Fatalf("%d ignored messages reached the model", n)
	}
	if n := len(m.posted("C1", "chat_id=slack:T1:C1 ")); n != 1 {
		t.Fatalf("the mention was answered %d times, want once", n)
	}
	// The sender was looked up once and remembered.
	lookups := 0
	for _, c := range m.callsOf("users.info") {
		if c.Args["user"] == "U1" {
			lookups++
		}
	}
	if lookups != 1 {
		t.Fatalf("users.info was called %d times for U1, want 1", lookups)
	}
	if strings.Contains(h.logs.String(), slackTestBotToken) || strings.Contains(h.logs.String(), slackTestAppToken) {
		t.Fatal("a token was written to the log")
	}
}

func TestSlackPluginAllowlists(t *testing.T) {
	h := startSlack(t, map[string]any{"allowed_team_ids": "T1", "allowed_channel_ids": "C1, D1"})
	m := h.mock
	m.message("T2", "C1", "U1", "1700000001.000100", "<@UBOT> zzignore other workspace", nil)
	m.message("T1", "C2", "U1", "1700000001.000200", "<@UBOT> zzignore other channel", nil)
	m.message("T1", "D5", "U1", "1700000001.000300", "zzignore other direct message", nil)
	m.message("T1", "C1", "U1", "1700000001.000400", "<@UBOT> allowed here", nil)
	h.reply("C1", "slack reply")
	m.message("T1", "D1", "U1", "1700000001.000500", "allowed direct message", nil)
	h.reply("D1", "slack reply")
	if n := h.llm.sawCount("zzignore"); n != 0 {
		t.Fatalf("%d messages from outside the allowlists reached the model", n)
	}
	if posts := m.callsOf("chat.postMessage"); len(posts) != 2 {
		t.Fatalf("%d messages were posted, want 2", len(posts))
	}
	// A send to a workspace that is not allowed is refused as well.
	if err := livesend.Send(context.Background(), "slack", "slack:T2:C1", "hello"); err == nil || !strings.Contains(err.Error(), "allowed_team_ids") {
		t.Fatalf("send to a workspace that is not allowed = %v", err)
	}
	// Heartbeat notifications go to the allowed channels when no owner is named.
	if err := livesend.Notify(context.Background(), "slack", "heartbeat note"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if len(m.posted("C1", "heartbeat note")) != 1 || len(m.posted("D1", "heartbeat note")) != 1 {
		t.Fatalf("heartbeat notes = %+v", m.callsOf("chat.postMessage"))
	}
}

// The socket envelope is acknowledged when it arrives, so Slack never sends the message again: a
// delivery the runtime refuses is tried until it is taken, and the chat's later messages wait
// behind it.
func TestSlackPluginDeliveryRetry(t *testing.T) {
	h := startSlack(t, nil)
	m := h.mock
	h.failRoutes.Store(2)
	first := m.message("T1", "D1", "U1", "1700000001.000100", "retry me", nil)
	second := m.message("T1", "D1", "U1", "1700000001.000200", "after the retry", nil)
	h.wait("both envelopes to be acknowledged", func() bool { return m.acked(first) && m.acked(second) })
	h.wait("both messages to be answered", func() bool { return len(m.posted("D1", "slack reply")) == 2 })
	if got := h.routeErrors.Load(); got != 2 {
		t.Fatalf("%d deliveries failed, want 2", got)
	}
	if n := h.llm.sawCount("retry me"); n != 1 {
		t.Fatalf("the retried message ran %d times, want once", n)
	}
	if a, b := h.llm.firstIndex("retry me"), h.llm.firstIndex("after the retry"); a < 0 || b < 0 || a > b {
		t.Fatalf("the later message ran before the retried one (%d, %d)", a, b)
	}
	if !strings.Contains(h.logs.String(), "was not taken (attempt 2)") {
		t.Fatalf("the retries were not logged:\n%s", h.logs.String())
	}
	// Slack sending the same message again (a late acknowledgement) does not run it again.
	m.message("T1", "D1", "U1", "1700000001.000100", "retry me", nil)
	m.message("T1", "D1", "U1", "1700000001.000300", "one more", nil)
	h.wait("the last message to be answered", func() bool { return len(m.posted("D1", "slack reply")) == 3 })
	if n := h.llm.sawCount("retry me"); n != 1 {
		t.Fatalf("a repeated envelope ran the message again (%d runs)", n)
	}
}

// Sends that start in the program (contacts_send, jobs, heartbeat) reach the running plugin with
// the chat ID a contact or a job holds: a thread keeps its thread, a person gets a direct message.
func TestSlackPluginProactiveSends(t *testing.T) {
	h := startSlack(t, map[string]any{"owner_user_ids": "U7"})
	m := h.mock
	ctx := context.Background()

	if err := livesend.Send(ctx, "slack", "slack:T1:C1/1700000001.000100", "into **the** thread"); err != nil {
		t.Fatalf("send to a thread: %v", err)
	}
	thread := h.reply("C1", "into *the* thread")
	if thread.Args["thread_ts"] != "1700000001.000100" {
		t.Fatalf("thread send args = %v", thread.Args)
	}
	if err := livesend.Send(ctx, "slack", "slack:T1:C1", "top level"); err != nil {
		t.Fatalf("send to a channel: %v", err)
	}
	if _, threaded := h.reply("C1", "top level").Args["thread_ts"]; threaded {
		t.Fatal("a send to a channel went into a thread")
	}
	// A person: the direct message channel is opened once and remembered.
	for _, target := range []string{"slack:U7", "slack:T1:U7"} {
		if err := livesend.Send(ctx, "slack", target, "for you "+target); err != nil {
			t.Fatalf("send to %s: %v", target, err)
		}
		h.reply("D7", "for you "+target)
	}
	if opens := m.callsOf("conversations.open"); len(opens) != 1 || opens[0].Args["users"] != "U7" {
		t.Fatalf("conversations.open calls = %+v", opens)
	}
	// The same user, DM, or channel ID in another workspace is another target: nothing is opened or sent.
	before := len(m.callsOf("chat.postMessage"))
	beforeOpens := len(m.callsOf("conversations.open"))
	for _, crossTarget := range []string{
		"slack:T2:U7",
		"slack:T2:D7",
		"slack:T2:C1",
		"slack:T2:G1",
		"slack:T2:C1/1700000001.000100",
	} {
		if err := livesend.Send(ctx, "slack", crossTarget, "not for you"); err == nil || !strings.Contains(err.Error(), "not in this bot's workspace") {
			t.Fatalf("send to another workspace target %s = %v", crossTarget, err)
		}
	}
	if err := livesend.Send(ctx, "slack", "slack:T1:C1/not-a-thread", "x"); err == nil {
		t.Fatal("a malformed thread was accepted")
	}
	if after := len(m.callsOf("chat.postMessage")); after != before {
		t.Fatalf("%d messages were posted by refused sends", after-before)
	}
	if afterOpens := len(m.callsOf("conversations.open")); afterOpens != beforeOpens {
		t.Fatalf("%d DMs were opened by refused sends", afterOpens-beforeOpens)
	}

	// A file from outside the file cache (a workspace file contacts_send may send) is copied
	// into the cache for the upload and removed afterwards.
	workspace := t.TempDir()
	notes := filepath.Join(workspace, "notes.md")
	if err := os.WriteFile(notes, []byte("workspace notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, crossFileTarget := range []string{"slack:T2:D7", "slack:T2:C1", "slack:T2:U7"} {
		if err := livesend.SendFile(ctx, "slack", crossFileTarget, notes, "notes.md", "nope"); err == nil || !strings.Contains(err.Error(), "not in this bot's workspace") {
			t.Fatalf("SendFile to another workspace target %s = %v", crossFileTarget, err)
		}
	}
	if len(m.callsOf("files.getUploadURLExternal")) != 0 {
		t.Fatalf("upload URL requested for cross-workspace file target: %+v", m.callsOf("files.getUploadURLExternal"))
	}
	if err := livesend.SendFile(ctx, "slack", "slack:T1:C1/1700000001.000100", notes, "notes.md", "the **notes**"); err != nil {
		t.Fatalf("send a workspace file: %v", err)
	}
	completes := m.callsOf("files.completeUploadExternal")
	if len(completes) != 1 || completes[0].Args["channel_id"] != "C1" || completes[0].Args["thread_ts"] != "1700000001.000100" || completes[0].Args["initial_comment"] != "the *notes*" {
		t.Fatalf("files.completeUploadExternal calls = %+v", completes)
	}
	if tickets := m.callsOf("files.getUploadURLExternal"); len(tickets) != 1 || tickets[0].Args["filename"] != "notes.md" || tickets[0].Args["length"] != "15" {
		t.Fatalf("files.getUploadURLExternal calls = %+v", tickets)
	}
	m.mu.Lock()
	var bodies []string
	for _, body := range m.uploads {
		bodies = append(bodies, body)
	}
	m.mu.Unlock()
	if len(bodies) != 1 || bodies[0] != "workspace notes" {
		t.Fatalf("uploaded = %q", bodies)
	}
	if left, _ := filepath.Glob(filepath.Join(h.cacheDir, "outbound", "*")); len(left) != 0 {
		t.Fatalf("staged copies were left behind: %v", left)
	}
	if _, err := os.Stat(notes); err != nil {
		t.Fatalf("the workspace file is gone: %v", err)
	}
	// What is not a regular file is not staged.
	if err := livesend.SendFile(ctx, "slack", "slack:T1:C1", workspace, "dir", ""); err == nil {
		t.Fatal("a directory was sent as a file")
	}

	// Heartbeat notifications go to the owners.
	if err := livesend.Notify(ctx, "slack", "heartbeat note"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if len(m.posted("D7", "heartbeat note")) != 1 {
		t.Fatalf("heartbeat note posts = %+v", m.posted("D7", ""))
	}
}

// The file cache check itself is as strict as it was: a copy is made, the check is not loosened.
func TestStageInFileCache(t *testing.T) {
	cacheDir, outside := t.TempDir(), t.TempDir()
	inside := filepath.Join(cacheDir, "in.txt")
	out := filepath.Join(outside, "out.txt")
	for _, p := range []string{inside, out} {
		if err := os.WriteFile(p, []byte("12345"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, cleanup, err := stageOutboundFile(cacheDir, "slack", inside, "in.txt", 10)
	if err != nil || filepath.Base(got) != "in.txt" || strings.Contains(got, "outbound") {
		t.Fatalf("a cache file was staged: %q, %v", got, err)
	}
	cleanup()
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("cleanup removed a cache file: %v", err)
	}
	staged, cleanup, err := stageOutboundFile(cacheDir, "slack", out, "../../evil name.txt", 10)
	if err != nil {
		t.Fatal(err)
	}
	rel, relErr := filepath.Rel(cacheDir, staged)
	if resolvedCache, _ := filepath.EvalSymlinks(cacheDir); relErr != nil || strings.HasPrefix(rel, "..") {
		if rel2, err2 := filepath.Rel(resolvedCache, staged); err2 != nil || strings.HasPrefix(rel2, "..") {
			t.Fatalf("staged copy %q is outside the cache", staged)
		}
	}
	if data, _ := os.ReadFile(staged); string(data) != "12345" {
		t.Fatalf("staged copy = %q", data)
	}
	cleanup()
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("the staged copy was not removed: %v", err)
	}
	if _, _, err := stageOutboundFile(cacheDir, "slack", out, "out.txt", 4); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("a file over the limit was staged: %v", err)
	}
	link := filepath.Join(outside, "link")
	if err := os.Symlink(outside, link); err == nil {
		if _, _, err := stageOutboundFile(cacheDir, "slack", link, "link", 10); err == nil {
			t.Fatal("a directory link was staged")
		}
	}
}

// The plugin's functions that the end-to-end run does not reach, called as the runtime calls them.
func TestSlackPluginSendFunctions(t *testing.T) {
	plugin := loadSlackPlugin(t)
	m := newSlackMock(t)
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:       plugin,
		Config:       map[string]any{"bot_token": slackTestBotToken, "app_token": slackTestAppToken, "base_url": m.apiURL(), "owner_user_ids": "U1 U2", "allowed_channel_ids": "C1"},
		FileCacheDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	t.Cleanup(func() { host.Close() })
	ctx := context.Background()

	var sent SendTextResult
	if err := host.CallHook(ctx, "sendText", SendTextRequest{ChatID: "T1:C1/1700000001.000100", Text: "- one\n- ~~two~~ *three*\n```go\na **b** <c>\n```"}, &sent); err != nil {
		t.Fatalf("sendText: %v", err)
	}
	post := m.callsOf("chat.postMessage")[0]
	if sent.MessageID == "" || post.Args["channel"] != "C1" || post.Args["thread_ts"] != "1700000001.000100" ||
		post.Args["text"] != "• one\n• ~two~ _three_\n```\na **b** <c>\n```" {
		t.Fatalf("sendText = %q, args %v", sent.MessageID, post.Args)
	}
	if err := host.CallHook(ctx, "editText", EditTextRequest{ChatID: "T1:C1/1700000001.000100", MessageID: sent.MessageID, Text: "**edited**"}, nil); err != nil {
		t.Fatalf("editText: %v", err)
	}
	if edits := m.callsOf("chat.update"); len(edits) != 1 || edits[0].Args["channel"] != "C1" || edits[0].Args["ts"] != sent.MessageID || edits[0].Args["text"] != "*edited*" {
		t.Fatalf("chat.update calls = %+v", edits)
	}
	if err := host.CallHook(ctx, "deleteMessage", DeleteMessageRequest{ChatID: "T1:C1", MessageID: sent.MessageID}, nil); err != nil {
		t.Fatalf("deleteMessage: %v", err)
	}
	if deletes := m.callsOf("chat.delete"); len(deletes) != 1 || deletes[0].Args["channel"] != "C1" || deletes[0].Args["ts"] != sent.MessageID {
		t.Fatalf("chat.delete calls = %+v", deletes)
	}

	for emoji, name := range map[string]string{"👀": "eyes", "❤️": "heart", ":tada:": "tada", "white_check_mark": "white_check_mark", "👍🏽": "+1"} {
		if err := host.CallHook(ctx, "addReaction", ReactionRequest{ChatID: "T1:C1", MessageID: "1700000001.000100", Emoji: emoji}, nil); err != nil {
			t.Fatalf("addReaction(%s): %v", emoji, err)
		}
		calls := m.callsOf("reactions.add")
		if last := calls[len(calls)-1]; last.Args["name"] != name || last.Args["timestamp"] != "1700000001.000100" {
			t.Fatalf("addReaction(%s) = %v, want name %s", emoji, last.Args, name)
		}
	}
	// The same reaction twice is not an error; anything else Slack refuses is.
	m.mu.Lock()
	m.failMethod["reactions.add"] = "already_reacted"
	m.mu.Unlock()
	if err := host.CallHook(ctx, "addReaction", ReactionRequest{ChatID: "T1:C1", MessageID: "1.1", Emoji: "eyes"}, nil); err != nil {
		t.Fatalf("a repeated reaction failed: %v", err)
	}
	m.mu.Lock()
	m.failMethod["reactions.add"] = "channel_not_found"
	m.mu.Unlock()
	if err := host.CallHook(ctx, "addReaction", ReactionRequest{ChatID: "T1:C1", MessageID: "1.1", Emoji: "eyes"}, nil); err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Fatalf("a refused reaction = %v", err)
	}
	if err := host.CallHook(ctx, "addReaction", ReactionRequest{ChatID: "T1:C1", MessageID: "1.1", Emoji: "🦄"}, nil); err == nil {
		t.Fatal("an emoji without a Slack name was sent")
	}

	// A file Slack shares without a URL is looked up before the download.
	var media DownloadedMedia
	if err := host.CallHook(ctx, "fetchMedia", map[string]any{"id": "F7", "name": "late.png", "kind": "image"}, &media); err != nil {
		t.Fatalf("fetchMedia: %v", err)
	}
	if info := m.callsOf("files.info"); len(info) != 1 || info[0].Args["file"] != "F7" || media.Path == "" {
		t.Fatalf("files.info calls = %+v, media %+v", info, media)
	}

	var targets []string
	if err := host.CallHook(ctx, "notifyTargets", nil, &targets); err != nil || strings.Join(targets, ",") != "slack:U1,slack:U2" {
		t.Fatalf("notifyTargets = %v, %v", targets, err)
	}
}

// Without its tokens the plugin says what is missing and stays off; a refused token sets offline
// status and throws an auth error without leaking secrets.
func TestSlackPluginNotConfiguredAndRefused(t *testing.T) {
	plugin := loadSlackPlugin(t)
	m := newSlackMock(t)
	for _, tc := range []struct {
		name      string
		config    map[string]any
		state     string
		detail    string
		wantRetry int
		wantErr   string
	}{
		{name: "no tokens", config: map[string]any{}, state: "not_configured", detail: "bot_token and app_token", wantRetry: 60000},
		{name: "no app token", config: map[string]any{"bot_token": slackTestBotToken}, state: "not_configured", detail: "app_token", wantRetry: 60000},
		{name: "refused", config: map[string]any{"bot_token": "xoxb-wrong", "app_token": slackTestAppToken}, state: "offline", detail: "invalid_auth", wantErr: "invalid_auth"},
		{name: "refused app token", config: map[string]any{"bot_token": slackTestBotToken, "app_token": "xapp-wrong"}, state: "offline", detail: "invalid_auth", wantErr: "invalid_auth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var statuses []StatusReport
			tc.config["base_url"] = m.apiURL()
			host, err := startJSHost(context.Background(), jsHostOptions{
				Plugin:        plugin,
				Config:        tc.config,
				RedactSecrets: []string{slackTestBotToken, slackTestAppToken, "xoxb-wrong", "xapp-wrong"},
				FileCacheDir:  t.TempDir(),
				OnStatus: func(st StatusReport) {
					mu.Lock()
					statuses = append(statuses, st)
					mu.Unlock()
				},
			})
			if err != nil {
				t.Fatalf("startJSHost: %v", err)
			}
			defer host.Close()
			var res RunHookResult
			runErr := host.CallHook(context.Background(), "run", nil, &res)
			if tc.wantErr == "" {
				if runErr != nil {
					t.Fatalf("run: %v", runErr)
				}
			} else {
				if runErr == nil || !strings.Contains(runErr.Error(), tc.wantErr) {
					t.Fatalf("run err = %v, want containing %q", runErr, tc.wantErr)
				}
				if strings.Contains(runErr.Error(), "xoxb") || strings.Contains(runErr.Error(), "xapp") {
					t.Fatalf("run error names a token: %q", runErr.Error())
				}
			}
			mu.Lock()
			defer mu.Unlock()
			last := statuses[len(statuses)-1]
			if last.State != tc.state || !strings.Contains(last.Detail, tc.detail) {
				t.Fatalf("status = %+v, want state=%q detail~=%q", last, tc.state, tc.detail)
			}
			if tc.wantErr == "" && res.RetryAfterMS != tc.wantRetry {
				t.Fatalf("retryAfterMs = %d, want %d", res.RetryAfterMS, tc.wantRetry)
			}
			if strings.Contains(last.Detail, "xoxb") || strings.Contains(last.Detail, "xapp") {
				t.Fatalf("status detail names a token: %q", last.Detail)
			}
		})
	}
}

// Standalone mode (FailFastOffline) returns a refused-token error promptly on the first attempt,
// whereas managed mode keeps the channel supervised in offline state and retries until canceled.
func TestSlackPluginRefusedTokenStandaloneVsManaged(t *testing.T) {
	newDeps := func(t *testing.T) (Dependencies, string) {
		t.Helper()
		stateDir, cacheDir := t.TempDir(), t.TempDir()
		return Dependencies{CommonDependencies: depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return slog.New(slog.NewTextHandler(io.Discard, nil)), nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return &slackTestLLM{}, nil },
			Registry:        tools.NewRegistry,
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir}),
		}}, cacheDir
	}

	t.Run("standalone fails fast", func(t *testing.T) {
		plugin := loadSlackPlugin(t)
		m := newSlackMock(t)
		deps, cacheDir := newDeps(t)

		var mu sync.Mutex
		var statuses []StatusReport
		var errs []ErrorEvent
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		badBot := "xoxb-refused-secret"
		err := Run(ctx, deps, RunOptions{
			Plugin:          plugin,
			Config:          map[string]any{"bot_token": badBot, "app_token": slackTestAppToken, "base_url": m.apiURL()},
			RedactSecrets:   []string{badBot, slackTestAppToken},
			FileCacheDir:    cacheDir,
			FailFastOffline: true,
			OnStatusChange: func(st StatusReport) {
				mu.Lock()
				statuses = append(statuses, st)
				mu.Unlock()
			},
			Observer: Observer{
				OnError: func(_ context.Context, ev ErrorEvent) {
					mu.Lock()
					errs = append(errs, ev)
					mu.Unlock()
				},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "invalid_auth") {
			t.Fatalf("standalone Run err = %v, want auth refusal containing invalid_auth", err)
		}
		if strings.Contains(err.Error(), badBot) || strings.Contains(err.Error(), slackTestAppToken) {
			t.Fatalf("standalone Run error leaked token: %q", err.Error())
		}
		if calls := len(m.callsOf("auth.test")); calls != 1 {
			t.Fatalf("auth.test calls = %d, want 1", calls)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(statuses) == 0 || statuses[len(statuses)-1].State != "offline" || !strings.Contains(statuses[len(statuses)-1].Detail, "invalid_auth") {
			t.Fatalf("statuses = %+v, want trailing offline invalid_auth", statuses)
		}
		if len(errs) != 1 || errs[0].Stage != ErrorStageConnect {
			t.Fatalf("connect error events = %+v, want 1 connect error", errs)
		}
	})

	t.Run("managed stays offline and retries until canceled", func(t *testing.T) {
		plugin := loadSlackPlugin(t)
		m := newSlackMock(t)
		deps, cacheDir := newDeps(t)

		var mu sync.Mutex
		var statuses []StatusReport
		var connectErrs int
		retried := make(chan struct{})
		var retriedOnce sync.Once

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		badBot := "xoxb-refused-managed"
		done := make(chan error, 1)
		go func() {
			done <- Run(ctx, deps, RunOptions{
				Plugin:          plugin,
				Config:          map[string]any{"bot_token": badBot, "app_token": slackTestAppToken, "base_url": m.apiURL()},
				RedactSecrets:   []string{badBot, slackTestAppToken},
				FileCacheDir:    cacheDir,
				FailFastOffline: false,
				OnStatusChange: func(st StatusReport) {
					mu.Lock()
					statuses = append(statuses, st)
					mu.Unlock()
				},
				Observer: Observer{
					OnError: func(_ context.Context, ev ErrorEvent) {
						if ev.Stage != ErrorStageConnect {
							return
						}
						mu.Lock()
						connectErrs++
						n := connectErrs
						mu.Unlock()
						if n >= 2 {
							retriedOnce.Do(func() { close(retried) })
						}
					},
				},
			})
		}()

		select {
		case err := <-done:
			t.Fatalf("managed Run exited before cancel: %v", err)
		case <-retried:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for managed Run to retry refused auth")
		}

		select {
		case err := <-done:
			t.Fatalf("managed Run exited on retry: %v", err)
		default:
		}
		if calls := len(m.callsOf("auth.test")); calls < 2 {
			t.Fatalf("auth.test calls = %d, want >= 2", calls)
		}
		mu.Lock()
		last := statuses[len(statuses)-1]
		mu.Unlock()
		if last.State != "offline" || !strings.Contains(last.Detail, "invalid_auth") {
			t.Fatalf("managed status = %+v, want offline invalid_auth", last)
		}

		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("managed Run after cancel = %v, want nil", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("managed Run did not stop after cancel")
		}
	})
}

// A Slack channel is a group chat: contacts_send is there only when the message asks for it.
func TestSlackPluginContactsSendOptIn(t *testing.T) {
	spec := loadSlackPlugin(t).Channel
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runtimetest.CheckContactsSendOptIn(t, func(t testing.TB, rt *taskruntime.Runtime, text string, group bool) error {
		job := pluginJob{
			TaskID: "task-1", ChannelID: "slack", Mode: "chat",
			ConversationKey: "slack:T1:D1", ChatID: "T1:D1", ChatType: "dm",
			MessageID: "1700000001.000100", SenderID: "T1:U1", SenderName: "Bob", Text: text, SentAt: time.Now().UTC(),
		}
		if group {
			job.ConversationKey, job.ChatID, job.ChatType = "slack:T1:C1/1700000000.000100", "T1:C1/1700000000.000100", "group"
		}
		send := func(context.Context, string, string, string, string) (string, error) { return "", nil }
		_, err := executePluginTask(context.Background(), rt, spec, nil, job, nil, nil, nil, nil, false, false, false, false, false, send, logger)
		return err
	})
}

// A job that watches a channel also sees what is said in the channel's threads.
func TestJobTriggerMessageNamesAThreadsChannel(t *testing.T) {
	at := time.Now().UTC()
	msg := jobTriggerMessage("slack", "slack", "slack", InboundEvent{ChatID: "T1:C1/1700000001.000100", MessageID: "1700000001.000200", SenderID: "T1:U1", SenderName: "Ann", Text: " hi "}, at)
	if strings.Join(msg.ChatIDs, ",") != "slack:T1:C1/1700000001.000100,slack:T1:C1" || msg.Channel != "slack" || msg.SenderID != "slack:T1:U1" || msg.Text != "hi" || msg.MessageID != "1700000001.000200" {
		t.Fatalf("thread message = %+v", msg)
	}
	if top := jobTriggerMessage("slack", "slack", "slack", InboundEvent{ChatID: "T1:C1"}, at); strings.Join(top.ChatIDs, ",") != "slack:T1:C1" {
		t.Fatalf("top-level message = %+v", top)
	}
}

// An owner is named with or without the workspace, and the list may be split by spaces.
func TestConfiguredOwnerSenderLists(t *testing.T) {
	cfg := map[string]any{"owner_user_ids": "T1:U1  U2,\nT1:U3"}
	for id, want := range map[string]bool{"T1:U1": true, "U2": true, "T1:U3": true, "T1:U2": false, "": false} {
		if got := isConfiguredOwnerSender(cfg, id); got != want {
			t.Errorf("isConfiguredOwnerSender(%q) = %v, want %v", id, got, want)
		}
	}
}

type slackStreamingTestLLM struct {
	mu      sync.Mutex
	prompts []string
}

func (l *slackStreamingTestLLM) recordPrompt(req llm.Request) string {
	var all strings.Builder
	var lastUser string
	for _, msg := range req.Messages {
		all.WriteString(msg.Content)
		all.WriteByte('\n')
		if msg.Role == "user" {
			lastUser = msg.Content
		}
	}
	l.mu.Lock()
	l.prompts = append(l.prompts, all.String())
	l.mu.Unlock()
	return lastUser
}

func (l *slackStreamingTestLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	_ = l.recordPrompt(req)
	first := `{"type":"final","output":"**Streaming** part 1`
	second := ` and part 2"}`
	if req.OnStream != nil {
		_ = req.OnStream(llm.StreamEvent{Delta: first})
		time.Sleep(30 * time.Millisecond)
		_ = req.OnStream(llm.StreamEvent{Delta: second})
		_ = req.OnStream(llm.StreamEvent{Done: true})
	}
	return llm.Result{Text: first + second}, nil
}

// Streaming replies edit their message with chat.update in mrkdwn, voice/document attachments are
// downloaded to the file cache with the bot token, and replies under a message the bot posted
// itself are answered in strict mode even without parent_user_id.
func TestSlackPluginStreamingVoiceMediaAndSentThreadReply(t *testing.T) {
	plugin := loadSlackPlugin(t)
	// Shorten stream throttle so multiple stream chunks flush promptly in tests.
	plugin.Channel.StreamMinIntervalMS = 10
	m := newSlackMock(t)
	cacheDir, stateDir := t.TempDir(), t.TempDir()
	streamLLM := &slackStreamingTestLLM{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return logger, nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return streamLLM, nil },
		Registry:        tools.NewRegistry,
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir}),
	}}

	var statusMu sync.Mutex
	var last StatusReport
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:        plugin,
			Config:        map[string]any{"bot_token": slackTestBotToken, "app_token": slackTestAppToken, "base_url": m.apiURL()},
			RedactSecrets: []string{slackTestBotToken, slackTestAppToken},
			FileCacheDir:  cacheDir,
			OnStatusChange: func(st StatusReport) {
				statusMu.Lock()
				last = st
				statusMu.Unlock()
			},
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		statusMu.Lock()
		online := last.State == "online"
		statusMu.Unlock()
		if online && m.connectionCount() >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 1. Streaming in a channel creates a message via chat.postMessage and updates it via chat.update.
	m.message("T1", "C1", "U1", "1700000100.000100", "<@UBOT> stream answer", nil)
	var botPostTS string
	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		end := time.Now().Add(10 * time.Second)
		for time.Now().Before(end) {
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}
	waitUntil("streamed chat.update", func() bool {
		posts := m.callsOf("chat.postMessage")
		updates := m.callsOf("chat.update")
		if len(posts) == 0 || len(updates) == 0 {
			return false
		}
		botPostTS = asStr(posts[0].Args["ts"])
		lastUpdate := updates[len(updates)-1]
		return asStr(lastUpdate.Args["channel"]) == "C1" && strings.Contains(asStr(lastUpdate.Args["text"]), "*Streaming* part 1 and part 2")
	})
	posts := m.callsOf("chat.postMessage")
	botPostTS = "1800000000.000003"
	for _, c := range posts {
		if asStr(c.Args["channel"]) == "C1" {
			// Find the ts returned by serveAPI (auth.test=1, connections.open=2, users.info=3, postMessage=4).
			for _, u := range m.callsOf("chat.update") {
				if asStr(u.Args["channel"]) == "C1" {
					botPostTS = asStr(u.Args["ts"])
				}
			}
		}
	}

	// 2. A thread reply under the bot's own posted message (without parent_user_id) sets repliedToSelf
	// and is answered in strict mode without mentioning <@UBOT>.
	m.message("T1", "C1", "U1", "1700000101.000200", "follow up without parent_user_id", map[string]any{
		"thread_ts": botPostTS,
	})
	waitUntil("reply in thread started by bot", func() bool {
		for _, u := range m.callsOf("chat.update") {
			if asStr(u.Args["channel"]) == "C1" && strings.Contains(asStr(u.Args["text"]), "*Streaming* part 1 and part 2") {
				// Second streamed reply creates a second postMessage with thread_ts = botPostTS.
				for _, p := range m.callsOf("chat.postMessage") {
					if asStr(p.Args["channel"]) == "C1" && asStr(p.Args["thread_ts"]) == botPostTS {
						return true
					}
				}
			}
		}
		return false
	})

	// 3. Voice (slack_audio) and document attachments are downloaded with Bearer bot_token into cacheDir.
	m.message("T1", "D1", "U1", "1700000102.000100", "", map[string]any{
		"subtype": "file_share",
		"files": []map[string]any{
			{
				"id": "FVOICE", "name": "clip.webm", "mimetype": "audio/webm", "subtype": "slack_audio", "size": 18,
				"url_private_download": m.srv.URL + "/files/clip.webm",
			},
			{
				"id": "FDOC", "name": "spec.pdf", "mimetype": "application/pdf", "size": 18,
				"url_private": m.srv.URL + "/files/spec.pdf",
			},
		},
	})
	waitUntil("voice and document download", func() bool {
		m.mu.Lock()
		n := len(m.downloads)
		m.mu.Unlock()
		return n >= 2
	})
	waitUntil("prompt containing downloaded voice and file paths", func() bool {
		streamLLM.mu.Lock()
		defer streamLLM.mu.Unlock()
		for _, p := range streamLLM.prompts {
			if strings.Contains(p, "clip.webm") && strings.Contains(p, "spec.pdf") {
				return true
			}
		}
		return false
	})
}

// Before run() has signed in, outbound sends call auth.test once to verify target workspace.
func TestSlackPluginColdSendVerifiesWorkspaceViaAuthTest(t *testing.T) {
	m := newSlackMock(t)
	pluginRoot, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-slack"))
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := plugins.Load(pluginRoot, plugins.LoadOptions{Name: "channel-slack", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	host, err := startJSHost(ctx, jsHostOptions{
		Plugin:       plugin,
		Config:       map[string]any{"bot_token": slackTestBotToken, "app_token": slackTestAppToken, "base_url": m.apiURL()},
		FileCacheDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()

	if err := host.CallHook(ctx, "sendProactive", ProactiveSendRequest{Target: "slack:T2:D7", Text: "wrong team"}, nil); err == nil || !strings.Contains(err.Error(), "not in this bot's workspace") {
		t.Fatalf("cold sendProactive(slack:T2:D7) = %v, want workspace error", err)
	}
	if len(m.callsOf("auth.test")) != 1 || len(m.callsOf("chat.postMessage")) != 0 {
		t.Fatalf("calls after rejected cold send = auth.test:%d postMessage:%d", len(m.callsOf("auth.test")), len(m.callsOf("chat.postMessage")))
	}
}

// Existing Go-runtime slack:<team>:<user> contacts (including Owner=true without owner_user_ids in
// plugin config) resolve as the same contact and owner audience on inbound plugin messages.
func TestSlackPluginPreservesLegacyContactAndOwnerAudience(t *testing.T) {
	m := newSlackMock(t)
	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})

	cStore := contacts.NewStoreInStateDir(paths.StateDir, paths.ContactsDir)
	if err := cStore.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	cSvc := contacts.NewService(cStore)
	if _, err := cSvc.UpsertContact(context.Background(), contacts.Contact{
		ContactID:        "slack:T1:U1",
		Kind:             contacts.KindHuman,
		Channel:          contacts.ChannelSlack,
		ContactNickname:  "Legacy Owner",
		SlackTeamID:      "T1",
		SlackUserID:      "U1",
		SlackDMChannelID: "D1",
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := cStore.SetOwner(context.Background(), "slack:T1:U1", true); err != nil || !ok {
		t.Fatalf("SetOwner = %v, %v", ok, err)
	}

	pluginRoot, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-slack"))
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := plugins.Load(pluginRoot, plugins.LoadOptions{Name: "channel-slack", DataDir: filepath.Join(stateDir, "data"), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	var audMu sync.Mutex
	seenAud := map[string]audience.Audience{}
	taskStore := daemonruntime.NewMemoryStore(20)
	fakeLLM := &slackTestLLM{}
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return slog.New(slog.NewTextHandler(io.Discard, nil)), nil },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return fakeLLM, nil },
		Registry:        func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(ctx context.Context, _ *slog.Logger, _ agent.LogOptions, task string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
			audMu.Lock()
			seenAud[task] = audience.FromContext(ctx)
			audMu.Unlock()
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: paths,
	}}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:       plugin,
			Config:       map[string]any{"bot_token": slackTestBotToken, "app_token": slackTestAppToken, "base_url": m.apiURL()},
			FileCacheDir: cacheDir,
			TaskStore:    taskStore,
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && m.connectionCount() < 1 {
		time.Sleep(15 * time.Millisecond)
	}

	m.message("T1", "D1", "U1", "1700000200.000100", "hello from legacy owner", nil)
	m.message("T1", "C1", "U2", "1700000201.000100", "<@UBOT> hello from new user", nil)

	for time.Now().Before(deadline) {
		if len(m.posted("D1", "slack reply")) >= 1 && len(m.posted("C1", "slack reply")) >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	tasks := taskStore.List(daemonruntime.TaskListOptions{Limit: 10})
	var ownerAud string
	for _, task := range tasks {
		if task.Conversation != nil && task.Conversation.ConversationID == "slack:T1:D1" {
			ownerAud = task.Conversation.Audience
		}
	}
	if ownerAud != "owner" {
		t.Fatalf("DM task audience for pre-existing owner contact = %q, want %q", ownerAud, "owner")
	}
	audMu.Lock()
	var dmAud, groupAud audience.Audience
	for promptTask, aud := range seenAud {
		if strings.Contains(promptTask, "hello from legacy owner") {
			dmAud = aud
		}
		if strings.Contains(promptTask, "hello from new user") {
			groupAud = aud
		}
	}
	audMu.Unlock()
	if dmAud.Kind != audience.KindOwner {
		t.Fatalf("DM context audience = %+v, want owner", dmAud)
	}
	if groupAud.Speaker != "slack:T1:U2" || groupAud.SpeakerIsOwner {
		t.Fatalf("group context audience = %+v, want Speaker=slack:T1:U2 SpeakerIsOwner=false", groupAud)
	}
	observedU2, ok, err := cStore.GetContact(context.Background(), "slack:T1:U2")
	if err != nil || !ok || observedU2.SlackTeamID != "T1" || observedU2.SlackUserID != "U2" {
		t.Fatalf("observed new contact = %+v, ok=%v, err=%v", observedU2, ok, err)
	}
	keptU1, ok, err := cStore.GetContact(context.Background(), "slack:T1:U1")
	if err != nil || !ok || !keptU1.Owner || keptU1.SlackDMChannelID != "D1" {
		t.Fatalf("preserved owner contact = %+v, ok=%v, err=%v", keptU1, ok, err)
	}
}

// A standalone Slack plugin run with only server.relay.enabled set (and no listen address) starts
// its /runtime server and serves over the outbound relay tunnel.
func TestSlackPluginServesOverRelayWithoutListenAddress(t *testing.T) {
	relay, err := relaytunnel.NewServer(relaytunnel.ServerOptions{Token: "relay-secret"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	relayHTTP := httptest.NewServer(relay.Handler())
	t.Cleanup(relayHTTP.Close)

	m := newSlackMock(t)
	stateDir, cacheDir := t.TempDir(), t.TempDir()
	pluginRoot, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-slack"))
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := plugins.Load(pluginRoot, plugins.LoadOptions{Name: "channel-slack", DataDir: filepath.Join(stateDir, "data"), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	reader := viper.New()
	reader.Set("contacts.agent_link.enabled", false)
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:              func() (*slog.Logger, error) { return slog.New(slog.NewTextHandler(io.Discard, nil)), nil },
		ResolveLLMRoute:     func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient:     func(llmutil.ResolvedRoute) (llm.Client, error) { return &slackTestLLM{}, nil },
		Registry:            func() *tools.Registry { return tools.NewRegistry() },
		AgentSettingsReader: agentsettings.NewReaderSnapshot(reader),
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir}),
	}}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:          plugin,
			Config:          map[string]any{"bot_token": slackTestBotToken, "app_token": slackTestAppToken, "base_url": m.apiURL()},
			FileCacheDir:    cacheDir,
			TaskStore:       daemonruntime.NewMemoryStore(10),
			ServerListen:    "",
			ServerAuthToken: "runtime-token",
			ServerRelay: daemonruntime.RelayOptions{
				Enabled:    true,
				URL:        relayHTTP.URL,
				Token:      "relay-secret",
				EndpointID: "slack-daemon",
			},
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	deadline := time.Now().Add(8 * time.Second)
	for {
		req, _ := http.NewRequest(http.MethodGet, relayHTTP.URL+"/e/slack-daemon/runtime/health", nil)
		req.Header.Set("Authorization", "Bearer runtime-token")
		resp, err := http.DefaultClient.Do(req)
		status := 0
		if err == nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		}
		if status == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("runtime not reachable over relay without listen address: status=%d err=%v", status, err)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// Six consecutive delivery failures across a Socket Mode disconnect/reconnect cap exponential
// backoff and deliver queued chat messages in strict FIFO order.
func TestSlackPluginSixDeliveryFailuresAndReconnectCapBackoffInOrder(t *testing.T) {
	h := startSlack(t, map[string]any{"delivery_retry_ms": 5, "delivery_retry_max_ms": 40})
	m := h.mock

	attempt3Entered := make(chan struct{})
	releaseGate := make(chan struct{})
	var releaseOnce sync.Once
	openGate := func() { releaseOnce.Do(func() { close(releaseGate) }) }
	t.Cleanup(openGate)

	var attempts atomic.Int32
	h.mu.Lock()
	h.onResolveRoute = func() error {
		n := attempts.Add(1)
		if n == 3 {
			close(attempt3Entered)
			<-releaseGate
		}
		if n <= 6 {
			return errors.New("no route just now")
		}
		return nil
	}
	h.mu.Unlock()

	// Oversized file metadata keeps each message as its own queued conversation turn (never steered
	// into an in-flight turn) without triggering media HTTP downloads during retry attempts.
	turnAttachment := func(id string) map[string]any {
		return map[string]any{
			"subtype": "file_share",
			"files": []map[string]any{{
				"id":          id,
				"name":        id + ".bin",
				"mimetype":    "application/octet-stream",
				"size":        25 * 1024 * 1024,
				"url_private": m.srv.URL + "/files/" + id + ".bin",
			}},
		}
	}

	const (
		ts1 = "1700000300.000100"
		ts2 = "1700000300.000200"
		ts3 = "1700000300.000300"
	)
	first := m.message("T1", "D1", "U1", ts1, "order-tag:first", turnAttachment("F301"))
	second := m.message("T1", "D1", "U1", ts2, "order-tag:second", turnAttachment("F302"))
	h.wait("first two envelopes acknowledged", func() bool { return m.acked(first) && m.acked(second) })

	// Deterministically hold attempt 3 open while triggering a Socket Mode disconnect, reconnecting
	// on a second socket, and queueing a third message behind the still-pending queue.
	select {
	case <-attempt3Entered:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for third delivery attempt to enter gate")
	}
	if got := h.routeErrors.Load(); got != 2 {
		t.Fatalf("delivery failures before reconnect gate = %d, want 2", got)
	}

	disc := m.envelope("disconnect", map[string]any{"reason": "refresh_requested"})
	h.wait("disconnect ack and second socket online", func() bool {
		return m.acked(disc) && m.connectionCount() >= 2 && h.lastStatus().State == "online"
	})

	third := m.message("T1", "D1", "U1", ts3, "order-tag:third", turnAttachment("F303"))
	h.wait("third envelope acknowledged while delivery still gated", func() bool { return m.acked(third) })

	if got := len(h.observedReplies()); got != 0 {
		t.Fatalf("replies observed while delivery gated across reconnect = %d, want 0", got)
	}

	// Release the gate so attempts 3..6 fail with capped backoff and attempt 7 admits the queue.
	openGate()
	h.wait("all three replies observed", func() bool { return len(h.observedReplies()) == 3 })

	if got := h.routeErrors.Load(); got != 6 {
		t.Fatalf("delivery failures = %d, want 6", got)
	}
	replies := h.observedReplies()
	if len(replies) != 3 {
		t.Fatalf("observed %d replies, want 3: %+v", len(replies), replies)
	}
	wantIDs := []string{ts1, ts2, ts3}
	wantTexts := []string{"slack reply order-tag:first", "slack reply order-tag:second", "slack reply order-tag:third"}
	for i := range wantIDs {
		if replies[i].ChatID != "T1:D1" || replies[i].MessageID != wantIDs[i] || replies[i].Text != wantTexts[i] {
			t.Fatalf("reply[%d] = %+v, want ChatID=T1:D1 MessageID=%s Text=%q", i, replies[i], wantIDs[i], wantTexts[i])
		}
	}
	posts := m.callsOf("chat.postMessage")
	if len(posts) != 3 {
		t.Fatalf("chat.postMessage count = %d, want 3", len(posts))
	}
	for i, wantText := range wantTexts {
		if got := asStr(posts[i].Args["text"]); got != wantText {
			t.Fatalf("post[%d] text = %q, want %q", i, got, wantText)
		}
	}
	logs := h.logs.String()
	for _, want := range []string{
		"(attempt 1), retrying in 5ms",
		"(attempt 2), retrying in 10ms",
		"(attempt 3), retrying in 20ms",
		"(attempt 4), retrying in 40ms",
		"(attempt 5), retrying in 40ms",
		"(attempt 6), retrying in 40ms",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("logs missing capped backoff %q:\n%s", want, logs)
		}
	}
}

func TestSlackPluginRecordsUntriggeredGroupMessagesToJournal(t *testing.T) {
	t.Run("enabled writes strict-ignored, attachment-only, and reacted-only group messages", func(t *testing.T) {
		h := startSlackWithRunOptions(t, map[string]any{
			"allowed_channel_ids": "C1",
			"group_trigger_mode":  "smart",
		}, func(opts *RunOptions) {
			opts.GroupTriggerMode = "smart"
			opts.RecordUntriggered = true
		})
		m := h.mock
		journalDir := filepath.Join(h.stateDir, "journal")

		type untriggeredRecord struct {
			Runtime         string
			Audience        string
			Channel         string `json:"channel"`
			ConversationKey string `json:"conversation_key"`
			MessageID       string `json:"message_id"`
			SenderID        string `json:"sender_id"`
			Text            string `json:"text"`
			HasAttachment   bool   `json:"has_attachment"`
		}
		readUntriggered := func() ([]untriggeredRecord, error) {
			var records []untriggeredRecord
			err := domainjournal.ReplayDir(journalDir, func(rec domainjournal.Record) error {
				if rec.Event.Domain != "conversation" || rec.Event.Type != "untriggered_inbound" {
					return nil
				}
				var item untriggeredRecord
				if err := json.Unmarshal(rec.Event.Payload, &item); err != nil {
					return err
				}
				item.Runtime = rec.Event.Trace.Runtime
				item.Audience = rec.Event.Audience
				records = append(records, item)
				return nil
			})
			return records, err
		}

		// Unauthorized channel message must never reach the untriggered journal.
		unauth := m.message("T1", "C99", "U9", "1700000400.000100", "secret from unallowed channel", nil)
		h.wait("unauthorized envelope acked", func() bool { return m.acked(unauth) })

		// 1) Smart-mode message that triggers an emoji reaction only (no reply task).
		reactedEnv := m.message("T1", "C1", "U1", "1700000400.000200", "react-only-chatter", nil)
		// 2) Attachment-only unaddressed message (addressing LLM returns non-JSON final -> rejected, HasAttachment=true).
		attachEnv := m.message("T1", "C1", "U2", "1700000400.000300", "", map[string]any{
			"subtype": "file_share",
			"files": []map[string]any{{
				"id":          "F401",
				"name":        "diagram.png",
				"mimetype":    "image/png",
				"size":        512,
				"url_private": m.srv.URL + "/files/F401.png",
			}},
		})
		h.wait("both allowed group messages recorded in untriggered journal and emoji reaction sent", func() bool {
			if !m.acked(reactedEnv) || !m.acked(attachEnv) || len(m.callsOf("reactions.add")) < 1 {
				return false
			}
			got, err := readUntriggered()
			return err == nil && len(got) == 2
		})

		records, err := readUntriggered()
		if err != nil {
			t.Fatalf("ReplayDir() error = %v", err)
		}
		if len(records) != 2 {
			t.Fatalf("untriggered records = %+v, want 2", records)
		}
		if records[0].Runtime != "slack" || records[0].Channel != "slack" ||
			records[0].ConversationKey != "slack:T1:C1" || records[0].Audience != "conversation:slack:T1:C1" ||
			records[0].MessageID != "1700000400.000200" || records[0].SenderID != "U1" ||
			records[0].Text != "react-only-chatter" || records[0].HasAttachment {
			t.Fatalf("records[0] = %+v", records[0])
		}
		if records[1].ConversationKey != "slack:T1:C1" || records[1].MessageID != "1700000400.000300" ||
			records[1].SenderID != "U2" || records[1].Text != "" || !records[1].HasAttachment {
			t.Fatalf("records[1] = %+v", records[1])
		}
		if got := len(m.callsOf("reactions.add")); got != 1 {
			t.Fatalf("reactions.add calls = %d, want 1", got)
		}
		if got := len(h.observedReplies()); got != 0 {
			t.Fatalf("unexpected replies = %+v", h.observedReplies())
		}
	})

	t.Run("disabled writes no untriggered journal events", func(t *testing.T) {
		h := startSlackWithRunOptions(t, nil, func(opts *RunOptions) {
			opts.GroupTriggerMode = "strict"
			opts.RecordUntriggered = false
		})
		m := h.mock
		unaddr := m.message("T1", "C1", "U1", "1700000401.000100", "unaddressed chatter", nil)
		addr := m.message("T1", "C1", "U1", "1700000401.000200", "<@UBOT> ping", nil)
		h.wait("addressed reply observed", func() bool {
			return m.acked(unaddr) && m.acked(addr) && len(h.observedReplies()) == 1
		})

		journalDir := filepath.Join(h.stateDir, "journal")
		count := 0
		if _, statErr := os.Stat(journalDir); statErr == nil {
			if err := domainjournal.ReplayDir(journalDir, func(rec domainjournal.Record) error {
				if rec.Event.Domain == "conversation" && rec.Event.Type == "untriggered_inbound" {
					count++
				}
				return nil
			}); err != nil {
				t.Fatalf("ReplayDir() error = %v", err)
			}
		}
		if count != 0 {
			t.Fatalf("untriggered journal count = %d, want 0 when RecordUntriggered=false", count)
		}
	})
}
