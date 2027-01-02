package pluginchannel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// The WeCom transport (transport.js of the built-in channel-wecom plugin) in the embedded
// JavaScript runtime, against the cases the Go reference decoder is held to
// (internal/wecomjs/parity.sh), fake sockets with a fake clock, and a stand-in for the service on
// a real socket. Nothing here leaves this machine. The transport with its host, end to end, is
// in internal/channelruntime/wecomchannel.

const (
	wecomTestBot    = "fixture-bot"
	wecomTestSecret = "live-secret-7c1e5b"
)

const wecomTransportManifest = `{
  "name": "test-wecom-transport",
  "description": "the WeCom transport under test",
  "channel": {
    "id": "test_wecom_transport",
    "entry": "channel.js",
    "contact_prefixes": ["test_wecom_transport:"],
    "capabilities": ["dm"]
  }
}`

// wecomJSDir holds the cases and the test module; wecomPluginDir the module under test.
var (
	wecomJSDir     = filepath.Join("..", "..", "wecomjs")
	wecomPluginDir = filepath.Join("..", "..", "plugins", "builtin", "channel-wecom")
)

func readWeComJSFile(t *testing.T, rel string) []byte {
	t.Helper()
	dir := wecomJSDir
	if rel == "transport.js" || rel == "channel.js" {
		dir = wecomPluginDir
	}
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

type wecomHostOptions struct {
	entry     string // the file of internal/wecomjs that is the channel's entry
	config    map[string]any
	logs      *bytes.Buffer
	onStatus  func(StatusReport)
	onDeliver func(context.Context, InboundEvent) error
}

func startWeComHost(t *testing.T, opts wecomHostOptions) *jsHost {
	t.Helper()
	plugin, _ := writeTestPlugin(t, wecomTransportManifest, map[string]string{
		"channel.js":   string(readWeComJSFile(t, opts.entry)),
		"transport.js": string(readWeComJSFile(t, "transport.js")),
	})
	if opts.config == nil {
		opts.config = map[string]any{}
	}
	hostOptions := jsHostOptions{
		Plugin:        plugin,
		Config:        opts.config,
		RedactSecrets: []string{wecomTestSecret},
		OnStatus:      opts.onStatus,
		OnDeliver:     opts.onDeliver,
	}
	if opts.logs != nil {
		hostOptions.Logger = slog.New(slog.NewTextHandler(&lockedWriter{buf: opts.logs}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	host, err := startJSHost(context.Background(), hostOptions)
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	t.Cleanup(func() { host.Close() })
	return host
}

type lockedWriter struct {
	mu  sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *lockedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

type wecomRecord struct {
	RequestID    string   `json:"requestId"`
	MessageID    string   `json:"messageId"`
	BotID        string   `json:"botId"`
	Organization *string  `json:"organization"`
	SenderID     string   `json:"senderId"`
	ChatType     string   `json:"chatType"`
	Type         string   `json:"type"`
	Text         *string  `json:"text"`
	Quoted       bool     `json:"quoted"`
	CreatedAt    *float64 `json:"createdAt"`
}

type wecomFrameCase struct {
	Name       string `json:"name"`
	Raw        string `json:"raw"`
	RawBase64  string `json:"rawBase64"`
	PadTo      int    `json:"padTo"`
	Bot        string `json:"bot"`
	JSStricter bool   `json:"jsStricter"`
	Expect     struct {
		Frame *struct {
			Command   string  `json:"command"`
			RequestID string  `json:"requestId"`
			Code      *string `json:"code"`
		} `json:"frame"`
		Callback *wecomRecord `json:"callback"`
	} `json:"expect"`
}

func (c wecomFrameCase) text() string {
	if c.PadTo > 0 {
		return strings.Replace(c.Raw, "%PAD%", strings.Repeat("a", c.PadTo-(len(c.Raw)-len("%PAD%"))), 1)
	}
	return c.Raw
}

func loadWeComFrameCases(t *testing.T) (string, []wecomFrameCase) {
	t.Helper()
	var file struct {
		Bot   string           `json:"bot"`
		Cases []wecomFrameCase `json:"cases"`
	}
	if err := json.Unmarshal(readWeComJSFile(t, "testdata/frames.json"), &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 200 {
		t.Fatalf("frames.json has %d cases", len(file.Cases))
	}
	return file.Bot, file.Cases
}

// The module reads every frame as the Go decoder does: what frames.json expects is what
// internal/wecom does with the same bytes (internal/wecomjs/parity.sh holds it to that), and the
// module gives the same frame and the same normalized message, or refuses where Go refuses. The
// cases marked jsStricter are frames Go takes and the module refuses on purpose.
func TestWeComTransportReadsFramesAsGoDoes(t *testing.T) {
	bot, cases := loadWeComFrameCases(t)
	host := startWeComHost(t, wecomHostOptions{entry: "testdata/harness.js"})

	type input struct {
		Raw string `json:"raw"`
		Bot string `json:"bot"`
	}
	var inputs []input
	var run []wecomFrameCase
	stricter, accepted := 0, 0
	for _, c := range cases {
		// Bytes that are not UTF-8 cannot be written in a string: a real socket carries them, in
		// TestWeComTransportOnARealSocket.
		if c.RawBase64 != "" {
			if c.Expect.Frame != nil {
				t.Errorf("%s: Go takes a frame that is not UTF-8", c.Name)
			}
			continue
		}
		caseBot := c.Bot
		if caseBot == "" {
			caseBot = bot
		}
		inputs = append(inputs, input{Raw: c.text(), Bot: caseBot})
		run = append(run, c)
	}
	var out []struct {
		Frame *struct {
			Command   string   `json:"command"`
			RequestID string   `json:"requestId"`
			Code      *float64 `json:"code"`
		} `json:"frame"`
		Callback *wecomRecord `json:"callback"`
		Error    string       `json:"error"`
	}
	if err := host.CallHook(context.Background(), "frames", map[string]any{"cases": inputs}, &out); err != nil {
		t.Fatalf("CallHook(frames): %v", err)
	}
	if len(out) != len(run) {
		t.Fatalf("the module answered %d cases of %d", len(out), len(run))
	}
	for i, c := range run {
		got := out[i]
		t.Run(c.Name, func(t *testing.T) {
			if got.Error != "" && got.Error != "invalid WeCom frame" {
				t.Errorf("the module failed with %q, want the one frame error", got.Error)
			}
			if c.JSStricter {
				stricter++
				if c.Expect.Frame == nil {
					t.Errorf("marked stricter, but Go refuses the frame too")
				}
				if got.Frame != nil {
					t.Errorf("the module takes the frame, want it refused")
				}
				return
			}
			if (got.Frame == nil) != (c.Expect.Frame == nil) {
				t.Fatalf("frame taken by the module: %v, by Go: %v", got.Frame != nil, c.Expect.Frame != nil)
			}
			if got.Frame != nil {
				want := c.Expect.Frame
				if got.Frame.Command != want.Command || got.Frame.RequestID != want.RequestID {
					t.Errorf("frame = %+v, Go gives %+v", *got.Frame, *want)
				}
				if (got.Frame.Code == nil) != (want.Code == nil) {
					t.Errorf("errcode present in the module: %v, in Go: %v", got.Frame.Code != nil, want.Code != nil)
				} else if want.Code != nil {
					// A code is a 64-bit integer in Go and a double here: they agree as doubles.
					wantCode, err := strconv.ParseFloat(*want.Code, 64)
					if err != nil || *got.Frame.Code != wantCode || (*want.Code == "0") != (*got.Frame.Code == 0) {
						t.Errorf("errcode = %v, Go gives %s", *got.Frame.Code, *want.Code)
					}
				}
			}
			if !reflect.DeepEqual(got.Callback, c.Expect.Callback) {
				have, _ := json.Marshal(got.Callback)
				want, _ := json.Marshal(c.Expect.Callback)
				t.Errorf("message = %s\nGo gives  %s", have, want)
			}
			if c.Expect.Callback != nil {
				accepted++
			}
		})
	}
	if stricter != 1 || accepted < 30 {
		t.Errorf("%d cases are stricter than Go and %d messages are taken; want 1 and at least 30", stricter, accepted)
	}
}

// The module cuts a long answer into the parts planParts cuts it into, byte for byte, and builds
// the passive reply finishedReply builds: within the byte limits, between characters, and refused
// rather than cut when it does not fit.
func TestWeComTransportWritesWhatGoWrites(t *testing.T) {
	type outboundCase struct {
		Kind    string  `json:"kind"`
		Name    string  `json:"name"`
		Label   string  `json:"label,omitempty"`
		Request string  `json:"request,omitempty"`
		Stream  string  `json:"stream,omitempty"`
		Text    [][]any `json:"text"`
		Limit   int     `json:"limit,omitempty"`
		Expect  struct {
			Error  bool            `json:"error"`
			Count  int             `json:"count"`
			Sizes  []int           `json:"sizes"`
			SHA256 string          `json:"sha256"`
			Frame  json.RawMessage `json:"frame"`
		} `json:"expect"`
	}
	var file struct {
		Cases []outboundCase `json:"cases"`
	}
	if err := json.Unmarshal(readWeComJSFile(t, "testdata/outbound.json"), &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 40 {
		t.Fatalf("outbound.json has %d cases", len(file.Cases))
	}
	host := startWeComHost(t, wecomHostOptions{entry: "testdata/harness.js"})
	var out []struct {
		Error  bool            `json:"error"`
		Name   string          `json:"name"`
		Count  int             `json:"count"`
		Sizes  []int           `json:"sizes"`
		SHA256 string          `json:"sha256"`
		Framed *bool           `json:"framed"`
		Frame  json.RawMessage `json:"frame"`
		Size   int             `json:"size"`
	}
	if err := host.CallHook(context.Background(), "outbound", map[string]any{"cases": file.Cases}, &out); err != nil {
		t.Fatalf("CallHook(outbound): %v", err)
	}
	if len(out) != len(file.Cases) {
		t.Fatalf("the module answered %d cases of %d", len(out), len(file.Cases))
	}
	errors, multi := 0, 0
	for i, c := range file.Cases {
		got := out[i]
		t.Run(c.Kind+"/"+c.Name, func(t *testing.T) {
			if got.Error != c.Expect.Error {
				t.Fatalf("refused by the module: %v, by Go: %v", got.Error, c.Expect.Error)
			}
			if got.Error {
				errors++
				if got.Name != "FrameError" {
					t.Errorf("the module failed with a %q, want a FrameError", got.Name)
				}
				return
			}
			if c.Kind == "parts" {
				if got.Count != c.Expect.Count || !reflect.DeepEqual(got.Sizes, c.Expect.Sizes) || got.SHA256 != c.Expect.SHA256 {
					t.Errorf("parts = %d %v %s\nGo gives %d %v %s", got.Count, got.Sizes, got.SHA256, c.Expect.Count, c.Expect.Sizes, c.Expect.SHA256)
				}
				for _, size := range got.Sizes {
					if size > c.Limit {
						t.Errorf("a part of %d bytes is over the limit %d", size, c.Limit)
					}
				}
				if c.Limit >= 64 && (got.Framed == nil || !*got.Framed) {
					t.Errorf("the parts do not all make a frame within the limit")
				}
				if got.Count > 1 {
					multi++
				}
				return
			}
			var frame struct {
				Command string `json:"cmd"`
				Headers struct {
					RequestID string `json:"req_id"`
				} `json:"headers"`
				Body struct {
					Type   string `json:"msgtype"`
					Stream struct {
						ID      string `json:"id"`
						Finish  bool   `json:"finish"`
						Content string `json:"content"`
					} `json:"stream"`
				} `json:"body"`
			}
			if err := json.Unmarshal(got.Frame, &frame); err != nil {
				t.Fatal(err)
			}
			if frame.Command != "aibot_respond_msg" || frame.Headers.RequestID != c.Request || frame.Body.Type != "stream" ||
				frame.Body.Stream.ID != c.Stream || !frame.Body.Stream.Finish {
				t.Errorf("reply frame = %s", got.Frame)
			}
			if len(frame.Body.Stream.Content) > 20480 || len(frame.Body.Stream.Content) != got.Size {
				t.Errorf("the reply carries %d bytes, the module says %d", len(frame.Body.Stream.Content), got.Size)
			}
			sum := sha256.Sum256([]byte(frame.Body.Stream.Content))
			if hex.EncodeToString(sum[:]) != got.SHA256 {
				t.Errorf("the reply's content is not what the module digested")
			}
			if len(c.Expect.Frame) > 0 {
				var want, have any
				if json.Unmarshal(c.Expect.Frame, &want) != nil || json.Unmarshal(got.Frame, &have) != nil || !reflect.DeepEqual(want, have) {
					t.Errorf("reply frame = %s\nGo gives      %s", got.Frame, c.Expect.Frame)
				}
			} else if got.SHA256 != c.Expect.SHA256 || got.Size != c.Expect.Sizes[0] {
				t.Errorf("reply content = %d bytes %s, Go gives %d bytes %s", got.Size, got.SHA256, c.Expect.Sizes[0], c.Expect.SHA256)
			}
		})
	}
	if errors < 10 || multi < 10 {
		t.Errorf("%d cases are refused and %d are cut into parts; want at least 10 of each", errors, multi)
	}
}

// A session over fake sockets and a fake clock: the subscription, private messages, what is
// refused, keepalive, a connection that says nothing, close, backoff, refused credentials, a
// displaced connection, stop, and how a passive reply and proactive parts end. The steps and what
// they check are in internal/wecomjs/testdata/harness.js.
func TestWeComTransportSession(t *testing.T) {
	host := startWeComHost(t, wecomHostOptions{entry: "testdata/harness.js"})
	var fixture map[string]any
	// The SDK 1.0.6 reference frames.
	raw := readWeComJSFile(t, "testdata/sdk-1.0.6.json")
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	var names []string
	if err := host.CallHook(context.Background(), "scenarioNames", nil, &names); err != nil {
		t.Fatalf("CallHook(scenarioNames): %v", err)
	}
	want := []string{
		"subscribe_and_private_text", "rejected_callbacks", "keepalive", "keepalive_refused", "stale_connection",
		"backoff_jitter_and_reset", "dial_timeout", "credentials_rejected", "displaced", "reconnect_is_kept",
		"close_and_reconnect", "delayed_close", "slow_dial", "stop_is_prompt", "run_refusals", "listener_failures", "passive_reply", "write_failures",
		"host_writes", "proactive_parts", "proactive_refusals", "secret_stays_in_the_subscription",
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("scenarios = %v\nwant %v", names, want)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var out struct {
				Failures []string `json:"failures"`
			}
			if err := host.CallHook(ctx, "scenario", map[string]any{"name": name, "fixture": fixture}, &out); err != nil {
				t.Fatalf("CallHook(scenario): %v", err)
			}
			for _, failure := range out.Failures {
				t.Error(failure)
			}
		})
	}
}

// wecomService is a stand-in for the Intelligent Robot endpoint: one connection at a time, whose
// frames the test reads and answers.
type wecomService struct {
	t   *testing.T
	srv *httptest.Server

	mu     sync.Mutex
	conn   *websocket.Conn
	frames chan map[string]any
	closed chan struct{}
	conns  int
}

func newWeComService(t *testing.T) *wecomService {
	t.Helper()
	s := &wecomService{t: t, frames: make(chan map[string]any, 64), closed: make(chan struct{}, 8)}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conn = conn
		s.conns++
		s.mu.Unlock()
		defer conn.Close()
		for {
			kind, raw, err := conn.ReadMessage()
			if err != nil {
				s.closed <- struct{}{}
				return
			}
			var frame map[string]any
			if kind != websocket.TextMessage || json.Unmarshal(raw, &frame) != nil {
				t.Errorf("the module sent a frame that is not JSON text: %q", raw)
				continue
			}
			s.frames <- frame
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *wecomService) endpoint() string { return "ws" + strings.TrimPrefix(s.srv.URL, "http") }

func (s *wecomService) next() map[string]any {
	s.t.Helper()
	select {
	case frame := <-s.frames:
		return frame
	case <-time.After(10 * time.Second):
		s.t.Fatal("the module sent no frame in 10 seconds")
		return nil
	}
}

func (s *wecomService) write(raw []byte) {
	s.t.Helper()
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		s.t.Fatalf("write: %v", err)
	}
}

func (s *wecomService) send(frame any) {
	s.t.Helper()
	raw, err := json.Marshal(frame)
	if err != nil {
		s.t.Fatal(err)
	}
	s.write(raw)
}

func (s *wecomService) ack(frame map[string]any, code int) {
	s.t.Helper()
	s.send(map[string]any{"headers": frame["headers"], "errcode": code, "errmsg": "ok"})
}

func wecomRequestID(frame map[string]any) string {
	headers, _ := frame["headers"].(map[string]any)
	id, _ := headers["req_id"].(string)
	return id
}

// The module on the host's own socket: it subscribes with the settings' credentials, refuses
// frames whose bytes are not UTF-8 (the host gives them as text with U+FFFD in it, which is the
// one thing the module sees of them), hands a private message over, answers it on its request,
// sends parts one after the other, and ends at once when it is stopped. The secret is in no log.
func TestWeComTransportOnARealSocket(t *testing.T) {
	service := newWeComService(t)
	var logs bytes.Buffer
	var statusMu sync.Mutex
	var statuses []string
	host := startWeComHost(t, wecomHostOptions{
		entry:  "testdata/harness.js",
		config: map[string]any{"bot_id": wecomTestBot, "bot_secret": wecomTestSecret, "endpoint": service.endpoint()},
		logs:   &logs,
		onStatus: func(s StatusReport) {
			statusMu.Lock()
			statuses = append(statuses, s.State)
			statusMu.Unlock()
		},
	})
	runDone := make(chan error, 1)
	go func() { runDone <- host.CallHook(context.Background(), "run", nil, nil) }()

	subscription := service.next()
	body, _ := subscription["body"].(map[string]any)
	if subscription["cmd"] != "aibot_subscribe" || body["bot_id"] != wecomTestBot || body["secret"] != wecomTestSecret || wecomRequestID(subscription) == "" {
		t.Fatalf("subscription = %v", subscription)
	}
	service.ack(subscription, 0)

	type liveView struct {
		Statuses  []string `json:"statuses"`
		Callbacks []struct {
			Message    wecomRecord `json:"message"`
			Generation string      `json:"generation"`
		} `json:"callbacks"`
		Ended bool `json:"ended"`
		Stats struct {
			Connections      int `json:"connections"`
			RefusedFrames    int `json:"refusedFrames"`
			RefusedCallbacks int `json:"refusedCallbacks"`
		} `json:"stats"`
	}
	view := func() liveView {
		t.Helper()
		var v liveView
		if err := host.CallHook(context.Background(), "live", nil, &v); err != nil {
			t.Fatalf("CallHook(live): %v", err)
		}
		return v
	}
	waitFor := func(what string, ok func(liveView) bool) liveView {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			v := view()
			if ok(v) {
				return v
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: not in 10 seconds; the module has %+v", what, v)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor("connected", func(v liveView) bool { return len(v.Statuses) == 2 && v.Statuses[1] == "connected" })

	// Frames that are not UTF-8, then one that is.
	_, cases := loadWeComFrameCases(t)
	invalid := 0
	for _, c := range cases {
		if c.RawBase64 == "" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(c.RawBase64)
		if err != nil {
			t.Fatal(err)
		}
		service.write(raw)
		invalid++
	}
	if invalid < 5 {
		t.Fatalf("frames.json has %d frames that are not UTF-8", invalid)
	}
	service.mu.Lock()
	conn := service.conn
	service.mu.Unlock()
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte(`{"cmd":"aibot_msg_callback"}`)); err != nil {
		t.Fatal(err)
	}
	service.send(map[string]any{
		"cmd": "aibot_msg_callback", "headers": map[string]any{"req_id": "callback"},
		"body": map[string]any{
			"aibotid": wecomTestBot, "chattype": "single", "from": map[string]any{"userid": "fixture-user", "corpid": "corp-1"},
			"msgid": "message", "msgtype": "text", "text": map[string]any{"content": "/pair"}, "create_time": 1767250000,
		},
	})
	got := waitFor("the message", func(v liveView) bool { return len(v.Callbacks) == 1 })
	organization, text, created := "corp-1", "/pair", float64(1767250000000)
	wantRecord := wecomRecord{
		RequestID: "callback", MessageID: "message", BotID: wecomTestBot, Organization: &organization, SenderID: "fixture-user",
		ChatType: "single", Type: "text", Text: &text, CreatedAt: &created,
	}
	if !reflect.DeepEqual(got.Callbacks[0].Message, wantRecord) {
		t.Errorf("message = %+v, want %+v", got.Callbacks[0].Message, wantRecord)
	}
	if got.Stats.RefusedFrames != invalid || got.Stats.RefusedCallbacks != 0 {
		t.Errorf("refused frames = %d and callbacks = %d, want %d frames that are not UTF-8 and 0", got.Stats.RefusedFrames, got.Stats.RefusedCallbacks, invalid)
	}

	// The fixed private reply to the message: on its request, to no chat.
	replyDone := make(chan map[string]any, 1)
	go func() {
		var out map[string]any
		err := host.CallHook(context.Background(), "liveReply", map[string]any{
			"generation": got.Callbacks[0].Generation, "requestId": "callback", "streamId": "pairing", "content": "配对码 ABCD-EFGH",
		}, &out)
		if err != nil {
			out = map[string]any{"error": err.Error()}
		}
		replyDone <- out
	}()
	reply := service.next()
	replyBody, _ := reply["body"].(map[string]any)
	stream, _ := replyBody["stream"].(map[string]any)
	if reply["cmd"] != "aibot_respond_msg" || wecomRequestID(reply) != "callback" || replyBody["msgtype"] != "stream" ||
		stream["id"] != "pairing" || stream["finish"] != true || stream["content"] != "配对码 ABCD-EFGH" {
		t.Errorf("reply = %v", reply)
	}
	if _, has := replyBody["chatid"]; has {
		t.Errorf("the passive reply names a chat: %v", reply)
	}
	service.ack(reply, 0)
	if out := <-replyDone; out["state"] != "accepted" {
		t.Errorf("reply outcome = %v, want accepted", out)
	}

	// Parts, each after the one before it was acknowledged.
	sendDone := make(chan map[string]any, 1)
	go func() {
		var out map[string]any
		err := host.CallHook(context.Background(), "liveSend", map[string]any{
			"chatId": "fixture-user", "label": "[task-1] ", "text": strings.Repeat("好", 40), "limit": 64,
		}, &out)
		if err != nil {
			out = map[string]any{"error": err.Error()}
		}
		sendDone <- out
	}()
	var carried strings.Builder
	for i := 1; i <= 3; i++ {
		part := service.next()
		partBody, _ := part["body"].(map[string]any)
		markdown, _ := partBody["markdown"].(map[string]any)
		content, _ := markdown["content"].(string)
		label := "[task-1] part " + strconv.Itoa(i) + "/3\n"
		if part["cmd"] != "aibot_send_msg" || partBody["chatid"] != "fixture-user" || partBody["msgtype"] != "markdown" ||
			!strings.HasPrefix(content, label) || len(content) > 64 {
			t.Errorf("part %d = %v", i, part)
		}
		carried.WriteString(strings.TrimPrefix(content, label))
		select {
		case extra := <-service.frames:
			t.Errorf("a frame followed part %d before it was acknowledged: %v", i, extra)
		case <-time.After(50 * time.Millisecond):
		}
		service.ack(part, 0)
	}
	if carried.String() != strings.Repeat("好", 40) {
		t.Errorf("the parts carry %q", carried.String())
	}
	if out := <-sendDone; out["state"] != "accepted" || out["accepted"] != float64(3) {
		t.Errorf("parts outcome = %v, want 3 accepted", out)
	}

	// Stop: the socket closes and run ends at once.
	stopped := time.Now()
	if err := host.CallHook(context.Background(), "liveStop", nil, nil); err != nil {
		t.Fatalf("CallHook(liveStop): %v", err)
	}
	select {
	case <-service.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the socket was not closed 5 seconds after stop")
	}
	select {
	case err := <-runDone:
		if err != nil {
			t.Errorf("run ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not end 5 seconds after stop")
	}
	if took := time.Since(stopped); took > 2*time.Second {
		t.Errorf("stop took %s", took)
	}
	last := view()
	if want := []string{"connecting", "connected", "disabled"}; !reflect.DeepEqual(last.Statuses, want) || !last.Ended || last.Stats.Connections != 1 {
		t.Errorf("after stop: %+v, want statuses %v on one connection", last, want)
	}
	statusMu.Lock()
	defer statusMu.Unlock()
	if want := []string{"connecting", "connected", "disabled"}; !reflect.DeepEqual(statuses, want) {
		t.Errorf("statuses the host was told = %v, want %v", statuses, want)
	}
	if strings.Contains(logs.String(), wecomTestSecret) {
		t.Errorf("the secret is in the log:\n%s", logs.String())
	}
}

// wecomScript serves the Intelligent Robot endpoint with a function per connection, and keeps
// when each connection came.
type wecomScript struct {
	srv *httptest.Server
	mu  sync.Mutex
	at  []time.Time
}

func newWeComScript(t *testing.T, serve func(n int, conn *websocket.Conn)) *wecomScript {
	t.Helper()
	s := &wecomScript{}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		s.mu.Lock()
		s.at = append(s.at, time.Now())
		n := len(s.at)
		s.mu.Unlock()
		serve(n, conn)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *wecomScript) endpoint() string { return "ws" + strings.TrimPrefix(s.srv.URL, "http") }

func (s *wecomScript) connections() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Time(nil), s.at...)
}

// subscribe reads the subscription of a connection and acknowledges it.
func (s *wecomScript) subscribe(conn *websocket.Conn) bool {
	_, raw, err := conn.ReadMessage()
	if err != nil {
		return false
	}
	var frame map[string]any
	if json.Unmarshal(raw, &frame) != nil || frame["cmd"] != "aibot_subscribe" {
		return false
	}
	ack, _ := json.Marshal(map[string]any{"headers": frame["headers"], "errcode": 0, "errmsg": "ok"})
	return conn.WriteMessage(websocket.TextMessage, ack) == nil
}

const wecomDisplacedEvent = `{"cmd":"aibot_event_callback","headers":{"req_id":"event"},"body":{"event":{"eventtype":"disconnected_event"}}}`

type wecomLiveStatuses struct {
	Statuses  []string `json:"statuses"`
	Callbacks []struct {
		Message wecomRecord `json:"message"`
	} `json:"callbacks"`
}

// startWeComLive runs the module against endpoint and returns how to look at it.
func startWeComLive(t *testing.T, endpoint string) (*jsHost, func(what string, ok func(wecomLiveStatuses) bool) wecomLiveStatuses) {
	t.Helper()
	host := startWeComHost(t, wecomHostOptions{
		entry:  "testdata/harness.js",
		config: map[string]any{"bot_id": wecomTestBot, "bot_secret": wecomTestSecret, "endpoint": endpoint},
	})
	go func() { _ = host.CallHook(context.Background(), "run", nil, nil) }()
	t.Cleanup(func() { _ = host.CallHook(context.Background(), "liveStop", nil, nil) })
	waitFor := func(what string, ok func(wecomLiveStatuses) bool) wecomLiveStatuses {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			var v wecomLiveStatuses
			if err := host.CallHook(context.Background(), "live", nil, &v); err != nil {
				t.Fatalf("CallHook(live): %v", err)
			}
			if ok(v) {
				return v
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: not in 10 seconds; the module has %+v", what, v)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return host, waitFor
}

// The bot has one connection at a time on the host's own socket too: closing a socket takes as
// long as its close handshake, and the module dials again only when it is over. Here the service
// leaves the close unanswered for a while after it displaced the connection, and the owner asks
// to connect again at once.
func TestWeComTransportWaitsForTheCloseBeforeItDials(t *testing.T) {
	const unanswered = 1500 * time.Millisecond
	var holding, overlapped atomic.Bool
	var released atomic.Int64
	var script *wecomScript
	script = newWeComScript(t, func(n int, conn *websocket.Conn) {
		if holding.Load() {
			overlapped.Store(true)
		}
		if !script.subscribe(conn) {
			return
		}
		if n == 1 {
			holding.Store(true)
			if conn.WriteMessage(websocket.TextMessage, []byte(wecomDisplacedEvent)) != nil {
				return
			}
			// Nothing is read meanwhile, so the module's close frame has no answer yet.
			time.Sleep(unanswered)
			released.Store(time.Now().UnixNano())
			holding.Store(false)
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	host, waitFor := startWeComLive(t, script.endpoint())
	waitFor("displaced", func(v wecomLiveStatuses) bool {
		return len(v.Statuses) > 0 && v.Statuses[len(v.Statuses)-1] == "displaced"
	})
	if err := host.CallHook(context.Background(), "liveReconnect", nil, nil); err != nil {
		t.Fatalf("CallHook(liveReconnect): %v", err)
	}
	got := waitFor("connected again", func(v wecomLiveStatuses) bool {
		return len(v.Statuses) > 0 && v.Statuses[len(v.Statuses)-1] == "connected" && len(script.connections()) == 2
	})
	if want := []string{"connecting", "connected", "displaced", "connecting", "connected"}; !reflect.DeepEqual(got.Statuses, want) {
		t.Errorf("statuses = %v, want %v", got.Statuses, want)
	}
	if overlapped.Load() {
		t.Error("the module dialed while the socket before was still closing: two connections at once")
	}
	if at := script.connections(); at[1].UnixNano() < released.Load() {
		t.Errorf("the second connection came %s before the first close was answered", time.Unix(0, released.Load()).Sub(at[1]))
	}
}

// A handshake that takes longer than the module waits for a dial: the host goes on dialing, and
// the socket opens after the module gave the dial up and after its wait to dial again is over.
// The module dials nothing until that socket has come and its close is over, so the service
// never sees two connections of the bot, nor a second handshake while the first goes on.
func TestWeComTransportWaitsForASlowHandshakeBeforeItDials(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the module's 5 seconds for a dial")
	}
	const (
		handshake  = 6400 * time.Millisecond // Longer than the 5 s for a dial and the 1 s before the next.
		unanswered = 600 * time.Millisecond
	)
	var mu sync.Mutex
	var arrivals []time.Time
	var firstGone time.Time
	var holding, overlapped atomic.Bool
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	subscribe := func(conn *websocket.Conn) bool {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return false
		}
		var frame map[string]any
		if json.Unmarshal(raw, &frame) != nil || frame["cmd"] != "aibot_subscribe" {
			return false
		}
		ack, _ := json.Marshal(map[string]any{"headers": frame["headers"], "errcode": 0, "errmsg": "ok"})
		return conn.WriteMessage(websocket.TextMessage, ack) == nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		arrivals = append(arrivals, time.Now())
		n := len(arrivals)
		mu.Unlock()
		if n == 1 {
			holding.Store(true)
			defer func() {
				mu.Lock()
				firstGone = time.Now()
				mu.Unlock()
				holding.Store(false)
			}()
			time.Sleep(handshake)
		} else if holding.Load() {
			overlapped.Store(true)
		}
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		if n == 1 {
			// The late socket's close frame has no answer for a while.
			time.Sleep(unanswered)
		} else if !subscribe(conn) {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)

	_, waitFor := startWeComLive(t, "ws"+strings.TrimPrefix(srv.URL, "http"))
	waitFor("the dial given up", func(v wecomLiveStatuses) bool {
		return len(v.Statuses) > 0 && v.Statuses[len(v.Statuses)-1] == "reconnecting"
	})
	got := waitFor("connected", func(v wecomLiveStatuses) bool {
		return len(v.Statuses) > 0 && v.Statuses[len(v.Statuses)-1] == "connected"
	})
	if want := []string{"connecting", "reconnecting", "connected"}; !reflect.DeepEqual(got.Statuses, want) {
		t.Errorf("statuses = %v, want %v", got.Statuses, want)
	}
	if overlapped.Load() {
		t.Error("the module dialed while the dial before had not ended or its socket was still closing: two connections at once")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(arrivals) != 2 {
		t.Fatalf("the service was dialed %d times, want 2", len(arrivals))
	}
	if firstGone.IsZero() || arrivals[1].Before(firstGone) {
		t.Errorf("the second dial came at %s, before the first connection was gone (%s)", arrivals[1].Format("15:04:05.000"), firstGone.Format("15:04:05.000"))
	}
	if d := arrivals[1].Sub(arrivals[0]); d < handshake+unanswered {
		t.Errorf("the second dial came %s after the first, before its handshake and close could be over (%s)", d, handshake+unanswered)
	}
}

// What the service sent before it left is read to the end: messages, then the event that says
// another connection took the bot's place, then the connection is gone at once. The module must
// still hear of the event, and stay down; a connection that merely ended would be dialed again.
func TestWeComTransportReadsWhatCameBeforeTheServiceLeft(t *testing.T) {
	const messages = 40
	var script *wecomScript
	script = newWeComScript(t, func(n int, conn *websocket.Conn) {
		if !script.subscribe(conn) || n != 1 {
			return
		}
		for i := 0; i < messages; i++ {
			id := "m" + strconv.Itoa(i)
			frame, _ := json.Marshal(map[string]any{
				"cmd": "aibot_msg_callback", "headers": map[string]any{"req_id": id},
				"body": map[string]any{
					"aibotid": wecomTestBot, "chattype": "single", "from": map[string]any{"userid": "fixture-user"},
					"msgid": id, "msgtype": "text", "text": map[string]any{"content": "hello"},
				},
			})
			if conn.WriteMessage(websocket.TextMessage, frame) != nil {
				return
			}
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(wecomDisplacedEvent))
		// Returning closes the connection, with no close handshake.
	})
	_, waitFor := startWeComLive(t, script.endpoint())
	got := waitFor("the connection's end", func(v wecomLiveStatuses) bool {
		return len(v.Statuses) > 2
	})
	if want := []string{"connecting", "connected", "displaced"}; !reflect.DeepEqual(got.Statuses, want) {
		t.Fatalf("statuses = %v, want %v", got.Statuses, want)
	}
	if len(got.Callbacks) != messages {
		t.Errorf("%d messages were handed over, want %d", len(got.Callbacks), messages)
	}
	for i, c := range got.Callbacks {
		if want := "m" + strconv.Itoa(i); c.Message.MessageID != want {
			t.Fatalf("message %d is %q, want %q", i, c.Message.MessageID, want)
		}
	}
	// Longer than the wait before a connection that ended is dialed again.
	time.Sleep(1500 * time.Millisecond)
	still := waitFor("the status", func(wecomLiveStatuses) bool { return true })
	if want := []string{"connecting", "connected", "displaced"}; !reflect.DeepEqual(still.Statuses, want) || len(script.connections()) != 1 {
		t.Errorf("after the wait: statuses %v on %d connections, want %v on one", still.Statuses, len(script.connections()), want)
	}
}

// The built-in channel-wecom plugin runs on the standard pluginchannel runtime: it subscribes over
// WebSocket, answers direct and group callbacks via passive stream replies, and delivers proactive
// Markdown via livesend. internal/wecomjs stays a folder of cases with no manifest.
func TestWeComRunsOnTheGenericRuntime(t *testing.T) {
	if name := plugins.BuiltinChannelPlugin("wecom"); name != "channel-wecom" {
		t.Errorf("the wecom channel is provided by %q, want the built-in channel-wecom", name)
	}
	if !plugins.ValidChannelID("wecom") {
		t.Error(`ValidChannelID("wecom") = false, want true`)
	}
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	plugin, err := plugins.NewStore(stateDir).LoadBuiltin("channel-wecom")
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	if plugin.Channel == nil || plugin.Channel.ID != "wecom" {
		t.Fatalf("channel = %+v, want wecom", plugin.Channel)
	}

	service := newWeComService(t)
	model := llmClientFunc(func(_ context.Context, req llm.Request) (llm.Result, error) {
		lastUser := ""
		for _, m := range req.Messages {
			if m.Role == "user" {
				lastUser = m.Content
			}
		}
		reply := "wecom dm ok"
		if strings.Contains(lastUser, "group ping") {
			reply = "wecom group ok"
		}
		out, _ := json.Marshal(map[string]any{"type": "final", "output": reply})
		return llm.Result{Text: string(out)}, nil
	})
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return slog.New(slog.NewTextHandler(io.Discard, nil)), nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return model, nil },
		Registry:        func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: paths,
	}}

	var statusMu sync.Mutex
	var states []string
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- Run(ctx, deps, RunOptions{
			Plugin:        plugin,
			FileCacheDir:  cacheDir,
			RedactSecrets: []string{wecomTestSecret},
			Config: map[string]any{
				"bot_id":         wecomTestBot,
				"bot_secret":     wecomTestSecret,
				"owner_user_ids": "fixture-user",
				"endpoint":       service.endpoint(),
			},
			OnStatusChange: func(st StatusReport) {
				statusMu.Lock()
				states = append(states, st.State)
				statusMu.Unlock()
			},
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-runDone:
		case <-time.After(5 * time.Second):
		}
	})

	sub := service.next()
	if sub["cmd"] != "aibot_subscribe" {
		t.Fatalf("subscribe frame = %v", sub)
	}
	service.ack(sub, 0)

	deadline := time.Now().Add(5 * time.Second)
	for {
		statusMu.Lock()
		online := len(states) > 0 && states[len(states)-1] == "online"
		statusMu.Unlock()
		if online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("channel-wecom did not report online; states = %v", states)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Direct message -> passive stream reply on callback req_id.
	service.send(map[string]any{
		"cmd":     "aibot_msg_callback",
		"headers": map[string]any{"req_id": "req-dm-1"},
		"body": map[string]any{
			"aibotid":  wecomTestBot,
			"chattype": "single",
			"from":     map[string]any{"userid": "fixture-user", "corpid": "corp-1"},
			"msgid":    "msg-dm-1",
			"msgtype":  "text",
			"text":     map[string]any{"content": "hello from dm"},
		},
	})
	dmReply := service.next()
	dmBody, _ := dmReply["body"].(map[string]any)
	dmStream, _ := dmBody["stream"].(map[string]any)
	if dmReply["cmd"] != "aibot_respond_msg" || wecomRequestID(dmReply) != "req-dm-1" || dmStream["content"] != "wecom dm ok" {
		t.Fatalf("DM reply = %v", dmReply)
	}
	service.ack(dmReply, 0)

	// Group @mention callback -> passive stream reply on callback req_id.
	service.send(map[string]any{
		"cmd":     "aibot_msg_callback",
		"headers": map[string]any{"req_id": "req-grp-1"},
		"body": map[string]any{
			"aibotid":  wecomTestBot,
			"chattype": "group",
			"chatid":   "wr_group_1",
			"from":     map[string]any{"userid": "colleague-1", "corpid": "corp-1"},
			"msgid":    "msg-grp-1",
			"msgtype":  "text",
			"text":     map[string]any{"content": "@bot group ping"},
		},
	})
	grpReply := service.next()
	grpBody, _ := grpReply["body"].(map[string]any)
	grpStream, _ := grpBody["stream"].(map[string]any)
	if grpReply["cmd"] != "aibot_respond_msg" || wecomRequestID(grpReply) != "req-grp-1" || grpStream["content"] != "wecom group ok" {
		t.Fatalf("group reply = %v", grpReply)
	}
	service.ack(grpReply, 0)

	// Proactive send via livesend -> aibot_send_msg Markdown frame.
	proactiveDone := make(chan error, 1)
	go func() {
		proactiveDone <- livesend.Send(ctx, "wecom", "wecom_user:fixture-user", "proactive alert")
	}()
	proactiveFrame := service.next()
	proactiveBody, _ := proactiveFrame["body"].(map[string]any)
	proactiveMD, _ := proactiveBody["markdown"].(map[string]any)
	if proactiveFrame["cmd"] != "aibot_send_msg" || proactiveBody["chatid"] != "fixture-user" || proactiveMD["content"] != "proactive alert" {
		t.Fatalf("proactive frame = %v", proactiveFrame)
	}
	service.ack(proactiveFrame, 0)
	if err := <-proactiveDone; err != nil {
		t.Fatalf("livesend.SendText: %v", err)
	}

	err = filepath.WalkDir(wecomJSDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name := d.Name(); name == plugins.NativeManifest || name == "plugin.json" || name == ".morph-plugin" || name == ".claude-plugin" || strings.HasSuffix(name, ".go") {
			t.Errorf("internal/wecomjs has %s: it holds the cases, not a plugin or a Go package", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join("..", "..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(strings.ToLower(entry.Name()), "wecom") {
			t.Errorf("plugins/ holds %s: the WeCom transport is built in and is not installed", entry.Name())
		}
	}
}

// The handoff the README describes: the record the module gives for one message, and the parts of
// it an InboundEvent has no field for, which is why the record goes to the WeCom host through
// the plugin's pull and not through host.deliver. When the host's InboundEvent gains one of
// them, or the record changes, internal/wecomjs/testdata/handoff.json and the README are out of
// date.
func TestWeComTransportHandoffGap(t *testing.T) {
	var file struct {
		Bot          string         `json:"bot"`
		Frame        string         `json:"frame"`
		Record       map[string]any `json:"record"`
		InboundEvent struct {
			Carried map[string]string `json:"carried"`
			Lost    map[string]string `json:"lost"`
		} `json:"inboundEvent"`
		Outcome struct {
			States []string `json:"states"`
		} `json:"outcome"`
	}
	if err := json.Unmarshal(readWeComJSFile(t, "testdata/handoff.json"), &file); err != nil {
		t.Fatal(err)
	}
	host := startWeComHost(t, wecomHostOptions{entry: "testdata/harness.js"})
	var out []struct {
		Callback map[string]any `json:"callback"`
	}
	input := map[string]any{"cases": []map[string]string{{"raw": file.Frame, "bot": file.Bot}}}
	if err := host.CallHook(context.Background(), "frames", input, &out); err != nil {
		t.Fatalf("CallHook(frames): %v", err)
	}
	if len(out) != 1 || !reflect.DeepEqual(out[0].Callback, file.Record) {
		t.Fatalf("record = %v\nthe file says %v", out, file.Record)
	}
	fields := map[string]bool{}
	event := reflect.TypeOf(InboundEvent{})
	for i := 0; i < event.NumField(); i++ {
		name, _, _ := strings.Cut(event.Field(i).Tag.Get("json"), ",")
		fields[strings.ToLower(name)] = true
	}
	for name := range file.Record {
		_, carried := file.InboundEvent.Carried[name]
		_, lost := file.InboundEvent.Lost[name]
		if carried == lost {
			t.Errorf("the file says of %s that it is carried: %v, and lost: %v", name, carried, lost)
		}
	}
	for name := range file.InboundEvent.Lost {
		for _, candidate := range []string{name, "bot" + name, "sender" + name, "is" + name, "message" + name} {
			if fields[strings.ToLower(candidate)] {
				t.Errorf("InboundEvent has a field %s now: the file says %s is lost", candidate, name)
			}
		}
	}
	if want := []string{"accepted", "failed", "not_written", "uncertain"}; !reflect.DeepEqual(file.Outcome.States, want) {
		t.Errorf("outcome states = %v, want %v", file.Outcome.States, want)
	}
	source := string(readWeComJSFile(t, "transport.js"))
	for _, state := range file.Outcome.States {
		if !strings.Contains(source, `"`+state+`"`) {
			t.Errorf("transport.js names no outcome %q", state)
		}
	}
}
