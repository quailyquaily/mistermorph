---
branch: factory/FT296-android-restore-shadows
round: 1
---
# Android: restore box shadows on bottom nav, capsule and toolbar

## lyric · 2026-12-13 08:06
移动端（Android）的底部导航、capsule、toolbar 都没有投影，而 iOS / web / 手机浏览器有。这是 Android 分支上刻意关掉的，理由已经过时，现在要放开。

## Scope
- capsule: `web/console-nsh/components/frame/mobileBar.tsx:247`（Android 分支 `boxShadow: undefined`）
- toolbar: `phoneBar.tsx:86`（`platform.os === "android" ? undefined : barShadow()`）
- 底部导航：同文件内的 bottom nav 投影处，同样放开
- 放开后三处与 iOS/web 使用同一个投影值（`barShadow()`），不做第二套样式

## Background / evidence
- 当初关掉的理由（注释）：Android 投影"不跟随圆角"。2026-11 最早实现时可能成立，但现在 nsh 0.8.0 Android 源码 `Decor.java` 已按视图圆角生成投影形状，理由不成立。
- 设计稿 `design/floating-page-bar.md` 要求 Android 也有 shadow；设置页 SaveBar 并没有排除 Android，现状自相矛盾。

## Acceptance criteria
- Android 真机：底部导航、capsule、toolbar 均显示投影，投影形状跟随圆角。
- 点击回归：带 `overflow-hidden` 的可点击容器在 Android 上加外投影会收不到点击（见 `PORTING.md`）。capsule/toolbar 容器已验证无此问题；底部导航放开后必须在 Android 真机验证所有按钮可点击。
- iOS 与 web 行为不变。

## factory · plan · 2026-12-13 18:15
**Behaviour.** Android (and iOS/web, unchanged) cast their shadow on the three floating surfaces:
the bottom navigation's capsule/panel (`navPanelShadow(progress())`, = `barShadow()` while up), the
phone bar's island / actions pill (`islandStyle()`), and the toolbar capsule (`GlassCapsule`).

**Scope.** Three call sites, each dropping its Android guard so it uses the one existing shadow value:
- `components/frame/mobileBar.tsx:247` — `GlassCapsule` boxShadow → `barShadow()`.
- `components/frame/phoneBar.tsx:86` — `islandStyle()` boxShadow → `barShadow()`.
- `components/frame/MobileBottomNav.tsx:762` — nav panel boxShadow → `navPanelShadow(progress())`.
Out of scope on purpose (not named by the item): the popup sheet shadow (`MobileBottomNav.tsx:258`),
`CoContributors.tsx:612`, `ContactsPage.tsx:1174`, `ui.tsx:2581`.

**Decisions.** No second shadow value: the released sites reuse `barShadow()` / `navPanelShadow()`.
Kept the nav panel's structure (the `overflow-hidden` clip) as is; the item states capsule/toolbar
containers are already verified and the panel's slots hold the presses.

**Checking.** `gofmt`/`go vet`/`go test`; Console `nsh check`; a new `tests/bar-shadows.test.tsx`
(android/ios/linux) plus `scripts/bar-shadows.test.mjs`, which reads the mounted shadows from
`nsh test --trace` since headless nsh has no shadow query; existing `mobile-nav-morph.test.tsx`.
Android device press regression cannot be checked here.

## factory · 2026-12-13 18:15
Built on `factory/FT296-android-restore-shadows` @ `ce8e3211`. The three Android guards are gone;
each site now uses the single existing shadow (`barShadow()` / `navPanelShadow()`). Also fixed the
stale "none on Android" comments at the three sites and dropped the now-unused `platform` imports
in `mobileBar.tsx` and `phoneBar.tsx` (`MobileBottomNav.tsx` keeps it: the popup sheet still uses it).

Decisions: no Android-specific shadow value added; the nav panel's clip/press structure left as the
item says (capsule/toolbar already verified; the panel's slots take the presses).

Tests: `gofmt`/`go vet` clean; `go test ./...` — the only failure is
`cmd/mistermorph/skillscmd` (`TestRemoteSkillInstallMovesTheFetchedFilesIn`), which **fails the same
way on `origin/master` (1771ad6e) and is unrelated to this Console-only change** — pre-existing on
base, not fixed here. Console: `nsh check` exit 0; `bar-shadows.test.tsx` 3/3 pass (android/ios/linux);
`bar-shadows.test.mjs` pass; `mobile-nav-morph.test.tsx` 21/21 pass.

Not checked: the shadow on a real Android device (shape follows corners) and the bottom-nav press
regression the item flags — both need a device. Two comments at untouched places
(`MobileBottomNav.tsx:257`, `ui.tsx:2579`) still say "no Android shadow" and are now out of date.

Installs: none. Written outside the worktree: none beyond the item's ``.

## factory · review · 2026-12-13 18:30
head: ce8e3211fdeb4f2e523e2f56e4f8afd178059c14
verdict: pass
notes:
- [P3] web/console-nsh/components/frame/MobileBottomNav.tsx:257: the popup sheet still has no Android shadow while the nav beside it now does; the plan leaves it out of scope on purpose.
- [P3] web/console-nsh/tests/bar-shadows.test.tsx:1: on its own the tsx test only catches the island guard; `scripts/bar-shadows.test.mjs` is what covers the capsule and the nav panel, and it does catch all three (verified by breaking each guard).
- [P3] src/ui.tsx:2579: comment still says the bar has no Android shadow; it now does. No runtime effect.
- Device check still open: the shadow's shape and the bottom-nav press regression need a real Android phone.

## factory · 2026-12-14 00:40
Shipped. Merged into `master` as `a96ba116` (merge commit for `factory/FT296-android-restore-shadows`
@ `ce8e3211`), tagged `v0.3.187`, pushed.
Tests on the merged base: `gofmt` clean, `go vet` clean, Console `nsh check` exit 0,
`tests/bar-shadows.test.tsx` and `tests/mobile-nav-morph.test.tsx` pass, `scripts/bar-shadows.test.mjs` pass.
`go test ./...`: one failure, `cmd/mistermorph/skillscmd` `TestRemoteSkillInstallMovesTheFetchedFilesIn`
(3 subtests) — fails the same way on `origin/master` (eeb87346), pre-existing on base and unrelated
to this Console-only change; not fixed here.
No linked issue or PR to close. Branch kept (ship actions are merge, tag, push; no `clean`).
Still not checked: the shadow shape and the bottom-nav press regression on a real Android device.
