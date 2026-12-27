package relaytunnel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	e2eRendezvousWait  = 10 * time.Second
	e2eControlPingWait = 20 * time.Second
)

type e2eAcceptControlMessage struct {
	T   string `json:"t"`
	SID string `json:"sid"`
}

type e2eHostEntry struct {
	rid         string
	controlWS   *websocket.Conn
	writeMu     sync.Mutex
	connectedAt time.Time
	remoteAddr  string

	mu        sync.Mutex
	closed    bool
	closedCh  chan struct{}
	closeOnce sync.Once
	pending   map[string]chan *websocket.Conn
}

func newE2EHostEntry(rid string, ws *websocket.Conn, remoteAddr string) *e2eHostEntry {
	ws.SetReadLimit(64 << 10)
	return &e2eHostEntry{
		rid:         rid,
		controlWS:   ws,
		connectedAt: time.Now(),
		remoteAddr:  remoteAddr,
		closedCh:    make(chan struct{}),
		pending:     make(map[string]chan *websocket.Conn),
	}
}

func (e *e2eHostEntry) isClosed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closed
}

func (e *e2eHostEntry) closeWithCode(code int, reason string) {
	e.closeOnce.Do(func() {
		e.mu.Lock()
		e.closed = true
		waiters := make([]chan *websocket.Conn, 0, len(e.pending))
		for sid, ch := range e.pending {
			waiters = append(waiters, ch)
			delete(e.pending, sid)
		}
		close(e.closedCh)
		e.mu.Unlock()

		for _, ch := range waiters {
			close(ch)
		}

		e.writeMu.Lock()
		_ = e.controlWS.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(code, reason),
			time.Now().Add(time.Second),
		)
		e.writeMu.Unlock()
		_ = e.controlWS.Close()
	})
}

func (e *e2eHostEntry) requestStream(ctx context.Context) (*websocket.Conn, error) {
	sidBuf := make([]byte, 16)
	if _, err := rand.Read(sidBuf); err != nil {
		return nil, err
	}
	sid := hex.EncodeToString(sidBuf)
	waiter := make(chan *websocket.Conn, 1)

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil, io.EOF
	}
	e.pending[sid] = waiter
	e.mu.Unlock()

	cleanupWaiter := func() {
		e.mu.Lock()
		if ch, exists := e.pending[sid]; exists && ch == waiter {
			delete(e.pending, sid)
		}
		e.mu.Unlock()
	}

	msgBytes, err := json.Marshal(e2eAcceptControlMessage{
		T:   "accept",
		SID: sid,
	})
	if err != nil {
		cleanupWaiter()
		return nil, err
	}

	e.writeMu.Lock()
	_ = e.controlWS.SetWriteDeadline(time.Now().Add(10 * time.Second))
	writeErr := e.controlWS.WriteMessage(websocket.TextMessage, msgBytes)
	e.writeMu.Unlock()
	if writeErr != nil {
		cleanupWaiter()
		e.closeWithCode(websocket.CloseGoingAway, "")
		return nil, writeErr
	}

	timer := time.NewTimer(e2eRendezvousWait)
	defer timer.Stop()

	select {
	case streamWS, ok := <-waiter:
		if !ok || streamWS == nil {
			return nil, io.EOF
		}
		return streamWS, nil
	case <-e.closedCh:
		cleanupWaiter()
		return nil, io.EOF
	case <-timer.C:
		cleanupWaiter()
		return nil, context.DeadlineExceeded
	case <-ctx.Done():
		cleanupWaiter()
		return nil, ctx.Err()
	}
}

func (e *e2eHostEntry) fulfillStream(sid string, ws *websocket.Conn) bool {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return false
	}
	waiter, ok := e.pending[sid]
	if ok {
		delete(e.pending, sid)
	}
	e.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case waiter <- ws:
		return true
	default:
		return false
	}
}

func (s *Server) handleE2EHost(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorizeHostToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	rid := r.URL.Query().Get("rid")
	if !ValidRoutingID(rid) {
		writeJSONError(w, http.StatusBadRequest, "invalid rid")
		return
	}
	sid := r.URL.Query().Get("sid")
	if sid != "" && !ValidStreamID(sid) {
		writeJSONError(w, http.StatusBadRequest, "invalid sid")
		return
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}

	// Per-client E2EE rendezvous stream dialback from host.
	if sid != "" {
		s.mu.RLock()
		hostEntry := s.e2eHosts[rid]
		s.mu.RUnlock()
		if hostEntry == nil || hostEntry.isClosed() {
			writeJSONError(w, http.StatusNotFound, "host not registered")
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		ws.SetReadLimit(wsMaxFrameBytes)
		if !hostEntry.fulfillStream(sid, ws) {
			_ = ws.Close()
		}
		return
	}

	// Parked host control WebSocket for rid.
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	entry := newE2EHostEntry(rid, ws, r.RemoteAddr)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		entry.closeWithCode(websocket.CloseGoingAway, "")
		return
	}
	replaced := s.e2eHosts[rid]
	s.e2eHosts[rid] = entry
	s.mu.Unlock()

	if replaced != nil {
		s.logger.Info("relay_e2e_host_replaced", "rid", rid[:12], "old_remote", replaced.remoteAddr, "new_remote", r.RemoteAddr)
		replaced.closeWithCode(CloseCodeReplaced, CloseReasonReplaced)
	} else {
		s.logger.Info("relay_e2e_host_connected", "rid", rid[:12], "remote", r.RemoteAddr)
	}

	defer func() {
		entry.closeWithCode(websocket.CloseNormalClosure, "")
		s.mu.Lock()
		stillCurrent := s.e2eHosts[rid] == entry
		if stillCurrent {
			delete(s.e2eHosts, rid)
		}
		s.mu.Unlock()
		if stillCurrent {
			s.logger.Info("relay_e2e_host_disconnected", "rid", rid[:12], "remote", r.RemoteAddr)
		}
	}()

	_ = ws.SetReadDeadline(time.Now().Add(e2eControlPingWait * 3))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(e2eControlPingWait * 3))
	})

	pingDone := make(chan struct{})
	defer close(pingDone)
	go func() {
		ticker := time.NewTicker(e2eControlPingWait)
		defer ticker.Stop()
		for {
			select {
			case <-pingDone:
				return
			case <-entry.closedCh:
				return
			case <-r.Context().Done():
				entry.closeWithCode(websocket.CloseGoingAway, "")
				return
			case <-ticker.C:
				entry.writeMu.Lock()
				pingErr := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
				entry.writeMu.Unlock()
				if pingErr != nil {
					entry.closeWithCode(websocket.CloseGoingAway, "")
					return
				}
			}
		}
	}()

	for {
		if _, _, readErr := ws.ReadMessage(); readErr != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(e2eControlPingWait * 3))
	}
}

func (s *Server) handleE2EClient(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	rid := r.URL.Query().Get("rid")
	if !ValidRoutingID(rid) {
		writeJSONError(w, http.StatusBadRequest, "invalid rid")
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		writeJSONError(w, http.StatusUpgradeRequired, "websocket upgrade required")
		return
	}

	s.mu.RLock()
	hostEntry := s.e2eHosts[rid]
	s.mu.RUnlock()
	if hostEntry == nil || hostEntry.isClosed() {
		writeJSONError(w, http.StatusServiceUnavailable, "endpoint offline")
		return
	}

	hostStreamWS, err := hostEntry.requestStream(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "endpoint offline")
		return
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}
	clientWS, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		_ = hostStreamWS.Close()
		return
	}
	clientWS.SetReadLimit(wsMaxFrameBytes)

	spliceRawWebSockets(clientWS, hostStreamWS)
}

// spliceRawWebSockets pipes text and binary WebSocket frames end-to-end with zero payload inspection.
func spliceRawWebSockets(a, b *websocket.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)

	pipeOneWay := func(src, dst *websocket.Conn) {
		defer wg.Done()
		for {
			mt, data, err := src.ReadMessage()
			if err != nil {
				code := websocket.CloseNormalClosure
				reason := ""
				var closeErr *websocket.CloseError
				if errors.As(err, &closeErr) {
					if isForwardableCloseCode(closeErr.Code) {
						code = closeErr.Code
						reason = closeErr.Text
					}
				}
				_ = dst.WriteControl(
					websocket.CloseMessage,
					websocket.FormatCloseMessage(code, reason),
					time.Now().Add(time.Second),
				)
				_ = dst.Close()
				return
			}
			if mt != websocket.TextMessage && mt != websocket.BinaryMessage {
				continue
			}
			_ = dst.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
			if writeErr := dst.WriteMessage(mt, data); writeErr != nil {
				_ = src.Close()
				return
			}
		}
	}

	go pipeOneWay(a, b)
	go pipeOneWay(b, a)
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
}

func isForwardableCloseCode(code int) bool {
	return code == websocket.CloseNormalClosure ||
		code == websocket.CloseGoingAway ||
		code == websocket.ClosePolicyViolation ||
		(code >= 3000 && code <= 4999)
}

// ---------- Host-side E2EE Relay Supervisor ----------

// E2EHostConfig configures outbound zero-knowledge E2EE host registration against a relay server.
type E2EHostConfig struct {
	Enabled           bool
	RelayURL          string
	RelayToken        string
	ActiveRoutingID   string
	RetiredRoutingIDs []string
}

func (c E2EHostConfig) equal(other E2EHostConfig) bool {
	return c.Enabled == other.Enabled &&
		c.RelayURL == other.RelayURL &&
		c.RelayToken == other.RelayToken &&
		c.ActiveRoutingID == other.ActiveRoutingID &&
		slices.Equal(c.RetiredRoutingIDs, other.RetiredRoutingIDs)
}

// E2EHostStatus is the live snapshot of the host's outbound zero-knowledge E2EE relay connection.
type E2EHostStatus struct {
	Enabled  bool   `json:"enabled"`
	State    string `json:"state"`
	RelayURL string `json:"relay_url,omitempty"`
	Error    string `json:"error,omitempty"`
}

// E2EStreamHandler handles an accepted raw client-spliced WebSocket stream for routingID.
type E2EStreamHandler func(ws *websocket.Conn, routingID string)

// E2EHostSupervisor parks the host's zero-knowledge routingID (plus retired routingIDs) on a relay,
// spawns non-blocking per-client E2EE streams, and stands down on CloseCode 4000 ("replaced").
type E2EHostSupervisor struct {
	onStream E2EStreamHandler
	logger   *slog.Logger
	opts     SupervisorOptions

	mu         sync.Mutex
	closed     bool
	cfg        E2EHostConfig
	hasCfg     bool
	status     E2EHostStatus
	loopCancel context.CancelFunc
	loopDone   chan struct{}
}

// NewE2EHostSupervisor constructs a host-side E2EE relay supervisor.
func NewE2EHostSupervisor(onStream E2EStreamHandler, logger *slog.Logger, opts ...SupervisorOptions) *E2EHostSupervisor {
	if logger == nil {
		logger = slog.Default()
	}
	var o SupervisorOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.RetryMin <= 0 {
		o.RetryMin = defaultRetryMin
	}
	if o.RetryMax < o.RetryMin {
		o.RetryMax = defaultRetryMax
	}
	if o.StableAfter <= 0 {
		o.StableAfter = defaultStableAfter
	}
	if o.Dialer == nil {
		o.Dialer = websocket.DefaultDialer
	}
	return &E2EHostSupervisor{
		onStream: onStream,
		logger:   logger.With("component", "relay_e2e_host"),
		opts:     o,
		status:   E2EHostStatus{State: StateDisabled},
	}
}

func (s *E2EHostSupervisor) Status() E2EHostStatus {
	if s == nil {
		return E2EHostStatus{State: StateDisabled}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *E2EHostSupervisor) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	cancel := s.loopCancel
	done := s.loopDone
	s.loopCancel = nil
	s.loopDone = nil
	s.status.State = StateDisabled
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// Reconnect resumes relay registration after standing down on CloseCode 4000 ("replaced").
func (s *E2EHostSupervisor) Reconnect() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed || !s.hasCfg || !s.cfg.Enabled {
		s.mu.Unlock()
		return
	}
	cfg := s.cfg
	s.hasCfg = false
	s.mu.Unlock()
	s.Update(cfg)
}

func (s *E2EHostSupervisor) Update(cfg E2EHostConfig) {
	if s == nil {
		return
	}
	cfg.RelayURL = strings.TrimSpace(cfg.RelayURL)
	cfg.RelayToken = strings.TrimSpace(cfg.RelayToken)
	cfg.ActiveRoutingID = strings.TrimSpace(cfg.ActiveRoutingID)
	cleanedRetired := make([]string, 0, len(cfg.RetiredRoutingIDs))
	for _, rid := range cfg.RetiredRoutingIDs {
		rid = strings.TrimSpace(rid)
		if ValidRoutingID(rid) && rid != cfg.ActiveRoutingID && !slices.Contains(cleanedRetired, rid) {
			cleanedRetired = append(cleanedRetired, rid)
		}
	}
	cfg.RetiredRoutingIDs = cleanedRetired

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.hasCfg && s.cfg.equal(cfg) {
		s.mu.Unlock()
		return
	}
	s.cfg = cfg
	s.hasCfg = true
	prevCancel := s.loopCancel
	prevDone := s.loopDone
	s.loopCancel = nil
	s.loopDone = nil
	s.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevDone != nil {
		<-prevDone
	}

	normalizedURL, urlErr := NormalizeRelayURL(cfg.RelayURL)
	baseStatus := E2EHostStatus{
		Enabled:  cfg.Enabled,
		State:    StateDisabled,
		RelayURL: normalizedURL,
	}
	if !cfg.Enabled {
		s.setStatus(baseStatus)
		return
	}
	if urlErr != nil {
		baseStatus.State = StateError
		baseStatus.Error = urlErr.Error()
		s.setStatus(baseStatus)
		return
	}
	if normalizedURL == "" {
		baseStatus.State = StateError
		baseStatus.Error = "Relay server URL is required"
		s.setStatus(baseStatus)
		return
	}
	if !ValidRoutingID(cfg.ActiveRoutingID) {
		baseStatus.State = StateError
		baseStatus.Error = "Invalid E2EE routing ID"
		s.setStatus(baseStatus)
		return
	}

	s.mu.Lock()
	if s.closed || !s.cfg.equal(cfg) {
		s.mu.Unlock()
		return
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.loopCancel = cancel
	s.loopDone = done
	baseStatus.State = StateConnecting
	s.status = baseStatus
	s.mu.Unlock()

	go func() {
		defer close(done)
		s.runGroup(loopCtx, cfg, normalizedURL)
	}()
}

func (s *E2EHostSupervisor) setStatus(next E2EHostStatus) {
	s.mu.Lock()
	if !s.closed {
		s.status = next
	}
	s.mu.Unlock()
}

func (s *E2EHostSupervisor) updateState(ctx context.Context, state, errMsg, relayURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return
	}
	s.status = E2EHostStatus{
		Enabled:  true,
		State:    state,
		RelayURL: relayURL,
		Error:    errMsg,
	}
}

func (s *E2EHostSupervisor) runGroup(ctx context.Context, cfg E2EHostConfig, normalizedURL string) {
	retiredCtx, cancelRetired := context.WithCancel(ctx)
	var retiredWG sync.WaitGroup
	for _, retRID := range cfg.RetiredRoutingIDs {
		retiredWG.Add(1)
		go func(rid string) {
			defer retiredWG.Done()
			s.runRetiredLoop(retiredCtx, normalizedURL, cfg.RelayToken, rid)
		}(retRID)
	}
	defer func() {
		cancelRetired()
		retiredWG.Wait()
	}()

	delay := s.opts.RetryMin
	for ctx.Err() == nil {
		startedAt := time.Now()
		err := s.parkAndAccept(ctx, normalizedURL, cfg.RelayToken, cfg.ActiveRoutingID, true)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errTunnelReplaced) {
			cancelRetired()
			s.updateState(ctx, StateReplaced, CloseReasonReplaced, normalizedURL)
			s.logger.Warn("relay_e2e_replaced_standdown", "rid", cfg.ActiveRoutingID[:12])
			return
		}
		errMsg := "connection closed"
		if err != nil {
			errMsg = err.Error()
		}
		s.updateState(ctx, StateError, errMsg, normalizedURL)
		if time.Since(startedAt) >= s.opts.StableAfter {
			delay = s.opts.RetryMin
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay *= 2
		if delay > s.opts.RetryMax {
			delay = s.opts.RetryMax
		}
		s.updateState(ctx, StateConnecting, errMsg, normalizedURL)
	}
}

func (s *E2EHostSupervisor) runRetiredLoop(ctx context.Context, normalizedURL, relayToken, rid string) {
	delay := s.opts.RetryMin
	for ctx.Err() == nil {
		err := s.parkAndAccept(ctx, normalizedURL, relayToken, rid, false)
		if ctx.Err() != nil || errors.Is(err, errTunnelReplaced) {
			return
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay *= 2
		if delay > s.opts.RetryMax {
			delay = s.opts.RetryMax
		}
	}
}

func (s *E2EHostSupervisor) parkAndAccept(ctx context.Context, normalizedURL, relayToken, rid string, primary bool) error {
	controlURL, err := E2EHostWebSocketURL(normalizedURL, rid, "")
	if err != nil {
		return err
	}
	headers := http.Header{}
	if relayToken != "" {
		headers.Set("Authorization", "Bearer "+relayToken)
	}
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ws, resp, err := s.opts.Dialer.DialContext(dialCtx, controlURL, headers)
	cancel()
	if err != nil {
		if resp != nil {
			defer resp.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			var parsed struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(body, &parsed) == nil && strings.TrimSpace(parsed.Error) != "" {
				return fmt.Errorf("relay rejected connection (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(parsed.Error))
			}
			return fmt.Errorf("relay rejected connection (HTTP %d)", resp.StatusCode)
		}
		return err
	}

	ws.SetReadLimit(64 << 10)
	done := make(chan struct{})
	defer func() {
		close(done)
		_ = ws.Close()
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = ws.Close()
		case <-done:
		}
	}()

	if primary {
		s.updateState(ctx, StateConnected, "", normalizedURL)
		s.logger.Info("relay_e2e_established", "rid", rid[:12], "relay_url", normalizedURL)
	}

	for {
		mt, raw, readErr := ws.ReadMessage()
		if readErr != nil {
			if websocket.IsCloseError(readErr, CloseCodeReplaced) {
				return errTunnelReplaced
			}
			var closeErr *websocket.CloseError
			if errors.As(readErr, &closeErr) && closeErr.Code == CloseCodeReplaced {
				return errTunnelReplaced
			}
			if websocket.IsCloseError(readErr, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return nil
			}
			return readErr
		}
		if mt != websocket.TextMessage {
			continue
		}
		var ctrl e2eAcceptControlMessage
		if json.Unmarshal(raw, &ctrl) != nil || ctrl.T != "accept" || !ValidStreamID(ctrl.SID) {
			continue
		}
		go s.acceptStream(ctx, normalizedURL, relayToken, rid, ctrl.SID)
	}
}

func (s *E2EHostSupervisor) acceptStream(ctx context.Context, normalizedURL, relayToken, rid, sid string) {
	streamURL, err := E2EHostWebSocketURL(normalizedURL, rid, sid)
	if err != nil {
		return
	}
	headers := http.Header{}
	if relayToken != "" {
		headers.Set("Authorization", "Bearer "+relayToken)
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	streamWS, resp, err := s.opts.Dialer.DialContext(dialCtx, streamURL, headers)
	cancel()
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return
	}
	streamWS.SetReadLimit(wsMaxFrameBytes)
	if s.onStream == nil {
		_ = streamWS.Close()
		return
	}
	s.onStream(streamWS, rid)
}
