package builtin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type fetchedRequest struct {
	method string
	body   string
}

func newRecordingFetchServer(t *testing.T) (*httptest.Server, func() []fetchedRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []fetchedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, fetchedRequest{method: r.Method, body: string(body)})
		mu.Unlock()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("launch notes"))
	}))
	t.Cleanup(server.Close)
	return server, func() []fetchedRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]fetchedRequest(nil), seen...)
	}
}

// The reads url_fetch runs without a body: GET and HEAD, also when the model fills the body
// parameter in with nothing.
func TestURLFetchTool_BodilessReads(t *testing.T) {
	cases := []struct {
		name       string
		params     map[string]any
		wantMethod string
		wantBody   bool
	}{
		{name: "GET", params: map[string]any{}, wantMethod: "GET", wantBody: true},
		{name: "GET with an empty body", params: map[string]any{"method": "get", "body": ""}, wantMethod: "GET", wantBody: true},
		{name: "GET with a null body", params: map[string]any{"method": "GET", "body": nil}, wantMethod: "GET", wantBody: true},
		{name: "GET with a null method", params: map[string]any{"method": nil}, wantMethod: "GET", wantBody: true},
		{name: "GET with an empty method", params: map[string]any{"method": " "}, wantMethod: "GET", wantBody: true},
		{name: "HEAD", params: map[string]any{"method": "HEAD"}, wantMethod: "HEAD"},
		{name: "HEAD with an empty body", params: map[string]any{"method": "head", "body": ""}, wantMethod: "HEAD"},
		{name: "DELETE with an empty body", params: map[string]any{"method": "DELETE", "body": ""}, wantMethod: "DELETE", wantBody: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, seen := newRecordingFetchServer(t)
			tool := NewURLFetchTool(true, 5*time.Second, 1024, "test-agent", t.TempDir())
			params := map[string]any{"url": server.URL + "/notes"}
			for k, v := range tc.params {
				params[k] = v
			}
			out, err := tool.Execute(context.Background(), params)
			if err != nil {
				t.Fatalf("Execute() error = %v (out=%q)", err, out)
			}
			got := seen()
			if len(got) != 1 || got[0].method != tc.wantMethod || got[0].body != "" {
				t.Fatalf("server saw %+v, want one %s without a body", got, tc.wantMethod)
			}
			for _, want := range []string{"method: " + tc.wantMethod, "status: 200", "content_type: text/plain"} {
				if !strings.Contains(out, want) {
					t.Errorf("output misses %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "launch notes") != tc.wantBody {
				t.Fatalf("output carries the body = %v, want %v:\n%s", !tc.wantBody, tc.wantBody, out)
			}
		})
	}
}

func TestURLFetchTool_BodilessMethodsRefuseWhatTheyCannotDo(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{name: "GET with a body", params: map[string]any{"method": "GET", "body": "x=1"}, want: "request body is only supported for POST/PUT/PATCH"},
		{name: "GET with an object body", params: map[string]any{"body": map[string]any{}}, want: "request body is only supported for POST/PUT/PATCH"},
		{name: "HEAD with a body", params: map[string]any{"method": "HEAD", "body": "x=1"}, want: "request body is only supported for POST/PUT/PATCH"},
		{name: "HEAD with a download path", params: map[string]any{"method": "HEAD", "download_path": "a.bin"}, want: "download_path is not supported with HEAD"},
		{name: "an unknown method", params: map[string]any{"method": "TRACE"}, want: "unsupported method: TRACE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, seen := newRecordingFetchServer(t)
			cacheDir := t.TempDir()
			tool := NewURLFetchTool(true, 5*time.Second, 1024, "test-agent", cacheDir)
			params := map[string]any{"url": server.URL + "/notes"}
			for k, v := range tc.params {
				params[k] = v
			}
			out, err := tool.Execute(context.Background(), params)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Execute() = %q, %v; want an error with %q", out, err, tc.want)
			}
			if got := seen(); len(got) != 0 {
				t.Fatalf("server saw %+v, want no request", got)
			}
			if entries, _ := os.ReadDir(cacheDir); len(entries) != 0 {
				t.Fatalf("the file cache dir has %d entries, want none", len(entries))
			}
		})
	}
}

// A POST keeps its body, an empty one too.
func TestURLFetchTool_EmptyBodyStaysABodyOnPOST(t *testing.T) {
	server, seen := newRecordingFetchServer(t)
	tool := NewURLFetchTool(true, 5*time.Second, 1024, "test-agent", t.TempDir())
	if out, err := tool.Execute(context.Background(), map[string]any{"url": server.URL, "method": "POST", "body": ""}); err != nil {
		t.Fatalf("Execute() error = %v (out=%q)", err, out)
	}
	if got := seen(); len(got) != 1 || got[0].method != "POST" {
		t.Fatalf("server saw %+v, want one POST", got)
	}
}
