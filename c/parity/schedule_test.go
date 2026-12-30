//go:build morph_c

package parity

import (
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/cron"
)

func TestCParitySchedule(t *testing.T) {
	expressions := []string{"* * * * *", "0 9 1 * 1", "*/15 0-23/3 * 1,5,9 0,7", "3/10 * * * *", "0 9 */2 * 1", "0 9 31 * *", "0 9 * * MON", "*/0 * * * *", "0 9 1 * 8", "1,,2 * * * *"}
	var cases []any
	var expected []byte
	for _, raw := range expressions {
		expr, err := cron.ParseExpression(raw)
		for day := 0; day < 366; day++ {
			for _, minute := range []int{0, 3, 13, 15, 30, 45} {
				now := time.Date(2026, 1, day+1, 9, minute, 0, 0, time.UTC)
				cases = append(cases, []any{raw, now.Unix()})
				if err == nil && expr.Matches(now) {
					expected = append(expected, '1')
				} else {
					expected = append(expected, '0')
				}
			}
		}
	}
	for _, zone := range []string{"Asia/Tokyo", "UTC+8", "UTC+05:30", "UTC-0330", "America/New_York"} {
		for h := -1; h < 16; h++ {
			now := time.Date(2026, 5, 12, h, 0, 0, 0, time.UTC)
			task := cron.Task{ID: "once", At: "2026-05-12 09:00", TZ: zone, Content: "test"}
			due, _, err := cron.IsDue(task, now)
			if err != nil {
				t.Fatal(err)
			}
			cases = append(cases, []any{"", now.Unix(), task.At, zone})
			if due {
				expected = append(expected, '1')
			} else {
				expected = append(expected, '0')
			}
		}
	}
	got := Run(t, "schedule", JSON(t, cases))
	if len(got) != len(expected) {
		t.Fatalf("got %d results, want %d", len(got), len(expected))
	}
	for i, b := range got {
		if b != expected[i] {
			t.Fatalf("%v: C=%c Go=%c", cases[i], b, expected[i])
		}
	}
}
