package wecom

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/cron"
)

// fakeTransport drives the host through accept, deliver and acknowledge with
// no socket and no frames. sent is every write the host started, in order.
type fakeTransport struct {
	t          *testing.T
	ctx        context.Context
	r          *Runtime
	generation string
	serial     int
	sent       []outbound
	fail       func(outbound) error
}

func (f *fakeTransport) connect(generation string) {
	f.generation = generation
	f.r.reportConnection(connected)
	f.pump()
}

func (f *fakeTransport) drop() { f.r.reportConnection(reconnecting) }

// pump is one delivery turn; it returns what the host wrote during it.
func (f *fakeTransport) pump() []outbound {
	before := len(f.sent)
	f.r.deliver(f.ctx, f.generation, func(o outbound) error {
		f.sent = append(f.sent, o)
		if f.fail != nil {
			return f.fail(o)
		}
		return nil
	})
	return f.sent[before:]
}

func (f *fakeTransport) quiet(what string) {
	f.t.Helper()
	for range 3 {
		if wrote := f.pump(); len(wrote) != 0 {
			f.t.Fatalf("%s: host wrote %+v", what, wrote)
		}
	}
}

func (f *fakeTransport) message(sender, message, text string) inbound {
	f.serial++
	return inbound{
		Bot: "fixture-bot", Sender: sender, MessageID: message,
		RequestID: fmt.Sprintf("req-%d", f.serial), Type: "text", Text: &text,
	}
}

func (f *fakeTransport) text(sender, message, text string) {
	f.r.accept(f.ctx, f.generation, f.message(sender, message, text))
}

func (f *fakeTransport) answer(o outbound, result ackResult) {
	f.r.acknowledge(f.ctx, f.generation, ack{Request: o.Request, Command: o.Command, Result: result})
}

// resend asks for the owner's explicit resend and keeps the connection
// turning until the host has answered.
func (f *fakeTransport) resend(task, final string, part int) ([]outbound, error) {
	before := len(f.sent)
	result := make(chan error, 1)
	go func() { result <- f.r.Resend(f.ctx, task, final, part) }()
	for {
		select {
		case err := <-result:
			return f.sent[before:], err
		default:
			f.pump()
			time.Sleep(2 * time.Millisecond)
		}
	}
}

// converse sends one owner message, lets the model answer it and acknowledges
// the passive reply. The binding is eligible for proactive sends afterwards.
func (f *fakeTransport) converse(message string) {
	f.t.Helper()
	f.text("owner", message, "hello "+message)
	f.r.work(f.ctx)
	f.r.workers.Wait()
	wrote := f.pump()
	if len(wrote) != 1 || wrote[0].Command != respond {
		f.t.Fatalf("no passive reply for %s: %+v", message, wrote)
	}
	f.answer(wrote[0], ackAccepted)
}

func echo(_ context.Context, req Request) (string, error) { return "done: " + req.Text, nil }

func hostRuntimeAt(t *testing.T, root string, config Config, answer func(context.Context, Request) (string, error)) (*Runtime, *fakeTransport) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	config.Bot, config.Secret, config.Enabled = "fixture-bot", "placeholder", true
	if config.CheckOutput == nil {
		config.CheckOutput = func(_ context.Context, text string) (string, error) { return text, nil }
	}
	r := NewRuntime(root, config, answer)
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.lifetime = ctx
	t.Cleanup(func() {
		cancel()
		r.workers.Wait()
	})
	return r, &fakeTransport{t: t, ctx: ctx, r: r}
}

func hostRuntime(t *testing.T, config Config, answer func(context.Context, Request) (string, error)) (*Runtime, *fakeTransport) {
	t.Helper()
	return hostRuntimeAt(t, t.TempDir(), config, answer)
}

func bindOwner(t *testing.T, r *Runtime) string {
	t.Helper()
	if err := r.store.bind(context.Background(), candidate{Bot: "fixture-bot", User: "owner"}, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	return loadState(t, r.store).Binding.Handle
}

// proactive queues a multi-part owner send and returns its delivery ID.
func proactive(t *testing.T, r *Runtime, operation string) string {
	t.Helper()
	handle := loadState(t, r.store).Binding.Handle
	if err := r.Direct(context.Background(), operation, "wecom:"+handle, strings.Repeat("你🙂", 50)); err != nil {
		t.Fatal(err)
	}
	for id, d := range loadState(t, r.store).Deliveries {
		if d.Purpose == "owner_send" && d.State == "pending" && len(d.Attempts) == 0 {
			if len(d.Parts) < 3 {
				t.Fatalf("expected at least three parts, got %d", len(d.Parts))
			}
			return id
		}
	}
	t.Fatal("no proactive delivery queued")
	return ""
}

func sends(wrote []outbound) (result []outbound) {
	for _, o := range wrote {
		if o.Command == send {
			result = append(result, o)
		}
	}
	return result
}

func TestHostInboundRecordCarriesIdentityOnly(t *testing.T) {
	// A new field here is a new claim a transport can make about a sender.
	// Authority comes from the binding; do not add an owner flag or role.
	var names []string
	for i := range reflect.TypeFor[inbound]().NumField() {
		names = append(names, reflect.TypeFor[inbound]().Field(i).Name)
	}
	want := []string{"Bot", "Organization", "Sender", "MessageID", "RequestID", "Created", "Type", "Text", "Quoted"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("inbound fields = %v", names)
	}

	organization := "corp"
	text := "hello"
	full := inbound{Bot: "fixture-bot", Organization: &organization, Sender: "owner", MessageID: "m", RequestID: "r", Created: 100, Type: "text", Text: &text, Quoted: true}
	c, err := full.callback("fixture-bot")
	if err != nil {
		t.Fatal(err)
	}
	if back := inboundFrom(c); !reflect.DeepEqual(back, full) {
		t.Fatalf("record changed on the way in: %+v", back)
	}
	blank, space, long := "  ", "a b", strings.Repeat("x", 256*1024+1)
	for name, change := range map[string]func(*inbound){
		"other bot":          func(in *inbound) { in.Bot = "other-bot" },
		"no sender":          func(in *inbound) { in.Sender = "" },
		"sender is the bot":  func(in *inbound) { in.Sender = "fixture-bot" },
		"sender with space":  func(in *inbound) { in.Sender = space },
		"no message id":      func(in *inbound) { in.MessageID = "" },
		"no request id":      func(in *inbound) { in.RequestID = "" },
		"empty organization": func(in *inbound) { empty := ""; in.Organization = &empty },
		"negative time":      func(in *inbound) { in.Created = -1 },
		"unknown type":       func(in *inbound) { in.Type = "event" },
		"text without text":  func(in *inbound) { in.Text = nil },
		"blank text":         func(in *inbound) { in.Text = &blank },
		"oversized text":     func(in *inbound) { in.Text = &long },
		"media with text":    func(in *inbound) { in.Type = "voice" },
	} {
		in := full
		change(&in)
		if _, err := in.callback("fixture-bot"); err == nil {
			t.Errorf("accepted record: %s", name)
		}
	}
}

func TestHostBindingIsTheOnlyOwnerAuthority(t *testing.T) {
	var starts atomic.Int32
	r, ft := hostRuntime(t, Config{ProactiveLimit: 512}, func(ctx context.Context, req Request) (string, error) {
		starts.Add(1)
		return echo(ctx, req)
	})
	ft.connect("gen-1")
	untouched := func(what string, before installationState) {
		t.Helper()
		r.work(ft.ctx)
		r.workers.Wait()
		ft.quiet(what)
		after := loadState(t, r.store)
		if after.Revision != before.Revision || len(after.Tasks) != len(before.Tasks) || len(after.Turns) != len(before.Turns) ||
			len(after.Receipts) != len(before.Receipts) || len(after.Deliveries) != len(before.Deliveries) {
			t.Fatalf("%s: state changed", what)
		}
		if starts.Load() != 0 {
			t.Fatalf("%s: reached the model", what)
		}
	}

	// Unpaired: nobody is an owner, whatever the channel settings name.
	before := loadState(t, r.store)
	ft.text("stranger", "s-1", "hello")
	ft.text("owner", "s-2", "hello")
	untouched("unpaired", before)
	if view, err := r.View(ft.ctx); err != nil || view.Bound || view.Connection != "unpaired" || len(view.Tasks) != 0 {
		t.Fatalf("unpaired view: %+v %v", view, err)
	}

	if err := r.store.bind(ft.ctx, candidate{Bot: "fixture-bot", User: "owner", Organization: "corp"}, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	before = loadState(t, r.store)
	corp, other := "corp", "other-corp"
	owner := func(id string) inbound {
		in := ft.message("owner", id, "hello")
		in.Organization = &corp
		return in
	}
	refused := map[string]func() (string, inbound){
		"another sender": func() (string, inbound) {
			in := owner("p-1")
			in.Sender = "stranger"
			return ft.generation, in
		},
		"owner ID without the organization": func() (string, inbound) {
			in := owner("p-2")
			in.Organization = nil
			return ft.generation, in
		},
		"owner ID in another organization": func() (string, inbound) {
			in := owner("p-3")
			in.Organization = &other
			return ft.generation, in
		},
		"another robot": func() (string, inbound) {
			in := owner("p-4")
			in.Bot = "other-bot"
			return ft.generation, in
		},
		"sent before the binding": func() (string, inbound) {
			in := owner("p-5")
			in.Created = time.Now().Add(-2 * time.Minute).Unix()
			return ft.generation, in
		},
		"sent in the future": func() (string, inbound) {
			in := owner("p-6")
			in.Created = time.Now().Add(time.Minute).Unix()
			return ft.generation, in
		},
		"another connection": func() (string, inbound) { return "gen-0", owner("p-7") },
		"no connection":      func() (string, inbound) { return "", owner("p-8") },
	}
	for name, build := range refused {
		generation, in := build()
		r.accept(ft.ctx, generation, in)
		untouched(name, before)
	}
	ft.drop()
	r.accept(ft.ctx, ft.generation, owner("p-9"))
	untouched("disconnected", before)

	// The same record, from the bound identity on the live connection.
	ft.connect("gen-2")
	in := owner("p-10")
	in.Created = time.Now().Unix()
	r.accept(ft.ctx, ft.generation, in)
	r.work(ft.ctx)
	r.workers.Wait()
	if wrote := ft.pump(); starts.Load() != 1 || len(wrote) != 1 || wrote[0].Command != respond || wrote[0].Request != in.RequestID {
		t.Fatalf("bound owner was not served: starts=%d wrote=%+v", starts.Load(), wrote)
	}
}

func TestHostDuplicateInbound(t *testing.T) {
	root := t.TempDir()
	var starts atomic.Int32
	answer := func(ctx context.Context, req Request) (string, error) {
		starts.Add(1)
		return echo(ctx, req)
	}
	r, ft := hostRuntimeAt(t, root, Config{ProactiveLimit: 512}, answer)
	bindOwner(t, r)
	ft.connect("gen-1")
	first := ft.message("owner", "m-1", "check the build")
	check := func(what string, r *Runtime, ft *fakeTransport) {
		t.Helper()
		r.work(ft.ctx)
		r.workers.Wait()
		state := loadState(t, r.store)
		users := 0
		for _, turn := range state.Turns {
			if turn.Role == "user" {
				users++
			}
		}
		if starts.Load() != 1 || len(state.Tasks) > 1 || users > 1 || len(state.Receipts) != 1 {
			t.Fatalf("%s: starts=%d tasks=%d user turns=%d receipts=%d", what, starts.Load(), len(state.Tasks), users, len(state.Receipts))
		}
	}
	r.accept(ft.ctx, ft.generation, first)
	r.accept(ft.ctx, ft.generation, first)
	check("same connection", r, ft)
	wrote := ft.pump()
	if len(wrote) != 1 || wrote[0].Request != first.RequestID {
		t.Fatalf("reply: %+v", wrote)
	}
	ft.answer(wrote[0], ackAccepted)

	again := first
	again.RequestID = "req-redelivered"
	r.accept(ft.ctx, ft.generation, again)
	check("new callback request", r, ft)
	media := again
	media.Type, media.Text = "image", nil
	r.accept(ft.ctx, ft.generation, media)
	check("same ID as another type", r, ft)

	ft.drop()
	ft.connect("gen-2")
	r.accept(ft.ctx, ft.generation, again)
	check("new connection", r, ft)

	restarted, rt := hostRuntimeAt(t, root, Config{ProactiveLimit: 512}, answer)
	rt.connect("gen-3")
	restarted.accept(rt.ctx, rt.generation, again)
	check("restart", restarted, rt)

	// A new binding for the same sender does not reopen old messages.
	if err := restarted.Control(rt.ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	bindOwner(t, restarted)
	restarted.accept(rt.ctx, rt.generation, again)
	check("rebound", restarted, rt)
	rt.quiet("duplicates")
	if n := len(ft.sent) + len(rt.sent); n != 1 {
		t.Fatalf("%d writes for one message", n)
	}
}

func TestHostRevokeWhileWaitingForApproval(t *testing.T) {
	revocations := map[string]func(*Runtime) error{
		"none":               nil,
		"revoke":             func(r *Runtime) error { return r.Control(context.Background(), "unpair", "") },
		"disable":            func(r *Runtime) error { return r.Disable(context.Background(), false) },
		"disable and revoke": func(r *Runtime) error { return r.Disable(context.Background(), true) },
	}
	for name, revoke := range revocations {
		for _, approved := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/approved=%v", name, approved), func(t *testing.T) {
				var r *Runtime
				var starts, actions atomic.Int32
				var first Request
				var approval string
				resumed := make(chan error, 1)
				r, ft := hostRuntime(t, Config{ProactiveLimit: 512}, func(ctx context.Context, req Request) (string, error) {
					if starts.Add(1) == 1 {
						id, err := r.Approvals(req).Create(ctx, guard.ApprovalRecord{
							ActionHash: "fixture-action", ToolName: "bash", Status: guard.ApprovalPending,
							ExpiresAt: time.Now().Add(5 * time.Minute), ResumeState: []byte("resume"),
						})
						first, approval = req, id
						if err != nil {
							return "", err
						}
						return "", errors.New("waiting for approval")
					}
					_, err := r.Approvals(req).ConsumeApproved(ctx, req.Approval)
					if err == nil {
						err = r.StartAction(ctx, req, func() error { actions.Add(1); return nil })
					}
					resumed <- err
					return "ran the action", err
				})
				bindOwner(t, r)
				ft.connect("gen-1")
				ft.text("owner", "m-1", "deploy")
				r.work(ft.ctx)
				r.workers.Wait()
				if approval == "" || loadState(t, r.store).Tasks[first.ID].State != "approval_wait" {
					t.Fatal("task is not waiting for approval")
				}
				if approved {
					if err := r.Decide(ft.ctx, approval, true, "console:owner"); err != nil {
						t.Fatal(err)
					}
				}

				if revoke == nil {
					// The path a revocation must close, shown open.
					if !approved {
						notice := ft.pump()
						if len(notice) != 1 || notice[0].Command != respond || !strings.Contains(notice[0].Content, "/approve "+approval) {
							t.Fatalf("approval notice: %+v", notice)
						}
						if err := r.Decide(ft.ctx, approval, true, "console:owner"); err != nil {
							t.Fatal(err)
						}
					}
					r.work(ft.ctx)
					if err := <-resumed; err != nil || actions.Load() != 1 {
						t.Fatalf("approved action did not run: %v", err)
					}
					r.workers.Wait()
					if wrote := sends(ft.pump()); len(wrote) != 1 || !strings.Contains(wrote[0].Content, "ran the action") {
						t.Fatalf("result: %+v", wrote)
					}
					return
				}

				if err := revoke(r); err != nil {
					t.Fatal(err)
				}
				if err := r.Decide(ft.ctx, approval, true, "console:owner"); err == nil {
					t.Fatal("approved after revocation")
				}
				ft.text("owner", "m-2", "/approve "+approval)
				r.work(ft.ctx)
				r.workers.Wait()
				if starts.Load() != 1 || actions.Load() != 0 {
					t.Fatalf("work resumed after revocation: starts=%d actions=%d", starts.Load(), actions.Load())
				}
				approvals := r.Approvals(first)
				if _, err := approvals.ConsumeApproved(ft.ctx, approval); !errors.Is(err, errScope) {
					t.Fatalf("grant consumed after revocation: %v", err)
				}
				if _, found, err := approvals.Get(ft.ctx, approval); found || err != nil {
					t.Fatalf("approval still readable: found=%v err=%v", found, err)
				}
				if err := r.StartAction(ft.ctx, first, func() error { actions.Add(1); return nil }); !errors.Is(err, errScope) || actions.Load() != 0 {
					t.Fatalf("action started after revocation: %v", err)
				}
				ft.quiet("after revocation")
				if len(ft.sent) != 0 {
					t.Fatalf("wrote %+v", ft.sent)
				}
				state := loadState(t, r.store)
				if len(state.Tasks) != 0 || len(state.Approvals) != 0 || len(state.Deliveries) != 0 {
					t.Fatalf("pending work survived: %+v", state)
				}
			})
		}
	}
}

func TestHostRebindingSameSenderResurrectsNothing(t *testing.T) {
	var starts atomic.Int32
	r, ft := hostRuntime(t, Config{ProactiveLimit: 200}, func(ctx context.Context, req Request) (string, error) {
		starts.Add(1)
		return echo(ctx, req)
	})
	oldHandle := bindOwner(t, r)
	ft.connect("gen-1")
	ft.converse("m-1")
	started := starts.Load()

	// Work of every kind under the old binding: an uncertain proactive part
	// with its resend on offer, a captured send, an approved task waiting to
	// resume, and a reminder target.
	id := proactive(t, r, "op-1")
	part := ft.pump()
	ft.answer(part[0], ackUncertain)
	final := loadState(t, r.store).Deliveries[id].Final
	captured, err := r.captureSend(ft.ctx, "owner_send", "op-2", "wecom:"+oldHandle)
	if err != nil {
		t.Fatal(err)
	}
	ft.text("owner", "m-2", "deploy")
	var waiting task
	for _, candidate := range loadState(t, r.store).Tasks {
		if candidate.State == "pending" {
			waiting = candidate
		}
	}
	if err := r.store.startTaskForGeneration(ft.ctx, waiting.ID, "gen-1", time.Now(), func(task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	req := Request{ID: waiting.ID, Conversation: "wecom:" + loadState(t, r.store).Installation + ":" + oldHandle}
	approval, err := r.Approvals(req).Create(ft.ctx, guard.ApprovalRecord{
		ActionHash: "fixture-action", ToolName: "bash", Status: guard.ApprovalPending, ExpiresAt: time.Now().Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Decide(ft.ctx, approval, true, "console:owner"); err != nil {
		t.Fatal(err)
	}
	jobs := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	t.Cleanup(jobs.Close)
	job, err := jobs.AddRecurring(cron.Task{ID: "daily", Title: "Daily", Content: "drink water", Cron: "0 9 * * *", TZ: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	var reminders atomic.Int32
	r.SetJobOptions(JobOptions{Store: jobs, Answer: func(_ context.Context, task cron.Task) (string, error) {
		reminders.Add(1)
		return task.Content, nil
	}})
	if err := r.SelectJob(ft.ctx, job.Task.ID, "wecom:"+oldHandle); err != nil {
		t.Fatal(err)
	}
	selected, _, err := jobs.FindByID(job.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	old := loadState(t, r.store)
	wrote := len(ft.sent)

	if err := r.Control(ft.ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	newHandle := bindOwner(t, r)
	if newHandle == oldHandle || loadState(t, r.store).Epoch == old.Epoch {
		t.Fatal("rebinding reused the binding handle or epoch")
	}
	ft.converse("m-3")
	if starts.Load() != started+1 {
		t.Fatal("new binding is not served")
	}
	answered := len(ft.sent)
	if answered != wrote+1 {
		t.Fatalf("unexpected writes across the rebinding: %+v", ft.sent[wrote:])
	}

	// Put the old records back, as a stale copy of the state would. Nothing
	// but their scope now separates them from live work.
	if err := r.store.update(ft.ctx, func(state *installationState) error {
		for key, value := range old.Tasks {
			state.Tasks[key] = value
		}
		for key, value := range old.Deliveries {
			state.Deliveries[key] = value
		}
		state.Approvals = old.Approvals
		state.JobTargets = old.JobTargets
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	r.work(ft.ctx)
	r.workers.Wait()
	if starts.Load() != started+1 {
		t.Fatal("approved task of the old binding resumed")
	}
	if _, err := r.Approvals(req).ConsumeApproved(ft.ctx, approval); !errors.Is(err, errScope) {
		t.Fatalf("old grant consumed: %v", err)
	}
	if err := r.Decide(ft.ctx, approval, true, "console:owner"); err == nil {
		t.Fatal("old approval decided")
	}
	// Even with the old run still counted as active.
	r.mu.Lock()
	r.active[waiting.ID] = func() {}
	r.mu.Unlock()
	if err := r.StartAction(ft.ctx, req, func() error { t.Error("old action started"); return nil }); !errors.Is(err, errScope) {
		t.Fatalf("old action: %v", err)
	}
	r.mu.Lock()
	delete(r.active, waiting.ID)
	r.mu.Unlock()
	if err := captured(ft.ctx, "late text"); !errors.Is(err, errScope) {
		t.Fatalf("old captured send: %v", err)
	}
	if _, err := ft.resend(id, final, 1); !errors.Is(err, errScope) {
		t.Fatalf("old resend: %v", err)
	}
	due := cron.DueTask{Task: selected, ScheduledAtUTC: time.Now(), RunID: "run-1", Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: selected.Triggers[0].ID}}
	if err := r.RunJob(ft.ctx, due); err == nil || reminders.Load() != 0 {
		t.Fatalf("reminder ran for the old target: %v", err)
	}
	view, err := r.View(ft.ctx)
	if err != nil || view.JobTarget != "wecom:"+newHandle {
		t.Fatalf("view: %+v %v", view, err)
	}
	for _, status := range view.Tasks {
		if status.Resend != nil {
			t.Fatalf("resend offered for old work: %+v", status)
		}
	}
	ft.quiet("after rebinding")
	if len(ft.sent) != answered {
		t.Fatalf("old work was written: %+v", ft.sent[answered:])
	}
}

func TestHostReconnectDuringDelivery(t *testing.T) {
	r, ft := hostRuntime(t, Config{ProactiveLimit: 200}, echo)
	bindOwner(t, r)
	ft.connect("gen-1")
	ft.converse("m-1")
	id := proactive(t, r, "op-1")
	parts := loadState(t, r.store).Deliveries[id].Parts

	// A passive reply that is finished but not yet written, and a first part
	// whose write broke with the connection: it may or may not have left.
	ft.text("owner", "m-2", "second")
	r.work(ft.ctx)
	r.workers.Wait()
	ft.fail = func(o outbound) error {
		if o.Command == send {
			return errors.New("connection reset")
		}
		return errNotWritten
	}
	before := len(ft.sent)
	ft.pump()
	ft.fail = nil
	first := sends(ft.sent[before:])
	if len(first) != 1 || first[0].Content != parts[0] || first[0].Recipient != "owner" {
		t.Fatalf("first part: %+v", ft.sent[before:])
	}
	ft.drop()
	ft.connect("gen-2")
	before = len(ft.sent)
	ft.quiet("after reconnect")
	d := loadState(t, r.store).Deliveries[id]
	if d.State != "unknown" || d.AcceptedParts != 0 || d.Attempts[0].State != "unknown" {
		t.Fatalf("interrupted part is not uncertain: %+v", d)
	}
	for key, other := range loadState(t, r.store).Deliveries {
		if key != id && other.State == "pending" {
			t.Fatalf("passive reply of the old connection is still pending: %+v", other)
		}
	}

	// An answer for the old connection's write settles nothing here, whether
	// it is attributed to the old connection or to the new one.
	r.acknowledge(ft.ctx, "gen-1", ack{Request: first[0].Request, Command: send, Result: ackAccepted})
	ft.answer(first[0], ackAccepted)
	if d := loadState(t, r.store).Deliveries[id]; d.State != "unknown" || d.AcceptedParts != 0 {
		t.Fatalf("stale acknowledgement advanced the delivery: %+v", d)
	}
	ft.quiet("after stale acknowledgement")

	view, err := r.View(ft.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var offer *ResendView
	for _, status := range view.Tasks {
		if status.ID == id {
			offer = status.Resend
		}
	}
	if offer == nil || offer.Part != 1 || offer.Final != d.Final || offer.Destination != "owner" {
		t.Fatalf("resend offer: %+v", offer)
	}
	if _, err := ft.resend(id, d.Final, 2); !errors.Is(err, errScope) {
		t.Fatalf("resend of another part: %v", err)
	}
	again, err := ft.resend(id, d.Final, 1)
	if err != nil || len(again) != 1 || again[0].Content != parts[0] || again[0].Request == first[0].Request {
		t.Fatalf("explicit resend: %v %+v", err, again)
	}
	// The one resend is spent even when it goes uncertain in turn. Its own
	// late answer is what moves the delivery on.
	ft.answer(again[0], ackUncertain)
	if more, err := ft.resend(id, d.Final, 1); !errors.Is(err, errScope) || len(more) != 0 {
		t.Fatalf("second resend: %v %+v", err, more)
	}
	ft.quiet("after the spent resend")
	ft.answer(again[0], ackAccepted)
	for i := 1; i < len(parts); i++ {
		next := ft.pump()
		if len(next) != 1 || next[0].Content != parts[i] {
			t.Fatalf("part %d: %+v", i+1, next)
		}
		ft.quiet("unanswered part")
		ft.answer(next[0], ackAccepted)
	}
	ft.quiet("after the last part")
	if d := loadState(t, r.store).Deliveries[id]; d.State != "accepted" || d.AcceptedParts != len(parts) {
		t.Fatalf("delivery: %+v", d)
	}
	if n := len(sends(ft.sent[before:])); n != len(parts) {
		t.Fatalf("%d sends on the new connection for %d parts", n, len(parts))
	}
}

func TestHostDelayedAcknowledgement(t *testing.T) {
	type world struct {
		r     *Runtime
		ft    *fakeTransport
		id    string
		parts []string
		first outbound
	}
	start := func(t *testing.T) world {
		r, ft := hostRuntime(t, Config{ProactiveLimit: 200}, echo)
		bindOwner(t, r)
		ft.connect("gen-1")
		ft.converse("m-1")
		id := proactive(t, r, "op-1")
		wrote := ft.pump()
		if len(wrote) != 1 || wrote[0].Command != send {
			t.Fatalf("first part: %+v", wrote)
		}
		ft.answer(wrote[0], ackUncertain)
		d := loadState(t, r.store).Deliveries[id]
		if d.State != "unknown" || d.Attempts[0].State != "unknown" {
			t.Fatalf("uncertain answer: %+v", d)
		}
		ft.quiet("uncertain part")
		return world{r: r, ft: ft, id: id, parts: d.Parts, first: wrote[0]}
	}
	accepted := func(t *testing.T, w world) delivery {
		t.Helper()
		return loadState(t, w.r.store).Deliveries[w.id]
	}
	// finish delivers the remaining parts and checks each is written once.
	finish := func(t *testing.T, w world, risk bool) {
		t.Helper()
		for i := 1; i < len(w.parts); i++ {
			next := w.ft.pump()
			if len(next) != 1 || next[0].Content != w.parts[i] {
				t.Fatalf("part %d: %+v", i+1, next)
			}
			w.ft.answer(next[0], ackAccepted)
			w.ft.answer(next[0], ackAccepted)
			if d := accepted(t, w); d.AcceptedParts != i+1 {
				t.Fatalf("part %d counted %d", i+1, d.AcceptedParts)
			}
		}
		w.ft.quiet("after the last part")
		d := accepted(t, w)
		if d.State != "accepted" || d.DuplicateRisk != risk {
			t.Fatalf("delivery: %+v", d)
		}
		for i, part := range w.parts {
			n := 0
			for _, o := range w.ft.sent {
				if o.Command == send && o.Content == part {
					n++
				}
			}
			want := 1
			if i == 0 && risk {
				want = 2
			}
			if n != want {
				t.Fatalf("part %d written %d times", i+1, n)
			}
		}
	}

	t.Run("late success", func(t *testing.T) {
		w := start(t)
		w.ft.answer(w.first, ackAccepted)
		w.ft.answer(w.first, ackAccepted)
		w.ft.answer(w.first, ackUncertain)
		if d := accepted(t, w); d.AcceptedParts != 1 || d.State != "pending" || d.ManualSpent {
			t.Fatalf("late success: %+v", d)
		}
		finish(t, w, false)
		if _, err := w.ft.resend(w.id, accepted(t, w).Final, 1); !errors.Is(err, errScope) {
			t.Fatalf("resend of an accepted part: %v", err)
		}
	})
	t.Run("late success after the resend was accepted", func(t *testing.T) {
		w := start(t)
		again, err := w.ft.resend(w.id, accepted(t, w).Final, 1)
		if err != nil || len(again) != 1 {
			t.Fatalf("resend: %v %+v", err, again)
		}
		w.ft.answer(again[0], ackAccepted)
		if d := accepted(t, w); d.AcceptedParts != 1 || d.State != "pending" {
			t.Fatalf("resend answer: %+v", d)
		}
		w.ft.answer(w.first, ackAccepted)
		w.ft.answer(w.first, ackAccepted)
		if d := accepted(t, w); d.AcceptedParts != 1 || !d.DuplicateRisk {
			t.Fatalf("late success: %+v", d)
		}
		finish(t, w, true)
	})
	t.Run("late success before the resend is answered", func(t *testing.T) {
		w := start(t)
		again, err := w.ft.resend(w.id, accepted(t, w).Final, 1)
		if err != nil || len(again) != 1 {
			t.Fatalf("resend: %v %+v", err, again)
		}
		w.ft.answer(w.first, ackAccepted)
		if d := accepted(t, w); d.AcceptedParts != 1 || !d.DuplicateRisk {
			t.Fatalf("late success: %+v", d)
		}
		w.ft.answer(again[0], ackAccepted)
		w.ft.answer(again[0], ackAccepted)
		if d := accepted(t, w); d.AcceptedParts != 1 || !d.DuplicateRisk {
			t.Fatalf("resend answer: %+v", d)
		}
		finish(t, w, true)
	})
	t.Run("late failure", func(t *testing.T) {
		w := start(t)
		w.ft.answer(w.first, ackRejected)
		w.ft.answer(w.first, ackAccepted)
		if d := accepted(t, w); d.AcceptedParts != 0 || d.State != "unknown" {
			t.Fatalf("late failure: %+v", d)
		}
		w.ft.quiet("failed part")
	})
}

func TestHostStaleReminderTarget(t *testing.T) {
	type world struct {
		r         *Runtime
		ft        *fakeTransport
		jobs      *cron.Store
		due       cron.DueTask
		reminders *atomic.Int32
		during    *func()
	}
	start := func(t *testing.T) world {
		r, ft := hostRuntime(t, Config{ProactiveLimit: 512}, echo)
		handle := bindOwner(t, r)
		ft.connect("gen-1")
		ft.converse("m-1")
		jobs := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
		t.Cleanup(jobs.Close)
		job, err := jobs.AddRecurring(cron.Task{ID: "daily", Title: "Daily", Content: "drink water", Cron: "0 9 * * *", TZ: "UTC"})
		if err != nil {
			t.Fatal(err)
		}
		var reminders atomic.Int32
		during := func() {}
		r.SetJobOptions(JobOptions{Store: jobs, Answer: func(_ context.Context, task cron.Task) (string, error) {
			reminders.Add(1)
			during()
			return task.Content, nil
		}})
		if err := r.SelectJob(ft.ctx, job.Task.ID, "wecom:"+handle); err != nil {
			t.Fatal(err)
		}
		selected, _, err := jobs.FindByID(job.Task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return world{r: r, ft: ft, jobs: jobs, reminders: &reminders, during: &during, due: cron.DueTask{
			Task: selected, ScheduledAtUTC: time.Now(), RunID: "run-1",
			Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: selected.Triggers[0].ID},
		}}
	}
	rebind := func(t *testing.T, w world) {
		t.Helper()
		if err := w.r.Control(w.ft.ctx, "unpair", ""); err != nil {
			t.Fatal(err)
		}
		bindOwner(t, w.r)
		w.ft.converse("m-rebound")
	}
	silent := func(t *testing.T, w world, ran int32) {
		t.Helper()
		w.ft.quiet("stale reminder")
		if n := len(sends(w.ft.sent)); n != 0 || w.reminders.Load() != ran {
			t.Fatalf("sends=%d reminder runs=%d", n, w.reminders.Load())
		}
	}

	t.Run("delivered while the target stands", func(t *testing.T) {
		w := start(t)
		if err := w.r.RunJob(w.ft.ctx, w.due); err != nil {
			t.Fatal(err)
		}
		if wrote := sends(w.ft.pump()); len(wrote) != 1 || !strings.Contains(wrote[0].Content, "drink water") || wrote[0].Recipient != "owner" {
			t.Fatalf("reminder: %+v", wrote)
		}
	})
	t.Run("binding revoked and rebound after selection", func(t *testing.T) {
		w := start(t)
		rebind(t, w)
		if err := w.r.RunJob(w.ft.ctx, w.due); err == nil {
			t.Fatal("reminder ran for a revoked target")
		}
		silent(t, w, 0)
	})
	t.Run("binding revoked during the run", func(t *testing.T) {
		w := start(t)
		*w.during = func() { rebind(t, w) }
		if err := w.r.RunJob(w.ft.ctx, w.due); err == nil {
			t.Fatal("reminder committed for a revoked target")
		}
		silent(t, w, 1)
	})
	t.Run("binding revoked before the send", func(t *testing.T) {
		w := start(t)
		if err := w.r.RunJob(w.ft.ctx, w.due); err != nil {
			t.Fatal(err)
		}
		rebind(t, w)
		silent(t, w, 1)
	})
	t.Run("channel disabled after selection", func(t *testing.T) {
		w := start(t)
		if err := w.r.Disable(w.ft.ctx, false); err != nil {
			t.Fatal(err)
		}
		if err := w.r.RunJob(w.ft.ctx, w.due); err == nil {
			t.Fatal("reminder ran while disabled")
		}
		silent(t, w, 0)
	})
	t.Run("job moved to another target after selection", func(t *testing.T) {
		w := start(t)
		elsewhere := "telegram:1"
		if _, err := w.jobs.Update(w.ft.ctx, w.due.Task.ID, cron.TaskPatch{ChatID: &elsewhere}); err != nil {
			t.Fatal(err)
		}
		if err := w.r.RunJob(w.ft.ctx, w.due); err == nil {
			t.Fatal("reminder ran for a job that left this target")
		}
		silent(t, w, 0)
	})
	t.Run("job moved to another target before the send", func(t *testing.T) {
		w := start(t)
		if err := w.r.RunJob(w.ft.ctx, w.due); err != nil {
			t.Fatal(err)
		}
		elsewhere := "telegram:1"
		if _, err := w.jobs.Update(w.ft.ctx, w.due.Task.ID, cron.TaskPatch{ChatID: &elsewhere}); err != nil {
			t.Fatal(err)
		}
		silent(t, w, 1)
	})
}

func TestHostDisconnectDisableAndRevokeDiffer(t *testing.T) {
	type outcome struct {
		root    string
		r       *Runtime
		ft      *fakeTransport
		before  installationState
		id      string
		refused error
	}
	run := func(t *testing.T, end func(*Runtime, *fakeTransport)) outcome {
		root := t.TempDir()
		started := make(chan Request, 1)
		refused := make(chan error, 1)
		var r *Runtime
		r, ft := hostRuntimeAt(t, root, Config{ProactiveLimit: 200}, func(ctx context.Context, req Request) (string, error) {
			if strings.HasSuffix(req.Text, "m-1") {
				return echo(ctx, req)
			}
			started <- req
			<-ctx.Done()
			refused <- r.StartAction(context.WithoutCancel(ctx), req, func() error { t.Error("action started"); return nil })
			return "", ctx.Err()
		})
		bindOwner(t, r)
		ft.connect("gen-1")
		ft.converse("m-1")
		id := proactive(t, r, "op-1")
		ft.text("owner", "m-2", "long work")
		r.work(ft.ctx)
		req := <-started
		if err := r.StartAction(ft.ctx, req, func() error { return nil }); err != nil {
			t.Fatalf("running task could not act: %v", err)
		}
		before := loadState(t, r.store)
		end(r, ft)
		r.workers.Wait()
		return outcome{root: root, r: r, ft: ft, before: before, id: id, refused: <-refused}
	}

	t.Run("disconnect", func(t *testing.T) {
		o := run(t, func(_ *Runtime, ft *fakeTransport) { ft.drop() })
		state := loadState(t, o.r.store)
		if !errors.Is(o.refused, errScope) {
			t.Fatalf("interrupted task acted: %v", o.refused)
		}
		if state.Binding == nil || state.Binding.Handle != o.before.Binding.Handle || state.Epoch != o.before.Epoch || len(state.Turns) != len(o.before.Turns) {
			t.Fatal("a disconnect changed the binding, the epoch or the history")
		}
		for _, task := range state.Tasks {
			if task.State != "completed" && task.State != "interrupted" {
				t.Fatalf("unfinished task survived the disconnect: %+v", task)
			}
		}
		o.ft.connect("gen-2")
		o.r.work(o.ft.ctx)
		o.r.workers.Wait()
		wrote := sends(o.ft.sent)
		if len(wrote) != 1 || wrote[0].Content != state.Deliveries[o.id].Parts[0] {
			t.Fatalf("finished proactive delivery did not survive the disconnect: %+v", wrote)
		}
	})
	t.Run("disable", func(t *testing.T) {
		o := run(t, func(r *Runtime, _ *fakeTransport) {
			if err := r.Disable(context.Background(), false); err != nil {
				t.Fatal(err)
			}
		})
		if !errors.Is(o.refused, errScope) {
			t.Fatalf("disabled task acted: %v", o.refused)
		}
		enabled, ft := hostRuntimeAt(t, o.root, Config{ProactiveLimit: 200}, echo)
		state := loadState(t, enabled.store)
		if state.Binding == nil || state.Binding.Handle != o.before.Binding.Handle || len(state.Turns) != len(o.before.Turns) {
			t.Fatal("disabling dropped the binding or the history")
		}
		if state.Epoch == o.before.Epoch || len(state.Tasks) != 0 || len(state.Deliveries) != 0 || len(state.Approvals) != 0 {
			t.Fatalf("disabling kept pending work: %+v", state)
		}
		ft.connect("gen-2")
		enabled.work(ft.ctx)
		enabled.workers.Wait()
		ft.quiet("after enabling again")
		ft.converse("m-3")
	})
	t.Run("revoke", func(t *testing.T) {
		o := run(t, func(r *Runtime, _ *fakeTransport) {
			if err := r.Control(context.Background(), "unpair", ""); err != nil {
				t.Fatal(err)
			}
		})
		if !errors.Is(o.refused, errScope) {
			t.Fatalf("revoked task acted: %v", o.refused)
		}
		state := loadState(t, o.r.store)
		if state.Binding != nil || len(state.Turns) != 0 || state.Epoch == o.before.Epoch ||
			len(state.Tasks) != 0 || len(state.Deliveries) != 0 || len(state.JobTargets) != 0 {
			t.Fatalf("revoking kept private state: %+v", state)
		}
		if view, err := o.r.View(o.ft.ctx); err != nil || view.Connection != "unpaired" || view.Bound {
			t.Fatalf("view: %+v %v", view, err)
		}
		before := len(o.ft.sent)
		o.ft.text("owner", "m-4", "hello again")
		o.r.work(o.ft.ctx)
		o.r.workers.Wait()
		o.ft.quiet("unpaired")
		if len(o.ft.sent) != before || len(loadState(t, o.r.store).Tasks) != 0 {
			t.Fatal("former owner was served without a binding")
		}
	})
}

func TestHostConfirmedChatStaysPassive(t *testing.T) {
	var starts atomic.Int32
	r, ft := hostRuntime(t, Config{ConfirmedChat: true, ProactiveLimit: 512}, func(ctx context.Context, req Request) (string, error) {
		starts.Add(1)
		return echo(ctx, req)
	})
	handle := bindOwner(t, r)
	ft.connect("gen-1")

	// Every message needs its own proof, through the seam as through a frame.
	ft.text("owner", "c-1", "what time is it")
	prompt := ft.pump()
	if len(prompt) != 1 || prompt[0].Command != respond || starts.Load() != 0 {
		t.Fatalf("challenge: %+v", prompt)
	}
	_, code, ok := strings.Cut(prompt[0].Content, "\n/confirm ")
	if !ok {
		t.Fatal("no proof in the challenge")
	}
	ft.text("owner", "c-2", "/confirm "+code+" something else")
	r.workers.Wait()
	if starts.Load() != 0 {
		t.Fatal("proof accepted for another text")
	}
	ft.text("owner", "c-3", "/confirm "+code+" what time is it")
	r.workers.Wait()
	reply := ft.pump()
	if starts.Load() != 1 || len(reply) != 1 || reply[0].Command != respond || !strings.Contains(reply[0].Content, "what time is it") {
		t.Fatalf("confirmed answer: starts=%d %+v", starts.Load(), reply)
	}
	ft.text("owner", "c-4", "/confirm "+code+" what time is it")
	r.workers.Wait()
	if starts.Load() != 1 {
		t.Fatal("proof reused")
	}

	// No proactive delivery, reminders or host actions in this mode.
	target := "wecom:" + handle
	if err := r.Direct(ft.ctx, "op-1", target, "hello"); !errors.Is(err, errScope) {
		t.Fatalf("direct send: %v", err)
	}
	if _, err := r.CaptureContactSend(ft.ctx, "op-2", "wecom_user:"+handle, target); !errors.Is(err, errScope) {
		t.Fatalf("contacts_send: %v", err)
	}
	jobs := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	t.Cleanup(jobs.Close)
	job, err := jobs.AddRecurring(cron.Task{ID: "daily", Title: "Daily", Content: "drink water", Cron: "0 9 * * *", TZ: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	r.SetJobOptions(JobOptions{Store: jobs, Answer: func(context.Context, cron.Task) (string, error) {
		t.Error("reminder ran")
		return "", nil
	}})
	if err := r.SelectJob(ft.ctx, job.Task.ID, target); !errors.Is(err, errScope) {
		t.Fatalf("reminder target: %v", err)
	}
	due := cron.DueTask{Task: *job.Task, ScheduledAtUTC: time.Now(), RunID: "run-1", Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: job.Task.Triggers[0].ID}}
	due.Task.ChatID = target
	if err := r.RunJob(ft.ctx, due); !errors.Is(err, errScope) {
		t.Fatalf("reminder: %v", err)
	}
	if err := r.Decide(ft.ctx, "wcom_any", true, "console:owner"); !errors.Is(err, errScope) {
		t.Fatalf("approval: %v", err)
	}
	if _, err := ft.resend("any", "any", 1); !errors.Is(err, errScope) {
		t.Fatalf("resend: %v", err)
	}
	view, err := r.View(ft.ctx)
	if err != nil || view.JobTarget != "" || view.DelayedDelivery {
		t.Fatalf("view: %+v %v", view, err)
	}
	ft.quiet("confirmed chat")
	if len(sends(ft.sent)) != 0 {
		t.Fatalf("proactive write in confirmed chat: %+v", ft.sent)
	}
}
