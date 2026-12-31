package relaye2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quailyquaily/mistermorph/internal/websocket"
)

const (
	DefaultLANPort     = 23019
	LANEndpointPath    = "/__morph_e2e__"
	LANDiscoveryPath   = "/__morph_lan__"
	LANMaxConcurrent   = 16
	LANPingInterval    = 20 * time.Second
	LANReadHeaderLimit = 10 * time.Second
)

// LANCandidates is the JSON payload returned by authenticated in-tunnel GET /__morph_lan__.
type LANCandidates struct {
	Port    int      `json:"port"`
	Hosts   []string `json:"hosts"`
	Tailnet []string `json:"tailnet"`
}

// InterfaceAddr holds an interface's host IP address and subnet prefix length separately,
// preserving the exact host address without ever masking host bits.
type InterfaceAddr struct {
	Addr netip.Addr
	Bits int
}

// InterfaceInfo abstracts a network interface and its unmasked host addresses + prefix lengths for unit testing.
type InterfaceInfo struct {
	Name  string
	Flags net.Flags
	Addrs []InterfaceAddr
}

var (
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	rfc1918_10  = netip.MustParsePrefix("10.0.0.0/8")
	rfc1918_172 = netip.MustParsePrefix("172.16.0.0/12")
	rfc1918_192 = netip.MustParsePrefix("192.168.0.0/16")
	linkLocalV4 = netip.MustParsePrefix("169.254.0.0/16")
)

// InterfaceAddrsFromNet converts stdlib net.Interface.Addrs() entries (*net.IPNet, *net.IPAddr)
// into InterfaceAddr values, preserving the exact unmasked host IP alongside its prefix bit length.
func InterfaceAddrsFromNet(addrs []net.Addr) []InterfaceAddr {
	out := make([]InterfaceAddr, 0, len(addrs))
	for _, a := range addrs {
		switch v := a.(type) {
		case *net.IPNet:
			if v == nil || len(v.IP) == 0 {
				continue
			}
			if ip4 := v.IP.To4(); ip4 != nil {
				var b4 [4]byte
				copy(b4[:], ip4)
				addr := netip.AddrFrom4(b4)
				ones, maskBits := v.Mask.Size()
				switch {
				case maskBits == 32:
				case maskBits == 128 && ones >= 96:
					ones -= 96
				default:
					ones = -1
				}
				out = append(out, InterfaceAddr{Addr: addr, Bits: ones})
				continue
			}
			if ip, ok := netip.AddrFromSlice(v.IP); ok {
				ip = ip.Unmap()
				ones, maskBits := v.Mask.Size()
				if maskBits == 0 && len(v.Mask) > 0 {
					ones = -1
				}
				out = append(out, InterfaceAddr{Addr: ip, Bits: ones})
			}
		case *net.IPAddr:
			if v == nil || len(v.IP) == 0 {
				continue
			}
			if ip4 := v.IP.To4(); ip4 != nil {
				var b4 [4]byte
				copy(b4[:], ip4)
				out = append(out, InterfaceAddr{Addr: netip.AddrFrom4(b4), Bits: 32})
				continue
			}
			if ip, ok := netip.AddrFromSlice(v.IP); ok {
				ip = ip.Unmap()
				bits := 128
				if ip.Is4() {
					bits = 32
				}
				out = append(out, InterfaceAddr{Addr: ip, Bits: bits})
			}
		}
	}
	return out
}

// DiscoverLANCandidates enumerates host network interfaces and filters physical LAN + Tailnet candidates.
func DiscoverLANCandidates(port int) LANCandidates {
	if port <= 0 {
		return LANCandidates{Port: 0, Hosts: []string{}, Tailnet: []string{}}
	}
	hostname, _ := os.Hostname()
	rawIfaces, err := net.Interfaces()
	if err != nil {
		return FilterLANCandidates(port, hostname, nil)
	}
	infos := make([]InterfaceInfo, 0, len(rawIfaces))
	for _, iface := range rawIfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		infos = append(infos, InterfaceInfo{
			Name:  iface.Name,
			Flags: iface.Flags,
			Addrs: InterfaceAddrsFromNet(addrs),
		})
	}
	return FilterLANCandidates(port, hostname, infos)
}

// FilterLANCandidates applies the physical RFC1918 vs virtual/container/proxy/mesh NIC rules.
func FilterLANCandidates(port int, hostname string, ifaces []InterfaceInfo) LANCandidates {
	if port <= 0 {
		return LANCandidates{Port: 0, Hosts: []string{}, Tailnet: []string{}}
	}
	hosts := make([]string, 0, 4)
	seenHosts := make(map[string]struct{})
	addHost := func(h string) {
		if h == "" {
			return
		}
		if _, exists := seenHosts[h]; exists {
			return
		}
		seenHosts[h] = struct{}{}
		hosts = append(hosts, h)
	}

	tailnet := make([]string, 0, 2)
	seenTailnet := make(map[string]struct{})
	addTailnet := func(h string) {
		if h == "" {
			return
		}
		if _, exists := seenTailnet[h]; exists {
			return
		}
		seenTailnet[h] = struct{}{}
		tailnet = append(tailnet, h)
	}

	if mdns := normalizeMDNSHost(hostname); mdns != "" {
		addHost(mdns)
	}

	var physicalRFC1918 []string
	var virtualRFC1918 []string

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		if iface.Flags&net.FlagLoopback != 0 || isLoopbackName(iface.Name) {
			continue
		}
		nameLower := strings.ToLower(strings.TrimSpace(iface.Name))
		proxy := isProxyAdapterName(nameLower)
		mesh := isNamedMeshAdapter(nameLower)
		tunLike := isWireGuardOrTunAdapter(nameLower)
		virtual := isVirtualOrSpecialAdapter(nameLower)

		for _, item := range iface.Addrs {
			ip := item.Addr.Unmap()
			if !ip.Is4() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || linkLocalV4.Contains(ip) {
				continue
			}
			ipStr := ip.String()
			ones := item.Bits

			// Tailscale / CGNAT 100.64.0.0/10 (excluding explicit fake-IP proxy TUNs like clash/mihomo,
			// invalid/catch-all masks < /10, and /28../31 point-to-point proxy TUNs unless named mesh;
			// Tailscale on macOS utun uses /32 for 100.x.y.z).
			if cgnatPrefix.Contains(ip) {
				if proxy || ones < 10 || ones > 32 {
					continue
				}
				if tunLike && !mesh && ones >= 28 && ones <= 31 {
					continue
				}
				addTailnet(ipStr)
				continue
			}

			if minBits := rfc1918MinBits(ip); minBits > 0 {
				if proxy || ones < minBits || ones > 32 {
					continue
				}
				if mesh {
					addTailnet(ipStr)
					continue
				}
				if tunLike {
					// RFC1918 on wireguard/tun/utun with valid subnet CIDR minBits..27 goes to tailnet
					// (excludes < minBits full-route TUNs and /28../32 point-to-point proxy TUNs).
					if ones <= 27 {
						addTailnet(ipStr)
					}
					continue
				}
				if virtual {
					virtualRFC1918 = append(virtualRFC1918, ipStr)
				} else {
					physicalRFC1918 = append(physicalRFC1918, ipStr)
				}
			}
		}
	}

	if len(physicalRFC1918) > 0 {
		for _, ip := range physicalRFC1918 {
			addHost(ip)
		}
	} else {
		for _, ip := range virtualRFC1918 {
			if _, inTailnet := seenTailnet[ip]; !inTailnet {
				addHost(ip)
			}
		}
	}

	return LANCandidates{
		Port:    port,
		Hosts:   hosts,
		Tailnet: tailnet,
	}
}

func rfc1918MinBits(ip netip.Addr) int {
	switch {
	case rfc1918_10.Contains(ip):
		return 8
	case rfc1918_172.Contains(ip):
		return 12
	case rfc1918_192.Contains(ip):
		return 16
	default:
		return 0
	}
}

func isLoopbackName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "lo" || n == "lo0" || strings.Contains(n, "loopback")
}

func isProxyAdapterName(n string) bool {
	return strings.Contains(n, "clash") || strings.Contains(n, "mihomo")
}

func isNamedMeshAdapter(n string) bool {
	return strings.Contains(n, "tailscale") ||
		strings.Contains(n, "zerotier") ||
		strings.HasPrefix(n, "zt") ||
		strings.Contains(n, "easytier") ||
		strings.Contains(n, "netbird") ||
		strings.Contains(n, "nebula")
}

func isWireGuardOrTunAdapter(n string) bool {
	return strings.Contains(n, "wireguard") ||
		strings.HasPrefix(n, "wg") ||
		strings.HasPrefix(n, "utun") ||
		strings.HasPrefix(n, "tun") ||
		n == "tun" || n == "utun"
}

func isVirtualOrSpecialAdapter(n string) bool {
	if isLoopbackName(n) || isProxyAdapterName(n) || isNamedMeshAdapter(n) || isWireGuardOrTunAdapter(n) {
		return true
	}
	for _, pat := range []string{
		"docker",
		"br-",
		"veth",
		"virbr",
		"wsl",
		"vethernet",
		"hyper-v",
		"vmware",
		"vmnet",
		"vboxnet",
		"tap",
	} {
		if strings.Contains(n, pat) {
			return true
		}
	}
	return false
}

func normalizeMDNSHost(raw string) string {
	h := strings.ToLower(strings.TrimSpace(raw))
	if h == "" || h == "localhost" {
		return ""
	}
	h = strings.TrimSuffix(h, ".")
	h = strings.TrimSuffix(h, ".local")
	if idx := strings.IndexByte(h, '.'); idx > 0 {
		h = h[:idx]
	}
	if h == "" || h == "localhost" {
		return ""
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return ""
		}
	}
	if h[0] == '-' || h[len(h)-1] == '-' {
		return ""
	}
	return h + ".local"
}

// LANServer runs the dedicated E2EE-only 0.0.0.0:<lan_port> listener.
// Every non-/__morph_e2e__ path is rejected with 403, and every non-WebSocket request to /__morph_e2e__
// is rejected with 426 Upgrade Required.
type LANServer struct {
	ln          net.Listener
	httpSrv     *http.Server
	port        int
	maxConns    int32
	activeConns atomic.Int32
	pingEvery   time.Duration

	mu     sync.Mutex
	closed bool
	conns  map[*WSFrameConn]struct{}
}

// LANServerOptions configures a dedicated E2EE LAN listener.
type LANServerOptions struct {
	BindHost      string
	PreferredPort int
	MaxConns      int
	PingInterval  time.Duration
	OnConn        func(fc *WSFrameConn, hintRID string)
}

// StartLANServer binds 0.0.0.0:<PreferredPort> (falling back to :0 if PreferredPort is busy) and starts serving.
func StartLANServer(opts LANServerOptions) (*LANServer, error) {
	host := strings.TrimSpace(opts.BindHost)
	if host == "" {
		host = "0.0.0.0"
	}
	port := opts.PreferredPort
	if port < 0 || port > 65535 {
		port = DefaultLANPort
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, port))
	if err != nil && port != 0 {
		ln, err = net.Listen("tcp", fmt.Sprintf("%s:0", host))
	}
	if err != nil {
		return nil, err
	}

	maxConns := opts.MaxConns
	if maxConns <= 0 {
		maxConns = LANMaxConcurrent
	}
	pingEvery := opts.PingInterval
	if pingEvery <= 0 {
		pingEvery = LANPingInterval
	}

	tcpAddr, _ := ln.Addr().(*net.TCPAddr)
	boundPort := 0
	if tcpAddr != nil {
		boundPort = tcpAddr.Port
	}

	s := &LANServer{
		ln:        ln,
		port:      boundPort,
		maxConns:  int32(maxConns),
		pingEvery: pingEvery,
		conns:     make(map[*WSFrameConn]struct{}),
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL == nil || r.URL.Path != LANEndpointPath {
			writeLANJSONError(w, http.StatusForbidden, "forbidden")
			return
		}
		if r.Method != http.MethodGet || !websocket.IsWebSocketUpgrade(r) {
			w.Header().Set("Upgrade", "websocket")
			w.Header().Set("Connection", "Upgrade")
			writeLANJSONError(w, http.StatusUpgradeRequired, "websocket upgrade required")
			return
		}
		cur := s.activeConns.Add(1)
		if cur > s.maxConns {
			s.activeConns.Add(-1)
			writeLANJSONError(w, http.StatusServiceUnavailable, "too many concurrent connections")
			return
		}
		ws, upErr := upgrader.Upgrade(w, r)
		if upErr != nil {
			s.activeConns.Add(-1)
			return
		}
		hintRID := strings.TrimSpace(r.URL.Query().Get("rid"))
		if !ValidRoutingID(hintRID) {
			hintRID = ""
		}
		fc := NewWSFrameConn(ws, WSOptions{
			PingInterval: s.pingEvery,
			PongWait:     s.pingEvery * 3,
		})
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			s.activeConns.Add(-1)
			_ = fc.Close()
			return
		}
		s.conns[fc] = struct{}{}
		s.mu.Unlock()
		go func() {
			defer s.activeConns.Add(-1)
			defer func() {
				s.mu.Lock()
				delete(s.conns, fc)
				s.mu.Unlock()
				_ = fc.Close()
			}()
			if opts.OnConn != nil {
				opts.OnConn(fc, hintRID)
			}
		}()
	})

	s.httpSrv = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: LANReadHeaderLimit,
	}

	go func() {
		_ = s.httpSrv.Serve(ln)
	}()

	return s, nil
}

func (s *LANServer) Port() int {
	if s == nil {
		return 0
	}
	return s.port
}

func (s *LANServer) Addr() string {
	if s == nil || s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

func (s *LANServer) Close() error {
	if s == nil {
		return nil
	}
	_ = s.ln.Close()
	s.mu.Lock()
	s.closed = true
	openConns := make([]*WSFrameConn, 0, len(s.conns))
	for fc := range s.conns {
		openConns = append(openConns, fc)
		delete(s.conns, fc)
	}
	s.mu.Unlock()
	for _, fc := range openConns {
		_ = fc.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := s.httpSrv.Shutdown(ctx)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func writeLANJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
