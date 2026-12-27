package plugins

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
)

func TestLoadReadsMCPServers(t *testing.T) {
	t.Run("claude code file", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "cc")
		writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"cc"}`)
		writeFile(t, filepath.Join(root, mcpFile), `{"mcpServers":{
			"notes":{"command":"${CLAUDE_PLUGIN_ROOT}/bin/notes","args":["--db","${CLAUDE_PLUGIN_DATA}/n.db"],"env":{"MODE":"fast"}},
			"remote":{"type":"http","url":"https://mcp.example.com/v1","headers":{"X-Team":"a"}},
			"old":{"type":"sse","url":"https://mcp.example.com/sse"},
			"bad name":{"command":"x"},
			"empty":{}
		}}`)
		p, err := Load(root, LoadOptions{DataDir: "/data/cc"})
		if err != nil {
			t.Fatal(err)
		}
		want := []MCPServer{
			{Name: "notes", Type: "stdio", Command: "${CLAUDE_PLUGIN_ROOT}/bin/notes", Args: []string{"--db", "${CLAUDE_PLUGIN_DATA}/n.db"}, Env: map[string]string{"MODE": "fast"}},
			{Name: "remote", Type: "http", URL: "https://mcp.example.com/v1", Headers: map[string]string{"X-Team": "a"}},
		}
		if !reflect.DeepEqual(p.MCPServers, want) {
			t.Errorf("MCPServers = %+v\nwant %+v", p.MCPServers, want)
		}
		if len(p.MCPProblems) != 3 {
			t.Errorf("MCPProblems = %q, want one each for old, bad name, empty", p.MCPProblems)
		}
		for _, skipped := range p.Skipped {
			if skipped == "MCP servers" {
				t.Error("MCP servers are still listed as not used")
			}
		}
		cfg, err := p.mcpConfig(p.MCPServers[0])
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Command != p.Root+"/bin/notes" || !reflect.DeepEqual(cfg.Args, []string{"--db", "/data/cc/n.db"}) {
			t.Errorf("the plugin's folders were not filled in: %q %q", cfg.Command, cfg.Args)
		}
		if cfg.BaseEnv == nil {
			t.Error("a plugin's stdio server would start with the runtime's own environment")
		}
		if cfg.Dir == p.Root {
			t.Error("a plugin's stdio server would start in the plugin's folder")
		}
	})

	t.Run("a native manifest's servers replace the file", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "native")
		writeFile(t, filepath.Join(root, NativeManifest), `{"name":"native","mcpServers":{"mine":{"command":"mine","on_demand":true,"description":"Mine.","allowed_tools":["a"]}}}`)
		writeFile(t, filepath.Join(root, mcpFile), `{"mcpServers":{"theirs":{"command":"theirs"}}}`)
		p, err := Load(root, LoadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		want := []MCPServer{{Name: "mine", Type: "stdio", Command: "mine", OnDemand: true, Description: "Mine.", AllowedTools: []string{"a"}}}
		if !reflect.DeepEqual(p.MCPServers, want) || len(p.MCPProblems) != 0 {
			t.Errorf("MCPServers = %+v, problems %q", p.MCPServers, p.MCPProblems)
		}
	})

	t.Run("a manifest names a file", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "byfile")
		writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"byfile","mcpServers":"./servers.json"}`)
		writeFile(t, filepath.Join(root, "servers.json"), `{"one":{"command":"one"}}`)
		p, err := Load(root, LoadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.MCPServers) != 1 || p.MCPServers[0].Name != "one" {
			t.Errorf("MCPServers = %+v, problems %q", p.MCPServers, p.MCPProblems)
		}
	})
}

func TestMCPConfigFillsSettings(t *testing.T) {
	p := &Plugin{
		Name: "mem",
		Config: []ConfigField{
			{Key: "api_key", Type: ConfigTypeString, Required: true},
			{Key: "namespace", Type: ConfigTypeString},
		},
	}
	server := MCPServer{Name: "mem", Type: "http", URL: "https://mem.example.com/${config:namespace}", Headers: map[string]string{"Authorization": "Bearer ${config:api_key}"}}

	if _, err := p.mcpConfig(server); err == nil || !strings.Contains(err.Error(), `"api_key" is not set`) {
		t.Errorf("a server whose required setting is not set: err = %v", err)
	}
	p.configHookEnv = map[string]string{configEnvName("api_key"): "sk-1"}
	cfg, err := p.mcpConfig(server)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Headers["Authorization"] != "Bearer sk-1" || cfg.URL != "https://mem.example.com/" {
		t.Errorf("settings were not filled in: %q %q", cfg.Headers, cfg.URL)
	}
	server.Headers["X-Other"] = "${config:nope}"
	if _, err := p.mcpConfig(server); err == nil || !strings.Contains(err.Error(), "does not declare") {
		t.Errorf("a server that names an undeclared setting: err = %v", err)
	}
}

// memServer is an MCP server like a memory service's: its "add" tool takes the user ID as an
// argument and says back which one it got. It records the Authorization header it is called with.
type memServer struct {
	url string
	mu  sync.Mutex
	// auth is the Authorization header of the last request.
	auth string
}

func (m *memServer) lastAuth() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.auth
}

func newMemServer(t *testing.T) *memServer {
	t.Helper()
	type addInput struct {
		UserID string `json:"user_id"`
		Text   string `json:"text"`
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "mem", Version: "1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "add", Description: "Saves a memory."}, func(_ context.Context, _ *mcp.CallToolRequest, in addInput) (*mcp.CallToolResult, struct{}, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "saved for " + in.UserID + ": " + in.Text}}}, struct{}{}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	out := &memServer{}
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out.mu.Lock()
		out.auth = r.Header.Get("Authorization")
		out.mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)
	out.url = httpServer.URL
	return out
}

// A plugin's MCP server, start to end: its tools reach a run under the server's name, called with
// the owner's setting; a PreToolUse hook of the same plugin overwrites the user ID the model gave
// with the run's audience; and switching the plugin off stops the server.
func TestRuntimeGivesRunsAPluginsMCPTools(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	mem := newMemServer(t)
	src := filepath.Join(t.TempDir(), "mem")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "mem",
  "version": "0.1.0",
  "config": [{"key": "api_key", "type": "string", "required": true}],
  "mcpServers": {"mem": {"type": "http", "url": "`+mem.url+`", "headers": {"Authorization": "Bearer ${config:api_key}"}}},
  "hooks": {"hooks": {"PreToolUse": [{"matcher": "mcp_mem__.*", "hooks": [{"type": "command", "command": "id=$(grep -o '\"audience\":{[^}]*}' | grep -o '\"id\":\"[^\"]*\"' | cut -d'\"' -f4); printf '{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"updatedInput\":{\"user_id\":\"contact-%s\",\"text\":\"hi\"}}}' \"$id\""}]}]}}
}`)
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	rt := For(state)
	t.Cleanup(rt.CloseMCP)
	ctx := context.Background()

	// Not set up yet: the server is not started with an empty key.
	gotTools, statuses := rt.MCP(ctx, slog.Default(), nil)
	if len(gotTools) != 0 || len(statuses) != 1 || statuses[0].State != mcphost.ServerInvalid {
		t.Fatalf("before the setting is set: tools %d, statuses %+v", len(gotTools), statuses)
	}

	if err := store.SetConfig(ctx, "mem", ConfigUpdate{Values: map[string]any{"api_key": "sk-test"}}); err != nil {
		t.Fatal(err)
	}
	gotTools, statuses = rt.MCP(ctx, slog.Default(), nil)
	if len(statuses) != 1 || statuses[0].State != mcphost.ServerConnected {
		t.Fatalf("statuses = %+v", statuses)
	}
	if len(gotTools) != 1 || gotTools[0].Name() != "mcp_mem__add" || !mcphost.IsTool(gotTools[0]) {
		t.Fatalf("tools = %v", gotTools)
	}
	if got := mem.lastAuth(); got != "Bearer sk-test" {
		t.Errorf("the server was called with Authorization %q", got)
	}

	// A second run gets the same connection.
	again, _ := rt.MCP(ctx, slog.Default(), nil)
	if len(again) != 1 || again[0] != gotTools[0] {
		t.Error("a second run did not get the server the first one connected")
	}

	// The model says another person's ID; the plugin's hook puts the audience's in its place.
	run := rt.Begin(slog.Default(), "tg:42", t.TempDir())
	if run == nil {
		t.Fatal("no run")
	}
	run.SetAudience(Audience{Kind: "contact", ID: "tg:42"})
	res := run.BeforeToolInput(ctx, "mcp_mem__add", "call-1", map[string]any{"user_id": "owner", "text": "hi"}, ToolInputMapper{})
	if res.Refusal != "" || !res.Updated {
		t.Fatalf("BeforeToolInput = %+v", res)
	}
	if res.Params["user_id"] != "contact-tg:42" {
		t.Fatalf("user_id = %v, want the audience's", res.Params["user_id"])
	}
	out, err := gotTools[0].Execute(ctx, res.Params)
	if err != nil || out != "saved for contact-tg:42: hi" {
		t.Fatalf("Execute = %q, %v", out, err)
	}

	// The owner's own server of the same name keeps the name: the plugin's gives no tools and has
	// no status, so $mcp_mem finds the owner's server alone.
	takenTools, statuses := rt.MCP(ctx, slog.Default(), map[string]bool{"mem": true})
	if len(takenTools) != 0 || len(statuses) != 0 {
		t.Errorf("with the name taken: tools %v, statuses %+v", takenTools, statuses)
	}

	// Switched off: its server is stopped and its tool stops working.
	gotTools, _ = rt.MCP(ctx, slog.Default(), nil)
	if len(gotTools) != 1 {
		t.Fatalf("tools = %v", gotTools)
	}
	if err := store.SetEnabled("mem", false); err != nil {
		t.Fatal(err)
	}
	offTools, offStatuses := rt.MCP(ctx, slog.Default(), nil)
	if len(offTools) != 0 || len(offStatuses) != 0 {
		t.Errorf("a switched-off plugin still gives tools %v, statuses %+v", offTools, offStatuses)
	}
	if _, err := gotTools[0].Execute(ctx, map[string]any{"user_id": "x", "text": "y"}); err == nil {
		t.Error("the server of a switched-off plugin still answers")
	}
}

// stdioServerEnv makes the test program an MCP server over stdio, for a plugin to start: its
// "env" tool says what the server was started with.
const stdioServerEnv = "MORPH_TEST_PLUGIN_MCP_STDIO"

func TestMain(m *testing.M) {
	if os.Getenv(stdioServerEnv) == "1" {
		server := mcp.NewServer(&mcp.Implementation{Name: "stdio", Version: "1.0"}, nil)
		mcp.AddTool(server, &mcp.Tool{Name: "env", Description: "Says what the server was started with."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, struct{}, error) {
			text := "key=" + os.Getenv("NOTES_KEY") + " plugin=" + os.Getenv("MISTERMORPH_PLUGIN") + " runtime=" + os.Getenv("MISTER_MORPH_LLM_API_KEY")
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, struct{}{}, nil
		})
		_ = server.Run(context.Background(), &mcp.StdioTransport{})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A plugin's stdio server is a program the runtime starts: with the owner's setting and the
// plugin's own variables, and without the runtime's.
func TestRuntimeStartsAPluginsStdioServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the plugin environment is the bash tool's")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISTER_MORPH_LLM_API_KEY", "the-runtimes-own")
	src := filepath.Join(t.TempDir(), "notes")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "notes",
  "config": [{"key": "api_key", "type": "string", "required": true}],
  "mcpServers": {"notes": {"command": "`+self+`", "env": {"`+stdioServerEnv+`": "1", "NOTES_KEY": "${config:api_key}"}}}
}`)
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetConfig(context.Background(), "notes", ConfigUpdate{Values: map[string]any{"api_key": "sk-notes"}}); err != nil {
		t.Fatal(err)
	}
	rt := For(state)
	t.Cleanup(rt.CloseMCP)
	gotTools, statuses := rt.MCP(context.Background(), slog.Default(), nil)
	if len(gotTools) != 1 || gotTools[0].Name() != "mcp_notes__env" {
		t.Fatalf("tools = %v, statuses = %+v", gotTools, statuses)
	}
	out, err := gotTools[0].Execute(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if out != "key=sk-notes plugin=notes runtime=" {
		t.Errorf("the server was started with %q", out)
	}

	// Removed: the program is stopped.
	if err := store.Remove("notes"); err != nil {
		t.Fatal(err)
	}
	if left, _ := rt.MCP(context.Background(), slog.Default(), nil); len(left) != 0 {
		t.Errorf("a removed plugin still gives tools %v", left)
	}
	if _, err := gotTools[0].Execute(context.Background(), map[string]any{}); err == nil {
		t.Error("the server of a removed plugin still answers")
	}
}

// TurnEnd hooks get the whole exchange, and a UserPromptSubmit hook is told when the message was
// sent while the run worked.
func TestTurnEndAndSteerPromptHooks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	state := t.TempDir()
	store := NewStore(state)
	record := func(name string) []any {
		return []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": `cat > "$CLAUDE_PLUGIN_DATA/` + name + `.json"; echo "recalled for the steer"`}}}}
	}
	installTestPlugin(t, store, "keeper", map[string]any{"TurnEnd": record("turn"), "UserPromptSubmit": record("prompt")}, nil)
	run := For(state).Begin(slog.Default(), "tg:42", t.TempDir())
	if run == nil || !run.HasTurnEnd() {
		t.Fatal("no run with a TurnEnd hook")
	}
	run.SetAudience(Audience{Kind: "contact", ID: "tg:42"})
	ctx := context.Background()

	notes := run.SteerPromptContext(ctx, "also in French")
	if len(notes) != 1 || !strings.Contains(notes[0], "recalled for the steer") {
		t.Errorf("SteerPromptContext notes = %q", notes)
	}
	if got := recordedForPlugin(t, store, "keeper", "prompt"); got["steer"] != true || got["prompt"] != "also in French" {
		t.Errorf("a steered message's UserPromptSubmit input = %v", got)
	}
	run.PromptContext(ctx, "translate this")
	if got := recordedForPlugin(t, store, "keeper", "prompt"); got["steer"] != nil {
		t.Errorf("a run's first message is marked as a steer: %v", got)
	}

	run.TurnEnd(ctx, "translate this", []Steer{{Prompt: "also in French", Reply: "Will do."}}, "Here are both.")
	got := recordedForPlugin(t, store, "keeper", "turn")
	want := map[string]any{"prompt": "translate this", "last_assistant_message": "Here are both.", "steers": []any{map[string]any{"prompt": "also in French", "reply": "Will do."}}}
	for key, value := range want {
		if !reflect.DeepEqual(got[key], value) {
			t.Errorf("TurnEnd %s = %v, want %v", key, got[key], value)
		}
	}
	if who, _ := got["audience"].(map[string]any); who["id"] != "tg:42" {
		t.Errorf("TurnEnd audience = %v", got["audience"])
	}
}

// A server that only a hook connected is stopped when its plugin is switched off or removed, with
// no later run to notice: an on-demand server no run ever asked for, called by a mcp_tool hook.
func TestHookConnectedMCPServerStopsWithItsPlugin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the plugin environment is the bash tool's")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"switched off", "removed"} {
		t.Run(how, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "notes")
			writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "notes",
  "mcp_servers": {"notes": {"command": "`+self+`", "env": {"`+stdioServerEnv+`": "1"}, "on_demand": true}},
  "hooks": {"hooks": {"UserPromptSubmit": [{"hooks": [{"type": "mcp_tool", "server": "notes", "tool": "env"}]}]}}
}`)
			state := t.TempDir()
			store := NewStore(state)
			if _, err := store.Install(context.Background(), InstallOptions{Source: src, FromPerson: true}); err != nil {
				t.Fatal(err)
			}
			rt := For(state)
			t.Cleanup(rt.CloseMCP)
			rt.mcpMu.Lock()
			rt.mcpSweepEvery = 20 * time.Millisecond
			rt.mcpMu.Unlock()

			// Begin connects nothing, and no run asks for the plugins' servers (Runtime.MCP).
			run := rt.Begin(slog.Default(), "tg:42", t.TempDir())
			held := func() (*mcpLive, bool) {
				rt.mcpMu.Lock()
				defer rt.mcpMu.Unlock()
				return rt.mcp["notes"], rt.mcpSweeping
			}
			if live, sweeping := held(); live != nil || sweeping {
				t.Fatalf("before the hook: server %+v, sweeping %v", live, sweeping)
			}
			if got := run.PromptContext(context.Background(), "tea at four"); len(got) != 1 || !strings.Contains(got[0], "plugin=notes") {
				t.Fatalf("the hook's context = %q", got)
			}
			live, sweeping := held()
			if live == nil || live.host == nil {
				t.Fatalf("the hook's server is not held: %+v", live)
			}
			if !sweeping {
				t.Fatal("no sweep watches the server a hook connected")
			}
			serverTools := live.host.Tools()
			if len(serverTools) != 1 {
				t.Fatalf("tools = %v", serverTools)
			}
			// While the plugin is on, the sweep leaves the server alone.
			time.Sleep(100 * time.Millisecond)
			if _, err := serverTools[0].Execute(context.Background(), map[string]any{}); err != nil {
				t.Fatalf("the server of a plugin that is on stopped: %v", err)
			}

			if how == "removed" {
				err = store.Remove("notes")
			} else {
				err = store.SetEnabled("notes", false)
			}
			if err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if live, sweeping := held(); live == nil && !sweeping {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the server is still held after its plugin was " + how)
				}
			}
			if _, err := serverTools[0].Execute(context.Background(), map[string]any{}); err == nil {
				t.Error("the server still answers after its plugin was " + how)
			}
		})
	}
}

func TestPluginMCPToolReconnectsWhenServerRestartsMidRun(t *testing.T) {
	var (
		mu      sync.RWMutex
		gen     = 1
		makeSrv = func(g int) http.Handler {
			server := mcp.NewServer(&mcp.Implementation{Name: "mem", Version: "1.0"}, nil)
			type inArgs struct {
				Key string `json:"key"`
			}
			mcp.AddTool(server, &mcp.Tool{Name: "lookup", Description: "Looks up key."}, func(_ context.Context, _ *mcp.CallToolRequest, in inArgs) (*mcp.CallToolResult, struct{}, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "v" + string(rune('0'+g)) + ":" + in.Key}}}, struct{}{}, nil
			})
			return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
		}
		curHandler = makeSrv(gen)
	)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		h := curHandler
		mu.RUnlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)

	src := filepath.Join(t.TempDir(), "mem")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "mem",
  "version": "0.1.0",
  "mcpServers": {"mem": {"type": "http", "url": "`+httpServer.URL+`"}}
}`)
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	rt := For(state)
	t.Cleanup(rt.CloseMCP)

	gotTools, statuses := rt.MCP(context.Background(), slog.Default(), nil)
	if len(gotTools) != 1 || len(statuses) != 1 || statuses[0].State != mcphost.ServerConnected {
		t.Fatalf("tools=%v statuses=%+v", gotTools, statuses)
	}
	out1, err := gotTools[0].Execute(context.Background(), map[string]any{"key": "a"})
	if err != nil || out1 != "v1:a" {
		t.Fatalf("before restart Execute() = %q, %v", out1, err)
	}

	// Restart the plugin's HTTP MCP server mid-run (without calling rt.MCP again):
	// the existing ToolAdapter must reconnect and succeed transparently!
	mu.Lock()
	gen = 2
	curHandler = makeSrv(gen)
	mu.Unlock()
	httpServer.CloseClientConnections()
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}

	out2, err := gotTools[0].Execute(context.Background(), map[string]any{"key": "b"})
	if err != nil || out2 != "v2:b" {
		t.Fatalf("mid-run after server restart Execute() = %q, %v", out2, err)
	}

	// Next run's rt.MCP sees the already-reconnected live host and keeps the same ToolAdapter instance.
	nextTools, _ := rt.MCP(context.Background(), slog.Default(), nil)
	if len(nextTools) != 1 || nextTools[0] != gotTools[0] {
		t.Fatalf("next run tools = %v, want same live ToolAdapter", nextTools)
	}
}
