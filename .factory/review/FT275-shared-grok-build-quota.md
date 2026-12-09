---
source: pr #97
branch: factory/FT275-shared-grok-build-quota
round: 1
---
# Shared Grok Build quota, shown without waiting for other coders

## lyric · 2026-12-09 22:03
Copied from GitHub PR #97 (`Show shared Grok Build quota without waiting for other coders`, by
linhui0813-byte). Put straight into review: the branch is the PR's head as it stands (`2ad770d5`),
with no build of ours on top. Review it against what the PR says it does.

What the PR says it does:

- Opt-in sharing of one Grok Build quota reading between Console runtimes the operator has
  confirmed draw from the same subscription. Runtimes with the same
  `tools.coder.grok_quota_share.pool` alias share; exactly one sets
  `tools.coder.grok_quota_share.source: true` and supplies the reading. Without a pool, readings
  stay separate, as today.
- The Grok card shows the last verified shared reading with a "Last checked" time while a fresh
  check runs, and updates when its own check finishes, without waiting on Codex, Claude Code or
  Antigravity.
- Overlapping reads are coalesced, participating runtimes are rechecked before sharing, and the
  preview is kept in memory only: it expires after 30 minutes or at a known reset, whichever comes
  first, and is cleared when a source read fails.

It changes 15 files (+1122 −68): `cmd/mistermorph/consolecmd/coder_quota_share.go` and `serve.go`,
`internal/daemonruntime` quota routes, `internal/coderusage/quota_payload.go`,
`internal/configdefaults`, the Console's Coding agents page and `lib/i18n`, `docs/console.md`,
`assets/config/config.example.yaml` and `go.mod`.

Check in particular:

- Why `go.mod` changes, and that it does not move uniai or another dependency backwards: master
  takes uniai v0.1.84 in work that is not pushed yet.
- The Console change against the Coding agents page as it is on master, in all seven languages.
- That a runtime outside the pool can never be shown another runtime's reading.
