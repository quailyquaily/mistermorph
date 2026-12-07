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
