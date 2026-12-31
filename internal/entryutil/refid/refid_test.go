package refid

import "testing"

func TestParse(t *testing.T) {
	protocol, id, ok := Parse("SLACK:T123:C456")
	if !ok {
		t.Fatalf("Parse() should succeed")
	}
	if protocol != "slack" || id != "T123:C456" {
		t.Fatalf("Parse() mismatch: protocol=%q id=%q", protocol, id)
	}
}

func TestNormalize(t *testing.T) {
	out, ok := Normalize("TG:-1001981343441")
	if !ok {
		t.Fatalf("Normalize() should succeed")
	}
	if out != "tg:-1001981343441" {
		t.Fatalf("Normalize() mismatch: got %q", out)
	}
}

func TestIsValid(t *testing.T) {
	if !IsValid("peer:12D3KooWPeer") {
		t.Fatalf("IsValid(custom protocol) should be true")
	}
	if !IsValid("line_user:U123") {
		t.Fatalf("IsValid(protocol with underscore) should be true")
	}
	if IsValid("peer-v2:12D3KooWPeer") {
		t.Fatalf("IsValid(protocol with punctuation) should be false")
	}
	if IsValid("not-a-reference") {
		t.Fatalf("IsValid(invalid) should be false")
	}
}

func TestParseTelegramChatIDHint(t *testing.T) {
	chatID, hasHint, err := ParseTelegramChatIDHint("tg:-1001981343441")
	if err != nil || !hasHint || chatID != -1001981343441 {
		t.Fatalf("ParseTelegramChatIDHint(tg) mismatch: chat_id=%d has_hint=%v err=%v", chatID, hasHint, err)
	}
	chatID, hasHint, err = ParseTelegramChatIDHint("tg:-1001981343441_4425")
	if err != nil || !hasHint || chatID != -1001981343441 {
		t.Fatalf("ParseTelegramChatIDHint(topic) mismatch: chat_id=%d has_hint=%v err=%v", chatID, hasHint, err)
	}
	_, hasHint, err = ParseTelegramChatIDHint("12345")
	if err == nil || !hasHint {
		t.Fatalf("ParseTelegramChatIDHint(raw) expected has_hint=true error, has_hint=%v err=%v", hasHint, err)
	}
	_, hasHint, err = ParseTelegramChatIDHint("")
	if err != nil || hasHint {
		t.Fatalf("ParseTelegramChatIDHint(empty) mismatch: has_hint=%v err=%v", hasHint, err)
	}
	_, hasHint, err = ParseTelegramChatIDHint("slack:T001:C002")
	if err == nil || !hasHint {
		t.Fatalf("ParseTelegramChatIDHint(non tg) expected has_hint=true error")
	}
}

func TestParseSlackChatIDHint(t *testing.T) {
	teamID, channelID, hasHint, err := ParseSlackChatIDHint("SLACK:T001:C002")
	if err != nil || !hasHint || teamID != "T001" || channelID != "C002" {
		t.Fatalf("ParseSlackChatIDHint(valid) mismatch: team=%q channel=%q has_hint=%v err=%v", teamID, channelID, hasHint, err)
	}
	_, _, hasHint, err = ParseSlackChatIDHint("tg:1001")
	if err != nil || hasHint {
		t.Fatalf("ParseSlackChatIDHint(non slack) mismatch: has_hint=%v err=%v", hasHint, err)
	}
	_, _, hasHint, err = ParseSlackChatIDHint("slack:T001")
	if err == nil || !hasHint {
		t.Fatalf("ParseSlackChatIDHint(invalid slack) expected has_hint=true error")
	}
}

func TestParseLineChatIDHint(t *testing.T) {
	chatID, hasHint, err := ParseLineChatIDHint("line:Cgroup001")
	if err != nil || !hasHint || chatID != "Cgroup001" {
		t.Fatalf("ParseLineChatIDHint(valid) mismatch: chat_id=%q has_hint=%v err=%v", chatID, hasHint, err)
	}
	_, hasHint, err = ParseLineChatIDHint("tg:1001")
	if err != nil || hasHint {
		t.Fatalf("ParseLineChatIDHint(non line) mismatch: has_hint=%v err=%v", hasHint, err)
	}
	_, hasHint, err = ParseLineChatIDHint("line:")
	if err == nil || !hasHint {
		t.Fatalf("ParseLineChatIDHint(invalid line) expected has_hint=true error")
	}
}

func TestParseLarkChatIDHint(t *testing.T) {
	chatID, hasHint, err := ParseLarkChatIDHint("lark:oc_group001")
	if err != nil || !hasHint || chatID != "oc_group001" {
		t.Fatalf("ParseLarkChatIDHint(valid) mismatch: chat_id=%q has_hint=%v err=%v", chatID, hasHint, err)
	}
	_, hasHint, err = ParseLarkChatIDHint("tg:1001")
	if err != nil || hasHint {
		t.Fatalf("ParseLarkChatIDHint(non lark) mismatch: has_hint=%v err=%v", hasHint, err)
	}
	_, hasHint, err = ParseLarkChatIDHint("lark:")
	if err == nil || !hasHint {
		t.Fatalf("ParseLarkChatIDHint(invalid lark) expected has_hint=true error")
	}
}

func TestParseLineContactIDs(t *testing.T) {
	chatID, ok := ParseLineChatContactID("line:C100")
	if !ok || chatID != "C100" {
		t.Fatalf("ParseLineChatContactID(valid) mismatch: chat_id=%q ok=%v", chatID, ok)
	}
	userID, ok := ParseLineUserContactID("line_user:U100")
	if !ok || userID != "U100" {
		t.Fatalf("ParseLineUserContactID(valid) mismatch: user_id=%q ok=%v", userID, ok)
	}
	if _, ok := ParseLineChatContactID("line:"); ok {
		t.Fatalf("ParseLineChatContactID(invalid) expected ok=false")
	}
	if _, ok := ParseLineUserContactID("line_user:"); ok {
		t.Fatalf("ParseLineUserContactID(invalid) expected ok=false")
	}
	if NormalizeLineID("  U123 ") != "U123" {
		t.Fatalf("NormalizeLineID mismatch")
	}
	if !LineIDLooksLikeUserID("U123") {
		t.Fatalf("LineIDLooksLikeUserID expected true")
	}
	if LineIDLooksLikeUserID("C123") {
		t.Fatalf("LineIDLooksLikeUserID expected false")
	}
}

func TestParseLarkContactIDs(t *testing.T) {
	chatID, ok := ParseLarkChatContactID("lark:oc_group001")
	if !ok || chatID != "oc_group001" {
		t.Fatalf("ParseLarkChatContactID(valid) mismatch: chat_id=%q ok=%v", chatID, ok)
	}
	openID, ok := ParseLarkUserContactID("lark_user:ou_123")
	if !ok || openID != "ou_123" {
		t.Fatalf("ParseLarkUserContactID(valid) mismatch: open_id=%q ok=%v", openID, ok)
	}
	if _, ok := ParseLarkChatContactID("lark:"); ok {
		t.Fatalf("ParseLarkChatContactID(invalid) expected ok=false")
	}
	if _, ok := ParseLarkUserContactID("lark_user:"); ok {
		t.Fatalf("ParseLarkUserContactID(invalid) expected ok=false")
	}
	if NormalizeLarkID("  ou_123 ") != "ou_123" {
		t.Fatalf("NormalizeLarkID mismatch")
	}
}

func TestParseMixinIDs(t *testing.T) {
	const id = "773e5e77-4107-45c2-b648-8fc722ed77f5"
	if got := NormalizeMixinID("  " + id + "  "); got != id {
		t.Fatalf("NormalizeMixinID() = %q", got)
	}
	if got, ok := ParseMixinContactID("mixin:" + id); !ok || got != id {
		t.Fatalf("ParseMixinContactID() = %q, %v", got, ok)
	}
	if got, ok, err := ParseMixinChatIDHint("mixin:" + id); err != nil || !ok || got != id {
		t.Fatalf("ParseMixinChatIDHint() = %q, %v, %v", got, ok, err)
	}
	if _, ok, err := ParseMixinChatIDHint("mixin:not-a-uuid"); err == nil || !ok {
		t.Fatalf("invalid hint = ok %v, err %v", ok, err)
	}
}

func TestParseMixinIdentityContactID(t *testing.T) {
	if got, ok := ParseMixinIdentityContactID(" Mixin:@7000123 "); !ok || got != "7000123" {
		t.Fatalf("ParseMixinIdentityContactID() = %q, %v", got, ok)
	}
	for _, bad := range []string{"mixin:@", "mixin:@70a", "mixin:7000123", "tg:@7000123", "mixin:@123456789012345678901", "mixin:773e5e77-4107-45c2-b648-8fc722ed77f5"} {
		if got, ok := ParseMixinIdentityContactID(bad); ok {
			t.Fatalf("ParseMixinIdentityContactID(%q) = %q, want none", bad, got)
		}
	}
}

func TestDiscordReferences(t *testing.T) {
	if id, ok, err := ParseDiscordChatIDHint("discord:1234567890123"); !ok || err != nil || id != "1234567890123" {
		t.Fatalf("chat hint = %q, %v, %v", id, ok, err)
	}
	if _, ok, err := ParseDiscordChatIDHint("discord:abc"); !ok || err == nil {
		t.Fatal("an invalid discord chat id was accepted")
	}
	if _, ok, _ := ParseDiscordChatIDHint("slack:C1"); ok {
		t.Fatal("a slack hint was taken as discord")
	}
	if id, ok := ParseDiscordUserContactID("discord_user:42"); !ok || id != "42" {
		t.Fatalf("user id = %q, %v", id, ok)
	}
	if _, ok := ParseDiscordUserContactID("discord:42"); ok {
		t.Fatal("a channel reference was taken as a user")
	}
}

// A forum topic's chat id is read in the form the Telegram channel gives it ("<chat>/<thread>")
// and in the form the bus keys it ("<chat>_<thread>").
func TestParseTelegramChatIDHintForumTopic(t *testing.T) {
	for _, raw := range []string{"tg:-100123/77", "tg:-100123_77", " tg:-100123/77 "} {
		chatID, hasHint, err := ParseTelegramChatIDHint(raw)
		if err != nil || !hasHint || chatID != -100123 {
			t.Fatalf("ParseTelegramChatIDHint(%q) = %d, %v, %v", raw, chatID, hasHint, err)
		}
	}
	for _, raw := range []string{"tg:-100123/", "tg:-100123/0", "tg:-100123/-7", "tg:-100123/7/8", "tg:-100123/7_8", "tg:/77", "tg:-100123/abc"} {
		if _, _, err := ParseTelegramChatIDHint(raw); err == nil {
			t.Fatalf("ParseTelegramChatIDHint(%q) was accepted", raw)
		}
	}
}

func TestParseSlackChatIDTellsAThread(t *testing.T) {
	team, channel, thread, hasHint, err := ParseSlackChatID("slack:T001:C002/1739500000.123456")
	if err != nil || !hasHint || team != "T001" || channel != "C002" || thread != "1739500000.123456" {
		t.Fatalf("thread chat: team=%q channel=%q thread=%q has_hint=%v err=%v", team, channel, thread, hasHint, err)
	}
	team, channel, thread, hasHint, err = ParseSlackChatID("slack:T001:D002")
	if err != nil || !hasHint || team != "T001" || channel != "D002" || thread != "" {
		t.Fatalf("direct chat: team=%q channel=%q thread=%q has_hint=%v err=%v", team, channel, thread, hasHint, err)
	}
	// The older function gives the thread's channel, so that what reads a channel still does.
	if _, channel, _, err := ParseSlackChatIDHint("slack:T001:C002/1739500000.123456"); err != nil || channel != "C002" {
		t.Fatalf("hint of a thread chat: channel=%q err=%v", channel, err)
	}
	for _, bad := range []string{"slack:T001:C002/", "slack:T001:C002/abc", "slack:T001:C002/17395.1/2", "slack:T001/1.2"} {
		if _, _, _, hasHint, err := ParseSlackChatID(bad); err == nil || !hasHint {
			t.Fatalf("ParseSlackChatID(%q) = has_hint %v, err %v; want an error", bad, hasHint, err)
		}
	}
}
