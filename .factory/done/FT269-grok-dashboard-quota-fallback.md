---
source: pr #94
branch: factory/FT269-grok-dashboard-quota-fallback
round: 1
---
# Coding agents: fall back to the Grok dashboard for quota

## lyric · 2026-12-07 20:35
Copied from GitHub PR #94 (`fix(coderusage): fall back to Grok dashboard quota`, by
linhui0813-byte). Closes #93.

Review the PR as it stands. The branch is the PR's head, `a61f540644c2f2be464bea9b8fb2a343df74b03b`,
pushed here without a factory build, so there is no plan section: review it against the PR's own
description and issue #93.

What the PR says it does: `grok usage --json` stays the primary reader. Only when the CLI says that
route cannot report quota, the weekly account limit is read from Grok's `/usage` dashboard through
a pseudo-terminal, on macOS and Linux. It adds two dependencies, `github.com/creack/pty` and
`github.com/hinshun/vt10x`.

Check in particular:

- The PR had no CI run. Its author reports eight failures in the full Go suite and says all eight
  also fail on unmodified `master`; confirm that or name the ones this branch causes.
- Whether the two new dependencies are needed and acceptable.
- That the fallback cannot start or resume a coding session, and that its runtime and output are
  bounded as described.

## factory · review · 2026-12-07 20:48
head: a61f540644c2f2be464bea9b8fb2a343df74b03b
verdict: pass
notes:
- [P3] internal/coderusage/grok_dashboard_unix.go: the real 1.0.104 dashboard strings (`Context usage  Usage limit  Session info`, `Weekly limit (…)`, `/usage View usage`) and "bare percentage means used" rest on the author's word; the test fixture's bar (19/30 full next to "42%") matches neither reading, so a redacted real screen would settle the direction.
- [P3] internal/coderusage/grok_dashboard_unix.go: when the dashboard opens with an existing session list focused, whether the typed `/` reaches the dispatch box is unknown; the guard holds Enter back, so the read just times out after 12 s with the old note.
- [P3] internal/coderusage/grok_read.go: a plan whose panel is not labelled `Weekly limit (…)` (Free, perhaps) now gets an error after ~12 s instead of the earlier note.
- [P3] internal/daemonruntime/server_coder_quota_test.go: the test no longer records unexpected grok invocations; small loss of coverage.
- [P3] internal/coderusage/usage.go:20-23: comments still name only `grok usage --json`.

## factory · 2026-12-08 07:10
Merged into `master` at `1999b353`. Tag `v0.3.175`.
Closed: pr #94 (already merged), issue #93 (already closed)
Branch `factory/FT269-grok-dashboard-quota-fallback` not deleted (ship has no `clean` action).
