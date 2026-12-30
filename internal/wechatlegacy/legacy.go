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
	"errors"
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

	// PluginTokenEnv is the variable the plugin's manifest reads the bot token from.
	PluginTokenEnv = "WECHAT_BOT_TOKEN"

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

// EnvTokens are the environment variables that give a bot token now, the plugin's
// (WECHAT_BOT_TOKEN) and the Go runtime's (MISTER_MORPH_WECHAT_BOT_TOKEN): a sign-out cannot clear
// them, and the bot they name is the channel's again at its next start.
func EnvTokens() []string {
	var set []string
	for _, name := range []string{PluginTokenEnv, TokenEnv} {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			set = append(set, name)
		}
	}
	return set
}

// EnvNotice is what a sign-out says of the bot tokens the environment still gives; "" when it
// gives none.
func EnvNotice() string {
	set := EnvTokens()
	switch len(set) {
	case 0:
		return ""
	case 1:
		return set[0] + " is still set in the environment: unset it to keep the bot disconnected."
	}
	return strings.Join(set, " and ") + " are still set in the environment: unset them to keep the bot disconnected."
}

// ErrEnvToken is the error of a sign-out that cleared what is saved while the environment still
// gives a bot token.
var ErrEnvToken = errors.New("the WeChat bot is not disconnected")

// SignOut finishes a sign-out of the plugin p, once the plugin's own settings are cleared
// (plugins.Store.LoginLogout): for the built-in WeChat plugin it removes the older bot from the
// config file at configPath too (ClearConfig), which would otherwise be the plugin's again at the
// next start. Every way of signing WeChat out runs it: `morph wechat logout`, `morph plugins login
// channel-wechat --logout`, and the sign-out routes of the Console and of a runtime. It reports
// whether the config was written; any other plugin is left as it is.
//
// r is the config as it was read, or nil. With no config file known (configPath "") there is
// nothing to remove, unless r still has a wechat.bot_token: then the sign-out is an error that
// says so, not one that only looks done.
func SignOut(ctx context.Context, p *plugins.Plugin, r Reader, configPath string, store secref.OSStore) (bool, error) {
	if !IsBuiltin(p) {
		return false, nil
	}
	if strings.TrimSpace(configPath) == "" {
		if configValue(r, TokenField) != "" {
			return false, fmt.Errorf("the plugin's own bot token was cleared, but the config file is not known: remove %s.%s from the config to keep the bot disconnected", ChannelID, TokenField)
		}
		return false, nil
	}
	return ClearConfig(ctx, configPath, store)
}

// SignOutOverHTTP is SignOut for a sign-out that can only answer done or failed (the Console's
// route, a runtime's): a bot token the environment still gives makes it an ErrEnvToken that names
// the variables, since "signed out" would not be true of the next start. The config is cleared
// all the same.
func SignOutOverHTTP(ctx context.Context, p *plugins.Plugin, r Reader, configPath string, store secref.OSStore) (bool, error) {
	changed, err := SignOut(ctx, p, r, configPath, store)
	if err != nil || !IsBuiltin(p) {
		return changed, err
	}
	if notice := EnvNotice(); notice != "" {
		return changed, fmt.Errorf("%w: the saved bot was removed, but %s", ErrEnvToken, notice)
	}
	return changed, nil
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
// written: one that has none of the keys is not. A token the environment gives (EnvTokens) is the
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
