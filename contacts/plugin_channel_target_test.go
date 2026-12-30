package contacts

import (
	"strings"
	"testing"
)

// A message for a saved contact is not sent to somebody else's chat: a chat_id that names a user
// must name the contact, and on a channel without group chats every chat_id must.
func TestResolvePluginChannelTargetKeepsToTheContact(t *testing.T) {
	defer RegisterPluginChannelWith("notes", []string{"notes:", "notes_user:"}, PluginChannelOptions{DirectOnly: true})()
	defer RegisterPluginChannel("rooms", []string{"rooms", "rooms_user"})()

	alice := Contact{ContactID: "bluesky_user:did.plc.a", Kind: KindHuman, Channel: "bluesky"}
	byName := Contact{ContactID: "notes_user:@Ada", Kind: KindHuman, Channel: "notes", PluginUserID: "u-7"}
	for _, tc := range []struct {
		name    string
		channel string
		contact Contact
		chatID  string
		want    string
		wantErr string
	}{
		{name: "no hint: the contact", channel: "bluesky", contact: alice, want: "bluesky_user:did.plc.a"},
		{name: "the contact's own chat", channel: "bluesky", contact: alice, chatID: "bluesky:did.plc.a", want: "bluesky:did.plc.a"},
		{name: "the contact's own user id", channel: "bluesky", contact: alice, chatID: "bluesky_user:did.plc.a", want: "bluesky_user:did.plc.a"},
		{name: "another user's chat", channel: "bluesky", contact: alice, chatID: "bluesky:did.plc.b", wantErr: `bluesky chat_id "bluesky:did.plc.b" is not this contact's (bluesky_user:did.plc.a)`},
		{name: "another user", channel: "bluesky", contact: alice, chatID: "bluesky_user:did.plc.b", wantErr: "is not this contact's"},
		{name: "a public target under a user's name", channel: "bluesky", contact: alice, chatID: "bluesky:timeline", wantErr: "is not this contact's"},
		{name: "a hint of another channel", channel: "bluesky", contact: alice, chatID: "x:did.plc.a", wantErr: "does not belong to channel bluesky"},
		{name: "an id-only contact goes where it says", channel: "bluesky", contact: Contact{ContactID: "bluesky:did.plc.b", Synthetic: true, Channel: "bluesky"}, chatID: "bluesky:did.plc.b", want: "bluesky:did.plc.b"},
		{name: "X is direct only too", channel: "x", contact: Contact{ContactID: "x_user:5", Channel: "x"}, chatID: "x:6", wantErr: "is not this contact's"},
		{name: "a registered direct-only channel", channel: "notes", contact: Contact{ContactID: "notes_user:u-1", Channel: "notes"}, chatID: "notes:u-2", wantErr: "is not this contact's"},
		{name: "a username contact by its user id", channel: "notes", contact: byName, chatID: "notes:u-7", want: "notes:u-7"},
		{name: "a username contact by its username", channel: "notes", contact: byName, chatID: "notes:ada", want: "notes:ada"},
		{name: "a username contact, another user", channel: "notes", contact: byName, chatID: "notes:u-8", wantErr: "is not this contact's"},
		{name: "a group of a channel with groups", channel: "rooms", contact: Contact{ContactID: "rooms_user:5", Channel: "rooms"}, chatID: "rooms:200", want: "rooms:200"},
		{name: "another user of a channel with groups", channel: "rooms", contact: Contact{ContactID: "rooms_user:5", Channel: "rooms"}, chatID: "rooms_user:6", wantErr: "is not this contact's"},
		{name: "a Discord channel", channel: "discord", contact: Contact{ContactID: "discord_user:5", Channel: "discord"}, chatID: "discord:200", want: "discord:200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolvePluginChannelTarget(tc.channel, tc.contact, tc.chatID, tc.contact.ContactID)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("target = %q, err = %v; want an error with %q", got, err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("target = %q, err = %v; want %q", got, err, tc.want)
			}
		})
	}
}
