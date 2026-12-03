---
branch: factory/FT251-coder-grok-quota-read
round: 1
---
# Coding agents: read Grok Build's plan usage via `grok usage --json`

## lyric · 2026-12-03 20:15

Add Grok Build's plan usage to the Coding agents page and to `GET /stats/coder/quota`, the way Codex, Claude Code and the Antigravity CLI already are. This is step 2 of FT244 (`docs/feat/feat_20261126_coder_grok_build_acp.md`), which was left unbuilt because its spike found no readable quota on grok 1.0.98.

The premise changed. On this machine grok is 2.0.7 (`grok 2.0.7 (11c359439e88, public 1.0.98) [unified]`, at `/home/morph/.local/bin/grok`, signed in under `~/.grok`) and, measured 2026-12-03:

- `grok usage --json` returns, exit 0:

  ```json
  {"status":"ok","plan":"Free","period":null,"usedPercent":0.0,"resetsAt":"2026-12-28T00:55:02Z","payAsYouGo":{"mode":"disabled"},"partialFailure":null}
  ```

- `grok usage` (no flag) prints `Plan: Free` / `Usage: 0%` / `Next reset: December 28, 09:55`.
- `grok usage --help` documents `--json` as "Print the plan's usage limit as JSON" and the optional `[SESSION_ID]` as defaulting to "your plan's usage limit (needs Grok's background service)".
- `grok leader list` prints `No background service processes found.`: no long-running leader is needed; each call raises a short-lived agent-host daemon, which leaves a `~/.grok/agent-host/daemon-logs/daemon-*.log` behind.
- Without a signed-in account (`GROK_HOME` pointed at an empty dir) it exits 1 with a sign-in error, so a missing login shows as an error, not a quota.

Do it like the other backends, with FT244's constraints kept: a `ReadGrokQuota` in `internal/coderusage` that runs `grok usage --json` with the coder's environment and a timeout, maps the plan's limits to `Quota` windows, and never reads grok's credentials or calls xAI's API itself; grok back in `coderusage.Backends` and a case in `readCoderQuota`; the last quota kept in `usage.db`; the Coding agents page with a Grok Build panel. The shell route, a missing sign-in and a team-managed plan each show as what they are (a note, not a quota, not a red error repeating on every refresh). `TestCoderQuotaRoutesLeaveGrokAlone` becomes the test of all that, with a stand-in `grok` replaying these outputs.

If the field semantics cannot be pinned down well enough to map to `Quota` without inventing values, stop and say so in the item and the feat doc, and change nothing else.

## factory · 2026-12-03 20:18

Read-only recon for the build (owner's session, 2026-12-03, origin/master `11ff9454`). Grok Build is still excluded from quota in four places:

- `internal/coderusage/usage.go:48` — `var Backends = []string{BackendCodex, BackendClaude, BackendAgy}`; no grok.
- `internal/daemonruntime/server_routes_coder_quota.go:43` — the switch has no grok case and falls through to `fmt.Errorf("%s reports no quota", backend)`.
- `internal/coderusage/grok_test.go:21-22` — asserts `Backends` does not contain `BackendGrok` ("Grok Build has no quota to read").
- `internal/daemonruntime/server_coder_quota_test.go:284` — `TestCoderQuotaRoutesLeaveGrokAlone` checks grok is not listed and `readCoderQuota` fails with "reports no quota".

An independent Claude Code pass judged it buildable and named the minimal touch points: `usage.go` `Backends` (+ `BackendGrok`); a new `internal/coderusage/grok_read.go` modelled on `ReadAgyQuota` (`internal/coderusage/agy.go:195`) that runs `grok usage --json`, maps `plan→Quota.Plan`, `usedPercent→Windows[0].UsedPercent`, `resetsAt→Windows[0].ResetsAt`, treats `period=weekly→WindowMinutes=10080` and leaves other `period` values `WindowMinutes` unset rather than guessing, and stores nothing when `status != "ok"`; a `case BackendGrok` in `server_routes_coder_quota.go`; the two tests above inverted/rewritten; and the Console `web/console-nsh` `coders` list (`coder-quota.ts` `CODERS`, `pages/coders/CodersPage.tsx` `LOGOS`).

Open items the build must handle rather than assume: `Quota` has no `payAsYouGo` field, so map only plan/usedPercent/resetsAt and drop the rest; `usedPercent` units and the `period` values a paid plan returns are unverified on this machine (only a Free, 0% sample was seen); the per-call daemon leaves a `~/.grok/agent-host/daemon-logs/daemon-*.log` behind, so this belongs on the existing manual refresh (`POST /stats/coder/quota/refresh`), not a high-frequency poll; and running it needs the same `GROK_HOME` the grok coder uses.

Nothing here changes any code. Feasible via `grok usage --json`; the reachable fallbacks (ACP `x.ai/limit` / `x.ai/turnUsage` strings, reading `~/.grok`) are undocumented or absent and are not to be used.

## factory · plan · 2026-12-03 20:25

**Behaviour.** `grok usage --json` is read on a quota refresh (not after a grok run), so it raises its short-lived host daemon only when the owner asks. `status: "ok"` maps to a `Quota`: `plan` → `Plan`; `usedPercent` (already 0–100) → the single window's used share; `resetsAt` → its reset; `period` names the window (`weekly` → 10080 minutes; an unknown or null period keeps its name with no length rather than a guessed one). The quota routes list grok again (`available["grok"]`), refresh it, and keep it in `usage.db`. A missing sign-in, a shell grok that cannot print usage, and a team-managed plan surface as a note, not a fabricated quota and not a red error repeated on every refresh; any other failure is an error that stores nothing, so the last quota stays. The Coding agents page gains a Grok Build panel.

**Scope.** New `internal/coderusage/grok_read.go` (`ReadGrokQuota`, the JSON envelope, a read timeout, the sign-in/team notes) modelled on `agy.go`; `BackendGrok` back in `Backends` and the package comment updated in `usage.go`; a `BackendGrok` case and a `notes` map in `server_routes_coder_quota.go`; tests rewritten/added in `internal/coderusage` and `internal/daemonruntime` with a stand-in `grok`; the Console `CODERS`, `LOGOS` and its quota test; the feat doc and the "grok reports no quota" comments updated. Out of scope: grok's credentials, xAI's API, the ACP `x.ai/*` strings, and the other coders.

**Decisions.** Command `grok usage --json`, no session id, no leader. `payAsYouGo` and `partialFailure` are dropped (`Quota` has no field). A non-ok status or bad JSON is an error that stores nothing. The owner ruled out a red error repeating on every refresh, so the missing sign-in and the team-managed plan are notes.

**Checking.** `test` (`gofmt`, `go vet`, `go test ./...`); `nsh check` and `web/console-nsh/scripts/test.sh` for the Console change; new unit tests over the sample output and the routes test.

## factory · 2026-12-03 20:40

Built on `factory/FT251-coder-grok-quota-read` at `daad10e8` (two commits: `57d68de4` Go + docs, `daad10e8` Console). `ReadGrokQuota` runs `grok usage --json` with the coder's environment and a 30 s timeout, reads nothing else of grok; `BackendGrok` is in `Backends`, and `readCoderQuota` has its case. The routes gained a `notes` map beside `errors`: a missing sign-in, a shell grok that cannot print usage, and a team-managed plan go there and store nothing.

Decisions: `plan`/`usedPercent`/`resetsAt` map to the window; `period: "weekly"` → 10080 minutes, another period keeps its name with no length, and a null period (Free) gives the kind `usage` with no length; the plan's requested sentinel error was replaced by a note, because a sentinel would show as the red error on every refresh the owner ruled out.

Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed. `nsh check` passed. `web/console-nsh/scripts/test.sh`: 223 files, `tests/todo-calendar.test.tsx` failed — a file this change does not touch, recorded as failing on untouched HEAD before (host time zone). One real `grok usage --json` was run against the installed grok 2.0.7 in `TestInstalledGrokUsage` and parsed correctly.

Installs: none. Not checked: a paid plan, a non-null `period`, a plan near or at its limit; the real shell route and a team-managed plan (the stand-in replays grok's own documented wording); macOS and Windows; the panel in a real browser. Written outside `dir`: nothing named after the item (`~/.grok/agent-host/daemon-logs/daemon-*.log` from real grok calls, per the item).

## factory · review · 2026-12-03 20:50
head: daad10e8e9cf05b7f6f3b8e664fc37e97cba7e14
verdict: pass
notes:
- [P3] `internal/coderusage/grok_read.go`: a third grok account state the binary names (`noBillingData`) is not handled as a note: as JSON it would show as the red error `grok usage: status "noBillingData"` on every refresh, and as a bare sentence it would show as a JSON parse error. The state was not producible on this machine and the item's guide does not describe it; worth a follow-up if such an account appears.

## factory · 2026-12-04 07:12
Merged into `master` at `ac7b6716` (scheduled ship, tests passed). Now in `done/`.
Tagged: `v0.3.167`
Closed: no linked issue or PR.
