package coderusage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/shellenv"
)

// What `grok usage --json` printed for a signed-in Free plan (grok 2.0.7, 2026-12-03).
const grokUsageSample = `{
  "status": "ok",
  "plan": "Free",
  "period": null,
  "usedPercent": 0.0,
  "resetsAt": "2026-12-28T00:55:02Z",
  "payAsYouGo": {
    "mode": "disabled"
  },
  "partialFailure": null
}`

// What it printed on stderr without a sign-in (an empty GROK_HOME), exit 1, nothing on stdout.
const grokSignedOut = "Error: Not signed in. To authenticate without a browser, run:\n  grok login --device-code\n\nAlternatively, run `grok login` on a machine with a browser.\n"

func TestParseGrokUsage(t *testing.T) {
	now := time.Date(2026, 12, 3, 11, 15, 0, 0, time.UTC)
	q, err := ParseGrokUsage([]byte(grokUsageSample), now)
	if err != nil {
		t.Fatal(err)
	}
	if q.Backend != BackendGrok || q.Plan != "Free" || q.Status != StatusAllowed || q.Source != SourceRead ||
		q.ObservedAt != "2026-12-03T11:15:00Z" || len(q.Windows) != 1 || len(q.Groups) != 0 {
		t.Fatalf("quota = %+v", q)
	}
	// No period named: the window has no length, and none is made up.
	w := q.Windows[0]
	if w.Kind != "usage" || w.WindowMinutes != 0 || w.UsedPercent == nil || *w.UsedPercent != 0 ||
		w.ResetsAt != "2026-12-28T00:55:02Z" || w.Status != StatusAllowed || w.Group != "" {
		t.Fatalf("window = %+v", w)
	}
	if got := q.Note(now); got != "grok quota: usage 0% used (resets in 24d 13h)" {
		t.Fatalf("note = %q", got)
	}

	cases := []struct {
		name, body string
		kind       string
		minutes    int64
		used       float64
		status     string
	}{
		{"weekly", `{"status":"ok","plan":"SuperGrok","period":"weekly","usedPercent":41.26,"resetsAt":"2026-12-07T00:00:00+09:00"}`, "weekly", 10080, 41.3, StatusAllowed},
		{"a month has no one length", `{"status":"ok","plan":"SuperGrok","period":"monthly","usedPercent":12,"resetsAt":"2026-12-28T00:55:02Z"}`, "monthly", 0, 12, StatusAllowed},
		{"an unknown period keeps its name", `{"status":"ok","period":"fortnightly","usedPercent":3}`, "fortnightly", 0, 3, StatusAllowed},
		{"at the limit", `{"status":"ok","period":"weekly","usedPercent":100}`, "weekly", 10080, 100, StatusRejected},
		{"past the limit", `{"status":"ok","period":"weekly","usedPercent":130.5}`, "weekly", 10080, 100, StatusRejected},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q, err := ParseGrokUsage([]byte(c.body), now)
			if err != nil {
				t.Fatal(err)
			}
			w := q.Windows[0]
			if len(q.Windows) != 1 || w.Kind != c.kind || w.WindowMinutes != c.minutes || w.UsedPercent == nil || *w.UsedPercent != c.used ||
				w.Status != c.status || q.Status != c.status {
				t.Fatalf("quota = %+v", q)
			}
		})
	}
	// A reset in another zone is kept in UTC; a figure the CLI left out stays unknown.
	q, err = ParseGrokUsage([]byte(`{"status":"ok","period":"weekly","resetsAt":"2026-12-07T00:00:00+09:00"}`), now)
	if err != nil || q.Windows[0].UsedPercent != nil || q.Windows[0].ResetsAt != "2026-12-06T15:00:00Z" {
		t.Fatalf("quota = %+v, %v", q, err)
	}
}

func TestParseGrokUsageWithoutAQuota(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name, body string
		is         error
		text       string
	}{
		{"team status", `{"status":"managedByTeam"}`, ErrGrokTeamManaged, ""},
		{"team sentence", "Usage limits are managed by your team.\n", ErrGrokTeamManaged, ""},
		{"team message", `{"status":"unavailable","message":"Usage limits are managed by your team."}`, ErrGrokTeamManaged, ""},
		{"signed out status", `{"status":"error","message":"Not signed in."}`, ErrGrokSignIn, ""},
		{"another status", `{"status":"unavailable","message":"billing is down\nmore"}`, nil, `grok usage: status "unavailable": billing is down`},
		{"a bare status", `{"status":"limited"}`, nil, `grok usage: status "limited"`},
		{"no status", `{"plan":"Free","usedPercent":3}`, nil, "grok usage: no status reported"},
		{"ok with nothing", `{"status":"ok","plan":"Free"}`, nil, "grok usage: no usage limit reported"},
		{"not JSON", "Plan: Free\nUsage: 0%\n", nil, "grok usage: invalid character"},
		{"empty", "", nil, "grok usage: unexpected end of JSON input"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q, err := ParseGrokUsage([]byte(c.body), now)
			if err == nil || len(q.Windows) != 0 || q.Backend != "" {
				t.Fatalf("quota = %+v, error = %v", q, err)
			}
			if c.is != nil {
				if !errors.Is(err, c.is) || !IsQuotaNote(err) {
					t.Fatalf("error = %v, want %v", err, c.is)
				}
				return
			}
			if !strings.HasPrefix(err.Error(), c.text) || IsQuotaNote(err) {
				t.Fatalf("error = %v, want %q", err, c.text)
			}
		})
	}
}

// A stand-in grok replays what the CLI printed: the read runs `grok usage --json` in the
// environment it is given, and tells a quota, a state with nothing to read, and a failure apart.
func TestReadGrokQuota(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	envFile := filepath.Join(dir, "env")
	fallbackFile := filepath.Join(dir, "fallback")
	grok := filepath.Join(dir, "grok")
	write := func(t *testing.T, body string) {
		t.Helper()
		script := "#!/bin/sh\n[ \"$*\" = 'usage --json' ] || { : > '" + fallbackFile + "'; exit 1; }\necho \"$@\" > '" + argsFile + "'\nenv > '" + envFile + "'\n" + body
		if err := os.Remove(fallbackFile); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.WriteFile(grok, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SERVICE_SECRET", "do-not-leak")
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + dir}

	write(t, "cat <<'JSON'\n"+grokUsageSample+"\nJSON\n")
	q, err := ReadGrokQuota(context.Background(), grok, env)
	if err != nil {
		t.Fatal(err)
	}
	if q.Backend != BackendGrok || q.Plan != "Free" || len(q.Windows) != 1 || *q.Windows[0].UsedPercent != 0 || q.Windows[0].ResetsAt != "2026-12-28T00:55:02Z" {
		t.Fatalf("quota = %+v", q)
	}
	if _, err := os.Stat(fallbackFile); !os.IsNotExist(err) {
		t.Fatalf("successful JSON read must not run the dashboard: %v", err)
	}
	if args, _ := os.ReadFile(argsFile); strings.TrimSpace(string(args)) != "usage --json" {
		t.Fatalf("args = %q", args)
	}
	if seen, _ := os.ReadFile(envFile); !strings.Contains("\n"+string(seen), "\nHOME="+dir+"\n") || strings.Contains(string(seen), "SERVICE_SECRET") {
		t.Fatalf("the read's environment:\n%s", seen)
	}

	stderr := func(text string, code string) string {
		return "cat >&2 <<'TEXT'\n" + text + "\nTEXT\nexit " + code + "\n"
	}
	cases := []struct {
		name, body string
		is         error
		text       string
	}{
		{"signed out", stderr(strings.TrimSpace(grokSignedOut), "1"), ErrGrokSignIn, ""},
		{"the shell route", stderr("Error: `grok usage` can't show your plan's usage here yet. Run /usage inside grok instead.", "1"), ErrGrokNoUsageHere, ""},
		{"an old background service", stderr("Error: Grok's background service can't report usage yet.", "1"), ErrGrokNoUsageHere, ""},
		{"a team's limits, in words", "echo 'Usage limits are managed by your team.'\n", ErrGrokTeamManaged, ""},
		{"a team's limits, as JSON", "echo '{\"status\":\"managedByTeam\"}'\n", ErrGrokTeamManaged, ""},
		{"another status", "echo '{\"status\":\"unavailable\"}'\n", nil, `grok usage: status "unavailable"`},
		{"a failure with an answer", "echo '{\"status\":\"unavailable\",\"message\":\"billing is down\"}'\nexit 1\n", nil, `grok usage: status "unavailable": billing is down`},
		{"a failure", stderr("Error: connection refused", "3"), nil, "grok usage: exit status 3: Error: connection refused"},
		{"a silent failure", "exit 2\n", nil, "grok usage: exit status 2"},
		{"nothing printed", "exit 0\n", nil, "grok usage: no output"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			write(t, c.body)
			q, err := ReadGrokQuota(context.Background(), grok, env)
			if err == nil || len(q.Windows) != 0 {
				t.Fatalf("quota = %+v, error = %v", q, err)
			}
			if c.is != ErrGrokNoUsageHere {
				if _, err := os.Stat(fallbackFile); !os.IsNotExist(err) {
					t.Fatalf("unexpected dashboard fallback: %v", err)
				}
			}
			if c.is != nil {
				if !errors.Is(err, c.is) || !IsQuotaNote(err) {
					t.Fatalf("error = %v, want %v", err, c.is)
				}
				return
			}
			if err.Error() != c.text || IsQuotaNote(err) {
				t.Fatalf("error = %q, want %q", err, c.text)
			}
		})
	}

	if _, err := ReadGrokQuota(context.Background(), " ", env); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("without a command: %v", err)
	}
	// A read that is given up says so, and is not a note.
	write(t, "sleep 30\n")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := ReadGrokQuota(ctx, grok, env); err == nil || IsQuotaNote(err) || time.Since(start) > 10*time.Second {
		t.Fatalf("a stopped read: %v after %s", err, time.Since(start))
	}
}

// Opt in to read the installed, signed-in CLI's quota (JSON or dashboard; no model call).
func TestInstalledGrokUsage(t *testing.T) {
	if os.Getenv("MISTERMORPH_TEST_GROK") != "1" {
		t.Skip("set MISTERMORPH_TEST_GROK=1 to read the installed CLI's usage")
	}
	command, env, err := shellenv.CoderEnv{}.Command(BackendGrok)
	if err != nil {
		t.Fatal(err)
	}
	q, err := ReadGrokQuota(context.Background(), command, env)
	if err != nil {
		t.Fatal(err)
	}
	if q.Backend != BackendGrok || len(q.Windows) != 1 {
		t.Fatalf("quota = %+v", q)
	}
	t.Logf("plan=%q %s", q.Plan, q.Note(time.Now()))
}
