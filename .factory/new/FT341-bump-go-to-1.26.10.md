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

