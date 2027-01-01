package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// pairCode reads the one-time code out of the fixed passive reply and checks
// the frame: a finished stream reply, never a proactive send.
func pairCode(t *testing.T, f frame, request string) string {
	t.Helper()
	var body struct {
		Type   string `json:"msgtype"`
		Stream struct {
			Content string
			Finish  bool
		}
	}
	if f.Command != respond || f.Headers.RequestID != request || json.Unmarshal(f.Body, &body) != nil ||
		body.Type != "stream" || !body.Stream.Finish {
		t.Fatalf("not a finished passive reply to %s: %+v", request, f)
	}
	line, _, _ := strings.Cut(body.Stream.Content, "\n")
	shown, ok := strings.CutPrefix(line, "Pairing code: ")
	code := normalizeCode(shown)
	if !ok || len(code) != pairCodeSize || strings.Count(string(f.Body), shown) != 1 || strings.Contains(string(f.Body), code) {
		t.Fatalf("pairing reply does not carry one code once: %q", body.Stream.Content)
	}
	return shown
}

// pairOverSocket sends /pair as the frame's sender, reads the code from the
// chat and enters it in the Console. It returns the candidate still to confirm.
func pairOverSocket(t *testing.T, ctx context.Context, r *Runtime, ws *fakeSocket, pair frame) (Candidate, string) {
	t.Helper()
	pushFrame(t, ws, pair)
	reply := takeFrame(t, ctx, ws)
	code := pairCode(t, reply, pair.Headers.RequestID)
	ackFrame(t, ws, reply)
	if view, err := r.View(ctx); err != nil || view.Candidate != nil || view.Connection != "unpaired" || view.Bound {
		t.Fatalf("a candidate before the Console saw the code: %+v", view)
	}
	var owner Candidate
	// The write lands on the socket just before the challenge is marked sent.
	eventually(t, func() bool {
		c, err := r.ValidatePairing(ctx, code)
		owner = c
		return err == nil
	})
	view, err := r.View(ctx)
	if err != nil || view.Candidate == nil || *view.Candidate != owner || view.Connection != "awaiting_confirmation" || view.Bound {
		t.Fatalf("validated candidate not shown: %+v", view)
	}
	return owner, code
}

func noFrame(t *testing.T, ws *fakeSocket) {
	t.Helper()
	select {
	case f := <-ws.out:
		t.Fatalf("unexpected socket write: %+v", f)
	case <-time.After(600 * time.Millisecond): // Three work ticks.
	}
}

func TestPairingTwoSendersReplayAndReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var starts atomic.Int32
	r := NewRuntime(t.TempDir(), Config{Bot: "fixture-bot", Secret: "placeholder", Enabled: true, ProactiveLimit: 512}, func(context.Context, Request) (string, error) {
		starts.Add(1)
		return "answer", nil
	})
	sockets := make(chan *fakeSocket, 2)
	for range 2 {
		sockets <- &fakeSocket{in: make(chan []byte, 16), out: make(chan frame, 16), done: make(chan struct{})}
	}
	dialed := make(chan *fakeSocket, 2)
	r.transport = socketTransport(r, func(context.Context) (socket, error) {
		ws := <-sockets
		dialed <- ws
		return ws, nil
	})
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	connect := func() *fakeSocket {
		ws := <-dialed
		ackFrame(t, ws, takeFrame(t, ctx, ws))
		eventually(t, func() bool { v, _ := r.View(ctx); return v.Connection == "unpaired" })
		return ws
	}
	ws := connect()
	if _, err := r.ValidatePairing(ctx, "ABCD-EFGH"); err == nil {
		t.Fatal("a code was accepted with no pending request")
	}

	// Nothing but a standalone /pair gets an answer from an unbound bot.
	pushFrame(t, ws, syntheticText("req-hello", "hello", "hello", "alice", time.Now()))
	pushFrame(t, ws, syntheticText("req-old", "old", "/pair ABCD-EFGH", "alice", time.Now()))
	pushFrame(t, ws, syntheticText("req-late", "late", "/pair", "alice", time.Now().Add(-10*time.Minute)))
	noFrame(t, ws)

	pushFrame(t, ws, syntheticText("req-alice", "alice-1", "/pair", "alice", time.Now()))
	reply := takeFrame(t, ctx, ws)
	code := pairCode(t, reply, "req-alice")
	ackFrame(t, ws, reply)
	// A second sender and a repeat neither replace the pending code nor get one.
	pushFrame(t, ws, syntheticText("req-bob", "bob-1", "/pair", "bob", time.Now()))
	pushFrame(t, ws, syntheticText("req-alice-2", "alice-2", "/pair", "alice", time.Now()))
	noFrame(t, ws)
	raw, err := os.ReadFile(r.store.path)
	if err != nil || strings.Contains(string(raw), code) || strings.Contains(string(raw), normalizeCode(code)) ||
		strings.Contains(string(raw), "alice") || strings.Contains(string(raw), "bob") {
		t.Fatal("pairing code or candidate persisted")
	}
	if view, _ := r.View(ctx); view.Candidate != nil || view.Bound || view.Owner != nil {
		t.Fatalf("candidate shown before the code was entered: %+v", view)
	}
	if _, err := r.ValidatePairing(ctx, "WRONGXYZ"); err == nil {
		t.Fatal("wrong code accepted")
	}
	owner, err := r.ValidatePairing(ctx, code)
	if err != nil || owner.User != "alice" || owner.Bot != "fixture-bot" || owner.Organization != "" {
		t.Fatalf("candidate = %+v, %v", owner, err)
	}
	if _, err := r.ValidatePairing(ctx, code); err == nil {
		t.Fatal("code replayed")
	}
	bob := owner
	bob.User = "bob"
	forged := owner
	forged.ID = "other"
	if r.Confirm(ctx, bob) == nil || r.Confirm(ctx, forged) == nil {
		t.Fatal("confirmed a sender the code was not issued to")
	}
	if s := loadState(t, r.store); s.Binding != nil {
		t.Fatal("bound without confirmation")
	}
	if err := r.Confirm(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if r.Confirm(ctx, owner) == nil {
		t.Fatal("confirmation replayed")
	}
	if _, err := r.ValidatePairing(ctx, code); err == nil {
		t.Fatal("code replayed after binding")
	}
	view, err := r.View(ctx)
	if err != nil || !view.Bound || view.Connection != "ready" || view.Candidate != nil ||
		view.Owner == nil || *view.Owner != (Owner{Bot: "fixture-bot", User: "alice"}) {
		t.Fatalf("bound view = %+v", view)
	}
	// Once bound, /pair from anyone is not a pairing request.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second + 10*time.Millisecond)))
	pushFrame(t, ws, syntheticText("req-bob-3", "bob-3", "/pair", "bob", time.Now()))
	pushFrame(t, ws, syntheticText("req-alice-3", "alice-3", "/pair", "alice", time.Now()))
	noFrame(t, ws)
	if s := loadState(t, r.store); s.Binding == nil || s.Binding.User != "alice" || len(s.Tasks) != 0 || len(s.Turns) != 0 {
		t.Fatalf("pairing text reached the owner channel: %+v", s)
	}

	// Revocation ends the old owner; a code requested before a reconnect is stale.
	if err := r.Control(ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	pushFrame(t, ws, syntheticText("req-bob-4", "bob-4", "/pair", "bob", time.Now()))
	reply = takeFrame(t, ctx, ws)
	stale := pairCode(t, reply, "req-bob-4")
	ackFrame(t, ws, reply)
	ws.Close()
	ws = connect()
	if _, err := r.ValidatePairing(ctx, stale); err == nil {
		t.Fatal("code survived a reconnect")
	}
	if _, err := r.ValidatePairing(ctx, code); err == nil {
		t.Fatal("first code survived revocation and a reconnect")
	}
	next, _ := pairOverSocket(t, ctx, r, ws, syntheticText("req-alice-5", "alice-5", "/pair", "alice", time.Now()))
	if next.ID == owner.ID || next.User != "alice" || r.Confirm(ctx, owner) == nil {
		t.Fatal("a confirmation from the previous connection was accepted")
	}
	if err := r.Confirm(ctx, next); err != nil {
		t.Fatal(err)
	}
	if starts.Load() != 0 {
		t.Fatal("pairing reached the model")
	}
	for _, out := range []*fakeSocket{ws} {
		select {
		case f := <-out.out:
			t.Fatalf("unexpected write: %+v", f)
		default:
		}
	}
}

// A runtime on a live connection with no owner, driven without a socket.
func unboundRuntime(t *testing.T, config Config) *Runtime {
	t.Helper()
	config.Bot, config.Secret, config.Enabled = "fixture-bot", "placeholder", true
	r := NewRuntime(t.TempDir(), config, func(context.Context, Request) (string, error) {
		t.Error("pairing reached the model")
		return "", errScope
	})
	if err := r.initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.status, r.generation = connected, "session"
	return r
}

func pairMessage(t *testing.T, id, user, text string) callback {
	t.Helper()
	f := undated(id, text)
	f.Body, _ = json.Marshal(map[string]any{
		"aibotid": "fixture-bot", "chattype": "single", "from": map[string]string{"userid": user},
		"msgid": id, "msgtype": "text", "text": map[string]string{"content": text},
	})
	c, err := privateCallback(f, "fixture-bot")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// requestCode sends /pair and performs the tick that writes the reply.
func requestCode(t *testing.T, r *Runtime, id, user string) string {
	t.Helper()
	ctx := context.Background()
	r.receive(ctx, "session", pairMessage(t, id, user, "/pair"))
	var frames []frame
	r.tick(ctx, "session", func(f frame) error { frames = append(frames, f); return nil })
	r.tick(ctx, "session", func(f frame) error { frames = append(frames, f); return nil })
	if len(frames) != 1 {
		t.Fatalf("pairing replies = %d", len(frames))
	}
	return pairCode(t, frames[0], "req-"+id)
}

func TestPairingIgnoresQuotedGroupAndNonTextInput(t *testing.T) {
	ctx := context.Background()
	r := unboundRuntime(t, Config{})
	silent := func(name string) {
		t.Helper()
		r.tick(ctx, "session", func(f frame) error { t.Errorf("%s was answered: %+v", name, f); return nil })
		if r.pairing != nil {
			t.Fatalf("%s started pairing", name)
		}
	}
	quoted := pairMessage(t, "quoted", "alice", "/pair")
	quoted.Quote = json.RawMessage(`{"msgtype":"text","text":{"content":"/pair"}}`)
	r.receive(ctx, "session", quoted)
	silent("quoted /pair")
	voice := pairMessage(t, "voice", "alice", "/pair")
	voice.Type, voice.Text = "voice", nil
	r.receive(ctx, "session", voice)
	silent("voice")
	for _, text := range []string{"/pair code", "/pair /pair", "pair", "/PAIR", "hello /pair"} {
		r.receive(ctx, "session", pairMessage(t, randomToken(), "alice", text))
		silent(text)
	}
	group := undated("group", "/pair")
	group.Body, _ = json.Marshal(map[string]any{
		"aibotid": "fixture-bot", "chattype": "group", "chatid": "room", "from": map[string]string{"userid": "alice"},
		"msgid": "group", "msgtype": "text", "text": map[string]string{"content": "/pair"},
	})
	if _, err := privateCallback(group, "fixture-bot"); err == nil {
		t.Fatal("group /pair passed the private gate")
	}
	// A request from another connection, or for a stopped runtime, starts nothing.
	r.receive(ctx, "other", pairMessage(t, "generation", "alice", "/pair"))
	silent("stale generation")
	s := loadState(t, r.store)
	if len(s.Tasks) != 0 || len(s.Turns) != 0 || len(s.Receipts) != 0 || len(s.Deliveries) != 0 || s.Binding != nil {
		t.Fatalf("ignored input changed state: %+v", s)
	}
}

func TestPairingAttemptCapExpiryAndInvalidation(t *testing.T) {
	ctx := context.Background()
	t.Run("attempt cap", func(t *testing.T) {
		r := unboundRuntime(t, Config{})
		code := requestCode(t, r, "a", "alice")
		for range pairAttempts {
			if _, err := r.ValidatePairing(ctx, "WRONGXYZ"); err == nil {
				t.Fatal("wrong code accepted")
			}
		}
		if _, err := r.ValidatePairing(ctx, code); err == nil || r.pairing != nil {
			t.Fatal("code usable after the attempt cap")
		}
	})
	t.Run("fifth attempt may be right", func(t *testing.T) {
		r := unboundRuntime(t, Config{})
		code := requestCode(t, r, "a", "alice")
		for range pairAttempts - 1 {
			_, _ = r.ValidatePairing(ctx, "WRONGXYZ")
		}
		if _, err := r.ValidatePairing(ctx, code); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("not sent yet", func(t *testing.T) {
		r := unboundRuntime(t, Config{})
		r.receive(ctx, "session", pairMessage(t, "a", "alice", "/pair"))
		if _, err := r.ValidatePairing(ctx, "WRONGXYZ"); err == nil || r.pairing == nil || r.pairing.attempts != 0 {
			t.Fatal("unsent challenge was validated or charged")
		}
	})
	t.Run("write failure", func(t *testing.T) {
		r := unboundRuntime(t, Config{})
		r.receive(ctx, "session", pairMessage(t, "a", "alice", "/pair"))
		writes := 0
		write := func(frame) error { writes++; return ErrNotWritten }
		r.tick(ctx, "session", write)
		r.tick(ctx, "session", write)
		if writes != 1 || r.pairing != nil {
			t.Fatal("failed reply kept or retried")
		}
	})
	t.Run("late reply", func(t *testing.T) {
		r := unboundRuntime(t, Config{})
		r.receive(ctx, "session", pairMessage(t, "a", "alice", "/pair"))
		r.pairing.issued = r.pairing.issued.Add(-ackBudget)
		r.tick(ctx, "session", func(f frame) error { t.Error("late reply written"); return nil })
		if r.pairing != nil {
			t.Fatal("late challenge kept")
		}
	})
	t.Run("rejected reply", func(t *testing.T) {
		r := unboundRuntime(t, Config{})
		code := requestCode(t, r, "a", "alice")
		refused := 93000
		ack := command("", "req-other", nil)
		ack.Code = &refused
		reject := func() {
			t.Helper()
			result, err := ackFrom(ack)
			if err != nil {
				t.Fatal(err)
			}
			r.rejectPairing("session", result)
		}
		reject()
		if r.pairing == nil {
			t.Fatal("unrelated acknowledgment dropped the challenge")
		}
		ack.Headers.RequestID = "req-a"
		reject()
		if _, err := r.ValidatePairing(ctx, code); err == nil {
			t.Fatal("code of a refused reply accepted")
		}
	})
	t.Run("expiry", func(t *testing.T) {
		r := unboundRuntime(t, Config{})
		code := requestCode(t, r, "a", "alice")
		r.pairing.expires = time.Now()
		if _, err := r.ValidatePairing(ctx, code); err == nil || r.pairing != nil {
			t.Fatal("expired code accepted")
		}
		code = requestCode(t, r, "b", "alice")
		owner, err := r.ValidatePairing(ctx, code)
		if err != nil {
			t.Fatal(err)
		}
		r.pairing.expires = time.Now()
		if view, _ := r.View(ctx); view.Candidate != nil || view.Connection != "unpaired" {
			t.Fatalf("expired candidate shown: %+v", view)
		}
		if r.Confirm(ctx, owner) == nil || loadState(t, r.store).Binding != nil {
			t.Fatal("expired confirmation bound an owner")
		}
		// An expired request no longer blocks the next sender.
		requestCode(t, r, "c", "bob")
		if r.pairing.candidate.User != "bob" {
			t.Fatal("expired challenge kept its slot")
		}
	})
	for _, name := range []string{"disconnect", "unpair", "clear", "disable", "cancel", "bound elsewhere"} {
		for _, validated := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				r := unboundRuntime(t, Config{})
				code := requestCode(t, r, "a", "alice")
				var owner Candidate
				if validated {
					var err error
					if owner, err = r.ValidatePairing(ctx, code); err != nil {
						t.Fatal(err)
					}
				}
				switch name {
				case "disconnect":
					r.reportConnection(reconnecting)
					r.reportConnection(connected)
					r.generation = "session" // Even if the provider reused an identifier.
				case "unpair", "clear":
					if err := r.Control(ctx, name, ""); err != nil {
						t.Fatal(err)
					}
				case "disable":
					if err := r.Disable(ctx, false); err != nil {
						t.Fatal(err)
					}
				case "cancel":
					r.CancelPairing()
				case "bound elsewhere":
					if err := r.store.bind(ctx, candidate{Bot: "fixture-bot", User: "carol"}, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := r.ValidatePairing(ctx, code); err == nil && name != "bound elsewhere" {
					t.Fatal("code survived")
				}
				if validated && r.Confirm(ctx, owner) == nil {
					t.Fatal("confirmation survived")
				}
				if s := loadState(t, r.store); s.Binding != nil && s.Binding.User != "carol" {
					t.Fatal("bound")
				}
			})
		}
	}
}

func TestPairingBoundOwnerAndModes(t *testing.T) {
	ctx := context.Background()
	for _, chat := range []bool{false, true} {
		r := unboundRuntime(t, Config{ConfirmedChat: chat, ProactiveLimit: 512})
		code := requestCode(t, r, "a", "alice")
		owner, err := r.ValidatePairing(ctx, code)
		if err != nil || r.Confirm(ctx, owner) != nil {
			t.Fatal("pairing failed")
		}
		// The bound owner's and a stranger's /pair start nothing and get no reply.
		for _, user := range []string{"alice", "bob"} {
			r.receive(ctx, "session", pairMessage(t, "again-"+user, user, "/pair"))
			if r.pairing != nil {
				t.Fatal("pairing restarted while bound")
			}
		}
		r.tick(ctx, "session", func(f frame) error { t.Errorf("reply while bound: %+v", f); return nil })
		s := loadState(t, r.store)
		if s.Binding == nil || s.Binding.User != "alice" || s.Binding.Eligible || len(s.Tasks) != 0 || len(s.Turns) != 0 {
			t.Fatalf("state = %+v", s)
		}
		view, _ := r.View(ctx)
		if view.ConfirmedChat != chat || view.JobTarget != "" || (chat && r.DelayedDeliveryAvailable()) {
			t.Fatalf("pairing changed the mode's privileges: %+v", view)
		}
	}
}

func TestPairingConcurrentValidationAndConfirmation(t *testing.T) {
	ctx := context.Background()
	r := unboundRuntime(t, Config{})
	code := requestCode(t, r, "a", "alice")
	var wg sync.WaitGroup
	var accepted, bound atomic.Int32
	owners := make(chan Candidate, 4)
	for range 4 {
		wg.Go(func() {
			if c, err := r.ValidatePairing(ctx, code); err == nil {
				accepted.Add(1)
				owners <- c
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("code accepted %d times", accepted.Load())
	}
	owner := <-owners
	for range 16 {
		wg.Go(func() {
			if r.Confirm(ctx, owner) == nil {
				bound.Add(1)
			}
		})
	}
	wg.Wait()
	s := loadState(t, r.store)
	if bound.Load() != 1 || s.Binding == nil || s.Binding.User != "alice" || r.pairing != nil {
		t.Fatalf("confirmations = %d, binding = %+v", bound.Load(), s.Binding)
	}
}

func TestPairingConfirmationIsSingleUseWhenBindFails(t *testing.T) {
	ctx := context.Background()
	r := unboundRuntime(t, Config{})
	code := requestCode(t, r, "a", "alice")
	owner, err := r.ValidatePairing(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	r.store.save = func(string, installationState) error { return errors.New("disk") }
	if r.Confirm(ctx, owner) == nil || r.pairing != nil {
		t.Fatal("failed bind kept the challenge")
	}
}
