package mcphost

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testStdioReconnectEnv = "MORPH_TEST_MCPHOST_STDIO_RECONNECT"

func TestMain(m *testing.M) {
	if os.Getenv(testStdioReconnectEnv) == "1" {
		markerFile := os.Getenv("MORPH_TEST_MCPHOST_CRASH_MARKER")
		countFile := os.Getenv("MORPH_TEST_MCPHOST_CALL_LOG")
		pid := os.Getpid()
		server := mcp.NewServer(&mcp.Implementation{Name: "stdio-reconnect", Version: "1.0"}, nil)
		type echoInput struct {
			Msg       string `json:"msg"`
			FailError bool   `json:"fail_error,omitempty"`
		}
		mcp.AddTool(server, &mcp.Tool{Name: "echo", Description: "echoes msg with pid"}, func(_ context.Context, _ *mcp.CallToolRequest, in echoInput) (*mcp.CallToolResult, struct{}, error) {
			if countFile != "" {
				f, err := os.OpenFile(countFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
				if err == nil {
					_, _ = fmt.Fprintf(f, "%s\n", in.Msg)
					_ = f.Close()
				}
			}
			if in.FailError {
				return &mcp.CallToolResult{
					IsError: true,
					Content: []mcp.Content{&mcp.TextContent{Text: "tool-level failure"}},
				}, struct{}{}, nil
			}
			// If markerFile exists, remove it and crash immediately to simulate mid-call crash after side effect.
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
	// and fire 6 concurrent tool calls: per-server mutex + Ping check must redial ONCE and replay each
	// pre-dispatch 404 exactly once with zero duplicate executions!
	mu.Lock()
	gen = 2
	curHandler = newSwappableHTTPMCPHandler(gen, &toolCalls)
	mu.Unlock()
	srv.CloseClientConnections()
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}

	beforeCalls = toolCalls.Load()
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
	if got := toolCalls.Load() - beforeCalls; got != workers {
		t.Fatalf("concurrent ErrSessionMissing tool invocations = %d, want %d (no duplicate executions)", got, workers)
	}
	if redials := initCount.Load() - beforeInits; redials != 1 {
		t.Fatalf("concurrent reconnect redials = %d, want 1 (serialized via Ping check)", redials)
	}

	// 3. Dropped TCP connection after client sends POST (hijack-close before handler runs):
	// ambiguous at the client (EOF/reset with no HTTP response), so Execute MUST surface the error
	// instead of silently replaying, while healing the handle so the NEXT independent call succeeds.
	beforeCalls = toolCalls.Load()
	dropNextReq.Store(true)
	if out, err := tool.Execute(context.Background(), map[string]any{"val": "after-drop"}); err == nil {
		t.Fatalf("ambiguous TCP drop Execute() = %q, nil; want error surfaced without silent replay", out)
	}
	if got := toolCalls.Load() - beforeCalls; got != 0 {
		t.Fatalf("tool handler calls during hijack-before-dispatch = %d, want 0", got)
	}
	out, err = tool.Execute(context.Background(), map[string]any{"val": "after-drop-next"})
	if err != nil || out != "gen=2:after-drop-next" {
		t.Fatalf("next independent Execute() after TCP drop = %q, %v; want gen=2:after-drop-next", out, err)
	}
	if got := toolCalls.Load() - beforeCalls; got != 1 {
		t.Fatalf("tool handler calls after next independent Execute() = %d, want 1", got)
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
	tempDir := t.TempDir()
	marker := filepath.Join(tempDir, "crash-once")
	callLog := filepath.Join(tempDir, "calls.log")

	cfg := ServerConfig{
		Name:    "stdio_srv",
		Enable:  true,
		Type:    "stdio",
		Command: self,
		Env: map[string]string{
			testStdioReconnectEnv:             "1",
			"MORPH_TEST_MCPHOST_CRASH_MARKER": marker,
			"MORPH_TEST_MCPHOST_CALL_LOG":     callLog,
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

	// 1. Mid-call crash after side effect (removing marker): ambiguous whether the call executed,
	// so Execute MUST return an error without replaying "two" on the respawned subprocess, while
	// reconnecting the handle so the NEXT independent call succeeds on a fresh PID.
	if err := os.WriteFile(marker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out2, err := tool.Execute(context.Background(), map[string]any{"msg": "two"}); err == nil {
		t.Fatalf("mid-call stdio crash Execute() = %q, nil; want error without unsafe replay", out2)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("crash marker stat err = %v, want removed once by crashed subprocess", statErr)
	}
	loggedBytes, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatalf("ReadFile(callLog) error = %v", err)
	}
	if countTwo := strings.Count("\n"+string(loggedBytes), "\ntwo\n"); countTwo != 1 {
		t.Fatalf("stdio handler invocations for 'two' = %d, want 1 (must not replay ambiguous stdio crash); log=%q", countTwo, string(loggedBytes))
	}

	out3, err := tool.Execute(context.Background(), map[string]any{"msg": "three"})
	if err != nil || !strings.HasSuffix(out3, ":three") {
		t.Fatalf("next stdio call after crash recovery = %q, %v", out3, err)
	}
	pid2 := strings.SplitN(out3, ":", 2)[0]
	if pid2 == pid1 {
		t.Fatalf("expected fresh subprocess PID after crash recovery, got same %s", pid2)
	}

	killPID := func(raw string) {
		t.Helper()
		pidNum, err := strconv.Atoi(strings.TrimPrefix(raw, "pid="))
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		proc, err := os.FindProcess(pidNum)
		if err != nil {
			t.Fatalf("FindProcess(%d) error = %v", pidNum, err)
		}
		if err := proc.Kill(); err != nil {
			t.Fatalf("Kill(%d) error = %v", pidNum, err)
		}
	}

	// 2. Child killed between calls WITHOUT calling EnsureConnected first:
	// calling tool.Execute directly right after SIGKILL must detect the dead idle session
	// before dispatch, respawn the stdio server, and succeed on the very first Execute call
	// (including under concurrent callers, spawning only one replacement child and running each call once).
	killPID(pid2)
	out4, err := tool.Execute(context.Background(), map[string]any{"msg": "four-direct"})
	if err != nil || !strings.HasSuffix(out4, ":four-direct") {
		t.Fatalf("direct stdio Execute() after idle child kill = %q, %v; want success without EnsureConnected", out4, err)
	}
	pid3 := strings.SplitN(out4, ":", 2)[0]
	if pid3 == pid2 {
		t.Fatalf("expected fresh subprocess PID after direct idle-kill recovery, got same %s", pid3)
	}

	// Kill again while idle, and fire 4 concurrent direct Execute calls:
	// all 4 must succeed on a single respawned subprocess PID and each run once.
	killPID(pid3)
	const conc = 4
	var cwg sync.WaitGroup
	couts := make([]string, conc)
	cerrs := make([]error, conc)
	for i := range conc {
		cwg.Add(1)
		go func(idx int) {
			defer cwg.Done()
			couts[idx], cerrs[idx] = tool.Execute(context.Background(), map[string]any{"msg": fmt.Sprintf("conc-%d", idx)})
		}(i)
	}
	cwg.Wait()
	var pid4 string
	for i := range conc {
		if cerrs[i] != nil {
			t.Fatalf("concurrent direct stdio Execute(%d) after idle kill error = %v", i, cerrs[i])
		}
		gotPID := strings.SplitN(couts[i], ":", 2)[0]
		if gotPID == pid3 {
			t.Fatalf("worker %d still used killed pid %s", i, pid3)
		}
		if pid4 == "" {
			pid4 = gotPID
		} else if gotPID != pid4 {
			t.Fatalf("concurrent idle-kill recovery spawned multiple stdio PIDs: %s vs %s", pid4, gotPID)
		}
	}

	// 3. EnsureConnected (proactive liveness check) also continues to heal idle-killed children.
	killPID(pid4)
	if err := host.EnsureConnected(context.Background(), 2*time.Second); err != nil {
		t.Fatalf("EnsureConnected() after idle child kill error = %v", err)
	}
	out5, err := tool.Execute(context.Background(), map[string]any{"msg": "five"})
	if err != nil || !strings.HasSuffix(out5, ":five") {
		t.Fatalf("stdio call after EnsureConnected = %q, %v", out5, err)
	}
	pid5 := strings.SplitN(out5, ":", 2)[0]
	if pid5 == pid4 {
		t.Fatalf("expected fresh subprocess PID after EnsureConnected, got same %s", pid5)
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

type truncateAfterHeaderWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *truncateAfterHeaderWriter) WriteHeader(statusCode int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.ResponseWriter.WriteHeader(statusCode)
		_ = http.NewResponseController(w.ResponseWriter).Flush()
	}
}

func (w *truncateAfterHeaderWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	// Write a truncated prefix of the response body and then drop the TCP connection mid-body.
	if len(p) > 4 {
		_, _ = w.ResponseWriter.Write(p[:4])
		_ = http.NewResponseController(w.ResponseWriter).Flush()
	}
	if hj, ok := w.ResponseWriter.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			_ = conn.Close()
		}
	}
	return 0, io.ErrClosedPipe
}

func TestToolAdapterDoesNotReplayHTTPWhenResponseLostAfterExecution(t *testing.T) {
	for _, tc := range []struct {
		name         string
		http2        bool
		jsonResponse bool
		dropMidBody  bool
	}{
		{name: "hijack_after_handler_before_headers", http2: false, jsonResponse: false, dropMidBody: false},
		{name: "http2_rst_stream_after_handler_before_headers", http2: true, jsonResponse: true, dropMidBody: false},
		{name: "http2_sse_rst_stream_after_handler_before_headers", http2: true, jsonResponse: false, dropMidBody: false},
		{name: "drop_mid_json_response_body", http2: false, jsonResponse: true, dropMidBody: true},
		{name: "drop_mid_sse_response_stream", http2: false, jsonResponse: false, dropMidBody: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				toolCalls        atomic.Int32
				dropNextToolResp atomic.Bool
			)
			server := mcp.NewServer(&mcp.Implementation{Name: "non-idempotent", Version: "1.0"}, nil)
			type mutateIn struct {
				Op string `json:"op"`
			}
			mcp.AddTool(server, &mcp.Tool{Name: "mutate", Description: "non-idempotent mutation"}, func(_ context.Context, _ *mcp.CallToolRequest, in mutateIn) (*mcp.CallToolResult, struct{}, error) {
				n := toolCalls.Add(1)
				return &mcp.CallToolResult{
					Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("applied-%d:%s", n, in.Op)}},
				}, struct{}{}, nil
			})
			mcpHandler := mcp.NewStreamableHTTPHandler(
				func(*http.Request) *mcp.Server { return server },
				&mcp.StreamableHTTPOptions{JSONResponse: tc.jsonResponse},
			)

			handlerFn := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				isToolCall := false
				if r.Method == http.MethodPost && r.Body != nil {
					body, _ := io.ReadAll(r.Body)
					r.Body = io.NopCloser(bytes.NewReader(body))
					isToolCall = bytes.Contains(body, []byte(`"method":"tools/call"`))
				}
				if isToolCall && dropNextToolResp.CompareAndSwap(true, false) {
					if tc.dropMidBody {
						mcpHandler.ServeHTTP(&truncateAfterHeaderWriter{ResponseWriter: w}, r)
						return
					}
					// Execute the full handler into a recorder (mutating server state once),
					// then break the HTTP/1.1 connection or HTTP/2 stream before response headers.
					rec := httptest.NewRecorder()
					mcpHandler.ServeHTTP(rec, r)
					if tc.http2 {
						panic(http.ErrAbortHandler)
					}
					if hj, ok := w.(http.Hijacker); ok {
						if conn, _, err := hj.Hijack(); err == nil {
							_ = conn.Close()
							return
						}
					}
					panic(http.ErrAbortHandler)
				}
				mcpHandler.ServeHTTP(w, r)
			})

			var srv *httptest.Server
			if tc.http2 {
				srv = httptest.NewUnstartedServer(handlerFn)
				srv.EnableHTTP2 = true
				srv.StartTLS()
				prevTransport := http.DefaultTransport
				http.DefaultTransport = srv.Client().Transport
				t.Cleanup(func() { http.DefaultTransport = prevTransport })
			} else {
				srv = httptest.NewServer(handlerFn)
			}
			t.Cleanup(srv.Close)

			host, err := Connect(context.Background(), []ServerConfig{httpServerConfig("mut", srv.URL)}, nil)
			if err != nil {
				t.Fatalf("Connect() error = %v", err)
			}
			t.Cleanup(func() { _ = host.Close() })

			tool := host.Tools()[0]
			out1, err := tool.Execute(context.Background(), map[string]any{"op": "baseline"})
			if err != nil || out1 != "applied-1:baseline" {
				t.Fatalf("baseline Execute() = %q, %v", out1, err)
			}

			// Drop the response AFTER the server executes the mutation.
			dropNextToolResp.Store(true)
			if out2, err := tool.Execute(context.Background(), map[string]any{"op": "charge-card"}); err == nil {
				t.Fatalf("lost-response Execute() = %q, nil; want error surfaced", out2)
			}
			if got := toolCalls.Load(); got != 2 {
				t.Fatalf("handler invocation count after lost response = %d, want 2 (executed once for baseline + once for charge-card, NEVER replayed)", got)
			}

			// Subsequent independent call must succeed on the healed/reconnected handle.
			out3, err := tool.Execute(context.Background(), map[string]any{"op": "follow-up"})
			if err != nil || out3 != "applied-3:follow-up" {
				t.Fatalf("follow-up Execute() = %q, %v; want applied-3:follow-up", out3, err)
			}
			if got := toolCalls.Load(); got != 3 {
				t.Fatalf("handler invocation count after follow-up = %d, want 3", got)
			}
		})
	}
}

func TestCallErrorReplayAndReconnectClassification(t *testing.T) {
	ctx := context.Background()
	errRejected := &jsonrpc.Error{Code: jsonrpcCodeTransportRejected, Message: "rejected by transport"}

	cases := []struct {
		name              string
		ctx               context.Context
		err               error
		wantReconnectable bool
		wantSafeToReplay  bool
	}{
		{
			name:              "nil error",
			ctx:               ctx,
			err:               nil,
			wantReconnectable: false,
			wantSafeToReplay:  false,
		},
		{
			name:              "ErrSessionMissing direct",
			ctx:               ctx,
			err:               fmt.Errorf("calling \"tools/call\": sending \"tools/call\": failed to connect (session ID: s1): %w", mcp.ErrSessionMissing),
			wantReconnectable: true,
			wantSafeToReplay:  true,
		},
		{
			name:              "ErrConnectionClosed wrapping ErrSessionMissing",
			ctx:               ctx,
			err:               fmt.Errorf("%w: calling \"tools/call\": %w", mcp.ErrConnectionClosed, mcp.ErrSessionMissing),
			wantReconnectable: true,
			wantSafeToReplay:  true,
		},
		{
			name:              "ErrRejected with unknown stream/transport failure is NOT replayable",
			ctx:               ctx,
			err:               fmt.Errorf("calling \"tools/call\": %w: write to closed stream", errRejected),
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name: "ErrRejected wrapping HTTP/2 stream reset is reconnectable but NOT replayable",
			ctx:  ctx,
			err: fmt.Errorf("calling \"tools/call\": sending \"tools/call\": %w: %w", errRejected, &url.Error{
				Op:  "Post",
				URL: "https://127.0.0.1:9999/mcp",
				Err: errors.New("stream error: stream ID 3; INTERNAL_ERROR; received from peer"),
			}),
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name: "ErrRejected wrapping TCP dial ECONNREFUSED before socket established",
			ctx:  ctx,
			err: fmt.Errorf("calling \"tools/call\": sending \"tools/call\": %w: %w", errRejected, &url.Error{
				Op:  "Post",
				URL: "http://127.0.0.1:9999",
				Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
			}),
			wantReconnectable: true,
			wantSafeToReplay:  true,
		},
		{
			name: "postDispatchTransportError blocks replay even if inner error wraps dial OpError",
			ctx:  ctx,
			err: fmt.Errorf("calling \"tools/call\": sending \"tools/call\": %w: %w", errRejected, &postDispatchTransportError{
				err: &url.Error{
					Op:  "Post",
					URL: "http://127.0.0.1:9999",
					Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
				},
			}),
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name: "ErrRejected wrapping post-send HTTP EOF is reconnectable but NOT replayable",
			ctx:  ctx,
			err: fmt.Errorf("calling \"tools/call\": sending \"tools/call\": %w: %w", errRejected, &url.Error{
				Op:  "Post",
				URL: "http://127.0.0.1:9999",
				Err: io.EOF,
			}),
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name: "ErrRejected wrapping post-send read ECONNRESET is reconnectable but NOT replayable",
			ctx:  ctx,
			err: fmt.Errorf("calling \"tools/call\": sending \"tools/call\": %w: %w", errRejected, &url.Error{
				Op:  "Post",
				URL: "http://127.0.0.1:9999",
				Err: &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET},
			}),
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name:              "io.EOF ambiguous post-dispatch",
			ctx:               ctx,
			err:               io.EOF,
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name:              "ErrConnectionClosed with response lost",
			ctx:               ctx,
			err:               fmt.Errorf("%w: calling \"tools/call\": sending \"tools/call\": failed to read body: %w", mcp.ErrConnectionClosed, io.ErrUnexpectedEOF),
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name:              "bare ECONNRESET",
			ctx:               ctx,
			err:               syscall.ECONNRESET,
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name:              "SSE request terminated without response",
			ctx:               ctx,
			err:               errors.New("calling \"tools/call\": request terminated without response"),
			wantReconnectable: true,
			wantSafeToReplay:  false,
		},
		{
			name:              "ErrRejected wrapping HTTP 500 Internal Server Error",
			ctx:               ctx,
			err:               fmt.Errorf("calling \"tools/call\": %w: sending \"tools/call\": Internal Server Error", errRejected),
			wantReconnectable: false,
			wantSafeToReplay:  false,
		},
		{
			name:              "JSON-RPC protocol error",
			ctx:               ctx,
			err:               fmt.Errorf("calling \"tools/call\": %w", &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "unexpected EOF in argument"}),
			wantReconnectable: false,
			wantSafeToReplay:  false,
		},
		{
			name:              "JSON-RPC protocol error wrapped with ErrRejected on HTTP 400",
			ctx:               ctx,
			err:               fmt.Errorf("calling \"tools/call\": sending \"tools/call\": %w: %w: Bad Request", &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "bad input"}, errRejected),
			wantReconnectable: false,
			wantSafeToReplay:  false,
		},
		{
			name: "caller context canceled",
			ctx: func() context.Context {
				c, cancel := context.WithCancel(context.Background())
				cancel()
				return c
			}(),
			err:               mcp.ErrSessionMissing,
			wantReconnectable: false,
			wantSafeToReplay:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isReconnectableCallError(tc.ctx, tc.err); got != tc.wantReconnectable {
				t.Errorf("isReconnectableCallError(%v) = %v, want %v", tc.err, got, tc.wantReconnectable)
			}
			if got := isSafeToReplayCallError(tc.ctx, tc.err); got != tc.wantSafeToReplay {
				t.Errorf("isSafeToReplayCallError(%v) = %v, want %v", tc.err, got, tc.wantSafeToReplay)
			}
		})
	}
}
