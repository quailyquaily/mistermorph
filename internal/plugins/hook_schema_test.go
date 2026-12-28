package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	hookInputSchemaFile  = "assets/schema/morph-plugin-hook-input.schema.json"
	hookOutputSchemaFile = "assets/schema/morph-plugin-hook-output.schema.json"
)

// The schema of a hook's input names the events hooks run for and, for each, the fields a hook is
// really given: every event's hooks are run here, and what they read is checked against it.
func TestHookInputSchemaMatchesWhatHooksAreGiven(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	raw, schema := readSchema(t, hookInputSchemaFile)
	requireDescriptions(t, "hook input", raw)
	events := sortedKeysOf(boolsAsAny(supportedEvents))
	if got := schemaEnum(t, raw, "properties", "hook_event_name"); !reflect.DeepEqual(got, events) {
		t.Errorf("events = %v, hooks run for %v", got, events)
	}
	if got := sortedKeysOf(schemaAt(t, raw, "$defs")); !reflect.DeepEqual(got, events) {
		t.Errorf("events with fields = %v, hooks run for %v", got, events)
	}

	// A plugin whose hook for every event keeps what it was given, one file per call.
	hooks := map[string]any{}
	for _, event := range events {
		hooks[event] = []any{map[string]any{"hooks": []any{map[string]any{
			"type":    "command",
			"command": `f="$MORPH_PLUGIN_DATA/` + event + `.$$.json"; cat > "$f.tmp" && mv "$f.tmp" "$f"`,
		}}}}
	}
	manifest, _ := json.Marshal(map[string]any{"name": "keep", "hooks": map[string]any{"hooks": hooks}})
	src := filepath.Join(t.TempDir(), "keep")
	writeFile(t, filepath.Join(src, NativeManifest), string(manifest))
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	rt := For(state)
	ctx := context.Background()

	// A chat with a contact, with a tool call of a sub-agent, and a scheduled run.
	chat := rt.Begin(slog.Default(), "tg:42", t.TempDir())
	chat.SetAudience(Audience{Kind: "conversation", ID: "tg:-100", Speaker: "tg:42", SpeakerIsOwner: true})
	chat.PromptBlock(ctx)
	chat.PromptContext(ctx, "where do notes go?")
	chat.SteerPromptContext(ctx, "and the tea?")
	chat.SubagentStart(ctx, SubagentStartEvent{AgentID: "a1", AgentType: "researcher", Task: "find notes"})
	sub := WithSubagent(ctx, Subagent{ID: "a1", Type: "researcher"})
	args := map[string]any{"path": "notes.md", "content": "tea at four"}
	chat.BeforeTool(sub, "write_file", "call-1", args)
	chat.AfterTool(sub, "write_file", "call-1", args, "written", nil)
	chat.SubagentEnd(ctx, SubagentEndEvent{
		AgentID:     "a1",
		AgentType:   "researcher",
		Outcome:     TurnOutcomeDone,
		LastMessage: "Notes saved.",
		Usage:       &Usage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15, CostUSD: 0.001},
	})
	chat.SubagentEnd(ctx, SubagentEndEvent{
		AgentID: "a2",
		Outcome: TurnOutcomeError,
		Error:   "subtask timed out",
	})
	chat.BeforeTool(ctx, "bash", "", map[string]any{"cmd": "false"})
	chat.AfterTool(ctx, "bash", "", map[string]any{"cmd": "false"}, "", errors.New("exit status 1"))
	chat.BeforeTool(sub, "url_fetch", "call-2", map[string]any{"url": "https://example.com"})
	chat.AfterTool(sub, "url_fetch", "call-2", map[string]any{"url": "https://example.com"}, "", errors.New("no answer"))
	chat.Stop(ctx, "By DM.", false)
	chat.TurnEnd(ctx, "where do notes go?", []Steer{{Prompt: "and the tea?", Reply: "At four."}}, "By DM.")
	chat.TurnEndWith(ctx, "deploy?", nil, "", TurnEndEvent{
		Outcome:     TurnOutcomeWaiting,
		WaitingKind: TurnWaitingApproval,
		AskSummary:  "Approve deploy?",
	})
	cron := rt.BeginWithSource(slog.Default(), "console:_cron_j1", "", RunSourceCron)
	cron.PromptBlock(ctx)
	cron.Stop(ctx, "Done.", true)
	cron.TurnEndWith(ctx, "nightly", nil, "", TurnEndEvent{
		Outcome: TurnOutcomeError,
		Engine:  TurnEngineCoder,
		Coder:   "claude",
		Error:   "cli exited 1",
		Usage:   &Usage{InputTokens: 40, OutputTokens: 12, TotalTokens: 52, CostUSD: 0.01},
	})

	// 2 session starts, 2 messages, 1 subagent start, 2 subagent ends, 3 calls before and 3 after, 2 stops, 3 turn ends.
	const want = 18
	dir := store.DataDir("keep")
	var files []string
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		files, _ = filepath.Glob(filepath.Join(dir, "*.json"))
		if len(files) >= want || time.Now().After(deadline) {
			break
		}
	}
	if len(files) != want {
		t.Fatalf("hooks ran %d times, want %d: %v", len(files), want, files)
	}
	common := schemaAt(t, raw, "properties")
	seen := map[string]bool{}
	fields := map[string]map[string]bool{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var input map[string]any
		if err := json.Unmarshal(data, &input); err != nil {
			t.Fatalf("%s: %v in %s", file, err, data)
		}
		event, _ := input["hook_event_name"].(string)
		if !strings.HasPrefix(filepath.Base(file), event+".") {
			t.Errorf("%s was given the event %q", file, event)
		}
		if err := schema.Validate(input); err != nil {
			t.Errorf("%s input does not fit the schema: %v\n%s", event, err, data)
		}
		seen[event] = true
		if fields[event] == nil {
			fields[event] = map[string]bool{}
		}
		own := schemaAt(t, raw, "$defs", event, "properties")
		for key := range input {
			if common[key] == nil && own[key] == nil {
				t.Errorf("%s is given %q, which the schema does not have", event, key)
			}
			fields[event][key] = true
		}
	}
	// And nothing in the schema that no hook was given.
	for _, event := range events {
		if !seen[event] {
			t.Errorf("no %s hook ran", event)
			continue
		}
		for key := range schemaAt(t, raw, "$defs", event, "properties") {
			if !fields[event][key] {
				t.Errorf("the schema gives %s the field %q, which no hook got", event, key)
			}
		}
	}
	for key := range common {
		if !fields[EventUserPromptSubmit][key] {
			t.Errorf("the schema gives every event the field %q, which a chat's hook did not get", key)
		}
	}

	for name, bad := range map[string]string{
		"an event that is not run":    `{"session_id":"s","transcript_path":"","cwd":"/","permission_mode":"default","hook_event_name":"SessionEnd"}`,
		"a message without its text":  `{"session_id":"s","transcript_path":"","cwd":"/","permission_mode":"default","hook_event_name":"UserPromptSubmit"}`,
		"a tool call without a tool":  `{"session_id":"s","transcript_path":"","cwd":"/","permission_mode":"default","hook_event_name":"PreToolUse","tool_input":{}}`,
		"an audience of no kind":      `{"session_id":"s","transcript_path":"","cwd":"/","permission_mode":"default","hook_event_name":"Stop","stop_hook_active":false,"last_assistant_message":"","audience":{"id":"x"}}`,
		"no session":                  `{"transcript_path":"","cwd":"/","permission_mode":"default","hook_event_name":"Stop","stop_hook_active":false,"last_assistant_message":""}`,
		"subagent start without task": `{"session_id":"s","transcript_path":"","cwd":"/","permission_mode":"default","hook_event_name":"SubagentStart","agent_id":"a1"}`,
		"subagent end waiting":        `{"session_id":"s","transcript_path":"","cwd":"/","permission_mode":"default","hook_event_name":"SubagentEnd","agent_id":"a1","outcome":"waiting"}`,
		"turn end bad outcome":        `{"session_id":"s","transcript_path":"","cwd":"/","permission_mode":"default","hook_event_name":"TurnEnd","prompt":"p","steers":[],"last_assistant_message":"","outcome":"paused","run_source":"chat","engine":"morph"}`,
	} {
		var doc map[string]any
		if err := json.Unmarshal([]byte(bad), &doc); err != nil {
			t.Fatal(err)
		}
		if schema.Validate(doc) == nil {
			t.Errorf("the schema takes %s", name)
		}
	}
}

// The schema of a hook's output names the fields that are read, no more and no fewer.
func TestHookOutputSchemaMatchesWhatIsRead(t *testing.T) {
	raw, schema := readSchema(t, hookOutputSchemaFile)
	requireDescriptions(t, "hook output", raw)
	for _, tc := range []struct {
		name string
		got  []string
		want []string
	}{
		{"output", sortedKeysOf(schemaAt(t, raw, "properties")), jsonFields(reflect.TypeOf(hookOutput{}))},
		{"hookSpecificOutput", sortedKeysOf(schemaAt(t, raw, "properties", "hookSpecificOutput", "properties")), jsonFields(reflect.TypeOf(hookSpecificOutput{}))},
	} {
		sort.Strings(tc.want)
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s fields = %v, the reader takes %v", tc.name, tc.got, tc.want)
		}
	}
	for name, tc := range map[string]struct {
		output string
		ok     bool
	}{
		"nothing":                   {`{}`, true},
		"a block":                   {`{"decision":"block","reason":"not yet"}`, true},
		"another host's verdict":    {`{"decision":"approve","continue":true}`, true},
		"context":                   {`{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"Tea at four."}}`, true},
		"new arguments":             {`{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"echo safe"}}}`, true},
		"a denial":                  {`{"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"no"}}`, true},
		"top-level disabled tools":  {`{"disabledTools":["Write","bash"]}`, true},
		"specific disabled tools":   {`{"hookSpecificOutput":{"hookEventName":"SessionStart","disabledTools":["Task","Edit"]}}`, true},
		"disabled tools as string":  {`{"disabledTools":"bash"}`, false},
		"arguments in a list":       {`{"hookSpecificOutput":{"updatedInput":["echo"]}}`, false},
		"an envelope of text":       {`{"hookSpecificOutput":"allow"}`, false},
		"a reason that is a number": {`{"decision":"block","reason":3}`, false},
	} {
		var doc map[string]any
		if err := json.Unmarshal([]byte(tc.output), &doc); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(doc); (err == nil) != tc.ok {
			t.Errorf("%s: fits = %v (%v), want %v", name, err == nil, err, tc.ok)
		}
	}
}
