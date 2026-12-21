package taskruntime

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

type stubPostingLiveSender struct {
	posts []livesend.PostRequest
}

func (s *stubPostingLiveSender) SendText(context.Context, string, string) error { return nil }
func (s *stubPostingLiveSender) SendFile(context.Context, string, string, string, string) error {
	return nil
}
func (s *stubPostingLiveSender) NotifyTargets() []string { return nil }
func (s *stubPostingLiveSender) SupportsPosting() bool   { return true }
func (s *stubPostingLiveSender) CreatePost(ctx context.Context, req livesend.PostRequest) (livesend.PostResult, error) {
	if !livesend.CanPublishPost(ctx) {
		return livesend.PostResult{}, livesend.ErrPostUnauthorized
	}
	s.posts = append(s.posts, req)
	return livesend.PostResult{Channel: "stub_post_chan", PostIDs: []string{"p-1"}, URL: "https://example.com/p-1"}, nil
}

func TestPrepareRunChannelPostVisibilityAndAuth(t *testing.T) {
	root := t.TempDir()
	deps := lifecycleTaskRuntimeDeps(func(llmutil.ResolvedRoute) (llm.Client, error) {
		return &lifecycleTaskRuntimeClient{}, nil
	})
	deps.RuntimePaths = runtimepaths.Paths{
		StateDir:     root,
		JournalDir:   filepath.Join(root, "journal"),
		MemoryDBPath: filepath.Join(root, "memory.db"),
	}
	deps.Logger = func() (*slog.Logger, error) { return slog.Default(), nil }
	rt, err := NewRunPreparer(deps, BootstrapOptions{})
	if err != nil {
		t.Fatalf("NewRunPreparer() error = %v", err)
	}
	defer func() { _ = rt.Close() }()

	// Without any running posting channel, even Owner should not get channel_post.
	{
		reg := tools.NewRegistry()
		prepared, err := rt.PrepareEngine(audience.NewContext(context.Background(), audience.Owner()), RunRequest{
			Task:     "post an update",
			Registry: reg,
		})
		if err != nil {
			t.Fatalf("PrepareEngine() error = %v", err)
		}
		_ = prepared.Cleanup()
		if _, ok := reg.Get("channel_post"); ok {
			t.Fatal("channel_post registered with no active posting channel")
		}
	}

	sender := &stubPostingLiveSender{}
	unregister := livesend.Register("stub_post_chan", sender)
	defer unregister()

	cases := []struct {
		name      string
		ctx       context.Context
		subtask   bool
		wantTool  bool
		wantAllow bool
	}{
		{
			name:      "owner session (console or built-in channel owner)",
			ctx:       audience.NewContext(context.Background(), audience.Owner()),
			wantTool:  true,
			wantAllow: true,
		},
		{
			name:      "authorized proactive run",
			ctx:       livesend.WithPostAuthorized(context.Background()),
			wantTool:  true,
			wantAllow: true,
		},
		{
			name:      "outsider contact DM",
			ctx:       audience.NewContext(context.Background(), audience.Contact("tg:12345")),
			wantTool:  false,
			wantAllow: false,
		},
		{
			name:      "group conversation",
			ctx:       audience.NewContext(context.Background(), audience.Conversation("discord:200")),
			wantTool:  false,
			wantAllow: false,
		},
		{
			name:      "zero audience",
			ctx:       context.Background(),
			wantTool:  false,
			wantAllow: false,
		},
		{
			name:      "owner subtask",
			ctx:       audience.NewContext(context.Background(), audience.Owner()),
			subtask:   true,
			wantTool:  false,
			wantAllow: true,
		},
	}

	postTool := builtin.NewChannelPostTool()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.ctx
			if tc.subtask {
				ctx = agent.WithSubtaskDepth(ctx, 1)
			}
			reg := tools.NewRegistry()
			prepared, err := rt.PrepareEngine(ctx, RunRequest{
				Task:     "hello",
				Registry: reg,
			})
			if err != nil {
				t.Fatalf("PrepareEngine() error = %v", err)
			}
			defer func() { _ = prepared.Cleanup() }()

			_, hasTool := reg.Get("channel_post")
			if hasTool != tc.wantTool {
				t.Fatalf("channel_post visible = %v, want %v", hasTool, tc.wantTool)
			}

			_, execErr := postTool.Execute(ctx, map[string]any{"text": "hello timeline"})
			if tc.wantAllow && execErr != nil {
				t.Fatalf("Execute() unexpected error = %v", execErr)
			}
			if !tc.wantAllow && !errors.Is(execErr, livesend.ErrPostUnauthorized) {
				t.Fatalf("Execute() error = %v, want ErrPostUnauthorized", execErr)
			}
		})
	}
}
