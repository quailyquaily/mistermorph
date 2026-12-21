package consolecmd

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
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

type consoleStubPostingSender struct {
	mu    sync.Mutex
	posts []livesend.PostRequest
}

func (s *consoleStubPostingSender) SendText(context.Context, string, string) error { return nil }
func (s *consoleStubPostingSender) SendFile(context.Context, string, string, string, string) error {
	return nil
}
func (s *consoleStubPostingSender) NotifyTargets() []string { return nil }
func (s *consoleStubPostingSender) SupportsPosting() bool   { return true }
func (s *consoleStubPostingSender) CreatePost(ctx context.Context, req livesend.PostRequest) (livesend.PostResult, error) {
	if !livesend.CanPublishPost(ctx) {
		return livesend.PostResult{}, livesend.ErrPostUnauthorized
	}
	s.mu.Lock()
	s.posts = append(s.posts, req)
	s.mu.Unlock()
	return livesend.PostResult{Channel: "x_js", PostIDs: []string{"post-1"}, URL: "https://x.com/morph/status/post-1"}, nil
}

type consoleChannelPostLLM struct {
	mu             sync.Mutex
	sawChannelPost bool
	called         int
}

func (c *consoleChannelPostLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.mu.Lock()
	c.called++
	turn := c.called
	for _, td := range req.Tools {
		if td.Name == "channel_post" {
			c.sawChannelPost = true
		}
	}
	c.mu.Unlock()

	if turn == 1 {
		return llm.Result{
			ToolCalls: []llm.ToolCall{{
				ID:        "tc-post-console",
				Name:      "channel_post",
				Arguments: map[string]any{"text": "Hello from Console Owner!"},
			}},
		}, nil
	}
	return llm.Result{Text: `{"type":"final","output":"posted from console"}`}, nil
}

func TestConsoleLocalOwnerSessionSeesAndExecutesChannelPost(t *testing.T) {
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	reader := viper.New()
	reader.Set("file_state_dir", stateDir)
	reader.Set("file_cache_dir", cacheDir)
	reader.Set("workspace_dir", t.TempDir())
	paths := runtimepaths.FromReader(reader)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	llmClient := &consoleChannelPostLLM{}

	commonDeps := depsutil.CommonDependencies{
		Logger:     func() (*slog.Logger, error) { return logger, nil },
		LogOptions: func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(purpose string) (llmutil.ResolvedRoute, error) {
			return llmutil.ResolvedRoute{
				Purpose:      purpose,
				Profile:      "main",
				ClientConfig: llmconfig.ClientConfig{Provider: "test", Model: "test-model"},
			}, nil
		},
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return llmClient, nil },
		Registry:        func() *tools.Registry { return tools.NewRegistry() },
		RuntimePaths:    paths,
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
	}

	taskRuntime, err := taskruntime.Bootstrap(commonDeps, taskruntime.BootstrapOptions{
		AgentConfig: agent.Config{MaxSteps: 3},
	})
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	t.Cleanup(func() { _ = taskRuntime.Close() })

	store, err := daemonruntime.NewConsoleFileStore(daemonruntime.ConsoleFileStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	generation := &consoleLocalRuntimeGeneration{
		reader:     reader,
		logger:     logger,
		commonDeps: commonDeps,
		paths:      paths,
		bundle:     &consoleLocalRuntimeBundle{taskRuntime: taskRuntime},
	}
	rt := &consoleLocalRuntime{store: store, streamHub: newConsoleStreamHub()}

	sender := &consoleStubPostingSender{}
	unregister := livesend.Register("x_js", sender)
	defer unregister()

	if err := store.Upsert(daemonruntime.TaskInfo{
		ID:        "task_console_post",
		TopicID:   "topic_owner",
		Task:      "Publish a post to X",
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	final, _, err := rt.runTask(
		audience.NewContext(context.Background(), audience.Owner()),
		"topic_owner",
		consoleLocalTaskJob{
			TaskID:          "task_console_post",
			TopicID:         "topic_owner",
			ConversationKey: "console:topic_owner",
			Task:            "Publish a post to X",
			CreatedAt:       time.Now(),
			Generation:      generation,
			Trigger:         daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit"},
		},
		nil,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("runTask() error = %v", err)
	}
	if final == nil || !strings.Contains(fmt.Sprint(final.Output), "posted from console") {
		t.Fatalf("unexpected final = %+v", final)
	}

	llmClient.mu.Lock()
	saw := llmClient.sawChannelPost
	llmClient.mu.Unlock()
	if !saw {
		t.Fatal("expected Console local Owner session to expose channel_post tool")
	}

	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.posts) != 1 || sender.posts[0].Text != "Hello from Console Owner!" {
		t.Fatalf("expected 1 post from Console Owner session, got %+v", sender.posts)
	}
}
