package updatecheck

import "testing"

// Two prereleases of the same version are ordered as semver does (section 11): identifier by
// identifier, numbers by value and before words, a longer list after a shorter one it starts with.
func TestInsight_PrereleaseNumbersCompareAsText(t *testing.T) {
	cases := []struct {
		current, latest string
		want            int
	}{
		{"1.0.0-beta.9", "1.0.0-beta.10", -1},
		{"1.0.0-rc.2", "1.0.0-rc.10", -1},
		{"1.0.0-beta.10", "1.0.0-beta.9", 1},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-alpha.beta", "1.0.0-beta", -1},
		{"1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"1.0.0-beta.11", "1.0.0-rc.1", -1},
		{"1.0.0-rc.1", "1.0.0", -1},
		{"1.0.0-rc.01", "1.0.0-rc.1", 0},
	}
	for _, tc := range cases {
		got, ok := CompareVersions(tc.current, tc.latest)
		if !ok || got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, %v; want %d (numeric prerelease parts compare as numbers)", tc.current, tc.latest, got, ok, tc.want)
		}
	}
}
