package coderusage

import (
	"errors"
	"maps"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestGrokQuotaProxyPrecedence(t *testing.T) {
	const loopback = "localhost,127.0.0.1,::1,[::1]"
	for _, tc := range []struct {
		name   string
		coder  []string
		parent map[string]string
		want   map[string]string
	}{
		{"no proxy configured", nil, map[string]string{"NO_PROXY": "*"}, nil},
		{"inherited", nil, map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "HTTP_PROXY": "", "no_proxy": "private.fixture.invalid", "PRIVATE": "ignored"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "HTTP_PROXY": "", "no_proxy": "private.fixture.invalid," + loopback}},
		{"coder config wins", []string{"https_proxy=socks5://coder.fixture.invalid", "NO_PROXY=*,private.fixture.invalid"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "HTTP_PROXY": "http://app.fixture.invalid", "no_proxy": "app.fixture.invalid"},
			map[string]string{"https_proxy": "socks5://coder.fixture.invalid", "NO_PROXY": "*,private.fixture.invalid," + loopback}},
		{"coder proxy does not inherit runtime bypass", []string{"HTTPS_PROXY=http://coder.fixture.invalid"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "NO_PROXY": "app.fixture.invalid", "no_proxy": "*"},
			map[string]string{"HTTPS_PROXY": "http://coder.fixture.invalid", "NO_PROXY": loopback}},
		{"coder proxy keeps coder lowercase bypass", []string{"all_proxy=socks5://coder.fixture.invalid", "no_proxy=coder-private.fixture.invalid"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "NO_PROXY": "app.fixture.invalid"},
			map[string]string{"all_proxy": "socks5://coder.fixture.invalid", "no_proxy": "coder-private.fixture.invalid," + loopback}},
		{"explicit empty coder proxy does not inherit runtime bypass", []string{"HTTPS_PROXY="},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "NO_PROXY": "*"},
			map[string]string{"HTTPS_PROXY": "", "NO_PROXY": loopback}},
		{"runtime proxy uses runtime bypass, not coder bypass", []string{"NO_PROXY=coder-private.fixture.invalid", "no_proxy=*", "No_Proxy_Other=kept"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "no_proxy": "app.fixture.invalid"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "no_proxy": "app.fixture.invalid," + loopback, "No_Proxy_Other": "kept"}},
		{"runtime proxy without runtime bypass drops coder bypass", []string{"NO_PROXY=coder-private.fixture.invalid", "no_proxy=*"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "NO_PROXY": loopback}},
		{"coder bypass kept when no proxy is inherited", []string{"NO_PROXY=coder-private.fixture.invalid"},
			map[string]string{"no_proxy": "app.fixture.invalid"},
			map[string]string{"NO_PROXY": "coder-private.fixture.invalid"}},
		{"coder bypass kept under CGI", []string{"no_proxy=coder-private.fixture.invalid"},
			map[string]string{"REQUEST_METHOD": "GET", "HTTP_PROXY": "http://header.fixture.invalid", "NO_PROXY": "app.fixture.invalid"},
			map[string]string{"no_proxy": "coder-private.fixture.invalid"}},
		{"CGI keeps coder proxy without runtime bypass", []string{"HTTPS_PROXY=http://coder.fixture.invalid"},
			map[string]string{"REQUEST_METHOD": "GET", "HTTP_PROXY": "http://header.fixture.invalid", "NO_PROXY": "app.fixture.invalid"},
			map[string]string{"HTTPS_PROXY": "http://coder.fixture.invalid", "NO_PROXY": loopback}},
		{"explicit empty", []string{"HTTPS_PROXY="}, map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid"},
			map[string]string{"HTTPS_PROXY": "", "NO_PROXY": loopback}},
		{"CGI does not inherit", nil, map[string]string{"REQUEST_METHOD": "GET", "HTTP_PROXY": "http://header.fixture.invalid"}, nil},
		{"empty uppercase keeps lowercase bypass", nil, map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "NO_PROXY": "", "no_proxy": "*"},
			map[string]string{"HTTPS_PROXY": "http://app.fixture.invalid", "NO_PROXY": "*", "no_proxy": "*"}},
		{"preserve both bypass variants", nil, map[string]string{"all_proxy": "socks5://app.fixture.invalid", "NO_PROXY": "*", "no_proxy": loopback},
			map[string]string{"all_proxy": "socks5://app.fixture.invalid", "NO_PROXY": "*", "no_proxy": loopback}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The trailing cell stands for another user of the caller's backing array.
			base := append([]string{"HOME=/fixture"}, tc.coder...)
			backing := append(slices.Clone(base), "UNCHANGED=yes")
			out := grokQuotaProxyEnv(backing[:len(base)], func(key string) (string, bool) {
				v, ok := tc.parent[key]
				return v, ok
			})
			if !slices.Equal(backing[:len(base)], base) || backing[len(base)] != "UNCHANGED=yes" {
				t.Fatal("quota read mutated the caller's environment")
			}
			got := map[string]string{}
			for _, entry := range out {
				key, value, _ := strings.Cut(entry, "=")
				got[key] = value
			}
			if got["HOME"] != "/fixture" {
				t.Fatal("quota read dropped the coder's home directory")
			}
			delete(got, "HOME")
			want := tc.want
			if runtime.GOOS == "windows" && len(grokProxyVars(tc.coder, grokProxyKeys)) != 0 && len(grokProxyVars(tc.coder, grokNoProxyKeys)) != 0 {
				// Windows treats both names as the same variable, so a coder's bypass, used with its proxy, is set under both.
				want = maps.Clone(want)
				bypass := want["NO_PROXY"]
				if bypass == "" {
					bypass = want["no_proxy"]
				}
				want["NO_PROXY"], want["no_proxy"] = bypass, bypass
			}
			if !maps.Equal(got, want) {
				t.Fatalf("fixture environment = %v, want %v", got, want)
			}
		})
	}
}

func TestGrokQuotaProxyDoesNotExposeAuthErrors(t *testing.T) {
	const proxy = "socks5://test-user:fixture-password@proxy.fixture.invalid"
	detail := errors.New("connection refused: " + proxy)
	if got := grokQuotaJSONError(detail, []string{"HTTPS_PROXY=" + proxy}); got == nil || strings.Contains(got.Error(), "fixture-password") || strings.Contains(got.Error(), "test-user") {
		t.Fatal("credential-bearing child error was not masked")
	}
	if got := grokQuotaJSONError(ErrGrokSignIn, []string{"HTTPS_PROXY=" + proxy}); got != ErrGrokSignIn {
		t.Fatal("sign-in note was lost")
	}
	if got := grokQuotaJSONError(detail, []string{"HTTPS_PROXY=http://proxy.fixture.invalid"}); got != detail {
		t.Fatal("ordinary proxy error was not preserved")
	}
}
