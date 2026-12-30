//go:build morph_c

package memories

import (
	"github.com/quailyquaily/mistermorph/c/parity"
	"testing"
)

func TestCParityWriteRules(t *testing.T) {
	for _, tc := range writeRuleCases {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.draft
			m, _, err := checkWrite(tc.from, d)
			want := string(m.Visibility)
			if err != nil {
				want = "-"
			}
			if (err != nil) != (tc.wantErr != "") || err == nil && m.Visibility != tc.wantVisibility {
				t.Fatalf("Go rule differs from fixture: %v, %v", m.Visibility, err)
			}
			got := parity.Run(t, "memory", parity.JSON(t, map[string]any{
				"audience": tc.from.String(), "speaker_owner": tc.from.SpeakerIsOwner,
				"subject": d.Subject, "type": d.Type, "name": d.Name, "body": d.Body, "description": d.Description, "visibility": d.Visibility, "source_events": d.SourceEvents}))
			if string(got) != want {
				t.Fatalf("C visibility %q, Go %q", got, want)
			}
		})
	}
}
