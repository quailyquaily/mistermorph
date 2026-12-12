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
