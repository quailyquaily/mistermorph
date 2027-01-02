package coderusage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Live `muse usage --json` fixture (schemaVersion 1).
const museUsageSample = `{"schemaVersion":1,"allowance":{"tier":"Muse Code Everyday Usage","window":{"usedPercent":6,"resetsAtMs":1798909186000},"weekly":{"usedPercent":2,"resetsAtMs":1799020800000},"asOfMs":1798891308161,"source":"mint"},"reason":null,"hint":null}`

func TestMuseEnvSetsTheMandatoryVariables(t *testing.T) {
	want := []string{
		"MUSE_NO_AUTO_UPDATE=1",
		"TBH_DISABLE_FEATURE_CONFIG=1",
		"TBH_DISABLE_TELEMETRY=1",
		"MUSE_EXPERIMENTAL_REMOTE_MSP=0",
		"MUSE_EXPERIMENTAL_EXTERNAL_DOOR=0",
		"MUSE_EXPERIMENTAL_MUSE_SERVICE=0",
		"MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=0",
		"MUSE_EXPERIMENTAL_CUA=0",
	}
	in := []string{"PATH=/bin", "MUSE_NO_AUTO_UPDATE=0", "MUSE_EXPERIMENTAL_CUA=1", "HOME=/h", "MUSE_NO_AUTO_UPDATE=", "MUSE_HOME=/kept"}
	got := MuseEnv(in)
	if !slices.Equal(got, append([]string{"PATH=/bin", "HOME=/h", "MUSE_HOME=/kept"}, want...)) {
		t.Fatalf("MuseEnv = %q", got)
	}
	if len(in) != 6 || in[1] != "MUSE_NO_AUTO_UPDATE=0" {
		t.Fatalf("MuseEnv changed its input: %q", in)
	}
	// nil is the process's environment, not an empty one.
	t.Setenv("MM_MUSE_ENV_PROBE", "here")
	t.Setenv("TBH_DISABLE_TELEMETRY", "0")
	got = MuseEnv(nil)
	if !slices.Contains(got, "MM_MUSE_ENV_PROBE=here") || slices.Contains(got, "TBH_DISABLE_TELEMETRY=0") {
		t.Fatalf("MuseEnv(nil) = %q", got)
	}
	for _, entry := range want {
		if !slices.Contains(got, entry) {
			t.Fatalf("MuseEnv(nil) lacks %s", entry)
		}
	}
}

func TestIsMuseSignInError(t *testing.T) {
	for text, want := range map[string]bool{
		"muse usage: not logged in: run `muse login` first": true,
		"log in to Muse before opening a session":           true,
		"Authentication required":                           true,
		"session 0000 not found":                            false,
		"Invalid params: this session offers no mode `x`":   false,
		"": false,
	} {
		if got := IsMuseSignInError(text); got != want {
			t.Errorf("IsMuseSignInError(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestParseMuseUsage(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	q, err := ParseMuseUsage([]byte(museUsageSample), now)
	if err != nil {
		t.Fatalf("ParseMuseUsage(live fixture) error = %v", err)
	}
	wantObserved := time.UnixMilli(1798891308161).UTC().Format(time.RFC3339)
	if q.Backend != BackendMuse || q.Plan != "Muse Code Everyday Usage" || q.Status != StatusAllowed ||
		q.Source != SourceRead || q.ObservedAt != wantObserved || len(q.Windows) != 2 || len(q.Groups) != 0 {
		t.Fatalf("quota = %+v, want observed %s", q, wantObserved)
	}
	w0, w1 := q.Windows[0], q.Windows[1]
	if w0.Kind != "window" || w0.WindowMinutes != 300 || w0.UsedPercent == nil || *w0.UsedPercent != 6 ||
		w0.ResetsAt != time.UnixMilli(1798909186000).UTC().Format(time.RFC3339) || w0.Status != StatusAllowed {
		t.Fatalf("window[0] = %+v", w0)
	}
	if w1.Kind != "weekly" || w1.WindowMinutes != 10080 || w1.UsedPercent == nil || *w1.UsedPercent != 2 ||
		w1.ResetsAt != time.UnixMilli(1799020800000).UTC().Format(time.RFC3339) || w1.Status != StatusAllowed {
		t.Fatalf("window[1] = %+v", w1)
	}

	t.Run("explicit windowDurationMins overrides horizon inference", func(t *testing.T) {
		raw := `{"schemaVersion":1,"allowance":{"tier":"  Pro  ","window":{"usedPercent":12.5,"windowDurationMins":240,"resetsAtMs":1799500000000},"weekly":{"usedPercent":5,"resetsAtMs":1799500000000},"asOfMs":1798891308161}}`
		got, err := ParseMuseUsage([]byte(raw), now)
		if err != nil {
			t.Fatal(err)
		}
		if got.Plan != "Pro" || got.Windows[0].WindowMinutes != 240 || *got.Windows[0].UsedPercent != 12.5 {
			t.Fatalf("quota = %+v", got)
		}
	})

	t.Run("asOfMs omitted falls back to now for ObservedAt and 5h window inference", func(t *testing.T) {
		resetWithin5h := now.Add(200 * time.Minute).UnixMilli()
		raw := `{"schemaVersion":1,"allowance":{"tier":"Pro","window":{"usedPercent":91,"resetsAtMs":` + strconvInt64(resetWithin5h) + `},"weekly":{"usedPercent":10,"resetsAtMs":1799500000000}}}`
		got, err := ParseMuseUsage([]byte(raw), now)
		if err != nil {
			t.Fatal(err)
		}
		if got.ObservedAt != now.UTC().Format(time.RFC3339) || got.Windows[0].WindowMinutes != 300 ||
			got.Windows[0].Status != StatusWarning || got.Status != StatusWarning {
			t.Fatalf("quota = %+v", got)
		}
	})

	t.Run("reset horizon beyond 5h without windowDurationMins leaves WindowMinutes 0", func(t *testing.T) {
		asOf := now.UnixMilli()
		reset6h := now.Add(360 * time.Minute).UnixMilli()
		raw := `{"schemaVersion":1,"allowance":{"tier":"Custom","window":{"usedPercent":15,"resetsAtMs":` + strconvInt64(reset6h) + `},"asOfMs":` + strconvInt64(asOf) + `}}`
		got, err := ParseMuseUsage([]byte(raw), now)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Windows) != 1 || got.Windows[0].WindowMinutes != 0 {
			t.Fatalf("quota = %+v", got)
		}
	})

	t.Run("usedPercent over 100 clamps to 100 and rejects", func(t *testing.T) {
		raw := `{"schemaVersion":1,"allowance":{"tier":"Everyday","window":{"usedPercent":128.4,"windowDurationMins":300,"resetsAtMs":1798909186000},"weekly":{"usedPercent":92,"resetsAtMs":1799020800000},"asOfMs":1798891308161}}`
		got, err := ParseMuseUsage([]byte(raw), now)
		if err != nil {
			t.Fatal(err)
		}
		if *got.Windows[0].UsedPercent != 100 || got.Windows[0].Status != StatusRejected ||
			got.Windows[1].Status != StatusWarning || got.Status != StatusRejected {
			t.Fatalf("quota = %+v", got)
		}
	})

	t.Run("null allowance reasons and errors", func(t *testing.T) {
		noteCases := []struct {
			name        string
			body        string
			wantErr     error
			shouldClear bool
			wantText    string
		}{
			{
				name:        "server_sent_no_usage",
				body:        `{"schemaVersion":1,"allowance":null,"reason":"server_sent_no_usage","hint":null}`,
				wantErr:     ErrMuseNoUsageYet,
				shouldClear: false,
				wantText:    "no usage recorded in the current window yet",
			},
			{
				name:        "api_key",
				body:        `{"schemaVersion":1,"allowance":null,"reason":"api_key","hint":null}`,
				wantErr:     ErrMuseAPIKey,
				shouldClear: true,
				wantText:    "muse is signed in with an API key (no subscription allowance)",
			},
			{
				name:        "no_allowance",
				body:        `{"schemaVersion":1,"allowance":null,"reason":"no_allowance","hint":null}`,
				wantErr:     ErrMuseNoAllowance,
				shouldClear: true,
				wantText:    "muse account has no subscription allowance",
			},
			{
				name:        "unknown reason with backticked hint",
				body:        "{\"schemaVersion\":1,\"allowance\":null,\"reason\":\"org_disabled\",\"hint\":\"Run `muse account` or ask your admin\"}",
				wantErr:     ErrMuseNoAllowance,
				shouldClear: true,
				wantText:    "muse account has no subscription allowance: Run muse account or ask your admin",
			},
		}
		for _, tc := range noteCases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := ParseMuseUsage([]byte(tc.body), now)
				if !errors.Is(err, tc.wantErr) || len(got.Windows) != 0 {
					t.Fatalf("quota = %+v, err = %v, want %v", got, err, tc.wantErr)
				}
				if !IsQuotaNote(err) || ShouldClearSavedQuota(err) != tc.shouldClear {
					t.Fatalf("IsQuotaNote=%v ShouldClearSavedQuota=%v, want true/%v", IsQuotaNote(err), ShouldClearSavedQuota(err), tc.shouldClear)
				}
				if err.Error() != tc.wantText || strings.Contains(err.Error(), "`") {
					t.Fatalf("err.Error() = %q, want %q (no backticks)", err.Error(), tc.wantText)
				}
			})
		}

		errCases := []struct {
			name string
			body string
			want string
		}{
			{name: "invalid JSON", body: "Allowance: 6%", want: "muse usage:"},
			{name: "empty input", body: "", want: "muse usage:"},
			{name: "missing schemaVersion", body: `{}`, want: "unsupported schemaVersion 0"},
			{name: "future schemaVersion with allowance", body: `{"schemaVersion":2,"allowance":{"tier":"Future","window":{"usedPercent":5,"resetsAtMs":1798909186000}}}`, want: "unsupported schemaVersion 2"},
			{name: "future schemaVersion with null allowance", body: `{"schemaVersion":2,"allowance":null,"reason":"future_reason"}`, want: "unsupported schemaVersion 2"},
			{name: "allowance without windows", body: `{"schemaVersion":1,"allowance":{"tier":"Empty"}}`, want: "no allowance windows reported"},
		}
		for _, tc := range errCases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := ParseMuseUsage([]byte(tc.body), now)
				if err == nil || len(got.Windows) != 0 || IsQuotaNote(err) || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("quota = %+v, err = %v, want plain error containing %q", got, err, tc.want)
				}
			})
		}
	})
}

func strconvInt64(v int64) string {
	const digits = "0123456789"
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = digits[v%10]
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func TestReadMuseQuota(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	if _, err := ReadMuseQuota(context.Background(), " ", nil); err == nil || !strings.Contains(err.Error(), "muse executable not found") {
		t.Fatalf("no command: %v", err)
	}

	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	xdgConfig := filepath.Join(home, ".config")
	xdgCache := filepath.Join(home, ".cache")
	for _, p := range []string{home, xdgConfig, xdgCache} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)
	t.Setenv("XDG_CACHE_HOME", xdgCache)

	argsFile := filepath.Join(dir, "args")
	envFile := filepath.Join(dir, "env")
	pwdFile := filepath.Join(dir, "pwd")
	modeFile := filepath.Join(dir, "mode")
	command := filepath.Join(dir, "muse")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" > '" + argsFile + "'\n" +
		"[ \"$#\" = 2 ] && [ \"$1\" = usage ] && [ \"$2\" = --json ] || { echo 'unexpected args' >&2; exit 2; }\n" +
		"env > '" + envFile + "'\n" +
		"pwd -P > '" + pwdFile + "'\n" +
		"case \"$(cat '" + modeFile + "' 2>/dev/null)\" in\n" +
		"no-usage) printf '%s\\n' '{\"schemaVersion\":1,\"allowance\":null,\"reason\":\"server_sent_no_usage\",\"hint\":null}' ;;\n" +
		"api-key) printf '%s\\n' '{\"schemaVersion\":1,\"allowance\":null,\"reason\":\"api_key\",\"hint\":null}' ;;\n" +
		"no-allowance) printf '%s\\n' '{\"schemaVersion\":1,\"allowance\":null,\"reason\":\"no_allowance\",\"hint\":null}' ;;\n" +
		"unauth) echo 'muse usage: not logged in: run `muse login` first' >&2; exit 1 ;;\n" +
		"unauth-stdout) echo 'Not logged in. Run muse login first.'; exit 1 ;;\n" +
		"invalid-json) echo 'not json' ;;\n" +
		"empty) exit 0 ;;\n" +
		"fail) echo 'muse usage: upstream error' >&2; exit 3 ;;\n" +
		"hang) sleep 30 ;;\n" +
		"*) cat <<'JSON'\n" + museUsageSample + "\nJSON\n;;\n" +
		"esac\n"
	if err := os.WriteFile(command, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	setMode := func(mode string) {
		t.Helper()
		if err := os.WriteFile(modeFile, []byte(mode), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	callerEnv := []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + xdgConfig,
		"XDG_CACHE_HOME=" + xdgCache,
		"MUSE_NO_AUTO_UPDATE=0",
		"TBH_DISABLE_FEATURE_CONFIG=0",
		"TBH_DISABLE_TELEMETRY=0",
		"MUSE_EXPERIMENTAL_REMOTE_MSP=1",
		"MUSE_EXPERIMENTAL_EXTERNAL_DOOR=1",
		"MUSE_EXPERIMENTAL_MUSE_SERVICE=1",
		"MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=1",
		"MUSE_EXPERIMENTAL_CUA=1",
	}

	setMode("")
	q, err := ReadMuseQuota(context.Background(), command, callerEnv)
	if err != nil {
		t.Fatalf("ReadMuseQuota() error = %v", err)
	}
	if q.Backend != BackendMuse || q.Plan != "Muse Code Everyday Usage" || len(q.Windows) != 2 ||
		q.Windows[0].WindowMinutes != 300 || *q.Windows[0].UsedPercent != 6 ||
		q.Windows[1].WindowMinutes != 10080 || *q.Windows[1].UsedPercent != 2 {
		t.Fatalf("quota = %+v", q)
	}
	if args, _ := os.ReadFile(argsFile); strings.TrimSpace(string(args)) != "usage --json" {
		t.Fatalf("args = %q, want \"usage --json\"", args)
	}
	seenEnvBytes, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	seenEnv := "\n" + string(seenEnvBytes)
	for _, mandatory := range museMandatoryEnv {
		if !strings.Contains(seenEnv, "\n"+mandatory+"\n") {
			t.Fatalf("child env missing mandatory %q:\n%s", mandatory, seenEnv)
		}
	}
	for _, overridden := range []string{
		"MUSE_NO_AUTO_UPDATE=0",
		"TBH_DISABLE_FEATURE_CONFIG=0",
		"TBH_DISABLE_TELEMETRY=0",
		"MUSE_EXPERIMENTAL_REMOTE_MSP=1",
		"MUSE_EXPERIMENTAL_EXTERNAL_DOOR=1",
		"MUSE_EXPERIMENTAL_MUSE_SERVICE=1",
		"MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=1",
		"MUSE_EXPERIMENTAL_CUA=1",
	} {
		if strings.Contains(seenEnv, "\n"+overridden+"\n") {
			t.Fatalf("caller override %q leaked past MuseEnv:\n%s", overridden, seenEnv)
		}
	}
	realHome, _ := filepath.EvalSymlinks(home)
	if gotPwd, _ := os.ReadFile(pwdFile); strings.TrimSpace(string(gotPwd)) != realHome {
		t.Fatalf("pwd = %q, want %q", strings.TrimSpace(string(gotPwd)), realHome)
	}

	for _, tc := range []struct {
		mode        string
		wantErr     error
		shouldClear bool
	}{
		{"no-usage", ErrMuseNoUsageYet, false},
		{"api-key", ErrMuseAPIKey, true},
		{"no-allowance", ErrMuseNoAllowance, true},
		{"unauth", ErrMuseSignIn, false},
		{"unauth-stdout", ErrMuseSignIn, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			setMode(tc.mode)
			got, err := ReadMuseQuota(context.Background(), command, callerEnv)
			if !errors.Is(err, tc.wantErr) || len(got.Windows) != 0 {
				t.Fatalf("quota = %+v, err = %v, want %v", got, err, tc.wantErr)
			}
			if !IsQuotaNote(err) || ShouldClearSavedQuota(err) != tc.shouldClear || strings.Contains(err.Error(), "`") {
				t.Fatalf("err = %q, IsQuotaNote=%v, ShouldClear=%v", err, IsQuotaNote(err), ShouldClearSavedQuota(err))
			}
		})
	}

	for _, tc := range []struct {
		mode string
		want string
	}{
		{"invalid-json", "muse usage:"},
		{"empty", "muse usage: no output"},
		{"fail", "upstream error"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			setMode(tc.mode)
			got, err := ReadMuseQuota(context.Background(), command, callerEnv)
			if err == nil || len(got.Windows) != 0 || IsQuotaNote(err) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("quota = %+v, err = %v, want plain error containing %q", got, err, tc.want)
			}
		})
	}

	t.Run("timeout", func(t *testing.T) {
		setMode("hang")
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := ReadMuseQuota(ctx, command, callerEnv)
		if err == nil || IsQuotaNote(err) || !strings.Contains(err.Error(), MuseReadTimeout.String()) {
			t.Fatalf("timeout err = %v, want plain error naming %s", err, MuseReadTimeout)
		}
		if elapsed := time.Since(start); elapsed > 10*time.Second {
			t.Fatalf("ReadMuseQuota hung for %s", elapsed)
		}
	})
}

func TestQuotaNotesContainNoRawBackticks(t *testing.T) {
	notes := []error{
		ErrGrokSignIn,
		ErrGrokNoUsageHere,
		ErrGrokTeamManaged,
		ErrCopilotSignIn,
		ErrCopilotUnlimited,
		ErrCopilotNoQuota,
		ErrMuseSignIn,
		ErrMuseNoUsageYet,
		ErrMuseAPIKey,
		ErrMuseNoAllowance,
		ErrClaudeNoSubscriptionLimits,
		ErrAgySignIn,
	}
	for _, err := range notes {
		if strings.Contains(err.Error(), "`") {
			t.Errorf("quota note %q contains raw backtick", err.Error())
		}
	}
}

func TestMuseUsageHost(t *testing.T) {
	if got := Host(BackendMuse); got != "muse-code" {
		t.Fatalf("Host(muse) = %q, want muse-code", got)
	}
	hosts := map[string]string{}
	for _, backend := range Backends {
		host := Host(backend)
		if other, taken := hosts[host]; taken {
			t.Fatalf("%s and %s share the usage host %q", backend, other, host)
		}
		hosts[host] = backend
	}
}
