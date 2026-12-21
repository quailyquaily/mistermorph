package contacts

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	refid "github.com/quailyquaily/mistermorph/internal/entryutil/refid"
	"gopkg.in/yaml.v3"
)

type busInboxFile struct {
	Version int              `json:"version"`
	Records []BusInboxRecord `json:"records"`
}

type busOutboxFile struct {
	Version int               `json:"version"`
	Records []BusOutboxRecord `json:"records"`
}

type contactProfileSection struct {
	ContactID           string   `yaml:"contact_id"`
	Nickname            string   `yaml:"nickname"`
	Kind                string   `yaml:"kind"`
	Paired              bool     `yaml:"paired,omitempty"`
	Owner               bool     `yaml:"owner,omitempty"`
	Channel             string   `yaml:"channel"`
	TGUsername          string   `yaml:"tg_username"`
	TGUserID            string   `yaml:"tg_user_id"`
	TGPrivateChatID     string   `yaml:"tg_private_chat_id"`
	TGGroupChatIDs      []string `yaml:"tg_group_chat_ids"`
	LineUserID          string   `yaml:"line_user_id"`
	LineChatIDs         []string `yaml:"line_chat_ids"`
	LarkOpenID          string   `yaml:"lark_open_id"`
	LarkChatIDs         []string `yaml:"lark_chat_ids"`
	MixinUserID         string   `yaml:"mixin_user_id"`
	MixinIdentityNumber string   `yaml:"mixin_identity_number"`
	MixinChatIDs        []string `yaml:"mixin_chat_ids"`
	DiscordUserID       string   `yaml:"discord_user_id"`
	DiscordDMChannelID  string   `yaml:"discord_dm_channel_id"`
	DiscordChannelIDs   []string `yaml:"discord_channel_ids"`
	WeChatUserID        string   `yaml:"wechat_user_id,omitempty"`
	WhatsAppUserID      string   `yaml:"whatsapp_user_id,omitempty"`
	BlueskyUserID       string   `yaml:"bluesky_user_id,omitempty"`
	XUserID             string   `yaml:"x_user_id,omitempty"`
	SlackTeamID         string   `yaml:"slack_team_id"`
	SlackUserID         string   `yaml:"slack_user_id"`
	SlackDMChannelID    string   `yaml:"slack_dm_channel_id"`
	SlackChannelIDs     []string `yaml:"slack_channel_ids"`
	PersonaBrief        string   `yaml:"persona_brief,omitempty"`
	TopicPreferences    []string `yaml:"topic_preferences,omitempty"`
	CooldownUntil       string   `yaml:"cooldown_until"`
	LastInteractionAt   string   `yaml:"last_interaction_at"`
}

func validateContactYAMLBlock(rawYAML string, contactID string, heading string) (contactProfileSection, Contact, error) {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(rawYAML), &root); err != nil {
		return contactProfileSection{}, Contact{}, err
	}
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = *root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return contactProfileSection{}, Contact{}, fmt.Errorf("contact yaml must be a mapping")
	}
	var profile contactProfileSection
	if err := yaml.Unmarshal([]byte(rawYAML), &profile); err != nil {
		return contactProfileSection{}, Contact{}, err
	}
	profile.ContactID = strings.TrimSpace(profile.ContactID)
	if profile.ContactID == "" {
		return contactProfileSection{}, Contact{}, fmt.Errorf("contact_id is required")
	}
	if profile.ContactID != strings.TrimSpace(contactID) {
		return contactProfileSection{}, Contact{}, fmt.Errorf("contact_id cannot change")
	}
	contact, err := contactFromProfileSection(heading, profile)
	if err != nil {
		return contactProfileSection{}, Contact{}, err
	}
	return profile, contact, nil
}

func renderContactsMarkdown(title string, status Status, records []Contact) (string, error) {
	status = normalizeStatus(status)
	title = strings.TrimSpace(title)
	if title == "" {
		switch status {
		case StatusInactive:
			title = "Inactive Contacts"
		default:
			title = "Active Contacts"
		}
	}

	items := make([]Contact, 0, len(records))
	for _, item := range records {
		items = append(items, normalizeContact(item, time.Now().UTC()))
	}
	sort.Slice(items, func(i, j int) bool {
		return strings.TrimSpace(items[i].ContactID) < strings.TrimSpace(items[j].ContactID)
	})

	nowRFC3339 := time.Now().UTC().Format(time.RFC3339)
	fm := map[string]string{
		"created_at": nowRFC3339,
		"updated_at": nowRFC3339,
	}
	fmRaw, err := yaml.Marshal(fm)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString(string(fmRaw))
	b.WriteString("---\n\n")
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n")
	b.WriteString("<!-- One contact profile per section, as YAML code block. -->\n\n")

	for _, item := range items {
		profile, heading := profileSectionFromContact(item)
		raw, err := yaml.Marshal(profile)
		if err != nil {
			return "", err
		}
		if heading == "" {
			heading = strings.TrimSpace(item.ContactID)
		}
		if heading == "" {
			heading = "Unnamed Contact"
		}
		b.WriteString("## ")
		b.WriteString(heading)
		b.WriteString("\n\n```yaml\n")
		b.Write(raw)
		b.WriteString("```\n\n")
	}
	return b.String(), nil
}

func stripMarkdownHTMLComments(content string) string {
	out := content
	for {
		start := strings.Index(out, "<!--")
		if start < 0 {
			return out
		}
		end := strings.Index(out[start+4:], "-->")
		if end < 0 {
			return out[:start]
		}
		out = out[:start] + out[start+4+end+3:]
	}
}

func contactFromProfileSection(title string, profile contactProfileSection) (Contact, error) {
	now := time.Now().UTC()
	contact := Contact{
		ContactID:           strings.TrimSpace(profile.ContactID),
		ContactNickname:     strings.TrimSpace(profile.Nickname),
		Paired:              profile.Paired,
		Owner:               profile.Owner,
		Channel:             strings.ToLower(strings.TrimSpace(profile.Channel)),
		TGUsername:          normalizeTelegramUsername(profile.TGUsername),
		LineUserID:          refid.NormalizeLineID(profile.LineUserID),
		LineChatIDs:         normalizeStringSlice(profile.LineChatIDs),
		LarkOpenID:          refid.NormalizeLarkID(profile.LarkOpenID),
		LarkChatIDs:         normalizeStringSlice(profile.LarkChatIDs),
		MixinUserID:         refid.NormalizeMixinID(profile.MixinUserID),
		MixinIdentityNumber: strings.TrimSpace(profile.MixinIdentityNumber),
		MixinChatIDs:        normalizeMixinIDs(profile.MixinChatIDs),
		DiscordUserID:       refid.NormalizeDiscordID(profile.DiscordUserID),
		DiscordDMChannelID:  refid.NormalizeDiscordID(profile.DiscordDMChannelID),
		DiscordChannelIDs:   normalizeDiscordIDs(profile.DiscordChannelIDs),
		WeChatUserID:        refid.NormalizeWeChatID(profile.WeChatUserID),
		WhatsAppUserID:      refid.NormalizeWhatsAppID(profile.WhatsAppUserID),
		BlueskyUserID:       refid.NormalizeBlueskyID(profile.BlueskyUserID),
		XUserID:             refid.NormalizeXUserID(profile.XUserID),
		SlackTeamID:         strings.TrimSpace(profile.SlackTeamID),
		SlackUserID:         strings.TrimSpace(profile.SlackUserID),
		SlackDMChannelID:    strings.TrimSpace(profile.SlackDMChannelID),
		SlackChannelIDs:     normalizeStringSlice(profile.SlackChannelIDs),
		legacy: legacyProfile{
			personaBrief:     strings.TrimSpace(profile.PersonaBrief),
			topicPreferences: normalizeStringSlice(profile.TopicPreferences),
		},
	}
	if contact.ContactNickname == "" && strings.TrimSpace(profile.ContactID) == "" {
		contact.ContactNickname = strings.TrimSpace(title)
	}

	userID, err := parseTelegramChatID(profile.TGUserID)
	if err != nil {
		return Contact{}, err
	}
	if userID > 0 {
		contact.TGUserID = userID
	}
	privateChatID, err := parseTelegramChatID(profile.TGPrivateChatID)
	if err != nil {
		return Contact{}, err
	}
	if privateChatID > 0 {
		contact.TGPrivateChatID = privateChatID
	}
	groupChatIDs := make([]int64, 0, len(profile.TGGroupChatIDs))
	for _, raw := range profile.TGGroupChatIDs {
		id, parseErr := parseTelegramChatID(raw)
		if parseErr != nil {
			return Contact{}, parseErr
		}
		if id != 0 {
			groupChatIDs = append(groupChatIDs, id)
		}
	}
	contact.TGGroupChatIDs = groupChatIDs

	kindRaw := strings.ToLower(strings.TrimSpace(profile.Kind))
	switch kindRaw {
	case string(KindAgent):
		contact.Kind = KindAgent
	case string(KindHuman):
		contact.Kind = KindHuman
	case "":
		channel := strings.ToLower(strings.TrimSpace(profile.Channel))
		switch channel {
		case "", ChannelTelegram, ChannelSlack, ChannelLine, ChannelLark, ChannelMixin, ChannelDiscord, ChannelWeChat, ChannelWhatsApp, ChannelBluesky, ChannelX:
			contact.Kind = KindHuman
		default:
			contact.Kind = KindAgent
		}
	default:
		return Contact{}, fmt.Errorf("invalid contact kind: %s", profile.Kind)
	}

	if profile.CooldownUntil != "" {
		ts, parseErr := parseRFC3339Timestamp(profile.CooldownUntil)
		if parseErr != nil {
			return Contact{}, parseErr
		}
		contact.CooldownUntil = &ts
	}
	if profile.LastInteractionAt != "" {
		ts, parseErr := parseRFC3339Timestamp(profile.LastInteractionAt)
		if parseErr != nil {
			return Contact{}, parseErr
		}
		contact.LastInteractionAt = &ts
	}

	contact = normalizeContact(contact, now)
	if contact.ContactID == "" {
		contact.ContactID = deriveContactID(contact)
	}
	if contact.ContactID == "" {
		contact.ContactID = "contact:" + slugToken(contact.ContactNickname)
	}
	contact = normalizeContact(contact, now)
	return contact, nil
}

func profileSectionFromContact(contact Contact) (contactProfileSection, string) {
	contact = normalizeContact(contact, time.Now().UTC())
	profile := contactProfileSection{
		ContactID:           strings.TrimSpace(contact.ContactID),
		Nickname:            strings.TrimSpace(contact.ContactNickname),
		Kind:                string(normalizeKind(contact.Kind)),
		Paired:              contact.Paired,
		Owner:               contact.Owner,
		Channel:             strings.TrimSpace(contact.Channel),
		TGUsername:          normalizeTelegramUsername(contact.TGUsername),
		LineUserID:          refid.NormalizeLineID(contact.LineUserID),
		LineChatIDs:         normalizeStringSlice(contact.LineChatIDs),
		LarkOpenID:          refid.NormalizeLarkID(contact.LarkOpenID),
		LarkChatIDs:         normalizeStringSlice(contact.LarkChatIDs),
		MixinUserID:         refid.NormalizeMixinID(contact.MixinUserID),
		MixinIdentityNumber: strings.TrimSpace(contact.MixinIdentityNumber),
		MixinChatIDs:        normalizeMixinIDs(contact.MixinChatIDs),
		DiscordUserID:       refid.NormalizeDiscordID(contact.DiscordUserID),
		DiscordDMChannelID:  refid.NormalizeDiscordID(contact.DiscordDMChannelID),
		DiscordChannelIDs:   normalizeDiscordIDs(contact.DiscordChannelIDs),
		WeChatUserID:        refid.NormalizeWeChatID(contact.WeChatUserID),
		WhatsAppUserID:      refid.NormalizeWhatsAppID(contact.WhatsAppUserID),
		BlueskyUserID:       refid.NormalizeBlueskyID(contact.BlueskyUserID),
		XUserID:             refid.NormalizeXUserID(contact.XUserID),
		SlackTeamID:         strings.TrimSpace(contact.SlackTeamID),
		SlackUserID:         strings.TrimSpace(contact.SlackUserID),
		SlackDMChannelID:    strings.TrimSpace(contact.SlackDMChannelID),
		SlackChannelIDs:     normalizeStringSlice(contact.SlackChannelIDs),
		PersonaBrief:        strings.TrimSpace(contact.legacy.personaBrief),
		TopicPreferences:    normalizeStringSlice(contact.legacy.topicPreferences),
	}

	if profile.Channel == "" {
		switch {
		case contact.TGUserID != 0 || contact.TGPrivateChatID != 0 || len(contact.TGGroupChatIDs) > 0 || profile.TGUsername != "":
			profile.Channel = ChannelTelegram
		case profile.LineUserID != "" || len(profile.LineChatIDs) > 0 || strings.HasPrefix(strings.ToLower(profile.ContactID), "line:") || strings.HasPrefix(strings.ToLower(profile.ContactID), "line_user:"):
			profile.Channel = ChannelLine
		case profile.LarkOpenID != "" || len(profile.LarkChatIDs) > 0 || strings.HasPrefix(strings.ToLower(profile.ContactID), "lark:") || strings.HasPrefix(strings.ToLower(profile.ContactID), "lark_user:"):
			profile.Channel = ChannelLark
		case profile.MixinUserID != "" || len(profile.MixinChatIDs) > 0 || strings.HasPrefix(strings.ToLower(profile.ContactID), "mixin:"):
			profile.Channel = ChannelMixin
		case profile.DiscordUserID != "" || profile.DiscordDMChannelID != "" || len(profile.DiscordChannelIDs) > 0 || strings.HasPrefix(strings.ToLower(profile.ContactID), "discord"):
			profile.Channel = ChannelDiscord
		case profile.WeChatUserID != "" || strings.HasPrefix(strings.ToLower(profile.ContactID), "wechat"):
			profile.Channel = ChannelWeChat
		case profile.WhatsAppUserID != "" || strings.HasPrefix(strings.ToLower(profile.ContactID), "whatsapp"):
			profile.Channel = ChannelWhatsApp
		case profile.BlueskyUserID != "" || strings.HasPrefix(strings.ToLower(profile.ContactID), "bluesky"):
			profile.Channel = ChannelBluesky
		case profile.XUserID != "" || strings.HasPrefix(strings.ToLower(profile.ContactID), "x_user:") || strings.HasPrefix(strings.ToLower(profile.ContactID), "x:"):
			profile.Channel = ChannelX
		case profile.SlackTeamID != "" || profile.SlackUserID != "" || profile.SlackDMChannelID != "" || len(profile.SlackChannelIDs) > 0 || strings.HasPrefix(strings.ToLower(profile.ContactID), "slack:"):
			profile.Channel = ChannelSlack
		default:
			profile.Channel = strings.TrimSpace(string(normalizeKind(contact.Kind)))
		}
	}

	if profile.TGUsername == "" {
		if alias := extractTelegramAlias(profile.ContactID); alias != "" {
			profile.TGUsername = alias
		}
	}
	if contact.TGUserID != 0 {
		profile.TGUserID = strconv.FormatInt(contact.TGUserID, 10)
	}
	if contact.TGPrivateChatID != 0 {
		profile.TGPrivateChatID = strconv.FormatInt(contact.TGPrivateChatID, 10)
	}
	if len(contact.TGGroupChatIDs) > 0 {
		ids := make([]int64, 0, len(contact.TGGroupChatIDs))
		ids = append(ids, contact.TGGroupChatIDs...)
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		out := make([]string, 0, len(ids))
		seen := map[string]bool{}
		for _, id := range ids {
			value := strconv.FormatInt(id, 10)
			if seen[value] {
				continue
			}
			seen[value] = true
			out = append(out, value)
		}
		profile.TGGroupChatIDs = out
	}
	if profile.SlackTeamID == "" || profile.SlackUserID == "" {
		teamID, userOrChannelID, ok := parseSlackContactID(profile.ContactID)
		if ok {
			if profile.SlackTeamID == "" {
				profile.SlackTeamID = teamID
			}
			if profile.SlackUserID == "" && strings.HasPrefix(strings.ToUpper(userOrChannelID), "U") {
				profile.SlackUserID = userOrChannelID
			}
		}
	}
	if profile.SlackDMChannelID == "" || len(profile.SlackChannelIDs) == 0 {
		_, userOrChannelID, ok := parseSlackContactID(profile.ContactID)
		if ok {
			id := strings.TrimSpace(userOrChannelID)
			switch {
			case profile.SlackDMChannelID == "" && strings.HasPrefix(strings.ToUpper(id), "D"):
				profile.SlackDMChannelID = id
			case len(profile.SlackChannelIDs) == 0 && (strings.HasPrefix(strings.ToUpper(id), "C") || strings.HasPrefix(strings.ToUpper(id), "G")):
				profile.SlackChannelIDs = []string{id}
			}
		}
	}
	if profile.LineUserID == "" {
		if userID, ok := refid.ParseLineUserContactID(profile.ContactID); ok {
			profile.LineUserID = userID
		}
	}
	if len(profile.LineChatIDs) == 0 {
		if chatID, ok := refid.ParseLineChatContactID(profile.ContactID); ok {
			profile.LineChatIDs = []string{chatID}
		}
	}
	if profile.LarkOpenID == "" {
		if openID, ok := refid.ParseLarkUserContactID(profile.ContactID); ok {
			profile.LarkOpenID = openID
		}
	}
	if len(profile.LarkChatIDs) == 0 {
		if chatID, ok := refid.ParseLarkChatContactID(profile.ContactID); ok {
			profile.LarkChatIDs = []string{chatID}
		}
	}
	if contact.CooldownUntil != nil && !contact.CooldownUntil.IsZero() {
		profile.CooldownUntil = contact.CooldownUntil.UTC().Format(time.RFC3339)
	}
	if contact.LastInteractionAt != nil && !contact.LastInteractionAt.IsZero() {
		profile.LastInteractionAt = contact.LastInteractionAt.UTC().Format(time.RFC3339)
	}

	heading := strings.TrimSpace(contact.ContactNickname)
	if heading == "" {
		heading = strings.TrimSpace(contact.ContactID)
	}
	return profile, heading
}

func parseRFC3339Timestamp(raw string) (time.Time, error) {
	value := strings.TrimSpace(raw)
	ts, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid RFC3339 timestamp %q", raw)
	}
	return ts.UTC(), nil
}

func parseTelegramChatID(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	if strings.HasPrefix(strings.ToLower(value), "tg:") {
		value = strings.TrimSpace(value[len("tg:"):])
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid telegram chat id %q", raw)
	}
	return id, nil
}

func normalizeTelegramUsername(raw string) string {
	value := strings.TrimSpace(raw)
	value = strings.TrimPrefix(value, "@")
	return strings.TrimSpace(value)
}

func extractTelegramAlias(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "tg:@") {
		return strings.TrimPrefix(raw, "tg:@")
	}
	if strings.HasPrefix(raw, "@") {
		return strings.TrimPrefix(raw, "@")
	}
	return ""
}

func parseSlackContactID(raw string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(raw), "slack:") {
		return "", "", false
	}
	parts := strings.Split(raw[len("slack:"):], ":")
	if len(parts) != 2 {
		return "", "", false
	}
	teamID := strings.TrimSpace(parts[0])
	userOrChannelID := strings.TrimSpace(parts[1])
	if teamID == "" || userOrChannelID == "" {
		return "", "", false
	}
	return teamID, userOrChannelID, true
}

func slugToken(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "unnamed"
	}
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		isLetter := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		if isLetter || isDigit {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	token := strings.Trim(b.String(), "-")
	if token == "" {
		return "unnamed"
	}
	return token
}

func normalizeContact(c Contact, now time.Time) Contact {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	c.ContactID = strings.TrimSpace(c.ContactID)
	c.ContactNickname = strings.TrimSpace(c.ContactNickname)
	c.legacy.personaBrief = strings.TrimSpace(c.legacy.personaBrief)
	c.TGUsername = normalizeTelegramUsername(c.TGUsername)
	c.LineUserID = refid.NormalizeLineID(c.LineUserID)
	c.LineChatIDs = normalizeStringSlice(c.LineChatIDs)
	for i := range c.LineChatIDs {
		c.LineChatIDs[i] = refid.NormalizeLineID(c.LineChatIDs[i])
	}
	c.LineChatIDs = normalizeStringSlice(c.LineChatIDs)
	c.LarkOpenID = refid.NormalizeLarkID(c.LarkOpenID)
	c.LarkChatIDs = normalizeStringSlice(c.LarkChatIDs)
	c.MixinUserID = refid.NormalizeMixinID(c.MixinUserID)
	c.MixinIdentityNumber = strings.TrimSpace(c.MixinIdentityNumber)
	c.MixinChatIDs = normalizeMixinIDs(c.MixinChatIDs)
	c.DiscordUserID = refid.NormalizeDiscordID(c.DiscordUserID)
	c.DiscordDMChannelID = refid.NormalizeDiscordID(c.DiscordDMChannelID)
	c.DiscordChannelIDs = normalizeDiscordIDs(c.DiscordChannelIDs)
	c.WeChatUserID = refid.NormalizeWeChatID(c.WeChatUserID)
	c.WhatsAppUserID = refid.NormalizeWhatsAppID(c.WhatsAppUserID)
	c.BlueskyUserID = refid.NormalizeBlueskyID(c.BlueskyUserID)
	c.XUserID = refid.NormalizeXUserID(c.XUserID)
	for i := range c.LarkChatIDs {
		c.LarkChatIDs[i] = refid.NormalizeLarkID(c.LarkChatIDs[i])
	}
	c.LarkChatIDs = normalizeStringSlice(c.LarkChatIDs)
	c.SlackTeamID = strings.TrimSpace(c.SlackTeamID)
	c.SlackUserID = strings.TrimSpace(c.SlackUserID)
	c.SlackDMChannelID = strings.TrimSpace(c.SlackDMChannelID)
	c.SlackChannelIDs = normalizeStringSlice(c.SlackChannelIDs)
	for i := range c.SlackChannelIDs {
		c.SlackChannelIDs[i] = strings.TrimSpace(c.SlackChannelIDs[i])
	}
	c.SlackChannelIDs = normalizeStringSlice(c.SlackChannelIDs)
	c.Kind = normalizeKind(c.Kind)
	c.Channel = normalizeContactChannel(c.Channel)
	c.TGGroupChatIDs = normalizeInt64Slice(c.TGGroupChatIDs)
	if len(c.LineChatIDs) == 0 {
		c.LineChatIDs = nil
	}
	if len(c.LarkChatIDs) == 0 {
		c.LarkChatIDs = nil
	}
	if len(c.MixinChatIDs) == 0 {
		c.MixinChatIDs = nil
	}
	if len(c.DiscordChannelIDs) == 0 {
		c.DiscordChannelIDs = nil
	}
	if len(c.SlackChannelIDs) == 0 {
		c.SlackChannelIDs = nil
	}
	if c.TGPrivateChatID <= 0 {
		c.TGPrivateChatID = 0
	}
	if c.TGUserID <= 0 {
		c.TGUserID = 0
	}
	if c.TGUserID == 0 && c.TGPrivateChatID > 0 {
		c.TGUserID = c.TGPrivateChatID
	}
	c.legacy.topicPreferences = normalizeStringSlice(c.legacy.topicPreferences)
	if len(c.legacy.topicPreferences) == 0 {
		c.legacy.topicPreferences = nil
	}

	if c.CooldownUntil != nil {
		ts := c.CooldownUntil.UTC()
		if ts.IsZero() {
			c.CooldownUntil = nil
		} else {
			c.CooldownUntil = &ts
		}
	}
	if c.LastInteractionAt != nil {
		ts := c.LastInteractionAt.UTC()
		if ts.IsZero() {
			c.LastInteractionAt = nil
		} else {
			c.LastInteractionAt = &ts
		}
	}

	if c.ContactID == "" {
		c.ContactID = deriveContactID(c)
	}
	if c.ContactID == "" {
		c.ContactID = "contact:" + slugToken(c.ContactNickname)
	}

	if c.Channel == "" {
		switch {
		case strings.HasPrefix(strings.ToLower(c.ContactID), "tg:"), c.TGUserID != 0, c.TGPrivateChatID != 0, len(c.TGGroupChatIDs) > 0, c.TGUsername != "":
			c.Channel = ChannelTelegram
		case strings.HasPrefix(strings.ToLower(c.ContactID), "line:"), strings.HasPrefix(strings.ToLower(c.ContactID), "line_user:"), c.LineUserID != "", len(c.LineChatIDs) > 0:
			c.Channel = ChannelLine
		case strings.HasPrefix(strings.ToLower(c.ContactID), "lark:"), strings.HasPrefix(strings.ToLower(c.ContactID), "lark_user:"), c.LarkOpenID != "", len(c.LarkChatIDs) > 0:
			c.Channel = ChannelLark
		case strings.HasPrefix(strings.ToLower(c.ContactID), "mixin:"), c.MixinUserID != "", len(c.MixinChatIDs) > 0:
			c.Channel = ChannelMixin
		case strings.HasPrefix(strings.ToLower(c.ContactID), "discord"), c.DiscordUserID != "", c.DiscordDMChannelID != "", len(c.DiscordChannelIDs) > 0:
			c.Channel = ChannelDiscord
		case strings.HasPrefix(strings.ToLower(c.ContactID), "wechat"), c.WeChatUserID != "":
			c.Channel = ChannelWeChat
		case strings.HasPrefix(strings.ToLower(c.ContactID), "whatsapp"), c.WhatsAppUserID != "":
			c.Channel = ChannelWhatsApp
		case strings.HasPrefix(strings.ToLower(c.ContactID), "bluesky"), c.BlueskyUserID != "":
			c.Channel = ChannelBluesky
		case strings.HasPrefix(strings.ToLower(c.ContactID), "x_user:"), strings.HasPrefix(strings.ToLower(c.ContactID), "x:"), c.XUserID != "":
			c.Channel = ChannelX
		case strings.HasPrefix(strings.ToLower(c.ContactID), "slack:"), c.SlackTeamID != "", c.SlackUserID != "", c.SlackDMChannelID != "", len(c.SlackChannelIDs) > 0:
			c.Channel = ChannelSlack
		}
	}
	if c.Channel == "" && c.Kind == KindHuman {
		c.Channel = ChannelTelegram
	}

	if strings.HasPrefix(strings.ToLower(c.ContactID), "tg:@") && c.TGUsername == "" {
		c.TGUsername = normalizeTelegramUsername(c.ContactID[len("tg:@"):])
	}
	if strings.HasPrefix(strings.ToLower(c.ContactID), "tg:") && c.TGPrivateChatID == 0 {
		id, err := parseTelegramChatID(c.ContactID[len("tg:"):])
		if err == nil && id > 0 {
			c.TGUserID = id
			c.TGPrivateChatID = id
		}
	}
	if strings.HasPrefix(strings.ToLower(c.ContactID), "slack:") {
		teamID, userOrChannelID, ok := parseSlackContactID(c.ContactID)
		if ok {
			if c.SlackTeamID == "" {
				c.SlackTeamID = teamID
			}
			userOrChannelIDUpper := strings.ToUpper(userOrChannelID)
			switch {
			case c.SlackUserID == "" && strings.HasPrefix(userOrChannelIDUpper, "U"):
				c.SlackUserID = userOrChannelID
			case c.SlackDMChannelID == "" && strings.HasPrefix(userOrChannelIDUpper, "D"):
				c.SlackDMChannelID = userOrChannelID
			case strings.HasPrefix(userOrChannelIDUpper, "C") || strings.HasPrefix(userOrChannelIDUpper, "G"):
				c.SlackChannelIDs = normalizeStringSlice(append(c.SlackChannelIDs, userOrChannelID))
			}
		}
	}
	if strings.HasPrefix(strings.ToLower(c.ContactID), "line_user:") && c.LineUserID == "" {
		if userID, ok := refid.ParseLineUserContactID(c.ContactID); ok {
			c.LineUserID = userID
		}
	}
	if strings.HasPrefix(strings.ToLower(c.ContactID), "line:") {
		if chatID, ok := refid.ParseLineChatContactID(c.ContactID); ok {
			c.LineChatIDs = normalizeStringSlice(append(c.LineChatIDs, chatID))
			if c.LineUserID == "" && refid.LineIDLooksLikeUserID(chatID) {
				c.LineUserID = chatID
			}
		}
	}
	if strings.HasPrefix(strings.ToLower(c.ContactID), "lark_user:") && c.LarkOpenID == "" {
		if openID, ok := refid.ParseLarkUserContactID(c.ContactID); ok {
			c.LarkOpenID = openID
		}
	}
	if strings.HasPrefix(strings.ToLower(c.ContactID), "lark:") {
		if chatID, ok := refid.ParseLarkChatContactID(c.ContactID); ok {
			c.LarkChatIDs = normalizeStringSlice(append(c.LarkChatIDs, chatID))
		}
	}
	if strings.HasPrefix(strings.ToLower(c.ContactID), "mixin:") && c.MixinUserID == "" && len(c.MixinChatIDs) == 0 {
		if id, ok := refid.ParseMixinContactID(c.ContactID); ok {
			c.MixinUserID = id
		}
	}
	if c.DiscordUserID == "" {
		if id, ok := refid.ParseDiscordUserContactID(c.ContactID); ok {
			c.DiscordUserID = id
		}
	}
	if chatID, ok, err := refid.ParseDiscordChatIDHint(c.ContactID); ok && err == nil {
		c.DiscordChannelIDs = normalizeDiscordIDs(append(c.DiscordChannelIDs, chatID))
	}
	if c.WeChatUserID == "" {
		if id, ok := refid.ParseWeChatUserContactID(c.ContactID); ok {
			c.WeChatUserID = id
		}
	}
	if c.WhatsAppUserID == "" {
		if id, ok := refid.ParseWhatsAppUserContactID(c.ContactID); ok {
			c.WhatsAppUserID = id
		}
	}
	if c.BlueskyUserID == "" {
		if id, ok := refid.ParseBlueskyUserContactID(c.ContactID); ok {
			c.BlueskyUserID = id
		}
	}
	if c.XUserID == "" {
		if id, ok := refid.ParseXUserContactID(c.ContactID); ok {
			c.XUserID = id
		}
	}

	if c.TGUsername == "" && c.TGUserID == 0 && c.TGPrivateChatID == 0 && len(c.TGGroupChatIDs) == 0 && c.Channel == ChannelTelegram {
		if alias := extractTelegramAlias(c.ContactID); alias != "" {
			c.TGUsername = alias
		}
	}

	if c.ContactID == "" {
		c.ContactID = deriveContactID(c)
	}
	return c
}

func normalizeContactChannel(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case ChannelConsole, ChannelTelegram, ChannelSlack, ChannelLine, ChannelLark, ChannelMixin, ChannelDiscord, ChannelWeChat, ChannelWhatsApp, ChannelBluesky, ChannelX, ChannelAgentLink:
		return value
	default:
		if IsPluginChannel(value) {
			return value
		}
		return ""
	}
}

func normalizeKind(kind Kind) Kind {
	switch kind {
	case KindHuman, KindAgent:
		return kind
	default:
		return KindAgent
	}
}

func normalizeStatus(status Status) Status {
	switch status {
	case StatusInactive:
		return StatusInactive
	case StatusActive:
		return StatusActive
	default:
		return StatusActive
	}
}

func normalizeStringSlice(input []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(input))
	for _, raw := range input {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func normalizeInt64Slice(input []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(input))
	for _, raw := range input {
		if raw == 0 || seen[raw] {
			continue
		}
		seen[raw] = true
		out = append(out, raw)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	if len(out) == 0 {
		return nil
	}
	return out
}

func busOutboxRecordKey(channel string, idempotencyKey string) (string, error) {
	normalizedChannel, err := normalizeBusChannel(channel)
	if err != nil {
		return "", err
	}
	normalizedKey := strings.TrimSpace(idempotencyKey)
	if normalizedKey == "" {
		return "", fmt.Errorf("idempotency_key is required")
	}
	return normalizedChannel + ":" + normalizedKey, nil
}

func normalizeBusInboxRecord(record BusInboxRecord) (BusInboxRecord, error) {
	channel, err := normalizeBusChannel(record.Channel)
	if err != nil {
		return BusInboxRecord{}, err
	}
	platformMessageID := strings.TrimSpace(record.PlatformMessageID)
	if platformMessageID == "" {
		return BusInboxRecord{}, fmt.Errorf("platform_message_id is required")
	}
	seenAt := record.SeenAt.UTC()
	if seenAt.IsZero() {
		return BusInboxRecord{}, fmt.Errorf("seen_at is required")
	}
	return BusInboxRecord{
		Channel:           channel,
		PlatformMessageID: platformMessageID,
		ConversationKey:   strings.TrimSpace(record.ConversationKey),
		SeenAt:            seenAt,
	}, nil
}

func normalizeBusOutboxRecord(record BusOutboxRecord) (BusOutboxRecord, error) {
	return normalizeBusOutboxRecordWithOptions(record, false)
}

func normalizeBusOutboxRecordForLoad(record BusOutboxRecord) (BusOutboxRecord, error) {
	return normalizeBusOutboxRecordWithOptions(record, true)
}

func normalizeBusOutboxRecordWithOptions(record BusOutboxRecord, allowLegacyZeroAttempts bool) (BusOutboxRecord, error) {
	channel, err := normalizeBusChannel(record.Channel)
	if err != nil {
		return BusOutboxRecord{}, err
	}
	idempotencyKey := strings.TrimSpace(record.IdempotencyKey)
	if idempotencyKey == "" {
		return BusOutboxRecord{}, fmt.Errorf("idempotency_key is required")
	}
	status, err := normalizeBusDeliveryStatus(record.Status)
	if err != nil {
		return BusOutboxRecord{}, err
	}
	if record.Attempts <= 0 {
		if !allowLegacyZeroAttempts {
			return BusOutboxRecord{}, fmt.Errorf("attempts must be > 0")
		}
		// Older v1 outbox files could omit attempts. Treat that legacy state as one attempt.
		record.Attempts = 1
	}
	createdAt := record.CreatedAt.UTC()
	updatedAt := record.UpdatedAt.UTC()
	if createdAt.IsZero() {
		return BusOutboxRecord{}, fmt.Errorf("created_at is required")
	}
	if updatedAt.IsZero() {
		return BusOutboxRecord{}, fmt.Errorf("updated_at is required")
	}
	if updatedAt.Before(createdAt) {
		return BusOutboxRecord{}, fmt.Errorf("updated_at must be >= created_at")
	}
	normalized := BusOutboxRecord{
		Channel:        channel,
		IdempotencyKey: idempotencyKey,
		ContactID:      strings.TrimSpace(record.ContactID),
		PeerID:         strings.TrimSpace(record.PeerID),
		ItemID:         strings.TrimSpace(record.ItemID),
		ContentType:    strings.TrimSpace(record.ContentType),
		PayloadBase64:  strings.TrimSpace(record.PayloadBase64),
		File:           record.File,
		Status:         status,
		Attempts:       record.Attempts,
		Accepted:       record.Accepted,
		Deduped:        record.Deduped,
		LastError:      strings.TrimSpace(record.LastError),
		CreatedAt:      createdAt,
		UpdatedAt:      updatedAt,
	}
	if record.LastAttemptAt != nil {
		ts := record.LastAttemptAt.UTC()
		if ts.IsZero() {
			return BusOutboxRecord{}, fmt.Errorf("last_attempt_at must not be zero")
		}
		normalized.LastAttemptAt = &ts
	}
	if record.SentAt != nil {
		ts := record.SentAt.UTC()
		if ts.IsZero() {
			return BusOutboxRecord{}, fmt.Errorf("sent_at must not be zero")
		}
		normalized.SentAt = &ts
	}
	if normalized.Status == BusDeliveryStatusSent && normalized.SentAt == nil {
		return BusOutboxRecord{}, fmt.Errorf("sent_at is required when status=sent")
	}
	if normalized.Status != BusDeliveryStatusSent && normalized.SentAt != nil {
		return BusOutboxRecord{}, fmt.Errorf("sent_at must be empty when status is not sent")
	}
	if normalized.Status == BusDeliveryStatusFailed && normalized.LastError == "" {
		return BusOutboxRecord{}, fmt.Errorf("last_error is required when status=failed")
	}
	if normalized.Status != BusDeliveryStatusFailed && normalized.LastError != "" {
		return BusOutboxRecord{}, fmt.Errorf("last_error must be empty when status is not failed")
	}
	return normalized, nil
}

func ensureNotCanceled(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}
