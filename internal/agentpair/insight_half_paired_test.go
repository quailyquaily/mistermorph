package agentpair

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/contacts"
)

// Pairing completes on each side separately, so one side can be paired while the other is not: its
// request expired, or it restarted (requests live in memory), before the other side's offer came.
// The rule: an admin's request always sends an offer, also when the target is already paired here,
// so the unpaired side completes as soon as both admins ask again. The paired side's status stays
// "already_paired", and Handle never answers an offer, so two paired sides do not loop.
func TestInsight_HalfPairedCannotRecover(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	peerA := telegramPeer(1001, "agent_a", "Agent A")
	peerB := telegramPeer(2002, "agent_b", "Agent B")
	var offerA, offerB string
	managerA, _, _ := newTestManager(t, peerA, []string{"tg:11"}, clock, func(_ context.Context, _ Peer, body string) error {
		offerA = body
		return nil
	})
	managerB, _, _ := newTestManager(t, peerB, []string{"tg:22"}, clock, func(_ context.Context, _ Peer, body string) error {
		offerB = body
		return nil
	})

	// A's admin asks; B gets the offer and waits for its own admin.
	if status, err := managerA.Start(ctx, "tg:11", telegramAliasPeer("agent_b"), ""); err != nil || status != StatusWaiting {
		t.Fatalf("managerA.Start() = %q, %v", status, err)
	}
	if status, _, err := managerB.Handle(ctx, peerA, offerA); err != nil || status != StatusWaiting {
		t.Fatalf("managerB.Handle(A offer) = %q, %v", status, err)
	}
	// B's admin asks: B is paired at once and sends its offer.
	if status, err := managerB.Start(ctx, "tg:22", telegramAliasPeer("agent_a"), ""); err != nil || status != StatusCompleted {
		t.Fatalf("managerB.Start() = %q, %v", status, err)
	}
	// B's offer reaches A after A's request and the offer itself have expired.
	now = now.Add(6 * time.Minute)
	if status, _, err := managerA.Handle(ctx, peerB, offerB); err != nil || status != StatusWaiting {
		t.Fatalf("managerA.Handle(late B offer) = %q, %v", status, err)
	}
	if paired, _ := managerB.IsPaired(ctx, peerA); !paired {
		t.Fatal("setup: B should be paired with A")
	}
	if paired, _ := managerA.IsPaired(ctx, peerB); paired {
		t.Fatal("setup: A should not be paired with B yet")
	}

	// Both admins ask again, as they would after "waiting" never turned into "completed".
	offerA, offerB = "", ""
	if status, err := managerA.Start(ctx, "tg:11", telegramAliasPeer("agent_b"), ""); err != nil || status != StatusWaiting || offerA == "" {
		t.Fatalf("managerA.Start() again = %q, %v, offer=%q", status, err, offerA)
	}
	if status, _, err := managerB.Handle(ctx, peerA, offerA); err != nil || status != StatusAlreadyPaired {
		t.Fatalf("managerB.Handle(A offer) = %q, %v, want already_paired", status, err)
	}
	if offerB != "" {
		t.Fatal("B answered an offer by itself; only an admin's request sends one")
	}
	if status, err := managerB.Start(ctx, "tg:22", telegramAliasPeer("agent_a"), ""); err != nil || status != StatusAlreadyPaired {
		t.Fatalf("managerB.Start() again = %q, %v, want already_paired", status, err)
	}
	if offerB == "" {
		t.Fatal("B's admin asked again and B sent no offer, so A can never complete the pair")
	}
	if status, _, err := managerA.Handle(ctx, peerB, offerB); err != nil || status != StatusCompleted {
		t.Fatalf("managerA.Handle(B offer) = %q, %v, want completed", status, err)
	}
	if paired, _ := managerA.IsPaired(ctx, peerB); !paired {
		t.Fatal("A is still not paired with B after both admins asked again")
	}
	if paired, _ := managerB.IsPaired(ctx, peerA); !paired {
		t.Fatal("B lost its pairing with A")
	}

	// Both sides paired: a request sends one offer, the other side answers nothing, nothing is kept.
	offerA, offerB = "", ""
	if status, err := managerA.Start(ctx, "tg:11", telegramAliasPeer("agent_b"), ""); err != nil || status != StatusAlreadyPaired || offerA == "" {
		t.Fatalf("managerA.Start() when paired = %q, %v, offer=%q", status, err, offerA)
	}
	if status, _, err := managerB.Handle(ctx, peerA, offerA); err != nil || status != StatusAlreadyPaired || offerB != "" {
		t.Fatalf("managerB.Handle() when paired = %q, %v, answered=%v", status, err, offerB != "")
	}
	managerA.mu.Lock()
	kept := len(managerA.local) + len(managerA.remote)
	managerA.mu.Unlock()
	if kept != 0 {
		t.Fatalf("a request to an already paired Agent left %d intents in memory", kept)
	}
}

// A request to an already paired Agent reports a failed offer send like any other request.
func TestInsight_AlreadyPairedStartReportsSendFailure(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	peerB := telegramPeer(2002, "agent_b", "Agent B")
	sendErr := errors.New("network down")
	manager, store, _ := newTestManager(t, telegramPeer(1001, "agent_a", "Agent A"), []string{"tg:11"}, func() time.Time { return now },
		func(context.Context, Peer, string) error { return sendErr })
	if _, err := contacts.NewService(store).PairAgent(ctx, peerB.Contact, now); err != nil {
		t.Fatalf("PairAgent() error = %v", err)
	}
	status, err := manager.Start(ctx, "tg:11", telegramAliasPeer("agent_b"), "")
	if !errors.Is(err, sendErr) || status != "" {
		t.Fatalf("Start() = %q, %v, want the send error", status, err)
	}
}
