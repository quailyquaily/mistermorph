package taskruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type barrierTaskRuntimeClient struct {
	mu          sync.Mutex
	parentCalls int
	active      int
	peak        int
	startedCh   chan string
	gates       map[string]chan struct{}
	calls       []llm.ToolCall
}

func (c *barrierTaskRuntimeClient) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	if agent.SubtaskDepthFromContext(ctx) == 0 {
		c.mu.Lock()
		c.parentCalls++
		step := c.parentCalls
		calls := c.calls
		c.mu.Unlock()
		if step == 1 {
			return llm.Result{ToolCalls: calls}, nil
		}
		return llm.Result{Text: `{"type":"final","output":"parent done"}`}, nil
	}
	task := ""
	for _, m := range req.Messages {
		if m.Role == "user" {
			task = strings.TrimSpace(m.Content)
		}
	}
	c.mu.Lock()
	c.active++
	if c.active > c.peak {
		c.peak = c.active
	}
	gate := c.gates[task]
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.active--
		c.mu.Unlock()
	}()
	c.startedCh <- task
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return llm.Result{}, ctx.Err()
		}
	}
	return llm.Result{Text: fmt.Sprintf(`{"type":"final","output":"child:%s"}`, task)}, nil
}

func TestTaskRuntime_ConcurrentSpawnRespectsConfiguredLimit(t *testing.T) {
	gates := map[string]chan struct{}{
		"w0": make(chan struct{}),
		"w1": make(chan struct{}),
		"w2": make(chan struct{}),
		"w3": make(chan struct{}),
	}
	client := &barrierTaskRuntimeClient{
		startedCh: make(chan string, 8),
		gates:     gates,
		calls: []llm.ToolCall{
			{ID: "c0", Name: "spawn", Arguments: map[string]any{"task": "w0", "tools": []any{"probe"}}},
			{ID: "c1", Name: "spawn", Arguments: map[string]any{"task": "w1", "tools": []any{"probe"}}},
			{ID: "c2", Name: "spawn", Arguments: map[string]any{"task": "w2", "tools": []any{"probe"}}},
			{ID: "c3", Name: "spawn", Arguments: map[string]any{"task": "w3", "tools": []any{"probe"}}},
		},
	}

	route := llmutil.ResolvedRoute{
		Purpose:      llmutil.RoutePurposeMainLoop,
		Profile:      "default",
		ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-test"},
	}
	deps := depsutil.CommonDependencies{
		Logger: func() (*slog.Logger, error) { return slog.Default(), nil },
		Registry: func() *tools.Registry {
			reg := tools.NewRegistry()
			_ = reg.Register(stubAllowedSubtaskTool{name: "probe"})
			return reg
		},
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
	}
	cfg := agent.DefaultEngineToolsConfig()
	cfg.AgentMaxConcurrency = 2
	rt, err := NewRunPreparer(deps, BootstrapOptions{
		AgentConfig:       agent.Config{MaxSteps: 4, ToolRepeatLimit: 10},
		EngineToolsConfig: &cfg,
	})
	if err != nil {
		t.Fatalf("NewRunPreparer() error = %v", err)
	}
	defer rt.Close()

	done := make(chan RunResult, 1)
	errCh := make(chan error, 1)
	go func() {
		res, runErr := rt.Run(context.Background(), RunRequest{Task: "fan out", DisableRuntimeTools: true})
		errCh <- runErr
		done <- res
	}()

	// Exactly 2 must overlap; 3rd must wait until one finishes.
	for i := 0; i < 2; i++ {
		select {
		case <-client.startedCh:
		case <-time.After(3 * time.Second):
			t.Fatalf("only %d subtasks started", i)
		}
	}
	select {
	case extra := <-client.startedCh:
		t.Fatalf("3rd subtask %q started above limit 2", extra)
	case <-time.After(40 * time.Millisecond):
	}

	close(gates["w0"])
	select {
	case next := <-client.startedCh:
		if next != "w2" {
			t.Fatalf("3rd started = %q, want w2", next)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("w2 never started")
	}
	close(gates["w1"])
	select {
	case next := <-client.startedCh:
		if next != "w3" {
			t.Fatalf("4th started = %q, want w3", next)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("w3 never started")
	}
	close(gates["w2"])
	close(gates["w3"])

	if runErr := <-errCh; runErr != nil {
		t.Fatalf("Run() error = %v", runErr)
	}
	res := <-done
	if res.Final == nil || res.Final.Output != "parent done" {
		t.Fatalf("Final = %+v, want parent done", res.Final)
	}
	client.mu.Lock()
	peak := client.peak
	client.mu.Unlock()
	if peak != 2 {
		t.Fatalf("peak = %d, want 2", peak)
	}
}

func TestTaskRuntime_ConcurrentCoderQuestionsNameWorkerAndAnswerIndependently(t *testing.T) {
	control := runtimecontrol.New()
	lease, err := control.StartLease(context.Background(), 0, runtimecontrol.ActiveRun{
		Runtime:         "console",
		ConversationKey: "console:topic-1",
		TaskID:          "task-coder-q",
		RunID:           "run-coder-q",
	})
	if err != nil {
		t.Fatalf("StartLease() error = %v", err)
	}
	defer lease.Finish()

	var shownMu sync.Mutex
	shown := make([]UserQuestion, 0, 2)
	shownCh := make(chan UserQuestion, 4)
	askUser := LeaseUserQuestions(lease, slog.Default(), func(_ context.Context, q UserQuestion) (func(context.Context, *runtimecontrol.Answer), error) {
		shownMu.Lock()
		shown = append(shown, q)
		shownMu.Unlock()
		shownCh <- q
		return func(context.Context, *runtimecontrol.Answer) {}, nil
	})

	// Build two fake coding CLIs (codex in dirA, claude in dirB) or simulate via CoderSessionRunner
	// + Engine with custom coder session callback that invokes askUser from the worker's context!
	dirA := t.TempDir()
	dirB := t.TempDir()
	fakeBinDir := t.TempDir()
	for _, bin := range []string{"codex", "claude"} {
		path := filepath.Join(fakeBinDir, bin)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var llmCalls []llm.Request
	callIdx := 0
	client := funcClient(func(_ context.Context, req llm.Request) (llm.Result, error) {
		mu.Lock()
		llmCalls = append(llmCalls, req)
		callIdx++
		n := callIdx
		mu.Unlock()
		if n == 1 {
			return llm.Result{ToolCalls: []llm.ToolCall{
				{ID: "coder_1", Name: "coder", Arguments: map[string]any{"coder": "codex", "task": "ask-approval", "cwd": dirA}},
				{ID: "coder_2", Name: "coder", Arguments: map[string]any{"coder": "claude", "task": "ask-question", "cwd": dirB}},
			}}, nil
		}
		return llm.Result{Text: `{"type":"final","output":"both coders finished"}`}, nil
	})

	// Use CoderSessionRunner's exact question wrapping behavior with two concurrent coders asking
	// at the same time so we test LeaseUserQuestions + RunControl + Engine end to end!
	var sessions codersessions.Sessions
	defer sessions.Close()
	_ = CoderSessionRunner(&sessions, "console:topic-1", true, askUser)

	runCoder := func(ctx context.Context, req agent.CoderRequest) (string, error) {
		q := UserQuestion{
			ID:              newUserQuestionID(),
			Text:            "Request from " + req.Backend + ": " + req.Task,
			ChoicesOnly:     req.Backend == "codex",
			Worker:          agent.WorkerFromContext(ctx),
			AllowConcurrent: true,
			Options:         []UserQuestionOption{{Label: "Allow"}, {Label: "Deny"}},
		}
		ans, err := askUser(ctx, q)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s got %s", req.Backend, ans.Text), nil
	}

	toolsCfg := agent.DefaultEngineToolsConfig()
	toolsCfg.CoderEnabled = true
	toolsCfg.PathRoots = pathroots.New(dirA, "", "")
	toolsCfg.CoderEnv = shellenv.CoderEnv{PathExtra: []string{fakeBinDir}}
	toolsCfg.AgentMaxConcurrency = 4

	engine := agent.New(client, tools.NewRegistry(), agent.Config{MaxSteps: 4, DefaultModel: "test"}, agent.DefaultPromptSpec(),
		agent.WithEngineToolsConfig(toolsCfg),
		agent.WithCoderSessions(runCoder),
	)

	done := make(chan error, 1)
	go func() {
		_, _, runErr := engine.Run(lease.Context, "run two coders with questions", agent.RunOptions{})
		done <- runErr
	}()

	// Wait until BOTH concurrent coders have opened their questions simultaneously!
	qMap := map[string]UserQuestion{}
	for i := 0; i < 2; i++ {
		select {
		case q := <-shownCh:
			if q.Worker == nil || q.Worker.ID == "" || q.Worker.Name == "" {
				t.Fatalf("question %+v missing worker metadata", q)
			}
			if strings.Contains(q.Text, "codex") {
				qMap["codex"] = q
			} else {
				qMap["claude"] = q
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("only %d concurrent coder questions opened", i)
		}
	}
	if qMap["codex"].Worker.ID == qMap["claude"].Worker.ID || qMap["codex"].Worker.Name == qMap["claude"].Worker.Name {
		t.Fatalf("concurrent coder questions share worker identity: %+v vs %+v", qMap["codex"].Worker, qMap["claude"].Worker)
	}

	// Answer codex's approval first -> claude's question must stay open and awaiting.
	if _, ok := control.Choose("console", qMap["codex"].ID, 0); !ok {
		t.Fatal("Choose(codex) = false")
	}
	if !control.AwaitingAnswer("console", "task-coder-q") {
		t.Fatal("AwaitingAnswer = false while claude's question is still open")
	}

	// Now answer claude's question with typed text -> task completes with both results in order.
	if !control.AnswerText("console", qMap["claude"].ID, "use option B") {
		t.Fatal("AnswerText(claude) = false")
	}
	if runErr := <-done; runErr != nil {
		t.Fatalf("Run() error = %v", runErr)
	}

	var toolMsgs []llm.Message
	for _, m := range llmCalls[1].Messages {
		if m.Role == "tool" {
			toolMsgs = append(toolMsgs, m)
		}
	}
	if len(toolMsgs) != 2 || toolMsgs[0].ToolCallID != "coder_1" || toolMsgs[1].ToolCallID != "coder_2" {
		t.Fatalf("toolMsgs = %+v", toolMsgs)
	}
	var res1, res2 agent.SubtaskResult
	if err := json.Unmarshal([]byte(toolMsgs[0].Content), &res1); err != nil {
		t.Fatalf("unmarshal coder_1: %v", err)
	}
	if err := json.Unmarshal([]byte(toolMsgs[1].Content), &res2); err != nil {
		t.Fatalf("unmarshal coder_2: %v", err)
	}
	if res1.Status != agent.SubtaskStatusDone || res1.Output != "codex got Allow" {
		t.Fatalf("coder_1 result = %+v", res1)
	}
	if res2.Status != agent.SubtaskStatusDone || res2.Output != "claude got use option B" {
		t.Fatalf("coder_2 result = %+v", res2)
	}
}

type funcClient func(context.Context, llm.Request) (llm.Result, error)

func (f funcClient) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	return f(ctx, req)
}
