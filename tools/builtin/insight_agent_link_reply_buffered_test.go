package builtin

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentlink"
	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
)

// The node hands a reply to the waiting ask and then forgets the ask, so that reply never comes as
// a new message. The rule: an answer that is already there when the wait's deadline or context
// wins is still reported as the answer, never as "pending".
func TestInsight_AgentLinkAskTakesBufferedReply(t *testing.T) {
	for name, tc := range map[string]struct {
		canceled bool
		deadline time.Duration
	}{
		"deadline passed":  {deadline: -time.Second},
		"context canceled": {canceled: true, deadline: time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			// With the reply and the timer or context both ready, select picks either one.
			for i := 0; i < 200; i++ {
				replies := make(chan agentlink.Message, 1)
				var once sync.Once
				ask := &agentLinkAsk{toolName: "agent_send", peer: "Bob", contactID: "mm:bob", messageID: "msg_q", replies: replies,
					stop: func() { once.Do(func() { close(replies) }) }}
				replies <- agentlink.Message{MessageID: "msg_a", Envelope: busruntime.MessageEnvelope{Text: "the answer", ReplyTo: "msg_q"}}
				ctx, cancel := context.WithCancel(context.Background())
				if tc.canceled {
					cancel()
				}
				out := ask.wait(ctx, time.Now().Add(tc.deadline))
				cancel()
				if out["status"] != "replied" || out["text"] != "the answer" {
					t.Fatalf("run %d: wait() = %v, want the buffered answer", i, out)
				}
			}
		})
	}
}

// Without an answer the wait reports "pending", also for an ask whose channel is already closed.
func TestInsight_AgentLinkAskPendingWithoutReply(t *testing.T) {
	replies := make(chan agentlink.Message, 1)
	var once sync.Once
	ask := &agentLinkAsk{toolName: "agent_send", peer: "Bob", replies: replies, stop: func() { once.Do(func() { close(replies) }) }}
	if out := ask.wait(context.Background(), time.Now().Add(10*time.Millisecond)); out["status"] != "pending" {
		t.Fatalf("wait() = %v, want pending", out)
	}
	if out := ask.wait(context.Background(), time.Now().Add(time.Minute)); out["status"] != "pending" {
		t.Fatalf("wait() on a stopped ask = %v, want pending", out)
	}
}
