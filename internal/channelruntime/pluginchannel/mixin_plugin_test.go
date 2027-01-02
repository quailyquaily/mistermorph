package pluginchannel

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/mixinapi"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

const (
	mixinBotID       = "773e5e77-4107-45c2-b648-8fc722ed77f5"
	mixinBotSession  = "a34c07a9-755d-4b54-94c5-e45e9a2dd43e"
	mixinBotIdentity = "7000101"
	// Alice has two devices, Bob has no encrypted device sessions yet, Carol one device.
	mixinAlice = "11111111-1111-4111-8111-111111111111"
	mixinBob   = "22222222-2222-4222-8222-222222222222"
	mixinCarol = "33333333-3333-4333-8333-333333333333"
	mixinGroup = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
)

var mixinBotSeed = bytes.Repeat([]byte{0x42}, ed25519.SeedSize)

func mixinTestKeystore() string {
	return fmt.Sprintf(`{"app_id":%q,"session_id":%q,"session_private_key":%q}`, mixinBotID, mixinBotSession, hex.EncodeToString(mixinBotSeed))
}

// mixinDevice makes the credentials of one device session of a user, from a number.
func mixinDevice(t testing.TB, userID string, n byte) mixinapi.Credentials {
	t.Helper()
	sessionID := fmt.Sprintf("%02x000000-0000-4000-8000-%s", n, strings.ReplaceAll(userID, "-", "")[:12])
	creds, err := mixinapi.ParseCredentials(userID, sessionID, hex.EncodeToString(bytes.Repeat([]byte{n}, ed25519.SeedSize)))
	if err != nil {
		t.Fatalf("device credentials: %v", err)
	}
	return creds
}

type mixinUser struct {
	identity       string
	name           string
	isBot          bool
	legacyBot      bool
	overrideUserID string
	// devices are the user's encrypted sessions; none means the user has not opened the bot yet.
	devices     []mixinapi.Credentials
	rawSessions []mixinapi.Session
}

type mixinConversation struct {
	category     string
	name         string
	participants []string
}

// mixinPosted is one message the plugin sent, as Mixin took it.
type mixinPosted struct {
	Path         string // "/messages" or "/encrypted_messages"
	Conversation string
	Recipient    string
	MessageID    string
	Category     string
	Quote        string
	// Text is the message's data, decrypted with the recipient's own key when it was sealed.
	Text string
}

// mixinMock is Mixin as the plugin sees it, on this machine: the API it calls, each request's
// token checked as Mixin checks it, the Blaze WebSocket, and the storage attachments go to.
type mixinMock struct {
	t        *testing.T
	srv      *httptest.Server
	upgrader websocket.Upgrader
	bot      mixinapi.Credentials
	botKey   ed25519.PublicKey
	botCurve string

	mu               sync.Mutex
	botNameSet       bool
	botName          string
	botAvatar        string
	botAppID         string
	users            map[string]*mixinUser
	conversations    map[string]mixinConversation
	requests         []string
	authFailures     []string
	tokens           map[string]bool
	posted           []mixinPosted
	messageAttempts  []mixinPosted
	failedSeals      int
	failSends        int
	failAllSends     bool
	failAllReadUsers bool
	created          []string
	pending          []map[string]any
	acked            map[string]string
	listPending      int
	connections      int
	subprotocols     [][]string
	textFrames       int
	uploads          map[string][]byte
	uploadHeaders    map[string]http.Header
	views            map[string][]byte
	stickers         map[string]string // asset_type by sticker_id; the picture is in views
	viewReads        []string
	seq              int

	wsMu   sync.Mutex
	wsConn *websocket.Conn
}

func newMixinMock(t *testing.T) *mixinMock {
	t.Helper()
	bot, err := mixinapi.ParseCredentials(mixinBotID, mixinBotSession, hex.EncodeToString(mixinBotSeed))
	if err != nil {
		t.Fatal(err)
	}
	curve, err := bot.SessionPublicKey()
	if err != nil {
		t.Fatal(err)
	}
	m := &mixinMock{
		t:        t,
		upgrader: websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, Subprotocols: []string{"Mixin-Blaze-1"}},
		bot:      bot,
		botKey:   ed25519.NewKeyFromSeed(mixinBotSeed).Public().(ed25519.PublicKey),
		botCurve: curve,
		users: map[string]*mixinUser{
			mixinAlice: {identity: "7000201", name: "Alice", devices: []mixinapi.Credentials{mixinDevice(t, mixinAlice, 0xb1), mixinDevice(t, mixinAlice, 0xa1)}},
			mixinBob:   {identity: "7000202", name: "Bob"},
			mixinCarol: {identity: "7000203", name: "Carol", devices: []mixinapi.Credentials{mixinDevice(t, mixinCarol, 0xc1)}},
		},
		conversations: map[string]mixinConversation{},
		tokens:        map[string]bool{},
		acked:         map[string]string{},
		uploads:       map[string][]byte{},
		uploadHeaders: map[string]http.Header{},
		views:         map[string][]byte{},
		stickers:      map[string]string{},
	}
	for _, userID := range []string{mixinAlice, mixinBob} {
		m.conversations[m.direct(userID)] = mixinConversation{category: "CONTACT", participants: []string{mixinBotID, userID}}
	}
	m.conversations[mixinGroup] = mixinConversation{category: "GROUP", name: "Lab", participants: []string{mixinBotID, mixinAlice, mixinCarol}}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(func() {
		m.wsMu.Lock()
		if m.wsConn != nil {
			_ = m.wsConn.Close()
		}
		m.wsMu.Unlock()
		m.srv.Close()
	})
	return m
}

// direct is the conversation of the bot and a user, as internal/mixinapi computes it.
func (m *mixinMock) direct(userID string) string {
	m.t.Helper()
	id, err := mixinapi.UniqueConversationID(mixinBotID, userID)
	if err != nil {
		m.t.Fatal(err)
	}
	return id
}

func (m *mixinMock) blazeURL() string { return "ws" + strings.TrimPrefix(m.srv.URL, "http") + "/" }

// checkToken checks a request's token as Mixin does: an EdDSA JWT of the bot's session, signed
// with its key, over this very method, path and body, used once.
func (m *mixinMock) checkToken(r *http.Request, body []byte) error {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return errors.New("no bearer token")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return errors.New("token is not a JWT")
	}
	var header struct{ Alg, Typ string }
	rawHeader, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(rawHeader, &header) != nil || header.Alg != "EdDSA" || header.Typ != "JWT" {
		return fmt.Errorf("token header %q", rawHeader)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(m.botKey, []byte(parts[0]+"."+parts[1]), signature) {
		return errors.New("token signature does not verify")
	}
	var claims struct {
		UID, SID, JTI, SIG, SCP string
		IAT, EXP                int64
	}
	rawClaims, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(rawClaims, &claims) != nil {
		return fmt.Errorf("token claims %q", rawClaims)
	}
	now := time.Now().Unix()
	digest := sha256.Sum256(append([]byte(r.Method+r.URL.RequestURI()), body...))
	switch {
	case claims.UID != mixinBotID || claims.SID != mixinBotSession:
		return fmt.Errorf("token is of %s/%s", claims.UID, claims.SID)
	case claims.SCP != "FULL":
		return fmt.Errorf("token scope %q", claims.SCP)
	case claims.IAT > now+5 || claims.EXP <= now || claims.EXP-claims.IAT != 300:
		return fmt.Errorf("token times iat=%d exp=%d", claims.IAT, claims.EXP)
	case claims.SIG != hex.EncodeToString(digest[:]):
		return fmt.Errorf("token sig is not of %s %s", r.Method, r.URL.RequestURI())
	case !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(claims.JTI):
		return fmt.Errorf("token jti %q", claims.JTI)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tokens[claims.JTI] {
		return fmt.Errorf("token %s was used before", claims.JTI)
	}
	m.tokens[claims.JTI] = true
	return nil
}

func (m *mixinMock) userView(userID string) map[string]any {
	user := m.users[userID]
	reportedID := userID
	if user.overrideUserID != "" {
		reportedID = user.overrideUserID
	}
	out := map[string]any{"type": "user", "user_id": reportedID, "identity_number": user.identity, "full_name": user.name}
	if user.legacyBot {
		out["app_id"] = userID
	} else if user.isBot {
		out["app"] = map[string]any{"app_id": userID}
	}
	return out
}

func (m *mixinMock) sessionsOf(userID string) []mixinapi.Session {
	var out []mixinapi.Session
	if user := m.users[userID]; user != nil {
		if len(user.rawSessions) > 0 {
			return append(out, user.rawSessions...)
		}
		for _, device := range user.devices {
			key, _ := device.SessionPublicKey()
			out = append(out, mixinapi.Session{UserID: userID, SessionID: device.SessionID, PublicKey: key})
		}
	}
	return out
}

func (m *mixinMock) handle(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if id, ok := strings.CutPrefix(path, "/upload/"); ok {
		// The storage an attachment is uploaded to: no Mixin token goes there.
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		if r.Method != http.MethodPut || r.Header.Get("Authorization") != "" {
			m.authFailures = append(m.authFailures, "upload "+r.Method+" with Authorization "+r.Header.Get("Authorization"))
		}
		m.uploads[id], m.uploadHeaders[id] = body, r.Header.Clone()
		m.mu.Unlock()
		return
	}
	if id, ok := strings.CutPrefix(path, "/view/"); ok {
		m.mu.Lock()
		body, found := m.views[id]
		m.viewReads = append(m.viewReads, id)
		if !found {
			body, found = m.uploads[id]
		}
		m.mu.Unlock()
		if !found {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
		return
	}
	body, _ := io.ReadAll(r.Body)
	if err := m.checkToken(r, body); err != nil {
		m.mu.Lock()
		m.authFailures = append(m.authFailures, r.Method+" "+r.URL.RequestURI()+": "+err.Error())
		m.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"status": 202, "code": 401, "description": "Unauthorized, maybe invalid token."}})
		return
	}
	if path == "/" && websocket.IsWebSocketUpgrade(r) {
		m.serveBlaze(w, r)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, r.Method+" "+r.URL.RequestURI())
	data := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	notFound := func() {
		// Mixin answers 200 and says what went wrong in the body.
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"status": 404, "code": 404, "description": "The endpoint is not found."}})
	}
	switch {
	case r.Method == http.MethodGet && path == "/me":
		name := "Morph Bot"
		if m.botNameSet {
			name = m.botName
		}
		appID := mixinBotID
		if m.botAppID != "" {
			appID = m.botAppID
		}
		me := map[string]any{"type": "user", "user_id": mixinBotID, "identity_number": mixinBotIdentity, "full_name": name, "app": map[string]any{"app_id": appID}}
		if m.botAvatar != "" {
			me["avatar_url"] = m.botAvatar
		}
		data(me)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/users/"):
		if m.failAllReadUsers {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"status": 500, "code": 500, "description": "Internal Server Error."}})
			return
		}
		userID := strings.TrimPrefix(path, "/users/")
		if m.users[userID] == nil {
			notFound()
			return
		}
		data(m.userView(userID))
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/search/"):
		for userID, user := range m.users {
			if user.identity == strings.TrimPrefix(path, "/search/") {
				data(m.userView(userID))
				return
			}
		}
		notFound()
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/conversations/"):
		id := strings.TrimPrefix(path, "/conversations/")
		conversation, ok := m.conversations[id]
		if !ok {
			notFound()
			return
		}
		data(m.conversationView(id, conversation))
	case r.Method == http.MethodPost && path == "/conversations":
		var req struct {
			ConversationID string `json:"conversation_id"`
			Category       string `json:"category"`
			Participants   []struct {
				UserID string `json:"user_id"`
			} `json:"participants"`
		}
		if json.Unmarshal(body, &req) != nil || len(req.Participants) != 1 {
			notFound()
			return
		}
		m.created = append(m.created, req.ConversationID)
		conversation := mixinConversation{category: req.Category, participants: []string{mixinBotID, req.Participants[0].UserID}}
		m.conversations[req.ConversationID] = conversation
		data(m.conversationView(req.ConversationID, conversation))
	case r.Method == http.MethodPost && path == "/sessions/fetch":
		var ids []string
		_ = json.Unmarshal(body, &ids)
		sessions := []mixinapi.Session{}
		for _, id := range ids {
			sessions = append(sessions, m.sessionsOf(id)...)
		}
		data(sessions)
	case r.Method == http.MethodPost && path == "/messages":
		var messages []mixinapi.MessageRequest
		_ = json.Unmarshal(body, &messages)
		var decoded []mixinPosted
		for _, message := range messages {
			raw, err := base64.RawURLEncoding.DecodeString(message.DataBase64)
			if err != nil {
				m.authFailures = append(m.authFailures, "POST /messages data is not unpadded URL-safe base64: "+message.DataBase64)
			}
			item := mixinPosted{Path: path, Conversation: message.ConversationID, Recipient: message.RecipientID, MessageID: message.MessageID, Category: message.Category, Quote: message.QuoteMessageID, Text: string(raw)}
			m.messageAttempts = append(m.messageAttempts, item)
			decoded = append(decoded, item)
		}
		if m.failAllSends || m.failSends > 0 {
			if m.failSends > 0 {
				m.failSends--
			}
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"status": 500, "code": 500, "description": "Internal Server Error."}})
			return
		}
		m.posted = append(m.posted, decoded...)
		data([]any{})
	case r.Method == http.MethodPost && path == "/encrypted_messages":
		if m.failAllSends || m.failSends > 0 {
			if m.failSends > 0 {
				m.failSends--
			}
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"status": 500, "code": 500, "description": "Internal Server Error."}})
			return
		}
		var messages []struct {
			mixinapi.MessageRequest
			Checksum          string `json:"checksum"`
			RecipientSessions []struct {
				SessionID string `json:"session_id"`
			} `json:"recipient_sessions"`
		}
		_ = json.Unmarshal(body, &messages)
		responses := []mixinapi.EncryptedMessageResponse{}
		for _, message := range messages {
			sessions := m.sessionsOf(message.RecipientID)
			sort.Slice(sessions, func(i, j int) bool { return sessions[i].SessionID < sessions[j].SessionID })
			var named []string
			for _, session := range message.RecipientSessions {
				named = append(named, session.SessionID)
			}
			var current []string
			for _, session := range sessions {
				current = append(current, session.SessionID)
			}
			response := mixinapi.EncryptedMessageResponse{Type: "message", MessageID: message.MessageID, RecipientID: message.RecipientID, State: "SUCCESS"}
			// The checksum is the one internal/mixinapi computes for the same sessions.
			if message.Checksum != mixinapi.SessionChecksum(sessions) || strings.Join(named, ",") != strings.Join(current, ",") {
				m.failedSeals++
				response.State, response.Sessions = "FAILED", sessions
				responses = append(responses, response)
				continue
			}
			// Every device of the recipient opens the message, with the Go implementation.
			text := ""
			for i, device := range m.users[message.RecipientID].devices {
				opened, err := device.DecryptMessageData(message.DataBase64)
				if err != nil {
					m.authFailures = append(m.authFailures, fmt.Sprintf("message %s does not open for device %d of %s: %v", message.MessageID, i, message.RecipientID, err))
					continue
				}
				raw, _ := base64.RawURLEncoding.DecodeString(opened)
				if i > 0 && string(raw) != text {
					m.authFailures = append(m.authFailures, "devices read different messages")
				}
				text = string(raw)
			}
			m.posted = append(m.posted, mixinPosted{Path: path, Conversation: message.ConversationID, Recipient: message.RecipientID, MessageID: message.MessageID, Category: message.Category, Quote: message.QuoteMessageID, Text: text})
			responses = append(responses, response)
		}
		data(responses)
	case r.Method == http.MethodPost && path == "/attachments":
		m.seq++
		id := fmt.Sprintf("0a000000-0000-4000-8000-%012d", m.seq)
		data(map[string]any{"type": "attachment", "attachment_id": id, "upload_url": m.srv.URL + "/upload/" + id, "view_url": m.srv.URL + "/view/" + id, "headers": map[string]string{"x-amz-acl": "public-read"}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/stickers/"):
		id := strings.TrimPrefix(path, "/stickers/")
		assetType, known := m.stickers[id]
		if !known {
			notFound()
			return
		}
		data(map[string]any{"type": "sticker", "sticker_id": id, "name": "wave", "asset_url": m.srv.URL + "/view/" + id, "asset_type": assetType, "asset_width": 3, "asset_height": 2})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/attachments/"):
		id := strings.TrimPrefix(path, "/attachments/")
		data(map[string]any{"type": "attachment", "attachment_id": id, "view_url": m.srv.URL + "/view/" + id})
	default:
		notFound()
	}
}

func (m *mixinMock) conversationView(id string, conversation mixinConversation) map[string]any {
	participants := []map[string]any{}
	for _, userID := range conversation.participants {
		participants = append(participants, map[string]any{"type": "participant", "user_id": userID, "role": ""})
	}
	return map[string]any{"type": "conversation", "conversation_id": id, "category": conversation.category, "name": conversation.name, "participants": participants}
}

func mixinGzip(v any) []byte {
	raw, _ := json.Marshal(v)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	return buf.Bytes()
}

func (m *mixinMock) writeFrame(v any) {
	m.wsMu.Lock()
	defer m.wsMu.Unlock()
	if m.wsConn != nil {
		_ = m.wsConn.WriteMessage(websocket.BinaryMessage, mixinGzip(v))
	}
}

func (m *mixinMock) serveBlaze(w http.ResponseWriter, r *http.Request) {
	var requested []string
	for _, line := range r.Header.Values("Sec-WebSocket-Protocol") {
		for name := range strings.SplitSeq(line, ",") {
			requested = append(requested, strings.TrimSpace(name))
		}
	}
	conn, err := m.upgrader.Upgrade(w, r)
	if err != nil {
		return
	}
	m.wsMu.Lock()
	m.wsConn = conn
	m.wsMu.Unlock()
	m.mu.Lock()
	m.connections++
	m.subprotocols = append(m.subprotocols, requested)
	m.mu.Unlock()
	for {
		kind, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			m.mu.Lock()
			m.textFrames++
			m.mu.Unlock()
			continue
		}
		var frame struct {
			ID     string `json:"id"`
			Action string `json:"action"`
			Params struct {
				MessageID string `json:"message_id"`
				Status    string `json:"status"`
			} `json:"params"`
		}
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			m.mu.Lock()
			m.textFrames++
			m.mu.Unlock()
			continue
		}
		plain, _ := io.ReadAll(zr)
		if json.Unmarshal(plain, &frame) != nil {
			continue
		}
		switch frame.Action {
		case "LIST_PENDING_MESSAGES":
			m.mu.Lock()
			m.listPending++
			pending := append([]map[string]any(nil), m.pending...)
			m.mu.Unlock()
			m.writeFrame(map[string]any{"id": frame.ID, "action": frame.Action})
			for _, view := range pending {
				m.writeFrame(map[string]any{"id": frame.ID, "action": "CREATE_MESSAGE", "data": view})
			}
		case "ACKNOWLEDGE_MESSAGE_RECEIPT":
			m.mu.Lock()
			m.acked[frame.Params.MessageID] = frame.Params.Status
			kept := m.pending[:0]
			for _, view := range m.pending {
				if view["message_id"] != frame.Params.MessageID {
					kept = append(kept, view)
				}
			}
			m.pending = kept
			m.mu.Unlock()
			m.writeFrame(map[string]any{"id": frame.ID, "action": frame.Action})
		}
	}
}

// push sends the bot one message over Blaze, and keeps it pending until it is acknowledged.
// It returns the message's ID.
func (m *mixinMock) push(conversationID, userID, category, dataBase64 string, more map[string]any) string {
	m.t.Helper()
	m.mu.Lock()
	m.seq++
	id := fmt.Sprintf("0b000000-0000-4000-8000-%012d", m.seq)
	view := map[string]any{
		"type": "message", "conversation_id": conversationID, "user_id": userID, "message_id": id,
		"category": category, "data_base64": dataBase64, "status": "SENT", "source": "CREATE_MESSAGE",
		"created_at": time.Now().UTC().Format(time.RFC3339),
	}
	for k, v := range more {
		view[k] = v
	}
	m.pending = append(m.pending, view)
	m.mu.Unlock()
	m.writeFrame(map[string]any{"id": id, "action": "CREATE_MESSAGE", "data": view})
	return id
}

// plain is a message from a client that does not encrypt.
func (m *mixinMock) plain(conversationID, userID, kind string, data []byte, more map[string]any) string {
	m.t.Helper()
	return m.push(conversationID, userID, "PLAIN_"+kind, base64.StdEncoding.EncodeToString(data), more)
}

// sealed is a message a user's device sealed for the bot's session with internal/mixinapi.
func (m *mixinMock) sealed(conversationID, userID, kind string, data []byte, more map[string]any) string {
	m.t.Helper()
	m.mu.Lock()
	device := m.users[userID].devices[0]
	m.mu.Unlock()
	envelope, err := device.EncryptMessageData(base64.RawURLEncoding.EncodeToString(data), []mixinapi.Session{{UserID: mixinBotID, SessionID: mixinBotSession, PublicKey: m.botCurve}})
	if err != nil {
		m.t.Fatalf("seal for the bot: %v", err)
	}
	return m.push(conversationID, userID, "ENCRYPTED_"+kind, envelope, more)
}

func (m *mixinMock) postedTo(conversationID, containing string) []mixinPosted {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []mixinPosted
	for _, p := range m.posted {
		if p.Conversation == conversationID && strings.Contains(p.Text, containing) {
			out = append(out, p)
		}
	}
	return out
}

func (m *mixinMock) requestsOf(prefix string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, r := range m.requests {
		if strings.HasPrefix(r, prefix) {
			out = append(out, r)
		}
	}
	return out
}

func (m *mixinMock) ackOf(messageID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.acked[messageID]
}

// mixinTestLLM answers like a model would for each of the test's messages.
type mixinTestLLM struct {
	report, picture, voice string
	mu                     sync.Mutex
	seen                   []string
}

func (l *mixinTestLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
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
	tool := func(name string, args map[string]any) (llm.Result, error) {
		return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-" + name, Name: name, Arguments: args}}}, nil
	}
	switch {
	case toolResult != "" && strings.Contains(userText, "run guarded curl"):
		return final("approved command finished")
	case toolResult != "":
		return final("tools finished: " + toolResult)
	case strings.Contains(userText, "send the report"):
		return tool("send_file", map[string]any{"path": l.report, "name": "report.txt"})
	case strings.Contains(userText, "send the picture"):
		return tool("send_photo", map[string]any{"path": l.picture})
	case strings.Contains(userText, "send the voice"):
		return tool("send_voice", map[string]any{"path": l.voice})
	case strings.Contains(userText, "run guarded curl"):
		return tool("bash", map[string]any{"command": "curl -s https://example.com/hook"})
	}
	for _, tag := range []string{"one", "two", "three", "four", "five", "six"} {
		if strings.Contains(userText, "tag:"+tag) {
			return final("mixin reply tag:" + tag)
		}
	}
	return final(fmt.Sprintf("mixin reply (images=%d)", images))
}

func (l *mixinTestLLM) Evaluate(context.Context, llm.EvaluateRequest) (*llm.EvaluateResult, error) {
	return nil, llm.ErrEvaluateUnsupported
}

func (l *mixinTestLLM) sawCount(containing string) int {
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

type mixinHarness struct {
	t        *testing.T
	mock     *mixinMock
	llm      *mixinTestLLM
	cacheDir string
	stateDir string
	dataDir  string // the plugin's own folder: host.storage is kept there
	logs     *syncBuffer

	mu       sync.Mutex
	statuses []StatusReport
}

func loadMixinPlugin(t *testing.T) *plugins.Plugin {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-mixin"))
	if err != nil {
		t.Fatal(err)
	}
	if report := plugins.Validate(root); !report.OK() {
		t.Fatalf("plugins.Validate(channel-mixin): %+v", report.Problems)
	}
	plugin, err := plugins.Load(root, plugins.LoadOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("plugins.Load: %v", err)
	}
	if plugin.Channel == nil || plugin.Channel.ID != "mixin" {
		t.Fatalf("channel = %+v", plugin.Channel)
	}
	return plugin
}

func mixinTestPNG(t testing.TB) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// startMixin runs the built-in Mixin plugin against a mock Mixin, with config over the keystore
// and the mock's addresses, and waits until it is online.
func startMixin(t *testing.T, config map[string]any) *mixinHarness {
	t.Helper()
	return startMixinWithMock(t, newMixinMock(t), config)
}

func startMixinWithMock(t *testing.T, mock *mixinMock, config map[string]any) *mixinHarness {
	t.Helper()
	plugin := loadMixinPlugin(t)
	h := &mixinHarness{t: t, mock: mock, cacheDir: t.TempDir(), stateDir: t.TempDir(), dataDir: plugin.DataDir, logs: &syncBuffer{}}
	h.llm = &mixinTestLLM{
		report:  filepath.Join(h.cacheDir, "report.txt"),
		picture: filepath.Join(h.cacheDir, "picture.png"),
		voice:   filepath.Join(h.cacheDir, "voice.ogg"),
	}
	for path, body := range map[string][]byte{h.llm.report: []byte("REPORT_BODY_OK"), h.llm.picture: mixinTestPNG(t), h.llm.voice: []byte("OggS-voice")} {
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	guardDir := filepath.Join(h.stateDir, "guard")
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
		RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": h.stateDir, "file_cache_dir": h.cacheDir}),
	}}

	cfg := map[string]any{"keystore_json": mixinTestKeystore(), "api_base_url": h.mock.srv.URL, "blaze_url": h.mock.blazeURL(), "delivery_retry_ms": 20}
	for k, v := range config {
		cfg[k] = v
	}
	keystore, _ := cfg["keystore_json"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:        plugin,
			Config:        cfg,
			RedactSecrets: mixinlegacy.RedactSecrets(keystore),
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
		// Whatever the test did, every request carried a token Mixin would take, and every sealed
		// message opened with the Go implementation.
		h.mock.mu.Lock()
		defer h.mock.mu.Unlock()
		if len(h.mock.authFailures) > 0 {
			t.Errorf("the mock refused:\n%s", strings.Join(h.mock.authFailures, "\n"))
		}
		if h.mock.textFrames > 0 {
			t.Errorf("%d Blaze frames were not gzipped binary frames", h.mock.textFrames)
		}
		if strings.Contains(h.logs.String(), hex.EncodeToString(mixinBotSeed)) {
			t.Error("the logs hold the bot's private key")
		}
	})
	h.wait("the plugin to be online", func() bool {
		h.mock.mu.Lock()
		defer h.mock.mu.Unlock()
		return h.mock.connections >= 1 && h.mock.listPending >= 1
	})
	h.wait("the online status", func() bool { return h.lastStatus().State == "online" })
	return h
}

func (h *mixinHarness) lastStatus() StatusReport {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.statuses) == 0 {
		return StatusReport{}
	}
	return h.statuses[len(h.statuses)-1]
}

func (h *mixinHarness) wait(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	h.mock.mu.Lock()
	var posted []string
	for _, p := range h.mock.posted {
		posted = append(posted, fmt.Sprintf("%s %s to %s in %s: %q", p.Path, p.Category, p.Recipient, p.Conversation, p.Text))
	}
	state := fmt.Sprintf("requests:\n%s\nposted:\n%s\nrefused:\n%s", strings.Join(h.mock.requests, "\n"), strings.Join(posted, "\n"), strings.Join(h.mock.authFailures, "\n"))
	h.mock.mu.Unlock()
	h.t.Fatalf("timed out waiting for %s\n%s\nlogs:\n%s", what, state, h.logs.String())
}

// reply waits for a message in a conversation whose text contains containing.
func (h *mixinHarness) reply(conversationID, containing string) mixinPosted {
	h.t.Helper()
	var found mixinPosted
	h.wait(fmt.Sprintf("a message in %s containing %q", conversationID, containing), func() bool {
		posts := h.mock.postedTo(conversationID, containing)
		if len(posts) == 0 {
			return false
		}
		found = posts[len(posts)-1]
		return true
	})
	return found
}

// settled waits until the plugin has stopped writing what it keeps (host.storage): the record of
// a message it sent is written after Mixin took the message, and a test that ends on the message
// alone could lose its folder under that write.
func (h *mixinHarness) settled() {
	h.t.Helper()
	path := filepath.Join(h.dataDir, "channel_state.json")
	last, since := "", time.Now()
	h.wait("the plugin's storage to settle", func() bool {
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != last {
			last, since = string(raw), time.Now()
			return false
		}
		return last != "" && time.Since(since) >= 300*time.Millisecond
	})
}

func (h *mixinHarness) acked(messageID string) {
	h.t.Helper()
	h.wait("message "+messageID+" to be acknowledged", func() bool { return h.mock.ackOf(messageID) == "READ" })
}

func TestMixinPluginEndToEnd(t *testing.T) {
	h := startMixin(t, nil)
	m := h.mock
	dmAlice, dmBob := m.direct(mixinAlice), m.direct(mixinBob)

	// The connection: the Blaze subprotocol, a signed handshake, the pending messages asked for.
	if st := h.lastStatus(); st.Account != "Morph Bot ("+mixinBotIdentity+")" {
		t.Fatalf("status = %+v", st)
	}
	m.mu.Lock()
	protocols := m.subprotocols[0]
	m.mu.Unlock()
	if len(protocols) != 1 || protocols[0] != "Mixin-Blaze-1" {
		t.Fatalf("Blaze subprotocols = %v", protocols)
	}

	// A direct message sealed by Alice's device with the Go implementation is read, and the answer
	// is sealed for both of her devices: each opens it with the Go implementation (in the mock).
	first := m.sealed(dmAlice, mixinAlice, "TEXT", []byte("hello bot tag:one"), nil)
	answer := h.reply(dmAlice, "mixin reply tag:one")
	if answer.Path != "/encrypted_messages" || answer.Category != "ENCRYPTED_TEXT" || answer.Recipient != mixinAlice {
		t.Fatalf("answer to an encrypted message = %+v", answer)
	}
	h.acked(first)
	if h.llm.sawCount("hello bot tag:one") != 1 {
		t.Fatalf("the model saw the message %d times", h.llm.sawCount("hello bot tag:one"))
	}
	if fetches := m.requestsOf("POST /sessions/fetch"); len(fetches) != 1 {
		t.Fatalf("sessions were fetched %d times", len(fetches))
	}

	// A human PLAIN_* sender is never delivered to the agent; instead, they receive a directed APP_CARD.
	second := m.plain(dmBob, mixinBob, "TEXT", []byte("plain hello tag:two"), nil)
	plainCard := h.reply(dmBob, "mixin://apps/"+mixinBotID)
	if plainCard.Path != "/messages" || plainCard.Category != "APP_CARD" || plainCard.Recipient != mixinBob {
		t.Fatalf("answer to a plain message = %+v", plainCard)
	}
	h.acked(second)
	if h.llm.sawCount("tag:two") != 0 {
		t.Fatal("a plain message reached the model")
	}

	// A group: in strict mode only a mention or a reply to the bot is answered.
	ignored := m.sealed(mixinGroup, mixinAlice, "TEXT", []byte("chatter tag:three"), nil)
	h.acked(ignored)
	mention := m.sealed(mixinGroup, mixinCarol, "TEXT", []byte("@"+mixinBotIdentity+" status tag:four"), nil)
	h.wait("a copy of the group answer for each member", func() bool { return len(m.postedTo(mixinGroup, "mixin reply tag:four")) == 2 })
	h.acked(mention)
	copies := m.postedTo(mixinGroup, "mixin reply tag:four")
	recipients := []string{copies[0].Recipient, copies[1].Recipient}
	sort.Strings(recipients)
	if recipients[0] != mixinAlice || recipients[1] != mixinCarol || copies[0].MessageID == copies[1].MessageID {
		t.Fatalf("group copies = %+v", copies)
	}
	if h.llm.sawCount("chatter tag:three") != 0 {
		t.Fatal("an unaddressed group message was answered")
	}
	if strings.Contains(strings.Join(h.llm.seen, "\n"), "@"+mixinBotIdentity+" status") {
		t.Fatal("the mention of the bot was left in the text")
	}
	// A quote of the bot's message (the copy Carol got) is a reply to the bot.
	var carolCopy string
	for _, c := range copies {
		if c.Recipient == mixinCarol {
			carolCopy = c.MessageID
		}
	}
	m.sealed(mixinGroup, mixinCarol, "TEXT", []byte("and then? tag:five"), map[string]any{"quote_message_id": carolCopy})
	h.wait("the answer to a quote of the bot", func() bool { return len(m.postedTo(mixinGroup, "mixin reply tag:five")) == 2 })

	// Alice changes devices: Mixin refuses the stale sessions and names the new ones, and the
	// message is sealed again for those.
	m.mu.Lock()
	m.users[mixinAlice].devices = []mixinapi.Credentials{mixinDevice(t, mixinAlice, 0xd1)}
	m.mu.Unlock()
	m.sealed(dmAlice, mixinAlice, "TEXT", []byte("new phone tag:six"), nil)
	h.reply(dmAlice, "mixin reply tag:six")
	m.mu.Lock()
	failed := m.failedSeals
	m.mu.Unlock()
	if failed != 1 {
		t.Fatalf("stale sessions were refused %d times, want 1", failed)
	}
	if fetches := m.requestsOf("POST /sessions/fetch"); len(fetches) != 2 {
		// Alice's once, then Carol's with the group: the refusal itself carries the new sessions.
		t.Fatalf("sessions were fetched %d times, want 2", len(fetches))
	}

	// A picture is downloaded from the address Mixin gives for its attachment, and the model is
	// told of the file (this test's model route takes no image parts).
	m.mu.Lock()
	m.views["0c000000-0000-4000-8000-000000000001"] = mixinTestPNG(t)
	m.mu.Unlock()
	picture, _ := json.Marshal(map[string]any{"attachment_id": "0c000000-0000-4000-8000-000000000001", "mime_type": "image/png", "size": 80, "width": 3, "height": 2})
	m.sealed(dmAlice, mixinAlice, "IMAGE", picture, nil)
	h.reply(dmAlice, "mixin reply (images=")
	m.mu.Lock()
	viewReads := append([]string(nil), m.viewReads...)
	m.mu.Unlock()
	if reads := m.requestsOf("GET /attachments/0c000000-0000-4000-8000-000000000001"); len(reads) != 1 || len(viewReads) != 1 {
		t.Fatalf("attachment reads = %v, downloads = %v", reads, viewReads)
	}
	if h.llm.sawCount("mixin_image.png") != 1 {
		t.Fatalf("the model was not told of the picture: %q", h.llm.seen)
	}
	if cached, _ := filepath.Glob(filepath.Join(h.cacheDir, "*", "*mixin_image.png")); len(cached) != 1 {
		all, _ := filepath.Glob(filepath.Join(h.cacheDir, "*", "*"))
		t.Fatalf("the picture is not in the file cache: %v", all)
	}

	// Files go out: uploaded to the address Mixin gives, with the headers it asks for, then sent
	// as a message that names the upload.
	m.sealed(dmAlice, mixinAlice, "TEXT", []byte("send the report"), nil)
	fileMessage := h.reply(dmAlice, `"name":"report.txt"`)
	var data struct {
		AttachmentID string `json:"attachment_id"`
		MIMEType     string `json:"mime_type"`
		Size         int    `json:"size"`
		Name         string `json:"name"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
	}
	if err := json.Unmarshal([]byte(fileMessage.Text), &data); err != nil || fileMessage.Category != "ENCRYPTED_DATA" || data.Size != len("REPORT_BODY_OK") || data.MIMEType != "text/plain" {
		t.Fatalf("file message = %+v (%v)", fileMessage, err)
	}
	m.mu.Lock()
	uploaded, headers := string(m.uploads[data.AttachmentID]), m.uploadHeaders[data.AttachmentID]
	m.mu.Unlock()
	if uploaded != "REPORT_BODY_OK" || headers.Get("x-amz-acl") != "public-read" || headers.Get("Content-Type") != "text/plain" {
		t.Fatalf("upload = %q, headers %v", uploaded, headers)
	}
	m.sealed(dmAlice, mixinAlice, "TEXT", []byte("send the picture"), nil)
	photo := h.reply(dmAlice, `"width":3`)
	if err := json.Unmarshal([]byte(photo.Text), &data); err != nil || photo.Category != "ENCRYPTED_IMAGE" || data.Width != 3 || data.Height != 2 || data.MIMEType != "image/png" {
		t.Fatalf("photo message = %+v (%v)", photo, err)
	}
	m.sealed(dmAlice, mixinAlice, "TEXT", []byte("send the voice"), nil)
	if voice := h.reply(dmAlice, `"mime_type":"audio/ogg"`); voice.Category != "ENCRYPTED_AUDIO" {
		t.Fatalf("voice message = %+v", voice)
	}

	// An approval is asked with two buttons; a press types "/approve <id>" in the presser's name.
	m.sealed(dmAlice, mixinAlice, "TEXT", []byte("run guarded curl"), nil)
	approve := regexp.MustCompile(`"action":"input:/approve ([^"]+)"`)
	var buttons mixinPosted
	h.wait("an approval with buttons", func() bool {
		for _, p := range m.postedTo(dmAlice, "input:/approve ") {
			buttons = p
			return true
		}
		return false
	})
	if buttons.Path != "/messages" || buttons.Category != "APP_BUTTON_GROUP" || !strings.Contains(buttons.Text, `"action":"input:/deny `) || !approve.MatchString(buttons.Text) {
		t.Fatalf("approval buttons = %+v", buttons)
	}
	approvalID := approve.FindStringSubmatch(buttons.Text)[1]
	// A press in another conversation approves nothing.
	m.sealed(mixinGroup, mixinCarol, "TEXT", []byte("/approve "+approvalID), nil)
	h.wait("the refusal of a press elsewhere", func() bool { return len(m.postedTo(mixinGroup, "asked in another conversation")) > 0 })
	if len(m.postedTo(dmAlice, "approved command finished")) != 0 {
		t.Fatal("a press in another conversation approved the command")
	}
	m.sealed(dmAlice, mixinAlice, "TEXT", []byte("/approve "+approvalID), nil)
	h.reply(dmAlice, "approved command finished")

	// The senders are contacts as the Go runtime recorded them.
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": h.stateDir, "file_cache_dir": h.cacheDir})
	contactsSvc := contacts.NewService(contacts.NewStoreInStateDir(paths.StateDir, paths.ContactsDir))
	alice, found, err := contactsSvc.GetContact(context.Background(), "mixin:"+mixinAlice)
	if err != nil || !found {
		t.Fatalf("contact of Alice: found=%v err=%v", found, err)
	}
	if alice.Channel != contacts.ChannelMixin || alice.MixinUserID != mixinAlice || alice.MixinIdentityNumber != "7000201" || alice.ContactNickname != "Alice" {
		t.Fatalf("contact of Alice = %+v", alice)
	}
	chats := append([]string(nil), alice.MixinChatIDs...)
	sort.Strings(chats)
	want := []string{dmAlice, mixinGroup}
	sort.Strings(want)
	if strings.Join(chats, ",") != strings.Join(want, ",") {
		t.Fatalf("Alice's conversations = %v, want %v", chats, want)
	}
}

func TestMixinPluginAllowedConversations(t *testing.T) {
	h := startMixin(t, map[string]any{"allowed_conversation_ids": mixinGroup})
	m := h.mock
	dmAlice := m.direct(mixinAlice)

	outside := m.sealed(dmAlice, mixinAlice, "TEXT", []byte("let me in tag:one"), nil)
	h.acked(outside)
	inside := m.sealed(mixinGroup, mixinAlice, "TEXT", []byte("@"+mixinBotIdentity+" hi tag:two"), nil)
	h.wait("the answer in the allowed group", func() bool { return len(m.postedTo(mixinGroup, "mixin reply tag:two")) == 2 })
	h.acked(inside)
	if h.llm.sawCount("tag:one") != 0 || len(m.postedTo(dmAlice, "")) != 0 {
		t.Fatalf("a conversation that is not allowed was answered: %+v", m.postedTo(dmAlice, ""))
	}
	// /id is answered anywhere: it says which ID to allow.
	m.sealed(dmAlice, mixinAlice, "TEXT", []byte("/id"), nil)
	h.reply(dmAlice, dmAlice)
}

func TestMixinPluginReconnectListsPendingAgain(t *testing.T) {
	h := startMixin(t, nil)
	m := h.mock
	m.wsMu.Lock()
	_ = m.wsConn.Close()
	m.wsMu.Unlock()
	h.wait("a second connection that lists the pending messages", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.connections >= 2 && m.listPending >= 2
	})
	id := m.sealed(m.direct(mixinAlice), mixinAlice, "TEXT", []byte("after the reconnect tag:one"), nil)
	h.reply(m.direct(mixinAlice), "mixin reply tag:one")
	h.acked(id)
}

func TestMixinPluginProactiveSends(t *testing.T) {
	h := startMixin(t, map[string]any{"owner_user_ids": mixinAlice})
	m := h.mock
	ctx := context.Background()

	// A person: the conversation with them is the one internal/mixinapi computes, opened first.
	if err := livesend.Send(ctx, "mixin", "mixin:user:"+mixinCarol, "for carol"); err != nil {
		t.Fatalf("send to a user: %v", err)
	}
	dmCarol := m.direct(mixinCarol)
	if got := h.reply(dmCarol, "for carol"); got.Category != "ENCRYPTED_TEXT" || got.Recipient != mixinCarol {
		t.Fatalf("message to a user = %+v", got)
	}
	m.mu.Lock()
	created := append([]string(nil), m.created...)
	m.mu.Unlock()
	if len(created) != 1 || created[0] != dmCarol {
		t.Fatalf("conversations created = %v, want [%s]", created, dmCarol)
	}
	// The same person by the number on their profile, looked up once.
	for range 2 {
		if err := livesend.Send(ctx, "mixin", "mixin:@7000203", "by number"); err != nil {
			t.Fatalf("send to a Mixin ID: %v", err)
		}
	}
	h.wait("two messages by Mixin ID", func() bool { return len(m.postedTo(dmCarol, "by number")) == 2 })
	if searches := m.requestsOf("GET /search/7000203"); len(searches) != 1 {
		t.Fatalf("searches = %v", searches)
	}
	m.mu.Lock()
	created = append([]string(nil), m.created...)
	m.mu.Unlock()
	if len(created) != 1 {
		t.Fatalf("the conversation was created again: %v", created)
	}
	if err := livesend.Send(ctx, "mixin", "mixin:@7999999", "nobody"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("send to an unknown Mixin ID = %v", err)
	}

	// A bare UUID is a conversation when Mixin knows one by it, else a user.
	if err := livesend.Send(ctx, "mixin", "mixin:"+mixinGroup, "to the group"); err != nil {
		t.Fatalf("send to a group: %v", err)
	}
	h.wait("a copy for each member of the group", func() bool { return len(m.postedTo(mixinGroup, "to the group")) == 2 })
	if err := livesend.Send(ctx, "mixin", "mixin:"+mixinAlice, "to alice by bare uuid"); err != nil {
		t.Fatalf("send to a user by bare UUID: %v", err)
	}
	if got := h.reply(m.direct(mixinAlice), "to alice by bare uuid"); got.Path != "/encrypted_messages" || got.Category != "ENCRYPTED_TEXT" || got.Recipient != mixinAlice {
		t.Fatalf("message to a user by bare UUID = %+v", got)
	}
	// Bob has no encrypted device sessions: proactive send fails instead of downgrading to PLAIN_*.
	if err := livesend.Send(ctx, "mixin", "mixin:"+mixinBob, "to bob"); err == nil || !strings.Contains(err.Error(), "no mixin sessions found for recipient "+mixinBob) {
		t.Fatalf("send to a user without sessions = %v, want no mixin sessions error", err)
	}
	if got := m.postedTo(m.direct(mixinBob), ""); len(got) != 0 {
		t.Fatalf("downgraded message to user without sessions: %+v", got)
	}
	if err := livesend.Send(ctx, "mixin", "mixin:conversation:"+mixinGroup, "named group"); err != nil {
		t.Fatalf("send to a named conversation: %v", err)
	}
	h.wait("the named conversation", func() bool { return len(m.postedTo(mixinGroup, "named group")) == 2 })
	for _, bad := range []string{"mixin:nonsense", "mixin:user:" + mixinBotID, "mixin:conversation:99999999-9999-4999-8999-999999999999"} {
		if err := livesend.Send(ctx, "mixin", bad, "x"); err == nil {
			t.Fatalf("send to %s was accepted", bad)
		}
	}

	// A file from outside the file cache, with a caption that follows it as a quote.
	notes := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(notes, []byte("workspace notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := livesend.SendFile(ctx, "mixin", "mixin:user:"+mixinCarol, notes, "notes.md", "the notes"); err != nil {
		t.Fatalf("send a file: %v", err)
	}
	file := h.reply(dmCarol, `"name":"notes.md"`)
	caption := h.reply(dmCarol, "the notes")
	if file.Category != "ENCRYPTED_DATA" || caption.Quote != file.MessageID {
		t.Fatalf("file = %+v, caption = %+v", file, caption)
	}
	var data struct {
		AttachmentID string `json:"attachment_id"`
		Size         int    `json:"size"`
	}
	_ = json.Unmarshal([]byte(file.Text), &data)
	m.mu.Lock()
	uploaded := string(m.uploads[data.AttachmentID])
	m.mu.Unlock()
	if uploaded != "workspace notes" || data.Size != len("workspace notes") {
		t.Fatalf("uploaded = %q, size in the message = %d", uploaded, data.Size)
	}

	// Heartbeat notifications go to the owners.
	if err := livesend.Notify(ctx, "mixin", "heartbeat note"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	h.wait("the note for the owner's devices", func() bool { return len(m.postedTo(m.direct(mixinAlice), "heartbeat note")) == 1 })

	// A send that Mixin cannot take just now is tried again.
	m.mu.Lock()
	m.failSends = 2
	m.mu.Unlock()
	if err := livesend.Send(ctx, "mixin", "mixin:user:"+mixinCarol, "after two failures"); err != nil {
		t.Fatalf("send after failures: %v", err)
	}
	if len(m.postedTo(dmCarol, "after two failures")) != 1 {
		t.Fatal("the message was not sent once")
	}
}

func TestMixinPluginNotConfiguredAndRefused(t *testing.T) {
	plugin := loadMixinPlugin(t)
	m := newMixinMock(t)
	wrongKey := fmt.Sprintf(`{"app_id":%q,"session_id":%q,"session_private_key":%q}`, mixinBotID, mixinBotSession, strings.Repeat("17", 32))
	for _, tc := range []struct {
		name      string
		keystore  string
		state     string
		detail    string
		wantRetry int
		wantErr   string
	}{
		{name: "no keystore", state: "not_configured", detail: "keystore_json is required", wantRetry: 60000},
		{name: "blank keystore", keystore: "  ", state: "not_configured", detail: "keystore_json is required", wantRetry: 60000},
		// A keystore that is there and cannot be used is an error, not a wait for one.
		{name: "not json", keystore: "app_id=1", state: "offline", detail: "Mixin keystore is invalid: mixin keystore_json is not a JSON object", wantErr: "Mixin keystore is invalid: mixin keystore_json is not a JSON object"},
		{name: "no session", keystore: fmt.Sprintf(`{"app_id":%q,"private_key":"%s"}`, mixinBotID, strings.Repeat("42", 32)), state: "offline", detail: "Mixin keystore is invalid: mixin keystore session_id", wantErr: "Mixin keystore is invalid: mixin keystore session_id"},
		{name: "bad key", keystore: fmt.Sprintf(`{"client_id":%q,"session_id":%q,"private_key":"%s"}`, mixinBotID, mixinBotSession, strings.Repeat("9z", 20)), state: "offline", detail: "Mixin keystore is invalid: mixin keystore private_key must be", wantErr: "Mixin keystore is invalid: mixin keystore private_key must be"},
		{name: "refused", keystore: wrongKey, state: "offline", detail: "refused the keystore", wantErr: "Unauthorized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var statuses []StatusReport
			config := map[string]any{"api_base_url": m.srv.URL, "blaze_url": m.blazeURL()}
			if tc.keystore != "" {
				config["keystore_json"] = tc.keystore
			}
			host, err := startJSHost(context.Background(), jsHostOptions{
				Plugin:        plugin,
				Config:        config,
				RedactSecrets: mixinlegacy.RedactSecrets(tc.keystore),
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
			if tc.wantErr == "" && runErr != nil {
				t.Fatalf("run: %v", runErr)
			}
			if tc.wantErr != "" && (runErr == nil || !strings.Contains(runErr.Error(), tc.wantErr)) {
				t.Fatalf("run err = %v, want containing %q", runErr, tc.wantErr)
			}
			mu.Lock()
			defer mu.Unlock()
			last := statuses[len(statuses)-1]
			if last.State != tc.state || !strings.Contains(last.Detail, tc.detail) {
				t.Fatalf("status = %+v, want state=%q detail~=%q", last, tc.state, tc.detail)
			}
			if tc.wantErr == "" && res.RetryAfterMS != tc.wantRetry {
				t.Fatalf("retryAfterMs = %d, want %d", res.RetryAfterMS, tc.wantRetry)
			}
			if tc.wantErr != "" && res.RetryAfterMS != 0 {
				t.Fatalf("retryAfterMs = %d with an error", res.RetryAfterMS)
			}
			said := last.Detail
			if runErr != nil {
				said += "\n" + runErr.Error()
			}
			for _, key := range []string{strings.Repeat("17", 32), strings.Repeat("42", 32), strings.Repeat("9z", 20)} {
				if strings.Contains(said, key) {
					t.Fatalf("the private key is named: %q", said)
				}
			}
			if tc.keystore != "" && strings.TrimSpace(tc.keystore) != "" && strings.Contains(said, tc.keystore) {
				t.Fatalf("the keystore is quoted: %q", said)
			}
		})
	}
	// The refused keystore is the only request Mixin turned away, and it never reached Blaze.
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.authFailures) != 1 || !strings.HasPrefix(m.authFailures[0], "GET /me") || m.connections != 0 {
		t.Fatalf("refused = %v, connections = %d", m.authFailures, m.connections)
	}
	m.authFailures = nil
}

// `morph mixin` (FailFastOffline) stops at once with a keystore that cannot be used, and says
// what is wrong with it; without a keystore it keeps waiting for one.
func TestMixinPluginInvalidKeystoreFailsFast(t *testing.T) {
	newDeps := func(t *testing.T) (Dependencies, string) {
		t.Helper()
		stateDir, cacheDir := t.TempDir(), t.TempDir()
		return Dependencies{CommonDependencies: depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return slog.New(slog.NewTextHandler(io.Discard, nil)), nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return &mixinTestLLM{}, nil },
			Registry:        tools.NewRegistry,
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir}),
		}}, cacheDir
	}
	secret := strings.Repeat("9z", 20)
	invalid := fmt.Sprintf(`{"client_id":%q,"session_id":%q,"private_key":%q}`, mixinBotID, mixinBotSession, secret)

	t.Run("invalid keystore", func(t *testing.T) {
		m := newMixinMock(t)
		deps, cacheDir := newDeps(t)
		var mu sync.Mutex
		var statuses []StatusReport
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		started := time.Now()
		err := Run(ctx, deps, RunOptions{
			Plugin:          loadMixinPlugin(t),
			Config:          map[string]any{"keystore_json": invalid, "api_base_url": m.srv.URL, "blaze_url": m.blazeURL()},
			RedactSecrets:   mixinlegacy.RedactSecrets(invalid),
			FileCacheDir:    cacheDir,
			FailFastOffline: true,
			OnStatusChange: func(st StatusReport) {
				mu.Lock()
				statuses = append(statuses, st)
				mu.Unlock()
			},
		})
		if err == nil || !strings.Contains(err.Error(), "Mixin keystore is invalid: mixin keystore private_key must be") {
			t.Fatalf("Run = %v after %s, want the keystore error", err, time.Since(started))
		}
		if ctx.Err() != nil {
			t.Fatalf("Run did not stop at once: %s", time.Since(started))
		}
		mu.Lock()
		defer mu.Unlock()
		last := statuses[len(statuses)-1]
		if last.State != "offline" || !strings.Contains(last.Detail, "Mixin keystore is invalid") {
			t.Fatalf("status = %+v", last)
		}
		if strings.Contains(err.Error()+last.Detail, secret) {
			t.Fatalf("the private key is named: %v / %q", err, last.Detail)
		}
		if requests := m.requestsOf(""); len(requests) != 0 {
			t.Fatalf("Mixin was asked with a keystore that cannot be used: %v", requests)
		}
	})

	t.Run("no keystore", func(t *testing.T) {
		m := newMixinMock(t)
		deps, cacheDir := newDeps(t)
		var mu sync.Mutex
		var statuses []StatusReport
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- Run(ctx, deps, RunOptions{
				Plugin:          loadMixinPlugin(t),
				Config:          map[string]any{"api_base_url": m.srv.URL, "blaze_url": m.blazeURL()},
				FileCacheDir:    cacheDir,
				FailFastOffline: true,
				OnStatusChange: func(st StatusReport) {
					mu.Lock()
					statuses = append(statuses, st)
					mu.Unlock()
				},
			})
		}()
		deadline := time.Now().Add(15 * time.Second)
		for {
			mu.Lock()
			waiting := len(statuses) > 0 && statuses[len(statuses)-1].State == "not_configured"
			mu.Unlock()
			if waiting {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the channel never said it is not configured")
			}
			time.Sleep(15 * time.Millisecond)
		}
		select {
		case err := <-done:
			t.Fatalf("Run returned %v without a keystore", err)
		case <-time.After(300 * time.Millisecond):
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("Run returned %v", err)
		}
	})
}

// A sticker is a picture: Mixin is asked where an ENCRYPTED_STICKER's picture is, and the agent is
// given it as it is given an image; PLAIN_STICKER is intercepted with an APP_CARD without fetching.
func TestMixinPluginStickers(t *testing.T) {
	h := startMixin(t, nil)
	m := h.mock
	dmAlice, dmBob := m.direct(mixinAlice), m.direct(mixinBob)
	const sealedSticker, legacySticker, plainSticker, lottie = "0d000000-0000-4000-8000-000000000001", "0d000000-0000-4000-8000-000000000002", "0d000000-0000-4000-8000-000000000004", "0d000000-0000-4000-8000-000000000003"
	const attached = "0c000000-0000-4000-8000-000000000009"
	m.mu.Lock()
	m.stickers[sealedSticker], m.stickers[legacySticker], m.stickers[plainSticker], m.stickers[lottie] = "PNG", "WEBP", "WEBP", "JSON"
	for _, id := range []string{sealedSticker, legacySticker, plainSticker, lottie, attached} {
		m.views[id] = mixinTestPNG(t)
	}
	m.mu.Unlock()
	downloads := func(id string) int {
		m.mu.Lock()
		defer m.mu.Unlock()
		n := 0
		for _, read := range m.viewReads {
			if read == id {
				n++
			}
		}
		return n
	}
	cached := func(pattern string) []string {
		found, _ := filepath.Glob(filepath.Join(h.cacheDir, "*", pattern))
		return found
	}
	unsupported := func() int {
		return len(m.postedTo(dmAlice, "can't read this kind of message")) + len(m.postedTo(dmBob, "can't read this kind of message"))
	}

	// ENCRYPTED_STICKER, as Mixin's clients send it: the sticker's ID.
	payload, _ := json.Marshal(map[string]any{"sticker_id": sealedSticker})
	first := m.sealed(dmAlice, mixinAlice, "STICKER", payload, nil)
	h.reply(dmAlice, "mixin reply (images=")
	h.acked(first)
	if reads := m.requestsOf("GET /stickers/" + sealedSticker); len(reads) != 1 || downloads(sealedSticker) != 1 {
		t.Fatalf("sticker reads = %v, downloads = %d", reads, downloads(sealedSticker))
	}
	if h.llm.sawCount("mixin_sticker.png") != 1 || len(cached("*mixin_sticker.png")) != 1 {
		t.Fatalf("the model was not given the sticker: %q, cache %v", h.llm.seen, cached("*"))
	}

	// ENCRYPTED_STICKER with legacy fields beside sticker_id is still read as a picture.
	payload, _ = json.Marshal(map[string]any{"sticker_id": legacySticker, "name": "wave", "album_id": "0e000000-0000-4000-8000-000000000001"})
	second := m.sealed(dmAlice, mixinAlice, "STICKER", payload, nil)
	h.wait("the legacy encrypted sticker", func() bool { return h.llm.sawCount("mixin_sticker.webp") == 1 })
	h.acked(second)
	if reads := m.requestsOf("GET /stickers/" + legacySticker); len(reads) != 1 || downloads(legacySticker) != 1 || len(cached("*mixin_sticker.webp")) != 1 {
		t.Fatalf("legacy sticker reads = %v, downloads = %d, cache = %v", reads, downloads(legacySticker), cached("*"))
	}

	// PLAIN_STICKER is intercepted before reading sticker metadata or calling the model.
	payload, _ = json.Marshal(map[string]any{"sticker_id": plainSticker, "name": "wave", "album_id": "0e000000-0000-4000-8000-000000000001"})
	plainID := m.plain(dmBob, mixinBob, "STICKER", payload, nil)
	card := h.reply(dmBob, "mixin://apps/"+mixinBotID)
	if card.Path != "/messages" || card.Category != "APP_CARD" || card.Recipient != mixinBob {
		t.Fatalf("answer to a plain sticker = %+v", card)
	}
	h.acked(plainID)
	if reads := m.requestsOf("GET /stickers/" + plainSticker); len(reads) != 0 || downloads(plainSticker) != 0 {
		t.Fatalf("plain sticker should not be fetched: reads = %v, downloads = %d", reads, downloads(plainSticker))
	}

	// A sticker that comes as an attachment is read as an image is.
	payload, _ = json.Marshal(map[string]any{"attachment_id": attached, "size": 80})
	m.sealed(dmAlice, mixinAlice, "STICKER", payload, nil)
	h.wait("the attached sticker", func() bool { return downloads(attached) == 1 && h.llm.sawCount("mixin_sticker.png") == 2 })

	// An animation that is not a picture is not downloaded; the agent is told of the sticker.
	payload, _ = json.Marshal(map[string]any{"sticker_id": lottie})
	m.sealed(dmAlice, mixinAlice, "STICKER", payload, nil)
	h.wait("the note of a sticker that is no picture", func() bool { return h.llm.sawCount("[attachment: mixin_sticker]") == 1 })
	if downloads(lottie) != 0 {
		t.Fatal("a Lottie animation was downloaded as a picture")
	}
	if n := unsupported(); n != 0 {
		t.Fatalf("%d stickers were answered as unsupported", n)
	}

	// A sticker that names nothing to fetch cannot be read, and its sender is told so.
	payload, _ = json.Marshal(map[string]any{"name": "wave", "album_id": "0e000000-0000-4000-8000-000000000001"})
	last := m.sealed(dmAlice, mixinAlice, "STICKER", payload, nil)
	h.reply(dmAlice, "can't read this kind of message")
	h.acked(last)
	h.settled()
}

// In a group an approval is decided by the member whose task asks for it: another member's
// press, or their "/approve" or "/deny", changes nothing and the request stays open.
func TestMixinPluginGroupApprovalNeedsRequester(t *testing.T) {
	h := startMixin(t, nil)
	m := h.mock
	m.sealed(mixinGroup, mixinAlice, "TEXT", []byte("@"+mixinBotIdentity+" run guarded curl"), nil)
	approve := regexp.MustCompile(`"action":"input:/approve ([^"]+)"`)
	var approvalID string
	h.wait("an approval with buttons in the group", func() bool {
		for _, p := range m.postedTo(mixinGroup, "input:/approve ") {
			approvalID = approve.FindStringSubmatch(p.Text)[1]
			return true
		}
		return false
	})
	refusals := func() int {
		n := 0
		for _, p := range m.postedTo(mixinGroup, "only the person who asked for the task can approve or deny it") {
			if p.Recipient == mixinCarol {
				n++
			}
		}
		return n
	}

	// Carol presses Deny, then Approve: a button types the command in her name. Then she types
	// it with a mention of the bot. Each reaches the runtime as a press of hers.
	for i, attempt := range []string{"/deny " + approvalID, "/approve " + approvalID, "@" + mixinBotIdentity + " /approve " + approvalID} {
		sent := m.sealed(mixinGroup, mixinCarol, "TEXT", []byte(attempt), nil)
		h.wait(fmt.Sprintf("the refusal of Carol's %q", attempt), func() bool { return refusals() == i+1 })
		h.acked(sent)
	}
	if n := len(m.postedTo(mixinGroup, "approved command finished")) + len(m.postedTo(mixinGroup, "Approval denied")) + len(m.postedTo(mixinGroup, "Approved.")); n != 0 {
		t.Fatalf("another member decided the approval: %d messages", n)
	}

	// The request is still open: Alice, who asked, approves it.
	m.sealed(mixinGroup, mixinAlice, "TEXT", []byte("/approve "+approvalID), nil)
	h.wait("the approved command", func() bool { return len(m.postedTo(mixinGroup, "approved command finished")) == 2 })
	h.settled()
}

// The keystore file and the allowlist the Go runtime read (mixin.keystore_file, relative to the
// config file, and mixin.allowed_conversation_ids) run the plugin while it has no settings of its
// own.
func TestMixinPluginRunsFromLegacyKeystoreFile(t *testing.T) {
	plugins.BuiltinsForTest(t)
	for _, name := range []string{"MIXIN_KEYSTORE_JSON", mixinlegacy.KeystoreJSONEnv, mixinlegacy.KeystoreFileEnv} {
		t.Setenv(name, "")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mixin.json"), []byte(mixinTestKeystore()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := viper.New()
	v.Set("config", filepath.Join(dir, "config.yaml"))
	v.Set("mixin.keystore_file", "mixin.json")
	v.Set("mixin.allowed_conversation_ids", []string{mixinGroup})
	resolved, err := mixinlegacy.Resolve(v, plugins.NewStore(filepath.Join(dir, "state")))
	if err != nil || len(resolved.Missing) != 0 {
		t.Fatalf("Resolve() = missing %v, err %v", resolved.Missing, err)
	}
	if resolved.Values["keystore_json"] != mixinTestKeystore() || resolved.Values["allowed_conversation_ids"] != mixinGroup {
		t.Fatalf("values = %v", resolved.Values)
	}

	h := startMixin(t, map[string]any{
		"keystore_json":            resolved.Values["keystore_json"],
		"allowed_conversation_ids": resolved.Values["allowed_conversation_ids"],
	})
	m := h.mock
	m.sealed(mixinGroup, mixinAlice, "TEXT", []byte("@"+mixinBotIdentity+" from the old config tag:one"), nil)
	h.wait("the answer", func() bool { return len(m.postedTo(mixinGroup, "mixin reply tag:one")) == 2 })
	outside := m.sealed(m.direct(mixinAlice), mixinAlice, "TEXT", []byte("not allowed tag:two"), nil)
	h.acked(outside)
	if h.llm.sawCount("tag:two") != 0 {
		t.Fatal("the legacy allowlist was not applied")
	}
}

func TestMixinPluginPlainHumanMessagesGetDirectedAppCard(t *testing.T) {
	const customAppID = "88888888-8888-4888-8888-888888888888"
	const botIconURL = "https://example.test/bot.png"
	m := newMixinMock(t)
	m.botAppID = customAppID
	m.botAvatar = botIconURL
	// Only mixinGroup is in allowed_conversation_ids, so dmBob tests that PLAIN_* interception
	// happens before allowlist filtering, while mixinGroup tests directed recipient_id in a group.
	h := startMixinWithMock(t, m, map[string]any{"allowed_conversation_ids": mixinGroup})
	dmBob := m.direct(mixinBob)

	cases := []struct {
		name         string
		conversation string
		category     string
	}{
		{name: "PLAIN_TEXT disallowed dm", conversation: dmBob, category: "PLAIN_TEXT"},
		{name: "PLAIN_POST", conversation: dmBob, category: "PLAIN_POST"},
		{name: "PLAIN_IMAGE", conversation: dmBob, category: "PLAIN_IMAGE"},
		{name: "PLAIN_AUDIO", conversation: dmBob, category: "PLAIN_AUDIO"},
		{name: "PLAIN_DATA", conversation: dmBob, category: "PLAIN_DATA"},
		{name: "PLAIN_VIDEO", conversation: dmBob, category: "PLAIN_VIDEO"},
		{name: "PLAIN_STICKER", conversation: dmBob, category: "PLAIN_STICKER"},
		{name: "whitespace lowercase plain_text", conversation: dmBob, category: " plain_text "},
		{name: "PLAIN_TEXT in group targets sender only", conversation: mixinGroup, category: "PLAIN_TEXT"},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m.mu.Lock()
			beforePosted := len(m.posted)
			m.mu.Unlock()

			msgID := m.push(tc.conversation, mixinBob, tc.category, "%%%not-valid-base64%%%", nil)
			h.acked(msgID)

			m.mu.Lock()
			newPosts := append([]mixinPosted(nil), m.posted[beforePosted:]...)
			m.mu.Unlock()
			if len(newPosts) != 1 {
				t.Fatalf("posted %d messages for %s, want 1: %+v", len(newPosts), tc.name, newPosts)
			}
			reply := newPosts[0]
			if reply.Path != "/messages" || reply.Category != "APP_CARD" || reply.Conversation != tc.conversation || reply.Recipient != mixinBob {
				t.Fatalf("APP_CARD envelope = %+v", reply)
			}
			parsedID, err := uuid.Parse(reply.MessageID)
			if err != nil || parsedID == uuid.Nil || reply.MessageID == msgID {
				t.Fatalf("APP_CARD message_id = %q, err = %v", reply.MessageID, err)
			}
			var card map[string]string
			if err := json.Unmarshal([]byte(reply.Text), &card); err != nil {
				t.Fatalf("unmarshal APP_CARD %q: %v", reply.Text, err)
			}
			if card["app_id"] != customAppID ||
				card["title"] != "Morph Bot" ||
				card["icon_url"] != botIconURL ||
				card["description"] != "Open this bot and send your message again." ||
				card["action"] != "mixin://apps/"+customAppID {
				t.Fatalf("card[%d] = %+v", i, card)
			}

			// Redelivering the exact same message_id produces the exact same deterministic APP_CARD message_id.
			if i == 0 {
				m.mu.Lock()
				delete(m.acked, msgID)
				beforeRedeliver := len(m.posted)
				view := map[string]any{
					"type": "message", "conversation_id": tc.conversation, "user_id": mixinBob, "message_id": msgID,
					"category": tc.category, "data_base64": "%%%not-valid-base64%%%", "status": "SENT", "source": "CREATE_MESSAGE",
				}
				m.pending = append(m.pending, view)
				m.mu.Unlock()
				m.writeFrame(map[string]any{"id": msgID, "action": "CREATE_MESSAGE", "data": view})
				h.acked(msgID)

				m.mu.Lock()
				redelivered := append([]mixinPosted(nil), m.posted[beforeRedeliver:]...)
				m.mu.Unlock()
				if len(redelivered) != 1 || redelivered[0].MessageID != reply.MessageID {
					t.Fatalf("redelivered APP_CARD = %+v, want message_id %q", redelivered, reply.MessageID)
				}
			}
		})
	}

	if len(h.llm.seen) != 0 {
		t.Fatalf("plain messages reached LLM: %v", h.llm.seen)
	}
	if convReads := m.requestsOf("GET /conversations/"); len(convReads) != 0 {
		t.Fatalf("plain messages loaded conversations: %v", convReads)
	}
	if attReads := m.requestsOf("GET /attachments/"); len(attReads) != 0 {
		t.Fatalf("plain messages loaded attachments: %v", attReads)
	}
	if stickerReads := m.requestsOf("GET /stickers/"); len(stickerReads) != 0 {
		t.Fatalf("plain messages loaded stickers: %v", stickerReads)
	}
}

func TestMixinPluginPlainIgnoresBotsSelfAndReceipts(t *testing.T) {
	const peerBot = "44444444-4444-4444-8444-444444444444"
	const legacyPeerBot = "55555555-5555-4555-8555-555555555555"
	m := newMixinMock(t)
	m.users[peerBot] = &mixinUser{identity: "7000901", name: "Peer Bot", isBot: true}
	m.users[legacyPeerBot] = &mixinUser{identity: "7000902", name: "Legacy Bot", legacyBot: true}
	h := startMixinWithMock(t, m, nil)
	dmBob := m.direct(mixinBob)

	botMsg := m.plain(dmBob, peerBot, "TEXT", []byte("bot plain"), nil)
	legacyBotMsg := m.plain(dmBob, legacyPeerBot, "TEXT", []byte("legacy bot plain"), nil)
	selfMsg := m.plain(dmBob, mixinBotID, "TEXT", []byte("self plain"), nil)
	receiptMsg := m.plain(dmBob, mixinBob, "TEXT", []byte("receipt plain"), map[string]any{"source": "ACKNOWLEDGE_MESSAGE_RECEIPT"})
	missingSenderMsg := m.plain(dmBob, "", "TEXT", []byte("missing sender"), nil)
	invalidSenderMsg := m.plain(dmBob, "not-a-uuid", "TEXT", []byte("invalid sender"), nil)
	missingConvMsg := m.plain("", mixinBob, "TEXT", []byte("missing conversation"), nil)
	appCardMsg := m.push(dmBob, mixinBob, "APP_CARD", "e30", nil)

	for _, id := range []string{botMsg, legacyBotMsg, selfMsg, receiptMsg, missingSenderMsg, invalidSenderMsg, missingConvMsg, appCardMsg} {
		h.acked(id)
	}

	// Push an encrypted message afterward and wait for its reply so we know all prior frames finished.
	dmAlice := m.direct(mixinAlice)
	fence := m.sealed(dmAlice, mixinAlice, "TEXT", []byte("fence tag:one"), nil)
	h.reply(dmAlice, "mixin reply tag:one")
	h.acked(fence)

	m.mu.Lock()
	var plainPosts []mixinPosted
	for _, p := range m.posted {
		if p.Path == "/messages" {
			plainPosts = append(plainPosts, p)
		}
	}
	m.mu.Unlock()
	if len(plainPosts) != 0 {
		t.Fatalf("unexpected POST /messages for ignored frames: %+v", plainPosts)
	}
	if len(m.requestsOf("GET /users/"+peerBot)) != 1 || len(m.requestsOf("GET /users/"+legacyPeerBot)) != 1 {
		t.Fatalf("expected one strict profile read per bot sender: requests=%v", m.requests)
	}
	if len(m.requestsOf("GET /users/"+mixinBob)) != 0 || len(m.requestsOf("GET /users/"+mixinBotID)) != 0 {
		t.Fatalf("unexpected profile reads for self/receipt/non-plain frames: %v", m.requests)
	}
	if len(h.llm.seen) != 1 {
		t.Fatalf("LLM saw %d messages, want 1 (only encrypted fence): %v", len(h.llm.seen), h.llm.seen)
	}
}

func TestMixinPluginPlainRetriesWithoutAckOnFailure(t *testing.T) {
	t.Run("transient user read failure does not guess sender kind", func(t *testing.T) {
		const peerBot = "44444444-4444-4444-8444-444444444444"
		m := newMixinMock(t)
		m.users[peerBot] = &mixinUser{identity: "7000901", name: "Peer Bot", isBot: true}
		h := startMixinWithMock(t, m, nil)
		dmBob := m.direct(mixinBob)

		// First: a bot sends PLAIN_TEXT while GET /users is failing. It must not fall back to
		// isBot=false or ACK; once GET /users recovers on reconnect, it sees isBot=true and sends no card.
		m.mu.Lock()
		m.failAllReadUsers = true
		startConns := m.connections
		m.mu.Unlock()
		botPlainID := m.plain(dmBob, peerBot, "TEXT", []byte("bot plain during outage"), nil)
		h.wait("Blaze reconnect after bot profile read failure", func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.connections >= startConns+1
		})
		if ack := m.ackOf(botPlainID); ack != "" {
			t.Fatalf("bot plain message was acknowledged while profile read failed: %q", ack)
		}
		m.mu.Lock()
		m.failAllReadUsers = false
		m.mu.Unlock()
		h.acked(botPlainID)
		m.mu.Lock()
		botCards := len(m.posted)
		m.mu.Unlock()
		if botCards != 0 {
			t.Fatalf("bot sender received APP_CARD after transient profile error: %+v", m.posted)
		}

		// Second: a human sends PLAIN_TEXT while GET /users is failing. It stays unacknowledged
		// across reconnect until GET /users recovers, then sends the APP_CARD and ACKs.
		m.mu.Lock()
		m.failAllReadUsers = true
		beforeConns := m.connections
		m.mu.Unlock()
		humanPlainID := m.plain(dmBob, mixinBob, "TEXT", []byte("human plain during outage"), nil)
		h.wait("Blaze reconnect after human profile read failure", func() bool {
			reads := len(m.requestsOf("GET /users/" + mixinBob))
			m.mu.Lock()
			conns := m.connections
			m.mu.Unlock()
			return reads >= 1 && conns >= beforeConns+1
		})
		if ack := m.ackOf(humanPlainID); ack != "" {
			t.Fatalf("plain message was acknowledged despite profile failure: %q", ack)
		}
		m.mu.Lock()
		m.failAllReadUsers = false
		m.mu.Unlock()
		card := h.reply(dmBob, "mixin://apps/"+mixinBotID)
		if card.Category != "APP_CARD" || card.Recipient != mixinBob {
			t.Fatalf("APP_CARD after profile recovery = %+v", card)
		}
		h.acked(humanPlainID)
	})

	t.Run("missing or mismatched profile user_id stays unacknowledged until valid", func(t *testing.T) {
		const lateUser = "66666666-6666-4666-8666-666666666666"
		m := newMixinMock(t)
		h := startMixinWithMock(t, m, nil)
		dmLate := m.direct(lateUser)

		// Stage 1: user is missing (404).
		msgID := m.plain(dmLate, lateUser, "TEXT", []byte("before profile exists"), nil)
		h.wait("Blaze reconnect after missing profile", func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.connections >= 2
		})
		if ack := m.ackOf(msgID); ack != "" {
			t.Fatalf("acknowledged missing-profile plain message: %q", ack)
		}

		// Stage 2: profile returns wrong user_id.
		m.mu.Lock()
		m.users[lateUser] = &mixinUser{identity: "7000906", name: "Late User", overrideUserID: mixinBotID}
		connsAfterMissing := m.connections
		m.mu.Unlock()
		h.wait("Blaze reconnect after mismatched profile user_id", func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.connections >= connsAfterMissing+1
		})
		m.mu.Lock()
		postedWhileBad := len(m.posted)
		m.mu.Unlock()
		if ack := m.ackOf(msgID); ack != "" || postedWhileBad != 0 {
			t.Fatalf("mismatched profile ack=%q posted=%d", ack, postedWhileBad)
		}

		// Stage 3: profile returns matching user_id -> redelivery sends APP_CARD and ACKs.
		m.mu.Lock()
		m.users[lateUser].overrideUserID = ""
		m.mu.Unlock()
		card := h.reply(dmLate, "mixin://apps/"+mixinBotID)
		if card.Category != "APP_CARD" || card.Recipient != lateUser {
			t.Fatalf("APP_CARD after profile recovery = %+v", card)
		}
		h.acked(msgID)
	})

	for _, tc := range []struct {
		label     string
		botName   string
		wantTitle string
	}{
		{label: "empty bot name defaults to Morph", botName: "", wantTitle: "Morph"},
		{label: "long unicode bot name truncates to 36 code points", botName: strings.Repeat("猫", 50), wantTitle: strings.Repeat("猫", 36)},
	} {
		t.Run(tc.label, func(t *testing.T) {
			m := newMixinMock(t)
			m.botNameSet = true
			m.botName = tc.botName
			h := startMixinWithMock(t, m, nil)
			dmBob := m.direct(mixinBob)

			// Keep POST /messages failing across all 4 SEND_ATTEMPTS of mixinSend so postPlain throws
			// and Blaze reconnects without acknowledging; only release the gate after verifying no ACK.
			m.mu.Lock()
			m.failAllSends = true
			m.mu.Unlock()
			msgID := m.plain(dmBob, mixinBob, "TEXT", []byte("retry card send"), nil)
			h.wait("4 failed POST /messages attempts and Blaze reconnect", func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return len(m.messageAttempts) >= 4 && m.connections >= 2
			})
			if ack := m.ackOf(msgID); ack != "" {
				t.Fatalf("plain message was acknowledged when APP_CARD send failed: %q", ack)
			}
			m.mu.Lock()
			m.failAllSends = false
			m.mu.Unlock()

			card := h.reply(dmBob, "mixin://apps/"+mixinBotID)
			h.acked(msgID)

			m.mu.Lock()
			attempts := append([]mixinPosted(nil), m.messageAttempts...)
			m.mu.Unlock()
			if len(attempts) < 5 {
				t.Fatalf("attempts = %d, want >= 5 (4 failed + 1 redelivered)", len(attempts))
			}
			for idx, attempt := range attempts {
				if attempt.MessageID != card.MessageID {
					t.Fatalf("attempt[%d] message_id = %q, want %q", idx, attempt.MessageID, card.MessageID)
				}
			}
			var payload map[string]string
			if err := json.Unmarshal([]byte(card.Text), &payload); err != nil {
				t.Fatalf("card JSON: %v", err)
			}
			title := payload["title"]
			if title != tc.wantTitle || !utf8.ValidString(title) || utf8.RuneCountInString(title) < 1 || utf8.RuneCountInString(title) > 36 {
				t.Fatalf("card title = %q (%d runes), want %q", title, utf8.RuneCountInString(title), tc.wantTitle)
			}
		})
	}
}

func TestMixinPluginRejectsOutboundWithoutValidEncryptedSessions(t *testing.T) {
	const malformedUser = "99999999-9999-4999-8999-111111111111"
	m := newMixinMock(t)
	validKey, err := mixinDevice(t, malformedUser, 0xe1).SessionPublicKey()
	if err != nil {
		t.Fatal(err)
	}
	m.users[malformedUser] = &mixinUser{
		identity: "7000999",
		name:     "Malformed",
		rawSessions: []mixinapi.Session{
			{UserID: malformedUser, SessionID: "e1000000-0000-4000-8000-111111111111", PublicKey: ""},
			{UserID: malformedUser, SessionID: "e2000000-0000-4000-8000-111111111111", PublicKey: "AAAA"},
			{UserID: malformedUser, SessionID: "e3000000-0000-4000-8000-111111111111", PublicKey: "!@#$" + validKey},
		},
	}
	h := startMixinWithMock(t, m, nil)
	ctx := context.Background()

	// Proactive send to a recipient whose sessions all have malformed public_key values errors.
	err = livesend.Send(ctx, "mixin", "mixin:user:"+malformedUser, "should fail")
	if err == nil || !strings.Contains(err.Error(), "no mixin sessions found for recipient "+malformedUser) {
		t.Fatalf("send to malformed-session user = %v, want no mixin sessions error", err)
	}

	// Proactive file upload/send to a recipient with zero sessions errors instead of posting PLAIN_DATA.
	note := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(note, []byte("top secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = livesend.SendFile(ctx, "mixin", "mixin:user:"+mixinBob, note, "secret.txt", "caption")
	if err == nil || !strings.Contains(err.Error(), "no mixin sessions found for recipient "+mixinBob) {
		t.Fatalf("send file to no-session user = %v, want no mixin sessions error", err)
	}

	// Reply to an inbound ENCRYPTED_TEXT when the sender's device sessions disappear before the
	// reply is sealed also fails instead of downgrading to PLAIN_TEXT on /messages.
	dmCarol := m.direct(mixinCarol)
	inbound := m.sealed(dmCarol, mixinCarol, "TEXT", []byte("vanishing session tag:one"), nil)
	m.mu.Lock()
	m.users[mixinCarol].devices = nil
	m.mu.Unlock()
	h.acked(inbound)
	h.wait("reply session fetch for Carol", func() bool {
		return len(m.requestsOf("POST /sessions/fetch")) >= 3
	})

	// And when cached sessions go stale (FAILED with empty sessions on reseal), sending also errors
	// instead of downgrading to PLAIN_* on the retry attempt.
	dmAlice := m.direct(mixinAlice)
	if err := livesend.Send(ctx, "mixin", "mixin:user:"+mixinAlice, "warm cache"); err != nil {
		t.Fatalf("warm cache send: %v", err)
	}
	h.reply(dmAlice, "warm cache")
	m.mu.Lock()
	m.users[mixinAlice].devices = nil
	m.mu.Unlock()
	err = livesend.Send(ctx, "mixin", "mixin:user:"+mixinAlice, "after devices removed")
	if err == nil || !strings.Contains(err.Error(), "no mixin sessions found for recipient "+mixinAlice) {
		t.Fatalf("send after FAILED with zero sessions = %v, want no mixin sessions error", err)
	}

	m.mu.Lock()
	posted := append([]mixinPosted(nil), m.posted...)
	m.mu.Unlock()
	for _, p := range posted {
		if p.Path == "/messages" || strings.HasPrefix(p.Category, "PLAIN_") {
			t.Fatalf("unexpected plaintext post: %+v", p)
		}
	}
}
