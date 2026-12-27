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

// serverHandle manages the reconnectable *mcp.ClientSession for a single configured MCP server.
// Concurrent reconnect attempts on the same server are serialized by mu.
type serverHandle struct {
	host           *Host
	cfg            ServerConfig
	headerBaseCtx  context.Context
	connectTimeout time.Duration
	logger         *slog.Logger

	mu      sync.Mutex
	session *mcp.ClientSession
	abort   context.CancelFunc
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
		session:        session,
		abort:          abort,
	}
	if session != nil {
		go h.watchSession(session)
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

// watchSession clears s.session as soon as an idle session disconnects or its stdio
// child process exits, so the next tool call reconnects cleanly before dispatch.
func (s *serverHandle) watchSession(watched *mcp.ClientSession) {
	if s == nil || watched == nil {
		return
	}
	_ = watched.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.session != watched {
		return
	}
	s.closeCurrentLocked()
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

// currentSession returns the active session when connected, (nil, nil) when the handle is
// open but currently disconnected after an earlier failed redial, or an error if closed/nil.
func (s *serverHandle) currentSession() (*mcp.ClientSession, error) {
	if s == nil {
		return nil, errors.New("mcp server handle is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("mcp server %q session is closed", s.cfg.Name)
	}
	return s.session, nil
}

// sessionForCall returns a live session ready to dispatch a CallTool request, along with
// whether a fresh reconnect just took place before dispatch. For stdio servers, a fast
// side-effect-free Ping verifies that the child process did not die while idle right
// before Execute was invoked, allowing safe pre-dispatch respawn without ever replaying
// a CallTool whose outcome is unknown.
func (s *serverHandle) sessionForCall(ctx context.Context) (*mcp.ClientSession, bool, error) {
	if s == nil {
		return nil, false, errors.New("mcp server handle is nil")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
	}
	sess, err := s.currentSession()
	if err != nil {
		return nil, false, err
	}
	if sess == nil {
		newSess, err := s.reconnectFrom(ctx, nil)
		if err != nil {
			return nil, false, err
		}
		return newSess, true, nil
	}
	if !s.isStdio() {
		return sess, false, nil
	}
	pingTimeout := min(reconnectPingTimeout, s.effectiveConnectTimeout())
	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	pingErr := probeSessionAlive(pingCtx, sess)
	cancel()
	if pingErr == nil {
		return sess, false, nil
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
	}
	newSess, err := s.reconnectFrom(ctx, sess)
	if err != nil {
		return nil, false, err
	}
	return newSess, true, nil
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
	sess, err := s.currentSession()
	if err != nil {
		return err
	}
	if sess == nil {
		return fmt.Errorf("mcp server %q is not connected", s.cfg.Name)
	}
	return probeSessionAlive(ctx, sess)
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
	if s.session != nil {
		pingCtx, cancel := context.WithTimeout(ctx, min(pingTimeout, s.effectiveConnectTimeout()))
		err := probeSessionAlive(pingCtx, s.session)
		cancel()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	s.closeCurrentLocked()
	newSess, newAbort, err := s.dialLocked(ctx)
	if err != nil {
		return err
	}
	s.session = newSess
	s.abort = newAbort
	go s.watchSession(newSess)
	s.log().Info("mcp_server_reconnected", "server", s.cfg.Name)
	return nil
}

// reconnect serializes session recovery for this server.
func (s *serverHandle) reconnect(ctx context.Context) (*mcp.ClientSession, error) {
	return s.reconnectFrom(ctx, nil)
}

// reconnectFrom serializes session recovery after failedSession encountered a transport failure.
// When another goroutine has already swapped in a newer session (or, on HTTP, when the existing
// session still answers Ping because only a single connection/stream blipped), that live session
// is reused; otherwise the broken session is closed and redialed with connectTimeout.
func (s *serverHandle) reconnectFrom(ctx context.Context, failedSession *mcp.ClientSession) (*mcp.ClientSession, error) {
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

	if s.session != nil && (!s.isStdio() || failedSession == nil || s.session != failedSession) {
		pingTimeout := min(reconnectPingTimeout, s.effectiveConnectTimeout())
		pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
		pingErr := probeSessionAlive(pingCtx, s.session)
		cancel()
		if pingErr == nil {
			return s.session, nil
		}
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
	}

	s.closeCurrentLocked()
	newSess, newAbort, err := s.dialLocked(ctx)
	if err != nil {
		s.log().Warn("mcp_server_reconnect_failed", "server", s.cfg.Name, "err", err)
		return nil, err
	}
	s.session = newSess
	s.abort = newAbort
	go s.watchSession(newSess)
	s.log().Info("mcp_server_reconnected", "server", s.cfg.Name)
	return newSess, nil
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

func (s *serverHandle) closeCurrentLocked() {
	abort := s.abort
	s.abort = nil
	sess := s.session
	s.session = nil
	if abort != nil {
		abort()
	}
	if sess != nil {
		_ = sess.Close()
	}
}

func (s *serverHandle) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	var err error
	if s.session != nil {
		err = s.session.Close()
		s.session = nil
	}
	if s.abort != nil {
		s.abort()
		s.abort = nil
	}
	return err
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
