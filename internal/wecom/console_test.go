package wecom

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func consoleAccessForTest(t *testing.T, r *Runtime, want bool) string {
	t.Helper()
	v, e := r.View(context.Background())
	if e != nil || v.Console == nil || v.Console.Enabled != want || v.Console.Revision == "" {
		t.Fatal("bad Console view", e)
	}
	return v.Console.Revision
}

func consoleFixture(t *testing.T) *Runtime {
	t.Helper()
	r := ownerFixture(t, 0)
	ctx := context.Background()
	r.config.Console = &ConsoleBridge{Valid: func(s string) bool { return s != "unsafe" }, Run: func(context.Context, *Runtime, Request) (string, error) {
		t.Error("unexpected Console launch")
		return "", errScope
	}}
	rev := consoleAccessForTest(t, r, false)
	if r.Control(ctx, "enable_persistent_console", rev) == nil || r.Control(ctx, "enable_console", rev) == nil || r.SetConsole(ctx, "stale", true) == nil || r.SetConsole(ctx, rev, true) != nil || r.SetConsole(ctx, rev, false) == nil {
		t.Fatal("bad access transition")
	}
	return r
}

func hasPendingDelivery(t *testing.T, r *Runtime) bool {
	t.Helper()
	for _, d := range loadState(t, newStore(filepath.Dir(r.store.path))).Deliveries {
		if d.State == "pending" {
			return true
		}
	}
	return false
}

func TestConsoleDirectTopic(t *testing.T) {
	ctx := context.Background()
	r := consoleFixture(t)
	var topic string
	count := 0
	r.config.Console.Run = func(ctx context.Context, r *Runtime, q Request) (string, error) {
		count++
		deadline, _ := ctx.Deadline()
		if time.Until(deadline) < 59*time.Minute || time.Until(deadline) > time.Hour || len(q.History) != 0 || q.Approval != "" || strings.Contains(q.Text, "/confirm") {
			t.Error("wrong envelope")
		}
		deny := func(string) error { t.Error("forged or repeated task"); return nil }
		altered := q
		altered.Text += "!"
		if r.StartConsole(ctx, altered, deny) == nil || r.CheckConsole(ctx, q, false) == nil {
			t.Error("grant mix-up")
		}
		if err := r.StartConsole(ctx, q, func(id string) error {
			if id == "" || (topic != "" && id != topic) {
				t.Error("lost topic")
			}
			topic = id
			return nil
		}); err != nil {
			t.Error(err)
		}
		if r.StartConsole(ctx, q, deny) == nil || r.CheckConsole(ctx, q, true) == nil || r.CheckConsole(ctx, q, false) != nil || r.CheckConsole(ctx, q, false) == nil {
			t.Error("worker fence")
		}
		return "guarded final", nil
	}
	for i, s := range []string{"What is in the new/ queue?", "Please check the next queue too.", "Thank you.\nWhat preferences have I saved?", "Schedule a recurring job every Monday at 9"} {
		id := string(rune('a' + i))
		q := chatMessage(t, id, s)
		r.receive(ctx, "session", q)
		r.workers.Wait()
		if r.chat != nil || count != i+1 || !hasPendingDelivery(t, r) {
			t.Fatal("missing reply or transcript mix-up")
		}
		n := 0
		r.tick(ctx, "session", func(f frame) error {
			if f.Headers.RequestID != "req-"+id || !strings.Contains(string(f.Body), "guarded final") {
				t.Error("wrong reply")
			}
			n++
			return nil
		})
		if n != 1 {
			t.Fatal("delivery")
		}
		// A retry can have a different callback ID. A previously answered
		// callback cannot kick off a new task with a different message ID.
		dup := q
		dup.RequestID += "-again"
		r.receive(ctx, "session", dup)
		dup = q
		dup.MessageID += "-again"
		r.receive(ctx, "session", dup)
		r.receive(ctx, "session", chatMessage(t, id+"proof", "/confirm "+randomToken()+" "+s))
		r.workers.Wait()
		if count != i+1 || r.chat != nil {
			t.Fatal("duplicate")
		}
	}
	if r.SetConsole(ctx, consoleAccessForTest(t, r, true), false) != nil || r.SetConsole(ctx, consoleAccessForTest(t, r, false), true) != nil || r.console.Topic == topic {
		t.Fatal("topic reused")
	}
}

func TestConsolePrivateGate(t *testing.T) {
	for _, m := range []string{"wrong user", "group", "organization", "wrong bot", "quote", "chat id", "no id", "no request", "unsafe", "too long", "command", "old confirmation", "pre-session", "future", "disable", "unpair", "generation", "write failure"} {
		t.Run(m, func(t *testing.T) {
			ctx := context.Background()
			r := consoleFixture(t)
			rev := consoleAccessForTest(t, r, true)
			q := chatMessage(t, "id", "Check the board")
			switch m {
			case "wrong user":
				q.From.User = "other"
			case "group":
				q.ChatType = "group"
			case "organization":
				org := "other"
				q.From.Organization = &org
			case "wrong bot":
				q.Bot = "other"
			case "quote":
				q.Quote = []byte("{}")
			case "chat id":
				q.ChatID = "other"
			case "no id":
				q.MessageID = ""
			case "no request":
				q.RequestID = ""
			case "unsafe":
				q.Text.Content = "unsafe"
			case "too long":
				q.Text.Content = strings.Repeat("A", chatTextLimit+1)
			case "command":
				q.Text.Content = " /approve xyz"
			case "old confirmation":
				q.Text.Content = "/confirm " + randomToken() + " " + q.Text.Content
			case "pre-session":
				q.Created = time.Now().Add(-time.Second).Unix()
			case "future":
				q.Created = time.Now().Add(time.Minute).Unix()
			case "unpair":
				if r.Control(ctx, m, "") != nil {
					t.Fatal("control")
				}
			case "disable":
				if r.SetConsole(ctx, rev, false) != nil {
					t.Fatal("disable")
				}
			case "generation":
				r.generation = "other"
			case "write failure":
				r.store.save = func(string, installationState) error { return errors.New("failed") }
			}
			// After disabling the direct session, owner mode falls back to /confirm challenges.
			if m == "disable" {
				if r.console != nil {
					t.Fatal("session survived revocation")
				}
				r.receive(ctx, "session", q)
				r.workers.Wait()
				if r.chat == nil || hasPendingDelivery(t, r) || r.SetConsole(ctx, rev, true) == nil {
					t.Fatal("expected confirmation challenge after disable")
				}
				return
			}
			r.receive(ctx, "session", q)
			r.workers.Wait()
			if r.chat != nil || hasPendingDelivery(t, r) || r.SetConsole(ctx, rev, true) == nil {
				t.Fatal("challenge, unexpected reply or stale switch")
			}
		})
	}
}

func TestConsoleRevocation(t *testing.T) {
	for _, m := range []string{"revoke", "disconnect", "stop", "clear", "unpair", "pending write", "expired queue", "policy", "policy pending write", "policy queued"} {
		t.Run(m, func(t *testing.T) {
			ctx := context.Background()
			r := consoleFixture(t)
			start := make(chan string, 1)
			r.config.Console.Run = func(ctx context.Context, r *Runtime, q Request) (string, error) {
				if err := r.StartConsole(ctx, q, func(string) error { return nil }); err != nil {
					t.Error(err)
					return "", err
				}
				if m == "expired queue" {
					r.mu.Lock()
					r.owner.consoleStart = time.Now().Add(-ackBudget)
					r.mu.Unlock()
					if r.CheckConsole(ctx, q, false) == nil {
						t.Error("started expired job")
					}
					return "", errScope
				}
				if m == "policy queued" {
					r.SuspendOwner()
					if r.CheckConsole(context.Background(), q, false) == nil {
						t.Error("started suspended job")
					}
					return "", errScope
				}
				if r.CheckConsole(ctx, q, false) != nil {
					t.Error("not authorized")
				}
				start <- q.ID
				if !strings.HasSuffix(m, "pending write") {
					select {
					case <-ctx.Done():
					case <-time.After(2 * time.Second):
						t.Error("not canceled")
					}
					if r.CheckConsole(context.Background(), q, true) == nil {
						t.Error("resumed canceled job")
					}
				}
				return "must not deliver", nil
			}
			r.receive(ctx, "session", chatMessage(t, "ask", "Read our board"))
			if m != "expired queue" && m != "policy queued" {
				var id string
				select {
				case id = <-start:
				case <-time.After(2 * time.Second):
					t.Fatal("no start")
				}
				var err error
				switch m {
				case "policy", "policy pending write":
					if m == "policy pending write" {
						r.workers.Wait()
					}
					r.SuspendOwner()
				case "disconnect":
					r.reportConnection(reconnecting)
				case "stop", "clear", "unpair":
					err = r.Control(ctx, m, id)
				default:
					if m == "pending write" {
						r.workers.Wait()
					}
					err = r.SetConsole(ctx, consoleAccessForTest(t, r, true), false)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			r.workers.Wait()
			written := false
			r.tick(ctx, "session", func(frame) error { written = true; return nil })
			if written && m != "pending write" {
				t.Fatal("late write")
			}
		})
	}
}

func restartDirect(t *testing.T, r *Runtime) *Runtime {
	t.Helper()
	ctx := context.Background()
	r.reportConnection(disabled)
	r.workers.Wait()
	next := NewRuntime(filepath.Dir(r.store.path), r.config, r.answer)
	if err := next.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	next.reportConnection(connected)
	next.tick(ctx, randomToken(), func(frame) error { t.Fatal("replayed reply on restart"); return nil })
	return next
}

func TestConsolePersistentPairing(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)
	r := consoleFixture(t)
	topic := r.console.Topic
	var turns int
	r.config.Console.Run = func(ctx context.Context, ch *Runtime, q Request) (string, error) {
		if err := ch.StartConsole(ctx, q, func(id string) error {
			if id != topic {
				t.Error("wrong topic")
			}
			return nil
		}); err != nil {
			t.Error(err)
			return "", err
		}
		if err := ch.CheckConsole(ctx, q, false); err != nil {
			t.Error(err)
			return "", err
		}
		turns++
		return "short private reply", nil
	}
	deliver := func(id string, want int, reply bool) {
		t.Helper()
		r.receive(ctx, r.generation, chatMessage(t, id, "sensitive test request"))
		r.workers.Wait()
		if turns != want || r.chat != nil || hasPendingDelivery(t, r) != reply {
			t.Fatalf("wrong number of admissions: %d (want %d)", turns, want)
		}
		r.tick(ctx, r.generation, func(frame) error { return nil })
	}
	rev := consoleAccessForTest(t, r, true)
	deliver("private-id-1", 1, true)
	r.reportConnection(reconnecting)
	consoleAccessForTest(t, r, true)
	r.reportConnection(connected)
	r.tick(ctx, "new", func(frame) error { t.Error("reply crossed socket"); return nil })
	if r.SetConsole(ctx, rev, false) == nil {
		t.Fatal("old revision still valid")
	}
	deliver("private-id-1", 1, false)
	deliver("private-id-2", 2, true)
	r = restartDirect(t, r)
	consoleAccessForTest(t, r, true)
	deliver("private-id-2", 2, false)
	deliver("private-id-3", 3, true)
	if err := r.Control(ctx, "clear", ""); err != nil {
		t.Fatal(err)
	}
	if r.console == nil || r.console.Topic == topic {
		t.Fatal("clear did not isolate history and preserve permission")
	}
	topic = r.console.Topic
	r = restartDirect(t, r)
	deliver("private-id-3", 3, false)
	deliver("private-id-4", 4, true)
	r.reportConnection(reconnecting)
	if err := r.SetConsole(ctx, consoleAccessForTest(t, r, true), false); err != nil {
		t.Fatal("offline revoke", err)
	}
	r = restartDirect(t, r)
	consoleAccessForTest(t, r, false)
	if r.console != nil || loadState(t, r.store).Binding.Direct != nil {
		t.Fatal("revocation lost")
	}
	if !strings.Contains(logs.String(), "wecom_direct_access_changed") || !strings.Contains(logs.String(), "wecom_direct_admitted") || !strings.Contains(logs.String(), "wecom_direct_access_restored") {
		t.Fatal("no audit log")
	}
	for _, s := range []string{"private-id-", "sensitive test request", "short private reply", topic, "fixture-bot"} {
		if strings.Contains(logs.String(), s) {
			t.Error("audit revealed private value")
		}
	}
}

func TestConsolePersistentRevocation(t *testing.T) {
	for _, mode := range []string{"unpair", "credentials", "failed enable"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			r := consoleFixture(t)
			switch mode {
			case "unpair":
				if err := r.Control(ctx, "unpair", ""); err != nil {
					t.Fatal(err)
				}
				if err := r.store.bind(ctx, candidate{Bot: "fixture-bot", User: "owner"}, time.Now()); err != nil {
					t.Fatal(err)
				}
			case "credentials":
				r.config.Secret = "another-fixture"
			case "failed enable":
				if err := r.SetConsole(ctx, consoleAccessForTest(t, r, true), false); err != nil {
					t.Fatal(err)
				}
				r.store.save = func(string, installationState) error { return errState }
				if r.SetConsole(ctx, consoleAccessForTest(t, r, false), true) == nil {
					t.Fatal("ambiguous enable reported success")
				}
			}
			r = restartDirect(t, r)
			if r.console != nil {
				t.Fatal("resurrected consent")
			}
			v, err := r.View(ctx)
			if err != nil || (v.Console != nil && v.Console.Enabled) {
				t.Fatal("invalid view")
			}
		})
	}
}

func TestConsoleNoBusyReplay(t *testing.T) {
	ctx := context.Background()
	r := consoleFixture(t)
	r.active["running"] = func() {}
	q := chatMessage(t, "busy", "Post this on X")
	r.receive(ctx, "session", q)
	delete(r.active, "running")
	r = restartDirect(t, r)
	r.receive(ctx, r.generation, q)
	r.workers.Wait()
	if len(loadState(t, r.store).Tasks) != 0 {
		t.Fatal("retried busy request")
	}
}

func TestConsolePolicyPause(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"restore", "revoke", "unpair", "credentials"} {
		t.Run(mode, func(t *testing.T) {
			r := consoleFixture(t)
			topic, revision := r.console.Topic, consoleAccessForTest(t, r, true)
			original := r.config
			assertPaused := func() string {
				t.Helper()
				v, err := r.View(ctx)
				if err != nil || !r.blocked || r.console != nil || v.Connection != "disabled" || v.Console == nil || !v.Console.Enabled || !v.Console.Paused || v.Console.Revision == revision {
					t.Fatal("expected a revocable preference, not a live grant", err)
				}
				r.reportConnection(connected)
				r.receive(ctx, "session", chatMessage(t, "paused", "Do not start"))
				r.workers.Wait()
				if len(loadState(t, r.store).Tasks) != 0 || hasPendingDelivery(t, r) || r.status != disabled || r.SetConsole(ctx, revision, false) == nil {
					t.Fatal("reconnect, stale switch or callback escaped pause")
				}
				if consoleAccessForTest(t, r, true) != v.Console.Revision {
					t.Fatal("late callback invalidated paused revocation")
				}
				return v.Console.Revision
			}
			r.SuspendOwner()
			assertPaused()
			// A rebuild without a bridge (password removed), then one with
			// Guard off. Neither can consume or drop the saved preference.
			r.config.Console = nil
			r = restartDirect(t, r)
			assertPaused()
			r.config = original
			r.config.OwnerSuspended = true
			r.config.OwnerAccess = nil
			r = restartDirect(t, r)
			rev := assertPaused()
			switch mode {
			case "revoke":
				if r.SetConsole(ctx, rev, false) != nil || r.SetConsole(ctx, rev, true) == nil {
					t.Fatal("paused grant could not be permanently revoked")
				}
			case "unpair":
				if err := r.Control(ctx, "unpair", ""); err != nil {
					t.Fatal(err)
				}
			case "credentials":
				original.Secret = "changed-fixture"
			}
			r.config = original
			r = restartDirect(t, r)
			v, err := r.View(ctx)
			if err != nil || r.blocked {
				t.Fatal("valid rebuild failed", err)
			}
			if mode == "restore" {
				if r.console == nil || r.console.Topic != topic || v.Console == nil || !v.Console.Enabled || v.Console.Paused {
					t.Fatal("lost original decision or topic")
				}
			} else if r.console != nil || (v.Console != nil && v.Console.Enabled) {
				t.Fatal("revoked grant came back")
			}
		})
	}
}

func TestConsoleDirectSlowReplyUsesProactiveDelivery(t *testing.T) {
	ctx := context.Background()
	r := ownerFixture(t, DefaultProactiveLimit)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	r.config.Console = &ConsoleBridge{
		Valid: func(string) bool { return true },
		Run: func(ctx context.Context, ch *Runtime, q Request) (string, error) {
			if err := ch.StartConsole(ctx, q, func(string) error { return nil }); err != nil {
				return "", err
			}
			if err := ch.CheckConsole(ctx, q, false); err != nil {
				return "", err
			}
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return "slow direct final answer", nil
		},
	}
	if err := r.SetConsole(ctx, consoleAccessForTest(t, r, false), true); err != nil {
		t.Fatal(err)
	}
	q := chatMessage(t, "slow", "Run a long check")
	r.receive(ctx, "session", q)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("direct task did not start")
	}

	// Simulate the task running past 2s so maintain emits a passive progress notice on req-slow.
	if err := r.store.maintain(ctx, "session", time.Now().Add(3*time.Second), r.proactiveLimit() > 0); err != nil {
		t.Fatal(err)
	}
	var statusFrame frame
	r.tick(ctx, "session", func(f frame) error {
		statusFrame = f
		return nil
	})
	if statusFrame.Command != respond || statusFrame.Headers.RequestID != "req-slow" || !strings.Contains(string(statusFrame.Body), "Working on ") {
		t.Fatalf("expected passive progress notice on original req_id, got %+v", statusFrame)
	}
	code := 0
	statusAck := command("", statusFrame.Headers.RequestID, nil)
	statusAck.Code = &code
	if err := r.store.settle(ctx, "session", statusAck, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Finish the slow task and confirm the final answer is sent proactively with a distinct req_id.
	close(release)
	r.workers.Wait()
	var finalFrame frame
	r.tick(ctx, "session", func(f frame) error {
		finalFrame = f
		return nil
	})
	if finalFrame.Command != send || finalFrame.Headers.RequestID == "" || finalFrame.Headers.RequestID == "req-slow" ||
		!strings.Contains(string(finalFrame.Body), `"chatid":"owner"`) ||
		!strings.Contains(string(finalFrame.Body), "slow direct final answer") {
		t.Fatalf("expected proactive final delivery with distinct req_id, got %+v", finalFrame)
	}
	finalAck := command("", finalFrame.Headers.RequestID, nil)
	finalAck.Code = &code
	if err := r.store.settle(ctx, "session", finalAck, time.Now()); err != nil {
		t.Fatal(err)
	}
	state := loadState(t, r.store)
	if len(state.Turns) != 0 {
		t.Fatalf("direct console reply leaked into WeCom turn history: %+v", state.Turns)
	}

	// A fast direct reply with non-zero ProactiveLimit still replies passively on its req_id.
	r.config.Console.Run = func(ctx context.Context, ch *Runtime, q Request) (string, error) {
		if err := ch.StartConsole(ctx, q, func(string) error { return nil }); err != nil {
			return "", err
		}
		if err := ch.CheckConsole(ctx, q, false); err != nil {
			return "", err
		}
		return "fast direct reply", nil
	}
	r.receive(ctx, "session", chatMessage(t, "fast", "Quick check"))
	r.workers.Wait()
	var fastFrame frame
	r.tick(ctx, "session", func(f frame) error {
		fastFrame = f
		return nil
	})
	if fastFrame.Command != respond || fastFrame.Headers.RequestID != "req-fast" || !strings.Contains(string(fastFrame.Body), "fast direct reply") {
		t.Fatalf("expected passive fast reply on req-fast, got %+v", fastFrame)
	}
}

func TestConsoleDirectReceiptsSeparatedFromConfirmedQuota(t *testing.T) {
	ctx := context.Background()
	r := consoleFixture(t)
	directRuns := 0
	r.config.Console.Run = func(ctx context.Context, ch *Runtime, q Request) (string, error) {
		if err := ch.StartConsole(ctx, q, func(string) error { return nil }); err != nil {
			return "", err
		}
		if err := ch.CheckConsole(ctx, q, false); err != nil {
			return "", err
		}
		directRuns++
		return "ok", nil
	}

	// Admit one real direct message so we can verify replay protection later.
	firstDirect := chatMessage(t, "direct-first", "first direct question")
	r.receive(ctx, "session", firstDirect)
	r.workers.Wait()
	if directRuns != 1 {
		t.Fatalf("expected first direct message to run, got %d", directRuns)
	}

	// Cross the confirmed-mode cap (maxChatReceipts = 8192) with permanent direct receipts
	// (including one legacy year-9999 entry in state.Receipts to verify migration).
	if err := r.store.update(ctx, func(s *installationState) error {
		if s.DirectReceipts == nil {
			s.DirectReceipts = make(map[string]time.Time, maxChatReceipts+10)
		}
		now := time.Now().UTC()
		for i := 0; i < maxChatReceipts; i++ {
			s.DirectReceipts["direct-"+strconv.Itoa(i)] = now
		}
		s.Receipts[messageReceipt(s.Key, chatMessage(t, "legacy-9999", "old"))] = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}

	// 1) After crossing 8192 direct receipts, direct mode still accepts new messages and
	// still rejects replays of both new-style and migrated legacy receipts.
	r.receive(ctx, "session", firstDirect)
	r.receive(ctx, "session", chatMessage(t, "legacy-9999", "old"))
	r.workers.Wait()
	if directRuns != 1 {
		t.Fatalf("replayed direct receipt ran: directRuns=%d", directRuns)
	}
	r.receive(ctx, "session", chatMessage(t, "direct-after-8192", "after confirmed cap"))
	r.workers.Wait()
	if directRuns != 2 {
		t.Fatalf("direct message after crossing 8192 cap was rejected: directRuns=%d", directRuns)
	}
	state := loadState(t, r.store)
	if len(state.Receipts) != 0 || len(state.DirectReceipts) <= maxChatReceipts {
		t.Fatalf("direct receipts were not separated from short-lived quota: receipts=%d direct=%d", len(state.Receipts), len(state.DirectReceipts))
	}

	// 2) Fill DirectReceipts all the way to maxDirectReceipts.
	if err := r.store.update(ctx, func(s *installationState) error {
		now := time.Now().UTC()
		for len(s.DirectReceipts) < maxDirectReceipts {
			s.DirectReceipts["fill-"+strconv.Itoa(len(s.DirectReceipts))] = now
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	// Direct mode fails closed at its own cap rather than evicting receipts.
	r.receive(ctx, "session", chatMessage(t, "direct-over-cap", "over direct cap"))
	r.workers.Wait()
	if directRuns != 2 {
		t.Fatalf("direct mode evicted or bypassed its own cap: directRuns=%d", directRuns)
	}

	// 3) Confirmed mode still accepts new messages even when DirectReceipts is at its cap,
	// while still rejecting replays of direct message IDs.
	if err := r.SetConsole(ctx, consoleAccessForTest(t, r, true), false); err != nil {
		t.Fatal(err)
	}
	r.receive(ctx, "session", firstDirect)
	if r.chat != nil {
		t.Fatal("confirmed mode accepted replayed direct message ID")
	}
	r.receive(ctx, "session", chatMessage(t, "confirmed-new", "fresh confirmed question"))
	if r.chat == nil || r.chat.request != "req-confirmed-new" {
		t.Fatal("confirmed mode blocked by full DirectReceipts")
	}

	// 4) Unpairing clears re-pair-scoped state (Binding, Epoch) while keeping
	// permanent DirectReceipts intact for replay protection.
	epochBefore := loadState(t, r.store).Epoch
	if err := r.Control(ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	afterUnpair := loadState(t, r.store)
	if afterUnpair.Binding != nil || afterUnpair.Epoch == epochBefore {
		t.Fatal("unpair did not clear pairing-scoped state")
	}
	if len(afterUnpair.DirectReceipts) != maxDirectReceipts {
		t.Fatalf("unpair unexpectedly cleared DirectReceipts: got %d want %d", len(afterUnpair.DirectReceipts), maxDirectReceipts)
	}
}

func TestConsoleDirectReplayBlockedAcrossUnpairAndRePair(t *testing.T) {
	ctx := context.Background()
	r := consoleFixture(t)
	directRuns := 0
	r.config.Console.Run = func(ctx context.Context, ch *Runtime, q Request) (string, error) {
		if err := ch.StartConsole(ctx, q, func(string) error { return nil }); err != nil {
			return "", err
		}
		if err := ch.CheckConsole(ctx, q, false); err != nil {
			return "", err
		}
		directRuns++
		return "ok", nil
	}

	// Process an undated direct message.
	msg := chatMessage(t, "direct-replay-repair", "run owner task")
	r.receive(ctx, "session", msg)
	r.workers.Wait()
	if directRuns != 1 {
		t.Fatalf("expected initial direct message to run, got %d", directRuns)
	}
	before := loadState(t, r.store)
	receipt := messageReceipt(before.Key, msg)
	if before.DirectReceipts[receipt].IsZero() {
		t.Fatal("expected direct receipt to be persisted")
	}

	// Unpair clears Binding and rotates Epoch, but preserves DirectReceipts.
	if err := r.Control(ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	unpaired := loadState(t, r.store)
	if unpaired.Binding != nil || unpaired.Epoch == before.Epoch {
		t.Fatal("unpair did not clear Binding and rotate Epoch")
	}
	if unpaired.DirectReceipts[receipt].IsZero() {
		t.Fatal("unpair cleared permanent direct receipt")
	}

	// Re-pair the same owner and re-enable Direct Console.
	code, err := r.BeginPairing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.receive(ctx, "session", chatMessage(t, "pair-again", "/pair "+code))
	v, err := r.View(ctx)
	if err != nil || v.Candidate == nil {
		t.Fatalf("missing re-pair candidate: err=%v view=%+v", err, v)
	}
	if err := r.Confirm(ctx, *v.Candidate); err != nil {
		t.Fatal(err)
	}
	if err := r.SetConsole(ctx, consoleAccessForTest(t, r, false), true); err != nil {
		t.Fatal(err)
	}

	// Replaying the same undated message must NOT launch the task a second time.
	r.receive(ctx, "session", msg)
	r.workers.Wait()
	if directRuns != 1 {
		t.Fatalf("replayed direct message executed again after re-pair: directRuns=%d", directRuns)
	}

	// A new undated direct message still runs normally after re-pairing.
	r.receive(ctx, "session", chatMessage(t, "direct-fresh-after-repair", "fresh task"))
	r.workers.Wait()
	if directRuns != 2 {
		t.Fatalf("fresh direct message did not run after re-pair: directRuns=%d", directRuns)
	}

	// Disabling with unpair=true and rotating credentials also retain DirectReceipts.
	if err := r.Disable(ctx, true); err != nil {
		t.Fatal(err)
	}
	if loadState(t, r.store).DirectReceipts[receipt].IsZero() {
		t.Fatal("Disable(unpair=true) cleared permanent direct receipt")
	}
	rotated := NewRuntime(filepath.Dir(r.store.path), Config{
		Enabled: true, ConfirmedOwner: true, Bot: "fixture-bot", Secret: "rotated-secret",
	}, nil)
	if err := rotated.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if loadState(t, rotated.store).DirectReceipts[receipt].IsZero() {
		t.Fatal("credential change cleared permanent direct receipt")
	}
}
