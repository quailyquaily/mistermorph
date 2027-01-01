package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/websocket"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/sdk-1.0.6.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures[name]) == 0 {
		t.Fatal("missing fixture", name)
	}
	return fixtures[name]
}

func readCallback(t *testing.T, raw []byte) callback {
	t.Helper()
	f, err := decodeFrame(raw)
	if err != nil {
		t.Fatal(err)
	}
	c, err := privateCallback(f, "fixture-bot")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestT02CallbackGate(t *testing.T) {
	raw := string(fixture(t, "text"))
	for _, tc := range []struct{ old, replacement string }{
		{`"single"`, `"group"`},
		{`"fixture-bot"`, `"wrong-bot"`},
		{`"fixture-user"`, `""`},
		{`"fixture-user"`, `"fixture-bot"`},
		{`"userid":"fixture-user"`, `"userid":"fixture-user","USERID":"other"`},
		{`"chattype":"single"`, `"chattype":"single","chatid":"group"`},
		{`"msgid":"message"`, `"msgid":""`},
		{`"req_id":"callback"`, `"req_id":""`},
		{`"aibot_msg_callback"`, `"aibot_event_callback"`},
	} {
		f, err := decodeFrame([]byte(strings.Replace(raw, tc.old, tc.replacement, 1)))
		if err == nil {
			if _, err := privateCallback(f, "fixture-bot"); err == nil {
				t.Errorf("accepted mutation %s", tc.old)
			}
		}
	}
}

func TestT03Pairing(t *testing.T) {
	now := time.Unix(100, 0)
	for _, name := range []string{"voice", "quoted", "argument", "other command"} {
		c := readCallback(t, fixture(t, "text"))
		switch name {
		case "voice":
			c = readCallback(t, fixture(t, "voice"))
		case "quoted":
			c.Text.Content, c.Quote = "/pair", json.RawMessage(`{"msgtype":"text"}`)
		case "argument":
			c.Text.Content = "/pair ABCD-EFGH"
		case "other command":
			c.Text.Content = "/pairing"
		}
		if pairRequest(c) {
			t.Fatalf("%s asked for a pairing code", name)
		}
	}
	c := readCallback(t, fixture(t, "text"))
	c.Text.Content = " /pair\n"
	if !pairRequest(c) {
		t.Fatal("standalone /pair refused")
	}
	fresh := func() (*challenge, string) {
		p, code, err := newChallenge(now, "session", c)
		if err != nil || len(code) != pairCodeSize || p.candidate.User != c.From.User || p.candidate.Bot != c.Bot ||
			p.request != c.RequestID || p.notice == nil || p.verifier == code || !p.expires.Equal(now.Add(5*time.Minute)) {
			t.Fatalf("challenge = %+v, %v", p, err)
		}
		return p, code
	}
	p, code := fresh()
	if accepted, keep := p.validate(now, "session", code); accepted || !keep || p.attempts != 0 {
		t.Fatal("a code that was never sent was accepted or charged")
	}
	p.notice = nil
	exact := p.candidate
	if _, err := p.confirm(now, exact, "session", true); err == nil {
		t.Fatal("confirmed before the code was validated")
	}
	if accepted, keep := p.validate(now, "session", " "+strings.ToLower(displayCode(code))+" "); !accepted || !keep || p.verifier != "" {
		t.Fatal("copied code refused")
	}
	if accepted, _ := p.validate(now, "session", code); accepted {
		t.Fatal("code accepted twice")
	}
	wrong := exact
	wrong.User = "other"
	for _, trial := range []struct {
		when       time.Time
		who        candidate
		generation string
		allowed    bool
	}{
		{now, wrong, "session", true},
		{now, exact, "session", false},
		{now, exact, "old", true},
		{now.Add(5 * time.Minute), exact, "session", true},
		{now.Add(-time.Second), exact, "session", true},
	} {
		if _, err := p.confirm(trial.when, trial.who, trial.generation, trial.allowed); err == nil {
			t.Fatal("invalid confirmation")
		}
	}
	if owner, err := p.confirm(now, exact, "session", true); err != nil || owner != exact {
		t.Fatal(err)
	}

	p, code = fresh()
	p.notice = nil
	for i := range pairAttempts {
		accepted, keep := p.validate(now, "session", "WRONGXYZ")
		if accepted || keep != (i < pairAttempts-1) {
			t.Fatalf("attempt %d: accepted=%v keep=%v", i, accepted, keep)
		}
	}
	p, code = fresh()
	p.notice = nil
	for _, stale := range []struct {
		when       time.Time
		generation string
	}{{now.Add(5 * time.Minute), "session"}, {now, "next"}, {now, ""}} {
		if accepted, keep := p.validate(stale.when, stale.generation, code); accepted || keep {
			t.Fatal("stale code accepted or kept")
		}
	}
	if normalizeCode("abcd-efgh") != "ABCDEFGH" || normalizeCode("配对") != "" || normalizeCode(strings.Repeat("A", 65)) != "" {
		t.Fatal("code normalization")
	}
}

func TestT06FinishedUTF8Frame(t *testing.T) {
	limit := strings.Repeat("界", 6826) + "ok"
	f, err := finishedReply("callback", "final", limit)
	if err != nil {
		t.Fatal(err)
	}
	var stream struct {
		Stream struct {
			Finish  bool
			Content string
		}
	}
	if err := json.Unmarshal(f.Body, &stream); err != nil || !stream.Stream.Finish || stream.Stream.Content != limit || f.Headers.RequestID != "callback" {
		t.Fatal("incorrect finished reply")
	}
	if _, err := finishedReply("callback", "final", limit+"x"); err == nil {
		t.Fatal("oversized reply accepted")
	}
}

func TestT12DurableAdmissionAndRevocation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s := newStore(root)
	now := time.Unix(100, 0)
	c := readCallback(t, fixture(t, "text"))
	if err := s.setEnabled(ctx, true, false); err != nil {
		t.Fatal(err)
	}
	if err := s.bind(ctx, candidate{Bot: c.Bot, User: c.From.User}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	first, err := s.admit(ctx, c, "generation", now, now)
	if err != nil || first.ID == "" {
		t.Fatal("admission failed", err)
	}
	s = newStore(root)
	repeat, err := s.admit(ctx, c, "new-generation", now, now)
	if err != nil || repeat.ID != "" {
		t.Fatal("duplicate admission")
	}
	starts := 0
	start := func(task) error { starts++; return nil }
	if err := s.startTask(ctx, first.ID, now, start); err != nil {
		t.Fatal(err)
	}
	if err := newStore(root).startTask(ctx, first.ID, now, start); !errors.Is(err, errScope) {
		t.Fatal("replayed action", err)
	}
	c.MessageID = "second"
	second, err := s.admit(ctx, c, "new-generation", now, now)
	if err != nil || second.ID == "" {
		t.Fatal("second admission failed", err)
	}
	if err := s.setEnabled(ctx, false, false); err != nil {
		t.Fatal(err)
	}
	if err := s.setEnabled(ctx, true, false); err != nil {
		t.Fatal(err)
	}
	if err := s.startTask(ctx, second.ID, now, start); !errors.Is(err, errScope) || starts != 1 {
		t.Fatal("revoked action started")
	}
	s.save = func(string, installationState) error { return errors.New("injected write failure") }
	c.MessageID = "third"
	if got, err := s.admit(ctx, c, "new-generation", now, now); got.ID != "" || !errors.Is(err, errState) {
		t.Fatal("failed commit returned a task")
	}
}

type fakeSocket struct {
	in   chan []byte
	out  chan frame
	done chan struct{}
	once sync.Once
}

func (s *fakeSocket) ReadMessage() (int, []byte, error) {
	select {
	case raw := <-s.in:
		return websocket.TextMessage, raw, nil
	case <-s.done:
		return 0, nil, context.Canceled
	}
}
func (s *fakeSocket) WriteJSON(value any) error        { s.out <- value.(frame); return nil }
func (s *fakeSocket) SetWriteDeadline(time.Time) error { return nil }
func (s *fakeSocket) Close() error                     { s.once.Do(func() { close(s.done) }); return nil }

func TestT01SubscriptionGate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws := &fakeSocket{in: make(chan []byte), out: make(chan frame, 1), done: make(chan struct{})}
	conn := connection{bot: "fixture-bot", secret: "placeholder"}
	status := make(chan connectionStatus, 1)
	received := make(chan callback, 2)
	done := make(chan connectionStatus, 1)
	go func() {
		end, _ := conn.serve(ctx, ws, func(s connectionStatus) { status <- s }, func(_ string, c callback) { received <- c })
		done <- end
	}()
	var sub frame
	select {
	case sub = <-ws.out:
	case <-ctx.Done():
		t.Fatal("no subscription")
	}
	if sub.Command != subscribe || !strings.Contains(string(sub.Body), `"bot_id":"fixture-bot"`) ||
		!strings.Contains(string(sub.Body), `"secret":"placeholder"`) {
		t.Fatal("wrong subscription")
	}
	push := func(raw []byte) {
		t.Helper()
		select {
		case ws.in <- raw:
		case <-ctx.Done():
			t.Fatal("socket stalled")
		}
	}
	push(fixture(t, "text"))
	push([]byte(strings.Replace(string(fixture(t, "ack")), "subscription", sub.Headers.RequestID, 1)))
	select {
	case s := <-status:
		if s != connected {
			t.Fatal(s)
		}
	case <-ctx.Done():
		t.Fatal("subscription not acknowledged")
	}
	if len(received) != 0 {
		t.Fatal("pre-auth callback admitted")
	}
	push(fixture(t, "text"))
	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal("authorized callback missing")
	}
	push([]byte(`{"cmd":"aibot_event_callback","headers":{"req_id":"event"},"body":{"event":{"eventtype":"disconnected_event"}}}`))
	select {
	case s := <-done:
		if s != displaced {
			t.Fatal(s)
		}
	case <-ctx.Done():
		t.Fatal("displacement ignored")
	}
}

func TestT06LatePassiveAcknowledgment(t *testing.T) {
	ctx := context.Background()
	s := newStore(t.TempDir())
	now := time.Unix(100, 0)
	c := readCallback(t, fixture(t, "text"))
	if err := s.setEnabled(ctx, true, false); err != nil {
		t.Fatal(err)
	}
	if err := s.bind(ctx, candidate{Bot: c.Bot, User: c.From.User}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	taskInfo, err := s.admit(ctx, c, "generation", now, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.startTask(ctx, taskInfo.ID, now, func(task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.completePassive(ctx, taskInfo.ID, "完成", now); err != nil {
		t.Fatal(err)
	}
	writes := 0
	write := func(f frame) error {
		writes++
		if f.Headers.RequestID != c.RequestID || f.Command != respond {
			t.Fatal("wrong wire identity")
		}
		return nil
	}
	if err := s.writePassive(ctx, taskInfo.ID, "generation", now, frameSink(write)); err != nil {
		t.Fatal(err)
	}
	late := now.Add(ackBudget)
	if err := s.reconcileDeliveries(ctx, "generation", late); err != nil {
		t.Fatal(err)
	}
	if err := s.writePassive(ctx, taskInfo.ID, "generation", late, frameSink(write)); !errors.Is(err, errScope) {
		t.Fatal("unknown frame was retried")
	}
	code := 0
	ack := command("", c.RequestID, nil)
	ack.Code = &code
	if err := s.settlePassive(ctx, "old", ack, late); err == nil {
		t.Fatal("accepted stale generation")
	}
	ack.Command = ping
	if err := s.settlePassive(ctx, "generation", ack, late); err == nil {
		t.Fatal("accepted wrong command")
	}
	ack.Command = ""
	if err := s.settlePassive(ctx, "generation", ack, late); err != nil {
		t.Fatal(err)
	}
	if err := s.settlePassive(ctx, "generation", ack, late); err == nil || writes != 1 {
		t.Fatal("accepted duplicate or retried frame")
	}
}
