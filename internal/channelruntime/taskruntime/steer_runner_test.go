package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// steerStubTool is a tool of a steer test's run: it counts its calls.
type steerStubTool struct {
	name     string
	deferred bool

	mu    sync.Mutex
	calls []map[string]any
}

func (t *steerStubTool) Name() string        { return t.name }
func (t *steerStubTool) Description() string { return "stub " + t.name }
func (t *steerStubTool) ParameterSchema() string {
	return `{"type":"object","additionalProperties":true}`
}
func (t *steerStubTool) Deferred() bool { return t.deferred }
func (t *steerStubTool) Execute(_ context.Context, params map[string]any) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls = append(t.calls, params)
	return t.name + " ok", nil
}

func (t *steerStubTool) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.calls)
}

// steerHarness runs a channel's task on taskruntime.Runtime with a run control and a steer
// responder, as a channel runtime does, with a scripted model.
type steerHarness struct {
	t         *testing.T
	rt        *Runtime
	control   *runtimecontrol.RunControl
	responder *runtimecontrol.SteerResponder
	stateDir  string
	tools     map[string]*steerStubTool
	// memoryDB and journalDir are set for a run with memories (steerHarnessOptions.memories); a
	// run with memories is the owner's, and with memoriesReadOnly one that may not save.
	memoryDB, journalDir string
	memoriesReadOnly     bool

	mu           sync.Mutex
	mainRequests []llm.Request
	steerReqs    []llm.Request
	steerRunIDs  []string
	replies      []runtimecontrol.SteerReply
	plainReplies int
	compactions  int
	// steerScript answers the steer run's model calls, by call number from 1.
	steerScript func(call int, req llm.Request) llm.Result
	// mainScript answers the task's model calls, by call number from 1; onMain runs inside each.
	mainScript func(call int, req llm.Request) llm.Result
	onMain     func(call int)
}

const steerHarnessTaskID = "task_main"

func isSteerRequest(req llm.Request) bool {
	for _, message := range req.Messages {
		if strings.Contains(message.Content, "[[ Steer Reply ]]") {
			return true
		}
	}
	return false
}

// steerHarnessCheckpoint is what the harness's model answers a request to compact the context.
const steerHarnessCheckpoint = `{"summary":"Earlier: the user and the agent went through the launch notes.","user_intent":["Plan the launch."],"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`

func (h *steerHarness) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	if strings.HasSuffix(req.Scene, "context_compact") {
		h.mu.Lock()
		h.compactions++
		h.mu.Unlock()
		return llm.Result{Text: steerHarnessCheckpoint}, nil
	}
	if isSteerRequest(req) {
		h.mu.Lock()
		h.steerReqs = append(h.steerReqs, req)
		h.steerRunIDs = append(h.steerRunIDs, llmstats.RunIDFromContext(ctx))
		call := len(h.steerReqs)
		script := h.steerScript
		h.mu.Unlock()
		return script(call, req), nil
	}
	h.mu.Lock()
	h.mainRequests = append(h.mainRequests, req)
	call := len(h.mainRequests)
	script, onMain := h.mainScript, h.onMain
	h.mu.Unlock()
	if onMain != nil {
		onMain(call)
	}
	if script != nil {
		return script(call, req), nil
	}
	return llm.Result{Text: `{"type":"final","output":"Main task done."}`}, nil
}

func newSteerHarness(t *testing.T, toolSearch bool, toolNames ...string) *steerHarness {
	t.Helper()
	return newSteerHarnessWith(t, steerHarnessOptions{toolSearch: toolSearch, stubs: toolNames})
}

type steerHarnessOptions struct {
	toolSearch bool
	// stubs are the names of the run's stub tools ("deferred:" marks one tool search hides); real
	// are tools registered as they are.
	stubs []string
	real  []tools.Tool
	// pluginStateDir, when set, is the state dir whose installed plugins the run has.
	pluginStateDir string
	// llmValues, when set, is the LLM config the run's model profiles are listed from.
	llmValues *llmutil.RuntimeValues
	// contextWindow, when set, is the context window of the run's route.
	contextWindow int64
	// memories gives the run the real memory and journal tools and the saved memories, as the
	// owner; memoriesReadOnly makes it a run that reads them only.
	memories         bool
	memoriesReadOnly bool
}

func newSteerHarnessWith(t *testing.T, opts steerHarnessOptions) *steerHarness {
	t.Helper()
	toolSearch, toolNames := opts.toolSearch, opts.stubs
	h := &steerHarness{t: t, control: runtimecontrol.New(), stateDir: t.TempDir(), tools: map[string]*steerStubTool{}}
	paths := runtimepaths.Paths{CheckpointRoot: h.stateDir}
	if opts.pluginStateDir != "" {
		paths.StateDir, paths.PluginsDir = opts.pluginStateDir, filepath.Join(opts.pluginStateDir, "plugins")
	}
	for _, name := range toolNames {
		deferred := strings.HasPrefix(name, "deferred:")
		name = strings.TrimPrefix(name, "deferred:")
		h.tools[name] = &steerStubTool{name: name, deferred: deferred}
	}
	runtimeTools := toolsutil.RuntimeToolsRegisterConfig{ToolSearch: toolsutil.ToolSearchConfig{Enabled: toolSearch}}
	if opts.memories {
		root := t.TempDir()
		h.memoryDB, h.journalDir, h.memoriesReadOnly = filepath.Join(root, "memory.db"), filepath.Join(root, "journal"), opts.memoriesReadOnly
		paths.MemoryDBPath, paths.JournalDir = h.memoryDB, h.journalDir
		runtimeTools.Memories.Enabled = true
	}
	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2", ContextWindowTokens: opts.contextWindow}}
	var llmValues func() (llmutil.RuntimeValues, error)
	if opts.llmValues != nil {
		llmValues = func() (llmutil.RuntimeValues, error) { return *opts.llmValues, nil }
	}
	rt, err := Bootstrap(depsutil.CommonDependencies{
		LLMValues:       llmValues,
		Logger:          func() (*slog.Logger, error) { return slog.Default(), nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return h, nil },
		Registry: func() *tools.Registry {
			reg := tools.NewRegistry()
			for _, name := range toolNames {
				reg.Register(h.tools[strings.TrimPrefix(name, "deferred:")])
			}
			for _, tool := range opts.real {
				reg.Register(tool)
			}
			return reg
		},
		RuntimeToolsConfig: runtimeTools,
		RuntimePaths:       paths,
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			spec := agent.DefaultPromptSpec()
			spec.Blocks = append(spec.Blocks, agent.PromptBlock{Content: "Persona: you are Morph, a careful assistant."})
			return spec, nil, nil
		},
	}, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 6, ToolRepeatLimit: 4}})
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	h.rt = rt
	h.responder = runtimecontrol.NewSteerResponder(context.Background(), func(context.Context, runtimecontrol.SteerReplyRequest) (string, error) {
		h.mu.Lock()
		h.plainReplies++
		h.mu.Unlock()
		return "Plain reply.", nil
	}, runtimecontrol.SteerResponderOptions{Timeout: 10 * time.Second})
	return h
}

// steerDuringFirstCall sends text to the run while its first model call is out, and holds that
// call until the steer reply is delivered.
func (h *steerHarness) steerDuringFirstCall(text string) {
	h.onMain = func(call int) {
		if call != 1 {
			return
		}
		result := h.control.SteerForReply("telegram", "tg:42", text)
		if !result.Found || !result.Queued {
			h.t.Errorf("SteerForReply() = %+v, want queued", result)
			return
		}
		done := make(chan struct{})
		if err := h.responder.Respond(result, func(_ context.Context, reply runtimecontrol.SteerReply) error {
			h.mu.Lock()
			h.replies = append(h.replies, reply)
			h.mu.Unlock()
			close(done)
			return nil
		}); err != nil {
			h.t.Errorf("Respond() error = %v", err)
			return
		}
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			h.t.Error("no steer reply was delivered")
		}
	}
}

// run runs the task, as a channel does: under a lease, with the lease's steer queue.
func (h *steerHarness) run(req RunRequest) (RunResult, error) {
	h.t.Helper()
	lease, err := h.control.StartLease(context.Background(), time.Minute, runtimecontrol.ActiveRun{
		Runtime:         "telegram",
		ConversationKey: "tg:42",
		TaskID:          steerHarnessTaskID,
		Task:            req.Task,
		Snapshot:        func() string { return "Step 1 of 2: reading the brief" },
	})
	if err != nil {
		h.t.Fatalf("StartLease() error = %v", err)
	}
	defer lease.Finish()
	ctx := topiccontext.WithScope(lease.Context, topiccontext.Scope{Runtime: "telegram", ConversationKey: "tg:42"})
	if h.memoryDB != "" {
		ctx = audience.NewContext(ctx, audience.Owner())
		if h.memoriesReadOnly {
			ctx = WithMemoriesReadOnly(ctx)
		}
	}
	req.SteerSource = lease.SteerQueue
	if req.Scene == "" {
		req.Scene = "telegram.loop"
	}
	result, runErr := h.rt.Run(ctx, req)
	h.responder.Wait()
	return result, runErr
}

func (h *steerHarness) snapshot() (main []llm.Request, steer []llm.Request, replies []runtimecontrol.SteerReply) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]llm.Request(nil), h.mainRequests...), append([]llm.Request(nil), h.steerReqs...), append([]runtimecontrol.SteerReply(nil), h.replies...)
}

func metaIndexOf(t *testing.T, req llm.Request) int {
	t.Helper()
	for i, message := range req.Messages {
		if message.Role == "user" && strings.Contains(message.Content, "mister_morph_meta") {
			return i
		}
	}
	t.Fatalf("request has no mister_morph_meta message: %+v", req.Messages)
	return -1
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func steerToolCall(name string, args map[string]any) llm.Result {
	if args == nil {
		args = map[string]any{}
	}
	return llm.Result{ToolCalls: []llm.ToolCall{{ID: "call_" + name, Name: name, Arguments: args}}}
}

func TestSteerRunSendsTheRunsCachedPrefix(t *testing.T) {
	h := newSteerHarness(t, true, "read_file", "bash", "deferred:topic_read")
	// The conversation has a checkpoint and history: both are in the prefix.
	store, err := contextcheckpoint.NewFileStore(h.stateDir, "tg:42")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.Save(context.Background(), 0, agent.ContextCheckpoint{
		Version: 1, Revision: 1, CompactionCount: 1, CreatedAt: now, UpdatedAt: now,
		Message: llm.Message{Role: "user", Content: `{"context_checkpoint":{"summary":"Earlier: the user is planning a launch."}}`},
	}); err != nil {
		t.Fatal(err)
	}
	h.steerDuringFirstCall("when is the launch again?")
	h.steerScript = func(int, llm.Request) llm.Result {
		return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] The launch is on Friday."}`}
	}
	result, err := h.run(RunRequest{
		Task:                   "Write the launch plan",
		History:                []llm.Message{{Role: "user", Content: "The launch is on Friday."}, {Role: "assistant", Content: "Noted: Friday."}},
		CurrentMessage:         &llm.Message{Role: "user", Content: "Write the launch plan"},
		Meta:                   map[string]any{"trigger": "telegram"},
		AfterHistoryNotes:      []string{"[[ Workspace ]] /srv/launch"},
		ContextCheckpointStore: store,
		ReasoningDetails:       true,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	mainReqs, steerReqs, replies := h.snapshot()
	if len(mainReqs) != 1 {
		t.Fatalf("task model calls = %d, want 1: the steer reply handled the message", len(mainReqs))
	}
	if result.Final == nil || result.Final.Output != "Main task done." {
		t.Fatalf("final = %+v", result.Final)
	}
	if len(steerReqs) != 1 {
		t.Fatalf("steer model calls = %d, want 1", len(steerReqs))
	}
	if h.plainReplies != 0 {
		t.Fatal("the plain replier was asked although the run had a steer runner")
	}
	mainReq, steerReq := mainReqs[0], steerReqs[0]

	// What a provider's cache key is derived from: model, scene, system prompt, tools.
	if steerReq.Model != mainReq.Model || steerReq.Scene != mainReq.Scene || steerReq.Scene != "telegram.loop" || steerReq.SessionID != mainReq.SessionID {
		t.Fatalf("steer request model/scene/session = %q/%q/%q, want the task's %q/%q/%q", steerReq.Model, steerReq.Scene, steerReq.SessionID, mainReq.Model, mainReq.Scene, mainReq.SessionID)
	}
	if got, want := mustJSON(t, steerReq.Tools), mustJSON(t, mainReq.Tools); got != want {
		t.Fatalf("steer tools differ from the task's:\nsteer=%s\ntask =%s", got, want)
	}
	if !strings.Contains(mustJSON(t, steerReq.Tools), `"bash"`) || strings.Contains(mustJSON(t, steerReq.Tools), `"topic_read"`) {
		t.Fatalf("steer tools = %s, want the task's schemas untouched (bash kept, deferred tools hidden)", mustJSON(t, steerReq.Tools))
	}
	if steerReq.ReasoningDetails != mainReq.ReasoningDetails || steerReq.ForceJSON != mainReq.ForceJSON {
		t.Fatal("steer request options differ from the task's")
	}
	// Every message up to the history cache marker, byte for byte.
	mainMeta, steerMeta := metaIndexOf(t, mainReq), metaIndexOf(t, steerReq)
	if mainMeta != steerMeta || mainMeta != 4 {
		t.Fatalf("meta index: task %d, steer %d, want 4 (system, checkpoint, two history messages)", mainMeta, steerMeta)
	}
	for i := 0; i < mainMeta; i++ {
		if !reflect.DeepEqual(mainReq.Messages[i], steerReq.Messages[i]) || mustJSON(t, mainReq.Messages[i]) != mustJSON(t, steerReq.Messages[i]) {
			t.Fatalf("message[%d] differs:\ntask =%s\nsteer=%s", i, mustJSON(t, mainReq.Messages[i]), mustJSON(t, steerReq.Messages[i]))
		}
	}
	if mainReq.Messages[0].Role != "system" || !strings.Contains(mainReq.Messages[0].Content, "Persona: you are Morph") {
		t.Fatalf("system message = %+v", mainReq.Messages[0])
	}
	if !strings.Contains(steerReq.Messages[1].Content, "the user is planning a launch") {
		t.Fatalf("steer messages[1] = %q, want the checkpoint", steerReq.Messages[1].Content)
	}

	// After the marker: the task's own notes, the task's state, the steer role, then the steered
	// input.
	tail := steerReq.Messages[steerMeta+1:]
	if len(tail) != 4 {
		t.Fatalf("steer messages after meta = %d, want the task's note, state, role and the input: %+v", len(tail), tail)
	}
	if tail[0].Role != "user" || tail[0].Content != "[[ Workspace ]] /srv/launch" || !reflect.DeepEqual(tail[0], mainReq.Messages[mainMeta+1]) {
		t.Fatalf("steer messages[meta+1] = %+v, want the task's after-history note as the task has it", tail[0])
	}
	tail = tail[1:]
	for _, want := range []string{"[[ Main Task State ]]", "Write the launch plan", "Step 1 of 2: reading the brief"} {
		if !strings.Contains(tail[0].Content, want) {
			t.Errorf("state note misses %q:\n%s", want, tail[0].Content)
		}
	}
	for _, want := range []string{"[[ Steer Reply ]]", "[MAIN_TASK:CONTINUE]", "[MAIN_TASK:APPLY]", "read_file", "tool_search"} {
		if !strings.Contains(tail[1].Content, want) {
			t.Errorf("role note misses %q:\n%s", want, tail[1].Content)
		}
	}
	if tail[2].Role != "user" || tail[2].Content != "when is the launch again?" {
		t.Fatalf("steer current message = %+v", tail[2])
	}
	for _, message := range steerReq.Messages {
		if strings.Contains(message.Content, "[[ Saved Memories ]]") {
			t.Fatal("a steer run of a task without memories has a saved memories note")
		}
	}
	// The reply's usage counts with the task.
	if len(h.steerRunIDs) != 1 || h.steerRunIDs[0] != steerHarnessTaskID {
		t.Fatalf("steer run ids = %v, want the task's id", h.steerRunIDs)
	}
	if len(replies) != 1 || replies[0].Status != runtimecontrol.SteerReplied || replies[0].Text != "The launch is on Friday." {
		t.Fatalf("replies = %+v", replies)
	}
}

func TestSteerRunToolConfinement(t *testing.T) {
	registered := []string{
		"read_file", "web_search", "url_fetch", "workspace_list", "topic_search", "topic_read", "job_list", "todo_list",
		"contacts_list", "memory_save", "memory_search", "journal_search", "journal_read", "work_thread",
		"memory_forget", "bash", "powershell", "write_file", "workspace_use", "job_manage", "contacts_send", "channel_post",
		"send_file", "send_photo", "send_voice", "message_react", "mcp_jira__delete_project",
	}
	cases := []struct {
		tool    string
		args    map[string]any
		allowed bool
	}{
		{tool: "read_file", args: map[string]any{"path": "notes.md"}, allowed: true},
		{tool: "web_search", args: map[string]any{"q": "weather"}, allowed: true},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com"}, allowed: true},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "get", "body": ""}, allowed: true},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "HEAD"}, allowed: true},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "HEAD", "body": nil, "download_path": ""}, allowed: true},
		{tool: "workspace_list", allowed: true},
		{tool: "topic_search", args: map[string]any{"query": "pricing"}, allowed: true},
		{tool: "topic_read", args: map[string]any{"topic_id": "t1"}, allowed: true},
		{tool: "job_list", allowed: true},
		{tool: "todo_list", allowed: true},
		{tool: "contacts_list", allowed: true},
		{tool: "memory_save", args: map[string]any{"content": "likes tea"}, allowed: true},
		{tool: "memory_search", args: map[string]any{"query": "tea"}, allowed: true},
		{tool: "journal_search", args: map[string]any{"query": "budget"}, allowed: true},
		{tool: "journal_read", args: map[string]any{"seq": 3}, allowed: true},
		{tool: "work_thread", args: map[string]any{"title": "Research", "task": "look into it"}, allowed: true},
		{tool: "memory_forget", args: map[string]any{"id": "mem_1"}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "POST"}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "PUT"}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "PATCH"}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "DELETE"}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "body": "x=1"}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "GET", "body": map[string]any{"x": 1}}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "GET", "body": map[string]any{}}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "body": " "}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": 7}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "method": "HEAD", "download_path": "a.pdf"}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "download_path": 3}},
		{tool: "url_fetch", args: map[string]any{"url": "https://example.com", "download_path": "a.pdf"}},
		{tool: "bash", args: map[string]any{"cmd": "rm -rf ."}},
		{tool: "powershell", args: map[string]any{"cmd": "ls"}},
		{tool: "write_file", args: map[string]any{"path": "a.txt", "content": "x"}},
		{tool: "spawn"},
		{tool: "codemode"},
		{tool: "plan_create"},
		{tool: "ask_user"},
		{tool: "workspace_use", args: map[string]any{"path": "/srv"}},
		{tool: "job_manage"},
		{tool: "contacts_send"},
		{tool: "channel_post"},
		{tool: "send_file"},
		{tool: "send_photo"},
		{tool: "send_voice"},
		{tool: "message_react"},
		{tool: "mcp_jira__delete_project"},
	}
	for _, tc := range cases {
		name := tc.tool
		if len(tc.args) > 0 {
			name += " " + mustJSON(t, tc.args)
		}
		t.Run(name, func(t *testing.T) {
			if _, refused := steerToolRefusal(agent.ToolCall{Name: tc.tool, Params: tc.args}, nil); refused == tc.allowed {
				t.Fatalf("steerToolRefusal() refused = %v, want %v", refused, !tc.allowed)
			}
			h := newSteerHarness(t, false, registered...)
			h.steerDuringFirstCall("please look into this")
			var observation string
			h.steerScript = func(call int, req llm.Request) llm.Result {
				if call == 1 {
					return steerToolCall(tc.tool, tc.args)
				}
				observation = req.Messages[len(req.Messages)-1].Content
				return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] I looked into it."}`}
			}
			if _, err := h.run(RunRequest{Task: "Write the launch plan", Meta: map[string]any{"trigger": "telegram"}}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			mainReqs, steerReqs, replies := h.snapshot()
			if len(steerReqs) != 2 {
				t.Fatalf("steer model calls = %d, want 2: a refused call does not end the steer run", len(steerReqs))
			}
			if len(replies) != 1 || replies[0].Status != runtimecontrol.SteerReplied || replies[0].Text != "I looked into it." {
				t.Fatalf("replies = %+v", replies)
			}
			stub := h.tools[tc.tool]
			if tc.allowed {
				if stub.count() != 1 {
					t.Fatalf("%s ran %d times, want 1", tc.tool, stub.count())
				}
				if !strings.Contains(observation, tc.tool+" ok") {
					t.Fatalf("observation = %q, want the tool's result", observation)
				}
				// The reply handled the message: the task ends with the answer it gave.
				if len(mainReqs) != 1 {
					t.Fatalf("task model calls = %d, want 1", len(mainReqs))
				}
				return
			}
			if stub != nil && stub.count() != 0 {
				t.Fatalf("%s ran inside a steer run", tc.tool)
			}
			if !strings.Contains(observation, "cannot run inside a steer reply") && !strings.Contains(observation, "tool '"+tc.tool+"' not found") && !strings.Contains(strings.ToLower(observation), "unknown") && !strings.Contains(observation, "not available") {
				t.Fatalf("observation = %q, want a refusal", observation)
			}
			if stub != nil && !strings.Contains(observation, "leave this to the main task, or hand it to a separate work_thread") {
				t.Fatalf("observation = %q, want the steer refusal", observation)
			}
			// A refused call leaves the message to the task, whatever header the reply has.
			if len(mainReqs) != 2 {
				t.Fatalf("task model calls = %d, want 2: the task applies the message", len(mainReqs))
			}
			note := mainReqs[1].Messages[len(mainReqs[1].Messages)-1].Content
			for _, want := range []string{"[[ Runtime Steer ]]", "please look into this", tc.tool + ": blocked, not run", "I looked into it."} {
				if !strings.Contains(note, want) {
					t.Errorf("the task's steer note misses %q:\n%s", want, note)
				}
			}
			if strings.Contains(note, "MAIN_TASK") {
				t.Fatalf("the task's steer note carries the header:\n%s", note)
			}
		})
	}
}

func TestSteerRunToolSearchStaysLocal(t *testing.T) {
	h := newSteerHarness(t, true, "read_file", "deferred:topic_read", "deferred:job_manage")
	// The conversation found job_manage before: that is what its found tools hold.
	if err := contextcheckpoint.SaveFoundTools(h.stateDir, "tg:42", []string{"job_manage"}, nil); err != nil {
		t.Fatal(err)
	}
	h.steerDuringFirstCall("what did we decide in the pricing topic?")
	h.steerScript = func(call int, req llm.Request) llm.Result {
		switch call {
		case 1:
			return steerToolCall("tool_search", map[string]any{"query": "topic_read"})
		case 2:
			if !strings.Contains(requestTools(req), "topic_read") {
				t.Errorf("steer tools after the search = %s, want topic_read", requestTools(req))
			}
			return steerToolCall("topic_read", map[string]any{"topic_id": "pricing"})
		}
		return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] You settled on 12 dollars."}`}
	}
	if _, err := h.run(RunRequest{Task: "Write the launch plan", Meta: map[string]any{"trigger": "telegram"}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	mainReqs, steerReqs, replies := h.snapshot()
	if len(steerReqs) != 3 || h.tools["topic_read"].count() != 1 {
		t.Fatalf("steer model calls = %d, topic_read calls = %d", len(steerReqs), h.tools["topic_read"].count())
	}
	if got, want := requestTools(steerReqs[0]), requestTools(mainReqs[0]); got != want || !strings.Contains(got, "job_manage") || strings.Contains(got, "topic_read") {
		t.Fatalf("steer first tools = %s, task first tools = %s", got, want)
	}
	if len(replies) != 1 || replies[0].Text != "You settled on 12 dollars." {
		t.Fatalf("replies = %+v", replies)
	}
	// What the steer run found is its own: the conversation's found tools are as they were.
	found, err := contextcheckpoint.LoadFoundTools(h.stateDir, "tg:42")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0] != "job_manage" {
		t.Fatalf("found tools = %v, want only what the conversation found itself", found)
	}
	if len(mainReqs) != 1 || strings.Contains(requestTools(mainReqs[0]), "topic_read") {
		t.Fatalf("task requests = %d, tools = %s", len(mainReqs), requestTools(mainReqs[0]))
	}
}

func TestSteerRunnerLifecycle(t *testing.T) {
	t.Run("before the run's first request and after its end the plain reply is given", func(t *testing.T) {
		h := newSteerHarness(t, false, "read_file")
		h.steerScript = func(int, llm.Request) llm.Result {
			t.Error("a steer run started without a bound run")
			return llm.Result{Text: `{"type":"final","output":"no"}`}
		}
		lease, err := h.control.StartLease(context.Background(), time.Minute, runtimecontrol.ActiveRun{Runtime: "telegram", ConversationKey: "tg:42", TaskID: steerHarnessTaskID})
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Finish()
		// The run is registered, but has not laid out its first request: nothing is bound.
		var mu sync.Mutex
		var replies []runtimecontrol.SteerReply
		deliver := func(_ context.Context, reply runtimecontrol.SteerReply) error {
			mu.Lock()
			defer mu.Unlock()
			replies = append(replies, reply)
			return nil
		}
		early := h.control.SteerForReply("telegram", "tg:42", "early message")
		if err := h.responder.Respond(early, deliver); err != nil {
			t.Fatal(err)
		}
		h.responder.Wait()
		ctx := topiccontext.WithScope(lease.Context, topiccontext.Scope{Runtime: "telegram", ConversationKey: "tg:42"})
		if _, err := h.rt.Run(ctx, RunRequest{Task: "Write the launch plan", SteerSource: lease.SteerQueue, Meta: map[string]any{"trigger": "telegram"}}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		mainReqs, _, _ := h.snapshot()
		if len(mainReqs) != 1 || !strings.Contains(mainReqs[0].Messages[len(mainReqs[0].Messages)-1].Content, "early message") {
			t.Fatalf("task requests = %+v, want the early message taken in as it came", mainReqs)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(replies) != 1 || replies[0].Text != "Plain reply." || h.plainReplies != 1 {
			t.Fatalf("replies = %+v, plain replies = %d", replies, h.plainReplies)
		}
	})

	t.Run("a closed runner serves nothing and unbinds", func(t *testing.T) {
		queue := runtimecontrol.NewSteerQueue(0)
		runner := &steerRunner{ctx: context.Background(), newEngine: func() *agent.Engine {
			t.Error("a closed runner built an engine")
			return nil
		}}
		runner.bind(queue, agent.RunPrefix{Model: "m"})
		runner.close()
		if _, err := runner.RunSteer(context.Background(), runtimecontrol.SteerReplyRequest{Input: "late"}); err != runtimecontrol.ErrSteerRunnerClosed {
			t.Fatalf("RunSteer() after close error = %v, want ErrSteerRunnerClosed", err)
		}
		// A late bind (the run's first request laid out after the run was abandoned) binds nothing.
		runner.bind(queue, agent.RunPrefix{Model: "m"})
		if _, err := runner.RunSteer(context.Background(), runtimecontrol.SteerReplyRequest{Input: "late"}); err != runtimecontrol.ErrSteerRunnerClosed {
			t.Fatalf("RunSteer() error = %v", err)
		}
	})

	t.Run("the run's end cancels a steer run still going", func(t *testing.T) {
		h := newSteerHarness(t, false, "read_file")
		entered := make(chan struct{})
		var once sync.Once
		steerEnded := make(chan error, 1)
		// The steer model call blocks until its context ends.
		blocking := &blockingSteerClient{h: h, entered: func() { once.Do(func() { close(entered) }) }}
		h.rt.ClientDecorator = func(llm.Client, llmutil.ResolvedRoute) llm.Client { return blocking }
		h.onMain = func(call int) {
			if call != 1 {
				return
			}
			result := h.control.SteerForReply("telegram", "tg:42", "one more thing")
			go func() {
				_ = h.responder.Respond(result, func(_ context.Context, reply runtimecontrol.SteerReply) error {
					steerEnded <- reply.Err
					return nil
				})
			}()
			<-entered
			// The person stops the task while the steer reply is being written.
			h.control.Stop("telegram", "tg:42", "user")
		}
		start := time.Now()
		_, _ = h.run(RunRequest{Task: "Write the launch plan", Meta: map[string]any{"trigger": "telegram"}})
		if waited := time.Since(start); waited > 5*time.Second {
			t.Fatalf("the run took %v to end under a stop", waited)
		}
		select {
		case <-steerEnded:
		case <-time.After(5 * time.Second):
			t.Fatal("the steer run outlived its task's run")
		}
	})
}

// blockingSteerClient answers the task's calls from the harness and blocks a steer run's calls
// until their context ends.
type blockingSteerClient struct {
	h       *steerHarness
	entered func()
}

func (c *blockingSteerClient) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	if !isSteerRequest(req) {
		return c.h.Chat(ctx, req)
	}
	c.entered()
	<-ctx.Done()
	return llm.Result{}, ctx.Err()
}

// A steer run may call the plugin MCP tools a plugin's manifest names for it, and no other.
func TestSteerRunMayCallAPluginsSteerTools(t *testing.T) {
	pluginTools := map[string]bool{"mcp_mem__add": true}
	if _, refused := steerToolRefusal(agent.ToolCall{Name: "mcp_mem__add"}, pluginTools); refused {
		t.Error("a tool the plugin names for steer runs was refused")
	}
	if _, refused := steerToolRefusal(agent.ToolCall{Name: "mcp_mem__delete_all"}, pluginTools); !refused {
		t.Error("a plugin MCP tool the manifest does not name was let through")
	}
	if _, refused := steerToolRefusal(agent.ToolCall{Name: "mcp_mem__add"}, nil); !refused {
		t.Error("a plugin MCP tool was let through with no plugin naming it")
	}
	// A call that ran and failed is told from one that was refused.
	step := agent.Step{Action: "mcp_mem__add", Error: errors.New("the service is down")}
	if steerStepRefused(step, pluginTools) {
		t.Error("a steer tool that ran and failed was reported as refused")
	}
}
