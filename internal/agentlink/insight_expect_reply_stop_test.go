package agentlink

import (
	"testing"

	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
)

// stop closes the reply channel, once. A reply the node took just before stop stays readable from
// the closed channel, and a reply after stop is not taken, so it goes to the handler.
func TestInsight_ExpectReplyStopClosesChannelAndKeepsBufferedReply(t *testing.T) {
	n := newTestNode(t, "Alice")
	replies, stop := n.ExpectReply("msg_q", "peer_b", Origin{})
	reply := Message{From: "peer_b", MessageID: "msg_a", Envelope: busruntime.MessageEnvelope{Text: "answer", ReplyTo: "msg_q"}}
	n.mu.Lock()
	taken := n.takeReplyLocked(reply)
	n.mu.Unlock()
	if !taken {
		t.Fatal("the reply was not handed to the waiter")
	}
	stop()
	stop()
	if got, ok := <-replies; !ok || got.MessageID != "msg_a" {
		t.Fatalf("after stop the buffered reply = %+v, %v", got, ok)
	}
	if _, ok := <-replies; ok {
		t.Fatal("the reply channel is still open after stop")
	}
	n.mu.Lock()
	taken = n.takeReplyLocked(reply)
	n.mu.Unlock()
	if taken {
		t.Fatal("a reply after stop was taken for the waiter; it belongs to the handler")
	}
}
