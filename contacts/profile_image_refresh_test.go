package contacts

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestContactProfileImageRefresherRefreshesAndDeduplicates(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := NewStore(t.TempDir())
	if err := store.PutContact(ctx, Contact{ContactID: "tg:1", Channel: ChannelTelegram, ContactNickname: "Alice"}); err != nil {
		t.Fatalf("PutContact() error = %v", err)
	}
	refresher, err := NewContactProfileImageRefresher(ctx, store, nil)
	if err != nil {
		t.Fatalf("NewContactProfileImageRefresher() error = %v", err)
	}
	defer refresher.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	fetch := func(context.Context) ([]byte, bool, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return testContactProfileImagePNG(t), true, nil
	}
	if !refresher.Enqueue("tg:1", fetch) {
		t.Fatal("first Enqueue() = false, want true")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("profile image fetch did not start")
	}
	if refresher.Enqueue("tg:1", fetch) {
		t.Fatal("duplicate Enqueue() = true, want false")
	}
	close(release)
	waitContactProfileImageRefresherIdle(t, refresher)

	if got := calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1", got)
	}
	if _, found, err := store.ReadContactProfileImage(context.Background(), "tg:1"); err != nil || !found {
		t.Fatalf("cached profile image = (found=%v, err=%v), want true, nil", found, err)
	}
}

func TestContactProfileImageRefresherCacheRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		prepare          func(*testing.T, *DBStore, string)
		fetch            ContactProfileImageFetchFunc
		wantCalls        int32
		wantProfileImage bool
		wantUnchanged    bool
	}{
		{
			name: "fresh cache skips fetch",
			prepare: func(t *testing.T, store *DBStore, contactID string) {
				if err := store.PutContactProfileImage(context.Background(), contactID, testContactProfileImagePNG(t)); err != nil {
					t.Fatalf("prepare profile image: %v", err)
				}
			},
			wantProfileImage: true,
		},
		{
			name:    "no profile image removes stale cache",
			prepare: prepareStaleContactProfileImage,
			fetch: func(context.Context) ([]byte, bool, error) {
				return nil, false, nil
			},
			wantCalls:        1,
			wantProfileImage: false,
		},
		{
			name:    "fetch error retains stale cache",
			prepare: prepareStaleContactProfileImage,
			fetch: func(context.Context) ([]byte, bool, error) {
				return nil, false, errors.New("rate limited")
			},
			wantCalls:        1,
			wantProfileImage: true,
			wantUnchanged:    true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := NewStore(t.TempDir())
			contactID := "tg:1"
			if test.prepare != nil {
				test.prepare(t, store, contactID)
			}
			before, beforeFound, err := store.ReadContactProfileImage(ctx, contactID)
			if err != nil {
				t.Fatalf("read before: %v", err)
			}

			refresher, err := NewContactProfileImageRefresher(ctx, store, nil)
			if err != nil {
				t.Fatalf("NewContactProfileImageRefresher() error = %v", err)
			}
			defer refresher.Close()
			var calls atomic.Int32
			fetch := test.fetch
			if fetch == nil {
				fetch = func(context.Context) ([]byte, bool, error) {
					return testContactProfileImagePNG(t), true, nil
				}
			}
			if !refresher.Enqueue(contactID, func(ctx context.Context) ([]byte, bool, error) {
				calls.Add(1)
				return fetch(ctx)
			}) {
				t.Fatal("Enqueue() = false, want true")
			}
			waitContactProfileImageRefresherIdle(t, refresher)

			if got := calls.Load(); got != test.wantCalls {
				t.Fatalf("fetch calls = %d, want %d", got, test.wantCalls)
			}
			after, found, err := store.ReadContactProfileImage(ctx, contactID)
			if err != nil {
				t.Fatalf("read after: %v", err)
			}
			if found != test.wantProfileImage {
				t.Fatalf("profile image found = %v, want %v", found, test.wantProfileImage)
			}
			if test.wantUnchanged && (!beforeFound || string(before.Data) != string(after.Data)) {
				t.Fatal("stale profile image changed after fetch error")
			}
		})
	}
}

func TestContactProfileImageRefresherRemembersMissingProfileImage(t *testing.T) {
	store := NewStore(t.TempDir())
	refresher, err := NewContactProfileImageRefresher(context.Background(), store, nil)
	if err != nil {
		t.Fatalf("NewContactProfileImageRefresher() error = %v", err)
	}
	defer refresher.Close()

	var calls atomic.Int32
	fetch := func(context.Context) ([]byte, bool, error) {
		calls.Add(1)
		return nil, false, nil
	}
	if !refresher.Enqueue("tg:missing", fetch) {
		t.Fatal("first Enqueue() = false")
	}
	waitContactProfileImageRefresherIdle(t, refresher)
	if refresher.Enqueue("tg:missing", fetch) {
		t.Fatal("second Enqueue() = true, want remembered missing profile image")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1", got)
	}
}

func TestContactProfileImageRefresherPrewarmsMatchingChannelContacts(t *testing.T) {
	ctx := context.Background()
	store := NewStore(t.TempDir())
	for _, contact := range []Contact{
		{ContactID: "tg:1", Channel: ChannelTelegram, ContactNickname: "Alice"},
		{ContactID: "slack:T1:U1", Channel: ChannelSlack, ContactNickname: "Bob"},
	} {
		if err := store.PutContact(ctx, contact); err != nil {
			t.Fatalf("PutContact(%q) error = %v", contact.ContactID, err)
		}
	}
	refresher, err := NewContactProfileImageRefresher(ctx, store, nil)
	if err != nil {
		t.Fatalf("NewContactProfileImageRefresher() error = %v", err)
	}
	defer refresher.Close()

	if err := refresher.Prewarm(ChannelTelegram, func(Contact) ContactProfileImageFetchFunc {
		return func(context.Context) ([]byte, bool, error) {
			return testContactProfileImagePNG(t), true, nil
		}
	}); err != nil {
		t.Fatalf("Prewarm() error = %v", err)
	}
	waitContactProfileImageRefresherIdle(t, refresher)

	if _, found, err := store.ReadContactProfileImage(ctx, "tg:1"); err != nil || !found {
		t.Fatalf("telegram profile image = (found=%v, err=%v), want true, nil", found, err)
	}
	if _, found, err := store.ReadContactProfileImage(ctx, "slack:T1:U1"); err != nil || found {
		t.Fatalf("slack profile image = (found=%v, err=%v), want false, nil", found, err)
	}
}

func TestContactProfileImageRefresherPrunesExpiredMissingProfileImages(t *testing.T) {
	store := NewStore(t.TempDir())
	refresher, err := NewContactProfileImageRefresher(context.Background(), store, nil)
	if err != nil {
		t.Fatalf("NewContactProfileImageRefresher() error = %v", err)
	}
	defer refresher.Close()

	now := time.Now().UTC()
	refresher.mu.Lock()
	refresher.missing["tg:expired"] = now.Add(-time.Minute)
	refresher.missing["tg:fresh"] = now.Add(time.Minute)
	refresher.mu.Unlock()

	refresher.pruneMissing(now)

	refresher.mu.Lock()
	_, expiredExists := refresher.missing["tg:expired"]
	_, freshExists := refresher.missing["tg:fresh"]
	refresher.mu.Unlock()
	if expiredExists || !freshExists {
		t.Fatalf("missing cache after prune = expired:%v fresh:%v", expiredExists, freshExists)
	}
}

func TestContactProfileImageRefresherDoesNotRecreateDeletedContactProfileImage(t *testing.T) {
	ctx := context.Background()
	store := NewStore(t.TempDir())
	if err := store.PutContact(ctx, Contact{
		ContactID:       "tg:1",
		Channel:         ChannelTelegram,
		ContactNickname: "Alice",
	}); err != nil {
		t.Fatalf("PutContact() error = %v", err)
	}
	refresher, err := NewContactProfileImageRefresher(ctx, store, nil)
	if err != nil {
		t.Fatalf("NewContactProfileImageRefresher() error = %v", err)
	}
	defer refresher.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	if !refresher.Enqueue("tg:1", func(context.Context) ([]byte, bool, error) {
		close(started)
		<-release
		return testContactProfileImagePNG(t), true, nil
	}) {
		t.Fatal("Enqueue() = false")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("profile image fetch did not start")
	}
	if _, deleted, err := store.DeleteContactYAML(ctx, "tg:1"); err != nil || !deleted {
		t.Fatalf("DeleteContactYAML() = (deleted=%v, err=%v)", deleted, err)
	}
	close(release)
	waitContactProfileImageRefresherIdle(t, refresher)

	if _, found, err := store.ReadContactProfileImage(ctx, "tg:1"); err != nil || found {
		t.Fatalf("profile image after contact delete = (found=%v, err=%v), want false, nil", found, err)
	}
}

func TestFetchContactProfileImageURL(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testContactProfileImagePNG(t))
	}))
	defer server.Close()

	raw, found, err := FetchContactProfileImageURL(context.Background(), server.Client(), server.URL)
	if err != nil {
		t.Fatalf("FetchContactProfileImageURL() error = %v", err)
	}
	if !found || string(raw) != string(testContactProfileImagePNG(t)) {
		t.Fatalf("FetchContactProfileImageURL() = (len=%d, found=%v), want png, true", len(raw), found)
	}

	if _, found, err := FetchContactProfileImageURL(context.Background(), server.Client(), ""); err != nil || found {
		t.Fatalf("empty URL = (found=%v, err=%v), want false, nil", found, err)
	}
	if _, _, err := FetchContactProfileImageURL(context.Background(), server.Client(), "http://example.test/profile_image.png"); err == nil {
		t.Fatal("HTTP profile image URL error = nil, want scheme error")
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = FetchContactProfileImageURL(canceledCtx, server.Client(), "https://cdn.example/profile_image.png?signed=secret-value")
	if err == nil {
		t.Fatal("canceled profile image request error = nil")
	}
	if strings.Contains(err.Error(), "secret-value") {
		t.Fatalf("profile image request error exposes URL query: %v", err)
	}
}

func prepareStaleContactProfileImage(t *testing.T, store *DBStore, contactID string) {
	t.Helper()
	if err := store.PutContactProfileImage(context.Background(), contactID, testContactProfileImagePNG(t)); err != nil {
		t.Fatalf("prepare profile image: %v", err)
	}
	old := time.Now().UTC().Add(-ContactProfileImageTTL - time.Hour)
	if err := os.Chtimes(store.contactProfileImagePath(contactID), old, old); err != nil {
		t.Fatalf("age profile image: %v", err)
	}
}

func waitContactProfileImageRefresherIdle(t *testing.T, refresher *ContactProfileImageRefresher) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		refresher.mu.Lock()
		pending := len(refresher.pending)
		refresher.mu.Unlock()
		if pending == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("contact profile image refresher did not become idle")
}
