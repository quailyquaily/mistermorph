package pluginchannel

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// The built-in channel-wechat plugin against a stand-in for WeChat's iLink API and CDN. Nothing
// here leaves this machine.

const (
	wxToken = "wx-test-token-0123456789"
	wxBotID = "bot-77@im.bot"
	wxUser  = "o9cq80@im.wechat"
)

type wxCall struct {
	path  string
	query url.Values
	auth  string
	head  http.Header
	body  map[string]any
	raw   []byte
}

// wxMock is the iLink API under /ilink/bot and the CDN under /cdn.
type wxMock struct {
	t   *testing.T
	srv *httptest.Server

	mu    sync.Mutex
	calls []wxCall
	// batches are the getupdates answers still to give, in order.
	batches []map[string]any
	// expired makes getupdates answer that the session ended.
	expired bool
	// downloads are the CDN files by their encrypted_query_param.
	downloads map[string][]byte
	// uploadFailures is how many uploads are still answered 500.
	uploadFailures int
	uploads        int
	// qrStatuses are the get_qrcode_status answers still to give, in order.
	qrStatuses []map[string]any
}

func newWXMock(t *testing.T) *wxMock {
	t.Helper()
	m := &wxMock{t: t, downloads: map[string][]byte{}}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *wxMock) cdn() string { return m.srv.URL + "/cdn" }

func (m *wxMock) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	call := wxCall{path: r.URL.Path, query: r.URL.Query(), auth: r.Header.Get("Authorization"), head: r.Header.Clone(), raw: raw}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		_ = json.Unmarshal(raw, &call.body)
	}
	m.mu.Lock()
	m.calls = append(m.calls, call)
	m.mu.Unlock()

	answer := func(body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	needsToken := strings.HasPrefix(r.URL.Path, "/ilink/bot/") && !strings.HasSuffix(r.URL.Path, "/get_bot_qrcode") && !strings.HasSuffix(r.URL.Path, "/get_qrcode_status")
	if needsToken && call.auth != "Bearer "+wxToken {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/ilink/bot/get_bot_qrcode":
		answer(map[string]any{"qrcode": "qr-ticket-abc", "qrcode_img_content": "https://liteapp.weixin.qq.com/q/abc"})
	case "/ilink/bot/get_qrcode_status":
		m.mu.Lock()
		var next map[string]any
		if len(m.qrStatuses) > 0 {
			next, m.qrStatuses = m.qrStatuses[0], m.qrStatuses[1:]
		}
		m.mu.Unlock()
		if next == nil {
			next = map[string]any{"status": "wait"}
		}
		answer(next)
	case "/ilink/bot/getupdates":
		m.serveUpdates(w, r, answer)
	case "/ilink/bot/sendmessage":
		if text := wxSentText(call.body); strings.Contains(text, "FAIL-SEND") {
			answer(map[string]any{"ret": -2, "errmsg": "rejected"})
			return
		}
		answer(map[string]any{"ret": 0})
	case "/ilink/bot/getconfig":
		answer(map[string]any{"ret": 0, "typing_ticket": "ticket-1"})
	case "/ilink/bot/sendtyping", "/ilink/bot/msg/notifystart", "/ilink/bot/msg/notifystop":
		answer(map[string]any{"ret": 0})
	case "/ilink/bot/getuploadurl":
		m.mu.Lock()
		m.uploads++
		n := m.uploads
		m.mu.Unlock()
		answer(map[string]any{"ret": 0, "upload_param": fmt.Sprintf("up param/%d", n)})
	case "/cdn/upload":
		m.mu.Lock()
		fail := m.uploadFailures > 0
		if fail {
			m.uploadFailures--
		}
		m.mu.Unlock()
		if fail {
			http.Error(w, "try again", http.StatusInternalServerError)
			return
		}
		param := "dl-" + r.URL.Query().Get("filekey")
		m.mu.Lock()
		m.downloads[param] = raw
		m.mu.Unlock()
		w.Header().Set("x-encrypted-param", param)
		w.WriteHeader(http.StatusOK)
	case "/cdn/download":
		m.mu.Lock()
		data, ok := m.downloads[r.URL.Query().Get("encrypted_query_param")]
		m.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	default:
		http.NotFound(w, r)
	}
}

// serveUpdates answers one long poll: the next batch when there is one, else nothing after a
// short hold, with the cursor left as it is.
func (m *wxMock) serveUpdates(w http.ResponseWriter, r *http.Request, answer func(map[string]any)) {
	deadline := time.Now().Add(300 * time.Millisecond)
	for {
		m.mu.Lock()
		if m.expired {
			m.mu.Unlock()
			answer(map[string]any{"ret": -14, "errmsg": "session timeout"})
			return
		}
		if len(m.batches) > 0 {
			batch := m.batches[0]
			m.batches = m.batches[1:]
			m.mu.Unlock()
			answer(batch)
			return
		}
		m.mu.Unlock()
		if time.Now().After(deadline) || r.Context().Err() != nil {
			answer(map[string]any{"ret": 0, "msgs": []any{}, "get_updates_buf": ""})
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// push queues one getupdates answer: the messages, and the cursor that follows them.
func (m *wxMock) push(buf string, msgs ...map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]any, 0, len(msgs))
	for _, msg := range msgs {
		list = append(list, msg)
	}
	m.batches = append(m.batches, map[string]any{"ret": 0, "msgs": list, "get_updates_buf": buf, "longpolling_timeout_ms": 2000})
}

func (m *wxMock) callsTo(path string) []wxCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []wxCall
	for _, call := range m.calls {
		if call.path == path {
			out = append(out, call)
		}
	}
	return out
}

// sent are the messages sendmessage was given, in order.
func (m *wxMock) sent() []map[string]any {
	var out []map[string]any
	for _, call := range m.callsTo("/ilink/bot/sendmessage") {
		msg, _ := call.body["msg"].(map[string]any)
		out = append(out, msg)
	}
	return out
}

func wxItem(msg map[string]any) map[string]any {
	items, _ := msg["item_list"].([]any)
	if len(items) != 1 {
		return nil
	}
	item, _ := items[0].(map[string]any)
	return item
}

func wxSentText(body map[string]any) string {
	msg, _ := body["msg"].(map[string]any)
	textItem, _ := wxItem(msg)["text_item"].(map[string]any)
	text, _ := textItem["text"].(string)
	return text
}

// sentTexts are the texts sent to a user, in order.
func (m *wxMock) sentTexts(to string) []string {
	var out []string
	for _, msg := range m.sent() {
		if msg["to_user_id"] != to {
			continue
		}
		if textItem, ok := wxItem(msg)["text_item"].(map[string]any); ok {
			out = append(out, fmt.Sprint(textItem["text"]))
		}
	}
	return out
}

// wxMessage is a user's message as getupdates gives one. Its id is past what a float64 holds.
func wxMessage(id json.Number, from, contextToken string, items ...map[string]any) map[string]any {
	list := make([]any, 0, len(items))
	for _, item := range items {
		list = append(list, item)
	}
	return map[string]any{
		"message_id": id, "from_user_id": from, "to_user_id": wxBotID, "message_type": 1, "message_state": 2,
		"create_time_ms": json.Number(fmt.Sprint(time.Now().UnixMilli())), "context_token": contextToken, "item_list": list,
	}
}

func wxTextItem(text string) map[string]any {
	return map[string]any{"type": 1, "text_item": map[string]any{"text": text}}
}

// wxSeal encrypts as the CDN's files are: AES-128-ECB with PKCS#7 padding.
func wxSeal(t *testing.T, plain, key []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	data := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	for i := 0; i < len(data); i += aes.BlockSize {
		block.Encrypt(data[i:i+aes.BlockSize], data[i:i+aes.BlockSize])
	}
	return data
}

func wxOpen(t *testing.T, sealed, key []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	if len(sealed) == 0 || len(sealed)%aes.BlockSize != 0 {
		t.Fatalf("ciphertext is %d bytes, not whole blocks", len(sealed))
	}
	out := make([]byte, len(sealed))
	for i := 0; i < len(out); i += aes.BlockSize {
		block.Decrypt(out[i:i+aes.BlockSize], sealed[i:i+aes.BlockSize])
	}
	pad := int(out[len(out)-1])
	if pad == 0 || pad > aes.BlockSize {
		t.Fatalf("bad padding %d", pad)
	}
	return out[:len(out)-pad]
}

func wxPluginRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-wechat"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

type wxRun struct {
	t        *testing.T
	mock     *wxMock
	cacheDir string
	stateDir string
	dataDir  string
	paths    runtimepaths.Paths
	logs     *syncBuffer
	ctx      context.Context
	stop     func()

	mu       sync.Mutex
	prompts  []string
	statuses []StatusReport
}

type wxRunOptions struct {
	// dataDir and stateDir carry a first run's state into a second; empty makes new ones.
	dataDir, stateDir string
	config            map[string]any
	beforeReply       func(context.Context, string)
}

// startWeChat runs the built-in plugin against the mock, with a model that does what the user's
// message asks for.
func startWeChat(t *testing.T, mock *wxMock, opts wxRunOptions) *wxRun {
	t.Helper()
	root := wxPluginRoot(t)
	if report := plugins.Validate(root); !report.OK() {
		t.Fatalf("plugins.Validate(channel-wechat): %v", report.Problems)
	}
	run := &wxRun{t: t, mock: mock, cacheDir: t.TempDir(), stateDir: opts.stateDir, dataDir: opts.dataDir, logs: &syncBuffer{}}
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
	for name, content := range map[string]string{"pic.png": "PNG_BYTES_OF_THE_AGENT", "report.zip": "ZIP_BYTES_OF_THE_AGENT_32_BYTES_!"} {
		if err := os.WriteFile(filepath.Join(run.cacheDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run.paths = runtimepaths.FromReader(mapReader{"file_state_dir": run.stateDir, "file_cache_dir": run.cacheDir})

	model := llmClientFunc(func(ctx context.Context, req llm.Request) (llm.Result, error) {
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
		if opts.beforeReply != nil {
			opts.beforeReply(ctx, userText)
		}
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
		}
		return final("wechat reply ok")
	})

	logger := slog.New(slog.NewTextHandler(run.logs, nil))
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return logger, nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return model, nil },
		Registry:        func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: run.paths,
	}}

	config := map[string]any{"bot_token": wxToken, "bot_id": wxBotID, "base_url": mock.srv.URL + "/", "cdn_base_url": mock.cdn()}
	for key, value := range opts.config {
		config[key] = value
	}
	ctx, cancel := context.WithCancel(context.Background())
	run.ctx = ctx
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin: plugin, Config: config, RedactSecrets: []string{wxToken}, FileCacheDir: run.cacheDir,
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

func (r *wxRun) wait(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.t.Fatalf("timed out waiting for %s (%d sends)\nlogs:\n%s", what, len(r.mock.sent()), r.logs.String())
}

func (r *wxRun) status() StatusReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.statuses) == 0 {
		return StatusReport{}
	}
	return r.statuses[len(r.statuses)-1]
}

// prompt is the last prompt the model was given that holds containing, or "".
func (r *wxRun) prompt(containing string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.prompts) - 1; i >= 0; i-- {
		if strings.Contains(r.prompts[i], containing) {
			return r.prompts[i]
		}
	}
	return ""
}

// cached is the file of the channel's folder in the cache that holds exactly content, or "".
func (r *wxRun) cached(content []byte) string {
	return wxCachedFile(r.cacheDir, content)
}

func wxCachedFile(cacheDir string, content []byte) string {
	entries, _ := os.ReadDir(filepath.Join(cacheDir, "wechat"))
	for _, entry := range entries {
		path := filepath.Join(cacheDir, "wechat", entry.Name())
		if data, err := os.ReadFile(path); err == nil && bytes.Equal(data, content) {
			return path
		}
	}
	return ""
}

// wxKeyring is a system keyring that lives in the test.
type wxKeyring struct {
	mu      sync.Mutex
	entries map[string]string
}

func (k *wxKeyring) Get(_ context.Context, id string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	value, ok := k.entries[id]
	if !ok {
		return nil, secref.ErrOSSecretNotFound
	}
	return []byte(value), nil
}

func (k *wxKeyring) Put(_ context.Context, id, _ string, value []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.entries[id] = string(value)
	return nil
}

func (k *wxKeyring) Delete(_ context.Context, id string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.entries, id)
	return nil
}

// wxTransport sends what is addressed to WeChat's own hosts to the mock, and refuses any other
// host that is not this machine. It keeps the address each request was made to.
type wxTransport struct {
	mock *wxMock
	// official are the https hosts that are the mock's.
	official map[string]bool

	mu       sync.Mutex
	requests []string
}

func (tr *wxTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.mu.Lock()
	tr.requests = append(tr.requests, req.URL.Scheme+"://"+req.URL.Host+req.URL.Path)
	tr.mu.Unlock()
	if req.URL.Hostname() == "127.0.0.1" {
		return http.DefaultTransport.RoundTrip(req)
	}
	if req.URL.Scheme == "https" && tr.official[req.URL.Host] {
		target, _ := url.Parse(tr.mock.srv.URL)
		clone := req.Clone(req.Context())
		clone.URL.Scheme, clone.URL.Host, clone.Host = target.Scheme, target.Host, target.Host
		return http.DefaultTransport.RoundTrip(clone)
	}
	return nil, fmt.Errorf("the test reached %s, which it must not", req.URL.Host)
}

func (tr *wxTransport) to(path string) []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []string
	for _, request := range tr.requests {
		if strings.HasSuffix(request, path) {
			out = append(out, strings.TrimSuffix(request, path))
		}
	}
	return out
}

func (tr *wxTransport) outside() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []string
	for _, request := range tr.requests {
		if !strings.HasPrefix(request, "http://127.0.0.1:") && !strings.HasPrefix(request, "https://ilinkai.weixin.qq.com/") && !strings.HasPrefix(request, "https://sz.ilink.weixin.qq.com/") {
			out = append(out, request)
		}
	}
	return out
}

// wxLoginStore is a plugin store with the built-in plugins on, a keyring of the test's, and the
// sign-in's requests answered by the mock.
func wxLoginStore(t *testing.T, mock *wxMock) (*plugins.Store, *wxTransport) {
	t.Helper()
	plugins.BuiltinsForTest(t)
	transport := &wxTransport{mock: mock, official: map[string]bool{"ilinkai.weixin.qq.com": true, "sz.ilink.weixin.qq.com": true}}
	plugins.LoginHTTPClientForTest(t, &http.Client{Transport: transport, Timeout: 20 * time.Second})
	keyring := &wxKeyring{entries: map[string]string{}}
	store := plugins.NewStore(t.TempDir()).WithSecretStore(keyring, secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, keyring))
	return store, transport
}

// A QR sign-in from the code to the saved bot: it starts at WeChat's own host, follows a redirect
// to the host WeChat names, asks for the verification code the phone shows, and saves the token,
// the bot's ID and its API host as the plugin's settings.
func TestWeChatPluginQRLogin(t *testing.T) {
	mock := newWXMock(t)
	store, transport := wxLoginStore(t, mock)
	ctx := context.Background()
	const name = "channel-wechat"

	mock.qrStatuses = []map[string]any{
		{"status": "wait"},
		{"status": "scaned_but_redirect", "redirect_host": "sz.ilink.weixin.qq.com"},
		{"status": "need_verifycode"},
		{"status": "confirmed", "bot_token": wxToken, "ilink_bot_id": wxBotID, "baseurl": "https://sz.ilink.weixin.qq.com/", "ilink_user_id": wxUser},
	}
	start, err := store.LoginStart(ctx, name)
	if err != nil {
		t.Fatalf("LoginStart: %v", err)
	}
	if start.Mode != "qr" || start.QRText != "https://liteapp.weixin.qq.com/q/abc" || !strings.Contains(string(start.State), "qr-ticket-abc") {
		t.Fatalf("LoginStart = %+v", start)
	}
	qrCalls := mock.callsTo("/ilink/bot/get_bot_qrcode")
	if len(qrCalls) != 1 || qrCalls[0].query.Get("bot_type") != "3" || qrCalls[0].auth != "" ||
		qrCalls[0].head.Get("iLink-App-Id") != "bot" || qrCalls[0].head.Get("iLink-App-ClientVersion") != "132104" || qrCalls[0].head.Get("X-WECHAT-UIN") == "" {
		t.Fatalf("get_bot_qrcode calls = %+v", qrCalls)
	}

	state := start.State
	poll := func(code string) plugins.LoginPoll {
		t.Helper()
		out, err := store.LoginPoll(ctx, name, state, code)
		if err != nil {
			t.Fatalf("LoginPoll: %v", err)
		}
		if out.State != nil {
			state = out.State
		}
		return out
	}
	if out := poll(""); out.Status != plugins.LoginStatusWait || out.Done {
		t.Fatalf("first poll = %+v", out)
	}
	if out := poll(""); out.Status != plugins.LoginStatusScanned || out.Done {
		t.Fatalf("redirected poll = %+v", out)
	}
	if out := poll(""); out.Status != plugins.LoginStatusNeedCode || out.Done {
		t.Fatalf("poll that needs a code = %+v", out)
	}
	out := poll("246810")
	if out.Status != plugins.LoginStatusConfirmed || !out.Done || !out.Connected || out.Account != wxBotID {
		t.Fatalf("confirmed poll = %+v", out)
	}
	if strings.Contains(fmt.Sprintf("%+v", out), wxToken) {
		t.Fatalf("the confirmed poll shows the token: %+v", out)
	}

	// The redirect moved the polling to the named host; the code went with the next poll only.
	if hosts := transport.to("/ilink/bot/get_qrcode_status"); strings.Join(hosts, " ") != "https://ilinkai.weixin.qq.com https://ilinkai.weixin.qq.com https://sz.ilink.weixin.qq.com https://sz.ilink.weixin.qq.com" {
		t.Fatalf("status polls went to %v", hosts)
	}
	statusCalls := mock.callsTo("/ilink/bot/get_qrcode_status")
	for i, call := range statusCalls {
		wantCode := ""
		if i == 3 {
			wantCode = "246810"
		}
		if call.query.Get("qrcode") != "qr-ticket-abc" || call.query.Get("verify_code") != wantCode || call.auth != "" || call.head.Get("iLink-App-Id") != "bot" {
			t.Fatalf("status poll %d = query %v auth %q", i, call.query, call.auth)
		}
	}
	if outside := transport.outside(); len(outside) != 0 {
		t.Fatalf("the sign-in reached %v", outside)
	}

	plugin, err := store.LoadBuiltin(name)
	if err != nil {
		t.Fatal(err)
	}
	values, secrets, missing, err := store.ResolveRuntimeConfig(ctx, plugin)
	if err != nil || len(missing) != 0 {
		t.Fatalf("ResolveRuntimeConfig: missing %v, err %v", missing, err)
	}
	if values["bot_token"] != wxToken || values["bot_id"] != wxBotID || values["base_url"] != "https://sz.ilink.weixin.qq.com" || len(secrets) != 1 {
		t.Fatalf("saved settings = %v (%d secrets)", values, len(secrets))
	}
	if snap := store.ConfigSnapshotOf(plugin); !snap.Secrets["bot_token"].Configured || snap.Values["bot_token"] != nil {
		t.Fatalf("settings snapshot = %+v", snap)
	}

	// Signing out clears the token and the bound bot.
	if err := store.LoginLogout(ctx, name); err != nil {
		t.Fatalf("LoginLogout: %v", err)
	}
	values, _, missing, err = store.ResolveRuntimeConfig(ctx, plugin)
	if err != nil || fmt.Sprint(values["bot_token"]) == wxToken || values["bot_id"] != nil || strings.Join(missing, ",") != "bot_token" {
		t.Fatalf("after sign-out: values %v, missing %v, err %v", values, missing, err)
	}
}

// The other ways a sign-in ends, and the redirects that are not followed: only a bare host name
// is, so a redirect cannot point the sign-in at a path, a user name, a port or another scheme.
func TestWeChatPluginQRLoginEndsAndRefusedRedirects(t *testing.T) {
	mock := newWXMock(t)
	store, transport := wxLoginStore(t, mock)
	ctx := context.Background()
	const name = "channel-wechat"
	begin := func(statuses ...map[string]any) json.RawMessage {
		t.Helper()
		mock.mu.Lock()
		mock.qrStatuses = statuses
		mock.mu.Unlock()
		start, err := store.LoginStart(ctx, name)
		if err != nil {
			t.Fatalf("LoginStart: %v", err)
		}
		return start.State
	}

	for status, want := range map[string]string{
		"expired":             plugins.LoginStatusExpired,
		"verify_code_blocked": plugins.LoginStatusError,
		"binded_redirect":     plugins.LoginStatusError,
	} {
		out, err := store.LoginPoll(ctx, name, begin(map[string]any{"status": status}), "")
		if err != nil || out.Status != want || !out.Done || out.Connected || out.Message == "" {
			t.Fatalf("%s: poll = %+v, %v", status, out, err)
		}
	}
	if out, err := store.LoginPoll(ctx, name, begin(map[string]any{"status": "scaned"}), ""); err != nil || out.Status != plugins.LoginStatusScanned || out.Done {
		t.Fatalf("scaned: poll = %+v, %v", out, err)
	}
	// A confirmation without the bot's token or ID saves nothing.
	if out, err := store.LoginPoll(ctx, name, begin(map[string]any{"status": "confirmed", "ilink_bot_id": wxBotID}), ""); err == nil {
		t.Fatalf("confirmed without a token: poll = %+v", out)
	}

	for _, redirect := range []string{
		"evil.test/ilink", "https://evil.test", "//evil.test", "user@evil.test", "evil.test:8443", "evil.test?x=1", "evil.test#frag",
		`evil.test\@sz.ilink.weixin.qq.com`, "evil .test", "evil..test", "-evil.test", "",
	} {
		before := len(transport.to("/ilink/bot/get_qrcode_status"))
		state := begin(map[string]any{"status": "scaned_but_redirect", "redirect_host": redirect}, map[string]any{"status": "confirmed", "bot_token": wxToken, "ilink_bot_id": wxBotID})
		out, err := store.LoginPoll(ctx, name, state, "")
		if err == nil {
			t.Fatalf("redirect to %q was followed: %+v", redirect, out)
		}
		if strings.Contains(err.Error(), "qr-ticket-abc") {
			t.Fatalf("redirect to %q: the error shows the sign-in's state: %v", redirect, err)
		}
		if polls := len(transport.to("/ilink/bot/get_qrcode_status")) - before; polls != 1 {
			t.Fatalf("redirect to %q: %d status polls, want 1", redirect, polls)
		}
	}
	// A state that names a host by anything but a bare https host name is not polled either.
	for _, base := range []string{"http://sz.ilink.weixin.qq.com", "https://evil.test/path", "https://user@evil.test", "ftp://evil.test"} {
		state, _ := json.Marshal(map[string]any{"qrcode": "qr-ticket-abc", "base": base})
		before := len(transport.to("/ilink/bot/get_qrcode_status"))
		if out, err := store.LoginPoll(ctx, name, state, ""); err == nil {
			t.Fatalf("state base %q was polled: %+v", base, out)
		}
		if polls := len(transport.to("/ilink/bot/get_qrcode_status")) - before; polls != 0 {
			t.Fatalf("state base %q: %d status polls, want none", base, polls)
		}
	}
	if outside := transport.outside(); len(outside) != 0 {
		t.Fatalf("the sign-in reached %v", outside)
	}
	plugin, err := store.LoadBuiltin(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, missing, _ := store.ResolveRuntimeConfig(ctx, plugin); strings.Join(missing, ",") != "bot_token" {
		t.Fatalf("a sign-in that did not end confirmed saved a token: missing = %v", missing)
	}
}

// The module long-polls getupdates from the cursor it keeps in the plugin's storage, answers in
// the conversation the user's latest context_token names, shows the typing sign, and goes on from
// the stored cursor after a restart.
func TestWeChatPluginPollsUpdatesAndRepliesWithContextToken(t *testing.T) {
	mock := newWXMock(t)
	run := startWeChat(t, mock, wxRunOptions{
		beforeReply: func(ctx context.Context, userText string) {
			// Hold the first LLM turn briefly until the concurrent typing goroutine finishes its
			// getconfig -> sendtyping exchange instead of cancelling typingCtx in <1ms.
			if !strings.Contains(userText, "hello there") {
				return
			}
			deadline := time.Now().Add(5 * time.Second)
			for len(mock.callsTo("/ilink/bot/sendtyping")) == 0 && time.Now().Before(deadline) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Millisecond):
				}
			}
		},
	})

	mock.push("buf-1",
		// Not for the agent: a group's message, the bot's own, and one from nobody.
		map[string]any{"message_id": json.Number("11"), "from_user_id": wxUser, "group_id": "g1@chatroom", "message_type": 1, "context_token": "ctx-group", "item_list": []any{wxTextItem("in a group")}},
		map[string]any{"message_id": json.Number("12"), "from_user_id": wxBotID, "message_type": 2, "item_list": []any{wxTextItem("my own")}},
		wxMessage("9007199254740992", wxUser, "ctx-1", wxTextItem("hello there")),
	)
	run.wait("the first reply", func() bool { return len(mock.sentTexts(wxUser)) >= 1 })
	first := mock.sent()[0]
	if first["to_user_id"] != wxUser || first["context_token"] != "ctx-1" || first["from_user_id"] != "" ||
		first["message_type"] != float64(2) || first["message_state"] != float64(2) || !strings.HasPrefix(fmt.Sprint(first["client_id"]), "morph-") ||
		mock.sentTexts(wxUser)[0] != "wechat reply ok" {
		t.Fatalf("first reply = %v", first)
	}
	if prompt := run.prompt("hello there"); prompt == "" || strings.Contains(prompt, "in a group") || strings.Contains(prompt, "my own") {
		t.Fatalf("prompt = %q", prompt)
	}
	// Every call of the bot carries its token and the app's headers.
	for _, call := range mock.callsTo("/ilink/bot/getupdates") {
		baseInfo, _ := call.body["base_info"].(map[string]any)
		if call.auth != "Bearer "+wxToken || call.head.Get("AuthorizationType") != "ilink_bot_token" || call.head.Get("iLink-App-Id") != "bot" ||
			call.head.Get("iLink-App-ClientVersion") != "132104" || baseInfo["channel_version"] != "2.4.8" || baseInfo["bot_agent"] != "Mistermorph" {
			t.Fatalf("getupdates call = %v %v", call.head, call.body)
		}
		uin, err := base64.StdEncoding.DecodeString(call.head.Get("X-WECHAT-UIN"))
		if err != nil || len(uin) == 0 || strings.Trim(string(uin), "0123456789") != "" {
			t.Fatalf("X-WECHAT-UIN = %q", call.head.Get("X-WECHAT-UIN"))
		}
	}
	// The typing sign uses the ticket getconfig gave for the user's conversation.
	run.wait("the typing sign", func() bool { return len(mock.callsTo("/ilink/bot/sendtyping")) >= 1 })
	ticket := mock.callsTo("/ilink/bot/getconfig")[0].body
	typing := mock.callsTo("/ilink/bot/sendtyping")[0].body
	if ticket["ilink_user_id"] != wxUser || ticket["context_token"] != "ctx-1" || typing["ilink_user_id"] != wxUser || typing["typing_ticket"] != "ticket-1" || typing["status"] != float64(1) {
		t.Fatalf("getconfig = %v, sendtyping = %v", ticket, typing)
	}
	if st := run.status(); st.State != "online" || st.Account != wxBotID {
		t.Fatalf("status = %+v", st)
	}
	if len(mock.callsTo("/ilink/bot/msg/notifystart")) != 1 {
		t.Fatalf("notifystart calls = %d", len(mock.callsTo("/ilink/bot/msg/notifystart")))
	}

	// A later message brings a new token, which the next reply carries. A voice message WeChat
	// transcribed is read as its text, and a quoted message comes before the words.
	mock.push("buf-2", wxMessage("9007199254740993", wxUser, "ctx-2",
		map[string]any{"type": 3, "voice_item": map[string]any{"text": "spoken words", "media": map[string]any{"encrypt_query_param": "never-fetched"}}},
		map[string]any{"type": 1, "text_item": map[string]any{"text": "and typed ones"}, "ref_msg": map[string]any{"message_item": wxTextItem("the quoted line")}},
	))
	run.wait("the second reply", func() bool { return len(mock.sentTexts(wxUser)) >= 2 })
	if second := mock.sent()[1]; second["context_token"] != "ctx-2" {
		t.Fatalf("second reply = %v", second)
	}
	// The message is given to the model inside a JSON record: line breaks and ">" escaped.
	if prompt := run.prompt("spoken words"); !strings.Contains(prompt, `\u003e the quoted line\n\nspoken words\nand typed ones`) {
		t.Fatalf("prompt of the voice message = %q", prompt)
	}
	if len(mock.callsTo("/cdn/download")) != 0 {
		t.Fatalf("a transcribed voice message was downloaded: %v", mock.callsTo("/cdn/download"))
	}
	// Two ids that differ only past what a float64 holds were two messages.
	if len(mock.sentTexts(wxUser)) != 2 {
		t.Fatalf("texts = %q", mock.sentTexts(wxUser))
	}

	// The cursor moved with each batch and stays when a poll brings none.
	run.wait("a poll after the second batch", func() bool {
		polls := mock.callsTo("/ilink/bot/getupdates")
		return len(polls) >= 4 && polls[len(polls)-1].body["get_updates_buf"] == "buf-2" && polls[len(polls)-2].body["get_updates_buf"] == "buf-2"
	})
	polls := mock.callsTo("/ilink/bot/getupdates")
	if polls[0].body["get_updates_buf"] != "" {
		t.Fatalf("first poll's cursor = %v", polls[0].body["get_updates_buf"])
	}
	run.stop()
	if logs := run.logs.String(); strings.Contains(logs, wxToken) {
		t.Fatalf("the logs show the token:\n%s", logs)
	}

	// A restart goes on from the stored cursor; the context tokens were only in memory.
	before := len(mock.callsTo("/ilink/bot/getupdates"))
	again := startWeChat(t, mock, wxRunOptions{dataDir: run.dataDir, stateDir: run.stateDir})
	again.wait("a poll of the second run", func() bool { return len(mock.callsTo("/ilink/bot/getupdates")) > before })
	if cursor := mock.callsTo("/ilink/bot/getupdates")[before].body["get_updates_buf"]; cursor != "buf-2" {
		t.Fatalf("the second run polled from %v, want buf-2", cursor)
	}
	again.stop()

	// Another bot's token does not go on from this bot's cursor.
	before = len(mock.callsTo("/ilink/bot/getupdates"))
	other := startWeChat(t, mock, wxRunOptions{dataDir: run.dataDir, stateDir: run.stateDir, config: map[string]any{"bot_token": wxToken + "-other"}})
	other.wait("a poll with the other token", func() bool { return len(mock.callsTo("/ilink/bot/getupdates")) > before })
	if cursor := mock.callsTo("/ilink/bot/getupdates")[before].body["get_updates_buf"]; cursor != "" {
		t.Fatalf("another token polled from %v, want the start", cursor)
	}
}

// A session that ended and a bot that was never connected are states of the channel, not crashes.
func TestWeChatPluginSessionExpiredAndNoToken(t *testing.T) {
	mock := newWXMock(t)
	mock.expired = true
	run := startWeChat(t, mock, wxRunOptions{})
	run.wait("reauth_needed", func() bool { return run.status().State == "reauth_needed" })
	if st := run.status(); st.Account != wxBotID || !strings.Contains(st.Detail, "morph wechat login") {
		t.Fatalf("status = %+v", st)
	}
	time.Sleep(300 * time.Millisecond)
	if polls := len(mock.callsTo("/ilink/bot/getupdates")); polls != 1 {
		t.Fatalf("an ended session was polled %d times", polls)
	}
	run.stop()

	// The host calls run again, and a process is started again: neither polls with the token whose
	// session ended, nor makes any other call with it.
	mock.mu.Lock()
	mock.expired = false
	calls := len(mock.calls)
	mock.mu.Unlock()
	again := startWeChat(t, mock, wxRunOptions{dataDir: run.dataDir, stateDir: run.stateDir})
	again.wait("reauth_needed after a restart", func() bool { return again.status().State == "reauth_needed" })
	time.Sleep(300 * time.Millisecond)
	mock.mu.Lock()
	after := len(mock.calls)
	mock.mu.Unlock()
	if after != calls {
		t.Fatalf("a restart with the ended session's token made %d calls", after-calls)
	}
	if st := again.status(); !strings.Contains(st.Detail, "morph wechat login") {
		t.Fatalf("status after a restart = %+v", st)
	}
	again.stop()

	// A sign-in saves another token, and that one is polled with.
	signedIn := startWeChat(t, mock, wxRunOptions{dataDir: run.dataDir, stateDir: run.stateDir, config: map[string]any{"bot_token": wxToken + "-new"}})
	signedIn.wait("a poll with the new token", func() bool { return len(mock.callsTo("/ilink/bot/getupdates")) > 1 })
	signedIn.stop()

	bare := newWXMock(t)
	none := startWeChat(t, bare, wxRunOptions{config: map[string]any{"bot_token": "", "bot_id": ""}})
	none.wait("reauth_needed without a token", func() bool { return none.status().State == "reauth_needed" })
	if st := none.status(); !strings.Contains(st.Detail, "No WeChat bot is connected") {
		t.Fatalf("status = %+v", st)
	}
	bare.mu.Lock()
	bareCalls := len(bare.calls)
	bare.mu.Unlock()
	if bareCalls != 0 {
		t.Fatalf("a channel without a token made %d calls", bareCalls)
	}
}

// Media is downloaded from the CDN as ciphertext and decrypted on disk, whichever of the forms
// its key comes in; a voice message without a transcript is kept as SILK audio.
func TestWeChatPluginInboundMediaIsDecrypted(t *testing.T) {
	mock := newWXMock(t)
	run := startWeChat(t, mock, wxRunOptions{})

	rawKey := []byte("0123456789abcdef")
	hexKey := []byte("fedcba9876543210")
	imageKey := []byte("image-key-16-byt")
	image := []byte("\x89PNG\r\n\x1a\nIMAGE_BYTES_OF_THE_USER")
	document := bytes.Repeat([]byte("document of the user. "), 400)
	voice := []byte("#!SILK_V3 voice bytes")
	plainImage := []byte("AN_IMAGE_SENT_WITHOUT_A_KEY")
	mock.downloads["p-image"] = wxSeal(t, image, imageKey)
	mock.downloads["p doc/+"] = wxSeal(t, document, rawKey)
	mock.downloads["p-voice"] = wxSeal(t, voice, hexKey)
	mock.downloads["p-plain"] = plainImage

	mock.push("buf-1", wxMessage("501", wxUser, "ctx-1",
		wxTextItem("look at these"),
		// image_item.aeskey is the key in hex and comes before media.aes_key.
		map[string]any{"type": 2, "image_item": map[string]any{"aeskey": hex.EncodeToString(imageKey), "media": map[string]any{"encrypt_query_param": "p-image", "aes_key": base64.StdEncoding.EncodeToString(rawKey)}}},
		// media.aes_key as base64 of the 16 key bytes.
		map[string]any{"type": 4, "file_item": map[string]any{"file_name": "notes.txt", "len": fmt.Sprint(len(document)), "media": map[string]any{"encrypt_query_param": "p doc/+", "aes_key": base64.StdEncoding.EncodeToString(rawKey)}}},
		// media.aes_key as base64 of the key's 32-character hex form.
		map[string]any{"type": 3, "voice_item": map[string]any{"media": map[string]any{"encrypt_query_param": "p-voice", "aes_key": base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(hexKey)))}}},
		map[string]any{"type": 2, "image_item": map[string]any{"media": map[string]any{"encrypt_query_param": "p-plain"}}},
	))
	run.wait("the reply", func() bool { return len(mock.sentTexts(wxUser)) >= 1 })

	for what, content := range map[string][]byte{"the image": image, "the document": document, "the voice message": voice, "the image without a key": plainImage} {
		if run.cached(content) == "" {
			t.Fatalf("%s is not in the cache as it was sent\nlogs:\n%s", what, run.logs.String())
		}
	}
	prompt := run.prompt("look at these")
	for _, path := range []string{run.cached(document), run.cached(voice)} {
		if !strings.Contains(prompt, path) {
			t.Fatalf("the prompt does not name %s:\n%s", path, prompt)
		}
	}
	if !strings.HasSuffix(run.cached(document), "_notes.txt") || !strings.HasSuffix(run.cached(voice), "_voice.silk") || !strings.HasSuffix(run.cached(image), "_image.jpg") {
		t.Fatalf("cached names: %s, %s, %s", run.cached(document), run.cached(voice), run.cached(image))
	}
	downloads := mock.callsTo("/cdn/download")
	if len(downloads) != 4 || downloads[1].query.Get("encrypted_query_param") != "p doc/+" || downloads[0].auth != "" {
		t.Fatalf("downloads = %+v", downloads)
	}

	// A message that is only media the module cannot locate is answered as unsupported.
	mock.push("buf-2", wxMessage("502", wxUser, "ctx-2", map[string]any{"type": 5, "video_item": map[string]any{}}))
	run.wait("the unsupported notice", func() bool { return len(mock.sentTexts(wxUser)) >= 2 })
	if len(mock.callsTo("/cdn/download")) != 4 {
		t.Fatalf("downloads after a video without a location = %d", len(mock.callsTo("/cdn/download")))
	}
}

// fetchMedia takes a file only from the configured CDN or an https host of WeChat's, and refuses
// a key that is not one.
func TestWeChatPluginFetchMediaChecksHostAndKey(t *testing.T) {
	mock := newWXMock(t)
	elsewhere := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere++
		_, _ = io.WriteString(w, "BYTES_FROM_ELSEWHERE")
	}))
	defer other.Close()
	otherHost := strings.TrimPrefix(other.URL, "http://")

	key := []byte("0123456789abcdef")
	good := []byte("GOOD_IMAGE_BYTES_FROM_WECHAT")
	mock.downloads["ok"] = wxSeal(t, good, key)
	transport := &wxTransport{mock: mock, official: map[string]bool{"novac2c.cdn.weixin.qq.com": true, "wx.qlogo.qq.com": true}}
	plugin, err := plugins.Load(wxPluginRoot(t), plugins.LoadOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := t.TempDir()
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:        plugin,
		Config:        map[string]any{"bot_token": wxToken, "base_url": mock.srv.URL, "cdn_base_url": mock.cdn()},
		RedactSecrets: []string{wxToken},
		FileCacheDir:  cacheDir,
		HTTPClient:    &http.Client{Transport: transport, Timeout: 10 * time.Second},
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	defer host.Close()

	b64 := base64.StdEncoding.EncodeToString
	officialURL := "https://novac2c.cdn.weixin.qq.com/cdn/download?encrypted_query_param=ok"
	for _, tc := range []struct {
		name    string
		meta    map[string]any
		wantErr string
	}{
		{name: "param", meta: map[string]any{"param": "ok", "aesKey": b64(key)}},
		{name: "param-hex-key", meta: map[string]any{"param": "ok", "hexKey": hex.EncodeToString(key)}},
		{name: "param-base64-of-hex", meta: map[string]any{"param": "ok", "aesKey": b64([]byte(strings.ToUpper(hex.EncodeToString(key))))}},
		{name: "configured-cdn-url", meta: map[string]any{"url": mock.cdn() + "/download?encrypted_query_param=ok", "aesKey": b64(key)}},
		{name: "official-url", meta: map[string]any{"url": officialURL, "aesKey": b64(key)}},
		{name: "official-other-host", meta: map[string]any{"url": "https://wx.qlogo.qq.com/cdn/download?encrypted_query_param=ok", "aesKey": b64(key)}},
		{name: "elsewhere", meta: map[string]any{"url": other.URL + "/file", "aesKey": b64(key)}, wantErr: "not on a WeChat host"},
		{name: "lookalike", meta: map[string]any{"url": "https://qq.com.evil.test/file", "aesKey": b64(key)}, wantErr: "not on a WeChat host"},
		{name: "suffix-lookalike", meta: map[string]any{"url": "https://evilqq.com/file", "aesKey": b64(key)}, wantErr: "not on a WeChat host"},
		{name: "userinfo", meta: map[string]any{"url": "https://novac2c.cdn.weixin.qq.com@" + otherHost + "/file", "aesKey": b64(key)}, wantErr: "not on a WeChat host"},
		{name: "plain-http", meta: map[string]any{"url": "http://novac2c.cdn.weixin.qq.com/cdn/download?encrypted_query_param=ok", "aesKey": b64(key)}, wantErr: "not on a WeChat host"},
		{name: "no-location", meta: map[string]any{"aesKey": b64(key)}, wantErr: "no location"},
		{name: "short-key", meta: map[string]any{"param": "ok", "aesKey": b64([]byte("short"))}, wantErr: "media key"},
		{name: "bad-hex-key", meta: map[string]any{"param": "ok", "hexKey": "zz"}, wantErr: "media key"},
		{name: "wrong-key", meta: map[string]any{"param": "ok", "aesKey": b64([]byte("another-16-bytes"))}, wantErr: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dl DownloadedMedia
			err := host.CallHook(context.Background(), "fetchMedia", MediaItem{ID: tc.name, Kind: "image", Name: tc.name + ".jpg", MIMEType: "image/jpeg", Meta: tc.meta}, &dl)
			if tc.name == "wrong-key" {
				// ECB has no check of its own: a wrong key gives a padding error or other bytes, never the file.
				if err == nil {
					if data, _ := os.ReadFile(dl.Path); bytes.Equal(data, good) {
						t.Fatal("a wrong key gave the file")
					}
				}
				return
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("fetchMedia = %+v, %v; want an error with %q", dl, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("fetchMedia: %v", err)
			}
			data, readErr := os.ReadFile(dl.Path)
			sum := md5.Sum(good)
			if readErr != nil || !bytes.Equal(data, good) || dl.Size != int64(len(good)) || dl.MD5 != hex.EncodeToString(sum[:]) || dl.MIMEType != "image/jpeg" || dl.FileName != tc.name+".jpg" {
				t.Fatalf("fetchMedia = %+v (%q, %v)", dl, data, readErr)
			}
		})
	}
	if elsewhere != 0 {
		t.Fatalf("%d requests reached a host that is not WeChat's", elsewhere)
	}
	for _, request := range transport.requests {
		if !strings.HasPrefix(request, "http://127.0.0.1:") && !strings.HasPrefix(request, "https://novac2c.cdn.weixin.qq.com/") && !strings.HasPrefix(request, "https://wx.qlogo.qq.com/") {
			t.Fatalf("a request went to %s", request)
		}
	}
}

// send_photo and send_file encrypt the file with a new key, tell WeChat its plain and encrypted
// sizes and its MD5, put the ciphertext on the CDN, and send a message that names it.
func TestWeChatPluginSendPhotoAndFileEncryptUploads(t *testing.T) {
	mock := newWXMock(t)
	// The first upload fails at the CDN and is tried again.
	mock.uploadFailures = 1
	run := startWeChat(t, mock, wxRunOptions{})

	mock.push("buf-1", wxMessage("601", wxUser, "ctx-1", wxTextItem("please send a photo")))
	run.wait("the photo", func() bool {
		for _, msg := range mock.sent() {
			if wxItem(msg)["type"] == float64(2) {
				return true
			}
		}
		return false
	})
	mock.push("buf-2", wxMessage("602", wxUser, "ctx-2", wxTextItem("please send a file")))
	run.wait("the file", func() bool {
		for _, msg := range mock.sent() {
			if wxItem(msg)["type"] == float64(4) {
				return true
			}
		}
		return false
	})
	run.wait("both replies", func() bool { return len(mock.sentTexts(wxUser)) >= 3 })

	asked := mock.callsTo("/ilink/bot/getuploadurl")
	puts := mock.callsTo("/cdn/upload")
	if len(asked) != 2 || len(puts) != 3 {
		t.Fatalf("%d getuploadurl calls and %d uploads, want 2 and 3 (one tried again)", len(asked), len(puts))
	}
	if !bytes.Equal(puts[0].raw, puts[1].raw) {
		t.Fatal("the upload tried again sent other bytes")
	}
	var media []map[string]any
	for i, want := range []struct {
		plain     string
		mediaType float64
		upload    wxCall
	}{
		{plain: "PNG_BYTES_OF_THE_AGENT", mediaType: 1, upload: puts[1]},
		{plain: "ZIP_BYTES_OF_THE_AGENT_32_BYTES_!", mediaType: 3, upload: puts[2]},
	} {
		body := asked[i].body
		keyHex, _ := body["aeskey"].(string)
		key, err := hex.DecodeString(keyHex)
		fileKey, _ := body["filekey"].(string)
		sum := md5.Sum([]byte(want.plain))
		sealedSize := (len(want.plain)/aes.BlockSize + 1) * aes.BlockSize
		if err != nil || len(key) != aes.BlockSize || len(fileKey) != 32 || body["media_type"] != want.mediaType || body["to_user_id"] != wxUser ||
			body["rawsize"] != float64(len(want.plain)) || body["rawfilemd5"] != hex.EncodeToString(sum[:]) || body["filesize"] != float64(sealedSize) || body["no_need_thumb"] != true {
			t.Fatalf("getuploadurl %d = %v", i, body)
		}
		if want.upload.query.Get("encrypted_query_param") != fmt.Sprintf("up param/%d", i+1) || want.upload.query.Get("filekey") != fileKey ||
			want.upload.head.Get("Content-Type") != "application/octet-stream" || want.upload.auth != "" {
			t.Fatalf("upload %d = %v %v", i, want.upload.query, want.upload.head)
		}
		if len(want.upload.raw) != sealedSize || string(wxOpen(t, want.upload.raw, key)) != want.plain {
			t.Fatalf("upload %d is not the file under the key WeChat was told", i)
		}
		media = append(media, map[string]any{
			"encrypt_query_param": "dl-" + fileKey, "aes_key": base64.StdEncoding.EncodeToString([]byte(keyHex)), "encrypt_type": float64(1),
		})
	}
	if asked[0].body["aeskey"] == asked[1].body["aeskey"] {
		t.Fatal("two files were encrypted with one key")
	}

	var photo, file map[string]any
	for _, msg := range mock.sent() {
		switch wxItem(msg)["type"] {
		case float64(2):
			photo = msg
		case float64(4):
			file = msg
		}
	}
	imageItem, _ := wxItem(photo)["image_item"].(map[string]any)
	if photo["context_token"] != "ctx-1" || fmt.Sprint(imageItem["media"]) != fmt.Sprint(media[0]) || imageItem["mid_size"] != float64(32) {
		t.Fatalf("photo message = %v, want media %v", photo, media[0])
	}
	fileItem, _ := wxItem(file)["file_item"].(map[string]any)
	if file["context_token"] != "ctx-2" || fmt.Sprint(fileItem["media"]) != fmt.Sprint(media[1]) || fileItem["file_name"] != "report.zip" || fileItem["len"] != "33" {
		t.Fatalf("file message = %v, want media %v", file, media[1])
	}
	// The photo's caption went first, as text.
	if texts := mock.sentTexts(wxUser); texts[0] != "Here it is" {
		t.Fatalf("texts = %q", texts)
	}
}

// contacts_send and the heartbeat reach a user through the running channel, in the conversation
// that user's last message opened; a user who has not written cannot be written to.
func TestWeChatPluginProactiveContactsSend(t *testing.T) {
	mock := newWXMock(t)
	run := startWeChat(t, mock, wxRunOptions{})
	mock.push("buf-1", wxMessage("701", wxUser, "ctx-9", wxTextItem("hello there")))
	run.wait("the reply", func() bool { return len(mock.sentTexts(wxUser)) >= 1 })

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

	// The contact the channel recorded when the user wrote, by its id and by the chat's.
	if outcome, err := send("known", contacts.ShareDecision{ContactID: "wechat_user:" + wxUser}, "a note for you"); err != nil || !outcome.Accepted {
		t.Fatalf("send to wechat_user:%s: %+v, %v", wxUser, outcome, err)
	}
	if outcome, err := send("chat", contacts.ShareDecision{ContactID: "wechat_user:" + wxUser, ChatID: "wechat:" + wxUser}, "by chat id"); err != nil || !outcome.Accepted {
		t.Fatalf("send to chat wechat:%s: %+v, %v", wxUser, outcome, err)
	}
	if texts := mock.sentTexts(wxUser); len(texts) != 3 || texts[1] != "a note for you" || texts[2] != "by chat id" {
		t.Fatalf("texts = %q", texts)
	}
	for _, msg := range mock.sent() {
		if msg["context_token"] != "ctx-9" {
			t.Fatalf("a message went without the user's context token: %v", msg)
		}
	}

	// A contact as the Go runtime stored it, who has not written since the channel started.
	if _, err := svc.UpsertContact(run.ctx, contacts.Contact{
		ContactID: "wechat_user:stranger@im.wechat", Kind: contacts.KindHuman, Channel: contacts.ChannelWeChat, WeChatUserID: "stranger@im.wechat",
		ContactNickname: "Grace", LastInteractionAt: &now,
	}, now); err != nil {
		t.Fatal(err)
	}
	outcome, err := send("stranger", contacts.ShareDecision{ContactID: "wechat_user:stranger@im.wechat"}, "a note for Grace")
	failure := outcome.Error
	if err != nil {
		failure = err.Error()
	}
	if outcome.Accepted || !strings.Contains(failure, "no conversation context") {
		t.Fatalf("send to a user who has not written: %+v, %v", outcome, err)
	}
	if len(mock.sent()) != 3 {
		t.Fatalf("%d messages were sent, want 3", len(mock.sent()))
	}

	// A heartbeat notification goes to whoever has written to the bot.
	if err := livesend.Notify(run.ctx, "wechat", "heartbeat note"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if texts := mock.sentTexts(wxUser); texts[len(texts)-1] != "heartbeat note" {
		t.Fatalf("texts after the notification = %q", texts)
	}

	// A send WeChat refuses is the caller's to see, and leaves the channel online.
	outcome, err = send("refused", contacts.ShareDecision{ContactID: "wechat_user:" + wxUser}, "FAIL-SEND please")
	failure = outcome.Error
	if err != nil {
		failure = err.Error()
	}
	if outcome.Accepted || !strings.Contains(failure, "ret=-2") || strings.Contains(failure, wxToken) {
		t.Fatalf("refused send: %+v, %v", outcome, err)
	}
	if st := run.status(); st.State != "online" {
		t.Fatalf("status after a refused send = %+v", st)
	}
}
