package daemonruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/spf13/viper"
)

func TestCoderQuotaRoutes(t *testing.T) {
	stateDir := t.TempDir()
	paths := testRuntimePaths(stateDir)
	store := openTestUsageStore(t, paths.UsageDBPath)
	used := 12.0
	if err := coderusage.StoreQuota(context.Background(), store, coderusage.Quota{
		Backend: "claude", Status: coderusage.StatusAllowed, ObservedAt: "2026-11-13T09:00:00Z", Source: coderusage.SourceRun,
		Windows: []coderusage.Window{{Kind: "five_hour", WindowMinutes: 300, UsedPercent: &used}},
	}); err != nil {
		t.Fatal(err)
	}

	// Codex is installed, Claude Code is not (at first); the Codex read answers once, then fails.
	origFind, origRead := findCoderCommand, readCoderQuota
	t.Cleanup(func() { findCoderCommand, readCoderQuota = origFind, origRead })
	claudeInstalled := false
	findCoderCommand = func(name string, _ shellenv.CoderEnv) (string, []string, error) {
		if name == "codex" || (name == "claude" && claudeInstalled) {
			return "/bin/" + name, nil, nil
		}
		return "", nil, errors.New("not found")
	}
	reads, claudeReads := 0, 0
	readCoderQuota = func(_ context.Context, backend string, _ shellenv.CoderEnv) (coderusage.Quota, error) {
		if backend == "claude" {
			claudeReads++
			session := 70.0
			return coderusage.Quota{Backend: "claude", Status: coderusage.StatusAllowed, ObservedAt: "2026-11-13T11:00:00Z", Source: coderusage.SourceRead,
				Windows: []coderusage.Window{{Kind: "five_hour", WindowMinutes: 300, UsedPercent: &session}}}, nil
		}
		reads++
		if reads > 1 {
			return coderusage.Quota{}, errors.New("not logged in")
		}
		weekly := 9.0
		return coderusage.Quota{Backend: "codex", Plan: "pro", Status: coderusage.StatusAllowed, ObservedAt: "2026-11-13T10:00:00Z", Source: coderusage.SourceRead,
			Windows: []coderusage.Window{{Kind: "primary", WindowMinutes: 10080, UsedPercent: &weekly}}}, nil
	}

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: paths})
	call := func(method, path string) (int, coderQuotaPayload) {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var payload coderQuotaPayload
		_ = json.Unmarshal(rec.Body.Bytes(), &payload)
		return rec.Code, payload
	}

	// GET reads nothing live: the saved Claude quota, and which CLIs are here.
	code, payload := call(http.MethodGet, "/stats/coder/quota")
	if code != http.StatusOK || reads != 0 || len(payload.Quotas) != 1 || payload.Quotas[0].Backend != "claude" {
		t.Fatalf("GET = %d %+v (reads %d)", code, payload, reads)
	}
	if !payload.Available["codex"] || payload.Available["claude"] {
		t.Fatalf("available = %v", payload.Available)
	}

	// A refresh reads Codex's and keeps it.
	code, payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if code != http.StatusOK || reads != 1 || len(payload.Quotas) != 2 || payload.Quotas[1].Backend != "codex" || payload.Quotas[1].Plan != "pro" || len(payload.Errors) != 0 {
		t.Fatalf("refresh = %d %+v", code, payload)
	}
	// A failed read says why and keeps the last quota.
	code, payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if code != http.StatusOK || payload.Errors["codex"] != "not logged in" || len(payload.Quotas) != 2 {
		t.Fatalf("failed refresh = %d %+v", code, payload)
	}
	if claudeReads != 0 {
		t.Fatalf("read Claude Code's quota without the CLI: %d", claudeReads)
	}
	// With Claude Code installed, a refresh reads its quota too (/usage), whatever Codex's does.
	claudeInstalled = true
	code, payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if code != http.StatusOK || claudeReads != 1 || payload.Errors["codex"] != "not logged in" || payload.Errors["claude"] != "" {
		t.Fatalf("refresh with claude = %d %+v", code, payload)
	}
	if q := payload.Quotas[0]; q.Backend != "claude" || q.Source != coderusage.SourceRead || *q.Windows[0].UsedPercent != 70 {
		t.Fatalf("claude quota = %+v", q)
	}

	// Switching to a Claude subscription confirmed to have no usage limit windows clears stale tanks
	// from usage.db and reports a grey note instead of showing old tanks above an error.
	origClaudeRead := readCoderQuota
	readCoderQuota = func(ctx context.Context, backend string, env shellenv.CoderEnv) (coderusage.Quota, error) {
		if backend == "claude" {
			return coderusage.Quota{}, coderusage.ErrClaudeNoSubscriptionLimits
		}
		return origClaudeRead(ctx, backend, env)
	}
	code, payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if code != http.StatusOK || payload.Notes["claude"] != coderusage.ErrClaudeNoSubscriptionLimits.Error() || payload.Errors["claude"] != "" {
		t.Fatalf("unmetered claude refresh = %d %+v", code, payload)
	}
	for _, q := range payload.Quotas {
		if q.Backend == "claude" {
			t.Fatalf("stale claude tanks remained after confirmed unmetered subscription: %+v", payload.Quotas)
		}
	}
	readCoderQuota = origClaudeRead

	for _, c := range []struct{ method, path string }{{http.MethodPost, "/stats/coder/quota"}, {http.MethodGet, "/stats/coder/quota/refresh"}} {
		if code, _ := call(c.method, c.path); code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s = %d", c.method, c.path, code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/stats/coder/quota", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a token = %d", rec.Code)
	}
}

// The quota routes find and start a CLI as the coder tool does: in the bash tool's environment,
// with the coder's PATH and, without tools.coder.path_extra, the default install locations.
func TestCoderQuotaRoutesUseTheCoderEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	root := t.TempDir()
	paths := testRuntimePaths(filepath.Join(root, "state"))
	defaultDir := filepath.Join(root, "home", ".local", "bin")
	bashDir := filepath.Join(root, "bash")
	for _, dir := range []string{defaultDir, bashDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(root, "env")
	// A stand-in app server that writes down its environment, then answers the rate limits read.
	body := "#!/bin/sh\n[ \"$1\" = app-server ] && [ \"$2\" = -c ] && [ \"$3\" = analytics.enabled=false ] && [ $# = 3 ] || exit 2\nenv > '" + envFile + "'\nread -r a\nprintf '%s\\n' '{\"id\":1,\"result\":{}}'\nread -r b\nread -r c\n" +
		"printf '%s\\n' '{\"id\":2,\"result\":{\"rateLimits\":{\"planType\":\"pro\",\"primary\":{\"usedPercent\":9,\"windowDurationMins\":10080,\"resetsAt\":1795046400}}}}'\n"
	if err := os.WriteFile(filepath.Join(defaultDir, "codex"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("SERVICE_SECRET", "do-not-leak")
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex-home"))

	origEnv := coderEnvFromSettings
	t.Cleanup(func() { coderEnvFromSettings = origEnv })
	// The machine's own install locations are never searched: the test gives the list.
	coderEnvFromSettings = func(settings agentsettings.Reader) shellenv.CoderEnv {
		env := origEnv(settings)
		env.DefaultDirs = func() []string { return []string{defaultDir} }
		return env
	}
	serve := func(settings map[string]any) func(method, path string) coderQuotaPayload {
		reader := viper.New()
		for key, value := range settings {
			reader.Set(key, value)
		}
		mux := http.NewServeMux()
		RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: paths, AgentSettingsReader: reader})
		return func(method, path string) coderQuotaPayload {
			t.Helper()
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			var payload coderQuotaPayload
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body.String())
			}
			return payload
		}
	}

	call := serve(map[string]any{
		"tools.bash.path_extra":        []string{bashDir},
		"tools.bash.injected_env_vars": []any{"CODEX_HOME"},
	})
	if payload := call(http.MethodGet, "/stats/coder/quota"); !payload.Available["codex"] || payload.Available["claude"] {
		t.Fatalf("available = %v, want codex from the default install location only", payload.Available)
	}
	payload := call(http.MethodPost, "/stats/coder/quota/refresh")
	if len(payload.Errors) != 0 || len(payload.Quotas) != 1 || payload.Quotas[0].Backend != "codex" || payload.Quotas[0].Plan != "pro" {
		t.Fatalf("refresh = %+v", payload)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	got := "\n" + string(data)
	for _, want := range []string{
		"\nPATH=" + bashDir + ":/usr/bin:/bin:" + defaultDir + "\n",
		"\nCODEX_HOME=" + filepath.Join(root, "codex-home") + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("the read's environment lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "SERVICE_SECRET") || strings.Contains(got, "do-not-leak") {
		t.Fatalf("a secret reached the quota read:\n%s", got)
	}

	// With tools.coder.path_extra set the default locations are not searched.
	call = serve(map[string]any{"tools.coder.path_extra": []string{filepath.Join(root, "empty")}})
	if payload := call(http.MethodGet, "/stats/coder/quota"); payload.Available["codex"] || payload.Available["claude"] {
		t.Fatalf("available = %v, want none", payload.Available)
	}
}

// Three coders: the Antigravity CLI is found and read as the other two, with the stand-in agy the
// routes' own lookup finds in a default install location, and its quota keeps its model groups.
func TestCoderQuotaRoutesWithAgy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	paths := testRuntimePaths(t.TempDir())
	binDir := t.TempDir()
	usage := `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[` +
		`{"name":"Gemini Models","description":"Models within this group: Gemini 3.8 Flash","buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.25,"reset_time":"2026-11-22T12:15:22Z"}]},` +
		`{"name":"Claude and GPT models","description":"Models within this group: Claude Sonnet 4.6, GPT-OSS 120B","buckets":[{"id":"3p-weekly","window":"weekly","remaining_fraction":0,"reset_time":"2026-11-22T12:15:36Z"}]}]}}}`
	envFile := filepath.Join(binDir, "env")
	script := "#!/bin/sh\nenv > '" + envFile + "'\nif [ -f '" + filepath.Join(binDir, "broken") + "' ]; then echo 'jetski: backend unavailable' >&2; exit 1; fi\nprintf '%s\\n' '" + usage + "'\n"
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// Found in a default install location, and read in the coder's environment: the service's
	// own variables do not reach it. The machine's own install locations are never searched.
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("SERVICE_SECRET", "do-not-leak")
	origEnv := coderEnvFromSettings
	t.Cleanup(func() { coderEnvFromSettings = origEnv })
	coderEnvFromSettings = func(settings agentsettings.Reader) shellenv.CoderEnv {
		env := origEnv(settings)
		env.DefaultDirs = func() []string { return []string{binDir} }
		return env
	}

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: paths})
	call := func(method, path string) (int, coderQuotaPayload, string) {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var payload coderQuotaPayload
		_ = json.Unmarshal(rec.Body.Bytes(), &payload)
		return rec.Code, payload, rec.Body.String()
	}

	code, payload, _ := call(http.MethodGet, "/stats/coder/quota")
	if code != http.StatusOK || len(payload.Quotas) != 0 || len(payload.Available) != 6 || !payload.Available["agy"] || payload.Available["codex"] || payload.Available["claude"] {
		t.Fatalf("GET = %d %+v", code, payload)
	}
	code, payload, body := call(http.MethodPost, "/stats/coder/quota/refresh")
	if code != http.StatusOK || len(payload.Quotas) != 1 || len(payload.Errors) != 0 {
		t.Fatalf("refresh = %d %+v", code, payload)
	}
	q := payload.Quotas[0]
	if q.Backend != "agy" || q.Status != coderusage.StatusWarning || len(q.Windows) != 2 || len(q.Groups) != 2 ||
		q.Windows[0].Group != "Gemini Models" || *q.Windows[0].UsedPercent != 75 || q.Windows[1].Status != coderusage.StatusRejected || *q.Windows[1].UsedPercent != 100 {
		t.Fatalf("agy quota = %+v", q)
	}
	for _, want := range []string{`"group":"Gemini Models"`, `"groups":[{"name":"Gemini Models","models":["Gemini 3.8 Flash"]}`, `"kind":"3p-weekly"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body lacks %s: %s", want, body)
		}
	}
	seen, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := "\n" + string(seen); !strings.Contains(got, "\nPATH=/usr/bin:/bin:"+binDir+"\n") || strings.Contains(got, "SERVICE_SECRET") {
		t.Fatalf("the agy read's environment:\n%s", got)
	}
	// A failed read says why and keeps the last quota.
	if err := os.WriteFile(filepath.Join(binDir, "broken"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, payload, _ = call(http.MethodPost, "/stats/coder/quota/refresh")
	if code != http.StatusOK || !strings.Contains(payload.Errors["agy"], "backend unavailable") || len(payload.Quotas) != 1 || len(payload.Quotas[0].Windows) != 2 {
		t.Fatalf("failed refresh = %d %+v", code, payload)
	}
}

// Four coders: Grok Build is found and read as the others, with a stand-in grok replaying what
// `grok usage --json` printed (grok 2.0.7, 2026-12-03). Its plan's usage limit is kept in usage.db;
// a missing sign-in, a CLI that cannot say and a team's limits are notes, not errors and not
// quotas; a failed read is an error and keeps the last quota. No other coder's reader runs on it.
func TestCoderQuotaRoutesLeaveGrokAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	paths := testRuntimePaths(t.TempDir())
	binDir := t.TempDir()
	ran := filepath.Join(binDir, "ran")
	envFile := filepath.Join(binDir, "env")
	mode := filepath.Join(binDir, "mode")
	usage := `{"status":"ok","plan":"Free","period":null,"usedPercent":0.0,"resetsAt":"2026-12-28T00:55:02Z","payAsYouGo":{"mode":"disabled"},"partialFailure":null}`
	script := "#!/bin/sh\n[ \"$*\" = 'usage --json' ] || exit 64\necho \"$@\" >> '" + ran + "'\nenv > '" + envFile + "'\n" +
		"case \"$(cat '" + mode + "' 2>/dev/null)\" in\n" +
		"signed-out) printf '%s\\n' 'Error: Not signed in. To authenticate without a browser, run:' '  grok login --device-code' >&2; exit 1 ;;\n" +
		"shell-route) printf '%s\\n' \"Error: \\`grok usage\\` can't show your plan's usage here yet. Run /usage inside grok instead.\" >&2; exit 1 ;;\n" +
		"team) printf '%s\\n' 'Usage limits are managed by your team.' ;;\n" +
		"used) printf '%s\\n' '{\"status\":\"ok\",\"plan\":\"SuperGrok\",\"period\":\"weekly\",\"usedPercent\":41.5,\"resetsAt\":\"2026-12-28T00:55:02Z\"}' ;;\n" +
		"odd) printf '%s\\n' '{\"status\":\"unavailable\"}' ;;\n" +
		"broken) echo 'Error: connection refused' >&2; exit 1 ;;\n" +
		"*) printf '%s\\n' '" + usage + "' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(binDir, "grok"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	setMode := func(value string) {
		t.Helper()
		if err := os.WriteFile(mode, []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("SERVICE_SECRET", "do-not-leak")
	origEnv := coderEnvFromSettings
	t.Cleanup(func() { coderEnvFromSettings = origEnv })
	coderEnvFromSettings = func(settings agentsettings.Reader) shellenv.CoderEnv {
		env := origEnv(settings)
		env.DefaultDirs = func() []string { return []string{binDir} }
		return env
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: paths})
	call := func(method, path string) (coderQuotaPayload, string) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var payload coderQuotaPayload
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body.String())
		}
		return payload, rec.Body.String()
	}
	runs := func() []string {
		data, _ := os.ReadFile(ran)
		return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(data)), " ", "_"))
	}

	// Listed with the other four, and nothing started before a refresh.
	payload, _ := call(http.MethodGet, "/stats/coder/quota")
	if len(payload.Available) != 6 || !payload.Available["grok"] || payload.Available["codex"] || len(payload.Quotas) != 0 || len(payload.Errors) != 0 || len(payload.Notes) != 0 {
		t.Fatalf("GET = %+v", payload)
	}
	if got := runs(); len(got) != 0 {
		t.Fatalf("grok was started by a GET: %v", got)
	}

	// A refresh runs `grok usage --json`, once, in the coder's environment, and keeps the answer.
	payload, body := call(http.MethodPost, "/stats/coder/quota/refresh")
	if len(payload.Quotas) != 1 || len(payload.Errors) != 0 || len(payload.Notes) != 0 {
		t.Fatalf("refresh = %s", body)
	}
	q := payload.Quotas[0]
	if q.Backend != "grok" || q.Plan != "Free" || q.Status != coderusage.StatusAllowed || q.Source != coderusage.SourceRead || len(q.Windows) != 1 || len(q.Groups) != 0 ||
		q.Windows[0].Kind != "usage" || q.Windows[0].WindowMinutes != 0 || q.Windows[0].UsedPercent == nil || *q.Windows[0].UsedPercent != 0 ||
		q.Windows[0].ResetsAt != "2026-12-28T00:55:02Z" {
		t.Fatalf("grok quota = %+v", q)
	}
	// Nothing of the answer that a Quota has no place for is passed on.
	for _, absent := range []string{"payAsYouGo", "partialFailure", "window_minutes"} {
		if strings.Contains(body, absent) {
			t.Fatalf("body has %s: %s", absent, body)
		}
	}
	if got := runs(); len(got) != 1 || got[0] != "usage_--json" {
		t.Fatalf("grok runs = %v", got)
	}
	seen, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := "\n" + string(seen); !strings.Contains(got, "\nPATH=/usr/bin:/bin:"+binDir+"\n") || strings.Contains(got, "SERVICE_SECRET") {
		t.Fatalf("the grok read's environment:\n%s", got)
	}
	// The saved quota is what a GET gives, without another run.
	payload, _ = call(http.MethodGet, "/stats/coder/quota")
	if len(payload.Quotas) != 1 || payload.Quotas[0].Backend != "grok" || payload.Quotas[0].Plan != "Free" || len(runs()) != 1 {
		t.Fatalf("GET after the refresh = %+v (runs %v)", payload, runs())
	}

	// States with nothing to read: a note each, no error, and the last quota stays.
	for _, c := range []struct{ mode, note string }{
		{"signed-out", coderusage.ErrGrokSignIn.Error()},
		{"shell-route", coderusage.ErrGrokNoUsageHere.Error()},
		{"team", coderusage.ErrGrokTeamManaged.Error()},
	} {
		setMode(c.mode)
		payload, body = call(http.MethodPost, "/stats/coder/quota/refresh")
		if payload.Notes["grok"] != c.note || len(payload.Errors) != 0 || len(payload.Quotas) != 1 || payload.Quotas[0].Plan != "Free" {
			t.Fatalf("%s refresh = %s", c.mode, body)
		}
	}
	// A status that is not "ok" and a failed run are errors, and store nothing.
	for _, c := range []struct{ mode, want string }{{"odd", `status "unavailable"`}, {"broken", "connection refused"}} {
		setMode(c.mode)
		payload, body = call(http.MethodPost, "/stats/coder/quota/refresh")
		if !strings.Contains(payload.Errors["grok"], c.want) || len(payload.Notes) != 0 || len(payload.Quotas) != 1 || payload.Quotas[0].Plan != "Free" {
			t.Fatalf("%s refresh = %s", c.mode, body)
		}
	}
	// A later answer replaces the saved one: a named period gives the window its length.
	setMode("used")
	payload, body = call(http.MethodPost, "/stats/coder/quota/refresh")
	if len(payload.Quotas) != 1 || len(payload.Errors) != 0 || len(payload.Notes) != 0 {
		t.Fatalf("refresh = %s", body)
	}
	if q := payload.Quotas[0]; q.Plan != "SuperGrok" || q.Windows[0].Kind != "weekly" || q.Windows[0].WindowMinutes != 10080 || *q.Windows[0].UsedPercent != 41.5 {
		t.Fatalf("grok quota = %+v", q)
	}
	// Every run was the one command.
	for _, got := range runs() {
		if got != "usage_--json" {
			t.Fatalf("grok runs = %v", runs())
		}
	}

	// Asked for directly, it is grok's own reader on the grok command, never another coder's.
	env := coderEnvFromSettings(viper.New())
	setMode("")
	direct, err := readCoderQuota(context.Background(), coderusage.BackendGrok, env)
	if err != nil || direct.Backend != coderusage.BackendGrok || direct.Plan != "Free" {
		t.Fatalf("readCoderQuota(grok) = %+v, %v", direct, err)
	}
	if _, err := readCoderQuota(context.Background(), "other", env); err == nil {
		t.Fatal("an unknown coder was read")
	}
}

func TestCoderQuotaRoutesWithCopilot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	paths := testRuntimePaths(t.TempDir())
	binDir := t.TempDir()
	mode := filepath.Join(binDir, "mode")
	script := "#!/bin/sh\n" +
		"case \"$*\" in *'--headless --stdio --no-auto-update --disable-builtin-mcps'*) ;; *) exit 64 ;; esac\n" +
		"m=$(cat '" + mode + "' 2>/dev/null)\n" +
		"case \"$m\" in\n" +
		"unauth) body='{\"jsonrpc\":\"2.0\",\"id\":1,\"error\":{\"code\":-32603,\"message\":\"Not authenticated. Please authenticate first.\"}}' ;;\n" +
		"unlimited) body='{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"quotaSnapshots\":{\"premium_interactions\":{\"isUnlimitedEntitlement\":true,\"hasQuota\":true}}}}' ;;\n" +
		"*) body='{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"quotaSnapshots\":{\"premium_interactions\":{\"isUnlimitedEntitlement\":false,\"remainingPercentage\":80,\"resetDate\":\"2027-01-01T00:00:00.000Z\",\"hasQuota\":true}}}}' ;;\n" +
		"esac\n" +
		"len=$(printf '%s' \"$body\" | wc -c | tr -d ' ')\n" +
		"printf 'Content-Length: %s\\r\\n\\r\\n%s' \"$len\" \"$body\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "copilot"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	origEnv := coderEnvFromSettings
	t.Cleanup(func() { coderEnvFromSettings = origEnv })
	coderEnvFromSettings = func(settings agentsettings.Reader) shellenv.CoderEnv {
		env := origEnv(settings)
		env.DefaultDirs = func() []string { return []string{binDir} }
		return env
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: paths})
	call := func(method, path string) coderQuotaPayload {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var payload coderQuotaPayload
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body.String())
		}
		return payload
	}

	payload := call(http.MethodGet, "/stats/coder/quota")
	if len(payload.Available) != 6 || !payload.Available["copilot"] {
		t.Fatalf("GET = %+v", payload)
	}
	payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if len(payload.Quotas) != 1 || payload.Quotas[0].Backend != coderusage.BackendCopilot || len(payload.Errors) != 0 || len(payload.Notes) != 0 {
		t.Fatalf("refresh = %+v", payload)
	}
	if w := payload.Quotas[0].Windows[0]; w.Kind != "monthly" || w.UsedPercent == nil || *w.UsedPercent != 20 {
		t.Fatalf("window = %+v", w)
	}

	// Unauthenticated and unlimited states return grey notes, not errors.
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"unauth", coderusage.ErrCopilotSignIn.Error()},
		{"unlimited", coderusage.ErrCopilotUnlimited.Error()},
	} {
		if err := os.WriteFile(mode, []byte(tc.mode), 0o644); err != nil {
			t.Fatal(err)
		}
		payload = call(http.MethodPost, "/stats/coder/quota/refresh")
		if payload.Notes["copilot"] != tc.want || len(payload.Errors) != 0 {
			t.Fatalf("%s refresh = %+v", tc.mode, payload)
		}
	}
}

// Six coders: Muse Code's allowance is read via `muse usage --json` under MuseEnv, persisted in
// usage.db, preserved across transient notes/errors (`server_sent_no_usage`, missing sign-in,
// broken upstream), and cleared when the account confirms `api_key` or `no_allowance`.
func TestCoderQuotaRoutesWithMuse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	paths := testRuntimePaths(filepath.Join(root, "state"))
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	modePath := filepath.Join(binDir, "mode")
	seen := filepath.Join(binDir, "seen")
	envFile := filepath.Join(binDir, "env")
	usageJSON := `{"schemaVersion":1,"allowance":{"tier":"Muse Code Everyday Usage","window":{"usedPercent":6,"resetsAtMs":1798909186000},"weekly":{"usedPercent":2,"resetsAtMs":1799020800000},"asOfMs":1798891308161,"source":"mint"},"reason":null,"hint":null}`
	script := "#!/bin/sh\n" +
		"[ \"$#\" = 2 ] && [ \"$1\" = usage ] && [ \"$2\" = --json ] || exit 64\n" +
		"printf '%s\\n' \"$*\" >> '" + seen + "'\n" +
		"env > '" + envFile + "'\n" +
		"case \"$(cat '" + modePath + "' 2>/dev/null)\" in\n" +
		"signedin) printf '%s\\n' '" + usageJSON + "' ;;\n" +
		"no-usage) printf '%s\\n' '{\"schemaVersion\":1,\"allowance\":null,\"reason\":\"server_sent_no_usage\",\"hint\":null}' ;;\n" +
		"api-key) printf '%s\\n' '{\"schemaVersion\":1,\"allowance\":null,\"reason\":\"api_key\",\"hint\":null}' ;;\n" +
		"no-allowance) printf '%s\\n' '{\"schemaVersion\":1,\"allowance\":null,\"reason\":\"no_allowance\",\"hint\":null}' ;;\n" +
		"broken) echo 'muse usage: the service did not answer' >&2; exit 1 ;;\n" +
		"*) echo 'muse usage: not logged in: run `muse login` first' >&2; exit 1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(binDir, "muse"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("SERVICE_SECRET", "do-not-leak")
	origEnv := coderEnvFromSettings
	t.Cleanup(func() { coderEnvFromSettings = origEnv })
	coderEnvFromSettings = func(settings agentsettings.Reader) shellenv.CoderEnv {
		env := origEnv(settings)
		env.DefaultDirs = func() []string { return []string{binDir} }
		return env
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: paths})
	call := func(method, path string) coderQuotaPayload {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var payload coderQuotaPayload
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body.String())
		}
		return payload
	}
	setMode := func(mode string) {
		t.Helper()
		if err := os.WriteFile(modePath, []byte(mode), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	payload := call(http.MethodGet, "/stats/coder/quota")
	if len(payload.Available) != 6 || !payload.Available["muse"] || payload.Available["codex"] {
		t.Fatalf("GET = %+v", payload)
	}
	if _, err := os.Stat(seen); !os.IsNotExist(err) {
		t.Fatalf("GET started muse: %v", err)
	}

	// Signed-in refresh stores and returns both allowance windows, under MuseEnv.
	setMode("signedin")
	payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if len(payload.Quotas) != 1 || len(payload.Errors) != 0 || len(payload.Notes) != 0 {
		t.Fatalf("signedin refresh = %+v", payload)
	}
	q := payload.Quotas[0]
	if q.Backend != coderusage.BackendMuse || q.Plan != "Muse Code Everyday Usage" || len(q.Windows) != 2 ||
		q.Windows[0].Kind != "window" || q.Windows[0].WindowMinutes != 300 || *q.Windows[0].UsedPercent != 6 ||
		q.Windows[1].Kind != "weekly" || q.Windows[1].WindowMinutes != 10080 || *q.Windows[1].UsedPercent != 2 {
		t.Fatalf("muse quota = %+v", q)
	}
	seenEnvBytes, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	seenEnv := "\n" + string(seenEnvBytes)
	if !strings.Contains(seenEnv, "\nMUSE_NO_AUTO_UPDATE=1\n") || !strings.Contains(seenEnv, "\nTBH_DISABLE_TELEMETRY=1\n") || strings.Contains(seenEnv, "SERVICE_SECRET") {
		t.Fatalf("muse env = %s", seenEnv)
	}

	// No usage yet, not signed in, and transient errors preserve cached tanks.
	setMode("no-usage")
	payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if payload.Notes["muse"] != coderusage.ErrMuseNoUsageYet.Error() || len(payload.Errors) != 0 || len(payload.Quotas) != 1 {
		t.Fatalf("no-usage refresh = %+v", payload)
	}
	setMode("")
	payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if payload.Notes["muse"] != coderusage.ErrMuseSignIn.Error() || strings.Contains(payload.Notes["muse"], "`") || len(payload.Errors) != 0 || len(payload.Quotas) != 1 {
		t.Fatalf("signed-out refresh = %+v", payload)
	}
	setMode("broken")
	payload = call(http.MethodPost, "/stats/coder/quota/refresh")
	if !strings.Contains(payload.Errors["muse"], "service did not answer") || len(payload.Notes) != 0 || len(payload.Quotas) != 1 {
		t.Fatalf("broken refresh = %+v", payload)
	}

	// api_key and no_allowance clear stale saved tanks from usage.db.
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"api-key", coderusage.ErrMuseAPIKey.Error()},
		{"no-allowance", coderusage.ErrMuseNoAllowance.Error()},
	} {
		setMode("signedin")
		if seeded := call(http.MethodPost, "/stats/coder/quota/refresh"); len(seeded.Quotas) != 1 {
			t.Fatalf("reseed before %s = %+v", tc.mode, seeded)
		}
		setMode(tc.mode)
		payload = call(http.MethodPost, "/stats/coder/quota/refresh")
		if payload.Notes["muse"] != tc.want || len(payload.Errors) != 0 || len(payload.Quotas) != 0 {
			t.Fatalf("%s refresh = %+v", tc.mode, payload)
		}
	}
}
