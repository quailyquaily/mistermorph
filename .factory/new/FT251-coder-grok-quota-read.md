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
