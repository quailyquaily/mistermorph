---
branch: factory/FT295-mobile-focus-button-circle
round: 1
---
# Mobile: make the focus button circular

## lyric · 2026-12-13 06:40
移动视图下，focus 按钮改成圆形。按钮左上和右下的两条线的形状也需要做相应调整。

## factory · plan · 2026-12-13 09:20
Behaviour: on the phone layout the floating add button ("focus" button) is a circle, and its two
marks follow it.
Scope: the Fab component and its mark drawing; docs and tests. Not the desktop layout (no page
shows the button on a desktop), not the icon, colours, shadow or motion.
Decisions: the button is the floating `+` (`Fab`), which earlier commits name the "plus focus
button" and shows only on phones (New topic and Add job). Its two lines are corner glyphs, drawn by
`components/fabMark.ts`; they become arcs on the circle's top left and bottom right. Size stays
52pt; the marks keep their 1pt thickness and 5pt gap; the arcs run 72° so they read as corners, not
a ring.
Checking: the mark test (`tests/fab-marks.test.tsx`) keeps the gap even; a Chrome test
(`tests/web/fab-circle.test.tsx`) presses the button's box corners and expects nothing.

## factory · 2026-12-13 09:26
Built one commit on `factory/FT295-mobile-focus-button-circle`:
feat(console): the phone's floating add button is a circle, its marks arcs round it.
- `components/ui.tsx` (Fab): a 52pt square with 8pt corners → a 52pt circle (`rounded-full`).
- `components/fabMark.ts`: each L-shaped corner line → one arc, top left and bottom right, 72°.
- `docs/console/corners.md` describes the round button.
- `tests/fab-marks.test.tsx` checks the even 4pt gap; new `tests/web/fab-circle.test.tsx` checks
  the corners of the box do nothing.
Decisions: size kept at 52pt; arc length 72° (90° looked like a broken ring); one shape everywhere
(the button shows on no desktop page). The mark keeps 1pt thickness and its 5pt gap.
Installs: none.
Test: `nsh check` passed; `scripts/test.sh` passed (254 files); the Chrome file passed on its own.
The repo `test` fails only `TestRemoteSkillInstallMovesTheFetchedFilesIn`
(`cmd/mistermorph/skillscmd`): the skill folder's mode is 0700, not 0755, because this machine's
umask is 0077. It fails the same way on `origin/master`, so the branch did not cause it.
Not checked: the look by eye was from Chrome screenshots (390×844, light and dark); a real phone,
the iOS and Android apps, and Safari or Firefox were not looked at.

## factory · review · 2026-12-13 09:41
head: 2285cf3c87b1cc2d687d46ee1e51729137a7b671
verdict: pass
notes:
- [P3] web/console-nsh/tests/fab-marks.test.tsx:46: the draw test counts only the drawing calls, so an arc drawn between the wrong two angles still passes; the headless test also misses the button's own shape.
- [P3] web/console-nsh/tests/web/fab-circle.test.tsx:17: the press outside the circle is 5pt in from a corner, where a 22px rounded square also passes; about 7pt in would be stricter.

## factory · 2026-12-13 10:05
Shipped in a scheduled ship run: merged into `master` at `45bdef3e` (merge commit `45bdef3e038b818355e03b3adf55f403a13d9e81`), tagged `v0.3.185`. No linked issue or PR. Moved to `done/`.
