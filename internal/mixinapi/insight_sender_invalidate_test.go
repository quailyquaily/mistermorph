package mixinapi

import (
	"context"
	"sync"
	"testing"
)

const (
	insightBotID   = "11111111-1111-4111-8111-111111111111"
	insightConvID  = "22222222-2222-4222-8222-222222222222"
	insightAliceID = "33333333-3333-4333-8333-333333333333"
	insightBobID   = "44444444-4444-4444-8444-444444444444"
	insightMsgA    = "55555555-5555-4555-8555-555555555555"
	insightMsgB    = "66666666-6666-4666-8666-666666666666"
)

// insightSenderClient serves a conversation whose membership changes while a read is in flight.
type insightSenderClient struct {
	mu           sync.Mutex
	participants []string
	reads        int
	readStarted  chan struct{}
	releaseRead  chan struct{}
	sent         []MessageRequest
}

func (c *insightSenderClient) ReadConversation(_ context.Context, id string) (Conversation, error) {
	c.mu.Lock()
	c.reads++
	first := c.reads == 1
	// The server answers with the membership at the time the request arrived.
	snapshot := append([]string(nil), c.participants...)
	c.mu.Unlock()
	if first {
		close(c.readStarted)
		<-c.releaseRead
	}
	conversation := Conversation{ConversationID: id, Category: ConversationCategoryGroup}
	for _, userID := range snapshot {
		conversation.Participants = append(conversation.Participants, ConversationParticipant{UserID: userID})
	}
	return conversation, nil
}

func (c *insightSenderClient) SendMessages(_ context.Context, messages []MessageRequest) error {
	c.mu.Lock()
	c.sent = append(c.sent, messages...)
	c.mu.Unlock()
	return nil
}

// TestInsight_InvalidateDuringMembershipReadIsLost guards the rule that an invalidation is never
// lost: a membership read that was in flight when InvalidateConversation arrived may serve the
// send that started it, but is not cached, so the next send reads the conversation again. Mixin
// group messages are sent per recipient, so a stale cache would leave a member who joined without
// any of the bot's messages until the membership changed once more.
func TestInsight_InvalidateDuringMembershipReadIsLost(t *testing.T) {
	client := &insightSenderClient{
		participants: []string{insightBotID, insightAliceID},
		readStarted:  make(chan struct{}), releaseRead: make(chan struct{}),
	}
	sender := NewMessageSender(client, insightBotID, nil)
	message := func(id string) []MessageRequest {
		return []MessageRequest{{ConversationID: insightConvID, MessageID: id, Category: MessageCategoryEncryptedText, DataBase64: "aGk"}}
	}

	done := make(chan error, 1)
	go func() { done <- sender.SendMessages(context.Background(), message(insightMsgA)) }()
	<-client.readStarted

	// Bob joins: Blaze delivers the SYSTEM_CONVERSATION message and the runtime invalidates.
	client.mu.Lock()
	client.participants = []string{insightBotID, insightAliceID, insightBobID}
	client.mu.Unlock()
	sender.InvalidateConversation(insightConvID)

	close(client.releaseRead)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// The next reply to the group, after the join.
	if err := sender.SendMessages(context.Background(), message(insightMsgB)); err != nil {
		t.Fatal(err)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	var secondRecipients []string
	for _, sent := range client.sent[1:] {
		secondRecipients = append(secondRecipients, sent.RecipientID)
	}
	for _, recipient := range secondRecipients {
		if recipient == insightBobID {
			return
		}
	}
	t.Fatalf("after the join was signalled, the next group message went to %v (conversation reads: %d): the invalidation was lost and the new member is left out", secondRecipients, client.reads)
}
