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
func grokQuotaProxyEnv(env []string, lookup func(string) (string, bool)) []string {
	if env == nil {
		env = os.Environ()
	}
	out := slices.Clone(env)
	if !grokKeepProxyVars(&out, grokProxyKeys, lookup, false) {
		return env
	}
	if !grokKeepProxyVars(&out, grokNoProxyKeys, lookup, true) {
		out = append(out, "NO_PROXY="+grokAddLoopbackBypass(""))
	}
	return out
}

// Copy a set of variables from the backend only if none were already supplied by the coder
// config. In particular, don't let a parent variable in another case override a coder entry.
func grokKeepProxyVars(env *[]string, keys []string, lookup func(string) (string, bool), bypass bool) bool {
	values := grokProxyVars(*env, keys)
	if len(values) == 0 {
		if method, _ := lookup("REQUEST_METHOD"); !bypass && method != "" {
			return false // Don't pass a potentially request-supplied HTTP_PROXY to a non-CGI child.
		}
		for _, key := range keys {
			if value, ok := lookup(key); ok {
				values[key] = value
			}
		}
	} else if !bypass {
		return true // The coder's proxy variables are already in the child's environment.
	}
	for _, key := range keys {
		if value, ok := values[key]; ok {
			if bypass {
				// Don't mask the lowercase bypass by making an empty uppercase one nonempty.
				if key == "NO_PROXY" && value == "" {
					value = values["no_proxy"]
				}
				value = grokAddLoopbackBypass(value)
			}
			// exec.Cmd uses the last entry of a name.
			*env = append(*env, key+"="+value)
		}
	}
	return len(values) != 0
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
