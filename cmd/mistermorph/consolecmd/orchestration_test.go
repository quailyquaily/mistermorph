package consolecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/pluginjs"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/viper"
)

type orchTestLLM struct {
	mu          sync.Mutex
	requests    []string
	models      []string
	toolNames   [][]string
	latchEnter  chan struct{}
	latchGate   chan struct{}
	customReply string
}

func newOrchTestLLM() *orchTestLLM {
	return &orchTestLLM{
		latchEnter: make(chan struct{}, 8),
		latchGate:  make(chan struct{}),
	}
}

func (p *orchTestLLM) resetLatch() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.latchEnter = make(chan struct{}, 8)
	p.latchGate = make(chan struct{})
}

func (p *orchTestLLM) releaseLatch() {
	p.mu.Lock()
	ch := p.latchGate
	p.mu.Unlock()
	select {
	case <-ch:
	default:
		close(ch)
	}
}

func (p *orchTestLLM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var req struct {
		Model    string            `json:"model"`
		Messages []json.RawMessage `json:"messages"`
		Tools    []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
		Stream bool `json:"stream"`
	}
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	msgs := make([]llm.Message, len(req.Messages))
	for i, raw := range req.Messages {
		_ = json.Unmarshal(raw, &msgs[i])
	}
	rawMsgs, _ := json.Marshal(msgs)
	output := `{"title":"Worker","icon":"code"}`

	if strings.Contains(string(rawMsgs), "console_task_id") && len(msgs) > 0 {
		offered := make([]string, 0, len(req.Tools))
		for _, tool := range req.Tools {
			if name := strings.TrimSpace(tool.Function.Name); name != "" {
				offered = append(offered, name)
			}
		}
		p.mu.Lock()
		p.requests = append(p.requests, string(rawMsgs))
		p.models = append(p.models, req.Model)
		p.toolNames = append(p.toolNames, offered)
		enterCh := p.latchEnter
		gateCh := p.latchGate
		customReply := p.customReply
		p.mu.Unlock()

		userText := ""
		toolResults := 0
		for _, m := range msgs {
			if m.Role == "tool" {
				toolResults++
			}
		}
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" {
				userText = msgs[i].Content
				break
			}
		}

		switch {
		case strings.Contains(userText, "LATCH_BLOCK"):
			select {
			case enterCh <- struct{}{}:
			default:
			}
			select {
			case <-gateCh:
			case <-r.Context().Done():
				return
			}
			reply := "latch completed"
			if customReply != "" {
				reply = customReply
			}
			output = fmt.Sprintf(`{"type":"final","output":%q,"is_lightweight":false}`, reply)

		case strings.Contains(userText, "ASK_QUESTION") && toolResults == 0:
			writeSoloToolCall(w, "ask_user", `{"question":"Which environment? Need Bearer supersecretbearertoken12345","options":["staging","prod"]}`)
			return

		case strings.Contains(userText, "ASK_QUESTION") && toolResults > 0:
			output = `{"type":"final","output":"question answered","is_lightweight":false}`

		case strings.Contains(userText, "FORCE_INSTALL_CALL") && toolResults == 0:
			writeSoloToolCall(w, "plugin_install_preview", `{"source":"https://example.com/plugin"}`)
			return

		case strings.Contains(userText, "FORCE_INSTALL_CALL") && toolResults > 0:
			output = fmt.Sprintf(`{"type":"final","output":%q,"is_lightweight":false}`, "after-install-attempt: "+string(rawMsgs))

		default:
			reply := "done: " + strings.TrimSpace(userText)
			if customReply != "" {
				reply = customReply
			}
			output = fmt.Sprintf(`{"type":"final","output":%q,"is_lightweight":false}`, reply)
		}
	}

	usageObj := map[string]any{
		"prompt_tokens":     120,
		"completion_tokens": 30,
		"total_tokens":      150,
	}
	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		chunk, _ := json.Marshal(map[string]any{
			"id":     "fake-orch",
			"object": "chat.completion.chunk",
			"model":  req.Model,
			"choices": []any{
				map[string]any{
					"index":         0,
					"delta":         map[string]string{"content": output},
					"finish_reason": "stop",
				},
			},
			"usage": usageObj,
		})
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":    "fake-orch",
		"model": req.Model,
		"choices": []any{
			map[string]any{
				"index":         0,
				"message":       map[string]string{"role": "assistant", "content": output},
				"finish_reason": "stop",
			},
		},
		"usage": usageObj,
	})
}

type orchHarness struct {
	rt       *consoleLocalRuntime
	client   sharedTopicsHTTPClient
	provider *orchTestLLM
	stateDir string
	wsDir    string
}

func (c sharedTopicsHTTPClient) call(method, path string, body any) (int, string) {
	c.t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, c.base+path, bytes.NewReader(data))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func newOrchHarness(t *testing.T, configure func(stateDir string, reader *viper.Viper)) orchHarness {
	t.Helper()
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	wsDir := t.TempDir()

	provider := newOrchTestLLM()
	fakeLLM := httptest.NewServer(provider)
	t.Cleanup(fakeLLM.Close)
	t.Cleanup(provider.releaseLatch)

	reader := consoleRuntimeBoundaryReader(stateDir, cacheDir)
	reader.Set("workspace_dir", wsDir)
	reader.Set("llm.provider", "openai")
	reader.Set("llm.model", "gpt-4o-mini")
	reader.Set("llm.endpoint", fakeLLM.URL+"/v1")
	reader.Set("llm.api_key", "sk-secret-main-llm-key-987654")
	reader.Set("llm.request_timeout", "10s")
	reader.Set("logging.file.enabled", false)
	if configure != nil {
		configure(stateDir, reader)
	}

	oldLogger := slog.Default()
	rt, err := newConsoleLocalRuntime(serveConfig{}, reader)
	if err != nil {
		t.Fatalf("newConsoleLocalRuntime: %v", err)
	}
	t.Cleanup(func() {
		provider.releaseLatch()
		rt.Close()
		rt.soloSyncs.Wait()
		slog.SetDefault(oldLogger)
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.StripPrefix("/runtime", rt.currentHandler()).ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)

	return orchHarness{
		rt:       rt,
		client:   sharedTopicsHTTPClient{t: t, base: srv.URL + "/runtime", token: rt.currentAuthToken(), http: &http.Client{Transport: transport, Timeout: 15 * time.Second}},
		provider: provider,
		stateDir: stateDir,
		wsDir:    wsDir,
	}
}

func installTestPlugin(t *testing.T, stateDir, name, manifestJSON string, extraFiles map[string]string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".morph-plugin", "plugin.json"), []byte(manifestJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, content := range extraFiles {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := plugins.NewStore(stateDir).Install(context.Background(), plugins.InstallOptions{
		Source:     dir,
		FromPerson: true,
	}); err != nil {
		t.Fatalf("Install(%s): %v", name, err)
	}
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Test Repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")
	return repo
}

func TestOrchestrationHTTPGateRefusesMissingDisabledAndUndeclaredPlugins(t *testing.T) {
	h := newOrchHarness(t, func(stateDir string, _ *viper.Viper) {
		installTestPlugin(t, stateDir, "swarm", `{"name":"swarm","capabilities":["orchestration"]}`, nil)
		installTestPlugin(t, stateDir, "canvas-only", `{"name":"canvas-only","capabilities":["workspace"]}`, nil)
		installTestPlugin(t, stateDir, "disabled-orch", `{"name":"disabled-orch","capabilities":["orchestration"]}`, nil)
		if err := plugins.NewStore(stateDir).SetEnabled("disabled-orch", false); err != nil {
			t.Fatal(err)
		}
	})

	for _, badPlugin := range []string{"", "nonexistent", "canvas-only", "disabled-orch"} {
		for _, tc := range []struct {
			method string
			path   string
			body   any
		}{
			{http.MethodPost, "/plugins/orchestration/topics", map[string]any{"plugin": badPlugin, "title": "Should Not Exist"}},
			{http.MethodPost, "/plugins/orchestration/send", map[string]any{"plugin": badPlugin, "session_id": "console:default", "text": "hi"}},
			{http.MethodPost, "/plugins/orchestration/status", map[string]any{"plugin": badPlugin, "sessions": []string{"console:default"}}},
			{http.MethodGet, "/plugins/orchestration/messages?plugin=" + badPlugin + "&session_id=console:default", nil},
			{http.MethodPost, "/plugins/orchestration/stop", map[string]any{"plugin": badPlugin, "session_id": "console:default"}},
		} {
			code, raw := h.client.call(tc.method, tc.path, tc.body)
			if code != http.StatusForbidden {
				t.Fatalf("plugin=%q %s %s status=%d body=%s, want 403", badPlugin, tc.method, tc.path, code, raw)
			}
			var errResp struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(raw), &errResp); err != nil || errResp.Code != plugins.ErrCodeCapabilityNotDeclared {
				t.Fatalf("plugin=%q %s %s body=%s, want code=%q", badPlugin, tc.method, tc.path, raw, plugins.ErrCodeCapabilityNotDeclared)
			}
		}
	}

	// Verify zero topics were created by any of the refused calls.
	if topics := h.rt.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 20}); len(topics) != 0 {
		t.Fatalf("expected 0 topics after refused orchestration calls, got %+v", topics)
	}
}

func TestOrchestrationDoorbellAtomicIdleDelivery(t *testing.T) {
	h := newOrchHarness(t, func(stateDir string, _ *viper.Viper) {
		installTestPlugin(t, stateDir, "board", `{"name":"board","capabilities":["orchestration"]}`, nil)
	})

	var nowMu sync.Mutex
	fakeNow := time.Now().UTC()
	h.rt.orchestrationNow = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return fakeNow
	}
	advanceClock := func(d time.Duration) {
		nowMu.Lock()
		fakeNow = fakeNow.Add(d)
		nowMu.Unlock()
	}

	// 1. Create worker topic with a latch-blocked initial task.
	var created plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin: "board",
		Title:  "Doorbell Worker",
		Task:   "LATCH_BLOCK initial work",
	}, &created)
	if created.TopicID == "" || created.SessionID != "console:"+created.TopicID || created.TaskID == "" {
		t.Fatalf("unexpected create response: %+v", created)
	}

	// Wait until the worker enters the fake LLM handler (strictly running).
	select {
	case <-h.provider.latchEnter:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for LATCH_BLOCK run to enter LLM")
	}

	countTopicTasks := func() int {
		return len(h.rt.store.List(daemonruntime.TaskListOptions{TopicID: created.TopicID, Limit: 50}))
	}

	// 2. Doorbell send while running -> 200 {delivered: false, reason: "running", state: "running"} and nothing submitted.
	var sendRunning plugins.OrchestrationSendResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/send", plugins.OrchestrationSendRequest{
		Plugin:       "board",
		SessionID:    created.SessionID,
		Text:         "should not barge in while running",
		OnlyIfIdleMS: 4000,
	}, &sendRunning)
	if sendRunning.Delivered || sendRunning.Reason != "running" || sendRunning.State != "running" {
		t.Fatalf("doorbell while running = %+v, want delivered=false reason=running state=running", sendRunning)
	}
	if got := countTopicTasks(); got != 1 {
		t.Fatalf("tasks in topic after rejected running doorbell = %d, want 1", got)
	}

	// Release the running task and wait for it to finish.
	h.provider.releaseLatch()
	doneTask := waitConsoleTaskTerminal(t, h.client, created.TaskID)
	if doneTask.Status != daemonruntime.TaskDone {
		t.Fatalf("initial task status = %s, error = %s", doneTask.Status, doneTask.Error)
	}
	settledTime := time.Now().UTC()
	if doneTask.FinishedAt != nil {
		settledTime = doneTask.FinishedAt.UTC()
	}
	nowMu.Lock()
	fakeNow = settledTime.Add(1500 * time.Millisecond) // 1.5s < 4s settle window
	nowMu.Unlock()

	// 3. Doorbell send inside 4s settle window -> 200 {delivered: false, reason: "settling", state: "done"} and nothing submitted.
	var sendSettling plugins.OrchestrationSendResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/send", plugins.OrchestrationSendRequest{
		Plugin:       "board",
		SessionID:    created.SessionID,
		Text:         "should hold during settle window",
		OnlyIfIdleMS: 4000,
	}, &sendSettling)
	if sendSettling.Delivered || sendSettling.Reason != "settling" || sendSettling.State != "done" {
		t.Fatalf("doorbell inside settle window = %+v, want delivered=false reason=settling state=done", sendSettling)
	}
	if got := countTopicTasks(); got != 1 {
		t.Fatalf("tasks in topic after settling doorbell = %d, want 1", got)
	}

	// 4. Advance past 4s settle window -> delivered: true! Submit ASK_QUESTION to test waiting state next.
	advanceClock(3500 * time.Millisecond) // now 5.0s >= 4.0s
	var sendDelivered plugins.OrchestrationSendResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/send", plugins.OrchestrationSendRequest{
		Plugin:       "board",
		SessionID:    created.SessionID,
		Text:         "ASK_QUESTION",
		OnlyIfIdleMS: 4000,
	}, &sendDelivered)
	if !sendDelivered.Delivered || sendDelivered.TaskID == "" || sendDelivered.SessionID != created.SessionID {
		t.Fatalf("doorbell after settle window = %+v, want delivered=true", sendDelivered)
	}
	if got := countTopicTasks(); got != 2 {
		t.Fatalf("tasks in topic after delivered doorbell = %d, want 2", got)
	}

	// Wait until the topic enters "waiting" (on ask_user).
	deadline := time.Now().Add(5 * time.Second)
	var waitingStatus plugins.OrchestrationSessionStatus
	for time.Now().Before(deadline) {
		var stResp plugins.OrchestrationStatusResponse
		h.client.ok(http.MethodPost, "/plugins/orchestration/status", plugins.OrchestrationStatusRequest{
			Plugin:   "board",
			Sessions: []string{created.SessionID},
		}, &stResp)
		st := stResp.Sessions[created.SessionID]
		if st.State == "waiting" {
			waitingStatus = st
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if waitingStatus.State != "waiting" || waitingStatus.WaitingKind != "question" {
		t.Fatalf("expected waiting/question status, got %+v", waitingStatus)
	}
	// Verify Bearer token in ask_summary was redacted!
	if strings.Contains(waitingStatus.AskSummary, "supersecretbearertoken12345") || !strings.Contains(waitingStatus.AskSummary, "Which environment?") {
		t.Fatalf("ask_summary should contain question text with Bearer token redacted, got %q", waitingStatus.AskSummary)
	}

	// 5. Doorbell send while waiting -> 200 {delivered: false, reason: "waiting", state: "waiting"} and nothing submitted.
	advanceClock(10 * time.Second)
	var sendWaiting plugins.OrchestrationSendResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/send", plugins.OrchestrationSendRequest{
		Plugin:       "board",
		SessionID:    created.SessionID,
		Text:         "should not barge into waiting question",
		OnlyIfIdleMS: 4000,
	}, &sendWaiting)
	if sendWaiting.Delivered || sendWaiting.Reason != "waiting" || sendWaiting.State != "waiting" {
		t.Fatalf("doorbell while waiting = %+v, want delivered=false reason=waiting state=waiting", sendWaiting)
	}
	if got := countTopicTasks(); got != 2 {
		t.Fatalf("tasks in topic after waiting doorbell = %d, want 2", got)
	}

	// Stop the waiting task cleanly via orchestration stop.
	var stopped plugins.OrchestrationStopResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/stop", plugins.OrchestrationStopRequest{
		Plugin:    "board",
		SessionID: created.SessionID,
	}, &stopped)
	if !stopped.Stopped {
		t.Fatalf("expected stopped=true on waiting task, got %+v", stopped)
	}
	waitConsoleTaskTerminal(t, h.client, sendDelivered.TaskID)
}

func TestOrchestrationQualifiedRoleToolsModelProfileWorktreeAndDirectCoder(t *testing.T) {
	installFakeConsoleCoderCommand(t)
	gitRepo := initTempGitRepo(t)
	nonGitDir := t.TempDir()

	h := newOrchHarness(t, func(stateDir string, reader *viper.Viper) {
		// Configure a different global avatars.role_set ("crew") to prove plugin:<plugin>/<role>
		// works regardless of avatars.role_set and never falls back to it on bad refs.
		if _, err := rolesets.ForStateDir(stateDir).Replace(context.Background(), append(rolesets.Templates(), rolesets.Set{
			ID: "crew", Name: "Crew", Roles: []rolesets.Role{
				{ID: "lead", Name: "Lead", UseWhen: "Global lead.", Prompt: "GLOBAL-CREW-LEAD-PROMPT"},
			},
		})); err != nil {
			t.Fatal(err)
		}
		reader.Set("avatars.role_set", "crew")
		reader.Set("llm.profiles", map[string]any{
			"reviewer_fast": map[string]any{
				"provider": "openai",
				"model":    "gpt-4.1-nano",
				"endpoint": reader.GetString("llm.endpoint"),
				"api_key":  reader.GetString("llm.api_key"),
			},
		})

		installTestPlugin(t, stateDir, "legion", `{"name":"legion","capabilities":["orchestration"]}`, map[string]string{
			"agents/inspector.md":    "---\nname: Inspector\ndescription: Read-only code inspector.\ntools: Read\nmodel_profile: reviewer_fast\n---\nINSPECTOR-ROLE-PROMPT: read only and audit.\n",
			"agents/claude-fixer.md": "---\nname: Claude Fixer\ndescription: Runs Claude CLI.\nmodel_profile: coder:claude\n---\nCLAUDE-FIXER-ROLE-PROMPT: fix minimal lines.\n",
		})
		installTestPlugin(t, stateDir, "disabled-pack", `{"name":"disabled-pack"}`, map[string]string{
			"agents/ghost.md": "---\nname: Ghost\n---\nGHOST\n",
		})
		if err := plugins.NewStore(stateDir).SetEnabled("disabled-pack", false); err != nil {
			t.Fatal(err)
		}
	})

	// 1. Unknown / disabled / malformed qualified role refs MUST return 400 and never fall back to "crew".
	for _, badRole := range []string{"plugin:legion/missing", "plugin:disabled-pack/ghost", "plugin:unknown/inspector", "bad/ref/extra"} {
		code, raw := h.client.call(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
			Plugin: "legion",
			Title:  "Bad Role",
			Role:   badRole,
		})
		if code != http.StatusBadRequest {
			t.Fatalf("bad role %q returned HTTP %d (%s), want 400", badRole, code, raw)
		}
	}

	// 2. Non-git directory with worktree:"new" returns 400.
	code, raw := h.client.call(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin:    "legion",
		Title:     "Bad Worktree",
		Workspace: nonGitDir,
		Worktree:  "new",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("non-git worktree:new returned HTTP %d (%s), want 400", code, raw)
	}

	// 3. Native topic with qualified role plugin:legion/inspector (prompt + tools: Read + model_profile: reviewer_fast) + attach_plugins.
	var nativeTopic plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin:        "legion",
		Title:         "Native Inspector",
		Workspace:     gitRepo,
		Role:          "plugin:legion/inspector",
		AttachPlugins: []string{"legion"},
		Task:          "inspect repository",
	}, &nativeTopic)
	waitConsoleTaskTerminal(t, h.client, nativeTopic.TaskID)

	storedNative, ok := h.rt.store.GetTopic(nativeTopic.TopicID)
	if !ok || storedNative == nil {
		t.Fatalf("native topic %s missing", nativeTopic.TopicID)
	}
	if storedNative.Avatar == nil || storedNative.Avatar.RoleSet != "plugin:legion" || storedNative.Avatar.Role != "inspector" {
		t.Fatalf("native topic avatar = %+v, want plugin:legion/inspector", storedNative.Avatar)
	}
	if !slices.Equal(storedNative.Plugins, []string{"legion"}) {
		t.Fatalf("attach_plugins stored = %v, want [legion]", storedNative.Plugins)
	}

	h.provider.mu.Lock()
	reqCount := len(h.provider.requests)
	lastReq := h.provider.requests[reqCount-1]
	lastModel := h.provider.models[reqCount-1]
	lastTools := append([]string(nil), h.provider.toolNames[reqCount-1]...)
	h.provider.mu.Unlock()

	if !strings.Contains(lastReq, "INSPECTOR-ROLE-PROMPT: read only and audit.") || strings.Contains(lastReq, "GLOBAL-CREW-LEAD-PROMPT") {
		t.Fatalf("native topic prompt mismatch: %s", lastReq)
	}
	if lastModel != "gpt-4.1-nano" {
		t.Fatalf("native topic ran on model %q, want reviewer_fast's gpt-4.1-nano", lastModel)
	}
	if !slices.Contains(lastTools, "read_file") || slices.Contains(lastTools, "bash") || slices.Contains(lastTools, "write_file") || slices.Contains(lastTools, "spawn") {
		t.Fatalf("role tools allowlist [read_file] not enforced; offered tools = %v", lastTools)
	}

	// 4. Direct-coder topic via role's coder:claude model_profile + worktree:"new" in temp git repo.
	var coderTopic plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin:    "legion",
		Title:     "Coder Worktree Fixer",
		Workspace: gitRepo,
		Worktree:  "new",
		Role:      "plugin:legion/claude-fixer",
		Task:      "apply fix",
	}, &coderTopic)

	expectedWorktreePrefix := evalSymlinksOrClean(filepath.Join(h.stateDir, "worktrees", coderTopic.TopicID))
	if evalSymlinksOrClean(coderTopic.WorkspaceDir) != expectedWorktreePrefix {
		t.Fatalf("worktree workspace_dir = %q, want %q", coderTopic.WorkspaceDir, expectedWorktreePrefix)
	}
	if _, statErr := os.Stat(filepath.Join(coderTopic.WorkspaceDir, "README.md")); statErr != nil {
		t.Fatalf("expected checked-out README.md in new git worktree: %v", statErr)
	}

	coderTask := waitConsoleTaskTerminal(t, h.client, coderTopic.TaskID)
	if coderTask.Status != daemonruntime.TaskDone {
		t.Fatalf("coder task failed: %+v", coderTask)
	}

	// 5. Verify status, usage (native + direct-coder), clipping, secret redaction, read, and host.topics in-process!
	const pluginSecret = "plug-secret-token-xyz987654"
	installTestPlugin(t, h.stateDir, "with-secret", `{
		"name": "with-secret",
		"config": [{"key": "api_token", "type": "secret"}]
	}`, nil)
	if err := plugins.NewStore(h.stateDir).SetConfig(context.Background(), "with-secret", plugins.ConfigUpdate{
		Secrets: map[string]string{"api_token": pluginSecret},
	}); err != nil {
		t.Fatal(err)
	}

	longSecretReply := " Secret1=" + pluginSecret + " MainKey=sk-secret-main-llm-key-987654 " + strings.Repeat("R", 5000)
	h.provider.mu.Lock()
	h.provider.customReply = longSecretReply
	h.provider.mu.Unlock()

	var sentFollowUp plugins.OrchestrationSendResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/send", plugins.OrchestrationSendRequest{
		Plugin:    "legion",
		SessionID: nativeTopic.SessionID,
		Text:      "echo long secret " + pluginSecret,
	}, &sentFollowUp)
	waitConsoleTaskTerminal(t, h.client, sentFollowUp.TaskID)

	// Batch status > 128 -> 400.
	tooMany := make([]string, 129)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("console:t-%d", i)
	}
	if statusCode, _ := h.client.call(http.MethodPost, "/plugins/orchestration/status", plugins.OrchestrationStatusRequest{
		Plugin:   "legion",
		Sessions: tooMany,
	}); statusCode != http.StatusBadRequest {
		t.Fatalf(">128 status sessions returned HTTP %d, want 400", statusCode)
	}

	var batchStatus plugins.OrchestrationStatusResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/status", plugins.OrchestrationStatusRequest{
		Plugin:   "legion",
		Sessions: []string{nativeTopic.SessionID, coderTopic.SessionID, "console:unknown-topic"},
	}, &batchStatus)

	if batchStatus.Sessions["console:unknown-topic"].Exists {
		t.Fatalf("unknown session should have exists=false, got %+v", batchStatus.Sessions["console:unknown-topic"])
	}

	natSt := batchStatus.Sessions[nativeTopic.SessionID]
	if !natSt.Exists || natSt.State != "done" || natSt.SettledAt == "" || natSt.UpdatedAt == "" {
		t.Fatalf("native status = %+v", natSt)
	}
	if utf8.RuneCountInString(natSt.LastReply) != orchestrationLastReplyMaxRunes {
		t.Fatalf("native last_reply rune len = %d, want %d", utf8.RuneCountInString(natSt.LastReply), orchestrationLastReplyMaxRunes)
	}
	if strings.Contains(natSt.LastReply, pluginSecret) || strings.Contains(natSt.LastReply, "sk-secret-main-llm-key-987654") {
		t.Fatalf("native last_reply leaked secret: %q", natSt.LastReply)
	}
	if natSt.Usage == nil || natSt.Usage.TotalTokens < 300 || natSt.Usage.InputTokens < 240 {
		t.Fatalf("expected native usage from usage.db, got %+v", natSt.Usage)
	}

	codSt := batchStatus.Sessions[coderTopic.SessionID]
	if !codSt.Exists || codSt.State != "done" || codSt.Coder != "claude" || evalSymlinksOrClean(codSt.WorkspaceDir) != expectedWorktreePrefix {
		t.Fatalf("coder status = %+v", codSt)
	}
	if !strings.Contains(codSt.LastReply, "CLAUDE-FIXER-ROLE-PROMPT: fix minimal lines.") {
		t.Fatalf("coder turn did not apply qualified role prompt: last_reply=%q", codSt.LastReply)
	}
	if codSt.Usage == nil || codSt.Usage.InputTokens != 40 || codSt.Usage.OutputTokens != 12 || codSt.Usage.TotalTokens != 52 || codSt.Usage.CostUSD <= 0 {
		t.Fatalf("expected direct-coder usage from usage.db, got %+v", codSt.Usage)
	}

	// Empty topic (create without task) omits usage instead of fabricating zeros.
	var emptyTopic plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin: "legion",
		Title:  "Idle Empty Worker",
	}, &emptyTopic)
	var emptyStResp plugins.OrchestrationStatusResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/status", plugins.OrchestrationStatusRequest{
		Plugin:   "legion",
		Sessions: []string{emptyTopic.SessionID},
	}, &emptyStResp)
	emptySt := emptyStResp.Sessions[emptyTopic.SessionID]
	if !emptySt.Exists || emptySt.State != "idle" || emptySt.Usage != nil {
		t.Fatalf("empty topic status = %+v, want state=idle and usage=nil", emptySt)
	}

	// Read transcript: newest last, clipped to 4000 runes, secrets redacted, 404 on unknown session.
	if readCode, _ := h.client.call(http.MethodGet, "/plugins/orchestration/messages?plugin=legion&session_id=console:missing", nil); readCode != http.StatusNotFound {
		t.Fatalf("read unknown session HTTP %d, want 404", readCode)
	}
	var readResp plugins.OrchestrationReadResponse
	h.client.ok(http.MethodGet, "/plugins/orchestration/messages?plugin=legion&session_id="+nativeTopic.SessionID+"&limit=3", nil, &readResp)
	if len(readResp.Messages) != 3 {
		t.Fatalf("read messages len = %d, want 3 (newest last): %+v", len(readResp.Messages), readResp.Messages)
	}
	if readResp.Messages[0].Role != "assistant" || readResp.Messages[1].Role != "user" || readResp.Messages[2].Role != "assistant" {
		t.Fatalf("unexpected message role order: %+v", readResp.Messages)
	}
	for _, msg := range readResp.Messages {
		if strings.Contains(msg.Text, pluginSecret) || strings.Contains(msg.Text, "sk-secret-main-llm-key-987654") {
			t.Fatalf("read message leaked secret: %q", msg.Text)
		}
	}
	if utf8.RuneCountInString(readResp.Messages[2].Text) != orchestrationMessageMaxRunes {
		t.Fatalf("newest assistant message rune len = %d, want %d", utf8.RuneCountInString(readResp.Messages[2].Text), orchestrationMessageMaxRunes)
	}

	// 6. Verify direct-coder active turn enters waiting (question + ask_summary) and can be stopped
	// via host.topics.stop / POST /plugins/orchestration/stop in-process against consoleLocalRuntime.
	var stopCoderTopic plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin:    "legion",
		Title:     "Stoppable Coder",
		Coder:     "claude",
		Workspace: gitRepo,
		Task:      "ask",
	}, &stopCoderTopic)
	if stopCoderTopic.TaskID == "" {
		t.Fatalf("expected task_id on stopCoderTopic: %+v", stopCoderTopic)
	}

	// Wait until direct-coder turn enters waiting state on AskUserQuestion.
	var waitingStatus plugins.OrchestrationSessionStatus
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var st plugins.OrchestrationStatusResponse
		h.client.ok(http.MethodPost, "/plugins/orchestration/status", plugins.OrchestrationStatusRequest{
			Plugin:   "legion",
			Sessions: []string{stopCoderTopic.SessionID},
		}, &st)
		waitingStatus = st.Sessions[stopCoderTopic.SessionID]
		if waitingStatus.State == "waiting" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if waitingStatus.State != "waiting" || waitingStatus.WaitingKind != "question" || !strings.Contains(waitingStatus.AskSummary, "Deploy target?") {
		t.Fatalf("expected waiting question status on stopCoderTopic, got %+v", waitingStatus)
	}

	// Stop the active direct-coder turn from an embedded moejs plugin via host.topics.stop!
	jsPluginDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(jsPluginDir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jsPluginDir, ".morph-plugin", "plugin.json"), []byte(`{"name":"legion","capabilities":["orchestration"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jsPluginDir, "orch.js"), []byte(`
export async function stopAndRead(host, req) {
  const stopRes = await host.topics.stop(req.session_id);
  const readRes = await host.topics.read({ session_id: req.session_id, limit: 2 });
  return { stopRes, count: readRes.messages.length };
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	loadedJS, err := plugins.Load(jsPluginDir, plugins.LoadOptions{
		Name:     "legion",
		DataDir:  t.TempDir(),
		StateDir: h.stateDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	jsHost, err := pluginjs.Start(context.Background(), pluginjs.Options{
		Plugin:        loadedJS,
		Entry:         "orch.js",
		Orchestration: h.rt,
	})
	if err != nil {
		t.Fatalf("pluginjs.Start: %v", err)
	}
	defer jsHost.Close()

	var jsOut struct {
		StopRes plugins.OrchestrationStopResponse `json:"stopRes"`
		Count   int                               `json:"count"`
	}
	if err := jsHost.CallHook(context.Background(), "stopAndRead", map[string]any{"session_id": stopCoderTopic.SessionID}, &jsOut); err != nil {
		t.Fatalf("jsHost.CallHook(stopAndRead): %v", err)
	}
	if !jsOut.StopRes.Stopped || jsOut.Count == 0 {
		t.Fatalf("unexpected jsHost output: %+v", jsOut)
	}
	stoppedCoderTask := waitConsoleTaskTerminal(t, h.client, stopCoderTopic.TaskID)
	if stoppedCoderTask.Status != daemonruntime.TaskCanceled {
		t.Fatalf("stopped direct-coder task status = %s, want canceled", stoppedCoderTask.Status)
	}

	// Ensure unused import guard (bytes) if needed.
	_ = bytes.MinRead
}

func ownerToolsThreadReq(title, task, ws, roleSetID, role, coder string) ownertools.ThreadRequest {
	return ownertools.ThreadRequest{
		Title:        title,
		Task:         task,
		WorkspaceDir: ws,
		RoleSetID:    roleSetID,
		Role:         role,
		Coder:        coder,
	}
}

func TestOrchestrationAndTopicCreationRejectToolLimitedRoleWithCoder(t *testing.T) {
	installFakeConsoleCoderCommand(t)
	gitRepo := initTempGitRepo(t)

	h := newOrchHarness(t, func(stateDir string, reader *viper.Viper) {
		if _, err := rolesets.ForStateDir(stateDir).Replace(context.Background(), append(rolesets.Templates(), rolesets.Set{
			ID: "crew", Name: "Crew", Roles: []rolesets.Role{
				{ID: "lead", Name: "Lead", UseWhen: "Unlimited lead."},
				{ID: "auditor", Name: "Auditor", UseWhen: "Read-only auditor.", Tools: []string{"Read"}},
				{ID: "auditor-coder", Name: "Auditor Coder", UseWhen: "Misconfigured.", Tools: []string{"Read"}, ModelProfile: "coder:claude"},
				{ID: "fixer", Name: "Fixer", UseWhen: "Unlimited coder.", ModelProfile: "coder:claude"},
			},
		})); err != nil {
			t.Fatal(err)
		}
		reader.Set("avatars.role_set", "crew")

		installTestPlugin(t, stateDir, "legion", `{"name":"legion","capabilities":["orchestration"]}`, map[string]string{
			"agents/inspector.md":     "---\nname: Inspector\ntools: Read\n---\nREAD-ONLY.\n",
			"agents/limited-coder.md": "---\nname: Limited Coder\ntools: Read\nmodel_profile: coder:claude\n---\nLIMITED CODER.\n",
			"agents/unlimited.md":     "---\nname: Unlimited\n---\nUNLIMITED.\n",
			"agents/claude-fixer.md":  "---\nname: Claude Fixer\nmodel_profile: coder:claude\n---\nCLAUDE FIXER.\n",
		})
	})

	countTopics := func() int {
		return len(h.rt.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 100}))
	}

	// 1. Orchestration create: tool-limited role + explicit coder OR role's model_profile=coder:<backend> -> 400, no topic, no worktree.
	for _, tc := range []struct {
		name string
		req  plugins.OrchestrationCreateRequest
	}{
		{
			name: "qualified limited role + explicit coder",
			req: plugins.OrchestrationCreateRequest{
				Plugin:    "legion",
				Title:     "Should Reject 1",
				Workspace: gitRepo,
				Worktree:  "new",
				Role:      "plugin:legion/inspector",
				Coder:     "claude",
			},
		},
		{
			name: "qualified limited role + role coder profile",
			req: plugins.OrchestrationCreateRequest{
				Plugin:    "legion",
				Title:     "Should Reject 2",
				Workspace: gitRepo,
				Worktree:  "new",
				Role:      "plugin:legion/limited-coder",
			},
		},
		{
			name: "global limited role + explicit coder",
			req: plugins.OrchestrationCreateRequest{
				Plugin:    "legion",
				Title:     "Should Reject 3",
				Workspace: gitRepo,
				Role:      "auditor",
				Coder:     "claude",
			},
		},
		{
			name: "global limited role + role coder profile",
			req: plugins.OrchestrationCreateRequest{
				Plugin:    "legion",
				Title:     "Should Reject 4",
				Workspace: gitRepo,
				Role:      "auditor-coder",
			},
		},
	} {
		before := countTopics()
		code, raw := h.client.call(http.MethodPost, "/plugins/orchestration/topics", tc.req)
		if code != http.StatusBadRequest || !strings.Contains(raw, "read_file") {
			t.Fatalf("%s: status=%d body=%s, want 400 mentioning read_file", tc.name, code, raw)
		}
		if after := countTopics(); after != before {
			t.Fatalf("%s: topic count %d -> %d, want no topic created", tc.name, before, after)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(h.stateDir, "worktrees")); err == nil && len(entries) > 0 {
		t.Fatalf("expected 0 provisioned worktrees after rejected creates, got %d", len(entries))
	}

	// 2. Direct topic creation (POST /topics) & task submission (POST /tasks) also reject with 400 and create no topic.
	for _, role := range []struct {
		role  string
		coder string
	}{
		{"plugin:legion/inspector", "claude"},
		{"plugin:legion/limited-coder", ""},
		{"auditor", "claude"},
		{"auditor-coder", ""},
	} {
		before := countTopics()
		code, raw := h.client.call(http.MethodPost, "/topics", daemonruntime.CreateTopicRequest{
			Title:        "Bad Direct Topic",
			Role:         role.role,
			Coder:        role.coder,
			WorkspaceDir: gitRepo,
		})
		if code != http.StatusBadRequest {
			t.Fatalf("POST /topics role=%q coder=%q: status=%d body=%s, want 400", role.role, role.coder, code, raw)
		}
		codeTask, rawTask := h.client.call(http.MethodPost, "/tasks", daemonruntime.SubmitTaskRequest{
			Task:         "do work",
			Role:         role.role,
			Coder:        role.coder,
			WorkspaceDir: gitRepo,
		})
		if codeTask != http.StatusBadRequest {
			t.Fatalf("POST /tasks role=%q coder=%q: status=%d body=%s, want 400", role.role, role.coder, codeTask, rawTask)
		}
		if after := countTopics(); after != before {
			t.Fatalf("role=%q coder=%q created %d topics on rejected 400", role.role, role.coder, after-before)
		}
	}

	// 3. work_thread starter (startSoloThread) also rejects both unqualified and qualified tool-limited + coder before creating a topic.
	before := countTopics()
	for _, req := range []struct {
		roleSetID string
		role      string
		coder     string
	}{
		{"", "auditor", "claude"},
		{"", "auditor-coder", ""},
		{"plugin:legion", "inspector", "claude"},
		{"plugin:legion", "limited-coder", ""},
	} {
		_, err := h.rt.startSoloThread(context.Background(), ownerToolsThreadReq("Bad Thread", "work", gitRepo, req.roleSetID, req.role, req.coder))
		if err == nil || !strings.Contains(err.Error(), "read_file") {
			t.Fatalf("startSoloThread(%+v) err = %v, want tool-limited coder refusal", req, err)
		}
	}
	// Note: ensureSoloTopic may create _solo once; verify zero non-Solo topics were created.
	for _, tp := range h.rt.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 100}) {
		if !daemonruntime.IsSoloTopicID(tp.ID) && before == 0 {
			t.Fatalf("unexpected topic created by rejected startSoloThread: %+v", tp)
		}
	}

	// 4. Positive controls: tool-limited role without coder works; unlimited role + coder works.
	var limitedNative plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin:    "legion",
		Title:     "Limited Native Works",
		Workspace: gitRepo,
		Role:      "plugin:legion/inspector",
	}, &limitedNative)
	if limitedNative.TopicID == "" {
		t.Fatal("expected tool-limited native topic to succeed")
	}

	var unlimitedExplicitCoder plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin:    "legion",
		Title:     "Unlimited Explicit Coder Works",
		Workspace: gitRepo,
		Role:      "plugin:legion/unlimited",
		Coder:     "claude",
	}, &unlimitedExplicitCoder)
	if unlimitedExplicitCoder.TopicID == "" || h.rt.topicCoderOf(unlimitedExplicitCoder.TopicID) == nil {
		t.Fatalf("expected unlimited role + explicit coder to succeed: %+v", unlimitedExplicitCoder)
	}

	var unlimitedRoleCoder plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin:    "legion",
		Title:     "Unlimited Role Coder Works",
		Workspace: gitRepo,
		Role:      "plugin:legion/claude-fixer",
	}, &unlimitedRoleCoder)
	if unlimitedRoleCoder.TopicID == "" || h.rt.topicCoderOf(unlimitedRoleCoder.TopicID) == nil {
		t.Fatalf("expected unlimited role with coder:claude to succeed: %+v", unlimitedRoleCoder)
	}
}

func TestOrchestrationTasklessOriginSessionPersistsWorkspaceAndAttachPluginsVerified(t *testing.T) {
	originWorkspace := evalSymlinksOrClean(t.TempDir())
	markerFile := filepath.Join(originWorkspace, "origin-marker.txt")
	if err := os.WriteFile(markerFile, []byte("from-origin-workspace\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newOrchHarness(t, func(stateDir string, _ *viper.Viper) {
		installTestPlugin(t, stateDir, "legion", `{"name":"legion","capabilities":["orchestration"]}`, nil)
		installTestPlugin(t, stateDir, "helper-pack", `{"name":"helper-pack"}`, nil)
		installTestPlugin(t, stateDir, "disabled-pack", `{"name":"disabled-pack"}`, nil)
		if err := plugins.NewStore(stateDir).SetEnabled("disabled-pack", false); err != nil {
			t.Fatal(err)
		}
	})
	if originWorkspace == evalSymlinksOrClean(h.wsDir) {
		t.Fatal("originWorkspace must differ from default workspace_dir")
	}

	// 1. attach_plugins verification: unknown or disabled plugin -> 400 naming the plugin, zero topics created.
	for _, badAttach := range []struct {
		plugins []string
		want    string
	}{
		{[]string{"unknown-plugin"}, "unknown-plugin"},
		{[]string{"legion", "disabled-pack"}, "disabled-pack"},
	} {
		code, raw := h.client.call(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
			Plugin:        "legion",
			Title:         "Bad Attach",
			AttachPlugins: badAttach.plugins,
		})
		if code != http.StatusBadRequest || !strings.Contains(raw, badAttach.want) {
			t.Fatalf("attach_plugins=%v: status=%d body=%s, want 400 naming %q", badAttach.plugins, code, raw, badAttach.want)
		}
	}
	if topics := h.rt.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 20}); len(topics) != 0 {
		t.Fatalf("expected 0 topics after rejected attach_plugins creates, got %+v", topics)
	}

	// 2. Create a temp origin topic bound to originWorkspace (distinct from default h.wsDir).
	originTopic, err := h.rt.createTopicWithRequest(context.Background(), nil, daemonruntime.CreateTopicRequest{
		Title:        "Temp Origin Project",
		WorkspaceDir: originWorkspace,
	})
	if err != nil {
		t.Fatalf("create origin topic: %v", err)
	}

	// 3. Taskless create with origin_session + valid installed+enabled attach_plugins.
	var created plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin:        "legion",
		Title:         "Taskless Origin Worker",
		OriginSession: "console:" + originTopic.ID,
		AttachPlugins: []string{"legion", "helper-pack"},
	}, &created)

	if created.TaskID != "" {
		t.Fatalf("taskless create returned unexpected task_id %q", created.TaskID)
	}
	if created.WorkspaceDir != originWorkspace {
		t.Fatalf("create response workspace_dir = %q, want origin workspace %q (default is %q)", created.WorkspaceDir, originWorkspace, h.wsDir)
	}

	// Verify attached plugins stored on topic.
	storedTopic, ok := h.rt.store.GetTopic(created.TopicID)
	if !ok || storedTopic == nil || !slices.Equal(storedTopic.Plugins, []string{"legion", "helper-pack"}) {
		t.Fatalf("stored topic plugins = %+v, want [legion helper-pack]", storedTopic)
	}

	// Verify workspace is persisted in workspaceStore (not falling back to default h.wsDir).
	persistedDir, err := workspace.LookupWorkspaceDir(h.rt.currentWorkspaceStore(), created.SessionID)
	if err != nil {
		t.Fatalf("LookupWorkspaceDir(%s): %v", created.SessionID, err)
	}
	if persistedDir != created.WorkspaceDir {
		t.Fatalf("persisted workspace = %q, want %q", persistedDir, created.WorkspaceDir)
	}

	// Verify Status reports the same workspace.
	var stResp plugins.OrchestrationStatusResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/status", plugins.OrchestrationStatusRequest{
		Plugin:   "legion",
		Sessions: []string{created.SessionID},
	}, &stResp)
	if stResp.Sessions[created.SessionID].WorkspaceDir != created.WorkspaceDir {
		t.Fatalf("status workspace_dir = %q, want %q", stResp.Sessions[created.SessionID].WorkspaceDir, created.WorkspaceDir)
	}

	// 4. Subsequent SendMessage runs in created.WorkspaceDir (not default h.wsDir).
	var sent plugins.OrchestrationSendResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/send", plugins.OrchestrationSendRequest{
		Plugin:    "legion",
		SessionID: created.SessionID,
		Text:      "verify workspace on subsequent send",
	}, &sent)
	if !sent.Delivered || sent.TaskID == "" {
		t.Fatalf("SendMessage response = %+v", sent)
	}
	doneTask := waitConsoleTaskTerminal(t, h.client, sent.TaskID)
	if doneTask.Status != daemonruntime.TaskDone {
		t.Fatalf("subsequent task status = %s, error = %s", doneTask.Status, doneTask.Error)
	}

	h.provider.mu.Lock()
	lastPrompt := h.provider.requests[len(h.provider.requests)-1]
	h.provider.mu.Unlock()
	if !strings.Contains(lastPrompt, originWorkspace) || strings.Contains(lastPrompt, evalSymlinksOrClean(h.wsDir)) {
		t.Fatalf("subsequent send did not run in originWorkspace %q (default=%q); prompt=%s", originWorkspace, h.wsDir, lastPrompt)
	}
}

func TestRoleToolAllowlistScopesExplicitTopicsOnlyAndBlocksInstallOnlyBypass(t *testing.T) {
	// Global avatars.role_set has a tool-limited role ("restricted-first", Tools: [Read]) FIRST so
	// every unassigned/ordinary topic automatically takes it as its avatar role.
	h := newOrchHarness(t, func(stateDir string, reader *viper.Viper) {
		if _, err := rolesets.ForStateDir(stateDir).Replace(context.Background(), append(rolesets.Templates(), rolesets.Set{
			ID: "crew", Name: "Crew", Roles: []rolesets.Role{
				{
					ID:      "restricted-first",
					Name:    "Restricted First",
					UseWhen: "First global role with a Read-only tool list.",
					Prompt:  "FIRST-ROLE-PROMPT: global default avatar prompt.",
					Tools:   []string{"Read"},
				},
				{
					ID:      "auditor",
					Name:    "Auditor",
					UseWhen: "Explicit read-only auditor.",
					Prompt:  "AUDITOR-PROMPT: explicit read-only auditor.",
					Tools:   []string{"Read"},
				},
			},
		})); err != nil {
			t.Fatal(err)
		}
		reader.Set("avatars.role_set", "crew")

		installTestPlugin(t, stateDir, "legion", `{"name":"legion","capabilities":["orchestration"]}`, map[string]string{
			"agents/inspector.md":      "---\nname: Inspector\ntools: Read\n---\nINSPECTOR-PROMPT: read-only.\n",
			"agents/install-helper.md": "---\nname: Install Helper\ntools: Read, plugin_install_preview\n---\nINSTALL-HELPER-PROMPT.\n",
		})
	})

	lastTaskOfferedTools := func(t *testing.T, taskID string) ([]string, string) {
		t.Helper()
		h.provider.mu.Lock()
		defer h.provider.mu.Unlock()
		for i := len(h.provider.requests) - 1; i >= 0; i-- {
			if strings.Contains(h.provider.requests[i], taskID) {
				return append([]string(nil), h.provider.toolNames[i]...), h.provider.requests[i]
			}
		}
		t.Fatalf("no recorded LLM request for task %s", taskID)
		return nil, ""
	}

	// (a) Unassigned / ordinary topics take "restricted-first" for avatar name (and prompt on
	// non-owner runs), with RoleGiven == false, and MUST keep all ordinary tools (bash, write_file,
	// read_file, etc.) as well as install tools on $plugin_install_preview tasks.
	var unassignedSubmit daemonruntime.SubmitTaskResponse
	h.client.ok(http.MethodPost, "/tasks", daemonruntime.SubmitTaskRequest{
		Task: "ordinary unassigned task",
	}, &unassignedSubmit)
	unassignedTask := waitConsoleTaskTerminal(t, h.client, unassignedSubmit.ID)
	unassignedTopic, ok := h.rt.store.GetTopic(unassignedTask.TopicID)
	if !ok || unassignedTopic == nil || unassignedTopic.Avatar == nil ||
		unassignedTopic.Avatar.Role != "restricted-first" || unassignedTopic.Avatar.RoleGiven {
		t.Fatalf("unassigned topic avatar = %+v, want role=restricted-first with RoleGiven=false", unassignedTopic)
	}
	offeredUnassigned, _ := lastTaskOfferedTools(t, unassignedSubmit.ID)
	for _, wantTool := range []string{"read_file", "write_file", "bash"} {
		if !slices.Contains(offeredUnassigned, wantTool) {
			t.Fatalf("unassigned topic lost tool %q under tool-limited first global role; offered = %v", wantTool, offeredUnassigned)
		}
	}

	// Unassigned topic created via POST /topics (no role) and taskless orchestration create (no role) also keep full tools.
	var namedTopic daemonruntime.TopicInfo
	h.client.ok(http.MethodPost, "/topics", daemonruntime.CreateTopicRequest{Title: "Ordinary Named"}, &namedTopic)
	if namedTopic.Avatar == nil || namedTopic.Avatar.Role != "restricted-first" || namedTopic.Avatar.RoleGiven {
		t.Fatalf("POST /topics unassigned avatar = %+v", namedTopic.Avatar)
	}
	var namedSubmit daemonruntime.SubmitTaskResponse
	h.client.ok(http.MethodPost, "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: namedTopic.ID,
		Task:    "task in ordinary named topic",
	}, &namedSubmit)
	waitConsoleTaskTerminal(t, h.client, namedSubmit.ID)
	offeredNamed, _ := lastTaskOfferedTools(t, namedSubmit.ID)
	for _, wantTool := range []string{"read_file", "write_file", "bash"} {
		if !slices.Contains(offeredNamed, wantTool) {
			t.Fatalf("POST /topics unassigned topic lost tool %q; offered = %v", wantTool, offeredNamed)
		}
	}

	var unassignedOrch plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin: "legion",
		Title:  "Unassigned Orchestrated Worker",
		Task:   "work without explicit role",
	}, &unassignedOrch)
	waitConsoleTaskTerminal(t, h.client, unassignedOrch.TaskID)
	offeredUnassignedOrch, orchPrompt := lastTaskOfferedTools(t, unassignedOrch.TaskID)
	for _, wantTool := range []string{"read_file", "write_file", "bash"} {
		if !slices.Contains(offeredUnassignedOrch, wantTool) {
			t.Fatalf("unassigned orchestrated topic lost tool %q; offered = %v", wantTool, offeredUnassignedOrch)
		}
	}
	if !strings.Contains(orchPrompt, "FIRST-ROLE-PROMPT: global default avatar prompt.") {
		t.Fatalf("unassigned non-owner topic should still read first role prompt; prompt = %s", orchPrompt)
	}

	// Unassigned topic running an installOnly ($plugin_install_preview) task keeps install tools.
	var unassignedInstall daemonruntime.SubmitTaskResponse
	h.client.ok(http.MethodPost, "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: namedTopic.ID,
		Task:    "check $plugin_install_preview without calling tools",
	}, &unassignedInstall)
	waitConsoleTaskTerminal(t, h.client, unassignedInstall.ID)
	offeredUnassignedInstall, _ := lastTaskOfferedTools(t, unassignedInstall.ID)
	if !slices.Contains(offeredUnassignedInstall, plugins.PreviewToolName) {
		t.Fatalf("unassigned topic lost %s on installOnly run; offered = %v", plugins.PreviewToolName, offeredUnassignedInstall)
	}

	// (b) Explicitly assigned tool-limited roles (Tools: [Read]) set RoleGiven == true and enforce
	// their allowlist across EVERY creation path AND across installOnly ($plugin_install_preview /
	// $skill_install_preview) tasks.
	var explicitOrch plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin: "legion",
		Title:  "Explicit Read-Only Inspector",
		Role:   "plugin:legion/inspector",
		Task:   "normal audit turn",
	}, &explicitOrch)
	waitConsoleTaskTerminal(t, h.client, explicitOrch.TaskID)

	var explicitDirectTopic daemonruntime.TopicInfo
	h.client.ok(http.MethodPost, "/topics", daemonruntime.CreateTopicRequest{
		Title: "Explicit First Role Topic",
		Role:  "restricted-first",
	}, &explicitDirectTopic)

	var explicitTaskSubmit daemonruntime.SubmitTaskResponse
	h.client.ok(http.MethodPost, "/tasks", daemonruntime.SubmitTaskRequest{
		Task: "explicit task role turn",
		Role: "auditor",
	}, &explicitTaskSubmit)
	explicitTaskDone := waitConsoleTaskTerminal(t, h.client, explicitTaskSubmit.ID)

	startedThread, err := h.rt.startSoloThread(context.Background(), ownerToolsThreadReq("Explicit Work Thread", "thread audit turn", h.wsDir, "", "auditor", ""))
	if err != nil {
		t.Fatalf("startSoloThread(auditor): %v", err)
	}
	waitConsoleTaskTerminal(t, h.client, startedThread.TaskID)

	explicitTopicIDs := []string{
		explicitOrch.TopicID,
		explicitDirectTopic.ID,
		explicitTaskDone.TopicID,
		startedThread.TopicID,
	}
	for _, topicID := range explicitTopicIDs {
		tp, found := h.rt.store.GetTopic(topicID)
		if !found || tp == nil || tp.Avatar == nil || !tp.Avatar.RoleGiven {
			t.Fatalf("explicit topic %s missing RoleGiven=true: %+v", topicID, tp)
		}

		// Normal run on each explicit Read-only topic exposes ONLY read_file (plus codemode meta-wrapper when enabled).
		var normalSub daemonruntime.SubmitTaskResponse
		h.client.ok(http.MethodPost, "/tasks", daemonruntime.SubmitTaskRequest{
			TopicID: topicID,
			Task:    "verify normal read-only tools",
		}, &normalSub)
		waitConsoleTaskTerminal(t, h.client, normalSub.ID)
		offeredNormal, _ := lastTaskOfferedTools(t, normalSub.ID)
		nonMeta := slices.DeleteFunc(append([]string(nil), offeredNormal...), func(name string) bool {
			return name == "codemode"
		})
		if !slices.Equal(nonMeta, []string{"read_file"}) {
			t.Fatalf("explicit topic %s normal offered tools = %v, want only read_file (+ optional codemode)", topicID, offeredNormal)
		}

		// Install-only tasks ($plugin_install_preview and $skill_install_preview) MUST intersect with
		// the explicit role's Tools=[Read], stripping ALL install tools (and non-install tools) AND
		// rejecting any forced plugin_install_preview tool call from the model.
		for _, installPrompt := range []string{
			"FORCE_INSTALL_CALL with $plugin_install_preview",
			"check $skill_install_preview",
		} {
			var installSub daemonruntime.SubmitTaskResponse
			h.client.ok(http.MethodPost, "/tasks", daemonruntime.SubmitTaskRequest{
				TopicID: topicID,
				Task:    installPrompt,
			}, &installSub)
			doneInstall := waitConsoleTaskTerminal(t, h.client, installSub.ID)
			if doneInstall.Status != daemonruntime.TaskDone {
				t.Fatalf("explicit topic %s installOnly task failed unexpectedly: %+v", topicID, doneInstall)
			}
			offeredInstall, lastInstallReq := lastTaskOfferedTools(t, installSub.ID)
			if len(offeredInstall) != 0 {
				t.Fatalf("explicit Read-only topic %s offered tools %v on installOnly prompt %q, want [] (empty intersection)", topicID, offeredInstall, installPrompt)
			}
			if strings.Contains(installPrompt, "FORCE_INSTALL_CALL") && !strings.Contains(lastInstallReq, "tool 'plugin_install_preview' not found") {
				t.Fatalf("expected forced plugin_install_preview call on Read-only topic %s to be rejected as not found; req=%s", topicID, lastInstallReq)
			}
		}
	}

	// Positive intersection check: an explicit role that explicitly includes plugin_install_preview
	// keeps ONLY plugin_install_preview (not plugin_install, skill_install_*, bash, or read_file)
	// on an installOnly run.
	var helperOrch plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin: "legion",
		Title:  "Explicit Preview-Allowed Helper",
		Role:   "plugin:legion/install-helper",
		Task:   "preview only via $plugin_install_preview",
	}, &helperOrch)
	waitConsoleTaskTerminal(t, h.client, helperOrch.TaskID)
	offeredHelper, _ := lastTaskOfferedTools(t, helperOrch.TaskID)
	if !slices.Equal(offeredHelper, []string{plugins.PreviewToolName}) {
		t.Fatalf("explicit install-helper intersection offered = %v, want [%s]", offeredHelper, plugins.PreviewToolName)
	}
}

func TestOrchestrationReadInterleavedOrderMultiPageUsageAndDoorbellConcurrency(t *testing.T) {
	h := newOrchHarness(t, func(stateDir string, _ *viper.Viper) {
		installTestPlugin(t, stateDir, "legion", `{"name":"legion","capabilities":["orchestration"]}`, nil)
	})

	// 1. Interleaved task timestamps: taskA starts earlier (T+0s) and finishes later (T+10s), while
	// taskB starts at T+2s and finishes at T+4s. ReadMessages and Status.LastReply must order by
	// message timestamp so limit=1 and last_reply both return taskA's newer reply.
	var topic plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin: "legion",
		Title:  "Interleaved & Long Usage Topic",
	}, &topic)

	base := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)
	finA := base.Add(10 * time.Second)
	finB := base.Add(4 * time.Second)
	if err := h.rt.store.Upsert(daemonruntime.TaskInfo{
		ID:         "task-a",
		TopicID:    topic.TopicID,
		Status:     daemonruntime.TaskDone,
		Task:       "prompt-A",
		Result:     "reply-A-newest",
		CreatedAt:  base,
		FinishedAt: &finA,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.rt.store.Upsert(daemonruntime.TaskInfo{
		ID:         "task-b",
		TopicID:    topic.TopicID,
		Status:     daemonruntime.TaskDone,
		Task:       "prompt-B",
		Result:     "reply-B-earlier",
		CreatedAt:  base.Add(2 * time.Second),
		FinishedAt: &finB,
	}); err != nil {
		t.Fatal(err)
	}

	var readOne plugins.OrchestrationReadResponse
	h.client.ok(http.MethodGet, "/plugins/orchestration/messages?plugin=legion&session_id="+topic.SessionID+"&limit=1", nil, &readOne)
	if len(readOne.Messages) != 1 || readOne.Messages[0].Text != "reply-A-newest" {
		t.Fatalf("limit=1 messages = %+v, want newest reply-A-newest", readOne.Messages)
	}

	var readAll plugins.OrchestrationReadResponse
	h.client.ok(http.MethodGet, "/plugins/orchestration/messages?plugin=legion&session_id="+topic.SessionID+"&limit=10", nil, &readAll)
	gotTexts := make([]string, len(readAll.Messages))
	for i, m := range readAll.Messages {
		gotTexts[i] = m.Role + ":" + m.Text
	}
	wantTexts := []string{"user:prompt-A", "user:prompt-B", "assistant:reply-B-earlier", "assistant:reply-A-newest"}
	if !slices.Equal(gotTexts, wantTexts) {
		t.Fatalf("chronological messages = %v, want %v", gotTexts, wantTexts)
	}

	var stInterleaved plugins.OrchestrationStatusResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/status", plugins.OrchestrationStatusRequest{
		Plugin:   "legion",
		Sessions: []string{topic.SessionID},
	}, &stInterleaved)
	if stInterleaved.Sessions[topic.SessionID].LastReply != "reply-A-newest" {
		t.Fatalf("last_reply = %q, want reply-A-newest", stInterleaved.Sessions[topic.SessionID].LastReply)
	}

	// 2. Multi-page usage (>201 tasks): insert 225 tasks + usage rows and verify Status sums all 225.
	usageStore, err := llmstats.OpenUsageStore(context.Background(), h.rt.runtimePaths.UsageDBPath, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore: %v", err)
	}
	const totalPagedTasks = 225
	for i := 0; i < totalPagedTasks; i++ {
		runID := fmt.Sprintf("paged-run-%03d", i)
		createdAt := base.Add(time.Duration(20+i) * time.Second)
		finishedAt := createdAt.Add(500 * time.Millisecond)
		if err := h.rt.store.Upsert(daemonruntime.TaskInfo{
			ID:         runID,
			TopicID:    topic.TopicID,
			Status:     daemonruntime.TaskDone,
			Task:       "turn",
			Result:     "ok",
			CreatedAt:  createdAt,
			FinishedAt: &finishedAt,
		}); err != nil {
			_ = usageStore.Close()
			t.Fatal(err)
		}
		if err := usageStore.AppendContext(context.Background(), llmstats.RequestRecord{
			TS:           createdAt.Format(time.RFC3339),
			RunID:        runID,
			Provider:     "openai",
			APIHost:      "api.openai.com",
			Model:        "gpt-4o-mini",
			InputTokens:  10,
			OutputTokens: 5,
			TotalTokens:  15,
			CostCurrency: "USD",
			TotalCost:    0.01,
		}); err != nil {
			_ = usageStore.Close()
			t.Fatal(err)
		}
	}
	_ = usageStore.Close()

	var stPaged plugins.OrchestrationStatusResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/status", plugins.OrchestrationStatusRequest{
		Plugin:   "legion",
		Sessions: []string{topic.SessionID},
	}, &stPaged)
	gotUsage := stPaged.Sessions[topic.SessionID].Usage
	if gotUsage == nil || gotUsage.InputTokens != totalPagedTasks*10 || gotUsage.OutputTokens != totalPagedTasks*5 || gotUsage.TotalTokens != totalPagedTasks*15 {
		t.Fatalf("paged usage = %+v, want %d/%d/%d across %d tasks", gotUsage, totalPagedTasks*10, totalPagedTasks*5, totalPagedTasks*15, totalPagedTasks)
	}

	// 3. Doorbell approval-waiting refusal (TaskPending) and two concurrent doorbell sends.
	var doorbellTopic plugins.OrchestrationCreateResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/topics", plugins.OrchestrationCreateRequest{
		Plugin: "legion",
		Title:  "Doorbell Approval & Concurrency Worker",
	}, &doorbellTopic)

	pendingAt := time.Now().UTC()
	if err := h.rt.store.Upsert(daemonruntime.TaskInfo{
		ID:        "approval-wait-task",
		TopicID:   doorbellTopic.TopicID,
		Status:    daemonruntime.TaskPending,
		Task:      "needs guard approval",
		CreatedAt: pendingAt,
		PendingAt: &pendingAt,
	}); err != nil {
		t.Fatal(err)
	}
	var approvalBlocked plugins.OrchestrationSendResponse
	h.client.ok(http.MethodPost, "/plugins/orchestration/send", plugins.OrchestrationSendRequest{
		Plugin:       "legion",
		SessionID:    doorbellTopic.SessionID,
		Text:         "should not ring while waiting on approval",
		OnlyIfIdleMS: 4000,
	}, &approvalBlocked)
	if approvalBlocked.Delivered || approvalBlocked.Reason != "waiting" || approvalBlocked.State != "waiting" {
		t.Fatalf("approval-waiting doorbell = %+v, want delivered=false reason=waiting", approvalBlocked)
	}

	// Mark the approval task settled 10s in the past, then fire two concurrent doorbell sends.
	settledPast := time.Now().UTC().Add(-10 * time.Second)
	if err := h.rt.store.Upsert(daemonruntime.TaskInfo{
		ID:         "approval-wait-task",
		TopicID:    doorbellTopic.TopicID,
		Status:     daemonruntime.TaskDone,
		Task:       "needs guard approval",
		Result:     "approved",
		CreatedAt:  settledPast.Add(-time.Second),
		FinishedAt: &settledPast,
	}); err != nil {
		t.Fatal(err)
	}
	h.rt.settledMu.Lock()
	h.rt.settledAtByTopic[doorbellTopic.TopicID] = settledPast
	h.rt.settledMu.Unlock()

	h.provider.resetLatch()
	defer h.provider.releaseLatch()

	startGate := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]plugins.OrchestrationSendResponse, 2)
	for idx := 0; idx < 2; idx++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-startGate
			h.client.ok(http.MethodPost, "/plugins/orchestration/send", plugins.OrchestrationSendRequest{
				Plugin:       "legion",
				SessionID:    doorbellTopic.SessionID,
				Text:         fmt.Sprintf("LATCH_BLOCK concurrent doorbell %d", i),
				OnlyIfIdleMS: 4000,
			}, &results[i])
		}(idx)
	}
	close(startGate)
	wg.Wait()

	deliveredCount := 0
	refusedRunning := 0
	var winnerTaskID string
	for _, res := range results {
		if res.Delivered {
			deliveredCount++
			winnerTaskID = res.TaskID
		} else if res.Reason == "running" {
			refusedRunning++
		}
	}
	if deliveredCount != 1 || refusedRunning != 1 {
		t.Fatalf("concurrent doorbell sends = %+v, want exactly 1 delivered and 1 refused as running", results)
	}
	h.provider.releaseLatch()
	waitConsoleTaskTerminal(t, h.client, winnerTaskID)
}
