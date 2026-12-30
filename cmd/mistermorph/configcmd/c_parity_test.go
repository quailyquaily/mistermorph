//go:build morph_c

package configcmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCParityConfigSet(t *testing.T) {
	bin := os.Getenv("MORPH_C_BIN")
	if bin == "" {
		t.Skip("set MORPH_C_BIN")
	}
	for _, tc := range listConfigCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(listConfigBefore), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--config", path, "config", "set"}
			if tc.unset {
				args = append(args, "--unset")
			}
			out, err := exec.Command(bin, append(args, tc.args...)...).CombinedOutput()
			if (err != nil) != tc.wantErr {
				t.Fatalf("set %v: %v %s", tc.args, err, out)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if string(after) != listConfigBefore {
					t.Fatalf("unexpected write: %s", after)
				}
				return
			}
			var got, want any
			if yaml.Unmarshal(after, &got) != nil || yaml.Unmarshal([]byte(tc.want), &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %s, want %s", after, tc.want)
			}
		})
	}
}
