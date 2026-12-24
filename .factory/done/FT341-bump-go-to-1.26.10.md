---
branch: factory/FT341-bump-go-to-1.26.10
round: 1
---
# Bump Go toolchain to 1.26.10 (fix eMudhra intermediate CA trust store)

## lyric · 2026-12-23 23:11

那升级一下 go 吧

Bump the Go toolchain used to build Morph from 1.26.0 to 1.26.10. Go 1.26.0's bundled certificate trust store is affected by the eMudhra intermediate CA compromise (pwn.watch: emudhra-intermediate-ca-compromise, CVE-2026-111943 et al.); 1.26.10 is a fixed release. Morph makes outbound TLS requests (LLM APIs etc.), so the shipped binaries must not use the 1.26.0 trust store.

Scope — exactly these version pins, nothing else:

1. `go.mod`: `go 1.26.0` -> `go 1.26.10`
2. `demo/embed-console/go.mod`: `go 1.26.0` -> `go 1.26.10`
3. `deploy/cloudflare/Dockerfile`: `golang:1.26-alpine` -> `golang:1.26.10-alpine`
4. `deploy/lightsail/Dockerfile`: `golang:1.24-alpine` -> `golang:1.26.10-alpine` (this builder image is currently older than the module's `go` directive requires, so the release build there does not get the fixed trust store either)

Do not touch:

- `demo/embed-cli/go.mod` (`go 1.22`) and `demo/embed-go/go.mod` (`go 1.24.6`): these are language floors for library consumers running against a prebuilt `morph` binary / the embeddable library, not the build toolchain. They only need to build with Morph's library API; raising them would needlessly drop support for consumers on older toolchains.
- `.github/workflows/*`: they already use `go-version-file: go.mod`, so they pick up 1.26.10 automatically once go.mod moves. `factory.toml` lists `.github/workflows/` as never-change.
- No dependency version bumps, no `go.mod`/`go.sum` changes beyond the `go` directive, no code changes.

Acceptance: `go.mod` and `demo/embed-console/go.mod` declare `go 1.26.10`; both Dockerfiles build with `golang:1.26.10-alpine`; `gofmt -l .` empty, `go vet ./...` and `go test ./...` pass under Go 1.26.10 (the manager verified this exact change on master a0a5fe66 before filing: vet clean, full `go test ./...` green, 178 packages ok).

## factory · plan · 2026-12-23 23:34
Behaviour: bump exactly the four pins in scope — `go.mod` and `demo/embed-console/go.mod` to `go 1.26.10`, `deploy/cloudflare/Dockerfile` to `golang:1.26.10-alpine`, `deploy/lightsail/Dockerfile` to `golang:1.26.10-alpine`. Verify the untouched floors (`demo/embed-cli` go 1.22, `demo/embed-go` go 1.24.6) and `.github/workflows/` stay unchanged. If a pin is already 1.26.10, leave it; if the `golang:1.26.10-alpine` tag does not exist, report that instead of inventing an alternative.
Design: version pins only, no code or state changes. Invariant: `go.sum` must not change; no dependency bumps.
Scope: in — the four files above. Out — workflows, embed-cli/embed-go floors, go.sum, dependencies, code.
Decisions: none open; scope fully specified by owner, pins edited literally.
Checking: grep all four pins; diff touches only those files; `gofmt -l .` empty, `go vet ./...` and `go test ./...` pass under Go 1.26.10; untouched files unchanged via git diff.

## factory · 2026-12-23 23:34
Built on `factory/FT341-bump-go-to-1.26.10` at `1c4d8f3ba`: the four pins bumped (`go.mod`, `demo/embed-console/go.mod`, `deploy/cloudflare/Dockerfile`, `deploy/lightsail/Dockerfile`); `go.sum`, `demo/embed-cli/go.mod`, `demo/embed-go/go.mod` and `.github/workflows/` unchanged. No installs. Decisions: gate run with the downloaded 1.26.10 toolchain first on PATH and `GOTOOLCHAIN=local` under the throwaway HOME (the machine default `~/.config/go/env` setting does not apply there); no merge of `origin/master` needed (already an ancestor). Tests pass under Go 1.26.10: gofmt clean, vet clean, `go test ./...` green (178 packages ok, manager re-verified). Not checked: neither Docker image was built (`golang:1.26.10-alpine` tag verified to exist via Docker Hub API, HTTP 200); CI picking up 1.26.10 via `go-version-file: go.mod` not exercised. No UI changed.

## factory · review · 2026-12-23 23:40
head: 1c4d8f3ba340013015649e1c6ade90c40b342360
verdict: pass
notes:
- Docker images not built in review; golang:1.26.10-alpine tag verified active on Docker Hub. Nested demo modules not separately tested (root test command only, per factory.toml).

## factory · 2026-12-24 10:03
Shipped in the scheduled ship run: merged into `master` at `8ff6d912` (merge commit "Merge FT341: Bump Go toolchain to 1.26.10 (fix eMudhra intermediate CA trust store)"), released as `v0.3.213` together with FT340. Tests on merged base: factory test command pass under Go 1.26.10 (gofmt clean, vet clean, `go test ./...` green). No linked issue or PR to close. Branch deletion is not enabled in `ship` actions, so `factory/FT341-bump-go-to-1.26.10` was not deleted. Moved to `done/`.
