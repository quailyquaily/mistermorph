package relaytunnel

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	serverpolicy "github.com/quailyquaily/mistermorph/internal/httpserver"
	"github.com/quailyquaily/mistermorph/internal/websocket"
)

// ServerOptions configures a stateless Relay server.
type ServerOptions struct {
	Token           string
	AllowEmptyToken bool
	Logger          *slog.Logger
}

type tunnelEntry struct {
	id          string
	wsConn      *wsNetConn
	session     *yamux.Session
	proxy       *httputil.ReverseProxy
	connectedAt time.Time
	remoteAddr  string
}

// Server accepts outbound runtime tunnels on /v1/tunnel, zero-knowledge E2EE pairing pipes on
// /v1/e2e/{host,client}, and forwards /e/<id>/runtime/* traffic.
type Server struct {
	token  string
	logger *slog.Logger

	mu       sync.RWMutex
	closed   bool
	sessions map[string]*tunnelEntry
	e2eHosts map[string]*e2eHostEntry
}

// NewServer constructs a relay Server. Token must be non-empty unless AllowEmptyToken is true.
func NewServer(opts ServerOptions) (*Server, error) {
	token := strings.TrimSpace(opts.Token)
	if token == "" && !opts.AllowEmptyToken {
		return nil, errors.New("relay registration token is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		token:    token,
		logger:   logger.With("component", "relay_server"),
		sessions: make(map[string]*tunnelEntry),
		e2eHosts: make(map[string]*e2eHostEntry),
	}, nil
}

// NewHTTPServer wraps a relay handler in an http.Server configured so WebSockets and large uploads
// are not prematurely terminated by server-wide read/write timeouts.
func NewHTTPServer(listen string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              listen,
		Handler:           handler,
		ReadHeaderTimeout: serverpolicy.ReadHeaderTimeout,
		IdleTimeout:       serverpolicy.IdleTimeout,
	}
}

// ActiveEndpoints returns the sorted endpoint IDs currently connected to the relay.
func (s *Server) ActiveEndpoints() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.sessions))
	for id, entry := range s.sessions {
		if entry != nil && !entry.session.IsClosed() {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// Close closes all active tunnel and E2EE host sessions.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	entries := make([]*tunnelEntry, 0, len(s.sessions))
	for id, entry := range s.sessions {
		entries = append(entries, entry)
		delete(s.sessions, id)
	}
	e2eEntries := make([]*e2eHostEntry, 0, len(s.e2eHosts))
	for rid, entry := range s.e2eHosts {
		e2eEntries = append(e2eEntries, entry)
		delete(s.e2eHosts, rid)
	}
	s.mu.Unlock()

	for _, entry := range entries {
		if entry != nil && entry.session != nil {
			_ = entry.session.Close()
		}
	}
	for _, entry := range e2eEntries {
		if entry != nil {
			entry.closeWithCode(websocket.CloseGoingAway, "server shutting down")
		}
	}
	return nil
}

// Handler returns the HTTP handler serving /health, /v1/tunnel, /v1/e2e/{host,client}, and /e/<id>/runtime/*.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/v1/tunnel", s.handleTunnel)
	mux.HandleFunc("/v1/e2e/host", s.handleE2EHost)
	mux.HandleFunc("/v1/e2e/client", s.handleE2EClient)
	mux.HandleFunc("/e/", s.handleEndpointProxy)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(`{"ok":true,"mode":"relay"}` + "\n"))
}

func (s *Server) authorizeHostToken(r *http.Request) bool {
	if s.token == "" {
		return true
	}
	got, ok := bearerToken(r)
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func (s *Server) handleTunnel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorizeHostToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	// Checked as sent: a padded id is a malformed request, not one to tidy up.
	endpointID := r.URL.Query().Get("endpoint_id")
	if !ValidEndpointID(endpointID) {
		writeJSONError(w, http.StatusBadRequest, "invalid endpoint_id")
		return
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}
	ws, err := upgrader.Upgrade(w, r)
	if err != nil {
		return
	}
	conn := newWSNetConn(ws)
	session, err := yamux.Client(conn, newYamuxConfig())
	if err != nil {
		_ = conn.Close()
		return
	}

	entry := &tunnelEntry{
		id:          endpointID,
		wsConn:      conn,
		session:     session,
		connectedAt: time.Now(),
		remoteAddr:  r.RemoteAddr,
	}
	entry.proxy = s.newEntryReverseProxy(entry)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = session.Close()
		return
	}
	replaced := s.sessions[endpointID]
	s.sessions[endpointID] = entry
	s.mu.Unlock()

	if replaced != nil && replaced.session != nil {
		s.logger.Info("relay_tunnel_replaced", "endpoint_id", endpointID, "old_remote", replaced.remoteAddr, "new_remote", r.RemoteAddr)
		if replaced.wsConn != nil {
			_ = replaced.wsConn.CloseWithCode(CloseCodeReplaced, CloseReasonReplaced)
		}
		_ = replaced.session.Close()
	} else {
		s.logger.Info("relay_tunnel_connected", "endpoint_id", endpointID, "remote", r.RemoteAddr)
	}

	defer func() {
		_ = session.Close()
		s.mu.Lock()
		stillCurrent := s.sessions[endpointID] == entry
		if stillCurrent {
			delete(s.sessions, endpointID)
		}
		s.mu.Unlock()
		if stillCurrent {
			s.logger.Info("relay_tunnel_disconnected", "endpoint_id", endpointID, "remote", r.RemoteAddr)
		}
	}()

	select {
	case <-session.CloseChan():
	case <-r.Context().Done():
	}
}

func (s *Server) newEntryReverseProxy(entry *tunnelEntry) *httputil.ReverseProxy {
	transport := &http.Transport{
		// Each HTTP request opens a lightweight in-memory yamux stream and closes it when done;
		// WebSocket upgrades hijack the stream directly.
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			type result struct {
				conn net.Conn
				err  error
			}
			ch := make(chan result, 1)
			go func() {
				conn, err := entry.session.Open()
				ch <- result{conn: conn, err: err}
			}()
			select {
			case res := <-ch:
				return res.conn, res.err
			case <-ctx.Done():
				go func() {
					if res := <-ch; res.conn != nil {
						_ = res.conn.Close()
					}
				}()
				return nil, ctx.Err()
			}
		},
	}
	return &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = "http"
			req.URL.Host = "morph-tunnel"
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			if entry.session.IsClosed() || errors.Is(err, yamux.ErrSessionShutdown) {
				writeJSONError(w, http.StatusServiceUnavailable, "endpoint offline")
				return
			}
			s.logger.Warn("relay_proxy_error", "endpoint_id", entry.id, "path", r.URL.Path, "error", err)
			writeJSONError(w, http.StatusBadGateway, fmt.Sprintf("relay upstream error: %v", err))
		},
	}
}

func (s *Server) handleEndpointProxy(w http.ResponseWriter, r *http.Request) {
	endpointID, strippedPath, ok := parseEndpointRuntimePath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.mu.RLock()
	entry := s.sessions[endpointID]
	s.mu.RUnlock()
	if entry == nil || entry.session == nil || entry.session.IsClosed() {
		writeJSONError(w, http.StatusServiceUnavailable, "endpoint offline")
		return
	}

	outReq := r.Clone(r.Context())
	outReq.URL.Path = strippedPath
	outReq.URL.RawPath = ""
	outReq.RequestURI = ""
	entry.proxy.ServeHTTP(w, outReq)
}

// parseEndpointRuntimePath parses "/e/<id>/runtime" or "/e/<id>/runtime/<rest>" into (id, "/<rest>", true).
func parseEndpointRuntimePath(rawPath string) (endpointID string, runtimePath string, ok bool) {
	if !strings.HasPrefix(rawPath, "/e/") {
		return "", "", false
	}
	rest := strings.TrimPrefix(rawPath, "/e/")
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return "", "", false
	}
	id := rest[:slash]
	if !ValidEndpointID(id) {
		return "", "", false
	}
	afterID := rest[slash:]
	if afterID == "/runtime" {
		return id, "/", true
	}
	if !strings.HasPrefix(afterID, "/runtime/") {
		return "", "", false
	}
	stripped := strings.TrimPrefix(afterID, "/runtime")
	if stripped == "" {
		stripped = "/"
	}
	return id, stripped, true
}

func bearerToken(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(raw) <= len("Bearer ") || !strings.EqualFold(raw[:len("Bearer ")], "Bearer ") {
		return "", false
	}
	token := strings.TrimSpace(raw[len("Bearer "):])
	if token == "" {
		return "", false
	}
	return token, true
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
