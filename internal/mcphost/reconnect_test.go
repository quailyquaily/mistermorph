package mcphost

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testStdioReconnectEnv = "MORPH_TEST_MCPHOST_STDIO_RECONNECT"

func TestMain(m *testing.M) {
	if os.Getenv(testStdioReconnectEnv) == "1" {
		markerFile := os.Getenv("MORPH_TEST_MCPHOST_CRASH_MARKER")
		pid := os.Getpid()
		server := mcp.NewServer(&mcp.Implementation{Name: "stdio-reconnect", Version: "1.0"}, nil)
		type echoInput struct {
			Msg       string `json:"msg"`
			FailError bool   `json:"fail_error,omitempty"`
		}
		mcp.AddTool(server, &mcp.Tool{Name: "echo", Description: "echoes msg with pid"}, func(_ context.Context, _ *mcp.CallToolRequest, in echoInput) (*mcp.CallToolResult, struct{}, error) {
			if in.FailError {
				return &mcp.CallToolResult{
					IsError: true,
					Content: []mcp.Content{&mcp.TextContent{Text: "tool-level failure"}},
				}, struct{}{}, nil
			}
			// If markerFile exists, remove it and crash immediately to simulate unexpected EOF/broken pipe.
			if markerFile != "" {
				if err := os.Remove(markerFile); err == nil {
					os.Exit(1)
				}
			}
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("pid=%d:%s", pid, in.Msg)}},
			}, struct{}{}, nil
		})
		_ = server.Run(context.Background(), &mcp.StdioTransport{})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func newSwappableHTTPMCPHandler(gen int, toolCalls *atomic.Int32) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "swappable", Version: "1.0"}, nil)
	type reqIn struct {
		Val       string `json:"val"`
		IsErrFlag bool   `json:"is_error,omitempty"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "ping_tool", Description: "test tool"}, func(_ context.Context, _ *mcp.CallToolRequest, in reqIn) (*mcp.CallToolResult, struct{}, error) {
		n := toolCalls.Add(1)
		if in.IsErrFlag {
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("app-err-%d", n)}},
			}, struct{}{}, nil
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("gen=%d:%s", gen, in.Val)}},
		}, struct{}{}, nil
	})
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
}

func TestToolAdapterReconnectsHTTPAndSerializesConcurrentRecovery(t *testing.T) {
	var (
		mu          sync.RWMutex
		gen         = 1
		toolCalls   atomic.Int32
		initCount   atomic.Int32
		curHandler  = newSwappableHTTPMCPHandler(gen, &toolCalls)
		dropNextReq atomic.Bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Body != nil {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if bytes.Contains(body, []byte(`"method":"initialize"`)) {
				initCount.Add(1)
			}
		}
		if dropNextReq.CompareAndSwap(true, false) {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		mu.RLock()
		h := curHandler
		mu.RUnlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	host, err := Connect(context.Background(), []ServerConfig{httpServerConfig("alpha", srv.URL)}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = host.Close() })

	tool := host.Tools()[0]
	out, err := tool.Execute(context.Background(), map[string]any{"val": "first"})
	if err != nil || out != "gen=1:first" {
		t.Fatalf("first Execute() = %q, %v", out, err)
	}

	// 1. Do NOT retry result.IsError == true.
	beforeCalls := toolCalls.Load()
	beforeInits := initCount.Load()
	errOut, err := tool.Execute(context.Background(), map[string]any{"val": "bad", "is_error": true})
	if err == nil || !strings.Contains(errOut, "app-err-") {
		t.Fatalf("IsError Execute() = %q, %v; want application error", errOut, err)
	}
	if got := toolCalls.Load() - beforeCalls; got != 1 {
		t.Fatalf("IsError tool invocations = %d, want 1 (must not retry IsError)", got)
	}
	if initCount.Load() != beforeInits {
		t.Fatalf("IsError triggered reconnect: initCount %d -> %d", beforeInits, initCount.Load())
	}

	// 2. Simulate full HTTP MCP server restart (loses all in-memory sessions -> HTTP 404 ErrSessionMissing)
	// and fire 6 concurrent tool calls: per-server mutex + Ping check must redial ONCE and succeed for all 6!
	mu.Lock()
	gen = 2
	curHandler = newSwappableHTTPMCPHandler(gen, &toolCalls)
	mu.Unlock()
	srv.CloseClientConnections()

	beforeInits = initCount.Load()
	const workers = 6
	var wg sync.WaitGroup
	errs := make([]error, workers)
	outs := make([]string, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			outs[idx], errs[idx] = tool.Execute(context.Background(), map[string]any{"val": fmt.Sprintf("w%d", idx)})
		}(i)
	}
	wg.Wait()

	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d Execute() error = %v", i, errs[i])
		}
		if want := fmt.Sprintf("gen=2:w%d", i); outs[i] != want {
			t.Fatalf("worker %d output = %q, want %q", i, outs[i], want)
		}
	}
	if redials := initCount.Load() - beforeInits; redials != 1 {
		t.Fatalf("concurrent reconnect redials = %d, want 1 (serialized via Ping check)", redials)
	}

	// 3. Dropped TCP connection while session still alive on server: Ping succeeds and single retry recovers.
	dropNextReq.Store(true)
	out, err = tool.Execute(context.Background(), map[string]any{"val": "after-drop"})
	if err != nil || out != "gen=2:after-drop" {
		t.Fatalf("after TCP drop Execute() = %q, %v", out, err)
	}

	// 4. Canceled caller context must NOT reconnect or retry.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	beforeInits = initCount.Load()
	if _, err := tool.Execute(canceledCtx, map[string]any{"val": "canceled"}); err == nil {
		t.Fatal("Execute() with canceled ctx succeeded, want error")
	}
	if initCount.Load() != beforeInits {
		t.Fatal("canceled caller ctx triggered reconnect")
	}
}

func TestToolAdapterReconnectsStdioSubprocessOnCrash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stdio crash signal test uses POSIX process semantics")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error = %v", err)
	}
	marker := filepath.Join(t.TempDir(), "crash-once")

	cfg := ServerConfig{
		Name:    "stdio_srv",
		Enable:  true,
		Type:    "stdio",
		Command: self,
		Env: map[string]string{
			testStdioReconnectEnv:             "1",
			"MORPH_TEST_MCPHOST_CRASH_MARKER": marker,
		},
	}
	host, err := ConnectServers(context.Background(), []ServerConfig{cfg}, 5*time.Second, nil)
	if err != nil {
		t.Fatalf("ConnectServers() error = %v", err)
	}
	t.Cleanup(func() { _ = host.Close() })

	tool := host.Tools()[0]
	out1, err := tool.Execute(context.Background(), map[string]any{"msg": "one"})
	if err != nil || !strings.HasSuffix(out1, ":one") {
		t.Fatalf("first stdio call = %q, %v", out1, err)
	}

	// Do NOT retry IsError over stdio either.
	if _, err := tool.Execute(context.Background(), map[string]any{"msg": "bad", "fail_error": true}); err == nil {
		t.Fatal("expected IsError failure")
	}
	outSamePID, err := tool.Execute(context.Background(), map[string]any{"msg": "still-same"})
	if err != nil {
		t.Fatalf("post-IsError call failed: %v", err)
	}
	pid1 := strings.SplitN(out1, ":", 2)[0]
	if !strings.HasPrefix(outSamePID, pid1+":") {
		t.Fatalf("IsError unnecessarily restarted stdio server: %q vs %q", out1, outSamePID)
	}

	// Arm crash marker: next CallTool crashes the subprocess mid-call (removing the marker),
	// and ToolAdapter must redial a fresh subprocess and succeed on its single retry!
	if err := os.WriteFile(marker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	out2, err := tool.Execute(context.Background(), map[string]any{"msg": "two"})
	if err != nil || !strings.HasSuffix(out2, ":two") {
		t.Fatalf("stdio call across subprocess crash = %q, %v", out2, err)
	}
	pid2 := strings.SplitN(out2, ":", 2)[0]
	if pid2 == pid1 {
		t.Fatalf("expected fresh subprocess PID after crash, got same %s", pid2)
	}

	// Once Host.Close() is called, further Execute calls must fail and NOT respawn.
	if err := host.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := tool.Execute(context.Background(), map[string]any{"msg": "after-close"}); err == nil {
		t.Fatal("closed host reconnected anyway")
	}
}

func TestToolAdapterRecoversOnLaterCallAfterFailedRedial(t *testing.T) {
	var (
		mu         sync.RWMutex
		gen        = 1
		toolCalls  atomic.Int32
		initCount  atomic.Int32
		serverDown atomic.Bool
		curHandler = newSwappableHTTPMCPHandler(gen, &toolCalls)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Body != nil {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if bytes.Contains(body, []byte(`"method":"initialize"`)) {
				initCount.Add(1)
			}
		}
		if serverDown.Load() {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			http.Error(w, "unavailable", http.StatusBadGateway)
			return
		}
		mu.RLock()
		h := curHandler
		mu.RUnlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	host, err := ConnectServers(context.Background(), []ServerConfig{httpServerConfig("alpha", srv.URL)}, 2*time.Second, nil)
	if err != nil {
		t.Fatalf("ConnectServers() error = %v", err)
	}
	t.Cleanup(func() { _ = host.Close() })

	tool := host.Tools()[0]
	out, err := tool.Execute(context.Background(), map[string]any{"val": "initial"})
	if err != nil || out != "gen=1:initial" {
		t.Fatalf("initial Execute() = %q, %v", out, err)
	}

	// Bring server completely down so both the active CallTool AND the immediate redial fail,
	// clearing handle.session to nil while keeping handle unclosed.
	serverDown.Store(true)
	srv.CloseClientConnections()

	beforeInits := initCount.Load()
	if _, err := tool.Execute(context.Background(), map[string]any{"val": "during-outage-1"}); err == nil {
		t.Fatal("Execute() succeeded while server was down")
	}
	if attempts := initCount.Load() - beforeInits; attempts > 1 {
		t.Fatalf("outage call 1 initialize attempts = %d, want <= 1", attempts)
	}

	// A second call while the server is still down must attempt reconnect (at most once) and fail cleanly,
	// never returning a permanent "not connected" without dialing.
	beforeInits = initCount.Load()
	if _, err := tool.Execute(context.Background(), map[string]any{"val": "during-outage-2"}); err == nil {
		t.Fatal("Execute() succeeded on second outage call")
	} else if strings.Contains(err.Error(), "is not connected") {
		t.Fatalf("Execute() returned permanent not-connected error instead of attempting redial: %v", err)
	}
	if attempts := initCount.Load() - beforeInits; attempts > 1 {
		t.Fatalf("outage call 2 initialize attempts = %d, want <= 1", attempts)
	}

	// Server recovers with fresh state (gen=2): a later independent call on the same ToolAdapter
	// must reconnect and succeed, and subsequent calls reuse that session.
	mu.Lock()
	gen = 2
	curHandler = newSwappableHTTPMCPHandler(gen, &toolCalls)
	mu.Unlock()
	serverDown.Store(false)

	beforeInits = initCount.Load()
	out, err = tool.Execute(context.Background(), map[string]any{"val": "recovered"})
	if err != nil || out != "gen=2:recovered" {
		t.Fatalf("post-recovery Execute() = %q, %v; want gen=2:recovered", out, err)
	}
	if redials := initCount.Load() - beforeInits; redials != 1 {
		t.Fatalf("post-recovery redials = %d, want 1", redials)
	}

	beforeInits = initCount.Load()
	out, err = tool.Execute(context.Background(), map[string]any{"val": "steady"})
	if err != nil || out != "gen=2:steady" {
		t.Fatalf("steady Execute() = %q, %v; want gen=2:steady", out, err)
	}
	if initCount.Load() != beforeInits {
		t.Fatalf("steady call unexpectedly redialed: %d -> %d", beforeInits, initCount.Load())
	}
}

func TestToolAdapterDoesNotReconnectOrRetryOnJSONRPCProtocolErrors(t *testing.T) {
	var (
		rpcCalls  atomic.Int32
		initCount atomic.Int32
	)
	server := mcp.NewServer(&mcp.Implementation{Name: "rpc-errors", Version: "1.0"}, nil)
	// Use low-level Server.AddTool so the handler can return structured *jsonrpc.Error values
	// whose messages contain transport-like substrings ("unexpected EOF", "connection refused").
	server.AddTool(&mcp.Tool{
		Name:        "parse_input",
		Description: "returns protocol/business errors",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"mode": map[string]any{"type": "string"}},
		},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		rpcCalls.Add(1)
		return nil, &jsonrpc.Error{
			Code:    jsonrpc.CodeInvalidParams,
			Message: "unexpected EOF while parsing input; upstream connection refused",
		}
	})
	baseHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Body != nil {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if bytes.Contains(body, []byte(`"method":"initialize"`)) {
				initCount.Add(1)
			}
		}
		baseHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	host, err := Connect(context.Background(), []ServerConfig{httpServerConfig("rpc_srv", srv.URL)}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = host.Close() })

	tool := host.Tools()[0]
	beforeInits := initCount.Load()
	_, err = tool.Execute(context.Background(), map[string]any{"mode": "bad"})
	if err == nil || !strings.Contains(err.Error(), "unexpected EOF while parsing input") {
		t.Fatalf("Execute() error = %v, want JSON-RPC error surfaced", err)
	}
	if got := rpcCalls.Load(); got != 1 {
		t.Fatalf("JSON-RPC error handler calls = %d, want 1 (must not re-execute on JSON-RPC error)", got)
	}
	if initCount.Load() != beforeInits {
		t.Fatalf("JSON-RPC error triggered reconnect: initCount %d -> %d", beforeInits, initCount.Load())
	}
}
