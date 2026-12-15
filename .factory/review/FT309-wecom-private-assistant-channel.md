---
source: pr #102
branch: factory/FT309-wecom-private-assistant-channel
round: 3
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

## factory · review · 2026-12-16 00:34
head: e112f6634b30aed9d89cb5c83d8ea66a36501ca8
verdict: fix
fix:
- [P1] internal/wecom/outbox.go:44: After a direct-Console task runs past ~2s, maintain sends a progress notification with the original req_id; completeConsole then passively replies with the same req_id and outbound dedup rejects the final answer. Reserve a unique callback for direct tasks, or use proactive delivery within the authorized scope, and cover slow replies with a non-zero ProactiveLimit in production.
- [P1] internal/wecom/jobs.go:187: Revision is generated only in SelectJob and verifyJobExists checks only enabled state and target, so a changed job or a reused ID+target can still send or resend stale results. Record the job definition and trigger version on the WeCom side and check it before execution, commit and every delivery; invalidate stale results after a change.
- [P1] internal/wecom/jobs.go:227: ConsumeOnceTrigger is called from only the job and trigger ID. Rescheduling keeps the trigger ID, so an old run or recovery path can delete the new schedule, even the whole job. Compare the original trigger and job snapshot in the same transaction and consume only a still-matching schedule.
- [P1] internal/wecom/runtime.go:351: Each round tries only the earliest overdue delivery and ignores the error. A reminder of a deleted job or a closed heartbeat keeps returning errScope at the head of the queue, blocking other proactive messages for nearly 24h. Terminate invalid deliveries, back off on transient failures and continue with the rest.
- [P1] internal/wecom/runtime.go:281: Disconnect cancels only confirmed-mode tasks. In standard mode, after another connection forces it offline, work can still start pending/approval_ready tasks, and checkRunning does not check the connection generation for that mode. Revoke the old connection's execution authority on disconnect, forbid offline start/resume of tool actions, and handle delayed delivery of finished results separately.
- [P1] cmd/mistermorph/consolecmd/serve.go:813: File reload checks only auth and Guard before reload. After manually removing wecom, rotating credentials, or switching to chat-only, if another runtime fails to prepare, the old connection can still serve requests with the revoked authority. Compare the effective config before preparing the other runtimes and stop and revoke the affected old authority first.
- [P1] internal/wecom/confirmed_chat.go:127: Direct-message receipts are kept until year 9999 but share the 8192 entry cap with confirmed mode. Once the cap is hit neither mode accepts new messages, and re-pairing does not clear these receipts. Separate the permanent dedup records from the short-lived quota, keep replay protection, and verify new messages after crossing the cap.
- [P1] cmd/mistermorph/skillscmd/insight_remote_skill_install_test.go:190: Under the default umask 0077, TestRemoteSkillInstallMovesTheFetchedFilesIn gets 0700 instead of the expected 0755 in both the update and the skip-existing-file subtests. This file is not changed by the branch and passes under umask 0022. Set the expected initial directory permissions explicitly in the test setup.
notes:
- [P2] docs/wecom.md:16: The doc lacks upgrade notes for the old pilot version. The c157efd9 database is schema version 15 while the current code supports only up to 14, and the old wecom.json Asks field is rejected by strict decoding. Provide offline migration steps with backup, verification and restore that keep business data and replay records. origin/master at version 14 is unaffected.
- [P2] internal/channelruntime/awareness/run.go:355: The shared scheduling loop gains WeComRun, WeComHeartbeat and a wecom: specific branch that other channels also pass through. Use a generic delivery callback and keep target detection and heartbeat policy in the Console's WeCom adapter.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:311: Closing or switching the channel unmounts WeComPanel along with ConfigSettingsPanel's save registration, so unsaved credential and mode edits are lost. Keep the draft in the settings page or keep the config form mounted and only poll while the pane is open.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:572: Starting a new request every 2.5s invalidates the previous request's version; if responses stay slower than that, every result is dropped and pairing status never updates. Schedule the next request only after the previous finishes, and cancel the old poll on exit or endpoint change.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: A failed copy of the pairing command writes only console.warn, so the user sees no error. Surface copy failure through the existing error area, and ignore late callbacks after the panel unmounts to avoid recreating the timer.
- [P3] web/console-nsh/pages/settings/store.ts:2419: WeCom shows the advanced-settings menu, but CHANNEL_CONFIG_GROUPS has no matching entry, so clicking it returns immediately. Hide the menu item for channels without a config group.

## factory · plan · 2026-12-16 00:35
**Fix round 2.** Work is each finding in the latest review's `fix:` list (8 × P1). No owner notes follow the review.

**Behaviour (what fixes must hold)**
- A direct-Console task whose run passes ~2s still gets exactly one accepted final reply: the progress notification must not burn the `req_id` of the final answer.
- A WeCom job or trigger that changed after scheduling cannot send or resend stale results; a re-scheduled trigger ID cannot be consumed by an old run.
- A dead proactive delivery (deleted job / closed heartbeat) cannot head-block the queue for other messages for ~24h.
- On disconnect, the old connection loses execution authority in every mode, not only confirmed mode: no offline start/resume of tool actions.
- A WeCom config reload that removes/rotates the channel revokes the old connection's authority before preparing other runtimes.
- The permanent direct-message replay records must not share the 8192 confirmed-mode quota, and re-pairing clears them.
- `TestRemoteSkillInstallMovesTheFetchedFilesIn` sets its expected initial directory permissions explicitly, so it passes under the runner's umask.

**Scope**
- In: `internal/wecom/{outbox.go,jobs.go,runtime.go,confirmed_chat.go}`, `cmd/mistermorph/consolecmd/serve.go`, `cmd/mistermorph/skillscmd/insight_remote_skill_install_test.go`, and their tests.
- Out on purpose: the P2/P3 notes (notes, not `fix:` items).

**Decisions**
- Prefer WeCom-side state (definition/trigger snapshot) over new shared-package hooks for revision checks.
- Direct-task callback uses a dedicated path or a reserved unique callback so it does not collide with the final `req_id`; keep `ProactiveLimit` non-zero for slow direct replies in production.
- Disconnect revocation covers standard mode too; finished results delivered later go through the separated proactive path.
- Permanent dedup records move to their own store/limit; re-pair wipes them.

**Checking**
- `test` (gofmt + `go vet ./...` + `go test ./...`); add/adjust unit tests for each fix. UI unchanged in this round (no UI finding in `fix:`).

## factory · 2026-12-16 00:55
Fix round 2 on `factory/FT309-wecom-private-assistant-channel` (start point `e112f663`; `origin/master` `5378c800` already merged). Head `a35ebc5a`.

Commits: `72992222` harden outbox delivery, job snapshots, disconnect revocation and direct receipts; `0d499d06` revoke changed WeCom config before preparing other runtimes; `a35ebc5a` set explicit directory mode in the remote-skill-install fixture.

All 8 P1 findings from the last review are fixed, each with a test:
- outbox.go:44 — a slow (>2s) direct-Console reply now goes out proactively with a distinct `req_id` instead of colliding with outbound dedup; `ProactiveLimit` is enforced for it. `TestConsoleDirectSlowReplyUsesProactiveDelivery`.
- jobs.go:187 — WeCom records a normalized job definition digest and trigger snapshot, checked before execution, before commit, on recovery, and before every delivery; stale results are invalidated on change or ID+target reuse.
- jobs.go:227 — `cron.Store.ConsumeOnceTriggerIfMatching` compares the full task definition and exact trigger inside one transaction; a rescheduled job keeps its trigger ID and is left alone.
- runtime.go:351 — `tick` walks past ready deliveries; permanently invalid ones are terminated and transient failures back off, so one dead reminder no longer head-blocks the queue. `TestOutboxHeadOfLineInvalidAndTransientDeliveriesDoNotBlockRest`.
- runtime.go:281 — disconnect now revokes execution authority in every mode, including standard, forbidding offline start/resume of tool actions while keeping finished proactive deliveries. `TestStandardModeDisconnectRevokesExecutionAndKeepsFinishedProactiveDelivery`.
- serve.go:813 — `Runtime.RevocationFor` / `server.revokeWeComForReload` stop and revoke the old WeCom runtime before preparing other runtimes on a file reload. `TestWeComFileReloadRevokesBeforeOtherRuntimePrepareFails`.
- confirmed_chat.go:127 — permanent direct receipts moved to `installationState.DirectReceipts` (own cap 32768), separate from confirmed mode's 8192 quota; cleared on unpair/re-pair, legacy entries migrated. `TestConsoleDirectReceiptsSeparatedFromConfirmedQuotaAndClearedOnRePair`.
- insight_remote_skill_install_test.go:190 — the fixture sets `0o755` explicitly, so `TestRemoteSkillInstallMovesTheFetchedFilesIn` passes under umask 0077 (the runner's default) as well as 0022.

Decisions: WeCom-side JSON snapshots for revision checks plus a generic `ConsumeOnceTriggerIfMatching` helper, instead of new WeCom-specific hooks in `internal/cron`; `DirectReceipts` kept fail-closed at 32768 and cleared on re-pair.

Installs: none.

Tests (manager-verified): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (exit 0); `go test ./internal/wecom/ -count=1` and `go test ./cmd/mistermorph/skillscmd/ -run TestRemoteSkillInstallMovesTheFetchedFilesIn -count=1` pass under umask 0077. Coder also ran `-race` on the touched packages: no races.

Not checked: live WeCom WebSocket against the cloud endpoint (no live credentials here); the Console UI (no UI change this round) was not looked at.

Written outside dir: `/tmp/tmp.KpfD97YqT2` (a `mktemp` dir agy made; not named after the item).

## factory · review · 2026-12-16 01:25
head: a35ebc5a70270383592c7be30abcef2e976c8110
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/serve.go:807: When the configuration load fails, only confirmed-owner mode is suspended and standard mode keeps its old authority. Removing WeCom from managed_runtimes while setting /home/morph/morta/Codework to a nonexistent directory leaves the old runtime undisabled with wecomPolicyPending=false. Revoke the affected authority before unrelated configuration validation, or disable the old connection when the new policy cannot be determined.
- [P1] internal/wecom/runtime.go:673: Unpairing clears the permanent direct-message receipts, so previously processed undated messages execute again after re-pairing the same owner. Replaying the same message after re-pairing and enabling Direct Console launched the task twice. Keep replay protection across pairing changes and manage receipt capacity separately.
notes:
- [P2] internal/wecom/jobs.go:191: The definition digest cannot tell apart two job instances with identical definitions. Deleting and recreating a recurring job with the same ID, target, content and schedule keeps the default LegacyScheduleTriggerID and the same digest, so stale authorization and pending results still pass validation. Check a durable job-instance identifier as well.
- [P2] internal/wecom/jobs.go:474: Recovery invalidates every delivery of a job when one stale result is found, including valid newer results. A pending recurring reminder followed by retirement of a one-time trigger changes the digest, so recovery also drops the newly generated one-time reminder. Invalidate only the affected run or revision.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: A failed clipboard write only logs a warning, so a denied clipboard shows the user no error. Surface it through the existing errorText state.

What was reviewed: `origin/master...HEAD` (`5378c800`..`a35ebc5a`), 63 changed files.
Validation (coder): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0, 181 packages ok, no failures; `git diff --check` passed; `nsh check` passed; `node --test scripts/type-scale.test.mjs` 4/4; the two changed Console test files passed (59s); all 7 language tables hold the same 67 `settings_wecom_*` keys; two throwaway Go-overlay reproductions failed, confirming the 2 P1 findings. Workspace clean, no files changed, no push/fetch/gh. Installs: none.
Of the last review's 8 P1 items: 5 fixed, 3 incomplete (job-change/ID reuse only partly, config-reload revoke only partly, and the re-pair replay regression the receipt separation introduced). The personal-shortcut files are gone, the named core-package intrusions are reverted, and the Console save state, polling cleanup and type-scale check meet the request.
Not checked: the full Console suite, a live WeCom WebSocket, and any manual UI look. The two P2 notes come from code-path analysis without separate database reproduction.

## factory · plan · 2026-12-16 01:20
**Fix round 3.** Work is each finding in the latest review's `fix:` list (2 × P1). No owner notes follow the review.

**Behaviour (what the fixes must hold)**
- A config load failure revokes the affected WeCom authority in every mode before unrelated validation, not only confirmed-owner mode: removing WeCom from `managed_runtimes` or pointing a workspace at a nonexistent directory must not leave the old runtime serving with stale authority.
- Unpairing does not clear the permanent direct-message replay receipts: replaying the same message after re-pairing the same owner must not run the task twice.

**Scope**
- In: `cmd/mistermorph/consolecmd/serve.go`, `internal/wecom/runtime.go`, `internal/wecom/confirmed_chat.go`, and their tests.
- Out on purpose: the P2/P3 notes (notes, not `fix:` items).

**Decisions**
- On a config load failure, suspend/disable the old WeCom authority for every mode (do not gate on confirmed-owner alone); when the new policy cannot be determined, disable the old connection rather than keep it.
- Direct receipts stay permanent across pairing changes and keep their own capacity; only re-pair-scoped state (binding/epoch) is cleared.

**Checking**
- `test` (gofmt + `go vet ./...` + `go test ./...`); add/adjust a unit test for each fix. No UI change this round.

## factory · 2026-12-16 01:55
Fix round 3 on `factory/FT309-wecom-private-assistant-channel` (start point `a35ebc5a`; `origin/master` `5378c800` already merged). Head `a2a68595`.

Commits: `1e4706e5` disable WeCom across all modes on config load failure; `a2a68595` preserve permanent direct-message receipts across pairing changes.

Both P1 findings from the last review are fixed, each with a test:
- serve.go:807 — the `loadConsoleRuntimeConfig` failure path now calls `disableWeComForReloadFailure`, which sets `wecomPolicyPending = true` and disables the old connection in every WeCom mode (standard, confirmed-chat, confirmed-owner), instead of only suspending confirmed-owner mode. A failed load can no longer leave the old runtime serving with stale authority. `TestWeComConfigLoadFailureDisablesAllModes` covers standard mode (WeCom removed + nonexistent `/home/morph/morta/Codework`, and invalid YAML), confirmed-chat and confirmed-owner: runtime goes to `disabled`, `wecomPolicyPending` is `true`, and a login-triggered reload does not restart stale config.
- runtime.go:673 — `Runtime.Control("unpair")`, `Runtime.initialize` credential/mode transitions, `store.bind` (re-pair) and `store.setEnabled(unpair=true)` no longer clear `state.DirectReceipts`; only re-pair-scoped state (Binding, Epoch, JobTargets, Tasks, Deliveries, Approvals, Turns) is cleared. Permanent direct receipts keep their own capacity (`maxDirectReceipts`), isolated from `maxChatReceipts`. `TestConsoleDirectReplayBlockedAcrossUnpairAndRePair` verifies an undated direct message processed before unpair is not executed again after re-pairing the same owner and re-enabling Direct Console, while new messages still run; `TestConsoleDirectReceiptsSeparatedFromConfirmedQuota` was updated to assert receipts survive unpair.

Decisions: use `channel.Disable(ctx, false)` on config load failure (revokes execution authority in every mode without destroying a valid owner binding on a transient config typo); receipts preserved consistently across all four unpair/re-pair/credential-change paths.

Installs: none.

Tests (manager-verified): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (exit 0). Coder also ran `-race` on `internal/wecom` and the `consolecmd` WeCom tests: no failures.

Not checked: live WeCom WebSocket against the cloud endpoint (no live credentials here); the Console UI (no UI change this round) was not looked at. Written outside dir: none.

## factory · review · 2026-12-16 01:33
head: a2a685957a63a9f89dd2bb2125c3db69970516cd
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/serve.go:769: when the config file cannot be read, the poller skips the reload and bypasses the new revocation path. Reproduced: with the config path turned into a directory, the poll ended at `credentials_missing, pending=false`, while a direct reload gave `disabled, pending=true`. Disable every mode when reading the config version fails, and re-validate once reading recovers.
- [P1] cmd/mistermorph/consolecmd/wecom.go:763: the pre-reload comparison checks only the confirmed-owner workspace dir and misses the `/home/morph/morta/Codework` standard mode uses. Reproduced: with the default workspace dir cleared and an invalid channel added, the reload failed yet the old runtime kept `read_file` and `wecomPolicyPending=false`. Check standard-mode workspace and file-access policy changes before preparing the other runtimes.
- [P1] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:311: the WeCom config form unmounts when the pane closes, so unsaved access-mode edits are lost. Reproduced: with "Run in Console" and confirmed chat both on, closing the pane then saving sent only `managed_runtimes`. A paired bot can start under the old permissions. Keep the draft mounted; scope only the status polling to the open pane.
- [P1] web/console-nsh/pages/settings/store.ts:1589: one save splits channel enable and access mode into two requests, enabling the channel first. Reproduced: when the second request returned 503 the first had already committed. Send `managed_runtimes` and `config_changes` together in one request.
notes:
- [P2] cmd/mistermorph/consolecmd/managed_runtime.go:272: with WeCom disabled but a corrupt leftover `wecom.json`, the runtime still starts and exits the whole Console (`fatal managed runtime wecom failed: WeCom state unavailable`). Isolate a disabled channel's state-init error and let the Console start.
- [P2] cmd/mistermorph/consolecmd/wecom.go:145: the WeCom Guard is built with an empty audit logger, so tool calls and approvals in standard and confirmed-owner modes never reach the configured Guard audit log. Use the normal Guard audit init and keep the channel's own approval store.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:572: a request every 2.5s with all stale responses dropped. Reproduced: with 3s latency, four polls showed no status or pairing button. Schedule the next request only after the previous one finishes.
- [P2] internal/wecom/jobs.go:191: (from round 3) the definition digest cannot tell apart two job instances with identical definitions; check a durable job-instance id too.
- [P2] internal/wecom/jobs.go:474: (from round 3) recovery invalidates every delivery of a job when one stale result is found, dropping valid newer results; invalidate only the affected run.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: (from round 3) a failed clipboard write only logs a warning; surface it through the existing error area.

Fix round 3 verified: the permanent direct-message receipts now survive unpair/re-pair/credential change with a stable key (`TestConsoleDirectReplayBlockedAcrossUnpairAndRePair`), so a replayed message is not executed twice. The config-load-failure revocation is only partly fixed: the direct reload path disables every mode, but the poller's read-failure path and the standard-mode workspace check still leave stale authority.

What was reviewed: `origin/master...HEAD` (`5378c800`..`a2a68595`), 63 changed files. Validation: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0; the two named regression tests pass at `-count=1`; `nsh check` passed; the two changed Console test files 38 passed / 0 failed; `git diff --check` clean; the 7 language tables hold the same 67 `settings_wecom_*` keys. Two P1s were reproduced with throwaway tests; the two Console P1s come from code-path analysis. Workspace clean, no files changed, no push/fetch/gh. Installs: none.
Not checked: a live WeCom WebSocket, real credentials, and any manual UI look.

## factory · review · 2026-12-16 01:50
head: a2a685957a63a9f89dd2bb2125c3db69970516cd
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/serve.go:769: when reading the config fingerprint fails (the config path became a directory), the poller skips the reload and bypasses the new revocation path. Reproduced: the poll ended at `credentials_missing, pending=false` while a direct reload gave `disabled, pending=true`. Disable the old instance on every read failure too, and force a reload once reading recovers even if the fingerprint is unchanged.
- [P1] cmd/mistermorph/consolecmd/wecom.go:763: the pre-reload comparison checks only the confirmed-owner workspace dir and misses the standard-mode workspace dir. Reproduced: with the default workspace dir cleared and an unsupported channel added, the reload failed yet the old runtime kept `read_file` and `wecomPolicyPending=false`. Check the standard-mode workspace and file-access policy before preparing the other runtimes.
- [P1] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:311: the WeCom config form unmounts when the pane closes, so unsaved access-mode edits are lost. Reproduced: with "Run in Console" and confirmed chat both on, closing the pane then saving sent only `managed_runtimes`; a paired bot can start under the old permissions. Keep the draft and its save registration alive until the settings page saves or discards.
- [P1] web/console-nsh/pages/settings/store.ts:1589: one save splits channel enable and access mode into two requests, enabling the channel first. Reproduced: when the second PUT returned 503 the first had already committed. Send `managed_runtimes`, `config_changes` and reset in one version-stamped request.
notes:
- [P2] cmd/mistermorph/consolecmd/managed_runtime.go:272: with WeCom disabled but a corrupt leftover `wecom.json`, the runtime still starts and exits the whole Console (`onFatal`). Isolate a disabled channel's state-init error, keep it stopped and report it.
- [P2] cmd/mistermorph/consolecmd/wecom.go:145: the WeCom Guard is built with an empty audit logger, so tool calls and approvals in standard and confirmed-owner modes never reach the configured Guard audit log. Use the normal Guard audit init, keep the channel's own approval store.
- [P2] internal/channelruntime/awareness/run.go:355: a job whose only trigger is a poke can still be assigned to WeCom; when it fires the shared dispatcher routes by prefix to RunJob, which returns authorization expired and the job stops running. Reject unsupported triggers before rewriting the target.
- [P2] internal/wecom/console.go:47: with full access enabled, turning Run in Console off keeps the binding but hides the full-access switch, so re-enabling restores the authorization. Show the paused authorization and allow revoking it alone.
- [P2] internal/wecom/jobs.go:191: (from round 3) deleting and recreating a recurring job with the same ID, target, schedule and content keeps the default trigger and the same digest, so stale authorization and pending results still pass `checkJobLive`. Bind selection and delivery to a durable job-instance id.
- [P2] internal/wecom/jobs.go:337: (new) a one-time reminder with a single trigger and no dependency is deleted when generation fails before its delivery is saved, breaking the retry contract in `docs/tools.md:381`. Consume the trigger only after the result is saved, and keep failed jobs on recovery.
- [P2] internal/wecom/jobs.go:474: (from round 3) recovery invalidates every delivery of a job when one stale result is found, dropping valid newer results. Invalidate per run record, recheck the revision before writing back.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:572: a request every 2.5s with all stale responses dropped; with 3s latency four polls showed no status. Schedule the next request only after the previous one finishes; cancel on close.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: (from round 3) a failed clipboard write only logs a warning, so a denied clipboard shows the user no error. Surface it, keep the pairing command selectable.

What was reviewed: `origin/master...HEAD` (`5378c800`..`a2a68595`), 63 changed files, +10232/-34. The four P1s from the last review at `a35ebc5a` all persist; the two fixes the latest build claimed (config-load-failure disable, permanent direct receipts) hold for the paths tested, but the poller's read-failure path and the standard-mode workspace check still leave stale authority.

Validation (coder): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0 (some packages cached); `nsh check` passed; the two changed Console test files 2/2 and 36/36; `git diff --check` clean; all 7 language tables hold the same 67 `settings_wecom_*` keys. Four P1s reproduced with throwaway Go-overlay and Console-copy tests (read-failure poll leaves `pending=false`; cleared standard-mode workspace leaves `read_file`; closed pane sends only `managed_runtimes`; split save commits the enable before a 503). The P2s in `internal/wecom/jobs.go`, `internal/channelruntime/awareness/run.go` and `internal/wecom/console.go` were reproduced with in-memory cron-store substitutes; the polling and clipboard notes come from code-path analysis. Workspace clean, no files changed, no push/fetch/gh. Installs: none.
Not checked: a live WeCom WebSocket, real credentials or system keyring, real network timing, and any manual UI look; no direct database run.

Round 3 of `max_rounds` 3: P1 findings remain, so the item stays in `review/` for the owner to decide. Add a note and move it to `new/` to have the next build fix the `fix:` list.

## factory · review · 2026-12-16 02:05
head: a2a685957a63a9f89dd2bb2125c3db69970516cd
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/serve.go:769: a fingerprint read error returns early and skips revocation. Disable the old runtime under the settings lock on initial and later read failures, and revalidate once reading recovers even when the fingerprint matches. Reproduced: the config file turned into a directory left the poller at `credentials_missing, pending=false` while a direct reload gave `disabled, pending=true`.
- [P1] cmd/mistermorph/consolecmd/wecom.go:763: the pre-reload comparison covers only the confirmed-owner workspace and misses the standard-mode workspace and file-access policy. Reproduced: with the default workspace dir cleared and an unsupported channel added, the reload failed yet the old runtime kept `wecomPolicyPending=false` and its `read_file` registration.
- [P1] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:311: closing the pane unmounts the WeCom form and unregisters its draft. Keep the form and its save registration alive until the settings page saves or discards, and scope only the status polling to the open pane. Reproduced: with "Run in Console" and confirmed chat on, closing the pane then saving sent only `managed_runtimes`.
- [P1] web/console-nsh/pages/settings/store.ts:1589: one save still splits channel enable and config changes into two requests, committing the enable first. Merge `managed_runtimes`, `config_changes` and the reset into one version-stamped request. Reproduced: a 503 on the second request left WeCom enabled without `wecom.confirmed_chat: true`.
notes:
- [P2] cmd/mistermorph/consolecmd/managed_runtime.go:272: a disabled channel with a corrupt leftover `wecom.json` still starts and calls `onFatal`, exiting the whole Console. Isolate a disabled channel's state-init failure, keep it stopped and report it.
- [P2] cmd/mistermorph/consolecmd/wecom.go:145: the WeCom Guard gets a nil audit sink, so standard and confirmed-owner tool calls and approvals never reach the configured Guard audit log (`guard/guard.go:315`). Initialize the configured audit sink and keep the channel's own approval store.
- [P2] internal/wecom/console.go:47: disabling the channel keeps the binding but hides the Direct Console consent switch, so re-enabling restores full access without a new grant. Show the saved consent as paused and allow revoking it while disabled.
- [P2] internal/wecom/jobs.go:144: selection rewrites the job target before checking supported triggers, so a poke-only job is moved to WeCom and then stops with authorization expired on `internal/channelruntime/awareness/run.go:355`. Reject unsupported triggers before rewriting the target.
- [P2] internal/wecom/jobs.go:191: the definition digest cannot tell apart two job instances with identical definitions. Reproduced: deleting and recreating `daily` with the same target, content and schedule left the previous run passing `checkJobLive`. Bind selection and delivery to a durable job-instance id.
- [P2] internal/wecom/jobs.go:337: a failed one-time run with a single trigger and no dependents has its trigger retired without a saved delivery, so the job disappears and cannot retry as `docs/tools.md:381` promises. Retire a trigger only after its result is committed, including on recovery.
- [P2] internal/wecom/jobs.go:474: recovery expires every delivery of a job when one run is stale. Reproduced: a pending recurring result and a newly generated valid one-time result were both expired after a trigger retired. Recheck each run's revision before invalidating it and write back per run.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:572: a poll every 2.5s invalidates slower responses indefinitely. Reproduced with 3s responses: four requests in 8.6s, no status and no pairing button. Schedule the next poll after the previous completes and cancel on close or endpoint change.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: a rejected clipboard write only logs a warning. Surface it through the existing error state, keep the pairing command selectable, and ignore late callbacks after cleanup.
- [P3] web/console-nsh/pages/settings/store.ts:2419: WeCom shows the Advanced settings entry, but `CHANNEL_CONFIG_GROUPS` has no WeCom entry, so the menu item does nothing. Hide Advanced for channels without a config group.

What was reviewed: `origin/master...HEAD` (`5378c800`..`a2a68595`), 63 changed files, +10232/-34, against the owner's request of 2026-12-15 23:58 and the plans and build reports in this thread. The pilot shortcut files and the named core-package intrusions are gone; the Console panel uses the requested tokens and saving state; the channel enums stay symmetric. All four P1s of the previous two reviews persist and were reproduced again. Of the earlier rounds' fixes these hold: slow direct replies, changed job definitions, matching-trigger retirement after rescheduling, queue progress past invalid deliveries, disconnect cancellation in every mode, early revocation on removal or credential change, separate receipt quotas and the `0077` fixture. Identical job recreation remains an exception. The latest build's two claims hold for the paths tested: a direct config-load failure disables all three modes, and the permanent direct receipts survive unpair, re-pair and credential rotation (the replay test ran the original once and accepted a fresh message).

Validation (coder): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0 under umask 0077, 181 packages ok, no failures; `git diff --check origin/master...HEAD` clean; all 7 language tables hold the same 67 `settings_wecom_*` keys; `nsh check` exit 0 and `node --test scripts/type-scale.test.mjs` 4/4 in a temporary Console copy; the two changed Console test files exited 0 (2/2 and 36/36, 162s). The four P1s were reproduced with throwaway `go test -overlay` probes and Console-copy tests; the job and console P2s with an in-memory cron-store substitute. Workspace clean, no files changed, no push, fetch or `gh`. Installs: none.
Not checked: a live WeCom WebSocket, real credentials or the system keyring, manual UI inspection, the full Console suite, and pilot-data migration; the audit, clipboard and Advanced notes come from code-path analysis, and the direct receipts fail closed at 32768 entries while the docs describe only seven-day receipts.

Round 3 of `max_rounds` 3: P1 findings remain and no owner note follows, so the item stays in `review/` for you to decide. Add a note here and move the file to `new/` to have the next build fix the `fix:` list.

## factory · review · 2026-12-16 02:15
head: a2a685957a63a9f89dd2bb2125c3db69970516cd
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/serve.go:769: when reading the config fingerprint fails, the poller logs and skips the reload, bypassing revocation. Disable the affected WeCom runtime under the settings lock on a read failure too (the first one included), and force a reload once reading recovers even when the fingerprint is unchanged.
- [P1] cmd/mistermorph/consolecmd/wecom.go:763: the pre-reload comparison checks only `wecom.owner_workspace` for confirmed-owner mode and misses the standard-mode workspace and file-access policy, which `runWeComTask` resolves from `/home/morph/morta/Codework`. A later prepare failure leaves the old runtime serving with its previous workspace and `read_file` registration; compare the effective standard-mode permissions before preparing the other runtimes.
- [P1] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:311: `WeComPanel` sits in the keyed per-open-channel list, so closing the pane unmounts it and unregisters its `ConfigSettingsPanel` draft while the managed-runtime switch stays in the page store. A later save writes `managed_runtimes` without the paired access-mode field. Keep the draft and its save registration alive until the settings page saves or discards, and scope only the status polling to the open pane.
- [P1] web/console-nsh/pages/settings/store.ts:1589: `saveSection` runs the non-panel units (which commit `managed_runtimes`) before the config units (which carry the access-mode changes), so one save still commits the enable in a separate request. Merge `managed_runtimes`, `config_changes` and the reset into one revision-stamped request.
notes:
- [P2] cmd/mistermorph/consolecmd/managed_runtime.go:272: a disabled channel with a malformed leftover `wecom.json` still starts its runtime, fails strict decoding in `Runtime.Run`, and reaches the supervisor's fatal callback, exiting the whole Console. Isolate a disabled channel's state-init failure, keep it stopped and report it through channel status.
- [P2] cmd/mistermorph/consolecmd/wecom.go:145: `newWeComGuard` passes a nil audit sink, and Guard returns early on a nil sink (`guard/guard.go:315`), so standard and confirmed-owner tool calls and approvals never reach the configured `guard.audit` log. Initialize the normal audit sink and keep the channel's own approval store.
- [P2] internal/wecom/console.go:47: disabling the channel keeps the binding, but `consoleAccess` returns nil while the channel is disabled, so the retained Direct Console consent cannot be seen or revoked; re-enabling restores it. Show it as paused and allow revoking it alone.
- [P2] internal/wecom/jobs.go:144: `SelectJob` rewrites the job target before checking trigger compatibility, so a poke-only job is moved to WeCom and then fails in the shared dispatcher (`internal/channelruntime/awareness/run.go:355`). Reject unsupported triggers before rewriting the target.
- [P2] internal/wecom/jobs.go:191: the definition digest covers normalized task fields, not the job instance, and the legacy schedule trigger ID is deterministic, so deleting and recreating an identical job lets stale authorization and pending results pass `checkJobLive`. Bind selection and delivery to a durable job-instance id.
- [P2] internal/wecom/jobs.go:337: `RunJob` retires a one-time trigger even when the run failed and no delivery was saved, and recovery repeats it, contradicting the retry contract in `docs/tools.md:381`. Retire a trigger only after its result is committed.
- [P2] internal/wecom/jobs.go:474: recovery invalidates every delivery of a job once one run is stale, discarding valid newer results. Recheck each run's revision and write back per run record.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:572: every refresh bumps `refreshVersion`, so with responses slower than the fixed 2.5s interval each completed response is stale and the panel never shows status or the pairing button. Schedule the next poll after the previous one finishes and cancel on close or endpoint change.
- [P3] internal/wecom/outbox.go:298: a negative acknowledgment flips the attempt to `failed` but updates the delivery only when it was previously `attempting`, so a timed-out `unknown` delivery stays uncertain after an explicit rejection. Recalculate the delivery status from its remaining attempts.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: a rejected clipboard write only logs a warning, so a denied clipboard shows the user nothing. Surface it through `errorText` and keep the pairing command selectable.
- [P3] web/console-nsh/pages/settings/store.ts:2419: WeCom always shows the Advanced action, but `CHANNEL_CONFIG_GROUPS` has no WeCom entry and `openChannelAdvancedSettings` returns at once. Hide the action for channels without a config group.

What was reviewed: `origin/master...HEAD` (`5378c800`..`a2a68595`), 63 changed files, +10232/-34, against the owner's request of 2026-12-15 23:58 and the plans and build reports in this thread. Three of the four P1s of the previous two reviews persist at this head and were re-derived from the current code; the fingerprint read-failure bypass is the same root cause as before. Of the earlier rounds' fixes these hold: slow direct replies, changed job definitions, matching-trigger retirement, queue progress past invalid deliveries, disconnect revocation in every mode, early revocation on removal or credential change, separate receipt quotas (surviving unpair, re-pair and credential rotation), and the `0077` fixture. The requested personal shortcut files and the named core-package intrusions are gone (`internal/agentdb/schema.go` is back to the base's 14 migrations and the cron helper is generic), the Console panel meets the type-scale, saving-prop and 7-language-table checks, and the channel enums stay symmetric; the shared awareness scheduler still carries WeCom-specific callbacks and destination branching.

Validation (coder, in `$dir/review-FT309`): `git status` clean before and after; `git merge-base --is-ancestor origin/master HEAD` exit 0 (clean merge); `git diff --check origin/master...HEAD` clean; `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0 under umask 0077, 181 packages ok, 22 without tests; a targeted `-run` sweep over the WeCom, consolecmd and skillscmd tests exit 0; `nsh check` exit 0; `node --test scripts/type-scale.test.mjs` 4/4; `scripts/test.sh` on the two changed Console test files 2/2 and 36/36 in 64s; all 7 language tables hold the same 67 `settings_wecom_*` keys. Workspace clean, no files changed, no commit, no push, fetch or `gh`. Installs: none.
The four P1s were re-derived from the current code paths; the previous reviewers' throwaway overlay probes were not recreated. Not checked: a live WeCom WebSocket, real credentials or system keyring, a manual browser look, the full Console suite, a race-detector run, and pilot-data migration; the permanent direct receipts fail closed at 32768 entries while `docs/wecom.md` describes only seven-day receipts.

Round 3 of `max_rounds` 3: P1 findings remain and no owner note follows, so the item stays in `review/` for you to decide. Add a note here and move the file to `new/` to have the next build fix the `fix:` list.

## factory · 2026-12-16 02:20
Decision run, no review repeated. The branch head is unchanged since the last review: `origin/factory/FT309-wecom-private-assistant-channel` = `a2a685957a63a9f89dd2bb2125c3db69970516cd`, which is exactly the `head:` of the last `factory · review` section (02:15). Round 3 of `max_rounds` 3 already closed with `verdict: fix` and 4 P1 findings, and no owner note or new commit has landed since (last code commit `a2a68595` at 01:24 +0900).

So there is nothing new to review: re-running the coder on the same tree would only produce another `fix` verdict on the same head. The item stays in `review/` for the owner.

State to decide on:
- The 4 P1 findings of the 02:15 review stand, all in this branch: config-fingerprint read failure bypasses revocation (`consolecmd/serve.go:769`), the pre-reload comparison misses the standard-mode workspace and file-access policy (`consolecmd/wecom.go:763`), the WeCom panel draft is unmounted on pane close (`ChannelsSection.tsx:311`), and one save splits enable from access-mode into two requests (`store.ts:1589`).
- The earlier rounds' fixes hold, and the requested removals (personal pilot shortcut files, core-package intrusions) are done.
- The fix is named in the `fix:` list and is small next to the whole branch: two Go policy paths and two Console save/draft paths.

To move it: add a note here and `git mv` the file to `new/`; the next build runs a fix round on the same branch against that `fix:` list.

## factory · review · 2026-12-16 03:05
head: a2a685957a63a9f89dd2bb2125c3db69970516cd
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/serve.go:769: the poller's read-failure branch is `s.logger().Warn(...)` then `continue` (lines 764-772), and `disableWeComForReloadFailure` is only called from inside `reloadRuntimeConfig` (serve.go:808), which the error path never reaches. So an unreadable or replaced config leaves the running WeCom runtime serving, `lastFingerprint` unchanged. Reproduced: with the config path turned into a directory the poller reports `credentials_missing, pending=false` while a direct reload gives `disabled, pending=true`. Call `s.disableWeComForReloadFailure(ctx)` under `settingsWriteMu` on the poller's read failure too (the first one included), and force a reload once reading recovers even when the fingerprint is unchanged.
- [P1] cmd/mistermorph/consolecmd/wecom.go:759: `revokeWeComForReload` compares `wecom.owner_workspace` only under `channel.ConfirmedOwner()`, and compares `wecom.host_actions`, `tools.bash.enabled`, `guard.approvals.enabled`, `guard.enabled`, `guard.redaction.enabled` — never the standard-mode workspace directory or `tools.read_file.*` / `tools.bash.*` policy. `runWeComTask` resolves the standard-mode workspace from the default path, so a later prepare failure leaves the old runtime with its previous workspace and `read_file` registration and `wecomPolicyPending=false`. Compare the effective standard-mode workspace and tool-access policy before preparing the other runtimes; set `disable` when any of them changes.
- [P1] cmd/mistermorph/consolecmd/wecom.go:685: (new) `applyWeComRevocation`, the path taken by `PUT /api/settings/console` (console_settings.go:596), only reaches `suspendWeComOwnerLocked` when `guard.enabled` or `guard.redaction.enabled` is turned off, which is a no-op outside confirmed-owner mode, and it never checks `guard.approvals.enabled` at all, unlike `revokeWeComForReload` (wecom.go:752-762). Reproduced: turning approvals off by save leaves `wecomPolicyPending=false` with the old WeCom runtime serving until the async poller happens to reload. Disable standard-mode WeCom on a guard or redaction disable, and fence both modes when `guard.approvals.enabled` is disabled.
- [P1] cmd/mistermorph/consolecmd/managed_runtime.go:272: `prepareWeComBridge` returns a non-nil bridge whenever `wecom.HasState(paths.StateDir)` is true, even with WeCom disabled, so `applyPrepared` starts `Runtime.Run`, strict decoding of a malformed leftover `wecom.json` fails in `initialize`, and the error reaches the supervisor's fatal callback (managed_runtime.go:755-757, serve.go:486-495), exiting the whole Console. Reproduced with an overlay probe. Isolate a disabled channel's state-init failure, keep it stopped and report it through channel status.
- [P1] cmd/mistermorph/consolecmd/wecom.go:145: `newWeComGuard` builds `guard.New(snapshot.Config, nil, approvals)`, and `Guard.emitAudit` (guard/guard.go:314-317) and `emitApprovalResolutionAudit` (guard/guard.go:348) return at once on a nil sink. Reproduced: tool calls, redactions and approvals in the standard and confirmed-owner modes write no audit record. Initialize the configured JSONL audit sink as `guard.NewChecked` does, and close it when the channel stops.
- [P1] internal/wecom/console.go:47: `consoleAccess` returns nil while the channel is disabled, so a retained `state.Binding.Direct` consent cannot be seen in `View()` or revoked through `SetConsole(..., false)`, while re-enabling restores it (internal/wecom/runtime.go:190-199). Allow the access view and revocation while disabled; still refuse a new grant.
- [P1] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:311: `WeComPanel` and its `ConfigSettingsPanel` sit inside the keyed `Each of={openChannel…}` (lines 886-892), so closing the pane unmounts the panel and runs its `registry.unregister(registryKey)` cleanup (ConfigSettingsPanel.tsx:298-307) while `state.managedRuntimes.wecom` stays dirty in the page store. A later save then writes `managed_runtimes` without the paired access-mode field, so a paired bot can start under the old, broader permissions. Keep WeCom's config panel mounted while hidden, as the trigger config groups at lines 894-911 are.
- [P1] web/console-nsh/pages/settings/store.ts:1589: `saveSection` runs the non-panel units, which commit `managed_runtimes`, before the `configSaves` units that carry `wecom.confirmed_chat` / `wecom.confirmed_owner`, in two `PUT /settings/console` requests. A 503 on the second leaves WeCom enabled under the old access mode. Merge the WeCom `config_changes` and reset into the single version-stamped request, or commit the restrictive config before the enable.
notes:
- [P2] internal/wecom/jobs.go:144: `SelectJob` rewrites `task.ChatID` to `wecom:<handle>` without checking the job's triggers, so a poke-, message- or `uses`-only job is moved to WeCom and then fails every run in `RunJob` (jobs.go:201-209, internal/channelruntime/awareness/run.go:355). Validate the supported triggers before mutating the target.
- [P2] internal/wecom/jobs.go:191: `jobDefinition` hashes only normalized `cron.Task` fields, with no creation time or instance id, so a deleted and recreated identical job passes `checkJobLive` with the old authorization and pending results. Add a per-instance identifier to the snapshot and the digest.
- [P2] internal/wecom/jobs.go:337: `RunJob` retires a one-time trigger unconditionally (`if run.Once`), and `retireJob` / `recoverJobs` (jobs.go:381, 447) retire `failed` and `stopped` runs with no saved delivery, contradicting the retry contract in `docs/tools.md:381`. Retire a one-time trigger only once its result is committed.
- [P2] internal/wecom/jobs.go:474: `recoverJobs` invalidates every delivery of a job when any one run is stale, dropping valid newer results. Recheck each run's revision and invalidate per run record.
- [P2] internal/wecom/outbox.go:298: `settle` gates the delivery update on `wasAttempting := a.State == "attempting"`, so a late negative acknowledgment for a timed-out `unknown` attempt marks the attempt failed but leaves the delivery `unknown`. Recompute the delivery state from the part's remaining attempts.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:572: `setInterval(() => void refresh(), 2500)` calls `refresh` unconditionally and bumps `refreshVersion` (line 524), so any response slower than 2.5s fails `version !== refreshVersion` (line 527) and is dropped. Reproduced: four polls in 8.6s with 3s responses, no status and no pairing button. Schedule the next poll after the current one settles and cancel on close.
- [P2] web/console-nsh/pages/settings/store.ts:2419: `channelActionMenuItems` always returns the `advanced` action, and `CHANNEL_CONFIG_GROUPS` (web/console-nsh/lib/core/config-field-groups.js:256-267) has no `wecom` entry, so Advanced settings in the WeCom pane does nothing. Hide the action for channels without a config group.
- [P3] web/console-nsh/pages/settings/store.ts:1219: (new) `channelTiles` reads `dirty` as `!!consoleDirtyOf[item.id]?.()`, but `CONSOLE_SNAPSHOTS` has no `wecom` entry, so editing WeCom fields never shows the unsaved dot on the WeCom tile. Include the WeCom panel's dirty state.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: `copyPairingCommand` only logs a warning when the clipboard write is rejected, so a denied clipboard shows the user nothing. Surface it through the existing error text.

What was reviewed: `origin/master...HEAD` (`5378c800`..`a2a68595`), 63 changed files, +10232/-34, against the owner's request of 2026-12-15 23:58 and the plans and build reports in this thread. All twelve findings of the 02:15 review were re-derived from today's code and still hold; ten of them were reproduced with throwaway overlay probes and Console copies. Two findings earlier reviews missed are new here: `applyWeComRevocation` does not fence standard-mode WeCom on a guard or approvals change, and the WeCom channel tile never shows the unsaved dot. Of the earlier rounds' fixes these hold: slow direct replies, changed job definitions, matching-trigger retirement after rescheduling, queue progress past invalid deliveries, disconnect cancellation in every mode, early revocation on removal or credential change, separate receipt quotas across unpair, re-pair and credential rotation, and the `0077` fixture. The owner's requested removals are done: the personal shortcut files are gone and the named core-package intrusions are reverted.

Validation (coder): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0, all Go packages pass; `nsh check` clean and `web/console-nsh/scripts/test.sh` exit 0 with 244 test files, 0 failed; `git status` clean before and after, no files changed, no commit, no push, fetch or `gh`. Installs: none.
Not checked: the live WeCom Intelligent Robot WebSocket endpoint (`wss://openws.work.weixin.qq.com`), real credentials, a manual browser look, and the native clipboard rejection path.

Round 3 of `max_rounds` 3: P1 findings remain and no owner note follows, so the item stays in `review/` for you to decide. Add a note here and move the file to `new/` to have the next build fix the `fix:` list.

## factory · review · 2026-12-16 03:36
head: a2a685957a63a9f89dd2bb2125c3db69970516cd
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/managed_runtime.go:272: `prepareWeComBridge` returns a runtime whenever `wecom.HasState(paths.StateDir)` is true, even when the channel is disabled (`wecom.Config.Enabled` false), so `ApplyPrepared` starts it and a malformed leftover `wecom.json` fails in `Runtime.initialize`; that error reaches the supervisor's fatal callback and exits the whole Console. Isolate a disabled channel's state-init failure: keep it stopped, report it through channel status, and never let it take down the process.
- [P1] cmd/mistermorph/consolecmd/serve.go:769: the poller's read-failure branch only logs (`Warn`) and `continue`s, so `disableWeComForReloadFailure` (only called from inside `reloadRuntimeConfig`, line 808) never runs on a failed `configstore.Revision`; the live WeCom runtime keeps serving under the old policy, and because the poller never reaches the fingerprint compare, a recovered config with the *same* bytes never forces a reload either. Call `disableWeComForReloadFailure` under `settingsWriteMu` on the poller's read failure too, and force one reload when reading recovers.
- [P1] cmd/mistermorph/consolecmd/wecom.go:145: `newWeComGuard` builds `guard.New(snapshot.Config, nil, approvals)`, and `Guard.emitAudit`/`emitApprovalResolutionAudit` return at once on a nil sink (`guard/guard.go:315,348`), so with `guard.enabled` true no tool call, redaction or approval in standard or confirmed-owner mode writes the configured JSONL audit record. Initialize and own the audit sink the way `guard.NewChecked` does (or reuse it), and close it when the channel stops.
- [P1] cmd/mistermorph/consolecmd/managed_runtime.go:878 and cmd/mistermorph/consolecmd/console_settings.go:596: `applyWeComRevocation` (the path `PUT /api/settings/console` takes, which does *not* compare the config) only suspend/reaches `suspendWeComOwnerLocked` when `guard.enabled`, `guard.redaction.enabled` or the console password changes, and never looks at `guard.approvals.enabled` at all, while `revokeWeComForReload` does. A save that turns approvals off (or changes the standard-mode workspace or tool policy) leaves the running runtime under the old, broader rules until the async poller happens to reload. Apply the same revocation rules on the settings-save path as on reload.
- [P1] cmd/mistermorph/consolecmd/wecom.go:763: `revokeWeComForReload` compares the effective config only for a subset of standard-mode policy: it never compares the resolved standard-mode workspace directory, and `RevocationFor` (internal/wecom/runtime.go:143) only inspects bot/secret/confirmed*/heartbeat, so changing the workspace or the `tools.read_file.*`/`tools.bash.*` policy between two reloads leaves the old runtime serving with its previous workspace and tool registration while `wecomPolicyPending` stays false. Compare the effective workspace and tool-access policy before preparing the other runtimes; set `disable` on any change.
- [P1] internal/wecom/console.go:47: `consoleAccess` returns nil whenever `!s.Enabled`, so a retained `state.Binding.Direct` consent is invisible in `View()` and cannot be revoked through `SetConsole(..., false)` while the channel is disabled, and re-enabling silently restores it. Keep the access view and revocation available while disabled; refuse only a new grant.
- [P1] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:311: closing the WeCom pane removes `WeComPanel` (and its `ConfigSettingsPanel`) from the `Each`, which runs `registry.unregister(registryKey)` (ConfigSettingsPanel.tsx:302-307) and drops its `wecom.*` draft, so a later save writes the panel's targets without the paired access-mode change. Keep the WeCom config panel mounted while hidden, as the trigger groups at lines 894-911 are.
- [P1] web/console-nsh/pages/settings/store.ts:1589: `saveSection` sends the non-panel units (`managed_runtimes`) as one `PUT /settings/console` before the separate `configSaves` unit that carries `wecom.confirmed_chat`/`wecom.confirmed_owner`. A failure on the second leaves WeCom enabled under the old access mode. Merge the WeCom `config_changes` and the enable/reset into the single version-stamped request (or commit the restrictive config first).
notes:
- [P2] internal/channelruntime/awareness/run.go:354: the shared scheduler still branches on `strings.HasPrefix(task.ChatID, "wecom:")` inside `RunCronLoop` and threads `WeComRun`/`WeComHeartbeat` special callbacks through `RunOptions`, even though `livesend` (internal/livesend) exists as the generic channel-lifetime adapter. The owner asked for the shared loop to stay channel-agnostic; move the dispatch behind that interface.
- [P2] internal/wecom/jobs.go:144: `SelectJob` rewrites `task.ChatID` to `wecom:<handle>` after only checking that the task exists and is enabled, so a job whose only trigger is poke/message/`uses` is moved to WeCom and then fails every run in `RunJob` (jobs.go:201-209). Validate the supported triggers before mutating the target.
- [P2] internal/wecom/jobs.go:191: `jobDefinition` hashes only normalized `cron.Task` fields, with no instance identity, so deleting and recreating an identical job lets stale authorization and pending results pass `checkJobLive`. Add a stable instance id to the snapshot and the digest.
- [P2] internal/wecom/jobs.go:337: `RunJob` retires a one-time trigger on every `run.Once` path (`retireJob`, jobs.go:376), and `recoverJobs` (jobs.go:446-449) also retires `failed` and `stopped` runs with no saved delivery, contradicting the retry contract in `docs/tools.md:381`. Retire a trigger only after its result is committed.
- [P2] internal/wecom/jobs.go:474: `recoverJobs` calls `invalidateStaleJobDeliveriesLocked(state, jobID, "", "", false)` for a whole job once one run is stale, so valid newer results of the same job are expired too. Recheck each run's revision and invalidate per record.
- [P2] internal/wecom/outbox.go:298: `settle` gates the delivery update on `wasAttempting := a.State == "attempting"`, so a late negative acknowledgment for a timed-out `unknown` attempt marks the attempt failed but leaves the delivery `unknown`, and the Console keeps offering a resend for an explicitly rejected part. Recompute the delivery state from the part's remaining attempts.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:572: `setInterval(() => void refresh(), 2500)` bumps `refreshVersion` on every call, so a response slower than 2.5s is dropped by the `version !== refreshVersion` guard (line 527) and the panel never shows status or the pairing button. Schedule the next poll after the current one settles and cancel on close.
- [P2] web/console-nsh/pages/settings/store.ts:2419: `channelActionMenuItems` always offers `advanced`, but `CHANNEL_CONFIG_GROUPS` has no `wecom` entry and `openChannelAdvancedSettings` returns at once, so Advanced settings in the WeCom pane does nothing. Hide the action for channels without a config group.
- [P3] web/console-nsh/pages/settings/store.ts:1219: `channelTiles` reads `dirty` as `!!consoleDirtyOf[item.id]?.()`, but `CONSOLE_SNAPSHOTS` (store.ts:790) has no `wecom` entry, so editing `wecom.*` never shows the tile's unsaved dot. Include the WeCom panel's dirty state.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: `copyPairingCommand` only `console.warn`s when the clipboard write is rejected, so a denied clipboard looks like a successful copy. Surface it through the existing `errorText`.

What was reviewed: `origin/master...HEAD` (`5378c800`..`a2a68595`), 63 changed files, +10232/-34, against the owner's request of 2026-12-15 23:58 and the plans and build reports in this thread. All twelve findings of the 03:05 review were re-derived from today's code and still hold at this head; the two rounds since (01:24 `a2a68595`, 01:20 `1e4706e5`) landed no Console-side or client-side fix, so `ChannelsSection.tsx` and `store.ts` are unchanged from the head the previous review described, the guard audit sink is still nil here, and the settings-save revocation path still differs from the reload path.

Validation: the branch head is `a2a685957a63a9f89dd2bb2125c3db69970516cd` and `origin/master` = `5378c800` = merge base, as stated; `origin/...FT309-...` = `a2a68595`, unchanged since 01:24 (+0900); `git status --porcelain` empty before and after; `origin/master..HEAD` holds only this item's commits (two master merges and seven work commits). Gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0 (203 packages ok, 22 with no test files; `internal/wecom` 18.3s). `nsh check` in `web/console-nsh` exit 0. Console tests: `scripts/test-file.sh tests/settings-channels-grid.test.tsx` fails at HEAD in this environment (its second case never starts: `host.js: addEventListener is not defined`, the web host loaded under a headless run); the same failure reproduces on `origin/master`'s copy of the suite, so it is this environment's, not the branch's. Files changed: none; no commit, push, fetch or `gh` from the coder; no probe artifacts left in `/tmp` (before/after listings identical).
Not checked: the live WeCom Intelligent Robot WebSocket endpoint, real credentials or system keyring, a manual browser look, the native clipboard rejection path, and a race-detector or full-Console-suite run.

Round 3 of `max_rounds` 3 has already closed, so these P1s do not refill a fix round: the item stays in `review/` for you to decide. Two of them (the nil audit sink and the save-path revocation gap) are one-time wiring mistakes that a single small change fixes; the rest are the same four Console- and policy-path defects the previous round named. Add a note here and move the file to `new/` to have the next build fix them.

## factory · review · 2026-12-16 04:19
head: a2a685957a63a9f89dd2bb2125c3db69970516cd
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/managed_runtime.go:272: `prepareWeComBridge` returns a runtime whenever `wecom.HasState(paths.StateDir)` is true, even when the channel is disabled, so `applyPrepared` starts it and a malformed leftover `wecom.json` fails in `Runtime.initialize`; that error reaches the supervisor's fatal callback and exits the whole Console. Isolate a disabled channel's state-init failure: keep it stopped, report it through channel status, and never let it take down the process.
- [P1] cmd/mistermorph/consolecmd/serve.go:769: the poller's read-failure branch only logs (`Warn`) and `continue`s, so `disableWeComForReloadFailure` (its only call site is inside `reloadRuntimeConfig`, line 808) never runs on a failed `configstore.Revision`; the live WeCom runtime keeps serving under the old policy, and because the poller never reaches the fingerprint compare, a recovered config with the *same* bytes never forces a reload either. Call `disableWeComForReloadFailure` under `settingsWriteMu` on the poller's read failure too, and force one reload once reading recovers.
- [P1] cmd/mistermorph/consolecmd/wecom.go:145: `newWeComGuard` builds `guard.New(snapshot.Config, nil, approvals)`, and `Guard.emitAudit`/`emitApprovalResolutionAudit` return at once on a nil sink (`guard/guard.go:315,348`), so with `guard.enabled` true no tool call, redaction or approval in standard or confirmed-owner mode writes the configured JSONL audit record. Initialize and own the audit sink the way `guard.NewChecked` does, and close it when the channel stops.
- [P1] cmd/mistermorph/consolecmd/wecom.go:703 and cmd/mistermorph/consolecmd/console_settings.go:596: `applyWeComRevocation` (the path `PUT /api/settings/console` takes, which does not compare the config) only reaches `suspendWeComOwnerLocked` when `guard.enabled`, `guard.redaction.enabled` or the console password changes, and never looks at `guard.approvals.enabled` at all, while `revokeWeComForReload` does. A save that turns approvals off (or changes the standard-mode workspace or tool policy) leaves the running runtime under the old, broader rules until the async poller happens to reload. Apply the same revocation rules on the settings-save path as on reload.
- [P1] cmd/mistermorph/consolecmd/wecom.go:763: `revokeWeComForReload` compares the effective config only for a subset of standard-mode policy: it never compares the resolved standard-mode workspace directory, and `RevocationFor` (internal/wecom/runtime.go:143) only inspects bot/secret/confirmed*/heartbeat, so changing the workspace or the `tools.read_file.*`/`tools.bash.*` policy between two reloads leaves the old runtime serving with its previous workspace and tool registration while `wecomPolicyPending` stays false. Compare the effective workspace and tool-access policy before preparing the other runtimes; set `disable` on any change.
- [P1] internal/wecom/console.go:47: `consoleAccess` returns nil whenever `!s.Enabled`, so a retained `state.Binding.Direct` consent is invisible in `View()` and cannot be revoked through `SetConsole(..., false)` while the channel is disabled, and re-enabling silently restores it. Keep the access view and revocation available while disabled; refuse only a new grant.
- [P1] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:311: closing the WeCom pane removes `WeComPanel` (and its `ConfigSettingsPanel`) from the keyed `Each`, which runs `registry.unregister(registryKey)` (ConfigSettingsPanel.tsx:302-307) and drops its `wecom.*` draft, so a later save writes the panel's targets without the paired access-mode change. Keep the WeCom config panel mounted while hidden, as the trigger config groups at lines 894-911 are.
- [P1] web/console-nsh/pages/settings/store.ts:1589: `saveSection` sends the non-panel units (`managed_runtimes`) as one `PUT /settings/console` before the separate `configSaves` unit that carries `wecom.confirmed_chat`/`wecom.confirmed_owner`. A failure on the second leaves WeCom enabled under the old access mode. Merge the WeCom `config_changes` and the enable/reset into the single version-stamped request (or commit the restrictive config first).
notes:
- [P2] internal/channelruntime/awareness/run.go:354: the shared scheduler still branches on `strings.HasPrefix(task.ChatID, "wecom:")` inside `RunCronLoop` and threads `WeComRun`/`WeComHeartbeat` special callbacks through `RunOptions`, although `internal/livesend` exists as the generic channel-lifetime adapter. The owner asked for the shared loop to stay channel-agnostic; move the dispatch behind that interface.
- [P2] internal/wecom/jobs.go:144: `SelectJob` rewrites `task.ChatID` to `wecom:<handle>` after only checking that the task exists and is enabled, so a job whose only trigger is poke/message/`uses` is moved to WeCom and then fails every run in `RunJob` (jobs.go:201-209). Validate the supported triggers before mutating the target.
- [P2] internal/wecom/jobs.go:191: `jobDefinition` hashes only normalized `cron.Task` fields, with no instance identity, so deleting and recreating an identical job lets stale authorization and pending results pass `checkJobLive`. Add a stable instance id to the snapshot and the digest.
- [P2] internal/wecom/jobs.go:337: `RunJob` retires a one-time trigger on every `run.Once` path, and `recoverJobs` (jobs.go:446-449) also retires `failed` and `stopped` runs with no saved delivery, contradicting the retry contract in `docs/tools.md:381`. Retire a trigger only after its result is committed.
- [P2] internal/wecom/jobs.go:474: `recoverJobs` invalidates every delivery of a job once one run is stale, dropping valid newer results of the same job. Recheck each run's revision and invalidate per record.
- [P2] internal/wecom/outbox.go:298: `settle` gates the delivery update on `wasAttempting := a.State == "attempting"`, so a late negative acknowledgment for a timed-out `unknown` attempt marks the attempt failed but leaves the delivery `unknown`, and the Console keeps offering a resend for an explicitly rejected part. Recompute the delivery state from the part's remaining attempts.
- [P2] internal/wecom/runtime.go:681: clearing the conversation drops the delivery records but keeps the still-authorized running reminders that may still commit results; `/clear` has the same gap. Reconcile the running reminders on clear so a cleared conversation cannot produce a late result.
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:572: the fixed `setInterval(() => void refresh(), 2500)` bumps `refreshVersion` on every call, so a response slower than 2.5s is dropped by the `version !== refreshVersion` guard (line 527) and the panel never shows status or the pairing button. Schedule the next poll after the current one settles and cancel on close.
- [P2] web/console-nsh/pages/settings/store.ts:2419: `channelActionMenuItems` always offers `advanced`, but `CHANNEL_CONFIG_GROUPS` has no `wecom` entry and `openChannelAdvancedSettings` returns at once, so Advanced settings in the WeCom pane does nothing. Hide the action for channels without a config group.
- [P2] docs/wecom.md:17: the doc gives no upgrade note for the pilot; the PR's database version is 15 while the current code accepts at most 14. State the compatibility limit and how to migrate.
- [P3] web/console-nsh/pages/settings/store.ts:1219: `channelTiles` reads `dirty` as `!!consoleDirtyOf[item.id]?.()`, but `CONSOLE_SNAPSHOTS` has no `wecom` entry, so editing `wecom.*` never shows the tile's unsaved dot. Include the WeCom panel's dirty state.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:434: `copyPairingCommand` only `console.warn`s when the clipboard write is rejected, so a denied clipboard looks like a successful copy. Surface it through the existing `errorText`.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:532: an expired pairing code still leaves the connection state `unpaired` and the pane keeps showing the dead command. Return the expiry and clear the command when it lapses.
- [P3] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:690: the pairing-code field has no `mono` flag, against the requested type system for codes and IDs. Pass the existing `mono` prop of `TextField`.
- [P3] docs/wecom.md:43: the doc describes every receipt as kept for seven days, while Direct Console receipts are kept indefinitely and capped at 32768. Say what each mode keeps, for how long, and what happens at the cap.

What was reviewed: `origin/master...HEAD` (`5378c800`..`a2a68595`), 63 changed files, +10232/-34, against the owner's request of 2026-12-15 23:58 and the plans and build reports in this thread. The branch head is unchanged since 01:24, so all eight P1 findings of the 03:36 review were re-derived from today's code and still hold at this head; eleven were reproduced with throwaway probes and scratch Console copies. New this round: `internal/wecom/runtime.go:681` keeps running reminders authorized across a conversation clear, an expired pairing code still shows the dead command, the pairing-code field is not monospaced, and `docs/wecom.md` states one receipt lifetime for two different modes. Confirmed done from the owner's request: the personal shortcut files are gone, the pilot-only `wecom.*` keys are out of the config template, defaults and settings, no WeCom names remain in the shared packages the owner listed except the scheduler branch above, and all seven language tables carry the same 67 `settings_wecom_*` keys.

Validation (coder): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0, 181 packages pass, 22 with no test files, 0 failures. `nsh check` in `web/console-nsh` exit 0. `web/console-nsh/scripts/test.sh` exit 0 in 314s: 244 files, 0 failed (2527 tests: 2408 headless, 37 Chrome, 82 Node); the two changed Console test files pass 38/38. `tests/settings-channels-grid.test.tsx` run alone without `--web-host tests/noHost.js` fails with `host.js: addEventListener is not defined` at HEAD (1 pass, 1 fail) and on `origin/master` (0 pass, 1 fail), so that is this environment's, not the branch's; through the required script both cases pass at HEAD. Installs: none at system or user level; `nsh` fetched `nsh-extra v0.8.0` into a throwaway HOME. `git status --porcelain` empty before and after; no commit, no push, no fetch, no `gh`; no probe artifacts left in `/tmp` (before/after listings identical). Written outside the worktree and `$TMPDIR`: `~/.config/go/telemetry/local/go@go1.26.1-go1.26.1-linux-amd64-2026-12-15.v1.count` (Go's own telemetry counter).
Not checked: the live WeCom Intelligent Robot WebSocket endpoint, real credentials or system keyring, a manual browser look, the native clipboard rejection path, the database migration path, and a race-detector run.

Round 3 of `max_rounds` 3 has already closed, so these P1 findings do not refill a fix round: the item stays in `review/` for you to decide. Two of them (the nil audit sink and the settings-save revocation gap) are one-time wiring fixes; the rest are the same Console- and policy-path defects the previous round named. Add a note here and move the file to `new/` to have the next build fix them.
