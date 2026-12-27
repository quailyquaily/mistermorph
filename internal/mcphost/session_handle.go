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
	return &serverHandle{
		host:           host,
		cfg:            cfg,
		headerBaseCtx:  headerBaseCtx,
		connectTimeout: connectTimeout,
		logger:         logger,
		session:        session,
		abort:          abort,
	}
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

func (s *serverHandle) Ping(ctx context.Context) error {
	sess, err := s.currentSession()
	if err != nil {
		return err
	}
	if sess == nil {
		return fmt.Errorf("mcp server %q is not connected", s.cfg.Name)
	}
	return sess.Ping(ctx, nil)
}

// EnsureConnected verifies that the server's current session answers Ping within pingTimeout,
// and otherwise reconnects in place under s.mu so existing ToolAdapter instances share the
// new session.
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
		err := s.session.Ping(pingCtx, nil)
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
	s.log().Info("mcp_server_reconnected", "server", s.cfg.Name)
	return nil
}

// reconnect serializes session recovery for this server: it Pings the existing session first
// (reusing it if another goroutine already reconnected or if the session is still alive),
// otherwise closes it, redials stdio/HTTP with connectTimeout, and swaps the active session.
func (s *serverHandle) reconnect(ctx context.Context) (*mcp.ClientSession, error) {
	if s == nil {
		return nil, errors.New("mcp server handle is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("mcp server %q session is closed", s.cfg.Name)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if s.session != nil {
		pingTimeout := min(reconnectPingTimeout, s.effectiveConnectTimeout())
		pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
		pingErr := s.session.Ping(pingCtx, nil)
		cancel()
		if pingErr == nil {
			return s.session, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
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
	if s.session != nil {
		_ = s.session.Close()
		s.session = nil
	}
	if s.abort != nil {
		s.abort()
		s.abort = nil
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
// once after reconnecting because it failed before being dispatched to the tool handler:
//   - HTTP 404 session missing (mcp.ErrSessionMissing): server rejected unknown session ID before dispatch.
//   - Transport rejection sentinel (-32005 "rejected by transport") with no post-send/read ambiguity
//     (e.g., pre-write transport rejection or dial failure before TCP connection establishment).
//
// Ambiguous errors where the request may already have been sent and executed — including
// io.EOF, ECONNRESET, lost HTTP responses (even when go-sdk wraps http.Client.Do errors with
// ErrRejected), mcp.ErrConnectionClosed without ErrSessionMissing, and stdio pipe drops —
// return false so non-idempotent tool calls are never re-executed automatically.
func isSafeToReplayCallError(ctx context.Context, err error) bool {
	if !isReconnectableCallError(ctx, err) {
		return false
	}
	if isHTTP404SessionMissingError(err) {
		return true
	}
	if hasTransportRejectedSentinel(err) &&
		!hasHTTPStatusRejection(err) &&
		!hasAmbiguousPostSendError(err) {
		return true
	}
	return false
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

// hasAmbiguousPostSendError reports whether err indicates the request may already have
// been transmitted over an open connection before the response was lost or the peer reset.
func hasAmbiguousPostSendError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mcp.ErrConnectionClosed) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr != nil && !strings.EqualFold(opErr.Op, "dial") {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"eof",
		"connection reset",
		"broken pipe",
		"connection aborted",
		"closed pipe",
		"failed to read body",
		"failed to decode",
		"request terminated without response",
	} {
		if strings.Contains(msg, needle) {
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
