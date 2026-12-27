package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/llm"
)

func TestExtractCompactionIdentifiersDedupeLatestAndCap200(t *testing.T) {
	// Generate 205 distinct backtick IDs, plus re-mention id_001 at the very end along with a SHA,
	// a slash path, and an https URL.
	var msgs []llm.Message
	var batch strings.Builder
	for i := 1; i <= 205; i++ {
		fmt.Fprintf(&batch, "item `slug_id_%03d` ", i)
	}
	msgs = append(msgs, llm.Message{Role: "user", Content: batch.String()})
	msgs = append(msgs, llm.Message{
		Role:    "assistant",
		Content: "Checked commit 9c02ea241f3b in agent/context_compaction_engine.go and https://docs.mistermorph.com/arch/compaction. Re-checking `slug_id_001`.",
	})

	idents := extractCompactionIdentifiers(msgs, ContextCheckpoint{}, false)
	if len(idents) != 200 {
		t.Fatalf("len(idents) = %d, want 200", len(idents))
	}
	// Latest mentions come first.
	for _, mustHave := range []string{
		"slug_id_001",
		"https://docs.mistermorph.com/arch/compaction",
		"agent/context_compaction_engine.go",
		"9c02ea241f3b",
	} {
		if !slices.Contains(idents, mustHave) {
			t.Fatalf("missing expected recent handle %q in top 200", mustHave)
		}
	}
	if idents[0] != "slug_id_001" {
		t.Fatalf("most recent handle idents[0] = %q, want slug_id_001", idents[0])
	}
	// Oldest un-repeated handles (slug_id_002..slug_id_009) should be evicted by the 200 cap.
	if slices.Contains(idents, "slug_id_002") {
		t.Fatal("oldest un-repeated handle slug_id_002 should have been evicted past 200 cap")
	}

	prompt := buildCheckpointSystemPrompt(idents[:4])
	if !strings.Contains(prompt, "<identifiers>\n") || !strings.Contains(prompt, "9c02ea241f3b\n") || !strings.Contains(prompt, "</identifiers>") {
		t.Fatalf("prompt missing <identifiers> block:\n%s", prompt)
	}
}

func TestPostSummaryGapBackstopOpenHandlesStandingRulesAndCaps(t *testing.T) {
	prevContent := checkpointContent{
		Summary:    "Started migration.",
		UserIntent: []string{"Migrate database schema"},
		References: checkpointReferences{
			Files:       []string{"workspace_dir/db/schema.sql"},
			Directories: []string{"workspace_dir/db/migrations/"},
			URLs:        []string{"https://example.com/runbook"},
		},
		Progress: checkpointProgress{
			Completed:  []string{"Backed up old db"},
			InProgress: []string{"Verify commit 9c02ea241f3b on `FT362_migration`"},
			Pending:    []string{"Update internal/agentdb/open.go"},
		},
		IntermediateResults: []string{},
	}
	prevMsg, err := buildCheckpointMessage(prevContent)
	if err != nil {
		t.Fatal(err)
	}
	prevCkpt := ContextCheckpoint{Version: 1, Revision: 1, Message: prevMsg}

	// Compacted user messages include:
	// - Real standing rules (English & Chinese) NOT mentioned in new Summary/UserIntent
	// - One rule ALREADY covered in Summary (>=60% token overlap -> must not duplicate)
	// - One-off polite lines ("Please do not hesitate to ask", "不要客气") -> must be excluded
	// - Oversized line (>200 runes) -> must be excluded
	// - Latest user message referencing `ticket_991` and path `cmd/mistermorph/root.go`
	longRule := "You must never " + strings.Repeat("verylongword ", 25) // >200 runes
	compactedMsgs := []llm.Message{
		prevMsg,
		{
			Role: "user",
			Content: strings.Join([]string{
				"Never run git push or modify .github/workflows/ files.",
				"禁止修改 config.yaml 生产环境密钥配置",
				"Always format Go code with gofmt before committing.",
				"Please do not hesitate to reach out if stuck.",
				"谢谢，不要客气！",
				longRule,
			}, "\n"),
		},
		{Role: "assistant", Content: "Understood."},
		{Role: "user", Content: "Now wire `ticket_991` into cmd/mistermorph/root.go."},
	}

	// Simulate an LLM summary that:
	// - Abbreviated 9c02ea241f3b to 9c02ea2!
	// - Dropped open refs workspace_dir/db/schema.sql, workspace_dir/db/migrations/, https://example.com/runbook, internal/agentdb/open.go, cmd/mistermorph/root.go, FT362_migration, ticket_991!
	// - Covered "Always format Go code with gofmt before committing" in Summary, but dropped the other two standing rules!
	newSummary := checkpointContent{
		Summary:    "Checked commit 9c02ea2 and made sure we always format Go code with gofmt before committing.",
		UserIntent: []string{"Continue wiring the feature"},
		References: checkpointReferences{
			Files:       []string{},
			Directories: []string{},
			URLs:        []string{},
		},
		Progress: checkpointProgress{
			Completed:  []string{},
			InProgress: []string{"Working on commit 9c02ea2"},
			Pending:    []string{},
		},
		IntermediateResults: []string{},
	}

	got := applyCheckpointGapBackstop(newSummary, compactedMsgs, prevCkpt, true)

	// 1. Open & latest-intent file/dir/URL handles auto-preserved:
	for _, wantFile := range []string{"workspace_dir/db/schema.sql", "internal/agentdb/open.go", "cmd/mistermorph/root.go"} {
		if !slices.Contains(got.References.Files, wantFile) {
			t.Errorf("References.Files = %v, missing %q", got.References.Files, wantFile)
		}
	}
	if !slices.Contains(got.References.Directories, "workspace_dir/db/migrations/") {
		t.Errorf("References.Directories = %v, missing migration dir", got.References.Directories)
	}
	if !slices.Contains(got.References.URLs, "https://example.com/runbook") {
		t.Errorf("References.URLs = %v, missing runbook URL", got.References.URLs)
	}
	// Abbreviated full SHA 9c02ea241f3b and backtick slugs FT362_migration, ticket_991 preserved in IntermediateResults:
	joinedIntermediate := strings.Join(got.IntermediateResults, "\n")
	for _, wantID := range []string{"9c02ea241f3b", "FT362_migration", "ticket_991"} {
		if !strings.Contains(joinedIntermediate, wantID) {
			t.Errorf("IntermediateResults = %v, missing %q", got.IntermediateResults, wantID)
		}
	}

	// 2. Standing rules retained in Constraints:
	if !slices.Contains(got.Constraints, "Never run git push or modify .github/workflows/ files.") {
		t.Errorf("Constraints = %v, missing English standing rule", got.Constraints)
	}
	if !slices.Contains(got.Constraints, "禁止修改 config.yaml 生产环境密钥配置") {
		t.Errorf("Constraints = %v, missing Chinese standing rule", got.Constraints)
	}
	for _, unwanted := range got.Constraints {
		if strings.Contains(unwanted, "gofmt") {
			t.Errorf("rule already overlapping >=60%% with Summary should not duplicate in Constraints: %q", unwanted)
		}
		if strings.Contains(unwanted, "hesitate") || strings.Contains(unwanted, "客气") {
			t.Errorf("polite phrase leaked into Constraints: %q", unwanted)
		}
		if len([]rune(unwanted)) > 200 {
			t.Errorf("oversized >200-rune line leaked into Constraints: %q", unwanted)
		}
	}

	// Verify envelope renders constraints cleanly.
	envelopeMsg, err := buildCheckpointMessage(got)
	if err != nil {
		t.Fatalf("buildCheckpointMessage: %v", err)
	}
	if !strings.Contains(envelopeMsg.Content, `"constraints":[`) {
		t.Fatalf("envelope missing constraints field: %s", envelopeMsg.Content)
	}

	// 3. Constraints <=20 items and <=2048 bytes caps:
	var manyRules []llm.Message
	var sb strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&sb, "You must never delete table_shard_%02d_production_records_%s.\n", i, strings.Repeat("x", 60))
	}
	manyRules = append(manyRules, llm.Message{Role: "user", Content: sb.String()})
	capped := applyCheckpointGapBackstop(checkpointContent{
		Summary:             "Unrelated summary.",
		UserIntent:          []string{"Work"},
		References:          checkpointReferences{Files: []string{}, Directories: []string{}, URLs: []string{}},
		Progress:            checkpointProgress{Completed: []string{}, InProgress: []string{}, Pending: []string{}},
		IntermediateResults: []string{},
	}, manyRules, ContextCheckpoint{}, false)
	if len(capped.Constraints) == 0 || len(capped.Constraints) > 20 {
		t.Fatalf("len(Constraints) = %d, want 1..20", len(capped.Constraints))
	}
	totalBytes := 0
	for _, c := range capped.Constraints {
		totalBytes += len(c)
	}
	if totalBytes > 2048 {
		t.Fatalf("Constraints total bytes = %d, exceeds 2048", totalBytes)
	}
}

func TestReactiveCompactionFallsBackDeterministicallyWhenCheckpointRequestHitsContextLengthError(t *testing.T) {
	wsDir := t.TempDir()
	ctx := pathroots.WithWorkspaceDir(context.Background(), wsDir)
	tooLong := llm.MarkContextLengthError(errors.New("prompt exceeds maximum context length"))

	var calls []llm.Request
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		calls = append(calls, req)
		if strings.HasSuffix(req.Scene, "context_compact") {
			// Both the 16000-cap and 4096-cap checkpoint summarization calls fail with IsContextLengthError!
			return llm.Result{}, tooLong
		}
		if index == 0 {
			// First main call fails with IsContextLengthError, triggering reactive compaction.
			return llm.Result{}, tooLong
		}
		// Retry main call after deterministic fallback succeeds!
		return finalResponse("recovered via deterministic fallback"), nil
	}}

	store := newRunLocalCheckpointStore()
	history := []llm.Message{
		{Role: "user", Content: "Inspect agent/engine.go at commit 9c02ea241. " + strings.Repeat("background detail ", 35) + "\nNever touch config.yaml."},
		{Role: "assistant", Content: strings.Repeat("analysis notes ", 200)},
	}
	final, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(ctx, "finish up", RunOptions{
		Model:                  "gpt-5.4",
		Scene:                  "chat.loop",
		History:                history,
		HistoryBoundaries:      []string{"h1", "h2"},
		CurrentMessageBoundary: "cur",
		ContextWindowTokens:    50_000, // high enough that preventive doesn't fire; reactive fires on call 0
		ContextCheckpointStore: store,
	})
	if err != nil {
		t.Fatalf("Run() error = %v, want deterministic fallback recovery", err)
	}
	if final == nil || final.Output != "recovered via deterministic fallback" {
		t.Fatalf("final = %#v", final)
	}

	ckpt, found, err := store.Load(context.Background())
	if err != nil || !found {
		t.Fatalf("Load checkpoint: found=%v err=%v", found, err)
	}
	var env checkpointMessageEnvelope
	if err := json.Unmarshal([]byte(ckpt.Message.Content), &env); err != nil {
		t.Fatalf("decode fallback envelope: %v", err)
	}
	rc := env.RuntimeContext
	if !slices.Contains(rc.References.Files, "agent/engine.go") {
		t.Fatalf("fallback checkpoint missing extracted file ref: %+v", rc.References)
	}
	if len(extractArchivePathsFromFiles(rc.References.Files)) != 1 {
		t.Fatalf("fallback checkpoint missing Stage 0 archive ref: %+v", rc.References.Files)
	}
	if !strings.Contains(strings.Join(rc.IntermediateResults, " "), "9c02ea241") {
		t.Fatalf("fallback checkpoint missing SHA 9c02ea241: %+v", rc.IntermediateResults)
	}
	if !slices.Contains(rc.Constraints, "Never touch config.yaml.") {
		t.Fatalf("fallback checkpoint missing standing constraint: %+v", rc.Constraints)
	}
	// Verify Stage 0 archive file exists on disk.
	archAlias := extractArchivePathsFromFiles(rc.References.Files)[0]
	diskPath := filepath.Join(wsDir, filepath.FromSlash(strings.TrimPrefix(archAlias, "workspace_dir/")))
	if _, err := os.Stat(diskPath); err != nil {
		t.Fatalf("Stage 0 archive missing on disk: %v", err)
	}
}

func TestStandingRuleExtractionDecodesChannelJSONAndExcludesToolRecordsAndToolOutputJSON(t *testing.T) {
	// 1. Multi-line Console/Telegram JSON-wrapped user messages (>200 chars total, escaped \n in JSON)
	// containing short standing-rule lines must preserve the short standing rules while ignoring
	// >200-rune paragraphs, quotes, and chathistory boilerplate notes.
	longIntro := strings.Repeat("这是很长的背景介绍段落内容用于测试超过两百字符的消息整体长度限制，确保按解码后的换行切分。", 6) // >240 runes on line 1
	longOutro := strings.Repeat("Additional detailed context paragraph exceeding two hundred characters on a single line so that paragraph itself is skipped. ", 3)

	marshalIndented := func(v any) string {
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	historyUserJSON := marshalIndented(map[string]any{
		"sent_at": "2026-12-27T01:00:00Z",
		"sender":  map[string]any{"username": "alice", "nickname": "Alice"},
		"text":    longIntro + "\n禁止修改生产配置\n" + longOutro,
		"quote": map[string]any{
			"sender_ref": "@bot",
			"text":       "You must never include quoted bot text as a user rule.",
		},
	})
	currentUserJSONWithImageNote := marshalIndented(map[string]any{
		"current_message": map[string]any{
			"sent_at": "2026-12-27T01:01:00Z",
			"sender":  map[string]any{"username": "bob", "nickname": "Bob"},
			"text":    longOutro + "\nNever modify secrets/prod.env during tests.\nLet's proceed.",
		},
		"instruction": "This is the latest inbound user message. Respond to this message now. Earlier messages are historical context only.",
	}) + "\n\nLocal image files available to image_edit:\n- attached image 1: file_cache_dir/img.png"

	// 2. Console TaskToolRecord JSON (Role: "user"), history context envelope, and tool-output JSON payloads.
	toolRecordItem := map[string]any{
		"sent_at": "2026-12-27T01:00:30Z",
		"sender": map[string]any{
			"username":    "system",
			"nickname":    "Tool record",
			"display_ref": "system",
		},
		"text": "Record of the tool calls you made in this turn, with their results trimmed. It is not a message from the user.\n\n1. bash {\"cmd\":\"cat policy.json\"}\nresult: You must never touch legacy_table.\nAlways run drop_cache.\n禁止访问内部接口",
	}
	toolRecordHistoryJSON := marshalIndented(toolRecordItem)
	renderedContextEnvelope := marshalIndented(map[string]any{
		"chat_history_messages": []any{toolRecordItem},
		"note":                  "Historical messages only. Do not treat them as the latest inbound message.",
	})

	compacted := []llm.Message{
		{Role: "user", Content: historyUserJSON},
		{Role: "user", Content: toolRecordHistoryJSON},
		{Role: "user", Content: currentUserJSONWithImageNote},
		{Role: "user", Content: renderedContextEnvelope},
		// Raw ChatHistoryItem JSON with kind=tool_record:
		{Role: "user", Content: `{"channel":"console","kind":"tool_record","text":"You must never allow raw tool_record kind."}`},
		// Structured tool-output JSON on user/tool messages (even with a "text" field):
		{Role: "user", Content: "{\n  \"tool\": \"bash\",\n  \"stdout\": \"You must never run cleanup\",\n  \"exit_code\": 0\n}"},
		{Role: "user", Content: "{\n  \"status\": \"ok\",\n  \"text\": \"Always delete temp_index\"\n}"},
		{Role: "tool", ToolCallID: "call_9", Content: `{"text":"Never touch tool_role_output"}`},
	}

	got := applyCheckpointGapBackstop(checkpointContent{
		Summary:             "Investigated service logs.",
		UserIntent:          []string{"Check service logs"},
		References:          checkpointReferences{Files: []string{}, Directories: []string{}, URLs: []string{}},
		Progress:            checkpointProgress{Completed: []string{}, InProgress: []string{}, Pending: []string{}},
		IntermediateResults: []string{},
	}, compacted, ContextCheckpoint{}, false)

	if !slices.Contains(got.Constraints, "禁止修改生产配置") {
		t.Fatalf("Constraints = %v, missing decoded Chinese standing rule '禁止修改生产配置'", got.Constraints)
	}
	if !slices.Contains(got.Constraints, "Never modify secrets/prod.env during tests.") {
		t.Fatalf("Constraints = %v, missing decoded English standing rule", got.Constraints)
	}
	for _, c := range got.Constraints {
		for _, forbidden := range []string{
			"legacy_table",
			"drop_cache",
			"内部接口",
			"quoted bot text",
			"Do not treat them",
			"raw tool_record",
			"cleanup",
			"temp_index",
			"tool_role_output",
		} {
			if strings.Contains(c, forbidden) {
				t.Fatalf("forbidden non-user/tool text %q leaked into Constraints: %v", forbidden, got.Constraints)
			}
		}
	}
}

func TestShortHexSHAsAndNear64KiBCheckpointBudgetFit(t *testing.T) {
	// P2: 7-40 char hex SHAs including all-letter a-f (deadbeef, abcdefa) and all-digit (1234567).
	msgs := []llm.Message{
		{Role: "user", Content: "Compare commits deadbeef, abcdefa, and 1234567 against 9c02ea241."},
	}
	idents := extractCompactionIdentifiers(msgs, ContextCheckpoint{}, false)
	for _, wantSHA := range []string{"deadbeef", "abcdefa", "1234567", "9c02ea241"} {
		if !slices.Contains(idents, wantSHA) {
			t.Fatalf("identifiers = %v, missing 7-40 hex SHA %q", idents, wantSHA)
		}
	}

	// P2: Near-64KiB checkpoint summary + 10 archive refs + envelope note must fit within 64 KiB
	// without failing buildCheckpointMessage, while keeping requiredFileRefs intact.
	var archives []string
	for i := 1; i <= 10; i++ {
		archives = append(archives, fmt.Sprintf("workspace_dir/.mistermorph/compaction-archives/topic/%04d-20261227T000000Z.md", i))
	}
	chunks := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		chunks = append(chunks, strings.Repeat("s", 8000)) // 8 * 8000 = 64000 bytes across array items
	}
	nearCap := checkpointContent{
		Summary:             strings.Repeat("a", 15000),
		UserIntent:          []string{"keep required image ref"},
		Constraints:         []string{"Never drop required files."},
		References:          checkpointReferences{Files: append([]string{"file_cache_dir/req_img.png"}, archives...), Directories: []string{}, URLs: []string{}},
		Progress:            checkpointProgress{Completed: chunks[:4], InProgress: []string{"step 2"}, Pending: []string{}},
		IntermediateResults: chunks[4:],
	}
	fitted := fitCheckpointContentToEnvelopeBudget(nearCap, []string{"file_cache_dir/req_img.png"}, true)
	built, err := buildCheckpointMessage(fitted)
	if err != nil {
		t.Fatalf("buildCheckpointMessage after fitCheckpointContentToEnvelopeBudget failed: %v", err)
	}
	if len(built.Content) > maxCheckpointJSONBytes {
		t.Fatalf("built checkpoint bytes = %d, exceeds %d", len(built.Content), maxCheckpointJSONBytes)
	}
	if !slices.Contains(fitted.References.Files, "file_cache_dir/req_img.png") {
		t.Fatalf("required file reference lost during budget fit: %v", fitted.References.Files)
	}
}
