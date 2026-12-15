package wecom

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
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
	r := memoryFixture(t)
	ctx := context.Background()
	r.config.Console = &ConsoleBridge{Valid: func(s string) bool { return s != "unsafe" }, Run: func(context.Context, *Runtime, Request) (string, error) {
		t.Error("unexpected Console launch")
		return "", errScope
	}}
	if v, e := r.View(ctx); e != nil || v.Console != nil {
		t.Fatal("offered full access without memory consent")
	}
	enableMemory(t, r)
	rev := consoleAccessForTest(t, r, false)
	if r.Control(ctx, "enable_persistent_console", rev) == nil || r.Control(ctx, "enable_console", rev) == nil || r.SetConsole(ctx, "stale", true) == nil || r.SetConsole(ctx, rev, true) != nil || r.SetConsole(ctx, rev, false) == nil {
		t.Fatal("bad access transition")
	}
	return r
}

func TestConsoleDirectTopic(t *testing.T) {
	ctx := context.Background()
	r := consoleFixture(t)
	var topic string
	count := 0
	r.config.Console.Run = func(ctx context.Context, r *Runtime, q Request) (string, error) {
		count++
		deadline, _ := ctx.Deadline()
		if time.Until(deadline) < 59*time.Minute || time.Until(deadline) > time.Hour || len(q.History) != 0 || q.PreviousRelease != "" || q.Approval != "" || strings.Contains(q.Text, "/confirm") {
			t.Error("wrong envelope")
		}
		deny := func(string) error { t.Error("forged or repeated task"); return nil }
		altered := q
		altered.Text += "!"
		if r.StartConsole(ctx, altered, deny) == nil || r.StartPrivateReply(ctx, q) == nil || r.StartChrome(ctx, q, deny) == nil || r.StartAction(ctx, q, nil) == nil || r.CheckConsole(ctx, q, false) == nil {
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
	for i, s := range []string{"What is in the new/ queue?", "Please check the next queue too.", "Thank you.\nWhat preferences have I saved?", "open morph releases", "check morph release", "Post this on X: Hello!", "Create a folder called Drafts", "Schedule a recurring job every Monday at 9"} {
		id := string(rune('a' + i))
		q := chatMessage(t, id, s)
		r.receive(ctx, "session", q)
		r.workers.Wait()
		if r.chat != nil || count != i+1 || r.quickReply == nil || len(r.dialog.pairs) != 0 {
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
	for _, m := range []string{"wrong user", "group", "organization", "wrong bot", "quote", "chat id", "no id", "no request", "unsafe", "too long", "command", "old confirmation", "pre-session", "future", "disable", "unpair", "lost consent", "generation", "write failure"} {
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
			case "lost consent":
				if r.store.removeMemoryConsent() != nil {
					t.Fatal("revoke")
				}
			case "generation":
				r.generation = "other"
			case "write failure":
				r.store.save = func(string, installationState) error { return errors.New("failed") }
			}
			// After revocation normal text can go back to limited chat, never to Console.
			if m == "disable" {
				if r.console != nil {
					t.Fatal("session survived revocation")
				}
				r.answer = func(context.Context, Request) (string, error) { return "", errScope }
			}
			r.receive(ctx, "session", q)
			r.workers.Wait()
			if r.chat != nil || r.quickReply != nil || r.SetConsole(ctx, rev, true) == nil {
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
			r.receive(ctx, "session", chatMessage(t, "ask", "Read our Factory board"))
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
			if r.quickReply != nil {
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
		if turns != want || r.chat != nil || (r.quickReply != nil) != reply {
			t.Fatalf("wrong number of admissions: %d (want %d)", turns, want)
		}
		r.tick(ctx, r.generation, func(frame) error { return nil })
	}
	rev := consoleAccessForTest(t, r, true)
	if r.SetMemory(ctx, memoryRevision(t, r, true), false) == nil {
		t.Fatal("indirectly changed full permission")
	}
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
	if r.console != nil || loadState(t, r.store).Binding.direct != nil {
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

func TestConsolePersistentSeal(t *testing.T) {
	for _, mode := range []string{"altered", "stale", "unpair", "credentials", "failed revoke", "failed enable"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			r := consoleFixture(t)
			path := r.store.revisionPath + ".memory"
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "altered":
				if !bytes.Contains(data, []byte(r.console.Topic)) {
					t.Fatal("missing consent")
				}
				if err = os.WriteFile(path, bytes.ReplaceAll(data, []byte(r.console.Topic), []byte(randomToken())), 0600); err != nil {
					t.Fatal(err)
				}
			case "unpair":
				if err := r.Control(ctx, "unpair", ""); err != nil {
					t.Fatal(err)
				}
				if err := r.store.bind(ctx, candidate{Bot: "fixture-bot", User: "owner"}, time.Now()); err != nil {
					t.Fatal(err)
				}
				enableMemory(t, r)
			case "credentials":
				r.config.Secret = "another-fixture"
			case "failed revoke":
				r.store.save = func(string, installationState) error { return errState }
				if r.SetConsole(ctx, consoleAccessForTest(t, r, true), false) == nil {
					t.Fatal("ambiguous revoke reported success")
				}
			case "stale", "failed enable":
				if err := r.SetConsole(ctx, consoleAccessForTest(t, r, true), false); err != nil {
					t.Fatal(err)
				}
				if mode == "stale" {
					if err := os.WriteFile(path, data, 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					r.store.save = func(string, installationState) error { return errState }
					if r.SetConsole(ctx, consoleAccessForTest(t, r, false), true) == nil {
						t.Fatal("ambiguous enable reported success")
					}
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
				if len(loadState(t, r.store).Tasks) != 0 || r.quickReply != nil || r.status != disabled || r.SetConsole(ctx, revision, false) == nil {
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
			// Guard off. Neither can consume or drop the sealed preference.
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
