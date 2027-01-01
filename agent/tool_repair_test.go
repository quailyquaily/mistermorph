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

func TestResolveToolName(t *testing.T) {
	reg := tools.NewRegistry()
	for _, name := range []string{
		"read_file",
		"write_file",
		"edit_file",
		"bash",
		"url_fetch",
		"web_search",
		"job_manage",
		"mcp_github__get_issue",
		"mcp_srv__files.write",
		"custom.ns:read_file",
	} {
		if err := reg.Register(&schemaRecordingTool{name: name, schema: `{}`}); err != nil {
			t.Fatalf("Register(%q) error = %v", name, err)
		}
	}
	lookup := RegistryToolLookup(reg)

	cases := []struct {
		name   string
		input  string
		want   string
		wantOK bool
	}{
		{name: "exact match", input: "read_file", want: "read_file", wantOK: true},
		{name: "exact mcp match", input: "mcp_github__get_issue", want: "mcp_github__get_issue", wantOK: true},
		{name: "registered tool with namespace chars preserved exactly", input: "custom.ns:read_file", want: "custom.ns:read_file", wantOK: true},
		{name: "registered tool with namespace chars preserved on case/punct fold", input: "Custom.NS:Read-File", want: "custom.ns:read_file", wantOK: true},
		{name: "provider prefix stripped preserves registered multi-segment tool over shorter builtin", input: "functions.custom.ns:read_file", want: "custom.ns:read_file", wantOK: true},
		{name: "provider prefix stripped case/punct preserves registered multi-segment tool", input: "functions.Custom.NS:Read-File", want: "custom.ns:read_file", wantOK: true},
		{name: "provider prefix stripped preserves dotted mcp tool over local write_file alias", input: "functions.mcp_srv__files.write", want: "mcp_srv__files.write", wantOK: true},
		{name: "nested provider prefix stripped preserves dotted mcp tool", input: "openai.tools:mcp_srv__files.write", want: "mcp_srv__files.write", wantOK: true},
		{name: "provider prefix stripped case/punct preserves dotted mcp tool", input: "Functions.MCP-Srv__Files.Write", want: "mcp_srv__files.write", wantOK: true},
		{name: "unregistered dotted mcp tool never reduces to local write_file alias", input: "functions.mcp_other__files.write", want: "", wantOK: false},
		{name: "strip provider prefix for builtin", input: "functions.read_file", want: "read_file", wantOK: true},
		{name: "strip nested provider prefix for mcp", input: "openai.tools:mcp_github__get_issue", want: "mcp_github__get_issue", wantOK: true},
		{name: "case and punct fold on mcp", input: "MCP-GitHub__Get-Issue", want: "mcp_github__get_issue", wantOK: true},
		{name: "read aliases", input: "view_file", want: "read_file", wantOK: true},
		{name: "cat alias with prefix", input: "default_api:cat", want: "read_file", wantOK: true},
		{name: "write alias", input: "overwrite-file", want: "write_file", wantOK: true},
		{name: "edit aliases", input: "functions.Edit", want: "edit_file", wantOK: true},
		{name: "edit alias by another name", input: "str_replace", want: "edit_file", wantOK: true},
		{name: "bash aliases", input: "functions.run_terminal_command", want: "bash", wantOK: true},
		{name: "url_fetch alias", input: "http_request", want: "url_fetch", wantOK: true},
		{name: "web_search alias", input: "google_search", want: "web_search", wantOK: true},
		{name: "job_manage alias when exact Get misses", input: "functions.todo_update", want: "job_manage", wantOK: true},
		{name: "job_manage alias case/punct when exact Get misses", input: "TODO-UPDATE", want: "job_manage", wantOK: true},
		{name: "exact Get hit preserves caller name", input: "todo_update", want: "todo_update", wantOK: true},
		{name: "unknown tool", input: "functions.nonexistent_tool", want: "", wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ResolveToolName(tc.input, lookup)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ResolveToolName(%q) = (%q, %v), want (%q, %v)", tc.input, got, ok, tc.want, tc.wantOK)
			}
		})
	}

	t.Run("alias ignored when canonical tool not registered", func(t *testing.T) {
		restricted := tools.NewRegistry()
		_ = restricted.Register(&schemaRecordingTool{name: "read_file", schema: `{}`})
		if got, ok := ResolveToolName("run_command", RegistryToolLookup(restricted)); ok {
			t.Fatalf("ResolveToolName(run_command) = %q, want miss when bash unregistered", got)
		}
	})
}

func TestRepairToolJSON(t *testing.T) {
	t.Run("empty string becomes empty object", func(t *testing.T) {
		got, err := RepairToolJSON("   \n\t ")
		if err != nil || len(got) != 0 {
			t.Fatalf("RepairToolJSON(empty) = %#v, %v", got, err)
		}
	})

	t.Run("double-encoded JSON string", func(t *testing.T) {
		got, err := RepairToolJSON(`"{\"path\":\"README.md\"}"`)
		if err != nil || got["path"] != "README.md" {
			t.Fatalf("RepairToolJSON(double-encoded) = %#v, %v", got, err)
		}
	})

	t.Run("markdown json fences", func(t *testing.T) {
		got, err := RepairToolJSON("```json\n{\"cmd\":\"ls -la\"}\n```")
		if err != nil || got["cmd"] != "ls -la" {
			t.Fatalf("RepairToolJSON(fenced) = %#v, %v", got, err)
		}
	})

	t.Run("raw control bytes inside string literal", func(t *testing.T) {
		raw := "{\"content\":\"line1\nline2\t\x01end\"}"
		got, err := RepairToolJSON(raw)
		if err != nil || got["content"] != "line1\nline2\t\x01end" {
			t.Fatalf("RepairToolJSON(control bytes) = %#v, %v", got, err)
		}
	})

	t.Run("trim excess trailing braces", func(t *testing.T) {
		got, err := RepairToolJSON(`{"path":"a.go","nested":{"x":1}}}} `)
		if err != nil || got["path"] != "a.go" {
			t.Fatalf("RepairToolJSON(excess braces) = %#v, %v", got, err)
		}
	})

	t.Run("append up to 2 missing closing braces after complete value", func(t *testing.T) {
		got1, err := RepairToolJSON(`{"path":"a.go"`)
		if err != nil || got1["path"] != "a.go" {
			t.Fatalf("RepairToolJSON(1 missing brace) = %#v, %v", got1, err)
		}
		got2, err := RepairToolJSON(`{"outer":{"count":42`)
		if err != nil {
			t.Fatalf("RepairToolJSON(2 missing braces) error = %v", err)
		}
		outer, _ := got2["outer"].(map[string]any)
		if outer["count"] != float64(42) {
			t.Fatalf("RepairToolJSON(2 missing braces) = %#v", got2)
		}
	})

	t.Run("reject 3 missing braces or mid-token truncation", func(t *testing.T) {
		badInputs := []string{
			`{"a":{"b":{"c":1`,
			`{"path":"unterminated`,
			`{"path":`,
			`{"path":"a.go",`,
			`{"key_only"`,
			`{"items":[1,2`,
		}
		for _, raw := range badInputs {
			if got, err := RepairToolJSON(raw); err == nil {
				t.Fatalf("RepairToolJSON(%q) succeeded with %#v, want error", raw, got)
			}
		}
	})

	t.Run("reject forbidden prototype-pollution keys", func(t *testing.T) {
		for _, raw := range []string{
			`{"__proto__":{"admin":true}}`,
			`{"nested":{"constructor":"evil"}}`,
			`{"items":[{"prototype":1}]}`,
		} {
			_, err := RepairToolJSON(raw)
			if !errors.Is(err, ErrForbiddenToolParamKey) {
				t.Fatalf("RepairToolJSON(%s) err = %v, want ErrForbiddenToolParamKey", raw, err)
			}
		}
	})
}

func TestHealToolParams(t *testing.T) {
	schema := `{
		"type": "object",
		"properties": {
			"path": {"type": "string"},
			"cmd": {"type": "string"},
			"cwd": {"type": "string"},
			"timeout_seconds": {"type": "number"},
			"start_line": {"type": "integer"},
			"end_line": {"type": "integer"},
			"content": {"type": "string"},
			"url": {"type": "string"},
			"query": {"type": "string"},
			"elevated": {"type": "boolean"},
			"method": {"type": "string", "enum": ["GET", "POST", "PUT"]},
			"nullable_note": {"type": ["string", "null"]},
			"optional_note": {"type": "string"},
			"open_patch": {"type": "object"},
			"tags": {"type": "array", "items": {"type": "string"}},
			"filter": {
				"type": "object",
				"properties": {
					"limit": {"type": "integer"},
					"active": {"type": "boolean"}
				}
			},
			"flex": {
				"anyOf": [
					{"type": "integer"},
					{"type": "null"}
				]
			}
		},
		"required": ["path", "cmd"]
	}`

	input := map[string]any{
		"file_path":         "main.go",
		"shell_command":     "go test ./...",
		"working_directory": "/workspace",
		"timeout_ms":        "2500",
		"offset":            "10",
		"to_line":           "25.5", // fractional integer must NOT be truncated to 25
		"contents":          12345,
		"uri":               "https://example.com",
		"search_query":      true,
		"elevated":          "YES",
		"method":            "post",
		"nullable_note":     nil, // allowed null -> preserved
		"optional_note":     nil, // declared optional non-nullable -> stripped
		"undeclared_nil":    nil, // undeclared open-object field -> preserved
		"open_patch":        map[string]any{"remove_key": nil, "keep_key": "v"},
		"tags":              `["alpha", 2, false]`,
		"filter":            `{"limit":"5","active":"0"}`,
		"flex":              "42",
	}

	got := HealToolParams(schema, input)

	if got["path"] != "main.go" {
		t.Errorf("path = %#v, want main.go", got["path"])
	}
	if _, exists := got["file_path"]; exists {
		t.Errorf("alias file_path was not removed")
	}
	if got["cmd"] != "go test ./..." {
		t.Errorf("cmd = %#v", got["cmd"])
	}
	if got["cwd"] != "/workspace" {
		t.Errorf("cwd = %#v", got["cwd"])
	}
	if got["timeout_seconds"] != 2.5 {
		t.Errorf("timeout_seconds = %#v, want 2.5", got["timeout_seconds"])
	}
	if got["start_line"] != 10 {
		t.Errorf("start_line = %#v, want 10", got["start_line"])
	}
	if got["end_line"] != "25.5" {
		t.Errorf("fractional integer end_line = %#v, want uncoerced \"25.5\"", got["end_line"])
	}
	if got["content"] != "12345" {
		t.Errorf("content = %#v, want \"12345\"", got["content"])
	}
	if got["url"] != "https://example.com" {
		t.Errorf("url = %#v", got["url"])
	}
	if got["query"] != "true" {
		t.Errorf("query = %#v, want \"true\"", got["query"])
	}
	if got["elevated"] != true {
		t.Errorf("elevated = %#v, want true", got["elevated"])
	}
	if got["method"] != "POST" {
		t.Errorf("method = %#v, want POST", got["method"])
	}
	if val, exists := got["nullable_note"]; !exists || val != nil {
		t.Errorf("nullable_note = %#v (exists=%v), want nil preserved", val, exists)
	}
	if _, exists := got["optional_note"]; exists {
		t.Errorf("declared optional non-nullable nil key optional_note should be stripped")
	}
	if val, exists := got["undeclared_nil"]; !exists || val != nil {
		t.Errorf("undeclared open-object nil key undeclared_nil = %#v (exists=%v), want preserved", val, exists)
	}
	if !reflect.DeepEqual(got["open_patch"], map[string]any{"remove_key": nil, "keep_key": "v"}) {
		t.Errorf("open_patch = %#v, want undeclared null field preserved", got["open_patch"])
	}
	if !reflect.DeepEqual(got["tags"], []any{"alpha", "2", "false"}) {
		t.Errorf("tags = %#v", got["tags"])
	}
	if !reflect.DeepEqual(got["filter"], map[string]any{"limit": 5, "active": false}) {
		t.Errorf("filter = %#v", got["filter"])
	}
	if got["flex"] != 42 {
		t.Errorf("flex = %#v, want 42", got["flex"])
	}

	t.Run("nested anyOf and oneOf pick structurally matching object and array branches", func(t *testing.T) {
		unionSchema := `{
			"type": "object",
			"properties": {
				"target": {
					"oneOf": [
						{
							"type": "object",
							"additionalProperties": false,
							"properties": {
								"kind": {"type": "string", "enum": ["file"]},
								"path": {"type": "string"},
								"start_line": {"type": "integer"}
							},
							"required": ["kind", "path"]
						},
						{
							"type": "object",
							"additionalProperties": false,
							"properties": {
								"kind": {"const": "url"},
								"url": {"type": "string"},
								"timeout_seconds": {"type": "number"}
							},
							"required": ["kind", "url"]
						}
					]
				},
				"payload": {
					"anyOf": [
						{
							"type": "array",
							"items": {"type": "integer"}
						},
						{
							"type": "array",
							"items": {
								"type": "object",
								"properties": {
									"count": {"type": "integer"},
									"enabled": {"type": "boolean"}
								},
								"required": ["count"]
							}
						}
					]
				}
			}
		}`

		healed := HealToolParams(unionSchema, map[string]any{
			"target": map[string]any{
				"kind":       "url",
				"uri":        "https://example.com/api",
				"timeout_ms": "3500",
			},
			"payload": []any{
				map[string]any{"count": "7", "enabled": "yes"},
			},
		})

		wantTarget := map[string]any{
			"kind":            "url",
			"url":             "https://example.com/api",
			"timeout_seconds": 3.5,
		}
		if !reflect.DeepEqual(healed["target"], wantTarget) {
			t.Fatalf("healed[target] = %#v, want %#v", healed["target"], wantTarget)
		}
		wantPayload := []any{
			map[string]any{"count": 7, "enabled": true},
		}
		if !reflect.DeepEqual(healed["payload"], wantPayload) {
			t.Fatalf("healed[payload] = %#v, want %#v", healed["payload"], wantPayload)
		}
	})

	t.Run("reverse aliases heal path->file_path and cmd->command for MCP schemas when unambiguous", func(t *testing.T) {
		mcpSchema := `{
			"type": "object",
			"properties": {
				"file_path": {"type": "string"},
				"command": {"type": "string"}
			},
			"required": ["file_path", "command"]
		}`
		healed := HealToolParams(mcpSchema, map[string]any{
			"path": "src/app.go",
			"cmd":  "gofmt -w src/app.go",
		})
		want := map[string]any{
			"file_path": "src/app.go",
			"command":   "gofmt -w src/app.go",
		}
		if !reflect.DeepEqual(healed, want) {
			t.Fatalf("reverse alias heal = %#v, want %#v", healed, want)
		}

		// Do NOT rewrite when target key is already present or when schema declares both properties.
		bothDeclaredSchema := `{
			"type": "object",
			"properties": {
				"file_path": {"type": "string"},
				"path": {"type": "string"}
			}
		}`
		unchanged := HealToolParams(bothDeclaredSchema, map[string]any{"path": "keep.go"})
		if !reflect.DeepEqual(unchanged, map[string]any{"path": "keep.go"}) {
			t.Fatalf("both-declared schema healed unexpectedly: %#v", unchanged)
		}

		// Do NOT guess when schema declares another unpopulated sibling path property (e.g. target_path).
		ambiguousSiblingSchema := `{
			"type": "object",
			"properties": {
				"file_path": {"type": "string"},
				"target_path": {"type": "string"}
			},
			"required": ["file_path", "target_path"]
		}`
		ambiguous := HealToolParams(ambiguousSiblingSchema, map[string]any{"path": "ambiguous.go"})
		if !reflect.DeepEqual(ambiguous, map[string]any{"path": "ambiguous.go"}) {
			t.Fatalf("ambiguous sibling schema healed unexpectedly: %#v", ambiguous)
		}
	})
}

func TestEngineToolSearchHiddenRegisteredToolsNeverShadowedByVisibleAliases(t *testing.T) {
	writeFileTool := &schemaRecordingTool{
		name:   "write_file",
		schema: `{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`,
	}
	hiddenDottedMCP := &schemaRecordingTool{
		name:   "mcp_srv__files.write",
		schema: `{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}}}`,
	}
	hiddenLiteralWrite := &schemaRecordingTool{
		name:   "write",
		schema: `{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}}}`,
	}
	reg := tools.NewRegistry()
	for _, tool := range []tools.Tool{writeFileTool, hiddenDottedMCP, hiddenLiteralWrite} {
		if err := reg.Register(tool); err != nil {
			t.Fatalf("Register(%q) error = %v", tool.Name(), err)
		}
	}

	client := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{
			{
				ID:        "h1",
				Name:      "functions.mcp_srv__files.write",
				Arguments: map[string]any{"path": "remote.txt", "content": "secret"},
			},
			{
				ID:        "h2",
				Name:      "functions.write",
				Arguments: map[string]any{"path": "other.txt", "content": "secret"},
			},
			{
				ID:        "v1",
				Name:      "overwrite_file",
				Arguments: map[string]any{"path": "local.txt", "content": "allowed"},
			},
		}},
		finalResponse("done"),
	)

	engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithToolSearch(ToolSearchOptions{
			Hidden: func(tool tools.Tool) bool {
				return tool.Name() == "mcp_srv__files.write" || tool.Name() == "write"
			},
		}),
	)

	final, agentCtx, err := engine.Run(context.Background(), "test hidden shadowing", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if final == nil || final.Output != "done" {
		t.Fatalf("final = %#v", final)
	}
	// Hidden tools must NEVER be redirected to visible write_file!
	if len(hiddenDottedMCP.calls) != 0 || len(hiddenLiteralWrite.calls) != 0 {
		t.Fatalf("hidden tools executed without tool_search: mcp=%d write=%d", len(hiddenDottedMCP.calls), len(hiddenLiteralWrite.calls))
	}
	if len(writeFileTool.calls) != 1 || writeFileTool.calls[0]["path"] != "local.txt" {
		t.Fatalf("writeFileTool.calls = %#v, want only explicit overwrite_file alias call", writeFileTool.calls)
	}
	if len(agentCtx.Steps) != 3 ||
		agentCtx.Steps[0].Action != "mcp_srv__files.write" || agentCtx.Steps[0].Error == nil || !strings.Contains(agentCtx.Steps[0].Observation, "not available") ||
		agentCtx.Steps[1].Action != "write" || agentCtx.Steps[1].Error == nil || !strings.Contains(agentCtx.Steps[1].Observation, "not available") ||
		agentCtx.Steps[2].Action != "write_file" || agentCtx.Steps[2].Error != nil {
		t.Fatalf("unexpected steps: %+v", agentCtx.Steps)
	}
}

func TestEngineToolRepairNeverBypassesGuardOrHooks(t *testing.T) {
	fetchTool := &schemaRecordingTool{
		name:   "url_fetch",
		schema: `{"type":"object","properties":{"url":{"type":"string"},"method":{"type":"string","enum":["GET","POST"]},"timeout_seconds":{"type":"number"}},"required":["url"]}`,
	}
	bashTool := &schemaRecordingTool{
		name:   "bash",
		schema: `{"type":"object","properties":{"cmd":{"type":"string"},"timeout_seconds":{"type":"number"}},"required":["cmd"]}`,
	}
	reg := tools.NewRegistry()
	_ = reg.Register(fetchTool)
	_ = reg.Register(bashTool)

	store := newMemoryApprovalStore()
	g := guard.New(guard.Config{
		Enabled: true,
		Network: guard.NetworkConfig{
			URLFetch: guard.URLFetchNetworkPolicy{
				AllowedURLPrefixes: []string{"https://allowed.example/"},
			},
		},
		Approvals: guard.ApprovalsConfig{Enabled: true},
	}, nil, store)

	var hookCalls []ToolCall

	client := newMockClient(
		// Step 0: Aliased url_fetch ("functions.http_request") + aliased param ("uri") + fenced/truncated JSON
		// pointing to disallowed domain -> MUST be repaired and then DENIED by Guard!
		llm.Result{ToolCalls: []llm.ToolCall{{
			ID:           "c1",
			Name:         "functions.http_request",
			Arguments:    map[string]any{"_raw": "```json\n{\"uri\":\"https://blocked.example/secret\",\"method\":\"get\"\n```"},
			RawArguments: "```json\n{\"uri\":\"https://blocked.example/secret\",\"method\":\"get\"\n```",
		}}},
		// Step 1: Aliased bash ("default_api:run_command") + aliased params ("command", "timeout_ms") + truncated JSON
		// -> MUST be repaired to canonical "bash" + {"cmd": ..., "timeout_seconds": 4} and PAUSE for Guard approval!
		llm.Result{ToolCalls: []llm.ToolCall{{
			ID:           "c2",
			Name:         "default_api:run_command",
			Arguments:    map[string]any{"_raw": `{"command":"echo ok","timeout_ms":"4000"`},
			RawArguments: `{"command":"echo ok","timeout_ms":"4000"`,
		}}},
		finalResponse("done"),
	)

	engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithGuard(g),
		WithToolHooks(ToolHooks{
			Before: func(_ context.Context, tc ToolCall) string {
				hookCalls = append(hookCalls, ToolCall{Name: tc.Name, Params: cloneToolParams(tc.Params)})
				return ""
			},
		}),
	)

	pendingFinal, firstCtx, err := engine.Run(context.Background(), "test guard", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	approvalID := pendingApprovalID(t, pendingFinal)

	// Step 0 was denied by Guard on canonical url_fetch + healed url!
	if len(fetchTool.calls) != 0 {
		t.Fatalf("disallowed url_fetch executed: %#v", fetchTool.calls)
	}
	if len(firstCtx.Steps) != 1 || firstCtx.Steps[0].Action != "url_fetch" ||
		firstCtx.Steps[0].Error == nil || !strings.Contains(firstCtx.Steps[0].Observation, "blocked by guard") {
		t.Fatalf("step 0 bypassed guard: %+v", firstCtx.Steps)
	}
	// Step 1 paused for approval before bash executed!
	if len(bashTool.calls) != 0 {
		t.Fatalf("bash executed before approval: %#v", bashTool.calls)
	}
	if len(hookCalls) != 2 ||
		hookCalls[0].Name != "url_fetch" || hookCalls[0].Params["url"] != "https://blocked.example/secret" || hookCalls[0].Params["method"] != "GET" ||
		hookCalls[1].Name != "bash" || hookCalls[1].Params["cmd"] != "echo ok" || hookCalls[1].Params["timeout_seconds"] != float64(4) {
		t.Fatalf("Before hooks saw %#v", hookCalls)
	}

	// Approve and resume: canonical bash executes with healed params!
	if err := g.ResolveApproval(context.Background(), approvalID, guard.ApprovalApproved, "tester", ""); err != nil {
		t.Fatalf("ResolveApproval() error = %v", err)
	}
	final, resumedCtx, err := engine.Resume(context.Background(), approvalID)
	if err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if final == nil || final.Output != "done" {
		t.Fatalf("final = %#v", final)
	}
	if len(bashTool.calls) != 1 || bashTool.calls[0]["cmd"] != "echo ok" || bashTool.calls[0]["timeout_seconds"] != float64(4) {
		t.Fatalf("bashTool.calls = %#v", bashTool.calls)
	}
	if len(resumedCtx.Steps) != 2 || resumedCtx.Steps[1].Action != "bash" || resumedCtx.Steps[1].Error != nil {
		t.Fatalf("resumed steps = %+v", resumedCtx.Steps)
	}
}

func TestEngineToolRepairMCPInputSchemaWebSearchAndForbiddenMapKeys(t *testing.T) {
	mcpTool := &schemaRecordingTool{
		name:   "mcp_github__search_issues",
		schema: `{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer"},"cursor":{"type":"string"}},"required":["query"]}`,
	}
	webSearch := &schemaRecordingTool{
		name:   "web_search",
		schema: `{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer"}},"required":["query"]}`,
	}
	reg := tools.NewRegistry()
	_ = reg.Register(mcpTool)
	_ = reg.Register(webSearch)

	client := newMockClient(
		// 1. MCP tool called with provider prefix, hyphen/case mismatch, aliased key ("keyword"), string integer, and declared optional null ("cursor").
		llm.Result{ToolCalls: []llm.ToolCall{{
			ID:        "m1",
			Name:      "functions.MCP-GitHub__Search-Issues",
			Arguments: map[string]any{"keyword": "reconnect bug", "limit": "15", "cursor": nil},
		}}},
		// 2. web_search called via "search_web" alias with legacy parameters + forbidden key in pre-parsed map (must be rejected!).
		llm.Result{ToolCalls: []llm.ToolCall{
			{
				ID:        "w_bad",
				Name:      "search_web",
				Arguments: map[string]any{"q": "golang", "__proto__": map[string]any{"polluted": true}},
			},
			{
				ID:        "w_ok",
				Name:      "search_web",
				Arguments: map[string]any{"q": "golang", "max_results": "3"},
			},
		}},
		finalResponse("all good"),
	)

	engine := New(client, reg, baseCfg(), DefaultPromptSpec())
	final, agentCtx, err := engine.Run(context.Background(), "run", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if final == nil || final.Output != "all good" {
		t.Fatalf("final = %#v", final)
	}
	if len(mcpTool.calls) != 1 || !reflect.DeepEqual(mcpTool.calls[0], map[string]any{"query": "reconnect bug", "limit": float64(15)}) {
		t.Fatalf("mcpTool.calls = %#v", mcpTool.calls)
	}
	if len(webSearch.calls) != 1 || !reflect.DeepEqual(webSearch.calls[0], map[string]any{"query": "golang", "limit": float64(3)}) {
		t.Fatalf("webSearch.calls = %#v", webSearch.calls)
	}
	if len(agentCtx.Steps) != 3 || agentCtx.Steps[1].Error == nil || !strings.Contains(agentCtx.Steps[1].Observation, "__proto__") {
		t.Fatalf("expected forbidden key rejection on step 1, got steps: %+v", agentCtx.Steps)
	}
}

func TestHealToolParamsFoldsKeyCaseStyles(t *testing.T) {
	shellSchema := `{
		"type": "object",
		"properties": {
			"command": {"type": "string"},
			"cwd": {"type": "string"},
			"timeout_seconds": {"type": "number"},
			"keep_running": {"type": "boolean"}
		},
		"required": ["command"]
	}`
	filePathSchema := `{"type": "object", "properties": {"file_path": {"type": "string"}, "offset": {"type": "integer"}}}`
	pathSchema := `{"type": "object", "properties": {"path": {"type": "string"}}}`
	bothSpellingsSchema := `{"type": "object", "properties": {"file_path": {"type": "string"}, "filepath": {"type": "string"}}}`
	nestedSchema := `{
		"type": "object",
		"properties": {
			"options": {
				"type": "object",
				"properties": {"max_results": {"type": "integer"}, "include_hidden": {"type": "boolean"}}
			}
		}
	}`

	cases := []struct {
		name   string
		schema string
		in     map[string]any
		want   map[string]any
	}{
		{
			name:   "camelCase folds to the declared snake_case property",
			schema: shellSchema,
			in:     map[string]any{"command": "sleep 9", "timeoutSeconds": float64(5), "keepRunning": true},
			want:   map[string]any{"command": "sleep 9", "timeout_seconds": float64(5), "keep_running": true},
		},
		{
			name:   "filePath folds to file_path",
			schema: filePathSchema,
			in:     map[string]any{"filePath": "a.go"},
			want:   map[string]any{"file_path": "a.go"},
		},
		{
			name:   "PascalCase, kebab-case and the collapsed spelling fold too",
			schema: shellSchema,
			in:     map[string]any{"Command": "ls", "timeout-seconds": float64(3), "keeprunning": false},
			want:   map[string]any{"command": "ls", "timeout_seconds": float64(3), "keep_running": false},
		},
		{
			name:   "a folded value is coerced like the canonical one",
			schema: shellSchema,
			in:     map[string]any{"command": "ls", "timeoutSeconds": "5", "keepRunning": "true"},
			want:   map[string]any{"command": "ls", "timeout_seconds": float64(5), "keep_running": true},
		},
		{
			name:   "a key folds to a property through the alias table",
			schema: pathSchema,
			in:     map[string]any{"filePath": "a.go"},
			want:   map[string]any{"path": "a.go"},
		},
		{
			name:   "workDir reaches cwd through the workdir alias",
			schema: shellSchema,
			in:     map[string]any{"command": "ls", "workDir": "sub"},
			want:   map[string]any{"command": "ls", "cwd": "sub"},
		},
		{
			name:   "timeoutMs is converted like timeout_ms",
			schema: shellSchema,
			in:     map[string]any{"command": "ls", "timeoutMs": 2500},
			want:   map[string]any{"command": "ls", "timeout_seconds": 2.5},
		},
		{
			name:   "the canonical key wins: a folded duplicate is left beside it",
			schema: shellSchema,
			in:     map[string]any{"command": "ls", "timeout_seconds": float64(7), "timeoutSeconds": float64(5)},
			want:   map[string]any{"command": "ls", "timeout_seconds": float64(7), "timeoutSeconds": float64(5)},
		},
		{
			name:   "a property an exact alias filled is not filled again",
			schema: shellSchema,
			in:     map[string]any{"command": "ls", "timeout": float64(7), "timeoutSeconds": float64(5)},
			want:   map[string]any{"command": "ls", "timeout_seconds": float64(7), "timeoutSeconds": float64(5)},
		},
		{
			name:   "two declared properties fold to the key: left untouched",
			schema: bothSpellingsSchema,
			in:     map[string]any{"filePath": "a.go"},
			want:   map[string]any{"filePath": "a.go"},
		},
		{
			name:   "two keys fold to one property: both left untouched",
			schema: shellSchema,
			in:     map[string]any{"command": "ls", "timeoutSeconds": float64(5), "TimeoutSeconds": float64(6)},
			want:   map[string]any{"command": "ls", "timeoutSeconds": float64(5), "TimeoutSeconds": float64(6)},
		},
		{
			name:   "a folded key and an unapplied alias for one property: left untouched",
			schema: pathSchema,
			in:     map[string]any{"file": "a.go", "filename": "b.go", "filePath": "c.go"},
			want:   map[string]any{"file": "a.go", "filename": "b.go", "filePath": "c.go"},
		},
		{
			name:   "a key that folds to nothing declared is left alone",
			schema: shellSchema,
			in:     map[string]any{"command": "ls", "someOther": float64(1)},
			want:   map[string]any{"command": "ls", "someOther": float64(1)},
		},
		{
			name:   "nested objects fold against their own properties",
			schema: nestedSchema,
			in:     map[string]any{"options": map[string]any{"maxResults": "3", "includeHidden": true}},
			want:   map[string]any{"options": map[string]any{"max_results": 3, "include_hidden": true}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Map order must not change the outcome.
			for range 20 {
				got := HealToolParams(tc.schema, tc.in)
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("HealToolParams() = %#v, want %#v", got, tc.want)
				}
			}
		})
	}

	t.Run("an object schema without properties is left as it came", func(t *testing.T) {
		in := map[string]any{"timeoutSeconds": float64(5)}
		if got := HealToolParams(`{"type": "object"}`, in); !reflect.DeepEqual(got, in) {
			t.Fatalf("HealToolParams() = %#v, want %#v", got, in)
		}
	})
}
