package pluginchannel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/contactsruntime"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

const (
	bskySelfDID   = "did:plc:morph"
	bskyChatProxy = "did:web:api.bsky.chat#bsky_chat"
	// One grapheme of five code points: three emoji joined by two zero-width joiners.
	bskyFamily = "👨\u200d👩\u200d👧"
)

type bskySentMessage struct {
	ConvoID string
	Text    string
	ReplyTo string
	Facets  []bskyFacet
	Proxy   string
}

type bskyFacet struct {
	Index struct {
		ByteStart int `json:"byteStart"`
		ByteEnd   int `json:"byteEnd"`
	} `json:"index"`
	Features []map[string]any `json:"features"`
}

type bskyStrongRef struct {
	URI string `json:"uri"`
	CID string `json:"cid"`
}

type bskyRecord struct {
	URI    string
	CID    string
	Repo   string
	Text   string
	Facets []bskyFacet
	Reply  *struct {
		Root   bskyStrongRef `json:"root"`
		Parent bskyStrongRef `json:"parent"`
	}
	Embed map[string]any
	Type  string
}

// bskyMock is an AT Protocol server with one account, did:plc:morph (@morph.test), whose app
// password is "app-pass". An access token is good until expireAccess; a refresh token until
// revokeRefresh.
type bskyMock struct {
	t   *testing.T
	srv *httptest.Server

	mu              sync.Mutex
	generation      int
	access          string
	refresh         string
	createSessions  int
	refreshSessions int
	failListConvos  int // answer this many listConvos calls with a server fault

	convos        []map[string]any
	requests      []map[string]any
	messages      map[string][]map[string]any
	notifications []map[string]any
	threads       map[string]map[string]any
	handles       map[string]string

	sent         []bskySentMessage
	records      []bskyRecord
	read         []string // convoId/messageId
	accepted     []string
	seenAt       []string
	membersAsked []string
	chatNoProxy  []string
	threadAsked  []string
	pagesAsked   []string // nsid?cursor=<cursor>, of the list methods that are read in pages
}

func newBskyMock(t *testing.T) *bskyMock {
	t.Helper()
	m := &bskyMock{
		t:        t,
		messages: map[string][]map[string]any{},
		threads:  map[string]map[string]any{},
		handles: map[string]string{
			"morph.test": bskySelfDID,
			"alice.test": "did:plc:alice",
			"bob.test":   "did:plc:bob",
			"carol.test": "did:plc:carol",
		},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *bskyMock) expireAccess() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.access = "expired"
}

func (m *bskyMock) revokeRefresh() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refresh = "revoked"
}

func (m *bskyMock) counts() (creates, refreshes int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.createSessions, m.refreshSessions
}

func bskyProfile(did, handle, name string) map[string]any {
	return map[string]any{"did": did, "handle": handle, "displayName": name}
}

func bskyConvo(id string, unread int, other map[string]any) map[string]any {
	return map[string]any{
		"id": id, "rev": "r", "unreadCount": unread, "status": "accepted",
		"members": []map[string]any{bskyProfile(bskySelfDID, "morph.test", "Morph"), other},
	}
}

func bskyMessage(id, rev, senderDID, text string, sentAt time.Time) map[string]any {
	return map[string]any{
		"$type": "chat.bsky.convo.defs#messageView", "id": id, "rev": rev, "text": text,
		"sender": map[string]any{"did": senderDID}, "sentAt": sentAt.UTC().Format(time.RFC3339Nano),
	}
}

func bskyNotification(reason, uri, cid string, author map[string]any, record map[string]any, at time.Time) map[string]any {
	record["$type"] = "app.bsky.feed.post"
	record["createdAt"] = at.UTC().Format(time.RFC3339Nano)
	return map[string]any{
		"uri": uri, "cid": cid, "author": author, "reason": reason, "record": record,
		"isRead": false, "indexedAt": at.UTC().Format(time.RFC3339Nano),
	}
}

func bskyThreadNode(uri, cid string, author map[string]any, text string, parent map[string]any) map[string]any {
	node := map[string]any{
		"$type": "app.bsky.feed.defs#threadViewPost",
		"post": map[string]any{
			"uri": uri, "cid": cid, "author": author,
			"record": map[string]any{"$type": "app.bsky.feed.post", "text": text, "createdAt": time.Now().UTC().Format(time.RFC3339Nano)},
		},
	}
	if parent != nil {
		node["parent"] = parent
	}
	return node
}

// bskyPage is the part of a list the query's limit and cursor ask for, and the cursor of the part
// after it ("" at the end). ok is false when the limit is not one the service takes.
func bskyPage(query url.Values, list []map[string]any) (page []map[string]any, cursor string, ok bool) {
	limit := 50
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			return nil, "", false
		}
		limit = n
	}
	start, _ := strconv.Atoi(query.Get("cursor"))
	if start > len(list) {
		start = len(list)
	}
	end := min(start+limit, len(list))
	if end < len(list) {
		cursor = strconv.Itoa(end)
	}
	return list[start:end], cursor, true
}

func (m *bskyMock) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (m *bskyMock) xrpcError(w http.ResponseWriter, status int, name, message string) {
	m.writeJSON(w, status, map[string]string{"error": name, "message": message})
}

func (m *bskyMock) newSessionLocked() map[string]any {
	m.generation++
	m.access = fmt.Sprintf("access-%d", m.generation)
	m.refresh = fmt.Sprintf("refresh-%d", m.generation)
	return map[string]any{"did": bskySelfDID, "handle": "morph.test", "accessJwt": m.access, "refreshJwt": m.refresh}
}

func (m *bskyMock) serve(w http.ResponseWriter, r *http.Request) {
	nsid := strings.TrimPrefix(r.URL.Path, "/xrpc/")
	raw, _ := io.ReadAll(r.Body)
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	query := r.URL.Query()

	m.mu.Lock()
	defer m.mu.Unlock()

	switch nsid {
	case "com.atproto.server.createSession":
		var body struct{ Identifier, Password string }
		_ = json.Unmarshal(raw, &body)
		if body.Identifier != "morph.test" || body.Password != "app-pass" {
			m.xrpcError(w, http.StatusUnauthorized, "AuthenticationRequired", "Invalid identifier or password")
			return
		}
		m.createSessions++
		m.writeJSON(w, http.StatusOK, m.newSessionLocked())
		return
	case "com.atproto.server.refreshSession":
		if bearer != m.refresh {
			m.xrpcError(w, http.StatusBadRequest, "ExpiredToken", "Token has been revoked")
			return
		}
		m.refreshSessions++
		m.writeJSON(w, http.StatusOK, m.newSessionLocked())
		return
	}

	if bearer == "" || bearer != m.access {
		m.xrpcError(w, http.StatusBadRequest, "ExpiredToken", "Token has expired")
		return
	}
	if strings.HasPrefix(nsid, "chat.bsky.") && r.Header.Get("atproto-proxy") != bskyChatProxy {
		m.chatNoProxy = append(m.chatNoProxy, nsid)
		m.xrpcError(w, http.StatusNotFound, "XRPCNotSupported", "chat methods need the chat proxy")
		return
	}

	switch nsid {
	case "com.atproto.identity.resolveHandle":
		did, ok := m.handles[query.Get("handle")]
		if !ok {
			m.xrpcError(w, http.StatusBadRequest, "InvalidRequest", "Unable to resolve handle")
			return
		}
		m.writeJSON(w, http.StatusOK, map[string]string{"did": did})

	case "chat.bsky.convo.listConvos":
		if m.failListConvos > 0 {
			m.failListConvos--
			m.xrpcError(w, http.StatusBadGateway, "UpstreamFailure", "try again")
			return
		}
		var unread []map[string]any
		for _, convo := range m.convos {
			if n, _ := convo["unreadCount"].(int); n > 0 {
				unread = append(unread, convo)
			}
		}
		page, cursor, ok := bskyPage(query, unread)
		if !ok {
			m.xrpcError(w, http.StatusBadRequest, "InvalidRequest", "limit must be between 1 and 100")
			return
		}
		m.writeJSON(w, http.StatusOK, map[string]any{"convos": page, "cursor": cursor})

	case "chat.bsky.convo.listConvoRequests":
		m.writeJSON(w, http.StatusOK, map[string]any{"requests": m.requests})

	case "chat.bsky.convo.acceptConvo":
		var body struct{ ConvoID string }
		_ = json.Unmarshal(raw, &body)
		m.accepted = append(m.accepted, body.ConvoID)
		var rest []map[string]any
		for _, req := range m.requests {
			if req["id"] != body.ConvoID {
				rest = append(rest, req)
			}
		}
		m.requests = rest
		m.writeJSON(w, http.StatusOK, map[string]any{})

	case "chat.bsky.convo.getMessages":
		page, cursor, ok := bskyPage(query, m.messages[query.Get("convoId")])
		if !ok {
			m.xrpcError(w, http.StatusBadRequest, "InvalidRequest", "limit must be between 1 and 100")
			return
		}
		m.pagesAsked = append(m.pagesAsked, nsid+"?cursor="+query.Get("cursor"))
		m.writeJSON(w, http.StatusOK, map[string]any{"messages": page, "cursor": cursor})

	case "chat.bsky.convo.updateRead":
		var body struct{ ConvoID, MessageID string }
		_ = json.Unmarshal(raw, &body)
		m.read = append(m.read, body.ConvoID+"/"+body.MessageID)
		// Read up to the newest message: nothing is unread. Up to an older one: the rest still is.
		if msgs := m.messages[body.ConvoID]; len(msgs) > 0 && msgs[0]["id"] == body.MessageID {
			for _, convo := range m.convos {
				if convo["id"] == body.ConvoID {
					convo["unreadCount"] = 0
				}
			}
		}
		m.writeJSON(w, http.StatusOK, map[string]any{})

	case "chat.bsky.convo.getConvoForMembers":
		members := query["members"]
		m.membersAsked = append(m.membersAsked, strings.Join(members, ","))
		m.writeJSON(w, http.StatusOK, map[string]any{"convo": map[string]any{"id": "convo-with-" + strings.Join(members, "+")}})

	case "chat.bsky.convo.sendMessage":
		var body struct {
			ConvoID string `json:"convoId"`
			Message struct {
				Text    string      `json:"text"`
				Facets  []bskyFacet `json:"facets"`
				ReplyTo *struct {
					MessageID string `json:"messageId"`
				} `json:"replyTo"`
			} `json:"message"`
		}
		_ = json.Unmarshal(raw, &body)
		sent := bskySentMessage{ConvoID: body.ConvoID, Text: body.Message.Text, Facets: body.Message.Facets, Proxy: r.Header.Get("atproto-proxy")}
		if body.Message.ReplyTo != nil {
			sent.ReplyTo = body.Message.ReplyTo.MessageID
		}
		m.sent = append(m.sent, sent)
		m.writeJSON(w, http.StatusOK, map[string]any{"id": fmt.Sprintf("out-%d", len(m.sent)), "rev": "rz", "text": body.Message.Text})

	case "app.bsky.notification.listNotifications":
		page, cursor, ok := bskyPage(query, m.notifications)
		if !ok {
			m.xrpcError(w, http.StatusBadRequest, "InvalidRequest", "limit must be between 1 and 100")
			return
		}
		m.pagesAsked = append(m.pagesAsked, nsid+"?cursor="+query.Get("cursor"))
		m.writeJSON(w, http.StatusOK, map[string]any{"notifications": page, "cursor": cursor})

	case "app.bsky.notification.updateSeen":
		var body struct{ SeenAt string }
		_ = json.Unmarshal(raw, &body)
		m.seenAt = append(m.seenAt, body.SeenAt)
		// Everything indexed up to that time is read, and nothing after it.
		if seenAt, err := time.Parse(time.RFC3339Nano, body.SeenAt); err == nil {
			for _, n := range m.notifications {
				indexed, _ := n["indexedAt"].(string)
				if at, err := time.Parse(time.RFC3339Nano, indexed); err == nil && !at.After(seenAt) {
					n["isRead"] = true
				}
			}
		}
		m.writeJSON(w, http.StatusOK, map[string]any{})

	case "app.bsky.feed.getPostThread":
		uri := query.Get("uri")
		m.threadAsked = append(m.threadAsked, uri+"?parentHeight="+query.Get("parentHeight"))
		thread, ok := m.threads[uri]
		if !ok {
			m.xrpcError(w, http.StatusBadRequest, "NotFound", "Post not found")
			return
		}
		m.writeJSON(w, http.StatusOK, map[string]any{"thread": thread})

	case "com.atproto.repo.createRecord":
		var body struct {
			Repo       string `json:"repo"`
			Collection string `json:"collection"`
			Record     struct {
				Type      string      `json:"$type"`
				Text      string      `json:"text"`
				CreatedAt string      `json:"createdAt"`
				Facets    []bskyFacet `json:"facets"`
				Reply     *struct {
					Root   bskyStrongRef `json:"root"`
					Parent bskyStrongRef `json:"parent"`
				} `json:"reply"`
				Embed map[string]any `json:"embed"`
			} `json:"record"`
		}
		_ = json.Unmarshal(raw, &body)
		if body.Collection != "app.bsky.feed.post" || body.Record.CreatedAt == "" {
			m.xrpcError(w, http.StatusBadRequest, "InvalidRequest", "not a post")
			return
		}
		n := len(m.records) + 1
		rec := bskyRecord{
			URI: fmt.Sprintf("at://%s/app.bsky.feed.post/new%d", bskySelfDID, n), CID: fmt.Sprintf("cid-new%d", n),
			Repo: body.Repo, Text: body.Record.Text, Facets: body.Record.Facets, Reply: body.Record.Reply,
			Embed: body.Record.Embed, Type: body.Record.Type,
		}
		m.records = append(m.records, rec)
		m.writeJSON(w, http.StatusOK, map[string]string{"uri": rec.URI, "cid": rec.CID})

	default:
		http.NotFound(w, r)
	}
}

func loadBlueskyPlugin(t *testing.T) (*plugins.Plugin, string) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "builtin", "channel-bluesky"))
	if err != nil {
		t.Fatal(err)
	}
	report := plugins.Validate(root)
	if !report.OK() {
		t.Fatalf("plugins.Validate(channel-bluesky): %+v", report.Problems)
	}
	dataDir := t.TempDir()
	plugin, err := plugins.Load(root, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatalf("plugins.Load: %v", err)
	}
	return plugin, dataDir
}

func bskyConfig(m *bskyMock, more map[string]any) map[string]any {
	cfg := map[string]any{
		"identifier":                 "morph.test",
		"app_password":               "app-pass",
		"service_url":                m.srv.URL,
		"dm_enabled":                 true,
		"dm_poll_interval_sec":       0.05,
		"mentions_enabled":           true,
		"mentions_poll_interval_sec": 0.05,
		"thread_context_depth":       6,
		"max_reply_posts":            3,
		"posts_enabled":              true,
	}
	for k, v := range more {
		cfg[k] = v
	}
	return cfg
}

// bskyHost is the plugin's module in a JS host of its own: the test hears what it delivers and
// calls its functions as the runtime would.
type bskyHost struct {
	t    *testing.T
	host *jsHost

	mu       sync.Mutex
	events   []InboundEvent
	statuses []StatusReport
	refuse   func(InboundEvent) error
}

func startBlueskyHost(t *testing.T, plugin *plugins.Plugin, cfg map[string]any) *bskyHost {
	t.Helper()
	h := &bskyHost{t: t}
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:        plugin,
		Config:        cfg,
		RedactSecrets: []string{"app-pass"},
		FileCacheDir:  t.TempDir(),
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnDeliver: func(_ context.Context, ev InboundEvent) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.refuse != nil {
				if err := h.refuse(ev); err != nil {
					return err
				}
			}
			h.events = append(h.events, ev)
			return nil
		},
		OnStatus: func(st StatusReport) {
			h.mu.Lock()
			h.statuses = append(h.statuses, st)
			h.mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	h.host = host
	t.Cleanup(host.Close)
	return h
}

// run calls the module's run(host) until the test ends or stop is called, and gives what it
// returned when it returned at all.
func (h *bskyHost) run() (result chan RunHookResult, stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	result = make(chan RunHookResult, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var res RunHookResult
		if err := h.host.CallHook(ctx, "run", nil, &res); err == nil {
			result <- res
		}
	}()
	stop = func() {
		cancel()
		<-done
	}
	h.t.Cleanup(stop)
	return result, stop
}

func (h *bskyHost) delivered() []InboundEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]InboundEvent(nil), h.events...)
}

func (h *bskyHost) lastStatus() StatusReport {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.statuses) == 0 {
		return StatusReport{}
	}
	return h.statuses[len(h.statuses)-1]
}

func (h *bskyHost) sawStatus(state string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, st := range h.statuses {
		if st.State == state {
			return true
		}
	}
	return false
}

func bskyWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// bskyGraphemes counts the graphemes of text made of letters, spaces, "…" and bskyFamily.
func bskyGraphemes(text string) int {
	return utf8.RuneCountInString(text) - 4*strings.Count(text, bskyFamily)
}

// The session is opened once with the app password and kept: an expired access token is renewed
// with the refresh token, a revoked refresh token falls back to a new login, and a restart reuses
// the saved session instead of logging in again.
func TestBlueskyPluginSessionRefreshAndLoginFallback(t *testing.T) {
	mock := newBskyMock(t)
	plugin, dataDir := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"mentions_enabled": false}))
	_, stop := h.run()

	bskyWait(t, "the channel to be online", func() bool { return h.lastStatus().State == "online" })
	if st := h.lastStatus(); st.Account != "@morph.test" {
		t.Fatalf("status account = %q, want @morph.test", st.Account)
	}
	if creates, refreshes := mock.counts(); creates != 1 || refreshes != 0 {
		t.Fatalf("after start: %d logins, %d refreshes; want 1, 0", creates, refreshes)
	}

	mock.expireAccess()
	bskyWait(t, "the expired access token to be refreshed", func() bool { _, n := mock.counts(); return n == 1 })
	if creates, _ := mock.counts(); creates != 1 {
		t.Fatalf("an expired access token caused %d logins, want the refresh token to be used", creates)
	}

	mock.expireAccess()
	mock.revokeRefresh()
	bskyWait(t, "a new login after the refresh token was refused", func() bool { n, _ := mock.counts(); return n == 2 })
	if _, refreshes := mock.counts(); refreshes != 1 {
		t.Fatalf("refreshes = %d, want 1: the revoked refresh token is not a refresh", refreshes)
	}
	// The mock counts the login when it answers it; the module saves the session after that. The
	// status says nothing here (it was "online" all along), so the saved session itself is awaited.
	statePath := filepath.Join(dataDir, "channel_state.json")
	bskyWait(t, "the new session to be saved", func() bool {
		state, _ := os.ReadFile(statePath)
		return strings.Contains(string(state), `"access-3"`) && strings.Contains(string(state), `"refresh-3"`)
	})
	if st := h.lastStatus(); st.State != "online" {
		t.Fatalf("status = %+v after the new login, want online", st)
	}
	stop()
	h.host.Close()

	state, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"did:plc:morph"`, `"morph.test"`, `"access-3"`, `"refresh-3"`} {
		if !strings.Contains(string(state), want) {
			t.Fatalf("channel_state.json lacks %s: %s", want, state)
		}
	}
	if strings.Contains(string(state), "app-pass") {
		t.Fatalf("channel_state.json holds the app password: %s", state)
	}

	// A restart reuses the saved session.
	again := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"mentions_enabled": false}))
	again.run()
	bskyWait(t, "the restarted channel to be online", func() bool { return again.lastStatus().State == "online" })
	if creates, _ := mock.counts(); creates != 2 {
		t.Fatalf("a restart logged in again: %d logins, want 2", creates)
	}
}

// Refused credentials are not retried in a loop: the status says reauth_needed and run asks to
// be called again much later. Missing credentials say not_configured, without a request.
func TestBlueskyPluginRefusedAndMissingCredentials(t *testing.T) {
	mock := newBskyMock(t)
	plugin, _ := loadBlueskyPlugin(t)

	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"app_password": "wrong-pass"}))
	result, _ := h.run()
	select {
	case res := <-result:
		if res.RetryAfterMS < 5*60*1000 {
			t.Fatalf("retryAfterMs = %d after refused credentials, want minutes", res.RetryAfterMS)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("run did not return after refused credentials")
	}
	if st := h.lastStatus(); st.State != "reauth_needed" {
		t.Fatalf("status = %+v, want reauth_needed", st)
	}
	if creates, _ := mock.counts(); creates != 0 {
		t.Fatalf("the mock accepted a wrong password %d times", creates)
	}

	unset := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"identifier": "", "app_password": ""}))
	result, _ = unset.run()
	select {
	case res := <-result:
		if res.RetryAfterMS < 60*1000 {
			t.Fatalf("retryAfterMs = %d without credentials, want no busy loop", res.RetryAfterMS)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("run did not return without credentials")
	}
	if st := unset.lastStatus(); st.State != "not_configured" || st.Detail == "" {
		t.Fatalf("status = %+v, want not_configured with a hint", st)
	}
}

// Direct messages: an unread conversation and a conversation request are delivered once, oldest
// first, with the sender as Morph writes a DID; a message older than a day is only marked read;
// the reply goes out through the chat proxy with facets counted in UTF-8 bytes.
func TestBlueskyPluginDirectMessages(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	alice := bskyProfile("did:plc:alice", "Alice.Test", "Alice")
	carol := bskyProfile("did:plc:carol", "carol.test", "")
	mock.convos = []map[string]any{bskyConvo("convo-alice", 3, alice)}
	request := bskyConvo("convo-carol", 1, carol)
	request["status"] = "request"
	request["$type"] = "chat.bsky.convo.defs#convoView"
	mock.requests = []map[string]any{request}
	second := bskyMessage("m2", "rev3", "did:plc:alice", "and a second one", now)
	second["replyTo"] = map[string]any{"messageId": "m1"}
	mock.messages["convo-alice"] = []map[string]any{
		// Newest first, as the service lists them.
		second,
		bskyMessage("mine", "rev2b", bskySelfDID, "an old answer of mine", now),
		bskyMessage("m1", "rev2", "did:plc:alice", "hello bluesky", now),
		bskyMessage("m0", "rev1", "did:plc:alice", "from the day before yesterday", now.Add(-49*time.Hour)),
		{"$type": "chat.bsky.convo.defs#deletedMessageView", "id": "gone", "rev": "rev0", "sender": map[string]any{"did": "did:plc:alice"}},
	}
	mock.messages["convo-carol"] = []map[string]any{bskyMessage("c1", "rev1", "did:plc:carol", "may I?", now)}

	plugin, dataDir := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"mentions_enabled": false, "owner_user_ids": "@carol.test"}))
	h.run()

	bskyWait(t, "three delivered messages", func() bool { return len(h.delivered()) >= 3 })
	time.Sleep(300 * time.Millisecond) // several more polls: nothing is delivered twice
	events := h.delivered()
	if len(events) != 3 {
		t.Fatalf("delivered %d events, want 3: %+v", len(events), events)
	}
	first, next, asked := events[0], events[1], events[2]
	if first.MessageID != "m1" || next.MessageID != "m2" {
		t.Fatalf("messages delivered as %q, %q; want m1 then m2", first.MessageID, next.MessageID)
	}
	if first.Mode != "chat" || first.ChatType != "dm" || first.ChatID != "did.plc.alice" || first.SenderID != "did.plc.alice" {
		t.Fatalf("event = %+v, want a dm of chat did.plc.alice from did.plc.alice", first)
	}
	if first.SenderUsername != "alice.test" || first.SenderName != "Alice" || first.Text != "hello bluesky" || first.SenderIsOwner {
		t.Fatalf("event = %+v, want alice.test / Alice / hello bluesky, not an owner", first)
	}
	if _, err := time.Parse(time.RFC3339, first.SentAt); err != nil {
		t.Fatalf("sentAt %q is not RFC 3339: %v", first.SentAt, err)
	}
	if next.ReplyTo != "m1" {
		t.Fatalf("replyTo = %q, want m1", next.ReplyTo)
	}
	if asked.MessageID != "c1" || asked.ChatID != "did.plc.carol" || asked.SenderName != "carol.test" || !asked.SenderIsOwner {
		t.Fatalf("request event = %+v, want c1 from the owner carol.test", asked)
	}

	mock.mu.Lock()
	accepted, read, noProxy := append([]string(nil), mock.accepted...), append([]string(nil), mock.read...), mock.chatNoProxy
	mock.mu.Unlock()
	if len(accepted) != 1 || accepted[0] != "convo-carol" {
		t.Fatalf("accepted = %v, want the request of carol", accepted)
	}
	if len(read) != 2 || read[0] != "convo-alice/m2" || read[1] != "convo-carol/c1" {
		t.Fatalf("marked read = %v, want each conversation up to its last message", read)
	}
	if len(noProxy) != 0 {
		t.Fatalf("chat calls without the chat proxy header: %v", noProxy)
	}

	// The reply, as the runtime sends it: to the event's chat, answering the event's message.
	text := "héllo 👋 see https://example.com/docs, and ask @bob.test (not @nobody.test)."
	var sent SendTextResult
	if err := h.host.CallHook(context.Background(), "sendText", SendTextRequest{ChatID: first.ChatID, Text: text, ReplyTo: first.MessageID}, &sent); err != nil {
		t.Fatalf("sendText: %v", err)
	}
	mock.mu.Lock()
	msgs, members := append([]bskySentMessage(nil), mock.sent...), append([]string(nil), mock.membersAsked...)
	mock.mu.Unlock()
	if len(msgs) != 1 || sent.MessageID != "out-1" {
		t.Fatalf("sent = %+v, result %+v; want one message out-1", msgs, sent)
	}
	got := msgs[0]
	if got.ConvoID != "convo-alice" || got.Text != text || got.ReplyTo != "m1" || got.Proxy != bskyChatProxy {
		t.Fatalf("message = %+v, want it in convo-alice through the chat proxy, answering m1", got)
	}
	if len(members) != 0 {
		t.Fatalf("getConvoForMembers was asked (%v) for a conversation the poll already knew", members)
	}
	if len(got.Facets) != 2 {
		t.Fatalf("facets = %+v, want a link and one mention", got.Facets)
	}
	link, mention := got.Facets[0], got.Facets[1]
	if span := text[link.Index.ByteStart:link.Index.ByteEnd]; span != "https://example.com/docs" || link.Features[0]["uri"] != span ||
		link.Features[0]["$type"] != "app.bsky.richtext.facet#link" {
		t.Fatalf("link facet = %+v over %q", link, span)
	}
	if span := text[mention.Index.ByteStart:mention.Index.ByteEnd]; span != "@bob.test" || mention.Features[0]["did"] != "did:plc:bob" ||
		mention.Features[0]["$type"] != "app.bsky.richtext.facet#mention" {
		t.Fatalf("mention facet = %+v over %q", mention, span)
	}

	state, err := os.ReadFile(filepath.Join(dataDir, "channel_state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"convo-alice":"rev3"`, `"did.plc.alice":"convo-alice"`, `"did.plc.carol":"convo-carol"`} {
		if !strings.Contains(strings.ReplaceAll(string(state), " ", ""), want) {
			t.Fatalf("channel_state.json lacks %s: %s", want, state)
		}
	}
}

// bskyState is the plugin's saved state, without spaces.
func bskyState(dataDir string) string {
	state, _ := os.ReadFile(filepath.Join(dataDir, "channel_state.json"))
	return strings.ReplaceAll(string(state), " ", "")
}

func (h *bskyHost) deliveredIDs() []string {
	var ids []string
	for _, ev := range h.delivered() {
		ids = append(ids, ev.MessageID)
	}
	return ids
}

func (m *bskyMock) readMarks() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.read...)
}

// A message the runtime refuses is never skipped, however often it is refused: neither the read
// position nor the saved revision moves past it, the messages after it wait, and it is delivered
// once the runtime takes it. Other conversations go on meanwhile. A server fault backs off and
// polling resumes.
func TestBlueskyPluginRetriesUndeliveredMessageAndServerFaults(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	mock.failListConvos = 2
	mock.convos = []map[string]any{
		bskyConvo("convo-alice", 3, bskyProfile("did:plc:alice", "alice.test", "Alice")),
		bskyConvo("convo-bob", 1, bskyProfile("did:plc:bob", "bob.test", "Bob")),
	}
	mock.messages["convo-alice"] = []map[string]any{
		bskyMessage("m3", "rev3", "did:plc:alice", "third", now),
		bskyMessage("m2", "rev2", "did:plc:alice", "second", now),
		bskyMessage("m1", "rev1", "did:plc:alice", "first", now),
	}
	mock.messages["convo-bob"] = []map[string]any{bskyMessage("b1", "rev1", "did:plc:bob", "from bob", now)}
	plugin, dataDir := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"mentions_enabled": false}))
	// Both are read and written under h.mu, which OnDeliver holds while it asks refuse.
	hold, refused := true, 0
	h.refuse = func(ev InboundEvent) error {
		if ev.MessageID == "m2" && hold {
			refused++
			return fmt.Errorf("the conversation's queue is full")
		}
		return nil
	}
	h.run()

	bskyWait(t, "the status to show the server fault", func() bool { return h.sawStatus("disconnected") })
	// Refused more often than any number of tries a message could be given up after.
	bskyWait(t, "m2 to be refused five times, with m1 and b1 delivered", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return refused >= 5 && len(h.events) >= 2
	})
	if got := strings.Join(h.deliveredIDs(), ","); got != "m1,b1" {
		t.Fatalf("delivered %q while m2 is refused, want m1 and, from the other conversation, b1", got)
	}
	read := strings.Join(mock.readMarks(), ",")
	if !strings.Contains(read, "convo-alice/m1") || !strings.Contains(read, "convo-bob/b1") {
		t.Fatalf("marked read = %q, want alice's conversation up to m1 and bob's up to b1", read)
	}
	if strings.Contains(read, "convo-alice/m2") || strings.Contains(read, "convo-alice/m3") {
		t.Fatalf("marked read = %q: the read position moved past the undelivered m2", read)
	}
	if state := bskyState(dataDir); !strings.Contains(state, `"convo-alice":"rev1"`) {
		t.Fatalf("channel_state.json does not keep alice's conversation at rev1, before the undelivered m2: %s", state)
	}

	h.mu.Lock()
	hold = false
	h.mu.Unlock()
	// The read mark is the last thing a round does for the conversation: that is what is awaited.
	bskyWait(t, "alice's conversation to be marked read up to m3", func() bool {
		marks := mock.readMarks()
		return len(marks) > 0 && marks[len(marks)-1] == "convo-alice/m3"
	})
	if got := strings.Join(h.deliveredIDs(), ","); got != "m1,b1,m2,m3" {
		t.Fatalf("delivered %q, want m2 and then m3 once m2 is taken, and nothing twice", got)
	}
	if state := bskyState(dataDir); !strings.Contains(state, `"convo-alice":"rev3"`) {
		t.Fatalf("channel_state.json does not have alice's conversation at rev3: %s", state)
	}
	bskyWait(t, "the status to recover", func() bool { return h.lastStatus().State == "online" })
}

// A backlog longer than one page of messages is read to its end before the conversation is
// marked read: every message of the last day is delivered, oldest first, and older ones are not.
func TestBlueskyPluginDirectMessageBacklogOverOnePage(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	const backlog = 130
	var messages []map[string]any
	var want []string
	for i := backlog; i >= 1; i-- { // newest first, as the service lists them
		id := fmt.Sprintf("m%03d", i)
		messages = append(messages, bskyMessage(id, fmt.Sprintf("rev%03d", i), "did:plc:alice", "message "+id, now.Add(-time.Duration(backlog-i)*time.Minute)))
		want = append([]string{id}, want...)
	}
	// Beyond the last day: the pages end here, and these are only marked read.
	for i := 0; i < 150; i++ {
		id := fmt.Sprintf("old%03d", 150-i)
		messages = append(messages, bskyMessage(id, fmt.Sprintf("old%03d", 150-i), "did:plc:alice", "long ago", now.Add(-48*time.Hour-time.Duration(i)*time.Minute)))
	}
	mock.convos = []map[string]any{bskyConvo("convo-alice", backlog, bskyProfile("did:plc:alice", "alice.test", "Alice"))}
	mock.messages["convo-alice"] = messages

	plugin, dataDir := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"mentions_enabled": false}))
	h.run()

	bskyWait(t, "the conversation to be marked read", func() bool { return len(mock.readMarks()) > 0 })
	if got := h.deliveredIDs(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("delivered %d messages %v, want all %d of the backlog, oldest first", len(got), got, backlog)
	}
	if marks := mock.readMarks(); marks[0] != fmt.Sprintf("convo-alice/m%03d", backlog) {
		t.Fatalf("marked read = %v, want the conversation read up to its newest message", marks)
	}
	if state := bskyState(dataDir); !strings.Contains(state, fmt.Sprintf(`"convo-alice":"rev%03d"`, backlog)) {
		t.Fatalf("channel_state.json does not have the conversation at its newest revision: %s", state)
	}
	mock.mu.Lock()
	pages := strings.Join(mock.pagesAsked, " ")
	mock.mu.Unlock()
	// Two pages hold the backlog and reach the old messages; the third is not needed.
	if pages != "chat.bsky.convo.getMessages?cursor= chat.bsky.convo.getMessages?cursor=100" {
		t.Fatalf("pages read = %q, want the first two pages of the conversation and no more", pages)
	}
	time.Sleep(200 * time.Millisecond) // more polls: nothing is delivered twice
	if n := len(h.delivered()); n != backlog {
		t.Fatalf("%d messages delivered after more polls, want %d", n, backlog)
	}
}

// The allow list admits only its users, by DID or by handle, and a list whose handle cannot be
// resolved still admits nobody else. A self-labelled bot is not answered unless it is listed.
func TestBlueskyPluginDirectMessageAllowList(t *testing.T) {
	now := time.Now()
	bot := bskyProfile("did:plc:bot", "bot.test", "Bot")
	bot["labels"] = []map[string]any{{"src": "did:plc:bot", "val": "bot"}}
	fill := func(mock *bskyMock) {
		mock.convos = []map[string]any{
			bskyConvo("convo-alice", 1, bskyProfile("did:plc:alice", "alice.test", "Alice")),
			bskyConvo("convo-bob", 1, bskyProfile("did:plc:bob", "bob.test", "Bob")),
			bskyConvo("convo-mallory", 1, bskyProfile("did:plc:mallory", "mallory.test", "Mallory")),
			bskyConvo("convo-bot", 1, bot),
		}
		mock.messages["convo-alice"] = []map[string]any{bskyMessage("a1", "rev1", "did:plc:alice", "from alice", now)}
		mock.messages["convo-bob"] = []map[string]any{bskyMessage("b1", "rev1", "did:plc:bob", "from bob", now)}
		mock.messages["convo-mallory"] = []map[string]any{bskyMessage("x1", "rev1", "did:plc:mallory", "from mallory", now)}
		mock.messages["convo-bot"] = []map[string]any{bskyMessage("r1", "rev1", "did:plc:bot", "from a bot", now)}
	}
	senders := func(h *bskyHost) string {
		var ids []string
		for _, ev := range h.delivered() {
			ids = append(ids, ev.SenderID)
		}
		return strings.Join(ids, ",")
	}

	for _, tc := range []struct {
		name    string
		allowed string
		want    string
	}{
		{name: "empty admits everyone but bots", allowed: "", want: "did.plc.alice,did.plc.bob,did.plc.mallory"},
		{name: "a handle and a DID", allowed: "@alice.test, did:plc:bob", want: "did.plc.alice,did.plc.bob"},
		{name: "a listed bot", allowed: "did:plc:bot", want: "did.plc.bot"},
		{name: "a handle that does not resolve admits nobody", allowed: "ghost.test", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newBskyMock(t)
			fill(mock)
			plugin, _ := loadBlueskyPlugin(t) // a store of its own: what one case saw is not seen by the next
			h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"mentions_enabled": false, "dm_allowed_user_ids": tc.allowed}))
			h.run()
			bskyWait(t, "the channel to be online", func() bool { return h.lastStatus().State == "online" })
			if tc.want != "" {
				bskyWait(t, "the admitted messages", func() bool { return len(h.delivered()) >= strings.Count(tc.want, ",")+1 })
			}
			time.Sleep(250 * time.Millisecond)
			if got := senders(h); got != tc.want {
				t.Fatalf("delivered from %q, want %q", got, tc.want)
			}
		})
	}
}

// Mentions: a new mention is delivered once with the thread above it, and never one that is
// read, older than a day, the account's own, from a blocked user or from an unlisted bot. The
// answer is posted as a chain under the mention, in posts of at most 300 graphemes.
func TestBlueskyPluginMentionsAndReplyChain(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	alice := bskyProfile("did:plc:alice", "alice.test", "Alice")
	carol := bskyProfile("did:plc:carol", "carol.test", "Carol")
	bot := bskyProfile("did:plc:bot", "bot.test", "Bot")
	bot["labels"] = []map[string]any{{"src": "did:plc:bot", "val": "bot"}}
	rootURI, mentionURI := "at://did:plc:carol/app.bsky.feed.post/root1", "at://did:plc:alice/app.bsky.feed.post/ask2"
	replyTo := map[string]any{
		"root":   map[string]any{"uri": rootURI, "cid": "cid-root1"},
		"parent": map[string]any{"uri": rootURI, "cid": "cid-root1"},
	}
	read := bskyNotification("mention", "at://did:plc:alice/app.bsky.feed.post/read", "cid-read", alice, map[string]any{"text": "already read"}, now)
	read["isRead"] = true
	mock.notifications = []map[string]any{
		// Newest first, as the service lists them.
		bskyNotification("quote", "at://did:plc:alice/app.bsky.feed.post/quote3", "cid-quote3", alice, map[string]any{"text": "quoting you"}, now.Add(time.Second)),
		bskyNotification("mention", mentionURI, "cid-ask2", alice, map[string]any{"text": "@morph.test what is the plugin architecture?", "reply": replyTo}, now),
		read,
		bskyNotification("mention", "at://did:plc:alice/app.bsky.feed.post/old", "cid-old", alice, map[string]any{"text": "three days ago"}, now.Add(-72*time.Hour)),
		bskyNotification("reply", "at://did:plc:morph/app.bsky.feed.post/self", "cid-self", bskyProfile(bskySelfDID, "morph.test", "Morph"), map[string]any{"text": "my own"}, now),
		bskyNotification("mention", "at://did:plc:mallory/app.bsky.feed.post/spam", "cid-spam", bskyProfile("did:plc:mallory", "mallory.test", "Mallory"), map[string]any{"text": "blocked"}, now),
		bskyNotification("mention", "at://did:plc:bot/app.bsky.feed.post/loop", "cid-loop", bot, map[string]any{"text": "bot talk"}, now),
	}
	mock.threads[mentionURI] = bskyThreadNode(mentionURI, "cid-ask2", alice, "@morph.test what is the plugin architecture?",
		bskyThreadNode(rootURI, "cid-root1", carol, "Thread root: channels are plugins now", nil))

	plugin, _ := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"dm_enabled": false, "mentions_blocked_user_ids": "mallory.test"}))
	h.run()

	bskyWait(t, "two delivered mentions", func() bool { return len(h.delivered()) >= 2 })
	time.Sleep(300 * time.Millisecond) // several more polls: nothing is delivered twice
	events := h.delivered()
	if len(events) != 2 {
		t.Fatalf("delivered %d events, want the mention and the quote: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Mode != "mention" || ev.MessageID != mentionURI || ev.SenderID != "did.plc.alice" || ev.SenderUsername != "alice.test" {
		t.Fatalf("event = %+v, want the mention of alice", ev)
	}
	if ev.ChatID != "thread.did.plc.carol.root1" || strings.ContainsAny(ev.ChatID, ":/ ") {
		t.Fatalf("chatId = %q, want the thread's root without colons or slashes", ev.ChatID)
	}
	if ev.Text != "what is the plugin architecture?" || !ev.MentionedSelf {
		t.Fatalf("event = %+v, want the text without the leading mention of the account", ev)
	}
	if len(ev.ThreadContext) != 1 || ev.ThreadContext[0] != "@carol.test: Thread root: channels are plugins now" {
		t.Fatalf("threadContext = %q, want the root post", ev.ThreadContext)
	}
	if events[1].MessageID != "at://did:plc:alice/app.bsky.feed.post/quote3" || events[1].ChatID != "thread.did.plc.alice.quote3" {
		t.Fatalf("second event = %+v, want the quote, a thread of its own", events[1])
	}
	mock.mu.Lock()
	seenAt, asked := append([]string(nil), mock.seenAt...), append([]string(nil), mock.threadAsked...)
	mock.mu.Unlock()
	if len(seenAt) == 0 || seenAt[0] != now.Add(time.Second).UTC().Format(time.RFC3339Nano) {
		t.Fatalf("updateSeen = %v, want the newest notification's time", seenAt)
	}
	if len(asked) == 0 || asked[0] != mentionURI+"?parentHeight=6" {
		t.Fatalf("getPostThread = %v, want the mention with thread_context_depth parents", asked)
	}

	// The answer: 960 graphemes, 1200 code points. Three posts are allowed.
	answer := strings.TrimSpace(strings.Repeat("morph plugins "+bskyFamily+" ", 60))
	if err := h.host.CallHook(context.Background(), "replyMention", MentionReplyRequest{ChatID: ev.ChatID, ReplyTo: ev.MessageID, Text: answer}, nil); err != nil {
		t.Fatalf("replyMention: %v", err)
	}
	mock.mu.Lock()
	records := append([]bskyRecord(nil), mock.records...)
	mock.mu.Unlock()
	if len(records) != 3 {
		t.Fatalf("posted %d records, want max_reply_posts = 3", len(records))
	}
	parent := bskyStrongRef{URI: mentionURI, CID: "cid-ask2"}
	for i, rec := range records {
		if rec.Repo != bskySelfDID || rec.Type != "app.bsky.feed.post" {
			t.Fatalf("record %d = %+v, want a post in the account's repo", i, rec)
		}
		if n := bskyGraphemes(rec.Text); n > 300 {
			t.Fatalf("record %d has %d graphemes, want at most 300", i, n)
		}
		if strings.Contains(rec.Text, "\u200d") != strings.Contains(rec.Text, bskyFamily) || strings.HasPrefix(rec.Text, "\u200d") {
			t.Fatalf("record %d cuts a grapheme in two: %q", i, rec.Text)
		}
		if rec.Reply == nil || rec.Reply.Root != (bskyStrongRef{URI: rootURI, CID: "cid-root1"}) || rec.Reply.Parent != parent {
			t.Fatalf("record %d reply = %+v, want root %s and parent %+v", i, rec.Reply, rootURI, parent)
		}
		parent = bskyStrongRef{URI: rec.URI, CID: rec.CID}
	}
	if runes := utf8.RuneCountInString(records[0].Text); runes <= 300 {
		t.Fatalf("the first post has %d code points: posts are cut by code points, not graphemes", runes)
	}
	if !strings.HasSuffix(records[2].Text, "…") {
		t.Fatalf("the last post does not say the answer was cut: %q", records[2].Text)
	}
}

// A backlog longer than one page of notifications is read to its end before the service is told
// what was seen: every unread mention of the last day is delivered, oldest first.
func TestBlueskyPluginMentionBacklogOverOnePage(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	alice := bskyProfile("did:plc:alice", "alice.test", "Alice")
	const backlog = 120
	var want []string
	for i := backlog; i >= 1; i-- { // newest first, as the service lists them
		uri := fmt.Sprintf("at://did:plc:alice/app.bsky.feed.post/p%03d", i)
		mock.notifications = append(mock.notifications, bskyNotification("mention", uri, fmt.Sprintf("cid-%03d", i), alice,
			map[string]any{"text": fmt.Sprintf("@morph.test question %d", i)}, now.Add(-time.Duration(backlog-i)*time.Minute)))
		want = append([]string{uri}, want...)
	}
	// Read already: the pages end here.
	for i := 0; i < 150; i++ {
		n := bskyNotification("mention", fmt.Sprintf("at://did:plc:alice/app.bsky.feed.post/read%03d", i), "cid-read", alice,
			map[string]any{"text": "@morph.test answered before"}, now.Add(-5*time.Hour-time.Duration(i)*time.Minute))
		n["isRead"] = true
		mock.notifications = append(mock.notifications, n)
	}
	newest := now.UTC().Format(time.RFC3339Nano)

	plugin, _ := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"dm_enabled": false, "thread_context_depth": 0}))
	h.run()

	seenAt := func() []string {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return append([]string(nil), mock.seenAt...)
	}
	bskyWait(t, "the notifications to be marked seen", func() bool { return len(seenAt()) > 0 })
	if got := h.deliveredIDs(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("delivered %d mentions %v, want all %d of the backlog, oldest first", len(got), got, backlog)
	}
	if got := seenAt(); got[0] != newest {
		t.Fatalf("updateSeen = %v, want the newest notification's time %s", got, newest)
	}
	mock.mu.Lock()
	pages := strings.Join(mock.pagesAsked[:2], " ")
	mock.mu.Unlock()
	if pages != "app.bsky.notification.listNotifications?cursor= app.bsky.notification.listNotifications?cursor=100" {
		t.Fatalf("pages read = %q, want the first two pages", pages)
	}
	time.Sleep(200 * time.Millisecond) // more polls: nothing is delivered twice, no page but the first is read
	if n := len(h.delivered()); n != backlog {
		t.Fatalf("%d mentions delivered after more polls, want %d", n, backlog)
	}
	mock.mu.Lock()
	later := append([]string(nil), mock.pagesAsked[2:]...)
	mock.mu.Unlock()
	for _, page := range later {
		if page != "app.bsky.notification.listNotifications?cursor=" {
			t.Fatalf("a later poll read %q: with everything seen, the first page is enough", page)
		}
	}
}

// A mention the runtime refuses is never skipped, however often it is refused: it is not marked
// seen, the service is told that notifications were seen only up to the one before it, and the
// later posts of its thread wait for it. Other threads go on meanwhile.
func TestBlueskyPluginUndeliveredMentionIsNotMarkedSeen(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	alice := bskyProfile("did:plc:alice", "alice.test", "Alice")
	uri := func(rkey string) string { return "at://did:plc:alice/app.bsky.feed.post/" + rkey }
	at := func(seconds int) time.Time { return now.Add(time.Duration(seconds-10) * time.Second) }
	stamp := func(seconds int) string { return at(seconds).UTC().Format(time.RFC3339Nano) }
	inThread := map[string]any{
		"root":   map[string]any{"uri": uri("stuck"), "cid": "cid-stuck"},
		"parent": map[string]any{"uri": uri("stuck"), "cid": "cid-stuck"},
	}
	mock.notifications = []map[string]any{
		// Newest first, as the service lists them.
		bskyNotification("mention", uri("after"), "cid-after", alice, map[string]any{"text": "@morph.test and in the same thread", "reply": inThread}, at(5)),
		bskyNotification("mention", uri("other"), "cid-other", alice, map[string]any{"text": "@morph.test another thread"}, at(4)),
		bskyNotification("mention", uri("stuck"), "cid-stuck", alice, map[string]any{"text": "@morph.test the one that is refused"}, at(3)),
		bskyNotification("mention", uri("second"), "cid-second", alice, map[string]any{"text": "@morph.test second"}, at(2)),
		bskyNotification("mention", uri("first"), "cid-first", alice, map[string]any{"text": "@morph.test first"}, at(1)),
	}
	plugin, dataDir := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"dm_enabled": false, "thread_context_depth": 0}))
	// Both are read and written under h.mu, which OnDeliver holds while it asks refuse.
	hold, refused := true, 0
	h.refuse = func(ev InboundEvent) error {
		if ev.MessageID == uri("stuck") && hold {
			refused++
			return fmt.Errorf("the conversation's queue is full")
		}
		return nil
	}
	h.run()
	seenAt := func() []string {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return append([]string(nil), mock.seenAt...)
	}

	// Refused more often than any number of tries a mention could be given up after.
	bskyWait(t, "the mention to be refused five times", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return refused >= 5
	})
	if got, want := strings.Join(h.deliveredIDs(), ","), strings.Join([]string{uri("first"), uri("second"), uri("other")}, ","); got != want {
		t.Fatalf("delivered %q while a mention is refused, want the ones before it and the other thread's: %q", got, want)
	}
	if got := seenAt(); len(got) == 0 {
		t.Fatal("updateSeen was not sent for the notifications before the refused mention")
	} else {
		for _, value := range got {
			if value != stamp(2) {
				t.Fatalf("updateSeen = %v, want only %s: the time of the notification before the refused mention", got, stamp(2))
			}
		}
	}
	var saved struct {
		Seen []string `json:"mentions_seen"`
	}
	if err := json.Unmarshal([]byte(bskyState(dataDir)), &saved); err != nil {
		t.Fatalf("channel_state.json: %v", err)
	}
	if got, want := strings.Join(saved.Seen, ","), strings.Join([]string{uri("first"), uri("second"), uri("other")}, ","); got != want {
		t.Fatalf("mentions_seen = %q, want %q: neither the refused mention nor the one waiting for it", got, want)
	}

	h.mu.Lock()
	hold = false
	h.mu.Unlock()
	// updateSeen is the last thing a round does: that is what is awaited.
	bskyWait(t, "the notifications to be marked seen up to the newest", func() bool {
		got := seenAt()
		return len(got) > 0 && got[len(got)-1] == stamp(5)
	})
	want := strings.Join([]string{uri("first"), uri("second"), uri("other"), uri("stuck"), uri("after")}, ",")
	if got := strings.Join(h.deliveredIDs(), ","); got != want {
		t.Fatalf("delivered %q, want the refused mention and then its thread's next post, and nothing twice: %q", got, want)
	}
}

// The allow list of mentions admits only its users.
func TestBlueskyPluginMentionAllowList(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	mock.notifications = []map[string]any{
		bskyNotification("mention", "at://did:plc:bob/app.bsky.feed.post/b1", "cid-b1", bskyProfile("did:plc:bob", "bob.test", "Bob"), map[string]any{"text": "hi from bob"}, now),
		bskyNotification("mention", "at://did:plc:alice/app.bsky.feed.post/a1", "cid-a1", bskyProfile("did:plc:alice", "alice.test", "Alice"), map[string]any{"text": "hi from alice"}, now),
	}
	plugin, _ := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"dm_enabled": false, "mentions_allowed_user_ids": "alice.test", "thread_context_depth": 0}))
	h.run()
	bskyWait(t, "the allowed mention", func() bool { return len(h.delivered()) >= 1 })
	time.Sleep(250 * time.Millisecond)
	events := h.delivered()
	if len(events) != 1 || events[0].SenderID != "did.plc.alice" || len(events[0].ThreadContext) != 0 {
		t.Fatalf("delivered %+v, want only alice's mention, without thread context", events)
	}
	mock.mu.Lock()
	asked := mock.threadAsked
	mock.mu.Unlock()
	if len(asked) != 0 {
		t.Fatalf("getPostThread was asked (%v) with thread_context_depth 0", asked)
	}
}

// createPost publishes a post with its facets, cuts a long text into a chain of posts of at most
// 300 graphemes, posts an explicit thread, and answers or quotes a post it is given.
func TestBlueskyPluginCreatePost(t *testing.T) {
	mock := newBskyMock(t)
	quoted := "at://did:plc:carol/app.bsky.feed.post/q1"
	mock.threads[quoted] = bskyThreadNode(quoted, "cid-q1", bskyProfile("did:plc:carol", "carol.test", "Carol"), "quote me", nil)
	plugin, _ := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, nil))
	ctx := context.Background()
	recordsFrom := func(n int) []bskyRecord {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return append([]bskyRecord(nil), mock.records[n:]...)
	}

	var one livesend.PostResult
	text := "Morph ships channel plugins 🎉 https://example.com/release. Thanks @alice.test!"
	if err := h.host.CallHook(ctx, "createPost", livesend.PostRequest{Text: text, QuotePostID: "https://bsky.app/profile/carol.test/post/q1"}, &one); err != nil {
		t.Fatalf("createPost: %v", err)
	}
	recs := recordsFrom(0)
	if len(recs) != 1 || recs[0].Text != text || recs[0].Reply != nil {
		t.Fatalf("records = %+v, want the one post", recs)
	}
	if one.Channel != "bluesky" || len(one.PostIDs) != 1 || one.PostIDs[0] != recs[0].URI || one.URL != "https://bsky.app/profile/morph.test/post/new1" {
		t.Fatalf("result = %+v", one)
	}
	if len(recs[0].Facets) != 2 {
		t.Fatalf("facets = %+v, want a link and a mention", recs[0].Facets)
	}
	if f := recs[0].Facets[0]; text[f.Index.ByteStart:f.Index.ByteEnd] != "https://example.com/release" {
		t.Fatalf("link facet covers %q", text[f.Index.ByteStart:f.Index.ByteEnd])
	}
	if f := recs[0].Facets[1]; text[f.Index.ByteStart:f.Index.ByteEnd] != "@alice.test" || f.Features[0]["did"] != "did:plc:alice" {
		t.Fatalf("mention facet = %+v over %q", f, text[f.Index.ByteStart:f.Index.ByteEnd])
	}
	embed, _ := recs[0].Embed["record"].(map[string]any)
	if recs[0].Embed["$type"] != "app.bsky.embed.record" || embed["uri"] != quoted || embed["cid"] != "cid-q1" {
		t.Fatalf("embed = %+v, want the quoted post", recs[0].Embed)
	}

	// 640 graphemes: three posts, chained under the first.
	var long livesend.PostResult
	if err := h.host.CallHook(ctx, "createPost", livesend.PostRequest{Text: strings.TrimSpace(strings.Repeat("morph plugins "+bskyFamily+" ", 40))}, &long); err != nil {
		t.Fatalf("createPost (long): %v", err)
	}
	recs = recordsFrom(1)
	if len(recs) != 3 || len(long.PostIDs) != 3 {
		t.Fatalf("a text of 640 graphemes became %d posts (%+v), want 3", len(recs), long)
	}
	root := bskyStrongRef{URI: recs[0].URI, CID: recs[0].CID}
	if recs[0].Reply != nil {
		t.Fatalf("the first post of a thread is a reply: %+v", recs[0].Reply)
	}
	for i, rec := range recs {
		if n := bskyGraphemes(rec.Text); n > 300 || n == 0 {
			t.Fatalf("post %d has %d graphemes", i, n)
		}
		if i == 0 {
			continue
		}
		prev := bskyStrongRef{URI: recs[i-1].URI, CID: recs[i-1].CID}
		if rec.Reply == nil || rec.Reply.Root != root || rec.Reply.Parent != prev {
			t.Fatalf("post %d reply = %+v, want root %+v and parent %+v", i, rec.Reply, root, prev)
		}
	}
	if strings.HasSuffix(recs[2].Text, "…") {
		t.Fatalf("a text that fits three posts was cut: %q", recs[2].Text)
	}

	// An explicit thread, as an answer to a post.
	var thread livesend.PostResult
	if err := h.host.CallHook(ctx, "createPost", livesend.PostRequest{Thread: []string{"one", "two"}, ReplyToID: quoted}, &thread); err != nil {
		t.Fatalf("createPost (thread): %v", err)
	}
	recs = recordsFrom(4)
	target := bskyStrongRef{URI: quoted, CID: "cid-q1"}
	if len(recs) != 2 || recs[0].Text != "one" || recs[1].Text != "two" ||
		recs[0].Reply == nil || recs[0].Reply.Root != target || recs[0].Reply.Parent != target ||
		recs[1].Reply == nil || recs[1].Reply.Root != target || recs[1].Reply.Parent != (bskyStrongRef{URI: recs[0].URI, CID: recs[0].CID}) {
		t.Fatalf("thread records = %+v, want two posts under %s", recs, quoted)
	}

	// A thread longer than max_reply_posts is refused whole, not cut.
	err := h.host.CallHook(ctx, "createPost", livesend.PostRequest{Thread: []string{"1", "2", "3", "4"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "max_reply_posts") {
		t.Fatalf("a thread of four posts: err = %v, want it refused for max_reply_posts", err)
	}
	if got := len(recordsFrom(0)); got != 6 {
		t.Fatalf("%d records after a refused thread, want 6", got)
	}

	// posts_enabled = false refuses every proactive post.
	off := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"posts_enabled": false}))
	err = off.host.CallHook(ctx, "createPost", livesend.PostRequest{Text: "nope"}, nil)
	if err == nil || !strings.Contains(err.Error(), "posts_enabled=false") {
		t.Fatalf("createPost with posts_enabled=false: err = %v", err)
	}
	if got := len(recordsFrom(0)); got != 6 {
		t.Fatalf("%d records with posts disabled, want 6", got)
	}
}

// sendProactive opens the conversation with a user named by DID (in either form) or by handle and
// sends the text there; the heartbeat's targets are the owners, as DIDs.
func TestBlueskyPluginProactiveMessagesAndNotifyTargets(t *testing.T) {
	mock := newBskyMock(t)
	plugin, _ := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"owner_user_ids": "alice.test, did:plc:dave, ghost.test"}))
	ctx := context.Background()

	for _, req := range []ProactiveSendRequest{
		{Target: "bluesky:did:plc:alice", Protocol: "bluesky", PeerID: "did:plc:alice", Text: "to a DID"},
		{Target: "bluesky_user:did.plc.alice", Protocol: "bluesky_user", PeerID: "did.plc.alice", Text: "to a contact"},
		{Target: "bluesky:@bob.test", Protocol: "bluesky", PeerID: "@bob.test", Text: "to a handle"},
	} {
		if err := h.host.CallHook(ctx, "sendProactive", req, nil); err != nil {
			t.Fatalf("sendProactive(%s): %v", req.Target, err)
		}
	}
	mock.mu.Lock()
	sent, members := append([]bskySentMessage(nil), mock.sent...), append([]string(nil), mock.membersAsked...)
	mock.mu.Unlock()
	if len(sent) != 3 || sent[0].ConvoID != "convo-with-did:plc:alice" || sent[1].ConvoID != "convo-with-did:plc:alice" || sent[2].ConvoID != "convo-with-did:plc:bob" {
		t.Fatalf("sent = %+v, want two messages to alice and one to bob", sent)
	}
	if sent[0].Text != "to a DID" || sent[0].Proxy != bskyChatProxy || sent[0].ReplyTo != "" {
		t.Fatalf("message = %+v, want it through the chat proxy, answering nothing", sent[0])
	}
	if len(members) != 2 {
		t.Fatalf("getConvoForMembers asked %v, want once for each user", members)
	}

	if err := h.host.CallHook(ctx, "sendProactive", ProactiveSendRequest{Target: "bluesky:ghost.test", Protocol: "bluesky", PeerID: "ghost.test", Text: "x"}, nil); err == nil ||
		!strings.Contains(err.Error(), "ghost.test") {
		t.Fatalf("sendProactive to an unknown handle: err = %v", err)
	}
	if err := h.host.CallHook(ctx, "sendProactive", ProactiveSendRequest{Target: "bluesky:did:plc:alice", Protocol: "bluesky", PeerID: "did:plc:alice", FilePath: "/tmp/x"}, nil); err == nil {
		t.Fatal("sendProactive without text was accepted")
	}

	// A message over 1000 graphemes is sent as two.
	if err := h.host.CallHook(ctx, "sendText", SendTextRequest{ChatID: "did.plc.alice", Text: strings.Repeat("word ", 250)}, nil); err != nil {
		t.Fatalf("sendText (long): %v", err)
	}
	mock.mu.Lock()
	tail := append([]bskySentMessage(nil), mock.sent[3:]...)
	mock.mu.Unlock()
	if len(tail) != 2 || utf8.RuneCountInString(tail[0].Text) > 1000 || utf8.RuneCountInString(tail[1].Text) > 1000 {
		t.Fatalf("a text of 1249 characters was sent as %d messages", len(tail))
	}

	var targets []string
	if err := h.host.CallHook(ctx, "notifyTargets", nil, &targets); err != nil {
		t.Fatalf("notifyTargets: %v", err)
	}
	if strings.Join(targets, ",") != "did.plc.alice,did.plc.dave" {
		t.Fatalf("notifyTargets = %v, want the owners that resolve, as DIDs without colons", targets)
	}
}

type bskyTestLLM struct {
	mu        sync.Mutex
	sawThread bool
	ownerTool bool
	otherTool bool
}

func (l *bskyTestLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	var prompt strings.Builder
	for _, msg := range req.Messages {
		prompt.WriteString(msg.Content)
		prompt.WriteByte('\n')
	}
	hasPost := false
	for _, tool := range req.Tools {
		if tool.Name == "channel_post" {
			hasPost = true
		}
	}
	text := prompt.String()
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case strings.Contains(text, "what is the plugin architecture?"):
		if strings.Contains(text, "Thread root: channels are plugins now") {
			l.sawThread = true
		}
		return llm.Result{Text: `{"type":"final","output":"Channels are JavaScript plugins. See https://example.com/plugins"}`}, nil
	case strings.Contains(text, "owner says hi"):
		l.ownerTool = hasPost
		return llm.Result{Text: `{"type":"final","output":"hello owner"}`}, nil
	case strings.Contains(text, "stranger says hi"):
		l.otherTool = hasPost
		return llm.Result{Text: `{"type":"final","output":"hello stranger"}`}, nil
	}
	return llm.Result{Text: `{"type":"final","output":"ok"}`}, nil
}

// The whole channel under the runtime: a direct message is answered in its conversation, a
// mention in its thread, the owner (named by handle) gets the posting tool and a stranger does
// not, and contacts_send reaches a Bluesky contact through the running channel.
func TestBlueskyPluginEndToEnd(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	alice := bskyProfile("did:plc:alice", "alice.test", "Alice")
	mock.convos = []map[string]any{
		bskyConvo("convo-alice", 1, alice),
		bskyConvo("convo-eve", 1, bskyProfile("did:plc:eve", "eve.test", "Eve")),
	}
	mock.messages["convo-alice"] = []map[string]any{bskyMessage("m1", "rev1", "did:plc:alice", "owner says hi", now)}
	mock.messages["convo-eve"] = []map[string]any{bskyMessage("e1", "rev1", "did:plc:eve", "stranger says hi", now)}
	rootURI, mentionURI := "at://did:plc:carol/app.bsky.feed.post/root1", "at://did:plc:eve/app.bsky.feed.post/ask2"
	mock.notifications = []map[string]any{
		bskyNotification("mention", mentionURI, "cid-ask2", bskyProfile("did:plc:eve", "eve.test", "Eve"), map[string]any{
			"text": "@morph.test what is the plugin architecture?",
			"reply": map[string]any{
				"root":   map[string]any{"uri": rootURI, "cid": "cid-root1"},
				"parent": map[string]any{"uri": rootURI, "cid": "cid-root1"},
			},
		}, now),
	}
	mock.threads[mentionURI] = bskyThreadNode(mentionURI, "cid-ask2", bskyProfile("did:plc:eve", "eve.test", "Eve"), "@morph.test what is the plugin architecture?",
		bskyThreadNode(rootURI, "cid-root1", bskyProfile("did:plc:carol", "carol.test", "Carol"), "Thread root: channels are plugins now", nil))

	plugin, _ := loadBlueskyPlugin(t)
	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	llmStub := &bskyTestLLM{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := Dependencies{
		CommonDependencies: depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return logger, nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return llmStub, nil },
			Registry:        func() *tools.Registry { return tools.NewRegistry() },
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: paths,
		},
	}

	var statusMu sync.Mutex
	var status StatusReport
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin:        plugin,
			Config:        bskyConfig(mock, map[string]any{"owner_user_ids": "alice.test"}),
			RedactSecrets: []string{"app-pass"},
			FileCacheDir:  cacheDir,
			OnStatusChange: func(st StatusReport) {
				statusMu.Lock()
				status = st
				statusMu.Unlock()
			},
		})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run returned error: %v", err)
		}
	}()

	bskyWait(t, "two direct replies and the mention's reply", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return len(mock.sent) >= 2 && len(mock.records) >= 1
	})
	mock.mu.Lock()
	sent, records := append([]bskySentMessage(nil), mock.sent...), append([]bskyRecord(nil), mock.records...)
	mock.mu.Unlock()
	replies := map[string]bskySentMessage{}
	for _, msg := range sent {
		replies[msg.ConvoID] = msg
	}
	if got := replies["convo-alice"]; got.Text != "hello owner" || got.ReplyTo != "m1" || got.Proxy != bskyChatProxy {
		t.Fatalf("reply to alice = %+v", got)
	}
	if got := replies["convo-eve"]; got.Text != "hello stranger" || got.ReplyTo != "e1" {
		t.Fatalf("reply to eve = %+v", got)
	}
	if len(records) != 1 {
		t.Fatalf("records = %+v, want one public reply", records)
	}
	rec := records[0]
	if rec.Text != "Channels are JavaScript plugins. See https://example.com/plugins" || rec.Reply == nil ||
		rec.Reply.Root != (bskyStrongRef{URI: rootURI, CID: "cid-root1"}) || rec.Reply.Parent != (bskyStrongRef{URI: mentionURI, CID: "cid-ask2"}) {
		t.Fatalf("public reply = %+v, want it under the mention in the root's thread", rec)
	}
	if len(rec.Facets) != 1 || rec.Text[rec.Facets[0].Index.ByteStart:rec.Facets[0].Index.ByteEnd] != "https://example.com/plugins" {
		t.Fatalf("public reply facets = %+v, want the link", rec.Facets)
	}

	llmStub.mu.Lock()
	sawThread, ownerTool, otherTool := llmStub.sawThread, llmStub.ownerTool, llmStub.otherTool
	llmStub.mu.Unlock()
	if !sawThread {
		t.Fatal("the thread above the mention did not reach the model")
	}
	if !ownerTool {
		t.Fatal("the owner, named by handle in owner_user_ids, was not offered channel_post")
	}
	if otherTool {
		t.Fatal("a stranger's direct message was offered channel_post")
	}
	statusMu.Lock()
	st := status
	statusMu.Unlock()
	if st.State != "online" || st.Account != "@morph.test" {
		t.Fatalf("status = %+v, want online as @morph.test", st)
	}

	// The senders are contacts now, and contacts_send reaches one through the running channel.
	contactsSvc := contacts.NewService(contacts.NewStoreInStateDir(paths.StateDir, paths.ContactsDir))
	contact, found, err := contactsSvc.GetContact(ctx, "bluesky_user:did.plc.eve")
	if err != nil || !found || contact.Channel != "bluesky" {
		t.Fatalf("contact of eve = %+v, %v, %v; want a bluesky contact", contact, found, err)
	}
	sender, err := contactsruntime.NewRoutingSender(ctx, contactsruntime.SenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	outcome, err := contactsSvc.SendDecision(ctx, time.Now().UTC(), contacts.ShareDecision{
		ContactID:      "bluesky_user:did.plc.eve",
		ItemID:         "bsky-proactive",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"a proactive hello"}`)),
		IdempotencyKey: "idem-bsky-proactive",
	}, sender)
	if err != nil || !outcome.Accepted {
		t.Fatalf("contacts_send to a Bluesky contact: outcome=%+v err=%v", outcome, err)
	}
	mock.mu.Lock()
	last := mock.sent[len(mock.sent)-1]
	mock.mu.Unlock()
	if last.ConvoID != "convo-eve" || last.Text != "a proactive hello" || last.ReplyTo != "" {
		t.Fatalf("proactive message = %+v, want it in eve's conversation", last)
	}

	// A message for eve is not sent to another user's chat, whatever chat_id says; her own is fine.
	mock.mu.Lock()
	sentBefore := len(mock.sent)
	mock.mu.Unlock()
	for _, chatID := range []string{"bluesky:did.plc.alice", "bluesky_user:did.plc.alice"} {
		outcome, err = contactsSvc.SendDecision(ctx, time.Now().UTC(), contacts.ShareDecision{
			ContactID:      "bluesky_user:did.plc.eve",
			ChatID:         chatID,
			ItemID:         "bsky-misaddressed-" + chatID,
			ContentType:    "application/json",
			PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"for eve only"}`)),
			IdempotencyKey: "idem-bsky-misaddressed-" + chatID,
		}, sender)
		if outcome.Accepted || !strings.Contains(fmt.Sprint(err)+" "+outcome.Error, "is not this contact's") {
			t.Fatalf("contacts_send to eve with chat_id %s: outcome=%+v err=%v; want it refused", chatID, outcome, err)
		}
	}
	mock.mu.Lock()
	sentAfter := len(mock.sent)
	mock.mu.Unlock()
	if sentAfter != sentBefore {
		t.Fatalf("a message for eve with another user's chat_id was sent: %+v", mock.sent[sentBefore:])
	}
	outcome, err = contactsSvc.SendDecision(ctx, time.Now().UTC(), contacts.ShareDecision{
		ContactID:      "bluesky_user:did.plc.eve",
		ChatID:         "bluesky:did.plc.eve",
		ItemID:         "bsky-own-chat",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"to her own chat"}`)),
		IdempotencyKey: "idem-bsky-own-chat",
	}, sender)
	if err != nil || !outcome.Accepted {
		t.Fatalf("contacts_send to eve with her own chat_id: outcome=%+v err=%v", outcome, err)
	}
	mock.mu.Lock()
	last = mock.sent[len(mock.sent)-1]
	mock.mu.Unlock()
	if last.ConvoID != "convo-eve" || last.Text != "to her own chat" {
		t.Fatalf("message with eve's own chat_id = %+v, want it in eve's conversation", last)
	}
}

// Someone who posts only "stop" with the mention is not answered again until they post "start",
// and neither word is answered. A mention that says nothing is not answered either.
func TestBlueskyPluginMentionOptOut(t *testing.T) {
	mock := newBskyMock(t)
	now := time.Now()
	alice := bskyProfile("did:plc:alice", "alice.test", "Alice")
	mention := func(rkey, text string, age time.Duration) map[string]any {
		return bskyNotification("mention", "at://did:plc:alice/app.bsky.feed.post/"+rkey, "cid-"+rkey, alice, map[string]any{"text": text}, now.Add(-age))
	}
	setNotifications := func(list ...map[string]any) {
		mock.mu.Lock()
		mock.notifications = list
		mock.mu.Unlock()
	}
	setNotifications(
		mention("p3", "@morph.test are you there?", 1*time.Second),
		mention("p2", "@morph.test STOP!", 2*time.Second),
		mention("p1", "@morph.test first question", 3*time.Second),
		mention("p0", "@morph.test", 4*time.Second),
	)
	plugin, dataDir := loadBlueskyPlugin(t)
	h := startBlueskyHost(t, plugin, bskyConfig(mock, map[string]any{"dm_enabled": false, "thread_context_depth": 0}))
	h.run()
	ids := func() string {
		var out []string
		for _, ev := range h.delivered() {
			out = append(out, ev.MessageID[strings.LastIndex(ev.MessageID, "/")+1:])
		}
		return strings.Join(out, ",")
	}
	seen := func(rkey string) func() bool {
		return func() bool {
			state, _ := os.ReadFile(filepath.Join(dataDir, "channel_state.json"))
			return strings.Contains(string(state), "app.bsky.feed.post/"+rkey+`"`)
		}
	}

	bskyWait(t, "the first poll to finish", seen("p3"))
	if got := ids(); got != "p1" {
		t.Fatalf("delivered %q, want only the question before the stop", got)
	}
	state, _ := os.ReadFile(filepath.Join(dataDir, "channel_state.json"))
	if !strings.Contains(string(state), `"did.plc.alice"`) || !strings.Contains(string(state), "opted_out_users") {
		t.Fatalf("channel_state.json does not record the opt-out: %s", state)
	}

	setNotifications(mention("p5", "@morph.test and now?", -2*time.Second), mention("p4", "start @morph.test", -time.Second))
	bskyWait(t, "the mention after the start", func() bool { return strings.HasSuffix(ids(), "p5") })
	if got := ids(); got != "p1,p5" {
		t.Fatalf("delivered %q, want p1 and, after the start, p5", got)
	}
}
