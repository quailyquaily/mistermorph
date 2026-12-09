package coderusage

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
)

var grokProxyKeys = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"}
var grokNoProxyKeys = []string{"NO_PROXY", "no_proxy"}

// grokQuotaProxyEnv gives only the account-usage subprocess the runtime's proxy environment.
// As with Morph's HTTP client, an explicit proxy source wins as a whole, even if it contains
// an empty value. The child handles per-request routing, bypasses and redirects itself.
//
// A proxy and its bypass list come from the same source: a coder's own proxy is used with the
// coder's bypass list only (never the runtime's, which was written for another proxy), and the
// runtime's proxy brings the runtime's list unless the coder config sets one for this child.
// Loopback hosts are bypassed either way.
func grokQuotaProxyEnv(env []string, lookup func(string) (string, bool)) []string {
	if env == nil {
		env = os.Environ()
	}
	bypass := grokProxyVars(env, grokNoProxyKeys)
	out := slices.Clone(env)
	if len(grokProxyVars(env, grokProxyKeys)) == 0 {
		if method, _ := lookup("REQUEST_METHOD"); method != "" {
			return env // Don't pass a potentially request-supplied HTTP_PROXY to a non-CGI child.
		}
		proxy := grokLookupVars(grokProxyKeys, lookup)
		if len(proxy) == 0 {
			return env
		}
		for _, key := range grokProxyKeys {
			if value, ok := proxy[key]; ok {
				out = append(out, key+"="+value)
			}
		}
		if len(bypass) == 0 {
			bypass = grokLookupVars(grokNoProxyKeys, lookup)
		}
	}
	if len(bypass) == 0 {
		return append(out, "NO_PROXY="+grokAddLoopbackBypass(""))
	}
	for _, key := range grokNoProxyKeys {
		if value, ok := bypass[key]; ok {
			// Don't mask the lowercase bypass by making an empty uppercase one nonempty.
			if key == "NO_PROXY" && value == "" {
				value = bypass["no_proxy"]
			}
			// exec.Cmd uses the last entry of a name.
			out = append(out, key+"="+grokAddLoopbackBypass(value))
		}
	}
	return out
}

func grokLookupVars(keys []string, lookup func(string) (string, bool)) map[string]string {
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, ok := lookup(key); ok {
			values[key] = value
		}
	}
	return values
}

func grokProxyVars(env, keys []string) map[string]string {
	values := make(map[string]string, len(keys))
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if ok {
			for _, key := range keys {
				if name == key || (runtime.GOOS == "windows" && strings.EqualFold(name, key)) {
					values[key] = value
				}
			}
		}
	}
	return values
}

func grokAddLoopbackBypass(value string) string {
	switch strings.TrimSpace(value) {
	case "*":
		return "*" // Some clients only recognize the wildcard as the entire value.
	case "":
		return "localhost,127.0.0.1,::1,[::1]"
	}
	entries := strings.Split(value, ",")
	for _, host := range []string{"localhost", "127.0.0.1", "::1", "[::1]"} {
		if !slices.ContainsFunc(entries, func(entry string) bool {
			return strings.EqualFold(strings.TrimSpace(entry), host)
		}) {
			entries = append(entries, host)
		}
	}
	return strings.Join(entries, ",")
}

// Don't relay raw CLI diagnostics when an authenticated proxy may be in use: the CLI
// controls how it prints URLs and credentials. Known account notes are safe to keep.
func grokQuotaJSONError(err error, env []string) error {
	if err != nil && !IsQuotaNote(err) {
		for _, value := range grokProxyVars(env, grokProxyKeys) {
			if strings.Contains(value, "@") { // also cover malformed credential-bearing URLs
				return errors.New("grok usage: CLI request failed; check the proxy and Grok sign-in")
			}
		}
	}
	return err
}
