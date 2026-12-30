package contacts

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestPluginChannelSenderContactIDs(t *testing.T) {
	defer RegisterPluginChannel("notes", []string{"notes:", "notes_user:"})()
	defer RegisterPluginChannel("plain", []string{"plain"})()
	for _, tc := range []struct {
		name   string
		sender InboundSender
		want   []string
	}{
		{"an ID alone", InboundSender{Channel: "notes", UserID: "42"}, []string{"notes_user:42", "notes:42"}},
		{"the ID comes before the username", InboundSender{Channel: "notes", UserID: "42", Username: "Ada"}, []string{"notes_user:42", "notes_user:@ada", "notes:42"}},
		{"a username written with @", InboundSender{Channel: "notes", UserID: "42", Username: " @Ada "}, []string{"notes_user:42", "notes_user:@ada", "notes:42"}},
		{"a channel with one protocol", InboundSender{Channel: "plain", UserID: "7", Username: "bo"}, []string{"plain:7", "plain:@bo"}},
		{"no ID", InboundSender{Channel: "notes", Username: "ada"}, nil},
		{"an unknown channel", InboundSender{Channel: "nowhere", UserID: "42", Username: "ada"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SenderContactIDs(tc.sender); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("SenderContactIDs = %v, want %v", got, tc.want)
			}
		})
	}
}

// A contact written beforehand under a username becomes the first sender with that username, and
// nobody else's after that.
func TestPluginChannelUsernameContact(t *testing.T) {
	defer RegisterPluginChannel("notes", []string{"notes:", "notes_user:"})()
	ctx := context.Background()
	store, _ := newTestStore(t)
	service := NewService(store)
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	lookup := func(t *testing.T, sender InboundSender) (Contact, bool) {
		t.Helper()
		contact, ok, err := service.LookupSender(ctx, sender)
		if err != nil {
			t.Fatal(err)
		}
		return contact, ok
	}

	// The owner writes their own contact by username, before the channel has seen them.
	if _, err := service.UpsertContact(ctx, Contact{ContactID: "notes_user:@ada", Kind: KindHuman, Channel: "notes", ContactNickname: "Ada (me)"}, now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.SetOwner(ctx, "notes_user:@ada", true); err != nil || !ok {
		t.Fatalf("SetOwner = %v, %v", ok, err)
	}
	ada := InboundSender{Channel: "notes", UserID: "42", Username: "Ada"}
	if got, ok := lookup(t, ada); !ok || got.ContactID != "notes_user:@ada" || !got.Owner {
		t.Fatalf("before the first message, lookup = %+v, %v", got, ok)
	}

	// The first message gives the contact the sender's ID and leaves what was written: the channel
	// calls the sender a bot named "ada_on_notes", and the contact stays the owner's.
	observed, err := service.ObservePluginChannelSender(ctx, ada, KindAgent, "ada_on_notes", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if observed.ContactID != "notes_user:@ada" || observed.PluginUserID != "42" || observed.Kind != KindHuman || observed.ContactNickname != "Ada (me)" || !observed.Owner {
		t.Fatalf("observed = %+v", observed)
	}
	if observed.LastInteractionAt == nil || !observed.LastInteractionAt.Equal(now.Add(time.Minute)) {
		t.Errorf("last interaction = %v", observed.LastInteractionAt)
	}
	if _, ok, _ := store.GetContact(ctx, "notes_user:42"); ok {
		t.Error("a second contact was made for the sender's ID")
	}
	if again, err := service.ObservePluginChannelSender(ctx, ada, KindHuman, "Ada", now.Add(2*time.Minute)); err != nil || again.ContactID != "notes_user:@ada" || again.ContactNickname != "Ada (me)" || !again.Owner {
		t.Fatalf("observed again = %+v, %v", again, err)
	}
	if got, ok := lookup(t, ada); !ok || got.ContactID != "notes_user:@ada" || !got.Owner {
		t.Fatalf("after the first message, lookup = %+v, %v", got, ok)
	}
	// The same person under a new username is still found: by the ID the contact has now.
	if found, err := store.FindContactsByHandle(ctx, "plugin_user_id", "42"); err != nil || len(found) != 1 || found[0].ContactID != "notes_user:@ada" {
		t.Fatalf("by plugin_user_id = %+v, %v", found, err)
	}

	// The username changes hands. Its new holder is not the owner's contact: not when looked up,
	// and not when recorded.
	taker := InboundSender{Channel: "notes", UserID: "99", Username: "@ADA"}
	if got, ok := lookup(t, taker); ok {
		t.Fatalf("the username's new holder was found as %+v", got)
	}
	taken, err := service.ObservePluginChannelSender(ctx, taker, KindHuman, "Not Ada", now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if taken.ContactID != "notes_user:99" || taken.Owner || taken.Kind != KindHuman || taken.ContactNickname != "Not Ada" || taken.PluginUserID != "" {
		t.Fatalf("the new holder was recorded as %+v", taken)
	}
	if got, ok := lookup(t, taker); !ok || got.ContactID != "notes_user:99" || got.Owner {
		t.Fatalf("the new holder's lookup = %+v, %v", got, ok)
	}
	if kept, _, _ := store.GetContact(ctx, "notes_user:@ada"); kept.PluginUserID != "42" || !kept.Owner || kept.ContactNickname != "Ada (me)" {
		t.Fatalf("the owner's contact = %+v", kept)
	}
}

// A sender already recorded by ID stays that contact: a username contact written later, or one
// that somebody else's ID would fit, does not take over.
func TestPluginChannelSenderIDWinsOverUsername(t *testing.T) {
	defer RegisterPluginChannel("notes", []string{"notes:", "notes_user:"})()
	ctx := context.Background()
	store, _ := newTestStore(t)
	service := NewService(store)
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

	bo := InboundSender{Channel: "notes", UserID: "7", Username: "bo"}
	first, err := service.ObservePluginChannelSender(ctx, bo, KindAgent, "", now)
	if err != nil || first.ContactID != "notes_user:7" || first.Kind != KindAgent || first.ContactNickname != "7" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	if _, err := service.UpsertContact(ctx, Contact{ContactID: "notes_user:@bo", Kind: KindHuman, Channel: "notes", ContactNickname: "Written later"}, now); err != nil {
		t.Fatal(err)
	}
	second, err := service.ObservePluginChannelSender(ctx, bo, KindAgent, "Bo", now.Add(time.Minute))
	if err != nil || second.ContactID != "notes_user:7" || second.ContactNickname != "Bo" {
		t.Fatalf("second = %+v, %v", second, err)
	}
	if got, ok, err := service.LookupSender(ctx, bo); err != nil || !ok || got.ContactID != "notes_user:7" {
		t.Fatalf("lookup = %+v, %v, %v", got, ok, err)
	}
	if written, _, _ := store.GetContact(ctx, "notes_user:@bo"); written.PluginUserID != "" || written.ContactNickname != "Written later" {
		t.Fatalf("the username contact = %+v", written)
	}
	if _, err := service.ObservePluginChannelSender(ctx, InboundSender{Channel: "nowhere", UserID: "7"}, KindHuman, "", now); err == nil {
		t.Error("a sender of a channel that is no plugin channel was recorded")
	}
}

// A Telegram sender's contact holds what the Go runtime recorded: the username "tg:@<name>" is
// found by, the private chat a message to them goes to, and the groups they were met in. The
// contacts of other plugin channels do not get them.
func TestPluginChannelSenderRecordsTelegramChats(t *testing.T) {
	defer RegisterPluginChannel(ChannelTelegram, []string{"tg:"})()
	defer RegisterPluginChannel("notes", []string{"notes:", "notes_user:"})()
	ctx := context.Background()
	store, _ := newTestStore(t)
	service := NewService(store)
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

	ann := InboundSender{Channel: ChannelTelegram, UserID: "5", Username: "Ann", ChatID: "5", ChatType: "dm"}
	first, err := service.ObservePluginChannelSender(ctx, ann, KindHuman, "Ann Lee", now)
	if err != nil || first.ContactID != "tg:5" || first.TGUsername != "Ann" || first.TGUserID != 5 || first.TGPrivateChatID != 5 || len(first.TGGroupChatIDs) != 0 {
		t.Fatalf("after a private message: %+v, %v", first, err)
	}
	// contacts_send to tg:@ann finds her by that username, whatever its case.
	if found, ok, err := service.resolveSendContact(ctx, "tg:@ann"); err != nil || !ok || found.ContactID != "tg:5" {
		t.Fatalf("resolveSendContact(tg:@ann) = %+v, %v, %v", found, ok, err)
	}

	// Groups add up, a forum topic counts as its group, and the private chat stays.
	for i, chat := range []string{"-100123", "-100123/77", "-100456/3"} {
		ann.ChatID, ann.ChatType = chat, "group"
		if _, err := service.ObservePluginChannelSender(ctx, ann, KindHuman, "Ann Lee", now.Add(time.Duration(i+1)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	got, _, _ := store.GetContact(ctx, "tg:5")
	if got.TGPrivateChatID != 5 || !reflect.DeepEqual(got.TGGroupChatIDs, []int64{-100456, -100123}) && !reflect.DeepEqual(got.TGGroupChatIDs, []int64{-100123, -100456}) {
		t.Fatalf("after group messages: %+v", got)
	}

	// Someone met in a group only: the group is recorded (a user's private chat has the user's id,
	// which the contact's own id gives), and a later private message adds the username.
	bob := InboundSender{Channel: ChannelTelegram, UserID: "6", ChatID: "-100123/77", ChatType: "group"}
	met, err := service.ObservePluginChannelSender(ctx, bob, KindHuman, "Bob", now)
	if err != nil || met.TGUsername != "" || met.TGUserID != 6 || !reflect.DeepEqual(met.TGGroupChatIDs, []int64{-100123}) {
		t.Fatalf("met in a group: %+v, %v", met, err)
	}
	bob.Username, bob.ChatID, bob.ChatType = "bob", "6", "dm"
	met, err = service.ObservePluginChannelSender(ctx, bob, KindHuman, "Bob", now.Add(time.Minute))
	if err != nil || met.TGUsername != "bob" || met.TGPrivateChatID != 6 || !reflect.DeepEqual(met.TGGroupChatIDs, []int64{-100123}) {
		t.Fatalf("after his private message: %+v, %v", met, err)
	}

	// A contact written as tg:@cy before Cy wrote is his, and gets the same.
	if _, err := service.UpsertContact(ctx, Contact{ContactID: "tg:@cy", Kind: KindHuman, Channel: ChannelTelegram, ContactNickname: "Cy (written)"}, now); err != nil {
		t.Fatal(err)
	}
	cy, err := service.ObservePluginChannelSender(ctx, InboundSender{Channel: ChannelTelegram, UserID: "8", Username: "cy", ChatID: "8", ChatType: "dm"}, KindHuman, "Cy", now)
	if err != nil || cy.ContactID != "tg:@cy" || cy.ContactNickname != "Cy (written)" || cy.TGUserID != 8 || cy.TGPrivateChatID != 8 || cy.TGUsername != "cy" {
		t.Fatalf("the written contact: %+v, %v", cy, err)
	}

	other, err := service.ObservePluginChannelSender(ctx, InboundSender{Channel: "notes", UserID: "42", Username: "ada", ChatID: "42", ChatType: "dm"}, KindHuman, "Ada", now)
	if err != nil || other.TGUsername != "" || other.TGUserID != 0 || other.TGPrivateChatID != 0 || len(other.TGGroupChatIDs) != 0 {
		t.Fatalf("a sender of another channel: %+v, %v", other, err)
	}
}

func TestSlackPluginSenderPreservesLegacyContactIdentity(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)
	service := NewService(store)
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

	// Pre-existing Go-runtime Slack owner contact keyed as slack:<team>:<user>.
	if _, err := service.UpsertContact(ctx, Contact{
		ContactID:        "slack:T1:U42",
		Kind:             KindHuman,
		Channel:          ChannelSlack,
		ContactNickname:  "Owner Alice",
		SlackTeamID:      "T1",
		SlackUserID:      "U42",
		SlackDMChannelID: "D42",
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.SetOwner(ctx, "slack:T1:U42", true); err != nil || !ok {
		t.Fatalf("SetOwner = %v, %v", ok, err)
	}

	sender := InboundSender{Channel: ChannelSlack, TeamID: "T1", UserID: "U42", Username: "alice"}
	if ids := SenderContactIDs(sender); !reflect.DeepEqual(ids, []string{"slack:T1:U42"}) {
		t.Fatalf("SenderContactIDs = %v, want [slack:T1:U42]", ids)
	}
	found, ok, err := service.LookupSender(ctx, sender)
	if err != nil || !ok || found.ContactID != "slack:T1:U42" || !found.Owner {
		t.Fatalf("LookupSender = %+v, %v, %v; want owner slack:T1:U42", found, ok, err)
	}
	observed, err := service.ObservePluginChannelSender(ctx, sender, KindHuman, "Alice Updated", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("ObservePluginChannelSender: %v", err)
	}
	if observed.ContactID != "slack:T1:U42" || !observed.Owner || observed.SlackTeamID != "T1" || observed.SlackUserID != "U42" || observed.SlackDMChannelID != "D42" {
		t.Fatalf("observed existing owner = %+v", observed)
	}

	// New Slack sender observed via plugin creates canonical slack:<team>:<user> with SlackTeamID/SlackUserID.
	newSender := InboundSender{Channel: ChannelSlack, TeamID: "T1", UserID: "U99", Username: "bob"}
	created, err := service.ObservePluginChannelSender(ctx, newSender, KindHuman, "Bob", now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("ObservePluginChannelSender(new): %v", err)
	}
	if created.ContactID != "slack:T1:U99" || created.SlackTeamID != "T1" || created.SlackUserID != "U99" {
		t.Fatalf("created Slack contact = %+v", created)
	}
}

// A LINE sender's contact holds what a later send needs: the user's ID, and every chat (their
// own, a group, a room) they were met in. A contact the Go runtime wrote keeps what it had.
func TestPluginChannelSenderRecordsLineUserAndChats(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)
	service := NewService(store)
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

	if _, err := service.UpsertContact(ctx, Contact{
		ContactID: "line_user:U100", Kind: KindHuman, Channel: ChannelLine, ContactNickname: "Ada", LineUserID: "U100", LineChatIDs: []string{"Cold"},
	}, now); err != nil {
		t.Fatal(err)
	}
	for i, sender := range []InboundSender{
		{Channel: "line", UserID: "U100", ChatID: "U100", ChatType: "dm"},
		{Channel: "line", UserID: "U100", ChatID: "line:Cteam", ChatType: "group"},
		{Channel: "line", UserID: "U100", ChatID: "Rroom", ChatType: "group"},
		{Channel: "line", UserID: "U100", ChatID: "Cteam", ChatType: "group"},
	} {
		if _, err := service.ObservePluginChannelSender(ctx, sender, KindHuman, "Ada", now.Add(time.Duration(i+1)*time.Minute)); err != nil {
			t.Fatalf("observe %+v: %v", sender, err)
		}
	}
	got, ok, err := store.GetContact(ctx, "line_user:U100")
	if err != nil || !ok || got.LineUserID != "U100" || got.Channel != ChannelLine {
		t.Fatalf("contact = %+v, %v, %v", got, ok, err)
	}
	want := map[string]bool{"Cold": true, "U100": true, "Cteam": true, "Rroom": true}
	if len(got.LineChatIDs) != len(want) {
		t.Fatalf("line_chat_ids = %v, want %v", got.LineChatIDs, want)
	}
	for _, id := range got.LineChatIDs {
		if !want[id] {
			t.Fatalf("line_chat_ids = %v, want %v", got.LineChatIDs, want)
		}
	}

	// A sender of another channel gets none of it.
	defer RegisterPluginChannel("notes", []string{"notes:", "notes_user:"})()
	other, err := service.ObservePluginChannelSender(ctx, InboundSender{Channel: "notes", UserID: "U100", ChatID: "Cteam"}, KindHuman, "Ada", now)
	if err != nil || other.LineUserID != "" || len(other.LineChatIDs) != 0 {
		t.Fatalf("a notes sender = %+v, %v", other, err)
	}
}
