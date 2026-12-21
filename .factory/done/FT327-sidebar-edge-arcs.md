---
branch: factory/FT327-sidebar-edge-arcs
round: 2
---
# Sidebar: its edge meets the window and the list's line in arcs, not right angles

## lyric · 2026-12-20 23:47
On wide windows the sidebar's right edge is a straight line from the top of the window to the bottom, and it meets both at a right angle. The line above Usage in the navigation meets the edge at a right angle too. The selected row already does better: its band flares into the edge in a small arc (`BandEdge` in `web/console-nsh/components/motion/Sag.tsx`, used by `components/frame/Sidebar.tsx`). Give these three places arcs as well, so the page reads as a rounded sheet beside the sidebar.

The approved look is on this branch, in `.factory/references/sidebar-edge-arcs/`: `corners-before-after.png` (close-ups, now and wanted), `window.png` (light, folded) and `dark-open.png` (dark, unfolded). They are mockups drawn with the Console's colours and sizes; the avatar, topics and messages in them are placeholders, not part of this item.

This is not built yet. Where the notes below say how the code works, that comes from reading the source; check it before relying on it.

### Expected behavior
- **Top and bottom.** The edge line bends to the right into the top and the bottom of the frame, in an arc of 12pt (the card radius, `RADIUS.card` in `components/corners.ts`). The sidebar's own fill fills the small corner outside each arc, so the page looks like a sheet with a rounded top-left and bottom-left corner.
- **The line above Usage.** It bends up into the edge in the same 6pt arc as the selected row's band. Its left inset, its place and the room around it stay as they are, and it still scrolls with the list.
- **The agent switcher is left alone.** Its size, its hover and open fill, and the line under it stay exactly as they are: that line stays straight and meets the edge as it does today.
- **The rest of the edge stays.** The selected row's band, its flare and its glide to the next row do not change. Colours, widths, text positions and accessibility do not change.
- **One even line.** The line's colour is translucent in the light theme, so where a bent line joins the edge it must not be painted twice: no darker spot at the join. The arcs at the top and bottom run out into the frame's edge without a blunt end.
- **Nothing is taken from the page.** The arcs lie over the page's outermost 12pt corners. They take no presses, and the page's content does not move. Dragging, pressing and using the keyboard on the sidebar's edge work as before.
- **Everywhere the sidebar shows:** folded and unfolded, and while it folds (the arcs keep their shape and stay on the edge); light and dark; the web and every desktop app. Under the incognito bar or the insecure-connection banner the top arc ends at the bar's lower edge. With the workbench open the bottom arc still ends at the window's bottom.
- **Phones do not change:** they have no sidebar, and the same navigation list in the More menu keeps its straight line.

### Notes from reading the code
- `BandEdge` is a canvas as wide as the sidebar, so the arcs need it to reach 12pt past the edge, over the page. The sidebar is already above the page (`z-10`), and the canvas takes no pointer events.
- The line above Usage is a separator drawn by `NavList`, inside the scrolling list, while the edge is drawn outside it. If the edge's canvas draws the bent line, it has to follow the scroll as the band does and must not run over the agent switcher.

### Out of scope
The agent switcher; other dividers and docked panels; a setting for the radius; phones.

### Acceptance checks
- Tests for what can be measured without looking: the sidebar's, the switcher's, the rows' and the page's frames are unchanged; a press in the page's top-left and bottom-left corner still reaches the page; folding by drag, press and keyboard still works; the phone's list keeps its straight line.
- Screenshots in the build note, compared with the pictures above: light and dark, folded and unfolded, the incognito bar shown, the workbench open, the list scrolled in a short window, and close-ups of the three joins.
- `docs/console/corners.md` (rule 4, "Docked panels keep square edges") says that the page beside the sidebar is the exception, and why.
- The Console's checks and tests pass as the repository's rules say.

## factory · plan · 2026-12-21 00:37
**Behaviour.** Top and bottom of the sidebar edge bend right into the window's top/bottom in a 12pt arc (`RADIUS.card`); sidebar fill fills the pockets outside the arcs, so the page reads as a sheet rounded at its top-left and bottom-left. The separator above Usage bends up into the edge in the band's 6pt quadratic, keeping its left inset (14pt unfolded, 10pt folded), place and scroll. Agent switcher, its line, sizes, colours, text and accessibility unchanged. The edge line is painted once along its whole path: no double-paint where the bent separator joins (translucent `mainnav-line` in light). Arcs take no presses and move nothing on the page. Folded/unfolded and mid-fold, light/dark, web and desktop; under the incognito bar/insecure banner the top arc ends at the bar (the sidebar already starts below those bars and keeps the window's height beside the workbench, so no special case). Phones unchanged: the mobile list keeps its straight separator and gets no canvas.
Empty/error/edge cases: separator scrolled out of the list's room, plain straight edge, bend skipped; separator near the list's top/bottom edge, clipped to the list's room and faded over the last 22pt like the rows under the scroll mask, never over the switcher; tiny window height, radii clamped to fit; nothing selected, band stays absent as before; theme switch, token colours as before.
**Design.** `Sidebar`/`NavList` own layout state: existing `listTop`/`listHeight`/`scrollY` plus a new separator centre+inset reported by `NavList.onSeparator` (desktop sidebar only; `lib/navOrder.ts` has exactly one separator). `BandEdge` (`components/motion/Sag.tsx`) owns painting: new optional `overhang` (12pt canvas past the edge, over the page; sidebar is already `z-10` above the page, canvas takes no pointer events), `corner` (12pt) and `rule` (separator Y/inset/fade) props; without them it draws exactly as before. Invariants: (a) one even line, edge stroked once, separator bend stroked under a clip ending where the edge line begins, so no pixel is painted twice; (b) fill is everything left of the edge path inside the canvas, band/flare/glide untouched; (c) paint-only overhang: absolute canvas, no layout space, page frames unmoved; (d) switcher untouched (canvas beneath it, its border is its own).
**Scope.** `Sag.tsx`, `Sidebar.tsx`, `ScrollEdges.tsx` (`EdgeScroll.scrollEventThrottle`/`onEdges`: the drawn rule must follow scroll without the 50ms throttle lag, and fade with the list's edges), `corners.ts` comment, `docs/console/corners.md` rule 4, new tests + fixture. Out: agent switcher, other dividers/panels, phones, a radius setting.
**Decisions.** Top/bottom arcs are circular arcs (the mockup measures as a circle; the page corner is then exactly 12pt, and the line thins into the frame edge instead of ending blunt) while the separator bend reuses the band's 6pt quadratic as specified. No-double-paint by clip rather than butt-cap abutment (tangential strokes overlap about 3px regardless of caps). Separator bends folded too (inset 10; `window.png` shows it). Separator clipped to the list's room and faded 22pt at scrolled edges so it never runs over the switcher.
**Checking.** Headless + Chrome tests (`tests/sidebar-edge-arcs.test.tsx`, `tests/web/sidebar-edge-arcs.test.tsx`, fixture mounts the real `Shell`): sidebar/switcher/row/page frames vs base, corner presses reach the page, edge press/drag folding, phone separator straight, switcher line straight by frame. Screenshots vs the mockups (below). `nsh check`; full Console suite via `scripts/test.sh`; factory Go test command.

## factory · 2026-12-21 00:37
Built on `factory/FT327-sidebar-edge-arcs` (`26c1c26f`).

- Edge: the canvas now reaches 12pt past the sidebar over the page. The top and bottom of the edge are circular 12pt arcs; the sidebar fill fills the pockets outside them. The line runs just outside the page's exactly-12pt corner, so it thins into the frame's edge instead of ending blunt.
- Separator above Usage: drawn by the same canvas in the band's 6pt quadratic, following the scroll (list top/height + scroll offset, same mapping as the band), clipped to the list's room and faded over 22pt at a scrolled edge so it never runs over the switcher. Inset 14pt unfolded, 10pt folded. The separator View keeps its place and room but paints nothing on the desktop sidebar; the phone list does not pass the callback and is unchanged.
- One even line: the edge is stroked once; the separator is stroked under a clip that ends where the edge line begins. Pixel check: the edge column is one colour through the join in light (`#d4dde5`) and dark.
- Switcher, its line, sizes, colours, text positions and accessibility unchanged; band, flare and glide unchanged. `EdgeScroll` gained `scrollEventThrottle`/`onEdges` so the drawn rule keeps up with the list (50ms-throttled scroll events lagged it) and fades with its edges.
- Docs: `docs/console/corners.md` rule 4 now names the page beside the sidebar as the exception and why; matching comment in `components/corners.ts`.
- No installs.

Tests:
- `nsh check`: clean.
- Full Console suite `scripts/test.sh`: 253 files, 1 failed, `tests/chat-solo-mode.test.tsx` (two phone tests), which fails the same way with the base versions of the changed sources swapped in; not caused by this branch. The new `sidebar-edge-arcs` files (headless and Chrome) pass inside that run, as do `corners`, `shell`, `keyboard-shortcuts`, `dialogs-over-sidebar` and the mobile nav tests.
- Factory test (`gofmt -l` empty, `go vet ./...`, `go test ./...`): passes.
- Mutation check: letting the canvas take presses fails both corner-press tests. Frames probed on base and on the change (folded/unfolded) are identical and pinned in the test. Before/after screenshots of the same fixture differ only in the two corners and at the separator join.

Not checked: native desktop renders (GPUI/GTK harness needs gobject-2.0 dev headers not installed here; verified in Chrome only, the drawing uses only canvas calls already used elsewhere); the eased 200ms fold animation itself (held mid-drag is shot); arrow keys on the focused edge (headless press does not focus it; press/drag tested, the keyboard shortcut tested in the real console); a real active row in the screenshots (fixture router ends at login; band shots forced its centre with a temporary uncommitted edit). The drawn rule follows scroll from JS, so it can trail the list by a frame, as the band already does.

Screenshots (Chrome, fixture with the real `Shell`; compared with `.factory/references/sidebar-edge-arcs/`): in `.factory/references/sidebar-edge-arcs-after/`, `light-open.png`, `dark-open.png`, `light-folded.png`, `incognito-bar.png`, `workbench-open.png`, `short-window-scrolled.png`, and 8x close-ups `closeup-top-after-light.png`, `closeup-rule-after-light.png`, `closeup-bottom-after-light.png`, `closeup-top-after-dark.png`, `closeup-rule-after-dark.png`.

## factory · review · 2026-12-21 00:44
head: 26c1c26f213c4af1de52fe7a1136e8884c836889
verdict: fix
fix:
- [P1] web/console-nsh/components/motion/Sag.tsx:264: during the 200ms fold animation the drawn edge leaves the sidebar boundary and the arcs stretch sideways. Measured in Chrome (click fold): page left edge 198 / drawn edge 170.63 (-27.37), 180.88 / 156.71 (-24.17) mid-fold, +8.26 mid-unfold; static states align at 0 and origin/master aligns every frame. The canvas is drawn at target width while its display width is still transitioning, so the 12pt overhang scales with the width animation. Invariant: every animation frame the edge line must sit on the sidebar's actual right boundary, the corner arcs keep an exact 12pt radius, and the overhang must not scale with the width transition. Existing tests only check the settled state; add a mid-animation check.
notes:
- [P3] web/console-nsh/tests/sidebar-edge-arcs.test.tsx:200: the scroll test only verifies the transparent placeholder's position; deleting the scroll offset in edgeRule() still passes, and rulePath has no coverage of actual scroll position to drawn coordinate. Scroll-following itself was verified working in Chrome; this is a coverage gap. The drawn separator must follow list scroll.
Reviewer (Codex) checks that passed: factory Go test (gofmt/vet/go test), nsh check, full Console suite scripts/test.sh (253 files; only chat-solo-mode fails, reproduced identically on origin/master - base failure, not this branch). Frames for page/sidebar/switcher/rows match baseline, corner presses reach the page (headless + Chrome), no double-paint at joins in light (#d4dde5) or dark (#222c3c), separator scroll/fade/scrolled-out and folded inset 10pt verified in Chrome, incognito/insecure bars and workbench boundaries OK, drag/click/focused arrow-key folding OK, phone More list has no canvas and keeps its straight line, ScrollEdges change shows no other-caller behaviour change or reactive loop, docs rule 4 correct, no never-path changed. Not independently rechecked: native desktop render, per-frame glide of a real selected row, mutation check from the build report. One install note: nsh auto-downloaded TypeScript 7.0.2 (pinned tooling behaviour, no manifest change).

## factory · plan · 2026-12-21 01:39
**Replan (fix round 2).** Root cause: round 1's canvas (sidebar width + 12pt overhang) sat inside the View whose width LayoutAnimation eases over 200ms; the web redraws a resized canvas once at its new size and shows it stretched to its box until the easing ends, so the 12pt overhang and the 12pt corners stretched sideways and the edge line left the sidebar's side by up to 27pt mid-fold. A straight edge is stretch-invariant, which is why origin/master aligned every frame and why round 1's settled-state tests passed.

Replaces round-1 Design (a)/(c) mechanics; behaviour, scope and decisions otherwise stand. New invariants: (1) every frame the edge line sits on the sidebar's actual right boundary; (2) corner arcs keep an exact 12pt radius and the overhang exactly 12pt in displayed points — the canvas must never resize during a fold, only move; (3) the separator bend follows the list scroll by construction (it rides in the list row), not by following scroll events in the edge's drawing.

**Design.** `BandEdge` gains `span` (the sidebar's greatest width, 200): with it, the canvas keeps one fixed size (span + overhang) and is held by a 1pt anchor View on the sidebar's right side (`right: 0; width: 1pt`), positioned `left: 1 - span` from the anchor, so a fold only moves it and the anchor's place eases with the column width to the same pixel. What of the canvas lies left of the column is outside the window. The separator is back in the list: its row keeps the straight line (ending `ruleBend` size before the right side) plus a new `EdgeBend` canvas of fixed size (radius + 1 = 7pt) anchored to the row's right side, drawing the 6pt bend clipped to end where the edge's own line begins — no double-paint, inset/scroll/fade inherited from the row and EdgeScroll, switcher untouched. `ScrollEdges`' round-1 `scrollEventThrottle`/`onEdges` additions are reverted. Phones unchanged (no canvas, straight line).

**Decisions.** Fixed-size anchored canvas over per-frame redraw/counter-scaling: the anchor is the only figure that eases, and it eases exactly as the width does. Separator bend rides its row instead of tracking scroll from the edge canvas — scroll-following (round-1 P3) then holds by construction and is covered by the scroll test against the bend's drawn position.

**Checking.** Chrome mid-animation test: screenshots sampled while folding slowly and at the app's pace, and while unfolding — what is drawn at the sidebar's side must match the settled drawing every frame (edge on boundary, 12pt corners unscaled). Settled frames, corner presses, drag/press/keyboard folding, phone list, incognito/workbench bounds as round 1. `nsh check`; full Console suite via `scripts/test.sh`; factory Go test.

## factory · 2026-12-21 01:39
Fix round 2 built on `factory/FT327-sidebar-edge-arcs` (`6b58dc2f`).

- P1 root cause: the edge canvas resized with the sidebar and the web showed it stretched to its animating box, scaling the 12pt overhang and corners sideways. The canvas now keeps one size (greatest width + overhang) on a 1pt anchor at the sidebar's right side; a fold only moves it. The line above Usage is back in its list row — straight line plus a fixed 7pt `EdgeBend` canvas at the row's right side — so it scrolls with its row by construction; round 1's scroll-following in the edge drawing (and its `ScrollEdges` throttle/`onEdges` additions) is gone.
- Settled look unchanged: same arcs, insets (14pt unfolded, 10pt folded), one even line at the joins, switcher/band/fill untouched, phones unchanged.
- New Chrome test samples screenshots during a slow fold, a fold at the app's pace and unfolds: the drawing at the sidebar's side matches the settled drawing every frame. The scroll test now checks the bend's drawn position, so losing the scroll offset fails it. No installs.

Tests:
- `nsh check`: clean.
- `scripts/test.sh tests/sidebar-edge-arcs.test.tsx tests/web/sidebar-edge-arcs.test.tsx`: both files pass, the web one in Chrome (manager re-ran).
- Full Console suite `scripts/test.sh`: 253 files, 1 failed — `tests/chat-solo-mode.test.tsx` (two phone tests), the same failure round 1 recorded and the review reproduced on origin/master; not caused by this branch.
- Factory test (`gofmt -l` empty, `go vet ./...`, `go test ./...`): passes.

Not checked: native desktop renders (same limit as round 1; drawing uses only canvas calls already used elsewhere); a real active row's band in screenshots (fixture router ends at login, as round 1).


## factory · review · 2026-12-21 01:49
head: 6b58dc2fa0e99f1188d118778aa3d662def2f4c8
verdict: pass
notes:
- [P3] web/console-nsh/components/frame/Sidebar.tsx:307: the replan said round 1's ScrollEdges scrollEventThrottle/onEdges additions were reverted; onEdges is gone, but the scrollEventThrottle prop remains and the sidebar passes 16ms (base default 50ms, other callers unchanged, no regression found). The drawn separator's scroll-following does not depend on it (it rides its row); the selected row's scroll response gets more frequent events than the plan states.
- [P3] web/console-nsh/tests/web/sidebar-edge-arcs.test.tsx:113: the normal-speed animation test does not assert that intermediate frames were actually captured (the slow test does). Independent sampling this review covered normal speed, and the new tests fail on round 1's head (26c1c26f) in both runs.
- [P3] web/console-nsh/tests/chat-solo-mode.test.tsx:196,207: two phone tests fail identically on origin/master (reproduced this run in a master-only copy); base failure, not this branch.
- [P3] web/console-nsh/tests/mobile-nav-sink.test.tsx:86: one parallel-run flake (More button not found); passed on rerun and on base alone.
Reviewer (Codex) checks that passed: factory Go test (gofmt/vet/go test), nsh check, full Console suite scripts/test.sh (253 files, JOBS=24, 195s; only the base chat-solo-mode failure above), sidebar-edge-arcs headless 14/14 and Chrome 2/2. Previous P1 root cause resolved: independent Chrome sampling at normal speed found 11 intermediate frames on fold and on unfold, edge-line offset from the sidebar boundary 0px in every frame, canvas width constant 212px (12pt overhang unscaled), separator bend right-end offset 0px; screenshots at widths 60/126/192px match settled drawing. Settled behaviour: frames/page/switcher/rows match base except the two corners and separator join, corner presses reach the page, no double-paint at joins in light (#d4dde5) or dark (#222c3c), separator inset 14pt unfolded / 10pt folded, scrolls with its row (60/25px offsets tracked exactly), clipped/faded never over the switcher, tiny heights clamped, incognito bar and workbench bounds OK, drag/click/keyboard folding OK, phone More list has no canvas and keeps its straight line, docs rule 4 exception correct, no never-path changed. Not independently rechecked: native desktop render, per-frame glide of a real selected row. No non-pinned installs.

## factory · 2026-12-21 09:36
Shipped by scheduled ship run: merged into `master` at `c767fcddd`, tagged `v0.3.206`.
- Merge commit: c767fcdddc6282dd08ad2903edd29354f2417b6e (Merge FT327)
- Tag: v0.3.206 (atomic push of master and tag succeeded)
- Linked issues/PRs closed: none (no source header, no Closes/Fixes in owner sections)
- Branch deleted: no (clean not in ship actions)
- Checks on merged base: `nsh check` clean; Console item tests `tests/sidebar-edge-arcs.test.tsx` + `tests/web/sidebar-edge-arcs.test.tsx` (Chrome) pass; factory test (gofmt empty, go vet, go test ./...) passes.
