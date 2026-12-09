package telegram

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/llm"
)

// The inbound handler runs with the poll loop waiting on it: a message that finds its conversation's
// queue full is refused at once (a canceled task and a busy reply) and the handler returns.
func TestTelegramInboundIsRefusedWhenConversationQueueIsFull(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "test", Model: "test-model"}}
	runtime, err := taskruntime.NewRunPreparer(depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return logger, nil },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return nil, nil },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.PromptSpec{}, nil, nil
		},
	}, taskruntime.BootstrapOptions{})
	if err != nil {
		t.Fatalf("NewRunPreparer() error = %v", err)
	}
	defer runtime.Close()

	workersCtx, cancel := context.WithCancel(context.Background())
	bus, err := busruntime.StartInproc(busruntime.BootstrapOptions{MaxInFlight: 64, Logger: logger, Component: "telegram-test"})
	if err != nil {
		t.Fatalf("StartInproc() error = %v", err)
	}
	defer bus.Close()
	replies := make(chan string, 64)
	if err := bus.Subscribe(busruntime.TopicChatMessage, func(_ context.Context, message busruntime.BusMessage) error {
		if envelope, err := message.Envelope(); err == nil {
			replies <- envelope.Text
		}
		return nil
	}); err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	store := daemonruntime.NewMemoryStore(64)
	state := &telegramRuntimeState{
		dependencies:     Dependencies{CommonDependencies: depsutil.CommonDependencies{DefaultWorkspaceDir: t.TempDir()}},
		workersCtx:       workersCtx,
		logger:           logger,
		inprocBus:        bus,
		taskStore:        store,
		sharedRuntime:    runtimecore.ChannelRuntimeBundle{TaskRuntime: runtime},
		lastActivity:     make(map[int64]time.Time),
		lastFromUser:     make(map[int64]int64),
		lastFromUsername: make(map[int64]string),
		lastFromName:     make(map[int64]string),
		lastFromFirst:    make(map[int64]string),
		lastFromLast:     make(map[int64]string),
		lastChatType:     make(map[int64]string),
		knownMentions:    make(map[int64]map[string]string),
		planProgressByID: make(map[string]telegramPlanProgressEditState),
	}
	hold := make(chan struct{})
	state.runner = runtimecore.NewConversationRunner[string, telegramJob](workersCtx, make(chan struct{}, 1), 1, func(context.Context, string, telegramJob) {
		<-hold
	}, runtimecore.ConversationRunnerOptions[string, telegramJob]{Logger: logger})
	defer func() {
		close(hold)
		cancel()
		state.runner.WaitClosed()
	}()

	conversationKey, err := busruntime.BuildTelegramTopicConversationKey("12345", 0)
	if err != nil {
		t.Fatalf("BuildTelegramTopicConversationKey() error = %v", err)
	}
	send := func(id int) error {
		payload, err := busruntime.EncodeMessageEnvelope(busruntime.TopicChatMessage, busruntime.MessageEnvelope{
			MessageID: fmt.Sprintf("telegram:12345:%d", id),
			Text:      fmt.Sprintf("note %d", id),
			SentAt:    "2026-07-21T00:00:00Z",
			SessionID: "0194e9d5-2f8f-7000-8000-000000000001",
		})
		if err != nil {
			t.Fatalf("EncodeMessageEnvelope() error = %v", err)
		}
		return state.enqueueInbound(context.Background(), busruntime.BusMessage{
			Direction:       busruntime.DirectionInbound,
			Channel:         busruntime.ChannelTelegram,
			Topic:           busruntime.TopicChatMessage,
			ConversationKey: conversationKey,
			PayloadBase64:   payload,
			Extensions:      busruntime.MessageExtensions{PlatformMessageID: fmt.Sprintf("12345:%d", id), ChatType: "private"},
		})
	}
	// The worker holds at most one job and its queue 16: 40 messages are more than it can take.
	const total = 40
	done := make(chan error, 1)
	go func() {
		for id := 1; id <= total; id++ {
			if err := send(id); err != nil {
				done <- fmt.Errorf("message %d: %w", id, err)
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("enqueueInbound() error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("enqueueInbound() waited for room in a full conversation queue")
	}
	statuses := map[daemonruntime.TaskStatus]int{}
	for _, task := range store.List(daemonruntime.TaskListOptions{Limit: 100}) {
		statuses[task.Status]++
		if task.Status == daemonruntime.TaskCanceled && task.Error != runtimecore.ConversationQueueFullTaskError {
			t.Fatalf("refused task error = %q, want %q", task.Error, runtimecore.ConversationQueueFullTaskError)
		}
	}
	refused := statuses[daemonruntime.TaskCanceled]
	if refused < total-17 || refused >= total {
		t.Fatalf("task statuses = %v, want at least %d canceled for the full queue", statuses, total-17)
	}
	select {
	case text := <-replies:
		if text != runtimecore.ConversationQueueFullReply {
			t.Fatalf("reply = %q, want the busy reply", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no busy reply was published for a refused message")
	}
}
