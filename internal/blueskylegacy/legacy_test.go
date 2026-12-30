package blueskylegacy

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
)

func legacyReader(t *testing.T, yaml string) *viper.Viper {
	t.Helper()
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
		t.Fatal(err)
	}
	return v
}

const legacyConfig = `
bluesky:
  service_url: https://pds.example
  identifier: "@morph.example"
  app_password: legacy-pass
  owners: ["alice.example", " did:plc:owner "]
  dm:
    enabled: false
    poll_interval: 15s
    allowed_user_ids: ["bob.example"]
  mentions:
    enabled: true
    poll_interval: 1m
    allowed_user_ids: ["carol.example", "dave.example"]
    blocked_user_ids: ["mallory.example"]
    thread_context_depth: 0
    max_reply_posts: 5
  task_timeout: 90s
  max_concurrency: 4
  serve_listen: 127.0.0.1:9000
`

// Every legacy key fills the plugin setting that took its place, in the plugin's own units.
func TestApplyFillsUnsetSettingsFromLegacyKeys(t *testing.T) {
	// What ResolveRuntimeConfig gives for an unconfigured plugin: the manifest's defaults.
	values := map[string]any{
		"service_url": "https://bsky.social", "dm_enabled": true, "dm_poll_interval_sec": float64(10),
		"mentions_enabled": true, "mentions_poll_interval_sec": float64(30), "thread_context_depth": 6,
		"max_reply_posts": 3, "posts_enabled": true,
	}
	secrets, missing := Apply(legacyReader(t, legacyConfig), values, nil, []string{"identifier", "app_password"}, map[string]bool{})
	want := map[string]any{
		"identifier":                 "morph.example",
		"app_password":               "legacy-pass",
		"service_url":                "https://pds.example",
		"owner_user_ids":             "alice.example,did:plc:owner",
		"dm_enabled":                 false,
		"dm_poll_interval_sec":       float64(15),
		"dm_allowed_user_ids":        "bob.example",
		"mentions_enabled":           true,
		"mentions_poll_interval_sec": float64(60),
		"mentions_allowed_user_ids":  "carol.example,dave.example",
		"mentions_blocked_user_ids":  "mallory.example",
		"thread_context_depth":       0,
		"max_reply_posts":            5,
		"posts_enabled":              true, // no legacy key
	}
	if !reflect.DeepEqual(values, want) {
		t.Fatalf("values = %#v\nwant     %#v", values, want)
	}
	if len(missing) != 0 {
		t.Fatalf("missing = %v, want the legacy keys to supply the required settings", missing)
	}
	if len(secrets) != 1 || secrets[0] != "legacy-pass" {
		t.Fatalf("secrets = %v, want the legacy app password to be redacted", secrets)
	}
}

// A setting given to the plugin itself wins over its legacy key, whatever the legacy key holds.
func TestApplyKeepsThePluginsOwnSettings(t *testing.T) {
	values := map[string]any{
		"identifier": "new.example", "app_password": "plugin-pass", "service_url": "https://bsky.social",
		"dm_enabled": true, "max_reply_posts": 2, "owner_user_ids": "",
	}
	own := map[string]bool{"identifier": true, "app_password": true, "dm_enabled": true, "max_reply_posts": true, "owner_user_ids": true}
	secrets, missing := Apply(legacyReader(t, legacyConfig), values, []string{"plugin-pass"}, nil, own)
	for key, want := range map[string]any{
		"identifier": "new.example", "app_password": "plugin-pass", "dm_enabled": true, "max_reply_posts": 2, "owner_user_ids": "",
		"service_url": "https://pds.example", // not the plugin's own: the legacy key fills it
	} {
		if !reflect.DeepEqual(values[key], want) {
			t.Errorf("values[%q] = %#v, want %#v", key, values[key], want)
		}
	}
	if len(secrets) != 1 || secrets[0] != "plugin-pass" || len(missing) != 0 {
		t.Fatalf("secrets = %v, missing = %v", secrets, missing)
	}
}

// Without legacy keys nothing changes and what is missing stays missing.
func TestApplyWithoutLegacyKeys(t *testing.T) {
	values := map[string]any{"service_url": "https://bsky.social", "dm_enabled": true, "max_reply_posts": 3}
	before := map[string]any{"service_url": "https://bsky.social", "dm_enabled": true, "max_reply_posts": 3}
	secrets, missing := Apply(legacyReader(t, "bluesky:\n  identifier: \"\"\n  mentions:\n    max_reply_posts: 0\n"), values, nil, []string{"identifier", "app_password"}, nil)
	if !reflect.DeepEqual(values, before) {
		t.Fatalf("values = %#v, want them unchanged", values)
	}
	if len(secrets) != 0 || !reflect.DeepEqual(missing, []string{"identifier", "app_password"}) {
		t.Fatalf("secrets = %v, missing = %v", secrets, missing)
	}
	if s, m := Apply(nil, values, nil, []string{"identifier"}, nil); len(s) != 0 || len(m) != 1 {
		t.Fatalf("Apply(nil reader) = %v, %v", s, m)
	}
}

// MISTER_MORPH_BLUESKY_APP_PASSWORD still supplies the app password.
func TestApplyReadsTheLegacyEnvironmentVariable(t *testing.T) {
	t.Setenv("MISTER_MORPH_BLUESKY_APP_PASSWORD", "env-pass")
	v := legacyReader(t, "bluesky:\n  identifier: morph.example\n")
	v.SetEnvPrefix("MISTER_MORPH")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	values := map[string]any{}
	secrets, missing := Apply(v, values, nil, []string{"identifier", "app_password"}, nil)
	if values["app_password"] != "env-pass" || len(missing) != 0 || len(secrets) != 1 {
		t.Fatalf("values = %#v, secrets = %v, missing = %v", values, secrets, missing)
	}
}

func TestRunSettingsFrom(t *testing.T) {
	got := RunSettingsFrom(legacyReader(t, legacyConfig))
	if got.TaskTimeout != 90*time.Second || got.MaxConcurrency != 4 || got.ServerListen != "127.0.0.1:9000" {
		t.Fatalf("RunSettingsFrom = %+v", got)
	}
	if got := RunSettingsFrom(legacyReader(t, "bluesky:\n  task_timeout: -5s\n  max_concurrency: -1\n")); got != (RunSettings{}) {
		t.Fatalf("RunSettingsFrom(negative values) = %+v, want none", got)
	}
	if got := RunSettingsFrom(nil); got != (RunSettings{}) {
		t.Fatalf("RunSettingsFrom(nil) = %+v", got)
	}
}
