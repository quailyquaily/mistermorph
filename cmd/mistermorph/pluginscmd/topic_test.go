package pluginscmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/localconsole"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

func TestPluginsTopicCLIAgainstLocalConsoleServer(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv(plugins.EnvStateDir, stateDir)

	const authToken = "test-console-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+authToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runtime/plugins/orchestration/topics":
			var req plugins.OrchestrationCreateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Plugin != "board" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":  plugins.ErrCodeCapabilityNotDeclared,
					"error": "plugin does not declare orchestration",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(plugins.OrchestrationCreateResponse{
				TopicID:      "top-1",
				SessionID:    "console:top-1",
				TaskID:       "tsk-1",
				WorkspaceDir: req.Workspace,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/runtime/plugins/orchestration/send":
			var req plugins.OrchestrationSendRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Plugin != "board" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":  plugins.ErrCodeCapabilityNotDeclared,
					"error": "plugin does not declare orchestration",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(plugins.OrchestrationSendResponse{
				Delivered: false,
				Reason:    "settling",
				State:     "done",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/runtime/plugins/orchestration/status":
			var req plugins.OrchestrationStatusRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			sessions := map[string]plugins.OrchestrationSessionStatus{}
			for _, s := range req.Sessions {
				sessions[s] = plugins.OrchestrationSessionStatus{Exists: true, State: "idle"}
			}
			_ = json.NewEncoder(w).Encode(plugins.OrchestrationStatusResponse{Sessions: sessions})
		case r.Method == http.MethodGet && r.URL.Path == "/runtime/plugins/orchestration/messages":
			if r.URL.Query().Get("plugin") != "board" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":  plugins.ErrCodeCapabilityNotDeclared,
					"error": "plugin does not declare orchestration",
				})
				return
			}
			switch r.URL.Query().Get("session_id") {
			case "console:truncated":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"session_id":"console:truncated","messages":[{"role":"assistant","text":"incomplete`))
				return
			case "console:large":
				msgs := make([]plugins.OrchestrationMessage, 100)
				chunk := strings.Repeat("四字节🙂", 2500)
				for i := range msgs {
					msgs[i] = plugins.OrchestrationMessage{
						Role:      "assistant",
						Text:      chunk,
						CreatedAt: "2026-12-28T00:00:00Z",
					}
				}
				_ = json.NewEncoder(w).Encode(plugins.OrchestrationReadResponse{
					SessionID: "console:large",
					Messages:  msgs,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(plugins.OrchestrationReadResponse{
				SessionID: r.URL.Query().Get("session_id"),
				Messages: []plugins.OrchestrationMessage{
					{Role: "user", Text: "hello", CreatedAt: "2026-12-28T00:00:00Z"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/runtime/plugins/orchestration/stop":
			_ = json.NewEncoder(w).Encode(plugins.OrchestrationStopResponse{Stopped: true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	if err := localconsole.Save(stateDir, localconsole.Connection{
		URL:   srv.URL + "/runtime",
		Token: authToken,
	}); err != nil {
		t.Fatalf("localconsole.Save: %v", err)
	}

	runCLI := func(args ...string) (string, error) {
		cmd := New()
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs(append([]string{"topic"}, args...))
		err := cmd.Execute()
		return strings.TrimSpace(stdout.String()), err
	}

	// Default plugin from $MORPH_PLUGIN_NAME.
	t.Setenv(plugins.EnvPluginName, "board")

	out, err := runCLI("create", "--title", "Worker 1", "--workspace", "/repo", "--task", "audit")
	if err != nil {
		t.Fatalf("topic create: %v", err)
	}
	var createRes plugins.OrchestrationCreateResponse
	if err := json.Unmarshal([]byte(out), &createRes); err != nil || createRes.SessionID != "console:top-1" || createRes.TaskID != "tsk-1" {
		t.Fatalf("create JSON = %q, parsed = %+v, err = %v", out, createRes, err)
	}

	out, err = runCLI("send", "--session", "console:top-1", "--only-if-idle-ms", "4000", "wake up")
	if err != nil {
		t.Fatalf("topic send: %v", err)
	}
	var sendRes plugins.OrchestrationSendResponse
	if err := json.Unmarshal([]byte(out), &sendRes); err != nil || sendRes.Delivered || sendRes.Reason != "settling" {
		t.Fatalf("send JSON = %q, parsed = %+v, err = %v", out, sendRes, err)
	}

	out, err = runCLI("status", "console:top-1")
	if err != nil {
		t.Fatalf("topic status: %v", err)
	}
	var statusRes plugins.OrchestrationStatusResponse
	if err := json.Unmarshal([]byte(out), &statusRes); err != nil || !statusRes.Sessions["console:top-1"].Exists {
		t.Fatalf("status JSON = %q, parsed = %+v, err = %v", out, statusRes, err)
	}

	out, err = runCLI("read", "console:top-1", "--limit", "5")
	if err != nil {
		t.Fatalf("topic read: %v", err)
	}
	var readRes plugins.OrchestrationReadResponse
	if err := json.Unmarshal([]byte(out), &readRes); err != nil || len(readRes.Messages) != 1 || readRes.Messages[0].Text != "hello" {
		t.Fatalf("read JSON = %q, parsed = %+v, err = %v", out, readRes, err)
	}

	out, err = runCLI("stop", "console:top-1")
	if err != nil {
		t.Fatalf("topic stop: %v", err)
	}
	var stopRes plugins.OrchestrationStopResponse
	if err := json.Unmarshal([]byte(out), &stopRes); err != nil || !stopRes.Stopped {
		t.Fatalf("stop JSON = %q, parsed = %+v, err = %v", out, stopRes, err)
	}

	// Capability refusal passthrough (403 capability_not_declared) writes nothing to stdout and returns code in error.
	out, err = runCLI("create", "--plugin", "unauthorized-plugin", "--title", "Should Fail")
	if err == nil {
		t.Fatal("expected capability_not_declared error, got nil")
	}
	if out != "" {
		t.Fatalf("expected clean empty stdout on refusal, got %q", out)
	}
	if !strings.Contains(err.Error(), plugins.ErrCodeCapabilityNotDeclared) {
		t.Fatalf("expected %q in error, got %v", plugins.ErrCodeCapabilityNotDeclared, err)
	}

	// Large >1.5 MiB 100-message read succeeds cleanly without 1 MiB truncation.
	out, err = runCLI("read", "console:large", "--limit", "100")
	if err != nil {
		t.Fatalf("topic read >1 MiB failed: %v", err)
	}
	var largeRes plugins.OrchestrationReadResponse
	if err := json.Unmarshal([]byte(out), &largeRes); err != nil || len(largeRes.Messages) != 100 {
		t.Fatalf("large read unmarshal err = %v, len = %d", err, len(largeRes.Messages))
	}

	// Truncated / malformed JSON response fails visibly with clean empty stdout instead of exiting 0.
	out, err = runCLI("read", "console:truncated", "--limit", "5")
	if err == nil {
		t.Fatal("expected error on truncated JSON response, got nil")
	}
	if out != "" {
		t.Fatalf("expected empty stdout on truncated JSON error, got %q", out)
	}
}
