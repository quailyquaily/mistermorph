package configdefaults

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/assets"
	"github.com/spf13/viper"
)

func TestRuntimeDefaultsMatchConfigTemplate(t *testing.T) {
	raw, err := assets.ConfigFS.ReadFile("config/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	template := viper.New()
	template.SetConfigType("yaml")
	if err := template.ReadConfig(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	defaults := viper.New()
	Apply(defaults)
	for key, want := range map[string]int{
		"max_steps": 1024, "parse_retries": 16, "tool_repeat_limit": 256, "max_token_budget": 0,
		"tools.agent_max_concurrency":       DefaultAgentMaxConcurrency,
		"tools.bash.max_output_bytes":       30000,
		"tools.powershell.max_output_bytes": 30000,
		"console.pairing.lan_port":          DefaultConsolePairingLANPort,
	} {
		t.Run(key, func(t *testing.T) {
			if got := defaults.GetInt(key); got != want {
				t.Errorf("default = %d, want %d", got, want)
			}
			if got := template.GetInt(key); got != want {
				t.Errorf("template = %d, want %d", got, want)
			}
			defaults.Set(key, 3)
			Apply(defaults)
			if got := defaults.GetInt(key); got != 3 {
				t.Errorf("explicit value = %d, want 3", got)
			}
		})
	}
	for key, want := range map[string]time.Duration{
		"timeout":                        time.Hour,
		"tools.coder.idle_sleep_timeout": 30 * time.Minute,
		"tools.web_search.timeout":       time.Minute,
		"tools.bash.timeout":             time.Minute,
		"tools.powershell.timeout":       time.Minute,
	} {
		t.Run(key, func(t *testing.T) {
			if got := defaults.GetDuration(key); got != want {
				t.Errorf("default = %s, want %s", got, want)
			}
			if got := template.GetDuration(key); got != want {
				t.Errorf("template = %s, want %s", got, want)
			}
			defaults.Set(key, "7s")
			Apply(defaults)
			if got := defaults.GetDuration(key); got != 7*time.Second {
				t.Errorf("explicit value = %s, want 7s", got)
			}
		})
	}
}

func TestApplySetsContextCompactionDefaults(t *testing.T) {
	v := viper.New()
	Apply(v)
	if !v.GetBool("context_compaction.enabled") {
		t.Fatal("context_compaction.enabled = false, want true")
	}
	if got := v.GetFloat64("context_compaction.trigger_ratio"); got != 0.80 {
		t.Fatalf("trigger ratio = %v, want 0.80", got)
	}
	if got := v.GetInt("context_compaction.max_trigger_tokens"); got != 320000 {
		t.Fatalf("max trigger tokens = %v, want 320000", got)
	}
}

func TestSkillsAutoExtractDefaultsAndClampMatchTemplate(t *testing.T) {
	raw, err := assets.ConfigFS.ReadFile("config/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	template := viper.New()
	template.SetConfigType("yaml")
	if err := template.ReadConfig(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	v := viper.New()
	Apply(v)
	if v.GetBool("skills.auto_extract.enabled") || template.GetBool("skills.auto_extract.enabled") {
		t.Fatalf("skills.auto_extract.enabled default/template must be false (opt-in)")
	}
	if got := v.GetInt("skills.auto_extract.min_tool_calls"); got != 5 {
		t.Fatalf("skills.auto_extract.min_tool_calls default = %d, want 5", got)
	}
	if got := template.GetInt("skills.auto_extract.min_tool_calls"); got != 5 {
		t.Fatalf("skills.auto_extract.min_tool_calls template = %d, want 5", got)
	}
	for _, tc := range []struct{ in, want int }{
		{-10, 2}, {0, 2}, {1, 2}, {2, 2}, {5, 5}, {100, 100}, {101, 100}, {999, 100},
	} {
		if got := ClampSkillsAutoExtractMinToolCalls(tc.in); got != tc.want {
			t.Fatalf("ClampSkillsAutoExtractMinToolCalls(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestApplySetsEmptyDefaultWorkspaceDir(t *testing.T) {
	v := viper.New()
	Apply(v)
	if got := v.GetString("workspace_dir"); got != "" {
		t.Fatalf("workspace_dir = %q, want empty", got)
	}
}

func TestApplyRecordsAllGroupMessagesByDefault(t *testing.T) {
	v := viper.New()
	Apply(v)
	for _, key := range []string{
		"telegram.record_untriggered",
		"slack.record_untriggered",
		"line.record_untriggered",
		"lark.record_untriggered",
	} {
		if !v.IsSet(key) {
			t.Fatalf("%s has no registered default", key)
		}
		if !v.GetBool(key) {
			t.Fatalf("%s = false, want true", key)
		}
	}
}

func TestApplySetsMixinDefaults(t *testing.T) {
	v := viper.New()
	Apply(v)
	if got := v.GetInt("mixin.max_concurrency"); got != DefaultChannelMaxConcurrency {
		t.Fatalf("mixin.max_concurrency = %d, want %d", got, DefaultChannelMaxConcurrency)
	}
	if got := v.GetStringSlice("mixin.allowed_conversation_ids"); len(got) != 0 {
		t.Fatalf("mixin.allowed_conversation_ids = %#v, want empty", got)
	}
}

func TestApplyDoesNotRegisterJournalDirectoryConfig(t *testing.T) {
	v := viper.New()
	Apply(v)
	if v.IsSet("journal.dir_name") {
		t.Fatal("journal.dir_name should not be configurable")
	}
}

func TestApplyDoesNotRegisterRemovedConfig(t *testing.T) {
	v := viper.New()
	Apply(v)
	for _, key := range []string{
		"contacts.proactive.max_turns_per_session",
		"contacts.proactive.session_cooldown",
		"console.enabled",
		"submit.wait",
		"submit.poll_interval",
	} {
		if v.IsSet(key) {
			t.Errorf("%s should not be configurable", key)
		}
	}
}

func TestTaskConcurrencyDefaultsAreEightAndMatchConfigTemplate(t *testing.T) {
	raw, err := assets.ConfigFS.ReadFile("config/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	template := viper.New()
	template.SetConfigType("yaml")
	if err := template.ReadConfig(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	if DefaultChannelMaxConcurrency != 8 || DefaultCronMaxConcurrency != 8 {
		t.Fatalf("defaults = channel %d cron %d, want 8 8", DefaultChannelMaxConcurrency, DefaultCronMaxConcurrency)
	}
	keys := []string{"console.max_concurrency", "cron.max_concurrency"}
	for _, channel := range []string{"telegram", "slack", "line", "lark", "mixin", "wechat", "whatsapp", "bluesky"} {
		keys = append(keys, channel+".max_concurrency")
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			defaults := viper.New()
			Apply(defaults)
			if got := defaults.GetInt(key); got != 8 {
				t.Errorf("omitted value = %d, want 8", got)
			}
			if got := template.GetInt(key); got != 8 {
				t.Errorf("template = %d, want 8", got)
			}
			section, field, _ := strings.Cut(key, ".")
			for _, explicit := range []int{1, 3, 20} {
				configured := viper.New()
				Apply(configured)
				configured.SetConfigType("yaml")
				if err := configured.ReadConfig(strings.NewReader(fmt.Sprintf("%s:\n  %s: %d\n", section, field, explicit))); err != nil {
					t.Fatal(err)
				}
				if got := configured.GetInt(key); got != explicit {
					t.Errorf("explicit value = %d, want %d", got, explicit)
				}
			}
		})
	}
}
