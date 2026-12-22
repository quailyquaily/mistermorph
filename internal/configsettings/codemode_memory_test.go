package configsettings

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCodeModeMemoryLimitField(t *testing.T) {
	const path = "tools.codemode.max_memory_bytes"
	fields := AgentFields()
	var field *Field
	for i := range fields {
		if fields[i].Path == path {
			field = &fields[i]
		}
	}
	if field == nil {
		t.Fatalf("AgentFields() lacks %s", path)
	}
	if field.Kind != KindInt || field.ApplyMode != ApplyNextGeneration || field.Min == nil || *field.Min != 1 {
		t.Fatalf("field = %+v, want int, next generation, min 1", *field)
	}
	view, err := View(nil, fields)
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Values[path]; fmt.Sprint(got) != "67108864" || view.FieldStates[path].Source != SourceDefault {
		t.Fatalf("default = %#v (%#v), want 64 MiB from the defaults", got, view.FieldStates[path])
	}

	// 128 MiB, as the Console's byte editor saves it: whole bytes.
	update := Update{Changes: map[string]json.RawMessage{path: json.RawMessage("134217728")}}
	out, err := Apply([]byte("tools:\n  codemode:\n    timeout: 30s\n"), update, fields)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "max_memory_bytes: 134217728") || !strings.Contains(string(out), "timeout: 30s") {
		t.Fatalf("yaml:\n%s", out)
	}
	if view, err = View(out, fields); err != nil || fmt.Sprint(view.Values[path]) != "134217728" || !view.FieldStates[path].Explicit {
		t.Fatalf("view = %#v %#v, err = %v", view.Values[path], view.FieldStates[path], err)
	}
	for _, value := range []string{"0", "-1", "1.5", `"64MB"`} {
		if _, err := Apply(nil, Update{Changes: map[string]json.RawMessage{path: json.RawMessage(value)}}, fields); err == nil {
			t.Fatalf("Apply(%s) error = nil", value)
		}
	}
}
