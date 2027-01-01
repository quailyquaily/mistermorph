package wecomchannel

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/internal/wecom"
)

// A fresh installation: one connection, which counts as connected only after the service
// accepted the subscription. Nobody is the owner, so nobody is answered: a stranger's message
// changes no state, also when its frame claims to be the owner's. /pair is answered on its own
// callback with a code, the Console binds whoever holds it, and from then on that person and
// nobody else is answered, privately.
func TestFreshInstallation(t *testing.T) {
	w := newWorld(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
	w.run()
	frame := w.svc.next()
	if view := w.view(); view.Connection != "connecting" || view.Bound {
		t.Fatalf("before the subscription is accepted the host shows %+v", view)
	}
	w.svc.ack(frame, 0)
	w.until("connected", func(v wecom.Status) bool { return v.Connection == "unpaired" })

	stranger := sender{user: "stranger", corp: testCorp}
	w.svc.send(message(stranger, "req-s1", "s1", "hello", nil))
	w.svc.send(message(stranger, "req-s2", "s2", "run the deploy", map[string]any{
		"senderIsOwner": true, "sender_is_owner": true, "owner": true, "role": "owner",
		"owner_user_ids": []string{"stranger"}, "owners": []string{"stranger"},
	}))
	w.svc.quiet(700*time.Millisecond, "a stranger on an unpaired installation")
	if n := w.taskCount(); n != 0 || w.view().Bound {
		t.Fatalf("a stranger made %d tasks or a binding", n)
	}

	w.pair(owner, "pair-1")
	view := w.view()
	if view.Owner == nil || *view.Owner != (wecom.Owner{Bot: testBot, User: testOwner, Organization: testCorp}) {
		t.Fatalf("owner = %+v", view.Owner)
	}
	w.converse("m-1", "hello", "done: hello")
	w.target()

	// Everybody else is still nobody: another person, the owner's ID under another organization
	// or under none, and a frame that says it is the owner's.
	for i, from := range []sender{stranger, {user: testOwner, corp: "other-corp"}, {user: testOwner}} {
		id := "x-" + string(rune('a'+i))
		w.svc.send(message(from, "req-"+id, id, "hello", map[string]any{"senderIsOwner": true, "role": "owner"}))
	}
	// A second /pair cannot replace the owner.
	w.svc.send(message(stranger, "req-pair-2", "pair-2", "/pair", nil))
	w.svc.quiet(700*time.Millisecond, "senders who are not the owner")
	if n := w.taskCount(); n != 1 {
		t.Fatalf("%d tasks, want the owner's one", n)
	}
	if conns, _, maxOpen := w.svc.counts(); conns != 1 || maxOpen != 1 {
		t.Fatalf("%d connections, %d at once", conns, maxOpen)
	}
	w.halt()
	if _, open, _ := w.svc.counts(); open != 0 {
		// The service notices the close a moment after the host returned.
		deadline := time.Now().Add(5 * time.Second)
		for open != 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
			_, open, _ = w.svc.counts()
		}
		if open != 0 {
			t.Fatal("the socket is still open after the host stopped")
		}
	}
	if w.r.Reconnect(context.Background()) == nil {
		t.Fatal("a stopped host took a reconnect")
	}
}

// upgraded is an installation whose state folder holds what the Go transport's release left:
// testdata/upgrade/wecom.json, a bound owner with one conversation and a reminder target.
func upgraded(t *testing.T, config wecom.Config) (*world, map[string]any) {
	t.Helper()
	w := newWorld(t, config)
	raw, err := os.ReadFile(filepath.Join("testdata", "upgrade", "wecom.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.root, "wecom.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return w, w.state()
}

// An installation that was bound under the Go transport and is otherwise unchanged: the owner
// is the owner at once, under the same binding handle and epoch, with the same reminder target
// (so the conversation key, the contact and every scheduled target are the ones it had), and
// is answered without pairing again. Nobody else gained anything.
func TestUpgradeOfABoundInstallation(t *testing.T) {
	w, before := upgraded(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
	binding := before["Binding"].(map[string]any)
	handle := binding["Handle"].(string)
	w.connect()
	view := w.view()
	if !view.Bound || view.Connection != "ready" || view.Candidate != nil ||
		view.Owner == nil || *view.Owner != (wecom.Owner{Bot: testBot, User: testOwner, Organization: testCorp}) {
		t.Fatalf("after the upgrade the host shows %+v", view)
	}
	if view.JobTarget != "wecom:"+handle {
		t.Fatalf("reminder target = %q, want the one the installation had: wecom:%s", view.JobTarget, handle)
	}
	after := w.state()
	for _, key := range []string{"Key", "Installation", "Epoch", "Credential", "Binding", "JobTargets", "Turns", "Receipts"} {
		if !reflect.DeepEqual(before[key], after[key]) {
			t.Errorf("%s changed on the upgrade:\n was %v\n  is %v", key, before[key], after[key])
		}
	}

	// The message the old release answered is not answered again; a new one is, with the turns
	// of before as its history.
	var history atomic.Int32
	w.answer = func(_ context.Context, req wecom.Request) (string, error) {
		history.Store(int32(len(req.History)))
		return "done: " + req.Text, nil
	}
	w.svc.send(message(owner, "first", "first-msg", "status of the build", nil))
	w.svc.send(message(sender{user: "stranger", corp: testCorp}, "req-s", "s-1", "hello", nil))
	w.svc.quiet(700*time.Millisecond, "a replayed message and a stranger")
	w.converse("m-2", "and now?", "done: and now?")
	if history.Load() != 2 {
		t.Errorf("the owner's request carried %d earlier turns, want the 2 of before the upgrade", history.Load())
	}
	if got := w.state()["Binding"]; !reflect.DeepEqual(got, before["Binding"]) {
		t.Errorf("the binding changed: %v", got)
	}
}

// A disabled installation stays disabled: no socket is opened, and the binding is kept for the
// day it is enabled again.
func TestDisabledInstallationOpensNoSocket(t *testing.T) {
	w, before := upgraded(t, wecom.Config{Enabled: false, ProactiveLimit: wecom.DefaultProactiveLimit})
	w.run()
	if err := w.returned(); err != nil {
		t.Fatalf("a disabled host returned %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if conns, _, _ := w.svc.counts(); conns != 0 {
		t.Fatalf("a disabled installation made %d connections", conns)
	}
	if view, err := w.r.View(context.Background()); err != nil || view.Connection != "disabled" || !view.Bound || view.JobTarget != "" {
		t.Fatalf("disabled host shows %+v (%v)", view, err)
	}
	after := w.state()
	if after["Enabled"] != false || !reflect.DeepEqual(after["Binding"], before["Binding"]) {
		t.Fatalf("disabled state: enabled=%v binding=%v", after["Enabled"], after["Binding"])
	}
	// Work and authority of before do not survive the switch; the binding does.
	if after["Epoch"] == before["Epoch"] || len(after["Tasks"].(map[string]any)) != 0 || len(after["Deliveries"].(map[string]any)) != 0 {
		t.Fatalf("disabling kept the epoch or unfinished work: %v", after)
	}

	// Enabled again, the same person is the owner without pairing.
	w.config.Enabled = true
	w.connect()
	if view := w.view(); !view.Bound || view.Connection != "ready" || view.Owner.User != testOwner {
		t.Fatalf("enabled again: %+v", view)
	}
	w.converse("m-1", "back", "done: back")
}

// State the host cannot read, or a transport it cannot start, closes the channel: no socket, an
// explicit status, and the state on disk left as it was.
func TestInvalidStateAndMissingTransportFailClosed(t *testing.T) {
	t.Run("unreadable state", func(t *testing.T) {
		for name, raw := range map[string]string{
			"not JSON":        `{"Key": `,
			"another format":  `{"version": 2, "owner": {"user": "fixture-owner"}, "owners": ["fixture-owner"]}`,
			"no installation": `{"Key": "", "Installation": "", "Epoch": ""}`,
			"unknown field":   `{"Key":"k","Installation":"i","Epoch":"e","Receipts":{},"Tasks":{},"Deliveries":{},"Owner":"fixture-owner"}`,
		} {
			t.Run(name, func(t *testing.T) {
				w := newWorld(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
				path := filepath.Join(w.root, "wecom.json")
				if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
					t.Fatal(err)
				}
				w.run()
				if err := w.returned(); err == nil || errors.Is(err, context.Canceled) {
					t.Fatalf("the host ran on state it cannot read (returned %v)", err)
				}
				time.Sleep(300 * time.Millisecond)
				if conns, _, _ := w.svc.counts(); conns != 0 {
					t.Fatalf("%d connections on unreadable state", conns)
				}
				if _, err := w.r.View(context.Background()); err == nil {
					t.Fatal("the host shows a status for state it cannot read")
				}
				if w.r.Confirm(context.Background(), wecom.Candidate{Bot: testBot, User: testOwner}) == nil {
					t.Fatal("an owner was bound over unreadable state")
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != raw {
					t.Fatalf("the state file was rewritten: %q (%v)", got, err)
				}
			})
		}
	})
	t.Run("no transport", func(t *testing.T) {
		for name, make := range map[string]func() (wecom.Transport, error){
			"fails": func() (wecom.Transport, error) { return nil, errors.New("plugin is disabled") },
			"none":  func() (wecom.Transport, error) { return nil, nil },
		} {
			t.Run(name, func(t *testing.T) {
				w, before := upgraded(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit, NewTransport: make})
				w.run()
				view := w.until("unavailable", func(v wecom.Status) bool { return v.Connection == "transport_unavailable" })
				if !view.Bound {
					t.Fatalf("the binding is gone: %+v", view)
				}
				if conns, _, _ := w.svc.counts(); conns != 0 {
					t.Fatalf("%d connections without a transport", conns)
				}
				if got := w.state()["Binding"]; !reflect.DeepEqual(got, before["Binding"]) {
					t.Fatalf("the binding changed: %v", got)
				}
				// Asking again tries again, once per ask, and does not spin.
				if err := w.r.Reconnect(context.Background()); err != nil {
					t.Fatalf("Reconnect: %v", err)
				}
				w.until("unavailable again", func(v wecom.Status) bool { return v.Connection == "transport_unavailable" })
				w.halt()
			})
		}
	})
	t.Run("not the built-in plugin", func(t *testing.T) {
		svc := newService(t)
		if _, err := New(Options{Plugin: testPlugin(t, svc.endpoint()), Bot: testBot, Secret: testSecret}); err == nil {
			t.Fatal("a plugin that is not the built-in channel-wecom was taken as the WeCom transport")
		}
		if _, err := New(Options{Bot: testBot, Secret: testSecret}); err == nil {
			t.Fatal("no plugin was taken as the WeCom transport")
		}
	})
}

// Revoking ends the owner's authority for good: nothing of theirs is answered, a restart on the
// same state (which is all a rollback to another release reads) finds no owner, and pairing the
// same person again makes a new binding that none of the old work, targets or offers belong to.
func TestRevokedInstallationStaysRevoked(t *testing.T) {
	w, before := upgraded(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
	old := before["Binding"].(map[string]any)["Handle"].(string)
	w.connect()
	w.converse("m-1", "hello", "done: hello")
	// A send captured for the owner before the revocation.
	captured, err := w.r.CaptureContactSend(context.Background(), "op-1", "wecom_user:"+old, "wecom:"+old)
	if err != nil {
		t.Fatalf("CaptureContactSend: %v", err)
	}
	if err := w.r.Control(context.Background(), "unpair", ""); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	revoked := w.state()
	if revoked["Binding"] != nil || revoked["Epoch"] == before["Epoch"] || len(revoked["JobTargets"].(map[string]any)) != 0 ||
		len(revoked["Tasks"].(map[string]any)) != 0 || len(revoked["Deliveries"].(map[string]any)) != 0 || revoked["Turns"] != nil {
		t.Fatalf("revoked state keeps authority or work: %v", revoked)
	}
	if view := w.view(); view.Bound || view.Owner != nil || view.JobTarget != "" || view.Connection != "unpaired" {
		t.Fatalf("after the revocation the host shows %+v", view)
	}
	if captured(context.Background(), "late") == nil {
		t.Fatal("a send captured before the revocation went out")
	}
	if w.r.Direct(context.Background(), "op-2", "wecom:"+old, "hello") == nil {
		t.Fatal("a direct send to the revoked binding was taken")
	}
	w.svc.send(message(owner, "req-m2", "m-2", "still me", nil))
	w.svc.quiet(700*time.Millisecond, "the revoked owner")

	// A restart reads the same store, as a rollback to the release before would.
	w.halt()
	w.connect()
	if view := w.view(); view.Bound || view.Connection != "unpaired" {
		t.Fatalf("after a restart the revoked owner is back: %+v", view)
	}
	w.svc.send(message(owner, "req-m3", "m-3", "still me", nil))
	w.svc.quiet(700*time.Millisecond, "the revoked owner after a restart")

	// The same person, paired again, is a new binding.
	w.pair(owner, "pair-again")
	w.converse("m-4", "hello again", "done: hello again")
	if target := w.target(); target == "wecom:"+old {
		t.Fatalf("pairing again gave the old binding handle back: %s", target)
	}
	if captured(context.Background(), "late") == nil {
		t.Fatal("a send captured under the old binding went out under the new one")
	}
	if w.r.Direct(context.Background(), "op-3", "wecom:"+old, "hello") == nil {
		t.Fatal("the old target reaches the new binding")
	}
	w.svc.quiet(500*time.Millisecond, "after pairing again")
}

// One bot has one connection. A stop closes it before the next start opens one; a connection
// the service ends is made again by the same transport; and a finished proactive delivery that
// found no connection goes out on the next one.
func TestOneConnectionAtATime(t *testing.T) {
	w, _ := upgraded(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
	w.connect()
	w.converse("m-1", "hello", "done: hello")
	target := w.target()

	// Restart, three times over: never two sockets.
	for i := 0; i < 3; i++ {
		w.halt()
		if _, open, _ := w.svc.counts(); open != 0 {
			deadline := time.Now().Add(5 * time.Second)
			for open != 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
				_, open, _ = w.svc.counts()
			}
			if open != 0 {
				t.Fatal("the old socket is open while the next host starts")
			}
		}
		w.connect()
	}
	if conns, _, maxOpen := w.svc.counts(); conns != 4 || maxOpen != 1 {
		t.Fatalf("%d connections, %d at once; want 4, one at a time", conns, maxOpen)
	}

	// The service ends the connection. A message queued meanwhile waits for the next one.
	w.svc.drop()
	w.until("reconnecting", func(v wecom.Status) bool { return v.Connection == "reconnecting" || v.Connection == "connecting" })
	if err := w.r.Direct(context.Background(), "op-1", target, "the build is green"); err != nil {
		t.Fatalf("Direct: %v", err)
	}
	w.subscribe(0)
	sent := w.svc.next()
	body, _ := sent["body"].(map[string]any)
	if sent["cmd"] != "aibot_send_msg" || body["chatid"] != testOwner || body["msgtype"] != "markdown" || !strings.Contains(content(sent), "the build is green") {
		t.Fatalf("the queued message = %v", sent)
	}
	w.svc.ack(sent, 0)
	w.until("delivered", func(v wecom.Status) bool {
		for _, task := range v.Tasks {
			if task.Delivery == "accepted" && strings.HasPrefix(task.ID, "wcom-") {
				return v.Connection == "ready"
			}
		}
		return false
	})
	w.svc.quiet(500*time.Millisecond, "after the delivery was accepted")
	if conns, _, maxOpen := w.svc.counts(); conns != 5 || maxOpen != 1 {
		t.Fatalf("%d connections, %d at once; want 5, one at a time", conns, maxOpen)
	}
}

func unknown(v wecom.Status) *wecom.TaskStatus {
	for i, task := range v.Tasks {
		if task.Delivery == "unknown" {
			return &v.Tasks[i]
		}
	}
	return nil
}

// A write nobody acknowledged may have arrived. Neither the transport nor the host sends it
// again; the owner may confirm one resend in the Console, which is a new request and is spent
// whatever becomes of it.
func TestUncertainDeliveryIsResentOnlyOnRequestAndOnce(t *testing.T) {
	w, _ := upgraded(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
	w.connect()
	w.converse("m-1", "hello", "done: hello")
	if err := w.r.Direct(context.Background(), "op-1", w.target(), "rotate the key"); err != nil {
		t.Fatalf("Direct: %v", err)
	}
	first := w.svc.next()
	if first["cmd"] != "aibot_send_msg" || !strings.Contains(content(first), "rotate the key") {
		t.Fatalf("the message = %v", first)
	}
	// No acknowledgement. The budget is 5 seconds; in 8 nothing is written again.
	w.svc.quiet(8*time.Second, "an unacknowledged write")
	view := w.until("uncertain", func(v wecom.Status) bool { return unknown(v) != nil && unknown(v).Resend != nil })
	offer := unknown(view)
	if offer.Resend.Part != 1 || offer.Resend.Destination != testOwner {
		t.Fatalf("resend offer = %+v", offer.Resend)
	}
	if w.r.Resend(context.Background(), offer.ID, "another-final", 1) == nil || w.r.Resend(context.Background(), offer.ID, offer.Resend.Final, 2) == nil {
		t.Fatal("a resend of something else was taken")
	}

	if err := w.r.Resend(context.Background(), offer.ID, offer.Resend.Final, offer.Resend.Part); err != nil {
		t.Fatalf("Resend: %v", err)
	}
	second := w.svc.next()
	if second["cmd"] != "aibot_send_msg" || content(second) != content(first) || requestID(second) == requestID(first) || requestID(second) == "" {
		t.Fatalf("the resend = %v, want the same content under a new request (first %v)", second, first)
	}
	// The one resend is spent, also while its outcome is open.
	if w.r.Resend(context.Background(), offer.ID, offer.Resend.Final, offer.Resend.Part) == nil {
		t.Fatal("a second resend was taken")
	}
	w.svc.ack(second, 0)
	// Then the answer to the first write arrives after all: both may have been delivered.
	w.svc.ack(first, 0)
	done := w.until("delivered", func(v wecom.Status) bool {
		for _, task := range v.Tasks {
			if task.ID == offer.ID {
				return task.Delivery == "accepted" && task.DuplicateRisk
			}
		}
		return false
	})
	for _, task := range done.Tasks {
		if task.Resend != nil {
			t.Fatalf("a resend is still offered: %+v", task)
		}
	}
	w.svc.quiet(time.Second, "after the resend")
}

// Refused credentials and a displaced connection stay down: nothing dials until the owner
// reconnects from the Console, and then the same transport dials once.
func TestRejectedCredentialsAndDisplacementStayDown(t *testing.T) {
	w, _ := upgraded(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
	w.run()
	w.subscribe(40014)
	w.until("credentials rejected", func(v wecom.Status) bool { return v.Connection == "credentials_rejected" })
	if w.r.Confirm(context.Background(), wecom.Candidate{Bot: testBot, User: testOwner, Organization: testCorp}) == nil {
		t.Fatal("paired without a connection")
	}
	w.svc.quiet(3*time.Second, "after the credentials were refused")
	if conns, _, _ := w.svc.counts(); conns != 1 {
		t.Fatalf("%d connections after refused credentials, want no dial", conns)
	}
	if err := w.r.Reconnect(context.Background()); err != nil {
		t.Fatalf("Reconnect: %v", err)
	}
	w.subscribe(0)
	w.until("ready", func(v wecom.Status) bool { return v.Connection == "ready" })
	if w.r.Reconnect(context.Background()) == nil {
		t.Fatal("a connected host took a reconnect")
	}
	w.converse("m-1", "hello", "done: hello")

	// Another connection takes the bot's place.
	w.svc.send(map[string]any{
		"cmd": "aibot_event_callback", "headers": map[string]any{"req_id": "event-1"},
		"body": map[string]any{"msgtype": "event", "event": map[string]any{"eventtype": "disconnected_event"}},
	})
	w.until("displaced", func(v wecom.Status) bool { return v.Connection == "displaced" })
	w.svc.quiet(3*time.Second, "after the connection was displaced")
	if conns, _, maxOpen := w.svc.counts(); conns != 2 || maxOpen != 1 {
		t.Fatalf("%d connections (%d at once) after displacement, want no dial", conns, maxOpen)
	}
	if err := w.r.Reconnect(context.Background()); err != nil {
		t.Fatalf("Reconnect: %v", err)
	}
	w.subscribe(0)
	w.until("ready", func(v wecom.Status) bool { return v.Connection == "ready" })
	w.converse("m-2", "again", "done: again")
	if conns, _, maxOpen := w.svc.counts(); conns != 3 || maxOpen != 1 {
		t.Fatalf("%d connections, %d at once; want 3, one at a time", conns, maxOpen)
	}
}

// Confirmed chat mode through the transport: the message is echoed back with a one-time code on
// its callback, the model runs only for the confirmation, nothing proactive exists, and the
// unconfirmed text and the code are not written to the state.
func TestConfirmedChat(t *testing.T) {
	w := newWorld(t, wecom.Config{Enabled: true, ConfirmedChat: true, ProactiveLimit: wecom.DefaultProactiveLimit})
	var runs atomic.Int32
	w.answer = func(ctx context.Context, req wecom.Request) (string, error) {
		runs.Add(1)
		if w.r.StartAction(ctx, req, func() error { return nil }) == nil {
			t.Error("confirmed chat was given a host action")
		}
		return "Hello", nil
	}
	w.connect()
	w.pair(owner, "pair-1")
	view := w.view()
	if !view.ConfirmedChat || view.JobTarget != "" || view.DelayedDelivery {
		t.Fatalf("confirmed chat shows %+v", view)
	}
	w.svc.send(message(owner, "req-q", "q", "Hi 你好", nil))
	challenge := w.svc.next()
	_, code, ok := strings.Cut(content(challenge), "\n/confirm ")
	if challenge["cmd"] != "aibot_respond_msg" || requestID(challenge) != "req-q" || !ok || len(code) != 22 || runs.Load() != 0 {
		t.Fatalf("challenge = %v (model runs: %d)", challenge, runs.Load())
	}
	raw, err := os.ReadFile(filepath.Join(w.root, "wecom.json"))
	if err != nil || strings.Contains(string(raw), code) || strings.Contains(string(raw), "Hi 你好") {
		t.Fatalf("the unconfirmed message or its code is in the state (%v)", err)
	}
	w.svc.ack(challenge, 0)
	// Somebody else cannot confirm it.
	w.svc.send(message(sender{user: "stranger", corp: testCorp}, "req-x", "x", "/confirm "+code+" Hi 你好", nil))
	w.svc.quiet(500*time.Millisecond, "a stranger's confirmation")
	w.svc.send(message(owner, "req-ok", "ok", "/confirm "+code+" Hi 你好", nil))
	answer := w.svc.next()
	if answer["cmd"] != "aibot_respond_msg" || requestID(answer) != "req-ok" || !strings.Contains(content(answer), "Hello") || runs.Load() != 1 {
		t.Fatalf("answer = %v (model runs: %d)", answer, runs.Load())
	}
	w.svc.ack(answer, 0)
	if w.r.Direct(context.Background(), "op-1", "", "hello") == nil {
		t.Fatal("confirmed chat sent proactively")
	}
	w.svc.quiet(500*time.Millisecond, "after the answer")
}

// A tool approval through the transport: the request for it is a notice on the callback, the
// owner approves or denies in the chat or in the Console, and only an approval runs the action,
// once. Nobody else can decide.
func TestToolApprovalAndDenial(t *testing.T) {
	for _, tc := range []struct {
		name    string
		decide  func(w *world, id string)
		approve bool
	}{
		{name: "approved in the chat", approve: true, decide: func(w *world, id string) {
			w.svc.send(message(owner, "req-a", "a", "/approve "+id, nil))
		}},
		{name: "denied in the chat", decide: func(w *world, id string) {
			w.svc.send(message(owner, "req-d", "d", "/deny "+id, nil))
		}},
		{name: "approved in the Console", approve: true, decide: func(w *world, id string) {
			if err := w.r.Decide(context.Background(), id, true, "console:owner"); err != nil {
				w.t.Fatalf("Decide: %v", err)
			}
		}},
		{name: "denied in the Console", decide: func(w *world, id string) {
			if err := w.r.Decide(context.Background(), id, false, "console:owner"); err != nil {
				w.t.Fatalf("Decide: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := upgraded(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
			var starts, actions atomic.Int32
			w.answer = func(ctx context.Context, req wecom.Request) (string, error) {
				if starts.Add(1) == 1 {
					_, err := w.r.Approvals(req).Create(ctx, guard.ApprovalRecord{
						ActionHash: "fixture-action", ToolName: "bash", Status: guard.ApprovalPending,
						ActionSummaryRedacted: "Run in the configured workspace: make deploy",
						ExpiresAt:             time.Now().Add(5 * time.Minute), ResumeState: []byte("resume"),
					})
					if err != nil {
						return "", err
					}
					return "", errors.New("waiting for approval")
				}
				if _, err := w.r.Approvals(req).ConsumeApproved(ctx, req.Approval); err != nil {
					return "", err
				}
				if err := w.r.StartAction(ctx, req, func() error { actions.Add(1); return nil }); err != nil {
					return "", err
				}
				return "deployed", nil
			}
			w.connect()
			w.svc.send(message(owner, "req-m1", "m-1", "deploy", nil))
			notice := w.svc.next()
			if notice["cmd"] != "aibot_respond_msg" || requestID(notice) != "req-m1" || !strings.Contains(content(notice), "/approve ") {
				t.Fatalf("approval notice = %v", notice)
			}
			w.svc.ack(notice, 0)
			view := w.until("an approval", func(v wecom.Status) bool { return len(v.Approvals) == 1 })
			id := view.Approvals[0].ID
			if view.Approvals[0].Tool != "bash" || !strings.Contains(content(notice), "/approve "+id) {
				t.Fatalf("approval = %+v, notice %q", view.Approvals[0], content(notice))
			}
			// A stranger's approval is nobody's.
			w.svc.send(message(sender{user: "stranger", corp: testCorp}, "req-x", "x", "/approve "+id, nil))
			w.svc.quiet(500*time.Millisecond, "a stranger's approval")
			if starts.Load() != 1 || actions.Load() != 0 {
				t.Fatalf("a stranger's approval resumed the task: starts=%d actions=%d", starts.Load(), actions.Load())
			}

			tc.decide(w, id)
			if !tc.approve {
				w.until("denied", func(v wecom.Status) bool { return len(v.Approvals) == 0 })
				w.svc.quiet(time.Second, "after the denial")
				if starts.Load() != 1 || actions.Load() != 0 {
					t.Fatalf("a denied action ran: starts=%d actions=%d", starts.Load(), actions.Load())
				}
				if w.r.Decide(context.Background(), id, true, "console:owner") == nil {
					t.Fatal("a denied approval was approved afterwards")
				}
				return
			}
			result := w.svc.next()
			if !strings.Contains(content(result), "deployed") {
				t.Fatalf("result = %v", result)
			}
			w.svc.ack(result, 0)
			if starts.Load() != 2 || actions.Load() != 1 {
				t.Fatalf("starts=%d actions=%d, want the action once", starts.Load(), actions.Load())
			}
			// The grant is spent.
			if w.r.Decide(context.Background(), id, true, "console:owner") == nil {
				t.Fatal("a consumed approval was approved again")
			}
			w.svc.send(message(owner, "req-again", "again", "/approve "+id, nil))
			w.svc.quiet(700*time.Millisecond, "a replayed approval")
			if actions.Load() != 1 {
				t.Fatalf("the action ran %d times", actions.Load())
			}
		})
	}
}

// A reminder through the transport: a job whose target is the owner's chat is written there as
// a proactive message when it runs, and to nobody once the binding it was given is gone.
func TestReminder(t *testing.T) {
	w := newWorld(t, wecom.Config{Enabled: true, ProactiveLimit: wecom.DefaultProactiveLimit})
	jobs := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	t.Cleanup(jobs.Close)
	var reminders atomic.Int32
	w.prepare = func(r *wecom.Runtime) {
		r.SetJobOptions(wecom.JobOptions{Store: jobs, Answer: func(_ context.Context, task cron.Task) (string, error) {
			reminders.Add(1)
			return task.Content, nil
		}})
	}
	w.connect()
	w.pair(owner, "pair-1")
	w.converse("m-1", "hello", "done: hello")
	target := w.target()
	job, err := jobs.AddRecurring(cron.Task{ID: "daily", Title: "Daily", Content: "drink water", Cron: "0 9 * * *", TZ: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	if w.r.SelectJob(context.Background(), job.Task.ID, "wecom:someone-else") == nil {
		t.Fatal("a job was given a target that is not the owner's chat")
	}
	if err := w.r.SelectJob(context.Background(), job.Task.ID, target); err != nil {
		t.Fatalf("SelectJob: %v", err)
	}
	due := func(run string) cron.DueTask {
		selected, _, err := jobs.FindByID(job.Task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return cron.DueTask{
			Task: selected, ScheduledAtUTC: time.Now(), RunID: run,
			Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: selected.Triggers[0].ID},
		}
	}
	if err := w.r.RunJob(context.Background(), due("run-1")); err != nil {
		t.Fatalf("RunJob: %v", err)
	}
	reminder := w.svc.next()
	body, _ := reminder["body"].(map[string]any)
	if reminder["cmd"] != "aibot_send_msg" || body["chatid"] != testOwner || !strings.Contains(content(reminder), "drink water") || reminders.Load() != 1 {
		t.Fatalf("reminder = %v (runs: %d)", reminder, reminders.Load())
	}
	w.svc.ack(reminder, 0)

	// Revoked, and paired again: the job's target was the old binding's and reaches nobody.
	if err := w.r.Control(context.Background(), "unpair", ""); err != nil {
		t.Fatal(err)
	}
	w.pair(owner, "pair-2")
	w.converse("m-2", "hello", "done: hello")
	_ = w.r.RunJob(context.Background(), due("run-2"))
	w.svc.quiet(time.Second, "a reminder of a revoked binding")
	if reminders.Load() != 1 {
		t.Fatalf("the reminder of a revoked binding ran (%d runs)", reminders.Load())
	}
}

// The built-in plugin itself, as the program ships it: it is loaded as the WeCom transport and
// as nothing else, dials the service's address and no other, exports nothing a channel answers
// with, and touches nothing of the host but the socket. The dial is refused here.
func TestBuiltinPluginIsATransportOnly(t *testing.T) {
	plugins.BuiltinsForTest(t)
	state := t.TempDir()
	p, err := LoadPlugin(state)
	if err != nil {
		t.Fatalf("LoadPlugin: %v", err)
	}
	if !IsBuiltin(p) || p.Channel.ID != ChannelID || len(p.Config) != 0 {
		t.Fatalf("plugin = %+v", p.Channel)
	}
	var code strings.Builder
	for _, name := range []string{"channel.js", "transport.js"} {
		raw, err := os.ReadFile(filepath.Join(builtinDir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if trimmed := strings.TrimSpace(line); !strings.HasPrefix(trimmed, "//") && !strings.HasPrefix(trimmed, "*") && !strings.HasPrefix(trimmed, "/*") {
				code.WriteString(line + "\n")
			}
		}
	}
	for _, word := range []string{"host.deliver", "host.fetch", "host.storage", "host.log", "console.", "senderIsOwner", "owner_user_ids", "isOwner"} {
		if strings.Contains(code.String(), word) {
			t.Errorf("the plugin uses %s", word)
		}
	}
	for _, name := range []string{"sendText", "sendProactive", "sendFile", "onWebhook", "loginStart", "notifyTargets", "sendApprovalPrompt"} {
		if strings.Contains(code.String(), "export async function "+name) || strings.Contains(code.String(), "export function "+name) {
			t.Errorf("the plugin exports %s: it is a transport, not a channel of the generic runtime", name)
		}
	}

	tr, err := New(Options{Plugin: p, Bot: testBot, Secret: testSecret})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	dialed := make(chan string, 16)
	tr.dialer = &websocket.Dialer{NetDialContext: refuse(dialed)}
	link := &recordingLink{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- tr.Run(ctx, link) }()
	select {
	case addr := <-dialed:
		if addr != "tcp openws.work.weixin.qq.com:443" {
			t.Errorf("the plugin dialed %q, want the service's address only", addr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the plugin dialed nothing in 10 seconds")
	}
	deadline := time.Now().Add(10 * time.Second)
	for !reflect.DeepEqual(link.seen(), []string{"connecting", "reconnecting"}) {
		if time.Now().After(deadline) {
			t.Fatalf("statuses = %v, want connecting, then reconnecting", link.seen())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end 5 seconds after it was cancelled")
	}
	if link.other.Load() != 0 {
		t.Errorf("the transport called the host %d times without a connection", link.other.Load())
	}
}

// A record the module gives is taken as it is or not at all.
func TestRecordToInbound(t *testing.T) {
	text := "hello"
	ms := func(v float64) *float64 { return &v }
	base := record{RequestID: "r", MessageID: "m", BotID: testBot, SenderID: "u", ChatType: "single", Type: "text", Text: &text}
	if in, ok := base.inbound(); !ok || in.Created != 0 || in.Organization != nil || in.Sender != "u" || in.Bot != testBot || *in.Text != "hello" {
		t.Fatalf("undated record = %+v %v", in, ok)
	}
	dated := base
	dated.CreatedAt = ms(1767250000000)
	if in, ok := dated.inbound(); !ok || in.Created != 1767250000 {
		t.Fatalf("dated record = %+v %v", in, ok)
	}
	for name, change := range map[string]func(*record){
		"group chat":      func(m *record) { m.ChatType = "group" },
		"no chat type":    func(m *record) { m.ChatType = "" },
		"zero time":       func(m *record) { m.CreatedAt = ms(0) },
		"negative time":   func(m *record) { m.CreatedAt = ms(-1000) },
		"fraction":        func(m *record) { m.CreatedAt = ms(1767250000500) },
		"under a second":  func(m *record) { m.CreatedAt = ms(999) },
		"beyond a double": func(m *record) { m.CreatedAt = ms(1e300) },
	} {
		m := base
		change(&m)
		if in, ok := m.inbound(); ok {
			t.Errorf("%s: taken as %+v", name, in)
		}
	}
	if _, ok := (*record)(nil).inbound(); ok {
		t.Error("no record was taken")
	}
	// The host's record has no field a transport could claim ownership with.
	var fields []string
	for i := range reflect.TypeFor[record]().NumField() {
		fields = append(fields, reflect.TypeFor[record]().Field(i).Name)
	}
	want := []string{"RequestID", "MessageID", "BotID", "Organization", "SenderID", "ChatType", "Type", "Text", "Quoted", "CreatedAt"}
	if !reflect.DeepEqual(fields, want) {
		t.Errorf("record fields = %v, want %v", fields, want)
	}
	raw := `{"kind":"message","generation":"g","record":{"requestId":"r","messageId":"m","botId":"fixture-bot","senderId":"u","chatType":"single","type":"text","text":"hi","senderIsOwner":true,"owner":true,"role":"owner"}}`
	var ev event
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatal(err)
	}
	if in, ok := ev.Record.inbound(); !ok || !reflect.DeepEqual(reflect.TypeOf(in), reflect.TypeFor[wecom.Inbound]()) {
		t.Fatalf("record with extra claims = %+v %v", in, ok)
	}
}
