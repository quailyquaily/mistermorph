package pluginchannel

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/contactsruntime"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type mapReader map[string]string

func (m mapReader) GetString(key string) string { return m[key] }

func writeTestPlugin(t *testing.T, manifestJSON string, files map[string]string) (*plugins.Plugin, string) {
	t.Helper()
	root := t.TempDir()
	dataDir := t.TempDir()
	manifestDir := filepath.Join(root, ".morph-plugin")
	if err := os.MkdirAll(manifestDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifestDir, "plugin.json"), []byte(manifestJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, src := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := plugins.Validate(root)
	if !res.OK() {
		t.Fatalf("plugin validation failed: %+v", res.Problems)
	}
	p, err := plugins.Load(root, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	return p, dataDir
}

func TestJSHostPrimitives(t *testing.T) {
	var uploadedFileName string
	var uploadedPayload string
	var uploadedBytes []byte
	var mu sync.Mutex

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"echo": r.Header.Get("X-Test")})
		case "/file.bin":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("PNG_DATA_12345"))
		case "/upload":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f, hdr, err := r.FormFile("files[0]")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer f.Close()
			raw, _ := io.ReadAll(f)
			mu.Lock()
			uploadedFileName = hdr.Filename
			uploadedPayload = r.FormValue("payload_json")
			uploadedBytes = raw
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"msg-up-1"}`))
		case "/ws":
			conn, err := upgrader.Upgrade(w, r)
			if err != nil {
				return
			}
			defer conn.Close()
			for {
				mt, msg, err := conn.ReadMessage()
				if err != nil {
					return
				}
				_ = conn.WriteMessage(mt, append([]byte("pong:"), msg...))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	manifest := `{
  "name": "test-prim",
  "description": "test primitives",
  "channel": {
    "id": "test_prim",
    "entry": "channel.js",
    "contact_prefixes": ["test_prim:", "test_prim_user:"],
    "capabilities": ["dm", "files"]
  }
}`
	plugin, dataDir := writeTestPlugin(t, manifest, map[string]string{
		"lib/helper.js": `export function tag(v) { return "helper:" + v; }`,
		"channel.js": `
import { tag } from "./lib/helper.js";

export default {
  async run(host) {},
  async exercise(host, req) {
    console.log("token check:", host.config.secret_token);
    const delayed = await new Promise((resolve) => setTimeout(() => resolve(tag("ok")), 15));
    let ticks = 0;
    await new Promise((resolve) => {
      const iv = setInterval(() => {
        ticks++;
        if (ticks >= 2) {
          clearInterval(iv);
          resolve();
        }
      }, 10);
    });
    const res = await host.fetch(req.baseUrl + "/json", { headers: { "X-Test": delayed } });
    const dl = await host.downloadToCache(req.baseUrl + "/file.bin", { fileName: "avatar.png" });
    const up = await host.uploadMultipart(req.baseUrl + "/upload", {
      fields: { payload_json: JSON.stringify({ caption: "hi" }) },
      fileField: "files[0]",
      filePath: dl.path,
      fileName: "sent.png",
      mimeType: "image/png"
    });
    const wsUrl = req.baseUrl.replace(/^http/, "ws") + "/ws";
    const ws = await host.openWebSocket(wsUrl);
    await ws.send("hello");
    let wsReply = "";
    for await (const frame of ws) {
      wsReply = frame;
      break;
    }
    await host.storage.set("cursor", "c-99");
    return {
      echo: res.json().echo,
      ticks,
      downloadedSize: dl.size,
      uploadId: up.json().id,
      wsReply,
      sha: host.crypto.sha256Base64URL("verifier"),
      hexLen: host.crypto.randomHex(8).length
    };
  }
};
`,
	})

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	cacheDir := t.TempDir()

	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:        plugin,
		Config:        map[string]any{"secret_token": "SUPER_SECRET_XYZ"},
		RedactSecrets: []string{"SUPER_SECRET_XYZ"},
		FileCacheDir:  cacheDir,
		Logger:        logger,
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	defer host.Close()

	var out struct {
		Echo           string `json:"echo"`
		Ticks          int    `json:"ticks"`
		DownloadedSize int64  `json:"downloadedSize"`
		UploadID       string `json:"uploadId"`
		WSReply        string `json:"wsReply"`
		SHA            string `json:"sha"`
		HexLen         int    `json:"hexLen"`
	}
	if err := host.CallHook(context.Background(), "exercise", map[string]any{"baseUrl": srv.URL}, &out); err != nil {
		t.Fatalf("CallHook(exercise): %v", err)
	}
	if out.Echo != "helper:ok" {
		t.Fatalf("echo = %q, want helper:ok", out.Echo)
	}
	if out.Ticks < 2 {
		t.Fatalf("ticks = %d, want >= 2", out.Ticks)
	}
	if out.DownloadedSize != int64(len("PNG_DATA_12345")) {
		t.Fatalf("downloadedSize = %d", out.DownloadedSize)
	}
	if out.UploadID != "msg-up-1" {
		t.Fatalf("uploadId = %q", out.UploadID)
	}
	if out.WSReply != "pong:hello" {
		t.Fatalf("wsReply = %q, want pong:hello", out.WSReply)
	}
	if out.HexLen != 16 || out.SHA == "" {
		t.Fatalf("crypto output unexpected: hexLen=%d sha=%q", out.HexLen, out.SHA)
	}

	mu.Lock()
	if uploadedFileName != "sent.png" || !strings.Contains(uploadedPayload, `"caption":"hi"`) || string(uploadedBytes) != "PNG_DATA_12345" {
		t.Fatalf("unexpected multipart upload: name=%q payload=%q bytes=%q", uploadedFileName, uploadedPayload, string(uploadedBytes))
	}
	mu.Unlock()

	if strings.Contains(logBuf.String(), "SUPER_SECRET_XYZ") {
		t.Fatalf("secret leaked in logs: %s", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in logs: %s", logBuf.String())
	}

	stateRaw, err := os.ReadFile(filepath.Join(dataDir, "channel_state.json"))
	if err != nil {
		t.Fatalf("read channel_state.json: %v", err)
	}
	if !strings.Contains(string(stateRaw), `"c-99"`) {
		t.Fatalf("persisted storage missing cursor: %s", string(stateRaw))
	}
}

type streamingStubLLM struct {
	mu    sync.Mutex
	calls int
}

func (s *streamingStubLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()

	lastMsg := ""
	if len(req.Messages) > 0 {
		lastMsg = req.Messages[len(req.Messages)-1].Content
	}
	if strings.Contains(lastMsg, "run guarded") && call == 1 {
		return llm.Result{
			ToolCalls: []llm.ToolCall{{
				ID:        "tc-1",
				Name:      "danger_op",
				Arguments: map[string]any{"target": "prod"},
			}},
		}, nil
	}
	if req.OnStream != nil {
		_ = req.OnStream(llm.StreamEvent{Delta: `{"type":"final","output":"streamed `})
		time.Sleep(15 * time.Millisecond)
		_ = req.OnStream(llm.StreamEvent{Delta: `answer"}`})
		_ = req.OnStream(llm.StreamEvent{Done: true})
	}
	return llm.Result{Text: `{"type":"final","output":"streamed answer"}`}, nil
}

type dangerTool struct{}

func (dangerTool) Name() string        { return "danger_op" }
func (dangerTool) Description() string { return "Needs approval" }
func (dangerTool) ParameterSchema() string {
	return `{"type":"object","properties":{"target":{"type":"string"}}}`
}
func (dangerTool) Execute(_ context.Context, _ map[string]any) (string, error) {
	return "danger_executed_ok", nil
}

func TestPluginChannelRuntimeEndToEnd(t *testing.T) {
	var recMu sync.Mutex
	var events []map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var item map[string]any
		_ = json.Unmarshal(raw, &item)
		if item == nil {
			item = map[string]any{}
		}
		item["_path"] = r.URL.Path
		recMu.Lock()
		events = append(events, item)
		idx := len(events)
		recMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"messageId": "m-" + string(rune('0'+idx))})
	}))
	defer srv.Close()

	manifest := `{
  "name": "mock-stream-chan",
  "description": "Mock streaming channel",
  "channel": {
    "id": "mock_chan",
    "entry": "channel.js",
    "contact_prefixes": ["mock_chan:", "mock_chan_user:"],
    "max_text_length": 2000,
    "stream_min_interval_ms": 5,
    "group_trigger_default": "strict",
    "capabilities": ["dm", "group", "files", "typing", "edit", "delete", "stream", "reactions", "approvals"]
  }
}`
	plugin, _ := writeTestPlugin(t, manifest, map[string]string{
		"channel.js": `
let seq = 1;
async function post(host, path, body) {
  const res = await host.fetch(host.config.url + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  return res.text ? res.json() : {};
}

export default {
  async run(host) {
    host.setStatus({ state: "running", account: "bot-1" });
    // 1. Unmentioned group message -> ignored under strict
    await host.deliver({
      chatId: "g-1",
      chatType: "group",
      messageId: "in-1",
      senderId: "u-1",
      senderName: "Alice",
      text: "hello everyone",
      mentionedSelf: false,
    });
    // 2. Mentioned group /id command -> answered
    await host.deliver({
      chatId: "g-1",
      chatType: "group",
      messageId: "in-2",
      senderId: "u-1",
      senderName: "Alice",
      text: "/id",
      mentionedSelf: true,
    });
    // 3. DM message -> streamed answer via sendText + editText
    await host.deliver({
      chatId: "dm-1",
      chatType: "dm",
      messageId: "in-3",
      senderId: "u-2",
      senderName: "Bob",
      text: "say hi",
    });
    while (true) {
      await host.sleep(200);
    }
  },
  async sendText(host, req) {
    await post(host, "/sendText", req);
    return { messageId: "out-" + (seq++) };
  },
  async editText(host, req) {
    await post(host, "/editText", req);
  },
  async deleteMessage(host, req) {
    await post(host, "/deleteMessage", req);
  },
  async sendProactive(host, req) {
    await post(host, "/sendProactive", req);
  },
  async sendApproval(host, req) {
    await post(host, "/sendApproval", req);
    setTimeout(() => {
      host.deliverApproval({ approvalId: req.approvalId, userId: "u-2", chatId: req.chatId, approved: true });
    }, 20);
    return { messageId: "appr-" + (seq++) };
  },
  async updateApproval(host, req) {
    await post(host, "/updateApproval", req);
  }
};
`,
	})

	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	stub := &streamingStubLLM{}

	guardDir := filepath.Join(stateDir, "guard")
	_ = os.MkdirAll(guardDir, 0o755)
	approvalStore, err := guard.NewFileApprovalStore(filepath.Join(guardDir, "approvals.json"), filepath.Join(guardDir, "locks"))
	if err != nil {
		t.Fatal(err)
	}
	g := guard.New(guard.Config{
		Enabled:   true,
		Approvals: guard.ApprovalsConfig{Enabled: true},
	}, nil, approvalStore)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := Dependencies{
		CommonDependencies: depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return logger, nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return stub, nil },
			Registry: func() *tools.Registry {
				reg := tools.NewRegistry()
				reg.Register(dangerTool{})
				return reg
			},
			Guard: func(*slog.Logger) (*guard.Guard, error) { return g, nil },
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: paths,
		},
	}
	store, err := daemonruntime.NewTaskViewForTarget("mock_chan", 10, daemonruntime.TaskViewConfig{
		TasksDir:   paths.TasksDir,
		JournalDir: paths.JournalDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:       plugin,
			Config:       map[string]any{"url": srv.URL},
			FileCacheDir: cacheDir,
			TaskStore:    store,
		})
	}()

	waitFor := func(desc string, fn func([]map[string]any) bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			recMu.Lock()
			snapshot := append([]map[string]any(nil), events...)
			recMu.Unlock()
			if fn(snapshot) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		recMu.Lock()
		defer recMu.Unlock()
		t.Fatalf("timed out waiting for %s; events=%+v", desc, events)
	}

	waitFor("/id command reply", func(evs []map[string]any) bool {
		for _, ev := range evs {
			if ev["_path"] == "/sendText" && ev["chatId"] == "g-1" && strings.Contains(asStr(ev["text"]), "chat_id=mock_chan:g-1") {
				return true
			}
		}
		return false
	})

	waitFor("DM streamed answer", func(evs []map[string]any) bool {
		for _, ev := range evs {
			if (ev["_path"] == "/sendText" || ev["_path"] == "/editText") && ev["chatId"] == "dm-1" && strings.Contains(asStr(ev["text"]), "streamed answer") {
				return true
			}
		}
		return false
	})

	// Verify proactive contacts_send routing through contactsruntime.RoutingSender + livesend!
	sender, err := contactsruntime.NewRoutingSender(ctx, contactsruntime.SenderOptions{})
	if err != nil {
		t.Fatalf("NewRoutingSender: %v", err)
	}
	defer sender.Close()
	contactsSvc := contacts.NewService(contacts.NewStoreInStateDir(paths.StateDir, paths.ContactsDir))
	outcome, err := contactsSvc.SendDecision(ctx, time.Now().UTC(), contacts.ShareDecision{
		ContactID:      "mock_chan_user:u-2",
		ItemID:         "item-proactive-1",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"proactive ping!"}`)),
		IdempotencyKey: "idem-proactive-1",
	}, sender)
	if err != nil || !outcome.Accepted || outcome.Deduped {
		t.Fatalf("SendDecision(mock_chan_user:u-2): outcome=%+v err=%v", outcome, err)
	}

	waitFor("proactive send", func(evs []map[string]any) bool {
		for _, ev := range evs {
			if ev["_path"] == "/sendProactive" && ev["target"] == "mock_chan_user:u-2" && ev["text"] == "proactive ping!" {
				return true
			}
		}
		return false
	})

	// Ensure unmentioned group message never produced an LLM reply to g-1.
	recMu.Lock()
	for _, ev := range events {
		if ev["chatId"] == "g-1" && strings.Contains(asStr(ev["text"]), "streamed answer") {
			recMu.Unlock()
			t.Fatalf("unmentioned group message unexpectedly triggered reply: %+v", ev)
		}
	}
	recMu.Unlock()

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

func asStr(v any) string {
	s, _ := v.(string)
	return s
}

func TestJSHostShortSecretRedactionAndStorageRollback(t *testing.T) {
	manifest := `{
  "name": "test-sec-store",
  "description": "test short secrets and storage rollback",
  "channel": {
    "id": "test_sec_store",
    "entry": "channel.js",
    "contact_prefixes": ["test_sec_store:"],
    "capabilities": ["dm"]
  }
}`
	plugin, dataDir := writeTestPlugin(t, manifest, map[string]string{
		"channel.js": `
export default {
  async run(host) {},
  async logSecrets(host) {
    console.log("short=" + host.config.short_sec + " letter=" + host.config.letter_sec + " long=" + host.config.long_sec);
    return { ok: true };
  },
  async setKey(host, req) {
    await host.storage.set(req.key, req.value);
    return { ok: true };
  },
  async deleteKey(host, req) {
    await host.storage.delete(req.key);
    return { ok: true };
  },
  async getKey(host, req) {
    return { value: await host.storage.get(req.key) };
  }
};
`,
	})

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin: plugin,
		Config: map[string]any{
			"short_sec":  "xy",
			"letter_sec": "E",
			"long_sec":   "LONG_SECRET_TOKEN",
		},
		RedactSecrets: []string{"xy", "E", "LONG_SECRET_TOKEN"},
		FileCacheDir:  t.TempDir(),
		Logger:        logger,
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	defer host.Close()

	if err := host.CallHook(context.Background(), "logSecrets", nil, nil); err != nil {
		t.Fatalf("logSecrets: %v", err)
	}
	logged := logBuf.String()
	if strings.Contains(logged, "short=xy") || strings.Contains(logged, "letter=E") || strings.Contains(logged, "LONG_SECRET_TOKEN") {
		t.Fatalf("short or long secret leaked in logs: %s", logged)
	}
	if strings.Contains(logged, "[R[REDACTED]") {
		t.Fatalf("single-char secret corrupted [REDACTED] marker: %s", logged)
	}
	if strings.Count(logged, "[REDACTED]") != 3 {
		t.Fatalf("expected 3 [REDACTED] replacements, got logs: %s", logged)
	}

	// Commit initial key to disk.
	if err := host.CallHook(context.Background(), "setKey", map[string]any{"key": "token", "value": "committed"}, nil); err != nil {
		t.Fatalf("initial setKey: %v", err)
	}

	// Force saveStorageFile failure by replacing channel_state.json.tmp with a non-empty directory.
	blockerDir := filepath.Join(dataDir, "channel_state.json.tmp")
	if err := os.MkdirAll(filepath.Join(blockerDir, "keep"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := host.CallHook(context.Background(), "setKey", map[string]any{"key": "token", "value": "uncommitted"}, nil); err == nil {
		t.Fatal("expected setKey to fail when storage write fails")
	}
	var got struct {
		Value any `json:"value"`
	}
	if err := host.CallHook(context.Background(), "getKey", map[string]any{"key": "token"}, &got); err != nil {
		t.Fatalf("getKey after failed set: %v", err)
	}
	if got.Value != "committed" {
		t.Fatalf("memory drifted after failed set: got %v, want committed", got.Value)
	}

	if err := host.CallHook(context.Background(), "deleteKey", map[string]any{"key": "token"}, nil); err == nil {
		t.Fatal("expected deleteKey to fail when storage write fails")
	}
	if err := host.CallHook(context.Background(), "getKey", map[string]any{"key": "token"}, &got); err != nil {
		t.Fatalf("getKey after failed delete: %v", err)
	}
	if got.Value != "committed" {
		t.Fatalf("memory drifted after failed delete: got %v, want committed", got.Value)
	}
}

func TestPluginChannelStrictUnsupportedDedupeRetryAndNonImageMedia(t *testing.T) {
	var recMu sync.Mutex
	var sentTexts []map[string]any
	var deliveryResults []map[string]any
	var seenPrompts []string
	var llmCalls atomic.Int32
	var routeFailures atomic.Int32
	routeFailures.Store(1) // First route resolution fails for msg-retry-1, second succeeds.

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/doc/notes.txt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("HELLO_DOC_CONTENT"))
		case "/sendText":
			raw, _ := io.ReadAll(r.Body)
			var item map[string]any
			_ = json.Unmarshal(raw, &item)
			recMu.Lock()
			sentTexts = append(sentTexts, item)
			recMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"messageId":"m-1"}`))
		case "/deliveryResult":
			raw, _ := io.ReadAll(r.Body)
			var item map[string]any
			_ = json.Unmarshal(raw, &item)
			recMu.Lock()
			deliveryResults = append(deliveryResults, item)
			recMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	manifest := `{
  "name": "mock-edge-chan",
  "description": "Mock edge behavior channel",
  "channel": {
    "id": "mock_edge",
    "entry": "channel.js",
    "contact_prefixes": ["mock_edge:", "mock_edge_user:"],
    "group_trigger_default": "strict",
    "capabilities": ["dm", "group", "files"]
  }
}`
	plugin, _ := writeTestPlugin(t, manifest, map[string]string{
		"channel.js": `
async function post(host, path, body) {
  await host.fetch(host.config.url + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

export default {
  async run(host) {
    // 1. Strict group message with unsupported=true and mentionedSelf=false -> MUST NOT reply!
    await host.deliver({
      chatId: "g-strict",
      chatType: "group",
      messageId: "g-unsup-unmentioned",
      senderId: "u-1",
      text: "",
      mentionedSelf: false,
      unsupported: true,
    });
    // 2. Strict group message with unsupported=true and mentionedSelf=true -> MUST reply unsupported.
    await host.deliver({
      chatId: "g-strict",
      chatType: "group",
      messageId: "g-unsup-mentioned",
      senderId: "u-1",
      text: "",
      mentionedSelf: true,
      unsupported: true,
    });
    // 3. DM message with unsupported=true -> MUST reply unsupported.
    await host.deliver({
      chatId: "dm-unsup",
      chatType: "dm",
      messageId: "dm-unsup-1",
      senderId: "u-1",
      text: "",
      unsupported: true,
    });
    // 4. Dedupe retry: attempt 1 fails in routing, attempt 2 succeeds, attempt 3 is deduped.
    for (let attempt = 1; attempt <= 3; attempt++) {
      let ok = true;
      let errMsg = "";
      try {
        await host.deliver({
          chatId: "dm-retry",
          chatType: "dm",
          messageId: "msg-retry-1",
          senderId: "u-2",
          text: "retryable task",
        });
      } catch (e) {
        ok = false;
        errMsg = String(e.message || e);
      }
      await post(host, "/deliveryResult", { attempt, ok, err: errMsg });
    }
    // 5. Non-image file attachment downloaded via fetchMedia.
    await host.deliver({
      chatId: "dm-file",
      chatType: "dm",
      messageId: "msg-file-1",
      senderId: "u-3",
      text: "read the attached document",
      media: [{
        id: "att-doc",
        url: host.config.url + "/doc/notes.txt",
        kind: "file",
        name: "notes.txt",
        mimeType: "text/plain",
        size: 17,
      }],
    });
    while (true) {
      await host.sleep(200);
    }
  },
  async fetchMedia(host, item) {
    return host.downloadToCache(item.url, { fileName: item.name });
  },
  async sendText(host, req) {
    await post(host, "/sendText", req);
    return { messageId: "out-1" };
  }
};
`,
	})

	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	stubLLM := llmClientFunc(func(_ context.Context, req llm.Request) (llm.Result, error) {
		llmCalls.Add(1)
		var joined strings.Builder
		for _, m := range req.Messages {
			joined.WriteString(m.Content)
			joined.WriteByte('\n')
		}
		recMu.Lock()
		seenPrompts = append(seenPrompts, joined.String())
		recMu.Unlock()
		return llm.Result{Text: `{"type":"final","output":"edge reply ok"}`}, nil
	})

	var bootstrapDone atomic.Bool
	deps := Dependencies{
		CommonDependencies: depsutil.CommonDependencies{
			Logger:     func() (*slog.Logger, error) { return logger, nil },
			LogOptions: func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) {
				if bootstrapDone.Load() && routeFailures.Add(-1) >= 0 {
					return llmutil.ResolvedRoute{}, errors.New("temporary route error")
				}
				return llmutil.ResolvedRoute{}, nil
			},
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return stubLLM, nil },
			Registry:        func() *tools.Registry { return tools.NewRegistry() },
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: paths,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runWithHooks(ctx, deps, RunOptions{
			Plugin:       plugin,
			Config:       map[string]any{"url": srv.URL},
			FileCacheDir: cacheDir,
		}, nil, func() {
			bootstrapDone.Store(true)
		})
	}()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		recMu.Lock()
		gotResults := len(deliveryResults) >= 3
		gotFileReply := false
		gotRetryReply := false
		for _, m := range sentTexts {
			if m["chatId"] == "dm-file" && strings.Contains(asStr(m["text"]), "edge reply ok") {
				gotFileReply = true
			}
			if m["chatId"] == "dm-retry" && strings.Contains(asStr(m["text"]), "edge reply ok") {
				gotRetryReply = true
			}
		}
		recMu.Unlock()
		if gotResults && gotFileReply && gotRetryReply {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	recMu.Lock()
	defer recMu.Unlock()

	// Verify strict+unsupported group rules:
	var gUnmentionedReplies, gMentionedReplies, dmUnsupReplies int
	for _, m := range sentTexts {
		switch m["replyTo"] {
		case "g-unsup-unmentioned":
			gUnmentionedReplies++
		case "g-unsup-mentioned":
			gMentionedReplies++
		case "dm-unsup-1":
			dmUnsupReplies++
		}
	}
	if gUnmentionedReplies != 0 {
		t.Fatalf("unmentioned unsupported group message produced %d replies, want 0", gUnmentionedReplies)
	}
	if gMentionedReplies != 1 {
		t.Fatalf("mentioned unsupported group message produced %d replies, want 1", gMentionedReplies)
	}
	if dmUnsupReplies != 1 {
		t.Fatalf("DM unsupported message produced %d replies, want 1", dmUnsupReplies)
	}

	// Verify dedupe retry contract: attempt 1 failed, attempt 2 succeeded, attempt 3 deduped -> only 2 total LLM calls (retry + file).
	if len(deliveryResults) != 3 {
		t.Fatalf("expected 3 delivery results, got %+v", deliveryResults)
	}
	if deliveryResults[0]["ok"] != false || deliveryResults[1]["ok"] != true || deliveryResults[2]["ok"] != true {
		t.Fatalf("unexpected deliveryResults = %+v", deliveryResults)
	}
	if got := llmCalls.Load(); got != 2 {
		t.Fatalf("llmCalls = %d, want 2 (1 for retried msg-retry-1, 1 for msg-file-1)", got)
	}

	// Verify non-image attachment was downloaded into cacheDir and referenced in LLM prompt!
	foundFilePrompt := false
	for _, p := range seenPrompts {
		if strings.Contains(p, "[attached file: notes.txt (") && strings.Contains(p, filepath.Join(cacheDir, "mock_edge")) {
			foundFilePrompt = true
			break
		}
	}
	if !foundFilePrompt {
		t.Fatalf("expected downloaded non-image attachment path in LLM prompt, got prompts=%+v", seenPrompts)
	}
}

type llmClientFunc func(context.Context, llm.Request) (llm.Result, error)

func (f llmClientFunc) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	return f(ctx, req)
}
