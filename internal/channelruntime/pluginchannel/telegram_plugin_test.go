package pluginchannel

import (
	"context"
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

const (
	telegramTestToken = "777:telegram-secret-token"
	telegramBotID     = 777
	telegramBotName   = "morph_bot"
)

// telegramCall is one Bot API call the mock received.
type telegramCall struct {
	Method string
	Body   map[string]any
	// For an upload: the form field the file came in, its name and its bytes.
	FileField string
	FileName  string
	FileData  string
}

// telegramMock is a Telegram Bot API: it hands out the updates a test queues, as getUpdates
// does (an update stays until a later offset confirms it), and records every other call.
type telegramMock struct {
	t      *testing.T
	srv    *httptest.Server
	tokens map[string]bool

	mu           sync.Mutex
	queue        []map[string]any
	nextUpdateID int64
	nextMessage  int64
	offsets      map[string][]int64 // token -> the offsets getUpdates was called with
	calls        []telegramCall
	files        map[string]string // file_id -> file_path
	// respond, when set, answers a call in the mock's place: a status and a body.
	respond func(call telegramCall) (int, any, bool)
}

func newTelegramMock(t *testing.T, tokens ...string) *telegramMock {
	t.Helper()
	m := &telegramMock{t: t, tokens: map[string]bool{}, nextUpdateID: 100, nextMessage: 5000, offsets: map[string][]int64{}, files: map[string]string{}}
	if len(tokens) == 0 {
		tokens = []string{telegramTestToken}
	}
	for _, token := range tokens {
		m.tokens[token] = true
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.srv.Close)
	return m
}

func telegramError(code int, description string, extra ...map[string]any) map[string]any {
	out := map[string]any{"ok": false, "error_code": code, "description": description}
	for _, m := range extra {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func (m *telegramMock) handle(w http.ResponseWriter, r *http.Request) {
	write := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, "/file/bot"); ok {
		token, path, _ := strings.Cut(rest, "/")
		if !m.tokens[token] {
			write(http.StatusUnauthorized, telegramError(401, "Unauthorized"))
			return
		}
		// As Telegram serves every file.
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.WriteString(w, "BYTES_OF:"+path)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/bot")
	if !ok {
		http.NotFound(w, r)
		return
	}
	token, method, _ := strings.Cut(rest, "/")
	if !m.tokens[token] {
		write(http.StatusUnauthorized, telegramError(401, "Unauthorized"))
		return
	}

	call := telegramCall{Method: method, Body: map[string]any{}}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			write(http.StatusBadRequest, telegramError(400, "Bad Request: "+err.Error()))
			return
		}
		for key, values := range r.MultipartForm.Value {
			call.Body[key] = values[0]
		}
		for field, headers := range r.MultipartForm.File {
			file, err := headers[0].Open()
			if err != nil {
				continue
			}
			data, _ := io.ReadAll(file)
			_ = file.Close()
			call.FileField, call.FileName, call.FileData = field, headers[0].Filename, string(data)
		}
	} else {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &call.Body)
	}

	if method == "getUpdates" {
		offset := int64(asFloat(call.Body["offset"]))
		deadline := time.Now().Add(60 * time.Millisecond)
		m.mu.Lock()
		m.offsets[token] = append(m.offsets[token], offset)
		m.mu.Unlock()
		for {
			m.mu.Lock()
			kept := m.queue[:0]
			for _, update := range m.queue {
				if update["update_id"].(int64) >= offset {
					kept = append(kept, update)
				}
			}
			m.queue = kept
			out := append([]map[string]any(nil), m.queue...)
			m.mu.Unlock()
			if len(out) > 0 || time.Now().After(deadline) {
				if out == nil {
					out = []map[string]any{}
				}
				write(http.StatusOK, map[string]any{"ok": true, "result": out})
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(15 * time.Millisecond):
			}
		}
	}

	m.mu.Lock()
	m.calls = append(m.calls, call)
	respond := m.respond
	m.mu.Unlock()
	if respond != nil {
		if status, body, handled := respond(call); handled {
			write(status, body)
			return
		}
	}

	var result any = true
	switch method {
	case "getMe":
		result = map[string]any{"id": telegramBotID, "is_bot": true, "first_name": "Morph", "username": telegramBotName}
	case "getFile":
		m.mu.Lock()
		path := m.files[asStr(call.Body["file_id"])]
		m.mu.Unlock()
		if path == "" {
			write(http.StatusBadRequest, telegramError(400, "Bad Request: invalid file_id"))
			return
		}
		result = map[string]any{"file_id": call.Body["file_id"], "file_path": path}
	case "sendMessage", "sendPhoto", "sendVoice", "sendDocument":
		m.mu.Lock()
		m.nextMessage++
		id := m.nextMessage
		m.mu.Unlock()
		result = map[string]any{"message_id": id}
	}
	write(http.StatusOK, map[string]any{"ok": true, "result": result})
}

func asFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case string:
		var f float64
		_, _ = fmt.Sscan(n, &f)
		return f
	}
	return 0
}

// push queues an update and returns its id.
func (m *telegramMock) push(kind string, payload map[string]any) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextUpdateID
	m.nextUpdateID++
	m.queue = append(m.queue, map[string]any{"update_id": id, kind: payload})
	return id
}

func (m *telegramMock) file(fileID, path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[fileID] = path
}

func (m *telegramMock) callsOf(methods ...string) []telegramCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []telegramCall
	for _, call := range m.calls {
		for _, method := range methods {
			if call.Method == method {
				out = append(out, call)
			}
		}
	}
	return out
}

// said finds a message sent or edited whose text contains part; chat is "" for any chat.
func (m *telegramMock) said(chat, part string) (telegramCall, bool) {
	for _, call := range m.callsOf("sendMessage", "editMessageText") {
		if chat != "" && fmt.Sprint(jsonNumber(call.Body["chat_id"])) != chat {
			continue
		}
		if strings.Contains(asStr(call.Body["text"]), part) {
			return call, true
		}
	}
	return telegramCall{}, false
}

func jsonNumber(v any) any {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return v
}

func (m *telegramMock) polledWith(token string, offset int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, got := range m.offsets[token] {
		if got == offset {
			return true
		}
	}
	return false
}

func (m *telegramMock) firstOffset(token string) (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.offsets[token]) == 0 {
		return 0, false
	}
	return m.offsets[token][0], true
}

func telegramPluginRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-telegram"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func loadTelegramPlugin(t *testing.T) *plugins.Plugin {
	t.Helper()
	plugin, err := plugins.Load(telegramPluginRoot(t), plugins.LoadOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("plugins.Load(channel-telegram): %v", err)
	}
	return plugin
}

func waitForTelegram(t *testing.T, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestTelegramPluginManifest(t *testing.T) {
	report := plugins.Validate(telegramPluginRoot(t))
	if !report.OK() {
		t.Fatalf("plugins.Validate(channel-telegram) = %+v", report.Problems)
	}
	plugin := loadTelegramPlugin(t)
	if plugin.Name != "channel-telegram" || plugin.ID != "com.mistermorph.channel-telegram" {
		t.Fatalf("plugin = %q (%q)", plugin.Name, plugin.ID)
	}
	ch := plugin.Channel
	if ch == nil || plugin.ChannelProblem != "" {
		t.Fatalf("channel = %+v, problem %q", ch, plugin.ChannelProblem)
	}
	if ch.ID != "telegram" || strings.Join(ch.ContactProtocols, ",") != "tg" {
		t.Fatalf("channel id/prefixes = %q %v", ch.ID, ch.ContactProtocols)
	}
	if ch.MaxTextLength != 4000 || ch.MaxFileBytes != 20<<20 || ch.StreamMinIntervalMS != 900 || ch.GroupTriggerDefault != "strict" {
		t.Fatalf("limits = %d/%d/%d/%q", ch.MaxTextLength, ch.MaxFileBytes, ch.StreamMinIntervalMS, ch.GroupTriggerDefault)
	}
	for _, capability := range []string{"dm", "group", "stream", "edit", "delete", "typing", "reactions", "files", "photos", "voice", "approvals", "questions"} {
		if !ch.HasCapability(capability) {
			t.Errorf("capability %q is not declared", capability)
		}
	}
	if !strings.HasPrefix(ch.IconDataURL, "data:image/svg+xml;base64,") {
		t.Errorf("icon = %.40q", ch.IconDataURL)
	}
	fields := map[string]plugins.ConfigField{}
	for _, field := range plugin.Config {
		fields[field.Key] = field
	}
	for _, key := range []string{"bot_token", "group_trigger_mode", "allowed_chat_ids", "owner_user_ids", "poll_timeout_seconds", "base_url"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("setting %q is missing", key)
		}
	}
	if token := fields["bot_token"]; !token.Required || token.Type != "secret" || token.Env != "TELEGRAM_BOT_TOKEN" {
		t.Errorf("bot_token = %+v", token)
	}
	for _, name := range []string{"README.md", "logo.png", "icon.svg", "channel.js"} {
		if _, err := os.Stat(filepath.Join(telegramPluginRoot(t), name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// startTelegramHost starts the module alone, to call its functions one at a time.
func startTelegramHost(t *testing.T, mock *telegramMock, config map[string]any) (*jsHost, string) {
	t.Helper()
	cfg := map[string]any{"bot_token": telegramTestToken, "base_url": mock.srv.URL}
	for k, v := range config {
		cfg[k] = v
	}
	cacheDir := t.TempDir()
	host, err := startJSHost(context.Background(), jsHostOptions{Plugin: loadTelegramPlugin(t), Config: cfg, FileCacheDir: cacheDir})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	t.Cleanup(func() { host.Close() })
	return host, cacheDir
}

func TestTelegramPluginSendsHTMLAndFallsBackToPlainText(t *testing.T) {
	mock := newTelegramMock(t)
	mock.respond = func(call telegramCall) (int, any, bool) {
		if call.Body["parse_mode"] == "HTML" && strings.Contains(asStr(call.Body["text"]), "BADMARKUP") {
			return 400, telegramError(400, "Bad Request: can't parse entities: Unsupported start tag at byte offset 3"), true
		}
		return 0, nil, false
	}
	host, _ := startTelegramHost(t, mock, nil)
	ctx := context.Background()

	var sent SendTextResult
	text := "# Title\n**bold** and _it_ with `a<b` & [docs](https://example.com/a_b)\n- one\n```go\nif a < b {}\n```"
	if err := host.CallHook(ctx, "sendText", SendTextRequest{ChatID: "-100123/77", Text: text, ReplyTo: "41"}, &sent); err != nil {
		t.Fatalf("sendText: %v", err)
	}
	calls := mock.callsOf("sendMessage")
	if len(calls) != 1 || sent.MessageID == "" {
		t.Fatalf("sendMessage calls = %+v, result %+v", calls, sent)
	}
	body := calls[0].Body
	wantHTML := "<b>Title</b>\n<b>bold</b> and <i>it</i> with <code>a&lt;b</code> &amp; <a href=\"https://example.com/a_b\">docs</a>\n• one\n<pre><code class=\"language-go\">if a &lt; b {}</code></pre>"
	if body["text"] != wantHTML || body["parse_mode"] != "HTML" {
		t.Fatalf("text = %q (parse_mode %v), want %q", body["text"], body["parse_mode"], wantHTML)
	}
	if jsonNumber(body["chat_id"]) != int64(-100123) || jsonNumber(body["message_thread_id"]) != int64(77) {
		t.Fatalf("chat/thread = %v/%v, want -100123/77", body["chat_id"], body["message_thread_id"])
	}
	reply, _ := body["reply_parameters"].(map[string]any)
	if jsonNumber(reply["message_id"]) != int64(41) || reply["allow_sending_without_reply"] != true {
		t.Fatalf("reply_parameters = %v", body["reply_parameters"])
	}
	if preview, _ := body["link_preview_options"].(map[string]any); preview["is_disabled"] != true {
		t.Fatalf("link_preview_options = %v", body["link_preview_options"])
	}

	// Markup Telegram cannot parse: the same text goes again, plain.
	if err := host.CallHook(ctx, "sendText", SendTextRequest{ChatID: "tg:5", Text: "BADMARKUP **x**"}, &sent); err != nil {
		t.Fatalf("sendText with markup Telegram refuses: %v", err)
	}
	calls = mock.callsOf("sendMessage")
	if len(calls) != 3 {
		t.Fatalf("sendMessage calls = %d, want the HTML try and the plain one", len(calls)-1)
	}
	if calls[1].Body["parse_mode"] != "HTML" {
		t.Fatalf("first try = %+v", calls[1].Body)
	}
	if _, has := calls[2].Body["parse_mode"]; has || calls[2].Body["text"] != "BADMARKUP **x**" || jsonNumber(calls[2].Body["chat_id"]) != int64(5) {
		t.Fatalf("plain retry = %+v", calls[2].Body)
	}
	if _, has := calls[2].Body["message_thread_id"]; has {
		t.Fatalf("a private chat was sent a thread: %+v", calls[2].Body)
	}

	// Any other refusal is an error, and it does not carry the bot token.
	mock.respond = func(call telegramCall) (int, any, bool) {
		return 403, telegramError(403, "Forbidden: bot was blocked by the user"), true
	}
	err := host.CallHook(ctx, "sendText", SendTextRequest{ChatID: "5", Text: "hello"}, nil)
	if err == nil || !strings.Contains(err.Error(), "bot was blocked by the user") {
		t.Fatalf("sendText to a chat that blocked the bot = %v", err)
	}
	if strings.Contains(err.Error(), telegramTestToken) {
		t.Fatalf("the error names the bot token: %v", err)
	}
	if err := host.CallHook(ctx, "sendText", SendTextRequest{ChatID: "not-a-chat", Text: "hello"}, nil); err == nil {
		t.Fatal("sendText to an unreadable chat id did not fail")
	}
}

func TestTelegramPluginEditNotModifiedAndFloodWait(t *testing.T) {
	mock := newTelegramMock(t)
	host, _ := startTelegramHost(t, mock, nil)
	ctx := context.Background()

	mock.respond = func(call telegramCall) (int, any, bool) {
		return 400, telegramError(400, "Bad Request: message is not modified: specified new message content and reply markup are exactly the same"), true
	}
	if err := host.CallHook(ctx, "editText", EditTextRequest{ChatID: "-100123/77", MessageID: "9", Text: "same"}, nil); err != nil {
		t.Fatalf("an edit that changes nothing failed: %v", err)
	}
	edit := mock.callsOf("editMessageText")[0].Body
	if jsonNumber(edit["chat_id"]) != int64(-100123) || jsonNumber(edit["message_id"]) != int64(9) || edit["parse_mode"] != "HTML" {
		t.Fatalf("editMessageText = %+v", edit)
	}

	mock.respond = func(call telegramCall) (int, any, bool) {
		return 400, telegramError(400, "Bad Request: message to edit not found"), true
	}
	if err := host.CallHook(ctx, "editText", EditTextRequest{ChatID: "5", MessageID: "9", Text: "x"}, nil); err == nil {
		t.Fatal("an edit of a message that is gone did not fail")
	}

	// A flood limit is waited out and the call made again.
	var floods int
	mock.respond = func(call telegramCall) (int, any, bool) {
		if call.Method == "deleteMessage" && floods == 0 {
			floods++
			return 429, telegramError(429, "Too Many Requests: retry after 1", map[string]any{"parameters": map[string]any{"retry_after": 1}}), true
		}
		return 0, nil, false
	}
	started := time.Now()
	if err := host.CallHook(ctx, "deleteMessage", DeleteMessageRequest{ChatID: "5", MessageID: "9"}, nil); err != nil {
		t.Fatalf("deleteMessage after a flood wait: %v", err)
	}
	if got := len(mock.callsOf("deleteMessage")); got != 2 {
		t.Fatalf("deleteMessage calls = %d, want 2", got)
	}
	if waited := time.Since(started); waited < 900*time.Millisecond {
		t.Fatalf("retried after %v, want retry_after (1s) waited out", waited)
	}
	mock.respond = nil
	if err := host.CallHook(ctx, "sendTyping", map[string]any{"chatId": "-100123/77"}, nil); err != nil {
		t.Fatalf("sendTyping: %v", err)
	}
	typing := mock.callsOf("sendChatAction")[0].Body
	if typing["action"] != "typing" || jsonNumber(typing["message_thread_id"]) != int64(77) {
		t.Fatalf("sendChatAction = %+v", typing)
	}
}

func TestTelegramPluginReactionsAndFiles(t *testing.T) {
	mock := newTelegramMock(t)
	host, cacheDir := startTelegramHost(t, mock, map[string]any{"owner_user_ids": "tg:9, 10", "allowed_chat_ids": "5,-100123"})
	ctx := context.Background()

	for emoji, want := range map[string]string{"👍": "👍", "❤️": "❤", "😂": "🤣"} {
		if err := host.CallHook(ctx, "addReaction", ReactionRequest{ChatID: "5", MessageID: "12", Emoji: emoji}, nil); err != nil {
			t.Fatalf("addReaction(%s): %v", emoji, err)
		}
		calls := mock.callsOf("setMessageReaction")
		last := calls[len(calls)-1].Body
		reaction, _ := last["reaction"].([]any)
		first, _ := reaction[0].(map[string]any)
		if first["type"] != "emoji" || first["emoji"] != want || jsonNumber(last["message_id"]) != int64(12) {
			t.Fatalf("addReaction(%s) sent %+v, want %s", emoji, last, want)
		}
	}
	before := len(mock.callsOf("setMessageReaction"))
	if err := host.CallHook(ctx, "addReaction", ReactionRequest{ChatID: "5", MessageID: "12", Emoji: "🦖"}, nil); err == nil || !strings.Contains(err.Error(), "reaction list") {
		t.Fatalf("a reaction Telegram does not have = %v", err)
	}
	if len(mock.callsOf("setMessageReaction")) != before {
		t.Fatal("a reaction Telegram does not have was sent")
	}

	path := filepath.Join(cacheDir, "made.bin")
	if err := os.WriteFile(path, []byte("MADE_BY_THE_AGENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ as, method, field string }{
		{"photo", "sendPhoto", "photo"}, {"voice", "sendVoice", "voice"}, {"file", "sendDocument", "document"},
	} {
		var sent SendTextResult
		req := map[string]any{"chatId": "-100123/77", "path": path, "name": "made.bin", "caption": "the caption", "replyTo": "41", "as": tc.as}
		if err := host.CallHook(ctx, "sendFile", req, &sent); err != nil {
			t.Fatalf("sendFile as %s: %v", tc.as, err)
		}
		calls := mock.callsOf(tc.method)
		if len(calls) != 1 || sent.MessageID == "" {
			t.Fatalf("%s calls = %+v", tc.method, calls)
		}
		call := calls[0]
		if call.FileField != tc.field || call.FileName != "made.bin" || call.FileData != "MADE_BY_THE_AGENT" {
			t.Fatalf("%s upload = %q %q %q", tc.method, call.FileField, call.FileName, call.FileData)
		}
		if call.Body["chat_id"] != "-100123" || call.Body["message_thread_id"] != "77" || call.Body["caption"] != "the caption" {
			t.Fatalf("%s fields = %+v", tc.method, call.Body)
		}
		if !strings.Contains(asStr(call.Body["reply_parameters"]), `"message_id":41`) {
			t.Fatalf("%s reply_parameters = %v", tc.method, call.Body["reply_parameters"])
		}
	}

	// A picture Telegram refuses as a photo still arrives, as a file.
	mock.respond = func(call telegramCall) (int, any, bool) {
		if call.Method == "sendPhoto" {
			return 400, telegramError(400, "Bad Request: PHOTO_INVALID_DIMENSIONS"), true
		}
		return 0, nil, false
	}
	if err := host.CallHook(ctx, "sendFile", map[string]any{"chatId": "5", "path": path, "name": "wide.png", "as": "photo"}, nil); err != nil {
		t.Fatalf("sendFile of a photo Telegram refuses: %v", err)
	}
	docs := mock.callsOf("sendDocument")
	if last := docs[len(docs)-1]; last.FileName != "wide.png" || last.Body["chat_id"] != "5" {
		t.Fatalf("fallback document = %+v", last)
	}
	mock.respond = nil

	// What came in is fetched by its file id, and keeps the name and type the message gave it.
	mock.file("voice-file-id", "voice/file_7.oga")
	var fetched struct {
		Path     string `json:"path"`
		MimeType string `json:"mimeType"`
	}
	item := map[string]any{"id": "u1", "kind": "voice", "name": "voice.ogg", "mimeType": "audio/ogg", "meta": map[string]any{"fileId": "voice-file-id"}}
	if err := host.CallHook(ctx, "fetchMedia", item, &fetched); err != nil {
		t.Fatalf("fetchMedia: %v", err)
	}
	data, err := os.ReadFile(fetched.Path)
	if err != nil || string(data) != "BYTES_OF:voice/file_7.oga" || fetched.MimeType != "audio/ogg" || !strings.HasSuffix(fetched.Path, ".ogg") {
		t.Fatalf("fetched = %+v, data %q, err %v", fetched, data, err)
	}
	if err := host.CallHook(ctx, "fetchMedia", map[string]any{"id": "u2", "name": "x"}, nil); err == nil {
		t.Fatal("fetchMedia without a file id did not fail")
	}

	// Alerts go to the owners; without owners, to the allowed chats.
	var targets []string
	if err := host.CallHook(ctx, "notifyTargets", nil, &targets); err != nil || strings.Join(targets, ",") != "tg:9,tg:10" {
		t.Fatalf("notifyTargets = %v, %v", targets, err)
	}
	other, _ := startTelegramHost(t, mock, map[string]any{"allowed_chat_ids": "5 -100123"})
	if err := other.CallHook(ctx, "notifyTargets", nil, &targets); err != nil || strings.Join(targets, ",") != "tg:5,tg:-100123" {
		t.Fatalf("notifyTargets without owners = %v, %v", targets, err)
	}

	// A message nobody asked for: to a chat, a topic, or a public name Telegram resolves.
	for target, want := range map[string][2]any{
		"tg:5":           {int64(5), nil},
		"tg:-100123/77":  {int64(-100123), int64(77)},
		"tg:@SomeGroup":  {"@somegroup", nil},
		"-100123":        {int64(-100123), nil},
		"tg:@some_group": {"@some_group", nil},
	} {
		before := len(mock.callsOf("sendMessage"))
		if err := host.CallHook(ctx, "sendProactive", map[string]any{"target": target, "text": "proactive"}, nil); err != nil {
			t.Fatalf("sendProactive(%s): %v", target, err)
		}
		calls := mock.callsOf("sendMessage")
		if len(calls) != before+1 {
			t.Fatalf("sendProactive(%s) made %d calls", target, len(calls)-before)
		}
		body := calls[len(calls)-1].Body
		var thread any
		if v, ok := body["message_thread_id"]; ok {
			thread = jsonNumber(v)
		}
		if jsonNumber(body["chat_id"]) != want[0] || thread != want[1] {
			t.Fatalf("sendProactive(%s) went to %v/%v, want %v/%v", target, body["chat_id"], body["message_thread_id"], want[0], want[1])
		}
	}
	if err := host.CallHook(ctx, "sendProactive", map[string]any{"target": "tg:5", "filePath": path, "fileName": "made.bin", "text": "with a file"}, nil); err != nil {
		t.Fatalf("sendProactive with a file: %v", err)
	}
	docs = mock.callsOf("sendDocument")
	if last := docs[len(docs)-1]; last.Body["caption"] != "with a file" || last.FileData != "MADE_BY_THE_AGENT" {
		t.Fatalf("proactive file = %+v", last)
	}
}

// telegramRun is the channel running against the mock, with a model that does what a message
// says and answers "ack <marker>" to a message that carries "#<marker>".
type telegramRun struct {
	t        *testing.T
	mock     *telegramMock
	plugin   *plugins.Plugin
	cacheDir string
	stateDir string
	paths    runtimepaths.Paths
	logs     *syncBuffer
	media    string
	ctx      context.Context
	stop     func()

	mu       sync.Mutex
	prompts  []string
	heard    []llm.TranscriptionRequest
	statuses []StatusReport
}

var telegramMarkerRE = regexp.MustCompile(`#([a-z0-9_]+)`)

type telegramRunOptions struct {
	plugin     *plugins.Plugin
	config     map[string]any
	transcript string
	stateDir   string
}

func startTelegramRun(t *testing.T, mock *telegramMock, opts telegramRunOptions) *telegramRun {
	t.Helper()
	r := &telegramRun{t: t, mock: mock, plugin: opts.plugin, cacheDir: t.TempDir(), stateDir: opts.stateDir, logs: &syncBuffer{}}
	if r.plugin == nil {
		r.plugin = loadTelegramPlugin(t)
	}
	if r.stateDir == "" {
		r.stateDir = t.TempDir()
	}
	r.media = filepath.Join(r.cacheDir, "made.bin")
	if err := os.WriteFile(r.media, []byte("MADE_BY_THE_AGENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.paths = runtimepaths.FromReader(mapReader{"file_state_dir": r.stateDir, "file_cache_dir": r.cacheDir})

	guardDir := filepath.Join(r.stateDir, "guard")
	if err := os.MkdirAll(guardDir, 0o755); err != nil {
		t.Fatal(err)
	}
	approvals, err := guard.NewFileApprovalStore(filepath.Join(guardDir, "approvals.json"), filepath.Join(guardDir, "locks"))
	if err != nil {
		t.Fatal(err)
	}
	g := guard.New(guard.Config{Enabled: true, Approvals: guard.ApprovalsConfig{Enabled: true}}, nil, approvals)

	model := llmClientFunc(func(_ context.Context, req llm.Request) (llm.Result, error) {
		var all strings.Builder
		userText, toolResult := "", ""
		for _, m := range req.Messages {
			all.WriteString(m.Content + "\n")
			switch m.Role {
			case "user":
				userText, toolResult = m.Content, ""
			case "tool":
				toolResult += m.Content + "\n"
			}
		}
		marker := ""
		if found := telegramMarkerRE.FindAllStringSubmatch(userText, -1); len(found) > 0 {
			marker = found[len(found)-1][1]
		}
		r.mu.Lock()
		r.prompts = append(r.prompts, all.String())
		r.mu.Unlock()
		final := func(text string) (llm.Result, error) {
			out, _ := json.Marshal(map[string]any{"type": "final", "output": text})
			return llm.Result{Text: string(out)}, nil
		}
		switch {
		case toolResult != "":
			return final("done " + marker + ": " + toolResult)
		case strings.Contains(userText, "send media"):
			var calls []llm.ToolCall
			for _, name := range []string{"send_file", "send_photo", "send_voice"} {
				calls = append(calls, llm.ToolCall{ID: "tc-" + name, Name: name, Arguments: map[string]any{"path": r.media}})
			}
			return llm.Result{ToolCalls: calls}, nil
		case strings.Contains(userText, "react please"):
			return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-react", Name: "message_react", Arguments: map[string]any{"emoji": "😂"}}}}, nil
		case strings.Contains(userText, "ask me"):
			return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-ask", Name: "ask_user", Arguments: map[string]any{
				"question": "Tea or coffee?",
				"options":  []any{map[string]any{"label": "Tea"}, map[string]any{"label": "Coffee", "description": "Strong"}},
			}}}}, nil
		case strings.Contains(userText, "run guarded curl"):
			return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-bash", Name: "bash", Arguments: map[string]any{"command": "curl -s https://example.com/hook"}}}}, nil
		}
		return final("ack " + marker)
	})

	logger := slog.New(slog.NewTextHandler(r.logs, nil))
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
				r.mu.Lock()
				r.heard = append(r.heard, req)
				r.mu.Unlock()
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
		RuntimePaths: r.paths,
	}}

	config := map[string]any{"bot_token": telegramTestToken, "base_url": mock.srv.URL, "poll_timeout_seconds": 1}
	for k, v := range opts.config {
		config[k] = v
	}
	mode, _ := config["group_trigger_mode"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx = ctx
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:           r.plugin,
			Config:           config,
			RedactSecrets:    []string{asStr(config["bot_token"])},
			GroupTriggerMode: mode,
			FileCacheDir:     r.cacheDir,
			OnStatusChange: func(st StatusReport) {
				r.mu.Lock()
				r.statuses = append(r.statuses, st)
				r.mu.Unlock()
			},
		})
	}()
	var stopOnce sync.Once
	r.stop = func() {
		stopOnce.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil && ctx.Err() == nil {
					t.Errorf("Run returned %v", err)
				}
			case <-time.After(20 * time.Second):
				t.Error("the channel did not stop")
			}
		})
	}
	t.Cleanup(r.stop)
	return r
}

func (r *telegramRun) prompt(part string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.prompts {
		if strings.Contains(p, part) {
			return p
		}
	}
	return ""
}

func (r *telegramRun) status(state string) (StatusReport, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, st := range r.statuses {
		if st.State == state {
			return st, true
		}
	}
	return StatusReport{}, false
}

var (
	telegramAnn  = map[string]any{"id": 5, "is_bot": false, "first_name": "Ann", "last_name": "Lee", "username": "Ann"}
	telegramBob  = map[string]any{"id": 6, "is_bot": false, "first_name": "Bob", "username": "bob"}
	telegramSelf = map[string]any{"id": telegramBotID, "is_bot": true, "first_name": "Morph", "username": telegramBotName}
	telegramDM   = map[string]any{"id": 5, "type": "private"}
	telegramHall = map[string]any{"id": -100123, "type": "supergroup", "title": "Hall", "is_forum": true}
)

func telegramMessage(id int, chat, from map[string]any, text string, extra map[string]any) map[string]any {
	msg := map[string]any{"message_id": id, "date": time.Now().Unix(), "chat": chat, "from": from}
	if text != "" {
		msg["text"] = text
	}
	for k, v := range extra {
		msg[k] = v
	}
	return msg
}

func TestTelegramPluginEndToEnd(t *testing.T) {
	mock := newTelegramMock(t)
	mock.file("photo-big", "photos/file_2.jpg")
	mock.file("voice-1", "voice/file_3.oga")
	run := startTelegramRun(t, mock, telegramRunOptions{transcript: "buy two bottles of milk"})

	// The bot signs in, says who it is, and lists its commands.
	waitForTelegram(t, "getMe, setMyCommands and the first poll", func() bool {
		_, online := run.status("online")
		return online && len(mock.callsOf("setMyCommands")) == 1 && mock.polledWith(telegramTestToken, 0)
	})
	if st, _ := run.status("online"); st.Account != "@"+telegramBotName {
		t.Fatalf("online account = %q", st.Account)
	}
	commands, _ := mock.callsOf("setMyCommands")[0].Body["commands"].([]any)
	var names []string
	for _, c := range commands {
		names = append(names, asStr(c.(map[string]any)["command"]))
	}
	if got := strings.Join(names, ","); got != "help,stop,model,skills,context,workspace,think,clear,compact,id" {
		t.Fatalf("commands = %s", got)
	}

	// A private message is answered in its chat.
	mock.push("message", telegramMessage(11, telegramDM, telegramAnn, "hello there #dm1", nil))
	waitForTelegram(t, "the answer to a private message", func() bool { _, ok := mock.said("5", "ack dm1"); return ok })
	if p := run.prompt("#dm1"); !strings.Contains(p, "hello there") {
		t.Fatalf("the model did not read the message:\n%s", p)
	}

	// A photo with a caption: the largest size is fetched for the model.
	mock.push("message", telegramMessage(12, telegramDM, telegramAnn, "", map[string]any{
		"caption": "look at this #photo1",
		"photo": []any{
			map[string]any{"file_id": "photo-small", "file_unique_id": "ps", "file_size": 10, "width": 90, "height": 90},
			map[string]any{"file_id": "photo-big", "file_unique_id": "pb", "file_size": 20, "width": 900, "height": 900},
		},
	}))
	waitForTelegram(t, "the answer to a photo", func() bool { _, ok := mock.said("5", "ack photo1"); return ok })
	// The picture is in the cache, and the model is told where (this test's model reads no pictures).
	photoPrompt := run.prompt("#photo1")
	if !strings.Contains(photoPrompt, "attached image 1:") || !strings.Contains(photoPrompt, "_photo.jpg") {
		t.Fatalf("the photo is not in the prompt:\n%s", photoPrompt)
	}
	cached, _ := filepath.Glob(filepath.Join(run.cacheDir, "telegram", "*_photo.jpg"))
	if len(cached) != 1 {
		t.Fatalf("cached photos = %v", cached)
	}
	if data, _ := os.ReadFile(cached[0]); string(data) != "BYTES_OF:photos/file_2.jpg" {
		t.Fatalf("cached photo = %q", data)
	}
	if files := mock.callsOf("getFile"); len(files) != 1 || files[0].Body["file_id"] != "photo-big" {
		t.Fatalf("getFile calls = %+v, want the largest photo size", files)
	}

	// A voice message is fetched, transcribed, and answered as what was said.
	mock.push("message", telegramMessage(13, telegramDM, telegramAnn, "", map[string]any{
		"voice": map[string]any{"file_id": "voice-1", "file_unique_id": "v1", "duration": 2, "mime_type": "audio/ogg", "file_size": 30},
	}))
	waitForTelegram(t, "the voice message's transcript in the prompt", func() bool {
		return run.prompt("buy two bottles of milk") != ""
	})
	run.mu.Lock()
	heard := append([]llm.TranscriptionRequest(nil), run.heard...)
	run.mu.Unlock()
	if len(heard) != 1 {
		t.Fatalf("transcribed %d times, want once", len(heard))
	}

	// In a group, strict mode: chatter is not answered, a mention is, in the topic it came from.
	mock.push("message", telegramMessage(21, telegramHall, telegramBob, "casual chatter #quiet1", nil))
	root := map[string]any{"message_id": 77, "date": 1, "chat": telegramHall, "from": telegramSelf, "forum_topic_created": map[string]any{"name": "Plans"}}
	mock.push("message", telegramMessage(22, telegramHall, telegramBob, "topic chatter #quiet2", map[string]any{
		"is_topic_message": true, "message_thread_id": 77, "reply_to_message": root,
	}))
	mock.push("message", telegramMessage(23, telegramHall, telegramBob, "/id@other_bot #quiet3", nil))
	mock.push("message", telegramMessage(24, telegramHall, telegramBob, "@"+telegramBotName+" what now #topic1", map[string]any{
		"is_topic_message": true, "message_thread_id": 77, "reply_to_message": root,
		"entities": []any{map[string]any{"type": "mention", "offset": 0, "length": len(telegramBotName) + 1}},
	}))
	waitForTelegram(t, "the answer to a mention in a forum topic", func() bool { _, ok := mock.said("-100123", "ack topic1"); return ok })
	topicReply, _ := mock.said("-100123", "ack topic1")
	if jsonNumber(topicReply.Body["message_thread_id"]) != int64(77) {
		t.Fatalf("the answer left its topic: %+v", topicReply.Body)
	}

	// A reply to the bot's own message is for the bot, and brings what it answers with it.
	mock.push("message", telegramMessage(25, telegramHall, telegramBob, "and then? #reply1", map[string]any{
		"reply_to_message": map[string]any{"message_id": 900, "date": 1, "chat": telegramHall, "from": telegramSelf, "text": "the earlier answer"},
	}))
	waitForTelegram(t, "the answer to a reply to the bot", func() bool { _, ok := mock.said("-100123", "ack reply1"); return ok })
	if p := run.prompt("#reply1"); !strings.Contains(p, "@"+telegramBotName+": the earlier answer") {
		t.Fatalf("the quoted message is not in the prompt:\n%s", p)
	}
	if reply, _ := mock.said("-100123", "ack reply1"); reply.Body["message_thread_id"] != nil {
		t.Fatalf("an answer outside a topic was given a thread: %+v", reply.Body)
	}

	// A command that names this bot is read without the name.
	mock.push("message", telegramMessage(26, telegramHall, telegramBob, "/id@"+telegramBotName, nil))
	waitForTelegram(t, "the answer to /id@bot", func() bool {
		_, ok := mock.said("-100123", "chat_id=telegram:-100123 user=tg:6")
		return ok
	})
	for _, quiet := range []string{"quiet1", "quiet2", "quiet3"} {
		if call, ok := mock.said("", "ack "+quiet); ok {
			t.Fatalf("a message that was not for the bot was answered: %+v", call.Body)
		}
	}

	// The agent's tools: a reaction, and a file each way.
	mock.push("message", telegramMessage(14, telegramDM, telegramAnn, "react please #react1", nil))
	waitForTelegram(t, "the reaction", func() bool { return len(mock.callsOf("setMessageReaction")) == 1 })
	reaction := mock.callsOf("setMessageReaction")[0].Body
	if list, _ := reaction["reaction"].([]any); len(list) != 1 || list[0].(map[string]any)["emoji"] != "🤣" || jsonNumber(reaction["message_id"]) != int64(14) {
		t.Fatalf("setMessageReaction = %+v", reaction)
	}
	mock.push("message", telegramMessage(15, telegramDM, telegramAnn, "send media #media1", nil))
	waitForTelegram(t, "a document, a photo and a voice message", func() bool {
		return len(mock.callsOf("sendDocument")) == 1 && len(mock.callsOf("sendPhoto")) == 1 && len(mock.callsOf("sendVoice")) == 1
	})
	for method, field := range map[string]string{"sendDocument": "document", "sendPhoto": "photo", "sendVoice": "voice"} {
		call := mock.callsOf(method)[0]
		if call.FileField != field || call.FileData != "MADE_BY_THE_AGENT" || call.Body["chat_id"] != "5" {
			t.Fatalf("%s = %+v", method, call)
		}
	}
	waitForTelegram(t, "the answer after the media", func() bool { _, ok := mock.said("5", "done media1"); return ok })

	// A guarded command asks for approval with buttons; pressing Approve lets it run.
	mock.push("message", telegramMessage(16, telegramDM, telegramAnn, "run guarded curl #guard1", nil))
	var approvalData string
	waitForTelegram(t, "the approval prompt", func() bool {
		for _, call := range mock.callsOf("sendMessage") {
			markup, _ := call.Body["reply_markup"].(map[string]any)
			rows, _ := markup["inline_keyboard"].([]any)
			if len(rows) != 1 {
				continue
			}
			buttons, _ := rows[0].([]any)
			if len(buttons) != 2 {
				continue
			}
			first, second := buttons[0].(map[string]any), buttons[1].(map[string]any)
			data := asStr(first["callback_data"])
			if strings.HasPrefix(data, "ap:") && strings.HasSuffix(data, ":1") && asStr(second["callback_data"]) == strings.TrimSuffix(data, "1")+"0" {
				approvalData = data
				return true
			}
		}
		return false
	})
	mock.push("callback_query", map[string]any{
		"id": "cb-approve", "from": telegramAnn, "data": approvalData,
		"message": map[string]any{"message_id": 6000, "date": 1, "chat": telegramDM, "from": telegramSelf},
	})
	waitForTelegram(t, "the approved command's answer", func() bool { _, ok := mock.said("5", "done guard1"); return ok })
	waitForTelegram(t, "the press answered", func() bool {
		for _, call := range mock.callsOf("answerCallbackQuery") {
			if call.Body["callback_query_id"] == "cb-approve" && call.Body["text"] == "Approved." {
				return true
			}
		}
		return false
	})

	// ask_user: the question goes out with a button for each choice, and a press answers it.
	mock.push("message", telegramMessage(17, telegramDM, telegramAnn, "ask me #ask1", nil))
	var questionData string
	waitForTelegram(t, "the question", func() bool {
		for _, call := range mock.callsOf("sendMessage") {
			if !strings.Contains(asStr(call.Body["text"]), "Tea or coffee?") {
				continue
			}
			markup, _ := call.Body["reply_markup"].(map[string]any)
			rows, _ := markup["inline_keyboard"].([]any)
			if len(rows) != 2 {
				continue
			}
			second := rows[1].([]any)[0].(map[string]any)
			if second["text"] == "Coffee" && strings.HasPrefix(asStr(second["callback_data"]), "aq:") {
				questionData = asStr(second["callback_data"])
				return true
			}
		}
		return false
	})
	if !strings.HasSuffix(questionData, ":1") {
		t.Fatalf("the second choice's data = %q, want its index", questionData)
	}
	question := map[string]any{
		"from": telegramAnn, "data": questionData,
		"message": map[string]any{"message_id": 6001, "date": 1, "chat": telegramDM, "from": telegramSelf},
	}
	question["id"] = "cb-answer"
	mock.push("callback_query", question)
	waitForTelegram(t, "the answer to the question reaching the model", func() bool { _, ok := mock.said("5", "done ask1"); return ok })
	if call, _ := mock.said("5", "done ask1"); !strings.Contains(asStr(call.Body["text"]), "Coffee") {
		t.Fatalf("the model was not told the choice: %v", call.Body["text"])
	}
	// The same button, pressed again: the question is closed, and the press is still answered.
	again := map[string]any{"id": "cb-late", "from": telegramAnn, "data": questionData, "message": question["message"]}
	last := mock.push("callback_query", again)
	waitForTelegram(t, "the late press answered", func() bool {
		for _, call := range mock.callsOf("answerCallbackQuery") {
			if call.Body["callback_query_id"] == "cb-late" {
				return call.Body["text"] == "This question is closed."
			}
		}
		return false
	})
	for _, call := range mock.callsOf("answerCallbackQuery") {
		if call.Body["callback_query_id"] == "cb-answer" && call.Body["text"] != nil {
			t.Fatalf("the press that answered was given a notice: %+v", call.Body)
		}
	}

	// The person who wrote is a contact, and a message nobody asked for reaches their chat: by
	// their id, and by the @username the bot met them under.
	sender, err := contactsruntime.NewRoutingSender(run.ctx, contactsruntime.SenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	contactsSvc := contacts.NewService(contacts.NewStoreInStateDir(run.paths.StateDir, run.paths.ContactsDir))
	outcome, err := contactsSvc.SendDecision(run.ctx, time.Now().UTC(), contacts.ShareDecision{
		ContactID:      "tg:5",
		ItemID:         "item-telegram-proactive",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"hello via contacts_send"}`)),
		IdempotencyKey: "idem-telegram-proactive",
	}, sender)
	if err != nil || !outcome.Accepted {
		t.Fatalf("SendDecision(tg:5): outcome=%+v err=%v", outcome, err)
	}
	waitForTelegram(t, "the proactive message", func() bool { _, ok := mock.said("5", "hello via contacts_send"); return ok })

	if err := livesend.SendFile(run.ctx, "telegram", "tg:@ann", run.media, "made.bin", "by name"); err != nil {
		t.Fatalf("live send to tg:@ann: %v", err)
	}
	docs := mock.callsOf("sendDocument")
	if lastDoc := docs[len(docs)-1]; lastDoc.Body["chat_id"] != "5" || lastDoc.Body["caption"] != "by name" {
		t.Fatalf("a file for @ann went to %+v", lastDoc.Body)
	}

	// What the bot learned of the people it met is on their contacts, as the Go runtime left it:
	// the username "tg:@ann" is found by, the private chat, and the groups.
	ann, found, err := contactsSvc.GetContact(run.ctx, "tg:5")
	if err != nil || !found || ann.TGUsername != "ann" || ann.TGUserID != 5 || ann.TGPrivateChatID != 5 || len(ann.TGGroupChatIDs) != 0 {
		t.Fatalf("Ann's contact = %+v (found %v, err %v)", ann, found, err)
	}
	bob, found, err := contactsSvc.GetContact(run.ctx, "tg:6")
	if err != nil || !found || bob.TGUsername != "bob" || len(bob.TGGroupChatIDs) != 1 || bob.TGGroupChatIDs[0] != -100123 {
		t.Fatalf("Bob's contact = %+v (found %v, err %v), want the group he wrote in", bob, found, err)
	}
	decide := func(id string, decision contacts.ShareDecision) {
		t.Helper()
		decision.ItemID, decision.IdempotencyKey = "item-"+id, "idem-"+id
		decision.ContentType = "application/json"
		outcome, err := contactsSvc.SendDecision(run.ctx, time.Now().UTC(), decision, sender)
		if err != nil || !outcome.Accepted {
			t.Fatalf("SendDecision(%s): outcome=%+v err=%v", id, outcome, err)
		}
	}
	payload := func(text string) string {
		raw, _ := json.Marshal(map[string]string{"text": text})
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	decide("by-name", contacts.ShareDecision{ContactID: "tg:@ann", PayloadBase64: payload("hello by name")})
	if _, ok := mock.said("5", "hello by name"); !ok {
		t.Fatal("contacts_send to tg:@ann did not reach her private chat")
	}
	// A forum topic, named as the channel names it: the message goes into the topic.
	decide("topic", contacts.ShareDecision{ContactID: "tg:6", ChatID: "tg:-100123/77", PayloadBase64: payload("into the topic")})
	if call, ok := mock.said("-100123", "into the topic"); !ok || asFloat(call.Body["message_thread_id"]) != 77 {
		t.Fatalf("contacts_send to tg:-100123/77 sent %+v (found %v), want topic 77", call.Body, ok)
	}

	// contacts_send takes a file from the workspace, which is not under the file cache. The
	// plugin's host still reads the cache alone: the file reaches it as a copy that is removed.
	workspace := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(workspace); err == nil {
		workspace = resolved
	}
	report := filepath.Join(workspace, "report.txt")
	const reportText = "REPORT_FROM_THE_WORKSPACE"
	if err := os.WriteFile(report, []byte(reportText), 0o644); err != nil {
		t.Fatal(err)
	}
	shareFile := func() *contacts.ShareFile {
		return &contacts.ShareFile{Path: report, Filename: "report.txt", Size: int64(len(reportText))}
	}
	decide("file", contacts.ShareDecision{ContactID: "tg:@ann", PayloadBase64: payload("the report"), File: shareFile()})
	docs = mock.callsOf("sendDocument")
	if doc := docs[len(docs)-1]; doc.Body["chat_id"] != "5" || doc.FileData != reportText || doc.FileName != "report.txt" || doc.Body["caption"] != "the report" {
		t.Fatalf("the workspace file went out as %+v", doc)
	}
	decide("file-topic", contacts.ShareDecision{ContactID: "tg:6", ChatID: "tg:-100123/77", PayloadBase64: payload(""), File: shareFile()})
	docs = mock.callsOf("sendDocument")
	if doc := docs[len(docs)-1]; doc.Body["chat_id"] != "-100123" || doc.Body["message_thread_id"] != "77" || doc.FileData != reportText {
		t.Fatalf("the workspace file for the topic went out as %+v", doc)
	}
	if left, _ := filepath.Glob(filepath.Join(run.cacheDir, "telegram", "outbound", "*")); len(left) != 0 {
		t.Fatalf("copies of sent files were left in the file cache: %v", left)
	}
	if _, err := os.Stat(report); err != nil {
		t.Fatalf("the workspace file itself: %v", err)
	}

	// The place in the queue is kept: after a restart the bot asks for what comes next.
	waitForTelegram(t, "the last update confirmed", func() bool { return mock.polledWith(telegramTestToken, last+1) })
	if logs := run.logs.String(); strings.Contains(logs, telegramTestToken) {
		t.Fatal("the logs name the bot token")
	}
	run.stop()
	mock.mu.Lock()
	mock.offsets = map[string][]int64{}
	mock.mu.Unlock()
	again2 := startTelegramRun(t, mock, telegramRunOptions{plugin: run.plugin, stateDir: run.stateDir})
	waitForTelegram(t, "the first poll after a restart", func() bool { _, ok := mock.firstOffset(telegramTestToken); return ok })
	if first, _ := mock.firstOffset(telegramTestToken); first != last+1 {
		t.Fatalf("after a restart the bot asked from %d, want %d", first, last+1)
	}
	again2.stop()
}

// Another bot's queue has other numbers: a place kept for one token is not used with another.
func TestTelegramPluginCursorBelongsToItsToken(t *testing.T) {
	const otherToken = "888:another-bot-token"
	mock := newTelegramMock(t, telegramTestToken, otherToken)
	first := startTelegramRun(t, mock, telegramRunOptions{})
	id := mock.push("message", telegramMessage(11, telegramDM, telegramAnn, "hello #one", nil))
	waitForTelegram(t, "the update confirmed", func() bool { return mock.polledWith(telegramTestToken, id+1) })
	first.stop()

	second := startTelegramRun(t, mock, telegramRunOptions{plugin: first.plugin, stateDir: first.stateDir, config: map[string]any{"bot_token": otherToken}})
	waitForTelegram(t, "the other bot's first poll", func() bool { _, ok := mock.firstOffset(otherToken); return ok })
	if offset, _ := mock.firstOffset(otherToken); offset != 0 {
		t.Fatalf("the other bot asked from %d, want 0", offset)
	}
	second.stop()
}

func TestTelegramPluginAllowedChatsAndBadToken(t *testing.T) {
	mock := newTelegramMock(t)
	run := startTelegramRun(t, mock, telegramRunOptions{config: map[string]any{"allowed_chat_ids": "5"}})

	// Someone else's private chat is told so, with the id to allow; a group that did not speak to
	// the bot hears nothing; neither reaches the model.
	mock.push("message", telegramMessage(31, map[string]any{"id": 6, "type": "private"}, telegramBob, "let me in #deny1", nil))
	mock.push("message", telegramMessage(32, telegramHall, telegramBob, "chatter #deny2", nil))
	mock.push("callback_query", map[string]any{
		"id": "cb-denied", "from": telegramBob, "data": "ap:some-approval:1",
		"message": map[string]any{"message_id": 40, "date": 1, "chat": map[string]any{"id": 6, "type": "private"}, "from": telegramSelf},
	})
	mock.push("message", telegramMessage(33, telegramDM, telegramAnn, "hello #allow1", nil))
	waitForTelegram(t, "the allowed chat's answer", func() bool { _, ok := mock.said("5", "ack allow1"); return ok })

	notice, ok := mock.said("6", "You don't have permission to use this bot.")
	if !ok || !strings.Contains(asStr(notice.Body["text"]), "chat_id: 6, type: private") {
		t.Fatalf("the chat that is not allowed was told %+v", notice.Body)
	}
	if _, has := notice.Body["parse_mode"]; has {
		t.Fatalf("the notice was sent as markup: %+v", notice.Body)
	}
	for _, call := range mock.callsOf("sendMessage") {
		if jsonNumber(call.Body["chat_id"]) == int64(-100123) {
			t.Fatalf("a group that is not allowed was answered: %+v", call.Body)
		}
	}
	if p := run.prompt("#deny1") + run.prompt("#deny2"); p != "" {
		t.Fatalf("a chat that is not allowed reached the model:\n%s", p)
	}
	denied := false
	for _, call := range mock.callsOf("answerCallbackQuery") {
		if call.Body["callback_query_id"] == "cb-denied" {
			denied = call.Body["text"] == "This chat is not allowed to use this bot."
		}
	}
	if !denied {
		t.Fatalf("a press in a chat that is not allowed: %+v", mock.callsOf("answerCallbackQuery"))
	}
	run.stop()

	// A token Telegram refuses, and no token at all, are said in the channel's status.
	refused := startTelegramRun(t, mock, telegramRunOptions{config: map[string]any{"bot_token": "1:wrong"}})
	waitForTelegram(t, "the refused token's status", func() bool { _, ok := refused.status("reauth_needed"); return ok })
	if st, _ := refused.status("reauth_needed"); strings.Contains(st.Detail, "1:wrong") {
		t.Fatalf("the status names the token: %q", st.Detail)
	}
	refused.stop()
	unset := startTelegramRun(t, mock, telegramRunOptions{config: map[string]any{"bot_token": ""}})
	waitForTelegram(t, "the missing token's status", func() bool { _, ok := unset.status("not_configured"); return ok })
	unset.stop()
}

// A job's message trigger names a chat as "tg:<chat>", and a forum topic as the Go runtime named
// it: "tg:<chat>_<thread>".
func TestJobTriggerMessageNamesTelegramChats(t *testing.T) {
	sentAt := time.Unix(1700000000, 0).UTC()
	msg := jobTriggerMessage("telegram", "tg", "tg", InboundEvent{
		ChatID: "-100123/77", MessageID: "24", SenderID: "6", SenderName: "Bob", SenderUsername: "bob", Text: "  deploy now  ",
	}, sentAt)
	if msg.Channel != "telegram" || msg.MessageID != "24" || msg.SenderID != "tg:6" || msg.SenderName != "Bob" || msg.Text != "deploy now" || !msg.SentAt.Equal(sentAt) {
		t.Fatalf("message = %+v", msg)
	}
	if got := strings.Join(msg.ChatIDs, " "); got != "tg:-100123/77 tg:-100123 tg:-100123_77" {
		t.Fatalf("ChatIDs = %q", got)
	}
	plain := jobTriggerMessage("telegram", "tg", "tg", InboundEvent{ChatID: "5", SenderID: "5", SenderUsername: "ann"}, sentAt)
	if got := strings.Join(plain.ChatIDs, " "); got != "tg:5" || plain.SenderName != "ann" {
		t.Fatalf("private chat = %+v", plain)
	}
}

// A long poll asks for longer than the host's own limit on a request: timeoutMs is then the
// limit. A request that names none keeps the host's.
func TestJSHostFetchTimeoutLongerThanTheClients(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(400 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "late answer")
	}))
	defer srv.Close()

	plugin, _ := writeTestPlugin(t, transportManifest, map[string]string{"channel.js": `
export default {
  async run() {},
  async sendText() { return {}; },
  async poll(host, req) {
    try {
      const res = await host.fetch(req.url, req.timeoutMs ? { timeoutMs: req.timeoutMs } : {});
      return { text: res.text };
    } catch (err) {
      return { error: String(err && err.message || err) };
    }
  },
};
`})
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:       plugin,
		Config:       map[string]any{},
		FileCacheDir: t.TempDir(),
		HTTPClient:   &http.Client{Timeout: 150 * time.Millisecond},
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	defer host.Close()

	poll := func(timeoutMs int) (text, failure string) {
		t.Helper()
		var out struct {
			Text  string `json:"text"`
			Error string `json:"error"`
		}
		if err := host.CallHook(context.Background(), "poll", map[string]any{"url": srv.URL, "timeoutMs": timeoutMs}, &out); err != nil {
			t.Fatalf("poll: %v", err)
		}
		return out.Text, out.Error
	}
	if text, failure := poll(5000); text != "late answer" {
		t.Fatalf("a request that asked for 5s got %q (%s), want the answer that takes 400ms", text, failure)
	}
	if text, failure := poll(0); failure == "" {
		t.Fatalf("a request that asked for no time outlived the host's 150ms limit: %q", text)
	}
	if text, failure := poll(100); failure == "" {
		t.Fatalf("a request that asked for 100ms got %q", text)
	}
}
