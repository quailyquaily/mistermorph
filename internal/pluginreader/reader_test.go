package pluginreader

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/plugintools"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestReaderSchemaContractFiles(t *testing.T) {
	dts, err := os.ReadFile(filepath.Join("..", "..", "assets", "schema", "morph-plugin-reader.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"ReaderPrepareRequest", "ReaderPrepareResult", "ReaderExtractHTMLRequest", "ReaderExtractHTMLResult", "prepareFetch(", "extractHTML("} {
		if !strings.Contains(string(dts), needle) {
			t.Errorf("morph-plugin-reader.d.ts missing %q", needle)
		}
	}
	ex, err := os.ReadFile(filepath.Join("..", "..", "assets", "schema", "morph-plugin-reader.example.js"))
	if err != nil || !strings.Contains(string(ex), "prepareFetch") || !strings.Contains(string(ex), "extractHTML") {
		t.Fatalf("morph-plugin-reader.example.js invalid: %v", err)
	}
}

func TestBuiltinWebReaderWeChatExtractionAndToggle(t *testing.T) {
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	mgr := For(stateDir)
	t.Cleanup(mgr.Close)

	const target = "https://mp.weixin.qq.com/s/example"
	const page = `<!doctype html>
<html>
<head>
  <title>fallback page title</title>
  <meta property="og:title" content="测试标题">
  <meta property="og:description" content="文章摘要">
  <meta property="og:image" content="https://mmbiz.qpic.cn/cover">
  <script>var createTime = '2026-07-29 09:45';</script>
</head>
<body>
  <div id="js_name">测试公众号</div>
  <div id="js_content">
    <section>
      <h2>第一节</h2>
      <p>第一段 <strong>重点</strong> 和 <a href="/next">链接</a>。</p>
      <p><img src="data:image/gif;base64,placeholder" data-src="https://mmbiz.qpic.cn/article-image" alt="配图"></p>
      <ul><li>条目一</li><li>条目二</li></ul>
    </section>
    <div id="page_bottom_area">不应出现的页脚</div>
    <div class="appmsg_card_context">不应出现的卡片</div>
  </div>
</body>
</html>`

	var requestedURLs []string
	var requestedUserAgents []string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requestedURLs = append(requestedURLs, r.URL.String())
		requestedUserAgents = append(requestedUserAgents, r.Header.Get("User-Agent"))
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader(page)),
			Request:    r,
		}, nil
	})

	tool := builtin.NewURLFetchTool(true, 2*time.Second, 16*1024, "test-agent", t.TempDir())
	tool.HTTPClient = &http.Client{Transport: rt}
	tool.Reader = mgr

	out, err := tool.Execute(context.Background(), map[string]any{"url": target})
	if err != nil {
		t.Fatalf("Execute() error = %v (out=%q)", err, out)
	}
	if len(requestedURLs) != 1 || requestedURLs[0] != target {
		t.Fatalf("requested URLs = %#v, want [%q]", requestedURLs, target)
	}
	const wantUA = "Mozilla/5.0 (X11; Linux x86_64; rv:109.0) Gecko/20100101 Firefox/119.0"
	if len(requestedUserAgents) != 1 || requestedUserAgents[0] != wantUA {
		t.Fatalf("requested UAs = %#v, want [%q]", requestedUserAgents, wantUA)
	}
	for _, want := range []string{
		"source_type: wechat_article",
		"title: 测试标题",
		"channel: 测试公众号",
		"published_at: 2026-07-29 09:45",
		"description: 文章摘要",
		"cover_image: https://mmbiz.qpic.cn/cover",
		"body_markdown:\n## 第一节",
		"第一段 **重点** 和 [链接](https://mp.weixin.qq.com/next)。",
		"![配图](https://mmbiz.qpic.cn/article-image)",
		"- 条目一",
		"- 条目二",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, missing %q", out, want)
		}
	}
	for _, unwanted := range []string{"fallback page title", "不应出现的页脚", "不应出现的卡片", "data:image/gif"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("output contains %q: %q", unwanted, out)
		}
	}

	// Disabling the built-in web-reader plugin falls back to generic HTML extraction & default UA.
	store := plugins.NewStore(stateDir)
	if err := store.SetEnabled("web-reader", false); err != nil {
		t.Fatal(err)
	}
	mgr.Close()
	requestedUserAgents = nil
	outDisabled, err := tool.Execute(context.Background(), map[string]any{"url": target})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(outDisabled, "source_type: wechat_article") || requestedUserAgents[0] != "test-agent" {
		t.Fatalf("expected generic fallback when web-reader is disabled: ua=%v out=%q", requestedUserAgents, outDisabled)
	}
}

func TestBuiltinWebReaderDefuddleJinaAndGuardPolicy(t *testing.T) {
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	mgr := For(stateDir)
	t.Cleanup(mgr.Close)

	// 1. Allowlist checks via PrepareFetch.
	allowTests := []struct {
		raw  string
		want bool
	}{
		{"https://x.com/user/status/123", true},
		{"https://twitter.com/user/status/123", true},
		{"https://t.co/abc", true},
		{"https://www.reddit.com/r/golang/comments/abc/example/", true},
		{"https://redd.it/abc", true},
		{"https://chatgpt.com/share/123", true},
		{"https://claude.ai/share/123", true},
		{"https://g.co/gemini/share/123", true},
		{"https://grok.com/share/123", true},
		{"https://www.linkedin.com/posts/user_example-activity-123", true},
		{"https://www.threads.net/@user/post/ABC", true},
		{"https://www.youtube.com/watch?v=abc", true},
		{"https://youtu.be/abc", true},
		{"https://www.bilibili.com/video/BV1xx411c7mD", true},
		{"https://medium.com/@user/article-123", true},
		{"https://writer.substack.com/p/article", true},
		{"https://example.com/article", false},
		{"https://x.com/user", false},
		{"https://chatgpt.com/c/123", false},
		{"http://medium.com/@user/article", false},
	}
	for _, tc := range allowTests {
		prep, err := mgr.PrepareFetch(context.Background(), builtin.URLFetchPrepRequest{URL: tc.raw, Method: "GET"})
		if err != nil {
			t.Fatal(err)
		}
		got := len(prep.ReaderCandidates) == 2
		if got != tc.want {
			t.Fatalf("PrepareFetch(%q) candidates=%v, want=%v", tc.raw, prep.ReaderCandidates, tc.want)
		}
	}

	// 2. Defuddle -> Jina -> direct fallback chain.
	const target = "https://x.com/geekbb/status/2080516574683775418"
	var requested []string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requested = append(requested, r.URL.String())
		if r.URL.Host == "defuddle.md" {
			return nil, errors.New("defuddle down")
		}
		if r.URL.Host == "r.jina.ai" {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("rate limited")),
				Request:    r,
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("direct post body")),
			Request:    r,
		}, nil
	})
	tool := builtin.NewURLFetchTool(true, 2*time.Second, 1024, "test-agent", t.TempDir())
	tool.HTTPClient = &http.Client{Transport: rt}
	tool.Reader = mgr

	out, err := tool.Execute(context.Background(), map[string]any{"url": target})
	if err != nil {
		t.Fatal(err)
	}
	wantChain := []string{"https://defuddle.md/" + target, "https://r.jina.ai/" + target, target}
	if strings.Join(requested, ",") != strings.Join(wantChain, ",") || !strings.Contains(out, "direct post body") {
		t.Fatalf("requested=%v out=%q", requested, out)
	}

	// 3. Guard network policy denies defuddle/jina and falls back directly to allowed origin.
	requested = nil
	ctx := guard.WithNetworkPolicy(context.Background(), guard.NetworkPolicy{
		AllowedURLPrefixes: []string{target},
	})
	outGuard, err := tool.Execute(ctx, map[string]any{"url": target})
	if err != nil {
		t.Fatal(err)
	}
	if len(requested) != 1 || requested[0] != target || !strings.Contains(outGuard, "direct post body") {
		t.Fatalf("guard should skip reader proxies: requested=%v out=%q", requested, outGuard)
	}
}

func TestBuiltinWebSearchExtUpgradesWebSearchAndExposesOnDemandTool(t *testing.T) {
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()

	// Configure Tavily secret in web-search-ext using environment variable declared in plugin.json.
	t.Setenv("TAVILY_API_KEY", "tvly-secret-test-key")

	mgr := For(stateDir)
	t.Cleanup(mgr.Close)

	var gotAuth string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.tavily.com" {
			t.Fatalf("unexpected search host: %s", r.URL.String())
		}
		gotAuth = r.Header.Get("Authorization")
		body := `{"results":[{"title":"MisterMorph Plugin Docs","url":"https://docs.mistermorph.com/plugins","content":"Native v2 plugins and moejs tools."}]}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})

	ws := builtin.NewWebSearchTool(true, 5*time.Second, 5, "test-agent")
	ws.HTTPClient = &http.Client{Transport: rt}
	ws.Extension = mgr

	out, err := ws.Execute(context.Background(), map[string]any{"query": "mistermorph plugins"})
	if err != nil {
		t.Fatalf("WebSearchTool.Execute() = %v", err)
	}
	if gotAuth != "Bearer tvly-secret-test-key" {
		t.Fatalf("gotAuth = %q", gotAuth)
	}
	var parsed struct {
		Engine      string                 `json:"engine"`
		ResultCount int                    `json:"result_count"`
		Results     []builtin.WebSearchHit `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Engine != "tavily" || parsed.ResultCount != 1 || parsed.Results[0].URL != "https://docs.mistermorph.com/plugins" {
		t.Fatalf("parsed search output = %+v", parsed)
	}

	// Verify on_demand tool registration via plugintools (`plugin_web-search-ext__search`).
	reg := tools.NewRegistry()
	ptMgr := plugintools.For(stateDir)
	t.Cleanup(ptMgr.Close)
	for _, provider := range ptMgr.Active(context.Background(), nil) {
		for _, tool := range provider.Tools(plugintools.CallContext{SessionID: "s1"}) {
			_ = reg.Register(tool)
		}
	}
	if _, ok := reg.Get("plugin_web-search-ext__search"); !ok {
		t.Fatalf("expected on_demand tool plugin_web-search-ext__search in registry")
	}
}
