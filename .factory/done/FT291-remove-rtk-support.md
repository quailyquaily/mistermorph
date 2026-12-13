---
branch: factory/FT291-remove-rtk-support
round: 1
---
# Remove rtk support: bash rewrite code, option and config

## lyric · 2026-12-13 06:10
morph 不需要再继续支持 rtk，因此可以去掉 rtk 的支持代码，并且去掉 rtk 的选项和配置。

## scope (verified against origin/master)
rtk 在 morph 里的落点就是 bash rewrite 机制（`tools.bash.rewrite.enabled` / `tools.bash.rewrite.binary`，rtk 是其示例 binary）：
- `tools/builtin/bash.go`: `BashRewriteConfig`、`Rewrite` 字段、`rewriteInvocation()`
- `tools/builtin/bash_test.go`: `installFakeRTK` 及相关 rewrite 测试
- `assets/config/config.example.yaml`: `tools.bash.rewrite` 配置段及 rtk 注释示例
- `web/console-nsh/lib/core/config-field-groups.js`: `tools.bash.rewrite.binary` 设置项（placeholder "rtk"）及其 enabled 开关行
- `docs/tools.md`: rewrite 说明段落
删除整套 rewrite 机制（不是只删 rtk 字样），并清理 config 结构体/schema 中对应字段，确保旧 config 里残留的 `tools.bash.rewrite` 不会导致加载报错（按现有 unknown-field 处理方式静默忽略即可，需核实）。

## factory · plan · 2026-12-13 06:22
Behaviour:
- The bash tool runs a command exactly as given: no prefix binary is prepended, in any config state.
- `tools.bash.rewrite.*` no longer exists as a setting: not in the config template, not in the settings field list, not in the Console settings UI, not in defaults, not in docs.
- An old config file that still holds `tools.bash.rewrite: {enabled, binary}` loads normally and is silently ignored (config is read through viper keys, not a strict YAML struct, so unknown leftover keys do not error).
- Everything else about bash (deny rules, elevation, env injection, subtask boundary) is unchanged.

Scope:
- `tools/builtin/bash.go`: drop the `Rewrite` field, the `BashRewriteConfig` type and `rewriteInvocation`, and its call in `Execute`.
- `tools/builtin/bash_test.go`: drop `installFakeRTK` and the rewrite tests.
- `internal/toolsutil/static_register.go`: drop `Rewrite` from `StaticBashConfig`, its assignment from the reader, and the `bt.Rewrite = cfg.Bash.Rewrite` wiring.
- `internal/toolsutil/static_register_test.go`: drop the rewrite setup and assertion.
- `internal/configdefaults/defaults.go`: drop the two rewrite defaults.
- `internal/configsettings/fields.go`: drop the two rewrite field entries.
- `assets/config/config.example.yaml`: drop the rewrite block and its comment.
- `web/console-nsh/lib/core/config-field-groups.js`: drop the two rewrite settings rows.
- `docs/tools.md`: drop the rewrite bullet.
- Out of scope on purpose: historic design notes under `docs/feat/` (records of past decisions, not live docs) are left as they are.

Decisions:
- Remove the whole rewrite mechanism, not only the "rtk" name: the item's scope text says so, and the mechanism has no other user.
- Keep the config-loading path as is: since viper ignores unknown keys, no migration or error handling is added for leftover rewrite settings; a note in the item records this.
- Leave `docs/feat/*` history untouched.

Checking:
- `gofmt -l .`, `go vet ./...`, `go test ./...` (the `test` command).
- `nsh check` in `web/console-nsh`, since its sources change.
- Manual: a recursive search for rewrite over the live tree (excluding docs/feat and go.sum/go.mod noise) returns nothing meaningful.

## factory · 2026-12-13 06:30
Built on factory/FT291-remove-rtk-support (one commit, c30556da, 10 files, +6/−107).

What was built: the whole bash command-rewrite mechanism is gone, not only the "rtk" name. Dropped `BashRewriteConfig`, the `Rewrite` field and `rewriteInvocation` from the bash tool; its wiring in `internal/toolsutil/static_register.go`; the two defaults in `internal/configdefaults/defaults.go`; the two settings fields in `internal/configsettings/fields.go`; the `rewrite:` block in `assets/config/config.example.yaml`; the two settings rows in `web/console-nsh/lib/core/config-field-groups.js`; the rewrite bullet in `docs/tools.md`; and the rewrite tests (with `installFakeRTK`). `tests/builtin/shell_process_linux_test.go` gained `shellQuote` (moved to its only remaining user). One test was added, `TestBashTool_Execute_DeniesTokens`, because a removed rewrite test was the only cover of the deny-token rule, which stays.

Decisions: no migration or error handling for leftover `tools.bash.rewrite` keys — verified that an old config (file and agent.db) still loads and the keys are silently ignored, since config is read through viper keys, not a strict YAML struct. Historic `docs/feat/` notes left untouched.

Leftover keys stay: the owner's scope asked to verify this; `config get/set/export` still carry the old keys and nothing cleans them up.

Installs: none.

Test: `test` (`test -z "$(gofmt -l .)" && go vet ./... && go test ./...`) passes (re-run by the manager on the built head, umask 022). `nsh check` in web/console-nsh passes. Note: `TestRemoteSkillInstallMovesTheFetchedFilesIn` fails under the shell's default umask 077; it fails the same way on the base commit and passes under 022 — not caused by this item. Three `web/console-nsh/lib/core/*.test.mjs` tests already fail on the base commit (they are not part of `scripts/test.sh`).

Not checked: the full Console suite and the settings page in a real browser; macOS and Windows. The Console row removal was not looked at in a browser.

Outside dir: none written by the coder beyond installs and shared caches. The coder ran the Go suite under the real HOME; some existing tests rewrote `~/.morph/secret_keys.json` (holds save dates, no keys) and touched `~/.morph` db-wal/shm, journal, stats, tasks/console and today's log. No new `/tmp` paths appeared during the build.

Round 1. Next: review.

## factory · review · 2026-12-13 06:41
head: c30556daf7c8d0b0ccf1729d133394e3d3d4cd69
verdict: pass
notes:
- [—] The whole rewrite mechanism is gone, not only the "rtk" name: no reference remains in Go, the Console, the config template, the user docs or the translated docs. Only dated design records still mention it (`docs/feat/feat_20260904_complete_web_settings.md:309-310`, `docs/feat/feat_20260721_go_backend_architecture_review.md:613`), which matches the item's out-of-scope decision.
- [—] Bash is otherwise unchanged: deny rules still run on the original command before execution; elevated commands already skipped the rewrite step; env and subtask code untouched. `bash.go` carries deletions only.
- [—] The `shellQuote` move is safe: its only remaining user is the Linux-only test file it now lives in.
- [—] The deny-token rule keeps cover: disabling the token check fails `TestBashTool_Execute_DeniesTokens` and only that test; it covers the normal command path better than the test it replaced.
- [—] Old config with `tools.bash.rewrite` still loads and is silently ignored: with `enabled: true, binary: rtk` and its env vars set, base fails with `rtk: command not found` (exit 127) while this branch runs the command as given; neighbouring `timeout`/`deny_paths` still apply; the agent db export path was exercised too. The item's claim holds.
- [P3] no test covers loading an old config with a removed key; the evidence is the reviewer's temporary probe. Risk is low (the loader ignores unknown keys).
- [P3] The removed prefix is ignored silently, while `internal/configutil/expand.go` warns about removed `llm.image.*` keys. Anyone who used the prefix for a wrapper other than rtk gets no notice. A warning is the owner's call.
- Repo rules: no `never` path touched; `config.example.yaml` updated with the keys. `nsh check` passes; the four settings/setup test files (76 tests) pass.

Test: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (178 packages ok, under umask 022). Under the reviewer shell's default umask 077, `cmd/mistermorph/skillscmd` `TestRemoteSkillInstallMovesTheFetchedFilesIn` fails (`skill folder mode = -rwx------, <nil>; want 0755`); it fails the same on base and this branch does not touch that package — not counted as a finding. `web/console-nsh/lib/core/config-field-groups.test.mjs` also fails on base already.
Installs: none.
Not checked: the full Console suite; the desktop, Android and web builds; the separate demo modules (searched for references only); bash on macOS/Windows; a real sudo-elevated command.

## factory · 2026-12-13 10:05
Shipped in a scheduled ship run: merged into `master` at `45bdef3e` (merge commit `45bdef3e038b818355e03b3adf55f403a13d9e81`), tagged `v0.3.185`. No linked issue or PR. Moved to `done/`.
