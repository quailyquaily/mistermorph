package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type contextCompactionTestClient struct {
	mu      sync.Mutex
	calls   []llm.Request
	handler func(int, llm.Request) (llm.Result, error)
}

func (c *contextCompactionTestClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.mu.Lock()
	index := len(c.calls)
	c.calls = append(c.calls, req)
	c.mu.Unlock()
	return c.handler(index, req)
}

func (c *contextCompactionTestClient) allCalls() []llm.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]llm.Request(nil), c.calls...)
}

func contextCompactionTestConfig() Config {
	return Config{
		MaxSteps: 5,
		ContextCompaction: ContextCompactionConfig{
			TriggerRatio: 0.80,
		},
	}
}

func contextCompactionToolResult() llm.Result {
	return llm.Result{
		ToolCalls: []llm.ToolCall{{ID: "call_one", Name: "read_file", Arguments: map[string]any{}}},
		Usage:     llm.Usage{InputTokens: 800, OutputTokens: 10, TotalTokens: 810},
	}
}

func contextCompactionResult() llm.Result {
	return llm.Result{
		Text:  validCheckpointMarkdown,
		Usage: llm.Usage{InputTokens: 300, OutputTokens: 80, TotalTokens: 380},
	}
}

func newContextCompactionEngine(client llm.Client, cfg Config) *Engine {
	registry := tools.NewRegistry()
	registry.Register(&mockTool{name: "read_file", result: "file contents"})
	return New(client, registry, cfg, DefaultPromptSpec(), WithPromptBuilder(func(*tools.Registry, string) string {
		return "system"
	}))
}

func TestRunCompactsBeforeNextMainCallAtThreshold(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			return contextCompactionToolResult(), nil
		case 1:
			if req.Scene != "chat.context_compact" {
				t.Fatalf("compaction scene = %q", req.Scene)
			}
			if len(req.Tools) != 0 || req.ForceJSON {
				t.Fatalf("compaction request tools/forceJSON = %d/%v, want 0/false", len(req.Tools), req.ForceJSON)
			}
			return contextCompactionResult(), nil
		case 2:
			return finalResponse("done"), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	store := newRunLocalCheckpointStore()
	sink := &recordingEventSink{}
	ctx := WithEventSinkContext(context.Background(), sink)
	final, runCtx, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(ctx, "old task", RunOptions{
		Model:                  "test-model",
		Scene:                  "chat.loop",
		ContextWindowTokens:    1000,
		ContextCheckpointStore: store,
		CurrentMessageBoundary: "current-boundary",
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if final == nil || final.Output != "done" {
		t.Fatalf("final = %#v", final)
	}
	if runCtx.Metrics.LLMRounds != 3 || runCtx.Metrics.TotalTokens != 1190 {
		t.Fatalf("metrics = %+v, want 3 rounds and 1190 tokens", runCtx.Metrics)
	}
	calls := client.allCalls()
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
	if requestContains(calls, 2, "old task") {
		t.Fatalf("post-compaction request still contains compacted task: %#v", calls[2].Messages)
	}
	if !requestContains(calls, 2, "<context_checkpoint>") {
		t.Fatalf("post-compaction request has no checkpoint: %#v", calls[2].Messages)
	}
	checkpoint, ok, err := store.Load(context.Background())
	if err != nil || !ok {
		t.Fatalf("load checkpoint = ok:%v err:%v", ok, err)
	}
	if checkpoint.CoveredThrough != "current-boundary" || checkpoint.Revision != 1 || checkpoint.CompactionCount != 1 {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
	if !eventsContainKind(sink.all(), EventKindContextCompactionDone) {
		t.Fatalf("events = %#v, want context compaction done", sink.all())
	}
}

func TestRunDoesNotCompactBelowThreshold(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			result := contextCompactionToolResult()
			result.Usage = llm.Usage{InputTokens: 100, OutputTokens: 10, TotalTokens: 110}
			return result, nil
		case 1:
			if strings.Contains(req.Scene, "context_compact") {
				t.Fatalf("unexpected compaction request: %+v", req)
			}
			return finalResponse("done"), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	_, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(context.Background(), "task", RunOptions{
		ContextWindowTokens: 1000,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if calls := client.allCalls(); len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
}

func TestRunContextCompactionOnlyCompactsFullSafePrefix(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		if index != 0 {
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
		if req.Scene != "chat.context_compact" {
			t.Fatalf("request scene = %q, want manual compaction", req.Scene)
		}
		if requestContains([]llm.Request{req}, 0, "/ctx compact") {
			t.Fatalf("manual command entered compaction payload: %#v", req.Messages)
		}
		for _, want := range []string{"oldest history", "middle history", "latest history"} {
			if !requestContains([]llm.Request{req}, 0, want) {
				t.Fatalf("compaction payload is missing %q: %#v", want, req.Messages)
			}
		}
		return contextCompactionResult(), nil
	}}
	store := newRunLocalCheckpointStore()
	history := []llm.Message{
		{Role: "user", Content: "oldest history"},
		{Role: "assistant", Content: "middle history"},
		{Role: "user", Content: "latest history"},
	}
	final, runCtx, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(context.Background(), "/ctx compact", RunOptions{
		Model:                  "test-model",
		Scene:                  "chat.loop",
		History:                history,
		HistoryBoundaries:      []string{"history-1", "history-2", "history-3"},
		CurrentMessageBoundary: "manual-command",
		ContextCheckpointStore: store,
		ContextCompactionOnly:  true,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if final == nil || final.Output != "Context compacted." || !final.IsLightweight {
		t.Fatalf("final = %#v", final)
	}
	if runCtx == nil || runCtx.Metrics.LLMRounds != 1 {
		t.Fatalf("run context = %#v, want one checkpoint LLM round", runCtx)
	}
	if calls := client.allCalls(); len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	checkpoint, found, err := store.Load(context.Background())
	if err != nil || !found {
		t.Fatalf("Load() found = %v, error = %v", found, err)
	}
	if checkpoint.CoveredThrough != "history-3" {
		t.Fatalf("covered through = %q, want history-3", checkpoint.CoveredThrough)
	}
}

func TestRunContextCompactionOnlyAcceptsMarkdownAndHealsOmittedJSONFields(t *testing.T) {
	tests := []struct {
		name      string
		modelText string
		wantSub   string
	}{
		{
			name:      "alma style markdown summary without ForceJSON",
			modelText: "## Summary\nSummarized early turns in plain Markdown.\n\n## User Intent\n- Test /compact\n\n## Progress\n- Completed: Ran initial check\n",
			wantSub:   "Summarized early turns in plain Markdown.",
		},
		{
			name:      "legacy json missing intermediate_results",
			modelText: `{"summary":"Summarized early turns.","user_intent":["Test /compact"],"references":{"files":["agent/engine.go"]},"progress":{"completed":["Ran initial check"]}}`,
			wantSub:   "Summarized early turns.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
				if index != 0 {
					return llm.Result{}, fmt.Errorf("unexpected call %d", index)
				}
				if req.ForceJSON {
					t.Fatal("checkpoint request must not set ForceJSON")
				}
				return llm.Result{Text: tt.modelText}, nil
			}}
			store := newRunLocalCheckpointStore()
			history := []llm.Message{
				{Role: "user", Content: "oldest history"},
				{Role: "assistant", Content: "middle history"},
				{Role: "user", Content: "latest history"},
			}
			final, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(context.Background(), "/compact", RunOptions{
				Model:                  "test-model",
				Scene:                  "chat.loop",
				History:                history,
				HistoryBoundaries:      []string{"history-1", "history-2", "history-3"},
				CurrentMessageBoundary: "manual-command",
				ContextCheckpointStore: store,
				ContextCompactionOnly:  true,
			})
			if err != nil {
				t.Fatalf("manual compaction error = %v", err)
			}
			if final == nil || final.Output != "Context compacted." {
				t.Fatalf("final = %#v", final)
			}
			checkpoint, found, err := store.Load(context.Background())
			if err != nil || !found {
				t.Fatalf("Load() found = %v, error = %v", found, err)
			}
			if !strings.Contains(checkpoint.Message.Content, "<context_checkpoint>") || !strings.Contains(checkpoint.Message.Content, tt.wantSub) {
				t.Fatalf("unexpected checkpoint envelope:\n%s", checkpoint.Message.Content)
			}
		})
	}
}

func TestRunContextCompactionOnlyRespectsDisabledConfig(t *testing.T) {
	enabled := false
	cfg := contextCompactionTestConfig()
	cfg.ContextCompaction.Enabled = &enabled
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		return llm.Result{}, fmt.Errorf("unexpected request %d: %#v", index, req)
	}}
	_, _, err := newContextCompactionEngine(client, cfg).Run(context.Background(), "/ctx compact", RunOptions{
		History:               []llm.Message{{Role: "user", Content: "old history"}},
		ContextCompactionOnly: true,
	})
	if !errors.Is(err, ErrContextCompactionDisabled) {
		t.Fatalf("Run() error = %v, want ErrContextCompactionDisabled", err)
	}
	if calls := client.allCalls(); len(calls) != 0 {
		t.Fatalf("calls = %d, want 0", len(calls))
	}
}

func TestRunActiveCompactionFailureKeepsOriginalMessages(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			return contextCompactionToolResult(), nil
		case 1:
			return llm.Result{Text: `{"summary":`}, nil
		case 2:
			if !requestContains([]llm.Request{req}, 0, "old task") {
				t.Fatalf("original task was removed after failed compaction: %#v", req.Messages)
			}
			return finalResponse("done"), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	sink := &recordingEventSink{}
	ctx := WithEventSinkContext(context.Background(), sink)
	_, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(ctx, "old task", RunOptions{ContextWindowTokens: 1000})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !eventsContainKind(sink.all(), EventKindContextCompactionFailed) {
		t.Fatalf("events = %#v, want context compaction failed", sink.all())
	}
}

func TestRunReportsActiveCompactionFailureWithContextLengthError(t *testing.T) {
	providerErr := llm.MarkContextLengthError(errors.New("maximum context length exceeded"))
	client := &contextCompactionTestClient{handler: func(index int, _ llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			return contextCompactionToolResult(), nil
		case 1:
			return llm.Result{Text: `{"summary":`}, nil
		case 2:
			return llm.Result{}, providerErr
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	_, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(context.Background(), "old task", RunOptions{
		ContextWindowTokens: 1000,
	})
	if !errors.Is(err, providerErr) {
		t.Fatalf("Run() error = %v, want provider context error", err)
	}
	if !strings.Contains(err.Error(), "context compaction failed") {
		t.Fatalf("Run() error = %v, want compaction failure reason", err)
	}
	if calls := client.allCalls(); len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
}

func TestRunRetriesContextLengthErrorOnceAfterCompaction(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			return llm.Result{}, llm.MarkContextLengthError(errors.New("too long"))
		case 1:
			return contextCompactionResult(), nil
		case 2:
			return finalResponse("done"), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	history := []llm.Message{{Role: "user", Content: strings.Repeat("old history ", 20)}}
	final, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(context.Background(), "current task", RunOptions{
		Scene:               "telegram.loop",
		History:             history,
		HistoryBoundaries:   []string{"old-boundary"},
		ContextWindowTokens: 10000,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if final == nil || final.Output != "done" {
		t.Fatalf("final = %#v", final)
	}
	if calls := client.allCalls(); len(calls) != 3 || calls[1].Scene != "telegram.context_compact" {
		t.Fatalf("calls = %#v", calls)
	}
}

func TestRunDoesNotRetryContextLengthErrorTwice(t *testing.T) {
	providerErr := llm.MarkContextLengthError(errors.New("still too long"))
	client := &contextCompactionTestClient{handler: func(index int, _ llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			return llm.Result{}, providerErr
		case 1:
			return contextCompactionResult(), nil
		case 2:
			return llm.Result{}, providerErr
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	_, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(context.Background(), "current", RunOptions{
		History:             []llm.Message{{Role: "user", Content: "old"}},
		ContextWindowTokens: 10000,
	})
	if !errors.Is(err, providerErr) {
		t.Fatalf("run error = %v, want provider error", err)
	}
	if calls := client.allCalls(); len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
}

func TestRunLoadsPersistedCheckpointOnNextRun(t *testing.T) {
	store := newRunLocalCheckpointStore()
	checkpointContent, err := parseCheckpointContent([]byte(validCheckpointJSON), checkpointValidationOptions{})
	if err != nil {
		t.Fatalf("parse checkpoint: %v", err)
	}
	message, err := buildCheckpointMessage(checkpointContent)
	if err != nil {
		t.Fatalf("build checkpoint: %v", err)
	}
	if err := store.Save(context.Background(), 0, ContextCheckpoint{Version: 1, Revision: 1, Message: message, CoveredThrough: "old-boundary"}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}
	client := newMockClient(finalResponse("done"))
	_, _, err = New(client, tools.NewRegistry(), contextCompactionTestConfig(), DefaultPromptSpec()).Run(context.Background(), "new task", RunOptions{
		ContextCheckpointStore: store,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	calls := client.allCalls()
	if len(calls) != 1 || !requestContains(calls, 0, "<context_checkpoint>") {
		t.Fatalf("request does not contain loaded checkpoint: %#v", calls)
	}
}

func TestRunDisableContextCompactionOverridesDefault(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		if strings.Contains(req.Scene, "context_compact") {
			t.Fatalf("unexpected compaction request: %+v", req)
		}
		if index == 0 {
			return contextCompactionToolResult(), nil
		}
		return finalResponse("done"), nil
	}}
	_, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(context.Background(), "awareness task", RunOptions{
		ContextWindowTokens:      1000,
		DisableContextCompaction: true,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if calls := client.allCalls(); len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
}

func TestRunUsesContextWindowFromCurrentProfile(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			if strings.Contains(req.Scene, "context_compact") {
				t.Fatalf("large-window run compacted unexpectedly")
			}
			return finalResponse("large"), nil
		case 1:
			if req.Scene != "chat.context_compact" {
				t.Fatalf("small-window first request scene = %q, want compaction", req.Scene)
			}
			return contextCompactionResult(), nil
		case 2:
			return finalResponse("small"), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	engine := newContextCompactionEngine(client, contextCompactionTestConfig())
	history := []llm.Message{
		{Role: "user", Content: strings.Repeat("first profile history ", 80)},
		{Role: "assistant", Content: strings.Repeat("assistant history ", 80)},
	}
	if _, _, err := engine.Run(context.Background(), "current", RunOptions{
		Model:               "large-profile-model",
		Scene:               "chat.loop",
		History:             history,
		ContextWindowTokens: 10000,
	}); err != nil {
		t.Fatalf("large-window run: %v", err)
	}
	if _, _, err := engine.Run(context.Background(), "current", RunOptions{
		Model:               "small-profile-model",
		Scene:               "chat.loop",
		History:             history,
		ContextWindowTokens: 1000,
	}); err != nil {
		t.Fatalf("small-window run: %v", err)
	}
	if calls := client.allCalls(); len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
}

func TestContextCompactionUsageIsWrittenToUsageJournal(t *testing.T) {
	baseClient := &contextCompactionTestClient{handler: func(index int, _ llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			return contextCompactionToolResult(), nil
		case 1:
			return contextCompactionResult(), nil
		case 2:
			return finalResponse("done"), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	usageDBPath := filepath.Join(t.TempDir(), "usage.db")
	usageClient := llmstats.WrapClient(baseClient, llmstats.ClientOptions{
		Provider:     "test",
		DefaultModel: "test-model",
		UsageDBPath:  usageDBPath,
	}).(*llmstats.UsageClient)
	engine := newContextCompactionEngine(usageClient, contextCompactionTestConfig())
	if _, _, err := engine.Run(context.Background(), "old task", RunOptions{
		Model:               "test-model",
		Scene:               "chat.loop",
		ContextWindowTokens: 1000,
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if err := usageClient.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	records, err := llmstats.ReadUsageRecords(context.Background(), usageDBPath)
	if err != nil {
		t.Fatalf("ReadUsageRecords() error = %v", err)
	}
	found := false
	for _, rec := range records {
		found = found || rec.Scene == "chat.context_compact"
	}
	if !found {
		t.Fatalf("usage records do not contain compaction scene: %+v", records)
	}
}

func TestRunCompactionSendsRealImagePartAndPersistsReference(t *testing.T) {
	rawImage := []byte("stable-image-data")
	hash := sha256.Sum256(rawImage)
	wantPath := fmt.Sprintf("workspace_dir/.mistermorph/context-images/%x.png", hash)
	wantBase64 := base64.StdEncoding.EncodeToString(rawImage)
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			if req.Scene != "chat.context_compact" {
				t.Fatalf("first request scene = %q, want compaction", req.Scene)
			}
			if len(req.Messages) != 2 || len(req.Messages[1].Parts) < 2 {
				t.Fatalf("compaction messages = %#v", req.Messages)
			}
			if !strings.Contains(req.Messages[1].Parts[0].Text, wantPath) {
				t.Fatalf("serialized payload has no file reference: %s", req.Messages[1].Parts[0].Text)
			}
			if strings.Contains(req.Messages[1].Parts[0].Text, wantBase64) {
				t.Fatal("serialized payload still contains image base64")
			}
			foundImagePart := false
			for _, part := range req.Messages[1].Parts[1:] {
				if part.Type == llm.PartTypeImageBase64 && part.DataBase64 == wantBase64 {
					foundImagePart = true
				}
			}
			if !foundImagePart {
				t.Fatalf("compaction request has no real image part: %#v", req.Messages[1].Parts)
			}
			return llm.Result{Text: fmt.Sprintf(`{"summary":"image inspected","user_intent":["inspect image"],"references":{"files":[%q],"directories":[],"urls":[]},"progress":{"completed":[],"in_progress":[],"pending":[]},"intermediate_results":[]}`, wantPath)}, nil
		case 1:
			return finalResponse("done"), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	store := newRunLocalCheckpointStore()
	workspaceDir := t.TempDir()
	ctx := pathroots.WithWorkspaceDir(context.Background(), workspaceDir)
	history := []llm.Message{
		{
			Role:    "user",
			Content: "inspect image",
			Parts: []llm.Part{
				{Type: llm.PartTypeText, Text: "inspect image"},
				{Type: llm.PartTypeImageBase64, MIMEType: "image/png", DataBase64: wantBase64},
			},
		},
		{Role: "assistant", Content: strings.Repeat("working on image ", 20)},
	}
	if _, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(ctx, "continue", RunOptions{
		Model:                  "test-model",
		Scene:                  "chat.loop",
		History:                history,
		ContextWindowTokens:    300,
		ContextCheckpointStore: store,
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	checkpoint, found, err := store.Load(context.Background())
	if err != nil || !found {
		t.Fatalf("Load() found = %v, error = %v", found, err)
	}
	if !strings.Contains(checkpoint.Message.Content, wantPath) || strings.Contains(checkpoint.Message.Content, wantBase64) {
		t.Fatalf("checkpoint content = %s", checkpoint.Message.Content)
	}
}

func TestForceConclusionUsesContextCompaction(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			return contextCompactionToolResult(), nil
		case 1:
			if req.Scene != "chat.context_compact" {
				t.Fatalf("force-conclusion second request scene = %q, want compaction", req.Scene)
			}
			return contextCompactionResult(), nil
		case 2:
			if !requestContains([]llm.Request{req}, 0, "Provide your final output NOW") {
				t.Fatalf("force-conclusion instruction missing: %#v", req.Messages)
			}
			return finalResponse("done"), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected call %d", index)
		}
	}}
	cfg := contextCompactionTestConfig()
	cfg.MaxSteps = 1
	final, _, err := newContextCompactionEngine(client, cfg).Run(context.Background(), "task", RunOptions{
		Model:               "test-model",
		Scene:               "chat.loop",
		ContextWindowTokens: 1000,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if final == nil || final.Output != "done" {
		t.Fatalf("final = %#v", final)
	}
}

func TestUnknownWindowCompactionReserves16000(t *testing.T) {
	history := []llm.Message{{Role: "user", Content: "old history"}, {Role: "assistant", Content: "old answer"}}
	for _, tt := range []struct {
		name       string
		manual     bool
		checkpoint int
	}{
		{name: "passive", checkpoint: 1},
		{name: "manual", manual: true, checkpoint: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &contextCompactionTestClient{handler: func(index int, _ llm.Request) (llm.Result, error) {
				switch {
				case index < tt.checkpoint:
					return llm.Result{}, llm.MarkContextLengthError(errors.New("too long"))
				case index == tt.checkpoint:
					return contextCompactionResult(), nil
				default:
					return finalResponse("done"), nil
				}
			}}
			engine := newContextCompactionEngine(client, contextCompactionTestConfig())
			if _, _, err := engine.Run(context.Background(), "current", RunOptions{
				History:               history,
				ContextCompactionOnly: tt.manual,
			}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			calls := client.allCalls()
			if len(calls) <= tt.checkpoint || !strings.HasSuffix(calls[tt.checkpoint].Scene, "context_compact") {
				t.Fatalf("calls = %#v", calls)
			}
			if got := calls[tt.checkpoint].Parameters["max_tokens"]; got != 16000 {
				t.Fatalf("checkpoint max_tokens = %v, want 16000", got)
			}
		})
	}
	decision := (&Engine{}).manualContextCompactionDecision(&engineLoopState{
		contextCompaction: resolveContextCompactionConfig(ContextCompactionConfig{}, false),
		messages:          history,
	})
	if decision.OutputReserve != 16000 {
		t.Fatalf("manual output reserve = %d, want 16000", decision.OutputReserve)
	}
}

func TestContextCompactionReleaseTargetIgnoresCheckpointCap(t *testing.T) {
	for _, tt := range []struct{ reserve, want int }{
		{0, 40_000}, {2000, 42_000}, {4096, 44_096}, {6553, 44_096}, {12800, 44_096}, {16000, 44_096}, {64000, 44_096},
	} {
		decision := contextCompactionDecision{EstimatedInput: 100_000, InputLimit: 100_000, OutputReserve: tt.reserve}
		if got := contextCompactionReleaseTarget(decision, &engineLoopState{}, nil); got != tt.want {
			t.Errorf("release target with reserve %d = %d, want %d", tt.reserve, got, tt.want)
		}
	}
}

func TestCompactContextRetriesWithSmallerCapOnContextLengthError(t *testing.T) {
	tooLong := llm.MarkContextLengthError(errors.New("too long"))
	tooLongAgain := llm.MarkContextLengthError(errors.New("still too long"))
	other := errors.New("openai responses incomplete: max_output_tokens")
	for _, tt := range []struct {
		name    string
		reserve int
		errs    []error
		caps    []int
		wantErr error
	}{
		{name: "second request succeeds", reserve: 64000, errs: []error{tooLong}, caps: []int{16000, 4096}},
		{name: "second request fails", reserve: 64000, errs: []error{tooLong, tooLongAgain}, caps: []int{16000, 4096}, wantErr: tooLongAgain},
		{name: "unknown reserve", reserve: 0, errs: []error{tooLong}, caps: []int{16000, 4096}},
		{name: "cap just above", reserve: 4097, errs: []error{tooLong}, caps: []int{4097, 4096}},
		{name: "cap already 4096", reserve: 4096, errs: []error{tooLong}, caps: []int{4096}, wantErr: tooLong},
		{name: "another error", reserve: 64000, errs: []error{other}, caps: []int{16000}, wantErr: other},
		{name: "no error", reserve: 12800, caps: []int{12800}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &contextCompactionTestClient{handler: func(index int, _ llm.Request) (llm.Result, error) {
				if index < len(tt.errs) {
					return llm.Result{}, tt.errs[index]
				}
				return contextCompactionResult(), nil
			}}
			var logs bytes.Buffer
			extra := map[string]any{"temperature": 0.2}
			st := &engineLoopState{
				messages: []llm.Message{
					{Role: "system", Content: "system"},
					{Role: "user", Content: "private history"},
					{Role: "assistant", Content: "private answer"},
					{Role: "user", Content: "task"},
				},
				fixedMessageCount:   1,
				extraParams:         extra,
				contextWindowTokens: 200_000,
				checkpointStore:     newRunLocalCheckpointStore(),
				agentCtx:            NewContext("task", 5),
				log:                 slog.New(slog.NewTextHandler(&logs, nil)),
			}
			err := newContextCompactionEngine(client, contextCompactionTestConfig()).compactContext(
				context.Background(), st, 0, contextCompactionDecision{CompactFullPrefix: true, OutputReserve: tt.reserve})
			if tt.wantErr == nil && err != nil || tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("compactContext() error = %v, want %v", err, tt.wantErr)
			}
			calls := client.allCalls()
			if len(calls) != len(tt.caps) {
				t.Fatalf("calls = %d, want %d", len(calls), len(tt.caps))
			}
			for i, call := range calls {
				if call.Parameters["max_tokens"] != tt.caps[i] || call.Parameters["temperature"] != 0.2 {
					t.Errorf("call %d parameters = %v, want max_tokens %d", i, call.Parameters, tt.caps[i])
				}
				if call.MaxRetries != 3 || call.MinRequestTimeout != 300*time.Second {
					t.Errorf("call %d retries/timeout = %d/%s, want 3/5m0s", i, call.MaxRetries, call.MinRequestTimeout)
				}
			}
			if _, ok := extra["max_tokens"]; ok {
				t.Error("the run's own parameters were changed")
			}

			lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
			if len(tt.errs) == 0 {
				if logs.Len() != 0 {
					t.Fatalf("logs = %q, want none", logs.String())
				}
				return
			}
			if len(lines) != len(tt.errs) {
				t.Fatalf("log lines = %q, want %d", lines, len(tt.errs))
			}
			for i, line := range lines {
				for _, want := range []string{
					"level=WARN",
					fmt.Sprintf("max_output_tokens=%d ", tt.caps[i]),
					fmt.Sprintf("output_reserve=%d ", tt.reserve),
					"context_window_tokens=200000 ",
					"elapsed=",
					tt.errs[i].Error(),
				} {
					if !strings.Contains(line, want) {
						t.Errorf("log line %q is missing %q", line, want)
					}
				}
				if strings.Contains(line, "private") {
					t.Errorf("log line has message content: %q", line)
				}
			}
		})
	}
}

func TestOnlyCheckpointRequestsOverrideTimeoutAndRetries(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(index int, _ llm.Request) (llm.Result, error) {
		switch index {
		case 0:
			return contextCompactionToolResult(), nil
		case 1:
			return contextCompactionResult(), nil
		default:
			return finalResponse("done"), nil
		}
	}}
	if _, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(context.Background(), "old task", RunOptions{
		Scene:               "chat.loop",
		ContextWindowTokens: 1000,
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	calls := client.allCalls()
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
	for i, call := range calls {
		wantRetries, wantTimeout := 0, time.Duration(0)
		if call.Scene == "chat.context_compact" {
			wantRetries, wantTimeout = 3, 300*time.Second
		} else if i == 1 {
			t.Fatalf("second call scene = %q, want compaction", call.Scene)
		}
		if call.MaxRetries != wantRetries || call.MinRequestTimeout != wantTimeout {
			t.Errorf("%s: retries/timeout = %d/%s, want %d/%s", call.Scene, call.MaxRetries, call.MinRequestTimeout, wantRetries, wantTimeout)
		}
	}
}

// A conversation of one-step turns has no measured input when a turn starts: its first request
// compacts once the estimate reaches the trigger, not only past the end of the window.
func TestRunCompactsBeforeFirstMainCallAtTrigger(t *testing.T) {
	var history []llm.Message
	for i := 0; i < 12; i++ {
		history = append(history,
			llm.Message{Role: "user", Content: "old question " + strings.Repeat("lorem ipsum ", 60)},
			llm.Message{Role: "assistant", Content: "old answer " + strings.Repeat("dolor sit ", 60)},
		)
	}
	estimate := estimateMainRequestTokens(history, nil)
	for _, tt := range []struct {
		name       string
		window     int64
		maxTrigger int
		wantReason string
	}{
		// A window this small reserves 4096 tokens for output; the rest is the input limit.
		{name: "estimate between the trigger and the input limit", window: int64(estimate*12/10 + 4096), wantReason: "input_threshold"},
		{name: "estimate at the capped trigger of a large window", window: 1_000_000, maxTrigger: estimate / 2, wantReason: "input_threshold"},
		{name: "estimate over the input limit", window: int64(estimate/2 + 4096), wantReason: "estimated_input_over_limit"},
		{name: "estimate below the trigger", window: 1_000_000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
				if strings.HasSuffix(req.Scene, "context_compact") {
					return contextCompactionResult(), nil
				}
				return finalResponse("done"), nil
			}}
			cfg := contextCompactionTestConfig()
			cfg.ContextCompaction.MaxTriggerTokens = tt.maxTrigger
			sink := &recordingEventSink{}
			if _, _, err := newContextCompactionEngine(client, cfg).Run(WithEventSinkContext(context.Background(), sink), "current", RunOptions{
				Model:                  "test-model",
				Scene:                  "chat.loop",
				History:                history,
				ContextWindowTokens:    tt.window,
				ContextCheckpointStore: newRunLocalCheckpointStore(),
			}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			calls := client.allCalls()
			if tt.wantReason == "" {
				if len(calls) != 1 || strings.HasSuffix(calls[0].Scene, "context_compact") {
					t.Fatalf("calls = %d (first scene %q), want the main request alone", len(calls), calls[0].Scene)
				}
				return
			}
			if len(calls) != 2 || !strings.HasSuffix(calls[0].Scene, "context_compact") {
				t.Fatalf("calls = %d (first scene %q), want a compaction before the main request", len(calls), calls[0].Scene)
			}
			reason := ""
			for _, event := range sink.all() {
				if event.Kind == EventKindContextCompactionStart {
					reason = event.Reason
				}
			}
			if reason != tt.wantReason {
				t.Fatalf("compaction reason = %q, want %q", reason, tt.wantReason)
			}
			if !requestContains(calls, 1, "<context_checkpoint>") {
				t.Fatalf("first main request has no checkpoint: %#v", calls[1].Messages)
			}
		})
	}
}

// When what cannot be compacted is itself over the trigger, the input stays over it after a
// compaction. The run must not compact again before every request: only once enough has been
// added since the checkpoint.
func TestRunDoesNotCompactAgainForLittleGain(t *testing.T) {
	var history []llm.Message
	for i := 0; i < 12; i++ {
		history = append(history,
			llm.Message{Role: "user", Content: "old question " + strings.Repeat("lorem ipsum ", 60)},
			llm.Message{Role: "assistant", Content: "old answer " + strings.Repeat("dolor sit ", 60)},
		)
	}
	const maxTrigger = 2000
	minGain := minPreventiveCompactionGain(maxTrigger)
	for _, tt := range []struct {
		name            string
		measuredTokens  int
		toolResult      string
		wantCompactions int
	}{
		// When post-compaction measured input drops just below the trigger (so anti-thrash
		// verification succeeds without suspending) and then crosses the trigger again, two
		// requests go out without a compaction until the steps since the checkpoint add up to
		// the minimum gain.
		{name: "small tool results", measuredTokens: maxTrigger - 5, toolResult: strings.Repeat("x", 360), wantCompactions: 2},
		// Each step adds far more than the minimum gain after dropping below the trigger, so
		// every request is compacted for except the second (where only the newest tool block exists).
		{name: "large tool results", measuredTokens: maxTrigger - 5, toolResult: strings.Repeat("x", 3*minGain*20), wantCompactions: 3},
		// When post-compaction measured input remains at or above the trigger, anti-thrash
		// suspends preventive re-compaction until usage grows past the re-arm ceiling.
		{name: "steady-state above trigger suspends thrash", measuredTokens: 5000, toolResult: "file contents", wantCompactions: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mainCalls := 0
			client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
				if strings.HasSuffix(req.Scene, "context_compact") {
					return contextCompactionResult(), nil
				}
				mainCalls++
				if mainCalls > 3 {
					return finalResponse("done"), nil
				}
				return llm.Result{
					ToolCalls: []llm.ToolCall{{ID: fmt.Sprintf("call_%d", mainCalls), Name: "read_file", Arguments: map[string]any{"path": fmt.Sprint(mainCalls)}}},
					Usage:     llm.Usage{InputTokens: tt.measuredTokens, OutputTokens: 10, TotalTokens: tt.measuredTokens + 10},
				}, nil
			}}
			cfg := contextCompactionTestConfig()
			cfg.MaxSteps = 10
			cfg.ContextCompaction.MaxTriggerTokens = maxTrigger
			registry := tools.NewRegistry()
			registry.Register(&mockTool{name: "read_file", result: tt.toolResult})
			engine := New(client, registry, cfg, DefaultPromptSpec(), WithPromptBuilder(func(*tools.Registry, string) string {
				return "system"
			}))
			final, _, err := engine.Run(context.Background(), "current", RunOptions{
				Model:                  "test-model",
				Scene:                  "chat.loop",
				History:                history,
				ContextWindowTokens:    1_000_000,
				ContextCheckpointStore: newRunLocalCheckpointStore(),
			})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if final == nil || final.Output != "done" {
				t.Fatalf("final = %#v", final)
			}
			compactions := 0
			for _, call := range client.allCalls() {
				if strings.HasSuffix(call.Scene, "context_compact") {
					compactions++
				}
			}
			if compactions != tt.wantCompactions {
				t.Fatalf("compactions = %d, want %d", compactions, tt.wantCompactions)
			}
		})
	}
}

func TestMinPreventiveCompactionGain(t *testing.T) {
	for _, tt := range []struct{ trigger, want int }{
		{trigger: 180_000, want: checkpointRetainedTokens},
		{trigger: 32_768, want: checkpointRetainedTokens},
		{trigger: 15_000, want: 1875},
		{trigger: 6_400, want: 800},
		{trigger: 4, want: 1},
	} {
		if got := minPreventiveCompactionGain(tt.trigger); got != tt.want {
			t.Fatalf("minPreventiveCompactionGain(%d) = %d, want %d", tt.trigger, got, tt.want)
		}
	}
}

// A compaction turned down for little gain is not an attempt: when the provider then refuses
// the request as too long, the run still compacts and sends it again.
func TestRunCompactsOnContextLengthErrorAfterALowGainSkip(t *testing.T) {
	var history []llm.Message
	for i := 0; i < 12; i++ {
		history = append(history,
			llm.Message{Role: "user", Content: "old question " + strings.Repeat("lorem ipsum ", 60)},
			llm.Message{Role: "assistant", Content: "old answer " + strings.Repeat("dolor sit ", 60)},
		)
	}
	mainCalls := 0
	var scenes []string
	client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
		scenes = append(scenes, req.Scene)
		if strings.HasSuffix(req.Scene, "context_compact") {
			return contextCompactionResult(), nil
		}
		mainCalls++
		switch mainCalls {
		case 1:
			return llm.Result{
				ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "read_file", Arguments: map[string]any{"path": "a"}}},
				Usage:     llm.Usage{InputTokens: 5000, OutputTokens: 10, TotalTokens: 5010},
			}, nil
		case 2:
			// The request the guard let go without a compaction.
			return llm.Result{}, llm.MarkContextLengthError(errors.New("too long"))
		default:
			return finalResponse("done"), nil
		}
	}}
	cfg := contextCompactionTestConfig()
	cfg.ContextCompaction.MaxTriggerTokens = 2000
	sink := &recordingEventSink{}
	final, _, err := newContextCompactionEngine(client, cfg).Run(WithEventSinkContext(context.Background(), sink), "current", RunOptions{
		Model:                  "test-model",
		Scene:                  "chat.loop",
		History:                history,
		ContextWindowTokens:    1_000_000,
		ContextCheckpointStore: newRunLocalCheckpointStore(),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if final == nil || final.Output != "done" {
		t.Fatalf("final = %#v", final)
	}
	want := []string{"chat.context_compact", "chat.loop", "chat.loop", "chat.context_compact", "chat.loop"}
	if strings.Join(scenes, ",") != strings.Join(want, ",") {
		t.Fatalf("requests = %v, want %v", scenes, want)
	}
	var reasons []string
	for _, event := range sink.all() {
		if event.Kind == EventKindContextCompactionStart {
			reasons = append(reasons, event.Reason)
		}
	}
	if strings.Join(reasons, ",") != "input_threshold,context_length_error" {
		t.Fatalf("compaction reasons = %v, want the trigger's, then the context length error's", reasons)
	}
}

// A first turn whose tools, system prompt and message are already over the trigger has nothing
// to fold: the request goes out without a compaction being tried, and none is reported failed.
func TestRunDoesNotTryACompactionWithNothingToFold(t *testing.T) {
	client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
		return finalResponse("done"), nil
	}}
	cfg := contextCompactionTestConfig()
	cfg.ContextCompaction.MaxTriggerTokens = 1
	sink := &recordingEventSink{}
	final, _, err := newContextCompactionEngine(client, cfg).Run(WithEventSinkContext(context.Background(), sink), "current "+strings.Repeat("lorem ipsum ", 200), RunOptions{
		Model:                  "test-model",
		Scene:                  "chat.loop",
		ContextWindowTokens:    1_000_000,
		ContextCheckpointStore: newRunLocalCheckpointStore(),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if final == nil || final.Output != "done" {
		t.Fatalf("final = %#v", final)
	}
	calls := client.allCalls()
	if len(calls) != 1 || calls[0].Scene != "chat.loop" {
		t.Fatalf("requests = %d (first scene %q), want the main request alone", len(calls), calls[0].Scene)
	}
	for _, event := range sink.all() {
		if event.Kind == EventKindContextCompactionStart || event.Kind == EventKindContextCompactionFailed {
			t.Fatalf("a compaction was reported (%s) although there was nothing to fold", event.Kind)
		}
	}
}
