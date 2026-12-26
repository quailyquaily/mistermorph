---
branch: factory/FT355-thread-card-border-beam-misaligns-at-corners
round: 1
---
# Console: a running thread card's border beam leaves the border at the corners (circular arc beam on a continuous-corner card)

## lyric · 2026-12-26 07:54

Owner, in their words: 「还发现一个 ui bug，thread 卡片的 border beam 和 border 在转弯处没有重合。」

Code facts below were read at `origin/master@9c47643b4` (2026-12-25 23:41 +0900). Line numbers are of that commit; check them again on the branch's base. Local branch at filing time: `factory_board@af1b10b52` (fast-forwarded to `origin/factory_board` before writing; working tree clean apart from an untracked `.factory/done.html` left by a board render).

> Correction note (2026-12-26): the affected scope below was narrowed after re-verifying against `origin/master` code. The composer frame and the radius-19 composer buttons are **not** affected (see "Why" and Acceptance); the scope is the thread card plus the non-pill `Button` state.

### What happens

On a running Solo thread card the animated border beam travels the card's border correctly along the straight edges, but at the four corners it visibly leaves the border: the beam's turn cuts inside (or rides outside) the card's own corner curve, so the two lines separate around each bend and meet again on the straight. The mismatch is at every corner, on every platform that draws continuous corners.

### Why

The card border and the beam are not drawn with the same corner geometry:

- The thread card (`web/console-nsh/components/chat/ChatSoloThread.tsx:166-167`) takes `CARD_CORNERS` (`web/console-nsh/components/corners.ts:57`): `rounded-(--radius-card) corner-squircle` — radius-card 12pt with **continuous corners** (nsh's `borderCurve: "continuous"`). Per `corners.ts:18-21` and `docs/console/corners.md`, the web renderer draws continuous corners as CSS `corner-shape` (Circular where unsupported) and the Apple backends draw Core Animation's curve; the continuous curve eases into the edges and runs straight about 1.53×R from the corner — it is **not** a quarter circle.
- Its beam (`ChatSoloThread.tsx:232`, `<BorderBeam length={96} radius={RADIUS.card} …/>`, RADIUS.card = 12) is drawn by `web/console-nsh/components/motion/BorderBeam.tsx` on a `Canvas` with `Path2D.roundRect(0.5, 0.5, w, h, r)` — a plain **circular quarter-arc** path. The perimeter used for dash spacing is likewise the circular formula `2(w+h) − 8r + 2πr`.
- The canvas is correctly outset by the border width (comment at `BorderBeam.tsx:41-42`, "the beam lies on the border's outer edge"), so the beam and border coincide on the straights — which is why only the turns misalign.

Same defect class, same component, one other caller: the non-pill `Button` loading beam in `ui.tsx:822-823` — pill uses `rounded-full` (a circle, so the beam coincides), but non-pill uses `CONTROL_CORNERS` (8pt squircle, beam radius 8), so the geometry mismatches there too (12pt card / 8pt control).

Explicitly **not** affected, verified 2026-12-26: the composer frame uses `COMPOSER_RADIUS_CLASS = "rounded-[27px]"` (`composerField.ts:120`, no `corner-squircle`), so its border is already a circular arc and the beam coincides; the radius-19 composer `BusyBeam` buttons sit on `rounded-full` circular buttons and likewise coincide. Do not widen the fix to chase them.

The thread card is merely where the owner saw it. A fix only for the card leaves the non-pill button wrong.

### Reproduce

Open Solo with a running thread card (beam shown only while `state === "running"`, `ChatSoloThread.tsx:231-233`): watch the beam round any corner — it and the border part ways inside the turn. Also visible wherever the route is `track: undefined` on a squircle box (GPUI desktop draws circular corners there, per `corners.ts:20-21`, so web/Apple are the affected renderers; web fallback browsers without `corner-shape` draw the card circular too and will not show it).

### Fix direction (build decides the exact geometry; these are constraints, verify against the current code)

1. The beam path must be the **same continuous curve** the box's border is drawn with, for the radius in force — not a quarter circle. If nsh's `Path2D`/`Canvas` cannot express the continuous (Core Animation / `corner-shape`) curve, draw the corner with the curve's actual segments (cubic approximate is fine if it stays on the border within stroke tolerance at 12pt (card) and 8pt (control) radii) and use its real arc length for the perimeter/dash math. Keep the existing outset-by-border-width placement and the `radius` prop API; callers should not need changes.
2. Fix it in `BorderBeam` itself so the thread card and the non-pill `Button` beam both inherit it — do not special-case the thread card.
3. Reduced-motion rest position, the track (hairline) path and the halo passes must stay on the same corrected path.
4. On renderers where the card itself is circular (GPUI desktop, web without `corner-shape`), the corrected path must still coincide with that circular corner — i.e. do not "fix" web by breaking GPUI. If the platform cannot be detected from JS, prefer a geometry that coincides with both within tolerance, and say so in the report.
5. Reuse `components/corners.ts` as the single source for radii/curve facts (`RADIUS`, the 1.53×R reach note); if the continuous curve's control geometry is spelled out anywhere there or in `docs/console/corners.md`, follow it rather than inventing a new approximation.

### Acceptance

- A running thread card at radius-card (12pt): beam and border coincide through all four corners, straights and turns, in a screenshot at 1× and 2× (beam parked mid-corner, not only at rest/at the top-left).
- Same check on one non-pill loading `BusyBeam` button (control radius 8pt, `CONTROL_CORNERS`): no separation at the corners. The composer frame (`rounded-[27px]`, no squircle) and the radius-19 `rounded-full` composer buttons are out of scope — they already coincide and need no check beyond not regressing.
- `tests/chat-solo-thread.test.tsx` and `tests/button-loading.test.tsx` pass; add a test that pins the beam corner geometry (path type/perimeter/radius relation) so a future `roundRect` regression fails loudly. Existing tests assert the beam's presence/state, not its path.
- No change to beam speed, length semantics (`length` in points along the border), colours/tones, or the reduced-motion behaviour.

### Non-goals

- Changing the corner scale (`RADIUS`) or any box's corner class.
- Redesigning the beam's look (length, gradient, halo, lap time).
- The separate title-bar height/button alignment work for maximized artifact vs canvas (different surface, different item).

## factory · plan · 2026-12-26 08:24

Behaviour: the beam path must be the same continuous corner curve the box's border is drawn with, for the radius in force — on web `corner-shape: superellipse(1.7)` at the 1.528xR scaled reach, on GTK/Android (and taken for Core Animation on iOS) nsh-core's smoothed corner, and circular where the renderer draws circular (GPUI desktop, a browser without `corner-shape`, or a box with no room for the curve). Circular boxes (pills, round buttons, the composer's 27pt frame) keep today's circular path exactly. Reduced-motion rest (12%), track and halo stay on the same corrected path; no change to speed, length semantics, colours or lap time.

Design: `BorderBeam` owns path + perimeter (new opt-in `continuous` prop, default off; real arc length for dash math; exported pure `beamOutline`/`traceBeam`/`continuousCurve` for tests). `corners.ts` owns the radii/reach facts (shared `CONTINUOUS_REACH`). GPUI is detected via `platform.os` macos/windows (the Console's only backend there is nsh-platform-gpui, which draws continuous corners circular; Linux desktop is GTK). Deviation found while measuring: the beam rides the middle of the 1pt hairline, so the curve is drawn at radius - 0.5 on the inset rect. Scope: BorderBeam, BusyBeam/Button wiring, ChatSoloThread caller, corners.ts constant, docs line, one geometry test. Composer frame/buttons, RADIUS scale, Sag/Fab untouched.

Decisions: opt-in `continuous` (default circular) protects the composer; per-renderer curve map in `continuousCurve` (web superellipse / GTK+Android+iOS smoothed / GPUI+no-corner-shape circular); small-box fallback follows each renderer's fit rule.

Checking: `nsh check`; `scripts/test.sh` for chat-solo-thread, button-loading, corners and the new border-beam-path test; factory test (`gofmt` + `go vet` + `go test ./...`). New test pins curve selection, reach, distance to the superellipse, real perimeter vs the circular formula, and the short-side fallback. Screenshot by eye: headless, not done.

## factory · 2026-12-26 08:49

Built in e97090296 (`fix(console): keep the loading beam on a continuous-corner border round the corners`), pushed to `factory/FT355-thread-card-border-beam-misaligns-at-corners` and fast-forwarded onto current master first.

What changed: `BorderBeam` gains `continuous` — when set it traces the renderer's continuous corner (web superellipse(1.7) at 1.528xR as fitted cubics; nsh-core smoothed corner on GTK/Android, taken for Core Animation on iOS; circular on GPUI macOS/Windows, in browsers without `corner-shape`, and where the curve does not fit) at radius - 0.5 so it rides the middle of the hairline, with the lap = the path's real length. Track, halo and reduced-motion rest share the same path. `BusyBeam` defaults `continuous` on for its default control radius and `Button` sets it for non-pill; `ChatSoloThread` sets it at card radius. Pill/circle/composer callers (27pt frame, radius-19 buttons, CapsuleBar, demos) stay circular and untouched. `corners.ts` exports `CONTINUOUS_REACH` (no behaviour change); docs/console/corners.md notes the beam.

Decisions/defaults: GPUI signal is `platform.os` macos/windows (only GPUI backend exists there in this repo; a hypothetical native-macOS nsh build would be indistinguishable — documented in code). Measured on Chrome: the old circular path was up to 0.43px (R12) / 0.32px (R8) off the real border, the new one at most 0.17px / 0.20px (probe rasterisation noise); the defect is sub-point, not several points.

Installs: none beyond the pinned set (Go toolchain 1.27.5 fetched into the throwaway HOME from the local module cache).

Tests: `nsh check` clean; `scripts/test.sh` chat-solo-thread + button-loading + corners + new border-beam-path + web/chat-solo-thread in Chrome — all pass; full Console suite 268 files 0 failed; factory test (gofmt/vet/go test ./..., 179 packages) exit 0. Manager re-ran the four named test files under a throwaway HOME: 4 files, 0 failed.

Not checked: no screenshot by eye (Chrome check was a numeric probe on a fixture box, not the real card/button); GTK/Android/iOS/GPUI not rendered (paths from nsh 0.10.1 sources, iOS curve is an approximation); Safari/Firefox not run. Paths written outside the worktree/TMPDIR: one coder memory note, and scripts/test.sh's own short /tmp Chrome link (removed by the script); three /tmp/tmp.* folders from coder/test runs were recorded in the run's `outside` list.

## factory · review · 2026-12-26 08:58
head: e97090296d4bf8e2f5d759203189262acea930ac
verdict: pass
notes:
- [P3] web/console-nsh/tests/border-beam-path.test.tsx:208: the geometry test calls traceBeam directly, so a future rewrite of BorderBeam back to roundRect that bypasses traceBeam could pass this test while drawing the wrong path; the invariant is that the drawn path is the tested path. Current implementation satisfies it; test-coverage gap only.
- Review ran the factory test (gofmt/vet/go test ./..., 179 packages), nsh check, and scripts/test.sh for border-beam-path, chat-solo-thread, button-loading and corners (32/32) plus Chrome web/chat-solo-thread (5/5): all pass, no branch-caused failures. Reviewer also checked R12 card and R8 button corners in Chrome at 1x and 2x with the animation phase fixed and saw no beam separation; reduced-motion rest stays at 12% of the perimeter, track/halo share the corrected path, and composer/pill/circle callers keep the circular path. Installs: none beyond the pinned set. Not checked by eye in this review either: GTK/Android/iOS/GPUI rendered only from source (Chrome simulated no-corner-shape), Safari/Firefox not run, full Console suite not rerun (builder ran it: 268 files pass).

## factory · 2026-12-26 09:19
Shipped (scheduled auto): merged into `master` as `ce0dc05b` (`ce0dc05bbe26e02e1ac4fa26d15d3f344067a760`), tagged `v0.3.217` (at `ce0dc05b`). Item tests (`nsh check`, `border-beam-path.test.tsx`, `chat-solo-thread.test.tsx`, `button-loading.test.tsx`, `corners.test.tsx`, Chrome `web/chat-solo-thread.test.tsx`) and full base gate (`gofmt`, `go vet ./...`, `go test ./...` 179 packages ok, `nsh check`, full `web/console-nsh/scripts/test.sh` 270 files 0 failed) pass. Linked issues/PRs: none. Branch not deleted.
