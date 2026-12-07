package coderusage

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	errGrokDashboardIncomplete = errors.New("grok usage: dashboard has no complete plan limit")
	// Match only the known account panel, not the context or session token tabs. The
	// dashboard paints the percentage on a bar between these separate rows.
	grokDashboardLimit   = regexp.MustCompile(`^Weekly limit \(([\pL\pN][\pL\pN +_.-]{0,59})\)$`)
	grokDashboardPercent = regexp.MustCompile(`^[█░▓▒━─▏▎▍▌▋▊▉ ]*([0-9]{1,3}(?:\.[0-9]+)?)%(?: (used|left|remaining))?$`)
)

func parseGrokDashboardUsage(screen string, now time.Time) (Quota, error) {
	var lines []string
	inLimit := false
	for _, row := range strings.Split(screen, "\n") {
		line, bordered := grokDashboardLine(row)
		if !bordered {
			if inLimit {
				break // do not pick up text outside the modal
			}
			continue
		}
		if line == "Context usage  Usage limit  Session info" || line == "Usage limit" {
			inLimit = true
			continue
		}
		if inLimit && line != "" {
			lines = append(lines, line)
		}
	}
	for i, line := range lines {
		if isGrokTeamManaged(line) {
			return Quota{}, ErrGrokTeamManaged
		}
		if IsGrokSignInError(line) {
			return Quota{}, ErrGrokSignIn
		}
		m := grokDashboardLimit.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if i+2 >= len(lines) {
			break
		}
		bar := lines[i+1]
		p := grokDashboardPercent.FindStringSubmatch(bar)
		resetText, ok := strings.CutPrefix(lines[i+2], "Resets: ")
		if len(p) == 0 || !ok {
			break
		}
		value, err := strconv.ParseFloat(p[1], 64)
		if err != nil || value < 0 || value > 100 {
			break
		}
		// In 1.0.104 the bare bar percentage is used, not remaining. Do not try to
		// infer directions for other formats. Honor an explicit remaining label.
		if p[2] == "left" || p[2] == "remaining" {
			value = 100 - value
		}
		reset, ok := parseGrokDashboardReset(resetText, now)
		if !ok {
			break
		}
		window := Window{
			Kind: "weekly", WindowMinutes: grokPeriodMinutes("weekly"), UsedPercent: percent(value),
			ResetsAt: reset.Format(time.RFC3339), Status: StatusAllowed,
		}
		if value >= 100 {
			window.Status = StatusRejected
		}
		return Quota{
			Backend: BackendGrok, Plan: strings.TrimSpace(m[1]), Status: window.Status,
			Windows: []Window{window}, ObservedAt: now.UTC().Format(time.RFC3339), Source: SourceRead,
		}, nil
	}
	return Quota{}, errGrokDashboardIncomplete
}

func grokDashboardLine(line string) (string, bool) {
	// The border can paint over a dashboard row with text to either side. Use only
	// the modal's contents; trimming at the first and last border keeps its tabs, too.
	if left, right := strings.IndexRune(line, '│'), strings.LastIndex(line, "│"); left >= 0 && right > left {
		return strings.TrimSpace(line[left+len("│") : right]), true
	}
	return "", false
}

// The CLI formats the next reset in its local timezone, and omits seconds and year. The
// private CLI runs in UTC. Only accept a next reset in the coming weekly window, including
// across New Year, so an expired or implausible date is not presented as current.
func parseGrokDashboardReset(text string, now time.Time) (time.Time, bool) {
	now = now.UTC()
	date, err := time.Parse("January 2, 15:04", text)
	if err != nil {
		return time.Time{}, false
	}
	for _, year := range []int{now.Year(), now.Year() + 1} {
		reset := time.Date(year, date.Month(), date.Day(), date.Hour(), date.Minute(), 0, 0, time.UTC)
		if reset.Day() == date.Day() && reset.After(now) && reset.Sub(now) <= 7*24*time.Hour {
			return reset, true
		}
	}
	return time.Time{}, false
}
