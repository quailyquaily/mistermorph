package consolecmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/wecom"
)

func TestWeComConsoleFinalOnly(t *testing.T) {
	g := guard.New(guard.Config{Enabled: true, Redaction: guard.RedactionConfig{Enabled: true}}, nil, nil)
	defer g.Close()
	for _, tc := range []struct {
		f    any
		want string
	}{
		{&agent.Final{Thought: "private reasoning", Output: "No new items.\n\n```canvas\nplugin=factory\n```"}, "No new items."},
		{map[string]any{"output": "Hello", "reasoning": "private"}, "Hello"},
		{map[string]any{"output": map[string]any{"text": "not for wire"}}, consoleOnlyReply},
		{&agent.Final{Output: "```artifact\npath=/tmp/private\n```"}, consoleOnlyReply},
		{&agent.Final{Output: "/confirm abc"}, consoleOnlyReply},
		{&agent.Final{Output: strings.Repeat("x", 20481)}, consoleOnlyReply},
		{&agent.Final{Output: `[{"Summary":"private"}]`}, consoleOnlyReply},
		{nil, consoleOnlyReply},
	} {
		got, err := weComConsoleOutput(context.Background(), g, map[string]any{"final": tc.f, "steps": "private steps", "trace": "private trace", "reasoning": "private reasoning"})
		if err != nil || got != tc.want {
			t.Errorf("unexpected delivery: %q, %v", got, err)
		}
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if s, e := weComConsoleOutput(canceled, g, nil); e == nil || s != "" {
		t.Fatal("canceled output")
	}
}

func TestWeComConsoleTopicAndOwner(t *testing.T) {
	r, store, model, other, _ := newConsoleLifecyclePersistenceTestRuntime(t)
	gen := r.generation
	ch := wecom.NewRuntime(t.TempDir(), wecom.Config{ConfirmedOwner: true, HandsFree: true}, nil)
	r.wecomRuntime.Store(ch)
	defer r.consoleExecutionState.close()
	gen.reader.Set("timeout", time.Hour)
	gen.reader.Set("llm.request_timeout", 900*time.Second)
	received := make(chan consoleLocalTaskJob, 1)
	r.runner = runtimecore.NewConversationRunner(r.workersCtx, make(chan struct{}, 1), 1, func(_ context.Context, _ string, j consoleLocalTaskJob) { received <- j }, runtimecore.ConversationRunnerOptions[string, consoleLocalTaskJob]{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ask := func(topic, s string) consoleLocalTaskJob {
		t.Helper()
		o := &weComOrigin{ctx: ctx, channel: ch, request: wecom.Request{Text: s}}
		a, err := r.enqueueWeComOwner(o, gen, topic)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case j := <-received:
			if j.Task != s || j.TaskID != a.TaskID || j.Timeout != time.Hour || j.Generation != gen || j.TopicID == other.TopicID || j.Trigger.Source != weComTaskSource || j.weCom != o || !consoleOwnerChatRun(j) || j.ResumeApprovalID != "" {
				t.Fatal("wrong admission")
			}
			return j
		case <-ctx.Done():
			t.Fatal("no job")
			return consoleLocalTaskJob{}
		}
	}
	first := ask("session-a", "What is in the new/ queue?")
	defer first.Generation.release()
	if err := store.Update(first.TaskID, func(x *daemonruntime.TaskInfo) {
		x.Status = daemonruntime.TaskDone
		x.Result = map[string]any{"final": &agent.Final{Output: "The new queue is empty."}}
	}); err != nil {
		t.Fatal(err)
	}
	second := ask("session-a", "Please check the next queue too.")
	defer second.Generation.release()
	history := chathistory.RenderHistoryContext(r.loadConsoleRunHistory(second))
	if first.TopicID != second.TopicID || !strings.Contains(history, "new/") || !strings.Contains(history, "queue is empty") || strings.Contains(history, other.Task) {
		t.Fatal("lost or mixed conversation")
	}
	third := ask("session-b", "What preferences have I saved?")
	if first.TopicID == third.TopicID || len(r.loadConsoleRunHistory(third)) != 0 {
		t.Fatal("inherited another session")
	}
	third.weCom = nil
	if consoleOwnerChatRun(third) {
		t.Fatal("trigger alone authorized")
	}
	r.handleTaskJob(ctx, third.ConversationKey, third)
	if info, ok := store.Get(third.TaskID); !ok || info.Status != daemonruntime.TaskCanceled || model.calls != 0 {
		t.Fatal("persisted replay")
	}
	if _, err := r.enqueueWeComOwner(&weComOrigin{ctx: ctx, channel: ch, request: wecom.Request{Text: " /clear"}}, gen, "session-a"); err == nil {
		t.Fatal("accepted command")
	}
}
