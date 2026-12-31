package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestWebSearchRotation(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	const query = "C++ 搜索"
	responses := map[string]string{
		"mcp.exa.ai":         "event: message\ndata: " + `{"result":{"content":[{"text":"Title: Example\nURL: https://example.org/\nHighlights:\nA snippet"}]}}`,
		"search.parallel.ai": `{"result":{"content":[{"text":"{\"results\":[{\"url\":\"https://example.org/\",\"excerpts\":[\"A\",\"snippet\"]}]}"}]}}`,
		"api.firecrawl.dev":  `{"success":true,"data":{"web":[{"url":"https://example.org/","description":"A snippet"}]}}`,
		"api.keenable.ai":    `{"results":[{"url":"https://example.org/","snippet":"A snippet"}]}`,
		"search.yahoo.co.jp": `<div id="web"><ol><li><a href="https://example.org/">A <b>title</b></a><div>A snippet</div></li></ol></div>`,
	}
	var calls int
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		host := req.URL.Host
		status := 200
		body, ok := responses[host]
		switch host {
		case "search.yahoo.co.jp":
			if req.URL.Query().Get("p") != query {
				t.Fatal(req.URL)
			}
		default:
			if !ok {
				t.Fatalf("unexpected request to %s", host)
			}
			data, err := io.ReadAll(req.Body)
			if err != nil || !strings.Contains(string(data), query) {
				t.Fatalf("request %s: %s %v", host, data, err)
			}
			if host == "api.keenable.ai" && req.Header.Get("X-Keenable-Title") != "MisterMorph" {
				t.Fatal("missing app identifier")
			}
			if body == "" {
				status = 429
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	params := map[string]any{"query": query}
	check := func() string {
		t.Helper()
		tool := NewWebSearchTool(true, 0, 5, "")
		out, err := tool.Execute(t.Context(), params)
		var got struct {
			Engine  string
			Results []webSearchResult
		}
		if err != nil || json.Unmarshal([]byte(out), &got) != nil || len(got.Results) != 1 || got.Results[0].Snippet != "A snippet" {
			t.Fatalf("output=%s err=%v", out, err)
		}
		return got.Engine
	}
	seen := map[string]bool{}
	for range 4 {
		seen[check()] = true
	}
	if calls != 4 || len(seen) != 4 || seen["yahoo_japan_html"] {
		t.Fatalf("rotation %v in %d calls", seen, calls)
	}
	responses["mcp.exa.ai"] = `{"result":{"isError":true,"content":[{"text":"unavailable"}]}}`
	responses["search.parallel.ai"] = ""
	responses["api.firecrawl.dev"] = `{"success":true,"data":{"web":[]}}`
	responses["api.keenable.ai"] = "malformed"
	if engine := check(); engine != "yahoo_japan_html" || calls != 9 {
		t.Fatalf("fallback %s in %d calls", engine, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		cancel()
		return nil, context.Canceled
	})
	if _, err := NewWebSearchTool(true, 0, 5, "").Execute(ctx, params); !errors.Is(err, context.Canceled) || calls != 10 {
		t.Fatalf("cancellation calls=%d err=%v", calls, err)
	}
}

func TestWebSearchResults(t *testing.T) {
	const link = "https://example.org/a%2Fb?q=C++"
	results := searchResults([]searchHit{
		{URL: link, Title: "C++", Snippet: "Learn C++"},
		{URL: link, Title: "Duplicate"},
		{URL: "javascript:void(0)", Title: "Invalid"},
		{URL: "//example.org/next", Title: "Next"},
	}, 5)
	if len(results) != 2 || results[0].URL != link || results[1].URL != "https://example.org/next" {
		t.Fatalf("results=%+v", results)
	}
}
