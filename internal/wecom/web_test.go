package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func webFixture(t *testing.T) *Runtime {
	t.Helper()
	ctx := context.Background()
	r := NewRuntime(t.TempDir(), Config{Bot: "fixture-bot", Secret: "placeholder", Enabled: true, ConfirmedOwner: true, HandsFree: true, WebShortcuts: true, OwnerAccess: func(*Runtime) *OwnerAccess { return &OwnerAccess{Peers: []string{}} }}, func(context.Context, Request) (string, error) { t.Error("unexpected launch"); return "", errScope })
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.generation, r.status = "session", connected
	code, err := r.BeginPairing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.receive(ctx, "session", chatMessage(t, "pair", "/pair "+code))
	v, err := r.View(ctx)
	if err != nil || v.Candidate == nil || !v.HandsFree || !v.WebShortcuts || v.HandsFreeMac || v.HandsFreeFiles || v.FreshnessVerified || v.DelayedDelivery {
		t.Fatal("wrong privileges", err)
	}
	if r.Confirm(ctx, *v.Candidate, true) == nil || r.ConfirmAccess(ctx, *v.Candidate, false, true) == nil || r.ConfirmAccess(ctx, *v.Candidate, true, true) != nil {
		t.Fatal("wrong consent accepted or valid consent refused")
	}
	return r
}

func chromePrompt(t *testing.T, r *Runtime, fail bool) string {
	t.Helper()
	ctx := context.Background()
	r.receive(ctx, "session", chatMessage(t, "q", "open morph releases"))
	if r.chat == nil || r.chat.notice == nil || len(r.active) != 0 {
		t.Fatal("Chrome without challenge")
	}
	var proof string
	r.tick(ctx, "session", func(f frame) error {
		var body struct{ Stream struct{ Content string } }
		if f.Headers.RequestID != "req-q" || json.Unmarshal(f.Body, &body) != nil || !strings.Contains(body.Stream.Content, MorphRepository+"/releases") {
			t.Fatal("wrong target")
		}
		_, proof, _ = strings.Cut(body.Stream.Content, "\n")
		if fail {
			return errors.New("wire failed")
		}
		return nil
	})
	if !strings.HasPrefix(proof, "/confirm ") || !strings.HasSuffix(proof, " open morph releases") {
		t.Fatal("no copyable proof")
	}
	return proof
}

func TestWebChromeGrant(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []string{"success", "wrong user", "substitution", "quote", "group", "replay ID", "same request", "wrong code", "disconnect", "expire", "expire at start", "clear", "unpair", "write failure", "old send", "new socket", "wrong bot", "org"} {
		t.Run(tc, func(t *testing.T) {
			r := webFixture(t)
			proof := chromePrompt(t, r, tc == "write failure")
			msg := chatMessage(t, "confirmed", proof)
			switch tc {
			case "wrong user":
				msg.From.User = "other"
			case "wrong bot":
				msg.Bot = "other"
			case "org":
				o := "other"
				msg.From.Organization = &o
			case "substitution":
				msg.Text.Content = strings.ReplaceAll(proof, "open morph releases", "open morph issues")
			case "quote":
				msg.Quote = []byte("{}")
			case "group":
				msg.ChatType = "group"
			case "replay ID":
				msg.MessageID = "q"
			case "same request":
				msg.RequestID = "req-q"
			case "wrong code":
				msg.Text.Content = "/confirm " + strings.Repeat("a", 22) + " open morph releases"
			case "disconnect":
				r.reportConnection(reconnecting)
				r.reportConnection(connected)
			case "expire":
				r.chat.issued = time.Now().Add(-chatWindow)
			case "clear", "unpair":
				if r.Control(ctx, tc, "") != nil {
					t.Fatal("control failed")
				}
			case "old send":
				msg.Created = time.Now().Add(-time.Hour).Unix()
			case "new socket":
				r.generation = "new"
			}
			launches, starts := 0, 0
			r.answer = func(ctx context.Context, q Request) (string, error) {
				launches++
				if len(q.History) != 0 || q.Text != "open morph releases" || q.Approval != "" {
					t.Error("unexpected context")
				}
				start := func(url string) error {
					if url != MorphRepository+"/releases" {
						t.Error("wrong destination")
					}
					starts++
					return nil
				}
				forged := q
				forged.Text = "open morph issues"
				if r.StartChrome(ctx, forged, start) == nil || r.StartAction(ctx, q, func() error { return nil }) == nil {
					t.Error("wrong grant")
				}
				if tc == "expire at start" {
					r.store.mu.Lock()
					r.owner.chromeIssued = time.Now().Add(-chatWindow)
					r.store.mu.Unlock()
				}
				err := r.StartChrome(ctx, q, start)
				if r.StartChrome(ctx, q, start) == nil || r.StartShortcut(ctx, q, func() error { return nil }) == nil {
					t.Error("reused grant")
				}
				return "sent", err
			}
			r.receive(ctx, r.generation, msg)
			r.workers.Wait()
			r.tick(ctx, r.generation, func(frame) error { return nil })
			if tc == "success" {
				r.receive(ctx, "session", chatMessage(t, "replay", proof))
				r.workers.Wait()
			}
			want, claimed := 0, 0
			if tc == "success" {
				want = 1
				claimed = 1
			}
			if tc == "expire at start" {
				claimed = 1
			}
			if starts != want || launches != claimed {
				t.Fatalf("starts %d, launches %d", starts, launches)
			}
			data, err := os.ReadFile(r.store.path)
			if err != nil || strings.Contains(string(data), strings.Fields(proof)[1]) || strings.Contains(string(data), "open morph") {
				t.Fatal("persisted a code or command")
			}
		})
	}
}

func TestWebModeSeparation(t *testing.T) {
	ctx := context.Background()
	r := webFixture(t)
	if err := r.initialize(ctx); err != nil || loadState(t, r.store).Binding == nil {
		t.Fatal("restart forgot pairing")
	}
	cfg := r.config
	cfg.WebShortcuts = false
	next := NewRuntime(t.TempDir(), cfg, nil)
	next.store = r.store
	if next.initialize(ctx) != nil || loadState(t, next.store).Binding != nil {
		t.Fatal("web pairing survived downgrade")
	}
	if next.store.bind(ctx, candidate{Bot: "fixture-bot", User: "owner"}, time.Now()) != nil || r.initialize(ctx) != nil || loadState(t, r.store).Binding != nil {
		t.Fatal("chat pairing survived upgrade")
	}
	cfg.WebShortcuts = true
	cfg.ConfirmedChat = true
	if NewRuntime(t.TempDir(), cfg, nil).WebShortcuts() {
		t.Fatal("chat gained web access")
	}
}

func TestWebChatStillDirect(t *testing.T) {
	ctx := context.Background()
	r := webFixture(t)
	n := 0
	r.answer = func(ctx context.Context, q Request) (string, error) {
		n++
		if r.StartChrome(ctx, q, func(string) error { t.Error("unconfirmed Chrome"); return nil }) == nil {
			t.Error("web leak")
		}
		return "text", r.StartPrivateReply(ctx, q)
	}
	for _, id := range []string{"hello", "morph release"} {
		r.receive(ctx, "session", chatMessage(t, strings.ReplaceAll(id, " ", "-"), id))
		r.workers.Wait()
		if r.quickReply == nil || r.chat != nil {
			t.Fatal("unexpected prompt")
		}
		r.tick(ctx, "session", func(frame) error { return nil })
	}
	if n != 2 {
		t.Fatal(n)
	}
}
