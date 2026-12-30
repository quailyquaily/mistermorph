// Package whatsapplegacy keeps the settings of the Go WhatsApp runtime working now that WhatsApp
// is the built-in channel-whatsapp plugin: an API key in whatsapp.api_token, or in
// MISTER_MORPH_WHATSAPP_API_TOKEN, is the plugin's when it has none of its own.
package whatsapplegacy

import (
	"fmt"
	"os"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

const (
	// PluginName is the built-in plugin that is the WhatsApp channel.
	PluginName = "channel-whatsapp"
	// ChannelID is the channel it provides.
	ChannelID = "whatsapp"
	// TokenField is the plugin's setting that holds the agent's API key.
	TokenField = "api_token"
	// TokenConfigKey and TokenEnv are where the Go runtime read the API key.
	TokenConfigKey = "whatsapp.api_token"
	TokenEnv       = "MISTER_MORPH_WHATSAPP_API_TOKEN"
)

// Reader reads the agent's config (viper).
type Reader interface {
	GetString(string) string
}

// APIToken is the API key as the Go runtime was given it: whatsapp.api_token, which the
// environment variable stands in for; "" when neither is set.
func APIToken(r Reader) string {
	if r != nil {
		if token := strings.TrimSpace(r.GetString(TokenConfigKey)); token != "" {
			return token
		}
	}
	return strings.TrimSpace(os.Getenv(TokenEnv))
}

// Apply gives a WhatsApp channel plugin the older API key when it has none of its own (saved in
// its settings, or in its environment variable): values gets it, secrets names it for redaction,
// and missing no longer lists the field. A plugin of another channel is left as it is.
func Apply(r Reader, p *plugins.Plugin, values map[string]any, secrets, missing []string) ([]string, []string) {
	if p == nil || p.Channel == nil || p.Channel.ID != ChannelID || values == nil {
		return secrets, missing
	}
	if own, _ := values[TokenField].(string); strings.TrimSpace(own) != "" {
		return secrets, missing
	}
	token := APIToken(r)
	if token == "" {
		return secrets, missing
	}
	values[TokenField] = token
	secrets = append(secrets, token)
	kept := missing[:0:0]
	for _, key := range missing {
		if key != TokenField {
			kept = append(kept, key)
		}
	}
	return secrets, kept
}

// FallbackKeys are the plugin's settings the older API key stands in for, for a page that lists
// which settings are set (plugins.HTTPHandlerOptions.ConfigFallback).
func FallbackKeys(r Reader, p *plugins.Plugin) []string {
	if p == nil || p.Channel == nil || p.Channel.ID != ChannelID || APIToken(r) == "" {
		return nil
	}
	return []string{TokenField}
}

// LoadPlugin loads the plugin that is the WhatsApp channel from the store: the built-in one, or
// one a person installed under its name.
func LoadPlugin(store *plugins.Store) (*plugins.Plugin, error) {
	records, err := store.List()
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if !strings.EqualFold(record.Name, PluginName) {
			continue
		}
		if !record.Enabled {
			return nil, fmt.Errorf("plugin %q is disabled (enable it with `morph plugins enable %s`)", record.Name, record.Name)
		}
		p, err := store.Load(record)
		if err != nil {
			return nil, err
		}
		if p.ChannelProblem != "" {
			return nil, fmt.Errorf("plugin %q has an invalid channel specification: %s", p.Name, p.ChannelProblem)
		}
		if p.Channel == nil || p.Channel.ID != ChannelID {
			return nil, fmt.Errorf("plugin %q does not provide the %s channel", p.Name, ChannelID)
		}
		return p, nil
	}
	return nil, fmt.Errorf("the built-in %s plugin is not available", PluginName)
}
