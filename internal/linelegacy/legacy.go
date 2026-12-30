// Package linelegacy keeps the settings of the retired Go LINE runtime working now that LINE is
// the built-in channel-line plugin: the line.* config keys, and the
// MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN and MISTER_MORPH_LINE_CHANNEL_SECRET environment
// variables, fill each setting the plugin's own store leaves unset.
//
// The two variables configure the plugin directly: a bot given by them alone runs with the
// plugin's defaults (group_trigger_mode strict), and not with the defaults of the line.* keys.
//
// The order is: the plugin's own value (saved in Settings > Channels or with `morph plugins
// config`, or its LINE_CHANNEL_ACCESS_TOKEN / LINE_CHANNEL_SECRET variable), then the line.* key
// as the config has it, then the MISTER_MORPH_LINE_* variable. Viper's automatic environment puts
// the variable before the config key when it is asked for "line.channel_secret", so the key is
// read from the config's own "line" map first. See docs/channels/line.md.
//
// Only the built-in plugin is given these settings: a plugin somebody installed never is.
package linelegacy

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

const (
	// PluginName is the built-in plugin that is the LINE channel.
	PluginName = "channel-line"
	// ChannelID is the channel it provides.
	ChannelID = "line"

	// AccessTokenField and SecretField are the plugin's settings that hold the channel access
	// token and the channel secret.
	AccessTokenField = "channel_access_token"
	SecretField      = "channel_secret"

	// AccessTokenEnv and SecretEnv are the variables the Go runtime read them from.
	AccessTokenEnv = "MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN"
	SecretEnv      = "MISTER_MORPH_LINE_CHANNEL_SECRET"

	// DefaultBaseURL is the LINE Messaging API.
	DefaultBaseURL = "https://api.line.me"

	// WebhookPath is where the plugin's webhook is served: on the Console's address, and on the
	// one `morph line` and `morph plugins channel line --webhook-listen` listen on.
	WebhookPath = "/webhooks/channel/" + ChannelID
)

// Reader is the part of the config the legacy keys are read from (a viper).
type Reader interface {
	Get(key string) any
	GetString(key string) string
	GetStringSlice(key string) []string
	GetBool(key string) bool
	GetInt(key string) int
	GetFloat64(key string) float64
	GetDuration(key string) time.Duration
}

// TokenReader is the part of the config a legacy secret is read from.
type TokenReader interface {
	Get(key string) any
	GetString(key string) string
}

// configValue is line.<key> as the config itself has it (its file, or a value set on it), and
// not as an environment variable stands in for it: the "line" map is read whole, which the
// automatic environment does not reach into.
func configValue(r TokenReader, key string) string {
	if r == nil {
		return ""
	}
	section, _ := r.Get("line").(map[string]any)
	if value, ok := section[key]; ok && value != nil {
		if text, isText := value.(string); isText {
			return strings.TrimSpace(text)
		}
		return strings.TrimSpace(fmt.Sprint(value))
	}
	return ""
}

// secret is a secret of the Go runtime: line.<key> from the config, then the environment
// variable. A reader that no longer tells the two apart (a snapshot of the settings) gives
// whichever it kept.
func secret(r TokenReader, key, env string) string {
	if value := configValue(r, key); value != "" {
		return value
	}
	fromEnv := strings.TrimSpace(os.Getenv(env))
	if r != nil {
		if value := strings.TrimSpace(r.GetString("line." + key)); value != "" && value != fromEnv {
			return value
		}
	}
	return fromEnv
}

// AccessToken is the channel access token as the Go runtime was given it; "" when it has none.
func AccessToken(r TokenReader) string { return secret(r, AccessTokenField, AccessTokenEnv) }

// ChannelSecret is the channel secret as the Go runtime was given it; "" when it has none.
func ChannelSecret(r TokenReader) string { return secret(r, SecretField, SecretEnv) }

// IsBuiltin reports whether p is the built-in LINE plugin, the only one the legacy settings are
// for.
func IsBuiltin(p *plugins.Plugin) bool {
	return p != nil && p.Builtin && p.Name == PluginName && p.Channel != nil && p.Channel.ID == ChannelID
}

// contentBaseURL is where the Go runtime fetched a message's content for an API address: the
// address itself, unless it is LINE's own, which has a host of its own for content ("": the
// plugin's default).
func contentBaseURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	parsed, err := url.Parse(base)
	if err != nil || strings.EqualFold(strings.TrimSpace(parsed.Host), "api.line.me") {
		return ""
	}
	return base
}

// legacyValues are the plugin settings the legacy keys give, by the plugin's key, and which of
// them are secrets.
func legacyValues(r Reader) (values map[string]string, secrets map[string]bool) {
	values = map[string]string{}
	secrets = map[string]bool{AccessTokenField: true, SecretField: true}
	put := func(key, value string) {
		if value = strings.TrimSpace(value); value != "" {
			values[key] = value
		}
	}
	put(AccessTokenField, AccessToken(r))
	put(SecretField, ChannelSecret(r))
	if r == nil {
		return values, secrets
	}
	var groups []string
	for _, item := range r.GetStringSlice("line.allowed_group_ids") {
		if item = strings.TrimSpace(item); item != "" {
			groups = append(groups, item)
		}
	}
	put("allowed_group_ids", strings.Join(groups, ","))
	switch mode := strings.ToLower(strings.TrimSpace(r.GetString("line.group_trigger_mode"))); mode {
	case "strict", "smart", "talkative":
		put("group_trigger_mode", mode)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(r.GetString("line.base_url")), "/")
	put("base_url", baseURL)
	put("data_base_url", contentBaseURL(baseURL))
	return values, secrets
}

// Apply gives the built-in LINE plugin the legacy settings for each setting it has none of its
// own for. values, secrets and missing are what plugins.Store.ResolveRuntimeConfig returned for p;
// it returns the secrets to redact and the required settings still missing. Any other plugin is
// left as it is.
func Apply(r Reader, store *plugins.Store, p *plugins.Plugin, values map[string]any, secrets, missing []string) ([]string, []string) {
	if !IsBuiltin(p) || values == nil {
		return secrets, missing
	}
	own := store.OwnConfigKeys(p)
	legacy, isSecret := legacyValues(r)
	// line.group_trigger_mode always has a registered default (talkative), so when nobody wrote
	// it, it applies only to a LINE channel still running on a legacy bot: an access token from
	// the line.* config. A token from MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN configures the plugin
	// directly, as the plugin's own does, and leaves the plugin its default (strict). An
	// explicitly configured line.group_trigger_mode still applies unless the plugin sets
	// group_trigger_mode itself.
	if (own[AccessTokenField] || !legacyBotToken(legacy[AccessTokenField])) && !explicitLegacyGroupMode(r, legacy["group_trigger_mode"]) {
		delete(legacy, "group_trigger_mode")
	}
	// A content address follows the API address it was derived from, not one the plugin was given.
	if own["base_url"] {
		delete(legacy, "data_base_url")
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

// legacyBotToken reports whether token, the access token the legacy settings give, is one of a bot
// the Go runtime was set up with in its config (the line.* keys), whose other settings apply with
// it as a unit. The MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN variable is not that: it is how the
// plugin itself is given its credentials from the environment (a plugin's manifest may not name a
// MISTER_MORPH_* variable). A config that holds the variable's own value is the variable too: the
// program puts the variable in place of the key when it reads its config file.
func legacyBotToken(token string) bool {
	token = strings.TrimSpace(token)
	return token != "" && token != strings.TrimSpace(os.Getenv(AccessTokenEnv))
}

func explicitLegacyGroupMode(r Reader, mode string) bool {
	if r == nil || mode == "" {
		return false
	}
	if ic, ok := r.(interface{ InConfig(string) bool }); ok && ic.InConfig("line.group_trigger_mode") {
		return true
	}
	if strings.TrimSpace(os.Getenv("MISTER_MORPH_LINE_GROUP_TRIGGER_MODE")) != "" {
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
	if AccessToken(r) != "" && !own[AccessTokenField] {
		keys = append(keys, AccessTokenField)
	}
	if ChannelSecret(r) != "" && !own[SecretField] {
		keys = append(keys, SecretField)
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

// LoadPlugin loads the built-in LINE plugin from the store, and nothing else under its name or
// its channel.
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

// Resolve loads the built-in LINE plugin with its settings and the legacy ones behind them.
func Resolve(r Reader, store *plugins.Store) (Resolved, error) {
	p, err := LoadPlugin(store)
	if err != nil {
		return Resolved{}, err
	}
	values, secrets, missing, err := store.ResolveRuntimeConfig(context.Background(), p)
	if err != nil {
		return Resolved{}, err
	}
	secrets, missing = Apply(r, store, p, values, secrets, missing)
	return Resolved{Plugin: p, Values: values, Secrets: secrets, Missing: missing}, nil
}

// SendCredentials are the channel access token and API address a one-shot push uses when no LINE
// channel runs in this process: the built-in plugin's own, then the legacy ones. stateDir is the
// agent's state folder; the token is "" when none is configured.
func SendCredentials(r Reader, stateDir string) (accessToken, baseURL string) {
	accessToken, baseURL = AccessToken(r), DefaultBaseURL
	if r != nil {
		if legacy := strings.TrimSpace(r.GetString("line.base_url")); legacy != "" {
			baseURL = legacy
		}
	}
	if strings.TrimSpace(stateDir) == "" {
		return accessToken, baseURL
	}
	resolved, err := Resolve(r, plugins.NewStore(stateDir))
	if err != nil {
		return accessToken, baseURL
	}
	if token, _ := resolved.Values[AccessTokenField].(string); strings.TrimSpace(token) != "" {
		accessToken = strings.TrimSpace(token)
	}
	if base, _ := resolved.Values["base_url"].(string); strings.TrimSpace(base) != "" {
		baseURL = strings.TrimSpace(base)
	}
	return accessToken, baseURL
}

// OwnSendCredentials are the channel access token and API address the built-in plugin is set up
// with itself (saved in its settings, or its LINE_CHANNEL_ACCESS_TOKEN variable), each "" when it
// has none: what comes before the legacy line.* keys for a push made long after the config was
// read, when the plugin's settings may have been saved since.
func OwnSendCredentials(stateDir string) (accessToken, baseURL string) {
	if strings.TrimSpace(stateDir) == "" {
		return "", ""
	}
	store := plugins.NewStore(stateDir)
	p, err := LoadPlugin(store)
	if err != nil {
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
	return text(AccessTokenField), text("base_url")
}

// RunSettings are the legacy keys that configure the run and not the plugin: a zero value means
// the key is not set.
type RunSettings struct {
	TaskTimeout    time.Duration
	MaxConcurrency int
	ServerListen   string
	// WebhookListen and WebhookPath are where the Go runtime took LINE's webhook requests, which
	// `morph line` still serves.
	WebhookListen string
	WebhookPath   string
}

// RunSettingsFrom reads line.task_timeout, line.max_concurrency, line.serve_listen,
// line.webhook_listen and line.webhook_path.
func RunSettingsFrom(r Reader) RunSettings {
	if r == nil {
		return RunSettings{}
	}
	return RunSettings{
		TaskTimeout:    max(r.GetDuration("line.task_timeout"), 0),
		MaxConcurrency: max(r.GetInt("line.max_concurrency"), 0),
		ServerListen:   strings.TrimSpace(r.GetString("line.serve_listen")),
		WebhookListen:  strings.TrimSpace(r.GetString("line.webhook_listen")),
		WebhookPath:    strings.TrimSpace(r.GetString("line.webhook_path")),
	}
}
