---
branch: factory/FT244-grok-build-quota
round: 1
---

# Coding agents: Grok Build's plan usage, as Codex's, Claude Code's and the Antigravity CLI's

## lyric · 2026-12-02 16:24
(Written by Claude Code from my words in a session.)

Show Grok Build's usage limit on the Coding agents page and in `GET /stats/coder/quota`, the way Codex, Claude Code and the Antigravity CLI's quotas are read, stored and shown.

What there is today (checked on this machine with grok 1.0.98):

- Grok Build is the fourth coder (`coder=grok`, `grok agent stdio`). Its runs' tokens already reach `usage.db` (host `grok-build`), but it has no quota: `coderusage.Backends` leaves it out, `readCoderQuota` answers "grok reports no quota", and `TestCoderQuotaRoutesLeaveGrokAlone` checks that a refresh never starts `grok`. `docs/feat/feat_20261126_coder_grok_build_acp.md` (seen on 1.0.92) says no command reported a quota outside the interactive screen, and that a later release documenting one would be a separate change. This is that change.
- 1.0.98 has one: `grok usage [--json]` with no session ID "prints your plan's usage limit" (`grok usage --help`; the CLI's own docs, `~/.grok/docs/user-guide/17-sessions.md#the-grok-usage-subcommand`). It reads it from Grok's background service, on what the docs call the daemon route. On the shell route it prints `Error: \`grok usage\` can't show your plan's usage here yet. Run /usage inside grok instead.` and exits 1 without reading the account (what this machine got). Not signed in, on the daemon route: an error on stderr, exit 1. A team that meters its own turns: `Usage limits are managed by your team.`, exit 0. A background service too old to report usage: an error, exit 1.

Do it in two steps.

1. A spike first, its findings in the feat doc: what puts `grok usage` on the daemon route for a runtime that starts it headless (a config key such as `features.shared_daemon` or `cli.use_leader`, `--leader`, a leader already running; the docs' config reference, `26-config-reference.md`); whether reading it starts a background service or a model call, and what is left running afterwards; the `--json` shape (windows, used and left, resets, per-model limits, credits); and how long it takes. Nothing here may change the user's grok settings or leave a service running that was not running before.
2. Then build it like the others: a `ReadGrokQuota` in `internal/coderusage` that runs `grok usage --json` with the coder's environment and a timeout, maps the plan's limits to `Quota` windows, and never reads grok's credentials or calls xAI's API itself (that package's rule); grok back in `coderusage.Backends` and a case in `readCoderQuota`; the last quota kept in `usage.db` as the others' are; the Coding agents page with a Grok Build panel and its tanks, as the other three have. The shell route, a missing sign-in, a team-managed plan and an old background service each show as what they are (a note, not a quota and not a red error that repeats on every refresh). `TestCoderQuotaRoutesLeaveGrokAlone` becomes the test of all that, with a stand-in `grok` replaying the spike's outputs.

If the spike finds no way to read it headless without side effects, stop after step 1: say so in the feat doc and in the item, and change nothing else.

## factory · 2026-12-02 16:38
Moved to `backlog/`: the item cannot be built here. Step 1 is a spike against an installed, signed-in `grok`, and its findings overrule the plan; step 2 must not be built from the documents alone. This machine has no `grok`: not on PATH, no `~/.grok`, no `~/.local/bin/grok`, no `XAI_API_KEY`, and no other copy on disk. The factory cannot sign in to the owner's xAI account, so it cannot produce the spike. The item itself says to leave it for the owner when no signed-in `grok` is available; unblock it by installing `grok` and signing in on this machine, then moving the item back to `new/`.

## factory · 2026-12-02 20:49
Moved to backlog/ on the owner's word ("mv FT244 back to backlog, and implement here"): it is built by hand in a session on the owner's machine, which has a signed-in `grok`, not by the factory.

## factory · 2026-12-02 20:50
Step 1 done by hand on the owner's machine (signed-in grok 1.0.98, the latest stable); it ends the item for now, as the item says.

- `grok usage --json` answers from the shell route every time (about 50 ms): "can't show your plan's usage here yet". With a leader running (`grok agent leader --relay-on-demand --no-auto-update`) the answer is the same, so a running background service does not select the daemon route; nothing in grok's config or remote experiments names it, and its docs say what each route does but not what selects one. It reads as a rollout this stable build does not have.
- No side effects stayed: the leader was stopped, no process or `leader.sock` is left, no grok setting changed.
- Findings in `docs/feat/feat_20261126_coder_grok_build_acp.md` ("Quota on grok 1.0.98"). Nothing else changed: Grok Build has no quota yet.
- Move it back to new/ when `grok usage --json` answers with a limit on a stable build, or a documented switch selects the daemon route.

## factory · 2026-12-02 21:11
Moved to ready/ on the owner's word ("move to ready/"), without a review. The branch holds the spike's one change, its findings in `docs/feat/feat_20261126_coder_grok_build_acp.md` (15cc6e5b, on origin/master). Step 2 is not built: Grok Build still has no quota; a later item builds it once `grok usage --json` answers with a limit on a stable build.

## factory · 2026-12-02 21:52
Shipped in v0.3.162: merged into master as 5c2c5a1e.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check; the Console suite, its 10 Chrome files included, fails only `todo-calendar.test.tsx`, as master did before this ship.
- Shipped on the owner's word: the spike's findings only (the Grok Build feat doc); Grok Build's quota itself is still to build.
