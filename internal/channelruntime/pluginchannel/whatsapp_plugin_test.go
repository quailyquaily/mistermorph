package pluginchannel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/contactsruntime"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// The built-in channel-whatsapp plugin against a stand-in for the WhatsApp Agent Platform v1.
// Nothing here leaves this machine.

const waToken = "wa-test-key-0123456789"

type waPoll struct {
	offset, limit, timeout, auth string
}

type waMedia struct {
	data []byte
	mime string
	// sha256 is what GET /media/{id} states; "" states the bytes' own digest, "-" states none.
	sha256 string
	// url is where the bytes are said to be; "" is the mock's own /download/{id}.
	url string
	// fileSize is the size stated; 0 states the bytes' own.
	fileSize int64
}

type waUpload struct {
	auth        string
	fields      map[string]string
	fileName    string
	contentType string
	data        []byte
}

type waDownload struct {
	id, auth string
}

// waMock is the agent platform: long-polled updates, media lookups and downloads, uploads, sends.
type waMock struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// batches are the bodies the next polls answer with, one each.
	batches []string
	// hold is how long a poll with nothing to say stays open before its 204.
	hold time.Duration
	// pollStatus and pollBody, when set, answer every poll.
	pollStatus int
	pollBody   string

	polls     []waPoll
	media     map[string]waMedia
	lookups   []string
	downloads []waDownload
	uploads   []waUpload
	messages  []map[string]any
	nextID    int
	wake      chan struct{}
	closed    chan struct{}
}

func newWAMock(t *testing.T) *waMock {
	t.Helper()
	m := &waMock{t: t, hold: 3 * time.Second, media: map[string]waMedia{}, wake: make(chan struct{}, 64), closed: make(chan struct{})}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(func() {
		close(m.closed)
		m.srv.Close()
	})
	return m
}

func (m *waMock) base() string { return m.srv.URL + "/agent/v1" }

func (m *waMock) fail(w http.ResponseWriter, status, code int, message, details string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
		"message": message, "code": code, "error_data": map[string]any{"details": details}, "fbtrace_id": "trace-1",
	}})
}

func (m *waMock) serve(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	path := strings.TrimPrefix(r.URL.Path, "/agent/v1")
	if path == r.URL.Path {
		http.NotFound(w, r)
		return
	}
	if auth != "Bearer "+waToken {
		m.mu.Lock()
		if path == "/updates" {
			m.polls = append(m.polls, waPoll{auth: auth})
		}
		m.mu.Unlock()
		m.fail(w, http.StatusUnauthorized, 190, "Invalid OAuth access token", "")
		return
	}
	switch {
	case r.Method == http.MethodGet && path == "/updates":
		m.serveUpdates(w, r, auth)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/media/"):
		id := strings.TrimPrefix(path, "/media/")
		m.mu.Lock()
		item, ok := m.media[id]
		m.lookups = append(m.lookups, id)
		m.mu.Unlock()
		if !ok {
			m.fail(w, http.StatusNotFound, 100, "Unknown media", "")
			return
		}
		info := map[string]any{"id": id, "mime_type": item.mime, "file_size": int64(len(item.data)), "url": m.base() + "/download/" + id}
		if item.fileSize > 0 {
			info["file_size"] = item.fileSize
		}
		if item.url != "" {
			info["url"] = item.url
		}
		switch item.sha256 {
		case "":
			info["sha256"] = waHexDigest(item.data)
		case "-":
		default:
			info["sha256"] = item.sha256
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(info)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/download/"):
		id := strings.TrimPrefix(path, "/download/")
		m.mu.Lock()
		item := m.media[id]
		m.downloads = append(m.downloads, waDownload{id: id, auth: auth})
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(item.data)
	case r.Method == http.MethodPost && path == "/media":
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			m.fail(w, http.StatusBadRequest, 100, "Bad form", err.Error())
			return
		}
		upload := waUpload{auth: auth, fields: map[string]string{}}
		for key, values := range r.MultipartForm.Value {
			upload.fields[key] = strings.Join(values, ",")
		}
		if files := r.MultipartForm.File["file"]; len(files) == 1 {
			upload.fileName = files[0].Filename
			upload.contentType = files[0].Header.Get("Content-Type")
			if f, err := files[0].Open(); err == nil {
				upload.data, _ = io.ReadAll(f)
				_ = f.Close()
			}
		}
		m.mu.Lock()
		m.nextID++
		id := fmt.Sprintf("up-%d", m.nextID)
		m.uploads = append(m.uploads, upload)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id})
	case r.Method == http.MethodPost && path == "/messages":
		raw, _ := io.ReadAll(r.Body)
		body := map[string]any{}
		_ = json.Unmarshal(raw, &body)
		body["_content_type"] = r.Header.Get("Content-Type")
		m.mu.Lock()
		m.nextID++
		id := fmt.Sprintf("wamid.out.%d", m.nextID)
		m.messages = append(m.messages, body)
		m.mu.Unlock()
		if strings.Contains(string(raw), "REJECT-131016") {
			m.fail(w, http.StatusServiceUnavailable, 131016, "Service unavailable", "The message was not accepted for delivery")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"messaging_product": "whatsapp", "messages": []any{map[string]any{"id": id}}})
	default:
		http.NotFound(w, r)
	}
}

func (m *waMock) serveUpdates(w http.ResponseWriter, r *http.Request, auth string) {
	q := r.URL.Query()
	m.mu.Lock()
	m.polls = append(m.polls, waPoll{offset: q.Get("offset"), limit: q.Get("limit"), timeout: q.Get("timeout"), auth: auth})
	status, body, hold := m.pollStatus, m.pollBody, m.hold
	m.mu.Unlock()
	if status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
		return
	}
	deadline := time.NewTimer(hold)
	defer deadline.Stop()
	for {
		m.mu.Lock()
		if len(m.batches) > 0 {
			batch := m.batches[0]
			m.batches = m.batches[1:]
			m.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, batch)
			return
		}
		m.mu.Unlock()
		select {
		case <-m.wake:
		case <-deadline.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		case <-m.closed:
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
}

// push has the next poll answer with these messages and move the offset on.
func (m *waMock) push(nextOffset int, messages ...map[string]any) {
	body, _ := json.Marshal(map[string]any{
		"object": "whatsapp_agent_account",
		"entry": []any{map[string]any{
			"id": "agent-77",
			"changes": []any{map[string]any{"field": "messages", "value": map[string]any{
				"messaging_product": "whatsapp",
				"contacts":          []any{map[string]any{"wa_id": "user:509", "profile": map[string]any{"name": "Ada"}}},
				"messages":          messages,
			}}},
		}},
		"next_offset": nextOffset,
	})
	m.mu.Lock()
	m.batches = append(m.batches, string(body))
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *waMock) sent() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]map[string]any(nil), m.messages...)
}

// sentTexts are the bodies of the text messages sent to a user, in order.
func (m *waMock) sentTexts(to string) []string {
	var out []string
	for _, msg := range m.sent() {
		if msg["to"] != to || msg["type"] != "text" {
			continue
		}
		text, _ := msg["text"].(map[string]any)
		body, _ := text["body"].(string)
		out = append(out, body)
	}
	return out
}

func waHexDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func waBase64Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func waMessage(id, kind string, at time.Time, more map[string]any) map[string]any {
	msg := map[string]any{"from": "user:509", "id": id, "timestamp": fmt.Sprint(at.Unix()), "type": kind}
	for key, value := range more {
		msg[key] = value
	}
	return msg
}

func waText(id, text string, at time.Time) map[string]any {
	return waMessage(id, "text", at, map[string]any{"text": map[string]any{"body": text}})
}

func waPluginRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-whatsapp"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

type waRun struct {
	t        *testing.T
	mock     *waMock
	cacheDir string
	stateDir string
	dataDir  string
	paths    runtimepaths.Paths
	logs     *syncBuffer
	ctx      context.Context
	stop     func()

	mu       sync.Mutex
	prompts  []string
	heard    []llm.TranscriptionRequest
	statuses []StatusReport
}

type waRunOptions struct {
	// dataDir and stateDir carry a first run's state into a second; empty makes new ones.
	dataDir, stateDir string
	transcript        string
	config            map[string]any
}

// startWhatsApp runs the built-in plugin against the mock, with a model that does what the
// message says ("send a photo", "send a file", "send a voice") and answers anything else at once.
func startWhatsApp(t *testing.T, mock *waMock, opts waRunOptions) *waRun {
	t.Helper()
	root := waPluginRoot(t)
	if report := plugins.Validate(root); !report.OK() {
		t.Fatalf("plugins.Validate(channel-whatsapp): %v", report.Problems)
	}
	run := &waRun{t: t, mock: mock, cacheDir: t.TempDir(), stateDir: opts.stateDir, dataDir: opts.dataDir, logs: &syncBuffer{}}
	if run.stateDir == "" {
		run.stateDir = t.TempDir()
	}
	if run.dataDir == "" {
		run.dataDir = t.TempDir()
	}
	plugin, err := plugins.Load(root, plugins.LoadOptions{DataDir: run.dataDir})
	if err != nil {
		t.Fatalf("plugins.Load: %v", err)
	}
	for name, content := range map[string]string{"pic.png": "PNG_BYTES_OF_THE_AGENT", "report.zip": "ZIP_BYTES_OF_THE_AGENT", "note.ogg": "OGG_BYTES_OF_THE_AGENT"} {
		if err := os.WriteFile(filepath.Join(run.cacheDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run.paths = runtimepaths.FromReader(mapReader{"file_state_dir": run.stateDir, "file_cache_dir": run.cacheDir})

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
		run.mu.Lock()
		run.prompts = append(run.prompts, all.String())
		run.mu.Unlock()
		final := func(text string) (llm.Result, error) {
			out, _ := json.Marshal(map[string]any{"type": "final", "output": text})
			return llm.Result{Text: string(out)}, nil
		}
		call := func(name string, args map[string]any) (llm.Result, error) {
			return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-" + name, Name: name, Arguments: args}}}, nil
		}
		switch {
		case toolResult != "":
			return final("done: " + strings.TrimSpace(toolResult))
		case strings.Contains(userText, "send a photo"):
			return call("send_photo", map[string]any{"path": filepath.Join(run.cacheDir, "pic.png"), "caption": "Here it is"})
		case strings.Contains(userText, "send a file"):
			return call("send_file", map[string]any{"path": filepath.Join(run.cacheDir, "report.zip")})
		case strings.Contains(userText, "send a voice"):
			return call("send_voice", map[string]any{"path": filepath.Join(run.cacheDir, "note.ogg")})
		}
		return final("whatsapp reply ok")
	})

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
		Registry: func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: run.paths,
	}}

	config := map[string]any{"api_token": waToken, "base_url": mock.base() + "/"}
	for key, value := range opts.config {
		config[key] = value
	}
	ctx, cancel := context.WithCancel(context.Background())
	run.ctx = ctx
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin: plugin, Config: config, RedactSecrets: []string{waToken}, FileCacheDir: run.cacheDir,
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
				if err != nil {
					t.Errorf("Run returned %v", err)
				}
			case <-time.After(20 * time.Second):
				t.Error("the channel did not stop")
			}
		})
	}
	t.Cleanup(run.stop)
	return run
}

func (r *waRun) wait(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.mock.mu.Lock()
	polls, messages := len(r.mock.polls), len(r.mock.messages)
	r.mock.mu.Unlock()
	r.t.Fatalf("timed out waiting for %s (polls %d, messages %d)\nlogs:\n%s", what, polls, messages, r.logs.String())
}

func (r *waRun) status() StatusReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.statuses) == 0 {
		return StatusReport{}
	}
	return r.statuses[len(r.statuses)-1]
}

// prompt is the last prompt the model was given that holds containing, or "".
func (r *waRun) prompt(containing string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.prompts) - 1; i >= 0; i-- {
		if strings.Contains(r.prompts[i], containing) {
			return r.prompts[i]
		}
	}
	return ""
}

// The module long-polls GET /updates from the offset it keeps in the plugin's storage. History
// older than a day when the channel starts only moves the offset on, an empty poll is polled
// again from the same offset, and a restart goes on from where the last run stopped.
func TestWhatsAppPluginPollsUpdatesWithReplayWindow(t *testing.T) {
	mock := newWAMock(t)
	mock.hold = 300 * time.Millisecond
	now := time.Now()
	mock.push(41,
		waText("wamid.stale", "stale hello from last week", now.Add(-25*time.Hour)),
		waText("wamid.fresh", "fresh hello", now.Add(-time.Minute)),
		waMessage("wamid.react", "reaction", now, map[string]any{"reaction": map[string]any{"message_id": "wamid.out.0", "emoji": "👍"}}),
		waMessage("wamid.place", "location", now, map[string]any{"location": map[string]any{"latitude": 1, "longitude": 2}}),
	)
	run := startWhatsApp(t, mock, waRunOptions{})

	run.wait("the reply and the notice about the unreadable message", func() bool { return len(mock.sentTexts("user:509")) >= 2 })
	texts := mock.sentTexts("user:509")
	if len(texts) != 2 || !slicesContain(texts, "whatsapp reply ok") || !slicesContain(texts, "I can't read this kind of message here.") {
		t.Fatalf("texts sent = %q", texts)
	}
	for _, msg := range mock.sent() {
		if msg["messaging_product"] != "whatsapp" || msg["_content_type"] != "application/json" {
			t.Fatalf("message = %v", msg)
		}
	}
	if run.prompt("fresh hello") == "" {
		t.Fatal("the model never saw the fresh message")
	}
	if stale := run.prompt("stale hello"); stale != "" {
		t.Fatalf("a message older than the replay window reached the model:\n%s", stale)
	}

	// The first poll reads all retained history; the ones after it start where it ended, and an
	// empty one (204) leaves the offset as it was.
	run.wait("two more polls from the new offset", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return len(mock.polls) >= 3 && mock.polls[1].offset == "41" && mock.polls[2].offset == "41"
	})
	mock.mu.Lock()
	first := mock.polls[0]
	mock.mu.Unlock()
	if first.offset != "0" || first.limit != "100" || first.timeout != "25" || first.auth != "Bearer "+waToken {
		t.Fatalf("first poll = %+v", first)
	}
	if st := run.status(); st.State != "online" || st.Account != "agent-77" {
		t.Fatalf("status = %+v, want online as agent-77", st)
	}

	// The offset, the agent, the sender's profile name and the peer are in the plugin's storage.
	state, err := os.ReadFile(filepath.Join(run.dataDir, "channel_state.json"))
	if err != nil {
		t.Fatalf("channel_state.json: %v", err)
	}
	for _, want := range []string{`"updates_offset":\s*41`, `"agent_id":\s*"agent-77"`, `"509":\s*"Ada"`, `"peers":\s*\[\s*"509"\s*\]`, `"token_fingerprint"`} {
		if !regexp.MustCompile(want).Match(state) {
			t.Fatalf("channel_state.json lacks %s:\n%s", want, state)
		}
	}
	if bytes.Contains(state, []byte(waToken)) {
		t.Fatalf("channel_state.json holds the API key:\n%s", state)
	}

	// The sender is a contact, as the Go runtime recorded it.
	contact, ok, err := contacts.NewService(contacts.NewStoreInStateDir(run.paths.StateDir, run.paths.ContactsDir)).GetContact(context.Background(), "whatsapp_user:509")
	if err != nil || !ok || contact.Channel != "whatsapp" || contact.WhatsAppUserID != "509" || contact.ContactNickname != "Ada" {
		t.Fatalf("contact = %+v, %v, %v", contact, ok, err)
	}

	// A second run of the same plugin polls from the stored offset, and answers nothing again.
	run.stop()
	mock.mu.Lock()
	mock.polls, mock.messages = nil, nil
	mock.mu.Unlock()
	again := startWhatsApp(t, mock, waRunOptions{dataDir: run.dataDir, stateDir: run.stateDir})
	again.wait("the first poll after the restart", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return len(mock.polls) >= 1
	})
	mock.mu.Lock()
	restarted := mock.polls[0]
	mock.mu.Unlock()
	if restarted.offset != "41" {
		t.Fatalf("first poll after a restart = %+v, want offset 41", restarted)
	}
	again.wait("online after the restart", func() bool { return again.status().State == "online" })
	if st := again.status(); st.Account != "agent-77" {
		t.Fatalf("status after the restart = %+v, want the stored account", st)
	}
	if sent := mock.sent(); len(sent) != 0 {
		t.Fatalf("the restart sent %v", sent)
	}

	// Another API key is another agent: its history is read from the start.
	again.stop()
	mock.mu.Lock()
	mock.polls = nil
	mock.pollStatus, mock.pollBody = http.StatusUnauthorized, `{"error":{"message":"Invalid OAuth access token","code":190}}`
	mock.mu.Unlock()
	other := startWhatsApp(t, mock, waRunOptions{dataDir: run.dataDir, stateDir: run.stateDir, config: map[string]any{"api_token": "another-agents-key"}})
	other.wait("a poll with the other key", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return len(mock.polls) >= 1
	})
	state, _ = os.ReadFile(filepath.Join(run.dataDir, "channel_state.json"))
	if !regexp.MustCompile(`"updates_offset":\s*0\b`).Match(state) || regexp.MustCompile(`"agent_id":\s*"agent-77"`).Match(state) {
		t.Fatalf("the first agent's offset and account were kept for another key:\n%s", state)
	}
}

func slicesContain(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// An image, a voice note and a document come in as media the runtime fetches: the image is
// given to the model, the voice note is transcribed, the document is named with its path.
func TestWhatsAppPluginInboundMediaAndVoiceTranscription(t *testing.T) {
	mock := newWAMock(t)
	image, voice, document := []byte("JPEG_BYTES_FROM_THE_USER"), []byte("OGG_OPUS_BYTES_FROM_THE_USER"), []byte("%PDF-1.7 bytes from the user")
	mock.media["img-1"] = waMedia{data: image, mime: "image/jpeg"}
	mock.media["voice-1"] = waMedia{data: voice, mime: "audio/ogg; codecs=opus"}
	mock.media["doc-1"] = waMedia{data: document, mime: "application/pdf", sha256: "-"}
	run := startWhatsApp(t, mock, waRunOptions{transcript: "remember to buy milk"})
	now := time.Now()

	// One at a time: a message that arrives while a run works steers that run.
	replies := 0
	deliver := func(what string, msg map[string]any) {
		t.Helper()
		mock.push(10+replies, msg)
		replies++
		run.wait("the reply to "+what, func() bool { return len(mock.sentTexts("user:509")) >= replies })
	}
	deliver("the image", waMessage("wamid.img", "image", now, map[string]any{
		"image": map[string]any{"id": "img-1", "mime_type": "image/jpeg", "sha256": waBase64Digest(image), "caption": "look at this picture"},
	}))
	deliver("the voice note", waMessage("wamid.voice", "audio", now, map[string]any{
		"audio": map[string]any{"id": "voice-1", "mime_type": "audio/ogg; codecs=opus", "sha256": waBase64Digest(voice), "voice": true},
	}))
	deliver("the document", waMessage("wamid.doc", "document", now, map[string]any{
		"document": map[string]any{"id": "doc-1", "mime_type": "application/pdf", "sha256": waBase64Digest(document), "filename": "report.pdf", "caption": "the quarterly report"},
	}))

	mock.mu.Lock()
	lookups, downloads := append([]string(nil), mock.lookups...), append([]waDownload(nil), mock.downloads...)
	mock.mu.Unlock()
	if strings.Join(lookups, ",") != "img-1,voice-1,doc-1" || len(downloads) != 3 {
		t.Fatalf("lookups = %v, downloads = %+v", lookups, downloads)
	}
	for _, download := range downloads {
		if download.auth != "Bearer "+waToken {
			t.Fatalf("download of %s had Authorization %q", download.id, download.auth)
		}
	}

	// The files are in the channel's part of the file cache, byte for byte.
	cached := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(run.cacheDir, "whatsapp"))
	if err != nil {
		t.Fatalf("file cache: %v", err)
	}
	for _, entry := range entries {
		data, _ := os.ReadFile(filepath.Join(run.cacheDir, "whatsapp", entry.Name()))
		cached[string(data)] = true
	}
	if len(entries) != 3 || !cached[string(image)] || !cached[string(voice)] || !cached[string(document)] {
		t.Fatalf("file cache holds %d files, want the three that were sent", len(entries))
	}

	if run.prompt("look at this picture") == "" {
		t.Fatal("the image's caption never reached the model")
	}
	// kind "voice": saved as a file and transcribed, so a voice note without text is answered.
	voicePrompt := run.prompt("remember to buy milk")
	if voicePrompt == "" || !strings.Contains(voicePrompt, "[attached file: voice.ogg") {
		t.Fatalf("the voice note's transcript and file did not reach the model:\n%s", run.logs.String())
	}
	run.mu.Lock()
	heard := append([]llm.TranscriptionRequest(nil), run.heard...)
	run.mu.Unlock()
	if len(heard) != 1 {
		t.Fatalf("transcription was asked %d times, want once (the voice note only)", len(heard))
	}
	if logs := run.logs.String(); strings.Contains(logs, waToken) {
		t.Fatalf("the logs show the API key:\n%s", logs)
	}
	docPrompt := run.prompt("the quarterly report")
	if docPrompt == "" || !strings.Contains(docPrompt, "[attached file: report.pdf") {
		t.Fatalf("the document was not named to the model:\n%s", docPrompt)
	}
}

// waTransport answers for WhatsApp's own media hosts, which no test may reach, and records every
// host a request went to and whether it carried the API key.
type waTransport struct {
	mu       sync.Mutex
	official []byte
	requests []string
}

func (tr *waTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	tr.mu.Lock()
	tr.requests = append(tr.requests, fmt.Sprintf("%s auth=%v", req.URL.Host, req.Header.Get("Authorization") != ""))
	tr.mu.Unlock()
	if host == "127.0.0.1" {
		return http.DefaultTransport.RoundTrip(req)
	}
	if req.URL.Scheme == "https" && (host == "lookaside.fbsbx.com" || host == "mmg.whatsapp.net") {
		return &http.Response{
			StatusCode: http.StatusOK, Status: "200 OK", Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
			Header: http.Header{"Content-Type": []string{"image/jpeg"}}, Body: io.NopCloser(bytes.NewReader(tr.official)), Request: req,
		}, nil
	}
	return nil, fmt.Errorf("the test reached %s, which it must not", req.URL.Host)
}

func (tr *waTransport) outside() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []string
	for _, request := range tr.requests {
		if !strings.HasPrefix(request, "127.0.0.1:") {
			out = append(out, request)
		}
	}
	return out
}

// fetchMedia looks a media id up, checks where its bytes are and how many there may be, and has
// the host verify their SHA-256. The API key goes to the API's own host and to WhatsApp's media
// hosts, and to no other, whatever the lookup answers.
func TestWhatsAppPluginFetchMediaVerifiesDigestAndHost(t *testing.T) {
	mock := newWAMock(t)
	elsewhere := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere++
		_, _ = io.WriteString(w, "BYTES_FROM_ELSEWHERE")
	}))
	defer other.Close()
	otherHost := strings.TrimPrefix(other.URL, "http://")

	good := []byte("GOOD_IMAGE_BYTES")
	transport := &waTransport{official: good}
	plugin, err := plugins.Load(waPluginRoot(t), plugins.LoadOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := t.TempDir()
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:        plugin,
		Config:        map[string]any{"api_token": waToken, "base_url": mock.base()},
		RedactSecrets: []string{waToken},
		FileCacheDir:  cacheDir,
		HTTPClient:    &http.Client{Transport: transport, Timeout: 10 * time.Second},
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	defer host.Close()

	cachedFiles := func() int {
		entries, _ := os.ReadDir(filepath.Join(cacheDir, "whatsapp"))
		return len(entries)
	}
	big := bytes.Repeat([]byte("s"), 600<<10)
	mock.media["ok"] = waMedia{data: good, mime: "image/jpeg"}
	mock.media["carried-only"] = waMedia{data: good, mime: "image/jpeg", sha256: "-"}
	mock.media["official"] = waMedia{data: good, mime: "image/jpeg", url: "https://lookaside.fbsbx.com/whatsapp_business/attachments/?mid=1"}
	mock.media["official-net"] = waMedia{data: good, mime: "image/jpeg", url: "https://mmg.whatsapp.net/v/t62/file.enc"}
	mock.media["tampered"] = waMedia{data: good, mime: "image/jpeg", sha256: waHexDigest([]byte("OTHER_BYTES"))}
	mock.media["elsewhere"] = waMedia{data: good, mime: "image/jpeg", url: other.URL + "/file.jpg"}
	mock.media["lookalike"] = waMedia{data: good, mime: "image/jpeg", url: "https://whatsapp.com.evil.test/file.jpg"}
	mock.media["userinfo"] = waMedia{data: good, mime: "image/jpeg", url: "https://lookaside.fbsbx.com@" + otherHost + "/file.jpg"}
	mock.media["plain-http"] = waMedia{data: good, mime: "image/jpeg", url: "http://lookaside.fbsbx.com/file.jpg"}
	mock.media["big-image"] = waMedia{data: good, mime: "image/jpeg", fileSize: 6 << 20}
	mock.media["big-sticker"] = waMedia{data: big, mime: "image/webp", fileSize: 1024}

	item := func(id, kind string, more map[string]any) MediaItem {
		meta := map[string]any{"type": kind}
		for key, value := range more {
			meta[key] = value
		}
		return MediaItem{ID: id, Kind: "image", Name: id + ".jpg", MIMEType: "image/jpeg", Meta: meta}
	}
	carried := map[string]any{"sha256": waBase64Digest(good)}

	for _, tc := range []struct {
		name string
		item MediaItem
		// wantErr is part of the error; "" means the file is fetched.
		wantErr string
		// downloads is how many more times the API's own host hands bytes out.
		downloads int
	}{
		{name: "digest stated by the API and carried by the message", item: item("ok", "image", carried), downloads: 1},
		{name: "digest carried by the message only", item: item("carried-only", "image", carried), downloads: 1},
		{name: "WhatsApp's media host", item: item("official", "image", carried)},
		{name: "WhatsApp's other media host", item: item("official-net", "image", nil)},
		{name: "bytes that are not what the API stated", item: item("tampered", "image", nil), wantErr: "sha256 mismatch", downloads: 1},
		{name: "bytes that are not what the message carried", item: item("carried-only", "image", map[string]any{"sha256": waBase64Digest([]byte("OTHER_BYTES"))}), wantErr: "sha256 mismatch", downloads: 1},
		{name: "two digests that disagree", item: item("ok", "image", map[string]any{"sha256": waBase64Digest([]byte("OTHER_BYTES"))}), wantErr: "digest does not match"},
		{name: "a digest that is not one", item: item("ok", "image", map[string]any{"sha256": "not-a-digest"}), wantErr: "not a SHA-256"},
		{name: "a host that is not WhatsApp's", item: item("elsewhere", "image", carried), wantErr: "not on a WhatsApp host"},
		{name: "a host that only starts like WhatsApp's", item: item("lookalike", "image", carried), wantErr: "not on a WhatsApp host"},
		{name: "WhatsApp's host as a user name", item: item("userinfo", "image", carried), wantErr: "not on a WhatsApp host"},
		{name: "WhatsApp's host without TLS", item: item("plain-http", "image", carried), wantErr: "not on a WhatsApp host"},
		{name: "an image over 5 MB", item: item("big-image", "image", nil), wantErr: "over 5242880"},
		{name: "a sticker over 500 KB that understates its size", item: item("big-sticker", "sticker", nil), wantErr: "exceeds 512000 bytes", downloads: 1},
		{name: "an id that is a path", item: item("../updates", "image", nil), wantErr: "media id is invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock.mu.Lock()
			downloadsBefore := len(mock.downloads)
			mock.mu.Unlock()
			filesBefore, outsideBefore := cachedFiles(), len(transport.outside())

			var got DownloadedMedia
			err := host.CallHook(context.Background(), "fetchMedia", tc.item, &got)

			mock.mu.Lock()
			downloads := len(mock.downloads) - downloadsBefore
			mock.mu.Unlock()
			if downloads != tc.downloads {
				t.Fatalf("the API's host handed bytes out %d times, want %d (err %v)", downloads, tc.downloads, err)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one about %q", err, tc.wantErr)
				}
				if strings.Contains(err.Error(), waToken) {
					t.Fatalf("the error shows the API key: %v", err)
				}
				if cachedFiles() != filesBefore {
					t.Fatalf("a refused file was kept: %d files, had %d", cachedFiles(), filesBefore)
				}
				if outside := transport.outside(); len(outside) != outsideBefore {
					t.Fatalf("a refused download reached %v", outside[outsideBefore:])
				}
				return
			}
			if err != nil {
				t.Fatalf("fetchMedia: %v", err)
			}
			data, readErr := os.ReadFile(got.Path)
			if readErr != nil || !bytes.Equal(data, good) || got.SHA256 != waHexDigest(good) || got.MIMEType != "image/jpeg" {
				t.Fatalf("fetched = %+v (%q, %v)", got, data, readErr)
			}
			if !strings.HasPrefix(got.Path, filepath.Join(cacheDir, "whatsapp")+string(filepath.Separator)) {
				t.Fatalf("the file is outside the channel's file cache: %s", got.Path)
			}
		})
	}

	if elsewhere != 0 {
		t.Fatalf("the host that is not WhatsApp's was asked %d times", elsewhere)
	}
	// Outside the API's own host, only WhatsApp's media hosts were asked, with the key.
	if got := strings.Join(transport.outside(), "; "); got != "lookaside.fbsbx.com auth=true; mmg.whatsapp.net auth=true" {
		t.Fatalf("requests outside the API's host = %q", got)
	}
}

// send_photo uploads the file and sends it as an image, send_file as a document, send_voice as
// audio: each is a multipart POST /media, then a message that names the uploaded id.
func TestWhatsAppPluginSendPhotoFileAndVoice(t *testing.T) {
	mock := newWAMock(t)
	run := startWhatsApp(t, mock, waRunOptions{})
	now := time.Now()

	mediaMessages := func() []map[string]any {
		var out []map[string]any
		for _, msg := range mock.sent() {
			if msg["type"] != "text" {
				out = append(out, msg)
			}
		}
		return out
	}
	ask := func(n int, text string) (waUpload, map[string]any) {
		t.Helper()
		mock.push(20+n, waText(fmt.Sprintf("wamid.ask.%d", n), text, now))
		run.wait("the answer to "+text, func() bool { return len(mediaMessages()) >= n && len(mock.sentTexts("user:509")) >= n })
		mock.mu.Lock()
		defer mock.mu.Unlock()
		if len(mock.uploads) != n {
			t.Fatalf("%d uploads after %q, want %d", len(mock.uploads), text, n)
		}
		return mock.uploads[n-1], nil
	}

	upload, _ := ask(1, "send a photo please")
	if upload.auth != "Bearer "+waToken || upload.fields["messaging_product"] != "whatsapp" || upload.fields["type"] != "image/png" ||
		upload.fileName != "pic.png" || upload.contentType != "image/png" || string(upload.data) != "PNG_BYTES_OF_THE_AGENT" {
		t.Fatalf("photo upload = %+v", upload)
	}
	photo := mediaMessages()[0]
	image, _ := photo["image"].(map[string]any)
	if photo["to"] != "user:509" || photo["type"] != "image" || image["id"] != "up-1" || image["caption"] != "Here it is" {
		t.Fatalf("photo message = %v", photo)
	}

	upload, _ = ask(2, "send a file please")
	// A type the platform does not take for a document goes as application/octet-stream.
	if upload.fields["type"] != "application/octet-stream" || upload.contentType != "application/octet-stream" || upload.fileName != "report.zip" || string(upload.data) != "ZIP_BYTES_OF_THE_AGENT" {
		t.Fatalf("file upload = %+v", upload)
	}
	file := mediaMessages()[1]
	doc, _ := file["document"].(map[string]any)
	if file["type"] != "document" || doc["filename"] != "report.zip" || !strings.HasPrefix(fmt.Sprint(doc["id"]), "up-") {
		t.Fatalf("file message = %v", file)
	}

	upload, _ = ask(3, "send a voice please")
	if upload.fields["type"] != "audio/ogg" || upload.fileName != "note.ogg" || string(upload.data) != "OGG_BYTES_OF_THE_AGENT" {
		t.Fatalf("voice upload = %+v", upload)
	}
	voice := mediaMessages()[2]
	audio, _ := voice["audio"].(map[string]any)
	if voice["type"] != "audio" || !strings.HasPrefix(fmt.Sprint(audio["id"]), "up-") || audio["caption"] != nil {
		t.Fatalf("voice message = %v", voice)
	}
	if texts := mock.sentTexts("user:509"); len(texts) != 3 || !strings.HasPrefix(texts[0], "done:") {
		t.Fatalf("replies = %q", texts)
	}
}

// contacts_send reaches a WhatsApp contact through the running plugin: one the channel recorded,
// one written as the Go runtime wrote it, and a chat id. A send WhatsApp does not accept for
// delivery (131016) is tried again and then fails where the caller sees it.
func TestWhatsAppPluginProactiveContactsSend(t *testing.T) {
	mock := newWAMock(t)
	run := startWhatsApp(t, mock, waRunOptions{})
	mock.push(31, waText("wamid.hi", "hello there", time.Now()))
	run.wait("the reply", func() bool { return len(mock.sentTexts("user:509")) >= 1 })

	sender, err := contactsruntime.NewRoutingSender(run.ctx, contactsruntime.SenderOptions{})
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
	if outcome, err := send("known", contacts.ShareDecision{ContactID: "whatsapp_user:509"}, "a note for Ada"); err != nil || !outcome.Accepted {
		t.Fatalf("send to whatsapp_user:509: %+v, %v", outcome, err)
	}
	// A contact as the Go runtime stored it, never seen by this run.
	if _, err := svc.UpsertContact(run.ctx, contacts.Contact{
		ContactID: "whatsapp_user:777", Kind: contacts.KindHuman, Channel: contacts.ChannelWhatsApp, WhatsAppUserID: "777",
		ContactNickname: "Grace", LastInteractionAt: &now,
	}, now); err != nil {
		t.Fatal(err)
	}
	if outcome, err := send("legacy", contacts.ShareDecision{ContactID: "whatsapp_user:777"}, "a note for Grace"); err != nil || !outcome.Accepted {
		t.Fatalf("send to whatsapp_user:777: %+v, %v", outcome, err)
	}
	// The chat id of the conversation.
	if outcome, err := send("chat", contacts.ShareDecision{ContactID: "whatsapp_user:509", ChatID: "whatsapp:509"}, "by chat id"); err != nil || !outcome.Accepted {
		t.Fatalf("send to chat whatsapp:509: %+v, %v", outcome, err)
	}
	if texts := mock.sentTexts("user:509"); len(texts) != 3 || texts[1] != "a note for Ada" || texts[2] != "by chat id" {
		t.Fatalf("texts to 509 = %q", texts)
	}
	if texts := mock.sentTexts("user:777"); len(texts) != 1 || texts[0] != "a note for Grace" {
		t.Fatalf("texts to 777 = %q", texts)
	}

	// A text over 4096 characters goes as two messages.
	long := strings.Repeat("word ", 1000)
	if outcome, err := send("long", contacts.ShareDecision{ContactID: "whatsapp_user:777"}, long); err != nil || !outcome.Accepted {
		t.Fatalf("long send: %+v, %v", outcome, err)
	}
	parts := mock.sentTexts("user:777")[1:]
	if len(parts) != 2 || len([]rune(parts[0])) > 4096 || strings.Join(strings.Fields(parts[0]+" "+parts[1]), " ") != strings.TrimSpace(long) {
		t.Fatalf("long text went as %d parts of %d and more characters", len(parts), len([]rune(parts[0])))
	}

	// A heartbeat notification goes to whoever has written to the agent.
	if err := livesend.Notify(run.ctx, "whatsapp", "heartbeat note"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if texts := mock.sentTexts("user:509"); texts[len(texts)-1] != "heartbeat note" {
		t.Fatalf("texts to 509 after the notification = %q", texts)
	}

	// 131016: tried three times, then the failure is the caller's to see.
	before := len(mock.sent())
	started := time.Now()
	outcome, err := send("rejected", contacts.ShareDecision{ContactID: "whatsapp_user:509"}, "REJECT-131016 please")
	failure := outcome.Error
	if err != nil {
		failure = err.Error()
	}
	if outcome.Accepted || !strings.Contains(failure, "131016") || strings.Contains(failure, waToken) {
		t.Fatalf("outcome = %+v, err = %v, want a failure that names 131016", outcome, err)
	}
	if attempts := len(mock.sent()) - before; attempts != 3 {
		t.Fatalf("the rejected send was tried %d times in %s, want 3", attempts, time.Since(started))
	}
	if st := run.status(); st.State != "online" {
		t.Fatalf("status after a rejected send = %+v", st)
	}
	if logs := run.logs.String(); strings.Contains(logs, waToken) {
		t.Fatalf("the logs show the API key:\n%s", logs)
	}
}

// A rejected API key and a poll another process replaced are states of the channel, not crashes:
// the module says which, and stops polling until the runtime calls it again.
func TestWhatsAppPluginPollFailures(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		wantState string
		wantWords string
	}{
		{name: "rejected key", status: http.StatusUnauthorized, body: `{"error":{"message":"Invalid OAuth access token","code":190}}`, wantState: "reauth_needed", wantWords: "API key"},
		{name: "forbidden key", status: http.StatusForbidden, body: `{"error":{"message":"Forbidden","code":10}}`, wantState: "reauth_needed", wantWords: "API key"},
		{name: "poll replaced", status: http.StatusConflict, body: `{"error":{"message":"Conflict","code":1752041,"error_data":{"details":"Replaced by a newer poll"}}}`, wantState: "disconnected", wantWords: "one poller per agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newWAMock(t)
			mock.pollStatus, mock.pollBody = tc.status, tc.body
			run := startWhatsApp(t, mock, waRunOptions{})
			run.wait("the "+tc.wantState+" status", func() bool { return run.status().State == tc.wantState })
			if st := run.status(); !strings.Contains(st.Detail, tc.wantWords) || strings.Contains(st.Detail, waToken) {
				t.Fatalf("status = %+v", st)
			}
			// It backs off: no second poll follows at once.
			time.Sleep(300 * time.Millisecond)
			mock.mu.Lock()
			polls := len(mock.polls)
			mock.mu.Unlock()
			if polls != 1 {
				t.Fatalf("%d polls after the failure, want 1", polls)
			}
			if st := run.status(); st.State != tc.wantState {
				t.Fatalf("the status moved on to %+v", st)
			}
			if sent := mock.sent(); len(sent) != 0 {
				t.Fatalf("sent %v", sent)
			}
		})
	}
}

func TestConfiguredOwnerSenderSeparators(t *testing.T) {
	cfg := map[string]any{"owner_user_ids": "509,\n510\n 511 , 512"}
	for _, id := range []string{"509", "510", "511", "512"} {
		if !isConfiguredOwnerSender(cfg, id) {
			t.Errorf("%s is not an owner of %q", id, cfg["owner_user_ids"])
		}
	}
	for _, id := range []string{"", "51", "5", "509,", "513"} {
		if isConfiguredOwnerSender(cfg, id) {
			t.Errorf("%q is an owner of %q", id, cfg["owner_user_ids"])
		}
	}
}
