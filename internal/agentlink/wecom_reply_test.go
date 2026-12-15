package agentlink

import (
	"context"
	"testing"

	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
)

func TestWeComReservedReplyWithoutConsumer(t *testing.T) {
	n := newTestNode(t, "receiver")
	const from = "inst_1234567890abcdef1234567890abcdef"
	const ask = "wecom_ask_fixture"
	replies, stop := n.ExpectReply(ask, from, Origin{})
	defer stop()
	conn := &nodeConn{ctx: context.Background(), out: make(chan Frame, 1)}
	msg := Message{
		MessageID: "fixture-reply", From: from, To: n.id, Hop: 1,
		Envelope: busruntime.MessageEnvelope{Text: "answer", ReplyTo: ask},
	}
	for range 2 {
		n.handleDeliver(conn, Frame{Message: &msg})
		select {
		case receipt := <-conn.out:
			if receipt.Status != StatusUnreachable {
				t.Fatalf("reserved reply returned %s", receipt.Status)
			}
		default:
			t.Fatal("missing retryable receipt")
		}
	}
	n.mu.Lock()
	_, seen := n.seen[msg.MessageID]
	n.mu.Unlock()
	if seen {
		t.Fatal("reserved reply marked seen without a consumer")
	}
	select {
	case <-replies:
		t.Fatal("reserved reply reached generic waiter")
	default:
	}
}
