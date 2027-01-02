---
branch: factory/FT428-read-muse-usage-json-quota-and-strip-raw-backticks-from-quota-notes
round: 1
---
# Implement real Muse Code (`muse usage --json`) quota reader, post-run refresh, and plain-text quota notes

## factory · 2027-01-02 21:00

In `FT412`, `internal/coderusage/muse_read.go` (`ReadMuseQuota`) was left as a no-op stub returning `ErrMuseNoQuota` (`"muse reports its subscription allowance only in a form this version does not read: run \`muse usage\` in a terminal"`) because:
1. No signed-in `muse usage --json` sample was available when `FT412` was built; and
2. `FT412` review round 1 applied `muse acp`'s session-only `-c` CLI flag requirement to `muse usage --json` (which accepts only `[--json]` because it is a one-shot account allowance check with no session, model turn, tools, or TUI).

We have now verified `muse usage --json` live against a signed-in `Muse Code 1.5.5 (1.5.5-R11585.1)` installation (running cleanly in `<1s` with `rc=0` and zero stray child processes under `MuseEnv` — all 8 mandatory lock-down environment variables `MUSE_NO_AUTO_UPDATE=1`, `TBH_DISABLE_FEATURE_CONFIG=1`, `TBH_DISABLE_TELEMETRY=1`, `MUSE_EXPERIMENTAL_*=0`) and verified the complete `schemaVersion: 1` serializer contract from `muse-bin-1.5.5-R11585.1`:

### Verified `muse usage --json` Contract (`Muse Code 1.5.5`)

1. **Subprocess lock-down differentiation**:
   - Long-lived `muse acp` sessions (`internal/codersessions/muse.go`) **must keep** both `MuseEnv` (8 env vars) **and** the 6 `-c` session flags (`-c feature_config.enabled=false`, etc.).
   - One-shot `muse usage --json` (`internal/coderusage/muse_read.go`) is an account-only read (`"Show your subscription allowance (no model turn)"`) that takes no `-c` flags; it must run with `MuseEnv(env)` (all 8 mandatory env vars) and `MuseReadTimeout = 30 * time.Second` in the user's home directory (falling back to `os.TempDir()`), just like `ReadGrokQuota`.

2. **Exact JSON & exit-code outputs (`schemaVersion: 1`)**:
   - **Signed in with usage data (`rc=0`, `allowance != null`)**:
     ```json
     {
       "schemaVersion": 1,
       "allowance": {
         "tier": "Pro",
         "window": {
           "usedPercent": 12,
           "windowDurationMins": 300,
           "resetsAtMs": 1798934400000
         },
         "weekly": {
           "usedPercent": 4,
           "resetsAtMs": 1799452800000
         },
         "asOfMs": 1798920000000,
         "source": "mint"
       },
       "reason": null
     }
     ```
     - `allowance.tier` (optional/nullable string): subscription tier display name -> `Quota.Plan` (trimmed).
     - `allowance.window` (optional/nullable object): current rolling block -> `Window{Kind: "window", WindowMinutes: max(windowDurationMins, 0), UsedPercent: percent(usedPercent), ResetsAt: unixMillisRFC3339(resetsAtMs)}` (note: `muse usage --json` currently serializes `{usedPercent, resetsAtMs}` without `windowDurationMins`, while `SubscriptionUsageWindow` also defines optional `windowDurationMins`; parse `windowDurationMins` when `> 0`, otherwise keep `WindowMinutes: 0` with `Kind: "window"` rather than guessing a duration).
     - `allowance.weekly` (optional/nullable object): rolling 7-day block -> `Window{Kind: "weekly", WindowMinutes: 10080, UsedPercent: percent(usedPercent), ResetsAt: unixMillisRFC3339(resetsAtMs)}`.
     - `usedPercent`: number `>= 0` (provider over-quota values `> 100` are valid in Muse's schema; clamp via `percent(...)` to `0..100`, setting `Window.Status = StatusRejected` when `usedPercent >= 100`, `StatusWarning` when `usedPercent >= 90`, else `StatusAllowed`, and `Quota.Status = worstStatus(q.Windows)`).
     - `allowance.asOfMs`: epoch milliseconds (> 0) -> `Quota.ObservedAt` in UTC `time.RFC3339` (falling back to `now.UTC()` when `<= 0` or absent); `Quota.Source = SourceRead`, `Quota.Backend = BackendMuse`.
   - **Signed in with `allowance: null` (`rc=0`)** — 3 `reason` values:
     - `"server_sent_no_usage"` (live-observed JSON: `{"schemaVersion":1,"allowance":null,"reason":"server_sent_no_usage","hint":"the server sent no usage data for this subscription; this can happen before your first use in a new window"}`): return quota note `ErrMuseNoUsageYet = errors.New("no usage recorded in the current window yet")` (`IsQuotaNote` = `true`, `ShouldClearSavedQuota` = `false` so any non-expired window stays or expired ones show normally).
     - `"api_key"`: return quota note `ErrMuseAPIKey = errors.New("muse is signed in with an API key (no subscription allowance)")` (`IsQuotaNote` = `true`, `ShouldClearSavedQuota` = `true`).
     - `"no_allowance"`: return quota note `ErrMuseNoAllowance = errors.New("muse account has no subscription allowance")` (`IsQuotaNote` = `true`, `ShouldClearSavedQuota` = `true`).
     - Unknown future `schemaVersion` (> 1) or unknown `allowance == null` reason without windows: return a clean error / `ErrMuseNoAllowance` (if `hint` is non-empty on an unknown reason, include it cleanly without raw markdown backticks).
   - **Not signed in (`rc != 0`, stderr/stdout matches `IsMuseSignInError`, e.g. `muse usage: not logged in: run \`muse login\` first`)**:
     - Return quota note `ErrMuseSignIn = errors.New("muse is not signed in: run muse login in a terminal, then try again")` (`IsQuotaNote` = `true`).

### Required Changes

1. **`internal/coderusage/muse_read.go` & `internal/coderusage/grok_read.go` & `internal/coderusage/agy.go`**:
   - Implement `ParseMuseUsage(data []byte, now time.Time) (Quota, error)` and `ReadMuseQuota(ctx context.Context, command string, env []string) (Quota, error)` running `exec.CommandContext(ctx, command, "usage", "--json")` with `cmd.Env = MuseEnv(env)` and `MuseReadTimeout = 30 * time.Second`.
   - Register `ErrMuseSignIn`, `ErrMuseNoUsageYet`, `ErrMuseAPIKey`, and `ErrMuseNoAllowance` in `IsQuotaNote` (and `ErrMuseAPIKey`, `ErrMuseNoAllowance` in `ShouldClearSavedQuota`); remove the obsolete `ErrMuseNoQuota` stub message.
   - Strip raw Markdown backticks (`` `...` ``) from user-facing quota note strings in `internal/coderusage/` (`ErrGrokSignIn` -> `"grok is not signed in: run grok login in a terminal, then try again"`, `ErrAgySignIn` -> `"agy is not signed in: run agy once in a terminal and sign in with a Google account, then try again"`, matching `ErrCopilotSignIn`), because `web/console-nsh/pages/coders/CodersPage.tsx` renders `coder().note` and `coder().error` inside plain `<Text>` where backticks appear as literal `` ` `` characters.

2. **Post-run Muse quota refresh (matching `agy` and `copilot`)**:
   - After a completed `muse` turn (when `quota == nil && !run.NotSignedIn` and the turn was not canceled/timed out/busy), read and save Muse's quota via `ReadMuseQuota` so the first turn in a new window immediately populates `QuotaTank` on the Coding Agents page:
     - `agent/engine_tools.go`, `agent/engine.go`, `agent/coder_tool.go` (`ReadMuseQuota` dep wired alongside `ReadAgyQuota` and `ReadCopilotQuota`).
     - `integration/coder_passthrough.go`, `cmd/mistermorph/consolecmd/coder_topic.go`, and `internal/channelruntime/awareness/coder_job.go`.

3. **Docs & Tests**:
   - Update comments and docs (`internal/coderusage/usage.go`, `internal/daemonruntime/server_routes_coder_quota.go`, `docs/tools.md`, `assets/config/config.example.yaml`, `web/console-nsh/components/observe/coder-quota.ts`) to reflect that `muse usage --json` is read under `MuseEnv` (while `muse acp` sessions still require both `MuseEnv` and the 6 `-c` flags).
   - Add thorough unit tests in `internal/coderusage/muse_read_test.go`, `internal/daemonruntime/server_coder_quota_test.go`, and `agent/coder_usage_test.go` covering:
     - `ParseMuseUsage` with `allowance` (`tier`, `window` with and without `windowDurationMins`, `weekly`, over-100 `usedPercent`, `asOfMs`), `server_sent_no_usage`, `api_key`, `no_allowance`, invalid JSON, and unsupported `schemaVersion`.
     - `ReadMuseQuota` fake-process tests verifying argv is `["usage", "--json"]`, all 8 `MuseEnv` vars are injected (overriding conflicting caller env), `not logged in` stderr -> `ErrMuseSignIn`, timeout handling, and quota route `POST /stats/coder/quota/refresh` storing & returning `muse` windows or clearing saved quota on `api_key` / `no_allowance`.
     - Update any existing tests matching `ErrGrokSignIn` / `ErrAgySignIn` backticks or the old `TestReadMuseQuotaStartsNoProcess`.

### Acceptance

- `ReadMuseQuota` executes `muse usage --json` with all 8 mandatory `MuseEnv` lock-down variables, parses `allowance` (`window` + `weekly` + `tier` + `asOfMs`) into `Quota` tanks, and maps `server_sent_no_usage`, `api_key`, `no_allowance`, and `not logged in` to clean backtick-free quota notes.
- Completed `muse` coder runs refresh and persist Muse quota just like `agy` and `copilot`.
- No quota note in `internal/coderusage` contains raw Markdown backticks.
- `factory.toml` `test` (`gofmt`, `go vet ./...`, `go test ./...`), `nsh check`, and `web/console-nsh/scripts/test.sh` pass.

## factory · 2027-01-02 21:03

Live `muse usage --json` and `muse usage` output captured right after an authenticated Muse Code turn on `Muse Code 1.5.5 (1.5.5-R11585.1)`:

```json
{"schemaVersion":1,"allowance":{"tier":"Muse Code Everyday Usage","window":{"usedPercent":6,"resetsAtMs":1798909186000},"weekly":{"usedPercent":2,"resetsAtMs":1799020800000},"asOfMs":1798891308161,"source":"mint"},"reason":null,"hint":null}
```

Plain `muse usage` at the same instant:

```text
Tier: Muse Code Everyday Usage
Window: 6% used, resets in 4h 57m
Weekly: 2% used, resets in 1d 11h
```

Add two concrete refinements from this live fixture (and include this exact JSON payload in `internal/coderusage/muse_read_test.go`):

1. **`allowance.window` 5-hour (`300` min) duration**:
   - Notice `resetsAtMs - asOfMs = 17,877,839 ms` (`4h 57m 57s`), confirming Muse's ADR 32563 D2 docstring (`"The current usage window (the provider's 5-hour-class block)"`).
   - When `allowance.window.windowDurationMins > 0`, use `windowDurationMins`; when `windowDurationMins` is omitted (`0`) and `resetsAtMs` is within a 5-hour window of `asOfMs` (`0 < resetsAtMs - asOfMs <= 305 * 60_000`, or when `asOfMs <= 0` within `305` minutes of `now`), set `WindowMinutes: 300` (falling back to `0` only if a future tier ever reports a reset horizon longer than 5 hours without `windowDurationMins`). That way `WindowLabel` / `CodersPage` labels Muse's two tanks `5h` and `7d` (matching Codex and Claude Code) and enables `runsOutAt` pace projections.

2. **`web/console-nsh/pages/coders/CodersPage.tsx` header layout with long tier names (`"Muse Code Everyday Usage"`)**:
   - Currently `CodersPage.tsx:221-230` renders `{coder().title}` (`flex-1 min-w-0 line-clamp-1`) next to `planName(coder().quota?.plan)` with `shrink-0`. With a 24-character tier string like `"Muse Code Everyday Usage"`, `shrink-0` on the plan label crushes `"Muse Code"` on narrow/phone cards (`~260pt` wide) and repeats `"Muse Code"`.
   - Keep `Quota.Plan = "Muse Code Everyday Usage"` verbatim in Go, and in `CodersPage.tsx` (`planName(plan, coderTitle)` + header `<Text>`):
     - Strip a redundant case-insensitive leading `"<coderTitle> "` prefix when displaying the plan badge on the card (`"Muse Code Everyday Usage"` -> `"Everyday Usage"`, while `"Pro"` stays `"Pro"`).
     - Replace `shrink-0` on the non-reading plan badge `<Text>` with bounded truncation (`max-w-[50%] shrink line-clamp-1` while keeping `{coder().title}` `shrink-0` or minimum readable width) so a long plan name truncates itself rather than crushing the coder's title, and add a test case in `web/console-nsh/tests/stats-coder-quota.test.tsx`.

## factory · plan · 2027-01-03 00:30

Behaviour:
1. Successful read: `ReadMuseQuota` runs `muse usage --json` (argv exactly ["usage","--json"], no -c flags) with MuseEnv (8 vars overriding caller env), 30s timeout, in user home (fallback os.TempDir()). On rc=0 with allowance != null, ParseMuseUsage builds Quota{Backend:muse, Source:read, Plan:trimmed tier verbatim, ObservedAt: asOfMs>0 as UTC RFC3339 else now UTC, Windows: window (Kind "window") then weekly (Kind "weekly", 10080 min)}. WindowMinutes: windowDurationMins>0 use it; else if 0<resetsAtMs-asOfMs<=305*60_000 (or asOfMs<=0 and reset within 305 min of now) use 300; else 0 (never guess longer). UsedPercent via percent() clamp 0..100; window Status rejected>=100, warning>=90 else allowed; Quota.Status=worstStatus(windows). ResetsAt from resetsAtMs via unix millis.
2. allowance==null rc=0: reason server_sent_no_usage -> ErrMuseNoUsageYet ("no usage recorded in the current window yet", IsQuotaNote, not clear saved); api_key -> ErrMuseAPIKey ("muse is signed in with an API key (no subscription allowance)", IsQuotaNote+ShouldClear); no_allowance -> ErrMuseNoAllowance ("muse account has no subscription allowance", IsQuotaNote+ShouldClear). Unknown reason / schemaVersion>1 without windows: clean error or ErrMuseNoAllowance; if hint non-empty on unknown reason include it cleanly without raw backticks (strip ` chars).
3. Not signed in (rc!=0 or output matches IsMuseSignInError): ErrMuseSignIn ("muse is not signed in: run muse login in a terminal, then try again", IsQuotaNote).
4. Invalid JSON / no output / timeout / non-zero without sign-in: plain error (not quota note), timeout message naming MuseReadTimeout.
5. Backtick strip: no user-facing quota note string in internal/coderusage contains raw backtick. ErrGrokSignIn -> "grok is not signed in: run grok login in a terminal, then try again"; ErrAgySignIn -> "agy is not signed in: run agy once in a terminal and sign in with a Google account, then try again".
6. Post-run refresh: after completed muse turn (quota==nil && !run.NotSignedIn, not canceled/timed out/busy — mirror existing agy/copilot guards exactly), read+save Muse quota in agent/coder_tool.go (+engine wiring ReadMuseQuota dep), integration/coder_passthrough.go, cmd/mistermorph/consolecmd/coder_topic.go, internal/channelruntime/awareness/coder_job.go.
7. CodersPage header: keep Go Plan verbatim; TS planName(plan,coderTitle) strips redundant case-insensitive leading "<coderTitle> " prefix ("Muse Code Everyday Usage" -> "Everyday Usage", "Pro" stays); plan badge Text bounded max-w-[50%] shrink line-clamp-1 (not shrink-0), title keeps shrink-0/min width.

Design:
- cipherusage owns parsing + errors: ParseMuseUsage pure (mirrors ParseGrokUsage/ParseCopilotQuota), MuseReadTimeout=30s const, errors registered in IsQuotaNote in grok_read.go and ShouldClearSavedQuota (currently only Claude; add api_key/no_allowance). Remove ErrMuseNoQuota stub (update all refs incl grok_read IsQuotaNote, daemonruntime test, muse_read_test).
- ReadMuseQuota mirrors readGrokUsageJSON: limited stdout/stderr writers, WaitDelay 1s, home Dir, sign-in check on stderr+stdout detail on any rc, parse stdout on rc=0.
- Post-run: add ReadMuseQuota dep field alongside ReadAgyQuota/ReadCopilotQuota in engine_tools, wire in engine.go (readMuseQuota helper in coder_tool.go mirroring readAgyQuota), call in same guarded branch; direct callers use coderusage.ReadMuseQuota directly as they do agy/copilot.
- Invariants: muse acp sessions unchanged (MuseEnv+6 -c flags in codersessions untouched); usage read gets MuseEnv only; notes never contain backticks (CodersPage renders plain Text).

Scope: internal/coderusage (muse_read.go, grok_read.go IsQuotaNote/ShouldClear+ErrGrokSignIn, agy.go ErrAgySignIn), agent/, integration/, cmd/.../coder_topic.go, internal/channelruntime/awareness/coder_job.go, internal/daemonruntime comments, docs/tools.md, assets/config/config.example.yaml if it mentions muse quota, web/console-nsh CodersPage.tsx + coder-quota.ts comments if stale, tests. Out: codersessions muse acp flags, never paths.

Decisions: unknown schemaVersion>1 with allowance present -> treat as unsupported clean error (do not guess fields); unknown null-reason -> ErrMuseNoAllowance (authoritative no metered allowance) with hint appended backtick-stripped if present. Window 300 inference exactly as item refinement 1. Errors.Is identity preserved for new sentinel vars.

Checking: muse_read_test.go (live fixture exact JSON from item second section; allowance with/without windowDurationMins, over-100, asOfMs fallback; three null reasons; invalid JSON; unsupported schema; fake-process argv/env/timeout/sign-in; no backtick in any note), daemonruntime quota refresh storing/returning + clearing on api_key/no_allowance, agent coder_usage_test post-run muse refresh, stats-coder-quota.test.tsx planName case. Run factory test, nsh check in web/console-nsh, web/console-nsh/scripts/test.sh only (per factory.toml rule). Scripted tests throwaway HOME absolute path.

## factory · 2027-01-03 01:29

Built on `factory/FT428-read-muse-usage-json-quota-and-strip-raw-backticks-from-quota-notes` (head 3be2bc600), 3 commits: Muse usage reader + backtick-free notes, CodersPage plan badge, and an isolated stale chat-test fixture fix (stubs for /ctx compact and GET /commands left by 71627d9d9 on master; 3 lines, separate commit).

Decisions: unknown schemaVersion != 1 is a plain unsupported error; unknown null-allowance reason maps to ErrMuseNoAllowance with backtick-stripped hint appended via %w. Window inference: explicit windowDurationMins wins, else 300 when reset is within 305 min of asOfMs/now, else 0.

Installs: none.

Tests: factory test (gofmt clean, go vet, go test ./...) PASS on re-run after verify (exit 0; one transient pluginchannel TempDir race on first cold run, passed on re-run). nsh check PASS. web/console-nsh/scripts/test.sh PASS (278 files, 0 failed) per coder run.

Not checked: live end-to-end against a real signed-in muse binary on this host — verified against the captured live schemaVersion:1 fixture and hermetic fake-CLI subprocesses. Console UI was not visually looked at.

## factory · review · 2027-01-03 01:35
head: 3be2bc600f1bc704a7d9a42a1bc51b2916797bbe
verdict: pass
notes:
- [P2] internal/coderusage/muse_read.go:265: A nonzero exit with valid JSON containing `api_key` or `no_allowance` can clear saved quota. Nonzero exits without sign-in evidence must remain ordinary errors.
- [P3] internal/coderusage/muse_read.go:137: A positive weekly `windowDurationMins` overrides the required fixed 10080 minutes.
- [P3] internal/coderusage/muse_read.go:195: Rounding makes 89.96% trigger warning and 99.96% trigger rejection. Status thresholds should use raw percentages.
- [P3] agent/coder_tool.go:282: Command resolution alone permits refresh after early session failures without a reported turn. The other three entry points require `turnRan`.
