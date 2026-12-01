package slack

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/testhttp"
)

func TestSlackAPIUserIdentity(t *testing.T) {
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users.info" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/users.info")
		}
		if got := strings.TrimSpace(r.Header.Get("Authorization")); got != "Bearer xoxb-test" {
			t.Fatalf("authorization = %q", got)
		}
		if got := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))); !strings.Contains(got, "application/x-www-form-urlencoded") {
			t.Fatalf("content-type = %q", got)
		}
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read payload: %v", err)
		}
		payload, err := url.ParseQuery(string(rawBody))
		if err != nil {
			t.Fatalf("parse payload: %v", err)
		}
		if got := strings.TrimSpace(payload.Get("user")); got != "U123" {
			t.Fatalf("user = %q, want %q", got, "U123")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"user": map[string]any{
				"id":   "U123",
				"name": "alice",
				"profile": map[string]any{
					"display_name": "Alice",
					"real_name":    "Alice Real",
					"image_72":     "https://cdn.example/alice-72.png",
					"image_192":    "https://cdn.example/alice-192.png",
				},
			},
		})
	}))

	api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
	identity, err := api.userIdentity(context.Background(), "U123")
	if err != nil {
		t.Fatalf("userIdentity() error = %v", err)
	}
	if identity.UserID != "U123" {
		t.Fatalf("user id = %q, want %q", identity.UserID, "U123")
	}
	if identity.Username != "alice" {
		t.Fatalf("username = %q, want %q", identity.Username, "alice")
	}
	if identity.DisplayName != "Alice" {
		t.Fatalf("display name = %q, want %q", identity.DisplayName, "Alice")
	}
	if identity.ProfileImageURL != "https://cdn.example/alice-192.png" {
		t.Fatalf("profile image URL = %q, want 192px image", identity.ProfileImageURL)
	}
}

func TestSlackAPIBotIdentity(t *testing.T) {
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bots.info" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/bots.info")
		}
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read payload: %v", err)
		}
		payload, err := url.ParseQuery(string(rawBody))
		if err != nil {
			t.Fatalf("parse payload: %v", err)
		}
		if got := payload.Get("bot"); got != "B222" {
			t.Fatalf("bot = %q, want %q", got, "B222")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"bot": map[string]any{
				"name":    "Smith",
				"user_id": "U222",
				"icons": map[string]string{
					"image_72": "https://cdn.example/smith.png",
				},
			},
		})
	}))

	identity, err := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test").botIdentity(context.Background(), "B222")
	if err != nil {
		t.Fatalf("botIdentity() error = %v", err)
	}
	if identity.UserID != "U222" || identity.Username != "Smith" || identity.DisplayName != "Smith" {
		t.Fatalf("identity = %+v", identity)
	}
	if identity.ProfileImageURL != "https://cdn.example/smith.png" {
		t.Fatalf("profile image URL = %q", identity.ProfileImageURL)
	}
}

func TestResolveAgentIdentityDoesNotRefreshProfileImageBeforeAuthorization(t *testing.T) {
	profileImageRequested := make(chan struct{}, 1)
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bots.info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"bot": map[string]any{
					"name":    "Smith",
					"user_id": "U222",
					"icons":   map[string]string{"image_72": "https://cdn.example/profile_image.png"},
				},
			})
		case "/profile_image.png":
			profileImageRequested <- struct{}{}
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	store := contacts.NewStore(t.TempDir())
	refresher, err := contacts.NewContactProfileImageRefresher(context.Background(), store, nil)
	if err != nil {
		t.Fatalf("NewContactProfileImageRefresher() error = %v", err)
	}
	defer refresher.Close()
	state := &slackRuntimeState{
		api:                   newSlackAPI(server.Client, server.URL, "bot-token", "app-token"),
		logger:                slog.New(slog.NewTextHandler(io.Discard, nil)),
		userIdentityCache:     make(map[string]slackUserIdentityCacheEntry),
		profileImageRefresher: refresher,
	}
	if _, err := state.resolveAgentIdentity(context.Background(), "T111", "B222"); err != nil {
		t.Fatalf("resolveAgentIdentity() error = %v", err)
	}
	select {
	case <-profileImageRequested:
		t.Fatal("resolveAgentIdentity() refreshed profile image before authorization")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestEnqueueObservedContactProfileImageUsesResolvedSlackIdentity(t *testing.T) {
	profileImageRequested := make(chan struct{}, 1)
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/profile_image.png" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		profileImageRequested <- struct{}{}
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
	}))
	store := contacts.NewStore(t.TempDir())
	if err := store.PutContact(context.Background(), contacts.Contact{
		ContactID:       "slack:T111:U222",
		Channel:         contacts.ChannelSlack,
		ContactNickname: "Smith",
	}); err != nil {
		t.Fatalf("PutContact() error = %v", err)
	}
	refresher, err := contacts.NewContactProfileImageRefresher(context.Background(), store, nil)
	if err != nil {
		t.Fatalf("NewContactProfileImageRefresher() error = %v", err)
	}
	defer refresher.Close()
	state := &slackRuntimeState{
		api:                   newSlackAPI(server.Client, server.URL, "bot-token", "app-token"),
		profileImageRefresher: refresher,
		userIdentityCache: map[string]slackUserIdentityCacheEntry{
			"T111:U222": {UserID: "U222", ProfileImageURL: "https://cdn.example/profile_image.png", ExpiresAt: time.Now().Add(time.Hour)},
		},
	}
	state.enqueueObservedContactProfileImage("T111", "U222")
	select {
	case <-profileImageRequested:
	case <-time.After(time.Second):
		t.Fatal("observed Contact profile image was not requested")
	}
}

func TestSlackAPIUserIdentityFallbackAndError(t *testing.T) {
	t.Run("fallback to username for display name", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"user": map[string]any{
					"id":   "U222",
					"name": "bob",
					"profile": map[string]any{
						"display_name": "",
						"real_name":    "",
					},
				},
			})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		identity, err := api.userIdentity(context.Background(), "U222")
		if err != nil {
			t.Fatalf("userIdentity() error = %v", err)
		}
		if identity.DisplayName != "bob" {
			t.Fatalf("display name = %q, want %q", identity.DisplayName, "bob")
		}
	})

	t.Run("fallback to user id when username is empty", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"user": map[string]any{
					"id":   "",
					"name": "",
					"profile": map[string]any{
						"display_name": "",
						"real_name":    "",
					},
				},
			})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		identity, err := api.userIdentity(context.Background(), "U333")
		if err != nil {
			t.Fatalf("userIdentity() error = %v", err)
		}
		if identity.UserID != "U333" {
			t.Fatalf("user id = %q, want %q", identity.UserID, "U333")
		}
		if identity.Username != "U333" {
			t.Fatalf("username = %q, want %q", identity.Username, "U333")
		}
		if identity.DisplayName != "U333" {
			t.Fatalf("display name = %q, want %q", identity.DisplayName, "U333")
		}
	})

	t.Run("fallback to user id on user_not_found", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    false,
				"error": "user_not_found",
			})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		identity, err := api.userIdentity(context.Background(), "U404")
		if err != nil {
			t.Fatalf("userIdentity() error = %v", err)
		}
		if identity.UserID != "U404" {
			t.Fatalf("user id = %q, want %q", identity.UserID, "U404")
		}
		if identity.Username != "U404" {
			t.Fatalf("username = %q, want %q", identity.Username, "U404")
		}
		if identity.DisplayName != "U404" {
			t.Fatalf("display name = %q, want %q", identity.DisplayName, "U404")
		}
	})

	t.Run("slack api error", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    false,
				"error": "invalid_auth",
			})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		_, err := api.userIdentity(context.Background(), "U404")
		if err == nil {
			t.Fatalf("expected error")
		}
		if !strings.Contains(err.Error(), "invalid_auth") {
			t.Fatalf("error = %v, want invalid_auth", err)
		}
	})
}

func TestSlackAPIAddReaction(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/reactions.add" {
				t.Fatalf("path = %q, want %q", r.URL.Path, "/reactions.add")
			}
			if got := strings.TrimSpace(r.Header.Get("Authorization")); got != "Bearer xoxb-test" {
				t.Fatalf("authorization = %q", got)
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode payload: %v", err)
			}
			if got := strings.TrimSpace(payload["channel"].(string)); got != "C123" {
				t.Fatalf("channel = %q, want %q", got, "C123")
			}
			if got := strings.TrimSpace(payload["timestamp"].(string)); got != "1739667600.000100" {
				t.Fatalf("timestamp = %q, want %q", got, "1739667600.000100")
			}
			if got := strings.TrimSpace(payload["name"].(string)); got != "thumbsup" {
				t.Fatalf("name = %q, want %q", got, "thumbsup")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		if err := api.addReaction(context.Background(), "C123", "1739667600.000100", "thumbsup"); err != nil {
			t.Fatalf("addReaction() error = %v", err)
		}
	})

	t.Run("already_reacted treated as success", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    false,
				"error": "already_reacted",
			})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		if err := api.addReaction(context.Background(), "C123", "1739667600.000100", "thumbsup"); err != nil {
			t.Fatalf("addReaction() error = %v", err)
		}
	})

	t.Run("slack error", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    false,
				"error": "invalid_name",
			})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		err := api.addReaction(context.Background(), "C123", "1739667600.000100", "not-valid")
		if err == nil {
			t.Fatalf("expected error")
		}
		if !strings.Contains(err.Error(), "invalid_name") {
			t.Fatalf("error = %v, want invalid_name", err)
		}
	})
}

func TestSlackAPIPostMessageWithResult(t *testing.T) {
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat.postMessage" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/chat.postMessage")
		}
		if got := strings.TrimSpace(r.Header.Get("Authorization")); got != "Bearer xoxb-test" {
			t.Fatalf("authorization = %q", got)
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if got := strings.TrimSpace(payload["channel"].(string)); got != "C123" {
			t.Fatalf("channel = %q, want %q", got, "C123")
		}
		if got := strings.TrimSpace(payload["text"].(string)); got != "working..." {
			t.Fatalf("text = %q, want %q", got, "working...")
		}
		if got := strings.TrimSpace(payload["thread_ts"].(string)); got != "1739667600.000100" {
			t.Fatalf("thread_ts = %q, want %q", got, "1739667600.000100")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":      true,
			"channel": "C123",
			"ts":      "1739667601.000200",
		})
	}))

	api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
	ref, err := api.postMessageWithResult(context.Background(), "C123", "working...", "1739667600.000100")
	if err != nil {
		t.Fatalf("postMessageWithResult() error = %v", err)
	}
	if ref.ChannelID != "C123" {
		t.Fatalf("channel_id = %q, want C123", ref.ChannelID)
	}
	if ref.MessageTS != "1739667601.000200" {
		t.Fatalf("message_ts = %q, want 1739667601.000200", ref.MessageTS)
	}
}

func TestSlackAPIPostMessageWithBlocks(t *testing.T) {
	var payload map[string]any
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat.postMessage" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		_, _ = w.Write([]byte(`{"ok":true,"channel":"C123","ts":"1739667601.000200"}`))
	}))

	api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
	err := api.postMessageWithBlocks(context.Background(), "C123", "approval required", "1739667600.000100", buildSlackApprovalBlocks("approval required", "apr_123"))
	if err != nil {
		t.Fatalf("postMessageWithBlocks() error = %v", err)
	}
	if got := strings.TrimSpace(payload["channel"].(string)); got != "C123" {
		t.Fatalf("channel = %q", got)
	}
	blocks, ok := payload["blocks"].([]any)
	if !ok || len(blocks) != 2 {
		t.Fatalf("blocks = %#v, want two blocks", payload["blocks"])
	}
}

func TestSlackAPIUpdateMessage(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/chat.update" {
				t.Fatalf("path = %q, want %q", r.URL.Path, "/chat.update")
			}
			if got := strings.TrimSpace(r.Header.Get("Authorization")); got != "Bearer xoxb-test" {
				t.Fatalf("authorization = %q", got)
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode payload: %v", err)
			}
			if got := strings.TrimSpace(payload["channel"].(string)); got != "C123" {
				t.Fatalf("channel = %q, want %q", got, "C123")
			}
			if got := strings.TrimSpace(payload["ts"].(string)); got != "1739667601.000200" {
				t.Fatalf("ts = %q, want %q", got, "1739667601.000200")
			}
			if got := strings.TrimSpace(payload["text"].(string)); got != "done" {
				t.Fatalf("text = %q, want %q", got, "done")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		if err := api.updateMessage(context.Background(), "C123", "1739667601.000200", "done"); err != nil {
			t.Fatalf("updateMessage() error = %v", err)
		}
	})

	t.Run("slack error", func(t *testing.T) {
		server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    false,
				"error": "message_not_found",
			})
		}))

		api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
		err := api.updateMessage(context.Background(), "C123", "1739667601.000200", "done")
		if err == nil {
			t.Fatalf("expected error")
		}
		if !strings.Contains(err.Error(), "message_not_found") {
			t.Fatalf("error = %v, want message_not_found", err)
		}
	})
}

func TestSlackAPIListEmojiNames(t *testing.T) {
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/emoji.list" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/emoji.list")
		}
		if got := strings.TrimSpace(r.Header.Get("Authorization")); got != "Bearer xoxb-test" {
			t.Fatalf("authorization = %q", got)
		}
		if got := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))); !strings.Contains(got, "application/x-www-form-urlencoded") {
			t.Fatalf("content-type = %q", got)
		}
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read payload: %v", err)
		}
		payload, err := url.ParseQuery(string(rawBody))
		if err != nil {
			t.Fatalf("parse payload: %v", err)
		}
		if got := strings.TrimSpace(payload.Get("include_categories")); got != "true" {
			t.Fatalf("include_categories = %q, want %q", got, "true")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"emoji": map[string]any{
				"party_parrot": "https://example.com/parrot.png",
				"shipit":       "alias:party_parrot",
			},
			"categories": []map[string]any{
				{
					"name":        "Smileys & Emotion",
					"emoji_names": []string{"thumbsup", "older_woman"},
				},
			},
		})
	}))

	api := newSlackAPI(server.Client, server.URL, "xoxb-test", "xapp-test")
	names, err := api.listEmojiNames(context.Background())
	if err != nil {
		t.Fatalf("listEmojiNames() error = %v", err)
	}
	want := []string{"older_woman", "party_parrot", "shipit", "thumbsup"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %#v, want %#v", names, want)
	}
}
