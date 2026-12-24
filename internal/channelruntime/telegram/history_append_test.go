package telegram

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

// historyRecordingClient answers every main-loop request with a final reply and keeps the
// requests; it keeps the state of every decision-route check and fails the check, so the main
// loop runs.
type historyRecordingClient struct {
	mu       sync.Mutex
	requests []llm.Request
	checks   []string
}

func (c *historyRecordingClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, req)
	return llm.Result{Text: fmt.Sprintf(`{"type":"final","output":"answer %02d"}`, len(c.requests))}, nil
}

func (c *historyRecordingClient) Evaluate(_ context.Context, req llm.EvaluateRequest) (*llm.EvaluateResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checks = append(c.checks, fmt.Sprint(req.State))
	return nil, llm.ErrEvaluateInvalidResponse
}

// requestFor returns the main-loop request whose current message is text.
func (c *historyRecordingClient) requestFor(t *testing.T, text string) llm.Request {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, req := range c.requests {
		if len(req.Messages) > 0 && strings.Contains(req.Messages[len(req.Messages)-1].Content, text) {
			return req
		}
	}
	t.Fatalf("no main-loop request for %q", text)
	return llm.Request{}
}

func (c *historyRecordingClient) lastCheck(t *testing.T) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.checks) == 0 {
		t.Fatal("the decision route was not asked")
	}
	return c.checks[len(c.checks)-1]
}

type historyTestReader map[string]string

func (m historyTestReader) GetString(key string) string { return m[key] }

func newHistoryTestState(t *testing.T, client *historyRecordingClient) *telegramRuntimeState {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	deps := depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return logger, nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
		Registry:        func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: runtimepaths.FromReader(historyTestReader{"file_state_dir": t.TempDir(), "file_cache_dir": t.TempDir()}),
	}
	rt, err := taskruntime.Bootstrap(deps, taskruntime.BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 3}})
	if err != nil {
		t.Fatalf("taskruntime.Bootstrap() error = %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	t.Cleanup(server.Close)

	runnerCtx, cancelRunner := context.WithCancel(context.Background())
	t.Cleanup(cancelRunner)
	state := &telegramRuntimeState{
		logger:             logger,
		api:                newTelegramAPI(server.Client(), server.URL, "token"),
		taskStore:          daemonruntime.NewMemoryStore(64),
		runControl:         runtimecontrol.New(),
		recentHistoryLimit: telegramRecentHistoryLimit("smart"),
		history:            make(map[string][]chathistory.ChatHistoryItem),
		stickySkillsByChat: make(map[string][]string),
		sharedRuntime: runtimecore.ChannelRuntimeBundle{
			TaskRuntime:         rt,
			AddressingClient:    client,
			AddressingModel:     "gpt-5.2",
			LightweightPrecheck: true,
		},
	}
	state.runner = runtimecore.NewConversationRunner[string, telegramJob](
		runnerCtx,
		make(chan struct{}, 1),
		1,
		func(context.Context, string, telegramJob) {},
		runtimecore.ConversationRunnerOptions[string, telegramJob]{},
	)
	return state
}

const historyTestChatID = int64(2002)

func historyTestQuestion(turn int) string { return fmt.Sprintf("question %02d", turn) }

// runHistoryTestTurn asks the decision route about one private message, as an inbound message
// does, and then runs it as a task.
func runHistoryTestTurn(t *testing.T, state *telegramRuntimeState, conversationKey string, turn int) {
	t.Helper()
	text := historyTestQuestion(turn)
	state.runLightweightPrecheck(&telegramMessage{
		MessageID: int64(turn),
		Chat:      &telegramChat{ID: historyTestChatID, Type: "private"},
		From:      &telegramUser{ID: historyTestChatID, Username: "bob"},
		Text:      text,
	}, text, conversationKey)
	taskID := fmt.Sprintf("task-%02d", turn)
	state.taskStore.Upsert(daemonruntime.TaskInfo{ID: taskID, Status: daemonruntime.TaskQueued})
	state.runJob(context.Background(), conversationKey, telegramJob{
		TaskID:          taskID,
		ConversationKey: conversationKey,
		ChatID:          historyTestChatID,
		ChatType:        "private",
		MessageID:       int64(turn),
		SentAt:          time.Date(2026, 12, 24, 0, turn, 0, 0, time.UTC),
		FromUserID:      historyTestChatID,
		FromUsername:    "bob",
		Text:            text,
	})
	if task, _ := state.taskStore.Get(taskID); task.Status != daemonruntime.TaskDone {
		t.Fatalf("turn %d task = %#v, want done", turn, task)
	}
}

// messageIndex returns the index of the first message that contains text, or -1.
func messageIndex(messages []llm.Message, text string) int {
	for index, msg := range messages {
		if strings.Contains(msg.Content, text) {
			return index
		}
	}
	return -1
}

// Turn after turn the main loop gets the whole conversation, with the same first history message,
// while the decision route keeps reading only the last messages.
func TestTelegramHistoryIsAppendOnlyForTheMainLoop(t *testing.T) {
	client := &historyRecordingClient{}
	state := newHistoryTestState(t, client)
	const conversationKey = "tg:2002"
	const turns = 12

	var firstIndex int
	var firstHistory llm.Message
	for turn := 1; turn <= turns; turn++ {
		runHistoryTestTurn(t, state, conversationKey, turn)

		req := client.requestFor(t, historyTestQuestion(turn))
		if turn == 1 {
			continue
		}
		index := messageIndex(req.Messages, historyTestQuestion(1))
		if index < 0 {
			t.Fatalf("turn %d: the main loop lost the first message", turn)
		}
		if turn == 2 {
			firstIndex, firstHistory = index, req.Messages[index]
		} else if index != firstIndex || req.Messages[index].Role != firstHistory.Role || req.Messages[index].Content != firstHistory.Content {
			t.Fatalf("turn %d: first history message moved or changed:\n%d %q\nwant\n%d %q", turn, index, req.Messages[index].Content, firstIndex, firstHistory.Content)
		}
		for earlier := 1; earlier < turn; earlier++ {
			if messageIndex(req.Messages, historyTestQuestion(earlier)) < 0 {
				t.Fatalf("turn %d: the main loop has no %q", turn, historyTestQuestion(earlier))
			}
		}

		// The check before this turn's run saw the turns just before it and none of the old ones.
		check := client.lastCheck(t)
		if !strings.Contains(check, historyTestQuestion(turn-1)) {
			t.Fatalf("turn %d: the decision route did not get the previous message: %s", turn, check)
		}
		if oldest := turn - state.recentHistoryLimit; oldest >= 1 && strings.Contains(check, historyTestQuestion(oldest)) {
			t.Fatalf("turn %d: the decision route got %q, past its recent history: %s", turn, historyTestQuestion(oldest), check)
		}
	}

	state.stateMu.Lock()
	stored := append([]chathistory.ChatHistoryItem(nil), state.history[conversationKey]...)
	state.stateMu.Unlock()
	if len(stored) != 2*turns {
		t.Fatalf("stored history has %d items, want %d", len(stored), 2*turns)
	}
	if stored[0].Text != historyTestQuestion(1) {
		t.Fatalf("stored history starts with %q, want the first message", stored[0].Text)
	}
}

// Once a checkpoint covers the start of the conversation, a finished turn frees the covered
// items and keeps the one the checkpoint covers through, so the checkpoint stays.
func TestTelegramHistoryFreesWhatTheCheckpointCovers(t *testing.T) {
	client := &historyRecordingClient{}
	state := newHistoryTestState(t, client)
	const conversationKey = "tg:2002"
	for turn := 1; turn <= 5; turn++ {
		runHistoryTestTurn(t, state, conversationKey, turn)
	}

	state.stateMu.Lock()
	// The reply to the third message.
	anchor := state.history[conversationKey][5]
	state.stateMu.Unlock()
	coveredThrough := chathistory.BoundaryForItem(anchor)
	prepared, err := state.sharedRuntime.TaskRuntime.PrepareContextHistory(context.Background(), conversationKey, nil, chathistory.ChatHistoryItem{})
	if err != nil {
		t.Fatalf("PrepareContextHistory() error = %v", err)
	}
	now := time.Now().UTC()
	if err := prepared.Store.Save(context.Background(), 0, agent.ContextCheckpoint{
		Version:         1,
		Revision:        1,
		Message:         llm.Message{Role: "user", Content: "summary of the first three turns"},
		CoveredThrough:  coveredThrough,
		CompactionCount: 1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	for turn := 6; turn <= 8; turn++ {
		runHistoryTestTurn(t, state, conversationKey, turn)

		state.stateMu.Lock()
		stored := append([]chathistory.ChatHistoryItem(nil), state.history[conversationKey]...)
		state.stateMu.Unlock()
		// The anchor, turns 4 and 5, and the turns since.
		if want := 1 + 2*(turn-3); len(stored) != want {
			t.Fatalf("turn %d: stored history has %d items, want %d", turn, len(stored), want)
		}
		if chathistory.BoundaryForItem(stored[0]) != coveredThrough {
			t.Fatalf("turn %d: stored history starts with %q, want the covered-through item", turn, stored[0].Text)
		}
		if got := state.sharedRuntime.TaskRuntime.ContextCoveredThrough(conversationKey); got != coveredThrough {
			t.Fatalf("turn %d: checkpoint covers through %q, want it kept at %q", turn, got, coveredThrough)
		}

		req := client.requestFor(t, historyTestQuestion(turn))
		if messageIndex(req.Messages, "summary of the first three turns") < 0 {
			t.Fatalf("turn %d: the main loop has no checkpoint summary", turn)
		}
		if messageIndex(req.Messages, historyTestQuestion(3)) >= 0 {
			t.Fatalf("turn %d: the main loop still has a covered message", turn)
		}
		if messageIndex(req.Messages, historyTestQuestion(4)) < 0 {
			t.Fatalf("turn %d: the main loop lost a message after the checkpoint", turn)
		}
	}
}
