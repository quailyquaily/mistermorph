package coderusage

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A synthetic screen in the macOS 1.0.104 dashboard layout, with the surrounding dashboard partly visible.
const grokDashboardScreen = `  + New Agent                                                         Resume Session /resume │ Enable Worktree
  No agents yet, typ│  Context usage  Usage limit  Session info                            │
                    │  Weekly limit (Fixture Plan)                                       │
                    │                                                                       │
                    │  ███████████████████░░░░░░░░░░░  42%                                 │
                    │  Resets: June 10, 14:35                                          │`

func TestParseGrokDashboardUsage(t *testing.T) {
	now := time.Date(2026, 6, 8, 13, 30, 0, 0, time.FixedZone("UTC+8", 8*3600))
	for _, tt := range []struct {
		label string
		used  float64
	}{
		{"42%", 42}, {"25.5% used", 25.5}, {"23% left", 77}, {"0% remaining", 100},
	} {
		t.Run(tt.label, func(t *testing.T) {
			q, err := parseGrokDashboardUsage(strings.ReplaceAll(grokDashboardScreen, "42%", tt.label), now)
			if err != nil || q.Plan != "Fixture Plan" || q.Backend != BackendGrok || q.Source != SourceRead || q.ObservedAt != "2026-06-08T05:30:00Z" || len(q.Windows) != 1 {
				t.Fatalf("quota = %+v, %v", q, err)
			}
			w := q.Windows[0]
			if w.Kind != "weekly" || w.WindowMinutes != 10080 || w.UsedPercent == nil || *w.UsedPercent != tt.used || w.ResetsAt != "2026-06-10T14:35:00Z" || (w.Status == StatusRejected) != (tt.used == 100) {
				t.Fatalf("window = %+v", w)
			}
		})
	}
	for _, screen := range []string{
		"Context usage\n71%\nResets: June 10, 14:35",
		strings.ReplaceAll(grokDashboardScreen, "Weekly limit", "Context window"),
		strings.ReplaceAll(grokDashboardScreen, "42%", "42% 28%"),
		strings.ReplaceAll(grokDashboardScreen, "42%", "106%"),
		strings.ReplaceAll(grokDashboardScreen, "42%", "42% credit"),
		strings.ReplaceAll(grokDashboardScreen, "Resets: June 10, 14:35", "Loading usage…"),
		strings.ReplaceAll(grokDashboardScreen, "June 10", "June 6"),
	} {
		if q, err := parseGrokDashboardUsage(screen, now); !errors.Is(err, errGrokDashboardIncomplete) || len(q.Windows) != 0 {
			t.Fatalf("quota = %+v, %v for %q", q, err, screen)
		}
	}
	for text, expected := range map[string]error{"Usage limits are managed by your team.": ErrGrokTeamManaged, "You are not signed in.": ErrGrokSignIn} {
		if _, err := parseGrokDashboardUsage("│ Usage limit │\n│ "+text+" │", now); !errors.Is(err, expected) {
			t.Fatalf("%q: %v, want %v", text, err, expected)
		}
	}
}

func TestParseGrokDashboardReset(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	for _, tt := range []struct{ text, reset string }{
		{"January 1, 02:05", "2027-01-01T02:05:00Z"},
		{"December 31, 23:01", "2026-12-31T23:01:00Z"},
		{"December 31, 22:59", ""}, {"January 9, 02:05", ""}, {"February 30, 02:05", ""},
	} {
		got, ok := parseGrokDashboardReset(tt.text, now)
		if ok != (tt.reset != "") || ok && got.Format(time.RFC3339) != tt.reset {
			t.Fatalf("%q: %v (%t), want %q", tt.text, got, ok, tt.reset)
		}
	}
}
