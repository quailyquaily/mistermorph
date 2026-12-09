package blueskyapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestInsight_RefreshFailureFallsBackToLogin guards the rule that only a refused refresh token
// (expired, invalid, 401) is answered with a createSession login. A passing fault on the refresh
// call (503 here; a 429 or a dropped connection take the same path) fails the call and is retried
// as a refresh: logins have a far lower rate limit than other calls
// (docs/feat/feat_20261011_x_bluesky_channels.md section 3.2).
func TestInsight_RefreshFailureFallsBackToLogin(t *testing.T) {
	var mu sync.Mutex
	logins, refreshes := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch strings.TrimPrefix(r.URL.Path, "/xrpc/") {
		case "com.atproto.server.createSession":
			logins++
			_, _ = w.Write([]byte(`{"did":"did:plc:agent","handle":"agent.bsky.social","accessJwt":"access-new","refreshJwt":"refresh-new"}`))
		case "com.atproto.server.refreshSession":
			refreshes++
			// The refresh token is fine; the server is briefly unavailable.
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"UpstreamFailure","message":"try again"}`))
		default:
			if r.Header.Get("Authorization") == "Bearer access-old" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"ExpiredToken","message":"Token has expired"}`))
				return
			}
			_, _ = w.Write([]byte(`{"notifications":[]}`))
		}
	}))
	defer server.Close()
	store := &memoryStore{session: Session{DID: "did:plc:agent", Handle: "agent.bsky.social", AccessJWT: "access-old", RefreshJWT: "refresh-old"}}
	client, err := NewClient(Options{ServiceURL: server.URL, Identifier: "agent.bsky.social", AppPassword: "app-pass", Store: store})
	if err != nil {
		t.Fatal(err)
	}

	_, _, callErr := client.ListNotifications(context.Background(), []string{"mention"}, 10, "")

	mu.Lock()
	defer mu.Unlock()
	if refreshes != 1 {
		t.Fatalf("refreshSession calls = %d, want 1", refreshes)
	}
	if logins != 0 {
		t.Fatalf("a 503 on refreshSession was answered with %d createSession login(s) (call error: %v); a transient refresh failure must be retried as a refresh, not spend a login", logins, callErr)
	}
	if callErr == nil || IsUnauthorized(callErr) {
		t.Fatalf("call error = %v, want the refresh's 503, not a refused login", callErr)
	}
	if store.session.RefreshJWT != "refresh-old" {
		t.Fatalf("saved refresh token = %q, want the old one kept for the next try", store.session.RefreshJWT)
	}
}

// TestRefreshRefusedLogsInAgain: a refresh token the server refuses is replaced by a new login.
func TestRefreshRefusedLogsInAgain(t *testing.T) {
	var mu sync.Mutex
	logins := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch strings.TrimPrefix(r.URL.Path, "/xrpc/") {
		case "com.atproto.server.createSession":
			logins++
			_, _ = w.Write([]byte(`{"did":"did:plc:agent","handle":"agent.bsky.social","accessJwt":"access-new","refreshJwt":"refresh-new"}`))
		case "com.atproto.server.refreshSession":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"ExpiredToken","message":"Token has been revoked"}`))
		default:
			if r.Header.Get("Authorization") != "Bearer access-new" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"ExpiredToken","message":"Token has expired"}`))
				return
			}
			_, _ = w.Write([]byte(`{"notifications":[]}`))
		}
	}))
	defer server.Close()
	store := &memoryStore{session: Session{DID: "did:plc:agent", Handle: "agent.bsky.social", AccessJWT: "access-old", RefreshJWT: "refresh-old"}}
	client, err := NewClient(Options{ServiceURL: server.URL, Identifier: "agent.bsky.social", AppPassword: "app-pass", Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.ListNotifications(context.Background(), []string{"mention"}, 10, ""); err != nil {
		t.Fatalf("ListNotifications() = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if logins != 1 || store.session.RefreshJWT != "refresh-new" {
		t.Fatalf("logins = %d, saved refresh token = %q, want 1 and the new one", logins, store.session.RefreshJWT)
	}
}

// TestInsight_ConcurrentExpiryRefreshesTwice guards the rule that one expiry is renewed once. The
// DM poll, the mention poll and the sends share one Client, so when the access token expires
// every call in flight hears ExpiredToken; the first renews the session and the others reuse it.
func TestInsight_ConcurrentExpiryRefreshesTwice(t *testing.T) {
	var mu sync.Mutex
	refreshes, logins := 0, 0
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/xrpc/") {
		case "com.atproto.server.createSession":
			mu.Lock()
			logins++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"did":"did:plc:agent","handle":"agent.bsky.social","accessJwt":"access-new","refreshJwt":"refresh-new"}`))
		case "com.atproto.server.refreshSession":
			mu.Lock()
			refreshes++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"did":"did:plc:agent","handle":"agent.bsky.social","accessJwt":"access-new","refreshJwt":"refresh-new"}`))
		default:
			if r.Header.Get("Authorization") == "Bearer access-old" {
				// Both calls are in flight with the old token before either hears it expired.
				arrived <- struct{}{}
				<-release
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"ExpiredToken","message":"Token has expired"}`))
				return
			}
			_, _ = w.Write([]byte(`{"notifications":[],"convos":[]}`))
		}
	}))
	defer server.Close()
	store := &memoryStore{session: Session{DID: "did:plc:agent", Handle: "agent.bsky.social", AccessJWT: "access-old", RefreshJWT: "refresh-old"}}
	client, err := NewClient(Options{ServiceURL: server.URL, Identifier: "agent.bsky.social", AppPassword: "app-pass", Store: store})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, _, err := client.ListNotifications(context.Background(), []string{"mention"}, 10, ""); err != nil {
			t.Errorf("ListNotifications() = %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		if _, _, err := client.ListConvos(context.Background(), "", true); err != nil {
			t.Errorf("ListConvos() = %v", err)
		}
	}()
	<-arrived
	<-arrived
	close(release)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if refreshes+logins != 1 {
		t.Fatalf("one expiry seen by two calls in flight ran %d refreshSession and %d createSession calls, want one refresh in all", refreshes, logins)
	}
}
