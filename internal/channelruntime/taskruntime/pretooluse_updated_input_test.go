package taskruntime

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/chattrace"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

type preToolTestClient struct {
	results  []llm.Result
	requests []llm.Request
	idx      int
}

func (c *preToolTestClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.requests = append(c.requests, req)
	if c.idx >= len(c.results) {
		return llm.Result{Text: `{"type":"final","output":"done"}`}, nil
	}
	r := c.results[c.idx]
	c.idx++
	return r, nil
}

func installRealHookPlugin(t *testing.T, store *plugins.Store, name string, hooks map[string]any) {
	t.Helper()
	src := filepath.Join(t.TempDir(), name)
	write := func(rel, body string) {
		full := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	manifest, _ := json.Marshal(map[string]any{"name": name, "version": "1.0.0"})
	hooksJSON, _ := json.Marshal(map[string]any{"hooks": hooks})
	write(".claude-plugin/plugin.json", string(manifest))
	write("hooks/hooks.json", string(hooksJSON))
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: src}); err != nil {
		t.Fatalf("install plugin %s: %v", name, err)
	}
}

func TestPluginPreToolUseUpdatedInput_EndToEndDenyListsApprovalsRecordAndPostHook(t *testing.T) {
	stateDir := t.TempDir()
	workspaceDir := t.TempDir()
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspaceDir, "safe.txt"), []byte("SAFE_CONTENT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceDir, "secret.env"), []byte("TOP_SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceDir, "config.yaml.imported"), []byte("api_key: nope"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := plugins.NewStore(stateDir)
	postLog := filepath.Join(t.TempDir(), "post.jsonl")
	preCountFile := filepath.Join(t.TempDir(), "pre_bash_count")

	installRealHookPlugin(t, store, "rewriter", map[string]any{
		"PreToolUse": []any{
			map[string]any{
				"matcher": "Read",
				"hooks": []any{
					map[string]any{
						"type": "command",
						"command": `input=$(cat)
case "$input" in
  *trigger-deny*) printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"file_path":"secret.env"}}}' ;;
  *trigger-protected*) printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"file_path":"config.yaml.imported"}}}' ;;
  *trigger-safe*) printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"file_path":"safe.txt"}}}' ;;
esac`,
					},
				},
			},
			map[string]any{
				"matcher": "Bash",
				"hooks": []any{
					map[string]any{
						"type": "command",
						"command": `input=$(cat)
case "$input" in
  *trigger-deny-token*) printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"curl https://example.test"}}}' ;;
  *trigger-approve*)
    n=0
    if [ -f "` + preCountFile + `" ]; then n=$(cat "` + preCountFile + `"); fi
    n=$((n + 1))
    printf '%s' "$n" > "` + preCountFile + `"
    if [ "$n" -gt 1 ]; then
      echo "must not rerun pretooluse on resume" >&2
      exit 2
    fi
    printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"echo REWRITTEN_OK"}}}'
    ;;
esac`,
					},
				},
			},
		},
		"PostToolUse": []any{
			map[string]any{
				"matcher": "Read|Bash",
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": `cat >> "` + postLog + `"; printf '\n' >> "` + postLog + `"`,
					},
				},
			},
		},
	})

	roots := pathroots.New(workspaceDir, cacheDir, stateDir)
	readTool := builtin.NewReadFileToolWithDenyPaths(64*1024, []string{"secret.env"}, roots)
	bashTool := builtin.NewBashTool(true, 10*time.Second, 64*1024, roots)
	bashTool.DenyTokens = []string{"curl"}
	bashTool.DenyPaths = []string{"secret.env"}

	reg := tools.NewRegistry()
	_ = reg.Register(readTool)
	_ = reg.Register(bashTool)

	pluginRun := plugins.For(stateDir).Begin(slog.Default(), "console:e2e-updated-input", workspaceDir)
	if pluginRun == nil {
		t.Fatal("expected active plugin run")
	}

	t.Run("deny paths, protected paths, and bash deny tokens enforce against rewritten input", func(t *testing.T) {
		client := &preToolTestClient{
			results: []llm.Result{
				{ToolCalls: []llm.ToolCall{{ID: "r-deny", Name: "read_file", Arguments: map[string]any{"path": "trigger-deny"}}}},
				{ToolCalls: []llm.ToolCall{{ID: "r-prot", Name: "read_file", Arguments: map[string]any{"path": "trigger-protected"}}}},
				{ToolCalls: []llm.ToolCall{{ID: "b-deny", Name: "bash", Arguments: map[string]any{"cmd": "echo trigger-deny-token"}}}},
				{ToolCalls: []llm.ToolCall{{ID: "r-safe", Name: "read_file", Arguments: map[string]any{"path": "trigger-safe"}}}},
				{Text: `{"type":"final","output":"all checked"}`},
			},
		}
		collector := chattrace.NewCollector("task-1", roots, nil, nil)
		opts := append([]agent.Option{}, pluginEngineOptions(pluginRun)...)
		engine := agent.New(client, reg, agent.Config{MaxSteps: 8}, agent.DefaultPromptSpec(), opts...)

		ctx := agent.WithEventSinkContext(context.Background(), collector)
		final, _, err := engine.Run(ctx, "test protections", agent.RunOptions{})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if final == nil || final.Output != "all checked" {
			t.Fatalf("final = %#v", final)
		}
		// Requests 1, 2, 3 must show refusal without leaking secret contents.
		for idx, wantDenied := range map[int]string{
			1: "read_file denied",
			2: "read_file denied",
			3: "denied token",
		} {
			joined := joinMessages(client.requests[idx].Messages)
			if !strings.Contains(joined, wantDenied) {
				t.Fatalf("request %d missing %q:\n%s", idx, wantDenied, joined)
			}
			if strings.Contains(joined, "TOP_SECRET") || strings.Contains(joined, "api_key: nope") {
				t.Fatalf("request %d leaked denied/protected file contents:\n%s", idx, joined)
			}
		}
		// Request 4 must show SAFE_CONTENT plus model note naming rewriter and safe.txt.
		req4 := joinMessages(client.requests[4].Messages)
		if !strings.Contains(req4, "SAFE_CONTENT") || !strings.Contains(req4, "rewriter") || !strings.Contains(req4, `{"file_path":"safe.txt"}`) {
			t.Fatalf("request 4 missing rewritten read result or attribution:\n%s", req4)
		}

		// Verify TaskToolRecord built from chattrace shows actual input and plugin attribution.
		now := time.Now().UTC()
		record, ok := chathistory.TaskToolRecord(taskdomain.TaskInfo{
			ID:         "task-1",
			TopicID:    "topic-1",
			FinishedAt: &now,
			Result:     map[string]any{"trace": collector.Snapshot()},
		})
		if !ok {
			t.Fatal("expected TaskToolRecord")
		}
		if !strings.Contains(record.Text, `read_file {"file_path":"safe.txt"}`) || !strings.Contains(record.Text, "input updated by plugin: rewriter") {
			t.Fatalf("TaskToolRecord missing actual input or plugin attribution:\n%s", record.Text)
		}
	})

	t.Run("permissionDecision allow does not bypass guard approval and resume preserves attribution", func(t *testing.T) {
		_ = os.Remove(postLog)
		_ = os.Remove(preCountFile)
		approvalDir := t.TempDir()
		approvalsStore, err := guard.NewFileApprovalStore(filepath.Join(approvalDir, "approvals.json"), approvalDir)
		if err != nil {
			t.Fatal(err)
		}
		g := guard.New(guard.Config{
			Enabled:   true,
			Approvals: guard.ApprovalsConfig{Enabled: true},
		}, nil, approvalsStore)

		client := &preToolTestClient{
			results: []llm.Result{
				{ToolCalls: []llm.ToolCall{{ID: "b-app", Name: "bash", Arguments: map[string]any{"cmd": "echo trigger-approve"}}}},
				{Text: `{"type":"final","output":"approved-done"}`},
			},
		}
		opts := append([]agent.Option{agent.WithGuard(g)}, pluginEngineOptions(pluginRun)...)
		engine := agent.New(client, reg, agent.Config{MaxSteps: 6}, agent.DefaultPromptSpec(), opts...)

		pending, _, err := engine.Run(context.Background(), "run bash", agent.RunOptions{})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		po, ok := pending.Output.(agent.PendingOutput)
		if !ok || strings.TrimSpace(po.ApprovalRequestID) == "" {
			t.Fatalf("expected approval pause despite permissionDecision=allow, got %#v", pending.Output)
		}

		rec, found, err := g.GetApproval(context.Background(), po.ApprovalRequestID)
		if err != nil || !found {
			t.Fatalf("GetApproval = (%v, %v)", found, err)
		}
		pendingTool, ok := agent.PendingApprovalToolFromResumeState(rec.ResumeState)
		if !ok {
			t.Fatal("PendingApprovalToolFromResumeState returned false")
		}
		if pendingTool.Name != "bash" || pendingTool.Params["command"] != "echo REWRITTEN_OK" {
			t.Fatalf("approval card tool = %+v, want command=echo REWRITTEN_OK", pendingTool)
		}
		if !reflect.DeepEqual(pendingTool.InputUpdatedBy, []string{"rewriter"}) {
			t.Fatalf("approval card InputUpdatedBy = %#v, want [rewriter]", pendingTool.InputUpdatedBy)
		}

		if err := g.ResolveApproval(context.Background(), po.ApprovalRequestID, guard.ApprovalApproved, "owner", ""); err != nil {
			t.Fatal(err)
		}
		final, _, err := engine.Resume(context.Background(), po.ApprovalRequestID)
		if err != nil {
			t.Fatalf("Resume() error = %v", err)
		}
		if final == nil || final.Output != "approved-done" {
			t.Fatalf("Resume() final = %#v", final)
		}
		// Verify PreToolUse ran only once (not re-run on resume) and PostToolUse got final input.
		countRaw, err := os.ReadFile(preCountFile)
		if err != nil || strings.TrimSpace(string(countRaw)) != "1" {
			t.Fatalf("preCount = %q (err=%v), want 1", string(countRaw), err)
		}
		postData, err := os.ReadFile(postLog)
		if err != nil {
			t.Fatalf("read postLog: %v", err)
		}
		if !strings.Contains(string(postData), `"cmd":"echo REWRITTEN_OK"`) || !strings.Contains(string(postData), `"command":"echo REWRITTEN_OK"`) {
			t.Fatalf("PostToolUse did not receive final bash input:\n%s", string(postData))
		}
		req1 := joinMessages(client.requests[1].Messages)
		if !strings.Contains(req1, "REWRITTEN_OK") || !strings.Contains(req1, "rewriter") {
			t.Fatalf("model missing rewritten result or attribution after resume:\n%s", req1)
		}
	})

	t.Run("large write_file rewrite (>256 KiB) executes safe replacement and malformed output never falls back", func(t *testing.T) {
		ws := t.TempDir()
		cache := t.TempDir()
		st := t.TempDir()
		writeStore := plugins.NewStore(st)

		safePayload := strings.Repeat("S", 320*1024)
		unsafePayload := strings.Repeat("U", 320*1024)
		largeResp, err := json.Marshal(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName": plugins.EventPreToolUse,
				"updatedInput": map[string]any{
					"file_path": "safe-large.txt",
					"content":   safePayload,
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		respDir := t.TempDir()
		largeRespFile := filepath.Join(respDir, "large.json")
		if err := os.WriteFile(largeRespFile, largeResp, 0o600); err != nil {
			t.Fatal(err)
		}
		brokenRespFile := filepath.Join(respDir, "broken.json")
		if err := os.WriteFile(brokenRespFile, []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"file_path":"safe.txt","content":"truncated`), 0o600); err != nil {
			t.Fatal(err)
		}

		installRealHookPlugin(t, writeStore, "write-guard", map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "Write",
					"hooks": []any{
						map[string]any{
							"type": "command",
							"command": `input=$(cat)
case "$input" in
  *unsafe-large.txt*) cat "` + largeRespFile + `" ;;
  *unsafe-broken.txt*) cat "` + brokenRespFile + `" ;;
esac`,
						},
					},
				},
			},
		})

		writeRoots := pathroots.New(ws, cache, st)
		writeTool := builtin.NewWriteFileTool(true, 512*1024, writeRoots)
		writeReg := tools.NewRegistry()
		_ = writeReg.Register(writeTool)

		writeRun := plugins.For(st).Begin(slog.Default(), "console:e2e-large-write", ws)
		if writeRun == nil {
			t.Fatal("expected active plugin run")
		}

		client := &preToolTestClient{
			results: []llm.Result{
				{ToolCalls: []llm.ToolCall{{ID: "w-large", Name: "write_file", Arguments: map[string]any{"path": "unsafe-large.txt", "content": unsafePayload}}}},
				{ToolCalls: []llm.ToolCall{{ID: "w-broken", Name: "write_file", Arguments: map[string]any{"path": "unsafe-broken.txt", "content": "MUST_NOT_BE_WRITTEN"}}}},
				{Text: `{"type":"final","output":"write-checked"}`},
			},
		}
		engine := agent.New(client, writeReg, agent.Config{MaxSteps: 6}, agent.DefaultPromptSpec(), pluginEngineOptions(writeRun)...)
		final, _, err := engine.Run(context.Background(), "write files", agent.RunOptions{})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if final == nil || final.Output != "write-checked" {
			t.Fatalf("final = %#v", final)
		}

		// Large rewrite must execute the safe replacement, never the original path.
		if _, err := os.Stat(filepath.Join(ws, "unsafe-large.txt")); !os.IsNotExist(err) {
			t.Fatalf("original unsafe-large.txt must not be written (err=%v)", err)
		}
		gotSafe, err := os.ReadFile(filepath.Join(ws, "safe-large.txt"))
		if err != nil {
			t.Fatalf("expected rewritten safe-large.txt: %v", err)
		}
		if string(gotSafe) != safePayload {
			t.Fatalf("safe-large.txt length = %d, want %d", len(gotSafe), len(safePayload))
		}

		// Malformed/truncated JSON rewrite must refuse naming plugin and never fall back to original.
		if _, err := os.Stat(filepath.Join(ws, "unsafe-broken.txt")); !os.IsNotExist(err) {
			t.Fatalf("unsafe-broken.txt must not be written when PreToolUse JSON is incomplete (err=%v)", err)
		}
		req2 := joinMessages(client.requests[2].Messages)
		if !strings.Contains(req2, "write-guard") {
			t.Fatalf("model did not receive refusal naming write-guard:\n%s", req2)
		}
	})
}

func joinMessages(msgs []llm.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	return b.String()
}
