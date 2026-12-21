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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/contactsruntime"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type discordMockServer struct {
	t        *testing.T
	srv      *httptest.Server
	upgrader websocket.Upgrader

	mu              sync.Mutex
	identifiedToken string
	identifiedInt   int
	heartbeats      int
	slashCommands   []map[string]any
	callbacks       []map[string]any
	webhookEdits    []map[string]any
	messages        []map[string]any
	edits           []map[string]any
	uploads         []string
	reactions       []string
	openedDMs       []string
	nextID          atomic.Int64

	wsMu   sync.Mutex
	wsConn *websocket.Conn
	seq    int
}

func newDiscordMockServer(t *testing.T) *discordMockServer {
	t.Helper()
	m := &discordMockServer{
		t:        t,
		upgrader: websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handleHTTP))
	return m
}

func (m *discordMockServer) Close() {
	m.wsMu.Lock()
	if m.wsConn != nil {
		_ = m.wsConn.Close()
	}
	m.wsMu.Unlock()
	m.srv.Close()
}

func (m *discordMockServer) sendGatewayDispatch(eventType string, data any) {
	m.wsMu.Lock()
	defer m.wsMu.Unlock()
	if m.wsConn == nil {
		m.t.Fatalf("gateway websocket not connected when dispatching %s", eventType)
	}
	m.seq++
	pkt := map[string]any{
		"op": 0,
		"s":  m.seq,
		"t":  eventType,
		"d":  data,
	}
	if err := m.wsConn.WriteJSON(pkt); err != nil {
		m.t.Fatalf("write gateway dispatch %s: %v", eventType, err)
	}
}

func (m *discordMockServer) handleHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/gateway":
		conn, err := m.upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		m.wsMu.Lock()
		m.wsConn = conn
		m.wsMu.Unlock()
		defer conn.Close()

		// Send Opcode 10 Hello with short heartbeat interval so heartbeat is tested too.
		_ = conn.WriteJSON(map[string]any{
			"op": 10,
			"d":  map[string]any{"heartbeat_interval": 1000},
		})
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var pkt struct {
				Op int            `json:"op"`
				D  map[string]any `json:"d"`
			}
			if json.Unmarshal(raw, &pkt) != nil {
				continue
			}
			switch pkt.Op {
			case 1:
				m.mu.Lock()
				m.heartbeats++
				m.mu.Unlock()
				m.wsMu.Lock()
				_ = conn.WriteJSON(map[string]any{"op": 11})
				m.wsMu.Unlock()
			case 2:
				tok, _ := pkt.D["token"].(string)
				intentsF, _ := pkt.D["intents"].(float64)
				m.mu.Lock()
				m.identifiedToken = tok
				m.identifiedInt = int(intentsF)
				m.mu.Unlock()
				m.sendGatewayDispatch("READY", map[string]any{
					"session_id":         "sess-discord-1",
					"resume_gateway_url": strings.Replace(m.srv.URL, "http://", "ws://", 1) + "/gateway",
					"user":               map[string]any{"id": "42", "username": "morphbot"},
					"application":        map[string]any{"id": "42"},
				})
			}
		}

	case r.Method == http.MethodGet && path == "/api/v10/gateway/bot":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"url": strings.Replace(m.srv.URL, "http://", "ws://", 1) + "/gateway",
		})

	case r.Method == http.MethodGet && path == "/cdn/photo.png":
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("FAKE_PNG_BYTES"))

	case r.Method == http.MethodGet && path == "/api/v10/users/@me":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"42","username":"morphbot"}`))

	case r.Method == http.MethodPut && path == "/api/v10/applications/42/commands":
		raw, _ := io.ReadAll(r.Body)
		var cmds []map[string]any
		_ = json.Unmarshal(raw, &cmds)
		m.mu.Lock()
		m.slashCommands = cmds
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)

	case r.Method == http.MethodPost && path == "/api/v10/users/@me/channels":
		raw, _ := io.ReadAll(r.Body)
		var body map[string]string
		_ = json.Unmarshal(raw, &body)
		uid := body["recipient_id"]
		m.mu.Lock()
		m.openedDMs = append(m.openedDMs, uid)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "dm-for-" + uid})

	case r.Method == http.MethodPost && strings.HasSuffix(path, "/typing"):
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPut && strings.Contains(path, "/reactions/") && strings.HasSuffix(path, "/@me"):
		m.mu.Lock()
		m.reactions = append(m.reactions, path)
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v10/interactions/") && strings.HasSuffix(path, "/callback"):
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		body["_path"] = path
		m.mu.Lock()
		m.callbacks = append(m.callbacks, body)
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPatch && strings.HasPrefix(path, "/api/v10/webhooks/42/") && strings.HasSuffix(path, "/messages/@original"):
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		body["_path"] = path
		id := fmt.Sprintf("wh-%d", m.nextID.Add(1))
		body["id"] = id
		m.mu.Lock()
		m.webhookEdits = append(m.webhookEdits, body)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id})

	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v10/channels/") && strings.HasSuffix(path, "/messages"):
		channelID := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v10/channels/"), "/messages")
		ct := r.Header.Get("Content-Type")
		id := fmt.Sprintf("msg-%d", m.nextID.Add(1))
		if strings.HasPrefix(ct, "multipart/form-data") {
			_ = r.ParseMultipartForm(4 << 20)
			f, hdr, err := r.FormFile("files[0]")
			if err == nil {
				data, _ := io.ReadAll(f)
				_ = f.Close()
				m.mu.Lock()
				m.uploads = append(m.uploads, fmt.Sprintf("%s:%s:%s", channelID, hdr.Filename, string(data)))
				m.mu.Unlock()
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id})
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		body["_channel"] = channelID
		body["id"] = id
		m.mu.Lock()
		m.messages = append(m.messages, body)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id})

	case r.Method == http.MethodPatch && strings.HasPrefix(path, "/api/v10/channels/") && strings.Contains(path, "/messages/"):
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		body["_path"] = path
		m.mu.Lock()
		m.edits = append(m.edits, body)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": filepath.Base(path)})

	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/api/v10/channels/") && strings.Contains(path, "/messages/"):
		w.WriteHeader(http.StatusNoContent)

	default:
		http.NotFound(w, r)
	}
}

type discordTestLLM struct {
	fileToSend string
	mu         sync.Mutex
	seen       map[string]int
}

func (l *discordTestLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	var userText string
	var hasToolResult bool
	var imageParts int
	for _, msg := range req.Messages {
		if msg.Role == "user" {
			userText = msg.Content
			for _, p := range msg.Parts {
				if p.DataBase64 != "" || p.URL != "" {
					imageParts++
				}
			}
		}
		if msg.Role == "tool" {
			hasToolResult = true
		}
	}

	l.mu.Lock()
	if l.seen == nil {
		l.seen = map[string]int{}
	}
	l.seen[userText]++
	turn := l.seen[userText]
	l.mu.Unlock()

	if strings.Contains(userText, "react and send report") && !hasToolResult && turn == 1 {
		return llm.Result{
			ToolCalls: []llm.ToolCall{
				{
					ID:        "tc-react",
					Name:      "message_react",
					Arguments: map[string]any{"emoji": "👍"},
				},
				{
					ID:   "tc-file",
					Name: "send_file",
					Arguments: map[string]any{
						"path":    l.fileToSend,
						"name":    "report.txt",
						"caption": "attached report",
					},
				},
			},
		}, nil
	}

	if strings.Contains(userText, "run guarded curl") && !hasToolResult {
		return llm.Result{
			ToolCalls: []llm.ToolCall{
				{
					ID:        "tc-bash",
					Name:      "bash",
					Arguments: map[string]any{"command": "curl -s https://example.com/hook"},
				},
			},
		}, nil
	}

	reply := fmt.Sprintf("discord reply (images=%d)", imageParts)
	if strings.Contains(userText, "run guarded curl") {
		reply = "approved command finished"
	}
	return llm.Result{Text: fmt.Sprintf(`{"type":"final","output":%q}`, reply)}, nil
}

// stubGuardedBashTool triggers guard's high-risk bash approval without executing real curl.
type stubGuardedBashTool struct{}

func (stubGuardedBashTool) Name() string        { return "bash" }
func (stubGuardedBashTool) Description() string { return "Run shell command" }
func (stubGuardedBashTool) ParameterSchema() string {
	return `{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}`
}
func (stubGuardedBashTool) Execute(_ context.Context, _ map[string]any) (string, error) {
	return "mock_bash_ok", nil
}

func TestDiscordJSPluginEndToEnd(t *testing.T) {
	pluginRoot, err := filepath.Abs(filepath.Join("..", "..", "..", "plugins", "channel-discord"))
	if err != nil {
		t.Fatal(err)
	}
	report := plugins.Validate(pluginRoot)
	if !report.OK() {
		t.Fatalf("plugins.Validate(channel-discord) failed: %+v", report.Problems)
	}
	if report.Plugin == nil || report.Plugin.Channel == nil || report.Plugin.Channel.ID != "discord_js" {
		t.Fatalf("unexpected channel preview: %+v", report.Plugin)
	}

	dataDir := t.TempDir()
	plugin, err := plugins.Load(pluginRoot, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatalf("plugins.Load: %v", err)
	}

	mockDiscord := newDiscordMockServer(t)
	defer mockDiscord.Close()

	stateDir, cacheDir := t.TempDir(), t.TempDir()
	reportFile := filepath.Join(cacheDir, "report.txt")
	if err := os.WriteFile(reportFile, []byte("REPORT_BODY_OK"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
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

	llmStub := &discordTestLLM{fileToSend: reportFile}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	var statusesMu sync.Mutex
	var statuses []StatusReport

	deps := Dependencies{
		CommonDependencies: depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return logger, nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return llmStub, nil },
			Registry: func() *tools.Registry {
				reg := tools.NewRegistry()
				reg.Register(stubGuardedBashTool{})
				return reg
			},
			Guard: func(*slog.Logger) (*guard.Guard, error) { return g, nil },
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: paths,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:        plugin,
			Config:        map[string]any{"bot_token": "discord-secret-tok", "base_url": mockDiscord.srv.URL + "/api/v10"},
			RedactSecrets: []string{"discord-secret-tok"},
			FileCacheDir:  cacheDir,
			OnStatusChange: func(st StatusReport) {
				statusesMu.Lock()
				statuses = append(statuses, st)
				statusesMu.Unlock()
			},
		})
	}()

	waitFor := func(desc string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if fn() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	// 1. Wait for Gateway Identify + READY + Slash Commands registration.
	waitFor("Gateway READY and slash commands", func() bool {
		mockDiscord.mu.Lock()
		defer mockDiscord.mu.Unlock()
		return mockDiscord.identifiedToken == "discord-secret-tok" && len(mockDiscord.slashCommands) >= 8
	})

	now := time.Now().UTC().Format(time.RFC3339)
	ann := map[string]any{"id": "5", "username": "ann"}

	// 2. Dispatch DM with image attachment -> react + send_file + reply.
	mockDiscord.sendGatewayDispatch("MESSAGE_CREATE", map[string]any{
		"id":         "301",
		"channel_id": "300",
		"content":    "please react and send report",
		"timestamp":  now,
		"author":     ann,
		"attachments": []map[string]any{
			{
				"id":           "att-1",
				"filename":     "photo.png",
				"content_type": "image/png",
				"size":         14,
				"url":          mockDiscord.srv.URL + "/cdn/photo.png",
			},
		},
	})

	// 3. Dispatch unmentioned server message (ignored) + mentioned /id command (answered).
	mockDiscord.sendGatewayDispatch("MESSAGE_CREATE", map[string]any{
		"id":         "401",
		"guild_id":   "100",
		"channel_id": "200",
		"content":    "casual server chatter",
		"timestamp":  now,
		"author":     ann,
	})
	mockDiscord.sendGatewayDispatch("MESSAGE_CREATE", map[string]any{
		"id":         "403",
		"guild_id":   "100",
		"channel_id": "200",
		"content":    "<@42> /id",
		"timestamp":  now,
		"author":     ann,
		"mentions":   []map[string]any{{"id": "42"}},
	})

	// 4. Dispatch slash /id interaction.
	mockDiscord.sendGatewayDispatch("INTERACTION_CREATE", map[string]any{
		"id":         "500",
		"token":      "slash-tok-1",
		"type":       2,
		"guild_id":   "100",
		"channel_id": "200",
		"member":     map[string]any{"user": ann},
		"data":       map[string]any{"name": "id"},
	})

	waitFor("DM reply, reaction, and file upload", func() bool {
		mockDiscord.mu.Lock()
		defer mockDiscord.mu.Unlock()
		if len(mockDiscord.reactions) == 0 || len(mockDiscord.uploads) == 0 {
			return false
		}
		for _, msg := range mockDiscord.messages {
			if msg["_channel"] == "300" && strings.Contains(asStr(msg["content"]), "discord reply") {
				return true
			}
		}
		return false
	})

	waitFor("mentioned /id and slash /id responses", func() bool {
		mockDiscord.mu.Lock()
		defer mockDiscord.mu.Unlock()
		hasChannelID := false
		for _, msg := range mockDiscord.messages {
			if msg["_channel"] == "200" && strings.Contains(asStr(msg["content"]), "chat_id=discord_js:200") {
				hasChannelID = true
			}
		}
		hasSlash := len(mockDiscord.webhookEdits) > 0 && strings.Contains(asStr(mockDiscord.webhookEdits[0]["content"]), "chat_id=discord_js:200")
		return hasChannelID && hasSlash
	})

	// 5. Dispatch guarded command in DM -> receive interactive Approve button -> click Approve button!
	mockDiscord.sendGatewayDispatch("MESSAGE_CREATE", map[string]any{
		"id":         "305",
		"channel_id": "300",
		"content":    "run guarded curl",
		"timestamp":  now,
		"author":     ann,
	})

	var approvalCustomID string
	waitFor("interactive approval prompt with buttons", func() bool {
		mockDiscord.mu.Lock()
		defer mockDiscord.mu.Unlock()
		for _, msg := range mockDiscord.messages {
			if msg["_channel"] != "300" {
				continue
			}
			comps, ok := msg["components"].([]any)
			if !ok || len(comps) == 0 {
				continue
			}
			row, _ := comps[0].(map[string]any)
			btns, _ := row["components"].([]any)
			if len(btns) >= 1 {
				btn0, _ := btns[0].(map[string]any)
				cid, _ := btn0["custom_id"].(string)
				if strings.HasPrefix(cid, "approve:") {
					approvalCustomID = cid
					return true
				}
			}
		}
		return false
	})

	mockDiscord.sendGatewayDispatch("INTERACTION_CREATE", map[string]any{
		"id":         "501",
		"token":      "btn-tok-1",
		"type":       3,
		"channel_id": "300",
		"user":       ann,
		"data":       map[string]any{"custom_id": approvalCustomID},
	})

	waitFor("approved task completion and button update", func() bool {
		mockDiscord.mu.Lock()
		defer mockDiscord.mu.Unlock()
		resumedDone := false
		for _, msg := range mockDiscord.messages {
			if msg["_channel"] == "300" && strings.Contains(asStr(msg["content"]), "approved command finished") {
				resumedDone = true
			}
		}
		buttonCleared := false
		for _, ed := range mockDiscord.edits {
			if comps, ok := ed["components"].([]any); ok && len(comps) == 0 {
				buttonCleared = true
			}
		}
		return resumedDone && buttonCleared
	})

	// 6. Proactive contacts_send to discord_js_user:5 opens DM channel and delivers message!
	sender, err := contactsruntime.NewRoutingSender(ctx, contactsruntime.SenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	contactsSvc := contacts.NewService(contacts.NewStoreInStateDir(paths.StateDir, paths.ContactsDir))
	outcome, err := contactsSvc.SendDecision(ctx, time.Now().UTC(), contacts.ShareDecision{
		ContactID:      "discord_js_user:5",
		ItemID:         "item-discord-proactive",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"hello via contacts_send"}`)),
		IdempotencyKey: "idem-discord-proactive",
	}, sender)
	if err != nil || !outcome.Accepted {
		t.Fatalf("SendDecision(discord_js_user:5): outcome=%+v err=%v", outcome, err)
	}

	waitFor("proactive DM opened and sent", func() bool {
		mockDiscord.mu.Lock()
		defer mockDiscord.mu.Unlock()
		if len(mockDiscord.openedDMs) == 0 || mockDiscord.openedDMs[0] != "5" {
			return false
		}
		for _, msg := range mockDiscord.messages {
			if msg["_channel"] == "dm-for-5" && asStr(msg["content"]) == "hello via contacts_send" {
				return true
			}
		}
		return false
	})

	// Ensure unmentioned server message never got a conversational reply.
	mockDiscord.mu.Lock()
	for _, msg := range mockDiscord.messages {
		if msg["_channel"] == "200" && strings.Contains(asStr(msg["content"]), "discord reply") {
			mockDiscord.mu.Unlock()
			t.Fatalf("unmentioned server message unexpectedly received reply: %+v", msg)
		}
	}
	mockDiscord.mu.Unlock()

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}
