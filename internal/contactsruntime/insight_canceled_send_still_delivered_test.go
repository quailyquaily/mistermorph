package contactsruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/contacts"
)

// A Send whose caller gave up (context canceled) while the message waited in the sender's bus
// returns an error, so the caller records the send as failed. The rule: such a message is not
// delivered afterwards (the bus handler skips it), and nothing is kept in memory for it.
func TestInsight_CanceledSendStillDelivered(t *testing.T) {
	var (
		mu       sync.Mutex
		texts    []string
		firstIn  = make(chan struct{})
		release  = make(chan struct{})
		firstHit sync.Once
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		text, _ := body["text"].(string)
		mu.Lock()
		texts = append(texts, text)
		mu.Unlock()
		if text == "first" {
			firstHit.Do(func() { close(firstIn) })
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer server.Close()

	sender, err := NewRoutingSender(context.Background(), SenderOptions{
		TelegramBotToken: "token",
		TelegramBaseURL:  server.URL,
	})
	if err != nil {
		t.Fatalf("NewRoutingSender() error = %v", err)
	}
	contact := contacts.Contact{ContactID: "tg:12345", Kind: contacts.KindHuman, Channel: contacts.ChannelTelegram, TGPrivateChatID: 12345}
	decision := func(text, key string) contacts.ShareDecision {
		contentType, payload := testEnvelopePayload(t, text)
		return contacts.ShareDecision{ContactID: "tg:12345", ItemID: "item_" + key, ContentType: contentType, PayloadBase64: payload, IdempotencyKey: "manual:" + key}
	}

	// The first send holds the conversation: Telegram has not answered yet.
	firstDone := make(chan error, 1)
	go func() {
		_, _, err := sender.Send(context.Background(), contact, decision("first", "1"))
		firstDone <- err
	}()
	select {
	case <-firstIn:
	case <-time.After(5 * time.Second):
		t.Fatal("first send never reached Telegram")
	}

	// The second send waits behind it, and its caller gives up.
	ctx, cancel := context.WithCancel(context.Background())
	secondDone := make(chan error, 1)
	go func() {
		_, _, err := sender.Send(ctx, contact, decision("second", "2"))
		secondDone <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		sender.pendingMu.Lock()
		n := len(sender.pending)
		sender.pendingMu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second send was never registered (pending=%d)", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // let the publish reach the shard queue
	cancel()
	var secondErr error
	select {
	case secondErr = <-secondDone:
	case <-time.After(5 * time.Second):
		t.Fatal("second send did not return after its context was canceled")
	}
	if !errors.Is(secondErr, context.Canceled) {
		t.Fatalf("second Send() error = %v, want context.Canceled", secondErr)
	}

	sender.pendingMu.Lock()
	left := len(sender.pending)
	sender.pendingMu.Unlock()
	if left != 1 {
		t.Fatalf("pending deliveries after the canceled Send = %d, want 1 (the first send only)", left)
	}

	close(release)
	if err := <-firstDone; err != nil {
		t.Fatalf("first Send() error = %v", err)
	}
	// Close waits for every delivery the bus accepted.
	_ = sender.Close()

	mu.Lock()
	defer mu.Unlock()
	for _, text := range texts {
		if text == "second" {
			t.Fatalf("Send() returned %v to its caller, yet the message was delivered afterwards; Telegram got %q", secondErr, texts)
		}
	}
}
