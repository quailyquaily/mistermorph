package plugins

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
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
		if isLocalhostName(host) {
			return nil, &ssrfError{msg: fmt.Sprintf("blocked private/internal host %q", host)}
		}
		var ips []netip.Addr
		if ip, err := netip.ParseAddr(host); err == nil {
			if isBlockedSSRFIP(ip) {
				return nil, &ssrfError{msg: fmt.Sprintf("blocked private/internal IP %s", ip)}
			}
			ips = []netip.Addr{ip}
		} else {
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
			ips = resolved
		}
		var lastErr error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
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
