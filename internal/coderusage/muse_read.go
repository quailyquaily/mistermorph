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
	"strings"
	"time"
)

// MuseReadTimeout bounds `muse usage --json`.
const MuseReadTimeout = 30 * time.Second

// States returned by `muse usage --json` in place of subscription windows. Each is surfaced as a
// plain-text grey note (IsQuotaNote) rather than a failed quota read.
var (
	// ErrMuseSignIn says Muse Code is not authenticated.
	ErrMuseSignIn = errors.New("muse is not signed in: run muse login in a terminal, then try again")
	// ErrMuseNoUsageYet says the signed-in account has recorded no usage in the current window yet.
	ErrMuseNoUsageYet = errors.New("no usage recorded in the current window yet")
	// ErrMuseAPIKey says Muse Code is authenticated with an API key rather than a metered subscription.
	ErrMuseAPIKey = errors.New("muse is signed in with an API key (no subscription allowance)")
	// ErrMuseNoAllowance says the signed-in account has no subscription allowance.
	ErrMuseNoAllowance = errors.New("muse account has no subscription allowance")
)

// museMandatoryEnv is set for every Muse Code process the runtime starts, over whatever the
// environment held: no self-update (the launcher's hourly check starts curl children, which
// would also keep an idle session from being put to sleep), no remotely fetched feature
// configuration, no telemetry, and none of the experimental remote, cross-device, cross-session
// or computer-use surfaces.
var museMandatoryEnv = []string{
	"MUSE_NO_AUTO_UPDATE=1",
	"TBH_DISABLE_FEATURE_CONFIG=1",
	"TBH_DISABLE_TELEMETRY=1",
	"MUSE_EXPERIMENTAL_REMOTE_MSP=0",
	"MUSE_EXPERIMENTAL_EXTERNAL_DOOR=0",
	"MUSE_EXPERIMENTAL_MUSE_SERVICE=0",
	"MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=0",
	"MUSE_EXPERIMENTAL_CUA=0",
}

// MuseEnv returns env (the process's own when nil) with Muse Code's mandatory variables set,
// replacing any value env had for them.
func MuseEnv(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	fixed := make(map[string]bool, len(museMandatoryEnv))
	for _, entry := range museMandatoryEnv {
		name, _, _ := strings.Cut(entry, "=")
		fixed[name] = true
	}
	out := make([]string, 0, len(env)+len(museMandatoryEnv))
	for _, entry := range env {
		if name, _, _ := strings.Cut(entry, "="); fixed[name] {
			continue
		}
		out = append(out, entry)
	}
	return append(out, museMandatoryEnv...)
}

// IsMuseSignInError reports Muse Code saying it has no sign-in: `muse acp` ("log in to Muse
// before opening a session", JSON-RPC error -32000) and the CLI's other commands ("not logged
// in: run `muse login` first"), both as Muse Code 1.5.5 words them.
func IsMuseSignInError(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "not logged in") ||
		strings.Contains(message, "log in to muse") ||
		strings.Contains(message, "muse login") ||
		strings.Contains(message, "authentication required") ||
		strings.Contains(message, "not authenticated")
}

type museUsageEnvelope struct {
	SchemaVersion int            `json:"schemaVersion"`
	Allowance     *museAllowance `json:"allowance"`
	Reason        string         `json:"reason"`
	Hint          string         `json:"hint"`
}

type museAllowance struct {
	Tier   string      `json:"tier"`
	Window *museWindow `json:"window"`
	Weekly *museWindow `json:"weekly"`
	AsOfMs int64       `json:"asOfMs"`
	Source string      `json:"source"`
}

type museWindow struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins int64    `json:"windowDurationMins"`
	ResetsAtMs         int64    `json:"resetsAtMs"`
}

// ParseMuseUsage reads Muse Code's subscription allowance from `muse usage --json` (schemaVersion 1).
func ParseMuseUsage(data []byte, now time.Time) (Quota, error) {
	data = bytes.TrimSpace(data)
	var parsed museUsageEnvelope
	if err := json.Unmarshal(data, &parsed); err != nil {
		return Quota{}, fmt.Errorf("muse usage: %w", err)
	}
	if parsed.SchemaVersion != 1 {
		return Quota{}, fmt.Errorf("muse usage: unsupported schemaVersion %d", parsed.SchemaVersion)
	}
	if parsed.Allowance == nil {
		reason := strings.TrimSpace(parsed.Reason)
		hint := cleanQuotaNoteHint(parsed.Hint)
		switch reason {
		case "server_sent_no_usage":
			return Quota{}, ErrMuseNoUsageYet
		case "api_key":
			return Quota{}, ErrMuseAPIKey
		case "no_allowance":
			return Quota{}, ErrMuseNoAllowance
		}
		if IsMuseSignInError(reason) || IsMuseSignInError(hint) {
			return Quota{}, ErrMuseSignIn
		}
		if hint != "" {
			return Quota{}, fmt.Errorf("%w: %s", ErrMuseNoAllowance, hint)
		}
		return Quota{}, ErrMuseNoAllowance
	}

	var windows []Window
	if w, ok := buildMuseWindow("window", musePrimaryWindowMinutes(parsed.Allowance.Window, parsed.Allowance.AsOfMs, now), parsed.Allowance.Window); ok {
		windows = append(windows, w)
	}
	weeklyMins := int64(10080)
	if parsed.Allowance.Weekly != nil && parsed.Allowance.Weekly.WindowDurationMins > 0 {
		weeklyMins = parsed.Allowance.Weekly.WindowDurationMins
	}
	if w, ok := buildMuseWindow("weekly", weeklyMins, parsed.Allowance.Weekly); ok {
		windows = append(windows, w)
	}
	if len(windows) == 0 {
		return Quota{}, fmt.Errorf("muse usage: no allowance windows reported")
	}

	observed := now.UTC()
	if parsed.Allowance.AsOfMs > 0 {
		observed = time.UnixMilli(parsed.Allowance.AsOfMs).UTC()
	}
	return Quota{
		Backend:    BackendMuse,
		Plan:       strings.TrimSpace(parsed.Allowance.Tier),
		Status:     worstStatus(windows),
		Windows:    windows,
		ObservedAt: observed.Format(time.RFC3339),
		Source:     SourceRead,
	}, nil
}

func musePrimaryWindowMinutes(w *museWindow, asOfMs int64, now time.Time) int64 {
	if w == nil {
		return 0
	}
	if w.WindowDurationMins > 0 {
		return w.WindowDurationMins
	}
	if w.ResetsAtMs <= 0 {
		return 0
	}
	refMs := asOfMs
	if refMs <= 0 {
		refMs = now.UTC().UnixMilli()
	}
	if delta := w.ResetsAtMs - refMs; delta > 0 && delta <= 305*60_000 {
		return 300
	}
	return 0
}

func buildMuseWindow(kind string, minutes int64, raw *museWindow) (Window, bool) {
	if raw == nil {
		return Window{}, false
	}
	w := Window{
		Kind:          kind,
		WindowMinutes: max(minutes, 0),
		ResetsAt:      unixMillisRFC3339(raw.ResetsAtMs),
		Status:        StatusAllowed,
	}
	if raw.UsedPercent != nil && !math.IsNaN(*raw.UsedPercent) && !math.IsInf(*raw.UsedPercent, 0) {
		rawPct := *raw.UsedPercent
		w.UsedPercent = percent(rawPct)
		switch {
		case rawPct >= 100 || (w.UsedPercent != nil && *w.UsedPercent >= 100):
			w.Status = StatusRejected
		case rawPct >= 90 || (w.UsedPercent != nil && *w.UsedPercent >= 90):
			w.Status = StatusWarning
		}
	}
	if w.UsedPercent == nil && w.ResetsAt == "" {
		return Window{}, false
	}
	return w, true
}

func unixMillisRFC3339(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func cleanQuotaNoteHint(raw string) string {
	cleaned := strings.ReplaceAll(firstLine(raw), "`", "")
	return strings.Join(strings.Fields(cleaned), " ")
}

// ReadMuseQuota asks Muse Code for its subscription allowance via `muse usage --json` under
// MuseEnv (without `-c` flags, which `muse usage` rejects). It consumes no quota, reads no
// credentials directly, and never calls Meta APIs itself.
func ReadMuseQuota(ctx context.Context, command string, env []string) (Quota, error) {
	if strings.TrimSpace(command) == "" {
		return Quota{}, fmt.Errorf("muse executable not found")
	}
	ctx, cancel := context.WithTimeout(ctx, MuseReadTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, command, "usage", "--json")
	cmd.Env = MuseEnv(env)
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
	out := bytes.TrimSpace(stdout.Bytes())
	detail := strings.TrimSpace(stderr.String())

	if err == nil {
		if len(out) == 0 {
			if IsMuseSignInError(detail) {
				return Quota{}, ErrMuseSignIn
			}
			return Quota{}, fmt.Errorf("muse usage: no output")
		}
		quota, parseErr := ParseMuseUsage(out, time.Now())
		if parseErr != nil && !IsQuotaNote(parseErr) && (IsMuseSignInError(detail) || IsMuseSignInError(string(out))) {
			return Quota{}, ErrMuseSignIn
		}
		return quota, parseErr
	}

	if IsMuseSignInError(detail) || IsMuseSignInError(string(out)) {
		return Quota{}, ErrMuseSignIn
	}
	if ctx.Err() == context.DeadlineExceeded {
		return Quota{}, fmt.Errorf("muse usage did not answer in %s", MuseReadTimeout)
	}
	if len(out) > 0 && json.Valid(out) {
		if _, parseErr := ParseMuseUsage(out, time.Now()); parseErr != nil {
			return Quota{}, parseErr
		}
	}
	if ctx.Err() != nil {
		return Quota{}, fmt.Errorf("muse usage: %w", ctx.Err())
	}
	if detail != "" {
		return Quota{}, fmt.Errorf("muse usage: %w: %s", err, detail)
	}
	return Quota{}, fmt.Errorf("muse usage: %w", err)
}
