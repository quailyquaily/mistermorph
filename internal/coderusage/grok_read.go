package coderusage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// GrokReadTimeout bounds both `grok usage --json` and the older CLI's dashboard fallback.
// The other coders' reads get 30 s too.
const GrokReadTimeout = 30 * time.Second

// What `grok usage --json` says in place of a usage limit. Each is a state of the CLI or of the
// account, not a failed read: the quota routes give them as notes (IsQuotaNote), not as errors.
var (
	// ErrGrokSignIn says Grok Build has no sign-in: `grok usage` prints "Error: Not signed in. …"
	// on stderr and exits 1 with nothing on stdout.
	ErrGrokSignIn = errors.New("grok is not signed in: run grok login in a terminal, then try again")
	// ErrGrokNoUsageHere says this grok cannot print the plan's usage from the shell: on its
	// "shell route" it prints "`grok usage` can't show your plan's usage here yet. Run /usage
	// inside grok instead." (grok 1.0.98), and with a background service too old to report usage
	// that the service "can't report usage yet"; both on stderr, exit 1.
	ErrGrokNoUsageHere = errors.New("this grok cannot report the plan's usage outside its own screen yet: update grok, or run /usage inside grok")
	// ErrGrokTeamManaged says the account's limits are its team's ("Usage limits are managed by
	// your team.", exit 0): there is no limit of the user's own to show.
	ErrGrokTeamManaged = errors.New("grok usage limits are managed by your team")
)

// IsQuotaNote reports whether a quota read's error says there is nothing to read (no sign-in, a
// CLI that cannot say, a plan whose limits are a team's, unlimited entitlement) rather than that
// the read failed.
func IsQuotaNote(err error) bool {
	return errors.Is(err, ErrGrokSignIn) || errors.Is(err, ErrGrokNoUsageHere) || errors.Is(err, ErrGrokTeamManaged) ||
		errors.Is(err, ErrCopilotSignIn) || errors.Is(err, ErrCopilotUnlimited) || errors.Is(err, ErrCopilotNoQuota) ||
		errors.Is(err, ErrMuseSignIn) || errors.Is(err, ErrMuseNoUsageYet) || errors.Is(err, ErrMuseAPIKey) || errors.Is(err, ErrMuseNoAllowance) ||
		errors.Is(err, ErrClaudeNoSubscriptionLimits)
}

// ShouldClearSavedQuota reports whether err is an authoritative account response confirming the
// currently signed-in subscription has no metered rate-limit windows, so any stale quota buckets
// cached in usage.db from an earlier account or plan should be cleared rather than displayed above
// the note.
func ShouldClearSavedQuota(err error) bool {
	return errors.Is(err, ErrClaudeNoSubscriptionLimits) ||
		errors.Is(err, ErrMuseAPIKey) ||
		errors.Is(err, ErrMuseNoAllowance)
}

// grokUsageEnvelope is the part of `grok usage --json` read here, as grok 2.0.7 printed it for a
// signed-in Free plan:
//
//	{"status":"ok","plan":"Free","period":null,"usedPercent":0.0,"resetsAt":"2026-12-28T00:55:02Z",
//	 "payAsYouGo":{"mode":"disabled"},"partialFailure":null}
//
// The plain `grok usage` of the same moment said "Plan: Free", "Usage: 0%" and "Next reset:
// December 28, 09:55" (local time), so usedPercent is 0–100 and resetsAt the next reset.
// payAsYouGo and partialFailure have no place in a Quota and are not read.
type grokUsageEnvelope struct {
	Status      string   `json:"status"`
	Plan        string   `json:"plan"`
	Period      *string  `json:"period"`
	UsedPercent *float64 `json:"usedPercent"`
	ResetsAt    string   `json:"resetsAt"`
	Message     string   `json:"message"`
	Error       string   `json:"error"`
}

// grokWindowKind is the kind of the plan's window when the CLI names no period (a Free plan's
// `period` is null): the CLI's own word for the figure ("Usage: 0%").
const grokWindowKind = "usage"

// ParseGrokUsage reads the plan's usage limit from `grok usage --json`: one window of the whole
// subscription, named by the CLI's period. A status other than "ok" is no quota: the team's
// limits are ErrGrokTeamManaged, anything else an error with the status.
func ParseGrokUsage(data []byte, now time.Time) (Quota, error) {
	data = bytes.TrimSpace(data)
	var parsed grokUsageEnvelope
	if err := json.Unmarshal(data, &parsed); err != nil {
		// Not JSON: the sentence a team-metered plan gets, or something unknown.
		if isGrokTeamManaged(string(data)) {
			return Quota{}, ErrGrokTeamManaged
		}
		return Quota{}, fmt.Errorf("grok usage: %w", err)
	}
	status := strings.TrimSpace(parsed.Status)
	detail := firstNonEmpty(firstLine(parsed.Message), firstLine(parsed.Error))
	if status != "ok" {
		if isGrokTeamManaged(status) || isGrokTeamManaged(detail) {
			return Quota{}, ErrGrokTeamManaged
		}
		if IsGrokSignInError(detail) {
			return Quota{}, ErrGrokSignIn
		}
		if status == "" {
			return Quota{}, fmt.Errorf("grok usage: %s", firstNonEmpty(detail, "no status reported"))
		}
		if detail != "" {
			return Quota{}, fmt.Errorf("grok usage: status %q: %s", status, detail)
		}
		return Quota{}, fmt.Errorf("grok usage: status %q", status)
	}
	period := ""
	if parsed.Period != nil {
		period = strings.TrimSpace(*parsed.Period)
	}
	w := Window{
		Kind:          firstNonEmpty(period, grokWindowKind),
		WindowMinutes: grokPeriodMinutes(period),
		Status:        StatusAllowed,
	}
	if parsed.UsedPercent != nil {
		w.UsedPercent = percent(*parsed.UsedPercent)
		if w.UsedPercent != nil && *w.UsedPercent >= 100 {
			w.Status = StatusRejected
		}
	}
	if reset, err := time.Parse(time.RFC3339, strings.TrimSpace(parsed.ResetsAt)); err == nil {
		w.ResetsAt = reset.UTC().Format(time.RFC3339)
	}
	if w.UsedPercent == nil && w.ResetsAt == "" {
		return Quota{}, fmt.Errorf("grok usage: no usage limit reported")
	}
	return Quota{
		Backend:    BackendGrok,
		Plan:       strings.TrimSpace(parsed.Plan),
		Status:     w.Status,
		Windows:    []Window{w},
		ObservedAt: now.UTC().Format(time.RFC3339),
		Source:     SourceRead,
	}, nil
}

// grokPeriodMinutes is a period's length: a week for "weekly". A month has no one length and an
// unnamed or unknown period none that is known: 0, never a guess.
func grokPeriodMinutes(period string) int64 {
	if strings.EqualFold(strings.TrimSpace(period), "weekly") {
		return 10080
	}
	return 0
}

// IsGrokSignInError reports whether the CLI's message says it has no sign-in ("Error: Not signed
// in. To authenticate without a browser, run: grok login --device-code").
func IsGrokSignInError(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "not signed in") || strings.Contains(message, "not logged in") ||
		strings.Contains(message, "authentication required")
}

// isGrokTeamManaged reports the team's limits: the sentence, or the JSON status ("managedByTeam").
func isGrokTeamManaged(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "managed by your team") || strings.Contains(text, "managedbyteam")
}

// isGrokNoUsageHere reports the CLI saying it cannot print the plan's usage from the shell.
func isGrokNoUsageHere(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "can't show your plan's usage here") || strings.Contains(text, "can't report usage yet")
}

// ReadGrokQuota asks Grok Build for its plan's usage limit: `grok usage --json`, which the CLI
// answers without a model or session. Only if the CLI says the shell route cannot report usage,
// try the account-only /usage panel on its dashboard. We never read Grok's credentials or call
// xAI's API ourselves; both reads use the same executable and coder environment, with the
// runtime's proxy inherited only for this quota check.
func ReadGrokQuota(ctx context.Context, command string, env []string) (Quota, error) {
	if strings.TrimSpace(command) == "" {
		return Quota{}, fmt.Errorf("grok executable not found")
	}
	ctx, cancel := context.WithTimeout(ctx, GrokReadTimeout)
	defer cancel()
	env = grokQuotaProxyEnv(env, os.LookupEnv)
	quota, err := readGrokUsageJSON(ctx, command, env)
	if errors.Is(err, ErrGrokNoUsageHere) && ctx.Err() == nil {
		return readGrokDashboardUsage(ctx, command, env)
	}
	return quota, grokQuotaJSONError(err, env)
}

func readGrokUsageJSON(ctx context.Context, command string, env []string) (Quota, error) {
	cmd := exec.CommandContext(ctx, command, "usage", "--json")
	if env != nil {
		cmd.Env = env
	}
	// The read is about the account, not a folder.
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
	if err == nil {
		if len(out) == 0 {
			return Quota{}, fmt.Errorf("grok usage: no output")
		}
		return ParseGrokUsage(out, time.Now())
	}
	if ctx.Err() == context.DeadlineExceeded {
		return Quota{}, fmt.Errorf("grok usage did not answer in %s", GrokReadTimeout)
	}
	detail := strings.TrimSpace(stderr.String())
	switch {
	case IsGrokSignInError(detail):
		return Quota{}, ErrGrokSignIn
	case isGrokNoUsageHere(detail):
		return Quota{}, ErrGrokNoUsageHere
	case isGrokTeamManaged(detail) || isGrokTeamManaged(string(out)):
		return Quota{}, ErrGrokTeamManaged
	}
	// A failed run that still printed an answer says why there.
	if len(out) > 0 && json.Valid(out) {
		if _, parseErr := ParseGrokUsage(out, time.Now()); parseErr != nil {
			return Quota{}, parseErr
		}
	}
	if detail != "" {
		return Quota{}, fmt.Errorf("grok usage: %w: %s", err, detail)
	}
	return Quota{}, fmt.Errorf("grok usage: %w", err)
}
