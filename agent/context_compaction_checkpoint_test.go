package agent

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/llm"
)

const validCheckpointMarkdown = `## Summary
Inspected the repository and started the implementation.

## User Intent
- Implement context compaction without splitting tool exchanges.

## Progress
- Completed: Read the design document.
- In Progress: Implement checkpoint validation.
- Pending: Run all tests.

## References & Findings
- File: workspace_dir/agent/engine.go
- Directory: workspace_dir/agent
- Transcript blocks are atomic.`

const validCheckpointJSON = `{
  "summary": "Inspected the repository and started the implementation.",
  "user_intent": ["Implement context compaction without splitting tool exchanges."],
  "references": {
    "files": ["workspace_dir/agent/engine.go"],
    "directories": ["workspace_dir/agent"],
    "urls": []
  },
  "progress": {
    "completed": ["Read the design document."],
    "in_progress": ["Implement checkpoint validation."],
    "pending": ["Run all tests."]
  },
  "intermediate_results": ["Transcript blocks are atomic."]
}`

func TestParseCheckpointContentAcceptsCompleteSchema(t *testing.T) {
	content, err := parseCheckpointContent([]byte(validCheckpointJSON), checkpointValidationOptions{
		RequireUserIntent: true,
	})
	if err != nil {
		t.Fatalf("parse checkpoint: %v", err)
	}
	if content.Summary == "" || len(content.UserIntent) != 1 {
		t.Fatalf("checkpoint content = %+v", content)
	}
	if got := content.References.Files; len(got) != 1 || got[0] != "workspace_dir/agent/engine.go" {
		t.Fatalf("files = %#v", got)
	}
}

func TestParseCheckpointContentRejectsMissingOrNullRequiredFields(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "missing summary", raw: `{"user_intent":["goal"],"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`},
		{name: "missing files", raw: `{"summary":"s","user_intent":[],"references":{"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`},
		{name: "null user intent", raw: `{"summary":"s","user_intent":null,"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`},
		{name: "missing progress", raw: `{"summary":"s","user_intent":[],"references":{"files":[],"directories":[],"urls":[]},"intermediate_results":[]}`},
		{name: "unknown field", raw: `{"summary":"s","user_intent":[],"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[],"extra":true}`},
		{name: "runtime-owned kind", raw: `{"kind":"context_checkpoint","summary":"s","user_intent":[],"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`},
		{name: "empty summary and intent", raw: `{"summary":"","user_intent":[],"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseCheckpointContent([]byte(tt.raw), checkpointValidationOptions{}); err == nil {
				t.Fatal("parse checkpoint error = nil")
			}
		})
	}
}

func TestParseCheckpointContentRequiresIntentForCompactedUserMessage(t *testing.T) {
	raw := `{"summary":"summary only","user_intent":[],"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`
	if _, err := parseCheckpointContent([]byte(raw), checkpointValidationOptions{RequireUserIntent: true}); err == nil {
		t.Fatal("parse checkpoint error = nil")
	}
}

func TestRepairLLMCheckpointJSONHealsCommonModelOmissionsAndQuirks(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		opts     llmCheckpointRepairOptions
		valOpts  checkpointValidationOptions
		wantErr  bool
		checkRes func(t *testing.T, got checkpointContent)
	}{
		{
			name: "omitted intermediate_results",
			raw: `{
				"summary": "Discussed architecture and inspected files.",
				"user_intent": ["Test context compaction"],
				"references": {"files": ["agent/engine.go"], "directories": [], "urls": []},
				"progress": {"completed": ["Read files"], "in_progress": [], "pending": []}
			}`,
			valOpts: checkpointValidationOptions{RequireUserIntent: true},
			checkRes: func(t *testing.T, got checkpointContent) {
				if got.IntermediateResults == nil || len(got.IntermediateResults) != 0 {
					t.Fatalf("intermediate_results = %#v, want empty non-nil slice", got.IntermediateResults)
				}
			},
		},
		{
			name: "null arrays and omitted nested references/progress fields",
			raw: `{
				"summary": "Completed initial triage.",
				"user_intent": null,
				"references": {"files": ["README.md"]},
				"progress": {"completed": "Checked logs"},
				"intermediate_results": null
			}`,
			opts: llmCheckpointRepairOptions{
				RequireUserIntent:      true,
				FallbackUserIntents:    []string{"Triage the service logs"},
				RequiredFileReferences: []string{"workspace_dir/.mistermorph/context-images/img1.png"},
			},
			valOpts: checkpointValidationOptions{
				RequireUserIntent:      true,
				RequiredFileReferences: []string{"workspace_dir/.mistermorph/context-images/img1.png"},
			},
			checkRes: func(t *testing.T, got checkpointContent) {
				if len(got.UserIntent) != 1 || got.UserIntent[0] != "Triage the service logs" {
					t.Fatalf("user_intent = %#v", got.UserIntent)
				}
				if len(got.Progress.Completed) != 1 || got.Progress.Completed[0] != "Checked logs" {
					t.Fatalf("progress.completed = %#v", got.Progress.Completed)
				}
				if len(got.References.Files) != 2 {
					t.Fatalf("references.files = %#v, want 2 entries", got.References.Files)
				}
			},
		},
		{
			name: "markdown fenced json with copied runtime_context wrapper and extra keys",
			raw: "```json\n" + `{
				"runtime_context": {
					"kind": "context_checkpoint",
					"summary": "Second compaction summary.",
					"user_intent": "Ship the fix",
					"decisions": ["Keep strict schema in storage"],
					"errors": ["checkpoint field intermediate_results is required"],
					"preferences": ["Reply concisely in Chinese"]
				},
				"instruction": "Continue from this checkpoint."
			}` + "\n```",
			valOpts: checkpointValidationOptions{RequireUserIntent: true},
			checkRes: func(t *testing.T, got checkpointContent) {
				if got.Summary != "Second compaction summary." {
					t.Fatalf("summary = %q", got.Summary)
				}
				if len(got.UserIntent) != 1 || got.UserIntent[0] != "Ship the fix" {
					t.Fatalf("user_intent = %#v", got.UserIntent)
				}
				if len(got.IntermediateResults) != 2 {
					t.Fatalf("intermediate_results = %#v, want decisions+errors folded", got.IntermediateResults)
				}
				if len(got.Constraints) != 1 || got.Constraints[0] != "Reply concisely in Chinese" {
					t.Fatalf("constraints = %#v", got.Constraints)
				}
			},
		},
		{
			name:    "truncated json still fails",
			raw:     `{"summary":`,
			wantErr: true,
		},
		{
			name:    "empty object without checkpoint substance still fails",
			raw:     `{}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repaired := repairLLMCheckpointJSON([]byte(tt.raw), tt.opts)
			got, err := parseCheckpointContent(repaired, tt.valOpts)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseCheckpointContent(%s) unexpectedly succeeded: %+v", string(repaired), got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseCheckpointContent(%s) error = %v", string(repaired), err)
			}
			if tt.checkRes != nil {
				tt.checkRes(t, got)
			}
		})
	}
}

func TestParseCheckpointContentRequiresPreparedImageReferences(t *testing.T) {
	if _, err := parseCheckpointContent([]byte(validCheckpointJSON), checkpointValidationOptions{
		RequiredFileReferences: []string{"workspace_dir/.mistermorph/context-images/image.png"},
	}); err == nil {
		t.Fatal("parse checkpoint error = nil")
	}
}

func TestParseCheckpointContentRejectsOversizedJSON(t *testing.T) {
	raw := []byte(strings.Repeat("x", maxCheckpointJSONBytes+1))
	if _, err := parseCheckpointContent(raw, checkpointValidationOptions{}); err == nil {
		t.Fatal("parse checkpoint error = nil")
	}
}

func TestParseLLMCheckpointResponseMarkdownAndLegacyCompat(t *testing.T) {
	t.Run("structured markdown without ForceJSON", func(t *testing.T) {
		got, err := parseLLMCheckpointResponse([]byte(validCheckpointMarkdown), llmCheckpointRepairOptions{
			RequireUserIntent: true,
		})
		if err != nil {
			t.Fatalf("parseLLMCheckpointResponse(markdown) error = %v", err)
		}
		if !strings.Contains(got.Summary, "Inspected the repository") {
			t.Fatalf("summary = %q", got.Summary)
		}
		if len(got.UserIntent) != 1 {
			t.Fatalf("user_intent = %#v", got.UserIntent)
		}
		msg, err := buildCheckpointMessage(got)
		if err != nil {
			t.Fatalf("buildCheckpointMessage: %v", err)
		}
		if !strings.Contains(msg.Content, "<context_checkpoint>") || !strings.Contains(msg.Content, checkpointContinueInstruction) {
			t.Fatalf("rendered checkpoint = %s", msg.Content)
		}
		roundTrip, ok := parseCheckpointEnvelope(msg)
		if !ok || !strings.Contains(roundTrip.Summary, "Inspected the repository") {
			t.Fatalf("parseCheckpointEnvelope round-trip = ok:%v content:%+v", ok, roundTrip)
		}
	})

	t.Run("freeform markdown without headings still succeeds and backfills required image refs", func(t *testing.T) {
		raw := "```markdown\nUser asked to inspect the screenshot and summarize layout issues. Checked header spacing.\n```"
		got, err := parseLLMCheckpointResponse([]byte(raw), llmCheckpointRepairOptions{
			RequireUserIntent:      true,
			FallbackUserIntents:    []string{"Inspect screenshot layout"},
			RequiredFileReferences: []string{"workspace_dir/.mistermorph/context-images/shot.png"},
		})
		if err != nil {
			t.Fatalf("parseLLMCheckpointResponse(freeform) error = %v", err)
		}
		msg, err := buildCheckpointMessage(got)
		if err != nil {
			t.Fatalf("buildCheckpointMessage: %v", err)
		}
		if !strings.Contains(msg.Content, "workspace_dir/.mistermorph/context-images/shot.png") {
			t.Fatalf("missing required image ref in rendered checkpoint:\n%s", msg.Content)
		}
	})

	t.Run("legacy persisted JSON checkpoint envelope still loads cleanly", func(t *testing.T) {
		legacyJSON := `{"runtime_context":{"kind":"context_checkpoint","summary":"Old JSON checkpoint","user_intent":["Keep compat"],"constraints":["Never break disk state"],"references":{"files":["agent/engine.go","workspace_dir/.mistermorph/compaction-archives/t1/0001-20261227T000000Z.md"],"directories":[],"urls":[]},"progress":{"completed":["step 1"],"in_progress":[],"pending":[]},"intermediate_results":["res 1"]},"instruction":"Continue from this checkpoint. Do not repeat completed work."}`
		parsed, ok := parseCheckpointEnvelope(llm.Message{Role: "user", Content: legacyJSON})
		if !ok {
			t.Fatal("parseCheckpointEnvelope failed on legacy JSON checkpoint")
		}
		if parsed.Summary != "Old JSON checkpoint" || len(parsed.Constraints) != 1 {
			t.Fatalf("parsed legacy = %+v", parsed)
		}
		if archives := extractArchivePathsFromFiles(parsed.References.Files); len(archives) != 1 {
			t.Fatalf("legacy archives = %v, want 1", archives)
		}
	})
}

func TestBuildCheckpointMessageUsesUserRoleAndRuntimeWrapper(t *testing.T) {
	content, err := parseLLMCheckpointResponse([]byte(validCheckpointMarkdown), llmCheckpointRepairOptions{})
	if err != nil {
		t.Fatalf("parse checkpoint: %v", err)
	}
	message, err := buildCheckpointMessage(content)
	if err != nil {
		t.Fatalf("build checkpoint message: %v", err)
	}
	if message.Role != "user" {
		t.Fatalf("role = %q, want user", message.Role)
	}
	if !strings.Contains(message.Content, "<context_checkpoint>") || !strings.Contains(message.Content, "</context_checkpoint>") {
		t.Fatalf("checkpoint message missing <context_checkpoint> tags:\n%s", message.Content)
	}
	if !strings.HasSuffix(message.Content, checkpointContinueInstruction) {
		t.Fatalf("checkpoint message missing continue instruction:\n%s", message.Content)
	}
	parsed, ok := parseCheckpointEnvelope(message)
	if !ok {
		t.Fatalf("parseCheckpointEnvelope failed on rendered markdown:\n%s", message.Content)
	}
	if parsed.Summary != content.Summary {
		t.Fatalf("summary = %q, want %q", parsed.Summary, content.Summary)
	}
}

func TestBuildCheckpointMessageRejectsOversizedFinalJSON(t *testing.T) {
	chunk := strings.Repeat("x", maxCheckpointStringBytes)
	content := checkpointContent{
		Summary:    chunk,
		UserIntent: []string{chunk, chunk, chunk, chunk},
		References: checkpointReferences{
			Files:       []string{},
			Directories: []string{},
			URLs:        []string{},
		},
		Progress: checkpointProgress{
			Completed:  []string{},
			InProgress: []string{},
			Pending:    []string{},
		},
		IntermediateResults: []string{},
	}
	if _, err := buildCheckpointMessage(content); err == nil {
		t.Fatal("build checkpoint message error = nil")
	}
}

func TestReplaceMessagesWithCheckpointPreservesFixedAndTail(t *testing.T) {
	messages := []llm.Message{
		{Role: "system", Content: "system"},
		{Role: "user", Content: "runtime meta"},
		{Role: "user", Content: "old task"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "call_a", Name: "read_file"}}},
		{Role: "tool", ToolCallID: "call_a", Content: "result"},
		{Role: "user", Content: "recent steer"},
		{Role: "assistant", Content: "recent response"},
	}
	original := append([]llm.Message(nil), messages...)
	checkpoint := llm.Message{Role: "user", Content: `{"runtime_context":{"kind":"context_checkpoint"}}`}

	got, err := replaceMessagesWithCheckpoint(messages, 2, transcriptSelection{Start: 2, End: 5}, checkpoint)
	if err != nil {
		t.Fatalf("replace messages: %v", err)
	}
	want := []llm.Message{messages[0], messages[1], checkpoint, messages[5], messages[6]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("messages after replacement = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(messages, original) {
		t.Fatalf("input messages mutated: %#v", messages)
	}
}

func TestReplaceMessagesWithCheckpointRejectsInvalidSelectionOrRole(t *testing.T) {
	messages := []llm.Message{
		{Role: "system", Content: "system"},
		{Role: "user", Content: "old"},
		{Role: "assistant", Content: "tail"},
	}
	tests := []struct {
		name       string
		selection  transcriptSelection
		checkpoint llm.Message
	}{
		{name: "touches fixed", selection: transcriptSelection{Start: 0, End: 2}, checkpoint: llm.Message{Role: "user", Content: "checkpoint"}},
		{name: "empty selection", selection: transcriptSelection{Start: 1, End: 1}, checkpoint: llm.Message{Role: "user", Content: "checkpoint"}},
		{name: "wrong role", selection: transcriptSelection{Start: 1, End: 2}, checkpoint: llm.Message{Role: "assistant", Content: "checkpoint"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := replaceMessagesWithCheckpoint(messages, 1, tt.selection, tt.checkpoint); err == nil {
				t.Fatal("replace messages error = nil")
			}
		})
	}
}

func TestReplaceMessagesWithCheckpointRejectsIncompleteRetainedToolExchange(t *testing.T) {
	messages := []llm.Message{
		{Role: "system", Content: "system"},
		{Role: "user", Content: "old"},
		{Role: "tool", ToolCallID: "missing_call", Content: "orphan result"},
	}
	checkpoint := llm.Message{Role: "user", Content: "checkpoint"}
	if _, err := replaceMessagesWithCheckpoint(messages, 1, transcriptSelection{Start: 1, End: 2}, checkpoint); err == nil {
		t.Fatal("replace messages error = nil")
	}
}

func TestPrepareCompactionImagesPersistsBase64AndUsesFileReference(t *testing.T) {
	workspaceDir := t.TempDir()
	rawImage := []byte("not-a-real-png-but-stable-test-data")
	messages := []llm.Message{{
		Role:    "user",
		Content: "inspect the image",
		Parts: []llm.Part{
			{Type: llm.PartTypeText, Text: "inspect the image"},
			{Type: llm.PartTypeImageBase64, MIMEType: "image/png", DataBase64: base64.StdEncoding.EncodeToString(rawImage)},
		},
	}}
	original := messages[0].Parts[1].DataBase64

	prepared, err := prepareCompactionImages(
		context.Background(),
		messages,
		pathroots.New(workspaceDir, "", ""),
	)
	if err != nil {
		t.Fatalf("prepare images: %v", err)
	}
	references := prepared.ReferencesByMessage[0]
	imageParts := prepared.ImagePartsByMessage[0]
	if len(references) != 1 || len(imageParts) != 1 {
		t.Fatalf("prepared images = %+v", prepared)
	}
	ref := references[0]
	if !strings.HasPrefix(ref.Path, "workspace_dir/.mistermorph/context-images/") {
		t.Fatalf("reference path = %q", ref.Path)
	}
	if ref.MIMEType != "image/png" || ref.SHA256 == "" || ref.Bytes != int64(len(rawImage)) {
		t.Fatalf("reference = %+v", ref)
	}
	localPath := filepath.Join(workspaceDir, filepath.FromSlash(strings.TrimPrefix(ref.Path, "workspace_dir/")))
	gotRaw, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("read persisted image: %v", err)
	}
	if !reflect.DeepEqual(gotRaw, rawImage) {
		t.Fatalf("persisted image = %q, want %q", gotRaw, rawImage)
	}
	info, err := os.Stat(localPath)
	if err != nil {
		t.Fatalf("stat persisted image: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("image mode = %o, want 600", info.Mode().Perm())
	}
	if _, ok := prepared.PreparedMessageIndexes[0]; !ok {
		t.Fatal("message index 0 not marked prepared")
	}
	if got := prepared.Messages[0].Parts; len(got) != 2 || got[1].Type != llm.PartTypeText || !strings.Contains(got[1].Text, ref.Path) {
		t.Fatalf("serialized message parts = %#v", got)
	}
	if strings.Contains(prepared.Messages[0].Parts[1].Text, original) {
		t.Fatal("serialized message still contains base64")
	}
	if messages[0].Parts[1].DataBase64 != original {
		t.Fatal("input image part mutated")
	}
}

func TestPrepareCompactionImagesRejectsRemoteImageWithoutRequest(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("remote-image"))
	}))
	defer server.Close()

	prepared, err := prepareCompactionImages(context.Background(), []llm.Message{{
		Role: "user",
		Parts: []llm.Part{{
			Type: llm.PartTypeImageURL,
			URL:  server.URL + "/image.png",
		}},
	}}, pathroots.New(t.TempDir(), "", ""))
	if err != nil {
		t.Fatalf("prepare images: %v", err)
	}
	if requests != 0 {
		t.Fatalf("requests = %d, want 0", requests)
	}
	if prepared.Failures[0] == nil {
		t.Fatal("remote image message has no failure")
	}
	if _, ok := prepared.PreparedMessageIndexes[0]; ok {
		t.Fatal("remote image message marked prepared")
	}
}

func TestPrepareCompactionImagesLeavesFailedMessageUnprepared(t *testing.T) {
	prepared, err := prepareCompactionImages(context.Background(), []llm.Message{{
		Role: "user",
		Parts: []llm.Part{{
			Type:       llm.PartTypeImageBase64,
			MIMEType:   "image/png",
			DataBase64: "not-base64",
		}},
	}}, pathroots.New(t.TempDir(), "", ""))
	if err != nil {
		t.Fatalf("prepare images: %v", err)
	}
	if _, ok := prepared.PreparedMessageIndexes[0]; ok {
		t.Fatal("failed image message marked prepared")
	}
	if prepared.Failures[0] == nil {
		t.Fatal("failed image message has no failure")
	}
}
