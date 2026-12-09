package contacts

import (
	"context"
	"testing"
	"time"

	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
)

type insightSenderFunc func(ctx context.Context, contact Contact, decision ShareDecision) (bool, bool, error)

func (f insightSenderFunc) Send(ctx context.Context, contact Contact, decision ShareDecision) (bool, bool, error) {
	return f(ctx, contact, decision)
}

const insightPayload = "eyJ0ZXh0IjoiaGkifQ" // {"text":"hi"}

// SendDecision reads the contact before a send that can take seconds. The rule: the send's outcome
// (last interaction, cooldown) is applied to the contact as stored when the send returns, so what
// another path stored for the contact during the send is kept.
func TestInsight_SendOutcomeOverwritesConcurrentContactUpdate(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)
	svc := NewService(store)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if _, err := svc.UpsertContact(ctx, Contact{
		ContactID: "tg:@alice", Kind: KindHuman, Channel: ChannelTelegram, TGUsername: "alice", TGPrivateChatID: 11001,
	}, now); err != nil {
		t.Fatalf("UpsertContact() error = %v", err)
	}

	sender := insightSenderFunc(func(ctx context.Context, _ Contact, _ ShareDecision) (bool, bool, error) {
		// While the message is on its way, alice writes in a group: the inbound path records it.
		err := svc.ObserveInboundBusMessage(ctx, busruntime.BusMessage{
			Direction:       busruntime.DirectionInbound,
			Channel:         busruntime.ChannelTelegram,
			ConversationKey: "tg:-100500",
			Extensions:      busruntime.MessageExtensions{ChatType: "group", FromUserID: 42, FromUsername: "alice"},
		}, now.Add(time.Second))
		if err != nil {
			t.Errorf("ObserveInboundBusMessage() error = %v", err)
		}
		seen, _, _ := svc.GetContact(ctx, "tg:@alice")
		if len(seen.TGGroupChatIDs) != 1 || seen.TGUserID != 42 {
			t.Errorf("observation was not stored: %+v", seen)
		}
		return true, false, nil
	})
	if _, err := svc.SendDecision(ctx, now.Add(2*time.Second), ShareDecision{
		ContactID: "tg:@alice", ContentType: "application/json", PayloadBase64: insightPayload,
	}, sender); err != nil {
		t.Fatalf("SendDecision() error = %v", err)
	}

	got, ok, err := svc.GetContact(ctx, "tg:@alice")
	if err != nil || !ok {
		t.Fatalf("GetContact() = %v, %v", ok, err)
	}
	if len(got.TGGroupChatIDs) != 1 || got.TGGroupChatIDs[0] != -100500 || got.TGUserID != 42 {
		t.Fatalf("the send's outcome overwrote what was stored during the send: tg_group_chat_ids=%v tg_user_id=%d, want [-100500] and 42",
			got.TGGroupChatIDs, got.TGUserID)
	}
}

// The rule: an outbox record leaves "pending" when its attempt is over, also when the caller's
// context ended while the sender ran. The final transition is written without that context.
func TestInsight_OutboxStuckPendingAfterCancel(t *testing.T) {
	store, _ := newTestStore(t)
	svc := NewService(store)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if _, err := svc.UpsertContact(context.Background(), Contact{
		ContactID: "tg:11001", Kind: KindHuman, Channel: ChannelTelegram, TGPrivateChatID: 11001,
	}, now); err != nil {
		t.Fatalf("UpsertContact() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sender := insightSenderFunc(func(ctx context.Context, _ Contact, _ ShareDecision) (bool, bool, error) {
		cancel() // the task that asked for the send is stopped, or its deadline passes
		return false, false, ctx.Err()
	})
	_, sendErr := svc.SendDecision(ctx, now, ShareDecision{
		ContactID: "tg:11001", ContentType: "application/json", PayloadBase64: insightPayload, IdempotencyKey: "manual:stuck",
	}, sender)

	record, ok, err := store.GetBusOutboxRecord(context.Background(), ChannelTelegram, "manual:stuck")
	if err != nil || !ok {
		t.Fatalf("GetBusOutboxRecord() = %v, %v", ok, err)
	}
	if record.Status != BusDeliveryStatusFailed || record.LastError == "" {
		t.Fatalf("outbox record is still %q after the attempt ended (SendDecision error = %v, attempts=%d, last_error=%q)",
			record.Status, sendErr, record.Attempts, record.LastError)
	}
}

// The rule: a paired Agent contact that a person moved to the inactive list (deactivated_by empty)
// stays there when the agent is seen again. Pairing it again makes it active; a paired contact
// that the active limit moved out still comes back when it is seen.
func TestInsight_ObservationReactivatesDeactivatedPairedContact(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)
	svc := NewService(store)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if _, err := svc.PairAgent(ctx, Contact{
		ContactID: "tg:@peer_bot", Channel: ChannelTelegram, TGUsername: "peer_bot", TGUserID: 777,
	}, now); err != nil {
		t.Fatalf("PairAgent() error = %v", err)
	}
	if found, err := store.SetContactStatus(ctx, "tg:@peer_bot", StatusInactive); err != nil || !found {
		t.Fatalf("SetContactStatus(inactive) = %v, %v", found, err)
	}

	// The agent writes in a group the bot is in.
	if err := svc.ObserveInboundBusMessage(ctx, busruntime.BusMessage{
		Direction:       busruntime.DirectionInbound,
		Channel:         busruntime.ChannelTelegram,
		ConversationKey: "tg:-100500",
		Extensions:      busruntime.MessageExtensions{ChatType: "group", FromUserID: 777, FromUsername: "peer_bot", FromIsAgent: true},
	}, now.Add(time.Minute)); err != nil {
		t.Fatalf("ObserveInboundBusMessage() error = %v", err)
	}

	status, by, found, err := store.ContactStatus(ctx, "tg:@peer_bot")
	if err != nil || !found {
		t.Fatalf("ContactStatus() = %v, %v", found, err)
	}
	if status != StatusInactive {
		t.Fatalf("a paired contact a person deactivated is %q (deactivated_by=%q) after one observed message; want %q", status, by, StatusInactive)
	}

	// Pairing again is a person's request: the contact is active again.
	if _, err := svc.PairAgent(ctx, Contact{
		ContactID: "tg:@peer_bot", Channel: ChannelTelegram, TGUsername: "peer_bot", TGUserID: 777,
	}, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("PairAgent() again error = %v", err)
	}
	if status, _, _, _ := store.ContactStatus(ctx, "tg:@peer_bot"); status != StatusActive {
		t.Fatalf("status after pairing again = %q, want %q", status, StatusActive)
	}

	// Moved out by the active limit, not by a person: seen again, it comes back.
	if _, err := store.SetContactStatusBy(ctx, "tg:@peer_bot", StatusInactive, DeactivatedByActiveLimit); err != nil {
		t.Fatalf("SetContactStatusBy() error = %v", err)
	}
	if _, err := svc.UpsertContact(ctx, Contact{ContactID: "tg:@peer_bot", Kind: KindAgent, Channel: ChannelTelegram, TGUsername: "peer_bot"}, now.Add(3*time.Minute)); err != nil {
		t.Fatalf("UpsertContact() error = %v", err)
	}
	if status, _, _, _ := store.ContactStatus(ctx, "tg:@peer_bot"); status != StatusActive {
		t.Fatalf("status of a paired contact the active limit moved out, seen again = %q, want %q", status, StatusActive)
	}
}

// UpdateContact changes only what its callback changes, keeps the status, and does not create a
// contact that is gone.
func TestInsight_UpdateContactKeepsStatusAndSkipsMissing(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)
	if err := store.PutContact(ctx, Contact{ContactID: "tg:1", Kind: KindHuman, Channel: ChannelTelegram, TGPrivateChatID: 1, ContactNickname: "One"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetContactStatus(ctx, "tg:1", StatusInactive); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	found, err := store.UpdateContact(ctx, "tg:1", func(c *Contact) {
		c.LastInteractionAt = &at
		c.Paired, c.Owner = true, true
	})
	if err != nil || !found {
		t.Fatalf("UpdateContact() = %v, %v", found, err)
	}
	c, _, _ := store.GetContact(ctx, "tg:1")
	status, _, _, _ := store.ContactStatus(ctx, "tg:1")
	if status != StatusInactive || c.Paired || c.Owner || c.ContactNickname != "One" || c.TGPrivateChatID != 1 || c.LastInteractionAt == nil || !c.LastInteractionAt.Equal(at) {
		t.Fatalf("contact after UpdateContact = %+v (%s)", c, status)
	}
	if found, err := store.UpdateContact(ctx, "tg:404", func(c *Contact) { c.ContactNickname = "Ghost" }); err != nil || found {
		t.Fatalf("UpdateContact(missing) = %v, %v", found, err)
	}
	if _, ok, _ := store.GetContact(ctx, "tg:404"); ok {
		t.Fatal("UpdateContact created a missing contact")
	}
}
