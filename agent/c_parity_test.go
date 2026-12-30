//go:build morph_c

package agent

import (
	"bytes"
	"github.com/quailyquaily/mistermorph/c/parity"
	"testing"
)

// Run the same ordered calls in C, including steps taken inside Go subtests.
func init() {
	testLoopGuard = func(t *testing.T) *loopGuardFixture {
		var steps []map[string]string
		var want []int
		t.Cleanup(func() {
			if len(steps) == 0 {
				return
			}
			got := parity.Run(t, "loop", parity.JSON(t, steps))
			if !bytes.Equal(got, parity.JSON(t, want)) {
				t.Errorf("blocked counts: C %s, Go %v", got, want)
			}
		})
		return &loopGuardFixture{newToolLoopGuard(), func(tool string, args map[string]any, output string, blocked int) {
			steps = append(steps, map[string]string{"tool": tool, "args": string(parity.JSON(t, args)), "output": output})
			want = append(want, blocked)
		}}
	}
}
