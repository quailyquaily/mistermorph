---
source: pr #96
branch: factory/FT274-grok-quota-runtime-proxy
round: 1
---
# Grok quota reads inherit the runtime's proxy

## lyric · 2026-12-09 22:03
Copied from GitHub PR #96 (`fix(coderusage): inherit runtime proxy for Grok quota reads`, by
linhui0813-byte). Put straight into review: the branch is the PR's head as it stands (`111fc548`),
with no build of ours on top. Review it against what the PR says it does.

What the PR says it does: a follow-up to #94 and #95 (issue #93). The Grok quota child still starts
in the filtered coder environment, so it cannot reach the provider when the runtime needs a proxy.
The change uses the runtime's proxy environment for Grok's JSON and `/usage` reads when the coder
environment has no explicit proxy. It keeps bypass settings, loopback included, and does not expose
authenticated-proxy diagnostics. It does not change the environment of coding sessions, shell
commands or other quota readers, and adds no settings or flags. Files: `internal/coderusage/`
`grok_proxy.go`, `grok_read.go` and their tests.

Check in particular:

- That only the Grok quota reads get the proxy, and nothing else's environment changes.
- That a proxy URL with credentials never reaches a log, an error or the Console.

## factory · review · 2026-12-09 22:41
head: 111fc5482e3eecb0a9f3ca46783e0d6af448c521
verdict: pass
notes:
- [P2] internal/coderusage/grok_proxy.go:25: if the coder supplies its own proxy but no bypass list, the quota reader still inherits the runtime bypass list. A runtime-wide bypass can therefore take the read off the explicitly configured coder proxy. Inherit the runtime bypass only when inheriting the runtime proxy, and keep the coder's own bypass and loopback handling separate.
- Claude Code reviewed the four changed Go files. The factory checks (gofmt, go vet ./..., and go test ./...) all passed. No Console source changed. No installs. Live Grok routing and Windows behavior were not verified.

## factory · 2026-12-09 22:56
Renumbered from FT274 to FT277: FT274 was already taken by `FT274-codex-env-key-and-removed-api-base`
(in `done/`) when this item was added, so two items shared the number. Nothing else changes. The
branch keeps its name, `factory/FT274-grok-quota-runtime-proxy`, as the header says; the review
above stands for the same head.

## factory · 2026-12-10 08:32
Held out of `v0.3.179` and returned for review. The prior review identified a routing defect still present at `111fc548`: an explicit coder proxy without a coder bypass list can inherit the runtime bypass list. Keep the proxy and bypass settings from the same source, retain loopback handling, and verify proxy precedence before this item returns to ready. PR #96 left open.
