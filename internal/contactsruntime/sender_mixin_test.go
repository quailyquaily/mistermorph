package contactsruntime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/mixinapi"
)

const (
	mixinTestBot     = "773e5e77-4107-45c2-b648-8fc722ed77f5"
	mixinTestSession = "a34c07a9-755d-4b54-94c5-e45e9a2dd43e"
	mixinTestUser    = "0fd3794c-a497-4c5b-8845-c82c9d7814d1"
	mixinTestGroup   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
)

func mixinTextDecision(contactID, text, key string) contacts.ShareDecision {
	envelope, _ := json.Marshal(map[string]any{"message_id": "m-mixin", "text": text, "sent_at": "2026-10-01T10:00:00Z", "session_id": uuid.Must(uuid.NewV7()).String()})
	return contacts.ShareDecision{ContactID: contactID, ContentType: "application/json", PayloadBase64: base64.RawURLEncoding.EncodeToString(envelope), IdempotencyKey: key}
}

// While the Mixin channel runs in this process it sends: a person is named as a user, whose
// conversation the channel opens, a chat as a conversation, and a Mixin ID as it was written.
func TestSendToMixinGoesThroughTheRunningChannel(t *testing.T) {
	sender, err := NewRoutingSender(context.Background(), SenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	ctx := context.Background()
	person := contacts.Contact{ContactID: "mixin:" + mixinTestUser, Channel: contacts.ChannelMixin, MixinUserID: mixinTestUser, MixinChatIDs: []string{mixinTestGroup}}

	// Without a running channel and without a keystore nothing can send.
	if _, _, err := sender.Send(ctx, person, mixinTextDecision(person.ContactID, "hello", "manual:mixin:0")); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("Send with no Mixin channel and no keystore = %v", err)
	}

	live := &liveRecorder{}
	defer livesend.Register(contacts.ChannelMixin, live)()
	if accepted, _, err := sender.Send(ctx, person, mixinTextDecision(person.ContactID, "hello", "manual:mixin:1")); err != nil || !accepted {
		t.Fatalf("live Send() = %v, %v", accepted, err)
	}
	inGroup := mixinTextDecision(person.ContactID, "hello group", "manual:mixin:2")
	inGroup.ChatID = "mixin:" + mixinTestGroup
	if accepted, _, err := sender.Send(ctx, person, inGroup); err != nil || !accepted {
		t.Fatalf("live Send() to a chat = %v, %v", accepted, err)
	}
	file := writeShareFile(t, "mixin-bytes")
	if accepted, _, err := sender.Send(ctx, person, fileDecision(person.ContactID, file, "caption")); err != nil || !accepted {
		t.Fatalf("live file Send() = %v, %v", accepted, err)
	}
	byNumber := contacts.Contact{ContactID: "mixin:@7000203", Channel: contacts.ChannelMixin, MixinIdentityNumber: "7000203", Synthetic: true}
	if accepted, _, err := sender.Send(ctx, byNumber, mixinTextDecision(byNumber.ContactID, "by number", "manual:mixin:3")); err != nil || !accepted {
		t.Fatalf("live Send() to a Mixin ID = %v, %v", accepted, err)
	}
	want := []string{
		"mixin:user:" + mixinTestUser + "|hello",
		"mixin:conversation:" + mixinTestGroup + "|hello group",
		"mixin:user:" + mixinTestUser + "|file:" + file.Path + "|weekly-report.pdf|caption",
		"mixin:@7000203|by number",
	}
	if strings.Join(live.sent, "\n") != strings.Join(want, "\n") {
		t.Fatalf("live.sent = %#v, want %#v", live.sent, want)
	}
}

// Without a running channel the Mixin API is called from here, with the plugin's keystore and
// API address before the keystore file of the Go runtime.
func TestSendToMixinOfflineUsesThePluginKeystore(t *testing.T) {
	device, err := mixinapi.ParseCredentials(mixinTestUser, "b1000000-0000-4000-8000-000000000001", strings.Repeat("b1", 32))
	if err != nil {
		t.Fatal(err)
	}
	devicePublic, _ := device.SessionPublicKey()
	conversationID, _ := mixinapi.UniqueConversationID(mixinTestBot, mixinTestUser)
	var mu sync.Mutex
	var paths, texts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		data := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": v}) }
		conversation := map[string]any{"conversation_id": conversationID, "category": "CONTACT", "participants": []map[string]any{{"user_id": mixinTestBot}, {"user_id": mixinTestUser}}}
		switch {
		case !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "):
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/conversations" || strings.HasPrefix(r.URL.Path, "/conversations/"):
			data(conversation)
		case r.URL.Path == "/sessions/fetch":
			data([]mixinapi.Session{{UserID: mixinTestUser, SessionID: device.SessionID, PublicKey: devicePublic}})
		case r.URL.Path == "/encrypted_messages":
			var messages []mixinapi.MessageRequest
			_ = json.Unmarshal(body, &messages)
			responses := []mixinapi.EncryptedMessageResponse{}
			for _, message := range messages {
				if opened, err := device.DecryptMessageData(message.DataBase64); err == nil {
					raw, _ := base64.RawURLEncoding.DecodeString(opened)
					texts = append(texts, string(raw))
				}
				responses = append(responses, mixinapi.EncryptedMessageResponse{MessageID: message.MessageID, RecipientID: message.RecipientID, State: "SUCCESS"})
			}
			data(responses)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	asked := 0
	sender, err := NewRoutingSender(context.Background(), SenderOptions{
		MixinKeystoreFile: "/missing/mixin-keystore.json",
		MixinCredentials: func() (string, string) {
			asked++
			return `{"app_id":"` + mixinTestBot + `","session_id":"` + mixinTestSession + `","session_private_key":"` + strings.Repeat("42", 32) + `"}`, srv.URL
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	if asked != 0 {
		t.Fatal("the keystore was read before a Mixin message was sent")
	}
	person := contacts.Contact{ContactID: "mixin:" + mixinTestUser, Channel: contacts.ChannelMixin, MixinUserID: mixinTestUser}
	if accepted, _, err := sender.Send(context.Background(), person, mixinTextDecision(person.ContactID, "offline hello", "manual:mixin:offline:1")); err != nil || !accepted {
		t.Fatalf("offline Send() = %v, %v", accepted, err)
	}
	mu.Lock()
	gotPaths, gotTexts := strings.Join(paths, ", "), strings.Join(texts, "|")
	mu.Unlock()
	if gotTexts != "offline hello" || !strings.Contains(gotPaths, "POST /conversations") || !strings.Contains(gotPaths, "POST /encrypted_messages") {
		t.Fatalf("texts = %q, requests = %s", gotTexts, gotPaths)
	}
	// A person known by Mixin ID alone needs the running channel, which can look them up.
	byNumber := contacts.Contact{ContactID: "mixin:@7000203", Channel: contacts.ChannelMixin, MixinIdentityNumber: "7000203", Synthetic: true}
	if _, _, err := sender.Send(context.Background(), byNumber, mixinTextDecision(byNumber.ContactID, "by number", "manual:mixin:offline:2")); err == nil || !strings.Contains(err.Error(), "needs the Mixin channel running") {
		t.Fatalf("offline Send() to a Mixin ID = %v", err)
	}
	if asked != 1 {
		t.Fatalf("the keystore was read %d times", asked)
	}
}
