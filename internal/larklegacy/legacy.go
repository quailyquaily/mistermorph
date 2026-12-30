// Package larklegacy keeps the settings of the retired Go Lark runtime working now that Lark /
// Feishu is the built-in channel-lark plugin: the lark.* config keys, and the
// MISTER_MORPH_LARK_APP_ID and MISTER_MORPH_LARK_APP_SECRET environment variables, fill each
// setting the plugin's own store leaves unset.
//
// The order is: the plugin's own value (saved in Settings > Channels or with `morph plugins
// config`, or its LARK_APP_ID / LARK_APP_SECRET variable), then the lark.* key as the config has
// it, then the MISTER_MORPH_LARK_* variable. Viper's automatic environment puts the variable
// before the config key when it is asked for "lark.app_id", so the key is read from the config's
// own "lark" map first. See docs/channels/lark.md.
//
// Only the built-in plugin is given these settings: a plugin somebody installed never is.
package larklegacy

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

const (
	// PluginName is the built-in plugin that is the Lark / Feishu channel.
	PluginName = "channel-lark"
	// ChannelID is the channel it provides.
	ChannelID = "lark"

	// AppIDField and AppSecretField are the plugin's settings that hold the app's credentials.
	AppIDField     = "app_id"
	AppSecretField = "app_secret"

	// AppIDEnv and AppSecretEnv are the variables the Go runtime read the credentials from.
	AppIDEnv     = "MISTER_MORPH_LARK_APP_ID"
	AppSecretEnv = "MISTER_MORPH_LARK_APP_SECRET"

	// DefaultBaseURL is the Feishu Open API; Lark's is https://open.larksuite.com/open-apis.
	DefaultBaseURL = "https://open.feishu.cn/open-apis"
)

// Reader is the part of the config the legacy keys are read from (a viper).
type Reader interface {
	Get(key string) any
	IsSet(key string) bool
	GetString(key string) string
	GetStringSlice(key string) []string
	GetBool(key string) bool
	GetInt(key string) int
	GetFloat64(key string) float64
	GetDuration(key string) time.Duration
}

// TokenReader is the part of the config a legacy credential is read from.
type TokenReader interface {
	Get(key string) any
	GetString(key string) string
}

// ConfigReader is the part of the config the plugin's settings are read from: the credentials,
// and lark.allowed_chat_ids, lark.group_trigger_mode and lark.base_url.
type ConfigReader interface {
	TokenReader
	GetStringSlice(key string) []string
}

// configValue is lark.<key> as the config itself has it (its file, or a value set on it), and
// not as an environment variable stands in for it: the "lark" map is read whole, which the
// automatic environment does not reach into.
func configValue(r TokenReader, key string) string {
	if r == nil {
		return ""
	}
	text := func(value any) string {
		if value == nil {
			return ""
		}
		if text, isText := value.(string); isText {
			return strings.TrimSpace(text)
		}
		return strings.TrimSpace(fmt.Sprint(value))
	}
	// A snapshot of the settings holds the variable's value in its "lark" map; it keeps what the
	// config had beside it (agentsettings.ReaderSnapshot).
	if kept, ok := r.(interface{ ConfigValue(string) (any, bool) }); ok {
		value, _ := kept.ConfigValue("lark." + key)
		return text(value)
	}
	section, _ := r.Get("lark").(map[string]any)
	return text(section[key])
}

// credential is a credential of the Go runtime: lark.<key> from the config, then the environment
// variable. A reader that no longer tells the two apart gives whichever it kept.
func credential(r TokenReader, key, env string) string {
	if value := configValue(r, key); value != "" {
		return value
	}
	fromEnv := strings.TrimSpace(os.Getenv(env))
	if r != nil {
		if value := strings.TrimSpace(r.GetString("lark." + key)); value != "" && value != fromEnv {
			return value
		}
	}
	return fromEnv
}

// AppID is the app ID as the Go runtime was given it; "" when it has none.
func AppID(r TokenReader) string { return credential(r, AppIDField, AppIDEnv) }

// AppSecret is the app secret as the Go runtime was given it; "" when it has none.
func AppSecret(r TokenReader) string { return credential(r, AppSecretField, AppSecretEnv) }

// IsBuiltin reports whether p is the built-in Lark plugin, the only one the legacy settings are
// for.
func IsBuiltin(p *plugins.Plugin) bool {
	return p != nil && p.Builtin && p.Name == PluginName && p.Channel != nil && p.Channel.ID == ChannelID
}

// legacyValues are the plugin settings the legacy keys give, by the plugin's key, and which of
// them are secrets.
func legacyValues(r ConfigReader) (values map[string]string, secrets map[string]bool) {
	values = map[string]string{}
	secrets = map[string]bool{AppSecretField: true}
	put := func(key, value string) {
		if value = strings.TrimSpace(value); value != "" {
			values[key] = value
		}
	}
	put(AppIDField, AppID(r))
	put(AppSecretField, AppSecret(r))
	if r == nil {
		return values, secrets
	}
	var chats []string
	for _, item := range r.GetStringSlice("lark.allowed_chat_ids") {
		if item = strings.TrimSpace(item); item != "" {
			chats = append(chats, item)
		}
	}
	put("allowed_chat_ids", strings.Join(chats, ","))
	switch mode := strings.ToLower(strings.TrimSpace(r.GetString("lark.group_trigger_mode"))); mode {
	case "strict", "smart", "talkative":
		put("group_trigger_mode", mode)
	}
	put("base_url", r.GetString("lark.base_url"))
	return values, secrets
}

// fallbackValues are the settings a run of the built-in Lark plugin p takes from the legacy keys:
// those the plugin has no value of its own for, by the plugin's key, and which of them are
// secrets. It is what a run is given (Apply) and what a settings page shows (ConfigFallback), so
// the two cannot differ. Nil for any other plugin.
func fallbackValues(r ConfigReader, store *plugins.Store, p *plugins.Plugin) (values map[string]string, secrets map[string]bool) {
	if !IsBuiltin(p) {
		return nil, nil
	}
	own := store.OwnConfigKeys(p)
	legacy, isSecret := legacyValues(r)
	// lark.group_trigger_mode always has a registered default, so when it was not explicitly
	// configured it applies only to a Lark still running on a legacy app secret. An explicitly
	// configured legacy lark.group_trigger_mode still applies unless the plugin sets
	// group_trigger_mode itself.
	if (own[AppSecretField] || legacy[AppSecretField] == "") && !explicitLegacyGroupMode(r, legacy["group_trigger_mode"]) {
		delete(legacy, "group_trigger_mode")
	}
	for key := range legacy {
		if own[key] {
			delete(legacy, key)
		}
	}
	return legacy, isSecret
}

// Apply gives the built-in Lark plugin the legacy settings for each setting it has none of its
// own for. values, secrets and missing are what plugins.Store.ResolveRuntimeConfig returned for p;
// it returns the secrets to redact and the required settings still missing. Any other plugin is
// left as it is.
func Apply(r Reader, store *plugins.Store, p *plugins.Plugin, values map[string]any, secrets, missing []string) ([]string, []string) {
	if !IsBuiltin(p) || values == nil {
		return secrets, missing
	}
	var reader ConfigReader
	if r != nil {
		reader = r
	}
	legacy, isSecret := fallbackValues(reader, store, p)
	for key, value := range legacy {
		values[key] = value
		if isSecret[key] {
			secrets = append(secrets, value)
		}
	}
	var still []string
	for _, key := range missing {
		if value, ok := values[key].(string); ok && strings.TrimSpace(value) != "" {
			continue
		}
		still = append(still, key)
	}
	return secrets, still
}

func explicitLegacyGroupMode(r ConfigReader, mode string) bool {
	if r == nil || mode == "" {
		return false
	}
	if ic, ok := r.(interface{ InConfig(string) bool }); ok && ic.InConfig("lark.group_trigger_mode") {
		return true
	}
	if strings.TrimSpace(os.Getenv("MISTER_MORPH_LARK_GROUP_TRIGGER_MODE")) != "" {
		return true
	}
	return mode != configdefaults.DefaultGroupTriggerMode
}

// ConfigFallback is the settings of the built-in Lark plugin p that its owner has not saved and
// the legacy lark.* keys in r (or the MISTER_MORPH_LARK_* variables) give, with the values a run
// uses: what a settings page shows, and lets its reader change, though the plugin's own
// configuration does not hold it (plugins.HTTPHandlerOptions.ConfigFallback). The app secret is
// among them; the page lists a secret as set and never shows it. Nil for any other plugin.
func ConfigFallback(store *plugins.Store, p *plugins.Plugin, r ConfigReader) map[string]any {
	legacy, _ := fallbackValues(r, store, p)
	if len(legacy) == 0 {
		return nil
	}
	out := make(map[string]any, len(legacy))
	for key, value := range legacy {
		out[key] = value
	}
	return out
}

// FallbackKeys are the plugin's settings a legacy key or variable stands in for, in the order the
// plugin declares them, for a page that lists which settings are set
// (plugins.HTTPHandlerOptions.LegacyConfigKeys): every setting ConfigFallback gives a value for.
func FallbackKeys(r ConfigReader, store *plugins.Store, p *plugins.Plugin) []string {
	legacy, _ := fallbackValues(r, store, p)
	if len(legacy) == 0 {
		return nil
	}
	var keys []string
	for _, field := range p.Config {
		if _, ok := legacy[field.Key]; ok {
			keys = append(keys, field.Key)
		}
	}
	return keys
}

// Resolved is the built-in plugin with the settings a run uses.
type Resolved struct {
	Plugin  *plugins.Plugin
	Values  map[string]any
	Secrets []string
	// Missing are the required settings that have no value anywhere.
	Missing []string
}

// Resolve loads the built-in Lark plugin from the store, and nothing else under its name or its
// channel, with its settings and the legacy ones behind them.
func Resolve(r Reader, store *plugins.Store) (Resolved, error) {
	p, err := store.LoadBuiltin(PluginName)
	if err != nil {
		return Resolved{}, err
	}
	if p.ChannelProblem != "" {
		return Resolved{}, fmt.Errorf("plugin %q has an invalid channel specification: %s", p.Name, p.ChannelProblem)
	}
	if !IsBuiltin(p) {
		return Resolved{}, fmt.Errorf("plugin %q does not provide the %s channel", p.Name, ChannelID)
	}
	values, secrets, missing, err := store.ResolveRuntimeConfig(context.Background(), p)
	if err != nil {
		return Resolved{}, err
	}
	secrets, missing = Apply(r, store, p, values, secrets, missing)
	return Resolved{Plugin: p, Values: values, Secrets: secrets, Missing: missing}, nil
}

// Credentials are what a call of the Open API is made with.
type Credentials struct {
	AppID     string
	AppSecret string
	BaseURL   string
}

// SendCredentials are the app's credentials and the Open API address a one-shot send or a chat
// lookup uses when no Lark channel runs in this process: the built-in plugin's own, then the
// legacy ones. stateDir is the agent's state folder; the credentials are "" when none are
// configured.
func SendCredentials(r Reader, stateDir string) Credentials {
	creds := Credentials{AppID: AppID(r), AppSecret: AppSecret(r), BaseURL: DefaultBaseURL}
	if r != nil {
		if legacy := strings.TrimSpace(r.GetString("lark.base_url")); legacy != "" {
			creds.BaseURL = legacy
		}
	}
	if strings.TrimSpace(stateDir) == "" {
		return creds
	}
	resolved, err := Resolve(r, plugins.NewStore(stateDir))
	if err != nil {
		return creds
	}
	text := func(key, fallback string) string {
		if value, _ := resolved.Values[key].(string); strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		return fallback
	}
	return Credentials{
		AppID:     text(AppIDField, creds.AppID),
		AppSecret: text(AppSecretField, creds.AppSecret),
		BaseURL:   text("base_url", creds.BaseURL),
	}
}

// OwnSendCredentials are the credentials and Open API address the built-in plugin is set up with
// itself (saved in its settings, or its LARK_APP_ID / LARK_APP_SECRET variables), each "" when it
// has none: what comes before the legacy lark.* keys for a send made long after the config was
// read, when the plugin's settings may have been saved since.
func OwnSendCredentials(stateDir string) Credentials {
	if strings.TrimSpace(stateDir) == "" {
		return Credentials{}
	}
	store := plugins.NewStore(stateDir)
	p, err := store.LoadBuiltin(PluginName)
	if err != nil || !IsBuiltin(p) || p.ChannelProblem != "" {
		return Credentials{}
	}
	values, _, _, err := store.ResolveRuntimeConfig(context.Background(), p)
	if err != nil {
		return Credentials{}
	}
	own := store.OwnConfigKeys(p)
	text := func(key string) string {
		if !own[key] {
			return ""
		}
		value, _ := values[key].(string)
		return strings.TrimSpace(value)
	}
	return Credentials{AppID: text(AppIDField), AppSecret: text(AppSecretField), BaseURL: text("base_url")}
}

// Settings are the lark.* keys as a program that embeds the runtime reads them: the plugin
// settings they stand for, by the plugin's key (the credentials among them), and the run's.
type Settings struct {
	Values map[string]string
	Run    RunSettings
}

// SettingsFrom reads the lark.* keys of r.
func SettingsFrom(r Reader) Settings {
	values, _ := legacyValues(r)
	return Settings{Values: values, Run: RunSettingsFrom(r)}
}

// RunSettings are the legacy keys that configure the run and not the plugin: a zero value means
// the key is not set.
type RunSettings struct {
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	ServerListen                  string
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
	RecordUntriggered             bool
}

// RunSettingsFrom reads lark.task_timeout, lark.max_concurrency, lark.serve_listen,
// lark.addressing_confidence_threshold, lark.addressing_interject_threshold and
// lark.record_untriggered.
func RunSettingsFrom(r Reader) RunSettings {
	if r == nil {
		return RunSettings{}
	}
	return RunSettings{
		TaskTimeout:                   max(r.GetDuration("lark.task_timeout"), 0),
		MaxConcurrency:                max(r.GetInt("lark.max_concurrency"), 0),
		ServerListen:                  strings.TrimSpace(r.GetString("lark.serve_listen")),
		AddressingConfidenceThreshold: max(r.GetFloat64("lark.addressing_confidence_threshold"), 0),
		AddressingInterjectThreshold:  max(r.GetFloat64("lark.addressing_interject_threshold"), 0),
		RecordUntriggered:             r.GetBool("lark.record_untriggered"),
	}
}
