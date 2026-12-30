// Package telegramlegacy keeps a Telegram bot that was set up before Telegram became the built-in
// channel-telegram plugin working: a setting its owner has not made in the plugin is taken from
// the telegram.* config keys and the environment variables the Go runtime read.
//
// For each setting the order is: the plugin's saved value, then the telegram.* key (which the
// config reader may itself fill from MISTER_MORPH_TELEGRAM_*), then, for the bot token,
// MISTER_MORPH_TELEGRAM_BOT_TOKEN and TELEGRAM_BOT_TOKEN. The bot token written in the config
// comes before the variables though the config reader puts its variables first: see configToken.
package telegramlegacy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

const (
	// PluginName is the built-in plugin that serves Telegram, and ChannelID the channel it serves.
	PluginName = "channel-telegram"
	ChannelID  = "telegram"

	// DefaultBaseURL is the Telegram Bot API.
	DefaultBaseURL = "https://api.telegram.org"

	keyBotToken         = "bot_token"
	keyAllowedChatIDs   = "allowed_chat_ids"
	keyGroupTriggerMode = "group_trigger_mode"
	keyPollTimeout      = "poll_timeout_seconds"
	keyBaseURL          = "base_url"

	envBotToken       = "MISTER_MORPH_TELEGRAM_BOT_TOKEN"
	envBotTokenLegacy = "TELEGRAM_BOT_TOKEN"

	minPollTimeoutSeconds = 1
	maxPollTimeoutSeconds = 60
)

// Reader reads config keys. A reader that also has GetStringSlice and GetDuration (viper has) is
// asked for telegram.allowed_chat_ids and telegram.poll_timeout with them.
type Reader interface {
	GetString(string) string
}

// IsPlugin reports whether p is the built-in Telegram channel plugin.
func IsPlugin(p *plugins.Plugin) bool {
	return p != nil && p.Name == PluginName && p.Channel != nil && p.Channel.ID == ChannelID
}

// ResolveRuntimeConfig is store.ResolveRuntimeConfig: the plugin's effective settings, its secret
// values and the required settings that are missing. For the Telegram channel plugin, a setting
// that is not saved in the plugin is taken from the legacy telegram.* keys in r, and a bot token
// found there is no longer missing.
func ResolveRuntimeConfig(ctx context.Context, store *plugins.Store, p *plugins.Plugin, r Reader) (map[string]any, []string, []string, error) {
	values, secrets, missing, err := store.ResolveRuntimeConfig(ctx, p)
	if err != nil || !IsPlugin(p) {
		return values, secrets, missing, err
	}
	saved, err := store.StoredConfig(ctx, p.Name, keyBotToken)
	if err != nil {
		return nil, nil, nil, err
	}
	fromEnv, _ := values[keyBotToken].(string)
	for key, value := range legacyValues(saved, r, fromEnv) {
		values[key] = value
	}
	token, _ := values[keyBotToken].(string)
	secrets = secrets[:0:0]
	if token != "" {
		secrets = append(secrets, token)
		kept := missing[:0:0]
		for _, key := range missing {
			if key != keyBotToken {
				kept = append(kept, key)
			}
		}
		missing = kept
	}
	return values, secrets, missing, nil
}

// Credentials is the bot token and API address to call the Telegram Bot API with when no Telegram
// channel runs in this process: the plugin's, else the legacy ones. The token is empty when none
// is set anywhere. The plugin's settings are read from the state folder r names (file_state_dir).
func Credentials(ctx context.Context, r Reader) (token, baseURL string) {
	saved := map[string]any{}
	if r != nil {
		stateDir := strings.TrimSpace(r.GetString("file_state_dir"))
		// A test that names no state folder is not given the settings of the person running it.
		if stateDir != "" || !testing.Testing() {
			store := plugins.NewStore(pathutil.ResolveStateDir(stateDir))
			if got, err := store.StoredConfig(ctx, PluginName, keyBotToken); err == nil {
				saved = got
			}
		}
	}
	values := legacyValues(saved, r, "")
	for key, value := range saved {
		if _, replaced := values[key]; !replaced {
			values[key] = value
		}
	}
	token = strings.TrimSpace(fmt.Sprint(valueOr(values[keyBotToken], "")))
	baseURL = strings.TrimRight(strings.TrimSpace(fmt.Sprint(valueOr(values[keyBaseURL], ""))), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return token, baseURL
}

// LegacyConfig is the plugin's settings as the legacy telegram.* keys in r and the environment
// give them, for a caller that runs the channel without the plugin's saved settings.
func LegacyConfig(r Reader) map[string]any {
	return legacyValues(nil, r, "")
}

// ConfigFallback is the settings of the Telegram channel plugin p that its owner has not saved
// and the legacy telegram.* keys in r (or the environment) give: what a settings page lists as set
// though the plugin's own configuration does not hold it. Nil for any other plugin.
func ConfigFallback(ctx context.Context, store *plugins.Store, p *plugins.Plugin, r Reader) map[string]any {
	if !IsPlugin(p) {
		return nil
	}
	saved, err := store.StoredConfig(ctx, p.Name)
	if err != nil {
		return nil
	}
	return legacyValues(saved, r, "")
}

// LoadPlugin loads the enabled plugin that serves the Telegram channel from store: the built-in
// one, unless its owner turned it off or installed another in its place.
func LoadPlugin(store *plugins.Store) (*plugins.Plugin, error) {
	records, err := store.List()
	if err != nil {
		return nil, err
	}
	for _, rec := range records {
		p, loadErr := store.Load(rec)
		if loadErr != nil || p.Channel == nil || p.Channel.ID != ChannelID {
			continue
		}
		if !rec.Enabled {
			return nil, fmt.Errorf("plugin %q is disabled (enable it with `plugins enable %s`)", rec.Name, rec.Name)
		}
		return p, nil
	}
	return nil, fmt.Errorf("no plugin serves the %q channel", ChannelID)
}

// legacyValues are the settings to take from the legacy keys: those not among saved that the
// legacy keys have a value for. fromEnv is the bot token the plugin's own environment variable
// (TELEGRAM_BOT_TOKEN: a plugin's setting cannot name a MISTER_MORPH_* variable) gave, which a
// telegram.bot_token key and MISTER_MORPH_TELEGRAM_BOT_TOKEN come before.
func legacyValues(saved map[string]any, r Reader, fromEnv string) map[string]any {
	out := map[string]any{}
	has := func(key string) bool { _, ok := saved[key]; return ok }

	if !has(keyBotToken) {
		token := configToken(r)
		for _, next := range []string{os.Getenv(envBotToken), fromEnv, os.Getenv(envBotTokenLegacy)} {
			if token == "" {
				token = strings.TrimSpace(next)
			}
		}
		if token != "" {
			out[keyBotToken] = token
		}
	}
	if r == nil {
		return out
	}
	if !has(keyAllowedChatIDs) {
		if ids := readList(r, "telegram.allowed_chat_ids"); len(ids) > 0 {
			out[keyAllowedChatIDs] = strings.Join(ids, ",")
		}
	}
	if !has(keyGroupTriggerMode) {
		switch mode := strings.ToLower(readString(r, "telegram.group_trigger_mode")); mode {
		case "strict", "smart", "talkative":
			out[keyGroupTriggerMode] = mode
		}
	}
	if !has(keyPollTimeout) {
		if seconds := int(readDuration(r, "telegram.poll_timeout") / time.Second); seconds > 0 {
			out[keyPollTimeout] = min(max(seconds, minPollTimeoutSeconds), maxPollTimeoutSeconds)
		}
	}
	if !has(keyBaseURL) {
		if baseURL := readString(r, "telegram.base_url"); baseURL != "" {
			out[keyBaseURL] = baseURL
		}
	}
	return out
}

// configToken is the bot token of the telegram.bot_token key. A reader that reads the
// environment by itself (viper with AutomaticEnv) answers GetString with
// MISTER_MORPH_TELEGRAM_BOT_TOKEN when that is set, whatever the config says: the token the
// config holds is then read from the config's own telegram section, which no variable stands for.
func configToken(r Reader) string {
	const key = "telegram.bot_token"
	token := readString(r, key)
	env := strings.TrimSpace(os.Getenv(envBotToken))
	if env == "" || token != env {
		return token
	}
	layered, ok := r.(interface {
		InConfig(string) bool
		Get(string) any
	})
	if !ok || !layered.InConfig(key) {
		// The variable alone gave it: it takes its place among the variables.
		return ""
	}
	section, _ := layered.Get("telegram").(map[string]any)
	if written, found := section["bot_token"]; found {
		return strings.TrimSpace(fmt.Sprint(valueOr(written, "")))
	}
	return token
}

func readString(r Reader, key string) string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.GetString(key))
}

func readList(r Reader, key string) []string {
	var raw []string
	if lister, ok := r.(interface{ GetStringSlice(string) []string }); ok {
		raw = lister.GetStringSlice(key)
	} else {
		raw = []string{r.GetString(key)}
	}
	var out []string
	for _, item := range raw {
		for _, part := range strings.FieldsFunc(item, func(c rune) bool { return c == ',' || c == ';' || c == ' ' || c == '\n' || c == '\t' }) {
			out = append(out, part)
		}
	}
	return out
}

func readDuration(r Reader, key string) time.Duration {
	if timed, ok := r.(interface{ GetDuration(string) time.Duration }); ok {
		return timed.GetDuration(key)
	}
	d, _ := time.ParseDuration(readString(r, key))
	return d
}

func valueOr(value any, fallback any) any {
	switch v := value.(type) {
	case nil:
		return fallback
	case json.Number:
		return v.String()
	default:
		return v
	}
}

// RunReader reads the legacy keys that shape how the channel is run.
type RunReader interface {
	Reader
	GetBool(string) bool
	GetInt(string) int
	GetFloat64(string) float64
	GetDuration(string) time.Duration
}

// RunSettings are the legacy telegram.* keys that are not settings of the plugin: they say how
// the channel is run. A field that is zero is not set, and the run's own default holds.
type RunSettings struct {
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
	RecordUntriggered             bool
	ServerListen                  string
}

// RunSettingsFromReader reads RunSettings from the telegram.* keys.
func RunSettingsFromReader(r RunReader) RunSettings {
	if r == nil {
		return RunSettings{}
	}
	return RunSettings{
		TaskTimeout:                   r.GetDuration("telegram.task_timeout"),
		MaxConcurrency:                r.GetInt("telegram.max_concurrency"),
		AddressingConfidenceThreshold: r.GetFloat64("telegram.addressing_confidence_threshold"),
		AddressingInterjectThreshold:  r.GetFloat64("telegram.addressing_interject_threshold"),
		RecordUntriggered:             r.GetBool("telegram.record_untriggered"),
		ServerListen:                  strings.TrimSpace(r.GetString("telegram.serve_listen")),
	}
}
