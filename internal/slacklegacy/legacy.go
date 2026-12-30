// Package slacklegacy keeps the settings of the retired Go Slack runtime working now that Slack
// is the built-in channel-slack plugin: the slack.* config keys, and the
// MISTER_MORPH_SLACK_BOT_TOKEN and MISTER_MORPH_SLACK_APP_TOKEN environment variables, fill each
// setting the plugin's own store leaves unset.
//
// The order is: the plugin's own value (saved in Settings > Channels or with `morph plugins
// config`, or its SLACK_BOT_TOKEN / SLACK_APP_TOKEN variable), then the slack.* key as the config
// has it, then the MISTER_MORPH_SLACK_* variable. Viper's automatic environment puts the variable
// before the config key when it is asked for "slack.bot_token", so the key is read from the
// config's own "slack" map first. See docs/channels/slack.md.
//
// Only the built-in plugin is given these settings: a plugin somebody installed never is.
package slacklegacy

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
	// PluginName is the built-in plugin that is the Slack channel.
	PluginName = "channel-slack"
	// ChannelID is the channel it provides.
	ChannelID = "slack"

	// BotTokenField and AppTokenField are the plugin's settings that hold the two tokens.
	BotTokenField = "bot_token"
	AppTokenField = "app_token"

	// BotTokenEnv and AppTokenEnv are the variables the Go runtime read the tokens from.
	BotTokenEnv = "MISTER_MORPH_SLACK_BOT_TOKEN"
	AppTokenEnv = "MISTER_MORPH_SLACK_APP_TOKEN"

	// DefaultBaseURL is the Slack Web API.
	DefaultBaseURL = "https://slack.com/api"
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

// TokenReader is the part of the config a legacy token is read from.
type TokenReader interface {
	Get(key string) any
	GetString(key string) string
}

// configValue is slack.<key> as the config itself has it (its file, or a value set on it), and
// not as an environment variable stands in for it: the "slack" map is read whole, which the
// automatic environment does not reach into.
func configValue(r TokenReader, key string) string {
	if r == nil {
		return ""
	}
	section, _ := r.Get("slack").(map[string]any)
	if value, ok := section[key]; ok && value != nil {
		if text, isText := value.(string); isText {
			return strings.TrimSpace(text)
		}
		return strings.TrimSpace(fmt.Sprint(value))
	}
	return ""
}

// secret is a token of the Go runtime: slack.<key> from the config, then the environment
// variable. A reader that no longer tells the two apart (a snapshot of the settings) gives
// whichever it kept.
func secret(r TokenReader, key, env string) string {
	if value := configValue(r, key); value != "" {
		return value
	}
	fromEnv := strings.TrimSpace(os.Getenv(env))
	if r != nil {
		if value := strings.TrimSpace(r.GetString("slack." + key)); value != "" && value != fromEnv {
			return value
		}
	}
	return fromEnv
}

// BotToken is the bot token as the Go runtime was given it; "" when it has none.
func BotToken(r TokenReader) string { return secret(r, BotTokenField, BotTokenEnv) }

// AppToken is the app-level token as the Go runtime was given it; "" when it has none.
func AppToken(r TokenReader) string { return secret(r, AppTokenField, AppTokenEnv) }

// IsBuiltin reports whether p is the built-in Slack plugin, the only one the legacy settings are
// for.
func IsBuiltin(p *plugins.Plugin) bool {
	return p != nil && p.Builtin && p.Name == PluginName && p.Channel != nil && p.Channel.ID == ChannelID
}

// legacyValues are the plugin settings the legacy keys give, by the plugin's key, and which of
// them are secrets.
func legacyValues(r Reader) (values map[string]string, secrets map[string]bool) {
	values = map[string]string{}
	secrets = map[string]bool{BotTokenField: true, AppTokenField: true}
	put := func(key, value string) {
		if value = strings.TrimSpace(value); value != "" {
			values[key] = value
		}
	}
	put(BotTokenField, BotToken(r))
	put(AppTokenField, AppToken(r))
	if r == nil {
		return values, secrets
	}
	list := func(key, legacy string) {
		var items []string
		for _, item := range r.GetStringSlice(legacy) {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
		put(key, strings.Join(items, ","))
	}
	list("allowed_team_ids", "slack.allowed_team_ids")
	list("allowed_channel_ids", "slack.allowed_channel_ids")
	switch mode := strings.ToLower(strings.TrimSpace(r.GetString("slack.group_trigger_mode"))); mode {
	case "strict", "smart", "talkative":
		put("group_trigger_mode", mode)
	}
	put("base_url", r.GetString("slack.base_url"))
	return values, secrets
}

// Apply gives the built-in Slack plugin the legacy settings for each setting it has none of its
// own for. values, secrets and missing are what plugins.Store.ResolveRuntimeConfig returned for p;
// it returns the secrets to redact and the required settings still missing. Any other plugin is
// left as it is.
func Apply(r Reader, store *plugins.Store, p *plugins.Plugin, values map[string]any, secrets, missing []string) ([]string, []string) {
	if !IsBuiltin(p) || values == nil {
		return secrets, missing
	}
	own := store.OwnConfigKeys(p)
	legacy, isSecret := legacyValues(r)
	// slack.group_trigger_mode always has a registered default ("talkative"), so when it was not
	// explicitly configured it applies only to a Slack still running on a legacy bot token. An
	// explicitly configured legacy slack.group_trigger_mode still applies unless the plugin sets
	// group_trigger_mode itself.
	if (own[BotTokenField] || legacy[BotTokenField] == "") && !explicitLegacyGroupMode(r, legacy["group_trigger_mode"]) {
		delete(legacy, "group_trigger_mode")
	}
	for key, value := range legacy {
		if own[key] {
			continue
		}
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

func explicitLegacyGroupMode(r Reader, mode string) bool {
	if r == nil || mode == "" {
		return false
	}
	if ic, ok := r.(interface{ InConfig(string) bool }); ok && ic.InConfig("slack.group_trigger_mode") {
		return true
	}
	if strings.TrimSpace(os.Getenv("MISTER_MORPH_SLACK_GROUP_TRIGGER_MODE")) != "" {
		return true
	}
	return mode != configdefaults.DefaultGroupTriggerMode
}

// FallbackKeys are the plugin's settings a legacy key or variable stands in for, for a page that
// lists which settings are set (plugins.HTTPHandlerOptions.ConfigFallback).
func FallbackKeys(r TokenReader, store *plugins.Store, p *plugins.Plugin) []string {
	if !IsBuiltin(p) {
		return nil
	}
	own := store.OwnConfigKeys(p)
	var keys []string
	for _, key := range []string{BotTokenField, AppTokenField} {
		if value := secret(r, key, map[string]string{BotTokenField: BotTokenEnv, AppTokenField: AppTokenEnv}[key]); value != "" && !own[key] {
			keys = append(keys, key)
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

// Resolve loads the built-in Slack plugin from the store, and nothing else under its name or its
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

// SendCredentials are the bot token and Web API address a one-shot send uses when no Slack
// channel runs in this process: the built-in plugin's own, then the legacy ones. stateDir is the
// agent's state folder; the token is "" when none is configured.
func SendCredentials(r Reader, stateDir string) (botToken, baseURL string) {
	botToken, baseURL = BotToken(r), DefaultBaseURL
	if r != nil {
		if legacy := strings.TrimSpace(r.GetString("slack.base_url")); legacy != "" {
			baseURL = legacy
		}
	}
	if strings.TrimSpace(stateDir) == "" {
		return botToken, baseURL
	}
	resolved, err := Resolve(r, plugins.NewStore(stateDir))
	if err != nil {
		return botToken, baseURL
	}
	if token, _ := resolved.Values[BotTokenField].(string); strings.TrimSpace(token) != "" {
		botToken = strings.TrimSpace(token)
	}
	if base, _ := resolved.Values["base_url"].(string); strings.TrimSpace(base) != "" {
		baseURL = strings.TrimSpace(base)
	}
	return botToken, baseURL
}

// Settings are the slack.* keys as a program that embeds the runtime reads them: the plugin
// settings they stand for, by the plugin's key (the tokens among them), and the run's.
type Settings struct {
	Values map[string]string
	Run    RunSettings
}

// SettingsFrom reads the slack.* keys of r.
func SettingsFrom(r Reader) Settings {
	values, _ := legacyValues(r)
	return Settings{Values: values, Run: RunSettingsFrom(r)}
}

// OwnSendCredentials are the bot token and Web API address the built-in plugin is set up with
// itself (saved in its settings, or its SLACK_BOT_TOKEN variable), each "" when it has none: what
// comes before the legacy slack.* keys for a send made long after the config was read, when the
// plugin's settings may have been saved since.
func OwnSendCredentials(stateDir string) (botToken, baseURL string) {
	if strings.TrimSpace(stateDir) == "" {
		return "", ""
	}
	store := plugins.NewStore(stateDir)
	p, err := store.LoadBuiltin(PluginName)
	if err != nil || !IsBuiltin(p) || p.ChannelProblem != "" {
		return "", ""
	}
	values, _, _, err := store.ResolveRuntimeConfig(context.Background(), p)
	if err != nil {
		return "", ""
	}
	own := store.OwnConfigKeys(p)
	text := func(key string) string {
		if !own[key] {
			return ""
		}
		value, _ := values[key].(string)
		return strings.TrimSpace(value)
	}
	return text(BotTokenField), text("base_url")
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

// RunSettingsFrom reads slack.task_timeout, slack.max_concurrency, slack.serve_listen,
// slack.addressing_confidence_threshold, slack.addressing_interject_threshold and
// slack.record_untriggered.
func RunSettingsFrom(r Reader) RunSettings {
	if r == nil {
		return RunSettings{}
	}
	return RunSettings{
		TaskTimeout:                   max(r.GetDuration("slack.task_timeout"), 0),
		MaxConcurrency:                max(r.GetInt("slack.max_concurrency"), 0),
		ServerListen:                  strings.TrimSpace(r.GetString("slack.serve_listen")),
		AddressingConfidenceThreshold: max(r.GetFloat64("slack.addressing_confidence_threshold"), 0),
		AddressingInterjectThreshold:  max(r.GetFloat64("slack.addressing_interject_threshold"), 0),
		RecordUntriggered:             r.GetBool("slack.record_untriggered"),
	}
}
