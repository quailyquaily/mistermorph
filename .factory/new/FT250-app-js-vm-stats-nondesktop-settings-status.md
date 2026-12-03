# App JS VM usage card on non-desktop, moved to Settings › Status

## lyric · 2026-12-03 13:53
(Written by the manager from the owner's words in a Console session, 2026-12-03.)

FT249 shipped the desktop app's own JS VM card. Today it is **desktop-only** and lives in the
`Runtime` section. Two changes:

1. **Platform.** The card must be visible and usable on non-desktop too: the mobile app
   (`web/console-nsh` inside the Android/iOS host) and the browser, not just the desktop.
   It is no longer desktop-only.
2. **Location.** The card must leave `Runtime` (section id `runtime`) and move to
   **Settings › Status**.

Correction to note: the owner first said "system - Status", then corrected it to
"settings - Status". Resolve which section that is and mount the card there, without confusing it
with `SystemSection.tsx`'s "System".

### Where the section actually is (checked against `origin/master`)

The section **id** is `runtime`, but its **displayed title** key is `settings_status_title`
("Status" / "状态" / "ステータス" / …). It is built in `web/console-nsh/pages/settings/store.ts` as
`{ id: "runtime", group: "server", icon: "PhPulse", title: t("settings_status_title"), saveKind: "" }`,
and its panel is `RuntimePanel.tsx` (`SECTIONS["runtime"] = () => <RuntimePanel />` in `SettingsPage.tsx`).
So "Settings › Status" today is the section whose id is `runtime`.

There is a **separate** section `system` (`SystemSection.tsx`, title key `settings_system_title` =
"System"), also group `server`. Status ≠ System. The card goes under Status, not under System.

Gate & data today (FT249):
- `web/console-nsh/lib/platform.ts`: `VmStats`, `hasVmStats() = hosted && isDesktop() && hasFeature("vmStats")`,
  `parseVmStats()`, `watchVm()` (`morph.desktop.vm.watch`) and `vmStats()` (`morph.desktop.vm`, 3 s timeout).
- `web/console-nsh/pages/settings/RuntimePanel.tsx`: an "App JS VM" `SettingsCard` (testID `runtime-vm`),
  shown only when `hasVmStats()`; polls `vmStats()` every 2000 ms while open.
- Hosts: `desktop/nsh/src/host.rs` carries the `vmStats` feature, `morph.desktop.vm` /
  `morph.desktop.vm.watch`, `vm_report()` and `set_vm_monitor()`; `desktop/nsh/src/shell.rs` holds
  `vm_limits()`. The `vmStats` feature is **not** in `lib/mobileHost.ts`'s features (that host lists
  `pickFile`/`saveFile`/`voiceRecord`/`backgroundTaskNotifications`), nor in `host.js`'s (the browser's
  `["pickFile","saveFile","voiceRecord","voicePreview","notifications"]`). So mobileHost/host.js must
  gain the capability for the card to appear off-desktop.

### Acceptance

- On a non-desktop surface, Settings › Status shows the App JS VM card with valid data (not the
  "not measured" placeholder).
- Desktop behaviour does not regress: where the host reports a VM, the card still shows the same
  figures under Status.
- On a host with no VM to report, the card is hidden rather than showing faked or zero figures.

### Files / components to locate

`RuntimePanel.tsx`, `lib/platform.ts`, `lib/mobileHost.ts`, `web/console-nsh/host.js`,
`desktop/nsh/src/host.rs`, `desktop/nsh/src/shell.rs`, and the `runtime_vm*` i18n keys in
`lib/i18n/index.js`. Note any host/bridge capability non-desktop builds must add.

### Regression tests

Update or add under `web/console-nsh/tests/`: the existing `settings-page-runtime-vm.test.tsx` and
`settings-page-sections.test.tsx`.

### Out of scope

Do not change more than the request needs: no VM limit change, no overflow hunt, no agent-side VM
reporting, no unrelated section/card reshuffle.
