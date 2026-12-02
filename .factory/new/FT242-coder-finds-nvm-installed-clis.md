---
source: issue #90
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
