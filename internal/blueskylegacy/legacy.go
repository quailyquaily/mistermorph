// Package blueskylegacy keeps the bluesky.* config keys of the retired Go runtime working: the
// built-in channel-bluesky plugin takes each setting its own store leaves unset from them. A
// setting saved for the plugin (Settings > Channels, `morph plugins config`, or its BLUESKY_*
// environment variable) always wins. See docs/channels/bluesky.md.
package blueskylegacy

import (
	"strings"
	"time"
)

// ChannelID is the channel the built-in plugin serves.
const ChannelID = "bluesky"

// PluginName is the built-in plugin's name.
const PluginName = "channel-bluesky"

// Reader is the part of the config the legacy keys are read from (a viper).
type Reader interface {
	IsSet(key string) bool
	GetString(key string) string
	GetStringSlice(key string) []string
	GetBool(key string) bool
	GetInt(key string) int
	GetDuration(key string) time.Duration
}

// Apply fills the plugin's settings from the legacy keys. values, secrets and missing are what
// plugins.Store.ResolveRuntimeConfig returned, and own the settings that were given to the plugin
// itself (plugins.Store.OwnConfigKeys): those are left alone. It returns the secrets to redact and
// the required settings still missing.
func Apply(r Reader, values map[string]any, secrets, missing []string, own map[string]bool) ([]string, []string) {
	if r == nil || values == nil {
		return secrets, missing
	}
	text := func(key, legacy string) {
		if own[key] {
			return
		}
		if value := strings.TrimSpace(r.GetString(legacy)); value != "" {
			values[key] = value
		}
	}
	list := func(key, legacy string) {
		if own[key] {
			return
		}
		var items []string
		for _, item := range r.GetStringSlice(legacy) {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
		if len(items) > 0 {
			values[key] = strings.Join(items, ",")
		}
	}
	flag := func(key, legacy string) {
		if !own[key] && r.IsSet(legacy) {
			values[key] = r.GetBool(legacy)
		}
	}
	seconds := func(key, legacy string) {
		if own[key] {
			return
		}
		if d := r.GetDuration(legacy); d > 0 {
			values[key] = d.Seconds()
		}
	}
	number := func(key, legacy string, min int) {
		if !own[key] && r.IsSet(legacy) && r.GetInt(legacy) >= min {
			values[key] = r.GetInt(legacy)
		}
	}

	text("identifier", "bluesky.identifier")
	if identifier, ok := values["identifier"].(string); ok {
		values["identifier"] = strings.TrimPrefix(strings.TrimSpace(identifier), "@")
	}
	// bluesky.app_password is also what MISTER_MORPH_BLUESKY_APP_PASSWORD sets.
	if !own["app_password"] {
		if password := strings.TrimSpace(r.GetString("bluesky.app_password")); password != "" {
			values["app_password"] = password
			secrets = append(secrets, password)
		}
	}
	text("service_url", "bluesky.service_url")
	list("owner_user_ids", "bluesky.owners")
	flag("dm_enabled", "bluesky.dm.enabled")
	seconds("dm_poll_interval_sec", "bluesky.dm.poll_interval")
	list("dm_allowed_user_ids", "bluesky.dm.allowed_user_ids")
	flag("mentions_enabled", "bluesky.mentions.enabled")
	seconds("mentions_poll_interval_sec", "bluesky.mentions.poll_interval")
	list("mentions_allowed_user_ids", "bluesky.mentions.allowed_user_ids")
	list("mentions_blocked_user_ids", "bluesky.mentions.blocked_user_ids")
	number("thread_context_depth", "bluesky.mentions.thread_context_depth", 0)
	number("max_reply_posts", "bluesky.mentions.max_reply_posts", 1)

	var still []string
	for _, key := range missing {
		if value, ok := values[key].(string); ok && strings.TrimSpace(value) != "" {
			continue
		}
		still = append(still, key)
	}
	return secrets, still
}

// RunSettings are the legacy keys that configure the run and not the plugin: a zero value means
// the key is not set.
type RunSettings struct {
	TaskTimeout    time.Duration
	MaxConcurrency int
	ServerListen   string
}

// RunSettingsFrom reads bluesky.task_timeout, bluesky.max_concurrency and bluesky.serve_listen.
func RunSettingsFrom(r Reader) RunSettings {
	if r == nil {
		return RunSettings{}
	}
	return RunSettings{
		TaskTimeout:    max(r.GetDuration("bluesky.task_timeout"), 0),
		MaxConcurrency: max(r.GetInt("bluesky.max_concurrency"), 0),
		ServerListen:   strings.TrimSpace(r.GetString("bluesky.serve_listen")),
	}
}
