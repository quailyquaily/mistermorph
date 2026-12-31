package consolecmd

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/configrevision"
	"github.com/quailyquaily/mistermorph/internal/configsettings"
	"github.com/quailyquaily/mistermorph/internal/relaye2e"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/quailyquaily/mistermorph/internal/websocket"
)

const (
	PairingStateDisabled       = "disabled"
	PairingStateListeningLAN   = "listening_lan"
	PairingStateConnectedRelay = "connected_relay"
	PairingStateConnecting     = "connecting"
	PairingStateReplaced       = "replaced"
	PairingStateError          = "error"
)

type consolePairingConfig struct {
	Enabled    bool
	LANDirect  bool
	LANPort    int
	RelayOn    bool
	RelayURL   string
	RelayToken string
}

type consolePairingStatus struct {
	Enabled        bool     `json:"enabled"`
	State          string   `json:"state"`
	LANDirect      bool     `json:"lan_direct"`
	LANPort        int      `json:"lan_port"`
	LANHosts       []string `json:"lan_hosts"`
	TailnetHosts   []string `json:"tailnet_hosts"`
	RelayEnabled   bool     `json:"relay_enabled"`
	RelayURL       string   `json:"relay_url,omitempty"`
	RelayState     string   `json:"relay_state"`
	ActiveSessions int      `json:"active_sessions"`
	PairingURI     string   `json:"pairing_uri,omitempty"`
	Error          string   `json:"error,omitempty"`
}

type consolePairingManager struct {
	srv         *server
	store       *relaye2e.Store
	relaySup    *relaytunnel.E2EHostSupervisor
	lanBindHost string
	discoverLAN func(port int) relaye2e.LANCandidates

	mu             sync.Mutex
	closed         bool
	cfg            consolePairingConfig
	hasCfg         bool
	snap           relaye2e.CodeSnapshot
	lanSrv         *relaye2e.LANServer
	wantedLANPort  int
	lanErr         string
	sessions       map[*relaye2e.Session]struct{}
	revokedClients map[string]map[string]struct{} // activeRoutingID -> set of revoked client_keys
}

func newConsolePairingManager(srv *server, relayOpts ...relaytunnel.SupervisorOptions) *consolePairingManager {
	m := &consolePairingManager{
		srv:            srv,
		lanBindHost:    "0.0.0.0",
		discoverLAN:    relaye2e.DiscoverLANCandidates,
		sessions:       make(map[*relaye2e.Session]struct{}),
		revokedClients: make(map[string]map[string]struct{}),
	}
	if srv != nil && srv.sessions != nil && srv.sessions.db != nil {
		m.store = relaye2e.NewStoreWithDB(srv.sessions.db)
	} else {
		stateDir := ""
		if srv != nil {
			stateDir = srv.cfg.stateDir
		}
		st, err := relaye2e.OpenStore(context.Background(), stateDir)
		if err != nil {
			st, _ = relaye2e.OpenStore(context.Background(), "")
		}
		m.store = st
	}
	var logger = srv.logger()
	m.relaySup = relaytunnel.NewE2EHostSupervisor(func(ws *websocket.Conn, rid string) {
		fc := relaye2e.NewWSFrameConn(ws, relaye2e.WSOptions{
			PingInterval: relaye2e.LANPingInterval,
			PongWait:     relaye2e.LANPingInterval * 3,
		})
		defer func() { _ = fc.Close() }()
		m.serveIncomingE2E(fc, rid)
	}, logger, relayOpts...)
	return m
}

func (m *consolePairingManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	lan := m.lanSrv
	m.lanSrv = nil
	active := make([]*relaye2e.Session, 0, len(m.sessions))
	for sess := range m.sessions {
		active = append(active, sess)
		delete(m.sessions, sess)
	}
	m.mu.Unlock()

	if m.relaySup != nil {
		m.relaySup.Close()
	}
	if lan != nil {
		_ = lan.Close()
	}
	for _, sess := range active {
		_ = sess.Close()
	}
}

func (m *consolePairingManager) Update(cfg consolePairingConfig) {
	if m == nil {
		return
	}
	if cfg.LANPort < 0 || cfg.LANPort > 65535 {
		cfg.LANPort = configdefaults.DefaultConsolePairingLANPort
	}
	cfg.RelayURL = strings.TrimSpace(cfg.RelayURL)
	cfg.RelayToken = strings.TrimSpace(cfg.RelayToken)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if m.hasCfg && m.cfg == cfg && (!cfg.Enabled || m.snap.Active != nil) {
		m.mu.Unlock()
		return
	}
	m.cfg = cfg
	m.hasCfg = true
	m.mu.Unlock()

	if !cfg.Enabled {
		m.disableAll()
		return
	}

	snap, err := m.store.EnsureActive(context.Background())
	if err != nil {
		m.mu.Lock()
		m.lanErr = err.Error()
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	if m.closed || !m.cfg.Enabled {
		m.mu.Unlock()
		return
	}
	m.snap = snap
	needLAN := cfg.LANDirect
	oldLAN := m.lanSrv
	rebindLAN := needLAN && (oldLAN == nil || m.wantedLANPort != cfg.LANPort)
	stopLAN := !needLAN && oldLAN != nil
	if stopLAN || rebindLAN {
		m.lanSrv = nil
	}
	m.wantedLANPort = cfg.LANPort
	bindHost := m.lanBindHost
	m.mu.Unlock()

	if (stopLAN || rebindLAN) && oldLAN != nil {
		_ = oldLAN.Close()
	}
	if rebindLAN {
		lanSrv, lanErr := relaye2e.StartLANServer(relaye2e.LANServerOptions{
			BindHost:      bindHost,
			PreferredPort: cfg.LANPort,
			MaxConns:      relaye2e.LANMaxConcurrent,
			PingInterval:  relaye2e.LANPingInterval,
			OnConn: func(fc *relaye2e.WSFrameConn, hintRID string) {
				m.serveIncomingE2E(fc, hintRID)
			},
		})
		m.mu.Lock()
		if m.closed || !m.cfg.Enabled || !m.cfg.LANDirect {
			m.mu.Unlock()
			if lanSrv != nil {
				_ = lanSrv.Close()
			}
		} else {
			m.lanSrv = lanSrv
			if lanErr != nil {
				m.lanErr = lanErr.Error()
			} else {
				m.lanErr = ""
			}
			m.mu.Unlock()
		}
	} else if !needLAN {
		m.mu.Lock()
		m.lanErr = ""
		m.mu.Unlock()
	}

	m.syncRelaySupervisor(cfg, snap)
}

func (m *consolePairingManager) disableAll() {
	m.mu.Lock()
	lan := m.lanSrv
	m.lanSrv = nil
	m.lanErr = ""
	active := make([]*relaye2e.Session, 0, len(m.sessions))
	for sess := range m.sessions {
		active = append(active, sess)
		delete(m.sessions, sess)
	}
	m.mu.Unlock()

	m.relaySup.Update(relaytunnel.E2EHostConfig{Enabled: false})
	if lan != nil {
		_ = lan.Close()
	}
	for _, sess := range active {
		_ = sess.Close()
	}
}

func (m *consolePairingManager) syncRelaySupervisor(cfg consolePairingConfig, snap relaye2e.CodeSnapshot) {
	if !cfg.Enabled || !cfg.RelayOn || cfg.RelayURL == "" || snap.Active == nil {
		m.relaySup.Update(relaytunnel.E2EHostConfig{Enabled: false})
		return
	}
	retired := make([]string, 0, len(snap.Retired))
	for _, r := range snap.Retired {
		retired = append(retired, r.RoutingID)
	}
	m.relaySup.Update(relaytunnel.E2EHostConfig{
		Enabled:           true,
		RelayURL:          cfg.RelayURL,
		RelayToken:        cfg.RelayToken,
		ActiveRoutingID:   snap.Active.RoutingID,
		RetiredRoutingIDs: retired,
	})
}

func (m *consolePairingManager) Rotate(ctx context.Context) (consolePairingStatus, error) {
	snap, err := m.store.Rotate(ctx)
	if err != nil {
		return consolePairingStatus{}, err
	}

	m.mu.Lock()
	m.snap = snap
	m.revokedClients = make(map[string]map[string]struct{})
	cfg := m.cfg
	active := make([]*relaye2e.Session, 0, len(m.sessions))
	for sess := range m.sessions {
		active = append(active, sess)
		delete(m.sessions, sess)
	}
	m.mu.Unlock()

	if m.srv != nil && m.srv.sessions != nil {
		_, _ = m.srv.sessions.RevokePairedDevices()
	}
	for _, sess := range active {
		_ = sess.CloseWithCode(relaye2e.CloseCodeCodeRotated, "pairing-rotated")
	}
	if cfg.Enabled {
		m.syncRelaySupervisor(cfg, snap)
	}
	return m.Status(), nil
}

func (m *consolePairingManager) ReconnectRelay() {
	if m == nil {
		return
	}
	m.relaySup.Reconnect()
}

func (m *consolePairingManager) terminateDevice(deviceID, clientKey string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	var activeRID string
	if m.snap.Active != nil {
		activeRID = m.snap.Active.RoutingID
	}
	if clientKey != "" && activeRID != "" {
		if m.revokedClients[activeRID] == nil {
			m.revokedClients[activeRID] = make(map[string]struct{})
		}
		m.revokedClients[activeRID][clientKey] = struct{}{}
	}
	var toClose []*relaye2e.Session
	for sess := range m.sessions {
		if deviceID != "" && sess.Conn().DeviceID() == deviceID {
			toClose = append(toClose, sess)
			delete(m.sessions, sess)
		}
	}
	m.mu.Unlock()

	if clientKey != "" && activeRID != "" && m.store != nil {
		_ = m.store.RevokeClients(context.Background(), activeRID, clientKey)
	}
	for _, sess := range toClose {
		_ = sess.CloseWithCode(relaye2e.CloseCodeDeviceRevoked, "device-revoked")
	}
}

func (m *consolePairingManager) terminateExceptDevice(keepDeviceID string, revokedClientKeys ...string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	var activeRID string
	if m.snap.Active != nil {
		activeRID = m.snap.Active.RoutingID
	}
	if activeRID != "" && len(revokedClientKeys) > 0 {
		if m.revokedClients[activeRID] == nil {
			m.revokedClients[activeRID] = make(map[string]struct{})
		}
		for _, k := range revokedClientKeys {
			if k = strings.TrimSpace(k); k != "" {
				m.revokedClients[activeRID][k] = struct{}{}
			}
		}
	}
	var toClose []*relaye2e.Session
	for sess := range m.sessions {
		devID := sess.Conn().DeviceID()
		if keepDeviceID == "" || devID != keepDeviceID {
			toClose = append(toClose, sess)
			delete(m.sessions, sess)
		}
	}
	m.mu.Unlock()

	if activeRID != "" && len(revokedClientKeys) > 0 && m.store != nil {
		_ = m.store.RevokeClients(context.Background(), activeRID, revokedClientKeys...)
	}
	for _, sess := range toClose {
		_ = sess.CloseWithCode(relaye2e.CloseCodeDeviceRevoked, "device-revoked")
	}
}

func (m *consolePairingManager) isClientRevoked(routingID, clientKey string) bool {
	if m == nil || routingID == "" || clientKey == "" {
		return false
	}
	m.mu.Lock()
	set := m.revokedClients[routingID]
	_, memRevoked := set[clientKey]
	m.mu.Unlock()
	if memRevoked {
		return true
	}
	if m.store != nil {
		return m.store.IsClientRevoked(context.Background(), routingID, clientKey)
	}
	return false
}

func (m *consolePairingManager) serveIncomingE2E(fc relaye2e.FrameConn, hintRID string) {
	m.mu.Lock()
	if m.closed || !m.cfg.Enabled {
		m.mu.Unlock()
		_ = fc.Close()
		return
	}
	snap := m.snap
	m.mu.Unlock()

	// Refresh snapshot from DB in case another path updated it.
	if fresh, err := m.store.Snapshot(context.Background()); err == nil && fresh.Active != nil {
		snap = fresh
	}

	conn, err := relaye2e.ServerHandshake(context.Background(), fc, hintRID, snap.Matcher())
	if err != nil {
		return
	}

	sess := relaye2e.NewServerSession(conn, m.srv.e2eeTunnelHandler())
	m.mu.Lock()
	if m.closed || !m.cfg.Enabled || (m.snap.Active != nil && m.snap.Active.RoutingID != conn.RoutingID()) {
		m.mu.Unlock()
		_ = sess.CloseWithCode(relaye2e.CloseCodeCodeRotated, "pairing-rotated")
		return
	}
	m.sessions[sess] = struct{}{}
	m.mu.Unlock()

	<-sess.Done()

	m.mu.Lock()
	delete(m.sessions, sess)
	m.mu.Unlock()
}

func (m *consolePairingManager) boundLANPort() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lanSrv == nil {
		return 0
	}
	return m.lanSrv.Port()
}

func (m *consolePairingManager) currentLANCandidates() relaye2e.LANCandidates {
	port := m.boundLANPort()
	if port <= 0 {
		return relaye2e.LANCandidates{Port: 0, Hosts: []string{}, Tailnet: []string{}}
	}
	discover := m.discoverLAN
	if discover == nil {
		discover = relaye2e.DiscoverLANCandidates
	}
	return discover(port)
}

func (m *consolePairingManager) Status() consolePairingStatus {
	if m == nil {
		return consolePairingStatus{
			State:        PairingStateDisabled,
			RelayState:   relaytunnel.StateDisabled,
			LANHosts:     []string{},
			TailnetHosts: []string{},
		}
	}
	m.mu.Lock()
	cfg := m.cfg
	snap := m.snap
	lanSrv := m.lanSrv
	lanErr := m.lanErr
	activeSessions := len(m.sessions)
	m.mu.Unlock()

	if !cfg.Enabled {
		return consolePairingStatus{
			Enabled:      false,
			State:        PairingStateDisabled,
			LANDirect:    cfg.LANDirect,
			LANPort:      cfg.LANPort,
			LANHosts:     []string{},
			TailnetHosts: []string{},
			RelayEnabled: cfg.RelayOn,
			RelayURL:     cfg.RelayURL,
			RelayState:   relaytunnel.StateDisabled,
		}
	}

	boundPort := 0
	if lanSrv != nil {
		boundPort = lanSrv.Port()
	}
	displayPort := boundPort
	if displayPort == 0 {
		displayPort = cfg.LANPort
	}

	cands := relaye2e.LANCandidates{Port: boundPort, Hosts: []string{}, Tailnet: []string{}}
	if boundPort > 0 {
		discover := m.discoverLAN
		if discover == nil {
			discover = relaye2e.DiscoverLANCandidates
		}
		cands = discover(boundPort)
	}
	if cands.Hosts == nil {
		cands.Hosts = []string{}
	}
	if cands.Tailnet == nil {
		cands.Tailnet = []string{}
	}

	relaySt := m.relaySup.Status()
	relayOn := cfg.RelayOn && cfg.RelayURL != ""
	relayState := relaySt.State
	if !relayOn {
		relayState = relaytunnel.StateDisabled
	}

	// Build pairing URI when we have an active connectCode and at least one Relay or LAN endpoint.
	pairingURI := ""
	if snap.Active != nil {
		var lanTargets []string
		if boundPort > 0 {
			portStr := strconv.Itoa(boundPort)
			// Prefer numeric IPv4 LAN/Tailnet addresses first in URI hints so phones without mDNS resolve immediately,
			// followed by .local mDNS hostnames.
			var mdnsTargets []string
			for _, h := range cands.Hosts {
				target := "ws://" + net.JoinHostPort(h, portStr)
				if strings.HasSuffix(h, ".local") {
					mdnsTargets = append(mdnsTargets, target)
				} else {
					lanTargets = append(lanTargets, target)
				}
			}
			for _, h := range cands.Tailnet {
				lanTargets = append(lanTargets, "ws://"+net.JoinHostPort(h, portStr))
			}
			lanTargets = append(lanTargets, mdnsTargets...)
			if len(lanTargets) == 0 && !relayOn {
				lanTargets = append(lanTargets, "ws://"+net.JoinHostPort("127.0.0.1", portStr))
			}
		}
		normRelay := ""
		if relayOn {
			normRelay, _ = relaytunnel.NormalizeRelayURL(cfg.RelayURL)
		}
		if normRelay != "" || len(lanTargets) > 0 {
			pairingURI, _ = relaye2e.BuildPairingURI(relaye2e.PairingTarget{
				RelayURL:    normRelay,
				LANTargets:  lanTargets,
				ConnectCode: snap.Active.Code,
			})
		}
	}

	errMsg := ""
	if lanErr != "" {
		errMsg = lanErr
	} else if relayOn && relaySt.Error != "" && relayState != relaytunnel.StateReplaced {
		errMsg = relaySt.Error
	}

	var state string
	switch {
	case relayState == relaytunnel.StateReplaced:
		state = PairingStateReplaced
	case relayOn && relayState == relaytunnel.StateConnected:
		state = PairingStateConnectedRelay
	case relayOn && relayState == relaytunnel.StateConnecting && boundPort == 0:
		state = PairingStateConnecting
	case boundPort > 0:
		state = PairingStateListeningLAN
	case relayOn && relayState == relaytunnel.StateConnecting:
		state = PairingStateConnecting
	default:
		state = PairingStateError
		if errMsg == "" {
			if cfg.RelayOn && cfg.RelayURL == "" {
				errMsg = "Relay server URL is required when LAN Direct is disabled"
			} else {
				errMsg = "Enable LAN Direct or configure a relay server URL"
			}
		}
	}

	return consolePairingStatus{
		Enabled:        true,
		State:          state,
		LANDirect:      cfg.LANDirect,
		LANPort:        displayPort,
		LANHosts:       cands.Hosts,
		TailnetHosts:   cands.Tailnet,
		RelayEnabled:   relayOn,
		RelayURL:       relaySt.RelayURL,
		RelayState:     relayState,
		ActiveSessions: activeSessions,
		PairingURI:     pairingURI,
		Error:          errMsg,
	}
}

// ---------- Server integration ----------

func (s *server) pairingConfigFromReader(r interface {
	GetBool(string) bool
	GetInt(string) int
	GetString(string) string
}) consolePairingConfig {
	if s == nil || r == nil {
		return consolePairingConfig{
			LANDirect: true,
			LANPort:   configdefaults.DefaultConsolePairingLANPort,
		}
	}
	port := r.GetInt("console.pairing.lan_port")
	if port < 0 || port > 65535 {
		port = configdefaults.DefaultConsolePairingLANPort
	}
	return consolePairingConfig{
		Enabled:    r.GetBool("console.pairing.enabled"),
		LANDirect:  r.GetBool("console.pairing.lan_direct"),
		LANPort:    port,
		RelayOn:    r.GetBool("server.relay.enabled"),
		RelayURL:   strings.TrimSpace(r.GetString("server.relay.url")),
		RelayToken: strings.TrimSpace(r.GetString("server.relay.token")),
	}
}

func (s *server) ensurePairingManager() *consolePairingManager {
	if s == nil {
		return nil
	}
	if s.pairing == nil {
		s.pairing = newConsolePairingManager(s)
	}
	return s.pairing
}

func (s *server) startPairing(ctx context.Context) {
	if s == nil {
		return
	}
	pm := s.ensurePairingManager()
	s.syncPairing(s.currentRuntimeConfigReader())
	s.endpointWorkersWG.Add(1)
	go func() {
		defer s.endpointWorkersWG.Done()
		<-ctx.Done()
		pm.Close()
	}()
}

func (s *server) syncPairing(r interface {
	GetBool(string) bool
	GetInt(string) int
	GetString(string) string
}) {
	if s == nil || r == nil {
		return
	}
	cfg := s.pairingConfigFromReader(r)
	if !cfg.Enabled && s.pairing == nil {
		return
	}
	s.ensurePairingManager().Update(cfg)
}

func (s *server) syncPairingFromSavedConfig() {
	if s == nil || strings.TrimSpace(s.cfg.configPath) == "" {
		return
	}
	reader, err := loadConsoleRuntimeConfig(s.cfg.configPath, s.cfg.runtimeOverrides)
	if err != nil {
		s.logger().Warn("console_pairing_sync_after_save_failed", "error", err.Error())
		return
	}
	s.syncPairing(reader)
}

func (s *server) pairingStatusFromConfigView(view configsettings.ViewPayload) consolePairingStatus {
	enabled, _ := view.Values["console.pairing.enabled"].(bool)
	lanDirect := true
	if v, ok := view.Values["console.pairing.lan_direct"].(bool); ok {
		lanDirect = v
	}
	lanPort := configdefaults.DefaultConsolePairingLANPort
	switch v := view.Values["console.pairing.lan_port"].(type) {
	case int:
		lanPort = v
	case int64:
		lanPort = int(v)
	case float64:
		lanPort = int(v)
	}
	relayOn, _ := view.Values["server.relay.enabled"].(bool)
	relayURL, _ := view.Values["server.relay.url"].(string)

	if enabled && s != nil && s.pairing == nil {
		// Apply immediately even in test servers that didn't run serve().
		s.syncPairingFromSavedConfig()
	}
	if s != nil && s.pairing != nil {
		st := s.pairing.Status()
		if st.Enabled == enabled {
			return st
		}
	}
	if !enabled {
		return consolePairingStatus{
			Enabled:      false,
			State:        PairingStateDisabled,
			LANDirect:    lanDirect,
			LANPort:      lanPort,
			LANHosts:     []string{},
			TailnetHosts: []string{},
			RelayEnabled: relayOn && strings.TrimSpace(relayURL) != "",
			RelayURL:     strings.TrimSpace(relayURL),
			RelayState:   relaytunnel.StateDisabled,
		}
	}
	return consolePairingStatus{
		Enabled:      true,
		State:        PairingStateConnecting,
		LANDirect:    lanDirect,
		LANPort:      lanPort,
		LANHosts:     []string{},
		TailnetHosts: []string{},
		RelayEnabled: relayOn && strings.TrimSpace(relayURL) != "",
		RelayURL:     strings.TrimSpace(relayURL),
		RelayState:   relaytunnel.StateConnecting,
	}
}

func (s *server) pairingStatusForRequest(r *http.Request, view configsettings.ViewPayload) consolePairingStatus {
	st := s.pairingStatusFromConfigView(view)
	if isLegacyRuntimeRequest(r) {
		st.PairingURI = ""
	}
	return st
}

func (s *server) pairingDevicesManaged() bool {
	if s == nil {
		return false
	}
	if s.pairing != nil && s.pairing.Status().Enabled {
		return true
	}
	if s.sessions != nil && s.sessions.HasPairedDevices() {
		return true
	}
	return false
}

func (s *server) terminatePairingSessionsForDevice(deviceID, clientKey string) {
	if s == nil || s.pairing == nil {
		return
	}
	s.pairing.terminateDevice(deviceID, clientKey)
}

func (s *server) terminatePairingSessionsExceptDevice(keepDeviceID string, revokedClientKeys ...string) {
	if s == nil || s.pairing == nil {
		return
	}
	s.pairing.terminateExceptDevice(keepDeviceID, revokedClientKeys...)
}

func (s *server) requestDeviceID(r *http.Request) string {
	if s == nil || s.sessions == nil || r == nil {
		return ""
	}
	if token, ok := bearerToken(r); ok {
		return s.sessions.DeviceOf(token)
	}
	if e2eConn := relaye2e.ConnFromContext(r.Context()); e2eConn != nil {
		devID := strings.TrimSpace(e2eConn.DeviceID())
		if devID != "" {
			if _, active := s.sessions.ActiveDeviceSession(devID); active {
				return devID
			}
		}
	}
	return ""
}

func (s *server) authorizeE2ERequest(r *http.Request, e2eConn *relaye2e.Conn) (time.Time, string, bool) {
	if s == nil || s.sessions == nil || r == nil || e2eConn == nil {
		return time.Time{}, "", false
	}
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
		token, ok := bearerToken(r)
		if !ok {
			return time.Time{}, "", false
		}
		expiresAt, devID, valid := s.sessions.ValidateDeviceSession(token)
		if !valid {
			return time.Time{}, "", false
		}
		if bound := e2eConn.DeviceID(); bound != "" && bound != devID {
			return time.Time{}, "", false
		}
		e2eConn.BindDeviceID(devID)
		return expiresAt, devID, true
	}

	if r.Method == http.MethodGet && r.URL != nil && s.streamTickets != nil {
		apiPrefix := joinBasePath(s.cfg.basePath, "/api")
		if r.URL.Path == apiPrefix+"/stream/ws" || r.URL.Path == apiPrefix+"/notifications/ws" {
			if ticket := strings.TrimSpace(r.URL.Query().Get("ticket")); ticket != "" {
				if ticketDev := s.streamTickets.DeviceOf(ticket); ticketDev != "" {
					if bound := e2eConn.DeviceID(); bound == "" || bound == ticketDev {
						e2eConn.BindDeviceID(ticketDev)
					}
				}
			}
		}
	}

	devID := strings.TrimSpace(e2eConn.DeviceID())
	if devID == "" {
		return time.Time{}, "", false
	}
	expiresAt, active := s.sessions.ActiveDeviceSession(devID)
	if !active {
		return time.Time{}, "", false
	}
	return expiresAt, devID, true
}

// e2eeTunnelHandler wraps the Console HTTP handler for requests arriving inside an encrypted
// morph-relay-e2e/v1 session. The E2EE handshake grants transport encryption only: only a closed
// bootstrap allowlist (/health, /__morph_lan__, /api/auth/config, /api/auth/login, /api/auth/e2e-session)
// is reachable prior to device session exchange; every other request fails closed unless bound to
// a currently valid console_devices session.
func (s *server) e2eeTunnelHandler() http.Handler {
	base := s.handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e2eConn := relaye2e.ConnFromContext(r.Context())
		if e2eConn == nil {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		if r.URL == nil {
			writeError(w, http.StatusBadRequest, "bad request")
			return
		}

		apiPrefix := joinBasePath(s.cfg.basePath, "/api")
		runtimePrefix := joinBasePath(s.cfg.basePath, consoleRuntimeAPIPath)
		lanPathWithBase := joinBasePath(s.cfg.basePath, relaye2e.LANDiscoveryPath)
		healthPathWithBase := joinBasePath(s.cfg.basePath, "/health")

		reqPath := r.URL.Path
		if reqPath == relaye2e.LANDiscoveryPath || reqPath == lanPathWithBase {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			cands := relaye2e.LANCandidates{Port: 0, Hosts: []string{}, Tailnet: []string{}}
			if s.pairing != nil {
				cands = s.pairing.currentLANCandidates()
			}
			writeJSON(w, http.StatusOK, cands)
			return
		}

		// Never expose legacy /runtime over the E2EE Console tunnel.
		if reqPath == consoleRuntimeAPIPath || strings.HasPrefix(reqPath, consoleRuntimeAPIPath+"/") ||
			reqPath == runtimePrefix || strings.HasPrefix(reqPath, runtimePrefix+"/") {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}

		// Normalize /api/... and /health when Console is configured with a non-root console.base_path.
		if s.cfg.basePath != "" && s.cfg.basePath != "/" {
			var rewritten string
			switch {
			case reqPath == healthPathWithBase:
				rewritten = "/health"
			case reqPath == "/api" || strings.HasPrefix(reqPath, "/api/"):
				rewritten = joinBasePath(s.cfg.basePath, reqPath)
			}
			if rewritten != "" {
				clone := r.Clone(r.Context())
				urlCopy := *r.URL
				urlCopy.Path = rewritten
				urlCopy.RawPath = ""
				clone.URL = &urlCopy
				r = clone
				reqPath = rewritten
			}
		}

		isBootstrap := (r.Method == http.MethodGet && reqPath == "/health") ||
			(r.Method == http.MethodGet && reqPath == apiPrefix+"/auth/config") ||
			(r.Method == http.MethodPost && reqPath == apiPrefix+"/auth/login") ||
			(r.Method == http.MethodPost && reqPath == apiPrefix+"/auth/e2e-session")

		if !isBootstrap {
			expiresAt, _, ok := s.authorizeE2ERequest(r, e2eConn)
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			r.Header.Set("X-Console-Token-Expires-At", expiresAt.Format(time.RFC3339))
		}
		base.ServeHTTP(w, r)
	})
}

func (s *server) handleAuthE2ESession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	e2eConn := relaye2e.ConnFromContext(r.Context())
	if e2eConn == nil {
		writeError(w, http.StatusForbidden, "e2e session exchange is only available inside an E2EE tunnel")
		return
	}
	s.serveE2EDeviceLogin(w, r, e2eConn)
}

func (s *server) serveE2EDeviceLogin(w http.ResponseWriter, r *http.Request, e2eConn *relaye2e.Conn) {
	var req loginRequest
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
	dev := loginDevice(r, req.Device)
	if dev.clientKey() == "" {
		writeError(w, http.StatusBadRequest, "device id is required for paired session")
		return
	}
	if s.pairing != nil && s.pairing.isClientRevoked(e2eConn.RoutingID(), dev.clientKey()) {
		writeError(w, http.StatusForbidden, "device pairing was revoked; rotate or re-scan pairing QR code")
		return
	}
	token, deviceID, expiresAt, err := s.sessions.CreatePairedFor(s.cfg.sessionTTL, dev)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create paired session")
		return
	}
	e2eConn.BindDeviceID(deviceID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"access_token": token,
		"device_id":    deviceID,
		"token_type":   "Bearer",
		"expires_at":   expiresAt.Format("2006-01-02T15:04:05Z07:00"),
	})
}

func (s *server) handleConsolePairingStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if isLegacyRuntimeRequest(r) {
		http.NotFound(w, r)
		return
	}
	if s != nil && s.pairing != nil {
		writeJSON(w, http.StatusOK, s.pairing.Status())
		return
	}
	configPath, err := resolveConsoleConfigPath()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	snapshot, err := configrevision.Read(configPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	configView, err := configsettings.View(snapshot.Data, configsettings.ConsoleFields())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	configsettings.ApplyRuntimeOverrides(&configView, s.cfg.runtimeOverrides)
	writeJSON(w, http.StatusOK, s.pairingStatusForRequest(r, configView))
}

func (s *server) handleConsolePairingRotate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if isLegacyRuntimeRequest(r) {
		http.NotFound(w, r)
		return
	}
	pm := s.ensurePairingManager()
	st, err := pm.Rotate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to rotate pairing code")
		return
	}
	s.logger().Info("console_pairing_code_rotated")
	writeJSON(w, http.StatusOK, st)
}

func (s *server) handleConsolePairingReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if isLegacyRuntimeRequest(r) {
		http.NotFound(w, r)
		return
	}
	if s.pairing != nil {
		s.pairing.ReconnectRelay()
	}
	if s.relayTunnel != nil {
		s.relayTunnel.Reconnect()
	}
	var relaySt relaytunnel.Status
	if s.relayTunnel != nil {
		relaySt = s.relayTunnel.Status()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"pairing_status": s.ensurePairingManager().Status(),
		"relay_status":   relaySt,
	})
}
