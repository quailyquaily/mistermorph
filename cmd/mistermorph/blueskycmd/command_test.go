package blueskycmd

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/spf13/viper"
)

// `morph bluesky` keeps the flags the Go runtime had: each one is a setting of the plugin's run.
func TestRunOptionsFromFlagsAndLegacyKeys(t *testing.T) {
	legacyKeys := []string{"bluesky.task_timeout", "bluesky.max_concurrency", "bluesky.serve_listen"}
	t.Cleanup(func() {
		for _, key := range legacyKeys {
			viper.Set(key, nil)
		}
	})

	cmd := NewCommand(Dependencies{})
	for _, name := range []string{"bluesky-identifier", "bluesky-app-password", "bluesky-task-timeout", "bluesky-max-concurrency", "inspect-prompt", "inspect-request"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("flag --%s is gone", name)
		}
	}

	opts := runOptions(cmd)
	if opts.TaskTimeout != 0 || opts.MaxConcurrency != configdefaults.DefaultChannelMaxConcurrency || opts.ServerListen != "" ||
		len(opts.Set) != 0 || opts.InspectPrompt || opts.InspectRequest {
		t.Fatalf("runOptions without flags or keys = %+v", opts)
	}

	viper.Set("bluesky.task_timeout", "2m")
	viper.Set("bluesky.max_concurrency", 5)
	viper.Set("bluesky.serve_listen", "127.0.0.1:9001")
	opts = runOptions(cmd)
	if opts.TaskTimeout != 2*time.Minute || opts.MaxConcurrency != 5 || opts.ServerListen != "127.0.0.1:9001" {
		t.Fatalf("runOptions with the legacy keys = %+v", opts)
	}

	cmd = NewCommand(Dependencies{})
	if err := cmd.ParseFlags([]string{
		"--bluesky-identifier", " morph.example ", "--bluesky-app-password", "flag-pass",
		"--bluesky-task-timeout", "45s", "--bluesky-max-concurrency", "2", "--inspect-prompt", "--inspect-request",
	}); err != nil {
		t.Fatal(err)
	}
	opts = runOptions(cmd)
	sort.Strings(opts.Set)
	if !reflect.DeepEqual(opts.Set, []string{"app_password=flag-pass", "identifier=morph.example"}) {
		t.Fatalf("Set = %v, want the identifier and the app password as plugin settings", opts.Set)
	}
	if opts.TaskTimeout != 45*time.Second || opts.MaxConcurrency != 2 || !opts.InspectPrompt || !opts.InspectRequest {
		t.Fatalf("runOptions with flags = %+v, want the flags over the legacy keys", opts)
	}
}
