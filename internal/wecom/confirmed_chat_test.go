package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func undated(id, text string) frame {
	return command(messageCallback, "req-"+id, map[string]any{
		"aibotid": "fixture-bot", "chattype": "single", "from": map[string]string{"userid": "owner"},
		"msgid": id, "msgtype": "text", "text": map[string]string{"content": text},
	})
}

func chatMessage(t *testing.T, id, text string) callback {
	t.Helper()
	c, err := privateCallback(undated(id, text), "fixture-bot")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func chatCode(t *testing.T, f frame) string {
	t.Helper()
	var body struct {
		Stream struct {
			Content string
			Finish  bool
		}
	}
	if f.Command != respond || json.Unmarshal(f.Body, &body) != nil || !body.Stream.Finish {
		t.Fatal("not a passive prompt")
	}
	_, code, ok := strings.Cut(body.Stream.Content, "\n/confirm ")
	if !ok || len(code) != 22 {
		t.Fatal("missing one-time code")
	}
	return code
}

func chatRuntime(t *testing.T) *Runtime {
	t.Helper()
	ctx := context.Background()
	r := NewRuntime(t.TempDir(), Config{Enabled: true, ConfirmedChat: true, Bot: "fixture-bot", Secret: "placeholder"}, func(context.Context, Request) (string, error) { return "", errScope })
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.store.bind(ctx, candidate{Bot: "fixture-bot", User: "owner"}, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	r.status, r.generation = connected, "session"
	return r
}

func promptChat(t *testing.T, r *Runtime, id, text string) string {
	t.Helper()
	ctx := context.Background()
	r.receive(ctx, "session", chatMessage(t, id, text))
	var code string
	r.tick(ctx, "session", func(f frame) error { code = chatCode(t, f); return nil })
	if code == "" {
		t.Fatal("no challenge")
	}
	return "/confirm " + code + " " + text
}

func TestConfirmedChatSocketPairConfirmAnswer(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 8*time.Second)
	defer stop()
	var starts atomic.Int32
	var r *Runtime
	r = NewRuntime(t.TempDir(), Config{Bot: "fixture-bot", Secret: "placeholder", Enabled: true, ConfirmedChat: true, FreshnessVerified: true, ProactiveLimit: 512, Heartbeat: true}, func(ctx context.Context, req Request) (string, error) {
		starts.Add(1)
		if req.Text != "Hi 你好" || req.Approval != "" || len(req.History) != 0 || r.CheckChat(ctx, req) != nil {
			t.Error("wrong model input")
		}
		if r.StartAction(ctx, req, func() error { t.Error("host action started"); return nil }) == nil {
			t.Error("host access granted")
		}
		return "Hello", nil
	})
	ws := &fakeSocket{in: make(chan []byte, 12), out: make(chan frame, 12), done: make(chan struct{})}
	r.dial = func(context.Context) (socket, error) { return ws, nil }
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	defer func() {
		stop()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	ackFrame(t, ws, takeFrame(t, ctx, ws))
	var code string
	eventually(t, func() bool { code, _ = r.BeginPairing(ctx); return code != "" })
	pair := undated("pair", "/pair "+code)
	pushFrame(t, ws, pair)
	var owner Candidate
	eventually(t, func() bool {
		v, _ := r.View(ctx)
		if v.Candidate == nil {
			return false
		}
		owner = *v.Candidate
		return true
	})
	wrong := owner
	wrong.Bot = "other"
	if r.Confirm(ctx, wrong, false) == nil || r.Confirm(ctx, owner, false) != nil || r.Confirm(ctx, owner, false) == nil {
		t.Fatal("candidate substitution or replay")
	}
	v, err := r.View(ctx)
	if err != nil || !v.ConfirmedChat || v.FreshnessVerified || v.Connection != "ready" || v.JobTarget != "" || r.DelayedDeliveryAvailable() || len(r.Owners()) != 0 {
		t.Fatal("chat inherited pilot permissions")
	}
	pushFrame(t, ws, pair)
	pushFrame(t, ws, undated("q", "Hi 你好"))
	challenge := takeFrame(t, ctx, ws)
	token := chatCode(t, challenge)
	if challenge.Headers.RequestID != "req-q" || starts.Load() != 0 {
		t.Fatal("premature inference")
	}
	raw, err := os.ReadFile(r.store.path)
	if err != nil || strings.Contains(string(raw), token) || strings.Contains(string(raw), code) || strings.Contains(string(raw), "Hi 你好") {
		t.Fatal("unconfirmed input or code persisted")
	}
	ackFrame(t, ws, challenge)
	confirmation := undated("ok", "/confirm "+token+" Hi 你好")
	pushFrame(t, ws, confirmation)
	pushFrame(t, ws, confirmation)
	answer := takeFrame(t, ctx, ws)
	if answer.Command != respond || answer.Headers.RequestID != "req-ok" || !strings.Contains(string(answer.Body), "Hello") {
		t.Fatal("wrong response route")
	}
	ackFrame(t, ws, answer)
	eventually(t, func() bool { return len(loadState(t, r.store).Turns) == 2 })
	s := loadState(t, r.store)
	if s.Binding.Eligible || starts.Load() != 1 || len(s.Tasks) != 1 || s.Turns[0].Text != "Hi 你好" || s.Turns[1].Text != "Hello" {
		t.Fatal("unexpected authorization, replay or history")
	}
}

func TestConfirmedChatRejectsSubstitutionAndReplays(t *testing.T) {
	ctx := context.Background()
	r := chatRuntime(t)
	input := "A delayed request"
	proof := promptChat(t, r, "q", input)
	original := r.chat
	r.receive(ctx, "session", chatMessage(t, "q", input))
	r.tick(ctx, "session", func(frame) error { t.Fatal("duplicate prompt"); return nil })
	if original != r.chat {
		t.Fatal("repeat invalidated an outstanding challenge")
	}
	org := "other"
	for name, change := range map[string]func(*callback){
		"other user":         func(c *callback) { c.From.User = "other" },
		"other bot":          func(c *callback) { c.Bot = "other" },
		"other organization": func(c *callback) { c.From.Organization = &org },
		"quoted":             func(c *callback) { c.Quote = json.RawMessage(`{}`) },
		"voice":              func(c *callback) { c.Type = "voice" },
		"stale":              func(c *callback) { c.Created = time.Now().Add(-time.Hour).Unix() },
		"future":             func(c *callback) { c.Created = time.Now().Add(time.Hour).Unix() },
		"changed text":       func(c *callback) { c.Text.Content += "!" },
		"wrong token":        func(c *callback) { c.Text.Content = "/confirm " + randomToken() + " " + input },
		"same request":       func(c *callback) { c.RequestID = "req-q" },
		"same message":       func(c *callback) { c.MessageID = "q" },
		"control":            func(c *callback) { c.Text.Content = "/clear" },
		"approval":           func(c *callback) { c.Text.Content = "/approve other" },
	} {
		t.Run(name, func(t *testing.T) {
			c := chatMessage(t, "bad", proof)
			change(&c)
			r.receive(ctx, "session", c)
			state := loadState(t, r.store)
			if r.chat != original || len(state.Receipts) != 1 || len(state.Tasks) != 0 || len(state.Turns) != 0 || len(state.Deliveries) != 0 {
				t.Fatal("invalid confirmation altered state")
			}
		})
	}
	r.receive(ctx, "other-session", chatMessage(t, "wrong-generation", proof))
	if len(loadState(t, r.store).Tasks) != 0 {
		t.Fatal("cross-session confirmation")
	}
	r.chat.issued = time.Now().Add(-2 * time.Second)
	replacement := promptChat(t, r, "q2", input)
	if proof == replacement {
		t.Fatal("challenge reused")
	}
	r.receive(ctx, "session", chatMessage(t, "stale", proof))
	if len(loadState(t, r.store).Tasks) != 0 {
		t.Fatal("obsolete challenge accepted")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		c := chatMessage(t, randomToken(), replacement)
		wg.Add(1)
		go func() { defer wg.Done(); r.receive(ctx, "session", c) }()
	}
	wg.Wait()
	r.workers.Wait()
	s := loadState(t, r.store)
	if r.chat != nil || len(s.Receipts) != 3 || len(s.Tasks) != 1 || len(s.Turns) != 1 {
		t.Fatal("confirmation was not single-use")
	}
}

func TestConfirmedChatRevocationAndRecovery(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"expired", "clear", "unpair", "disable", "restart", "epoch", "credential", "mode"} {
		t.Run(name, func(t *testing.T) {
			r := chatRuntime(t)
			proof := promptChat(t, r, "q", "old")
			var err error
			switch name {
			case "expired":
				r.chat.issued = time.Now().Add(-chatWindow)
			case "clear", "unpair":
				err = r.Control(ctx, name, "")
			case "disable":
				err = r.Disable(ctx, false)
			case "epoch":
				err = r.store.update(ctx, func(s *installationState) error { s.Epoch = randomToken(); return nil }, nil)
			case "restart", "credential", "mode":
				config := r.config
				if name == "credential" {
					config.Secret = "replacement"
				}
				if name == "mode" {
					config.ConfirmedChat = false
					config.FreshnessVerified = true
				}
				r = NewRuntime(filepath.Dir(r.store.path), config, r.answer)
				err = r.initialize(ctx)
				r.status = connected
				if name == "restart" && loadState(t, r.store).Binding == nil {
					t.Fatal("lost binding")
				}
				if name != "restart" && loadState(t, r.store).Binding != nil {
					t.Fatal("inherited binding")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			r.receive(ctx, "session", chatMessage(t, "ok", proof))
			r.receive(ctx, "session", chatMessage(t, "q", "old"))
			r.tick(ctx, "session", func(frame) error { t.Fatal("replay generated prompt"); return nil })
			state := loadState(t, r.store)
			if len(state.Tasks) != 0 || len(state.Receipts) != 1 || len(state.Turns) != 0 {
				t.Fatal("accepted revoked proof")
			}
		})
	}
}

func TestConfirmedChatFailureIsClosed(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"claim", "wire", "commit"} {
		t.Run(name, func(t *testing.T) {
			r := chatRuntime(t)
			fail := func(string, installationState) error { return errState }
			if name == "claim" {
				r.store.save = fail
			}
			r.receive(ctx, "session", chatMessage(t, "intent", "private"))
			var code string
			r.tick(ctx, "session", func(f frame) error {
				code = chatCode(t, f)
				if name == "wire" {
					return errNotWritten
				}
				return nil
			})
			if name == "claim" && code != "" {
				t.Fatal("wire attempt before durable receipt")
			}
			if name != "claim" && code == "" {
				t.Fatal("no prompt")
			}
			if name == "commit" {
				r.store.save = fail
			}
			r.receive(ctx, "session", chatMessage(t, "proof", "/confirm "+code+" private"))
			s := loadState(t, newStore(filepath.Dir(r.store.path)))
			if len(s.Tasks) != 0 || len(s.Turns) != 0 {
				t.Fatal("uncommitted confirmation admitted")
			}
		})
	}
}

func TestConfirmedChatNoImplicitFallback(t *testing.T) {
	ctx := context.Background()
	for _, verified := range []bool{false, true} {
		r := chatRuntime(t)
		config := r.config
		config.ConfirmedChat = false
		config.FreshnessVerified = verified
		other := NewRuntime(t.TempDir(), config, r.answer)
		if err := other.initialize(ctx); err != nil {
			t.Fatal(err)
		}
		other.status, other.generation = connected, "session"
		if _, err := other.BeginPairing(ctx); (err == nil) != verified {
			t.Fatal("default pairing gate changed")
		}
		if err := other.store.bind(ctx, candidate{Bot: "fixture-bot", User: "owner"}, time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		other.receive(ctx, "session", chatMessage(t, "test", "undated"))
		if other.chat != nil || len(loadState(t, other.store).Tasks) != 0 {
			t.Fatal("silent downgrade to chat")
		}
	}
	for _, invalid := range []any{0, -1, "yesterday"} {
		f := undated("q", "hi")
		var body map[string]any
		if err := json.Unmarshal(f.Body, &body); err != nil {
			t.Fatal(err)
		}
		body["create_time"] = invalid
		f.Body, _ = json.Marshal(body)
		if _, err := privateCallback(f, "fixture-bot"); err == nil {
			t.Fatal("invalid timestamp treated as absent")
		}
	}
}

func TestConfirmedChatReplayAfterReceiptExpiryAndRePair(t *testing.T) {
	ctx := context.Background()
	r := chatRuntime(t)
	old := promptChat(t, r, "q", "hello")
	r.receive(ctx, "session", chatMessage(t, "first", old))
	r.workers.Wait()
	if len(loadState(t, r.store).Tasks) != 1 {
		t.Fatal("no confirmed task")
	}
	if err := r.Control(ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	if err := r.store.bind(ctx, candidate{Bot: "fixture-bot", User: "owner"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	r = NewRuntime(filepath.Dir(r.store.path), r.config, r.answer)
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.status = connected
	r.receive(ctx, "session", chatMessage(t, "q", "hello"))
	r.receive(ctx, "session", chatMessage(t, "first", old))
	if r.chat != nil || len(loadState(t, r.store).Tasks) != 0 {
		t.Fatal("receipt lost on re-pair or restart")
	}
	if err := r.store.update(ctx, func(state *installationState) error {
		for id := range state.Receipts {
			state.Receipts[id] = time.Now().Add(-time.Hour)
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	fresh := promptChat(t, r, "q", "hello")
	r.receive(ctx, "session", chatMessage(t, "first", old))
	if fresh == old || len(loadState(t, r.store).Tasks) != 0 {
		t.Fatal("old transcript triggered work after receipt expiry")
	}
	r.receive(ctx, "session", chatMessage(t, "second", fresh))
	r.workers.Wait()
	if len(loadState(t, r.store).Tasks) != 1 {
		t.Fatal("fresh proof failed")
	}
}

func TestConfirmedChatBusyDisconnectAndNoRecovery(t *testing.T) {
	ctx := context.Background()
	r := chatRuntime(t)
	started := make(chan Request, 1)
	r.answer = func(ctx context.Context, req Request) (string, error) {
		started <- req
		<-ctx.Done()
		return "", ctx.Err()
	}
	proof := promptChat(t, r, "q", "hello")
	r.receive(ctx, "session", chatMessage(t, "proof", proof))
	var req Request
	select {
	case req = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first question did not start")
	}
	r.receive(ctx, "session", chatMessage(t, "other", "second question"))
	if r.chat != nil || len(loadState(t, r.store).Receipts) != 2 {
		t.Fatal("queued a second turn behind a busy model")
	}
	r.reportConnection(reconnecting)
	if r.CheckChat(ctx, req) == nil {
		t.Fatal("disconnected inference allowed")
	}
	r.reportConnection(connected)
	r.tick(ctx, "replacement", func(frame) error { t.Fatal("stale wire write"); return nil })
	if r.CheckChat(ctx, req) == nil {
		t.Fatal("previous session authorized")
	}
	r.workers.Wait()
	s := loadState(t, r.store)
	if len(s.Tasks) != 1 || s.Tasks[req.ID].State != "failed" || len(s.Deliveries) != 0 {
		t.Fatal("canceled chat did not retire")
	}
}

func TestConfirmedChatNeverRunsPersistedQueue(t *testing.T) {
	ctx := context.Background()
	r := chatRuntime(t)
	var starts atomic.Int32
	r.answer = func(context.Context, Request) (string, error) { starts.Add(1); return "", errScope }
	if err := r.store.update(ctx, func(s *installationState) error {
		scope := authorization{Binding: s.Binding.Handle, Epoch: s.Epoch}
		for _, status := range []string{"pending", "running"} {
			s.Tasks[status] = task{ID: status, Scope: scope, Generation: "old", State: status, Created: time.Now(), Text: "old"}
			s.addTurn(Turn{ID: status, Text: "old", Role: "user", At: time.Now()})
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	r.work(ctx)
	r.workers.Wait()
	if starts.Load() != 0 {
		t.Fatal("old generation started")
	}
	r = NewRuntime(filepath.Dir(r.store.path), r.config, r.answer)
	if err := r.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	r.work(ctx)
	r.workers.Wait()
	s := loadState(t, r.store)
	if starts.Load() != 0 || len(s.Tasks) != 0 || len(s.Turns) != 0 || s.Binding == nil {
		t.Fatal("revived unfinished chat after restart")
	}
}

func TestConfirmedChatFullStoreRollsBackReceipt(t *testing.T) {
	ctx := context.Background()
	r := chatRuntime(t)
	proof := promptChat(t, r, "q", "hello")
	if err := r.store.update(ctx, func(s *installationState) error {
		for i := 0; i < 1024; i++ {
			id := strconv.Itoa(i)
			s.Tasks[id] = task{ID: id, State: "completed", Created: time.Now()}
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	r.receive(ctx, "session", chatMessage(t, "proof", proof))
	s := loadState(t, r.store)
	if r.chat != nil || len(s.Receipts) != 1 || len(s.Tasks) != 1024 || len(s.Turns) != 0 {
		t.Fatal("non-atomic capacity failure")
	}
}

func TestConfirmedChatFirstPromptSurvivesBurst(t *testing.T) {
	ctx := context.Background()
	r := chatRuntime(t)
	r.receive(ctx, "session", chatMessage(t, "first", "question"))
	r.receive(ctx, "session", chatMessage(t, "second", "different"))
	var got frame
	r.tick(ctx, "session", func(f frame) error { got = f; return nil })
	if got.Headers.RequestID != "req-first" {
		t.Fatal("lost first prompt")
	}
	r.receive(ctx, "session", chatMessage(t, "third", "different"))
	if r.chat == nil || r.chat.request != "req-first" {
		t.Fatal("prompt immediately replaced")
	}
}
