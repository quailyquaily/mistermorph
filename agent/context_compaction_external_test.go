package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type externalCompactionClient struct {
	mu      sync.Mutex
	handler func(int, llm.Request) (llm.Result, error)
	calls   int
}

func (c *externalCompactionClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.mu.Lock()
	idx := c.calls
	c.calls++
	h := c.handler
	c.mu.Unlock()
	return h(idx, req)
}

type externalStaticTool struct {
	name   string
	result string
}

func (t *externalStaticTool) Name() string            { return t.name }
func (t *externalStaticTool) Description() string     { return "test tool" }
func (t *externalStaticTool) ParameterSchema() string { return `{"type":"object","properties":{}}` }
func (t *externalStaticTool) Execute(context.Context, map[string]any) (string, error) {
	return t.result, nil
}

const externalValidCheckpointJSON = `{
  "summary": "Mid-turn checkpoint summary.",
  "user_intent": ["Complete turn 1 work."],
  "references": {"files": [], "directories": [], "urls": []},
  "progress": {"completed": ["step 0"], "in_progress": ["step 1"], "pending": []},
  "intermediate_results": []
}`

func TestMidTurnCompactionRemainsPersistedAfterCancelDeadlineOrStepFailureForNextPrepareHistory(t *testing.T) {
	modes := []string{"canceled", "deadline_exceeded", "step_failure"}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			stateRoot := t.TempDir()
			convKey := "telegram:cutshort:" + mode
			t0In := chathistory.ChatHistoryItem{Channel: chathistory.ChannelTelegram, Kind: chathistory.KindInboundUser, MessageID: "m0", Text: "old turn 0 question"}
			t0Out := chathistory.ChatHistoryItem{Channel: chathistory.ChannelTelegram, Kind: chathistory.KindOutboundAgent, MessageID: "m0_reply", Text: "old turn 0 answer"}
			t1In := chathistory.ChatHistoryItem{Channel: chathistory.ChannelTelegram, Kind: chathistory.KindInboundUser, MessageID: "m1", Text: "turn 1 long work"}

			priorHistory := []chathistory.ChatHistoryItem{t0In, t0Out}
			prepared1, err := contextcheckpoint.PrepareHistory(context.Background(), stateRoot, convKey, priorHistory, t1In)
			if err != nil {
				t.Fatalf("PrepareHistory turn 1: %v", err)
			}

			var execCtx context.Context
			var cancelExec context.CancelFunc
			if mode == "deadline_exceeded" {
				execCtx, cancelExec = context.WithTimeout(context.Background(), 80*time.Millisecond)
			} else {
				execCtx, cancelExec = context.WithCancel(context.Background())
			}
			defer cancelExec()

			mainCalls := 0
			client := &externalCompactionClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
				if strings.HasSuffix(req.Scene, "context_compact") {
					return llm.Result{
						Text:  externalValidCheckpointJSON,
						Usage: llm.Usage{InputTokens: 200, OutputTokens: 60, TotalTokens: 260},
					}, nil
				}
				mainCalls++
				if mainCalls == 1 {
					// Step 0 succeeds without compacting (initial estimate < 1600 trigger) and
					// reports high InputTokens so step k=1 compacts mid-turn before its main call.
					return llm.Result{
						ToolCalls: []llm.ToolCall{{ID: "call_step0", Name: "read_file", Arguments: map[string]any{"path": "a"}}},
						Usage:     llm.Usage{InputTokens: 1800, OutputTokens: 10, TotalTokens: 1810},
					}, nil
				}
				switch mode {
				case "canceled":
					cancelExec()
					return llm.Result{}, context.Canceled
				case "deadline_exceeded":
					<-execCtx.Done()
					return llm.Result{}, execCtx.Err()
				default:
					return llm.Result{}, errors.New("upstream 502 bad gateway at step 1")
				}
			}}

			reg := tools.NewRegistry()
			reg.Register(&externalStaticTool{name: "read_file", result: "step 0 tool output"})
			cfg := agent.Config{
				MaxSteps:          5,
				ContextCompaction: agent.NewContextCompactionConfig(true, 0.80),
			}
			engine := agent.New(client, reg, cfg, agent.DefaultPromptSpec(), agent.WithPromptBuilder(func(*tools.Registry, string) string {
				return "sys"
			}))

			_, _, runErr := engine.Run(execCtx, t1In.Text, agent.RunOptions{
				SessionID:              convKey,
				Model:                  "gpt-5.4",
				Scene:                  "telegram.loop",
				History:                []llm.Message{{Role: "user", Content: t0In.Text}, {Role: "assistant", Content: t0Out.Text}},
				HistoryBoundaries:      prepared1.HistoryBoundaries,
				CurrentMessageBoundary: prepared1.CurrentMessageBoundary,
				ContextWindowTokens:    4000,
				ContextCheckpointStore: prepared1.Store,
			})
			if mode != "deadline_exceeded" && runErr == nil {
				t.Fatalf("expected turn 1 error for %s, got nil", mode)
			}

			// Verify checkpoint saved at step k=1 remains persisted and valid in FileStore.
			savedCkpt, found, err := prepared1.Store.Load(context.Background())
			if err != nil || !found {
				t.Fatalf("checkpoint lost after %s: found=%v err=%v", mode, found, err)
			}
			if savedCkpt.Revision != 1 || savedCkpt.CompactionCount != 1 {
				t.Fatalf("unexpected saved checkpoint: %+v", savedCkpt)
			}

			// Turn 2 PrepareHistory when aborted Turn 1 was NOT committed to external history (channel runtime):
			t2In := chathistory.ChatHistoryItem{Channel: chathistory.ChannelTelegram, Kind: chathistory.KindInboundUser, MessageID: "m2", Text: "continue turn 2"}
			prepared2A, err := contextcheckpoint.PrepareHistory(context.Background(), stateRoot, convKey, priorHistory, t2In)
			if err != nil {
				t.Fatalf("PrepareHistory turn 2 (uncommitted turn 1): %v", err)
			}
			if _, stillThere, err := prepared2A.Store.Load(context.Background()); err != nil || !stillThere {
				t.Fatalf("PrepareHistory expired mid-turn checkpoint when turn 1 was cut short! stillThere=%v err=%v", stillThere, err)
			}
			if len(prepared2A.History) != 0 {
				t.Fatalf("PrepareHistory should filter out already-compacted turn 0 history, got %+v", prepared2A.History)
			}

			// Turn 2 PrepareHistory when aborted Turn 1 inbound item WAS recorded (Console runtime):
			prepared2B, err := contextcheckpoint.PrepareHistory(context.Background(), stateRoot, convKey, []chathistory.ChatHistoryItem{t0In, t0Out, t1In}, t2In)
			if err != nil {
				t.Fatalf("PrepareHistory turn 2 (with turn 1 inbound): %v", err)
			}
			if _, stillThere, err := prepared2B.Store.Load(context.Background()); err != nil || !stillThere {
				t.Fatalf("PrepareHistory expired mid-turn checkpoint with turn 1 inbound: %v", err)
			}
			if len(prepared2B.History) != 0 {
				t.Fatalf("PrepareHistory should filter through t1In, got %+v", prepared2B.History)
			}
		})
	}
}

func TestFileStoreLoadsLegacyOnDiskCheckpointJSONWithoutNewFields(t *testing.T) {
	stateRoot := t.TempDir()
	store, err := contextcheckpoint.NewFileStore(stateRoot, "legacy:conv")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(context.Background(), 0, agent.ContextCheckpoint{
		Version: 1, Revision: 1, Message: llm.Message{Role: "user", Content: "init"},
	}); err != nil {
		t.Fatal(err)
	}
	var checkpointPath string
	_ = filepath.WalkDir(stateRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr == nil && !d.IsDir() && d.Name() == "context_checkpoint.json" {
			checkpointPath = path
		}
		return nil
	})
	if checkpointPath == "" {
		t.Fatal("context_checkpoint.json not found")
	}
	legacyJSON := `{
  "version": 1,
  "revision": 3,
  "message": {"role": "user", "content": "legacy checkpoint message"},
  "covered_through": "b_legacy",
  "source_model": "gpt-4.1",
  "source_run_id": "run_legacy",
  "compaction_count": 2,
  "created_at": "2026-12-01T00:00:00Z",
  "updated_at": "2026-12-01T00:05:00Z"
}`
	if err := os.WriteFile(checkpointPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, found, err := store.Load(context.Background())
	if err != nil || !found {
		t.Fatalf("legacy Load failed: found=%v err=%v", found, err)
	}
	if loaded.Revision != 3 || loaded.WireRatio != 0 || len(loaded.ClearedToolCallIDs) != 0 || loaded.ClearedThrough != "" {
		t.Fatalf("unexpected loaded legacy checkpoint: %+v", loaded)
	}
}
