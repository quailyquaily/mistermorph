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

## factory · review · 2026-12-09 22:31
head: 2ad770d53703c794ca4f1de789d764dd940778d8
verdict: pass
notes:
- [P3] cmd/mistermorph/consolecmd/coder_quota_share_test.go:117: add regression coverage for preview TTL, reset and source failure, and for rechecking pool membership after a read.
- [P3] web/console-nsh/tests/stats-coder-quota.test.tsx:600: cover removing the preview when the fresh Grok read fails or returns an unshared result.
- [P3] internal/daemonruntime/server_routes_coder_quota.go:149: opted-in runtimes without a usable source fall back to their own card but lose their saved Grok reading there. Document the behavior or preserve the runtime's own saved reading for fallback.
- [P3] web/vitepress/docs/guide/config-reference.md:124: list the new pool and source settings in the config reference.

Validation: gofmt, go vet and the full Go suite passed on rerun (umask 022, four-minute per-package timeout). The initial Go failure was an unrelated skill-install permissions test under umask 077. Console nsh check passed; the Console suite passed all 247 files after its built-in retries. The seven Console translations are present. go.mod only promotes x/sync to a direct dependency without changing its version. No installs. Real runtimes and provider credentials were not used; cross-pool isolation was reviewed statically.

## factory · 2026-12-10 08:32
Merged into `master` at `2a3eadaad9c16f2be079c2faf6253640d55c044f`; released in `v0.3.179`. Linked PR #97: already merged. Factory branch retained.
