package coderusage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ClaudeReadTimeout bounds a quota read: Claude Code starting and answering /usage.
const ClaudeReadTimeout = 30 * time.Second

// ErrClaudeNoSubscriptionLimits says the signed-in Claude subscription affirmatively reported
// zero rate-limit windows (for example, an unmetered enterprise/subscription tier). It is
// surfaced as a grey note (IsQuotaNote) rather than a failed read.
var ErrClaudeNoSubscriptionLimits = errors.New("claude subscription has no usage limits")

var claudeTelemetryEnvVars = [][2]string{
	{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1"},
	{"DISABLE_TELEMETRY", "1"},
}

func isClaudeTelemetryEnvKey(key string) bool {
	for _, kv := range claudeTelemetryEnvVars {
		if runtime.GOOS == "windows" {
			if strings.EqualFold(key, kv[0]) {
				return true
			}
		} else if key == kv[0] {
			return true
		}
	}
	return false
}

// ClaudeEnv returns a child environment for launching `claude` coding sessions with telemetry
// and nonessential background traffic disabled (`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`
// and `DISABLE_TELEMETRY=1`; `claude --help` exposes no telemetry flag). When env is nil,
// os.Environ() is used as the base. Pre-existing definitions of those keys are stripped
// before appending so the child sees a single unambiguous `=1` entry for each.
func ClaudeEnv(env []string) []string {
	base := env
	if base == nil {
		base = os.Environ()
	}
	out := make([]string, 0, len(base)+len(claudeTelemetryEnvVars))
	for _, entry := range base {
		if k, _, ok := strings.Cut(entry, "="); ok && isClaudeTelemetryEnvKey(k) {
			continue
		}
		out = append(out, entry)
	}
	for _, kv := range claudeTelemetryEnvVars {
		out = append(out, kv[0]+"="+kv[1])
	}
	return out
}

// ClaudeUsageEnv returns a child environment for `claude -p /usage` quota reads: telemetry is
// disabled (`DISABLE_TELEMETRY=1`), while `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` is stripped
// rather than set because Claude Code treats `/api/oauth/usage` and its client-data bootstrap as
// nonessential traffic and skips fetching live subscription limits when it is enabled.
func ClaudeUsageEnv(env []string) []string {
	base := env
	if base == nil {
		base = os.Environ()
	}
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		if k, _, ok := strings.Cut(entry, "="); ok && isClaudeTelemetryEnvKey(k) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "DISABLE_TELEMETRY=1")
}

// ReadClaudeQuota asks Claude Code for its subscription usage (`claude -p /usage`), a local
// command that calls no model and uses no quota, without saving a session. It requests
// `stream-json --verbose` first so Claude Code's structured `usage_report.rate_limits` is read
// directly (handling accounts without a 5-hour session limit, weekly-only plans, team daily/weekly
// limits, model-scoped limits, and exact ISO-8601 cross-year reset timestamps), falling back to
// `--output-format json` when an older CLI or test stub rejects `stream-json --verbose`.
func ReadClaudeQuota(ctx context.Context, command string, env []string) (Quota, error) {
	if strings.TrimSpace(command) == "" {
		return Quota{}, fmt.Errorf("claude executable not found")
	}
	ctx, cancel := context.WithTimeout(ctx, ClaudeReadTimeout)
	defer cancel()

	stdout, stderr, err := runClaudeUsageCommand(ctx, command, env, "-p", "/usage", "--output-format", "stream-json", "--verbose", "--no-session-persistence")
	if err != nil && ctx.Err() == nil {
		// Fall back for older Claude Code builds or test stand-ins that only accept `--output-format json`.
		if fbOut, fbErrOut, fbErr := runClaudeUsageCommand(ctx, command, env, "-p", "/usage", "--output-format", "json", "--no-session-persistence"); fbErr == nil {
			stdout, stderr, err = fbOut, fbErrOut, nil
		}
	}
	if err != nil {
		if detail := strings.TrimSpace(stderr); detail != "" {
			return Quota{}, fmt.Errorf("claude /usage: %w: %s", err, detail)
		}
		return Quota{}, fmt.Errorf("claude /usage: %w", err)
	}
	return ParseClaudeCommandOutput(stdout, time.Now())
}

func runClaudeUsageCommand(ctx context.Context, command string, env []string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = ClaudeUsageEnv(env)
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	} else {
		cmd.Dir = os.TempDir()
	}
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, limit: 1 << 20}
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: 4096}
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

type claudeStreamUsageFrame struct {
	Type        string             `json:"type"`
	Result      string             `json:"result"`
	IsError     bool               `json:"is_error"`
	UsageReport *claudeUsageReport `json:"usage_report"`
}

type claudeUsageReport struct {
	RateLimits *claudeUsageReportRateLimits `json:"rate_limits"`
}

type claudeUsageReportRateLimits struct {
	Limits     []claudeUsageReportLimit `json:"limits"`
	ExtraUsage *claudeExtraUsageReport  `json:"extra_usage"`
}

type claudeUsageReportLimit struct {
	Kind     string          `json:"kind"`
	Group    string          `json:"group"`
	Percent  *float64        `json:"percent"`
	ResetsAt string          `json:"resets_at"`
	Scope    json.RawMessage `json:"scope"`
	ScopeKey string          `json:"scope_key"`
	Severity string          `json:"severity"`
	IsActive *bool           `json:"is_active"`
}

type claudeExtraUsageReport struct {
	IsEnabled    bool     `json:"is_enabled"`
	MonthlyLimit *float64 `json:"monthly_limit"`
	UsedCredits  *float64 `json:"used_credits"`
	Utilization  *float64 `json:"utilization"`
	Currency     string   `json:"currency"`
}

// ParseClaudeCommandOutput parses either JSONL (`--output-format stream-json --verbose`) or single
// JSON (`--output-format json`) output from `claude -p /usage`.
func ParseClaudeCommandOutput(raw string, now time.Time) (Quota, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Quota{}, fmt.Errorf("claude /usage: empty output")
	}

	var (
		sawFrame    bool
		sawReport   bool
		report      *claudeUsageReport
		resultText  string
		resultIsErr bool
	)

	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var frame claudeStreamUsageFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			if !sawFrame {
				return Quota{}, fmt.Errorf("claude /usage: %w", err)
			}
			continue
		}
		sawFrame = true
		if frame.UsageReport != nil {
			sawReport = true
			report = frame.UsageReport
		}
		if frame.Type == "result" || (frame.Type == "" && (frame.Result != "" || frame.IsError)) {
			resultText = frame.Result
			resultIsErr = frame.IsError
		}
	}
	if !sawFrame {
		return Quota{}, fmt.Errorf("claude /usage: empty output")
	}
	if resultIsErr {
		return Quota{}, fmt.Errorf("claude /usage: %s", firstLine(resultText))
	}

	// 1. Prefer structured usage_report.rate_limits whenever the CLI populated rate_limits.limits.
	if sawReport && report != nil && report.RateLimits != nil && report.RateLimits.Limits != nil {
		q, err := parseClaudeRateLimitsReport(report.RateLimits, now)
		if err == nil {
			return q, nil
		}
		if errors.Is(err, ErrClaudeNoSubscriptionLimits) {
			// Double-check text just in case an experimental meter only rendered in text.
			if textQuota, textErr := ParseClaudeUsage(resultText, now); textErr == nil && len(textQuota.Windows) > 0 {
				return textQuota, nil
			}
			return Quota{}, ErrClaudeNoSubscriptionLimits
		}
	}

	// 2. If usage_report was present with rate_limits == null or rate_limits.limits == null,
	// Claude Code could not populate the structured rate-limit rows (e.g. transient network/429
	// failure, skipped bootstrap, or missing profile scope). Prefer any rendered text meters,
	// then active extra_usage spend, and otherwise report a transient fetch failure without
	// clearing saved quota.
	if sawReport && (report == nil || report.RateLimits == nil || report.RateLimits.Limits == nil) {
		if textQuota, textErr := ParseClaudeUsage(resultText, now); textErr == nil && len(textQuota.Windows) > 0 {
			return textQuota, nil
		}
		if report != nil && report.RateLimits != nil && report.RateLimits.ExtraUsage != nil && report.RateLimits.ExtraUsage.IsEnabled {
			if w, ok := windowFromClaudeExtraUsage(report.RateLimits.ExtraUsage); ok {
				return Quota{
					Backend:    BackendClaude,
					Status:     w.Status,
					Windows:    []Window{w},
					ObservedAt: now.UTC().Format(time.RFC3339),
					Source:     SourceRead,
				}, nil
			}
		}
		if isClaudeSubscriptionBanner(resultText) {
			return Quota{}, errors.New("claude /usage could not fetch current subscription limits")
		}
	}

	return ParseClaudeUsage(resultText, now)
}

func parseClaudeRateLimitsReport(rl *claudeUsageReportRateLimits, now time.Time) (Quota, error) {
	if rl == nil || rl.Limits == nil {
		return Quota{}, errors.New("claude /usage could not fetch current subscription limits")
	}
	q := Quota{
		Backend:    BackendClaude,
		ObservedAt: now.UTC().Format(time.RFC3339),
		Source:     SourceRead,
	}
	seenKinds := make(map[string]int, len(rl.Limits))
	for _, lim := range rl.Limits {
		kind, minutes := classifyClaudeReportLimitKind(lim.Kind, lim.Group, extractClaudeScopeLabel(lim.Scope, lim.ScopeKey))
		if kind == "" {
			continue
		}
		// Disambiguate if two scoped rows normalize to the same slug.
		if count := seenKinds[kind]; count > 0 {
			seenKinds[kind] = count + 1
			kind = fmt.Sprintf("%s_%d", kind, count+1)
		} else {
			seenKinds[kind] = 1
		}

		var usedPct *float64
		usedVal := 0.0
		if lim.Percent != nil && !math.IsNaN(*lim.Percent) {
			usedVal = *lim.Percent
			usedPct = percent(usedVal)
		}
		status := claudeSeverityToStatus(lim.Severity, usedVal, lim.Percent != nil)
		resetsAt := normalizeISO8601Timestamp(lim.ResetsAt)

		q.Windows = append(q.Windows, Window{
			Kind:          kind,
			WindowMinutes: minutes,
			UsedPercent:   usedPct,
			ResetsAt:      resetsAt,
			Status:        status,
		})
	}

	// If the subscription has no rate-limit buckets of its own (e.g. spend-metered extra_usage plan),
	// surface extra_usage when enabled with a positive monthly limit.
	if len(q.Windows) == 0 && rl.ExtraUsage != nil && rl.ExtraUsage.IsEnabled {
		if w, ok := windowFromClaudeExtraUsage(rl.ExtraUsage); ok {
			q.Windows = append(q.Windows, w)
		}
	}

	if len(q.Windows) == 0 {
		return Quota{}, ErrClaudeNoSubscriptionLimits
	}
	sortWindows(q.Windows)
	q.Status = worstStatus(q.Windows)
	return q, nil
}

func classifyClaudeReportLimitKind(rawKind, rawGroup, scopeLabel string) (string, int64) {
	k := strings.ToLower(strings.TrimSpace(rawKind))
	g := strings.ToLower(strings.TrimSpace(rawGroup))
	scopeSlug := normalizeClaudeScopeSlug(scopeLabel)

	switch k {
	case "session", "five_hour":
		if scopeSlug != "" && scopeSlug != "all_models" && scopeSlug != "all" {
			return "five_hour_" + scopeSlug, 300
		}
		return "five_hour", 300
	case "weekly_all", "seven_day":
		return "seven_day", 10080
	case "weekly_scoped":
		if scopeSlug != "" && scopeSlug != "all_models" && scopeSlug != "all" {
			return "seven_day_" + scopeSlug, 10080
		}
		return "seven_day", 10080
	case "team_daily":
		if scopeSlug != "" && scopeSlug != "all_models" && scopeSlug != "all" {
			return "team_daily_" + scopeSlug, 1440
		}
		return "team_daily", 1440
	case "team_weekly":
		if scopeSlug != "" && scopeSlug != "all_models" && scopeSlug != "all" {
			return "team_weekly_" + scopeSlug, 10080
		}
		return "team_weekly", 10080
	case "daily", "one_day":
		if scopeSlug != "" && scopeSlug != "all_models" && scopeSlug != "all" {
			return "one_day_" + scopeSlug, 1440
		}
		return "one_day", 1440
	case "monthly":
		if scopeSlug != "" && scopeSlug != "all_models" && scopeSlug != "all" {
			return "monthly_" + scopeSlug, 43200
		}
		return "monthly", 43200
	}

	// Fallback classification by group for any future server meter kind.
	switch g {
	case "session":
		if scopeSlug != "" && scopeSlug != "all_models" {
			return "five_hour_" + scopeSlug, 300
		}
		return "five_hour", 300
	case "daily", "day":
		if scopeSlug != "" && scopeSlug != "all_models" {
			return "one_day_" + scopeSlug, 1440
		}
		return "one_day", 1440
	case "weekly", "week":
		if scopeSlug != "" && scopeSlug != "all_models" {
			return "seven_day_" + scopeSlug, 10080
		}
		return "seven_day", 10080
	case "monthly", "month":
		return "monthly", 43200
	}

	slug := normalizeClaudeScopeSlug(k)
	if slug == "" {
		return "", 0
	}
	if scopeSlug != "" && scopeSlug != "all_models" && !strings.HasSuffix(slug, "_"+scopeSlug) {
		slug += "_" + scopeSlug
	}
	return slug, claudeKindMinutes(slug)
}

func extractClaudeScopeLabel(raw json.RawMessage, fallbackKey string) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
		var obj map[string]any
		if err := json.Unmarshal(trimmed, &obj); err == nil {
			// Claude Code's structured usage_report nests scoped dimensions under
			// `{"model":{"display_name":"Fable"},"surface":null}` (or surface-scoped equivalents).
			modelLabel := extractClaudeNamedEntityLabel(obj["model"])
			surfaceLabel := extractClaudeNamedEntityLabel(obj["surface"])
			switch {
			case modelLabel != "" && surfaceLabel != "":
				return modelLabel + " " + surfaceLabel
			case modelLabel != "":
				return modelLabel
			case surfaceLabel != "":
				return surfaceLabel
			}
			if direct := extractClaudeNamedEntityLabel(obj); direct != "" {
				return direct
			}
		}
	}
	return strings.TrimSpace(fallbackKey)
}

func extractClaudeNamedEntityLabel(v any) string {
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case map[string]any:
		for _, key := range []string{"display_name", "label", "display_label", "name", "id"} {
			if s, ok := val[key].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func normalizeClaudeScopeSlug(label string) string {
	s := strings.ToLower(strings.TrimSpace(label))
	if s == "" {
		return ""
	}
	// Strip trailing " only" (e.g. "Sonnet only" -> "sonnet") while keeping names like "fable" or "all models".
	if trimmed, ok := strings.CutSuffix(s, " only"); ok && strings.TrimSpace(trimmed) != "" {
		s = strings.TrimSpace(trimmed)
	}
	var b strings.Builder
	lastUnderscore := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

func claudeSeverityToStatus(severity string, used float64, hasPercent bool) string {
	if hasPercent && used >= 100 {
		return StatusRejected
	}
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical", "rejected":
		if !hasPercent {
			return StatusRejected
		}
		return StatusWarning
	case "warning", "allowed_warning":
		return StatusWarning
	default:
		return StatusAllowed
	}
}

func normalizeISO8601Timestamp(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func windowFromClaudeExtraUsage(extra *claudeExtraUsageReport) (Window, bool) {
	if extra == nil || !extra.IsEnabled {
		return Window{}, false
	}
	var pct float64
	hasPct := false
	if extra.MonthlyLimit != nil && *extra.MonthlyLimit > 0 && extra.UsedCredits != nil && !math.IsNaN(*extra.UsedCredits) {
		pct = (*extra.UsedCredits / *extra.MonthlyLimit) * 100
		hasPct = true
	} else if extra.Utilization != nil && !math.IsNaN(*extra.Utilization) {
		pct = *extra.Utilization
		if pct > 0 && pct <= 1.0 && extra.MonthlyLimit == nil {
			pct *= 100
		}
		hasPct = true
	}
	if !hasPct {
		return Window{}, false
	}
	status := StatusAllowed
	if pct >= 100 {
		status = StatusRejected
	} else if pct >= 80 {
		status = StatusWarning
	}
	return Window{
		Kind:          "extra_usage",
		WindowMinutes: 43200,
		UsedPercent:   percent(pct),
		Status:        status,
	}, true
}

// claudeMeterLine matches any header meter line before "What's contributing to your usage?":
//   - "Current session: 70% used · resets Nov 14, 12:10am (Asia/Tokyo)"
//   - "Current week: 12% used · resets Jan 1, 2027, 5am (Asia/Tokyo)" (accounts without model split / 5h limit)
//   - "Current week (all models): 12% used · …"
//   - "Current week (Sonnet only): 14% used · …" / "Current week (Fable): 14% used · …"
//   - "Team day: 8% used · …" / "Team week: 20% used · …" / "Current day: 5% used · …"
//   - "Spend limit: 25% used · …" / "Extra usage: 25% used · …"
var claudeMeterLine = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9 _/-]*?(?:\s*\([^)]+\))?):\s*([0-9]+(?:\.[0-9]+)?)%\s*used\b(.*)$`)

// claudeSpendRatioLine matches currency spend lines without an explicit "% used", e.g.:
// "Spend limit: $12.50 / $100.00" or "Spend (UTC): $12.50 of $100.00 · resets ...".
var claudeSpendRatioLine = regexp.MustCompile(`^(?i)(spend(?:\s+limit|\s*\(utc\))?|extra\s+usage):\s*[$€£]?([0-9]+(?:\.[0-9]+)?)\s*(?:/|of)\s*[$€£]?([0-9]+(?:\.[0-9]+)?)\b(.*)$`)

// The greedy prefix skips progress segments, which may themselves mention resets.
var claudeUsageReset = regexp.MustCompile(`^.*\bresets\s+(.+)$`)

// ParseClaudeUsage reads the limits of Claude Code's /usage text: the session (5-hour window, when
// the account has one), weekly/daily/team limits (for all models or scoped to one model), and
// metered spend limits. The rest of the text ("What's contributing to your usage?") is ignored.
func ParseClaudeUsage(text string, now time.Time) (Quota, error) {
	q := Quota{Backend: BackendClaude, ObservedAt: now.UTC().Format(time.RFC3339), Source: SourceRead}
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.EqualFold(line, "What's contributing to your usage?") {
			break
		}
		if m := claudeMeterLine.FindStringSubmatch(line); m != nil {
			kind, minutes := classifyClaudeTextMeterLabel(m[1])
			if kind == "" {
				continue
			}
			used, err := strconv.ParseFloat(m[2], 64)
			if err != nil {
				continue
			}
			w := Window{Kind: kind, WindowMinutes: minutes, UsedPercent: percent(used), Status: StatusAllowed}
			if used >= 100 {
				w.Status = StatusRejected
			}
			if tail := claudeUsageReset.FindStringSubmatch(m[3]); tail != nil {
				if reset, ok := parseClaudeReset(tail[1], now); ok {
					w.ResetsAt = reset.UTC().Format(time.RFC3339)
				}
			}
			q.Windows = append(q.Windows, w)
			continue
		}
		if sm := claudeSpendRatioLine.FindStringSubmatch(line); sm != nil {
			spent, err1 := strconv.ParseFloat(sm[2], 64)
			limit, err2 := strconv.ParseFloat(sm[3], 64)
			if err1 == nil && err2 == nil && limit > 0 {
				used := (spent / limit) * 100
				w := Window{Kind: "extra_usage", WindowMinutes: 43200, UsedPercent: percent(used), Status: StatusAllowed}
				if used >= 100 {
					w.Status = StatusRejected
				}
				if tail := claudeUsageReset.FindStringSubmatch(sm[4]); tail != nil {
					if reset, ok := parseClaudeReset(tail[1], now); ok {
						w.ResetsAt = reset.UTC().Format(time.RFC3339)
					}
				}
				q.Windows = append(q.Windows, w)
			}
		}
	}
	if len(q.Windows) == 0 {
		if isClaudeSubscriptionBanner(text) {
			return Quota{}, errors.New("claude /usage could not fetch current subscription limits")
		}
		return Quota{}, fmt.Errorf("claude /usage reported no subscription limits: %s", firstLine(text))
	}
	sortWindows(q.Windows)
	q.Status = worstStatus(q.Windows)
	return q, nil
}

func isClaudeSubscriptionBanner(text string) bool {
	first := strings.ToLower(firstLine(text))
	return strings.Contains(first, "using your subscription to power your claude code usage") ||
		strings.Contains(first, "using your overages to power your claude code usage")
}

func classifyClaudeTextMeterLabel(rawLabel string) (string, int64) {
	label := strings.TrimSpace(rawLabel)
	scope := ""
	if openIdx := strings.IndexByte(label, '('); openIdx >= 0 {
		if closeIdx := strings.LastIndexByte(label, ')'); closeIdx > openIdx {
			scope = strings.TrimSpace(label[openIdx+1 : closeIdx])
			label = strings.TrimSpace(label[:openIdx])
		}
	}
	lower := strings.ToLower(strings.Join(strings.Fields(label), " "))
	scopeLower := strings.ToLower(strings.Join(strings.Fields(scope), " "))

	// Preserve legacy exact slug rule for `Current week (Fable)` -> `seven_day_fable` and
	// `Current week (Sonnet only)` -> `seven_day_sonnet`.
	scopeSlug := ""
	if scopeLower != "" && scopeLower != "all models" && scopeLower != "all" && scopeLower != "utc" {
		scopeSlug = normalizeClaudeScopeSlug(scopeLower)
	}

	switch lower {
	case "current session", "session", "5-hour", "5h", "five hour":
		if scopeSlug != "" {
			return "five_hour_" + scopeSlug, 300
		}
		return "five_hour", 300
	case "current week", "weekly", "week", "weekly usage", "weekly limit":
		if scopeSlug != "" {
			return "seven_day_" + scopeSlug, 10080
		}
		return "seven_day", 10080
	case "team week", "team weekly", "team weekly limit":
		if scopeSlug != "" {
			return "team_weekly_" + scopeSlug, 10080
		}
		return "team_weekly", 10080
	case "team day", "team daily", "team daily limit":
		if scopeSlug != "" {
			return "team_daily_" + scopeSlug, 1440
		}
		return "team_daily", 1440
	case "current day", "daily", "day", "daily usage", "daily limit":
		if scopeSlug != "" {
			return "one_day_" + scopeSlug, 1440
		}
		return "one_day", 1440
	case "spend", "spend limit", "extra usage", "usage credits", "monthly", "current month", "monthly limit":
		return "extra_usage", 43200
	default:
		return "", 0
	}
}

// claudeReset is a /usage reset time:
//   - "Nov 14, 12:10am (Asia/Tokyo)"
//   - "Jan 1, 2027, 5am (Asia/Tokyo)" (explicit year when crossing into a new year)
//   - "5pm (Asia/Tokyo)" (time alone for today/tomorrow)
var claudeReset = regexp.MustCompile(`^(?:([A-Z][a-z]{2})\s+([0-9]{1,2})(?:,?\s+([0-9]{4}))?,?\s+)?([0-9]{1,2})(?::([0-9]{2}))?\s*(am|pm)\s*\(([^)]+)\)$`)

// parseClaudeReset reads a reset time in its time zone. When the text carries no explicit year,
// it picks the next such date not more than a day in the past.
func parseClaudeReset(text string, now time.Time) (time.Time, bool) {
	m := claudeReset.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return time.Time{}, false
	}
	loc, err := time.LoadLocation(strings.TrimSpace(m[7]))
	if err != nil {
		return time.Time{}, false
	}
	hour, _ := strconv.Atoi(m[4])
	minute := 0
	if m[5] != "" {
		minute, _ = strconv.Atoi(m[5])
	}
	if hour < 1 || hour > 12 || minute > 59 {
		return time.Time{}, false
	}
	hour %= 12
	if m[6] == "pm" {
		hour += 12
	}
	local := now.In(loc)
	if m[1] == "" {
		at := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
		if at.Before(now) {
			at = at.AddDate(0, 0, 1)
		}
		return at, true
	}
	month, err := time.Parse("Jan", m[1])
	if err != nil {
		return time.Time{}, false
	}
	day, _ := strconv.Atoi(m[2])
	year := local.Year()
	if m[3] != "" {
		year, _ = strconv.Atoi(m[3])
	}
	at := time.Date(year, month.Month(), day, hour, minute, 0, 0, loc)
	if m[3] == "" && at.Before(now.Add(-24*time.Hour)) {
		at = at.AddDate(1, 0, 0)
	}
	return at, true
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(line)
}
