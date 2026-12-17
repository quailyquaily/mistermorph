package plugins

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	pluginHTTPTimeout  = 60 * time.Second
	pluginMaxRedirects = 10
)

var (
	prefixThisNet    = netip.MustParsePrefix("0.0.0.0/8")
	prefixCGNAT      = netip.MustParsePrefix("100.64.0.0/10")
	prefixIETFProto  = netip.MustParsePrefix("192.0.0.0/24")
	prefixBenchmark  = netip.MustParsePrefix("198.18.0.0/15")
	prefixReservedV4 = netip.MustParsePrefix("240.0.0.0/4")
	prefixNAT64      = netip.MustParsePrefix("64:ff9b::/96")
)

// ssrfError marks a network refusal caused by SSRF policy so callers never fall back to another transport.
type ssrfError struct {
	msg string
}

func (e *ssrfError) Error() string { return e.msg }

func isSSRFError(err error) bool {
	var target *ssrfError
	return errors.As(err, &target)
}

func isBlockedSSRFIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() {
		return true
	}
	if ip.Is4() {
		if prefixThisNet.Contains(ip) ||
			prefixCGNAT.Contains(ip) ||
			prefixIETFProto.Contains(ip) ||
			prefixBenchmark.Contains(ip) ||
			prefixReservedV4.Contains(ip) {
			return true
		}
		return false
	}
	if prefixNAT64.Contains(ip) {
		b := ip.As16()
		embedded := netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
		return isBlockedSSRFIP(embedded)
	}
	return false
}

func isLocalhostName(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

// validateSSRFURL checks scheme and host syntax (including literal IPs) for untrusted chat fetches.
func validateSSRFURL(u *url.URL) error {
	if u == nil {
		return &ssrfError{msg: "invalid URL"}
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return &ssrfError{msg: "only https:// URLs are allowed"}
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return &ssrfError{msg: "URL has no host"}
	}
	if isLocalhostName(host) {
		return &ssrfError{msg: fmt.Sprintf("blocked private/internal host %q", host)}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if isBlockedSSRFIP(ip) {
			return &ssrfError{msg: fmt.Sprintf("blocked private/internal IP %s", ip)}
		}
	}
	return nil
}

// lookupNetIP is a test seam for DNS resolution inside the SSRF dialer.
var lookupNetIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, network, host)
}

// ssrfRawDialContext dials an already-validated IP:port (tests may replace it to route a public IP to a local test server).
var ssrfRawDialContext = func(dialer *net.Dialer, ctx context.Context, network, addr string) (net.Conn, error) {
	return dialer.DialContext(ctx, network, addr)
}

// resolveSSRFHost validates a hostname or literal IP and resolves hostnames via lookupNetIP,
// rejecting any private, loopback, link-local, CGNAT, or otherwise blocked target.
func resolveSSRFHost(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, &ssrfError{msg: "URL has no host"}
	}
	if isLocalhostName(host) {
		return nil, &ssrfError{msg: fmt.Sprintf("blocked private/internal host %q", host)}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if isBlockedSSRFIP(ip) {
			return nil, &ssrfError{msg: fmt.Sprintf("blocked private/internal IP %s", ip)}
		}
		return []netip.Addr{ip}, nil
	}
	resolved, err := lookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(resolved) == 0 {
		return nil, fmt.Errorf("no IP addresses found for %s", host)
	}
	for _, ip := range resolved {
		if isBlockedSSRFIP(ip) {
			return nil, &ssrfError{msg: fmt.Sprintf("blocked private/internal IP %s for host %q", ip, host)}
		}
	}
	return resolved, nil
}

// validateSSRFTarget checks scheme, host syntax, and DNS resolution for untrusted chat fetches.
func validateSSRFTarget(ctx context.Context, rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return &ssrfError{msg: fmt.Sprintf("invalid URL %q", rawURL)}
	}
	if err := validateSSRFURL(u); err != nil {
		return err
	}
	_, err = resolveSSRFHost(ctx, u.Hostname())
	return err
}

// pluginHTTPClient builds the HTTP client for fetching plugin URLs (tests may override).
var pluginHTTPClient = newPluginHTTPClient

func newPluginHTTPClient(fromPerson bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	if fromPerson {
		return &http.Client{
			Timeout: pluginHTTPTimeout,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           dialer.DialContext,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          16,
				IdleConnTimeout:       30 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= pluginMaxRedirects {
					return errors.New("too many redirects")
				}
				if req.URL == nil || (!strings.EqualFold(req.URL.Scheme, "http") && !strings.EqualFold(req.URL.Scheme, "https")) {
					return errors.New("redirect to unsupported URL scheme")
				}
				return nil
			},
		}
	}

	return &http.Client{
		Timeout: pluginHTTPTimeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           ssrfDialContext(dialer),
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          16,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= pluginMaxRedirects {
				return errors.New("too many redirects")
			}
			return validateSSRFURL(req.URL)
		},
	}
}

func ssrfDialContext(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := resolveSSRFHost(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, ip := range ips {
			conn, err := ssrfRawDialContext(dialer, ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("failed to connect to %s", host)
	}
}

// ssrfConnectProxy is an ephemeral local HTTPS CONNECT proxy that enforces ssrfDialContext
// on every TCP connection and redirect hop made by git clone for chat-sourced installs.
type ssrfConnectProxy struct {
	ln       net.Listener
	srv      *http.Server
	auth     string
	proxyURL string
	dial     func(ctx context.Context, network, addr string) (net.Conn, error)

	mu         sync.Mutex
	blockedErr error
	conns      map[net.Conn]struct{}
	closed     bool
	wg         sync.WaitGroup
}

func startSSRFConnectProxy(dial func(ctx context.Context, network, addr string) (net.Conn, error)) (*ssrfConnectProxy, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	user := "morph"
	pass := hex.EncodeToString(raw[:])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	if dial == nil {
		dial = ssrfDialContext(&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		})
	}
	p := &ssrfConnectProxy{
		ln:       ln,
		auth:     "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass)),
		proxyURL: fmt.Sprintf("http://%s:%s@%s", user, pass, ln.Addr().String()),
		dial:     dial,
		conns:    make(map[net.Conn]struct{}),
	}
	p.srv = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 15 * time.Second,
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		_ = p.srv.Serve(ln)
	}()
	return p, nil
}

func (p *ssrfConnectProxy) recordBlocked(err error) {
	if err == nil {
		return
	}
	p.mu.Lock()
	if p.blockedErr == nil {
		p.blockedErr = err
	}
	p.mu.Unlock()
}

func (p *ssrfConnectProxy) ssrfErr() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.blockedErr
}

func (p *ssrfConnectProxy) trackTunnel(upstream, client net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.conns[upstream] = struct{}{}
	p.conns[client] = struct{}{}
	p.wg.Add(1)
	return true
}

func (p *ssrfConnectProxy) untrackConn(c net.Conn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
}

func (p *ssrfConnectProxy) Close() {
	p.mu.Lock()
	p.closed = true
	conns := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		conns = append(conns, c)
	}
	p.conns = make(map[net.Conn]struct{})
	p.mu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
	_ = p.srv.Close()
	_ = p.ln.Close()
	p.wg.Wait()
}

func (p *ssrfConnectProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	gotAuth := r.Header.Get("Proxy-Authorization")
	if subtle.ConstantTimeCompare([]byte(gotAuth), []byte(p.auth)) != 1 {
		w.Header().Set("Proxy-Authenticate", `Basic realm="mistermorph"`)
		http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	if r.Method != http.MethodConnect {
		err := &ssrfError{msg: "only https:// URLs are allowed"}
		p.recordBlocked(err)
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	addr := strings.TrimSpace(r.Host)
	if addr == "" {
		addr = strings.TrimSpace(r.RequestURI)
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		http.Error(w, "invalid CONNECT target", http.StatusBadRequest)
		return
	}
	upstream, err := p.dial(r.Context(), "tcp", addr)
	if err != nil {
		if isSSRFError(err) {
			p.recordBlocked(err)
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "hijacking unavailable", http.StatusInternalServerError)
		return
	}
	clientConn, brw, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	if !p.trackTunnel(upstream, clientConn) {
		_ = upstream.Close()
		_ = clientConn.Close()
		return
	}
	defer func() {
		p.untrackConn(upstream)
		p.untrackConn(clientConn)
		_ = upstream.Close()
		_ = clientConn.Close()
		p.wg.Done()
	}()

	if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(upstream, brw.Reader)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		} else {
			_ = upstream.Close()
		}
	}()
	_, _ = io.Copy(clientConn, upstream)
	if tc, ok := clientConn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	} else {
		_ = clientConn.Close()
	}
	<-done
}
