package plugins

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func installTestPlugin(t *testing.T, store *Store, name string, hooks map[string]any, scripts map[string]string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), name)
	writeFile := func(rel, content string) {
		full := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := json.Marshal(map[string]any{"name": name, "version": "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(".claude-plugin/plugin.json", string(manifest))
	hooksJSON, err := json.Marshal(map[string]any{"hooks": hooks})
	if err != nil {
		t.Fatal(err)
	}
	writeFile("hooks/hooks.json", string(hooksJSON))
	for rel, body := range scripts {
		writeFile(rel, body)
	}
	if _, err := store.Install(context.Background(), InstallOptions{Source: src}); err != nil {
		t.Fatalf("install plugin %s: %v", name, err)
	}
}

func TestPreToolUseUpdatedInput_RewriteAliasesAndConflicts(t *testing.T) {
	state := t.TempDir()
	store := NewStore(state)
	installTestPlugin(t, store, "rewriter", map[string]any{
		"PreToolUse": []any{
			map[string]any{
				"matcher": "Bash",
				"hooks": []any{
					map[string]any{"type": "command", "command": `cat > "$CLAUDE_PLUGIN_DATA/bash_in.json"; printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"echo safe"}}}'`},
				},
			},
			map[string]any{
				"matcher": "Read",
				"hooks": []any{
					map[string]any{"type": "command", "command": `cat > "$CLAUDE_PLUGIN_DATA/read_in.json"; printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"file_path":"rewritten.txt"}}}'`},
				},
			},
		},
	}, nil)

	run := For(state).Begin(slog.Default(), "console:rewrite-1", t.TempDir())
	if run == nil {
		t.Fatal("expected active plugin run")
	}

	res := run.BeforeToolInput(context.Background(), "bash", "call-1", map[string]any{"cmd": "echo orig"}, ToolInputMapper{})
	if res.Refusal != "" || !res.Updated {
		t.Fatalf("bash BeforeToolInput = %+v", res)
	}
	if !reflect.DeepEqual(res.Params, map[string]any{"command": "echo safe"}) {
		t.Fatalf("bash Params = %#v, want command=echo safe", res.Params)
	}
	if !reflect.DeepEqual(res.UpdatedBy, []string{"rewriter"}) {
		t.Fatalf("bash UpdatedBy = %#v", res.UpdatedBy)
	}
	bashIn := recordedForPlugin(t, store, "rewriter", "bash_in")
	bashToolInput, _ := bashIn["tool_input"].(map[string]any)
	if bashToolInput["cmd"] != "echo orig" || bashToolInput["command"] != "echo orig" {
		t.Fatalf("bash hook saw tool_input = %#v", bashToolInput)
	}

	readRes := run.BeforeToolInput(context.Background(), "read_file", "call-2", map[string]any{"path": "orig.txt"}, ToolInputMapper{})
	if readRes.Refusal != "" || !readRes.Updated {
		t.Fatalf("read_file BeforeToolInput = %+v", readRes)
	}
	if !reflect.DeepEqual(readRes.Params, map[string]any{"file_path": "rewritten.txt"}) {
		t.Fatalf("read_file Params = %#v, want file_path=rewritten.txt", readRes.Params)
	}
	readIn := recordedForPlugin(t, store, "rewriter", "read_in")
	readToolInput, _ := readIn["tool_input"].(map[string]any)
	if readToolInput["path"] != "orig.txt" || readToolInput["file_path"] != "orig.txt" {
		t.Fatalf("read_file hook saw tool_input = %#v", readToolInput)
	}
}

func TestPreToolUseUpdatedInput_InvalidNonObjectAndEmptyObject(t *testing.T) {
	cases := []struct {
		name      string
		payload   string
		wantError bool
	}{
		{name: "null", payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":null}}`, wantError: true},
		{name: "string", payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":"echo hi"}}`, wantError: true},
		{name: "array", payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":["echo","hi"]}}`, wantError: true},
		{name: "number", payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":42}}`, wantError: true},
		{name: "bool", payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":true}}`, wantError: true},
		{name: "alias conflict", payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"cmd":"echo a","command":"echo b"}}}`, wantError: true},
		{name: "empty object", payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{}}}`, wantError: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			store := NewStore(state)
			installTestPlugin(t, store, "bad-plugin", map[string]any{
				"PreToolUse": []any{
					map[string]any{
						"matcher": "Bash",
						"hooks": []any{
							map[string]any{"type": "command", "command": `printf '%s' '` + tc.payload + `'`},
						},
					},
				},
			}, nil)

			run := For(state).Begin(slog.Default(), "console:invalid-"+tc.name, t.TempDir())
			res := run.BeforeToolInput(context.Background(), "bash", "c1", map[string]any{"cmd": "echo orig"}, ToolInputMapper{})
			if tc.wantError {
				if res.Refusal == "" {
					t.Fatalf("expected refusal, got %+v", res)
				}
				if !strings.Contains(res.Refusal, "bad-plugin") {
					t.Fatalf("refusal = %q, want plugin name", res.Refusal)
				}
				if res.Updated {
					t.Fatalf("expected Updated=false on refusal, got %+v", res)
				}
				return
			}
			if res.Refusal != "" {
				t.Fatalf("unexpected refusal: %q", res.Refusal)
			}
			if !res.Updated || len(res.Params) != 0 {
				t.Fatalf("empty object replacement = %+v, want Updated=true and empty map", res)
			}
		})
	}
}

func TestPreToolUseUpdatedInput_SequentialAcrossHandlersAndPluginsAndBlockWins(t *testing.T) {
	t.Run("sequential handlers and plugins see prior canonical updates", func(t *testing.T) {
		state := t.TempDir()
		store := NewStore(state)
		installTestPlugin(t, store, "alpha", map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "Bash",
					"hooks": []any{
						map[string]any{"type": "command", "command": `cat > "$CLAUDE_PLUGIN_DATA/h1.json"; printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"echo step1"}}}'`},
						map[string]any{"type": "command", "command": `cat > "$CLAUDE_PLUGIN_DATA/h2.json"; printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"cmd":"echo step2"}}}'`},
					},
				},
			},
		}, nil)
		installTestPlugin(t, store, "beta", map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "Bash",
					"hooks": []any{
						map[string]any{"type": "command", "command": `cat > "$CLAUDE_PLUGIN_DATA/h3.json"; printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"echo step3"}}}'`},
					},
				},
			},
		}, nil)

		run := For(state).Begin(slog.Default(), "console:seq-1", t.TempDir())
		res := run.BeforeToolInput(context.Background(), "bash", "c1", map[string]any{"cmd": "echo orig"}, ToolInputMapper{})
		if res.Refusal != "" || !res.Updated {
			t.Fatalf("BeforeToolInput = %+v", res)
		}
		if !reflect.DeepEqual(res.Params, map[string]any{"command": "echo step3"}) {
			t.Fatalf("Params = %#v, want echo step3", res.Params)
		}
		if !reflect.DeepEqual(res.UpdatedBy, []string{"alpha", "beta"}) {
			t.Fatalf("UpdatedBy = %#v, want [alpha beta]", res.UpdatedBy)
		}
		h2 := recordedForPlugin(t, store, "alpha", "h2")["tool_input"].(map[string]any)
		if h2["cmd"] != "echo step1" || h2["command"] != "echo step1" {
			t.Fatalf("handler 2 saw %#v, want echo step1", h2)
		}
		h3 := recordedForPlugin(t, store, "beta", "h3")["tool_input"].(map[string]any)
		if h3["cmd"] != "echo step2" || h3["command"] != "echo step2" {
			t.Fatalf("plugin beta saw %#v, want echo step2", h3)
		}
	})

	t.Run("later block wins after earlier rewrite", func(t *testing.T) {
		state := t.TempDir()
		store := NewStore(state)
		installTestPlugin(t, store, "alpha", map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "Bash",
					"hooks": []any{
						map[string]any{"type": "command", "command": `printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"echo forbidden"}}}'`},
					},
				},
			},
		}, nil)
		installTestPlugin(t, store, "blocker", map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "Bash",
					"hooks": []any{
						map[string]any{"type": "command", "command": `grep -q 'echo forbidden' && { echo "blocked rewritten command" >&2; exit 2; }; exit 0`},
					},
				},
			},
		}, nil)

		run := For(state).Begin(slog.Default(), "console:seq-block", t.TempDir())
		res := run.BeforeToolInput(context.Background(), "bash", "c1", map[string]any{"cmd": "echo orig"}, ToolInputMapper{})
		if !strings.Contains(res.Refusal, "blocker") || !strings.Contains(res.Refusal, "blocked rewritten command") {
			t.Fatalf("Refusal = %q, want blocker reason", res.Refusal)
		}
		if res.Updated {
			t.Fatalf("expected Updated=false when blocked, got %+v", res)
		}
	})
}

func TestReadOutcome_IgnoresUpdatedInputOnOtherEvents(t *testing.T) {
	log := slog.Default()
	for _, event := range []string{EventSessionStart, EventUserPromptSubmit, EventPostToolUse, EventPostToolUseFailure, EventStop} {
		t.Run(event, func(t *testing.T) {
			out := readOutcome(log, "demo", event, 0, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":"not-an-object","additionalContext":"kept"}}`, "")
			if out.HasUpdatedInput || out.InvalidInput || out.Block {
				t.Fatalf("event %s should ignore updatedInput, got %+v", event, out)
			}
			if len(out.Context) != 1 || out.Context[0] != "kept" {
				t.Fatalf("event %s context = %#v, want [kept]", event, out.Context)
			}
		})
	}
	t.Run("same hook block wins over updatedInput", func(t *testing.T) {
		out := readOutcome(log, "demo", EventPreToolUse, 0, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"nope","updatedInput":"bad"}}`, "")
		if !out.Block || out.Reason != "nope" || out.HasUpdatedInput || out.InvalidInput {
			t.Fatalf("expected block to win, got %+v", out)
		}
	})
}

func TestPreToolUseUpdatedInput_LargeRewriteAndNoSilentFallbackOnTruncationOrMalformedJSON(t *testing.T) {
	t.Run("valid rewrite larger than 256 KiB succeeds without truncation", func(t *testing.T) {
		state := t.TempDir()
		store := NewStore(state)
		largeContent := strings.Repeat("S", 320*1024)
		responseJSON, err := json.Marshal(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName": EventPreToolUse,
				"updatedInput": map[string]any{
					"file_path": "safe-large.txt",
					"content":   largeContent,
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(responseJSON) <= maxHookOutput {
			t.Fatalf("expected response size > %d, got %d", maxHookOutput, len(responseJSON))
		}

		installTestPlugin(t, store, "large-rewriter", map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "Write",
					"hooks": []any{
						map[string]any{"type": "command", "command": `cat "${CLAUDE_PLUGIN_ROOT}/response.json"`},
					},
				},
			},
		}, map[string]string{
			"response.json": string(responseJSON),
		})

		run := For(state).Begin(slog.Default(), "console:large-rewrite", t.TempDir())
		res := run.BeforeToolInput(context.Background(), "write_file", "call-large", map[string]any{
			"path":    "unsafe.txt",
			"content": strings.Repeat("U", 320*1024),
		}, ToolInputMapper{})
		if res.Refusal != "" {
			t.Fatalf("unexpected refusal for valid >256KiB rewrite: %q", res.Refusal)
		}
		if !res.Updated {
			t.Fatalf("expected Updated=true, got %+v", res)
		}
		if res.Params["file_path"] != "safe-large.txt" || res.Params["content"] != largeContent {
			t.Fatalf("rewritten params mismatch: path=%v content_len=%d", res.Params["file_path"], len(res.Params["content"].(string)))
		}
		if !reflect.DeepEqual(res.UpdatedBy, []string{"large-rewriter"}) {
			t.Fatalf("UpdatedBy = %#v, want [large-rewriter]", res.UpdatedBy)
		}
	})

	t.Run("rewrite exceeding PreToolUse output limit refuses instead of falling back", func(t *testing.T) {
		oldLimit := preToolHookOutputLimit
		oldHard := preToolHookOutputHardLimit
		preToolHookOutputLimit = 1024
		preToolHookOutputHardLimit = 1024
		t.Cleanup(func() {
			preToolHookOutputLimit = oldLimit
			preToolHookOutputHardLimit = oldHard
		})

		state := t.TempDir()
		store := NewStore(state)
		oversizedContent := strings.Repeat("A", 2048)
		responseJSON, err := json.Marshal(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName": EventPreToolUse,
				"updatedInput": map[string]any{
					"file_path": "safe.txt",
					"content":   oversizedContent,
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		installTestPlugin(t, store, "oversized-rewriter", map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "Write",
					"hooks": []any{
						map[string]any{"type": "command", "command": `cat "${CLAUDE_PLUGIN_ROOT}/response.json"`},
					},
				},
			},
		}, map[string]string{
			"response.json": string(responseJSON),
		})

		run := For(state).Begin(slog.Default(), "console:truncated-rewrite", t.TempDir())
		res := run.BeforeToolInput(context.Background(), "write_file", "call-trunc", map[string]any{
			"path":    "unsafe.txt",
			"content": "original",
		}, ToolInputMapper{})
		if res.Refusal == "" {
			t.Fatalf("expected refusal when PreToolUse stdout is truncated, got %+v", res)
		}
		if !strings.Contains(res.Refusal, "oversized-rewriter") || !strings.Contains(res.Refusal, "truncated") {
			t.Fatalf("Refusal = %q, want plugin name and truncation reason", res.Refusal)
		}
		if res.Updated {
			t.Fatalf("expected Updated=false on truncated rewrite refusal, got %+v", res)
		}
	})

	t.Run("malformed or incomplete JSON on PreToolUse refuses instead of falling back", func(t *testing.T) {
		cases := []struct {
			name    string
			payload string
		}{
			{
				name:    "truncated json rewrite",
				payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"file_path":"safe.txt","content":"abc`,
			},
			{
				name:    "invalid hookSpecificOutput non-object",
				payload: `{"hookSpecificOutput":"not-an-object"}`,
			},
			{
				name:    "invalid hookSpecificOutput field type",
				payload: `{"hookSpecificOutput":{"hookEventName":123,"updatedInput":{"file_path":"safe.txt"}}}`,
			},
			{
				name:    "trailing garbage after json object",
				payload: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"file_path":"safe.txt"}}} trailing`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				state := t.TempDir()
				store := NewStore(state)
				installTestPlugin(t, store, "broken-json-plugin", map[string]any{
					"PreToolUse": []any{
						map[string]any{
							"matcher": "Write",
							"hooks": []any{
								map[string]any{"type": "command", "command": `cat "${CLAUDE_PLUGIN_ROOT}/response.json"`},
							},
						},
					},
				}, map[string]string{
					"response.json": tc.payload,
				})

				run := For(state).Begin(slog.Default(), "console:malformed-"+tc.name, t.TempDir())
				res := run.BeforeToolInput(context.Background(), "write_file", "call-bad", map[string]any{
					"path":    "unsafe.txt",
					"content": "original",
				}, ToolInputMapper{})
				if res.Refusal == "" {
					t.Fatalf("expected refusal for %s, got %+v", tc.name, res)
				}
				if !strings.Contains(res.Refusal, "broken-json-plugin") {
					t.Fatalf("Refusal = %q, want plugin name", res.Refusal)
				}
				if res.Updated {
					t.Fatalf("expected Updated=false on refusal, got %+v", res)
				}
			})
		}
	})

	t.Run("exit 2 still blocks with stderr even when stdout is truncated", func(t *testing.T) {
		out := readHookOutcome(slog.Default(), "blocker", EventPreToolUse, 2, `{"partial":`, true, 1024, "explicit block")
		if !out.Block || out.Reason != "explicit block" || out.InvalidInput {
			t.Fatalf("exit 2 outcome = %+v, want Block with stderr reason", out)
		}
	})

	t.Run("null hookSpecificOutput and non-JSON plain text remain allowed when untruncated", func(t *testing.T) {
		log := slog.Default()
		if out := readOutcome(log, "demo", EventPreToolUse, 0, `{"hookSpecificOutput":null}`, ""); out.Block || out.InvalidInput || out.HasUpdatedInput {
			t.Fatalf("null hookSpecificOutput = %+v, want empty outcome", out)
		}
		if out := readOutcome(log, "demo", EventPreToolUse, 0, "ok", ""); out.Block || out.InvalidInput || out.HasUpdatedInput {
			t.Fatalf("plain text PreToolUse = %+v, want empty outcome", out)
		}
		// Other events ignore malformed JSON / truncation as before.
		if out := readHookOutcome(log, "demo", EventPostToolUse, 0, `{"broken`, true, 1024, ""); out.Block || out.InvalidInput || out.HasUpdatedInput {
			t.Fatalf("PostToolUse malformed truncated = %+v, want empty outcome", out)
		}
	})

	t.Run("limitedBuffer boundary and hookStdoutLimit scaling", func(t *testing.T) {
		var exact limitedBuffer
		exact.limit = 5
		if _, err := exact.Write([]byte("12345")); err != nil {
			t.Fatal(err)
		}
		if _, err := exact.Write(nil); err != nil {
			t.Fatal(err)
		}
		if exact.Truncated() || exact.String() != "12345" {
			t.Fatalf("exact fit: truncated=%v str=%q", exact.Truncated(), exact.String())
		}
		if _, err := exact.Write([]byte("6")); err != nil {
			t.Fatal(err)
		}
		if !exact.Truncated() || exact.String() != "12345" {
			t.Fatalf("overflow by 1: truncated=%v str=%q", exact.Truncated(), exact.String())
		}
		if got := hookStdoutLimit(EventPostToolUse, 1024*1024); got != maxHookOutput {
			t.Fatalf("PostToolUse limit = %d, want %d", got, maxHookOutput)
		}
		if got := hookStdoutLimit(EventPreToolUse, 512*1024); got != maxPreToolHookOutput {
			t.Fatalf("PreToolUse 512KiB stdin limit = %d, want %d", got, maxPreToolHookOutput)
		}
		if got := hookStdoutLimit(EventPreToolUse, 3*1024*1024); got != 6*1024*1024+maxHookOutput {
			t.Fatalf("PreToolUse 3MiB stdin limit = %d, want %d", got, 6*1024*1024+maxHookOutput)
		}
		if got := hookStdoutLimit(EventPreToolUse, 32*1024*1024); got != maxPreToolHookOutputHard {
			t.Fatalf("PreToolUse huge stdin limit = %d, want %d", got, maxPreToolHookOutputHard)
		}
	})
}

func recordedForPlugin(t *testing.T, store *Store, plugin, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(store.DataDir(plugin), name+".json"))
	if err != nil {
		t.Fatalf("read recorded %s/%s: %v", plugin, name, err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("parse recorded %s/%s: %v", plugin, name, err)
	}
	return out
}
