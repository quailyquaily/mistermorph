package taskruntime

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

// localMCPServer serves the named tools over streamable HTTP and counts requests.
func localMCPServer(t *testing.T, toolNames ...string) (string, *atomic.Int64) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil)
	for _, name := range toolNames {
		mcp.AddTool(server, &mcp.Tool{Name: name, Description: "Tool " + strings.ReplaceAll(name, "_", " ")}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, struct{}, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, struct{}{}, nil
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	requests := &atomic.Int64{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL, requests
}

func onDemandStatus(name, url, description string) mcphost.ServerStatus {
	return mcphost.ServerStatus{
		Config: mcphost.ServerConfig{Name: name, Enable: true, OnDemand: true, Type: "http", URL: url, Description: description},
		State:  mcphost.ServerOnDemand,
	}
}

func TestRunToolCatalog(t *testing.T) {
	url, requests := localMCPServer(t, "search_tickets", "delete_project")
	servers := []mcphost.ServerStatus{
		onDemandStatus("jira", url, "Search tickets in Jira."),
		{Config: mcphost.ServerConfig{Name: "off", Enable: false}, State: mcphost.ServerDisabled},
		{Config: mcphost.ServerConfig{Name: "dup", Enable: true}, State: mcphost.ServerInvalid, Err: context.Canceled},
	}
	catalog := newRunToolCatalog(tools.NewRegistry(), servers, nil)
	defer catalog.Close()

	listed := catalog.Servers()
	if len(listed) != 1 || listed[0].Name != "jira" || listed[0].Connected || listed[0].Description != "Search tickets in Jira." {
		t.Fatalf("servers = %+v, want only jira, not connected", listed)
	}
	if requests.Load() != 0 {
		t.Fatal("listing servers contacted one")
	}

	first, err := catalog.ConnectServer(context.Background(), "JIRA")
	if err != nil || len(first) != 2 {
		t.Fatalf("connect = %v, %v", first, err)
	}
	afterFirst := requests.Load()
	if _, err := catalog.ConnectServer(context.Background(), "jira"); err != nil || requests.Load() != afterFirst {
		t.Fatalf("second connect err = %v, requests %d → %d; want the run's connection reused", err, afterFirst, requests.Load())
	}
	if got := catalog.ServerOfTool("mcp_jira__search_tickets"); got != "jira" {
		t.Fatalf("ServerOfTool = %q", got)
	}
	if loaded := catalog.LoadTools(context.Background(), []string{"mcp_jira__search_tickets", "mcp_gone__x"}); len(loaded) != 1 {
		t.Fatalf("LoadTools = %v, want the one known tool", loaded)
	}
	for _, name := range []string{"off", "dup", "unknown"} {
		if _, err := catalog.ConnectServer(context.Background(), name); err == nil {
			t.Fatalf("connect %s: want an error", name)
		}
	}
}

func TestToolSearchOption(t *testing.T) {
	cfg := toolsutil.ToolSearchConfig{Enabled: true}
	if opt, _, err := ToolSearchOption(tools.NewRegistry(), nil, toolsutil.ToolSearchConfig{}, nil, nil); opt != nil || err != nil {
		t.Fatal("tool search off: want no option")
	}
	if opt, _, err := ToolSearchOption(tools.NewRegistry(), nil, cfg, nil, nil); opt != nil || err != nil {
		t.Fatal("nothing to hide: want no option")
	}
	conflict := tools.NewRegistry()
	_ = conflict.Register(namedTool{name: "tool_search"})
	if _, _, err := ToolSearchOption(conflict, []mcphost.ServerStatus{onDemandStatus("jira", "http://127.0.0.1:1", "")}, cfg, nil, nil); err == nil {
		t.Fatal("a registered tool_search: want a preparation error")
	}
	if opt, _, err := ToolSearchOption(tools.NewRegistry(), []mcphost.ServerStatus{onDemandStatus("jira", "http://127.0.0.1:1", "")}, cfg, nil, nil); opt == nil || err != nil {
		t.Fatalf("on-demand server: option = %v, err = %v; want tool search on", opt != nil, err)
	}
}

type namedTool struct{ name string }

func (t namedTool) Name() string          { return t.name }
func (namedTool) Description() string     { return "stub" }
func (namedTool) ParameterSchema() string { return `{}` }
func (namedTool) Execute(context.Context, map[string]any) (string, error) {
	return "ok", nil
}

// scriptedClient answers with the given results in order and records requests.
type scriptedClient struct {
	results  []llm.Result
	requests []llm.Request
}

func (c *scriptedClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.requests = append(c.requests, req)
	if len(c.requests) > len(c.results) {
		return llm.Result{Text: `{"type":"final","output":"done"}`}, nil
	}
	return c.results[len(c.requests)-1], nil
}

func requestTools(req llm.Request) string {
	var names []string
	for _, tool := range req.Tools {
		names = append(names, tool.Name)
	}
	return strings.Join(names, ",")
}

func TestRunRemembersFoundToolsForTheConversation(t *testing.T) {
	url, _ := localMCPServer(t, "search_tickets", "delete_project")
	stateDir := t.TempDir()
	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	newRuntime := func(client *scriptedClient) *Runtime {
		t.Helper()
		rt, err := Bootstrap(depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return slog.Default(), nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
			Registry:        func() *tools.Registry { return tools.NewRegistry() },
			MCPServers:      []mcphost.ServerStatus{onDemandStatus("jira", url, "Search tickets in Jira.")},
			RuntimeToolsConfig: toolsutil.RuntimeToolsRegisterConfig{
				ToolSearch: toolsutil.ToolSearchConfig{Enabled: true},
			},
			RuntimePaths: runtimepaths.Paths{CheckpointRoot: stateDir},
			PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
		}, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 5}})
		if err != nil {
			t.Fatalf("Bootstrap() error = %v", err)
		}
		return rt
	}
	ctx := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "test", ConversationKey: "tg:42"})

	first := &scriptedClient{results: []llm.Result{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: "tool_search", Arguments: map[string]any{"query": "search tickets", "server": "jira"}}}},
		{ToolCalls: []llm.ToolCall{{ID: "2", Name: "mcp_jira__search_tickets", Arguments: map[string]any{}}}},
	}}
	if _, err := newRuntime(first).Run(ctx, RunRequest{Task: "find the login ticket"}); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if got := requestTools(first.requests[0]); strings.Contains(got, "mcp_jira") || !strings.Contains(got, "tool_search") {
		t.Fatalf("first request tools = %s, want tool_search and no MCP tools", got)
	}
	if got := requestTools(first.requests[1]); !strings.Contains(got, "mcp_jira__search_tickets") || strings.Contains(got, "delete_project") {
		t.Fatalf("after search tools = %s, want only the found tool", got)
	}
	saved, _ := contextcheckpoint.LoadFoundTools(stateDir, "tg:42")
	if len(saved) != 1 || saved[0] != "mcp_jira__search_tickets" {
		t.Fatalf("saved found tools = %v", saved)
	}

	second := &scriptedClient{}
	if _, err := newRuntime(second).Run(ctx, RunRequest{Task: "and the next one"}); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if got := requestTools(second.requests[0]); !strings.Contains(got, "mcp_jira__search_tickets") || strings.Contains(got, "delete_project") {
		t.Fatalf("next message's first request tools = %s, want the remembered tool", got)
	}

	if err := contextcheckpoint.Reset(context.Background(), stateDir, "tg:42"); err != nil {
		t.Fatal(err)
	}
	third := &scriptedClient{}
	if _, err := newRuntime(third).Run(ctx, RunRequest{Task: "after reset"}); err != nil {
		t.Fatalf("third run: %v", err)
	}
	if got := requestTools(third.requests[0]); strings.Contains(got, "mcp_jira") {
		t.Fatalf("after /clear tools = %s, want the remembered tool gone", got)
	}
}

func TestToolSearchDefaultsOnAndStaysOutWithoutMCP(t *testing.T) {
	reader := viper.New()
	configdefaults.Apply(reader)
	cfg := toolsutil.LoadRuntimeToolsRegisterConfigFromReader(reader)
	if !cfg.ToolSearch.Enabled {
		t.Fatal("tools.tool_search.enabled defaults to off, want on")
	}

	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	runWith := func(runCfg toolsutil.RuntimeToolsRegisterConfig) *scriptedClient {
		client := &scriptedClient{}
		rt, err := Bootstrap(depsutil.CommonDependencies{
			Logger:             func() (*slog.Logger, error) { return slog.Default(), nil },
			LogOptions:         func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute:    func(string) (llmutil.ResolvedRoute, error) { return route, nil },
			CreateLLMClient:    func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
			Registry:           func() *tools.Registry { return tools.NewRegistry() },
			RuntimeToolsConfig: runCfg,
			PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
		}, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 2}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rt.Run(context.Background(), RunRequest{Task: "hello"}); err != nil {
			t.Fatal(err)
		}
		return client
	}

	// With default runtime tools, job_manage is deferred, so tool_search turns on and hides job_manage.
	defaultClient := runWith(cfg)
	if got := requestTools(defaultClient.requests[0]); !strings.Contains(got, "tool_search") || strings.Contains(got, "job_manage") {
		t.Fatalf("default runtime tools = %s, want tool_search without job_manage", got)
	}

	// With no MCP and no deferred tools registered, tool_search stays out completely.
	noDeferredCfg := cfg
	noDeferredCfg.JobManage.Enabled = false
	noDeferredCfg.PlanCreate.Enabled = false
	client := runWith(noDeferredCfg)
	if got := requestTools(client.requests[0]); strings.Contains(got, "tool_search") {
		t.Fatalf("no MCP or deferred tools configured, but tools = %s", got)
	}
	if strings.Contains(client.requests[0].Messages[0].Content, "[[ Tool Search ]]") {
		t.Fatal("no MCP or deferred tools configured, but the prompt has the tool search block")
	}
}

// deferredTool is an embedder tool that asks tool search to hide it.
type deferredTool struct{ namedTool }

func (deferredTool) Deferred() bool { return true }

func TestToolSearchOptionHidesDeferredTools(t *testing.T) {
	cfg := toolsutil.ToolSearchConfig{Enabled: true}
	reg := tools.NewRegistry()
	_ = reg.Register(namedTool{name: "read_file"})
	_ = reg.Register(deferredTool{namedTool{name: "inua_window_list"}})
	opt, closeSearch, err := ToolSearchOption(reg, nil, cfg, nil, nil)
	if opt == nil || err != nil {
		t.Fatalf("deferred tool: option = %v, err = %v; want tool search on", opt != nil, err)
	}
	_ = closeSearch()
	if opt, _, _ := ToolSearchOption(reg, nil, cfg, []string{"inua_window_list"}, nil); opt != nil {
		t.Fatal("deferred tool already visible: want no option")
	}
	if !searchHidden(deferredTool{namedTool{name: "x"}}) || searchHidden(namedTool{name: "x"}) {
		t.Fatal("searchHidden must hide deferred tools only")
	}
}

func TestRoleAllowlistFiltersMCPToolSearchCatalogAndDeferredLoadsAtToolLevel(t *testing.T) {
	urlX, requestsX := localMCPServer(t, "read_one", "write_two", "delete_three")
	urlY, requestsY := localMCPServer(t, "other_read")

	role := agent.WorkerRole{Tools: []string{"mcp_serverX__read_one"}}
	// 1. Direct catalog test WITHOUT server-level pre-filtering: proves correctness comes from
	// tool-level filtering on ConnectServer and LoadTools.
	servers := []mcphost.ServerStatus{
		onDemandStatus("serverX", urlX, "Server X with read and write tools."),
		onDemandStatus("serverY", urlY, "Server Y with other tools."),
	}
	catalog := newRunToolCatalogWithAllow(tools.NewRegistry(), servers, role.AllowsTool, nil)
	defer catalog.Close()

	connectedTools, err := catalog.ConnectServer(context.Background(), "serverX")
	if err != nil {
		t.Fatalf("ConnectServer(serverX): %v", err)
	}
	if len(connectedTools) != 1 || connectedTools[0].Name() != "mcp_serverX__read_one" {
		t.Fatalf("ConnectServer(serverX) tools = %v, want only [mcp_serverX__read_one]", connectedTools)
	}
	loaded := catalog.LoadTools(context.Background(), []string{
		"mcp_serverX__read_one",
		"mcp_serverX__write_two",
		"mcp_serverY__other_read",
	})
	if len(loaded) != 1 || loaded[0].Name() != "mcp_serverX__read_one" {
		t.Fatalf("LoadTools = %v, want only [mcp_serverX__read_one]", loaded)
	}
	if requestsY.Load() != 0 {
		t.Fatalf("LoadTools contacted disallowed serverY (%d requests), want 0", requestsY.Load())
	}
	if requestsX.Load() == 0 {
		t.Fatal("expected serverX to have been connected")
	}

	// 2. Full Runtime.Run test with tool_search on, deferred non-MCP tools, and pre-seeded
	// checkpoint foundTools containing disallowed tools from the same MCP server.
	stateDir := t.TempDir()
	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	runToolsCfg := toolsutil.RuntimeToolsRegisterConfig{
		ToolSearch: toolsutil.ToolSearchConfig{Enabled: true},
	}
	runToolsCfg.JobManage.Enabled = true
	newRuntime := func(client *scriptedClient) *Runtime {
		t.Helper()
		rt, err := Bootstrap(depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return slog.Default(), nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
			Registry: func() *tools.Registry {
				reg := tools.NewRegistry()
				_ = reg.Register(namedTool{name: "read_file"})
				_ = reg.Register(namedTool{name: "write_file"})
				_ = reg.Register(deferredTool{namedTool{name: "secret_deferred"}})
				return reg
			},
			MCPServers:         servers,
			RuntimeToolsConfig: runToolsCfg,
			RuntimePaths:       runtimepaths.Paths{CheckpointRoot: stateDir},
			PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
		}, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 6}})
		if err != nil {
			t.Fatalf("Bootstrap: %v", err)
		}
		return rt
	}

	ctx := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "test", ConversationKey: "console:role-mcp"})
	searchClient := &scriptedClient{results: []llm.Result{
		{ToolCalls: []llm.ToolCall{
			{ID: "1", Name: "tool_search", Arguments: map[string]any{"query": "write_two", "server": "serverX"}},
			{ID: "2", Name: "tool_search", Arguments: map[string]any{"query": "Tool", "server": "serverX"}},
			{ID: "3", Name: "tool_search", Arguments: map[string]any{"query": "secret_deferred"}},
		}},
		{ToolCalls: []llm.ToolCall{
			{ID: "4", Name: "mcp_serverX__read_one", Arguments: map[string]any{}},
		}},
	}}
	if _, err := newRuntime(searchClient).Run(ctx, RunRequest{
		Task:         "use serverX",
		AllowedTools: []string{"read_file", "mcp_serverX__read_one"},
	}); err != nil {
		t.Fatalf("Run with tool_search and AllowedTools: %v", err)
	}

	if len(searchClient.requests) < 2 {
		t.Fatalf("expected >= 2 LLM requests, got %d", len(searchClient.requests))
	}
	// Verify tool_search outputs in request[1] messages never surfaced write_two, delete_three, secret_deferred, or job_manage.
	for _, msg := range searchClient.requests[1].Messages {
		if msg.Role != "tool" {
			continue
		}
		for _, forbidden := range []string{"mcp_serverX__write_two", "mcp_serverX__delete_three", `"name":"secret_deferred"`, `"name":"job_manage"`} {
			if strings.Contains(msg.Content, forbidden) {
				t.Fatalf("tool_search leaked forbidden tool %s in observation: %s", forbidden, msg.Content)
			}
		}
	}
	for i, req := range searchClient.requests {
		offered := requestTools(req)
		for _, forbidden := range []string{"write_file", "mcp_serverX__write_two", "mcp_serverX__delete_three", "mcp_serverY__other_read", "secret_deferred", "job_manage"} {
			if strings.Contains(offered, forbidden) {
				t.Fatalf("request[%d] offered forbidden tool %q in %q", i, forbidden, offered)
			}
		}
	}
	if got := requestTools(searchClient.requests[1]); !strings.Contains(got, "mcp_serverX__read_one") || !strings.Contains(got, "read_file") {
		t.Fatalf("request[1] tools = %q, want read_file and mcp_serverX__read_one", got)
	}

	// 3. Deferred/resumed foundTools load path: pre-seed checkpoint found_tools with disallowed
	// tools from serverX and deferred tools, then run with AllowedTools.
	if err := contextcheckpoint.SaveFoundTools(stateDir, "console:role-mcp-resumed", []string{
		"mcp_serverX__read_one",
		"mcp_serverX__write_two",
		"mcp_serverY__other_read",
		"secret_deferred",
		"job_manage",
	}, nil); err != nil {
		t.Fatal(err)
	}
	resumedCtx := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "test", ConversationKey: "console:role-mcp-resumed"})
	resumedClient := &scriptedClient{}
	if _, err := newRuntime(resumedClient).Run(resumedCtx, RunRequest{
		Task:         "follow up",
		AllowedTools: []string{"mcp_serverX__read_one"},
	}); err != nil {
		t.Fatalf("resumed Run: %v", err)
	}
	offeredFirst := requestTools(resumedClient.requests[0])
	if !strings.Contains(offeredFirst, "mcp_serverX__read_one") {
		t.Fatalf("resumed first request tools = %q, want mcp_serverX__read_one", offeredFirst)
	}
	for _, forbidden := range []string{"read_file", "write_file", "mcp_serverX__write_two", "mcp_serverX__delete_three", "mcp_serverY__other_read", "secret_deferred", "job_manage"} {
		if strings.Contains(offeredFirst, forbidden) {
			t.Fatalf("resumed first request offered forbidden tool %q in %q", forbidden, offeredFirst)
		}
	}
}
