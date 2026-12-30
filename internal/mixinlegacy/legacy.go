// Package mixinlegacy keeps the settings of the retired Go Mixin runtime working now that Mixin
// Messenger is the built-in channel-mixin plugin: the mixin.* config keys and the
// MISTER_MORPH_MIXIN_* environment variables fill each setting the plugin's own store leaves
// unset.
//
// The order is: the plugin's own value (saved in Settings > Channels or with `morph plugins
// config`, or its MIXIN_* variable), then the mixin.* key or MISTER_MORPH_MIXIN_* variable. The
// keystore is the plugin's keystore_json setting: mixin.keystore_json (a variable, as a rule)
// gives it as it is, and mixin.keystore_file names the file the Go runtime read it from, which is
// read here and handed to the plugin as its content. See docs/channels/mixin.md.
//
// A plugin's manifest cannot name a MISTER_MORPH_* variable (internal/plugins,
// checkPluginEnvName), which is why MISTER_MORPH_MIXIN_KEYSTORE_JSON and its like are read here
// and the plugin itself declares MIXIN_KEYSTORE_JSON.
//
// Only the built-in plugin is given these settings: a plugin somebody installed never is.
package mixinlegacy

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/mixinapi"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

const (
	// PluginName is the built-in plugin that is the Mixin channel.
	PluginName = "channel-mixin"
	// ChannelID is the channel it provides.
	ChannelID = "mixin"

	// KeystoreField is the plugin's setting that holds the bot's keystore, as JSON.
	KeystoreField = "keystore_json"
	// AllowedConversationsField is the plugin's allowlist of conversations.
	AllowedConversationsField = "allowed_conversation_ids"

	// KeystoreFileEnv names the keystore file, as the Go runtime read it.
	KeystoreFileEnv = "MISTER_MORPH_MIXIN_KEYSTORE_FILE"
	// KeystoreJSONEnv holds the keystore itself.
	KeystoreJSONEnv = "MISTER_MORPH_MIXIN_KEYSTORE_JSON"

	maxKeystoreBytes = 1 << 20
)

// textFields are the plugin's settings a mixin.<key> config key or MISTER_MORPH_MIXIN_<KEY>
// variable of the same name stands in for, as text.
var textFields = []string{"group_trigger_mode", "owner_user_ids", "api_base_url", "blaze_url"}

// Reader is the part of the config the legacy keys are read from (a viper).
type Reader interface {
	GetString(key string) string
	GetStringSlice(key string) []string
	GetInt(key string) int
	GetDuration(key string) time.Duration
}

// IsBuiltin reports whether p is the built-in Mixin plugin, the only one the legacy settings are
// for.
func IsBuiltin(p *plugins.Plugin) bool {
	return p != nil && p.Builtin && p.Name == PluginName && p.Channel != nil && p.Channel.ID == ChannelID
}

// legacyText is mixin.<key> of the config, then MISTER_MORPH_MIXIN_<KEY>. A viper with the
// automatic environment answers the first with the second already; a reader without it (a
// snapshot of the settings) does not, so the variable is asked for too.
func legacyText(r Reader, key string) string {
	if r != nil {
		if value := strings.TrimSpace(r.GetString("mixin." + key)); value != "" {
			return value
		}
	}
	return strings.TrimSpace(os.Getenv("MISTER_MORPH_MIXIN_" + strings.ToUpper(key)))
}

// KeystoreFile is the keystore file the Go runtime was given (mixin.keystore_file or
// MISTER_MORPH_MIXIN_KEYSTORE_FILE), with a relative path taken from the folder of the config
// file, as the Go runtime took it; "" when none is set.
func KeystoreFile(r Reader) string {
	path := legacyText(r, "keystore_file")
	if path == "" {
		return ""
	}
	configPath := ""
	if r != nil {
		configPath = r.GetString("config")
	}
	return pathutil.ResolveConfigRelativePath(path, configPath)
}

// ReadKeystoreFile reads a keystore file as the Go runtime did: a file others can read is
// refused (not on Windows), as is one that is not a keystore. It returns the file's content.
func ReadKeystoreFile(path string) (string, error) {
	path = pathutil.ExpandHomePath(strings.TrimSpace(path))
	if path == "" {
		return "", fmt.Errorf("mixin keystore path is required")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open mixin keystore: %w", err)
	}
	defer file.Close()
	if runtime.GOOS != "windows" {
		info, statErr := file.Stat()
		if statErr != nil {
			return "", fmt.Errorf("stat mixin keystore: %w", statErr)
		}
		if info.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("mixin keystore permissions must not allow group or other access")
		}
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxKeystoreBytes+1))
	if err != nil {
		return "", fmt.Errorf("read mixin keystore: %w", err)
	}
	if len(raw) > maxKeystoreBytes {
		return "", fmt.Errorf("mixin keystore exceeds %d bytes", maxKeystoreBytes)
	}
	if _, err := mixinapi.ParseKeystore(raw); err != nil {
		return "", fmt.Errorf("parse mixin keystore: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// Keystore is the bot's keystore as the legacy settings give it, as JSON: mixin.keystore_json or
// MISTER_MORPH_MIXIN_KEYSTORE_JSON, then the content of the keystore file. It is "" when neither
// is set; the error is that of a keystore file that is set and cannot be used.
func Keystore(r Reader) (string, error) {
	if inline := legacyText(r, KeystoreField); inline != "" {
		return inline, nil
	}
	path := KeystoreFile(r)
	if path == "" {
		return "", nil
	}
	return ReadKeystoreFile(path)
}

// legacyValues are the plugin settings the legacy keys give, by the plugin's key. The keystore is
// the one secret among them.
func legacyValues(r Reader) map[string]string {
	values := map[string]string{}
	// A keystore file that cannot be used gives no keystore: the channel is then reported as not
	// configured, and `morph mixin` says why (Problem).
	if keystore, err := Keystore(r); err == nil && keystore != "" {
		values[KeystoreField] = keystore
	}
	var conversations []string
	if r != nil {
		for _, item := range r.GetStringSlice("mixin." + AllowedConversationsField) {
			// One value from the environment may hold several IDs.
			for _, id := range strings.FieldsFunc(item, func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == '\t' || c == '\r' }) {
				conversations = append(conversations, id)
			}
		}
	}
	if len(conversations) == 0 {
		if fromEnv := strings.TrimSpace(os.Getenv("MISTER_MORPH_MIXIN_ALLOWED_CONVERSATION_IDS")); fromEnv != "" {
			conversations = strings.FieldsFunc(fromEnv, func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == '\t' || c == '\r' })
		}
	}
	if len(conversations) > 0 {
		values[AllowedConversationsField] = strings.Join(conversations, ",")
	}
	for _, key := range textFields {
		value := legacyText(r, key)
		if key == "group_trigger_mode" {
			switch value = strings.ToLower(value); value {
			case "strict", "smart", "talkative":
			default:
				value = ""
			}
		}
		if value != "" {
			values[key] = value
		}
	}
	return values
}

// Problem says why the legacy keystore cannot be used, when a keystore file is set and cannot be
// read; nil when there is nothing wrong or nothing set.
func Problem(r Reader) error {
	_, err := Keystore(r)
	return err
}

// Apply gives the built-in Mixin plugin the legacy settings for each setting it has none of its
// own for. values, secrets and missing are what plugins.Store.ResolveRuntimeConfig returned for p;
// it returns the secrets to redact and the required settings still missing. Any other plugin is
// left as it is.
func Apply(r Reader, store *plugins.Store, p *plugins.Plugin, values map[string]any, secrets, missing []string) ([]string, []string) {
	if !IsBuiltin(p) || values == nil {
		return secrets, missing
	}
	own := store.OwnConfigKeys(p)
	for key, value := range legacyValues(r) {
		if own[key] {
			continue
		}
		values[key] = value
	}
	// The private keys inside the keystore are secrets of their own, wherever it came from.
	if keystore, _ := values[KeystoreField].(string); strings.TrimSpace(keystore) != "" {
		secrets = append(secrets, keystoreSecrets(keystore)...)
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

// keystoreSecrets are the strings of a keystore that must not reach a log: the whole of it, and
// the private key inside, which is what a log line would more likely quote.
func keystoreSecrets(keystore string) []string {
	out := []string{keystore}
	for _, field := range []string{"session_private_key", "private_key", "spend_private_key"} {
		_, rest, found := strings.Cut(keystore, `"`+field+`"`)
		if !found {
			continue
		}
		rest = strings.TrimLeft(rest, " \t\r\n:")
		if !strings.HasPrefix(rest, `"`) {
			continue
		}
		if value, _, closed := strings.Cut(rest[1:], `"`); closed && len(value) >= 4 {
			out = append(out, value)
		}
	}
	return out
}

// RedactSecrets are the strings to keep out of the logs for a keystore given as a setting.
func RedactSecrets(keystore string) []string {
	if keystore = strings.TrimSpace(keystore); keystore == "" {
		return nil
	}
	return keystoreSecrets(keystore)
}

// ConfigFallback is the settings of the built-in Mixin plugin p that its owner has not saved and
// the legacy mixin.* keys in r (or the environment) give: what a settings page shows for them
// though the plugin's own configuration does not hold it. The keystore is among them, to be
// listed as set; the page never shows a secret. Nil for any other plugin.
func ConfigFallback(store *plugins.Store, p *plugins.Plugin, r Reader) map[string]any {
	if !IsBuiltin(p) {
		return nil
	}
	own := store.OwnConfigKeys(p)
	out := map[string]any{}
	for key, value := range legacyValues(r) {
		if !own[key] {
			out[key] = value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Resolved is the built-in plugin with the settings a run uses.
type Resolved struct {
	Plugin  *plugins.Plugin
	Values  map[string]any
	Secrets []string
	// Missing are the required settings that have no value anywhere.
	Missing []string
}

// Resolve loads the built-in Mixin plugin from the store, and nothing else under its name or its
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

// SendCredentials are the keystore (as JSON) and the API address a one-shot send uses when no
// Mixin channel runs in this process: the built-in plugin's own, then the legacy ones. stateDir is
// the agent's state folder. The keystore is "" when none is configured.
func SendCredentials(r Reader, stateDir string) (keystore, apiBaseURL string) {
	legacy := legacyValues(r)
	keystore, apiBaseURL = legacy[KeystoreField], legacy["api_base_url"]
	if strings.TrimSpace(stateDir) == "" {
		return keystore, apiBaseURL
	}
	resolved, err := Resolve(r, plugins.NewStore(stateDir))
	if err != nil {
		return keystore, apiBaseURL
	}
	text := func(key, fallback string) string {
		if value, _ := resolved.Values[key].(string); strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		return fallback
	}
	return text(KeystoreField, keystore), text("api_base_url", apiBaseURL)
}

// Settings are the mixin.* keys as a program that embeds the runtime reads them: the plugin
// settings they stand for, by the plugin's key, and the run's.
type Settings struct {
	Values map[string]string
	Run    RunSettings
}

// SettingsFrom reads the mixin.* keys of r.
func SettingsFrom(r Reader) Settings {
	return Settings{Values: legacyValues(r), Run: RunSettingsFrom(r)}
}

// RunSettings are the legacy keys that configure the run and not the plugin: a zero value means
// the key is not set.
type RunSettings struct {
	TaskTimeout    time.Duration
	MaxConcurrency int
	ServerListen   string
}

// RunSettingsFrom reads mixin.task_timeout, mixin.max_concurrency and mixin.serve_listen.
func RunSettingsFrom(r Reader) RunSettings {
	if r == nil {
		return RunSettings{}
	}
	return RunSettings{
		TaskTimeout:    max(r.GetDuration("mixin.task_timeout"), 0),
		MaxConcurrency: max(r.GetInt("mixin.max_concurrency"), 0),
		ServerListen:   strings.TrimSpace(r.GetString("mixin.serve_listen")),
	}
}
