package toolparams

import "testing"

func TestNormalizeAliases(t *testing.T) {
	if _, err := Normalize("bash", map[string]any{"cmd": "echo a", "command": "echo b"}, nil); err == nil {
		t.Fatal("conflicting commands accepted")
	}
	trigger := map[string]any{"kind": "schedule", "at": "2027-03-04 08:30", "tz": "UTC"}
	args, err := Normalize("job_manage", map[string]any{"add_triggers": []any{trigger}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := args["add_triggers"].([]any)[0].(map[string]any)
	if got["run_at"] != trigger["at"] || got["timezone"] != "UTC" || got["tz"] != nil || trigger["tz"] != "UTC" {
		t.Fatalf("trigger = %v, original = %v", got, trigger)
	}
}
