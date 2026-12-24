package slack

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// threadHistoryClient answers a compaction request with a summary that names the last question
// it was asked to fold, and every other request with a final reply. It keeps the requests.
type threadHistoryClient struct {
	mu       sync.Mutex
	requests []llm.Request
}

func (c *threadHistoryClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, req)
	if strings.HasSuffix(req.Scene, "context_compact") {
		return llm.Result{Text: `{"summary":"` + threadHistorySummary + `","user_intent":["continue"],"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`}, nil
	}
	return llm.Result{Text: fmt.Sprintf(`{"type":"final","output":"answer %02d"}`, len(c.requests))}, nil
}

// requestFor returns the main-loop request whose current message is text.
func (c *threadHistoryClient) requestFor(t *testing.T, text string) llm.Request {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, req := range c.requests {
		if strings.HasSuffix(req.Scene, "context_compact") {
			continue
		}
		if len(req.Messages) > 0 && strings.Contains(req.Messages[len(req.Messages)-1].Content, text) {
			return req
		}
	}
	t.Fatalf("no main-loop request for %q", text)
	return llm.Request{}
}

const threadHistorySummary = "summary of the first turns of thread A"

type threadHistoryReader map[string]string

func (m threadHistoryReader) GetString(key string) string { return m[key] }

func newThreadHistoryState(t *testing.T, client llm.Client) *slackRuntimeState {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "test", Model: "test-model", ContextWindowTokens: 200000}}
	rt, err := taskruntime.Bootstrap(depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return logger, nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
		Registry:        func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: runtimepaths.FromReader(threadHistoryReader{"file_state_dir": t.TempDir(), "file_cache_dir": t.TempDir()}),
	}, taskruntime.BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 3}})
	if err != nil {
		t.Fatalf("taskruntime.Bootstrap() error = %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	runnerCtx, cancelRunner := context.WithCancel(context.Background())
	t.Cleanup(cancelRunner)
	state := &slackRuntimeState{
		logger:             logger,
		taskStore:          daemonruntime.NewMemoryStore(64),
		runControl:         runtimecontrol.New(),
		history:            make(map[string][]chathistory.ChatHistoryItem),
		stickySkillsByConv: make(map[string][]string),
		runtimeBundle:      runtimecore.ChannelRuntimeBundle{TaskRuntime: rt},
	}
	state.runner = runtimecore.NewConversationRunner[string, slackJob](
		runnerCtx,
		make(chan struct{}, 1),
		1,
		func(context.Context, string, slackJob) {},
		runtimecore.ConversationRunnerOptions[string, slackJob]{},
	)
	return state
}

// threadHistoryTurns runs messages in one channel, each in a thread ("" for the channel itself).
type threadHistoryTurns struct {
	t      *testing.T
	state  *slackRuntimeState
	client *threadHistoryClient
	key    string
	turn   int
}

func (h *threadHistoryTurns) run(threadTS, text string) llm.Request {
	h.t.Helper()
	h.turn++
	taskID := fmt.Sprintf("task-%02d", h.turn)
	h.state.taskStore.Upsert(daemonruntime.TaskInfo{ID: taskID, Status: daemonruntime.TaskQueued})
	job := slackJob{
		TaskID:          taskID,
		ConversationKey: h.key,
		TeamID:          "T1",
		ChannelID:       "C1",
		ChatType:        "channel",
		MessageTS:       fmt.Sprintf("1800000000.%06d", h.turn),
		ThreadTS:        threadTS,
		UserID:          "U1",
		Username:        "bob",
		SentAt:          time.Date(2026, 12, 24, 0, h.turn, 0, 0, time.UTC),
		Text:            text,
	}
	h.state.runJob(context.Background(), h.key, job)
	if task, _ := h.state.taskStore.Get(taskID); task.Status != daemonruntime.TaskDone {
		h.t.Fatalf("%q task = %#v, want done", text, task)
	}
	if text == "/ctx compact" {
		return llm.Request{}
	}
	return h.client.requestFor(h.t, text)
}

func (h *threadHistoryTurns) stored(threadTS string) []chathistory.ChatHistoryItem {
	h.t.Helper()
	scope, err := buildSlackHistoryScopeKey("T1", "C1", threadTS)
	if err != nil {
		h.t.Fatal(err)
	}
	h.state.mu.Lock()
	defer h.state.mu.Unlock()
	return append([]chathistory.ChatHistoryItem(nil), h.state.history[scope]...)
}

func threadHistoryHas(req llm.Request, text string) bool {
	for _, msg := range req.Messages {
		if strings.Contains(msg.Content, text) {
			return true
		}
	}
	return false
}

// A thread's checkpoint is its own. Thread A compacts and its history is cut back to the item the
// checkpoint covers through; runs of thread B and of the channel, whose histories never held that
// item, leave the checkpoint alone and read no summary of A; back in A the summary still stands in
// for the turns that were cut.
func TestSlackThreadsKeepTheirOwnContextCheckpoint(t *testing.T) {
	client := &threadHistoryClient{}
	state := newThreadHistoryState(t, client)
	conversationKey, err := buildSlackConversationKey("T1", "C1")
	if err != nil {
		t.Fatal(err)
	}
	h := &threadHistoryTurns{t: t, state: state, client: client, key: conversationKey}
	const threadA, threadB = "1700000000.000001", "1700000000.000002"
	scopeA, _ := buildSlackHistoryScopeKey("T1", "C1", threadA)
	scopeB, _ := buildSlackHistoryScopeKey("T1", "C1", threadB)
	rt := state.runtimeBundle.TaskRuntime

	h.run(threadA, "thread A question 1")
	h.run(threadB, "thread B question 1")
	h.run(threadA, "thread A question 2")
	h.run("", "channel question 1")
	h.run(threadA, "thread A question 3")

	h.run(threadA, "/ctx compact")
	covered := rt.ContextCoveredThrough(scopeA)
	if before := h.stored(threadA); len(before) != 6 || covered != chathistory.BoundaryForItem(before[5]) {
		t.Fatalf("thread A checkpoint covers through %q, want the last of its %d items", covered, len(before))
	}
	for name, key := range map[string]string{"thread B": scopeB, "the channel": conversationKey} {
		if got := rt.ContextCoveredThrough(key); got != "" {
			t.Fatalf("%s has a checkpoint (%q) after thread A compacted", name, got)
		}
	}

	req := h.run(threadA, "thread A question 4")
	if !threadHistoryHas(req, threadHistorySummary) || threadHistoryHas(req, "thread A question 1") {
		t.Fatalf("thread A after its compaction: summary = %v, covered message = %v", threadHistoryHas(req, threadHistorySummary), threadHistoryHas(req, "thread A question 1"))
	}
	// The covered-through item, and the turn since.
	if stored := h.stored(threadA); len(stored) != 3 || chathistory.BoundaryForItem(stored[0]) != covered {
		t.Fatalf("thread A history has %d items, want the covered-through item and one turn", len(stored))
	}

	// Thread B and the channel go on: their own history, no summary of A, A's checkpoint kept.
	for round := 2; round <= 3; round++ {
		req = h.run(threadB, fmt.Sprintf("thread B question %d", round))
		if threadHistoryHas(req, threadHistorySummary) || !threadHistoryHas(req, "thread B question 1") || threadHistoryHas(req, "thread A question") {
			t.Fatalf("thread B round %d: summary of A = %v, own first message = %v", round, threadHistoryHas(req, threadHistorySummary), threadHistoryHas(req, "thread B question 1"))
		}
		req = h.run("", fmt.Sprintf("channel question %d", round))
		if threadHistoryHas(req, threadHistorySummary) || !threadHistoryHas(req, "channel question 1") {
			t.Fatalf("channel round %d: summary of A = %v, own first message = %v", round, threadHistoryHas(req, threadHistorySummary), threadHistoryHas(req, "channel question 1"))
		}
		if got := rt.ContextCoveredThrough(scopeA); got != covered {
			t.Fatalf("round %d: thread A checkpoint covers through %q, want it kept at %q", round, got, covered)
		}
		if stored := h.stored(threadB); len(stored) != 2*round {
			t.Fatalf("round %d: thread B history has %d items, want %d", round, len(stored), 2*round)
		}
	}

	// Back in thread A: the summary, the turn after it, and none of what it covers.
	req = h.run(threadA, "thread A question 5")
	if !threadHistoryHas(req, threadHistorySummary) {
		t.Fatal("thread A lost its summary after other threads ran")
	}
	if !threadHistoryHas(req, "thread A question 4") || threadHistoryHas(req, "thread A question 3") || threadHistoryHas(req, "thread B question") {
		t.Fatalf("thread A history after other threads ran: turn 4 = %v, covered turn 3 = %v, thread B = %v",
			threadHistoryHas(req, "thread A question 4"), threadHistoryHas(req, "thread A question 3"), threadHistoryHas(req, "thread B question"))
	}
	if stored := h.stored(threadA); len(stored) != 5 || chathistory.BoundaryForItem(stored[0]) != covered {
		t.Fatalf("thread A history has %d items, want the covered-through item and two turns", len(stored))
	}
}
