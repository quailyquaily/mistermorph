package contacts

import (
	"strings"
	"testing"
)

func TestResolveDecisionChannel_LineChatHint(t *testing.T) {
	channel, err := ResolveDecisionChannel(Contact{
		ContactID: "tg:@alice",
		Channel:   ChannelTelegram,
	}, ShareDecision{
		ChatID: "line:Cgroup001",
	})
	if err != nil {
		t.Fatalf("ResolveDecisionChannel() error = %v", err)
	}
	if channel != ChannelLine {
		t.Fatalf("channel mismatch: got %q want %q", channel, ChannelLine)
	}
}

func TestResolveDecisionChannel_LineTargetFallback(t *testing.T) {
	channel, err := ResolveDecisionChannel(Contact{
		ContactID:   "line_user:U100",
		Channel:     ChannelLine,
		LineUserID:  "U100",
		LineChatIDs: []string{"Cgroup001"},
	}, ShareDecision{})
	if err != nil {
		t.Fatalf("ResolveDecisionChannel() error = %v", err)
	}
	if channel != ChannelLine {
		t.Fatalf("channel mismatch: got %q want %q", channel, ChannelLine)
	}
}

func TestResolveDecisionChannel_LineUserContactIDFallback(t *testing.T) {
	channel, err := ResolveDecisionChannel(Contact{
		ContactID: "line_user:U101",
	}, ShareDecision{})
	if err != nil {
		t.Fatalf("ResolveDecisionChannel() error = %v", err)
	}
	if channel != ChannelLine {
		t.Fatalf("channel mismatch: got %q want %q", channel, ChannelLine)
	}
}

func TestResolveDecisionChannel_LarkChatHint(t *testing.T) {
	channel, err := ResolveDecisionChannel(Contact{
		ContactID: "tg:@alice",
		Channel:   ChannelTelegram,
	}, ShareDecision{
		ChatID: "lark:oc_group001",
	})
	if err != nil {
		t.Fatalf("ResolveDecisionChannel() error = %v", err)
	}
	if channel != ChannelLark {
		t.Fatalf("channel mismatch: got %q want %q", channel, ChannelLark)
	}
}

func TestResolveDecisionChannel_LarkTargetFallback(t *testing.T) {
	channel, err := ResolveDecisionChannel(Contact{
		ContactID:  "lark_user:ou_123",
		Channel:    ChannelLark,
		LarkOpenID: "ou_123",
		LarkChatIDs: []string{
			"oc_group001",
		},
	}, ShareDecision{})
	if err != nil {
		t.Fatalf("ResolveDecisionChannel() error = %v", err)
	}
	if channel != ChannelLark {
		t.Fatalf("channel mismatch: got %q want %q", channel, ChannelLark)
	}
}

func TestResolveDecisionChannel_MixinTargets(t *testing.T) {
	const userID = "773e5e77-4107-45c2-b648-8fc722ed77f5"
	const chatID = "8f7059b9-b1b2-4ed8-a99f-4ac2f07a9a34"
	contact := Contact{
		ContactID: userID, Channel: ChannelMixin, MixinUserID: userID,
		MixinChatIDs: []string{chatID},
	}
	if channel, err := ResolveDecisionChannel(contact, ShareDecision{}); err != nil || channel != ChannelMixin {
		t.Fatalf("default route = %q, %v", channel, err)
	}
	if channel, err := ResolveDecisionChannel(contact, ShareDecision{ChatID: "mixin:" + chatID}); err != nil || channel != ChannelMixin {
		t.Fatalf("chat route = %q, %v", channel, err)
	}
}

func TestResolveDecisionChannel_InvalidProtocolHint(t *testing.T) {
	_, err := ResolveDecisionChannel(Contact{
		ContactID: "contact:test",
		Channel:   ChannelTelegram,
	}, ShareDecision{
		ChatID: "mixin:abc",
	})
	if err == nil {
		t.Fatalf("ResolveDecisionChannel() expected error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "invalid chat_id") {
		t.Fatalf("ResolveDecisionChannel() error mismatch: got %q", err.Error())
	}
}

func TestResolveDecisionChannel_MissingProtocolHint(t *testing.T) {
	_, err := ResolveDecisionChannel(Contact{
		ContactID: "contact:test",
		Channel:   ChannelTelegram,
	}, ShareDecision{
		ChatID: "-1001981343441",
	})
	if err == nil {
		t.Fatalf("ResolveDecisionChannel() expected error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "invalid chat_id") {
		t.Fatalf("ResolveDecisionChannel() error mismatch: got %q", err.Error())
	}
}

func TestResolveDecisionChannel_ExplicitContactReferenceIsStrict(t *testing.T) {
	contact := Contact{
		ContactID:        "contact:smith",
		Channel:          ChannelSlack,
		TGUsername:       "smith_bot",
		SlackTeamID:      "T111",
		SlackUserID:      "U222",
		SlackDMChannelID: "D333",
	}

	channel, err := ResolveDecisionChannel(contact, ShareDecision{ContactID: "tg:@smith_bot"})
	if err != nil {
		t.Fatalf("ResolveDecisionChannel() error = %v", err)
	}
	if channel != ChannelTelegram {
		t.Fatalf("channel = %q, want %q", channel, ChannelTelegram)
	}

	contact.TGUsername = ""
	if _, err := ResolveDecisionChannel(contact, ShareDecision{ContactID: "tg:@smith_bot"}); err == nil {
		t.Fatal("ResolveDecisionChannel() expected unavailable explicit channel error")
	}
}

func TestResolveDecisionChannel_ContactReferenceUsesDefaultRouting(t *testing.T) {
	channel, err := ResolveDecisionChannel(Contact{
		ContactID:        "contact:smith",
		Channel:          ChannelSlack,
		TGUsername:       "smith_bot",
		SlackTeamID:      "T111",
		SlackUserID:      "U222",
		SlackDMChannelID: "D333",
	}, ShareDecision{ContactID: "contact:smith"})
	if err != nil {
		t.Fatalf("ResolveDecisionChannel() error = %v", err)
	}
	if channel != ChannelSlack {
		t.Fatalf("channel = %q, want %q", channel, ChannelSlack)
	}
}

func TestSyntheticMixinReferenceIsChatTarget(t *testing.T) {
	const chatID = "773e5e77-4107-45c2-b648-8fc722ed77f5"
	contact, ok, err := syntheticChatContact("mixin:" + chatID)
	if err != nil || !ok {
		t.Fatalf("syntheticChatContact() = %#v, %v, %v", contact, ok, err)
	}
	if contact.MixinUserID != "" || len(contact.MixinChatIDs) != 1 || contact.MixinChatIDs[0] != chatID {
		t.Fatalf("synthetic Mixin contact = %#v", contact)
	}
}

// A person named by the number on their Mixin profile is a Mixin target: the running channel
// looks them up.
func TestSyntheticMixinIdentityReference(t *testing.T) {
	contact, ok, err := syntheticChatContact("mixin:@7000203")
	if err != nil || !ok {
		t.Fatalf("syntheticChatContact() = %#v, %v, %v", contact, ok, err)
	}
	if !contact.Synthetic || contact.Channel != ChannelMixin || contact.MixinIdentityNumber != "7000203" || len(contact.MixinChatIDs) != 0 {
		t.Fatalf("synthetic Mixin contact = %#v", contact)
	}
	if channel, err := ResolveDecisionChannel(contact, ShareDecision{ContactID: contact.ContactID}); err != nil || channel != ChannelMixin {
		t.Fatalf("ResolveDecisionChannel() = %q, %v", channel, err)
	}
	if _, _, err := syntheticChatContact("mixin:@not-a-number"); err == nil {
		t.Fatal("a Mixin ID that is not a number was accepted")
	}
}

// Mixin is a plugin channel with the contact protocol the Go runtime had.
func TestMixinIsADefaultPluginChannel(t *testing.T) {
	if !IsPluginChannel("mixin") {
		t.Fatal("mixin is not a plugin channel")
	}
	if channel, ok := LookupPluginChannelByProtocol("mixin"); !ok || channel != "mixin" {
		t.Fatalf("LookupPluginChannelByProtocol(mixin) = %q, %v", channel, ok)
	}
}

func TestResolveDecisionChannel_DiscordAndXPluginTargets(t *testing.T) {
	contact := Contact{ContactID: "discord_user:42", Channel: "discord"}
	if channel, err := ResolveDecisionChannel(contact, ShareDecision{}); err != nil || channel != "discord" {
		t.Fatalf("default route = %q, %v", channel, err)
	}
	if channel, err := ResolveDecisionChannel(contact, ShareDecision{ChatID: "discord:200"}); err != nil || channel != "discord" {
		t.Fatalf("chat route = %q, %v", channel, err)
	}
	if contactReferenceChannel("discord_user:42") != "discord" || contactReferenceChannel("discord:200") != "discord" {
		t.Fatal("discord references do not map to the discord channel")
	}
	if contactReferenceChannel("x_user:700") != "x" || contactReferenceChannel("x:timeline") != "x" {
		t.Fatal("x references do not map to the x channel")
	}
}

func TestSyntheticDiscordAndXReferencesArePluginTargets(t *testing.T) {
	for _, tc := range []struct {
		ref     string
		channel string
	}{
		{ref: "discord:200", channel: "discord"},
		{ref: "discord_user:42", channel: "discord"},
		{ref: "x_user:700", channel: "x"},
		{ref: "x:timeline", channel: "x"},
	} {
		contact, ok, err := syntheticChatContact(tc.ref)
		if err != nil || !ok || contact.Channel != tc.channel || contact.ContactID != tc.ref {
			t.Fatalf("syntheticChatContact(%q) = %#v, %v, %v", tc.ref, contact, ok, err)
		}
	}
}
