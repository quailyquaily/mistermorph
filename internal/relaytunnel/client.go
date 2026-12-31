package relaytunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	serverpolicy "github.com/quailyquaily/mistermorph/internal/httpserver"
	"github.com/quailyquaily/mistermorph/internal/websocket"
)

// Tunnel client connection states reported to the Console UI.
const (
	StateDisabled   = "disabled"
	StateConnecting = "connecting"
	StateConnected  = "connected"
	StateReplaced   = "replaced"
	StateError      = "error"
)

const (
	defaultRetryMin    = time.Second
	defaultRetryMax    = 2 * time.Minute
	defaultStableAfter = 30 * time.Second
)

var errTunnelReplaced = errors.New(CloseReasonReplaced)

// Config holds the desired outbound relay tunnel settings for a runtime.
type Config struct {
	Enabled               bool
	RelayURL              string
	RelayToken            string
	EndpointID            string
	DefaultEndpointID     string
	RuntimeAuthConfigured bool
}

func (c Config) resolvedEndpointID() string {
	if id := strings.TrimSpace(c.EndpointID); id != "" {
		return id
	}
	return strings.TrimSpace(c.DefaultEndpointID)
}

// Status is the live snapshot of a runtime's outbound relay tunnel.
type Status struct {
	Enabled     bool   `json:"enabled"`
	State       string `json:"state"`
	EndpointID  string `json:"endpoint_id,omitempty"`
	EndpointURL string `json:"endpoint_url,omitempty"`
	InstanceID  string `json:"instance_id,omitempty"`
	Error       string `json:"error,omitempty"`
}

// SupervisorOptions customizes backoff timers (primarily for tests).
type SupervisorOptions struct {
	RetryMin    time.Duration
	RetryMax    time.Duration
	StableAfter time.Duration
	Dialer      *websocket.Dialer
}

// Supervisor maintains a runtime's outbound relay tunnel connection and serves its HTTP handler
// over accepted multiplexed streams.
type Supervisor struct {
	handler http.Handler
	logger  *slog.Logger
	opts    SupervisorOptions

	mu         sync.Mutex
	closed     bool
	cfg        Config
	hasCfg     bool
	status     Status
	loopCancel context.CancelFunc
	loopDone   chan struct{}
}

// NewSupervisor creates an idle tunnel supervisor for runtimeHandler.
func NewSupervisor(runtimeHandler http.Handler, logger *slog.Logger, opts ...SupervisorOptions) *Supervisor {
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
	wrapped := runtimeHandler
	if wrapped != nil {
		wrapped = serverpolicy.WithBodyReadDeadline(wrapped, runtimeBodyReadTimeout)
	}
	return &Supervisor{
		handler: wrapped,
		logger:  logger.With("component", "relay_client"),
		opts:    o,
		status: Status{
			State: StateDisabled,
		},
	}
}

func runtimeBodyReadTimeout(r *http.Request) time.Duration {
	if r == nil {
		return 0
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return 0
	}
	if r.URL != nil {
		switch r.URL.Path {
		case "/files/upload", "/voice/transcribe", "/settings/plugins/preview-archive":
			return serverpolicy.UploadBodyReadTimeout
		}
	}
	return serverpolicy.BodyReadTimeout
}

// Status returns a snapshot of the tunnel's current state and derived external URL.
func (s *Supervisor) Status() Status {
	if s == nil {
		return Status{State: StateDisabled}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Close stops any active tunnel connection and waits for its worker goroutine to exit.
func (s *Supervisor) Close() {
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

// Reconnect forces an immediate reconnect attempt using the current Config (for example, after
// standing down on CloseCode 4000 "replaced").
func (s *Supervisor) Reconnect() {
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

// Update applies a new tunnel configuration, reconnecting only when effective settings change.
func (s *Supervisor) Update(cfg Config) {
	if s == nil {
		return
	}
	cfg.RelayURL = strings.TrimSpace(cfg.RelayURL)
	cfg.RelayToken = strings.TrimSpace(cfg.RelayToken)
	cfg.EndpointID = strings.TrimSpace(cfg.EndpointID)
	cfg.DefaultEndpointID = strings.TrimSpace(cfg.DefaultEndpointID)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.hasCfg && s.cfg == cfg {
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

	resolvedID := cfg.resolvedEndpointID()
	normalizedURL, urlErr := NormalizeRelayURL(cfg.RelayURL)
	var externalURL string
	if urlErr == nil && normalizedURL != "" && ValidEndpointID(resolvedID) {
		externalURL, _ = ExternalRuntimeURL(normalizedURL, resolvedID)
	}

	baseStatus := Status{
		Enabled:     cfg.Enabled,
		State:       StateDisabled,
		EndpointID:  resolvedID,
		EndpointURL: externalURL,
		InstanceID:  cfg.DefaultEndpointID,
	}

	if !cfg.Enabled {
		s.setStatus(baseStatus)
		return
	}

	if problem := validateEnabledConfig(cfg, normalizedURL, urlErr, resolvedID); problem != "" {
		baseStatus.State = StateError
		baseStatus.Error = problem
		s.setStatus(baseStatus)
		s.logger.Warn("relay_tunnel_blocked", "reason", problem)
		return
	}
	if s.handler == nil {
		baseStatus.State = StateError
		baseStatus.Error = "runtime handler is unavailable"
		s.setStatus(baseStatus)
		return
	}

	tunnelWSURL, err := TunnelWebSocketURL(normalizedURL, resolvedID)
	if err != nil {
		baseStatus.State = StateError
		baseStatus.Error = err.Error()
		s.setStatus(baseStatus)
		return
	}

	s.mu.Lock()
	if s.closed || s.cfg != cfg {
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
		s.runLoop(loopCtx, cfg, tunnelWSURL, externalURL, resolvedID)
	}()
}

func validateEnabledConfig(cfg Config, normalizedURL string, urlErr error, resolvedID string) string {
	if !cfg.RuntimeAuthConfigured {
		return "Incoming access token (server.auth_token) is required before enabling the relay tunnel"
	}
	if urlErr != nil {
		return urlErr.Error()
	}
	if normalizedURL == "" {
		return "Relay server URL is required"
	}
	if cfg.RelayToken == "" {
		return "Relay token is required"
	}
	if cfg.EndpointID != "" {
		if _, err := NormalizeEndpointID(cfg.EndpointID); err != nil {
			return err.Error()
		}
	}
	if !ValidEndpointID(resolvedID) {
		return "Endpoint ID is required"
	}
	return ""
}

func (s *Supervisor) setStatus(next Status) {
	s.mu.Lock()
	if !s.closed {
		s.status = next
	}
	s.mu.Unlock()
}

func (s *Supervisor) updateLoopState(ctx context.Context, state, errMsg, externalURL, resolvedID, instanceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return
	}
	s.status = Status{
		Enabled:     true,
		State:       state,
		EndpointID:  resolvedID,
		EndpointURL: externalURL,
		InstanceID:  instanceID,
		Error:       errMsg,
	}
}

func (s *Supervisor) runLoop(ctx context.Context, cfg Config, tunnelWSURL, externalURL, resolvedID string) {
	delay := s.opts.RetryMin
	for ctx.Err() == nil {
		startedAt := time.Now()
		err := s.connectAndServe(ctx, tunnelWSURL, cfg.RelayToken, externalURL, resolvedID, cfg.DefaultEndpointID)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errTunnelReplaced) {
			s.updateLoopState(ctx, StateReplaced, CloseReasonReplaced, externalURL, resolvedID, cfg.DefaultEndpointID)
			s.logger.Warn("relay_tunnel_replaced_standdown", "endpoint_id", resolvedID)
			return
		}
		errMsg := "connection closed"
		if err != nil {
			errMsg = err.Error()
		}
		s.updateLoopState(ctx, StateError, errMsg, externalURL, resolvedID, cfg.DefaultEndpointID)
		s.logger.Warn("relay_tunnel_disconnected", "url", tunnelWSURL, "endpoint_id", resolvedID, "retry_in", delay, "error", errMsg)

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
		s.updateLoopState(ctx, StateConnecting, errMsg, externalURL, resolvedID, cfg.DefaultEndpointID)
	}
}

func (s *Supervisor) connectAndServe(ctx context.Context, tunnelWSURL, relayToken, externalURL, resolvedID, instanceID string) error {
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	headers := http.Header{}
	if relayToken != "" {
		headers.Set("Authorization", "Bearer "+relayToken)
	}
	ws, resp, err := s.opts.Dialer.DialContext(dialCtx, tunnelWSURL, headers)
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

	conn := newWSNetConn(ws)
	session, err := yamux.Server(conn, newYamuxConfig())
	if err != nil {
		_ = conn.Close()
		return err
	}

	httpServer := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: serverpolicy.ReadHeaderTimeout,
		IdleTimeout:       serverpolicy.IdleTimeout,
	}

	done := make(chan struct{})
	defer func() {
		close(done)
		_ = session.Close()
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Close()
		case <-done:
		}
	}()

	s.updateLoopState(ctx, StateConnected, "", externalURL, resolvedID, instanceID)
	s.logger.Info("relay_tunnel_established", "endpoint_id", resolvedID, "external_url", externalURL)

	serveErr := httpServer.Serve(session)
	if conn.PeerCloseCode() == CloseCodeReplaced || websocket.IsCloseError(serveErr, CloseCodeReplaced) {
		return errTunnelReplaced
	}
	if serveErr == nil || errors.Is(serveErr, http.ErrServerClosed) || errors.Is(serveErr, net.ErrClosed) || errors.Is(serveErr, yamux.ErrSessionShutdown) || errors.Is(serveErr, io.EOF) {
		return nil
	}
	return serveErr
}
