package chatinfo

import (
	"context"
	"testing"
	"time"
)

// TestInsight_RefreshExpiredOverwritesConcurrentPut guards the rule that a refresh never writes
// back a list it read before its network calls. Several Stores of one process share the file:
// awareness (RefreshExpired at start, Get for cron targets), the Mixin runtime and the Discord
// runtime (Put on a chat's first message) each call NewStore(contactsDir). The refresher runs
// without the file's lock, and its result is merged into the file as it is afterwards, so what
// another Store put in between stays.
func TestInsight_RefreshExpiredOverwritesConcurrentPut(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	awareness := NewStore(dir) // as in awareness.resolveChatInfoRuntime
	runtime := NewStore(dir)   // as in the Mixin and Discord runtimes
	t0 := time.Date(2026, 7, 3, 1, 0, 0, 0, time.UTC)

	if err := awareness.Write(ctx, []Info{{
		ChatID: "tg:-100123", Platform: "telegram", Type: "supergroup", Name: "Project",
		FetchedAt: t0.Add(-8 * 24 * time.Hour), ExpiresAt: t0.Add(-time.Hour),
	}}); err != nil {
		t.Fatal(err)
	}

	// While awareness refreshes the expired Telegram chat (a network call in production), the
	// Mixin runtime sees the first message of a conversation and saves its profile.
	const mixinChat = "mixin:11111111-2222-4333-8444-555555555555"
	refresher := RefreshFunc(func(ctx context.Context, chatID string) (Info, error) {
		if err := runtime.Put(ctx, Info{ChatID: mixinChat, Platform: "mixin", Type: "group", Name: "Team", FetchedAt: t0}); err != nil {
			t.Errorf("Put() during the refresh = %v", err)
		}
		return Info{ChatID: chatID, Platform: "telegram", Type: "supergroup", Name: "Project (renamed)"}, nil
	})
	if err := awareness.RefreshExpired(ctx, t0, refresher); err != nil {
		t.Fatal(err)
	}

	items, _, err := runtime.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, item := range items {
		names[item.ChatID] = item.Name
	}
	if names["tg:-100123"] != "Project (renamed)" {
		t.Fatalf("the refreshed chat was not saved: %v", names)
	}
	if _, ok := names[mixinChat]; !ok {
		t.Fatalf("the profile another Store put during the refresh is gone from the file: %v", names)
	}
}

// TestInsight_MixinProfileCannotBeReadAfterExpiry guards the rule that a stored profile of a
// platform with nothing to fetch outlives its expiry. The Mixin runtime puts its chats in the
// store (chat_id "mixin:<conversation>") once per process, and every item expires after about 7
// days; the refresh of such a chat returns no type and no name, and the store keeps the ones it
// has, in Get and in RefreshExpired.
func TestInsight_MixinProfileCannotBeReadAfterExpiry(t *testing.T) {
	ctx := context.Background()
	store := NewStore(t.TempDir())
	t0 := time.Date(2026, 7, 3, 1, 0, 0, 0, time.UTC)
	const mixinChat = "mixin:11111111-2222-4333-8444-555555555555"
	if err := store.Put(ctx, Info{ChatID: mixinChat, Platform: "mixin", Type: "group", Name: "Team", FetchedAt: t0}); err != nil {
		t.Fatal(err)
	}
	fetcher := NewFetcher(FetcherOptions{})

	if item, ok, err := store.Get(ctx, t0.Add(time.Hour), mixinChat, fetcher); err != nil || !ok || item.Name != "Team" {
		t.Fatalf("Get() while fresh = %+v, %v, %v", item, ok, err)
	}
	item, ok, err := store.Get(ctx, t0.Add(9*24*time.Hour), mixinChat, fetcher)
	if err != nil || !ok || item.Name != "Team" || item.Type != "group" {
		t.Fatalf("Get() nine days later = %+v, ok=%v, err=%v; the stored Mixin profile can no longer be read", item, ok, err)
	}

	// The same through RefreshExpired, once the renewed item has expired again.
	later := t0.Add(20 * 24 * time.Hour)
	if err := store.RefreshExpired(ctx, later, fetcher); err != nil {
		t.Fatal(err)
	}
	items, _, err := store.Read(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("Read() = %+v, %v", items, err)
	}
	if items[0].Name != "Team" || items[0].Type != "group" || !items[0].ExpiresAt.After(later.Add(24*time.Hour)) {
		t.Fatalf("after RefreshExpired = %+v, want the stored name and type kept and the item renewed", items[0])
	}
}

// TestGetMergesIntoTheFileAsItIsAfterTheRefresh: Get runs the refresher without the file's lock,
// keeps what another Store wrote meanwhile, and does not replace an item another writer renewed.
func TestGetMergesIntoTheFileAsItIsAfterTheRefresh(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	awareness, runtime := NewStore(dir), NewStore(dir)
	t0 := time.Date(2026, 7, 3, 1, 0, 0, 0, time.UTC)
	const otherChat = "mixin:11111111-2222-4333-8444-555555555555"

	t.Run("another chat put during the refresh stays", func(t *testing.T) {
		refresher := RefreshFunc(func(ctx context.Context, chatID string) (Info, error) {
			if err := runtime.Put(ctx, Info{ChatID: otherChat, Platform: "mixin", Type: "group", Name: "Team", FetchedAt: t0}); err != nil {
				t.Errorf("Put() during the refresh = %v", err)
			}
			return Info{ChatID: chatID, Platform: "telegram", Type: "supergroup", Name: "Project"}, nil
		})
		item, ok, err := awareness.Get(ctx, t0, "tg:-100123", refresher)
		if err != nil || !ok || item.Name != "Project" {
			t.Fatalf("Get() = %+v, %v, %v", item, ok, err)
		}
		items, _, err := runtime.Read(ctx)
		if err != nil || len(items) != 2 {
			t.Fatalf("Read() = %+v, %v; want both chats", items, err)
		}
	})

	t.Run("an item renewed during the refresh is served, not replaced", func(t *testing.T) {
		const chat = "tg:-100456"
		refresher := RefreshFunc(func(ctx context.Context, chatID string) (Info, error) {
			if err := runtime.Put(ctx, Info{ChatID: chat, Platform: "telegram", Type: "supergroup", Name: "Put meanwhile", FetchedAt: t0}); err != nil {
				t.Errorf("Put() during the refresh = %v", err)
			}
			return Info{ChatID: chatID, Platform: "telegram", Type: "supergroup", Name: "Fetched"}, nil
		})
		item, ok, err := awareness.Get(ctx, t0, chat, refresher)
		if err != nil || !ok || item.Name != "Put meanwhile" {
			t.Fatalf("Get() = %+v, %v, %v; want the item the other Store put", item, ok, err)
		}
	})
}
