package taskruntime

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// A run offers the model the tools of an enabled plugin's MCP server, and none with plugins off.
func TestRunOffersAPluginsMCPTools(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "add", Description: "Saves a note."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, struct{}, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, struct{}{}, nil
	})
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(httpServer.Close)

	source := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(filepath.Join(source, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".claude-plugin", "plugin.json"), []byte(`{"name":"notes"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".mcp.json"), []byte(`{"mcpServers":{"notes":{"type":"http","url":"`+httpServer.URL+`"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	if _, err := plugins.NewStore(stateDir).Install(context.Background(), plugins.InstallOptions{Source: source}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plugins.For(stateDir).CloseMCP)

	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	run := func(paths runtimepaths.Paths) llm.Request {
		t.Helper()
		client := &scriptedClient{}
		rt, err := Bootstrap(depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return slog.Default(), nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
			Registry:        func() *tools.Registry { return tools.NewRegistry() },
			RuntimePaths:    paths,
			PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
		}, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 5}})
		if err != nil {
			t.Fatalf("Bootstrap() error = %v", err)
		}
		ctx := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "console", ConversationKey: "console:t1"})
		if _, err := rt.Run(ctx, RunRequest{Task: "save a note"}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if len(client.requests) == 0 {
			t.Fatal("the model was not asked")
		}
		return client.requests[0]
	}

	on := run(runtimepaths.Paths{CheckpointRoot: stateDir, StateDir: stateDir, PluginsDir: filepath.Join(stateDir, "plugins")})
	if !hasRequestTool(on, "mcp_notes__add") {
		t.Errorf("tools = %s, want mcp_notes__add", requestTools(on))
	}
	off := run(runtimepaths.Paths{CheckpointRoot: stateDir, StateDir: stateDir})
	if hasRequestTool(off, "mcp_notes__add") {
		t.Errorf("a plugin's MCP tool reached a run with plugins off")
	}
}
