package wecom

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func shortcutFixture(t *testing.T) *Runtime {
	t.Helper()
	ctx := context.Background()
	r := NewRuntime(t.TempDir(), Config{Bot: "fixture-bot", Secret: "placeholder", Enabled: true, ConfirmedOwner: true, HandsFree: true, HandsFreeMac: true, HandsFreeShareID: "fixture-manifest", ProactiveLimit: 500, Heartbeat: true, FreshnessVerified: true, OwnerAccess: func(*Runtime) *OwnerAccess { return &OwnerAccess{Peers: []string{}} }}, func(context.Context, Request) (string, error) { t.Error("unexpected task"); return "", errScope })
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.status, r.generation = connected, "session"
	code, err := r.BeginPairing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.receive(ctx, "session", chatMessage(t, "pair", "/pair "+code))
	view, err := r.View(ctx)
	if err != nil || !view.HandsFree || !view.HandsFreeMac || !view.HandsFreeFiles || !view.ConfirmedOwner || view.ConfirmedChat || view.Candidate == nil || view.FreshnessVerified || view.DelayedDelivery || view.Bound {
		t.Fatal("unexpected privileges", err)
	}
	if err := r.Confirm(ctx, *view.Candidate, true); err != nil {
		t.Fatal(err)
	}
	// Real status and pairing, with deterministic earlier activation for
	// one-second-resolution test timestamps. No sleeps across second boundaries.
	r.connectedAt = time.Now().Add(-2 * time.Minute)
	if err := r.store.update(ctx, func(s *installationState) error {
		s.Binding.Activated = time.Now().Add(-time.Minute)
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHandsFreeConsentIsPerBinding(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, oldDomain, share string
		mac                    bool
	}{
		{"chat", "wecom:direct-chat:v2", "", false},
		{"mac", "wecom:shortcuts:v2", "", true},
		{"files", "wecom:shortcuts-files:v2:fixture", "fixture", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{Bot: "fixture-bot", Secret: "placeholder", Enabled: true, ConfirmedOwner: true,
				HandsFree: true, HandsFreeMac: tc.mac, HandsFreeShareID: tc.share,
				OwnerAccess: func(*Runtime) *OwnerAccess { return &OwnerAccess{Peers: []string{}} },
			}
			r := NewRuntime(t.TempDir(), cfg, func(context.Context, Request) (string, error) {
				t.Error("message reached the model without consent")
				return "", errScope
			})
			if err := r.initialize(ctx); err != nil {
				t.Fatal(err)
			}
			// Simulate a saved pairing from before the one-time opt-in.
			if err := r.store.update(ctx, func(s *installationState) error {
				s.Credential = fingerprint(fingerprint(s.Key, cfg.Bot+"\x00"+cfg.Secret), tc.oldDomain)
				s.Binding = &binding{Handle: "old", Bot: cfg.Bot, User: "owner", Activated: time.Now()}
				return nil
			}, nil); err != nil {
				t.Fatal(err)
			}
			if err := r.initialize(ctx); err != nil || loadState(t, r.store).Binding != nil {
				t.Fatal("kept pre-consent binding", err)
			}
			r.status, r.generation = connected, "session"
			var previous Candidate
			for _, id := range []string{"first", "again"} {
				code, err := r.BeginPairing(ctx)
				if err != nil {
					t.Fatal(err)
				}
				r.receive(ctx, "session", chatMessage(t, id, "/pair "+code))
				view, err := r.View(ctx)
				if err != nil || view.Candidate == nil {
					t.Fatal("no candidate", err)
				}
				c := *view.Candidate
				if r.Confirm(ctx, c, false) == nil || r.Confirm(ctx, previous, true) == nil || loadState(t, r.store).Binding != nil {
					t.Fatal("accepted missing or stale consent")
				}
				r.receive(ctx, "session", chatMessage(t, "early-"+id, "hello"))
				r.workers.Wait()
				if err := r.Confirm(ctx, c, true); err != nil {
					t.Fatal(err)
				}
				if err := r.initialize(ctx); err != nil || loadState(t, r.store).Binding == nil {
					t.Fatal("lost consent on same-mode restart", err)
				}
				if err := r.Control(ctx, "unpair", ""); err != nil {
					t.Fatal(err)
				}
				previous = c
			}
		})
	}
}

func TestHandsFreeAdmissionAndOneUse(t *testing.T) {
	ctx := context.Background()
	r := shortcutFixture(t)
	var n atomic.Int32
	const input = "read ~/Documents/fixture.txt"
	r.answer = func(ctx context.Context, q Request) (string, error) {
		if q.Text != input || q.Approval != "" || len(q.History) != 0 {
			t.Error("unexpected payload")
		}
		start := func() error { n.Add(1); return nil }
		altered := q
		altered.Text += ".bak"
		if r.StartShortcut(ctx, altered, start) == nil || r.StartAction(ctx, q, start) == nil || r.StartCommand(ctx, q, "bash", start) == nil {
			t.Error("unexpected capability")
		}
		if _, err := r.Approvals(q).Create(ctx, ownerRecord()); err == nil {
			t.Error("raised approval")
		}
		if err := r.StartShortcut(ctx, q, start); err != nil {
			t.Error(err)
		}
		if r.StartShortcut(ctx, q, start) == nil {
			t.Error("second grant")
		}
		return "preview-sentinel", nil
	}
	for _, mutate := range []func(*callback){
		func(c *callback) { c.From.User = "someone" }, func(c *callback) { c.Bot = "other" }, func(c *callback) { org := "other"; c.From.Organization = &org }, func(c *callback) { c.Quote = []byte("{}") }, func(c *callback) { c.ChatType = "group" }, func(c *callback) { c.Type = "image" }, func(c *callback) { c.Created = time.Now().Add(-time.Hour).Unix() }, func(c *callback) { c.Created = time.Now().Add(time.Hour).Unix() }, func(c *callback) { c.Text.Content = "/approve example" }, func(c *callback) { c.Text.Content = "/confirm " + strings.Repeat("a", 22) + " " + input }, func(c *callback) { c.MessageID = "" },
	} {
		msg := chatMessage(t, "bad", input)
		mutate(&msg)
		r.receive(ctx, "session", msg)
	}
	r.workers.Wait()
	if len(loadState(t, r.store).Tasks) != 0 || n.Load() != 0 || r.chat != nil {
		t.Fatal("bad input launched")
	}
	msg := chatMessage(t, "once", input)
	msg.Created = time.Now().Unix()
	r.receive(ctx, "session", msg)
	r.workers.Wait()
	if n.Load() != 1 || r.chat != nil || r.quickReply == nil {
		t.Fatal("no direct answer")
	}
	data, err := os.ReadFile(r.store.path)
	if err != nil || strings.Contains(string(data), "preview-sentinel") || strings.Contains(string(data), input) {
		t.Fatal("preview persisted", err)
	}
	writes := 0
	for i := 0; i < 2; i++ {
		r.tick(ctx, "session", func(f frame) error {
			writes++
			if f.Command != respond || f.Headers.RequestID != "req-once" || !strings.Contains(string(f.Body), "preview-sentinel") {
				t.Error("wrong reply")
			}
			return nil
		})
	}
	r.receive(ctx, "session", msg)
	r.workers.Wait()
	if writes != 1 || n.Load() != 1 {
		t.Fatal("duplicate")
	}
	state := loadState(t, r.store)
	if len(state.Deliveries) != 0 || len(state.Turns) != 0 || state.Binding.Eligible || len(state.Approvals) != 0 || state.Receipts[messageReceipt(state.Key, msg)].IsZero() {
		t.Fatal("leaked state")
	}
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.receive(ctx, "session", msg)
	r.workers.Wait()
	if n.Load() != 1 {
		t.Fatal("duplicate on restart")
	}
}

func TestHandsFreeReplyLifetime(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"disconnect", "clear", "unpair", "stop", "expired", "write failure"} {
		t.Run(mode, func(t *testing.T) {
			r := shortcutFixture(t)
			r.answer = func(ctx context.Context, q Request) (string, error) {
				return "abc", r.StartPrivateReply(ctx, q)
			}
			r.receive(ctx, "session", chatMessage(t, "a", "hello"))
			r.workers.Wait()
			if r.quickReply == nil {
				t.Fatal("no passive reply")
			}
			want := 0
			switch mode {
			case "disconnect":
				r.reportConnection(reconnecting)
			case "expired":
				r.owner.deadline = time.Now().Add(-time.Second)
			case "write failure":
				want = 1
			default:
				if err := r.Control(ctx, mode, r.quickReply.id); err != nil {
					t.Fatal(err)
				}
			}
			count := 0
			for i := 0; i < 2; i++ {
				r.tick(ctx, "session", func(frame) error { count++; return errors.New("failed") })
			}
			if count != want || r.quickReply != nil {
				t.Fatal("late or repeated reply")
			}
		})
	}
}

func TestHandsFreeModeSeparation(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"chat", "owner", "no-files", "new-files", "unverified", "pilot"} {
		t.Run(mode, func(t *testing.T) {
			r := shortcutFixture(t)
			cfg := r.config
			switch mode {
			case "chat":
				cfg.ConfirmedChat = true
			case "owner":
				cfg.HandsFree = false
			case "no-files":
				cfg.HandsFreeShareID = ""
			case "new-files":
				cfg.HandsFreeShareID = "different"
			case "unverified":
				cfg.HandsFreeMac = false
			case "pilot":
				cfg.ConfirmedOwner = false
				cfg.FreshnessVerified = true
			}
			next := NewRuntime(t.TempDir(), cfg, nil)
			next.store = r.store
			if err := next.initialize(ctx); err != nil {
				t.Fatal(err)
			}
			if loadState(t, next.store).Binding != nil || next.HandsFreeFiles() != (mode == "new-files") || next.HandsFree() != (mode == "no-files" || mode == "new-files" || mode == "unverified") || next.HandsFreeMac() != (mode == "no-files" || mode == "new-files") || (mode == "pilot" && next.canPair()) {
				t.Fatal("mode inherited grant")
			}
		})
	}
}

func TestHandsFreeMacTimeFence(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []string{"undated", "before-pairing", "before-reconnect", "no-session-start", "stale", "future", "no-attestation", "expired-before-start", "fresh"} {
		t.Run(tc, func(t *testing.T) {
			r := shortcutFixture(t)
			msg := chatMessage(t, "mac", "open Calculator")
			now := time.Now()
			msg.Created = now.Unix()
			switch tc {
			case "undated":
				msg.Created = 0
			case "before-pairing":
				msg.Created = now.Add(-61 * time.Second).Unix()
			case "before-reconnect":
				r.reportConnection(reconnecting)
				r.reportConnection(connected)
			case "no-session-start":
				r.connectedAt = time.Time{}
			case "stale":
				msg.Created = now.Add(-ackBudget).Unix()
			case "future":
				msg.Created = now.Add(time.Minute).Unix()
			case "no-attestation":
				r.config.HandsFreeMac = false
			}
			var starts, dispatch int
			r.answer = func(ctx context.Context, q Request) (string, error) {
				dispatch++
				if tc == "expired-before-start" {
					r.store.mu.Lock()
					r.owner.shortcutSent = time.Now().Add(-ackBudget)
					r.store.mu.Unlock()
				}
				start := func() error { starts++; return nil }
				err := r.StartShortcut(ctx, q, start)
				if tc == "fresh" {
					return "started", err
				}
				if !errors.Is(err, ErrShortcutTime) || r.StartShortcut(ctx, q, start) == nil {
					t.Errorf("time fence: %v", err)
				}
				return "denied", nil
			}
			r.receive(ctx, "session", msg)
			r.workers.Wait()
			if tc == "before-pairing" || tc == "future" {
				if dispatch != 0 || starts != 0 {
					t.Fatal("invalid timestamp admitted")
				}
				return
			}
			if dispatch != 1 || (tc == "fresh" && starts != 1) || (tc != "fresh" && starts != 0) {
				t.Fatalf("dispatch=%d starts=%d", dispatch, starts)
			}
			r.tick(ctx, "session", func(frame) error { return nil })
			if tc == "undated" {
				state := loadState(t, r.store)
				if state.Receipts[messageReceipt(state.Key, msg)].Year() != 9999 {
					t.Fatal("missing durable receipt")
				}
				if err := r.initialize(ctx); err != nil {
					t.Fatal(err)
				}
				msg.Created = time.Now().Unix()
				r.receive(ctx, "session", msg)
				r.workers.Wait()
				if dispatch != 1 || starts != 0 {
					t.Fatal("retry became executable")
				}
			}
		})
	}
}

// Exercise local replay and identity checks, not provider authenticity.
func TestHandsFreeShortcutAcrossReconnectAndRevoke(t *testing.T) {
	ctx := context.Background()
	r := shortcutFixture(t)
	var starts int
	r.answer = func(ctx context.Context, req Request) (string, error) {
		return "fixture", r.StartShortcut(ctx, req, func() error { starts++; return nil })
	}
	send := func(session string, msg callback) {
		r.receive(ctx, session, msg)
		r.workers.Wait()
		r.tick(ctx, session, func(frame) error { return nil })
	}
	msg := chatMessage(t, "once", "uptime")
	msg.Created = time.Now().Add(-2 * time.Second).Unix()
	send("session", msg)
	if starts != 1 {
		t.Fatal("expected one simulated shortcut")
	}
	r.reportConnection(reconnecting)
	r.reportConnection(connected)
	// Simulate a second elapsed on the new connection, without sleeping.
	r.connectedAt = time.Now().Add(-time.Second)
	r.generation = "next"
	msg.RequestID = "retry"
	send("next", msg)
	msg.Created = time.Now().Unix()
	send("next", msg) // a new timestamp cannot make the same message new
	other := chatMessage(t, "other", "uptime")
	other.Created, other.From.User = time.Now().Unix(), "not-owner"
	send("next", other)
	if starts != 1 {
		t.Fatal("retried or misattributed shortcut")
	}
	fresh := chatMessage(t, "new", "uptime")
	fresh.Created = time.Now().Unix()
	send("next", fresh)
	if starts != 2 {
		t.Fatal("fresh fixture blocked after reconnect")
	}
	if err := r.Control(ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	fresh.MessageID, fresh.RequestID = "revoked", "req-revoked"
	send("next", fresh)
	if starts != 2 {
		t.Fatal("revoked pairing ran a shortcut")
	}
}

func TestHandsFreeUndatedPrivateReplyIsNotAMacGrant(t *testing.T) {
	ctx := context.Background()
	r := shortcutFixture(t)
	r.answer = func(ctx context.Context, q Request) (string, error) {
		if err := r.StartPrivateReply(ctx, q); err != nil {
			return "", err
		}
		if r.StartShortcut(ctx, q, func() error { t.Error("chat launched Mac action"); return nil }) == nil {
			t.Error("double grant")
		}
		return "hello", nil
	}
	r.receive(ctx, "session", chatMessage(t, "chat", "Hello Morph"))
	r.workers.Wait()
	if r.chat != nil || r.quickReply == nil {
		t.Fatal("chat required a prompt or failed")
	}
}

func TestHandsFreeLongPrivateReply(t *testing.T) {
	for _, mode := range []string{"chat", "release", "expired", "disconnect", "stop", "clear", "unpair"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				r := webFixture(t)
				r.config.PrivateReplyTimeout = func(string) time.Duration { return time.Hour } // clamped even if the caller is wrong
				start := time.Now()
				n := 0
				r.answer = func(ctx context.Context, q Request) (string, error) {
					n++
					if end, ok := ctx.Deadline(); !ok || end.Sub(start) != 905*time.Second {
						t.Error("task window not bounded")
					}
					if err := r.StartPrivateReply(ctx, q); err != nil {
						return "", err
					}
					select {
					case <-time.After(899 * time.Second):
					case <-ctx.Done():
						return "", ctx.Err()
					}
					if mode == "release" {
						if err := r.StartRelease(ctx, q, MorphRepository, false); err != nil {
							return "", err
						}
					}
					return "late answer", nil
				}
				msg := chatMessage(t, "late", "Can you check whether Morph has released anything new")
				r.receive(ctx, "session", msg)
				synctest.Wait()
				if r.owner == nil || len(r.active) != 1 {
					t.Fatal("not started")
				}
				time.Sleep(9 * time.Minute)
				r.work(ctx)
				r.receive(ctx, "session", msg)
				switch mode {
				case "disconnect":
					r.reportConnection(reconnecting)
				case "stop", "clear", "unpair":
					if err := r.Control(ctx, mode, r.owner.id); err != nil {
						t.Fatal(err)
					}
				}
				r.workers.Wait()
				if n != 1 {
					t.Fatal("duplicate or missing launch")
				}
				if mode == "expired" {
					time.Sleep(6 * time.Second)
				}
				writes := 0
				for i := 0; i < 2; i++ {
					r.tick(ctx, "session", func(f frame) error {
						writes++
						if f.Headers.RequestID != "req-late" || f.Command != respond || !strings.Contains(string(f.Body), `"finish":true`) || !strings.Contains(string(f.Body), "late answer") {
							t.Error("wrong callback")
						}
						return nil
					})
				}
				want := 0
				if mode == "chat" || mode == "release" {
					want = 1
				}
				if writes != want {
					t.Fatalf("%d writes want %d", writes, want)
				}
				s := loadState(t, r.store)
				if len(s.Deliveries) > 0 || len(s.Turns) > 0 || (s.Binding != nil && s.Binding.Eligible) || r.DelayedDeliveryAvailable() {
					t.Fatal("private reply became a proactive send or history")
				}
			})
		})
	}
}

func TestHandsFreeLongReplyNeverGrantsMac(t *testing.T) {
	r := shortcutFixture(t)
	r.config.PrivateReplyTimeout = func(string) time.Duration { return 900 * time.Second }
	msg := chatMessage(t, "mac-long", "open Calculator")
	msg.Created = time.Now().Unix()
	calls := 0
	r.answer = func(ctx context.Context, q Request) (string, error) {
		calls++
		err := r.StartShortcut(ctx, q, func() error { t.Error("long window authorized Mac"); return nil })
		if !errors.Is(err, ErrShortcutTime) {
			t.Error("long window carried action grant", err)
		}
		return "refused", nil
	}
	r.receive(context.Background(), "session", msg)
	r.workers.Wait()
	if calls != 1 {
		t.Fatal("not dispatched")
	}
}
