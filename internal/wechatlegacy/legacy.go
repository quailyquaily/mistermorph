// Package wechatlegacy keeps the settings of the retired Go WeChat runtime working now that
// WeChat is the built-in channel-wechat plugin: a bot that `morph wechat login` of an older
// version bound, whose token is in wechat.bot_token (or MISTER_MORPH_WECHAT_BOT_TOKEN) with
// wechat.bot_id and wechat.base_url beside it, is the plugin's while it has no bot token of its
// own.
//
// The three belong to one bot and are taken together: a plugin with a token of its own (a QR
// sign-in saved it, or its WECHAT_BOT_TOKEN variable gives it) takes nothing from the older keys.
// While the older token is the one in use, a bot ID or API host its owner saved for the plugin
// still comes first, so that what Settings shows and edits is what the channel runs with.
//
// Only the built-in plugin is given these settings: a plugin somebody installed never is.
package wechatlegacy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/configbootstrap"
	"github.com/quailyquaily/mistermorph/internal/configstore"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/secref"
)

const (
	// PluginName is the built-in plugin that is the WeChat channel.
	PluginName = "channel-wechat"
	// ChannelID is the channel it provides.
	ChannelID = "wechat"

	// TokenField, BotIDField and BaseURLField are the plugin's settings a sign-in writes.
	TokenField   = "bot_token"
	BotIDField   = "bot_id"
	BaseURLField = "base_url"

	// TokenEnv is the variable the Go runtime read the bot token from.
	TokenEnv = "MISTER_MORPH_WECHAT_BOT_TOKEN"

	// DefaultBaseURL is the iLink API host a bot uses when its sign-in named none.
	DefaultBaseURL = "https://ilinkai.weixin.qq.com"
)

// Reader is the part of the config the legacy keys are read from (a viper).
type Reader interface {
	Get(key string) any
	GetString(key string) string
}

// configValue is wechat.<key> as the config itself has it (its file, or a value set on it), and
// not as an environment variable stands in for it: the "wechat" map is read whole, which the
// automatic environment does not reach into.
func configValue(r Reader, key string) string {
	if r == nil {
		return ""
	}
	section, _ := r.Get(ChannelID).(map[string]any)
	if value, ok := section[key]; ok && value != nil {
		if text, isText := value.(string); isText {
			return strings.TrimSpace(text)
		}
		return strings.TrimSpace(fmt.Sprint(value))
	}
	return ""
}

func text(r Reader, key string) string {
	if value := configValue(r, key); value != "" {
		return value
	}
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.GetString(ChannelID + "." + key))
}

// BotToken is the bot token as the Go runtime was given it: wechat.bot_token from the config,
// then MISTER_MORPH_WECHAT_BOT_TOKEN; "" when it has none.
func BotToken(r Reader) string {
	if token := text(r, TokenField); token != "" {
		return token
	}
	return strings.TrimSpace(os.Getenv(TokenEnv))
}

// EnvToken is the bot token MISTER_MORPH_WECHAT_BOT_TOKEN gives, which no sign-out can clear.
func EnvToken() string {
	return strings.TrimSpace(os.Getenv(TokenEnv))
}

// IsBuiltin reports whether p is the built-in WeChat plugin, the only one the legacy settings are
// for. Neither a plugin of another name nor one installed or loaded from a folder under the name
// channel-wechat qualifies.
func IsBuiltin(p *plugins.Plugin) bool {
	return p != nil && p.Builtin && p.Name == PluginName && p.Channel != nil && p.Channel.ID == ChannelID
}

// legacyValues are the plugin settings the older keys give p, by the plugin's key: nothing when
// the plugin has a bot token of its own or the older keys have none, else the token with the bot
// ID and API host that belong to it. own are the settings the plugin's owner gave a value
// (plugins.Store.OwnConfigKeys): a bot ID or API host among them is left as it is.
func legacyValues(r Reader, own map[string]bool) map[string]string {
	if own[TokenField] {
		return nil
	}
	token := BotToken(r)
	if token == "" {
		return nil
	}
	values := map[string]string{TokenField: token}
	if !own[BotIDField] {
		// The bot ID is the older bot's or none: never one a default or another sign-in left.
		values[BotIDField] = text(r, BotIDField)
	}
	if !own[BaseURLField] {
		base := strings.TrimRight(text(r, BaseURLField), "/")
		if base == "" {
			base = DefaultBaseURL
		}
		values[BaseURLField] = base
	}
	return values
}

// Apply gives the built-in WeChat plugin the older bot when it has no bot token of its own.
// values, secrets and missing are what plugins.Store.ResolveRuntimeConfig returned for p; it
// returns the secrets to redact and the required settings still missing. Any other plugin is left
// as it is.
func Apply(r Reader, store *plugins.Store, p *plugins.Plugin, values map[string]any, secrets, missing []string) ([]string, []string) {
	if !IsBuiltin(p) || values == nil {
		return secrets, missing
	}
	legacy := legacyValues(r, store.OwnConfigKeys(p))
	if len(legacy) == 0 {
		return secrets, missing
	}
	for key, value := range legacy {
		values[key] = value
	}
	secrets = append(secrets, legacy[TokenField])
	var still []string
	for _, key := range missing {
		if key != TokenField {
			still = append(still, key)
		}
	}
	return secrets, still
}

// ConfigFallback is the settings of the built-in WeChat plugin p that the older keys give: what a
// settings page lists as set, the bot ID and API host with their values, though the plugin's own
// configuration does not hold them (plugins.HTTPHandlerOptions.ConfigFallback). Nil for any other
// plugin, and when the plugin has a bot token of its own.
func ConfigFallback(r Reader, store *plugins.Store, p *plugins.Plugin) map[string]any {
	if !IsBuiltin(p) {
		return nil
	}
	legacy := legacyValues(r, store.OwnConfigKeys(p))
	if len(legacy) == 0 {
		return nil
	}
	out := make(map[string]any, len(legacy))
	for key, value := range legacy {
		if value != "" {
			out[key] = value
		}
	}
	return out
}

// LoadPlugin loads the built-in channel-wechat plugin from the store. It never loads a local
// folder or a non-built-in plugin installed under the same name.
func LoadPlugin(store *plugins.Store) (*plugins.Plugin, error) {
	if store == nil {
		return nil, fmt.Errorf("the built-in %s plugin is not available", PluginName)
	}
	p, err := store.LoadBuiltin(PluginName)
	if err != nil {
		return nil, err
	}
	if p.ChannelProblem != "" {
		return nil, fmt.Errorf("plugin %q has an invalid channel specification: %s", p.Name, p.ChannelProblem)
	}
	if !IsBuiltin(p) {
		return nil, fmt.Errorf("plugin %q does not provide the %s channel", p.Name, ChannelID)
	}
	return p, nil
}

// ClearConfig removes the older bot from the config file at configPath: wechat.bot_token,
// wechat.bot_id and wechat.base_url, and the token a ${secret:...} reference there kept in the
// system keyring. A sign-out runs it, so that the bot an older version bound does not come back
// as the plugin's once the plugin's own token is cleared. It reports whether the config was
// written: one that has none of the keys is not. MISTER_MORPH_WECHAT_BOT_TOKEN is the
// environment's to unset.
func ClearConfig(ctx context.Context, configPath string, store secref.OSStore) (bool, error) {
	configPath = strings.TrimSpace(configPath)
	if configPath == "" {
		return false, nil
	}
	data, err := configstore.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	doc, err := configbootstrap.LoadDocumentBytes(data)
	if err != nil {
		return false, err
	}
	root, err := configbootstrap.DocumentMapping(doc)
	if err != nil {
		return false, err
	}
	node := configbootstrap.FindMappingValue(root, ChannelID)
	if node == nil {
		return false, nil
	}
	previous, found := "", false
	for _, key := range []string{TokenField, BotIDField, BaseURLField} {
		existing := configbootstrap.FindMappingValue(node, key)
		if existing == nil {
			continue
		}
		found = true
		if key == TokenField {
			previous = existing.Value
		}
		configbootstrap.SetOrDeleteMappingScalar(node, key, "")
	}
	if !found {
		return false, nil
	}
	serialized, err := configbootstrap.MarshalDocument(doc)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return false, err
	}
	if err := configstore.WriteFileBy(configPath, serialized, configstore.ByLogin); err != nil {
		return false, err
	}
	if ref, ok := secref.ParseSingleRef(strings.TrimSpace(previous)); ok && ref.Kind == secref.RefKindOS && store != nil {
		secref.DeleteOSSecrets(ctx, store, []string{ref.SecretID})
	}
	return true, nil
}
