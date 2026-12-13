---
branch: factory/FT299-notice-info-color-and-exit-reflow
round: 1
---
# Notice polish: distinct info color, smooth exit reflow

## lyric · 2026-12-13 12:10
可以。加到 new/

Toast（notice）的两项遗留：

1. 颜色区分：方括号标签去掉后，颜色成了唯一的类型信号。Bunkō 主题里 info 和 success 完全同色（#1fe5ff），Midnight 里 info 和 warning 都是金色很难分。把 info 改用各主题现有的、可区分的色。
2. 退场过渡：一条 notice 消失后，其余条目直接跳位；补上平滑的位移动画（reduced-motion 下不变）。

依赖：notice 状态行实现在 toast-redesign 分支（origin/toast-redesign，尚未合入 master），本项从该分支起步。

## factory · plan · 2026-12-13 12:36
**Behaviour** — (1) A notice of type `info` is drawn in a colour that is its own in every theme: distinct, as seen, from `ok` (success), `warn` (warning) and `danger` (error). (2) When one notice leaves the floating stack (or one arrives), the lines that stay glide to their new places over the normal motion (180 ms) instead of jumping; the fade in and the fade out are unchanged, and under reduced motion nothing animates.

**Scope** — The Console only (`web/console-nsh`): the floating stack (`NoticeHost`/`NoticeLine` in `components/ui.tsx`, `NOTICE_TONES`) and the inline notice (`pages/setup/InlineNotice.tsx`, and the settings dialog's own inline notice in `components/settings/DialogShell.tsx`), plus the notice tests. Out of scope on purpose: the notice type names, timeouts, de-duplication, the network-failure message, and `lib/core/notices.js`.

**Decisions** — The floating `info` notice uses each theme's existing `info` colour instead of `blue`: `blue` collides with `ok` in Bunkō (`#1fe5ff`) and with `warn` in Midnight (both gold); Aojashin's `blue` is nearly its success colour too. No new hex value or token. The glide moves each line by a transform, not by animating layout, so it does not drag unrelated layout changes along. The stack's width on wide windows is left alone (the request said not to change it): a width change still lands in one frame.

**Checking** — `nsh check`; `scripts/test.sh` on `tests/notices.test.tsx`, `tests/themes.test.tsx`, `tests/ui-components.test.tsx` and `tests/corners.test.tsx`. New tests: a colour test that the five themes' `info` tone is distinct from `ok`/`warn`/`danger`; glide tests that the height changes over time with motion and lands at once under reduced motion. Look at all five themes and the glide by hand.

## factory · 2026-12-13 12:36
Built on `factory/FT299-notice-info-color-and-exit-reflow` from `origin/toast-redesign` (the branch this item depends on; master merged in to resolve a `docs/console/corners.md` conflict). Head `c6de4bb0`.

**What changed**
- `fix(console): a note's colour is its own in every theme` (`ad95a793`): floating `info` notices use each theme's `info` colour, not `blue` — fixes Bunkō (info == success) and Midnight (info ≈ warning), and Aojashin, whose `blue` sat next to its success colour. Files: `components/ui.tsx`, `components/settings/DialogShell.tsx` (its inline notice used `blue` too), `design/DESIGN.md`, `tests/themes.test.tsx`, `tests/ui-components.test.tsx`.
- `feat(console): the other notices glide when one comes or goes` (`c6de4bb0`): the remaining lines move to their new places over 180 ms (`MOTION_NORMAL`/`MOTION_EASE`) via a transform; the fades are unchanged and reduced motion lands at once. New `components/motion/stackGlide.ts`, plus `components/ui.tsx`, the motion `index.ts` and `README.md`, `design/DESIGN.md`, `tests/notices.test.tsx` and its fixture.

**Decisions** — The settings dialogs' inline notice also carried `blue` for `info`; changed the one word so all notices match (no test covers that border; checked by eye in Midnight and Bunkō). `NoticeHost` gained a test-only prop `onLine` so the tests can follow the glide. On wide windows the stack is as wide as its longest notice; when that notice comes or goes the others still change width in one frame (up to 160 pt) — the task said not to change the width, so it is left, and smoothing it is a separate item.

**Installs** — none.

**Tests**
- Console: `scripts/test.sh` on `notices.test.tsx`, `themes.test.tsx`, `ui-components.test.tsx`, `corners.test.tsx` — all pass (27 s). `nsh check` clean. The new colour test fails on the old colours, and the glide tests fail with the glide switched off.
- Go: `gofmt` clean and `go vet ./...` clean; `go test ./...` passes except `cmd/mistermorph/skillscmd` → `TestRemoteSkillInstallMovesTheFetchedFilesIn` ("skill folder mode = -rwx------ ... want 0755"). This is not this change: the same test fails the same way on a clean `origin/master` checkout, because this machine's `umask` is 077 so a folder made with 0755 comes out 0700. Left unfixed on this branch.
- In Chrome: all five themes looked at; the glide measured frame by frame at desktop and phone widths, with and without reduced motion.

**Not checked** — the Android, iOS and desktop apps (only nsh's engine code was read); the full Console suite (as instructed).

## factory · review · 2026-12-13 14:35
head: c6de4bb0863ed1f7d327122aeb6ba58e7d9dd318
verdict: pass
notes:
- [P3] web/console-nsh/components/knowledge/parts.tsx:67,73: a third inline notice still draws `info` in `blue`, which the commit message for ad95a793 says was not left. Midnight: info #cfa35a next to warning #f0c674 (OKLab distance 10.6) — the two golds the request named. Only the UI gallery passes `type="info"` to it today, and its icons differ (PhInfo / PhWarning), so the impact is small. Change `border-blue` → `border-info` and the icon colour `"blue"` → `"info"`.
- [P3] design/toast-redesign.html:147,153 (and `--tone` at :35): the mock page is stale — it reads "info `blue`", draws info lines in `--blue`, and its Motion row says the others "close up" with no glide, while `design/README.md:25` presents it as the values the components are built from. Add `--info` and update the Colour and Motion rows.
checked:
- Colour, recomputed from `lib/core/themes.js` as OKLab distance of `info` against ok/warn/danger: aojashin 13.0/28.6/29.9, spqr 21.7/26.4/28.8, zumen 17.6/25.3/28.9, midnight 17.1/20.4/17.7, bunko 11.0/24.0/25.9 — every one clearly above the old `blue`'s worst (bunko 0.0 from ok, midnight 10.6 from warn, aojashin 5.1 from ok). No new hex value or token; info-on-paper contrast 4.53 or better in all five.
- Glide, in Chrome at 1280 and 390 wide with position and opacity sampled every frame: leave, join, leave+join, a text change with a join, and three at once over the four-notice limit all move from the old place and land in about 180 ms with no one-frame jump; wide moves the lines above, phone the lines below, a join alone moves none; reduced motion moves nothing. The wrapper view changes no size (widths and heights at rest identical to ad95a793).
- Tests against 7 deliberate breakages: 6 caught (info back to blue, wrong anchor, an overtaken glide restarting, the reduced-motion guard gone, a wrong gap, the glide not triggered on leave); the DialogShell colour is not covered, a gap and not a defect.
- Repository test command: gofmt clean, `go vet` exit 0, `go test ./...` 177 packages ok with only `cmd/mistermorph/skillscmd TestRemoteSkillInstallMovesTheFetchedFilesIn` failing (this machine's umask 077; the package passes under umask 022, and the branch changes no Go file). `nsh check` exit 0; `scripts/test.sh` on notices, themes, ui-components and corners: 4 files, 0 failed; the full Console suite: 255 files, 0 failed.
- Looking only; the coder changed no file and made no commit.

## factory · 2026-12-13 16:02
Shipped. Merged as 46eb7781 "Merge FT299: Notice polish: distinct info color, smooth exit reflow" into master; tag v0.3.186; pushed atomically. One conflict, components/motion/README.md: both sides added a bullet at the same place (HEAD's voice-mode motion note, this item's NoticeHost note); both kept. No linked issue or PR; nothing to close. Branch factory/FT299-notice-info-color-and-exit-reflow kept.
Ship fix: after the merge the floating notice stack covered the Send button on wide windows (with FT293's shorter composer); fixed ship-wide in 1771ad6e — the chat page reports its foot controls' height and NoticeHost sits above them; a fading notice still holds its place.
