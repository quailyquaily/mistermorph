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
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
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

// InterfaceInfo abstracts a network interface and its IPv4/IPv6 CIDR prefixes for pure unit testing.
type InterfaceInfo struct {
	Name  string
	Flags net.Flags
	Addrs []netip.Prefix
}

var (
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	rfc1918_10  = netip.MustParsePrefix("10.0.0.0/8")
	rfc1918_172 = netip.MustParsePrefix("172.16.0.0/12")
	rfc1918_192 = netip.MustParsePrefix("192.168.0.0/16")
	linkLocalV4 = netip.MustParsePrefix("169.254.0.0/16")
)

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
		prefixes := make([]netip.Prefix, 0, len(addrs))
		for _, a := range addrs {
			switch v := a.(type) {
			case *net.IPNet:
				if ip, ok := netip.AddrFromSlice(v.IP); ok {
					ip = ip.Unmap()
					ones, _ := v.Mask.Size()
					if p, err := ip.Prefix(ones); err == nil {
						prefixes = append(prefixes, p)
					}
				}
			case *net.IPAddr:
				if ip, ok := netip.AddrFromSlice(v.IP); ok {
					ip = ip.Unmap()
					bits := 32
					if ip.Is6() {
						bits = 128
					}
					if p, err := ip.Prefix(bits); err == nil {
						prefixes = append(prefixes, p)
					}
				}
			}
		}
		infos = append(infos, InterfaceInfo{
			Name:  iface.Name,
			Flags: iface.Flags,
			Addrs: prefixes,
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

		for _, pfx := range iface.Addrs {
			ip := pfx.Addr().Unmap()
			if !ip.Is4() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || linkLocalV4.Contains(ip) {
				continue
			}
			ipStr := ip.String()
			ones := pfx.Bits()

			// Tailscale / CGNAT 100.64.0.0/10 (excluding explicit fake-IP proxy TUNs like clash/mihomo,
			// and /28../32 generic tun/utun proxy TUNs unless named mesh like tailscale).
			if cgnatPrefix.Contains(ip) {
				if proxy {
					continue
				}
				if tunLike && !mesh && ones >= 28 && ones <= 31 {
					// Point-to-point /30 proxy fake-IP TUNs (note: Tailscale on macOS utun uses /32 for 100.x.y.z!).
					continue
				}
				addTailnet(ipStr)
				continue
			}

			if isRFC1918(ip) {
				if proxy {
					continue
				}
				if mesh {
					addTailnet(ipStr)
					continue
				}
				if tunLike {
					// RFC1918 on wireguard/tun/utun with CIDR prefix 1..24 goes to tailnet (excludes /28../32 proxy TUNs).
					if ones >= 1 && ones <= 24 {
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

func isRFC1918(ip netip.Addr) bool {
	return rfc1918_10.Contains(ip) || rfc1918_172.Contains(ip) || rfc1918_192.Contains(ip)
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
		ws, upErr := upgrader.Upgrade(w, r, nil)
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
		go func() {
			defer s.activeConns.Add(-1)
			defer func() { _ = fc.Close() }()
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
