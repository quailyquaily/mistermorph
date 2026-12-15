package consolecmd

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/wecom"
)

// Force the policy change inside the real Console write, on either side
// of the journal append. No WeCom socket or remote model is involved.
func TestWeComQueuePause(t *testing.T) {
	for _, stage := range []string{"before commit", "after commit", "already queued", "allowed"} {
		t.Run(stage, func(t *testing.T) {
			r, _, model, _, _ := newConsoleLifecyclePersistenceTestRuntime(t)
			defer r.consoleExecutionState.close()
			ch := wecom.NewRuntime(t.TempDir(), wecom.Config{ConfirmedOwner: true, HandsFree: true}, nil)
			r.wecomRuntime.Store(ch)
			var queued, handedOff atomic.Int32
			root := t.TempDir()
			store, err := daemonruntime.NewConsoleFileStore(daemonruntime.ConsoleFileStoreOptions{
				RootDir: root, JournalDir: filepath.Join(root, "journal"), Persist: true,
				AvatarNameSet: func() string {
					if stage == "before commit" {
						ch.SuspendOwner()
					}
					return ""
				},
				OnTaskUpdate: func(_, next daemonruntime.TaskInfo, trigger daemonruntime.TaskTrigger) {
					if next.Status == daemonruntime.TaskQueued && trigger.Source == weComTaskSource {
						queued.Add(1)
						if stage == "after commit" {
							ch.SuspendOwner()
						}
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			r.store = store
			finished := make(chan struct{})
			r.runner = runtimecore.NewConversationRunner(r.workersCtx, make(chan struct{}, 1), 1, func(ctx context.Context, key string, job consoleLocalTaskJob) {
				defer close(finished)
				handedOff.Add(1)
				if stage == "already queued" {
					ch.SuspendOwner()
					r.handleTaskJob(ctx, key, job)
				} else {
					job.Generation.release()
				}
			}, runtimecore.ConversationRunnerOptions[string, consoleLocalTaskJob]{})
			origin := &weComOrigin{ctx: t.Context(), channel: ch, request: wecom.Request{Text: "Test message"}}
			_, err = r.enqueueWeComOwner(origin, r.generation, "test-topic")
			if err == nil {
				select {
				case <-finished:
				case <-time.After(3 * time.Second):
					t.Fatal("runner did not finish")
				}
			}
			items := store.List(daemonruntime.TaskListOptions{})
			switch stage {
			case "before commit":
				if err == nil || !ch.OwnerSuspended() || queued.Load() != 0 || handedOff.Load() != 0 || len(items) != 0 || len(store.ListTopicsPage(daemonruntime.TopicListOptions{})) != 0 {
					t.Fatal("paused admission reached Console persistence or runner")
				}
			case "after commit":
				if err == nil || queued.Load() != 1 || handedOff.Load() != 0 || len(items) != 1 || items[0].Status != daemonruntime.TaskCanceled {
					t.Fatal("did not cancel committed task before runner handoff")
				}
			case "already queued", "allowed":
				if err != nil || queued.Load() != 1 || handedOff.Load() != 1 || len(items) != 1 || (stage == "already queued" && items[0].Status != daemonruntime.TaskCanceled) {
					t.Fatal("unexpected runner state", err)
				}
			}
			if model.calls != 0 {
				t.Fatal("unexpected model call")
			}
		})
	}
}
