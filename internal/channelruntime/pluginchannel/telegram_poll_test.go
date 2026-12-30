package pluginchannel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

// telegramInbox runs the Telegram plugin's poll loop against a mock Bot API with a host that
// refuses the messages of the chats a test blocks, as a full conversation queue does.
type telegramInbox struct {
	t    *testing.T
	stop func()

	mu       sync.Mutex
	blocked  map[string]bool
	attempts map[string]int // by message id
	handled  []string       // message ids, in the order they were taken
}

func startTelegramInbox(t *testing.T, mock *telegramMock, plugin *plugins.Plugin, prev *telegramInbox, extraCfg ...map[string]any) *telegramInbox {
	t.Helper()
	in := &telegramInbox{t: t, blocked: map[string]bool{}, attempts: map[string]int{}}
	if prev != nil {
		prev.mu.Lock()
		for chat, on := range prev.blocked {
			in.blocked[chat] = on
		}
		prev.mu.Unlock()
	}
	cfg := map[string]any{"bot_token": telegramTestToken, "base_url": mock.srv.URL, "poll_timeout_seconds": 1}
	for _, extra := range extraCfg {
		for k, v := range extra {
			cfg[k] = v
		}
	}
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:       plugin,
		Config:       cfg,
		FileCacheDir: t.TempDir(),
		OnDeliver: func(_ context.Context, ev InboundEvent) error {
			in.mu.Lock()
			defer in.mu.Unlock()
			in.attempts[ev.MessageID]++
			if in.blocked[ev.ChatID] {
				return errors.New("conversation queue is full")
			}
			in.handled = append(in.handled, ev.MessageID)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = host.CallHook(ctx, "run", nil, nil)
	}()
	var once sync.Once
	in.stop = func() {
		once.Do(func() {
			cancel()
			host.Close()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Error("the poll loop did not stop")
			}
		})
	}
	t.Cleanup(in.stop)
	return in
}

func (in *telegramInbox) block(chat string, on bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.blocked[chat] = on
}

func (in *telegramInbox) tried(messageID string) int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.attempts[messageID]
}

func (in *telegramInbox) taken() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return slices.Clone(in.handled)
}

// An update that cannot be handled is not lost, however long the trouble lasts: it is kept and
// tried again, across a restart too, its chat's later messages behind it, and the other chats
// are served meanwhile. (After five failed tries the plugin used to move on for good.)
func TestTelegramPluginKeepsAnUpdateItCouldNotHandle(t *testing.T) {
	mock := newTelegramMock(t, telegramTestToken)
	plugin := loadTelegramPlugin(t)
	bobDM := map[string]any{"id": 6, "type": "private"}

	fastRetry := map[string]any{"_retry_base_ms": 30, "_retry_max_ms": 120}
	in := startTelegramInbox(t, mock, plugin, nil, fastRetry)
	in.block("5", true)
	mock.push("message", telegramMessage(11, telegramDM, telegramAnn, "first", nil))
	mock.push("message", telegramMessage(31, bobDM, telegramBob, "from another chat", nil))
	last := mock.push("message", telegramMessage(12, telegramDM, telegramAnn, "second", nil))

	// The other chat is served, and Telegram is asked for what comes next: the two that wait are
	// kept by the plugin across a long failure (well past the old five-try limit, hitting max backoff).
	waitForTelegram(t, "the other chat's message", func() bool { return slices.Equal(in.taken(), []string{"31"}) })
	waitForTelegram(t, "the place past the kept updates", func() bool { return mock.polledWith(telegramTestToken, last+1) })
	waitForTelegram(t, "many tries of the first message", func() bool { return in.tried("11") >= 8 })
	if n := in.tried("12"); n != 0 {
		t.Fatalf("the chat's second message was tried %d times before its first was handled", n)
	}
	// A new message of the waiting chat waits behind them; a new one of the other chat does not.
	mock.push("message", telegramMessage(13, telegramDM, telegramAnn, "third", nil))
	last = mock.push("message", telegramMessage(32, bobDM, telegramBob, "again", nil))
	waitForTelegram(t, "the other chat's next message", func() bool { return slices.Equal(in.taken(), []string{"31", "32"}) })
	waitForTelegram(t, "the place past the new updates", func() bool { return mock.polledWith(telegramTestToken, last+1) })

	// A restart: Telegram no longer has the updates, the plugin does.
	in.stop()
	mock.mu.Lock()
	left := len(mock.queue)
	mock.offsets = map[string][]int64{}
	mock.mu.Unlock()
	if left != 0 {
		t.Fatalf("Telegram still holds %d updates: the test shows nothing of what the plugin keeps", left)
	}
	again := startTelegramInbox(t, mock, plugin, in, fastRetry)
	waitForTelegram(t, "retries of the first message after the restart", func() bool { return again.tried("11") >= 6 })
	if first, _ := mock.firstOffset(telegramTestToken); first != last+1 {
		t.Fatalf("after the restart the bot asked from %d, want %d", first, last+1)
	}
	if n := again.tried("12") + again.tried("13"); n != 0 {
		t.Fatalf("later messages were tried %d times before the first was handled", n)
	}

	// The trouble ends: the chat's messages arrive, in order, once each.
	again.block("5", false)
	waitForTelegram(t, "the kept messages", func() bool { return len(again.taken()) >= 3 })
	if got := again.taken(); !slices.Equal(got, []string{"11", "12", "13"}) {
		t.Fatalf("the kept messages arrived as %v, want 11 12 13", got)
	}
	mock.push("message", telegramMessage(14, telegramDM, telegramAnn, "fourth", nil))
	waitForTelegram(t, "the chat's next message", func() bool { return slices.Equal(again.taken(), []string{"11", "12", "13", "14"}) })

	// Nothing is kept any more: another restart brings none of them back.
	again.stop()
	final := startTelegramInbox(t, mock, plugin, again, fastRetry)
	mock.push("message", telegramMessage(15, telegramDM, telegramAnn, "fifth", nil))
	waitForTelegram(t, "a message after the second restart", func() bool { return len(final.taken()) >= 1 })
	time.Sleep(400 * time.Millisecond) // several rounds of the kept updates, were there any
	if got := final.taken(); !slices.Equal(got, []string{"15"}) {
		t.Fatalf("after everything was handled, a restart took %v", got)
	}
}

// Updates already taken from Telegram and parked in plugin storage are never dropped for age
// (e.g. after >24h of outage), including behind-the-head updates of the same chat that were never
// even attempted yet.
func TestTelegramPluginNeverDropsParkedUpdatesOlderThan24Hours(t *testing.T) {
	mock := newTelegramMock(t, telegramTestToken)
	plugin := loadTelegramPlugin(t)
	bobDM := map[string]any{"id": 6, "type": "private"}
	fastRetry := map[string]any{"_retry_base_ms": 30, "_retry_max_ms": 120}

	in := startTelegramInbox(t, mock, plugin, nil, fastRetry)
	in.block("5", true)
	mock.push("message", telegramMessage(11, telegramDM, telegramAnn, "first", nil))
	mock.push("message", telegramMessage(31, bobDM, telegramBob, "other chat 1", nil))
	last := mock.push("message", telegramMessage(12, telegramDM, telegramAnn, "second", nil))

	waitForTelegram(t, "the other chat's message", func() bool { return slices.Equal(in.taken(), []string{"31"}) })
	waitForTelegram(t, "the place past the kept updates", func() bool { return mock.polledWith(telegramTestToken, last+1) })
	waitForTelegram(t, "long failure retries of 11", func() bool { return in.tried("11") >= 7 })
	if n := in.tried("12"); n != 0 {
		t.Fatalf("behind-head message 12 was tried %d times while 11 kept failing", n)
	}
	in.stop()

	// Backdate parked timestamps well past 24 hours (72h for 11, 25h for never-attempted 12).
	statePath := filepath.Join(plugin.DataDir, "channel_state.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read channel_state.json: %v", err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("unmarshal channel_state.json: %v", err)
	}
	parkedObj, _ := state["parked"].(map[string]any)
	parkedUpdates, _ := parkedObj["updates"].([]any)
	if len(parkedUpdates) != 2 {
		t.Fatalf("parked updates = %d, want 2 (%s)", len(parkedUpdates), string(raw))
	}
	nowMS := time.Now().UnixMilli()
	ages := []int64{72 * 3600 * 1000, 25 * 3600 * 1000}
	for i, entry := range parkedUpdates {
		item, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("parked[%d] = %T", i, entry)
		}
		item["parkedAt"] = nowMS - ages[i]
	}
	updated, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal channel_state.json: %v", err)
	}
	if err := os.WriteFile(statePath, updated, 0o600); err != nil {
		t.Fatalf("write channel_state.json: %v", err)
	}

	// Restart while chat 5 is still failing; push a fresh message 13 for chat 5 and 32 for chat 6.
	again := startTelegramInbox(t, mock, plugin, in, fastRetry)
	mock.push("message", telegramMessage(13, telegramDM, telegramAnn, "third", nil))
	last = mock.push("message", telegramMessage(32, bobDM, telegramBob, "other chat 2", nil))
	waitForTelegram(t, "other chat 32 while chat 5 stays blocked", func() bool {
		return slices.Equal(again.taken(), []string{"32"})
	})
	waitForTelegram(t, "offset past 13 and 32", func() bool { return mock.polledWith(telegramTestToken, last+1) })
	waitForTelegram(t, "continued retries of >24h parked message 11", func() bool { return again.tried("11") >= 6 })
	if n := again.tried("12") + again.tried("13"); n != 0 {
		t.Fatalf("messages 12/13 were tried %d times ahead of 11", n)
	}

	// Recover chat 5: 11 (72h old), 12 (25h old, never tried before), and 13 (fresh) all arrive in order.
	again.block("5", false)
	waitForTelegram(t, "all kept messages delivered after >24h outage", func() bool {
		return slices.Equal(again.taken(), []string{"32", "11", "12", "13"})
	})
	if again.tried("12") != 1 || again.tried("13") != 1 {
		t.Fatalf("post-recovery tries of 12/13 = %d/%d, want 1/1", again.tried("12"), again.tried("13"))
	}
}

// With more unhandled updates than the plugin keeps, the place in Telegram's queue stays at the
// first one there is no room for; what is handled beyond it is not handled twice.
func TestTelegramPluginHoldsItsPlaceWhenItCanKeepNoMore(t *testing.T) {
	mock := newTelegramMock(t, telegramTestToken)
	in := startTelegramInbox(t, mock, loadTelegramPlugin(t), nil)
	in.block("5", true)

	const many = 205 // PARK_LIMIT is 200
	var first int64
	var want []string
	for i := 0; i < many; i++ {
		id := mock.push("message", telegramMessage(1000+i, telegramDM, telegramAnn, fmt.Sprintf("message %d", i), nil))
		if i == 0 {
			first = id
		}
		want = append(want, fmt.Sprint(1000+i))
	}
	last := mock.push("message", telegramMessage(31, map[string]any{"id": 6, "type": "private"}, telegramBob, "from another chat", nil))

	waitForTelegram(t, "the other chat's message", func() bool { return slices.Equal(in.taken(), []string{"31"}) })
	waitForTelegram(t, "a second poll from the same place", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		offsets := mock.offsets[telegramTestToken]
		return len(offsets) >= 3 && offsets[len(offsets)-1] == first && offsets[len(offsets)-2] == first
	})
	if mock.polledWith(telegramTestToken, last+1) || mock.polledWith(telegramTestToken, first+1) {
		t.Fatal("the place moved past updates that were neither handled nor kept")
	}

	in.block("5", false)
	waitForTelegram(t, "every message", func() bool { return len(in.taken()) == many+1 })
	waitForTelegram(t, "the place past them all", func() bool { return mock.polledWith(telegramTestToken, last+1) })
	if got := in.taken(); !slices.Equal(got, append([]string{"31"}, want...)) {
		t.Fatalf("messages arrived as %v", got)
	}
	if n := in.tried("31"); n != 1 {
		t.Fatalf("the other chat's message was handed over %d times", n)
	}
}
