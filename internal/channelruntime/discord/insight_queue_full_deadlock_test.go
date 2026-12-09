package discord

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/discordapi"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// insightGatedLLM holds every reply until the gate opens, and says when the first call arrived.
type insightGatedLLM struct {
	entered chan struct{}
	gate    chan struct{}
	once    sync.Once
}

func (l *insightGatedLLM) Chat(ctx context.Context, _ llm.Request) (llm.Result, error) {
	l.once.Do(func() { close(l.entered) })
	select {
	case <-l.gate:
	case <-ctx.Done():
		return llm.Result{}, ctx.Err()
	}
	return llm.Result{Text: `{"type":"final","output":"hello back"}`}, nil
}

// insightStagedGateway sends its first events, waits for a signal, then sends the rest.
type insightStagedGateway struct {
	first []discordapi.Event
	wait  <-chan struct{}
	rest  []discordapi.Event
}

func (g *insightStagedGateway) Run(ctx context.Context, handler discordapi.EventHandler) error {
	for _, event := range g.first {
		handler(ctx, event)
	}
	select {
	case <-g.wait:
	case <-ctx.Done():
		return ctx.Err()
	}
	for _, event := range g.rest {
		handler(ctx, event)
	}
	<-ctx.Done()
	return ctx.Err()
}

// A message that finds its conversation's queue full (16 waiting) is refused at once, with a busy
// reply and a canceled task, and never waits on the bus shard: that shard also delivers the
// conversation's answers, which its runs wait for. The other messages are answered, and Run returns
// when its context ends.
func TestInsight_DiscordQueueFullDeadlocksConversation(t *testing.T) {
	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	model := &insightGatedLLM{entered: make(chan struct{}), gate: make(chan struct{})}
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return testLogger, nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return model, nil },
		Registry:        func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: paths,
	}}
	store, err := daemonruntime.NewTaskViewForTarget("discord", 100, daemonruntime.TaskViewConfig{TasksDir: paths.TasksDir, JournalDir: paths.JournalDir})
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeDiscordAPI{}
	now := time.Now().UTC()
	ann, bob := discordapi.User{ID: "5", Username: "ann"}, discordapi.User{ID: "6", Username: "bob"}
	const burst = 18 // 1 taken by the worker + 16 in its queue + 1 that finds the queue full
	gateway := &insightStagedGateway{
		first: []discordapi.Event{
			gatewayEvent(t, discordapi.EventReady, map[string]any{"user": map[string]any{"id": "42"}, "session_id": "s", "application": map[string]any{"id": "42"}}),
			// Ann's run takes the only slot and stays in the model until the gate opens.
			gatewayEvent(t, discordapi.EventMessageCreate, discordapi.Message{ID: "301", ChannelID: "300", Content: "long job", Timestamp: now, Author: ann}),
		},
		wait: model.entered,
	}
	for i := 1; i <= burst; i++ {
		gateway.rest = append(gateway.rest, gatewayEvent(t, discordapi.EventMessageCreate, discordapi.Message{
			ID: fmt.Sprintf("4%02d", i), ChannelID: "310", Content: fmt.Sprintf("note %d", i), Timestamp: now.Add(time.Duration(i) * time.Millisecond), Author: bob,
		}))
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{BotToken: "token", TaskStore: store, api: api, gateway: gateway, MaxConcurrency: 1})
	}()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Run() did not return within 5s of cancel")
		}
	}
	defer stop()

	count := func(channelID, text string) int {
		api.mu.Lock()
		defer api.mu.Unlock()
		n := 0
		for _, created := range api.created {
			if created.ChannelID == channelID && strings.Contains(created.Message.Content, text) {
				n++
			}
		}
		return n
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// The refusal does not wait for any run: the model is still held.
	lastTask := discordTaskID("310", fmt.Sprintf("4%02d", burst))
	waitFor("the busy reply to the message that found the queue full", func() bool {
		return count("310", runtimecore.ConversationQueueFullReply) == 1
	})
	if task, ok := store.Get(lastTask); !ok || task.Status != daemonruntime.TaskCanceled || task.Error != runtimecore.ConversationQueueFullTaskError {
		t.Fatalf("refused task = %+v (found %v), want canceled with %q", task, ok, runtimecore.ConversationQueueFullTaskError)
	}
	if got := count("310", "hello back"); got != 0 {
		t.Fatalf("answers before the model was released = %d, want 0", got)
	}

	close(model.gate)
	waitFor("the answers to the 17 accepted messages", func() bool { return count("310", "hello back") == burst-1 })
	statuses := map[daemonruntime.TaskStatus]int{}
	for i := 1; i <= burst; i++ {
		if task, ok := store.Get(discordTaskID("310", fmt.Sprintf("4%02d", i))); ok {
			statuses[task.Status]++
		}
	}
	if statuses[daemonruntime.TaskDone] != burst-1 || statuses[daemonruntime.TaskCanceled] != 1 {
		t.Fatalf("task statuses = %v, want %d done and 1 canceled", statuses, burst-1)
	}
	if got := count("310", runtimecore.ConversationQueueFullReply); got != 1 {
		t.Fatalf("busy replies = %d, want 1", got)
	}
	stop()
}
