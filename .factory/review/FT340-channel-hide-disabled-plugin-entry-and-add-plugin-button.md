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
