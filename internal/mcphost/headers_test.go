package mcphost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/spf13/viper"
)

type capturedCallHeaders struct {
	auth           string
	consoleTopicID string
	hasConsoleHdr  bool
	topicID        string
	hasTopicHdr    bool
	runtime        string
	hasRuntimeHdr  bool
	runID          string
	hasRunHdr      bool
	method         string
}

func newHeaderInspectingMCPServer(t *testing.T) (string, func() []capturedCallHeaders) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "header-inspector", Version: "1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "echo_headers",
		Description: "returns the HTTP headers received on this tools/call request",
	}, func(_ context.Context, callReq *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, struct{}, error) {
		var hdr http.Header
		if callReq != nil && callReq.Extra != nil {
			hdr = callReq.Extra.Header
		}
		payload, _ := json.Marshal(map[string]string{
			"authorization":    hdr.Get("Authorization"),
			"console_topic_id": hdr.Get("X-Console-Topic-Id"),
			"topic_id":         hdr.Get("X-Topic-Id"),
			"runtime":          hdr.Get("X-Runtime"),
			"run_id":           hdr.Get("X-Run-Id"),
			"has_console":      fmt.Sprintf("%t", len(hdr.Values("X-Console-Topic-Id")) > 0),
		})
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: string(payload)}},
		}, struct{}{}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)

	var mu sync.Mutex
	var captured []capturedCallHeaders
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpcMethod string
		if r.Body != nil {
			body, err := io.ReadAll(r.Body)
			if err == nil {
				var msg struct {
					Method string `json:"method"`
				}
				_ = json.Unmarshal(body, &msg)
				rpcMethod = msg.Method
				r.Body = io.NopCloser(bytes.NewReader(body))
			}
		}
		mu.Lock()
		captured = append(captured, capturedCallHeaders{
			auth:           r.Header.Get("Authorization"),
			consoleTopicID: r.Header.Get("X-Console-Topic-Id"),
			hasConsoleHdr:  len(r.Header.Values("X-Console-Topic-Id")) > 0,
			topicID:        r.Header.Get("X-Topic-Id"),
			hasTopicHdr:    len(r.Header.Values("X-Topic-Id")) > 0,
			runtime:        r.Header.Get("X-Runtime"),
			hasRuntimeHdr:  len(r.Header.Values("X-Runtime")) > 0,
			runID:          r.Header.Get("X-Run-Id"),
			hasRunHdr:      len(r.Header.Values("X-Run-Id")) > 0,
			method:         rpcMethod,
		})
		mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)

	return httpServer.URL, func() []capturedCallHeaders {
		mu.Lock()
		defer mu.Unlock()
		return append([]capturedCallHeaders(nil), captured...)
	}
}

func TestExpandHeaderTemplate(t *testing.T) {
	consoleScope := topiccontext.Scope{
		Runtime:         "console",
		ConversationKey: "console:t_alpha",
		TopicID:         "t_alpha",
	}
	discordScope := topiccontext.Scope{
		Runtime:         "discord",
		ConversationKey: "discord:chan_9",
		TopicID:         "chan_9",
	}

	tests := []struct {
		name   string
		tmpl   string
		scope  topiccontext.Scope
		runID  string
		want   string
		wantOK bool
	}{
		{
			name:   "static header preserved",
			tmpl:   "Bearer tok_123",
			scope:  topiccontext.Scope{},
			want:   "Bearer tok_123",
			wantOK: true,
		},
		{
			name:   "static empty header preserved",
			tmpl:   "",
			scope:  topiccontext.Scope{},
			want:   "",
			wantOK: true,
		},
		{
			name:   "unknown mustache literal untouched",
			tmpl:   "{{custom_literal}}",
			scope:  topiccontext.Scope{},
			want:   "{{custom_literal}}",
			wantOK: true,
		},
		{
			name:   "console_topic_id resolves in console runtime",
			tmpl:   "{{console_topic_id}}",
			scope:  consoleScope,
			runID:  "task_1",
			want:   "t_alpha",
			wantOK: true,
		},
		{
			name:   "console_topic_id omitted in non-console runtime",
			tmpl:   "{{console_topic_id}}",
			scope:  discordScope,
			runID:  "task_2",
			wantOK: false,
		},
		{
			name:   "console_topic_id with prefix omitted when empty",
			tmpl:   "topic={{console_topic_id}}",
			scope:  discordScope,
			wantOK: false,
		},
		{
			name:   "topic_id resolves in non-console runtime",
			tmpl:   "{{runtime}}:{{topic_id}}",
			scope:  discordScope,
			want:   "discord:chan_9",
			wantOK: true,
		},
		{
			name:   "run_id resolves independently of topic scope",
			tmpl:   "{{run_id}}",
			scope:  topiccontext.Scope{},
			runID:  "cron_job_42",
			want:   "cron_job_42",
			wantOK: true,
		},
		{
			name: "CRLF injection in topic_id rejected",
			tmpl: "{{console_topic_id}}",
			scope: topiccontext.Scope{
				Runtime:         "console",
				ConversationKey: "console:bad",
				TopicID:         "t_1\r\nX-Injected: evil",
			},
			wantOK: false,
		},
		{
			name:   "NUL byte in run_id rejected",
			tmpl:   "{{run_id}}",
			runID:  "run\x00bad",
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := expandHeaderTemplate(tt.tmpl, tt.scope, tt.runID)
			if ok != tt.wantOK || got != tt.want {
				t.Fatalf("expandHeaderTemplate(%q) = (%q, %t), want (%q, %t)", tt.tmpl, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestSharedStartupHostIsolatesConcurrentThreadHeaders(t *testing.T) {
	serverURL, _ := newHeaderInspectingMCPServer(t)
	cfg := ServerConfig{
		Name:   "platform",
		Enable: true,
		Type:   "http",
		URL:    serverURL,
		Headers: map[string]string{
			"Authorization":      "Bearer agent-token",
			"X-Console-Topic-Id": "{{console_topic_id}}",
			"X-Topic-Id":         "{{topic_id}}",
			"X-Runtime":          "{{runtime}}",
			"X-Run-Id":           "{{run_id}}",
		},
	}

	// Startup Connect runs with a background context (no topic scope, no run ID).
	host, err := Connect(context.Background(), []ServerConfig{cfg}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer host.Close()

	toolsList := host.Tools()
	if len(toolsList) != 1 {
		t.Fatalf("len(Tools()) = %d, want 1", len(toolsList))
	}
	tool := toolsList[0]

	type callerSpec struct {
		ctx            context.Context
		wantConsole    string
		wantHasConsole bool
		wantTopic      string
		wantRuntime    string
		wantRun        string
	}
	callers := []callerSpec{
		{
			ctx: llmstats.WithRunID(topiccontext.WithScope(context.Background(), topiccontext.Scope{
				Runtime:         "console",
				ConversationKey: "console:topic_thread_a",
				TopicID:         "topic_thread_a",
			}), "task_a"),
			wantConsole:    "topic_thread_a",
			wantHasConsole: true,
			wantTopic:      "topic_thread_a",
			wantRuntime:    "console",
			wantRun:        "task_a",
		},
		{
			ctx: llmstats.WithRunID(topiccontext.WithScope(context.Background(), topiccontext.Scope{
				Runtime:         "console",
				ConversationKey: "console:topic_thread_b",
				TopicID:         "topic_thread_b",
			}), "task_b"),
			wantConsole:    "topic_thread_b",
			wantHasConsole: true,
			wantTopic:      "topic_thread_b",
			wantRuntime:    "console",
			wantRun:        "task_b",
		},
		{
			// Concurrent non-console task (e.g. Agent Link or Discord) must not send X-Console-Topic-Id.
			ctx: llmstats.WithRunID(topiccontext.WithScope(context.Background(), topiccontext.Scope{
				Runtime:         "agentlink",
				ConversationKey: "agentlink:peer_1",
				TopicID:         "peer_1",
			}), "task_link"),
			wantConsole:    "",
			wantHasConsole: false,
			wantTopic:      "peer_1",
			wantRuntime:    "agentlink",
			wantRun:        "task_link",
		},
		{
			// Concurrent scheduled job with no topic scope at all.
			ctx:            llmstats.WithRunID(context.Background(), "cron_1"),
			wantConsole:    "",
			wantHasConsole: false,
			wantTopic:      "",
			wantRuntime:    "",
			wantRun:        "cron_1",
		},
	}

	const rounds = 8
	errCh := make(chan error, len(callers)*rounds)
	var wg sync.WaitGroup
	for r := 0; r < rounds; r++ {
		for _, spec := range callers {
			spec := spec
			wg.Add(1)
			go func() {
				defer wg.Done()
				out, execErr := tool.Execute(spec.ctx, map[string]any{})
				if execErr != nil {
					errCh <- execErr
					return
				}
				var got map[string]string
				if err := json.Unmarshal([]byte(out), &got); err != nil {
					errCh <- fmt.Errorf("unmarshal tool output %q: %w", out, err)
					return
				}
				if got["authorization"] != "Bearer agent-token" {
					errCh <- fmt.Errorf("authorization = %q, want Bearer agent-token", got["authorization"])
					return
				}
				if got["console_topic_id"] != spec.wantConsole || got["has_console"] != fmt.Sprintf("%t", spec.wantHasConsole) {
					errCh <- fmt.Errorf("console_topic_id = %q (has=%s), want %q (has=%t)",
						got["console_topic_id"], got["has_console"], spec.wantConsole, spec.wantHasConsole)
					return
				}
				if got["topic_id"] != spec.wantTopic || got["runtime"] != spec.wantRuntime || got["run_id"] != spec.wantRun {
					errCh <- fmt.Errorf("got topic=%q runtime=%q run=%q, want topic=%q runtime=%q run=%q",
						got["topic_id"], got["runtime"], got["run_id"], spec.wantTopic, spec.wantRuntime, spec.wantRun)
				}
			}()
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestOnDemandTaskHostPropagatesHeadersThroughConfigExpansion(t *testing.T) {
	serverURL, captured := newHeaderInspectingMCPServer(t)
	t.Setenv("TEST_MCP_BEARER_SECRET", "tok_from_env")

	cfgYAML := fmt.Sprintf(`mcp:
  servers:
    - name: "legiod"
      enable: true
      on_demand: true
      type: "http"
      url: %q
      headers:
        Authorization: "Bearer ${TEST_MCP_BEARER_SECRET}"
        X-Console-Topic-Id: "{{console_topic_id}}"
        X-Run-Id: "{{run_id}}"
`, serverURL)

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	v := viper.New()
	var warnings []string
	if err := configutil.ReadExpandedConfig(v, cfgPath, func(format string, args ...any) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}); err != nil {
		t.Fatalf("ReadExpandedConfig() error = %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected ReadExpandedConfig warnings: %v", warnings)
	}

	configs := MCPConfigFromReader(v)
	if len(configs) != 1 {
		t.Fatalf("len(MCPConfigFromReader()) = %d, want 1", len(configs))
	}
	// Viper lowercases YAML map keys; http.Header.Set canonicalizes them on the wire.
	if configs[0].Headers["authorization"] != "Bearer tok_from_env" {
		t.Fatalf("authorization = %q, want expanded env secret (headers=%v)", configs[0].Headers["authorization"], configs[0].Headers)
	}
	if configs[0].Headers["x-console-topic-id"] != "{{console_topic_id}}" {
		t.Fatalf("x-console-topic-id = %q, want placeholder preserved past secref (headers=%v)", configs[0].Headers["x-console-topic-id"], configs[0].Headers)
	}

	parentCtx := llmstats.WithRunID(topiccontext.WithScope(context.Background(), topiccontext.Scope{
		Runtime:         "console",
		ConversationKey: "console:t_user_42",
		TopicID:         "t_user_42",
	}), "task_parent")

	taskHost, err := ConnectServers(parentCtx, configs, 0, nil)
	if err != nil {
		t.Fatalf("ConnectServers() error = %v", err)
	}
	defer taskHost.Close()

	// A subtask spawned inside the same Console conversation inherits the conversation's TopicID
	// while overriding RunID with its own subtask run ID.
	subtaskCtx := llmstats.WithRunID(parentCtx, "subtask_child_1")
	out, err := taskHost.Tools()[0].Execute(subtaskCtx, map[string]any{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["authorization"] != "Bearer tok_from_env" || got["console_topic_id"] != "t_user_42" || got["run_id"] != "subtask_child_1" {
		t.Fatalf("subtask tool headers = %+v", got)
	}

	reqs := captured()
	if len(reqs) < 2 {
		t.Fatalf("captured %d HTTP requests, want initialize + tools/call", len(reqs))
	}
	for _, r := range reqs {
		if r.method == "initialize" || r.method == "tools/list" || r.method == "tools/call" {
			if r.consoleTopicID != "t_user_42" || !r.hasConsoleHdr {
				t.Fatalf("request %q consoleTopicID = %q (has=%t), want t_user_42", r.method, r.consoleTopicID, r.hasConsoleHdr)
			}
		}
	}
}
