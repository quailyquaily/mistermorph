package configsettings

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/spf13/viper"
)

func TestPublicFieldSetsHaveUniquePathsAndApplyModes(t *testing.T) {
	seen := map[string]string{}
	sets := []struct {
		name   string
		fields []Field
	}{
		{name: "agent", fields: AgentFields()},
		{name: "console", fields: ConsoleFields()},
		{name: "system", fields: SystemFields()},
	}
	for _, set := range sets {
		for _, field := range set.fields {
			if previous, exists := seen[field.Path]; exists {
				t.Fatalf("field %q is present in %s and %s", field.Path, previous, set.name)
			}
			seen[field.Path] = set.name
			if field.ApplyMode == "" {
				t.Fatalf("field %q has no apply mode", field.Path)
			}
		}
	}

	for _, path := range []string{
		"llm.cache_ttl",
		"llm.routes.main_loop",
		"llm.routes.decision",
		"llm.routes.addressing",
		"max_steps",
		"tools.coder.idle_sleep_timeout",
		"tools.bash.timeout",
		"telegram.record_untriggered",
		"heartbeat.interval",
		"server.auth_token",
		"server.relay.enabled",
		"server.relay.url",
		"server.relay.token",
		"server.relay.endpoint_id",
		"console.pairing.enabled",
		"console.pairing.lan_direct",
		"console.pairing.lan_port",
		"logging.level",
		"workspace_dir",
		"file_cache.max_total_bytes",
		"tasks.persistence_targets",
		"bus.max_inflight",
		"skills.auto_extract.enabled",
		"skills.auto_extract.min_tool_calls",
	} {
		if _, exists := seen[path]; !exists {
			t.Errorf("public field %q is not registered", path)
		}
	}

	for _, invalid := range []string{"1", "0", "-1", "101"} {
		if _, err := Apply(nil, Update{Changes: map[string]json.RawMessage{"skills.auto_extract.min_tool_calls": json.RawMessage(invalid)}}, AgentFields()); err == nil {
			t.Errorf("Apply(skills.auto_extract.min_tool_calls=%s) succeeded, want [2,100] bounds rejection", invalid)
		}
	}
	for _, valid := range []string{"2", "5", "100"} {
		if _, err := Apply(nil, Update{Changes: map[string]json.RawMessage{"skills.auto_extract.min_tool_calls": json.RawMessage(valid)}}, AgentFields()); err != nil {
			t.Errorf("Apply(skills.auto_extract.min_tool_calls=%s) error = %v", valid, err)
		}
	}
}

// The registry's agent name sets are the ones the runtime names workers from.
func TestAgentNameSetFieldMatchesTheRuntimeSets(t *testing.T) {
	for _, field := range AgentFields() {
		if field.Path == "tools.agent_name_set" {
			if !slices.Equal(field.Enum, agent.WorkerNameSets()) || field.Kind != KindString {
				t.Fatalf("field = %+v, want the sets %v", field, agent.WorkerNameSets())
			}
			return
		}
	}
	t.Fatal("tools.agent_name_set is not registered")
}

func TestAgentMaxConcurrencyFieldRegisteredAndValidated(t *testing.T) {
	var found *Field
	for _, field := range AgentFields() {
		if field.Path == "tools.agent_max_concurrency" {
			f := field
			found = &f
			break
		}
	}
	if found == nil {
		t.Fatal("tools.agent_max_concurrency is not registered in AgentFields()")
	}
	if found.Kind != KindInt || found.ApplyMode != ApplyNextGeneration || found.Min == nil || *found.Min != 1 {
		t.Fatalf("field = %+v, want int, next_generation, min 1", *found)
	}
	view, err := View(nil, AgentFields())
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Values["tools.agent_max_concurrency"]; got != configdefaults.DefaultAgentMaxConcurrency {
		t.Fatalf("default = %#v, want %d", got, configdefaults.DefaultAgentMaxConcurrency)
	}
	for _, valid := range []string{"1", "2", "8"} {
		out, err := Apply(nil, Update{Changes: map[string]json.RawMessage{"tools.agent_max_concurrency": json.RawMessage(valid)}}, AgentFields())
		if err != nil {
			t.Fatalf("Apply(%s) error = %v", valid, err)
		}
		v, err := View(out, AgentFields())
		if err != nil {
			t.Fatal(err)
		}
		if !v.FieldStates["tools.agent_max_concurrency"].Explicit {
			t.Fatalf("Apply(%s) state = %+v, want explicit", valid, v.FieldStates["tools.agent_max_concurrency"])
		}
	}
	for _, invalid := range []string{"0", "-1", `"four"`} {
		if _, err := Apply(nil, Update{Changes: map[string]json.RawMessage{"tools.agent_max_concurrency": json.RawMessage(invalid)}}, AgentFields()); err == nil {
			t.Fatalf("Apply(%s) error = nil, want rejection", invalid)
		}
	}
}

func TestCoderIdleSleepTimeoutFieldRegisteredAndValidated(t *testing.T) {
	const path = "tools.coder.idle_sleep_timeout"
	var found *Field
	for _, field := range AgentFields() {
		if field.Path == path {
			f := field
			found = &f
			break
		}
	}
	if found == nil {
		t.Fatalf("%s is not registered in AgentFields()", path)
	}
	if found.Kind != KindDuration || found.ApplyMode != ApplyNextGeneration || found.Normalize == nil {
		t.Fatalf("field = %+v, want duration, next_generation, normalize", *found)
	}
	view, err := View(nil, AgentFields())
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Values[path]; got != configdefaults.DefaultCoderIdleSleepTimeout {
		t.Fatalf("default = %#v, want %q", got, configdefaults.DefaultCoderIdleSleepTimeout)
	}
	for raw, want := range map[string]string{
		`"15m"`:   "15m",
		`"0"`:     "0",
		`"0s"`:    "0s",
		`"off"`:   "off",
		`" OFF "`: "off",
	} {
		out, err := Apply(nil, Update{Changes: map[string]json.RawMessage{path: json.RawMessage(raw)}}, AgentFields())
		if err != nil {
			t.Fatalf("Apply(%s) error = %v", raw, err)
		}
		v, err := View(out, AgentFields())
		if err != nil {
			t.Fatal(err)
		}
		if v.Values[path] != want || !v.FieldStates[path].Explicit {
			t.Fatalf("Apply(%s) -> value=%#v state=%+v, want %q explicit", raw, v.Values[path], v.FieldStates[path], want)
		}
	}
	for _, invalid := range []string{`""`, `"-5m"`, `"soon"`, `123`} {
		if _, err := Apply(nil, Update{Changes: map[string]json.RawMessage{path: json.RawMessage(invalid)}}, AgentFields()); err == nil {
			t.Fatalf("Apply(%s) error = nil, want rejection", invalid)
		}
	}
}

func TestLegacyTasksRotateMaxBytesConfigLoadsCleanlyAndIsRemovedFromFields(t *testing.T) {
	for _, field := range append(append(AgentFields(), ConsoleFields()...), SystemFields()...) {
		if field.Path == "tasks.rotate_max_bytes" {
			t.Fatalf("tasks.rotate_max_bytes must not be registered in public settings fields")
		}
	}
	foundGuard := false
	for _, field := range append(append(AgentFields(), ConsoleFields()...), SystemFields()...) {
		if field.Path == "guard.audit.rotate_max_bytes" {
			foundGuard = true
		}
	}
	if !foundGuard {
		t.Fatalf("guard.audit.rotate_max_bytes must remain registered")
	}

	raw := []byte("tasks:\n  dir_name: tasks\n  persistence_targets:\n    - console\n  rotate_max_bytes: 67108864\n")
	view, err := View(raw, SystemFields())
	if err != nil {
		t.Fatalf("View() with legacy tasks.rotate_max_bytes error = %v", err)
	}
	if _, exists := view.Values["tasks.rotate_max_bytes"]; exists {
		t.Fatalf("tasks.rotate_max_bytes unexpectedly present in View values")
	}
	if _, exists := view.FieldStates["tasks.rotate_max_bytes"]; exists {
		t.Fatalf("tasks.rotate_max_bytes unexpectedly present in View field states")
	}
	if got := view.Values["tasks.dir_name"]; got != "tasks" {
		t.Fatalf("tasks.dir_name = %#v, want tasks", got)
	}

	// Viper also loads the legacy config file cleanly without error.
	v := viper.New()
	configdefaults.Apply(v)
	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewReader(raw)); err != nil {
		t.Fatalf("viper.ReadConfig() with legacy tasks.rotate_max_bytes error = %v", err)
	}
	if got := v.GetString("tasks.dir_name"); got != "tasks" {
		t.Fatalf("viper tasks.dir_name = %q, want tasks", got)
	}
}
