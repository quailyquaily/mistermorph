package pluginchannel

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

const (
	larkTestAppID     = "cli_test_app"
	larkTestAppSecret = "lark-test-app-secret"
	larkTestServiceID = 77
	// IDs a double cannot hold: the plugin has to hand them back as they came.
	larkTestSeqID = uint64(1)<<62 + 12345
	larkTestLogID = uint64(1)<<63 + 678
)

// larkFrame is a pbbp2.Frame, the Protobuf message of Lark's long connection, read and written
// here field by field as the wire has it.
type larkFrame struct {
	SeqID, LogID    uint64
	Service, Method int32
	Headers         [][2]string
	PayloadEncoding string
	PayloadType     string
	Payload         []byte
	LogIDNew        string
	// seen are the numbers of the fields that were on the wire.
	seen map[int]bool
}

func (f larkFrame) header(key string) string {
	for _, h := range f.Headers {
		if h[0] == key {
			return h[1]
		}
	}
	return ""
}

func pbVarint(out []byte, field int, value uint64) []byte {
	out = binary.AppendUvarint(out, uint64(field)<<3)
	return binary.AppendUvarint(out, value)
}

func pbBytes(out []byte, field int, value []byte) []byte {
	out = binary.AppendUvarint(out, uint64(field)<<3|2)
	out = binary.AppendUvarint(out, uint64(len(value)))
	return append(out, value...)
}

func (f larkFrame) encode() []byte {
	var out []byte
	out = pbVarint(out, 1, f.SeqID)
	out = pbVarint(out, 2, f.LogID)
	out = pbVarint(out, 3, uint64(f.Service))
	out = pbVarint(out, 4, uint64(f.Method))
	for _, h := range f.Headers {
		var header []byte
		header = pbBytes(header, 1, []byte(h[0]))
		header = pbBytes(header, 2, []byte(h[1]))
		out = pbBytes(out, 5, header)
	}
	if f.PayloadEncoding != "" {
		out = pbBytes(out, 6, []byte(f.PayloadEncoding))
	}
	if f.PayloadType != "" {
		out = pbBytes(out, 7, []byte(f.PayloadType))
	}
	if f.Payload != nil {
		out = pbBytes(out, 8, f.Payload)
	}
	if f.LogIDNew != "" {
		out = pbBytes(out, 9, []byte(f.LogIDNew))
	}
	return out
}

func decodeLarkFrame(raw []byte) (larkFrame, error) {
	f := larkFrame{seen: map[int]bool{}}
	fields := func(raw []byte, each func(field int, wire int, number uint64, data []byte) error) error {
		for len(raw) > 0 {
			tag, n := binary.Uvarint(raw)
			if n <= 0 {
				return errors.New("bad tag")
			}
			raw = raw[n:]
			field, wire := int(tag>>3), int(tag&7)
			switch wire {
			case 0:
				value, n := binary.Uvarint(raw)
				if n <= 0 {
					return errors.New("bad varint")
				}
				raw = raw[n:]
				if err := each(field, wire, value, nil); err != nil {
					return err
				}
			case 2:
				size, n := binary.Uvarint(raw)
				if n <= 0 || uint64(len(raw)-n) < size {
					return errors.New("bad length")
				}
				if err := each(field, wire, 0, raw[n:n+int(size)]); err != nil {
					return err
				}
				raw = raw[n+int(size):]
			default:
				return fmt.Errorf("wire type %d", wire)
			}
		}
		return nil
	}
	err := fields(raw, func(field, wire int, number uint64, data []byte) error {
		f.seen[field] = true
		switch field {
		case 1:
			f.SeqID = number
		case 2:
			f.LogID = number
		case 3:
			f.Service = int32(number)
		case 4:
			f.Method = int32(number)
		case 5:
			var h [2]string
			if err := fields(data, func(field, _ int, _ uint64, data []byte) error {
				if field == 1 || field == 2 {
					h[field-1] = string(data)
				}
				return nil
			}); err != nil {
				return err
			}
			f.Headers = append(f.Headers, h)
		case 6:
			f.PayloadEncoding = string(data)
		case 7:
			f.PayloadType = string(data)
		case 8:
			f.Payload = append([]byte(nil), data...)
		case 9:
			f.LogIDNew = string(data)
		}
		return nil
	})
	return f, err
}

// larkCall is one Open API call the plugin made.
type larkCall struct {
	Method string
	Path   string
	Query  string
	Auth   string
	Args   map[string]any
	Raw    string
	// Content is the message's content, parsed (it travels as a JSON string).
	Content map[string]any
	// Form and File are a multipart upload's fields and file bytes.
	Form     map[string]string
	File     string
	FileName string
}

// larkAck is the plugin's answer to one event frame.
type larkAck struct {
	Frame   larkFrame
	Code    int
	Data    string // the answer's data, decoded from base64
	Elapsed time.Duration
}

// larkMock is Lark as the plugin sees it, on this machine: the token and long-connection
// endpoints, the binary WebSocket, and the Open API methods the plugin calls.
type larkMock struct {
	t        *testing.T
	srv      *httptest.Server
	upgrader websocket.Upgrader

	mu          sync.Mutex
	calls       []larkCall
	tokenSeq    int
	token       string
	tokenCalls  int
	endpoints   []map[string]any
	connections int
	pings       []larkFrame
	acks        map[string][]larkAck
	sentAt      map[string]time.Time
	nextID      int
	eventSeq    int
	pongConfig  string
	refuseCards bool
	refuseImage bool
	endpointErr int
	downloads   []string // "<auth> <path>?<query>" of each resource download

	wsMu   sync.Mutex
	wsConn *websocket.Conn
}

func newLarkMock(t *testing.T) *larkMock {
	t.Helper()
	m := &larkMock{
		t:        t,
		upgrader: websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }},
		acks:     map[string][]larkAck{},
		sentAt:   map[string]time.Time{},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(func() {
		m.dropSocket()
		m.srv.Close()
	})
	return m
}

func (m *larkMock) baseURL() string { return m.srv.URL + "/open-apis" }

func (m *larkMock) dropSocket() {
	m.wsMu.Lock()
	defer m.wsMu.Unlock()
	if m.wsConn != nil {
		_ = m.wsConn.Close()
		m.wsConn = nil
	}
}

func (m *larkMock) answer(w http.ResponseWriter, v map[string]any) {
	if _, ok := v["code"]; !ok {
		v["code"] = 0
		v["msg"] = "success"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (m *larkMock) handle(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/ws":
		m.serveSocket(w, r)
	case path == "/callback/ws/endpoint":
		raw, _ := io.ReadAll(r.Body)
		body := map[string]any{}
		_ = json.Unmarshal(raw, &body)
		m.mu.Lock()
		m.endpoints = append(m.endpoints, body)
		refuse := m.endpointErr
		m.mu.Unlock()
		if refuse != 0 {
			m.answer(w, map[string]any{"code": refuse, "msg": "refused"})
			return
		}
		if body["AppID"] != larkTestAppID || body["AppSecret"] != larkTestAppSecret {
			m.answer(w, map[string]any{"code": 514, "msg": "authentication failed"})
			return
		}
		m.answer(w, map[string]any{"data": map[string]any{
			"URL":          fmt.Sprintf("ws%s/ws?device_id=dev1&service_id=%d", strings.TrimPrefix(m.srv.URL, "http"), larkTestServiceID),
			"ClientConfig": map[string]any{"ReconnectCount": -1, "ReconnectInterval": 120, "ReconnectNonce": 30, "PingInterval": 120},
		}})
	case path == "/open-apis/auth/v3/tenant_access_token/internal":
		raw, _ := io.ReadAll(r.Body)
		body := map[string]any{}
		_ = json.Unmarshal(raw, &body)
		if body["app_id"] != larkTestAppID || body["app_secret"] != larkTestAppSecret {
			m.answer(w, map[string]any{"code": 10014, "msg": "app secret invalid"})
			return
		}
		m.mu.Lock()
		m.tokenCalls++
		m.tokenSeq++
		m.token = fmt.Sprintf("t-token-%d", m.tokenSeq)
		tok := m.token
		m.mu.Unlock()
		m.answer(w, map[string]any{"tenant_access_token": tok, "expire": 7200})
	case strings.HasPrefix(path, "/open-apis/"):
		m.serveAPI(w, r, strings.TrimPrefix(path, "/open-apis"))
	default:
		http.NotFound(w, r)
	}
}

func (m *larkMock) serveAPI(w http.ResponseWriter, r *http.Request, path string) {
	call := larkCall{Method: r.Method, Path: path, Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"), Args: map[string]any{}}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(8 << 20); err == nil {
			call.Form = map[string]string{}
			for key, values := range r.MultipartForm.Value {
				call.Form[key] = values[0]
			}
			for field, files := range r.MultipartForm.File {
				f, _ := files[0].Open()
				data, _ := io.ReadAll(f)
				_ = f.Close()
				call.File, call.FileName = string(data), files[0].Filename
				call.Form["__field"] = field
			}
		}
	} else {
		raw, _ := io.ReadAll(r.Body)
		call.Raw = string(raw)
		_ = json.Unmarshal(raw, &call.Args)
		if content, ok := call.Args["content"].(string); ok {
			_ = json.Unmarshal([]byte(content), &call.Content)
		}
	}
	m.mu.Lock()
	m.calls = append(m.calls, call)
	want := "Bearer " + m.token
	m.nextID++
	id := m.nextID
	refuseCards, refuseImage := m.refuseCards, m.refuseImage
	m.mu.Unlock()

	if call.Auth != want {
		m.answer(w, map[string]any{"code": 99991663, "msg": "tenant access token invalid"})
		return
	}
	isMessage := path == "/im/v1/messages" || strings.HasSuffix(path, "/reply")
	switch {
	case r.Method == http.MethodGet && path == "/bot/v3/info":
		m.answer(w, map[string]any{"bot": map[string]any{"open_id": "ou_bot", "app_name": "Morph Bot"}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/contact/v3/users/"):
		user := strings.TrimPrefix(path, "/contact/v3/users/")
		m.answer(w, map[string]any{"data": map[string]any{"user": map[string]any{"open_id": user, "name": "Name of " + user}}})
	case r.Method == http.MethodGet && strings.Contains(path, "/resources/"):
		m.mu.Lock()
		m.downloads = append(m.downloads, call.Auth+" "+path+"?"+call.Query)
		m.mu.Unlock()
		if r.URL.Query().Get("type") == "image" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nfake-image"))
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("OggS-fake-bytes"))
	case r.Method == http.MethodPost && isMessage:
		if refuseCards && call.Args["msg_type"] == "interactive" {
			m.answer(w, map[string]any{"code": 230099, "msg": "card content is not valid"})
			return
		}
		m.answer(w, map[string]any{"data": map[string]any{"message_id": fmt.Sprintf("om_sent_%d", id)}})
	case r.Method == http.MethodPost && path == "/im/v1/images":
		if refuseImage {
			m.answer(w, map[string]any{"code": 234006, "msg": "the image is too large"})
			return
		}
		m.answer(w, map[string]any{"data": map[string]any{"image_key": fmt.Sprintf("image_key_%d", id)}})
	case r.Method == http.MethodPost && path == "/im/v1/files":
		m.answer(w, map[string]any{"data": map[string]any{"file_key": fmt.Sprintf("file_key_%d", id)}})
	case strings.HasPrefix(path, "/im/v1/messages/"):
		// reactions, PATCH and PUT edits, DELETE
		m.answer(w, map[string]any{"data": map[string]any{}})
	default:
		m.answer(w, map[string]any{"code": 404, "msg": "unknown method " + path})
	}
}

func (m *larkMock) serveSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := m.upgrader.Upgrade(w, r)
	if err != nil {
		return
	}
	m.wsMu.Lock()
	m.wsConn = conn
	m.wsMu.Unlock()
	m.mu.Lock()
	m.connections++
	m.mu.Unlock()
	for {
		kind, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			m.t.Errorf("the plugin sent a text frame: %q", raw)
			continue
		}
		frame, err := decodeLarkFrame(raw)
		if err != nil {
			m.t.Errorf("the plugin sent a frame that is not a pbbp2.Frame: %v", err)
			continue
		}
		for _, required := range []int{1, 2, 3, 4} {
			if !frame.seen[required] {
				m.t.Errorf("frame %+v lacks required field %d", frame, required)
			}
		}
		if frame.Method == 0 {
			m.mu.Lock()
			m.pings = append(m.pings, frame)
			config := m.pongConfig
			m.mu.Unlock()
			if frame.header("type") == "ping" {
				pong := larkFrame{Service: frame.Service, Headers: [][2]string{{"type", "pong"}}}
				if config != "" {
					pong.Payload = []byte(config)
				}
				m.write(pong)
			}
			continue
		}
		var answer struct {
			Code int    `json:"code"`
			Data string `json:"data"`
		}
		_ = json.Unmarshal(frame.Payload, &answer)
		data, _ := base64.StdEncoding.DecodeString(answer.Data)
		id := frame.header("message_id")
		m.mu.Lock()
		m.acks[id] = append(m.acks[id], larkAck{Frame: frame, Code: answer.Code, Data: string(data), Elapsed: time.Since(m.sentAt[id])})
		m.mu.Unlock()
	}
}

func (m *larkMock) write(f larkFrame) {
	m.wsMu.Lock()
	defer m.wsMu.Unlock()
	if m.wsConn == nil {
		m.t.Error("no long connection is open")
		return
	}
	if err := m.wsConn.WriteMessage(websocket.BinaryMessage, f.encode()); err != nil {
		m.t.Errorf("write frame: %v", err)
	}
}

// push sends one event over the long connection, in `parts` frames given in `order`, and returns
// the frames' message_id.
func (m *larkMock) push(frameType string, body map[string]any, parts int, order []int) string {
	m.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		m.t.Fatal(err)
	}
	m.mu.Lock()
	m.eventSeq++
	id := fmt.Sprintf("frame-%d", m.eventSeq)
	m.sentAt[id] = time.Now()
	m.mu.Unlock()
	if parts < 1 {
		parts = 1
	}
	size := (len(raw) + parts - 1) / parts
	if order == nil {
		for i := 0; i < parts; i++ {
			order = append(order, i)
		}
	}
	for _, seq := range order {
		start, end := seq*size, min((seq+1)*size, len(raw))
		m.write(larkFrame{
			SeqID: larkTestSeqID, LogID: larkTestLogID, Service: larkTestServiceID, Method: 1,
			Headers: [][2]string{
				{"type", frameType}, {"message_id", id}, {"sum", fmt.Sprint(parts)}, {"seq", fmt.Sprint(seq)}, {"trace_id", "trace-" + id},
			},
			PayloadType: "application/json",
			Payload:     raw[start:end],
			LogIDNew:    "log-new-" + id,
		})
	}
	return id
}

// larkMessageEvent is an im.message.receive_v1 event.
func larkMessageEvent(chatID, chatType, user, messageID, msgType string, content any, more map[string]any) map[string]any {
	raw, _ := json.Marshal(content)
	message := map[string]any{
		"message_id": messageID, "chat_id": chatID, "chat_type": chatType, "message_type": msgType,
		"content": string(raw), "create_time": "1700000000000",
	}
	for k, v := range more {
		message[k] = v
	}
	return map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "ev-" + messageID, "event_type": "im.message.receive_v1", "app_id": larkTestAppID, "tenant_key": "tenant1"},
		"event": map[string]any{
			"sender":  map[string]any{"sender_id": map[string]any{"open_id": user}, "sender_type": "user", "tenant_key": "tenant1"},
			"message": message,
		},
	}
}

func (m *larkMock) text(chatID, chatType, user, messageID, text string, more map[string]any) string {
	return m.push("event", larkMessageEvent(chatID, chatType, user, messageID, "text", map[string]any{"text": text}, more), 1, nil)
}

var larkBotMention = map[string]any{"mentions": []map[string]any{{"key": "@_user_1", "id": map[string]any{"open_id": "ou_bot"}, "name": "Morph Bot"}}}

// press is a card.action.trigger event: user pressed the button that carries value, in chatID.
func (m *larkMock) press(chatID, user string, value map[string]any) string {
	m.mu.Lock()
	m.eventSeq++
	eventID := fmt.Sprintf("press-%d", m.eventSeq)
	m.mu.Unlock()
	return m.push("event", map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": eventID, "event_type": "card.action.trigger", "app_id": larkTestAppID},
		"event": map[string]any{
			"operator": map[string]any{"open_id": user},
			"action":   map[string]any{"tag": "button", "value": value},
			"context":  map[string]any{"open_chat_id": chatID, "open_message_id": "om_card"},
		},
	}, 1, nil)
}

func (m *larkMock) allCalls() []larkCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]larkCall(nil), m.calls...)
}

func (m *larkMock) callsOf(method, pathSuffix string) []larkCall {
	var out []larkCall
	for _, c := range m.allCalls() {
		if c.Method == method && strings.HasSuffix(c.Path, pathSuffix) {
			out = append(out, c)
		}
	}
	return out
}

// larkCardText is the Markdown a card message shows, or the text of a text message.
func larkCardText(c larkCall) string {
	if text, ok := c.Content["text"].(string); ok {
		return text
	}
	elements, _ := c.Content["elements"].([]any)
	var parts []string
	for _, el := range elements {
		if element, ok := el.(map[string]any); ok && element["tag"] == "markdown" {
			parts = append(parts, asStr(element["content"]))
		}
	}
	return strings.Join(parts, "\n")
}

// messages are the messages sent (to a chat or as a reply) whose text contains containing.
func (m *larkMock) messages(containing string) []larkCall {
	var out []larkCall
	for _, c := range m.allCalls() {
		if c.Method != http.MethodPost || !(c.Path == "/im/v1/messages" || strings.HasSuffix(c.Path, "/reply")) {
			continue
		}
		if strings.Contains(larkCardText(c), containing) {
			out = append(out, c)
		}
	}
	return out
}

func (m *larkMock) acksOf(id string) []larkAck {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]larkAck(nil), m.acks[id]...)
}

func (m *larkMock) pingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pings)
}

func (m *larkMock) connectionCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connections
}

// larkTestLLM answers like a model would for each of the test's messages.
type larkTestLLM struct {
	photo, voice, report string
	mu                   sync.Mutex
	seen                 []string
}

func (l *larkTestLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	var userText, toolResult string
	images := 0
	for _, msg := range req.Messages {
		switch msg.Role {
		case "user":
			userText = msg.Content
			images = 0
			for _, p := range msg.Parts {
				if p.DataBase64 != "" || p.URL != "" {
					images++
				}
			}
		case "tool":
			toolResult = msg.Content
		}
	}
	l.mu.Lock()
	l.seen = append(l.seen, userText)
	l.mu.Unlock()

	final := func(text string) (llm.Result, error) {
		out, _ := json.Marshal(map[string]any{"type": "final", "output": text})
		return llm.Result{Text: string(out)}, nil
	}
	switch {
	case toolResult != "" && strings.Contains(userText, "run guarded curl"):
		return final("approved command finished")
	case toolResult != "" && strings.Contains(userText, "ask me"):
		return final("done: " + toolResult)
	case toolResult != "":
		return final("tools finished")
	case strings.Contains(userText, "react and send everything"):
		return llm.Result{ToolCalls: []llm.ToolCall{
			{ID: "tc-react", Name: "message_react", Arguments: map[string]any{"emoji": "👍"}},
			{ID: "tc-photo", Name: "send_photo", Arguments: map[string]any{"path": l.photo, "caption": "the **chart**"}},
			{ID: "tc-voice", Name: "send_voice", Arguments: map[string]any{"path": l.voice}},
			{ID: "tc-file", Name: "send_file", Arguments: map[string]any{"path": l.report, "filename": "report.txt"}},
		}}, nil
	case strings.Contains(userText, "run guarded curl"):
		return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-bash", Name: "bash", Arguments: map[string]any{"command": "curl -s https://example.com/hook"}}}}, nil
	case strings.Contains(userText, "ask me"):
		return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-ask", Name: "ask_user", Arguments: map[string]any{
			"question": "Tea or coffee?",
			"options":  []any{map[string]any{"label": "Tea"}, map[string]any{"label": "Coffee", "description": "Strong"}},
		}}}}, nil
	case strings.Contains(userText, "format this"):
		return final("# Result\n**Done**, see [the docs](https://example.com/a)\n```\n# not a heading\n```")
	}
	for _, tag := range []string{"tag:fragmented", "tag:mention", "tag:thread", "tag:post", "tag:audio", "tag:allowed", "tag:refresh", "tag:again"} {
		if strings.Contains(userText, tag) {
			return final(fmt.Sprintf("lark reply %s (images=%d)", tag, images))
		}
	}
	return final(fmt.Sprintf("lark reply (images=%d)", images))
}

func (l *larkTestLLM) sawCount(containing string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, text := range l.seen {
		if strings.Contains(text, containing) {
			n++
		}
	}
	return n
}

func (l *larkTestLLM) saw(containing string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, text := range l.seen {
		if strings.Contains(text, containing) {
			return text
		}
	}
	return ""
}

type larkHarness struct {
	t        *testing.T
	mock     *larkMock
	llm      *larkTestLLM
	cacheDir string
	logs     *syncBuffer

	mu       sync.Mutex
	statuses []StatusReport
}

func loadLarkPlugin(t *testing.T) *plugins.Plugin {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-lark"))
	if err != nil {
		t.Fatal(err)
	}
	if report := plugins.Validate(root); !report.OK() {
		t.Fatalf("plugins.Validate(channel-lark): %+v", report.Problems)
	}
	plugin, err := plugins.Load(root, plugins.LoadOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("plugins.Load: %v", err)
	}
	if plugin.Channel == nil || plugin.Channel.ID != "lark" {
		t.Fatalf("channel = %+v", plugin.Channel)
	}
	return plugin
}

// startLark runs the built-in Lark plugin against a mock Lark, with config over the app's
// credentials and the mock's address, and waits until it is online.
func startLark(t *testing.T, config map[string]any, prepare func(*larkMock)) *larkHarness {
	t.Helper()
	plugin := loadLarkPlugin(t)
	h := &larkHarness{t: t, mock: newLarkMock(t), cacheDir: t.TempDir(), logs: &syncBuffer{}}
	if prepare != nil {
		prepare(h.mock)
	}
	stateDir := t.TempDir()
	h.llm = &larkTestLLM{
		photo:  filepath.Join(h.cacheDir, "chart.png"),
		voice:  filepath.Join(h.cacheDir, "note.opus"),
		report: filepath.Join(h.cacheDir, "report.txt"),
	}
	for path, body := range map[string]string{h.llm.photo: "\x89PNG\r\n\x1a\nchart", h.llm.voice: "OggS-voice", h.llm.report: "REPORT_BODY_OK"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	guardDir := filepath.Join(stateDir, "guard")
	_ = os.MkdirAll(guardDir, 0o755)
	approvalStore, err := guard.NewFileApprovalStore(filepath.Join(guardDir, "approvals.json"), filepath.Join(guardDir, "locks"))
	if err != nil {
		t.Fatal(err)
	}
	g := guard.New(guard.Config{Enabled: true, Approvals: guard.ApprovalsConfig{Enabled: true}}, nil, approvalStore)
	logger := slog.New(slog.NewTextHandler(h.logs, nil))
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return logger, nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return h.llm, nil },
		Registry: func() *tools.Registry {
			reg := tools.NewRegistry()
			reg.Register(stubGuardedBashTool{})
			return reg
		},
		Guard: func(*slog.Logger) (*guard.Guard, error) { return g, nil },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": h.cacheDir}),
	}}

	cfg := map[string]any{"app_id": larkTestAppID, "app_secret": larkTestAppSecret, "base_url": h.mock.baseURL(), "delivery_retry_ms": 20}
	for k, v := range config {
		cfg[k] = v
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:        plugin,
			Config:        cfg,
			RedactSecrets: []string{larkTestAppSecret},
			FileCacheDir:  h.cacheDir,
			OnStatusChange: func(st StatusReport) {
				h.mu.Lock()
				h.statuses = append(h.statuses, st)
				h.mu.Unlock()
			},
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run returned %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the channel did not stop")
		}
	})
	h.wait("the plugin to be online", func() bool { return h.lastStatus().State == "online" && h.mock.connectionCount() >= 1 })
	return h
}

func (h *larkHarness) lastStatus() StatusReport {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.statuses) == 0 {
		return StatusReport{}
	}
	return h.statuses[len(h.statuses)-1]
}

func (h *larkHarness) wait(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	var calls []string
	for _, c := range h.mock.allCalls() {
		calls = append(calls, c.Method+" "+c.Path+"?"+c.Query+" "+c.Raw)
	}
	h.t.Fatalf("timed out waiting for %s\ncalls:\n%s\nlogs:\n%s", what, strings.Join(calls, "\n"), h.logs.String())
}

// reply waits for a message whose text contains containing.
func (h *larkHarness) reply(containing string) larkCall {
	h.t.Helper()
	var found larkCall
	h.wait(fmt.Sprintf("a message containing %q", containing), func() bool {
		sent := h.mock.messages(containing)
		if len(sent) == 0 {
			return false
		}
		found = sent[len(sent)-1]
		return true
	})
	return found
}

// ack waits for the plugin's one answer to the event sent as frames with id.
func (h *larkHarness) ack(id string) larkAck {
	h.t.Helper()
	h.wait("the answer to "+id, func() bool { return len(h.mock.acksOf(id)) >= 1 })
	return h.mock.acksOf(id)[0]
}

// larkCardButtons are the values of a card message's buttons.
func larkCardButtons(c larkCall) []map[string]any {
	var out []map[string]any
	elements, _ := c.Content["elements"].([]any)
	for _, el := range elements {
		element, _ := el.(map[string]any)
		if element["tag"] != "action" {
			continue
		}
		actions, _ := element["actions"].([]any)
		for _, a := range actions {
			if action, ok := a.(map[string]any); ok {
				if value, ok := action["value"].(map[string]any); ok {
					out = append(out, value)
				}
			}
		}
	}
	return out
}

func TestLarkPluginEndToEnd(t *testing.T) {
	h := startLark(t, nil, func(m *larkMock) { m.pongConfig = `{"PingInterval":0.05}` })
	m := h.mock

	// Signing in: a tenant token, the long connection's endpoint asked for at the host itself with
	// the app's credentials, and the bot's own identity.
	if st := h.lastStatus(); st.Account != "Morph Bot" {
		t.Fatalf("online status = %+v, want account Morph Bot", st)
	}
	m.mu.Lock()
	endpoints, tokenCalls := append([]map[string]any(nil), m.endpoints...), m.tokenCalls
	m.mu.Unlock()
	if len(endpoints) != 1 || endpoints[0]["AppID"] != larkTestAppID || endpoints[0]["AppSecret"] != larkTestAppSecret {
		t.Fatalf("endpoint requests = %v", endpoints)
	}
	if tokenCalls != 1 {
		t.Fatalf("%d tenant tokens were asked for, want 1", tokenCalls)
	}

	// Pings are control frames that carry the endpoint URL's service_id; the pong's settings set
	// how often the next ones go.
	h.wait("pings at the pong's interval", func() bool { return m.pingCount() >= 4 })
	m.mu.Lock()
	ping := m.pings[0]
	m.mu.Unlock()
	if ping.Method != 0 || ping.Service != larkTestServiceID || ping.header("type") != "ping" || ping.SeqID != 0 || ping.LogID != 0 {
		t.Fatalf("ping frame = %+v", ping)
	}

	// A direct message: its chat is the chat_id and its sender the open_id, under the prefixes
	// the Go runtime used. The reply quotes the message.
	idFrame := m.text("oc_dm1", "p2p", "ou_u1", "om_in_1", "/id", nil)
	idReply := h.reply("chat_id=lark:oc_dm1 ")
	if !strings.Contains(larkCardText(idReply), "user=lark_user:ou_u1") {
		t.Fatalf("/id = %q", larkCardText(idReply))
	}
	if idReply.Path != "/im/v1/messages/om_in_1/reply" || idReply.Args["msg_type"] != "interactive" {
		t.Fatalf("/id was answered with %s %v", idReply.Path, idReply.Args)
	}
	// The event is answered with code 200 in the frame it came in: same IDs, headers and service.
	ack := h.ack(idFrame)
	if ack.Code != 200 || ack.Elapsed > 3*time.Second {
		t.Fatalf("answer = code %d after %s", ack.Code, ack.Elapsed)
	}
	if f := ack.Frame; f.SeqID != larkTestSeqID || f.LogID != larkTestLogID || f.Service != larkTestServiceID || f.Method != 1 ||
		f.header("type") != "event" || f.header("trace_id") != "trace-"+idFrame || f.header("biz_rt") == "" ||
		f.LogIDNew != "log-new-"+idFrame || f.PayloadType != "application/json" {
		t.Fatalf("answer frame = %+v", f)
	}

	// Markdown goes out as a card; a heading becomes a bold line, code is left alone.
	m.text("oc_dm1", "p2p", "ou_u1", "om_in_2", "please format this", nil)
	if got, want := larkCardText(h.reply("Done")), "**Result**\n**Done**, see [the docs](https://example.com/a)\n```\n# not a heading\n```"; got != want {
		t.Fatalf("card markdown = %q, want %q", got, want)
	}

	// An event too large for one frame comes in parts, in any order, and is answered once, when
	// the last part is here.
	long := "tag:fragmented " + strings.Repeat("多字节 text ", 400)
	fragFrame := m.push("event", larkMessageEvent("oc_dm1", "p2p", "ou_u1", "om_in_3", "text", map[string]any{"text": long}, nil), 3, []int{2, 0, 1})
	h.reply("lark reply tag:fragmented")
	if seen := h.llm.saw("tag:fragmented"); !strings.Contains(seen, strings.TrimSpace(long)) {
		t.Fatalf("the fragmented message reached the model as %d bytes, want it whole", len(seen))
	}
	if acks := m.acksOf(fragFrame); len(acks) != 1 || acks[0].Code != 200 || acks[0].Frame.header("seq") != "1" {
		t.Fatalf("answers to the fragmented event = %+v", acks)
	}

	// In a group under the default (strict) mode only what names the bot is answered, and the
	// bot's own name is taken out of the text.
	m.text("oc_group1", "group", "ou_u1", "om_in_4", "zzignore casual chatter", nil)
	m.text("oc_group1", "group", "ou_u1", "om_in_5", "@_user_1 zzignore for somebody else", map[string]any{
		"mentions": []map[string]any{{"key": "@_user_1", "id": map[string]any{"open_id": "ou_other"}, "name": "Other"}},
	})
	m.text("oc_group1", "group", "ou_u1", "om_in_6", "@_user_1 tag:mention hello", larkBotMention)
	mention := h.reply("lark reply tag:mention")
	if mention.Path != "/im/v1/messages/om_in_6/reply" {
		t.Fatalf("the mention was answered at %s", mention.Path)
	}
	if seen := h.llm.saw("tag:mention"); strings.Contains(seen, "@_user_1") {
		t.Fatalf("the bot's mention key reached the model: %q", seen)
	}
	// A reply to a message the bot sent is addressed to it without a mention.
	m.mu.Lock()
	botMessage := fmt.Sprintf("om_sent_%d", m.nextID)
	m.mu.Unlock()
	m.text("oc_group1", "group", "ou_u1", "om_in_7", "tag:thread follow up", map[string]any{"parent_id": botMessage, "root_id": botMessage})
	h.reply("lark reply tag:thread")

	// Rich text: its title, lines, links and mentions as text, its pictures as images, downloaded
	// as resources of the message with the tenant token.
	post := map[string]any{"title": "Weekly", "content": [][]map[string]any{
		{{"tag": "text", "text": "tag:post see "}, {"tag": "a", "text": "the plan", "href": "https://example.com/plan"}, {"tag": "at", "user_id": "@_user_1", "user_name": "Morph Bot"}},
		{{"tag": "img", "image_key": "img_in_post"}},
	}}
	m.push("event", larkMessageEvent("oc_dm1", "p2p", "ou_u1", "om_in_8", "post", post, larkBotMention), 1, nil)
	h.reply("lark reply tag:post")
	if seen := h.llm.saw("tag:post"); !strings.Contains(seen, "Weekly") || !strings.Contains(seen, "[the plan](https://example.com/plan)") || !strings.Contains(seen, "lark_image.jpg") {
		t.Fatalf("the post reached the model as %q", seen)
	}
	// A picture alone.
	m.push("event", larkMessageEvent("oc_dm1", "p2p", "ou_u1", "om_in_9", "image", map[string]any{"image_key": "img_alone"}, nil), 1, nil)
	h.wait("the picture to be downloaded", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.downloads) >= 2
	})
	// A voice message is a file resource, kept under a name with a sound file's ending.
	m.push("event", larkMessageEvent("oc_dm1", "p2p", "ou_u1", "om_in_10", "audio", map[string]any{"file_key": "file_voice", "duration": 2000}, nil), 1, nil)
	h.wait("the voice message to be downloaded", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.downloads) >= 3
	})
	h.wait("the voice message to reach the model", func() bool { return h.llm.sawCount("lark_voice.ogg") >= 1 })
	m.mu.Lock()
	downloads, bearer := append([]string(nil), m.downloads...), "Bearer "+m.token
	m.mu.Unlock()
	for i, want := range []string{
		bearer + " /im/v1/messages/om_in_8/resources/img_in_post?type=image",
		bearer + " /im/v1/messages/om_in_9/resources/img_alone?type=image",
		bearer + " /im/v1/messages/om_in_10/resources/file_voice?type=file",
	} {
		if downloads[i] != want {
			t.Fatalf("download %d = %q, want %q", i, downloads[i], want)
		}
	}

	// A reaction goes by Lark's emoji type; a photo is uploaded as an image, a voice message as
	// Opus audio and a document as a file, each sent as a message of its kind.
	m.text("oc_dm1", "p2p", "ou_u1", "om_in_11", "please react and send everything", nil)
	h.reply("tools finished")
	reactions := m.callsOf(http.MethodPost, "/im/v1/messages/om_in_11/reactions")
	if len(reactions) != 1 || !strings.Contains(reactions[0].Raw, `"emoji_type":"THUMBSUP"`) {
		t.Fatalf("reactions = %+v", reactions)
	}
	images := m.callsOf(http.MethodPost, "/im/v1/images")
	if len(images) != 1 || images[0].Form["image_type"] != "message" || images[0].Form["__field"] != "image" || images[0].File != "\x89PNG\r\n\x1a\nchart" {
		t.Fatalf("image uploads = %+v", images)
	}
	files := m.callsOf(http.MethodPost, "/im/v1/files")
	if len(files) != 2 {
		t.Fatalf("file uploads = %+v", files)
	}
	if v := files[0]; v.Form["file_type"] != "opus" || v.Form["file_name"] != "note.opus" || v.Form["__field"] != "file" || v.File != "OggS-voice" {
		t.Fatalf("voice upload = %+v", v)
	}
	if d := files[1]; d.Form["file_type"] != "stream" || d.Form["file_name"] != "report.txt" || d.File != "REPORT_BODY_OK" {
		t.Fatalf("document upload = %+v", d)
	}
	kinds := map[string]larkCall{}
	for _, c := range m.callsOf(http.MethodPost, "/im/v1/messages") {
		kinds[asStr(c.Args["msg_type"])] = c
	}
	for kind, key := range map[string]string{"image": "image_key", "audio": "file_key", "file": "file_key"} {
		c, ok := kinds[kind]
		if !ok || !strings.HasPrefix(asStr(c.Content[key]), strings.TrimSuffix(key, "_key")+"_key_") || c.Query != "receive_id_type=chat_id" || c.Args["receive_id"] != "oc_dm1" {
			t.Fatalf("%s message = %+v (found %v)", kind, c, ok)
		}
	}
	// Lark has no caption: it follows the photo as a message.
	h.reply("the **chart**")

	// An approval is asked with a card of two buttons; a press comes as card.action.trigger, is
	// answered at once with a line for whoever pressed, and lets the run go on.
	m.text("oc_dm1", "p2p", "ou_u1", "om_in_12", "run guarded curl", nil)
	var approvalID string
	h.wait("an approval card", func() bool {
		for _, c := range m.allCalls() {
			buttons := larkCardButtons(c)
			if len(buttons) == 2 && buttons[0]["k"] == "ap" && buttons[0]["d"] == "a" && buttons[1]["d"] == "d" {
				approvalID = asStr(buttons[0]["id"])
				return approvalID != "" && buttons[1]["id"] == approvalID
			}
		}
		return false
	})
	// A press in another chat does nothing.
	m.press("oc_elsewhere", "ou_u9", map[string]any{"k": "ap", "d": "a", "id": approvalID})
	pressFrame := m.press("oc_dm1", "ou_u1", map[string]any{"k": "ap", "d": "a", "id": approvalID})
	if pressed := h.ack(pressFrame); pressed.Code != 200 || !strings.Contains(pressed.Data, `"toast"`) || pressed.Elapsed > 3*time.Second {
		t.Fatalf("answer to the press = %+v", pressed)
	}
	h.reply("approved command finished")
	h.wait("the approval card to lose its buttons", func() bool {
		for _, c := range m.allCalls() {
			if c.Method == http.MethodPatch && strings.HasPrefix(c.Path, "/im/v1/messages/om_sent_") && len(larkCardButtons(c)) == 0 && len(c.Content) > 0 {
				return true
			}
		}
		return false
	})

	// A question is asked with a button per choice, and a press answers it.
	m.text("oc_dm1", "p2p", "ou_u1", "om_in_13", "ask me", nil)
	var questionID string
	var questionCard larkCall
	h.wait("a question card", func() bool {
		for _, c := range m.allCalls() {
			buttons := larkCardButtons(c)
			if len(buttons) == 2 && buttons[0]["k"] == "aq" {
				questionID, questionCard = asStr(buttons[1]["id"]), c
				return questionID != "" && buttons[0]["i"] == float64(0) && buttons[1]["i"] == float64(1)
			}
		}
		return false
	})
	if text := larkCardText(questionCard); !strings.Contains(text, "Tea or coffee?") || !strings.Contains(text, "2. **Coffee** - Strong") {
		t.Fatalf("question card = %q", text)
	}
	m.press("oc_dm1", "ou_u1", map[string]any{"k": "aq", "id": questionID, "i": 1})
	h.reply("Coffee")
	h.wait("the question card to be settled", func() bool {
		for _, c := range m.callsOf(http.MethodPatch, "") {
			if strings.Contains(c.Raw, "Coffee") && len(larkCardButtons(c)) == 0 {
				return true
			}
		}
		return false
	})

	// A token Lark no longer takes is replaced, and the call made again with the new one.
	m.mu.Lock()
	m.token = "t-token-rotated-by-lark"
	m.mu.Unlock()
	m.text("oc_dm1", "p2p", "ou_u1", "om_in_14", "tag:refresh hello", nil)
	h.reply("lark reply tag:refresh")
	m.mu.Lock()
	tokenCalls = m.tokenCalls
	m.mu.Unlock()
	if tokenCalls != 2 {
		t.Fatalf("%d tenant tokens were asked for, want 2", tokenCalls)
	}

	// An event Lark sends a second time is answered again and handled once.
	again := larkMessageEvent("oc_dm1", "p2p", "ou_u1", "om_in_15", "text", map[string]any{"text": "tag:again hello"}, nil)
	first, second := m.push("event", again, 1, nil), m.push("event", again, 1, nil)
	h.reply("lark reply tag:again")
	h.ack(first)
	h.ack(second)
	time.Sleep(300 * time.Millisecond)
	if n := h.llm.sawCount("tag:again"); n != 1 {
		t.Fatalf("an event sent twice reached the model %d times", n)
	}
	if n := h.llm.sawCount("zzignore"); n != 0 {
		t.Fatalf("%d unaddressed group messages reached the model", n)
	}
	if strings.Contains(h.logs.String(), larkTestAppSecret) {
		t.Fatal("the app secret is in the log")
	}
}

func TestLarkPluginAllowlistAndReconnect(t *testing.T) {
	h := startLark(t, map[string]any{"allowed_chat_ids": "oc_ok1,\noc_ok2"}, nil)
	m := h.mock
	m.text("oc_other", "p2p", "ou_u1", "om_a1", "zzignore not allowed", nil)
	blocked := m.press("oc_other", "ou_u1", map[string]any{"k": "ap", "d": "a", "id": "whatever"})
	m.text("oc_ok1", "p2p", "ou_u1", "om_a2", "tag:allowed one", nil)
	h.reply("lark reply tag:allowed")
	if got := h.ack(blocked); got.Code != 200 || got.Data != "" {
		t.Fatalf("answer to a press outside the allowlist = %+v", got)
	}
	if n := h.llm.sawCount("zzignore"); n != 0 {
		t.Fatalf("%d messages from outside the allowlist reached the model", n)
	}
	// Heartbeat notifications go to the allowed chats when no owner is named.
	if err := livesend.Notify(context.Background(), "lark", "heartbeat note"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	notes := m.messages("heartbeat note")
	if len(notes) != 2 || notes[0].Args["receive_id"] != "oc_ok1" || notes[1].Args["receive_id"] != "oc_ok2" || notes[0].Query != "receive_id_type=chat_id" {
		t.Fatalf("heartbeat notes = %+v", notes)
	}

	// A connection that drops ends run; the runtime starts it again and a new one is opened.
	m.dropSocket()
	h.wait("a second long connection", func() bool { return m.connectionCount() >= 2 && h.lastStatus().State == "online" })
	h.wait("the new connection's ping", func() bool { return m.pingCount() >= 2 })
	m.text("oc_ok2", "p2p", "ou_u1", "om_a3", "tag:again after reconnect", nil)
	h.reply("lark reply tag:again")
}

// What the agent sends without being asked: contacts_send and scheduled jobs go through
// livesend to sendProactive and sendFile.
func TestLarkPluginProactiveSends(t *testing.T) {
	h := startLark(t, map[string]any{"owner_user_ids": "ou_owner"}, nil)
	m := h.mock
	ctx := context.Background()

	if err := livesend.Send(ctx, "lark", "lark:oc_team", "to the **team**"); err != nil {
		t.Fatalf("send to a chat: %v", err)
	}
	if c := h.reply("to the **team**"); c.Path != "/im/v1/messages" || c.Query != "receive_id_type=chat_id" || c.Args["receive_id"] != "oc_team" || c.Args["msg_type"] != "interactive" {
		t.Fatalf("chat send = %+v", c)
	}
	if err := livesend.Send(ctx, "lark", "lark_user:ou_u7", "for you"); err != nil {
		t.Fatalf("send to a person: %v", err)
	}
	if c := h.reply("for you"); c.Query != "receive_id_type=open_id" || c.Args["receive_id"] != "ou_u7" {
		t.Fatalf("person send = %+v", c)
	}
	if uuid := asStr(h.reply("for you").Args["uuid"]); len(uuid) < 16 || len(uuid) > 50 {
		t.Fatalf("message uuid = %q", uuid)
	}
	// contacts_send writes a mention as a text message takes it; a card takes another form.
	if err := livesend.Send(ctx, "lark", "lark:oc_team", `<at user_id="ou_u7">Ada</at> ping, not `+"`<at user_id=\"ou_x\">x</at>`"); err != nil {
		t.Fatalf("send with a mention: %v", err)
	}
	h.reply("<at id=ou_u7></at> ping, not `<at user_id=\"ou_x\">x</at>`")
	if err := livesend.Send(ctx, "lark", "lark:oc team", "x"); err == nil {
		t.Fatal("a malformed target was accepted")
	}

	// A file from outside the file cache (a workspace file contacts_send may send) is uploaded
	// and sent, with its caption after it.
	notes := filepath.Join(t.TempDir(), "notes.pdf")
	if err := os.WriteFile(notes, []byte("workspace notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := livesend.SendFile(ctx, "lark", "lark_user:ou_u7", notes, "notes.pdf", "the notes"); err != nil {
		t.Fatalf("send a workspace file: %v", err)
	}
	uploads := m.callsOf(http.MethodPost, "/im/v1/files")
	if len(uploads) != 1 || uploads[0].Form["file_type"] != "pdf" || uploads[0].Form["file_name"] != "notes.pdf" || uploads[0].File != "workspace notes" {
		t.Fatalf("uploads = %+v", uploads)
	}
	var fileMessage larkCall
	for _, c := range m.callsOf(http.MethodPost, "/im/v1/messages") {
		if c.Args["msg_type"] == "file" {
			fileMessage = c
		}
	}
	if fileMessage.Query != "receive_id_type=open_id" || fileMessage.Args["receive_id"] != "ou_u7" || !strings.HasPrefix(asStr(fileMessage.Content["file_key"]), "file_key_") {
		t.Fatalf("file message = %+v", fileMessage)
	}
	h.reply("the notes")

	// Heartbeat notifications go to the owners.
	if err := livesend.Notify(ctx, "lark", "heartbeat note"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if c := h.reply("heartbeat note"); c.Query != "receive_id_type=open_id" || c.Args["receive_id"] != "ou_owner" {
		t.Fatalf("heartbeat note = %+v", c)
	}
}

// The module's functions one by one: what each asks of the Open API.
func TestLarkPluginSendFunctions(t *testing.T) {
	plugin := loadLarkPlugin(t)
	m := newLarkMock(t)
	cacheDir := t.TempDir()
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:        plugin,
		Config:        map[string]any{"app_id": larkTestAppID, "app_secret": larkTestAppSecret, "base_url": m.baseURL()},
		RedactSecrets: []string{larkTestAppSecret},
		FileCacheDir:  cacheDir,
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	defer host.Close()
	ctx := context.Background()
	call := func(hook string, req map[string]any) map[string]any {
		t.Helper()
		out := map[string]any{}
		if err := host.CallHook(ctx, hook, req, &out); err != nil {
			t.Fatalf("%s: %v", hook, err)
		}
		return out
	}
	last := func() larkCall {
		t.Helper()
		calls := m.allCalls()
		return calls[len(calls)-1]
	}

	// A card that Lark refuses is sent as plain text, and later edits keep to text.
	sent := call("sendText", map[string]any{"chatId": "oc_c1", "text": "first"})
	if id := asStr(sent["messageId"]); !strings.HasPrefix(id, "om_sent_") {
		t.Fatalf("sendText = %v", sent)
	}
	cardID := asStr(sent["messageId"])
	call("editText", map[string]any{"chatId": "oc_c1", "messageId": cardID, "text": "first, edited"})
	if c := last(); c.Method != http.MethodPatch || c.Path != "/im/v1/messages/"+cardID || larkCardText(c) != "first, edited" {
		t.Fatalf("card edit = %+v", c)
	}
	m.mu.Lock()
	m.refuseCards = true
	m.mu.Unlock()
	plain := call("sendText", map[string]any{"chatId": "oc_c1", "text": "second"})
	if c := last(); c.Args["msg_type"] != "text" || c.Content["text"] != "second" {
		t.Fatalf("fallback message = %+v", c)
	}
	call("editText", map[string]any{"chatId": "oc_c1", "messageId": plain["messageId"], "text": "second, edited"})
	if c := last(); c.Method != http.MethodPut || c.Args["msg_type"] != "text" || c.Content["text"] != "second, edited" {
		t.Fatalf("text edit = %+v", c)
	}
	call("deleteMessage", map[string]any{"chatId": "oc_c1", "messageId": cardID})
	if c := last(); c.Method != http.MethodDelete || c.Path != "/im/v1/messages/"+cardID {
		t.Fatalf("delete = %+v", c)
	}

	// Reactions: a Unicode emoji by its type, a type as it is, anything else refused.
	for emoji, want := range map[string]string{"❤️": "HEART", "OnIt": "OnIt", ":thumbsup:": "THUMBSUP"} {
		call("addReaction", map[string]any{"chatId": "oc_c1", "messageId": "om_x", "emoji": emoji})
		if c := last(); !strings.Contains(c.Raw, `"emoji_type":"`+want+`"`) {
			t.Fatalf("reaction %q = %s, want %s", emoji, c.Raw, want)
		}
	}
	if err := host.CallHook(ctx, "addReaction", map[string]any{"chatId": "oc_c1", "messageId": "om_x", "emoji": "🦑"}, nil); err == nil {
		t.Fatal("an emoji Lark has no type for was accepted")
	}

	// A picture Lark will not take as an image still arrives, as a file.
	photo := filepath.Join(cacheDir, "huge.png")
	if err := os.WriteFile(photo, []byte("PNGDATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.refuseImage = true
	m.mu.Unlock()
	call("sendFile", map[string]any{"chatId": "oc_c1", "path": photo, "name": "huge.png", "as": "photo"})
	if c := last(); c.Args["msg_type"] != "file" || !strings.HasPrefix(asStr(c.Content["file_key"]), "file_key_") {
		t.Fatalf("refused photo was sent as %+v", c)
	}

	var targets []string
	if err := host.CallHook(ctx, "notifyTargets", nil, &targets); err != nil || len(targets) != 0 {
		t.Fatalf("notifyTargets without owners or allowed chats = %v, %v", targets, err)
	}
}

func TestLarkPluginNotConfiguredAndRefused(t *testing.T) {
	plugin := loadLarkPlugin(t)
	for _, tc := range []struct {
		name        string
		config      map[string]any
		endpointErr int
		state       string
		detail      string
		wantRetry   int
		wantErr     string
	}{
		{name: "nothing set", config: map[string]any{}, state: "not_configured", detail: "app_id and app_secret", wantRetry: 60000},
		{name: "no secret", config: map[string]any{"app_id": larkTestAppID}, state: "not_configured", detail: "app_secret", wantRetry: 60000},
		{name: "wrong secret", config: map[string]any{"app_id": larkTestAppID, "app_secret": "wrong-secret"}, state: "offline", detail: "app secret invalid", wantErr: "code 10014"},
		{name: "long connection refused", config: map[string]any{"app_id": larkTestAppID, "app_secret": larkTestAppSecret}, endpointErr: 514, state: "offline", detail: "code 514", wantErr: "code 514"},
		{name: "long connection busy", config: map[string]any{"app_id": larkTestAppID, "app_secret": larkTestAppSecret}, endpointErr: 1, state: "connecting", wantErr: "code 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newLarkMock(t)
			m.endpointErr = tc.endpointErr
			var mu sync.Mutex
			var statuses []StatusReport
			tc.config["base_url"] = m.baseURL()
			host, err := startJSHost(context.Background(), jsHostOptions{
				Plugin:        plugin,
				Config:        tc.config,
				RedactSecrets: []string{larkTestAppSecret, "wrong-secret"},
				FileCacheDir:  t.TempDir(),
				OnStatus: func(st StatusReport) {
					mu.Lock()
					statuses = append(statuses, st)
					mu.Unlock()
				},
			})
			if err != nil {
				t.Fatalf("startJSHost: %v", err)
			}
			defer host.Close()
			var res RunHookResult
			runErr := host.CallHook(context.Background(), "run", nil, &res)
			if tc.wantErr == "" {
				if runErr != nil {
					t.Fatalf("run: %v", runErr)
				}
				if res.RetryAfterMS != tc.wantRetry {
					t.Fatalf("retryAfterMs = %d, want %d", res.RetryAfterMS, tc.wantRetry)
				}
			} else if runErr == nil || !strings.Contains(runErr.Error(), tc.wantErr) {
				t.Fatalf("run err = %v, want containing %q", runErr, tc.wantErr)
			} else if strings.Contains(runErr.Error(), "secret-") || strings.Contains(runErr.Error(), larkTestAppSecret) {
				t.Fatalf("run error names the secret: %q", runErr.Error())
			}
			mu.Lock()
			defer mu.Unlock()
			last := statuses[len(statuses)-1]
			if last.State != tc.state || !strings.Contains(last.Detail, tc.detail) {
				t.Fatalf("status = %+v, want state=%q detail~=%q", last, tc.state, tc.detail)
			}
			if m.connectionCount() != 0 {
				t.Fatal("a long connection was opened")
			}
		})
	}
}
