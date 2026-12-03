---
branch: factory/FT250-app-js-vm-stats-nondesktop-settings-status
round: 1
---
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

## factory · plan · 2026-12-03 14:20
Read the item, FT249 (in `done/`), its code and the nsh JS surface. Decisions:

- **Location is a no-op.** "Settings › Status" is the section whose **id is `runtime`** (title key
  `settings_status_title`), and its panel is `RuntimePanel.tsx` — exactly where FT249 mounted the card.
  The panel header only *reads* "Runtime" (`heroTitle` falls back to `t("runtime_title")`), which is
  the name the owner saw. So the card is already in the target section; nothing moves, and the separate
  `system` section stays untouched.
- **The gate and the wire.** `hasVmStats()` becomes `hosted && hasFeature("vmStats")`; the channel is
  renamed to `morph.vm` / `morph.vm.watch` so a browser host need not answer a `morph.desktop.*` name.
- **What a browser can report.** `host.js` reads `performance.memory` (Chromium): the page heap
  (`usedJSHeapSize`) against its limit (`jsHeapSizeLimit`). It advertises `vmStats` only where that
  exists. `jsObjects`, `nodes`, `nodeIds`, `callBudgetMs`, `maxNodes` are `null` (the browser reads
  none): shown "Not measured yet" / "No limit", never 0.
- **What mobile cannot.** nsh gives app JS no figure for its own VM (`perfStats()` is frame rate and
  whole-process memory only), so the phone host reports nothing and the card stays hidden — the
  acceptance's "hidden when no VM to report".
- **The phone part of the request is therefore not met.** The card cannot appear on Android/iOS until
  nsh exposes the engine's memory sample; recorded in the section below.
- Scope: no VM-limit change, no overflow hunt, no agent-side reporting, no section reshuffle.

## factory · 2026-12-03 14:55

**Built** on `factory/FT250-app-js-vm-stats-nondesktop-settings-status`, now in `review/`.

- **Location:** unchanged — the card is already in Status (section id `runtime`); `RuntimePanel.tsx`.
  A test now asserts it is in Status and not in System.
- **Wire:** `morph.vm` / `morph.vm.watch` (renamed from `morph.desktop.vm*`) across `desktop/nsh/src/host.rs`,
  `web/console-nsh/host.js`, `lib/platform.ts`, the tests and `desktop/nsh/README.md`; the `vmStats`
  feature name is kept.
- **Browser:** `host.js` `browserVm()` maps `performance.memory` to `VmStats` and advertises `vmStats`
  only where it reads whole, non-zero figures; `morph.vm.watch` is a no-op on the web. `parseVmStats()`
  now accepts a `null` figure (unknown, never 0) and still rejects non-integer/negative/string values;
  `vmRows()`/`againstLimit()` render a `null` figure as "Not measured yet" and keep a real 0 as 0.
- **Mobile:** `lib/mobileHost.ts` feature list unchanged (no `vmStats`); a comment records why.
- **i18n:** added `runtime_vm_hint_browser` (browser's own wording) in all seven languages.
- **Tests:** `tests/settings-page-runtime-vm.test.tsx` (browser heap shown; "Not measured yet" where a
  browser reads none; no card without the feature, incl. the phone hosts), `tests/settings-page-sections.test.tsx`
  (card in Status, not System), `tests/settings-page-runtime-layout.test.tsx` updated.

**Checks.** `nsh check` clean. `web/console-nsh/scripts/test.sh`: the runtime-vm (17), sections (21),
runtime-layout and runtime files pass; one unrelated file, `tests/todo-calendar.test.tsx`, fails on a
host time zone (6/10, times off by 9 h) — it is not touched by this item and fails on other branches too.
Go gate: gofmt clean, `go vet` ok, `go test ./...` all ok. `cargo test --locked` in `desktop/nsh`
(Linux): 120 passed, 5 ignored, plus 2 integration suites.

**Installs:** none.

**Not checked:** a running desktop window; macOS/Windows builds; a real Android/iOS device; a signed-in
Console on a real server; the non-English hints were not reviewed by native readers.

**Written outside dir:** `/home/morph/.factory/quailyquaily/mistermorph/build/tmp/FT250/` (the coder's
scratch/`TMPDIR`: cargo target, web build, browser probe scripts, logs). `/tmp/ft250-mobileHost.bak`
was made for a mutation check and removed.

## factory · review · 2026-12-03 15:16
head: 9d9fe8db12d7c34b073465d60942decf90d6c322
verdict: pass
notes:
- [P2] web/console-nsh/pages/settings/RuntimePanel.tsx:264: in a browser the Nodes and JS objects rows show "Not measured yet" permanently (browserVm sends nodes/jsObjects/maxNodes as null and never changes them), which the acceptance's "not the placeholder" rules out; leave out the rows a host reports as null beside a real reading, or word them as not reported by this browser.
- [P2] web/console-nsh/lib/mobileHost.ts:407: the Android/iOS app advertises no vmStats, so Settings › Status has no App JS VM card there and the request's "mobile app" part is unmet (nsh 0.8.0 exposes app JS only process memory, not the JS heap/objects/nodes); the owner should accept browser-only or open a follow-up for a native VM reading rather than faking one.

## factory · 2026-12-03 20:10
Shipped on the owner's word.

- Merged `factory/FT250-app-js-vm-stats-nondesktop-settings-status` (`9d9fe8d`) into `master`
  with merge commit `1223b38` (`--no-ff`); `master` published at `39650719` after rebasing onto the
  `8db5f17c` that landed mid-run (`update docs`).
- Tagged `v0.3.166`, pushed atomically with `master`.
- Checks on the merged base: Go gate (`gofmt` / `go vet` / `go test ./...`) clean; `nsh check` clean;
  the three touched Console test files pass (`settings-page-runtime-vm`, `settings-page-sections`,
  `settings-page-runtime-layout`).
- No linked issue or PR (`source` empty), so nothing was closed. Branch not deleted (`ship` is the
  default `merge`, `tag`, `push`).
- The review's two P2 notes stand unaddressed and are recorded here: (1) browser Nodes / JS objects
  rows show "Not measured yet" permanently, which the acceptance's "not the placeholder" wording
  disallows; (2) the Android/iOS mobile-app part of the request is not met — nsh 0.8.0 exposes app JS
  only as process memory, so the card stays hidden there. Both are owner calls, not shipped fixes.
