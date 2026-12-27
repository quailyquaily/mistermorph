package mcphost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/quailyquaily/mistermorph/internal/startupprofile"
	"github.com/quailyquaily/mistermorph/tools"
)

type Host struct {
	mu      sync.Mutex
	handles []*serverHandle
	tools   []tools.Tool
	servers []ServerStatus
	logger  *slog.Logger
}

// ServerState is how a configured server came out of Connect.
type ServerState string

const (
	ServerConnected ServerState = "connected"
	ServerFailed    ServerState = "failed"
	ServerOnDemand  ServerState = "on_demand"
	ServerDisabled  ServerState = "disabled"
	ServerInvalid   ServerState = "invalid"
)

// ServerStatus is one configured server's startup outcome.
type ServerStatus struct {
	Config ServerConfig
	State  ServerState
	// Err is why the server is failed or invalid.
	Err error
}

// Connect creates an MCPHost, connects to all configured MCP servers,
// discovers tools, and returns the host. Individual server failures are
// logged and skipped; Servers reports each server's outcome. On-demand
// servers are not connected here (see ConnectServers).
func Connect(ctx context.Context, configs []ServerConfig, logger *slog.Logger) (*Host, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if len(configs) == 0 {
		return nil, nil
	}

	h := &Host{logger: logger}
	duplicated := duplicatedNames(configs)

	type connectSlot struct {
		status    ServerStatus
		handle    *serverHandle
		tools     []tools.Tool
		toolNames []string
		pending   bool
	}
	slots := make([]connectSlot, len(configs))
	var wg sync.WaitGroup

	for i := range configs {
		cfg := &configs[i]
		status := ServerStatus{Config: *cfg}
		switch {
		case duplicated[strings.ToLower(cfg.Name)]:
			status.State = ServerInvalid
			status.Err = fmt.Errorf("mcp server name %q is duplicated (names are compared ignoring case)", cfg.Name)
			logger.Warn("mcp_server_config_invalid", "server", cfg.Name, "err", status.Err)
			slots[i].status = status
			continue
		case !cfg.Enable:
			status.State = ServerDisabled
			logger.Info("mcp_server_disabled", "server", cfg.Name)
			slots[i].status = status
			continue
		}
		if err := cfg.Validate(); err != nil {
			status.State, status.Err = ServerInvalid, err
			logger.Warn("mcp_server_config_invalid", "server", cfg.Name, "err", err)
			slots[i].status = status
			continue
		}
		if cfg.OnDemand {
			status.State = ServerOnDemand
			logger.Info("mcp_server_on_demand", "server", cfg.Name)
			slots[i].status = status
			continue
		}

		slots[i].status = status
		slots[i].pending = true
		wg.Add(1)
		go func(idx int, cfg *ServerConfig) {
			defer wg.Done()
			mcpSpan := startupprofile.StartContext(ctx, "mcp.connect_server", startupprofile.KV("server", cfg.Name))
			handle, serverTools, err := h.connectServer(ctx, cfg, nil, nil, TaskConnectTimeout)
			mcpSpan.End(startupprofile.KV("ok", err == nil), startupprofile.KV("tools", len(serverTools)))
			if err != nil {
				slots[idx].status.State = ServerFailed
				slots[idx].status.Err = err
				return
			}
			toolNames := make([]string, len(serverTools))
			for j, t := range serverTools {
				toolNames[j] = t.Name()
			}
			slots[idx].status.State = ServerConnected
			slots[idx].handle = handle
			slots[idx].tools = serverTools
			slots[idx].toolNames = toolNames
		}(i, cfg)
	}
	wg.Wait()

	for i := range slots {
		slot := &slots[i]
		h.servers = append(h.servers, slot.status)
		if !slot.pending {
			continue
		}
		if slot.status.State == ServerFailed {
			logger.Warn("mcp_server_connect_failed", "server", slot.status.Config.Name, "err", slot.status.Err)
			continue
		}
		h.handles = append(h.handles, slot.handle)
		h.tools = append(h.tools, slot.tools...)
		logger.Info("mcp_tools_loaded",
			"server", slot.status.Config.Name,
			"count", len(slot.tools),
			"tools", slot.toolNames,
		)
	}

	return h, nil
}

// duplicatedNames returns the lower-cased names that more than one server uses. All of those
// servers are skipped, rather than guessing which one was meant.
func duplicatedNames(configs []ServerConfig) map[string]bool {
	counts := make(map[string]int, len(configs))
	for _, cfg := range configs {
		if name := strings.ToLower(strings.TrimSpace(cfg.Name)); name != "" {
			counts[name]++
		}
	}
	duplicated := make(map[string]bool)
	for name, count := range counts {
		if count > 1 {
			duplicated[name] = true
		}
	}
	return duplicated
}

// Servers returns each configured server's startup outcome, in configuration order.
func (h *Host) Servers() []ServerStatus {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]ServerStatus(nil), h.servers...)
}

// connectServer connects one server and lists its allowed tools. A non-nil abortCtx, when canceled,
// kills the server's process (stdio) or every in-flight request to it (http): ctx alone cannot stop
// the SDK, which sends some requests on a context detached from ctx.
func (h *Host) connectServer(
	ctx context.Context,
	cfg *ServerConfig,
	abortCtx context.Context,
	abortFn context.CancelFunc,
	connectTimeout time.Duration,
) (*serverHandle, []tools.Tool, error) {
	ownAbort := false
	if abortCtx == nil {
		abortCtx, abortFn = context.WithCancel(context.Background())
		ownAbort = true
	}
	client := mcp.NewClient(
		&mcp.Implementation{Name: "mistermorph", Version: "1.0"},
		nil,
	)

	transport, err := h.buildTransport(ctx, cfg, abortCtx)
	if err != nil {
		if ownAbort && abortFn != nil {
			abortFn()
		}
		return nil, nil, err
	}

	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		if ownAbort && abortFn != nil {
			abortFn()
		}
		return nil, nil, fmt.Errorf("connect: %w", err)
	}

	toolsList, err := session.ListTools(ctx, nil)
	if err != nil {
		_ = session.Close()
		if ownAbort && abortFn != nil {
			abortFn()
		}
		return nil, nil, fmt.Errorf("list tools: %w", err)
	}

	handle := newServerHandle(h, *cfg, ctx, connectTimeout, session, abortFn, h.logger)
	allowedSet := cfg.AllowedToolSet()

	var adapted []tools.Tool
	for _, t := range toolsList.Tools {
		if allowedSet != nil && !allowedSet[t.Name] {
			continue
		}
		adapter, err := newToolAdapter(cfg.Name, t, handle)
		if err != nil {
			h.logger.Warn("mcp_tool_adapt_failed",
				"server", cfg.Name,
				"tool", t.Name,
				"err", err,
			)
			continue
		}
		adapted = append(adapted, adapter)
	}

	return handle, adapted, nil
}

func (h *Host) buildTransport(ctx context.Context, cfg *ServerConfig, abort context.Context) (mcp.Transport, error) {
	typ := strings.ToLower(strings.TrimSpace(cfg.Type))
	if typ == "" {
		typ = "stdio"
	}

	switch typ {
	case "stdio":
		return h.buildStdioTransport(cfg, abort), nil
	case "http":
		return h.buildHTTPTransport(ctx, cfg, abort), nil
	default:
		return nil, fmt.Errorf("unsupported type: %s", typ)
	}
}

func (h *Host) buildStdioTransport(cfg *ServerConfig, abort context.Context) mcp.Transport {
	cmd := exec.Command(cfg.Command, cfg.Args...)
	if abort != nil {
		cmd = exec.CommandContext(abort, cfg.Command, cfg.Args...)
	}
	if len(cfg.Env) > 0 || cfg.BaseEnv != nil {
		cmd.Env = os.Environ()
		if cfg.BaseEnv != nil {
			cmd.Env = append([]string(nil), cfg.BaseEnv...)
		}
		for k, v := range cfg.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Dir = cfg.Dir
	return &mcp.CommandTransport{Command: cmd}
}

func (h *Host) buildHTTPTransport(ctx context.Context, cfg *ServerConfig, abort context.Context) mcp.Transport {
	transport := &mcp.StreamableClientTransport{
		Endpoint: cfg.URL,
	}

	var roundTripper http.RoundTripper = dynamicDefaultTransport{}
	if len(cfg.Headers) > 0 {
		roundTripper = newHeaderInjector(roundTripper, cfg.Headers, ctx)
	}
	if abort != nil {
		roundTripper = &abortableTransport{base: roundTripper, abort: abort}
	}
	roundTripper = &dispatchTrackingTransport{base: roundTripper}
	transport.HTTPClient = &http.Client{Transport: roundTripper}

	return transport
}

// dynamicDefaultTransport delegates to the current http.DefaultTransport at RoundTrip time
// so tests overriding http.DefaultTransport (for example, TLS/HTTP2 test servers) work cleanly.
type dynamicDefaultTransport struct{}

func (dynamicDefaultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := http.DefaultTransport
	if base == nil {
		return nil, errors.New("http.DefaultTransport is nil")
	}
	return base.RoundTrip(req)
}

// preDispatchTransportError marks an HTTP RoundTrip failure where the complete HTTP request
// (headers + JSON-RPC body) never finished writing to the transport stream (WroteRequest never
// completed with Err == nil, and no response byte was received), so no JSON-RPC call could
// have been decoded or dispatched by the server.
type preDispatchTransportError struct {
	err error
}

func (e *preDispatchTransportError) Error() string { return e.err.Error() }
func (e *preDispatchTransportError) Unwrap() error { return e.err }

// postDispatchTransportError marks an HTTP RoundTrip error that occurred after the full HTTP
// request finished writing to the connection/stream (or after a response byte arrived),
// making automatic replay unsafe for non-idempotent tool calls.
type postDispatchTransportError struct {
	err error
}

func (e *postDispatchTransportError) Error() string { return e.err.Error() }
func (e *postDispatchTransportError) Unwrap() error { return e.err }

// dispatchTrackingTransport uses net/http/httptrace to record whether the complete HTTP
// request (headers and full JSON-RPC body) finished writing onto an HTTP/1.1 socket or
// HTTP/2 stream before RoundTrip returned an error, without wrapping req.Body (preserving
// *bytes.Reader optimizations in net/http).
type dispatchTrackingTransport struct {
	base http.RoundTripper
}

func (t *dispatchTrackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var wroteComplete atomic.Bool
	var gotRespByte atomic.Bool
	traceCtx := httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wroteComplete.Store(true)
			}
		},
		GotFirstResponseByte: func() {
			gotRespByte.Store(true)
		},
	})
	resp, err := t.base.RoundTrip(req.WithContext(traceCtx))
	if err != nil {
		if wroteComplete.Load() || gotRespByte.Load() {
			return nil, &postDispatchTransportError{err: err}
		}
		return nil, &preDispatchTransportError{err: err}
	}
	return resp, nil
}

// abortableTransport ends every request, including one still reading its body, once abort is
// canceled.
type abortableTransport struct {
	base  http.RoundTripper
	abort context.Context
}

func (t *abortableTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(t.abort, cancel)
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		stop()
		cancel()
		return nil, err
	}
	resp.Body = &releasingBody{ReadCloser: resp.Body, release: func() { stop(); cancel() }}
	return resp, nil
}

// releasingBody releases a request's abort watch when its body is closed.
type releasingBody struct {
	io.ReadCloser
	release func()
}

func (b *releasingBody) Close() error {
	err := b.ReadCloser.Close()
	b.release()
	return err
}

// Tools returns all adapted MCP tools.
func (h *Host) Tools() []tools.Tool {
	if h == nil {
		return nil
	}
	return h.tools
}

// Ping asks every connected server for an answer and returns the first failure: a stdio server
// that exited, or an http one that is gone, fails it.
func (h *Host) Ping(ctx context.Context) error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	handles := append([]*serverHandle(nil), h.handles...)
	h.mu.Unlock()
	for _, handle := range handles {
		if err := handle.Ping(ctx); err != nil {
			return err
		}
	}
	return nil
}

// EnsureConnected checks every server in h via Ping (bounded by pingTimeout) and reconnects
// in place any server whose session dropped, preserving existing ToolAdapter handles.
func (h *Host) EnsureConnected(ctx context.Context, pingTimeout time.Duration) error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	handles := append([]*serverHandle(nil), h.handles...)
	h.mu.Unlock()
	for _, handle := range handles {
		if err := handle.EnsureConnected(ctx, pingTimeout); err != nil {
			return err
		}
	}
	return nil
}

// Close gracefully closes all MCP sessions and prevents further automatic reconnects.
func (h *Host) Close() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	handles := h.handles
	h.handles = nil
	h.tools = nil
	h.mu.Unlock()

	var firstErr error
	for _, handle := range handles {
		if err := handle.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// RegisterTools connects to all configured MCP servers and registers
// discovered tools into reg. Returns the host (for cleanup) or nil if
// no MCP servers are configured.
func RegisterTools(ctx context.Context, configs []ServerConfig, reg *tools.Registry, logger *slog.Logger) (*Host, error) {
	if len(configs) == 0 {
		return nil, nil
	}
	host, err := Connect(ctx, configs, logger)
	if err != nil {
		return nil, err
	}
	if host == nil {
		return nil, nil
	}
	if err := RegisterHostTools(host, reg); err != nil {
		return nil, err
	}
	return host, nil
}

// RegisterHostTools installs a connected host's tools as one rollback-safe batch.
// A failed registration closes the host and removes tools already added by this call.
func RegisterHostTools(host *Host, reg *tools.Registry) error {
	if host == nil {
		return nil
	}
	registeredNames := make([]string, 0, len(host.Tools()))
	for _, tool := range host.Tools() {
		if err := reg.Register(tool); err != nil {
			for _, name := range registeredNames {
				reg.Remove(name)
			}
			closeErr := host.Close()
			return errors.Join(fmt.Errorf("register MCP tool: %w", err), closeErr)
		}
		registeredNames = append(registeredNames, tool.Name())
	}
	return nil
}
