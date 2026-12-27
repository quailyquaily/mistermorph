package configsettings

import (
	"encoding/json"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/spf13/viper"
)

func TestConsoleAwayRecapFieldsAndDefaults(t *testing.T) {
	v := viper.New()
	configdefaults.Apply(v)
	if !v.GetBool("console.away_recap.enabled") {
		t.Fatal("default console.away_recap.enabled = false, want true")
	}
	if got := v.GetInt("console.away_recap.quiet_minutes"); got != 5 {
		t.Fatalf("default console.away_recap.quiet_minutes = %d, want 5", got)
	}
	if got := configdefaults.ClampConsoleAwayRecapQuietMinutes(0); got != 1 {
		t.Fatalf("clamp(0) = %d, want 1", got)
	}
	if got := configdefaults.ClampConsoleAwayRecapQuietMinutes(-15); got != 1 {
		t.Fatalf("clamp(-15) = %d, want 1", got)
	}
	if got := configdefaults.ClampConsoleAwayRecapQuietMinutes(12); got != 12 {
		t.Fatalf("clamp(12) = %d, want 12", got)
	}
	if got := configdefaults.ClampConsoleAwayRecapQuietMinutes(5000); got != 1440 {
		t.Fatalf("clamp(5000) = %d, want 1440", got)
	}

	view, err := View(nil, ConsoleFields())
	if err != nil {
		t.Fatalf("View() error = %v", err)
	}
	if got := view.Values["console.away_recap.enabled"]; got != true {
		t.Fatalf("View console.away_recap.enabled = %#v, want true", got)
	}
	if got := view.Values["console.away_recap.quiet_minutes"]; got != 5 {
		t.Fatalf("View console.away_recap.quiet_minutes = %#v, want 5", got)
	}

	out, err := Apply(nil, Update{
		Changes: map[string]json.RawMessage{
			"console.away_recap.enabled":       json.RawMessage(`false`),
			"console.away_recap.quiet_minutes": json.RawMessage(`15`),
		},
	}, ConsoleFields())
	if err != nil {
		t.Fatalf("Apply(valid) error = %v", err)
	}
	updated, err := View(out, ConsoleFields())
	if err != nil {
		t.Fatalf("View(updated) error = %v", err)
	}
	if updated.Values["console.away_recap.enabled"] != false || updated.Values["console.away_recap.quiet_minutes"] != 15 {
		t.Fatalf("updated values = %+v", updated.Values)
	}

	for _, bad := range []string{`0`, `-1`, `1441`, `"five"`} {
		if _, err := Apply(nil, Update{
			Changes: map[string]json.RawMessage{"console.away_recap.quiet_minutes": json.RawMessage(bad)},
		}, ConsoleFields()); err == nil {
			t.Fatalf("Apply(quiet_minutes=%s) succeeded, want rejection", bad)
		}
	}
}
