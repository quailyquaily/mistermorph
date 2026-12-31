package contacts

import (
	"fmt"
	"strings"
	"sync"

	refid "github.com/quailyquaily/mistermorph/internal/entryutil/refid"
)

type pluginChannelEntry struct {
	channelID string
	protocols []string
	// directOnly: see PluginChannelOptions.DirectOnly.
	directOnly bool
}

// PluginChannelOptions say what a plugin channel is like, beyond its protocols.
type PluginChannelOptions struct {
	// DirectOnly says the channel has no group chats (it does not declare the "group"
	// capability): a chat one can write to is the conversation with one user, and its ID is that
	// user's. A message for a contact is then never sent to a chat with another ID
	// (ResolvePluginChannelTarget).
	DirectOnly bool
}

var (
	pluginChannelsMu sync.RWMutex
	pluginChannels   = map[string]*pluginChannelEntry{}
	pluginProtocols  = map[string]string{}

	defaultPluginChannels = map[string]*pluginChannelEntry{
		"slack":    {channelID: "slack", protocols: []string{"slack"}},
		"line":     {channelID: "line", protocols: []string{"line", "line_user"}},
		"whatsapp": {channelID: "whatsapp", protocols: []string{"whatsapp", "whatsapp_user"}},
		"wechat":   {channelID: "wechat", protocols: []string{"wechat", "wechat_user"}},
		"discord":  {channelID: "discord", protocols: []string{"discord", "discord_user"}},
		"x":        {channelID: "x", protocols: []string{"x", "x_user"}, directOnly: true},
		"telegram": {channelID: "telegram", protocols: []string{"tg"}},
		"bluesky":  {channelID: "bluesky", protocols: []string{"bluesky", "bluesky_user"}, directOnly: true},
		"lark":     {channelID: "lark", protocols: []string{"lark", "lark_user"}},
		"mixin":    {channelID: "mixin", protocols: []string{"mixin"}},
	}
	defaultPluginProtocols = map[string]string{
		"slack":         "slack",
		"line":          "line",
		"line_user":     "line",
		"whatsapp":      "whatsapp",
		"whatsapp_user": "whatsapp",
		"wechat":        "wechat",
		"wechat_user":   "wechat",
		"discord":       "discord",
		"discord_user":  "discord",
		"x":             "x",
		"x_user":        "x",
		"tg":            "telegram",
		"bluesky":       "bluesky",
		"bluesky_user":  "bluesky",
		"lark":          "lark",
		"lark_user":     "lark",
		"mixin":         "mixin",
	}
)

// RegisterPluginChannel registers a running or installed plugin channel and its contact/chat ID
// protocols (e.g. "discord", "discord_user"). Calling the returned function unregisters it.
func RegisterPluginChannel(channelID string, protocols []string) func() {
	return RegisterPluginChannelWith(channelID, protocols, PluginChannelOptions{})
}

// RegisterPluginChannelWith is RegisterPluginChannel for a channel described by opts.
func RegisterPluginChannelWith(channelID string, protocols []string, opts PluginChannelOptions) func() {
	channelID = strings.ToLower(strings.TrimSpace(channelID))
	if channelID == "" {
		return func() {}
	}
	var cleaned []string
	seen := map[string]bool{}
	for _, raw := range protocols {
		p := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ":")
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		cleaned = append(cleaned, p)
	}
	if len(cleaned) == 0 {
		cleaned = []string{channelID}
	}

	entry := &pluginChannelEntry{channelID: channelID, protocols: cleaned, directOnly: opts.DirectOnly}
	pluginChannelsMu.Lock()
	pluginChannels[channelID] = entry
	for _, p := range cleaned {
		pluginProtocols[p] = channelID
	}
	pluginChannelsMu.Unlock()

	return func() {
		pluginChannelsMu.Lock()
		defer pluginChannelsMu.Unlock()
		if pluginChannels[channelID] == entry {
			delete(pluginChannels, channelID)
			for _, p := range cleaned {
				if pluginProtocols[p] == channelID {
					delete(pluginProtocols, p)
				}
			}
		}
	}
}

// IsPluginChannel reports whether channelID is currently registered as a plugin channel.
func IsPluginChannel(channelID string) bool {
	channelID = strings.ToLower(strings.TrimSpace(channelID))
	if channelID == "" {
		return false
	}
	pluginChannelsMu.RLock()
	_, ok := pluginChannels[channelID]
	pluginChannelsMu.RUnlock()
	if ok {
		return true
	}
	_, ok = defaultPluginChannels[channelID]
	return ok
}

// LookupPluginChannelByProtocol maps a contact/chat ID protocol prefix (without ':') to a plugin channel ID.
func LookupPluginChannelByProtocol(protocol string) (string, bool) {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		return "", false
	}
	pluginChannelsMu.RLock()
	ch, ok := pluginProtocols[protocol]
	pluginChannelsMu.RUnlock()
	if ok {
		return ch, true
	}
	ch, ok = defaultPluginProtocols[protocol]
	return ch, ok
}

// HasPluginChannelTarget reports whether contact carries a ContactID targeting channelID.
func HasPluginChannelTarget(channelID string, contact Contact) bool {
	protocol, id, ok := refid.Parse(strings.TrimSpace(contact.ContactID))
	if !ok || strings.TrimSpace(id) == "" {
		return false
	}
	ch, exists := LookupPluginChannelByProtocol(protocol)
	return exists && ch == strings.ToLower(strings.TrimSpace(channelID))
}

// ResolvePluginChannelTarget returns the full "<protocol>:<id>" target to hand to a plugin channel's
// live sender, keeping the protocol prefix so the plugin can tell channel IDs from user IDs: the
// chat_id hint when given, else the contact.
//
// A message for a saved contact does not go to somebody else. A hint that names a user must name
// this contact; and on a channel without group chats, where a chat is the conversation with one
// user, so must every hint. (On a channel with group chats a chat's ID is not a user's, and the
// hint is the group to write in.)
func ResolvePluginChannelTarget(channelID string, contact Contact, chatIDHint, contactIDHint string) (string, error) {
	channelID = strings.ToLower(strings.TrimSpace(channelID))
	for i, candidate := range []string{chatIDHint, contactIDHint, contact.ContactID} {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" {
			continue
		}
		protocol, id, ok := refid.Parse(trimmed)
		if !ok || strings.TrimSpace(id) == "" {
			return "", fmt.Errorf("invalid %s target %q", channelID, trimmed)
		}
		ch, exists := LookupPluginChannelByProtocol(protocol)
		if !exists || ch != channelID {
			return "", fmt.Errorf("target %q does not belong to channel %s", trimmed, channelID)
		}
		id = strings.TrimSpace(id)
		if isHint := i == 0; isHint && !contact.Synthetic && !pluginChatIsContacts(channelID, contact, protocol, id) {
			return "", fmt.Errorf("%s chat_id %q is not this contact's (%s)", channelID, trimmed, strings.TrimSpace(contact.ContactID))
		}
		return protocol + ":" + id, nil
	}
	return "", fmt.Errorf("%s target is unavailable for contact_id=%s", channelID, contact.ContactID)
}

// pluginChatIsContacts reports whether the chat "<protocol>:<id>" of a plugin channel may be
// written to for contact: it is not known to be somebody else's.
func pluginChatIsContacts(channelID string, contact Contact, protocol, id string) bool {
	namesUser := strings.HasSuffix(protocol, "_user") && protocol == PluginChannelUserProtocol(channelID)
	if !namesUser && !pluginChannelDirectOnly(channelID) {
		return true
	}
	contactProtocol, contactID, ok := refid.Parse(strings.TrimSpace(contact.ContactID))
	if ch, exists := LookupPluginChannelByProtocol(contactProtocol); !ok || !exists || ch != channelID {
		// Not a contact of this channel: nothing says whose chat it is.
		return true
	}
	contactID = strings.TrimSpace(contactID)
	if id == contactID || (contact.PluginUserID != "" && id == strings.TrimSpace(contact.PluginUserID)) {
		return true
	}
	// A contact written by username ("<protocol>:@<username>") is also named without the "@".
	return strings.HasPrefix(contactID, "@") && NormalizePluginChannelUsername(id) == NormalizePluginChannelUsername(contactID)
}

// pluginChannelDirectOnly reports whether the channel is registered without group chats.
func pluginChannelDirectOnly(channelID string) bool {
	pluginChannelsMu.RLock()
	defer pluginChannelsMu.RUnlock()
	entry := pluginChannels[channelID]
	if entry == nil {
		entry = defaultPluginChannels[channelID]
	}
	return entry != nil && entry.directOnly
}

// pluginChannelProtocols returns the contact protocols of a plugin channel, as registered.
func pluginChannelProtocols(channelID string) []string {
	channelID = strings.ToLower(strings.TrimSpace(channelID))
	if channelID == "" {
		return nil
	}
	pluginChannelsMu.RLock()
	defer pluginChannelsMu.RUnlock()
	entry := pluginChannels[channelID]
	if entry == nil {
		entry = defaultPluginChannels[channelID]
	}
	if entry == nil {
		return nil
	}
	return append([]string(nil), entry.protocols...)
}

// PluginChannelUserProtocol is the protocol a plugin channel's users are recorded under: its
// "*_user" protocol, else its first.
func PluginChannelUserProtocol(channelID string) string {
	protocols := pluginChannelProtocols(channelID)
	for _, p := range protocols {
		if strings.HasSuffix(p, "_user") {
			return p
		}
	}
	if len(protocols) > 0 {
		return protocols[0]
	}
	return ""
}

// NormalizePluginChannelUsername is a sender's username as a contact ID has it: without "@", in
// lower case.
func NormalizePluginChannelUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(username), "@")))
}

// PluginChannelUsernameContactID is the contact ID a person may write a contact under before the
// service's ID of the user is known: "<user protocol>:@<username>". It is empty without a username.
func PluginChannelUsernameContactID(channelID, username string) string {
	protocol := PluginChannelUserProtocol(channelID)
	username = NormalizePluginChannelUsername(username)
	if protocol == "" || username == "" {
		return ""
	}
	return protocol + ":@" + username
}

// PluginChannelSenderContactIDs returns candidate contact IDs for an inbound sender on a plugin
// channel: "<user protocol>:<userID>" first, so audience lookup matches the recorded user contact,
// then "<user protocol>:@<username>" when the sender has a username, then the channel's other
// protocols with the user ID. The ID comes before the username because a username can change
// hands and an ID cannot.
func PluginChannelSenderContactIDs(channelID, userID, username string) []string {
	userID = strings.TrimSpace(userID)
	protocols := pluginChannelProtocols(channelID)
	if userID == "" || len(protocols) == 0 {
		return nil
	}
	userProtocol := PluginChannelUserProtocol(channelID)
	ids := []string{userProtocol + ":" + userID}
	if alias := PluginChannelUsernameContactID(channelID, username); alias != "" && alias != ids[0] {
		ids = append(ids, alias)
	}
	for _, p := range protocols {
		if p != userProtocol && strings.HasSuffix(p, "_user") {
			ids = append(ids, p+":"+userID)
		}
	}
	for _, p := range protocols {
		if p != userProtocol && !strings.HasSuffix(p, "_user") {
			ids = append(ids, p+":"+userID)
		}
	}
	return ids
}
