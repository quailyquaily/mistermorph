//go:build !ios

package systemproxy

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/ebitengine/purego"
)

func lookupEnv(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { value, ok := env[name]; return value, ok }
}

func TestUseSystemDefault(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", "REQUEST_METHOD"} {
		t.Run(name, func(t *testing.T) {
			if useSystemDefault(lookupEnv(map[string]string{name: "configured"})) {
				t.Fatal("system fallback would override the launcher")
			}
			if name != "REQUEST_METHOD" && useSystemDefault(lookupEnv(map[string]string{name: ""})) {
				t.Fatal("an explicitly empty proxy variable must also disable fallback")
			}
		})
	}
	if !useSystemDefault(lookupEnv(nil)) || !useSystemDefault(lookupEnv(map[string]string{"NO_PROXY": "example.test"})) {
		t.Fatal("an absent proxy or a bypass-only environment should permit fallback")
	}
}

func TestFallbackProxyUsesGoBypass(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		url  string
		want bool
	}{
		{"HTTP", nil, "http://example.test", true},
		{"HTTPS", nil, "https://example.test", true},
		{"localhost", nil, "https://localhost:8080", false},
		{"localhost case and trailing dot", nil, "http://LOCALHOST.", false},
		{"loopback IPv4", nil, "http://127.0.0.2", false},
		{"loopback IPv6", nil, "http://[::1]", false},
		{"wildcard opt-out", map[string]string{"NO_PROXY": "*"}, "https://example.test", false},
		{"domain suffix", map[string]string{"NO_PROXY": "example.test"}, "https://api.example.test", false},
		{"port mismatch", map[string]string{"NO_PROXY": "example.test:8080"}, "https://example.test", true},
		{"CIDR", map[string]string{"no_proxy": "192.0.2.0/24"}, "https://192.0.2.1", false},
		{"upper takes precedence", map[string]string{"NO_PROXY": "other.test", "no_proxy": "*"}, "https://example.test", true},
		{"empty upper falls back", map[string]string{"NO_PROXY": "", "no_proxy": "*"}, "https://example.test", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			proxy := fallbackProxy(lookupEnv(tc.env), func(*url.URL) *url.URL {
				called = true
				return &url.URL{Scheme: "http", Host: "proxy.example:8080"}
			})
			req, err := http.NewRequest(http.MethodGet, tc.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := proxy(req)
			if err != nil || (got != nil) != tc.want || called != tc.want {
				t.Fatalf("proxy = %v, %v; looked up system proxy = %v; want %v", got, err, called, tc.want)
			}
		})
	}
}

func TestCFNetworkStaticProxy(t *testing.T) {
	cf, ok := loadCFNetwork()
	if !ok {
		t.Fatal("could not bind macOS proxy frameworks")
	}
	settings := testSettings(t, cf, `
		<key>HTTPEnable</key><integer>1</integer>
		<key>HTTPProxy</key><string>proxy.example</string>
		<key>HTTPPort</key><integer>8080</integer>
		<key>HTTPSEnable</key><integer>1</integer>
		<key>HTTPSProxy</key><string>secure.example</string>
		<key>HTTPSPort</key><integer>8443</integer>
		<key>ExcludeSimpleHostnames</key><integer>1</integer>
		<key>ExceptionsList</key><array><string>*.local.example</string></array>`)
	socks := testSettings(t, cf, `
		<key>SOCKSEnable</key><integer>1</integer>
		<key>SOCKSProxy</key><string>::1</string>
		<key>SOCKSPort</key><integer>1080</integer>`)
	pac := testSettings(t, cf, `
		<key>ProxyAutoConfigEnable</key><integer>1</integer>
		<key>ProxyAutoConfigURLString</key><string>file:///nonexistent.pac</string>
		<key>HTTPSEnable</key><integer>1</integer>
		<key>HTTPSProxy</key><string>secure.example</string>
		<key>HTTPSPort</key><integer>8443</integer>`)
	for _, tc := range []struct {
		settings uintptr
		target   string
		want     string
	}{
		{settings, "http://api.example.com", "http://proxy.example:8080"},
		{settings, "https://api.example.com", "http://secure.example:8443"},
		{settings, "https://host.local.example", ""},
		{settings, "http://intranet", ""},
		{socks, "https://example.com", "socks5://[::1]:1080"},
		{pac, "https://example.com", ""},
	} {
		u, err := url.Parse(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		if proxy := cf.proxyForSettings(u, tc.settings); proxy != nil {
			got = proxy.String()
		}
		if got != tc.want {
			t.Errorf("system proxy for %s = %q, want %q", tc.target, got, tc.want)
		}
	}
}

func TestHTTPTransportUsesStaticProxy(t *testing.T) {
	connect := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("unexpected proxy credentials")
		}
		if r.Method == http.MethodConnect {
			connect <- r.Host
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Scheme != "http" || r.URL.Host != "example.test" || r.URL.Path != "/check" {
			t.Errorf("unexpected proxy request: %v", r.URL)
		}
		_, _ = io.WriteString(w, "via proxy")
	}))
	defer proxy.Close()
	cf, ok := loadCFNetwork()
	if !ok {
		t.Fatal("could not bind macOS proxy frameworks")
	}
	port := strconv.Itoa(proxy.Listener.Addr().(*net.TCPAddr).Port)
	settings := testSettings(t, cf, `
		<key>HTTPEnable</key><integer>1</integer>
		<key>HTTPProxy</key><string>127.0.0.1</string>
		<key>HTTPPort</key><integer>`+port+`</integer>
		<key>HTTPSEnable</key><integer>1</integer>
		<key>HTTPSProxy</key><string>127.0.0.1</string>
		<key>HTTPSPort</key><integer>`+port+`</integer>`)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = fallbackProxy(lookupEnv(nil), func(u *url.URL) *url.URL { return cf.proxyForSettings(u, settings) })
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 5 * time.Second}
	resp, err := client.Get("http://example.test/check")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "via proxy" {
		t.Fatalf("response = %q, %v; want proxy response", body, err)
	}
	if _, err := client.Get("https://example.test/.well-known/openid-configuration"); err == nil {
		t.Fatal("HTTPS should fail when CONNECT is rejected")
	}
	select {
	case host := <-connect:
		if host != "example.test:443" {
			t.Errorf("CONNECT host = %q, want example.test:443", host)
		}
	default:
		t.Error("HTTPS did not reach the proxy via CONNECT")
	}
	// A loopback backend is still reached directly, even with a proxy configured.
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer direct.Close()
	resp, err = client.Get(direct.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("loopback response = %s, want 204", resp.Status)
	}
}

// Decode a synthetic system proxy dictionary without reading/changing the
// test machine's proxy configuration.
func testSettings(t *testing.T, cf cfNetwork, dict string) uintptr {
	t.Helper()
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var dataCreate func(uintptr, string, int) uintptr
	var plistCreate func(uintptr, uintptr, int, uintptr, uintptr) uintptr
	purego.RegisterLibFunc(&dataCreate, lib, "CFDataCreate")
	purego.RegisterLibFunc(&plistCreate, lib, "CFPropertyListCreateWithData")
	plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` + dict + `</dict></plist>`
	data := dataCreate(0, plist, len(plist))
	if data == 0 {
		t.Fatal("could not create fixture data")
	}
	defer cf.release(data)
	settings := plistCreate(0, data, 0, 0, 0)
	if settings == 0 {
		t.Fatal("could not decode the fixture proxy settings")
	}
	t.Cleanup(func() { cf.release(settings) })
	return settings
}
