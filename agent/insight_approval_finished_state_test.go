package agent

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// The approvals file holds a paused run only while it can be resumed. Once its approval is denied
// or consumed, the record keeps the invocation an approval card lists and nothing of the run, and
// a second Resume of a consumed approval is refused as consumed.
func TestInsight_FinishedApprovalKeepsOnlyTheInvocation(t *testing.T) {
	root := t.TempDir()
	store, err := guard.NewFileApprovalStore(filepath.Join(root, "approvals.json"), filepath.Join(root, "locks"))
	if err != nil {
		t.Fatalf("NewFileApprovalStore() error = %v", err)
	}
	g := approvalGuard(store, nil)
	ctx := context.Background()

	pause := func(t *testing.T) (*Engine, string, int) {
		t.Helper()
		reg := tools.NewRegistry()
		reg.Register(&mockTool{name: "bash", result: "bash-result"})
		client := newMockClient(
			llm.Result{ToolCalls: []llm.ToolCall{{ID: "bash-1", Name: "bash", Arguments: map[string]any{"cmd": "echo hi"}}}},
			finalResponse("done"),
		)
		e := New(client, reg, Config{MaxSteps: 4}, DefaultPromptSpec(), WithGuard(g))
		pending, _, err := e.Run(ctx, "run echo hi", RunOptions{})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		id := pendingApprovalID(t, pending)
		rec, _, err := g.GetApproval(ctx, id)
		if err != nil {
			t.Fatalf("GetApproval() error = %v", err)
		}
		if rs, err := unmarshalResumeState(rec.ResumeState); err != nil || len(rs.Messages) == 0 {
			t.Fatalf("pending record: messages = %d, error = %v; want the paused run", len(rs.Messages), err)
		}
		return e, id, len(rec.ResumeState)
	}
	checkFinished := func(t *testing.T, id string, pausedSize int) {
		t.Helper()
		rec, _, err := g.GetApproval(ctx, id)
		if err != nil {
			t.Fatalf("GetApproval() error = %v", err)
		}
		rs, err := unmarshalResumeState(rec.ResumeState)
		if err != nil {
			t.Fatalf("unmarshalResumeState() error = %v", err)
		}
		if len(rs.Messages) != 0 || rs.AgentCtx.Task != "" || len(rec.ResumeState) >= pausedSize {
			t.Fatalf("finished record still holds the run: %d messages, task %q, %d bytes (paused: %d)", len(rs.Messages), rs.AgentCtx.Task, len(rec.ResumeState), pausedSize)
		}
		tool, ok := PendingApprovalToolFromResumeState(rec.ResumeState)
		if !ok || tool.Name != "bash" || tool.Params["cmd"] != "echo hi" {
			t.Fatalf("PendingApprovalToolFromResumeState() = %+v, %v; want the bash invocation", tool, ok)
		}
	}

	t.Run("denied", func(t *testing.T) {
		_, id, size := pause(t)
		if err := g.ResolveApproval(ctx, id, guard.ApprovalDenied, "tester", ""); err != nil {
			t.Fatalf("ResolveApproval() error = %v", err)
		}
		checkFinished(t, id, size)
	})
	t.Run("consumed", func(t *testing.T) {
		e, id, size := pause(t)
		if err := g.ResolveApproval(ctx, id, guard.ApprovalApproved, "tester", ""); err != nil {
			t.Fatalf("ResolveApproval() error = %v", err)
		}
		final, _, err := e.Resume(ctx, id)
		if err != nil || final == nil || final.Output != "done" {
			t.Fatalf("Resume() = %+v, %v; want the run finished", final, err)
		}
		checkFinished(t, id, size)
		if _, _, err := e.Resume(ctx, id); !errors.Is(err, guard.ErrApprovalAlreadyConsumed) {
			t.Fatalf("second Resume() error = %v, want ErrApprovalAlreadyConsumed", err)
		}
	})
}

// What a tool described for its approval card stands in for its real parameters in the finished
// state, which may hold a secret.
func TestInsight_FinishedResumeStateKeepsDisplayNotParams(t *testing.T) {
	finished := finishedResumeState(resumeState{
		Messages: []llm.Message{{Role: "user", Content: "secret talk"}},
		PendingTool: pendingToolSnapshot{
			ToolCall: ToolCall{Name: "secret_set", Params: map[string]any{"value": "hunter2"}},
			Display:  map[string]any{"name": "API_KEY"},
		},
	})
	data, err := marshalResumeState(finished)
	if err != nil {
		t.Fatalf("marshalResumeState() error = %v", err)
	}
	tool, ok := PendingApprovalToolFromResumeState(data)
	if !ok || tool.Name != "secret_set" || tool.Display["name"] != "API_KEY" || tool.Params != nil {
		t.Fatalf("finished state tool = %+v, %v; want the display parameters only", tool, ok)
	}
}
