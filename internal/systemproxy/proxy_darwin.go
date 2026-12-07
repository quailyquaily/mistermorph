//go:build !ios

package systemproxy

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/ebitengine/purego"
	"golang.org/x/net/http/httpproxy"
)

// Install adds the local macOS proxy as a fallback for the CLI's default Go HTTP
// transport. Call once at process startup, before creating HTTP clients.
func Install() {
	if !useSystemDefault(os.LookupEnv) {
		return
	}
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return
	}
	native, ok := loadCFNetwork()
	if !ok {
		return
	}
	updated := transport.Clone()
	updated.Proxy = fallbackProxy(os.LookupEnv, native.proxy)
	http.DefaultTransport = updated
}

func useSystemDefault(lookup func(string) (string, bool)) bool {
	// The launcher owns the entire proxy configuration if it supplies any
	// proxy setting, even an empty one. Don't fill in a missing protocol.
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if _, present := lookup(name); present {
			return false
		}
	}
	// Don't introduce a proxy in a CGI environment, where net/http treats
	// HTTP_PROXY as unsafe. The desktop's explicit launch removes this.
	requestMethod, _ := lookup("REQUEST_METHOD")
	return requestMethod == ""
}

func fallbackProxy(lookup func(string) (string, bool), system func(*url.URL) *url.URL) func(*http.Request) (*url.URL, error) {
	noProxy, _ := lookup("NO_PROXY")
	if noProxy == "" {
		noProxy, _ = lookup("no_proxy")
	}
	// Use Go's normal NO_PROXY and loopback matching. The sentinel only
	// distinguishes "may use a proxy" from "direct"; it is never returned.
	const sentinel = "http://proxy.invalid"
	eligible := (&httpproxy.Config{HTTPProxy: sentinel, HTTPSProxy: sentinel, NoProxy: noProxy}).ProxyFunc()
	return func(req *http.Request) (*url.URL, error) {
		if strings.EqualFold(strings.TrimSuffix(req.URL.Hostname(), "."), "localhost") {
			return nil, nil
		}
		if p, err := eligible(req.URL); p == nil || err != nil {
			return nil, err
		}
		return system(req.URL), nil
	}
}

// Load the system frameworks without CGO, as for the macOS secret store. No
// Keychain or desktop settings are read; only an address returned by CFNetwork
// is used. Its resolver applies macOS's own bypass rules for each destination.
func loadCFNetwork() (native cfNetwork, ok bool) {
	const flags = purego.RTLD_LAZY | purego.RTLD_LOCAL
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", flags)
	if err != nil {
		return native, false
	}
	network, err := purego.Dlopen("/System/Library/Frameworks/CFNetwork.framework/CFNetwork", flags)
	if err != nil {
		_ = purego.Dlclose(cf)
		return native, false
	}
	defer func() {
		if !ok {
			_ = purego.Dlclose(network)
			_ = purego.Dlclose(cf)
		}
	}()
	for _, fn := range []struct {
		lib  uintptr
		name string
		dest any
	}{
		{network, "CFNetworkCopySystemProxySettings", &native.copySettings},
		{network, "CFNetworkCopyProxiesForURL", &native.copyProxies},
		{cf, "CFURLCreateWithBytes", &native.createURL},
		{cf, "CFRelease", &native.release},
		{cf, "CFEqual", &native.equal},
		{cf, "CFArrayGetCount", &native.arrayCount},
		{cf, "CFArrayGetValueAtIndex", &native.arrayValue},
		{cf, "CFDictionaryGetValue", &native.dictValue},
		{cf, "CFStringGetCString", &native.stringValue},
		{cf, "CFNumberGetValue", &native.numberValue},
	} {
		symbol, err := purego.Dlsym(fn.lib, fn.name)
		if err != nil {
			return native, false
		}
		purego.RegisterFunc(fn.dest, symbol)
	}
	// These CFStringRef constants are exported data, not functions. Bind
	// dlsym with a typed pointer result so no uintptr-to-pointer cast is needed.
	dlsymAddr, err := purego.Dlsym(purego.RTLD_DEFAULT, "dlsym")
	if err != nil {
		return native, false
	}
	var dlsym func(uintptr, string) *uintptr
	purego.RegisterFunc(&dlsym, dlsymAddr)
	for _, key := range []struct {
		name string
		dest *uintptr
	}{
		{"kCFProxyTypeKey", &native.typeKey},
		{"kCFProxyHostNameKey", &native.hostKey},
		{"kCFProxyPortNumberKey", &native.portKey},
		{"kCFProxyTypeHTTP", &native.typeHTTP},
		{"kCFProxyTypeHTTPS", &native.typeHTTPS},
		{"kCFProxyTypeSOCKS", &native.typeSOCKS},
	} {
		ptr := dlsym(network, key.name)
		if ptr == nil || *ptr == 0 {
			return native, false
		}
		*key.dest = *ptr
	}
	return native, true
}

type cfNetwork struct {
	copySettings func() uintptr
	copyProxies  func(uintptr, uintptr) uintptr
	createURL    func(uintptr, string, int, uint32, uintptr) uintptr
	release      func(uintptr)
	equal        func(uintptr, uintptr) bool
	arrayCount   func(uintptr) int
	arrayValue   func(uintptr, int) uintptr
	dictValue    func(uintptr, uintptr) uintptr
	stringValue  func(uintptr, *byte, int, uint32) bool
	numberValue  func(uintptr, int, *int32) bool

	typeKey, hostKey, portKey      uintptr
	typeHTTP, typeHTTPS, typeSOCKS uintptr
}

func (cf cfNetwork) proxy(target *url.URL) *url.URL {
	settings := cf.copySettings()
	if settings == 0 {
		return nil
	}
	defer cf.release(settings)
	return cf.proxyForSettings(target, settings)
}

func (cf cfNetwork) proxyForSettings(target *url.URL, settings uintptr) *url.URL {
	const utf8 = 0x08000100 // kCFStringEncodingUTF8
	const int32Type = 3     // kCFNumberSInt32Type
	// Routing only needs scheme and host. Don't pass paths, credentials,
	// queries or fragments (including API keys) to the system resolver.
	origin := (&url.URL{Scheme: target.Scheme, Host: target.Host}).String()
	u := cf.createURL(0, origin, len(origin), utf8, 0)
	if u == 0 {
		return nil
	}
	defer cf.release(u)
	choices := cf.copyProxies(u, settings)
	if choices == 0 {
		return nil
	}
	defer cf.release(choices)
	if cf.arrayCount(choices) == 0 {
		return nil
	}
	choice := cf.arrayValue(choices, 0)
	kind := cf.dictValue(choice, cf.typeKey)
	if kind == 0 {
		return nil
	}
	var scheme string
	switch {
	case cf.equal(kind, cf.typeHTTP), cf.equal(kind, cf.typeHTTPS):
		// The macOS HTTPS proxy is an HTTP proxy for HTTPS destinations (CONNECT).
		scheme = "http"
	case cf.equal(kind, cf.typeSOCKS):
		scheme = "socks5"
	default:
		// Direct or an unsupported route (such as PAC). Don't evaluate PAC
		// or pick a later static proxy that macOS didn't select first.
		return nil
	}
	var buf [1024]byte
	hostRef := cf.dictValue(choice, cf.hostKey)
	portRef := cf.dictValue(choice, cf.portKey)
	var port int32
	if hostRef == 0 || !cf.stringValue(hostRef, &buf[0], len(buf), utf8) ||
		portRef == 0 || !cf.numberValue(portRef, int32Type, &port) || port < 1 || port > 65535 {
		return nil
	}
	host, _, _ := strings.Cut(string(buf[:]), "\x00")
	if ip := net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")); ip != nil {
		host = ip.String()
	} else if host == "" || strings.ContainsAny(host, " \t\r\n/:@[]?#%\\") {
		return nil
	}
	return &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(int(port)))}
}
