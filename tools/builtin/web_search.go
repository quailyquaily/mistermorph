package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/html"

	"github.com/quailyquaily/mistermorph/internal/toolparams"
)

// Registries can be rebuilt for each turn. Keep the rotation process-wide.
var webSearchNext atomic.Uint64
var webSearchProviders = [...]string{"exa", "parallel", "firecrawl", "keenable"}

// WebSearchHit is one normalized search result item.
type WebSearchHit = webSearchResult

// WebSearchExtension allows an enabled plugin (such as web-search-ext) to serve web_search
// requests with configured API-keyed providers before falling back to public search endpoints.
type WebSearchExtension interface {
	Search(ctx context.Context, client *http.Client, query string, limit int) (engine string, results []WebSearchHit, handled bool, fallbackToPublic bool, err error)
}

type WebSearchTool struct {
	Enabled        bool
	Timeout        time.Duration
	MaxResults     int
	UserAgent      string
	MaxBodyBytes   int64
	AllowRedirects bool
	HTTPClient     *http.Client
	Extension      WebSearchExtension
}

func (t *WebSearchTool) ParallelSafe() bool { return true }

func NewWebSearchTool(enabled bool, timeout time.Duration, maxResults int, userAgent string) *WebSearchTool {
	if timeout <= 0 {
		timeout = time.Minute
	}
	if maxResults <= 0 {
		maxResults = 5
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "mistermorph/1.0 (+https://github.com/quailyquaily)"
	}

	return &WebSearchTool{
		Enabled:        enabled,
		Timeout:        timeout,
		MaxResults:     maxResults,
		UserAgent:      userAgent,
		MaxBodyBytes:   2 * 1024 * 1024,
		AllowRedirects: true,
	}
}

func (t *WebSearchTool) Name() string { return "web_search" }

func (t *WebSearchTool) Description() string {
	return "Search the web and return titles, URLs, and snippets. Use specific keywords and open promising URLs with url_fetch for full text."
}

func (t *WebSearchTool) ParameterSchema() string {
	s := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "Search query.",
			},
			"limit": map[string]any{
				"type":        "integer",
				"description": "Maximum number of results to return (up to 20).",
				"minimum":     1,
				"maximum":     20,
			},
		},
		"required": []string{"query"},
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return string(b)
}

type webSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

func (t *WebSearchTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	params, paramErr := toolparams.Normalize(t.Name(), params, nil)
	if paramErr != nil {
		return "", paramErr
	}

	if !t.Enabled {
		return "", fmt.Errorf("web_search tool is disabled (enable via config: tools.web_search.enabled=true)")
	}

	q, _ := params["query"].(string)
	q = strings.TrimSpace(q)
	if q == "" {
		return "", fmt.Errorf("missing required param: query")
	}

	limit := t.MaxResults
	if n, ok, err := toolparams.OptionalInt(params, "limit"); err != nil {
		return "", err
	} else if ok {
		if n < 1 {
			return "", fmt.Errorf("limit must be positive")
		}
		limit = n
	}
	limit = min(20, max(1, limit))

	httpClient := &http.Client{Timeout: t.Timeout}
	if t.HTTPClient != nil {
		copied := *t.HTTPClient
		copied.Timeout = t.Timeout
		httpClient = &copied
	}
	if !t.AllowRedirects {
		httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}

	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()

	var failures []error
	if t.Extension != nil {
		engine, extResults, handled, fallback, extErr := t.Extension.Search(ctx, httpClient, q, limit)
		if handled {
			if extErr == nil {
				return searchOutput(engine, q, extResults)
			}
			if !fallback {
				return "", fmt.Errorf("web_search (%s) failed: %w", engine, extErr)
			}
			failures = append(failures, fmt.Errorf("%s: %w", engine, extErr))
		}
	}

	start := int((webSearchNext.Add(1) - 1) % uint64(len(webSearchProviders)))
	deadline, _ := ctx.Deadline()
	empty := ""
	for i := 0; i <= len(webSearchProviders); i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		engine := "yahoo_japan_html"
		if i < len(webSearchProviders) {
			engine = webSearchProviders[(start+i)%len(webSearchProviders)]
		}
		// Leave time for the remaining sources when one of them stalls.
		remaining := len(webSearchProviders) + 1 - i
		attempt, cancel := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
		results, err := t.searchProvider(attempt, httpClient, engine, q, limit)
		cancel()
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", engine, err))
			continue
		}
		if len(results) > 0 {
			return searchOutput(engine, q, results)
		}
		if empty == "" {
			empty = engine
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if empty != "" {
		return searchOutput(empty, q, []webSearchResult{})
	}
	return "", fmt.Errorf("web_search failed: %w", errors.Join(failures...))
}

func searchOutput(engine, query string, results []webSearchResult) (string, error) {
	out := map[string]any{
		"engine":       engine,
		"query":        query,
		"result_count": len(results),
		"results":      results,
	}
	b, err := json.Marshal(out)
	return string(b), err
}

func (t *WebSearchTool) fetch(ctx context.Context, client *http.Client, endpoint string, payload any) ([]byte, error) {
	method := http.MethodGet
	var reader io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		method, reader = http.MethodPost, bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	if req.URL.Host == "api.keenable.ai" {
		req.Header.Set("X-Keenable-Title", "MisterMorph")
	}
	req.Header.Set("User-Agent", t.UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, t.MaxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > t.MaxBodyBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", t.MaxBodyBytes)
	}
	return body, nil
}

func parseYahooJapanHTML(data []byte, limit int) ([]webSearchResult, error) {
	root, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var rows []searchHit
	for web := range root.Descendants() {
		if web.Type != html.ElementNode || attr(web, "id") != "web" {
			continue
		}
		for item := range web.Descendants() {
			if item.Type != html.ElementNode || item.Data != "li" || item.Parent.Data != "ol" {
				continue
			}
			var row searchHit
			for child := range item.ChildNodes() {
				if child.Type != html.ElementNode {
					continue
				}
				if child.Data == "a" && row.URL == "" {
					row.URL = attr(child, "href")
					row.Title = textContent(child)
				}
				if child.Data == "div" {
					row.Snippet = textContent(child)
				}
			}
			rows = append(rows, row)
		}
		break
	}
	results := searchResults(rows, limit)
	if len(results) == 0 {
		return nil, errors.New("unrecognized Yahoo! JAPAN response")
	}
	return results, nil
}

func searchResultURL(href string) string {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return ""
	}
	if u.Scheme == "" {
		u.Scheme = "https"
	}
	if u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func textContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x == nil {
			return
		}
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}
