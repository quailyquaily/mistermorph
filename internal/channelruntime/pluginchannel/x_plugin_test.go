package pluginchannel

import (
	"context"
	"encoding/base64"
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
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/contactsruntime"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

type xPostedTweet struct {
	ID           string
	Text         string
	ReplyToID    string
	QuoteTweetID string
}

type xSentDM struct {
	RecipientID string
	Text        string
}

type xMockServer struct {
	t *testing.T

	srv *httptest.Server

	mu               sync.Mutex
	tokenRequests    int
	lastBasicAuth    string
	lastRefreshGrant string
	mediaAuthHeader  string
	mentionPolls     int
	dmsSent          []xSentDM
	tweetsPosted     []xPostedTweet
	nextID           atomic.Int64
}

func newXMockServer(t *testing.T) *xMockServer {
	t.Helper()
	m := &xMockServer{t: t}
	m.nextID.Store(2000)
	m.srv = httptest.NewServer(http.HandlerFunc(m.handleHTTP))
	return m
}

func (m *xMockServer) Close() {
	m.srv.Close()
}

func (m *xMockServer) handleHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/2/oauth2/token":
		raw, _ := io.ReadAll(r.Body)
		_ = r.ParseForm()
		m.mu.Lock()
		m.tokenRequests++
		m.lastBasicAuth = r.Header.Get("Authorization")
		m.lastRefreshGrant = string(raw)
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_type":    "bearer",
			"expires_in":    7200,
			"access_token":  "at-rotated-1",
			"refresh_token": "rt-rotated-2",
		})

	case r.Method == http.MethodGet && path == "/2/users/me":
		if r.Header.Get("Authorization") != "Bearer at-rotated-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":"88","username":"morph_x","name":"Morph X"}}`))

	case r.Method == http.MethodGet && path == "/media/3_1.jpg":
		m.mu.Lock()
		m.mediaAuthHeader = r.Header.Get("Authorization")
		m.mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("FAKE_JPEG_DATA"))

	case r.Method == http.MethodGet && path == "/2/dm_events":
		now := time.Now().UTC().Format(time.RFC3339)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":                 "9001",
					"event_type":         "MessageCreate",
					"sender_id":          "700",
					"dm_conversation_id": "700-88",
					"text":               "hello from X DM with photo",
					"created_at":         now,
					"attachments":        map[string]any{"media_keys": []string{"3_1"}},
				},
			},
			"includes": map[string]any{
				"users": []map[string]any{{"id": "700", "username": "alice", "name": "Alice"}},
				"media": []map[string]any{{"media_key": "3_1", "type": "photo", "url": m.srv.URL + "/media/3_1.jpg"}},
			},
		})

	case r.Method == http.MethodPost && strings.HasPrefix(path, "/2/dm_conversations/with/") && strings.HasSuffix(path, "/messages"):
		uid := strings.TrimSuffix(strings.TrimPrefix(path, "/2/dm_conversations/with/"), "/messages")
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(raw, &body)
		id := fmt.Sprintf("dm-out-%d", m.nextID.Add(1))
		m.mu.Lock()
		m.dmsSent = append(m.dmsSent, xSentDM{RecipientID: uid, Text: body.Text})
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"dm_event_id": id, "dm_conversation_id": uid + "-88"},
		})

	case r.Method == http.MethodGet && path == "/2/users/88/mentions":
		sinceID := r.URL.Query().Get("since_id")
		m.mu.Lock()
		m.mentionPolls++
		pollNum := m.mentionPolls
		m.mu.Unlock()

		now := time.Now().UTC().Format(time.RFC3339)
		w.Header().Set("Content-Type", "application/json")
		if sinceID == "" && pollNum == 1 {
			// First poll: historical mention 1000 should only seed cursor, never trigger reply!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":         "1000",
						"author_id":  "702",
						"text":       "@morph_x old historical mention",
						"created_at": now,
					},
				},
				"includes": map[string]any{
					"users": []map[string]any{{"id": "702", "username": "bob", "name": "Bob"}},
				},
			})
			return
		}
		if sinceID == "1000" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":              "1003",
						"author_id":       "702",
						"text":            "@morph_x explain in Chinese",
						"created_at":      now,
						"conversation_id": "990",
						"referenced_tweets": []map[string]any{
							{"type": "replied_to", "id": "990"},
						},
					},
					{
						"id":         "1002",
						"author_id":  "701",
						"text":       "@morph_x are you still replying to me?",
						"created_at": now,
					},
					{
						"id":         "1001",
						"author_id":  "701",
						"text":       "@morph_x stop",
						"created_at": now,
					},
				},
				"includes": map[string]any{
					"users": []map[string]any{
						{"id": "701", "username": "carol", "name": "Carol"},
						{"id": "702", "username": "bob", "name": "Bob"},
					},
				},
			})
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))

	case r.Method == http.MethodGet && path == "/2/tweets/990":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data":{"id":"990","author_id":"750","text":"What is Morph plugin architecture?"},
			"includes":{"users":[{"id":"750","username":"dave","name":"Dave"}]}
		}`))

	case r.Method == http.MethodPost && path == "/2/tweets":
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Text         string `json:"text"`
			QuoteTweetID string `json:"quote_tweet_id"`
			Reply        struct {
				InReplyToTweetID string `json:"in_reply_to_tweet_id"`
			} `json:"reply"`
		}
		_ = json.Unmarshal(raw, &body)
		id := fmt.Sprintf("%d", m.nextID.Add(1))
		m.mu.Lock()
		m.tweetsPosted = append(m.tweetsPosted, xPostedTweet{
			ID:           id,
			Text:         body.Text,
			ReplyToID:    body.Reply.InReplyToTweetID,
			QuoteTweetID: body.QuoteTweetID,
		})
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"id": id, "text": body.Text},
		})

	default:
		http.NotFound(w, r)
	}
}

type xTestLLM struct {
	mu                sync.Mutex
	sawThreadQuestion bool
}

func (l *xTestLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	var fullPrompt strings.Builder
	for _, msg := range req.Messages {
		fullPrompt.WriteString(msg.Content)
		fullPrompt.WriteByte('\n')
	}
	promptStr := fullPrompt.String()
	if strings.Contains(promptStr, "What is Morph plugin architecture?") {
		l.mu.Lock()
		l.sawThreadQuestion = true
		l.mu.Unlock()
	}

	if strings.Contains(promptStr, "explain in Chinese") {
		// 180 Chinese characters = 360 CJK-weighted units (> 280), forcing a 2-tweet chain,
		// plus a URL that must be stripped when allow_links_in_posts is false.
		longCJK := strings.Repeat("插件架构支持实时通道扩展", 15) + " https://example.com/should-be-stripped"
		return llm.Result{Text: fmt.Sprintf(`{"type":"final","output":%q}`, longCJK)}, nil
	}

	return llm.Result{Text: `{"type":"final","output":"x dm reply ok"}`}, nil
}

func TestXJSPluginEndToEnd(t *testing.T) {
	pluginRoot, err := filepath.Abs(filepath.Join("..", "..", "..", "plugins", "channel-x"))
	if err != nil {
		t.Fatal(err)
	}
	report := plugins.Validate(pluginRoot)
	if !report.OK() {
		t.Fatalf("plugins.Validate(channel-x) failed: %+v", report.Problems)
	}
	if report.Plugin == nil || report.Plugin.Channel == nil || report.Plugin.Channel.ID != "x_js" {
		t.Fatalf("unexpected channel preview: %+v", report.Plugin)
	}

	dataDir := t.TempDir()
	plugin, err := plugins.Load(pluginRoot, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatalf("plugins.Load: %v", err)
	}

	mockX := newXMockServer(t)
	defer mockX.Close()

	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	llmStub := &xTestLLM{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	var lastStatusMu sync.Mutex
	var lastStatus StatusReport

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

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin: plugin,
			Config: map[string]any{
				"client_id":                  "cid-test",
				"client_secret":              "csec-test",
				"refresh_token":              "rt-initial-1",
				"base_url":                   mockX.srv.URL,
				"dm_enabled":                 true,
				"dm_poll_interval_sec":       0.1,
				"mentions_enabled":           true,
				"mentions_poll_interval_sec": 0.1,
				"thread_context_depth":       3,
				"max_reply_posts":            3,
				"max_posts_per_day":          50,
				"allow_links_in_posts":       false,
			},
			RedactSecrets: []string{"csec-test", "rt-initial-1"},
			FileCacheDir:  cacheDir,
			OnStatusChange: func(st StatusReport) {
				lastStatusMu.Lock()
				lastStatus = st
				lastStatusMu.Unlock()
			},
		})
	}()

	waitFor := func(desc string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if fn() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	// 1. Wait for DM poll + photo fetch + DM reply AND 2-tweet mention reply chain!
	waitFor("DM reply and 2-tweet mention reply chain", func() bool {
		mockX.mu.Lock()
		defer mockX.mu.Unlock()
		return len(mockX.dmsSent) >= 1 && len(mockX.tweetsPosted) >= 2
	})

	// Verify OAuth2 Basic Auth & rotated refresh_token persisted in channel_state.json!
	wantBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("cid-test:csec-test"))
	mockX.mu.Lock()
	gotBasic := mockX.lastBasicAuth
	gotMediaAuth := mockX.mediaAuthHeader
	gotDM := mockX.dmsSent[0]
	tweets := append([]xPostedTweet(nil), mockX.tweetsPosted...)
	mockX.mu.Unlock()

	if gotBasic != wantBasic {
		t.Fatalf("OAuth Basic auth = %q, want %q", gotBasic, wantBasic)
	}
	if gotMediaAuth != "Bearer at-rotated-1" {
		t.Fatalf("media download Authorization = %q, want Bearer at-rotated-1", gotMediaAuth)
	}
	if gotDM.RecipientID != "700" || gotDM.Text != "x dm reply ok" {
		t.Fatalf("unexpected DM reply: %+v", gotDM)
	}

	stateBytes, err := os.ReadFile(filepath.Join(dataDir, "channel_state.json"))
	if err != nil {
		t.Fatalf("read channel_state.json: %v", err)
	}
	if !strings.Contains(string(stateBytes), `"rt-rotated-2"`) {
		t.Fatalf("rotated refresh token missing from channel_state.json: %s", string(stateBytes))
	}

	// Verify thread context was fetched and passed to the LLM, URL was stripped, and reply chain links properly!
	llmStub.mu.Lock()
	sawThread := llmStub.sawThreadQuestion
	llmStub.mu.Unlock()
	if !sawThread {
		t.Fatalf("expected parent tweet 990 thread context to be passed to LLM")
	}

	if len(tweets) != 2 {
		t.Fatalf("expected exactly 2 reply chain tweets (historical + opted-out skipped), got %d: %+v", len(tweets), tweets)
	}
	if tweets[0].ReplyToID != "1003" {
		t.Fatalf("tweet[0].ReplyToID = %q, want 1003", tweets[0].ReplyToID)
	}
	if tweets[1].ReplyToID != tweets[0].ID {
		t.Fatalf("tweet[1].ReplyToID = %q, want chain parent %q", tweets[1].ReplyToID, tweets[0].ID)
	}
	for i, tw := range tweets {
		if strings.Contains(tw.Text, "http") || strings.Contains(tw.Text, "example.com") {
			t.Fatalf("tweet[%d] still contains link despite allow_links_in_posts=false: %q", i, tw.Text)
		}
		// Each Chinese rune weighs 2; 280 weighted units = at most 140 CJK runes.
		if runes := utf8.RuneCountInString(tw.Text); runes > 140 {
			t.Fatalf("tweet[%d] exceeds 280 CJK-weighted limit (%d runes): %q", i, runes, tw.Text)
		}
	}

	// Verify proactive contacts_send:
	// - Allowed for x_js_user:700 (Alice DMed first)
	// - Refused for x_js_user:999 (Stranger never DMed first)
	sender, err := contactsruntime.NewRoutingSender(ctx, contactsruntime.SenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	contactsSvc := contacts.NewService(contacts.NewStoreInStateDir(paths.StateDir, paths.ContactsDir))

	okOutcome, err := contactsSvc.SendDecision(ctx, time.Now().UTC(), contacts.ShareDecision{
		ContactID:      "x_js_user:700",
		ItemID:         "x-proactive-ok",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"proactive DM to Alice"}`)),
		IdempotencyKey: "idem-x-proactive-ok",
	}, sender)
	if err != nil || !okOutcome.Accepted {
		t.Fatalf("proactive DM to user who messaged first failed: outcome=%+v err=%v", okOutcome, err)
	}

	// Upsert stranger contact x_js_user:999 and verify proactive send is rejected!
	now := time.Now().UTC()
	_, err = contactsSvc.UpsertContact(ctx, contacts.Contact{
		ContactID:         "x_js_user:999",
		Kind:              contacts.KindHuman,
		Channel:           "x_js",
		ContactNickname:   "Stranger",
		LastInteractionAt: &now,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	deniedOutcome, deniedErr := contactsSvc.SendDecision(ctx, now, contacts.ShareDecision{
		ContactID:      "x_js_user:999",
		ItemID:         "x-proactive-denied",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"unsolicited spam"}`)),
		IdempotencyKey: "idem-x-proactive-denied",
	}, sender)
	if deniedErr == nil && deniedOutcome.Accepted {
		t.Fatalf("expected proactive DM to stranger x_js_user:999 to be refused, got accepted: %+v", deniedOutcome)
	}

	// Verify status extra carries x_usage!
	lastStatusMu.Lock()
	st := lastStatus
	lastStatusMu.Unlock()
	if st.Account != "@morph_x" || st.Extra["x_usage"] == nil {
		t.Fatalf("expected status account=@morph_x with x_usage, got %+v", st)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

type xProactivePostLLM struct {
	mu                sync.Mutex
	ownerHadPostTool  bool
	outsiderHadTool   bool
	lastPostToolReply string
}

func (l *xProactivePostLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	hasPostTool := false
	for _, td := range req.Tools {
		if td.Name == "channel_post" {
			hasPostTool = true
			break
		}
	}
	var userText string
	var toolOutput string
	for _, m := range req.Messages {
		if m.Role == "user" {
			userText = m.Content
		}
		if m.Role == "tool" {
			toolOutput = m.Content
		}
	}

	if strings.Contains(userText, "stranger tries posting") {
		l.mu.Lock()
		l.outsiderHadTool = hasPostTool
		l.mu.Unlock()
		return llm.Result{Text: `{"type":"final","output":"cannot post for stranger"}`}, nil
	}

	if strings.Contains(userText, "owner publish announcement") {
		l.mu.Lock()
		l.ownerHadPostTool = hasPostTool
		if toolOutput != "" {
			l.lastPostToolReply = toolOutput
		}
		l.mu.Unlock()
		if toolOutput == "" {
			return llm.Result{
				ToolCalls: []llm.ToolCall{{
					ID:   "tc-post-1",
					Name: "channel_post",
					Arguments: map[string]any{
						"thread": []any{
							"Morph JS channel plugins are live! https://example.com/release",
							"Second tweet in the announcement thread.",
						},
						"quote_post_id": "990",
					},
				}},
			}, nil
		}
		return llm.Result{Text: `{"type":"final","output":"published announcement thread"}`}, nil
	}

	return llm.Result{Text: `{"type":"final","output":"ok"}`}, nil
}

func TestXJSPluginProactivePostingAndPermissions(t *testing.T) {
	pluginRoot, err := filepath.Abs(filepath.Join("..", "..", "..", "plugins", "channel-x"))
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	plugin, err := plugins.Load(pluginRoot, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}

	var tweetsMu sync.Mutex
	var posted []xPostedTweet
	var dmsSent []xSentDM
	var nextTweetID atomic.Int64
	nextTweetID.Store(5000)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/2/oauth2/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token_type":"bearer","expires_in":7200,"access_token":"at-1","refresh_token":"rt-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/2/users/me":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"id":"88","username":"morph_x","name":"Morph X"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/2/dm_events":
			now := time.Now().UTC().Format(time.RFC3339)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":                 "9502",
						"event_type":         "MessageCreate",
						"sender_id":          "700",
						"dm_conversation_id": "700-88",
						"text":               "owner publish announcement",
						"created_at":         now,
					},
					{
						"id":                 "9501",
						"event_type":         "MessageCreate",
						"sender_id":          "799",
						"dm_conversation_id": "799-88",
						"text":               "stranger tries posting",
						"created_at":         now,
					},
				},
				"includes": map[string]any{
					"users": []map[string]any{
						{"id": "700", "username": "owner_alice", "name": "Owner Alice"},
						{"id": "799", "username": "stranger_eve", "name": "Eve"},
					},
				},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/2/dm_conversations/with/"):
			uid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/2/dm_conversations/with/"), "/messages")
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(raw, &body)
			tweetsMu.Lock()
			dmsSent = append(dmsSent, xSentDM{RecipientID: uid, Text: body.Text})
			tweetsMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"dm_event_id":"dm-1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/2/tweets":
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Text         string `json:"text"`
				QuoteTweetID string `json:"quote_tweet_id"`
				Reply        struct {
					InReplyToTweetID string `json:"in_reply_to_tweet_id"`
				} `json:"reply"`
			}
			_ = json.Unmarshal(raw, &body)
			id := fmt.Sprintf("%d", nextTweetID.Add(1))
			tweetsMu.Lock()
			posted = append(posted, xPostedTweet{
				ID:           id,
				Text:         body.Text,
				ReplyToID:    body.Reply.InReplyToTweetID,
				QuoteTweetID: body.QuoteTweetID,
			})
			tweetsMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": id, "text": body.Text}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	llmStub := &xProactivePostLLM{}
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

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{
			Plugin: plugin,
			Config: map[string]any{
				"client_id":            "cid",
				"refresh_token":        "rt-1",
				"base_url":             srv.URL,
				"owner_user_ids":       "700",
				"dm_enabled":           true,
				"dm_poll_interval_sec": 0.1,
				"posts_enabled":        true,
			},
			FileCacheDir: cacheDir,
		})
	}()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		tweetsMu.Lock()
		doneDMs := len(dmsSent) >= 2
		doneTweets := len(posted) >= 2
		tweetsMu.Unlock()
		if doneDMs && doneTweets {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 1. Verify stranger (799) did NOT receive channel_post tool, while owner (700) DID!
	llmStub.mu.Lock()
	outsiderTool := llmStub.outsiderHadTool
	ownerTool := llmStub.ownerHadPostTool
	toolReply := llmStub.lastPostToolReply
	llmStub.mu.Unlock()

	if outsiderTool {
		t.Fatalf("expected non-owner DM to NOT expose channel_post tool")
	}
	if !ownerTool {
		t.Fatalf("expected owner DM (owner_user_ids=700) to expose channel_post tool")
	}
	if !strings.Contains(toolReply, "https://x.com/morph_x/status/5001") {
		t.Fatalf("expected channel_post output to include status URL, got %s", toolReply)
	}

	tweetsMu.Lock()
	if len(posted) != 2 {
		tweetsMu.Unlock()
		t.Fatalf("expected 2 tweets from owner thread, got %+v", posted)
	}
	first, second := posted[0], posted[1]
	tweetsMu.Unlock()

	if first.QuoteTweetID != "990" || first.ReplyToID != "" || !strings.Contains(first.Text, "https://example.com/release") {
		t.Fatalf("unexpected first thread tweet: %+v", first)
	}
	if second.ReplyToID != first.ID {
		t.Fatalf("expected second tweet to chain onto %q, got %+v", first.ID, second)
	}

	// 2. Verify permission blocks outsider / public mention / unauthenticated contexts on BOTH channel_post and x_js:timeline!
	postTool := builtin.NewChannelPostTool()
	for name, badCtx := range map[string]context.Context{
		"contact_dm":     audience.NewContext(ctx, audience.Contact("x_js_user:799")),
		"public_mention": audience.NewContext(ctx, audience.Conversation("x_js:1003")),
		"zero_audience":  ctx,
	} {
		if _, pErr := postTool.Execute(badCtx, map[string]any{"text": "unauthorized tweet"}); pErr == nil {
			t.Fatalf("%s: expected channel_post to reject unauthorized caller", name)
		}
	}

	sender, err := contactsruntime.NewRoutingSender(ctx, contactsruntime.SenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	contactsSvc := contacts.NewService(contacts.NewStoreInStateDir(paths.StateDir, paths.ContactsDir))

	// Outsider context trying contacts_send to x_js:timeline MUST be rejected!
	outsiderCtx := audience.NewContext(ctx, audience.Contact("x_js_user:799"))
	badOutcome, badErr := contactsSvc.SendDecision(outsiderCtx, time.Now().UTC(), contacts.ShareDecision{
		ContactID:      "x_js:timeline",
		ItemID:         "bad-timeline-post",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(`{"text":"outsider timeline injection"}`)),
		IdempotencyKey: "idem-bad-timeline",
	}, sender)
	if badErr == nil && badOutcome.Accepted {
		t.Fatalf("expected outsider contacts_send(x_js:timeline) to be rejected, got %+v", badOutcome)
	}

	// 3. Authorized Cron / Heartbeat context (livesend.WithPostAuthorized) sending long text to x_js:timeline MUST succeed and split thread!
	cronCtx := livesend.WithPostAuthorized(ctx)
	longCronPost := strings.Repeat("定时任务自动播报今日进展", 15) // 180 CJK chars = 360 weighted units -> 2-tweet thread
	cronOutcome, cronErr := contactsSvc.SendDecision(cronCtx, time.Now().UTC(), contacts.ShareDecision{
		ContactID:      "x_js:timeline",
		ItemID:         "cron-timeline-post",
		ContentType:    "application/json",
		PayloadBase64:  base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"text":%q}`, longCronPost))),
		IdempotencyKey: "idem-cron-timeline",
	}, sender)
	if cronErr != nil || !cronOutcome.Accepted {
		t.Fatalf("authorized cron contacts_send(x_js:timeline) failed: outcome=%+v err=%v", cronOutcome, cronErr)
	}

	tweetsMu.Lock()
	totalTweets := len(posted)
	var cronFirst, cronSecond xPostedTweet
	if totalTweets >= 4 {
		cronFirst, cronSecond = posted[2], posted[3]
	}
	tweetsMu.Unlock()

	if totalTweets != 4 {
		t.Fatalf("expected 4 total tweets (2 owner + 2 cron thread), got %d", totalTweets)
	}
	if cronFirst.ReplyToID != "" || cronSecond.ReplyToID != cronFirst.ID {
		t.Fatalf("unexpected cron thread chaining: first=%+v second=%+v", cronFirst, cronSecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

func TestXJSPluginOAuthRotationAndCredentialReplacement(t *testing.T) {
	pluginRoot, err := filepath.Abs(filepath.Join("..", "..", "..", "plugins", "channel-x"))
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})

	var mu sync.Mutex
	var grantedTokens []string
	validTokens := map[string]struct {
		nextAccess  string
		nextRefresh string
	}{
		"rt-initial-1":          {nextAccess: "at-1", nextRefresh: "rt-rotated-2"},
		"rt-rotated-2":          {nextAccess: "at-2", nextRefresh: "rt-rotated-3"},
		"rt-reauth-new":         {nextAccess: "at-3", nextRefresh: "rt-reauth-rotated"},
		"rt-legacy-replacement": {nextAccess: "at-4", nextRefresh: "rt-legacy-rotated"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/2/oauth2/token":
			_ = r.ParseForm()
			rt := r.FormValue("refresh_token")
			mu.Lock()
			grantedTokens = append(grantedTokens, rt)
			next, ok := validTokens[rt]
			mu.Unlock()
			if !ok {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token_type":    "bearer",
				"expires_in":    7200,
				"access_token":  next.nextAccess,
				"refresh_token": next.nextRefresh,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/2/users/me":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"id":"88","username":"morph_x","name":"Morph X"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/2/dm_events":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := Dependencies{
		CommonDependencies: depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return logger, nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) {
				return llmClientFunc(func(context.Context, llm.Request) (llm.Result, error) {
					return llm.Result{Text: `{"type":"final","output":"ok"}`}, nil
				}), nil
			},
			Registry: func() *tools.Registry { return tools.NewRegistry() },
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: paths,
		},
	}

	runUntilState := func(configRefresh, wantState string) {
		t.Helper()
		plugin, loadErr := plugins.Load(pluginRoot, plugins.LoadOptions{DataDir: dataDir})
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		var stMu sync.Mutex
		var reached bool
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- Run(ctx, deps, RunOptions{
				Plugin: plugin,
				Config: map[string]any{
					"client_id":            "cid-1",
					"refresh_token":        configRefresh,
					"base_url":             srv.URL,
					"dm_enabled":           true,
					"dm_poll_interval_sec": 0.1,
				},
				FileCacheDir: cacheDir,
				OnStatusChange: func(st StatusReport) {
					if st.State == wantState {
						stMu.Lock()
						reached = true
						stMu.Unlock()
					}
				},
			})
		}()
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			stMu.Lock()
			ok := reached
			stMu.Unlock()
			if ok {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("Run error: %v", err)
		}
		stMu.Lock()
		ok := reached
		stMu.Unlock()
		if !ok {
			t.Fatalf("timed out waiting for state %q with refresh_token=%q", wantState, configRefresh)
		}
	}

	expireStoredAccessToken := func() {
		t.Helper()
		p := filepath.Join(dataDir, "channel_state.json")
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			t.Fatalf("read channel_state.json: %v", rErr)
		}
		var state map[string]any
		if uErr := json.Unmarshal(raw, &state); uErr != nil {
			t.Fatalf("unmarshal channel_state.json: %v", uErr)
		}
		toks, _ := state["oauth_tokens"].(map[string]any)
		toks["expiresAt"] = 0
		state["oauth_tokens"] = toks
		out, _ := json.Marshal(state)
		if wErr := os.WriteFile(p, out, 0o600); wErr != nil {
			t.Fatalf("write channel_state.json: %v", wErr)
		}
	}

	// 1. Initial start rotates rt-initial-1 -> rt-rotated-2.
	runUntilState("rt-initial-1", "online")

	// 2. Restart with UNCHANGED config (rt-initial-1) after access token expiry MUST use persisted rotated token rt-rotated-2 -> rt-rotated-3!
	expireStoredAccessToken()
	runUntilState("rt-initial-1", "online")

	// 3. Stored token rt-rotated-3 is not in validTokens (dead) -> same config enters reauth_needed after access token expires.
	expireStoredAccessToken()
	runUntilState("rt-initial-1", "reauth_needed")

	// 4. User re-authorizes in Console and saves NEW refresh_token=rt-reauth-new -> MUST replace dead stored token and come online!
	runUntilState("rt-reauth-new", "online")

	// 5. Legacy storage without configFingerprint: dead stored token falls back to newly saved config token and recovers!
	legacyState, _ := json.Marshal(map[string]any{
		"oauth_tokens": map[string]any{
			"accessToken":  "expired-at",
			"refreshToken": "rt-legacy-dead",
			"expiresAt":    0,
		},
	})
	if err := os.WriteFile(filepath.Join(dataDir, "channel_state.json"), legacyState, 0o600); err != nil {
		t.Fatal(err)
	}
	runUntilState("rt-legacy-replacement", "online")

	mu.Lock()
	got := append([]string(nil), grantedTokens...)
	mu.Unlock()
	want := []string{
		"rt-initial-1",
		"rt-rotated-2",
		"rt-rotated-3",
		"rt-reauth-new",
		"rt-legacy-dead",
		"rt-legacy-replacement",
	}
	if len(got) < len(want) {
		t.Fatalf("grantedTokens = %v, want prefix %v", got, want)
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("grantedTokens[%d] = %q, want %q (all=%v)", i, got[i], w, got)
		}
	}
}

func TestXJSPluginDMRetryThreeFailuresThenSkipAndRejectsProactiveFile(t *testing.T) {
	pluginRoot, err := filepath.Abs(filepath.Join("..", "..", "..", "plugins", "channel-x"))
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	plugin, err := plugins.Load(pluginRoot, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var dmsSent []xSentDM
	now := time.Now().UTC().Format(time.RFC3339)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/2/oauth2/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token_type":"bearer","expires_in":7200,"access_token":"at-1","refresh_token":"rt-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/2/users/me":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"id":"88","username":"morph_x","name":"Morph X"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/2/dm_events":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":                 "9102",
						"event_type":         "MessageCreate",
						"sender_id":          "700",
						"dm_conversation_id": "700-88",
						"text":               "healthy message after poison",
						"created_at":         now,
					},
					{
						"id":                 "9101",
						"event_type":         "MessageCreate",
						"sender_id":          "700",
						"dm_conversation_id": "700-88",
						"text":               "poison message",
						"created_at":         now,
					},
				},
				"includes": map[string]any{
					"users": []map[string]any{{"id": "700", "username": "alice", "name": "Alice"}},
				},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/2/dm_conversations/with/"):
			uid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/2/dm_conversations/with/"), "/messages")
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			dmsSent = append(dmsSent, xSentDM{RecipientID: uid, Text: body.Text})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"dm_event_id":"dm-ok"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stateDir, cacheDir := t.TempDir(), t.TempDir()
	paths := runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	var bootstrapDone atomic.Bool
	var poisonAttempts atomic.Int32
	deps := Dependencies{
		CommonDependencies: depsutil.CommonDependencies{
			Logger:     func() (*slog.Logger, error) { return logger, nil },
			LogOptions: func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) {
				if bootstrapDone.Load() {
					// Fail the first 3 delivery attempts (for poison 9101), then allow 9102 to succeed.
					if n := poisonAttempts.Add(1); n <= 3 {
						return llmutil.ResolvedRoute{}, errors.New("simulated routing failure")
					}
				}
				return llmutil.ResolvedRoute{}, nil
			},
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) {
				return llmClientFunc(func(context.Context, llm.Request) (llm.Result, error) {
					return llm.Result{Text: `{"type":"final","output":"handled healthy dm"}`}, nil
				}), nil
			},
			Registry: func() *tools.Registry { return tools.NewRegistry() },
			PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
			RuntimePaths: paths,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runWithHooks(ctx, deps, RunOptions{
			Plugin: plugin,
			Config: map[string]any{
				"client_id":            "cid",
				"refresh_token":        "rt-1",
				"base_url":             srv.URL,
				"dm_enabled":           true,
				"dm_poll_interval_sec": 0.05,
			},
			FileCacheDir: cacheDir,
		}, nil, func() {
			bootstrapDone.Store(true)
		})
	}()

	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := len(dmsSent)
		mu.Unlock()
		if got >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if got := poisonAttempts.Load(); got < 4 {
		t.Fatalf("expected 3 failed attempts for poison DM + 1 success for next DM (>=4), got %d", got)
	}

	// Verify proactive file sending on X (which has no files capability) is rejected without sending an empty DM!
	tmpFile := filepath.Join(cacheDir, "note.txt")
	if err := os.WriteFile(tmpFile, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := livesend.SendFile(ctx, "x_js", "x_js_user:700", tmpFile, "note.txt", "cap"); err == nil {
		t.Fatal("expected livesend.SendFile on x_js to fail")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(dmsSent) != 1 || dmsSent[0].Text != "handled healthy dm" {
		t.Fatalf("unexpected DMs sent (expected only healthy DM, no empty file DM): %+v", dmsSent)
	}
}
