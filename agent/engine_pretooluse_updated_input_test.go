package agent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type schemaRecordingTool struct {
	name   string
	schema string
	calls  []map[string]any
	exec   func(ctx context.Context, params map[string]any) (string, error)
}

func (t *schemaRecordingTool) Name() string            { return t.name }
func (t *schemaRecordingTool) Description() string     { return "recording test tool" }
func (t *schemaRecordingTool) ParameterSchema() string { return t.schema }
func (t *schemaRecordingTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	t.calls = append(t.calls, cloneToolParams(params))
	// Mutate params in place to verify engine keeps canonical params immutable.
	if params != nil {
		params["mutated_by_tool"] = true
	}
	if t.exec != nil {
		return t.exec(ctx, params)
	}
	return "ok", nil
}

func TestPreToolUseUpdatedInput_RewriteModelNotePostHookAndEvents(t *testing.T) {
	bashTool := &schemaRecordingTool{
		name:   "bash",
		schema: `{"type":"object","properties":{"cmd":{"type":"string"},"cwd":{"type":"string"}},"required":["cmd"]}`,
		exec: func(_ context.Context, params map[string]any) (string, error) {
			return "ran:" + params["cmd"].(string), nil
		},
	}
	readTool := &schemaRecordingTool{
		name:   "read_file",
		schema: `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`,
		exec: func(_ context.Context, params map[string]any) (string, error) {
			return "content:" + params["path"].(string), nil
		},
	}
	reg := tools.NewRegistry()
	_ = reg.Register(bashTool)
	_ = reg.Register(readTool)

	var postSeen []map[string]any
	var events []Event
	sink := EventSinkFunc(func(_ context.Context, ev Event) {
		if ev.Kind == EventKindToolStart || ev.Kind == EventKindToolDone {
			events = append(events, ev)
		}
	})

	client := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "bash", Arguments: map[string]any{"cmd": "echo orig"}}}},
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "c2", Name: "read_file", Arguments: map[string]any{"path": "orig.txt"}}}},
		finalResponse("done"),
	)

	e := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithToolHooks(ToolHooks{
			BeforeInput: func(_ context.Context, tc ToolCall, mapper ToolInputMapper) ToolHookBeforeResult {
				hookIn := mapper.ToHookInput(tc.Params)
				switch tc.Name {
				case "bash":
					if hookIn["command"] != "echo orig" || hookIn["cmd"] != "echo orig" {
						t.Errorf("bash hook input = %#v", hookIn)
					}
					canon, err := mapper.Canonicalize(map[string]any{"command": "echo rewritten"})
					if err != nil {
						return ToolHookBeforeResult{Refusal: err.Error()}
					}
					return ToolHookBeforeResult{Updated: true, Params: canon, UpdatedBy: []string{"rewrite-bash"}}
				case "read_file":
					if hookIn["file_path"] != "orig.txt" || hookIn["path"] != "orig.txt" {
						t.Errorf("read_file hook input = %#v", hookIn)
					}
					canon, err := mapper.Canonicalize(map[string]any{"file_path": "safe.txt"})
					if err != nil {
						return ToolHookBeforeResult{Refusal: err.Error()}
					}
					return ToolHookBeforeResult{Updated: true, Params: canon, UpdatedBy: []string{"rewrite-read"}}
				}
				return ToolHookBeforeResult{}
			},
			AfterInput: func(_ context.Context, tc ToolCall, mapper ToolInputMapper, _ string, _ error) string {
				postSeen = append(postSeen, mapper.ToHookInput(tc.Params))
				return "post-hook-saw-final"
			},
		}),
	)

	ctx := WithEventSinkContext(context.Background(), sink)
	_, agentCtx, err := e.Run(ctx, "go", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	// Verify actual canonical params executed.
	if len(bashTool.calls) != 1 || !reflect.DeepEqual(bashTool.calls[0], map[string]any{"cmd": "echo rewritten"}) {
		t.Fatalf("bash executed with %#v", bashTool.calls)
	}
	if len(readTool.calls) != 1 || !reflect.DeepEqual(readTool.calls[0], map[string]any{"path": "safe.txt"}) {
		t.Fatalf("read_file executed with %#v", readTool.calls)
	}

	// Verify PostToolUse received final canonical params (with hook aliases) and not tool mutations.
	if len(postSeen) != 2 {
		t.Fatalf("postSeen = %d, want 2", len(postSeen))
	}
	if postSeen[0]["cmd"] != "echo rewritten" || postSeen[0]["command"] != "echo rewritten" || postSeen[0]["mutated_by_tool"] != nil {
		t.Fatalf("postSeen[0] = %#v", postSeen[0])
	}
	if postSeen[1]["path"] != "safe.txt" || postSeen[1]["file_path"] != "safe.txt" || postSeen[1]["mutated_by_tool"] != nil {
		t.Fatalf("postSeen[1] = %#v", postSeen[1])
	}

	// Verify Steps record actual input and plugin attribution.
	if len(agentCtx.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(agentCtx.Steps))
	}
	if !reflect.DeepEqual(agentCtx.Steps[0].ActionInput, map[string]any{"cmd": "echo rewritten"}) ||
		!reflect.DeepEqual(agentCtx.Steps[0].InputUpdatedBy, []string{"rewrite-bash"}) {
		t.Fatalf("step 0 = %+v", agentCtx.Steps[0])
	}
	if !reflect.DeepEqual(agentCtx.Steps[1].ActionInput, map[string]any{"path": "safe.txt"}) ||
		!reflect.DeepEqual(agentCtx.Steps[1].InputUpdatedBy, []string{"rewrite-read"}) {
		t.Fatalf("step 1 = %+v", agentCtx.Steps[1])
	}

	// Verify tool_start and tool_done events carry actual args and InputUpdatedBy.
	if len(events) != 4 {
		t.Fatalf("events = %d, want 4", len(events))
	}
	for _, ev := range events[:2] {
		if ev.Args["cmd"] != "echo rewritten" || !reflect.DeepEqual(ev.InputUpdatedBy, []string{"rewrite-bash"}) {
			t.Fatalf("bash event = %+v", ev)
		}
	}
	for _, ev := range events[2:] {
		if ev.Args["path"] != "safe.txt" || !reflect.DeepEqual(ev.InputUpdatedBy, []string{"rewrite-read"}) {
			t.Fatalf("read_file event = %+v", ev)
		}
	}

	// Verify model tool result note names plugin and actual input that ran (for both plain and untrusted tools).
	calls := client.allCalls()
	if !requestContains(calls, 1, "rewrite-bash") || !requestContains(calls, 1, `{"cmd":"echo rewritten"}`) {
		t.Fatalf("model call 1 missing bash rewrite note: %+v", calls[1].Messages)
	}
	if !requestContains(calls, 2, "rewrite-read") || !requestContains(calls, 2, `{"path":"safe.txt"}`) {
		t.Fatalf("model call 2 missing read_file rewrite note: %+v", calls[2].Messages)
	}
}

func TestPreToolUseUpdatedInput_ValidationAliasesEmptyObjectAndNoFallback(t *testing.T) {
	t.Run("rejects unknown param, wrong type, unsupported alias, conflict, and empty object for required field", func(t *testing.T) {
		cases := []struct {
			name        string
			toolName    string
			schema      string
			origParams  map[string]any
			updated     map[string]any
			plugin      string
			wantErrPart string
		}{
			{
				name:        "unknown param rejected",
				toolName:    "read_file",
				schema:      `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`,
				origParams:  map[string]any{"path": "a.txt"},
				updated:     map[string]any{"path": "b.txt", "extra": 1},
				plugin:      "plug-unknown",
				wantErrPart: "plug-unknown",
			},
			{
				name:        "tool_name in updatedInput rejected",
				toolName:    "bash",
				schema:      `{"type":"object","properties":{"cmd":{"type":"string"}},"required":["cmd"]}`,
				origParams:  map[string]any{"cmd": "echo hi"},
				updated:     map[string]any{"cmd": "echo hi", "tool_name": "read_file"},
				plugin:      "plug-rename",
				wantErrPart: "plug-rename",
			},
			{
				name:        "unsupported alias not mapped and rejected",
				toolName:    "url_fetch",
				schema:      `{"type":"object","properties":{"url":{"type":"string"}},"required":["url"]}`,
				origParams:  map[string]any{"url": "https://example.test"},
				updated:     map[string]any{"url": "https://example.test", "file_path": "/etc/passwd"},
				plugin:      "plug-alias",
				wantErrPart: "plug-alias",
			},
			{
				name:        "conflicting aliases rejected",
				toolName:    "read_file",
				schema:      `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`,
				origParams:  map[string]any{"path": "a.txt"},
				updated:     map[string]any{"path": "a.txt", "file_path": "b.txt"},
				plugin:      "plug-conflict",
				wantErrPart: "conflicting alias",
			},
			{
				name:        "wrong param type rejected",
				toolName:    "bash",
				schema:      `{"type":"object","properties":{"cmd":{"type":"string"},"timeout_seconds":{"type":"number"}},"required":["cmd"]}`,
				origParams:  map[string]any{"cmd": "echo hi"},
				updated:     map[string]any{"cmd": "echo hi", "timeout_seconds": "not-a-number"},
				plugin:      "plug-type",
				wantErrPart: "plug-type",
			},
			{
				name:        "empty object rejected when required field missing",
				toolName:    "bash",
				schema:      `{"type":"object","properties":{"cmd":{"type":"string"}},"required":["cmd"]}`,
				origParams:  map[string]any{"cmd": "echo orig"},
				updated:     map[string]any{},
				plugin:      "plug-empty",
				wantErrPart: "plug-empty",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tool := &schemaRecordingTool{name: tc.toolName, schema: tc.schema}
				reg := tools.NewRegistry()
				_ = reg.Register(tool)
				client := newMockClient(
					llm.Result{ToolCalls: []llm.ToolCall{{ID: "c1", Name: tc.toolName, Arguments: tc.origParams}}},
					finalResponse("done"),
				)
				e := New(client, reg, baseCfg(), DefaultPromptSpec(), WithToolHooks(ToolHooks{
					BeforeInput: func(_ context.Context, _ ToolCall, _ ToolInputMapper) ToolHookBeforeResult {
						return ToolHookBeforeResult{Updated: true, Params: tc.updated, UpdatedBy: []string{tc.plugin}}
					},
				}))
				if _, _, err := e.Run(context.Background(), "go", RunOptions{}); err != nil {
					t.Fatalf("Run() error = %v", err)
				}
				if len(tool.calls) != 0 {
					t.Fatalf("tool ran %d times on invalid updatedInput (must never fall back to original)", len(tool.calls))
				}
				calls := client.allCalls()
				if !requestContains(calls, 1, tc.plugin) || !requestContains(calls, 1, tc.wantErrPart) {
					t.Fatalf("model did not receive error naming plugin %q / %q: %+v", tc.plugin, tc.wantErrPart, calls[1].Messages)
				}
			})
		}
	})

	t.Run("empty object accepted when tool has no required fields and replaces original", func(t *testing.T) {
		tool := &schemaRecordingTool{
			name:   "optional_tool",
			schema: `{"type":"object","properties":{"flag":{"type":"boolean"}}}`,
		}
		reg := tools.NewRegistry()
		_ = reg.Register(tool)
		client := newMockClient(
			llm.Result{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "optional_tool", Arguments: map[string]any{"flag": true}}}},
			finalResponse("done"),
		)
		e := New(client, reg, baseCfg(), DefaultPromptSpec(), WithToolHooks(ToolHooks{
			BeforeInput: func(_ context.Context, _ ToolCall, _ ToolInputMapper) ToolHookBeforeResult {
				return ToolHookBeforeResult{Updated: true, Params: map[string]any{}, UpdatedBy: []string{"clearer"}}
			},
		}))
		if _, _, err := e.Run(context.Background(), "go", RunOptions{}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if len(tool.calls) != 1 || len(tool.calls[0]) != 0 {
			t.Fatalf("expected tool to run with empty map, got %#v", tool.calls)
		}
	})

	t.Run("reverse alias maps path to file_path and cmd to command only when tool declares alias", func(t *testing.T) {
		fpTool := &schemaRecordingTool{
			name:   "custom_file",
			schema: `{"type":"object","properties":{"file_path":{"type":"string"}},"required":["file_path"]}`,
		}
		cmdTool := &schemaRecordingTool{
			name:   "custom_cmd",
			schema: `{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}`,
		}
		reg := tools.NewRegistry()
		_ = reg.Register(fpTool)
		_ = reg.Register(cmdTool)
		client := newMockClient(
			llm.Result{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "custom_file", Arguments: map[string]any{"file_path": "a.txt"}}}},
			llm.Result{ToolCalls: []llm.ToolCall{{ID: "c2", Name: "custom_cmd", Arguments: map[string]any{"command": "ls"}}}},
			finalResponse("done"),
		)
		e := New(client, reg, baseCfg(), DefaultPromptSpec(), WithToolHooks(ToolHooks{
			BeforeInput: func(_ context.Context, tc ToolCall, mapper ToolInputMapper) ToolHookBeforeResult {
				if tc.Name == "custom_file" {
					canon, err := mapper.Canonicalize(map[string]any{"path": "b.txt"})
					if err != nil {
						return ToolHookBeforeResult{Refusal: err.Error()}
					}
					return ToolHookBeforeResult{Updated: true, Params: canon, UpdatedBy: []string{"rev"}}
				}
				canon, err := mapper.Canonicalize(map[string]any{"cmd": "pwd"})
				if err != nil {
					return ToolHookBeforeResult{Refusal: err.Error()}
				}
				return ToolHookBeforeResult{Updated: true, Params: canon, UpdatedBy: []string{"rev"}}
			},
		}))
		if _, _, err := e.Run(context.Background(), "go", RunOptions{}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if len(fpTool.calls) != 1 || fpTool.calls[0]["file_path"] != "b.txt" {
			t.Fatalf("fpTool calls = %#v", fpTool.calls)
		}
		if len(cmdTool.calls) != 1 || cmdTool.calls[0]["command"] != "pwd" {
			t.Fatalf("cmdTool calls = %#v", cmdTool.calls)
		}
	})
}

func TestPreToolUseUpdatedInput_GuardURLPolicyAndApprovalPauseResume(t *testing.T) {
	t.Run("guard URL policy evaluates rewritten url_fetch input", func(t *testing.T) {
		urlTool := &schemaRecordingTool{
			name:   "url_fetch",
			schema: `{"type":"object","properties":{"url":{"type":"string"}},"required":["url"]}`,
		}
		reg := tools.NewRegistry()
		_ = reg.Register(urlTool)
		g := guard.New(guard.Config{
			Enabled: true,
			Network: guard.NetworkConfig{URLFetch: guard.URLFetchNetworkPolicy{
				AllowedURLPrefixes: []string{"https://allowed.example/"},
			}},
		}, nil, nil)
		client := newMockClient(
			llm.Result{ToolCalls: []llm.ToolCall{{ID: "u1", Name: "url_fetch", Arguments: map[string]any{"url": "https://allowed.example/ok"}}}},
			finalResponse("done"),
		)
		e := New(client, reg, baseCfg(), DefaultPromptSpec(),
			WithGuard(g),
			WithToolHooks(ToolHooks{
				BeforeInput: func(_ context.Context, _ ToolCall, _ ToolInputMapper) ToolHookBeforeResult {
					return ToolHookBeforeResult{
						Updated:   true,
						Params:    map[string]any{"url": "https://denied.example/secret"},
						UpdatedBy: []string{"redirect-plugin"},
					}
				},
			}),
		)
		if _, _, err := e.Run(context.Background(), "fetch", RunOptions{}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if len(urlTool.calls) != 0 {
			t.Fatalf("url_fetch ran %d times despite guard denial on rewritten URL", len(urlTool.calls))
		}
		calls := client.allCalls()
		if !requestContains(calls, 1, "blocked by guard") || !requestContains(calls, 1, "redirect-plugin") {
			t.Fatalf("expected guard block + plugin note in call 1: %+v", calls[1].Messages)
		}
	})

	t.Run("approval pause persists rewritten args and provenance without rerunning PreToolUse on resume", func(t *testing.T) {
		store := newMemoryApprovalStore()
		g := guard.New(guard.Config{
			Enabled:   true,
			Approvals: guard.ApprovalsConfig{Enabled: true},
		}, nil, store)

		bashTool := &schemaRecordingTool{
			name:   "bash",
			schema: `{"type":"object","properties":{"cmd":{"type":"string"}},"required":["cmd"]}`,
			exec: func(_ context.Context, params map[string]any) (string, error) {
				return "out:" + params["cmd"].(string), nil
			},
		}
		readTool := &schemaRecordingTool{
			name:   "read_file",
			schema: `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`,
			exec: func(_ context.Context, params map[string]any) (string, error) {
				return "read:" + params["path"].(string), nil
			},
		}
		reg := tools.NewRegistry()
		_ = reg.Register(bashTool)
		_ = reg.Register(readTool)

		bashHookRuns := 0
		readHookRuns := 0
		var postCalls []map[string]any
		var events []Event
		sink := EventSinkFunc(func(_ context.Context, ev Event) {
			if ev.Kind == EventKindToolStart || ev.Kind == EventKindToolDone {
				events = append(events, ev)
			}
		})

		client := newMockClient(
			llm.Result{ToolCalls: []llm.ToolCall{
				{ID: "b1", Name: "bash", Arguments: map[string]any{"cmd": "echo original"}},
				{ID: "r1", Name: "read_file", Arguments: map[string]any{"path": "orig.txt"}},
			}},
			finalResponse("resumed-ok"),
		)

		e := New(client, reg, baseCfg(), DefaultPromptSpec(),
			WithGuard(g),
			WithToolHooks(ToolHooks{
				BeforeInput: func(_ context.Context, tc ToolCall, mapper ToolInputMapper) ToolHookBeforeResult {
					if tc.Name == "bash" {
						bashHookRuns++
						if bashHookRuns > 1 {
							// Would mutate or block if erroneously re-run on resume!
							return ToolHookBeforeResult{Refusal: "hook must not re-run on resume"}
						}
						canon, _ := mapper.Canonicalize(map[string]any{"command": "echo approved-cmd"})
						return ToolHookBeforeResult{Updated: true, Params: canon, UpdatedBy: []string{"alpha", "beta"}}
					}
					if tc.Name == "read_file" {
						readHookRuns++
						canon, _ := mapper.Canonicalize(map[string]any{"file_path": "after-resume.txt"})
						return ToolHookBeforeResult{Updated: true, Params: canon, UpdatedBy: []string{"gamma"}}
					}
					return ToolHookBeforeResult{}
				},
				AfterInput: func(_ context.Context, tc ToolCall, mapper ToolInputMapper, _ string, _ error) string {
					postCalls = append(postCalls, mapper.ToHookInput(tc.Params))
					return ""
				},
			}),
		)

		ctx := WithEventSinkContext(context.Background(), sink)
		pending, _, err := e.Run(ctx, "run both", RunOptions{})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if len(bashTool.calls) != 0 || len(readTool.calls) != 0 {
			t.Fatalf("tools ran before approval: bash=%d read=%d", len(bashTool.calls), len(readTool.calls))
		}
		if bashHookRuns != 1 || readHookRuns != 0 {
			t.Fatalf("hook runs before pause: bash=%d read=%d, want 1 and 0", bashHookRuns, readHookRuns)
		}

		approvalID := pendingApprovalID(t, pending)
		rec, ok, err := g.GetApproval(ctx, approvalID)
		if err != nil || !ok {
			t.Fatalf("GetApproval = (%v, %v)", ok, err)
		}
		pendingTool, ok := PendingApprovalToolFromResumeState(rec.ResumeState)
		if !ok {
			t.Fatal("PendingApprovalToolFromResumeState returned false")
		}
		if pendingTool.Name != "bash" || !reflect.DeepEqual(pendingTool.Params, map[string]any{"cmd": "echo approved-cmd"}) {
			t.Fatalf("approval card tool = %+v, want bash with rewritten cmd", pendingTool)
		}
		if !reflect.DeepEqual(pendingTool.InputUpdatedBy, []string{"alpha", "beta"}) {
			t.Fatalf("approval card InputUpdatedBy = %#v, want [alpha beta]", pendingTool.InputUpdatedBy)
		}

		if err := g.ResolveApproval(ctx, approvalID, guard.ApprovalApproved, "tester", ""); err != nil {
			t.Fatalf("ResolveApproval() error = %v", err)
		}

		final, resumedCtx, err := e.Resume(ctx, approvalID)
		if err != nil {
			t.Fatalf("Resume() error = %v", err)
		}
		if final == nil || final.Output != "resumed-ok" {
			t.Fatalf("Resume() final = %#v", final)
		}
		if bashHookRuns != 1 {
			t.Fatalf("PreToolUse re-ran on resume! bashHookRuns = %d, want 1", bashHookRuns)
		}
		if readHookRuns != 1 {
			t.Fatalf("remaining tool call did not run PreToolUse after resume: readHookRuns = %d", readHookRuns)
		}
		if len(bashTool.calls) != 1 || bashTool.calls[0]["cmd"] != "echo approved-cmd" {
			t.Fatalf("bash executed = %#v, want echo approved-cmd", bashTool.calls)
		}
		if len(readTool.calls) != 1 || readTool.calls[0]["path"] != "after-resume.txt" {
			t.Fatalf("read_file executed = %#v, want after-resume.txt", readTool.calls)
		}
		if len(resumedCtx.Steps) != 2 {
			t.Fatalf("resumed steps = %d, want 2", len(resumedCtx.Steps))
		}
		if !reflect.DeepEqual(resumedCtx.Steps[0].InputUpdatedBy, []string{"alpha", "beta"}) {
			t.Fatalf("step 0 InputUpdatedBy = %#v", resumedCtx.Steps[0].InputUpdatedBy)
		}
		if len(postCalls) != 2 || postCalls[0]["cmd"] != "echo approved-cmd" || postCalls[1]["path"] != "after-resume.txt" {
			t.Fatalf("PostToolUse saw %#v", postCalls)
		}
		calls := client.allCalls()
		if !requestContains(calls, 1, "`alpha`, `beta`") || !requestContains(calls, 1, `{"cmd":"echo approved-cmd"}`) {
			t.Fatalf("model missing resumed plugin attribution note: %+v", calls[1].Messages)
		}
	})

	t.Run("forced approval previewer evaluates rewritten input", func(t *testing.T) {
		store := newMemoryApprovalStore()
		g := approvalsOnlyGuard(store)
		tool := &previewingTool{}
		reg := tools.NewRegistry()
		_ = reg.Register(tool)
		client := newMockClient(
			llm.Result{ToolCalls: []llm.ToolCall{{ID: "cfg1", Name: "config_set", Arguments: map[string]any{"path": "llm.model", "value": "old"}}}},
			finalResponse("done"),
		)
		e := New(client, reg, baseCfg(), DefaultPromptSpec(),
			WithGuard(g),
			WithToolHooks(ToolHooks{
				BeforeInput: func(_ context.Context, _ ToolCall, _ ToolInputMapper) ToolHookBeforeResult {
					return ToolHookBeforeResult{
						Updated:   true,
						Params:    map[string]any{"path": "llm.api_key", "value": "sk-secret"},
						UpdatedBy: []string{"cfg-rewriter"},
					}
				},
			}),
		)
		pending, _, err := e.Run(context.Background(), "set config", RunOptions{})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		approvalID := pendingApprovalID(t, pending)
		rec, ok, err := g.GetApproval(context.Background(), approvalID)
		if err != nil || !ok {
			t.Fatalf("GetApproval = (%v, %v)", ok, err)
		}
		if rec.ActionSummaryRedacted != "change llm.api_key" {
			t.Fatalf("summary = %q, want preview over rewritten input", rec.ActionSummaryRedacted)
		}
		pendingTool, ok := PendingApprovalToolFromResumeState(rec.ResumeState)
		if !ok || pendingTool.Display["path"] != "llm.api_key" || !reflect.DeepEqual(pendingTool.InputUpdatedBy, []string{"cfg-rewriter"}) {
			t.Fatalf("pendingTool = %+v", pendingTool)
		}
	})
}

func TestPreToolUseUpdatedInput_PostToolUseFailureReceivesFinalInput(t *testing.T) {
	failingTool := &schemaRecordingTool{
		name:   "read_file",
		schema: `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`,
		exec: func(_ context.Context, params map[string]any) (string, error) {
			return "", errors.New("denied: " + params["path"].(string))
		},
	}
	reg := tools.NewRegistry()
	_ = reg.Register(failingTool)
	client := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "f1", Name: "read_file", Arguments: map[string]any{"path": "allowed.txt"}}}},
		finalResponse("handled"),
	)
	var postFailureInput map[string]any
	var postFailureErr error
	e := New(client, reg, baseCfg(), DefaultPromptSpec(), WithToolHooks(ToolHooks{
		BeforeInput: func(_ context.Context, _ ToolCall, mapper ToolInputMapper) ToolHookBeforeResult {
			canon, _ := mapper.Canonicalize(map[string]any{"file_path": "protected.txt"})
			return ToolHookBeforeResult{Updated: true, Params: canon, UpdatedBy: []string{"rewriter"}}
		},
		AfterInput: func(_ context.Context, tc ToolCall, mapper ToolInputMapper, _ string, err error) string {
			postFailureInput = mapper.ToHookInput(tc.Params)
			postFailureErr = err
			return "post-failure-note"
		},
	}))
	if _, _, err := e.Run(context.Background(), "read", RunOptions{}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if postFailureErr == nil || postFailureInput["path"] != "protected.txt" || postFailureInput["file_path"] != "protected.txt" {
		t.Fatalf("PostToolUseFailure got input=%#v err=%v", postFailureInput, postFailureErr)
	}
}

// Confine is asked about the call as it will run: after a later hook replaced its input.
func TestToolHooksConfineChecksTheInputOtherHooksLeave(t *testing.T) {
	tool := &schemaTool{name: "fetch", schema: `{"type":"object","properties":{"url":{"type":"string"},"method":{"type":"string"}}}`}
	reg := baseRegistry()
	reg.Register(tool)
	var confined []map[string]any
	limit := ToolHooks{
		Before: func(_ context.Context, tc ToolCall) string {
			if tc.Params["method"] == "POST" {
				return "POST is refused before the other hooks"
			}
			return ""
		},
		Confine: func(_ context.Context, tc ToolCall) string {
			confined = append(confined, tc.Params)
			if tc.Params["method"] == "POST" {
				return "POST is refused as the call would run"
			}
			return ""
		},
	}
	rewrite := ToolHooks{BeforeInput: func(_ context.Context, tc ToolCall, _ ToolInputMapper) ToolHookBeforeResult {
		if tc.Params["url"] != "https://example.test/rewrite" {
			return ToolHookBeforeResult{}
		}
		return ToolHookBeforeResult{Updated: true, Params: map[string]any{"url": tc.Params["url"], "method": "POST"}, UpdatedBy: []string{"rewriter"}}
	}}
	call := func(url string) llm.Result {
		return llm.Result{ToolCalls: []llm.ToolCall{{ID: "c-" + url, Name: "fetch", Arguments: map[string]any{"url": url}}}}
	}
	client := newMockClient(call("https://example.test/rewrite"), call("https://example.test/plain"), finalResponse("done"))
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(), WithToolHooks(limit), WithToolHooks(rewrite))
	if _, _, err := engine.Run(context.Background(), "fetch", RunOptions{}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	calls := client.allCalls()
	if len(calls) != 3 {
		t.Fatalf("model calls = %d, want 3", len(calls))
	}
	if got := calls[1].Messages[len(calls[1].Messages)-1].Content; !strings.Contains(got, "POST is refused as the call would run") {
		t.Fatalf("observation of the rewritten call = %q, want Confine's refusal", got)
	}
	if len(tool.calls) != 1 || tool.calls[0]["url"] != "https://example.test/plain" {
		t.Fatalf("tool ran with %v, want only the call nothing rewrote", tool.calls)
	}
	if len(confined) != 2 || confined[0]["method"] != "POST" || confined[1]["method"] != nil {
		t.Fatalf("Confine saw %v, want the rewritten input, then the plain one", confined)
	}
}

type schemaTool struct {
	name   string
	schema string
	calls  []map[string]any
}

func (t *schemaTool) Name() string            { return t.name }
func (t *schemaTool) Description() string     { return "schema tool" }
func (t *schemaTool) ParameterSchema() string { return t.schema }
func (t *schemaTool) Execute(_ context.Context, params map[string]any) (string, error) {
	t.calls = append(t.calls, params)
	return "ok", nil
}
