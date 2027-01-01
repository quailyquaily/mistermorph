package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/cron"
)

func eventually(t *testing.T, f func() bool) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}

func syntheticText(request, message, text, user string, created time.Time) frame {
	return command(messageCallback, request, map[string]any{
		"aibotid": "fixture-bot", "chattype": "single", "from": map[string]string{"userid": user},
		"msgid": message, "msgtype": "text", "text": map[string]string{"content": text}, "create_time": created.Unix(),
	})
}

func loadState(t *testing.T, s *store) installationState {
	t.Helper()
	var result installationState
	if err := s.view(context.Background(), func(state *installationState) error {
		result = *state
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestManagedPrivateRuntimePairAnswerHistoryAndRevoke(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var starts atomic.Int32
	requests := make(chan Request, 4)
	config := Config{Bot: "fixture-bot", Secret: "placeholder", Enabled: true}
	run := func() (*Runtime, *fakeSocket, context.CancelFunc) {
		r := NewRuntime(root, config, func(_ context.Context, req Request) (string, error) {
			starts.Add(1)
			requests <- req
			return "已检查 ✅", nil
		})
		ws := &fakeSocket{in: make(chan []byte, 8), out: make(chan frame, 8), done: make(chan struct{})}
		r.transport = socketTransport(r, func(context.Context) (socket, error) { return ws, nil })
		rctx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- r.Run(rctx) }()
		subscription := takeFrame(t, ctx, ws)
		ackFrame(t, ws, subscription)
		eventually(t, func() bool {
			view, _ := r.View(ctx)
			return view.Connection == "unpaired" || view.Connection == "ready"
		})
		return r, ws, func() {
			stop()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("runtime exit: %v", err)
			}
		}
	}

	r, ws, stop := run()
	owner, _ := pairOverSocket(t, ctx, r, ws, syntheticText("pair", "pair-msg", "/pair", "owner", time.Now()))
	other := owner
	other.User = "outsider"
	if r.Confirm(ctx, other) == nil {
		t.Fatal("confirmed a different candidate")
	}
	if err := r.Confirm(ctx, owner); err != nil {
		t.Fatal(err)
	}
	waitFreshSecond := func() {
		now := time.Now()
		time.Sleep(now.Truncate(time.Second).Add(time.Second + 10*time.Millisecond).Sub(now))
	}
	waitFreshSecond()
	pushFrame(t, ws, syntheticText("outsider", "outsider", "ignored", "outsider", time.Now()))
	incoming := syntheticText("authorized", "authorized-msg", "检查 build", "owner", time.Now())
	pushFrame(t, ws, incoming)
	pushFrame(t, ws, incoming)
	answer := takeFrame(t, ctx, ws)
	if answer.Command != respond || answer.Headers.RequestID != "authorized" ||
		!strings.Contains(string(answer.Body), `"finish":true`) || !strings.Contains(string(answer.Body), "已检查") {
		t.Fatalf("finished answer = %+v", answer)
	}
	ackFrame(t, ws, answer)
	eventually(t, func() bool { return len(loadState(t, r.store).Turns) == 2 })
	if starts.Load() != 1 {
		t.Fatal("duplicate or outsider reached the model")
	}
	<-requests
	stop()
	r, ws, stop = run()
	defer stop()
	// The binding written before the restart is still the owner.
	if view, err := r.View(ctx); err != nil || !view.Bound || view.Owner == nil || *view.Owner != (Owner{Bot: "fixture-bot", User: "owner"}) {
		t.Fatalf("binding lost on restart: %+v", view)
	}
	pushFrame(t, ws, incoming)
	pushFrame(t, ws, syntheticText("followup", "followup-msg", "What did you find?", "owner", time.Now()))
	select {
	case req := <-requests:
		if len(req.History) != 2 || req.History[0].Text != "检查 build" || req.History[1].Text != "已检查 ✅" {
			t.Fatalf("wrong restored turns: %+v", req.History)
		}
	case <-ctx.Done():
		t.Fatal("no follow-up")
	}
	if err := r.Control(ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	state := loadState(t, r.store)
	if state.Binding != nil || len(state.Turns) != 0 || len(state.Tasks) != 0 {
		t.Fatal("unpair retained active private state")
	}
}

func pushFrame(t *testing.T, ws *fakeSocket, value frame) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	ws.in <- raw
}

func takeFrame(t *testing.T, ctx context.Context, ws *fakeSocket) frame {
	t.Helper()
	select {
	case output := <-ws.out:
		return output
	case <-ctx.Done():
		t.Fatal("missing socket write")
		return frame{}
	}
}

func ackFrame(t *testing.T, ws *fakeSocket, outbound frame) {
	t.Helper()
	code := 0
	ack := command("", outbound.Headers.RequestID, nil)
	ack.Code = &code
	pushFrame(t, ws, ack)
}

func scopedFixture(t *testing.T) (*Runtime, task, time.Time) {
	t.Helper()
	ctx := context.Background()
	r := NewRuntime(t.TempDir(), Config{
		Bot: "fixture-bot", Secret: "placeholder", Enabled: true, ProactiveLimit: 100,
	}, nil)
	now := time.Now().Truncate(time.Second)
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.store.bind(ctx, candidate{Bot: "fixture-bot", User: "fixture-user"}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	message := readCallback(t, fixture(t, "text"))
	info, err := r.store.admit(ctx, message, "generation", now, now)
	if err != nil || info.ID == "" {
		t.Fatalf("admission: %v", err)
	}
	if err := r.store.startTask(ctx, info.ID, now, func(task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	r.status, r.generation = connected, "generation"
	return r, info, now
}

func TestOrderedPartsLateAcknowledgmentAndSingleResend(t *testing.T) {
	ctx := context.Background()
	for _, lateFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(lateFirst), func(t *testing.T) {
			r, info, now := scopedFixture(t)
			content := strings.Repeat("你🙂", 30)
			if err := r.store.complete(ctx, info.ID, content, now, 100); err != nil {
				t.Fatal(err)
			}
			state := loadState(t, r.store)
			final := state.Deliveries[info.ID].Final
			var frames []frame
			write := func(f frame) error {
				if f.Command != send || !strings.Contains(string(f.Body), `"chatid":"fixture-user"`) {
					t.Fatal("wrong proactive recipient")
				}
				frames = append(frames, f)
				return nil
			}
			attempt := func(now time.Time, retry *resend) error {
				return r.store.writeDelivery(ctx, info.ID, "generation", now, 100, retry, frameSink(write))
			}
			settle := func(f frame) error {
				code := 0
				f.Code = &code
				return r.store.settle(ctx, "generation", f, now.Add(6*time.Second))
			}
			if err := attempt(now, nil); err != nil {
				t.Fatal(err)
			}
			if err := r.store.reconcileDeliveries(ctx, "generation", now.Add(6*time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := attempt(now.Add(6*time.Second), nil); !errors.Is(err, errScope) {
				t.Fatal("unknown part advanced automatically")
			}
			if lateFirst {
				if err := settle(frames[0]); err != nil {
					t.Fatal(err)
				}
			}
			err := attempt(now.Add(6*time.Second), &resend{final: final, part: 1})
			if lateFirst != errors.Is(err, errScope) {
				t.Fatalf("resend result: %v", err)
			}
			if !lateFirst {
				if frames[0].Headers.RequestID == frames[1].Headers.RequestID || string(frames[0].Body) != string(frames[1].Body) {
					t.Fatal("resend changed the planned part or reused its request")
				}
				if err := settle(frames[0]); err != nil {
					t.Fatal(err)
				}
				if err := settle(frames[1]); err != nil {
					t.Fatal(err)
				}
			}
			if attempt(now.Add(6*time.Second), &resend{final: final, part: 1}) == nil {
				t.Fatal("accepted a second confirmation")
			}
			for range len(state.Deliveries[info.ID].Parts) - 1 {
				if err := attempt(now.Add(6*time.Second), nil); err != nil {
					t.Fatal(err)
				}
				if err := settle(frames[len(frames)-1]); err != nil {
					t.Fatal(err)
				}
			}
			state = loadState(t, r.store)
			if d := state.Deliveries[info.ID]; d.State != "accepted" || d.DuplicateRisk == lateFirst || len(state.Turns) != 2 || state.Turns[1].Text != content {
				t.Fatalf("invalid final state: %+v", d)
			}
		})
	}
}

func TestApprovalBoundToTaskAndConsumedOnce(t *testing.T) {
	ctx := context.Background()
	r, info, now := scopedFixture(t)
	state := loadState(t, r.store)
	req := Request{ID: info.ID, Conversation: state.conversation(info)}
	approvals := r.Approvals(req)
	id, err := approvals.Create(ctx, guard.ApprovalRecord{
		ActionHash: "fixture-action", ToolName: "bash", Status: guard.ApprovalPending, ExpiresAt: now.Add(5 * time.Minute),
		ResumeState: []byte("fixture"), FinishedState: []byte("safe"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Decide(ctx, id, true, "console:owner"); err != nil {
		t.Fatal(err)
	}
	if r.Decide(ctx, id, false, "console:owner") == nil {
		t.Fatal("decision replay accepted")
	}
	if err := r.store.startTask(ctx, info.ID, now, func(task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	foreign := req
	foreign.Conversation = "wecom:bogus:bogus"
	if _, err := r.Approvals(foreign).ConsumeApproved(ctx, id); err == nil {
		t.Fatal("foreign scope consumed grant")
	}
	rec, err := approvals.ConsumeApproved(ctx, id)
	if err != nil || rec.Actor != "wecom_user:"+info.Scope.Binding {
		t.Fatalf("approval consumption actor=%q err=%v", rec.Actor, err)
	}
	if _, err := approvals.ConsumeApproved(ctx, id); err == nil {
		t.Fatal("grant consumed twice")
	}
	if err := r.Disable(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := r.StartAction(ctx, req, func() error { t.Fatal("action started after disable"); return nil }); err == nil {
		t.Fatal("stale task authorized")
	}
}

func TestPrivateOneTimeReminderSaveBeforeRetirement(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, _, now := scopedFixture(t)
	r.lifetime = ctx
	store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	job, err := store.AddOnce(cron.Task{
		ID: "reminder", Title: "Reminder", Content: "喝水", At: now.UTC().Format(cron.TimestampLayout), TZ: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	r.SetJobOptions(JobOptions{Store: store, Answer: func(_ context.Context, task cron.Task) (string, error) { return task.Content, nil }})
	b := loadState(t, r.store).Binding
	if err := r.SelectJob(ctx, job.Task.ID, "wecom:"+b.Handle); err != nil {
		t.Fatal(err)
	}
	current, found, err := store.FindByID(job.Task.ID)
	if !found || err != nil {
		t.Fatalf("job missing: %v", err)
	}
	trigger := current.Triggers[0]
	due := cron.DueTask{Task: current, ScheduledAtUTC: now, RunID: "scheduled", Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: trigger.ID}}
	if err := r.RunJob(ctx, due); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.FindByID(job.Task.ID); found || err != nil {
		t.Fatalf("one-time reminder not retired: %v", err)
	}
	if r.RunJob(ctx, due) == nil {
		t.Fatal("same reminder ran twice")
	}
	state := loadState(t, r.store)
	if len(state.Jobs) != 1 || len(state.Deliveries) != 1 {
		t.Fatal("missing or duplicate reminder ledger")
	}
	for _, run := range state.Jobs {
		if err := r.writeDelivery(ctx, run.ID, "new", time.Now(), nil, frameSink(func(f frame) error {
			if f.Command != send || !strings.Contains(string(f.Body), "喝水") {
				t.Fatalf("wrong reminder: %+v", f)
			}
			return nil
		})); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWeComSingleStateFileAndCorruptFailClosed(t *testing.T) {
	ctx := context.Background()
	r, _, _ := scopedFixture(t)
	dir := filepath.Dir(r.store.path)
	if err := r.Disable(ctx, true); err != nil {
		t.Fatal(err)
	}
	for _, sidecar := range []string{"wecom.revision", "wecom.revision.memory"} {
		if HasState(filepath.Join(dir, sidecar)) {
			t.Fatalf("unexpected sidecar %s", sidecar)
		}
	}
	reopened := newStore(dir)
	reopened.save = func(string, installationState) error { return errors.New("disk full") }
	if err := reopened.setEnabled(ctx, true, false); !errors.Is(err, errState) {
		t.Fatalf("write error did not fail closed: %v", err)
	}
	if err := reopened.view(ctx, func(*installationState) error { return nil }); !errors.Is(err, errState) {
		t.Fatalf("failed store reopened: %v", err)
	}
}

func TestOutboxHeadOfLineInvalidAndTransientDeliveriesDoNotBlockRest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, _, now := scopedFixture(t)
	r.lifetime = ctx
	store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	t.Cleanup(store.Close)
	job, err := store.AddRecurring(cron.Task{
		ID: "deleted-job", Title: "Deleted", Content: "stale reminder", Cron: "0 9 * * *", TZ: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	r.SetJobOptions(JobOptions{Store: store, Answer: func(_ context.Context, task cron.Task) (string, error) {
		return task.Content, nil
	}})
	b := loadState(t, r.store).Binding
	if err := r.SelectJob(ctx, job.Task.ID, "wecom:"+b.Handle); err != nil {
		t.Fatal(err)
	}
	selected, _, err := store.FindByID(job.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunJob(ctx, cron.DueTask{
		Task: selected, ScheduledAtUTC: now, RunID: "run-del",
		Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: selected.Triggers[0].ID},
	}); err != nil {
		t.Fatal(err)
	}
	// Delete the job so its pending delivery becomes invalid at the head of the queue.
	if _, err := store.DeleteByID(job.Task.ID); err != nil {
		t.Fatal(err)
	}
	var deletedRunID string
	for _, run := range loadState(t, r.store).Jobs {
		deletedRunID = run.ID
	}

	// Queue an even earlier closed-heartbeat delivery, a transient-error delivery, and a valid delivery behind them.
	if err := r.store.update(ctx, func(s *installationState) error {
		scope := authorization{Binding: s.Binding.Handle, Epoch: s.Epoch}
		// Earliest: heartbeat while r.config.Heartbeat is false.
		s.Deliveries["hb-closed"] = delivery{
			Scope: scope, Final: randomToken(), Content: "hb", State: "pending",
			Parts: []string{"hb"}, Expires: now.Add(time.Hour), Purpose: "heartbeat", NoHistory: true,
		}
		// Make deleted job second earliest.
		d := s.Deliveries[deletedRunID]
		d.Expires = now.Add(2 * time.Hour)
		s.Deliveries[deletedRunID] = d
		// Third: transient write failure (ErrNotWritten) that should back off.
		s.Deliveries["transient-msg"] = delivery{
			Scope: scope, Final: randomToken(), Content: "retry me", State: "pending",
			Parts: []string{"retry me"}, Expires: now.Add(3 * time.Hour), NoHistory: true,
		}
		// Fourth: valid proactive message that must not be blocked.
		s.Deliveries["valid-msg"] = delivery{
			Scope: scope, Final: randomToken(), Content: "good message", State: "pending",
			Parts: []string{"good message"}, Expires: now.Add(4 * time.Hour), NoHistory: true,
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}

	var sent []string
	r.tick(ctx, "generation", func(f frame) error {
		if strings.Contains(string(f.Body), "retry me") {
			return ErrNotWritten
		}
		sent = append(sent, string(f.Body))
		return nil
	})
	if len(sent) != 1 || !strings.Contains(sent[0], "good message") {
		t.Fatalf("expected valid message to send despite invalid/transient head entries, got %v", sent)
	}
	state := loadState(t, r.store)
	if state.Deliveries["hb-closed"].State != "expired" {
		t.Fatalf("closed heartbeat was not terminated: %+v", state.Deliveries["hb-closed"])
	}
	if state.Deliveries[deletedRunID].State != "expired" {
		t.Fatalf("deleted job delivery was not terminated: %+v", state.Deliveries[deletedRunID])
	}
	if !state.Deliveries["transient-msg"].NextAttempt.After(now) {
		t.Fatalf("transient delivery did not back off: %+v", state.Deliveries["transient-msg"])
	}
}

func TestStandardModeDisconnectRevokesExecutionAndKeepsFinishedProactiveDelivery(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	started := make(chan Request, 2)
	canceled := make(chan struct{}, 2)
	var starts atomic.Int32
	r := NewRuntime(root, Config{
		Bot: "fixture-bot", Secret: "placeholder", Enabled: true, ProactiveLimit: 512,
	}, func(taskCtx context.Context, req Request) (string, error) {
		starts.Add(1)
		started <- req
		<-taskCtx.Done()
		canceled <- struct{}{}
		return "", taskCtx.Err()
	})
	now := time.Now().Truncate(time.Second)
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.store.bind(ctx, candidate{Bot: "fixture-bot", User: "owner"}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	r.status, r.generation = connected, "gen-1"

	// 1) A completed task with a delayed proactive delivery must survive disconnect.
	doneMsg := chatMessage(t, "done-1", "already finished")
	doneTask, err := r.store.admit(ctx, doneMsg, "gen-1", now, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.startTaskForGeneration(ctx, doneTask.ID, "gen-1", now, func(task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.store.complete(ctx, doneTask.ID, "finished proactive result", now.Add(3*time.Second), 512); err != nil {
		t.Fatal(err)
	}

	// 2) An active running task, a pending task, and an approval_ready task from gen-1.
	runMsg := chatMessage(t, "run-1", "running work")
	if _, err := r.store.admit(ctx, runMsg, "gen-1", now, now); err != nil {
		t.Fatal(err)
	}
	r.work(ctx)
	var activeReq Request
	select {
	case activeReq = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("standard task did not start")
	}
	// Verify StartAction works while connected on gen-1.
	if err := r.StartAction(ctx, activeReq, func() error { return nil }); err != nil {
		t.Fatalf("StartAction failed while connected: %v", err)
	}

	// Queue another pending task and an approval_ready task on gen-1.
	pendMsg := chatMessage(t, "pend-1", "pending work")
	pendTask, err := r.store.admit(ctx, pendMsg, "gen-1", now, now)
	if err != nil {
		t.Fatal(err)
	}
	apprMsg := chatMessage(t, "appr-1", "approval work")
	apprTask, err := r.store.admit(ctx, apprMsg, "gen-1", now, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.update(ctx, func(s *installationState) error {
		t := s.Tasks[apprTask.ID]
		t.State = "approval_ready"
		s.Tasks[apprTask.ID] = t
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}

	// Displace / disconnect gen-1!
	r.reportConnection(displaced)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("running standard-mode task was not canceled on disconnect")
	}
	r.workers.Wait()

	// StartAction must be refused offline.
	if err := r.StartAction(ctx, activeReq, func() error { t.Error("offline action executed"); return nil }); err == nil {
		t.Fatal("StartAction succeeded after disconnect")
	}

	// work() while disconnected must not start pending or approval_ready tasks.
	r.work(ctx)
	r.workers.Wait()
	if starts.Load() != 1 {
		t.Fatalf("work started tasks while disconnected: starts=%d", starts.Load())
	}

	// Even if a stale task were still pending/approval_ready after reconnect on gen-2,
	// work() and StartAction must refuse old-generation tasks.
	r.reportConnection(connected)
	r.mu.Lock()
	r.generation = "gen-2"
	r.mu.Unlock()
	if err := r.store.update(ctx, func(s *installationState) error {
		// Force a stale gen-1 pending task to test generation check in work() and StartAction.
		t := s.Tasks[pendTask.ID]
		t.State, t.Text = "pending", "stale gen-1"
		s.Tasks[pendTask.ID] = t
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	r.work(ctx)
	r.workers.Wait()
	if starts.Load() != 1 {
		t.Fatalf("work started stale gen-1 task on gen-2: starts=%d", starts.Load())
	}
	if err := r.StartAction(ctx, activeReq, func() error { t.Error("stale generation action executed"); return nil }); err == nil {
		t.Fatal("StartAction succeeded for stale generation")
	}

	// Meanwhile, the already-finished proactive delivery from gen-1 MUST still deliver on gen-2!
	var delivered frame
	r.tick(ctx, "gen-2", func(f frame) error {
		delivered = f
		return nil
	})
	if delivered.Command != send || !strings.Contains(string(delivered.Body), "finished proactive result") {
		t.Fatalf("finished proactive delivery did not survive disconnect: %+v", delivered)
	}
}
