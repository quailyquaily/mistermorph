package wecomchannel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/internal/wecom"
)

// The whole channel in one process: the WeCom host, the bridge, the built-in plugin's own
// channel.js and transport.js in the embedded JavaScript runtime, and a stand-in for the service
// on a local socket. Nothing leaves this machine and no bot is contacted.

const (
	testBot    = "fixture-bot"
	testSecret = "fixture-secret"
	testOwner  = "fixture-owner"
	testCorp   = "fixture-corp"
)

var builtinDir = filepath.Join("..", "..", "plugins", "builtin", PluginName)

// service is the stand-in for the WeCom service: it takes connections, records what is written
// to it, and writes what a test tells it to.
type service struct {
	t      *testing.T
	srv    *httptest.Server
	frames chan map[string]any

	mu      sync.Mutex
	conn    *websocket.Conn
	conns   int // Connections ever made.
	open    int // Connections open now.
	maxOpen int // The most that were ever open at once.
}

func newService(t *testing.T) *service {
	t.Helper()
	s := &service{t: t, frames: make(chan map[string]any, 64)}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conn = conn
		s.conns++
		s.open++
		s.maxOpen = max(s.maxOpen, s.open)
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			s.open--
			s.mu.Unlock()
			conn.Close()
		}()
		for {
			kind, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var frame map[string]any
			if kind != websocket.TextMessage || json.Unmarshal(raw, &frame) != nil {
				t.Errorf("the transport sent a frame that is not JSON text: %q", raw)
				continue
			}
			s.frames <- frame
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *service) endpoint() string { return "ws" + strings.TrimPrefix(s.srv.URL, "http") }

func (s *service) counts() (conns, open, maxOpen int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns, s.open, s.maxOpen
}

// next is the next frame the transport wrote that is not a ping.
func (s *service) next() map[string]any {
	s.t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case frame := <-s.frames:
			if frame["cmd"] == "ping" {
				s.ack(frame, 0)
				continue
			}
			return frame
		case <-deadline:
			s.t.Fatal("the transport wrote no frame in 15 seconds")
			return nil
		}
	}
}

// quiet fails when the transport writes anything but a ping within d.
func (s *service) quiet(d time.Duration, what string) {
	s.t.Helper()
	deadline := time.After(d)
	for {
		select {
		case frame := <-s.frames:
			if frame["cmd"] == "ping" {
				s.ack(frame, 0)
				continue
			}
			s.t.Fatalf("%s: the transport wrote %v", what, frame)
		case <-deadline:
			return
		}
	}
}

func (s *service) send(frame any) {
	s.t.Helper()
	raw, err := json.Marshal(frame)
	if err != nil {
		s.t.Fatal(err)
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		s.t.Fatal("no connection to write to")
	}
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		s.t.Fatalf("write: %v", err)
	}
}

func (s *service) ack(frame map[string]any, code int) {
	s.t.Helper()
	s.send(map[string]any{"headers": frame["headers"], "errcode": code, "errmsg": "ok"})
}

// drop ends the connection from the service's side.
func (s *service) drop() {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn != nil {
		conn.Close()
	}
}

func requestID(frame map[string]any) string {
	headers, _ := frame["headers"].(map[string]any)
	id, _ := headers["req_id"].(string)
	return id
}

// content is the text of a finished passive reply or of a proactive Markdown message.
func content(frame map[string]any) string {
	body, _ := frame["body"].(map[string]any)
	if stream, ok := body["stream"].(map[string]any); ok {
		text, _ := stream["content"].(string)
		return text
	}
	markdown, _ := body["markdown"].(map[string]any)
	text, _ := markdown["content"].(string)
	return text
}

type sender struct {
	user string
	corp string // "" for a sender without an organization.
}

var owner = sender{user: testOwner, corp: testCorp}

// message is a private text message as the service sends it, dated now. extra fields are
// written into its body as they are.
func message(from sender, request, id, text string, extra map[string]any) map[string]any {
	who := map[string]any{"userid": from.user}
	if from.corp != "" {
		who["corpid"] = from.corp
	}
	body := map[string]any{
		"aibotid": testBot, "chattype": "single", "from": who,
		"msgid": id, "msgtype": "text", "text": map[string]any{"content": text}, "create_time": time.Now().Unix(),
	}
	for key, value := range extra {
		body[key] = value
	}
	return map[string]any{"cmd": "aibot_msg_callback", "headers": map[string]any{"req_id": request}, "body": body}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// testPlugin is a plugin made of the built-in's own channel.js and transport.js, with an entry
// that points the session at the stand-in service. The built-in itself dials the service's
// address and no other (TestBuiltinPluginIsATransportOnly).
func testPlugin(t *testing.T, endpoint string) *plugins.Plugin {
	t.Helper()
	root, data := t.TempDir(), t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"channel.js", "transport.js"} {
		raw, err := os.ReadFile(filepath.Join(builtinDir, name))
		if err != nil {
			t.Fatal(err)
		}
		write(name, string(raw))
	}
	write("test-entry.js", fmt.Sprintf(`import { start, pull, write, reconnect } from "./channel.js";
export async function run(host) {
  await start(host, { endpoint: %q });
}
export { pull, write, reconnect };
`, endpoint))
	write(plugins.NativeManifest, `{
  "name": "test-wecom",
  "description": "the built-in WeCom transport, pointed at a stand-in service",
  "channel": {"id": "test_wecom", "entry": "channel.js", "contact_prefixes": ["test_wecom:"], "capabilities": ["dm"]}
}`)
	p, err := plugins.Load(root, plugins.LoadOptions{DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	if p.Channel == nil {
		t.Fatalf("test plugin has no channel: %s", p.ChannelProblem)
	}
	return p
}

// world is one installation: a state folder, the service, and a running host.
type world struct {
	t       *testing.T
	root    string
	svc     *service
	plugin  *plugins.Plugin
	config  wecom.Config
	answer  func(context.Context, wecom.Request) (string, error)
	prepare func(*wecom.Runtime)
	logs    *lockedBuffer

	r    *wecom.Runtime
	stop func() error
	done chan error // What Run returned, once it did.
}

func newWorld(t *testing.T, config wecom.Config) *world {
	t.Helper()
	svc := newService(t)
	config.Bot, config.Secret = testBot, testSecret
	if config.CheckOutput == nil {
		config.CheckOutput = func(_ context.Context, text string) (string, error) { return text, nil }
	}
	w := &world{
		t: t, root: t.TempDir(), svc: svc, plugin: testPlugin(t, svc.endpoint()), config: config, logs: &lockedBuffer{},
		answer: func(_ context.Context, req wecom.Request) (string, error) { return "done: " + req.Text, nil },
	}
	t.Cleanup(func() {
		if w.stop != nil {
			_ = w.stop()
		}
		if logs := w.logs.String(); strings.Contains(logs, testSecret) {
			t.Errorf("the secret is in the log:\n%s", logs)
		}
	})
	return w
}

func (w *world) transport() (wecom.Transport, error) {
	tr := newTransport(Options{
		Plugin: w.plugin, Bot: testBot, Secret: testSecret,
		Logger: slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	tr.entry = "test-entry.js"
	return tr, nil
}

// run starts a host on the state folder: what a start of the program, or a reload, does.
func (w *world) run() {
	w.t.Helper()
	if w.stop != nil {
		w.t.Fatal("already running")
	}
	config := w.config
	if config.NewTransport == nil {
		config.NewTransport = w.transport
	}
	w.r = wecom.NewRuntime(w.root, config, func(ctx context.Context, req wecom.Request) (string, error) {
		return w.answer(ctx, req)
	})
	if w.prepare != nil {
		w.prepare(w.r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	w.done = done
	r := w.r
	go func() { done <- r.Run(ctx) }()
	w.stop = func() error {
		w.stop = nil
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			w.t.Fatal("the host did not stop in 10 seconds")
			return nil
		}
	}
}

// returned waits for a host that ends by itself and gives what Run returned.
func (w *world) returned() error {
	w.t.Helper()
	select {
	case err := <-w.done:
		stop := w.stop
		w.done <- err
		_ = stop()
		return err
	case <-time.After(10 * time.Second):
		w.t.Fatal("the host did not return in 10 seconds")
		return nil
	}
}

func (w *world) halt() {
	w.t.Helper()
	if err := w.stop(); err != nil && !errors.Is(err, context.Canceled) {
		w.t.Fatalf("the host stopped with %v", err)
	}
}

func (w *world) view() wecom.Status {
	w.t.Helper()
	view, err := w.r.View(context.Background())
	if err != nil {
		w.t.Fatalf("View: %v", err)
	}
	return view
}

func (w *world) until(what string, ok func(wecom.Status) bool) wecom.Status {
	w.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		view := w.view()
		if ok(view) {
			return view
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("%s: not in 15 seconds; the host shows %+v", what, view)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// subscribe takes the subscription the transport writes, checks it, and answers it with code.
func (w *world) subscribe(code int) {
	w.t.Helper()
	frame := w.svc.next()
	body, _ := frame["body"].(map[string]any)
	if frame["cmd"] != "aibot_subscribe" || body["bot_id"] != testBot || body["secret"] != testSecret || requestID(frame) == "" {
		w.t.Fatalf("subscription = %v", frame)
	}
	w.svc.ack(frame, code)
}

// connect is run, and the subscription accepted.
func (w *world) connect() {
	w.t.Helper()
	w.run()
	w.subscribe(0)
	w.until("connected", func(v wecom.Status) bool { return v.Connection == "unpaired" || v.Connection == "ready" })
}

// pair is the whole pairing: /pair in the chat, the code read there, entered and confirmed in
// the Console.
func (w *world) pair(from sender, id string) {
	w.t.Helper()
	w.svc.send(message(from, "req-"+id, id, "/pair", nil))
	reply := w.svc.next()
	body, _ := reply["body"].(map[string]any)
	if reply["cmd"] != "aibot_respond_msg" || requestID(reply) != "req-"+id {
		w.t.Fatalf("the pairing reply is not a passive reply to its callback: %v", reply)
	}
	if _, named := body["chatid"]; named {
		w.t.Fatalf("the pairing reply names a chat: %v", reply)
	}
	line, _, _ := strings.Cut(content(reply), "\n")
	code, ok := strings.CutPrefix(line, "Pairing code: ")
	if !ok || code == "" {
		w.t.Fatalf("the pairing reply carries no code: %q", content(reply))
	}
	w.svc.ack(reply, 0)
	var candidate wecom.Candidate
	deadline := time.Now().Add(10 * time.Second)
	for {
		var err error
		if candidate, err = w.r.ValidatePairing(context.Background(), code); err == nil {
			break
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("the code from the chat was not accepted: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if candidate.Bot != testBot || candidate.User != from.user || candidate.Organization != from.corp {
		w.t.Fatalf("candidate = %+v, want %+v", candidate, from)
	}
	if err := w.r.Confirm(context.Background(), candidate); err != nil {
		w.t.Fatalf("Confirm: %v", err)
	}
	w.until("bound", func(v wecom.Status) bool { return v.Bound && v.Connection == "ready" })
	// A message is dated in whole seconds and must be later than the binding.
	now := time.Now()
	time.Sleep(now.Truncate(time.Second).Add(time.Second + 20*time.Millisecond).Sub(now))
}

// target is the binding's reminder target, which it has once the owner has written.
func (w *world) target() string {
	w.t.Helper()
	target := w.until("a reminder target", func(v wecom.Status) bool { return v.JobTarget != "" }).JobTarget
	if !strings.HasPrefix(target, "wecom:") || len(target) <= len("wecom:") {
		w.t.Fatalf("reminder target = %q", target)
	}
	return target
}

// converse is one message of the owner's, answered on its callback and acknowledged.
func (w *world) converse(id, text, want string) {
	w.t.Helper()
	w.svc.send(message(owner, "req-"+id, id, text, nil))
	reply := w.svc.next()
	if reply["cmd"] != "aibot_respond_msg" || requestID(reply) != "req-"+id || !strings.Contains(content(reply), want) {
		w.t.Fatalf("the answer to %s = %v, want a passive reply with %q", id, reply, want)
	}
	body, _ := reply["body"].(map[string]any)
	if _, named := body["chatid"]; named {
		w.t.Fatalf("a passive reply names a chat: %v", reply)
	}
	w.svc.ack(reply, 0)
}

// state is the protected state file as it is on disk.
func (w *world) state() map[string]any {
	w.t.Helper()
	raw, err := os.ReadFile(filepath.Join(w.root, "wecom.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		w.t.Fatal(err)
	}
	return state
}

func (w *world) taskCount() int {
	tasks, _ := w.state()["Tasks"].(map[string]any)
	return len(tasks)
}

// refuse is a dial that records the address and connects to nothing.
func refuse(dialed chan<- string) func(context.Context, string, string) (net.Conn, error) {
	return func(_ context.Context, network, addr string) (net.Conn, error) {
		select {
		case dialed <- network + " " + addr:
		default:
		}
		return nil, errors.New("no network in this test")
	}
}

// recordingLink is a host that only records what a transport tells it.
type recordingLink struct {
	mu       sync.Mutex
	statuses []string
	other    atomic.Int32
}

func (l *recordingLink) Status(status string) {
	l.mu.Lock()
	l.statuses = append(l.statuses, status)
	l.mu.Unlock()
}
func (l *recordingLink) Accept(string, wecom.Inbound)               { l.other.Add(1) }
func (l *recordingLink) Deliver(string, func(wecom.Outbound) error) { l.other.Add(1) }
func (l *recordingLink) Acknowledge(string, wecom.Ack)              { l.other.Add(1) }
func (l *recordingLink) seen() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.statuses...)
}
