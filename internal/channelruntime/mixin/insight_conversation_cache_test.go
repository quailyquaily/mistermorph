package mixin

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/mixinapi"
)

// insightFlakyConversationAPI fails the first ReadConversation, as a passing network fault does.
type insightFlakyConversationAPI struct {
	*fakeMixinAPI
	failures int
}

func (a *insightFlakyConversationAPI) ReadConversation(ctx context.Context, id string) (mixinapi.Conversation, error) {
	if a.failures > 0 {
		a.failures--
		a.readConversationCalls++
		return mixinapi.Conversation{}, errors.New("temporary conversation failure")
	}
	return a.fakeMixinAPI.ReadConversation(ctx, id)
}

// TestInsight_ConversationFetchFailureIsCachedForever guards the rule that only a conversation
// the API returned is cached. When ReadConversation fails, the message is handled with a guessed
// placeholder (no name, category guessed) and the next message reads the conversation again, as
// user() does for profiles (TestMixinIngressRetriesUserProfileAfterTransientFailure).
func TestInsight_ConversationFetchFailureIsCachedForever(t *testing.T) {
	base := &fakeMixinAPI{
		users: map[string]mixinapi.User{testBotID: {UserID: testBotID}, testUserID: {UserID: testUserID, FullName: "Alice"}},
		conversations: map[string]mixinapi.Conversation{testConversationID: {
			ConversationID: testConversationID, Category: mixinapi.ConversationCategoryGroup, Name: "Release Team",
		}},
	}
	api := &insightFlakyConversationAPI{fakeMixinAPI: base, failures: 1}
	ingress := newMixinIngress(api, base.users[testBotID], "", nil)
	message := mixinapi.MessageView{
		ConversationID: testConversationID, UserID: testUserID,
		MessageID: "55555555-5555-5555-5555-555555555555", Category: mixinapi.MessageCategoryEncryptedText,
		DataBase64: base64.RawURLEncoding.EncodeToString([]byte("hello")),
	}
	first, publish, err := ingress.Normalize(context.Background(), message)
	if err != nil || !publish || first.ConversationName != "" {
		t.Fatalf("first Normalize() = %#v, %v, %v; want a message without a conversation name", first, publish, err)
	}

	message.MessageID = "66666666-6666-6666-6666-666666666666"
	second, publish, err := ingress.Normalize(context.Background(), message)
	if err != nil || !publish {
		t.Fatalf("second Normalize() = %#v, %v, %v", second, publish, err)
	}
	if second.ConversationName != "Release Team" {
		t.Fatalf("after one failed fetch the conversation was not read again (reads = %d): name = %q, want %q",
			base.readConversationCalls, second.ConversationName, "Release Team")
	}
}

// insightBlockingConversationAPI holds the first ReadConversation until released and answers it
// with the conversation as it was when the request arrived.
type insightBlockingConversationAPI struct {
	*fakeMixinAPI
	started chan struct{}
	release chan struct{}
	first   bool
}

func (a *insightBlockingConversationAPI) ReadConversation(ctx context.Context, id string) (mixinapi.Conversation, error) {
	conversation, err := a.fakeMixinAPI.ReadConversation(ctx, id)
	if !a.first {
		a.first = true
		close(a.started)
		<-a.release
	}
	return conversation, err
}

// TestMixinIngressConversationInvalidatedDuringRead: a SYSTEM_CONVERSATION event that arrives
// while the conversation is being read is not lost; the read's answer is not cached and the next
// message reads the conversation again.
func TestMixinIngressConversationInvalidatedDuringRead(t *testing.T) {
	base := &fakeMixinAPI{
		users: map[string]mixinapi.User{testBotID: {UserID: testBotID}, testUserID: {UserID: testUserID, FullName: "Alice"}},
		conversations: map[string]mixinapi.Conversation{testConversationID: {
			ConversationID: testConversationID, Category: mixinapi.ConversationCategoryGroup, Name: "Old Name",
		}},
	}
	api := &insightBlockingConversationAPI{fakeMixinAPI: base, started: make(chan struct{}), release: make(chan struct{})}
	ingress := newMixinIngress(api, base.users[testBotID], "", nil)
	message := mixinapi.MessageView{
		ConversationID: testConversationID, UserID: testUserID,
		MessageID: "55555555-5555-5555-5555-555555555555", Category: mixinapi.MessageCategoryEncryptedText,
		DataBase64: base64.RawURLEncoding.EncodeToString([]byte("hello")),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = ingress.Normalize(context.Background(), message)
	}()
	<-api.started
	// The group is renamed: the system event arrives on another Blaze shard worker.
	if _, publish, err := ingress.Normalize(context.Background(), mixinapi.MessageView{
		ConversationID: testConversationID, UserID: testUserID,
		MessageID: "77777777-7777-7777-7777-777777777777", Category: mixinapi.MessageCategorySystem,
	}); err != nil || publish {
		t.Fatalf("system message Normalize() = %v, %v", publish, err)
	}
	close(api.release)
	<-done
	base.conversations[testConversationID] = mixinapi.Conversation{
		ConversationID: testConversationID, Category: mixinapi.ConversationCategoryGroup, Name: "New Name",
	}

	message.MessageID = "66666666-6666-6666-6666-666666666666"
	next, publish, err := ingress.Normalize(context.Background(), message)
	if err != nil || !publish || next.ConversationName != "New Name" {
		t.Fatalf("Normalize() after the event = %#v, %v, %v; want the conversation read again", next, publish, err)
	}
}
