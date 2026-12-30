//go:build morph_c

package runcmd

import (
	"testing"

	"github.com/quailyquaily/mistermorph/c/parity"
)

func TestCParityPositionalTask(t *testing.T) {
	for _, tc := range positionalTaskCases {
		t.Run(tc.name, func(t *testing.T) {
			got := parity.CLI(t, tc.wantError, append([]string{"run"}, tc.args...)...)
			if tc.wantError == "" && got != tc.want {
				t.Fatalf("C task %q, want %q", got, tc.want)
			}
		})
	}
}
