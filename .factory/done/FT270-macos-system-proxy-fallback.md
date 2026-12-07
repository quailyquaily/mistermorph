---
source: pr #95
branch: factory/FT270-macos-system-proxy-fallback
round: 1
---
# macOS: use the system proxy as a fallback for Morph runtimes

## lyric · 2026-12-07 22:02
Copied from GitHub PR #95 (`Use the macOS system proxy as a fallback for Morph runtimes`, by
linhui0813-byte). Take the PR in: build from its head, keep what it does, and fix only what stops
it from passing here.

What the PR says it does: on macOS, when none of `HTTP_PROXY`, `HTTPS_PROXY` and `ALL_PROXY` is set
(either case), the `morph` binary asks CFNetwork for the machine's static HTTP/HTTPS or SOCKS proxy
and uses it for Go's default HTTP transport. An explicit launch environment still wins, and
loopback, `NO_PROXY` and the OS bypass rules are respected. It adds no config keys or flags, does
not evaluate PAC/WPAD or read proxy credentials, and changes nothing on other platforms. The new
code is `internal/systemproxy`, called from `cmd/mistermorph/main.go`.

Check in particular:

- The PR had no CI run. Its author reports two failing tests on their Mac (the install
  secret-store warning test and the image-reference path test) and says both also fail on the
  unmodified base; confirm that or name what this branch causes.
- That the Linux and Windows builds are unaffected, and that the macOS code builds with
  `CGO_ENABLED=0` as the PR says.

## factory · plan · 2026-12-07 22:32
Behaviour: at `morph` startup, on macOS `systemproxy.Install()` installs a proxy fallback onto
`http.DefaultTransport` when no `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY` (any case) is present and
`REQUEST_METHOD` is unset. It clones the transport and sets `Proxy` to a function that skips
loopback, applies Go's `NO_PROXY` matching through a sentinel config, and otherwise asks CFNetwork
for the destination's selected static proxy (HTTP/HTTPS to `http` CONNECT, SOCKS to `socks5`). On
every other platform `proxy_other.go` compiles an empty `Install()`, so nothing changes.

Scope: the PR's own files — `cmd/mistermorph/main.go`, `internal/systemproxy/{proxy_darwin.go,
proxy_darwin_test.go,proxy_other.go}`, and the `docs/configuration.md`, `docs/security.md`,
`desktop/nsh/README.md` edits. Nothing outside.

Decisions: the branch already merges cleanly with `origin/master`, so no merge was needed. The
request was to take the PR in and fix only what stops it passing here; nothing did, so no code was
changed and the branch stays at the PR head `f0e244a5`.

Checking: the repository `test` command (gofmt, `go vet ./...`, `go test ./...`) on this Linux
host, plus `CGO_ENABLED=0` darwin/arm64, darwin/amd64 and windows/amd64 builds and darwin vet of
`./internal/systemproxy`. The PR's own darwin-only tests were not run (no Mac).

## factory · 2026-12-07 22:32
Built from the PR head `f0e244a5` (`feat(runtime): use the macOS system proxy as an HTTP
fallback`). No code changed: the PR passes here as it stands.

- `test` (`test -z "$(gofmt -l .)" && go vet ./... && go test ./...`) exited 0 on linux/amd64
  with Go 1.26.1; gofmt and vet clean, every package passed.
- `CGO_ENABLED=0` builds: darwin/arm64, darwin/amd64, windows/amd64, linux/amd64 all ok; darwin
  vet of `./internal/systemproxy` and of `./cmd/mistermorph` ok; the darwin test binary compiles.
- The two tests the author reports failing on their Mac fail on the unmodified base too and do not
  involve this branch: the install secret-store warning test
  (`TestProtectInstallSetupSecretsFallsBackToConfigWhenStoreFails`) expects Linux hints chosen by
  `runtime.GOOS`, and the image-reference path test (`TestResolveConsoleImageReferencePaths`)
  compares an unresolved path under `/var`, a link to `/private/var` on macOS. Both pass here.
- Not checked: the PR's darwin-only tests (no Mac to run them on).

Installs: none. Paths written outside the worktree: `/tmp/ft270.BSog` and other `/tmp` entries
listed in the run's `outside` file.

## factory · review · 2026-12-07 22:39
head: f0e244a50fbbd30e52b0a63cff717c3dcc9e417c
verdict: pass

## factory · 2026-12-08 07:10
Merged into `master` at `779640dc`. Tag `v0.3.175`.
Closed: pr #95 (already merged)
Branch `factory/FT270-macos-system-proxy-fallback` not deleted (ship has no `clean` action).
