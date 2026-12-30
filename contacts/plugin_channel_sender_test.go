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
