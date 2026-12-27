package mcphost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	reconnectPingTimeout = 3 * time.Second

	// Synthetic client-side wire codes used internally by github.com/modelcontextprotocol/go-sdk v1.9.1
	// (internal/jsonrpc2): -32004 marks a closing connection and -32005 marks a write rejected by transport.
	jsonrpcCodeConnClosing       = -32004
	jsonrpcCodeTransportRejected = -32005
)

// managedSession tracks in-flight CallTool invocations on one *mcp.ClientSession so
// retiring an HTTP session during reconnect does not abort sibling in-flight HTTP
// RoundTrips before they finish reading their own responses (e.g. HTTP 404 ErrSessionMissing).
// Stdio sessions and explicit Host.Close() calls close immediately.
type managedSession struct {
	handle  *serverHandle
	session *mcp.ClientSession
	abort   context.CancelFunc
	isStdio bool

	mu       sync.Mutex
	inFlight int
	retired  bool
	closed   bool
}

func newManagedSession(handle *serverHandle, session *mcp.ClientSession, abort context.CancelFunc, isStdio bool) *managedSession {
	if session == nil && abort == nil {
		return nil
	}
	return &managedSession{
		handle:  handle,
		session: session,
		abort:   abort,
		isStdio: isStdio,
	}
}

func (m *managedSession) acquire() bool {
	if m == nil || m.session == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.retired || m.closed {
		return false
	}
	m.inFlight++
	return true
}

func (m *managedSession) release() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.inFlight > 0 {
		m.inFlight--
	}
	shouldClose := m.retired && m.inFlight == 0 && !m.closed
	if shouldClose {
		m.closed = true
	}
	m.mu.Unlock()
	if shouldClose {
		_ = m.doClose(true)
		if m.handle != nil {
			m.handle.removeRetired(m)
		}
	}
}

func (m *managedSession) retire(forceNow bool) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	m.retired = true
	shouldClose := (forceNow || m.isStdio || m.inFlight == 0) && !m.closed
	if shouldClose {
		m.closed = true
	}
	m.mu.Unlock()
	if shouldClose {
		_ = m.doClose(true)
		return true
	}
	return false
}

func (m *managedSession) forceClose() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	m.retired = true
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()
	return m.doClose(false)
}

func (m *managedSession) doClose(abortFirst bool) error {
	if abortFirst && m.abort != nil {
		m.abort()
	}
	var err error
	if m.session != nil {
		err = m.session.Close()
	}
	if !abortFirst && m.abort != nil {
		m.abort()
	}
	return err
}

// serverHandle manages the reconnectable *mcp.ClientSession for a single configured MCP server.
// Concurrent reconnect attempts on the same server are serialized by mu.
type serverHandle struct {
	host           *Host
	cfg            ServerConfig
	headerBaseCtx  context.Context
	connectTimeout time.Duration
	logger         *slog.Logger

	mu      sync.Mutex
	current *managedSession
	retired []*managedSession
	closed  bool
}

func newServerHandle(
	host *Host,
	cfg ServerConfig,
	headerBaseCtx context.Context,
	connectTimeout time.Duration,
	session *mcp.ClientSession,
	abort context.CancelFunc,
	logger *slog.Logger,
) *serverHandle {
	if headerBaseCtx != nil {
		headerBaseCtx = context.WithoutCancel(headerBaseCtx)
	} else {
		headerBaseCtx = context.Background()
	}
	if connectTimeout <= 0 {
		connectTimeout = TaskConnectTimeout
	}
	if logger == nil {
		logger = slog.Default()
	}
	h := &serverHandle{
		host:           host,
		cfg:            cfg,
		headerBaseCtx:  headerBaseCtx,
		connectTimeout: connectTimeout,
		logger:         logger,
	}
	ms := newManagedSession(h, session, abort, h.isStdio())
	h.current = ms
	if ms != nil && ms.session != nil {
		go h.watchSession(ms)
	}
	return h
}

func (s *serverHandle) isStdio() bool {
	if s == nil {
		return false
	}
	typ := strings.ToLower(strings.TrimSpace(s.cfg.Type))
	return typ == "" || typ == "stdio"
}

func (s *serverHandle) removeRetired(target *managedSession) {
	if s == nil || target == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, m := range s.retired {
		if m == target {
			s.retired = append(s.retired[:i], s.retired[i+1:]...)
			return
		}
	}
}

// watchSession clears s.current as soon as an idle session disconnects or its stdio
// child process exits, so the next tool call reconnects cleanly before dispatch.
func (s *serverHandle) watchSession(watched *managedSession) {
	if s == nil || watched == nil || watched.session == nil {
		return
	}
	_ = watched.session.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.current != watched {
		return
	}
	s.retireCurrentLocked()
}

func (s *serverHandle) effectiveConnectTimeout() time.Duration {
	if s == nil || s.connectTimeout <= 0 {
		return TaskConnectTimeout
	}
	return s.connectTimeout
}

func (s *serverHandle) log() *slog.Logger {
	if s != nil && s.logger != nil {
		return s.logger
	}
	return slog.Default()
}

func (s *serverHandle) acquireCurrent() (*managedSession, error) {
	if s == nil {
		return nil, errors.New("mcp server handle is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("mcp server %q session is closed", s.cfg.Name)
	}
	if s.current != nil && s.current.acquire() {
		return s.current, nil
	}
	return nil, nil
}

// acquireSessionForCall returns an acquired live managedSession ready to dispatch a CallTool
// request, along with whether a fresh reconnect just took place before dispatch. The caller
// MUST invoke ms.release() once CallTool returns.
func (s *serverHandle) acquireSessionForCall(ctx context.Context) (*managedSession, bool, error) {
	if s == nil {
		return nil, false, errors.New("mcp server handle is nil")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
	}
	ms, err := s.acquireCurrent()
	if err != nil {
		return nil, false, err
	}
	if ms == nil {
		newMS, err := s.acquireReconnectedSession(ctx, nil)
		if err != nil {
			return nil, false, err
		}
		return newMS, true, nil
	}
	if !s.isStdio() {
		return ms, false, nil
	}
	pingTimeout := min(reconnectPingTimeout, s.effectiveConnectTimeout())
	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	pingErr := probeSessionAlive(pingCtx, ms.session)
	cancel()
	if pingErr == nil {
		return ms, false, nil
	}
	ms.release()
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
	}
	newMS, err := s.acquireReconnectedSession(ctx, ms)
	if err != nil {
		return nil, false, err
	}
	return newMS, true, nil
}

// probeSessionAlive performs a side-effect-free wire round-trip to verify that sess is
// still alive. In MCP protocol versions >= 2026-07-28, go-sdk's Ping returns a local
// CodeMethodNotFound error without touching the transport, whereas Discover performs an
// uncached wire round-trip; older protocol versions use Ping.
func probeSessionAlive(ctx context.Context, sess *mcp.ClientSession) error {
	if sess == nil {
		return errors.New("mcp session is nil")
	}
	var err error
	if initRes := sess.InitializeResult(); initRes != nil && initRes.ProtocolVersion >= "2026-07-28" {
		_, err = sess.Discover(ctx, nil)
	} else {
		err = sess.Ping(ctx, nil)
	}
	if err == nil || hasJSONRPCProtocolError(err) {
		return nil
	}
	return err
}

func (s *serverHandle) Ping(ctx context.Context) error {
	ms, err := s.acquireCurrent()
	if err != nil {
		return err
	}
	if ms == nil {
		return fmt.Errorf("mcp server %q is not connected", s.cfg.Name)
	}
	defer ms.release()
	return probeSessionAlive(ctx, ms.session)
}

// EnsureConnected verifies that the server's current session answers a liveness probe
// within pingTimeout, and otherwise reconnects in place under s.mu so existing ToolAdapter
// instances share the new session.
func (s *serverHandle) EnsureConnected(ctx context.Context, pingTimeout time.Duration) error {
	if s == nil {
		return errors.New("mcp server handle is nil")
	}
	if pingTimeout <= 0 {
		pingTimeout = reconnectPingTimeout
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("mcp server %q session is closed", s.cfg.Name)
	}
	if s.current != nil && s.current.session != nil {
		pingCtx, cancel := context.WithTimeout(ctx, min(pingTimeout, s.effectiveConnectTimeout()))
		err := probeSessionAlive(pingCtx, s.current.session)
		cancel()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	s.retireCurrentLocked()
	newSess, newAbort, err := s.dialLocked(ctx)
	if err != nil {
		return err
	}
	ms := newManagedSession(s, newSess, newAbort, s.isStdio())
	s.current = ms
	go s.watchSession(ms)
	s.log().Info("mcp_server_reconnected", "server", s.cfg.Name)
	return nil
}

// acquireReconnectedSession serializes session recovery after failedMS encountered a transport
// failure and returns an already-acquired managedSession (the caller MUST call release()).
// When another goroutine has already swapped in a newer session (or, on HTTP, when the existing
// session still answers a liveness probe because only a single connection/stream blipped), that
// live session is reused; otherwise the broken session is retired and redialed with connectTimeout.
func (s *serverHandle) acquireReconnectedSession(ctx context.Context, failedMS *managedSession) (*managedSession, error) {
	if s == nil {
		return nil, errors.New("mcp server handle is nil")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("mcp server %q session is closed", s.cfg.Name)
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	if s.current != nil && s.current.session != nil && (!s.isStdio() || failedMS == nil || s.current != failedMS) {
		pingTimeout := min(reconnectPingTimeout, s.effectiveConnectTimeout())
		pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
		pingErr := probeSessionAlive(pingCtx, s.current.session)
		cancel()
		if pingErr == nil && s.current.acquire() {
			return s.current, nil
		}
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
	}

	s.retireCurrentLocked()
	newSess, newAbort, err := s.dialLocked(ctx)
	if err != nil {
		s.log().Warn("mcp_server_reconnect_failed", "server", s.cfg.Name, "err", err)
		return nil, err
	}
	ms := newManagedSession(s, newSess, newAbort, s.isStdio())
	_ = ms.acquire()
	s.current = ms
	go s.watchSession(ms)
	s.log().Info("mcp_server_reconnected", "server", s.cfg.Name)
	return ms, nil
}

func (s *serverHandle) dialLocked(ctx context.Context) (*mcp.ClientSession, context.CancelFunc, error) {
	if s.host == nil {
		return nil, nil, fmt.Errorf("mcp server %q: host is nil", s.cfg.Name)
	}
	timeout := s.effectiveConnectTimeout()
	abortCtx, abort := context.WithCancel(context.Background())
	connectCtx, cancel := context.WithTimeout(ctx, timeout)
	stopAbort := context.AfterFunc(connectCtx, abort)

	client := mcp.NewClient(
		&mcp.Implementation{Name: "mistermorph", Version: "1.0"},
		nil,
	)
	headerCtx := s.headerBaseCtx
	if headerCtx == nil {
		headerCtx = context.Background()
	}
	transport, err := s.host.buildTransport(headerCtx, &s.cfg, abortCtx)
	var session *mcp.ClientSession
	if err == nil {
		session, err = client.Connect(connectCtx, transport, nil)
	}
	armed := stopAbort()
	cancel()
	if err != nil {
		abort()
		return nil, nil, fmt.Errorf("mcp server %q: connect: %w", s.cfg.Name, err)
	}
	if !armed {
		_ = session.Close()
		abort()
		return nil, nil, fmt.Errorf("mcp server %q: connect: %w", s.cfg.Name, context.DeadlineExceeded)
	}
	return session, abort, nil
}

func (s *serverHandle) retireCurrentLocked() {
	cur := s.current
	s.current = nil
	if cur == nil {
		return
	}
	if !cur.retire(false) {
		s.retired = append(s.retired, cur)
	}
}

func (s *serverHandle) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.closed = true
	cur := s.current
	s.current = nil
	retired := s.retired
	s.retired = nil
	s.mu.Unlock()

	var firstErr error
	if cur != nil {
		if err := cur.forceClose(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, m := range retired {
		if err := m.forceClose(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// isReconnectableCallError reports whether an MCP CallTool error represents a broken
// transport, closed connection, missing HTTP session, EOF, or broken pipe (as opposed
// to caller cancellation or an application-level tool error). Reconnectable errors
// trigger handle recovery for subsequent calls, whereas only isSafeToReplayCallError
// allows re-executing the failed CallTool itself.
func isReconnectableCallError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if isHTTP404SessionMissingError(err) || errors.Is(err, mcp.ErrConnectionClosed) {
		return true
	}
	// Exclude explicit JSON-RPC protocol/business errors returned by a live server
	// (for example, an internal/params error whose message mentions "unexpected EOF")
	// and local parameter serialization errors before inspecting transport errors/substrings.
	if hasJSONRPCProtocolError(err) {
		return false
	}
	var (
		unsupportedTypeErr  *json.UnsupportedTypeError
		unsupportedValueErr *json.UnsupportedValueError
		marshalerErr        *json.MarshalerError
	)
	if errors.As(err, &unsupportedTypeErr) ||
		errors.As(err, &unsupportedValueErr) ||
		errors.As(err, &marshalerErr) {
		return false
	}
	if _, ok, _ := mcp.ParseURLElicitationRequiredError(err); ok {
		return false
	}
	if hasHTTPStatusRejection(err) {
		return false
	}
	if hasTransportRejectedSentinel(err) {
		return true
	}
	if errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, net.ErrClosed) ||
		errors.Is(err, os.ErrClosed) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if !netErr.Timeout() {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"connection closed",
		"session not found",
		"broken pipe",
		"eof",
		"connection reset",
		"connection refused",
		"closed pipe",
		"closed network connection",
		"file already closed",
		"client is closing",
		"server closed",
		"stream closed",
		"transport closed",
		"request terminated without response",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// isSafeToReplayCallError reports whether a failed CallTool is provably safe to replay
// once after reconnecting because the request was definitely NOT dispatched to any tool handler.
//
// Only an explicit positive whitelist of provably pre-dispatch failures is eligible:
//  1. HTTP 404 session missing (mcp.ErrSessionMissing): the HTTP MCP server rejected an unknown
//     or expired Mcp-Session-Id before JSON-RPC method dispatch.
//  2. Socket connection establishment failure (*net.OpError with Op == "dial").
//  3. Traced HTTP pre-dispatch failure (*preDispatchTransportError): RoundTrip failed before
//     WroteRequest completed with Err == nil (and before any response byte arrived), so no
//     complete JSON-RPC request body was ever delivered to the HTTP server.
//
// Every other failure — including any HTTP/1.1 or HTTP/2 failure after WroteRequest completed
// (RST_STREAM / StreamError / GOAWAY wrapped in go-sdk's ErrRejected -32005, EOF/ECONNRESET
// while awaiting response headers), bare ErrRejected errors of unknown origin, response-body
// read errors, mcp.ErrConnectionClosed without ErrSessionMissing, and post-dispatch stdio
// errors — returns false so non-idempotent operations never run twice.
func isSafeToReplayCallError(ctx context.Context, err error) bool {
	if !isReconnectableCallError(ctx, err) {
		return false
	}
	var postDispatch *postDispatchTransportError
	if errors.As(err, &postDispatch) {
		return false
	}
	if isHTTP404SessionMissingError(err) {
		return true
	}
	if isPreConnectDialError(err) {
		return true
	}
	var preDispatch *preDispatchTransportError
	if errors.As(err, &preDispatch) {
		return true
	}
	return false
}

func isPreConnectDialError(err error) bool {
	if err == nil {
		return false
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr != nil && strings.EqualFold(opErr.Op, "dial")
}

func isHTTP404SessionMissingError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mcp.ErrSessionMissing) {
		return true
	}
	trimmed := strings.TrimSuffix(err.Error(), ": rejected by transport")
	return strings.HasSuffix(trimmed, ": "+http.StatusText(http.StatusNotFound)) &&
		strings.Contains(strings.ToLower(trimmed), "session")
}

func hasTransportRejectedSentinel(err error) bool {
	if err == nil {
		return false
	}
	if rpcErr, ok := err.(*jsonrpc.Error); ok && rpcErr != nil {
		return rpcErr.Code == jsonrpcCodeTransportRejected && rpcErr.Message == "rejected by transport"
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return hasTransportRejectedSentinel(u.Unwrap())
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			if hasTransportRejectedSentinel(child) {
				return true
			}
		}
	}
	return false
}

// hasHTTPStatusRejection reports whether err came from an HTTP response status code
// returned by the server/proxy after receiving the POST (other than 404 session missing).
func hasHTTPStatusRejection(err error) bool {
	if err == nil || isHTTP404SessionMissingError(err) {
		return false
	}
	trimmed := strings.TrimSuffix(err.Error(), ": rejected by transport")
	for _, code := range []int{
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusRequestTimeout,
		http.StatusConflict,
		http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType,
		http.StatusUnprocessableEntity,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusNotImplemented,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	} {
		if statusText := http.StatusText(code); statusText != "" && strings.HasSuffix(trimmed, ": "+statusText) {
			return true
		}
	}
	return false
}

// hasJSONRPCProtocolError reports whether err wraps an explicit JSON-RPC response error
// from the server, ignoring synthetic client-side jsonrpc2 transport sentinels
// (-32004 "connection is closing" and -32005 "rejected by transport").
func hasJSONRPCProtocolError(err error) bool {
	if err == nil {
		return false
	}
	if rpcErr, ok := err.(*jsonrpc.Error); ok && rpcErr != nil {
		if (rpcErr.Code == jsonrpcCodeConnClosing && rpcErr.Message == "connection is closing") ||
			(rpcErr.Code == jsonrpcCodeTransportRejected && rpcErr.Message == "rejected by transport") {
			return false
		}
		if isHTTP404SessionMissingError(err) {
			return false
		}
		return true
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return hasJSONRPCProtocolError(u.Unwrap())
	case interface{ Unwrap() []error }:
		if isHTTP404SessionMissingError(err) {
			return false
		}
		for _, child := range u.Unwrap() {
			if hasJSONRPCProtocolError(child) {
				return true
			}
		}
	}
	return false
}
