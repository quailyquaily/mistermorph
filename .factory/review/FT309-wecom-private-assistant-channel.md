---
source: pr #102
branch: factory/FT309-wecom-private-assistant-channel
round: 1
---
# WeCom: paired private assistant channel in the Console

## lyric · 2026-12-15 23:58
From GitHub PR #102 (https://github.com/quailyquaily/mistermorph/pull/102, `feat(wecom): add a paired private assistant channel to the Console`, head `c157efd970bbc3b3cc43914ea70595f09f7ee12b`, by `linhui0813-byte`).

Start from the PR branch (`pull/102/head`), merge `origin/master`, and rework the implementation to meet these three requirements before moving to `review/`:

### 1. Remove all personal pilot shortcuts and collapse pilot-only config sprawl

Keep WeCom as a clean, general-purpose paired private Console channel (outbound Intelligent Robot WebSocket in `internal/wecom/`, one-time `/pair <code>` pairing + signed-in Console confirmation, replay/receipt protection, revocation on disconnect or policy change, and private chat / owner turns routed through Morph's standard runtime and Guard), and strip out all personal macOS/web/file shortcut features baked into the runtime:

- Delete the personal macOS & web shortcut files and fixtures:
  - `cmd/mistermorph/consolecmd/wecom_shortcuts.go`
  - `cmd/mistermorph/consolecmd/wecom_shortcuts_darwin.go`
  - `cmd/mistermorph/consolecmd/wecom_shortcuts_darwin_test.go`
  - `cmd/mistermorph/consolecmd/wecom_shortcuts_other.go`
  - `cmd/mistermorph/consolecmd/wecom_preview_darwin.go`
  - `cmd/mistermorph/consolecmd/wecom_shares.go`
  - `cmd/mistermorph/consolecmd/wecom_web.go`
  - `cmd/mistermorph/consolecmd/wecom_web_test.go`
  - `cmd/mistermorph/consolecmd/wecom_fact_guard.go`
  - `cmd/mistermorph/consolecmd/testdata/wecom-github-v0.3.189.txt`
  - `internal/wecom/web.go`, `internal/wecom/web_language.go`, `internal/wecom/web_language_test.go`, `internal/wecom/web_test.go`, `internal/wecom/hands_free.go`, `internal/wecom/hands_free_test.go` (remove Calculator, Calendar, Taobao item opener, `/usr/bin/open`, `/Applications/Google Chrome.app` launcher, `~/` SHA-256 text-share previewer, and hardcoded GitHub Morph release HTML scraping).
- Simplify `wecom.*` configuration in `assets/config/config.example.yaml`, `internal/configdefaults`, and `internal/configsettings`: remove personal/pilot switches (`hands_free`, `web_shortcuts`, `hands_free_time_verified`, `hands_free_files`, `hands_free_text_shares`, `verified_proactive_limit`, `freshness_verified`, `allowed_peers`), keeping only clean, general channel settings (`bot_id`, `bot_secret`, and essential pairing/access mode settings consistent with other Console-managed channels).
- Replace `docs/wecom-v1-pilot.md` with a concise user-facing channel doc `docs/wecom.md` (in English, matching `docs/wechat.md` and `docs/lark.md`).

### 2. Remove WeCom-specific intrusions from core shared packages

Shared infrastructure packages must remain channel-agnostic (no other channel embeds channel-named tables, protocol branches, or gates inside core packages):

- **`internal/agentdb/schema.go` and `internal/cron/`:** Remove the `job_wecom_targets` SQLite migration from `internal/agentdb/schema.go`, delete `internal/cron/wecom.go`, and revert WeCom-specific revision hooks in `internal/cron/store.go` and `internal/cron/jobs_import_test.go`. Enforce WeCom pairing/revision checks inside `internal/wecom` (or the WeCom delivery adapter in `consolecmd`) at delivery time using WeCom's own state.
- **`internal/agentlink/node.go`:** Remove `WeComAskPrefix`, `WeComRoutes`, `SetWeComRoutes`, `PendingWeComAsks`, and WeCom-specific frame branches from `internal/agentlink/node.go` (and `internal/agentlink/wecom_reply_test.go`). Either drop the pilot peer-ask shortcut or use Agent Link's existing public APIs without WeCom-specific branches in `internal/agentlink`.
- **`tools/builtin/shell_runner.go` and `internal/memories/reader.go`:** Revert `ShellStartGate` / `WithShellStartGate` from `tools/builtin/shell_runner.go` (rely on context cancellation and standard Guard/runtime task lifecycle) and delete `internal/memories/reader.go` (use standard memory audience routing instead of opening a separate read-only SQLite handle for hands-free pilot mode). In `tools/builtin/protected_paths.go`, keep at most `wecom.json` if needed for channel credentials/pairing state and fold any extra `wecom.revision*` sidecars into `wecom.json`.
- Keep channel-enum registrations (`internal/channels`, `internal/bus`, `internal/livesend`, `internal/channelruntime/awareness`, `internal/daemonruntime`) minimal and symmetric with `wechat` / `lark` / `telegram`.

### 3. Align Console UI with the design system and `web/console-nsh/PORTING.md`

Rework `WeComPanel` in `web/console-nsh/pages/settings/sections/ChannelsSection.tsx` (and related tests/i18n) to match the rest of Settings › Channels and `web/console-nsh/PORTING.md`:

- **Typography & theme tokens (`PORTING.md` Rules 6 & 13):** Never render bare unstyled `<Text>` elements. Every `<Text>` must carry explicit scale tokens (`text-xs text-(--text-xs)`, `text-sm text-(--text-sm)`, etc., passing `node --test scripts/type-scale.test.mjs`) and theme color tokens (`text-foreground`, `text-subtle`, `text-muted-foreground`, `text-danger` for error alerts, `font-mono` for IDs and pairing codes).
- **Layout & components:** Lay out connection status, pairing code generation (`/pair <code>` with copy/readonly field), candidate confirmation, and unpair/revoke controls using the Settings design patterns (`SettingsCard`, `SettingField`, `SettingSwitch`, grouped action rows with appropriate button sizes/variants rather than full-width stacked buttons).
- **`ConfigSettingsPanel` props:** Pass `saving={s.consoleSaving() && s.consoleSavingTarget() === "config"}` (matching `ChannelPaneBody`) so saving WeCom settings shows loading feedback and prevents concurrent saves.
- **Error handling & polling (`PORTING.md` Rule 10):** Do not swallow errors with empty `catch {}` blocks—log via `console.warn` and surface clear error feedback. Scope status polling cleanly to when the WeCom channel pane is open and dispose timers on cleanup.
- **Translations:** Remove unused pilot/shortcut keys and keep all remaining `settings_wecom_*` keys consistent across all 7 language tables in `web/console-nsh/lib/i18n/index.js`.

## factory · plan · 2026-12-16 00:03
**Behaviour**
- WeCom stays a paired private Console channel: outbound Intelligent Robot WebSocket in `internal/wecom/`, one-time `/pair <code>` pairing confirmed from a signed-in Console, replay/receipt protection, revocation on disconnect or policy change, private chat and owner turns routed through Morph's standard runtime and Guard.
- After this rework, WeCom config is only general channel settings (`bot_id`, `bot_secret`, plus essential pairing/access-mode keys), consistent with other Console-managed channels.
- Shared packages stay channel-agnostic; the Console `WeComPanel` matches Settings › Channels and `web/console-nsh/PORTING.md`.

**Scope**
- In: the three requirements (delete personal shortcut files/fixtures; collapse `wecom.*` config; revert WeCom intrusions in core shared packages; rework `WeComPanel`), and merging `origin/master` into the branch first.
- Out on purpose: the core WeCom pairing/protocol/runtime/outbox/continuity code, and channel-enum registrations (kept symmetric with wechat/lark/telegram).

**Decisions**
- Start point: PR #102 head `c157efd9`; merge `origin/master` into the branch (never rebase).
- Keep `/pair <code>` pairing, signed Console confirmation, dedup and the owner check.
- `wecom.json` stays in `protected_paths.go`; `wecom.revision*` sidecars folded into it.

**Checking**
- `test` (gofmt + `go vet ./...` + `go test ./...`), `nsh check`, `web/console-nsh/scripts/test.sh`, `node --test scripts/type-scale.test.mjs`.
- Manual: UI not looked at.

## factory · 2026-12-16 00:12
Built on `factory/FT309-wecom-private-assistant-channel` from PR #102 head `c157efd9`, merging `origin/master` (`5378c800`) first.

Commits: `e72514ec` merge master; `f3d15037` strip pilot shortcuts, config sprawl and core-package intrusions; `2ef87b82` docs(wecom); `e112f663` align WeCom settings panel with the design system and i18n. Head `e112f663`.

What was done:
- Deleted the personal macOS/web/file shortcut, release-scrape, hands-free and peer-ask pilot files under `cmd/mistermorph/consolecmd/` and `internal/wecom/`; removed their fixtures and `docs/wecom-v1-pilot.md` (replaced by `docs/wecom.md`).
- Collapsed `wecom.*` config in `config.example.yaml`, `internal/configdefaults` and `internal/configsettings`: dropped `hands_free`, `web_shortcuts`, `hands_free_time_verified`, `hands_free_files`, `hands_free_text_shares`, `verified_proactive_limit`, `freshness_verified`, `allowed_peers`; kept `bot_id`, `bot_secret`, `confirmed_chat`, `confirmed_owner`, `owner_workspace`, `host_actions`, `heartbeat`.
- Reverted WeCom intrusions in shared packages: `internal/agentdb/schema.go`, `internal/cron/{store.go,jobs_import_test.go}` (deleted `internal/cron/wecom.go`), `internal/agentlink/node.go` (deleted `wecom_reply_test.go`), `tools/builtin/shell_runner.go`, `internal/memories/reader.go`; job-target/revision state moved into `internal/wecom/{state.go,jobs.go}`; `wecom.revision*` sidecars folded into `wecom.json`.
- Reworked `WeComPanel` (`web/console-nsh/pages/settings/sections/ChannelsSection.tsx`): explicit type-scale/colour tokens on every `<Text>`, Settings card/field/toggle layout, copyable `/pair <code>` field, `saving` wired to `consoleSavingTarget() === "config"`, no empty `catch {}`, polling scoped to the open WeCom pane; removed 24 unused `settings_wecom_*` keys and kept the rest identical across all 7 language tables; updated WeCom UI tests.

Decisions taken where the request was open:
- Proactive byte limit: `wecom.Config.ProactiveLimit` defaults to `wecom.DefaultProactiveLimit` (20480) outside `confirmed_chat`.
- Direct Console session (`persistent_console`) detached from macOS-only hands-free and the deleted memory reader; now all-platform in `confirmed_owner` mode, `Direct` consent persisted in `wecom.json`.
- Pilot peer-ask shortcut dropped (no custom Agent Link branch).

Installs: none.

Tests (manager-verified): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (exit 0). `nsh check` clean; `node --test scripts/type-scale.test.mjs` 4/4. Full Console suite `web/console-nsh/scripts/test.sh` reported 244 files, 0 failed.

Not checked: live WeCom WebSocket against the cloud endpoint and the UI in a browser (no live credentials / display here) — UI not looked at.
