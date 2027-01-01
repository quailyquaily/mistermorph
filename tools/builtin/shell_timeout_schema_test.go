package builtin

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
)

// The shell tools tell the model the timeout a call gets when it names none: the tool's
// configured default, the same DefaultTimeout prepareShellInvocation falls back to.
func TestShellSchemasStateTheConfiguredDefaultTimeout(t *testing.T) {
	cases := []struct {
		name    string
		timeout time.Duration
		want    string
	}{
		{name: "constructor default", timeout: 0, want: "Optional timeout in seconds. Defaults to 60s when omitted."},
		{name: "configured", timeout: 42 * time.Second, want: "Optional timeout in seconds. Defaults to 42s when omitted."},
		{name: "over a minute stays in seconds", timeout: 90 * time.Second, want: "Optional timeout in seconds. Defaults to 90s when omitted."},
		{name: "fractional", timeout: 1500 * time.Millisecond, want: "Optional timeout in seconds. Defaults to 1.5s when omitted."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bash := NewBashTool(true, tc.timeout, 4096, pathroots.PathRoots{})
			powershell := NewPowerShellTool(true, tc.timeout, 4096, pathroots.PathRoots{})
			for tool, schema := range map[string]string{"bash": bash.ParameterSchema(), "powershell": powershell.ParameterSchema()} {
				got := timeoutParamDescription(t, schema)
				if got != tc.want {
					t.Fatalf("%s timeout_seconds description = %q, want %q", tool, got, tc.want)
				}
				if tc.timeout > 0 && tc.timeout != time.Minute && strings.Contains(got, "60s") {
					t.Fatalf("%s timeout_seconds description %q names 60s, not the configured default", tool, got)
				}
			}
		})
	}

	t.Run("the stated default is the one a call gets", func(t *testing.T) {
		tool := NewBashTool(true, 42*time.Second, 4096, pathroots.PathRoots{})
		inv, err := prepareShellInvocation(t.Context(), map[string]any{"command": "true"}, tool.commonConfig(), tool.runnerSpec())
		if err != nil {
			t.Fatal(err)
		}
		if inv.Timeout != 42*time.Second {
			t.Fatalf("timeout = %s, want 42s", inv.Timeout)
		}
	})
}

func timeoutParamDescription(t *testing.T, schema string) string {
	t.Helper()
	var parsed struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(schema), &parsed); err != nil {
		t.Fatal(err)
	}
	return parsed.Properties["timeout_seconds"].Description
}
