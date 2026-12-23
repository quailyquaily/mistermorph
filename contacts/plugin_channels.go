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
}

var (
	pluginChannelsMu sync.RWMutex
	pluginChannels   = map[string]*pluginChannelEntry{}
	pluginProtocols  = map[string]string{}

	defaultPluginChannels = map[string]*pluginChannelEntry{
		"discord": {channelID: "discord", protocols: []string{"discord", "discord_user"}},
		"x":       {channelID: "x", protocols: []string{"x", "x_user"}},
	}
	defaultPluginProtocols = map[string]string{
		"discord":      "discord",
		"discord_user": "discord",
		"x":            "x",
		"x_user":       "x",
	}
)

// RegisterPluginChannel registers a running or installed plugin channel and its contact/chat ID
// protocols (e.g. "discord", "discord_user"). Calling the returned function unregisters it.
func RegisterPluginChannel(channelID string, protocols []string) func() {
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

	entry := &pluginChannelEntry{channelID: channelID, protocols: cleaned}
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
// live sender, keeping the protocol prefix so the plugin can tell channel IDs from user IDs.
func ResolvePluginChannelTarget(channelID string, contact Contact, chatIDHint, contactIDHint string) (string, error) {
	channelID = strings.ToLower(strings.TrimSpace(channelID))
	for _, candidate := range []string{chatIDHint, contactIDHint, contact.ContactID} {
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
		return protocol + ":" + strings.TrimSpace(id), nil
	}
	return "", fmt.Errorf("%s target is unavailable for contact_id=%s", channelID, contact.ContactID)
}

// PluginChannelSenderContactIDs returns candidate contact IDs for an inbound sender on a plugin
// channel, preferring "*_user" protocols first so audience lookup matches the recorded user contact.
func PluginChannelSenderContactIDs(channelID, userID string) []string {
	channelID = strings.ToLower(strings.TrimSpace(channelID))
	userID = strings.TrimSpace(userID)
	if channelID == "" || userID == "" {
		return nil
	}
	pluginChannelsMu.RLock()
	entry := pluginChannels[channelID]
	if entry == nil {
		entry = defaultPluginChannels[channelID]
	}
	var protocols []string
	if entry != nil {
		protocols = append(protocols, entry.protocols...)
	}
	pluginChannelsMu.RUnlock()
	if len(protocols) == 0 {
		return nil
	}
	var ids []string
	for _, p := range protocols {
		if strings.HasSuffix(p, "_user") {
			ids = append(ids, p+":"+userID)
		}
	}
	for _, p := range protocols {
		if !strings.HasSuffix(p, "_user") {
			ids = append(ids, p+":"+userID)
		}
	}
	return ids
}
