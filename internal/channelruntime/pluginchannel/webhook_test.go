package pluginchannel

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func TestSplitWebhookPath(t *testing.T) {
	for _, tc := range []struct {
		in, id, sub string
		ok          bool
	}{
		{"/webhooks/channel/hook_chat", "hook_chat", "", true},
		{"/webhooks/channel/hook_chat/", "hook_chat", "/", true},
		{"/webhooks/channel/hook_chat/events/v2", "hook_chat", "/events/v2", true},
		{"/console/webhooks/channel/hook_chat/events", "hook_chat", "/events", true},
		{"/webhooks/channel/", "", "", false},
		{"/webhooks/channel", "", "", false},
		{"/api/topics/", "", "", false},
	} {
		id, sub, ok := splitWebhookPath(tc.in)
		if id != tc.id || sub != tc.sub || ok != tc.ok {
			t.Errorf("splitWebhookPath(%q) = %q, %q, %v; want %q, %q, %v", tc.in, id, sub, ok, tc.id, tc.sub, tc.ok)
		}
	}
}

func TestWebhookRegistryLastRegistrationWins(t *testing.T) {
	named := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, name) })
	}
	served := func() string {
		rec := httptest.NewRecorder()
		WebhookHTTPHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/webhooks/channel/reg_chat", nil))
		if rec.Code == http.StatusNotFound {
			return ""
		}
		return rec.Body.String()
	}
	if got := served(); got != "" {
		t.Fatalf("before any registration it was served by %q", got)
	}
	stopFirst := RegisterWebhookHandler("reg_chat", named("first"))
	stopSecond := RegisterWebhookHandler("reg_chat", named("second"))
	if got := served(); got != "second" {
		t.Errorf("with two registrations it was served by %q, want the second", got)
	}
	stopFirst()
	if got := served(); got != "second" {
		t.Errorf("the first registration's end took the second away: served by %q", got)
	}
	stopSecond()
	stopSecond()
	if _, ok := WebhookHandlerFor("reg_chat"); ok || served() != "" {
		t.Error("the channel is still served after its registration ended")
	}
}

const webhookTestModule = `
export async function onWebhook(host, req) {
  switch (req.path) {
    case "/echo":
      return { body: JSON.stringify({ method: req.method, path: req.path, query: req.query, host: req.headers["host"],
        contentType: req.headers["content-type"], multi: req.headers["x-multi"], body: req.body, b64: req.bodyBase64 }) };
    case "/void": return;
    case "/empty": return { status: 204, body: "never sent" };
    case "/text": return { status: 202, body: "accepted" };
    case "/custom": return { status: 201, headers: { "content-type": "application/xml", "X-Extra": "1", "Content-Length": "999" }, body: "<ok/>" };
    case "/gone": return { status: 410 };
    case "/bad-status": return { status: 99 };
    case "/throw": throw new Error("the signing secret sek_123 did not match");
    case "/slow": await host.sleep(60000); return;
  }
  if (req.headers["x-sig"] !== "good") return { status: 401, body: "bad sig" };
  const m = JSON.parse(req.body);
  await host.deliver({ chatId: m.chat, messageId: m.id, senderId: m.from, text: m.text, interactionToken: req.headers["x-reply-token"] });
  return { status: 200, body: JSON.stringify({ ok: true }) };
}
`

// A request to /webhooks/channel/<id> reaches the module's onWebhook as the contract describes it,
// and what onWebhook returns is written with the documented defaults.
func TestWebhookHandlerDispatch(t *testing.T) {
	plugin, _ := writeTestPlugin(t, `{"name":"hooks","channel":{"id":"hook_chat","entry":"channel.js","capabilities":["dm","webhook"]}}`,
		map[string]string{"channel.js": webhookTestModule})
	events := make(chan InboundEvent, 4)
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:       plugin,
		FileCacheDir: t.TempDir(),
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnDeliver: func(_ context.Context, ev InboundEvent) error {
			events <- ev
			return nil
		},
	})
	if err != nil {
		t.Fatalf("a webhook channel without run did not start: %v", err)
	}
	defer host.Close()
	if host.HasHook(context.Background(), "run") || !host.HasHook(context.Background(), "onWebhook") {
		t.Fatal("the module should export onWebhook and no run")
	}
	var logs bytes.Buffer
	unregister := RegisterWebhookHandler("hook_chat", newWebhookHandler(host, slog.New(slog.NewTextHandler(&logs, nil))))
	defer unregister()
	server := httptest.NewServer(WebhookHTTPHandler())
	defer server.Close()

	do := func(t *testing.T, method, path string, body []byte, headers map[string][]string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for name, values := range headers {
			for _, v := range values {
				req.Header.Add(name, v)
			}
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res, string(data)
	}

	t.Run("a signed message is delivered", func(t *testing.T) {
		res, body := do(t, http.MethodPost, "/webhooks/channel/hook_chat", []byte(`{"chat":"c1","id":"m1","from":"u1","text":"hello"}`),
			map[string][]string{"X-Sig": {"good"}, "X-Reply-Token": {"tok-9"}})
		if res.StatusCode != http.StatusOK || body != `{"ok":true}` || res.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("answer = %d %q (%s)", res.StatusCode, body, res.Header.Get("Content-Type"))
		}
		select {
		case ev := <-events:
			if ev.ChatID != "c1" || ev.MessageID != "m1" || ev.SenderID != "u1" || ev.Text != "hello" || ev.InteractionToken != "tok-9" {
				t.Errorf("delivered %+v", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("nothing was delivered")
		}
	})
	t.Run("a bad signature is the module's to refuse", func(t *testing.T) {
		res, body := do(t, http.MethodPost, "/webhooks/channel/hook_chat", []byte(`{"chat":"c1","id":"m2","from":"u1","text":"forged"}`),
			map[string][]string{"X-Sig": {"bad"}})
		if res.StatusCode != http.StatusUnauthorized || body != "bad sig" || res.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatalf("answer = %d %q (%s)", res.StatusCode, body, res.Header.Get("Content-Type"))
		}
		select {
		case ev := <-events:
			t.Errorf("a forged message was delivered: %+v", ev)
		default:
		}
	})
	t.Run("the request is passed on whole", func(t *testing.T) {
		raw := []byte{0xff, 0x00, 'A'}
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			res, body := do(t, method, "/webhooks/channel/hook_chat/echo?hub.challenge=42&a=%20b", raw,
				map[string][]string{"Content-Type": {"application/octet-stream"}, "X-Multi": {"one", "two"}})
			var got struct{ Method, Path, Query, Host, ContentType, Multi, Body, B64 string }
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("%s: answer %d %q: %v", method, res.StatusCode, body, err)
			}
			if got.Method != method || got.Path != "/echo" || got.Query != "hub.challenge=42&a=%20b" || got.ContentType != "application/octet-stream" ||
				got.Multi != "one, two" || got.B64 != base64.StdEncoding.EncodeToString(raw) || !strings.HasSuffix(got.Body, "A") ||
				got.Host != strings.TrimPrefix(server.URL, "http://") {
				t.Errorf("%s: onWebhook was given %+v", method, got)
			}
		}
	})
	t.Run("defaults of the answer", func(t *testing.T) {
		for _, tc := range []struct {
			path        string
			status      int
			body        string
			contentType string
		}{
			{"/void", 200, "{}", "application/json"},
			{"/empty", 204, "", ""},
			{"/text", 202, "accepted", "text/plain; charset=utf-8"},
			{"/custom", 201, "<ok/>", "application/xml"},
			{"/gone", 410, "", ""},
		} {
			res, body := do(t, http.MethodPost, "/webhooks/channel/hook_chat"+tc.path, nil, nil)
			if res.StatusCode != tc.status || body != tc.body || res.Header.Get("Content-Type") != tc.contentType {
				t.Errorf("%s: answer = %d %q (%q), want %d %q (%q)", tc.path, res.StatusCode, body, res.Header.Get("Content-Type"), tc.status, tc.body, tc.contentType)
			}
			if tc.path == "/custom" && res.Header.Get("X-Extra") != "1" {
				t.Errorf("%s: the module's header was not sent: %v", tc.path, res.Header)
			}
		}
	})
	t.Run("a body over the limit is refused", func(t *testing.T) {
		res, _ := do(t, http.MethodPost, "/webhooks/channel/hook_chat/echo", bytes.Repeat([]byte("a"), MaxWebhookBodyBytes+1), nil)
		if res.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("a body one byte over the limit was answered %d, want 413", res.StatusCode)
		}
		// Sent in chunks, its length is not known before it is read.
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/webhooks/channel/hook_chat/echo", io.MultiReader(bytes.NewReader(bytes.Repeat([]byte("a"), MaxWebhookBodyBytes+1))))
		chunked, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		chunked.Body.Close()
		if chunked.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("a chunked body over the limit was answered %d, want 413", chunked.StatusCode)
		}
		res, body := do(t, http.MethodPost, "/webhooks/channel/hook_chat/echo", bytes.Repeat([]byte("a"), MaxWebhookBodyBytes), nil)
		if res.StatusCode != http.StatusOK || len(body) < MaxWebhookBodyBytes {
			t.Errorf("a body of exactly the limit was answered %d with %d bytes", res.StatusCode, len(body))
		}
	})
	t.Run("an unknown channel is not found", func(t *testing.T) {
		for _, path := range []string{"/webhooks/channel/other_chat", "/webhooks/channel/other_chat/echo", "/webhooks/channel/", "/webhooks"} {
			if res, _ := do(t, http.MethodPost, path, nil, nil); res.StatusCode != http.StatusNotFound {
				t.Errorf("%s was answered %d, want 404", path, res.StatusCode)
			}
		}
	})
	t.Run("a failure says nothing of the module's error", func(t *testing.T) {
		for _, path := range []string{"/throw", "/bad-status"} {
			res, body := do(t, http.MethodPost, "/webhooks/channel/hook_chat"+path, nil, nil)
			if res.StatusCode != http.StatusInternalServerError || strings.Contains(body, "sek_123") || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") {
				t.Errorf("%s: answer = %d %q (%s)", path, res.StatusCode, body, res.Header.Get("Content-Type"))
			}
		}
		if !strings.Contains(logs.String(), "plugin_channel_webhook_error") {
			t.Errorf("the failure was not logged: %s", logs.String())
		}
	})
	t.Run("a call that takes too long is cut off", func(t *testing.T) {
		old := webhookCallTimeout
		webhookCallTimeout = 150 * time.Millisecond
		defer func() { webhookCallTimeout = old }()
		started := time.Now()
		res, _ := do(t, http.MethodPost, "/webhooks/channel/hook_chat/slow", nil, nil)
		if res.StatusCode != http.StatusInternalServerError || time.Since(started) > 20*time.Second {
			t.Errorf("answer = %d after %s", res.StatusCode, time.Since(started))
		}
		// The module answers the next request.
		if res, body := do(t, http.MethodPost, "/webhooks/channel/hook_chat/void", nil, nil); res.StatusCode != http.StatusOK || body != "{}" {
			t.Errorf("after a cut-off call: %d %q", res.StatusCode, body)
		}
	})

	unregister()
	if res, _ := do(t, http.MethodPost, "/webhooks/channel/hook_chat/void", nil, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("a channel that stopped was answered %d, want 404", res.StatusCode)
	}
}

func webhookTestDeps(t *testing.T, reply string) (Dependencies, string) {
	t.Helper()
	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := llmClientFunc(func(context.Context, llm.Request) (llm.Result, error) {
		out, _ := json.Marshal(map[string]string{"type": "final", "output": reply})
		return llm.Result{Text: string(out)}, nil
	})
	return Dependencies{
		CommonDependencies: depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return logger, nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
			Registry:        func() *tools.Registry { return tools.NewRegistry() },
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: paths,
		},
	}, cacheDir
}

// A channel with the "webhook" capability, an onWebhook and no run goes online and stays up; a
// message that comes in by webhook is answered through sendText; when the channel stops, its
// webhook is gone.
func TestWebhookOnlyChannelRuns(t *testing.T) {
	var mu sync.Mutex
	var sent []SendTextRequest
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req SendTextRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		sent = append(sent, req)
		mu.Unlock()
		_, _ = io.WriteString(w, `{}`)
	}))
	defer service.Close()

	plugin, _ := writeTestPlugin(t, `{"name":"hookonly","channel":{"id":"hookonly_chat","entry":"channel.js","capabilities":["dm","webhook"]}}`,
		map[string]string{"channel.js": `
export async function onWebhook(host, req) {
  if (req.headers["x-sig"] !== "good") return { status: 401, body: "bad sig" };
  const m = JSON.parse(req.body);
  await host.deliver({ chatId: m.chat, messageId: m.id, senderId: m.from, text: m.text, interactionToken: req.headers["x-reply-token"] });
}
export async function sendText(host, req) {
  await host.fetch(host.config.url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(req) });
  return { messageId: "out-1" };
}
`})
	deps, cacheDir := webhookTestDeps(t, "answered by webhook")
	statuses := make(chan StatusReport, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:         plugin,
			Config:         map[string]any{"url": service.URL},
			FileCacheDir:   cacheDir,
			OnStatusChange: func(st StatusReport) { statuses <- st },
		})
	}()
	select {
	case st := <-statuses:
		if st.State != "online" {
			t.Fatalf("first status = %+v, want online", st)
		}
	case err := <-done:
		t.Fatalf("the channel stopped: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the channel did not go online")
	}

	post := func(sig string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/webhooks/channel/hookonly_chat/events", strings.NewReader(`{"chat":"c1","id":"m1","from":"u1","text":"hello"}`))
		req.Header.Set("X-Sig", sig)
		req.Header.Set("X-Reply-Token", "tok-7")
		rec := httptest.NewRecorder()
		WebhookHTTPHandler().ServeHTTP(rec, req)
		return rec
	}
	if rec := post("bad"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a bad signature was answered %d", rec.Code)
	}
	if rec := post("good"); rec.Code != http.StatusOK || rec.Body.String() != "{}" {
		t.Fatalf("a signed message was answered %d %q", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		got := append([]SendTextRequest(nil), sent...)
		mu.Unlock()
		if len(got) > 0 {
			if len(got) != 1 || got[0].ChatID != "c1" || got[0].Text != "answered by webhook" || got[0].InteractionToken != "tok-7" {
				t.Errorf("sent = %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the message was not answered")
		}
		time.Sleep(20 * time.Millisecond)
	}

	select {
	case err := <-done:
		t.Fatalf("a webhook-only channel stopped by itself: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the channel did not stop")
	}
	if _, ok := WebhookHandlerFor("hookonly_chat"); ok {
		t.Error("a stopped channel still takes webhook requests")
	}
	if rec := post("good"); rec.Code != http.StatusNotFound {
		t.Errorf("a stopped channel's webhook was answered %d, want 404", rec.Code)
	}
}

// What a module must export, and which channels take webhook requests.
func TestWebhookChannelRequirements(t *testing.T) {
	const withRun = `export async function run(host) { host.setStatus({ state: "online" }); for (;;) await host.sleep(1000); }
export function sendText() {}
`
	const hook = `export function onWebhook() {}
`
	for _, tc := range []struct {
		name, caps, module string
		wantErr            string
		takesWebhooks      bool
	}{
		{"webhook declared, run and onWebhook", `["dm","webhook"]`, withRun + hook, "", true},
		{"webhook declared, run only", `["dm","webhook"]`, withRun, "", false},
		{"webhook not declared, run and onWebhook", `["dm"]`, withRun + hook, "", false},
		{"webhook not declared, onWebhook only", `["dm"]`, hook, "must export a run(host) function", false},
		{"webhook declared, neither", `["dm","webhook"]`, "export function sendText() {}\n", "must export a run(host) or an onWebhook(host, req) function", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plugin, _ := writeTestPlugin(t, `{"name":"req","channel":{"id":"req_chat","entry":"channel.js","capabilities":`+tc.caps+`}}`,
				map[string]string{"channel.js": tc.module})
			if !plugin.Channel.HasCapability(plugins.ChannelCapWebhook) && strings.Contains(tc.caps, "webhook") {
				t.Fatal("the manifest's webhook capability was not read")
			}
			deps, cacheDir := webhookTestDeps(t, "ok")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ready := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				done <- runWithHooks(ctx, deps, RunOptions{Plugin: plugin, FileCacheDir: cacheDir}, nil, func() { close(ready) })
			}()
			select {
			case err := <-done:
				if tc.wantErr == "" || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Run = %v, want an error with %q", err, tc.wantErr)
				}
				return
			case <-ready:
				if tc.wantErr != "" {
					t.Fatalf("the channel started, want an error with %q", tc.wantErr)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the channel neither started nor failed")
			}
			if _, ok := WebhookHandlerFor("req_chat"); ok != tc.takesWebhooks {
				t.Errorf("takes webhook requests = %v, want %v", ok, tc.takesWebhooks)
			}
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run = %v", err)
			}
		})
	}
}
