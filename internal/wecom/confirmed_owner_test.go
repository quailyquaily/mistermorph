package wecom

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/bus"
)

func ownerFixture(t *testing.T, limit int) *Runtime {
	t.Helper()
	ctx := context.Background()
	r := NewRuntime(t.TempDir(), Config{
		Enabled: true, ConfirmedOwner: true, FreshnessVerified: true, ProactiveLimit: limit, Heartbeat: true, Bot: "fixture-bot", Secret: "placeholder",
		OwnerAccess: func(*Runtime) *OwnerAccess { return &OwnerAccess{Peers: []string{}} },
	}, func(context.Context, Request) (string, error) { t.Error("unexpected launch"); return "", errScope })
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.status, r.generation = connected, "session"
	code, err := r.BeginPairing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.receive(ctx, "session", chatMessage(t, "pair", "/pair "+code))
	v, err := r.View(ctx)
	if err != nil || v.Candidate == nil || v.Candidate.User != "owner" || v.ConfirmedChat || !v.ConfirmedOwner || v.FreshnessVerified || v.Bound {
		t.Fatal("bad candidate", err)
	}
	if r.Confirm(ctx, *v.Candidate, true) == nil {
		t.Fatal("hands-free consent applied to a different mode")
	}
	if err := r.Confirm(ctx, *v.Candidate, false); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestOwnerPairingRequiresKnownAccess(t *testing.T) {
	ctx := context.Background()
	known := false
	r := NewRuntime(t.TempDir(), Config{
		Enabled: true, ConfirmedOwner: true, Bot: "fixture-bot", Secret: "placeholder",
		OwnerAccess: func(*Runtime) *OwnerAccess {
			if !known {
				return nil
			}
			return &OwnerAccess{Peers: []string{}}
		},
	}, nil)
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.status, r.generation = connected, "session"
	if code, err := r.BeginPairing(ctx); err == nil || code != "" {
		t.Fatal("created code without known grants")
	}
	known = true
	code, err := r.BeginPairing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.receive(ctx, "session", chatMessage(t, "pair", "/pair "+code))
	known = false
	view, err := r.View(ctx)
	if err != nil || view.Candidate == nil || view.OwnerAccess != nil {
		t.Fatal("expected candidate with unknown access", err)
	}
	if r.Confirm(ctx, *view.Candidate, false) == nil || loadState(t, r.store).Binding != nil {
		t.Fatal("confirmed owner without known grants")
	}
}

func TestOwnerProofRequiredAndBound(t *testing.T) {
	ctx := context.Background()
	r := ownerFixture(t, 0)
	var starts atomic.Int32
	r.answer = func(ctx context.Context, req Request) (string, error) {
		if req.Text != "read notes" || len(req.History) != 0 || req.Approval != "" {
			t.Error("unexpected engine input")
		}
		for _, change := range []func(*Request){func(q *Request) { q.Text += " more" }, func(q *Request) { q.ID += "X" }, func(q *Request) { q.Conversation += "X" }, func(q *Request) { q.Approval = "X" }} {
			bad := req
			change(&bad)
			if r.StartAction(ctx, bad, nil) == nil {
				t.Error("mismatched request granted")
			}
		}
		if r.CheckChat(ctx, req) == nil || r.StartAction(ctx, req, func() error { starts.Add(1); return nil }) != nil {
			t.Error("owner gate")
		}
		if _, err := r.Approvals(req).Create(ctx, ownerRecord()); err == nil {
			t.Error("command allowed without delivery")
		}
		return "notes read", nil
	}
	proof := promptChat(t, r, "q", "read notes")
	if r.chat == nil || r.chat.notice != nil || r.DelayedDeliveryAvailable() {
		t.Fatal("wrong challenge or delivery gate")
	}
	for i, change := range []func(*callback){
		func(c *callback) { c.Text.Content += " now" }, func(c *callback) { c.From.User = "other" }, func(c *callback) { c.Bot = "other" },
		func(c *callback) { org := "other"; c.From.Organization = &org }, func(c *callback) { c.RequestID = "req-q" }, func(c *callback) { c.MessageID = "q" }, func(c *callback) { c.Quote = []byte(`{}`) },
		func(c *callback) { c.Created = time.Now().Add(-time.Hour).Unix() }, func(c *callback) { c.Text.Content = "/approve x" }, func(c *callback) { c.Text.Content = "/clear" },
	} {
		bad := chatMessage(t, "bad"+strconv.Itoa(i), proof)
		change(&bad)
		r.receive(ctx, "session", bad)
	}
	r.work(ctx)
	r.workers.Wait()
	s := loadState(t, r.store)
	if len(s.Tasks) != 0 || len(s.Turns) != 0 || len(s.Receipts) != 1 || s.Binding.Eligible || starts.Load() != 0 {
		t.Fatal("unconfirmed work")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		msg := chatMessage(t, "ok"+strconv.Itoa(i), proof)
		wg.Add(1)
		go func() { defer wg.Done(); r.receive(ctx, "session", msg) }()
	}
	wg.Wait()
	r.workers.Wait()
	s = loadState(t, r.store)
	if starts.Load() != 1 || len(s.Tasks) != 1 || len(s.Turns) != 1 || len(s.Receipts) != 2 || s.Binding.Eligible {
		t.Fatal("duplicate or missing owner request")
	}
	var reply frame
	r.tick(ctx, "session", func(f frame) error { reply = f; return nil })
	if reply.Command != respond || !strings.HasPrefix(reply.Headers.RequestID, "req-ok") || !strings.Contains(string(reply.Body), "notes read") {
		t.Fatal("not a passive owner reply")
	}
}

func ownerRecord() guard.ApprovalRecord {
	return guard.ApprovalRecord{ActionHash: "fixture", ToolName: "bash", ActionSummaryRedacted: "review the fixture", Status: guard.ApprovalPending, ExpiresAt: time.Now().Add(5 * time.Minute), ResumeState: []byte("fixture")}
}

func TestOwnerCommandRequiresSeparateConsoleGrant(t *testing.T) {
	for _, tc := range []string{"approve", "deny", "disconnect", "restart", "unpair", "clear", "stop", "before-resume", "expired"} {
		t.Run(tc, func(t *testing.T) {
			ctx := context.Background()
			r := ownerFixture(t, 512)
			var req Request
			var id string
			var starts atomic.Int32
			r.answer = func(ctx context.Context, q Request) (string, error) {
				if q.Approval == "" {
					req = q
					var err error
					id, err = r.Approvals(q).Create(ctx, ownerRecord())
					if err != nil {
						t.Error(err)
					}
					return "", nil
				}
				if q.Approval != id || q.Text != req.Text || q.ID != req.ID || len(q.History) != 0 {
					t.Error("invalid resume")
				}
				preview := ownerRecord().ActionSummaryRedacted
				start := func() error { starts.Add(1); return nil }
				if r.StartCommand(ctx, q, preview, start) == nil {
					t.Error("unconsumed approval")
				}
				if _, err := r.Approvals(q).ConsumeApproved(ctx, id); err != nil {
					t.Error(err)
					return "", err
				}
				if _, err := r.Approvals(q).ConsumeApproved(ctx, id); err == nil {
					t.Error("approval replay")
				}
				if r.StartCommand(ctx, q, preview+" altered", start) == nil {
					t.Error("altered command")
				}
				if err := r.StartCommand(ctx, q, preview, start); err != nil {
					t.Error(err)
				}
				if r.StartCommand(ctx, q, preview, start) == nil {
					t.Error("reused command")
				}
				return "done", nil
			}
			proof := promptChat(t, r, "q", "check workspace")
			r.receive(ctx, "session", chatMessage(t, "proof", proof))
			r.workers.Wait()
			s := loadState(t, r.store)
			if id == "" || !s.Binding.Eligible || s.Tasks[req.ID].State != "approval_wait" || strings.Contains(s.Deliveries[req.ID+":approval"].Content, "/approve") {
				t.Fatal("missing owner approval")
			}
			if len(r.Owners()) != 0 || r.Direct(ctx, "x", "wecom:"+s.Binding.Handle, "not allowed") == nil {
				t.Fatal("unrelated authorization")
			}
			r.receive(ctx, "session", chatMessage(t, "try", "/approve "+id))
			r.receive(ctx, "session", chatMessage(t, "again", "second request"))
			r.work(ctx)
			r.workers.Wait()
			if r.chat != nil || starts.Load() != 0 || loadState(t, r.store).Tasks[req.ID].State != "approval_wait" {
				t.Fatal("approval bypassed")
			}
			switch tc {
			case "unpair", "clear", "stop":
				if err := r.Control(ctx, tc, req.ID); err != nil {
					t.Fatal(err)
				}
			case "deny":
				if err := r.Decide(ctx, id, false, "console:owner"); err != nil {
					t.Fatal(err)
				}
			case "disconnect":
				r.reportConnection(reconnecting)
				r.reportConnection(connected)
				r.tick(ctx, "new", func(frame) error { return nil })
			case "expired":
				r.owner.deadline = time.Now().Add(-time.Second)
			default:
				if err := r.Decide(ctx, id, true, "console:owner"); err != nil {
					t.Fatal(err)
				}
				if tc == "before-resume" {
					r.reportConnection(reconnecting)
				}
				if tc == "restart" {
					r = NewRuntime(filepath.Dir(r.store.path), r.config, r.answer)
					if err := r.initialize(ctx); err != nil {
						t.Fatal(err)
					}
					r.status, r.generation = connected, "new"
				}
			}
			if r.Decide(ctx, id, true, "console:owner") == nil {
				t.Fatal("stale approval")
			}
			r.work(ctx)
			r.workers.Wait()
			r.work(ctx)
			r.workers.Wait()
			if tc == "approve" {
				if starts.Load() != 1 {
					t.Fatal("approved command start count", starts.Load())
				}
				var out frame
				r.tick(ctx, "session", func(f frame) error { out = f; return nil })
				if out.Command != send || !strings.Contains(string(out.Body), `"chatid":"owner"`) {
					t.Fatal("wrong delayed recipient")
				}
			} else if starts.Load() != 0 {
				t.Fatal("unexpected resume")
			}
		})
	}
}

func TestOwnerProofNeverSurvivesModeChanges(t *testing.T) {
	ctx := context.Background()
	r := ownerFixture(t, 512)
	proof := promptChat(t, r, "q", "test")
	r.reportConnection(reconnecting)
	r.reportConnection(connected)
	r.receive(ctx, "new", chatMessage(t, "x", proof))
	r.workers.Wait()
	if len(loadState(t, r.store).Tasks) != 0 {
		t.Fatal("stale generation")
	}
	cfg := r.config
	cfg.ConfirmedChat = true
	cfg.FreshnessVerified = true
	next := NewRuntime(filepath.Dir(r.store.path), cfg, r.answer)
	if err := next.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	s := loadState(t, next.store)
	if s.Binding != nil || next.ConfirmedOwner() || next.DelayedDeliveryAvailable() || !next.ConfirmedChat() || len(s.Receipts) != 1 {
		t.Fatal("chat precedence, downgrade or receipts")
	}
	cfg.ConfirmedChat = false
	cfg.ConfirmedOwner = false
	next = NewRuntime(filepath.Dir(r.store.path), cfg, r.answer)
	if err := next.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if len(loadState(t, next.store).Receipts) != 1 {
		t.Fatal("lost receipts")
	}
}

func TestOwnerDoesNotRunWithoutLiveProof(t *testing.T) {
	for _, tc := range []string{"expired", "write-failed", "canceled-after-commit", "pending", "disconnect"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := ownerFixture(t, 512)
			proof := promptChat(t, r, "q", "task")
			var started atomic.Int32
			live := make(chan Request, 1)
			r.answer = func(ctx context.Context, req Request) (string, error) {
				started.Add(1)
				live <- req
				<-ctx.Done()
				return "", ctx.Err()
			}
			switch tc {
			case "expired":
				r.chat.issued = time.Now().Add(-time.Minute)
			case "pending":
				if err := r.store.update(ctx, func(s *installationState) error {
					scope := authorization{Binding: s.Binding.Handle, Epoch: s.Epoch}
					_, err := s.enqueueText(scope, "req", "session", "injected", time.Now())
					return err
				}, nil); err != nil {
					t.Fatal(err)
				}
				r.work(ctx)
				if len(r.active) > 0 {
					t.Fatal("started from queue")
				}
				return
			case "write-failed":
				r.store.save = func(string, installationState) error { return errors.New("fixture") }
			case "canceled-after-commit":
				save := r.store.save
				r.store.save = func(path string, s installationState) error { err := save(path, s); cancel(); return err }
			}
			r.receive(ctx, "session", chatMessage(t, "ok", proof))
			if tc == "disconnect" {
				select {
				case req := <-live:
					r.reportConnection(displaced)
					if r.StartAction(context.Background(), req, nil) == nil {
						t.Fatal("live after disconnect")
					}
				case <-time.After(2 * time.Second):
					t.Fatal("no launch")
				}
			} else {
				cancel()
			}
			r.workers.Wait()
			s := loadState(t, newStore(filepath.Dir(r.store.path)))
			if tc != "disconnect" && started.Load() != 0 {
				t.Fatal("unexpected work")
			}
			for _, task := range s.Tasks {
				if task.State == "running" {
					t.Fatal("stranded running claim")
				}
			}
		})
	}
}

func TestOwnerPeerRequiresExactAddressAndRevokesDispatch(t *testing.T) {
	ctx := context.Background()
	r := ownerFixture(t, 512)
	node, err := agentlink.NewNode(agentlink.Options{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	const peer = "inst_1234567890abcdef1234567890abcdef"
	r.SetPeerOptions(PeerOptions{Node: node, Allowed: map[string]string{"Sam": peer}})
	if _, err := r.PeerQuestion(Request{Text: "do not send to Sam"}, "Sam", "x"); err == nil {
		t.Fatal("incidental mention")
	}
	r.answer = func(ctx context.Context, q Request) (string, error) {
		text, err := r.PeerQuestion(q, "Sam", "model text")
		if err != nil || text != "review this" {
			t.Error("question not bound")
		}
		bad := q
		bad.Text = "@Sam other"
		if r.Consult(ctx, bad, "Sam", "other", "") == nil || r.Consult(ctx, q, "Sam", "other", "") == nil || r.Consult(ctx, q, "unknown", text, "") == nil {
			t.Error("unconfirmed peer text")
		}
		if err := r.Consult(ctx, q, "Sam", text, "local"); err != nil {
			t.Error(err)
		}
		return "", nil
	}
	proof := promptChat(t, r, "q", "@Sam review this")
	r.receive(ctx, "session", chatMessage(t, "ok", proof))
	r.workers.Wait()
	s := loadState(t, r.store)
	if len(s.Asks) != 1 {
		t.Fatal("missing peer question")
	}
	for id, ask := range s.Asks {
		msg := agentlink.Message{From: node.InstanceID(), To: peer, MessageID: id, Envelope: bus.MessageEnvelope{MessageID: id, Text: "review this", SessionID: ask.Session}}
		if !r.dispatchPeer(msg, func() bool { return true }) {
			t.Fatal("live dispatch refused")
		}
		r.reportConnection(reconnecting)
		if r.dispatchPeer(msg, func() bool { t.Error("dispatched after disconnect"); return true }) {
			t.Fatal("stale dispatch")
		}
	}
}
