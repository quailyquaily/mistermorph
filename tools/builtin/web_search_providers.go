package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

// Parallel uses an anonymous session ID to account for free-tier requests.
var parallelSearchSession = uuid.NewString()

func (t *WebSearchTool) searchProvider(ctx context.Context, client *http.Client, engine, query string, limit int) ([]webSearchResult, error) {
	var endpoint string
	var payload any
	switch engine {
	case "exa":
		endpoint = "https://mcp.exa.ai/mcp"
		payload = searchToolCall("web_search_exa", map[string]any{"query": query, "numResults": limit})
	case "parallel":
		endpoint = "https://search.parallel.ai/mcp"
		payload = searchToolCall("web_search", map[string]any{"objective": query, "search_queries": []string{query}, "session_id": parallelSearchSession})
	case "firecrawl":
		endpoint = "https://api.firecrawl.dev/v2/search"
		payload = map[string]any{"query": query, "limit": limit}
	case "keenable":
		endpoint = "https://api.keenable.ai/v1/search/public"
		payload = map[string]any{"query": query, "max_results": limit}
	case "yahoo_japan_html":
		endpoint = "https://search.yahoo.co.jp/search?p=" + url.QueryEscape(query)
	default:
		return nil, errors.New("unknown search provider")
	}
	body, err := t.fetch(ctx, client, endpoint, payload)
	if err != nil {
		return nil, err
	}
	if engine == "yahoo_japan_html" {
		return parseYahooJapanHTML(body, limit)
	}
	if engine == "exa" || engine == "parallel" {
		text, err := searchToolText(body)
		if err != nil {
			return nil, err
		}
		if engine == "exa" {
			return parseExaSearch(text, limit)
		}
		body = []byte(text)
	}
	return parseSearchJSON(body, limit)
}

// Both public MCP endpoints accept a single stateless tools/call.
func searchToolCall(name string, args map[string]any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}}
}

func searchToolText(body []byte) (string, error) {
	// Exa returns a JSON-RPC message in an SSE data line. Parallel returns JSON.
	body = bytes.TrimSpace(body)
	if !bytes.HasPrefix(body, []byte("{")) {
		for line := range bytes.Lines(body) {
			if data, ok := bytes.CutPrefix(line, []byte("data:")); ok && bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
				body = data
				break
			}
		}
	}
	var msg struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return "", err
	}
	if msg.Result.IsError || len(msg.Result.Content) == 0 {
		return "", errors.New("search tool failed")
	}
	var parts []string
	for _, item := range msg.Result.Content {
		if item.Text != "" {
			parts = append(parts, item.Text)
		}
	}
	return strings.Join(parts, "\n---\n"), nil
}

type searchHit struct {
	Title, URL, Snippet, Description string
	Excerpts                         []string
}

func parseSearchJSON(body []byte, limit int) ([]webSearchResult, error) {
	var response struct {
		Results []searchHit
		Data    struct{ Web []searchHit }
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	rows := response.Results
	if rows == nil {
		rows = response.Data.Web
	}
	if rows == nil {
		return nil, errors.New("missing search results")
	}
	return searchResults(rows, limit), nil
}

func parseExaSearch(text string, limit int) ([]webSearchResult, error) {
	var rows []searchHit
	for block := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n---\n") {
		header, snippet, _ := strings.Cut(strings.TrimSpace(block), "\nHighlights:")
		var row searchHit
		for line := range strings.Lines(header) {
			key, value, _ := strings.Cut(line, ":")
			switch key {
			case "Title":
				row.Title = strings.TrimSpace(value)
			case "URL":
				row.URL = strings.TrimSpace(value)
			}
		}
		if row.URL != "" {
			row.Snippet = snippet
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil, errors.New("missing Exa result blocks")
	}
	return searchResults(rows, limit), nil
}

func searchResults(rows []searchHit, limit int) []webSearchResult {
	results := make([]webSearchResult, 0, min(len(rows), limit))
	seen := make(map[string]bool)
	for _, row := range rows {
		link := searchResultURL(row.URL)
		if link == "" || seen[link] {
			continue
		}
		seen[link] = true
		title := strings.TrimSpace(row.Title)
		if title == "" {
			title = link
		}
		snippet := row.Snippet
		if snippet == "" {
			snippet = row.Description
		}
		if snippet == "" {
			snippet = strings.Join(row.Excerpts, " ")
		}
		// Highlights may contain the entire document. Leave full text to url_fetch.
		snippet = strings.Join(strings.Fields(snippet), " ")
		if runes := []rune(snippet); len(runes) > 600 {
			snippet = string(runes[:600]) + "…"
		}
		results = append(results, webSearchResult{Title: title, URL: link, Snippet: snippet})
		if len(results) >= limit {
			break
		}
	}
	return results
}
