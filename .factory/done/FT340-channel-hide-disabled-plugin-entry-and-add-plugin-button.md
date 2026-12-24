---
branch: factory/FT340-channel-hide-disabled-plugin-entry-and-add-plugin-button
round: 1
---
# Channel page: hide disabled plugin entries and remove the add-plugin button

## lyric · 2026-12-23 22:35

morph 的 ui 修正：
关掉了 channel 的 plugin 以后，channel 里不应该依然出现它入口。
并且 channel 页面不应该有一个 add plugin 按钮

Two Console UI fixes on the channel page:

1. When a channel's plugin is turned off / disabled, that plugin's entry point must not appear inside the channel at all — no link, button, or other affordance for it. Absent, not rendered-disabled. When the plugin is enabled, its entry point behaves exactly as today.

2. The channel page must not show an "add plugin" button. Remove that affordance from the channel page entirely.

Reuse the existing source of truth for whether a channel plugin is enabled/disabled to drive the entry's visibility; do not invent a second check that can disagree with it. Do not change plugin enable/disable semantics, the plugin itself, or add-plugin behaviour on any other page — this item only changes what the channel page renders.

Check by hand: plugin disabled (no entry in the channel), plugin enabled (entry present and works), and the channel page in both states (no add-plugin button); add-plugin elsewhere unaffected.

## factory · plan · 2026-12-23 23:11
Behaviour: on Settings > Channels, a JS channel plugin whose PluginItem.enabled === false has no entry at all — no tile in either group, no pane body, no "Run in Console" row, no pane "···" menu item, and a pane already open on it shuts. An enabled plugin (enabled true, or enabled absent — treated as enabled as today) keeps its tile and pane exactly as today. The page's "Add Plugin" button (settings_plugins_add, testID settings-channels-add-plugin) is gone in every state; add-plugin on the Plugins page is untouched.
Design: the single source of truth is the existing channelPlugins list's PluginItem.enabled (the same field PluginsPanel and toolChannels use). store.ts adds enabledChannelPlugins() (channel present and enabled !== false) and routes both channelTiles and findPluginChannel through it, so tiles and pane/managed lookups cannot disagree; channelActionMenuItems returns [] for a plugin id findPluginChannel cannot find, and an effect closes openChannel when it points at a plugin that is gone or disabled. ChannelsSection removes the Add Plugin button block and the now-dead disabled-only re-enable toggle (settings-channel-plugin-enable) from the pane. Invariants: disabled => absent everywhere on this page; enabled => unchanged; unknown/absent enabled => shown, matching the existing `enabled !== false` checks.
Scope: web/console-nsh/pages/settings/store.ts, web/console-nsh/pages/settings/sections/ChannelsSection.tsx, web/console-nsh/tests/settings-plugin-channels.test.tsx. No Go change, no config keys, no i18n change (settings_plugins_add stays for the Plugins page). setPluginChannelEnabled stays in the store (SettingsStore API); its only Channels-page caller was the removed toggle.
Decisions: enabled absent counts as enabled (today's behaviour); the dead disabled toggle is removed rather than kept unreachable; the pane header plugins menu is kept for enabled plugins and guarded away for disabled ones.
Checking: `nsh check`; Console tests via web/console-nsh/scripts/test.sh (updated settings-plugin-channels: no add-plugin button, enabled tile opens without the plugin switch; new cases: disabled plugin has no tile even when listed in managed_runtimes, pane shuts when the plugin is turned off, no add-plugin button with no plugin channels); factory test command `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-23 23:11
Built on `factory/FT340-channel-hide-disabled-plugin-entry-and-add-plugin-button` (0a6955b69): store.ts routes the channel tiles and findPluginChannel through enabledChannelPlugins() (enabled !== false), guards the pane menu, and closes a pane open on a gone/disabled plugin; ChannelsSection drops the Add Plugin button and the disabled-only re-enable toggle. No Go change; no new config keys. Tests: updated/new cases in tests/settings-plugin-channels.test.tsx (disabled tile absent, enabled and enabled-absent tiles present, pane shuts on disable, no add-plugin button with enabled, disabled, or no plugin channels). Decisions: as in the plan. Installs: none beyond pinned dependencies. Verification by the manager after the coder returned without a final report (its full Console suite was still running; one clean commit was present): coder's full `web/console-nsh/scripts/test.sh` run passed (262 files, 0 failed); manager reran `nsh check` (pass), focused test.sh (settings-plugin-channels, settings-channels-grid: 2 files, 0 failed), and the factory test command (pass). Paths written outside the worktree and TMPDIR: /tmp/pwn_morph.err and /tmp/pwn_morph.json appeared during verification and were appended to the build dir's `outside` list; no ft340-named /tmp paths from this build. Not checked by hand in a browser: the UI change was not visually inspected; review should look at the Channels page with a disabled plugin channel installed.

## factory · review · 2026-12-23 23:18
head: 0a6955b6914dce86503edd93523bc5b7d424f589
verdict: pass
notes:
- [P3] web/console-nsh/tests/settings-plugin-channels.test.tsx:173: enabled-absent case verifies the tile shows but does not open the pane; the code uses the same enabledChannelPlugins() filter, so behaviour is correct, coverage is only thinner there.
- [P3] web/console-nsh/tests/settings-plugin-channels.test.tsx:214: the auto-close case checks the menu/managed lookups only after the pane has shut, so it does not independently prove those filters; code inspection confirms both exclude a disabled plugin.
Review (Codex, read-only, no commits): diff origin/master...HEAD touches only the three planned files, no never paths, merges cleanly with origin/master (merge-tree clean, no conflict-fix round needed). Disabled plugin (enabled === false) is absent from both tile groups, pane, Run-in-Console/managed lookup and pane menu via the single enabledChannelPlugins() source (PluginItem.enabled !== false); an open pane shuts on disable; enabled and enabled-absent keep their entry; Add Plugin button and the dead disabled-only re-enable toggle are gone from Channels, Plugins page add/install untouched. Tests run by the reviewer: factory test command pass (178 Go packages); nsh check pass; scripts/test.sh on settings-plugin-channels + settings-channels-grid + settings-plugins: 16/16 pass. Installs: none beyond pinned. Not checked: no hand browser check, full Console suite not rerun by the reviewer (build reported 262 files pass). Paths written outside the worktree/TMPDIR seen around the coder call: /tmp/go1.26.10.linux-amd64.tar.gz, /tmp/go1.26.10.sha256, /tmp/mm-go-bump-test.log (appended to outside; may be from concurrent runs).

## factory · 2026-12-24 10:03
Shipped in the scheduled ship run: merged into `master` at `baa430a8` (merge commit "Merge FT340: Channel page: hide disabled plugin entries and remove the add-plugin button"), released as `v0.3.213` together with FT341. Tests on merged base: `nsh check` pass; `scripts/test.sh` on tests/settings-plugin-channels.test.tsx and tests/settings-channels-grid.test.tsx: 2 files, 0 failed; factory test command pass on the merged base. No linked issue or PR to close. Branch deletion is not enabled in `ship` actions, so `factory/FT340-channel-hide-disabled-plugin-entry-and-add-plugin-button` was not deleted. Moved to `done/`.
