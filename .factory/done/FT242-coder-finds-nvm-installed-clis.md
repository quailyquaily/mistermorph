---
source: issue #90
branch: factory/FT242-coder-finds-nvm-installed-clis
round: 1
---
# coder finds CLIs installed with npm under nvm

## lyric · 2026-12-02 11:11
(Written by Claude Code from my words in a session.)

Fixes #90. GitHub issue #90: on macOS, Codex installed globally with npm under nvm runs in an interactive terminal, but a scheduled Job's `coder` call fails at once with `codex executable not found in PATH`. The reporter fixed it by adding the active nvm Node version's `bin` to `tools.coder.path_extra`.

The cause: `coder` builds its PATH from `tools.coder.path_extra`, `tools.bash.path_extra`, the runtime's own PATH, and, only when `tools.coder.path_extra` is empty, the fallback install folders in `DefaultCoderInstallDirs` (`internal/shellenv/coder_env.go`): `~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, the Linuxbrew bin. npm's global installs under nvm are not among them, and a runtime started by launchd or systemd does not have the shell's nvm PATH.

Fix it there: add the nvm Node versions' `bin` folders to the fallback list.

- nvm keeps each version apart (`<nvm dir>/versions/node/v22.11.0/bin`) and npm installs a global CLI into the version active at the time, so add every installed version's `bin`, newest version first (by version number, not by name). The nvm dir is `$NVM_DIR` when the runtime has it, else `~/.nvm`.
- Do not resolve nvm's default alias (`alias/default` is often `lts/*` or `22`, not a version).
- The same folder holds the `node` the npm `codex` script runs with, and it lands in the CLI's PATH too, so the CLI also starts, not just resolves.
- It stays a fallback like the others: only folders that exist, after the ones already there, and only when `tools.coder.path_extra` is empty. Not on Windows (nvm-windows works differently).
- Tests: a fake nvm dir with two versions finds a CLI installed in the older one and puts the newer version first; `NVM_DIR` wins over `~/.nvm`; a set `tools.coder.path_extra` adds none of them. Update the comments and docs that list the fallback folders (`docs/tools.md` and wherever `tools.coder.path_extra` is described).

Not this: PR #91 (a warning in the Jobs editor for a job that has a `CODER: Codex` line) is the other way to address #90; it warns without fixing the lookup, and relies on a line format nothing else uses. Leave the PR as it is; I decide on it.

## factory · plan · 2026-12-02 11:25

**Behaviour** — On non-Windows systems, `DefaultCoderInstallDirs` (`internal/shellenv/coder_env.go`) appends one `bin` folder per installed nvm Node version after the existing defaults (`~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`), newest version first by version number. nvm dir = `$NVM_DIR` when set and non-empty, else `~/.nvm`. Versions come from `<nvm>/versions/node/v*/bin`; nvm aliases (`alias/default`) are not read. It stays a fallback: added only when `tools.coder.path_extra` is empty, and `Env()` still drops dirs that do not exist and dedupes. No nvm dirs on Windows. A missing nvm dir adds nothing and errors not.

**Scope** — `internal/shellenv/coder_env.go`: extend `DefaultCoderInstallDirs`, add an nvm version-bin helper, update the `DefaultCoderInstallDirs` and `CoderEnv` PATH-order doc comments. Tests in `internal/shellenv/coder_env_test.go`. Docs: the fallback list in `docs/tools.md`, `web/vitepress/docs/guide/built-in-tools.md`, `web/vitepress/docs/guide/subagents.md` and `assets/config/config.example.yaml`. Out on purpose: the empty-`path_extra` gate; PR #91.

**Decisions** — nvm dirs go after the current defaults. Version compare parses `vMAJOR.MINOR.PATCH` (a trailing prerelease/build is ignored) and compares numerically; a `v` name that does not parse is still included, after all parsed ones, in name order. A version dir that is a symlink is followed. Existence filtering stays in `Env()` as today.

**Checking** — Unit tests: a fake nvm dir with two versions returns both bins newest-first; `NVM_DIR` wins over `~/.nvm`; a set `tools.coder.path_extra` adds none; Windows returns none; a missing nvm dir leaves the four existing defaults. Repo `test` = `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-02 11:25

Built on `factory/FT242-coder-finds-nvm-installed-clis` from `origin/master`, commit `a47162a6`.

- `internal/shellenv/coder_env.go`: `DefaultCoderInstallDirs` now ends, outside Windows, with `<nvm dir>/versions/node/v*/bin` for every installed Node version, newest first by number (`nvmNodeBinDirs`, `parseNodeVersion`). nvm dir = `$NVM_DIR` when set, else `~/.nvm`; aliases not read; Windows unchanged; the empty-`path_extra` gate, existence check and dedupe stay in `Env()`.
- `internal/shellenv/coder_env_test.go`: covers order, numeric sort, ignore of files/`system`/`alias/default`, `$NVM_DIR` over `~/.nvm`, no-NVM_DIR case, Windows, `parseNodeVersion` table, and an end-to-end lookup of a fake CLI in the older version.
- Docs updated: `docs/tools.md`, `web/vitepress/docs/guide/built-in-tools.md`, `web/vitepress/docs/guide/subagents.md`, `assets/config/config.example.yaml` (the "other than nvm" wording).

Decisions: a symlinked version dir is followed; a `v` name that does not parse is included last in name order; a prerelease suffix is ignored when comparing.

Installs: none.

Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (all packages).

Not checked: a real launchd/systemd runtime with Codex under nvm (unit tests only), and Windows beyond the "no nvm dirs" test. No UI change.

## factory · review · 2026-12-02 11:43
head: a47162a6a8e0d56d99bfb2e94a25e9ce257c8239
verdict: pass
notes:
- Reviewed against item request and plan. Version sort is newest-first by numeric component, unparseable names last, `alias/default` never read, `$NVM_DIR` over `~/.nvm`, Windows and the empty-`path_extra` gate unchanged. Docs match the code.
- Test recipe `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes on the head.
- Not checked: macOS/Windows; older nvm layouts (`~/.nvm/v*`) and `versions/io.js` are not scanned (out of scope).

## factory · 2026-12-02 21:52
Shipped in v0.3.162: merged into master as 151b720f.
- Linked issues and PRs: issue #90 closed with the release comment. PR #91, mentioned in prose only, left open for the owner.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check; the Console suite, its 10 Chrome files included, fails only `todo-calendar.test.tsx`, as master did before this ship.
