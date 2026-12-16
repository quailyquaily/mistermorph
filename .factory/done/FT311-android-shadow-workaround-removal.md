---
branch: factory/FT311-android-shadow-workaround-removal
round: 2
---
# Remove the outdated Android solid-shadow workaround

## lyric · 2026-12-16 19:52
`SOLID_SHADOWS` in `web/console-nsh/components/solidLook.ts` was added in `6091d9bcd` (nsh 0.4.0 Android first cut): the Android runtime then reparented any `overflow-hidden` + `box-shadow` box into an internal clip box that swallowed clicks, so solid buttons dropped their shadows to stay pressable. That runtime bug is fixed in nsh 0.6.0 (`contentWrapper = true` short-circuits touch, see Box.java), and FT296 (`ce8e3211f`) already restored Android shadows on bottom nav, capsule and page bar — `GlassCapsule` combines `overflow-hidden` + outer shadow and works. The gate is now obsolete and over-broad: it also disables the inset top hairline/sheen, the keyboard focus ring and the outlined pressed shadow, leaving Android with only a background change as press feedback.

Remove the whole workaround:

1. `solidLook.ts`: drop the `SOLID_SHADOWS` gate so `solidStateStyles` (inset highlight, focus ring, pressed shadow) applies on Android too.
2. Clean up the remaining `platform.os === "android" ? undefined : ...` shadow conditionals left with stale workaround comments (DialogLayer, SheetLayer, and anywhere else grep finds), including ones with no `overflow-hidden` at all (JumpToLatest, CircleButton).
3. Update the tests that assert the disabled state (`solid-buttons.test.tsx` and any other), and the DESIGN.md note about Android shadows.

Context and constraints:

- The elevation scale (E0–E3, `components/elevation.ts`) landed on branch `elevation-scale` (commit `00fd7ab2e`, pushed to origin, not yet merged to master). Start this item from `origin/elevation-scale`, not `origin/master`, to avoid re-conflicting the same files.
- The builder cannot run an Android device: verify with `nsh check` and the console test script, and record in the item that an on-device check (button presses still register, no flicker on the overflow-hidden + active clip switch) is left for the owner.

## factory · plan · 2026-12-16 19:53
base: origin/elevation-scale (00fd7ab2e; the item asks for it, not master).

Behaviour
- On every platform including Android, a solid control (Button primary/danger/highlight, filled CircleButton, capsule primary) draws its full finish: rest inset sheen + soft shadow, hover deeper shadow, keyboard-focus inset ring, pressed settles to none. Nothing platform-conditional remains.
- An outlined Button/CircleButton draws its outlinedShadow (lit top edge + soft fall) on Android too.
- JumpToLatest's floating face keeps its E1 shadow on Android.
- Dialog/Sheet panels and the More / agent-switcher popup keep their existing per-platform shadow handling where it is about *surface* elevation and clipping (DialogLayer, SheetLayer, MobileBottomNav, CoContributors, ContactsPage elev3, ui.tsx narrow/wide panel): the item scopes this to the solid-shadow workaround, not to every elevation box.

Scope
- Changes: `components/solidLook.ts` (drop SOLID_SHADOWS, keep exported name? see Decisions), `components/ui.tsx` (BUTTON_SHADOWS, the Android comment), `components/chat/JumpToLatest.tsx`, `tests/fixtures/solid-buttons-app.tsx`, `tests/solid-buttons.test.tsx`, `design/DESIGN.md`.
- Left out: removing platform gates that are not the shadow workaround (safe-area, keyboard, masks, clipboard, ArtifactPreviewCard's IN_WINDOW, corners.ts web-view abort) — those are real platform differences, not this workaround.

Decisions
- Keep a single exported constant for the "does this platform draw these shadows" question? No: the gate is gone, so both the constant and its imports go. Tests read the absence, not a flag.
- `tests/fixtures/solid-buttons-app.tsx` keeps `out-shadows`? No: the item says update the tests that assert the disabled state. Replace the flag assertion with a real shadow assertion (the solid rest boxShadow is the tones' full finish on Android, same as elsewhere).
- Stale workaround comments in DialogLayer/SheetLayer: the item names them. Where the code there is pure workaround (a shadow dropped only because of the Android reparent bug) remove the conditional; where a shadow is kept off for a different, still-true reason keep it and fix the comment. Record which is which.

Checking
- `nsh check` in web/console-nsh.
- `web/console-nsh/scripts/test.sh` (the console's required test run), plus `test = gofmt/vet/go test` for the repo.
- Hand check left to the owner: an Android device — button presses still register, no flicker on the overflow-hidden + active clip switch.

## lyric · 2026-12-16 19:56
### Site-wide elevation & shadow design specification

In addition to removing the Android shadow workaround above, promote the elevation and shadow scale from an internal `console-nsh` convention to a **mandatory site-wide design specification** in `design/DESIGN.md`, and remove all stale "shadows disabled on Android" notes across the design and porting docs.

#### Background (already landed on `origin/elevation-scale` at `00fd7ab2e`)

- `design/DESIGN.md` (`### Elevation`, lines 179–193) already introduces the **"Shadow = floats"** principle, the E0–E3 elevation table, and consumer inventory.
- `web/console-nsh/components/elevation.ts` exports the canonical helpers `elev1`, `elev2`, `elev3`, and `elevPress`, sourcing every shadow colour from the theme's `solid-shadow` token via `shadowColor(alpha)` (`web/console-nsh/components/solidLook.ts`).
- `web/console-nsh/scripts/elevation.test.mjs` (wired into `web/console-nsh/scripts/test.sh` under `checks`) enforces that no `shadowColor(` call exists outside `components/elevation.ts` (other than the `export function shadowColor(` definition in `components/solidLook.ts`), and `web/console-nsh/tests/bar-shadows.test.tsx` tests the scale and cross-platform consistency.
- However, `design/DESIGN.md` line 193 still carries an **outdated** note claiming solid and outlined controls draw no outer shadows on Android (`SOLID_SHADOWS = platform.os !== "android"`) because of a now-fixed nsh 0.4.0 Android runtime bug (fixed in nsh 0.6.0). Stale Android shadow-disabled notes also remain in `design/mobile-popups.md` (line 61) and `web/console-nsh/PORTING.md` (lines 464–466).

#### 1. Promote elevation & shadow rules to a mandatory site-wide spec (`design/DESIGN.md`)

Expand and tighten `### Elevation` in `design/DESIGN.md` so it serves as the authoritative, project-wide standard (not just a `console-nsh` internal convention):

- **Core principle — Shadow = floats:** A drop shadow means one thing only: a surface floats above content at height *N*. Anything seated in document/layout flow takes **E0** (no shadow; hairline border only, e.g., in-page bars, non-floating `CapsuleToolbar`, `TodoCard`).
- **Canonical elevation scale (must stay 1:1 with `web/console-nsh/components/elevation.ts`):**
  - **E0** (in flow): none (hairline only) — in-page bars, non-floating `CapsuleToolbar`, `TodoCard`.
  - **E1** (`elev1()` — low floating controls): `0 1px 3px @0.08, 0 4px 14px @0.10` — `JumpToLatest`, `Tip`, `SettingsSaveBar`, `SettingsRestartBanner`, `Fab`, inactive `SoulStage` cards.
  - **E2** (`elev2()` — floating bars): `0 6px 20px @0.10, 0 1px 3px @0.06` — `PhoneBar`, `GlassCapsule` / `mobileBar`, floating `CapsuleToolbar`, `MobileBottomNav`, active `SoulStage` card.
  - **E3** (`elev3()` — overlays): `0 1px 2px @0.05, 0 12px 28px @0.14` — menu popups (preserving their `inset 0 1px 0 ${token("sheen")}` top highlight), dialogs (`DialogLayer`), floating side panels (`CoContributorPanel` / `CoContributors`, `ContactsPage`).
  - **Sinking transitions (`elevPress(progress)`):** interpolates smoothly from E2 (`progress = 0`) down to E1 (`progress = 1`), clamped to `[0, 1]`, for floating bars settling closer to the page (`MobileBottomNav`).
- **Shadow colour source:** Every floating level pairs a tight contact layer with a wider ambient layer, derived exclusively from the active theme's `solid-shadow` token via `shadowColor(alpha)` (soft navy on light palettes, deeper black on dark palettes).
- **Hard constraint:** No component, page, or test anywhere in the codebase may call `shadowColor(` directly or invent ad-hoc elevation drop shadows outside `web/console-nsh/components/elevation.ts`. All new floating surfaces must import `elev1`, `elev2`, `elev3`, or `elevPress` from `components/elevation.ts`.

#### 2. Explicitly separate control-state shadows from elevation — and forbid disabling them on Android

Spell out the boundary clearly in `design/DESIGN.md`:

- **Inset top highlight (sheen) and keyboard focus ring are NOT elevation.** Alongside tactile rest/hover/pressed button shadows, they are **control-state feedback** owned by `web/console-nsh/components/solidLook.ts` (`solidShadow`, `outlinedShadow`, `solidStateStyles`), intentionally separate from E0–E3.
- **Cross-platform parity (owner decision):** Control-state shadows (inset top sheen, keyboard focus ring, and rest/hover/pressed shadows) and elevation shadows **must NOT be disabled on Android**. They apply consistently across all platforms (web, desktop, iOS, and Android).

#### 3. Remove outdated "Android disables shadows" wording across docs

- **`design/DESIGN.md` (line 193):** Delete the stale `SOLID_SHADOWS = platform.os !== "android"` / "Android draws no outer shadows" sentence and replace it with the cross-platform control-state rule above (inset sheen, focus ring, and pressed/hover/rest shadows apply identically on all platforms).
- **`design/mobile-popups.md` (line 61):** Remove `(none on Android, where it would not follow the corners)` so the mobile popup surface table matches the cross-platform elevation spec.
- **`web/console-nsh/PORTING.md` (lines 464–466):** Remove (or mark resolved in nsh 0.6.0) the obsolete `Android (nsh 0.4.0)` bullet stating that `Button` drops its shadow on Android and forbidding `overflow-hidden` + outer shadow on pressables.

#### 4. Document machine enforcement

Document in `design/DESIGN.md` how the spec is enforced automatically in CI / local tests:

- `web/console-nsh/scripts/elevation.test.mjs` (run by `web/console-nsh/scripts/test.sh` as part of `checks`) scans `components/`, `pages/`, `lib/`, `tests/`, `App.tsx`, and `host.js` and fails if any `shadowColor(` call exists outside `components/elevation.ts` (other than its definition in `components/solidLook.ts`).
- `web/console-nsh/tests/bar-shadows.test.tsx` verifies the two-layer E1–E3 formulas, `elevPress` interpolation/clamping, light/dark token differentiation, and cross-platform (`android`, `ios`, `linux`) shadow parity.
- New floating components must consume `components/elevation.ts` directly so every check stays green without exceptions.

#### Context and constraints

- Start from `origin/elevation-scale` (commit `00fd7ab2e`, pushed to origin, not yet merged to `master`) so `design/DESIGN.md` and code changes stay synchronized without conflicting with the elevation-scale changes.
- Keep the code workaround removal and the authoritative spec wording / doc cleanup synchronized in this single item so `design/DESIGN.md`, `elevation.ts`, `solidLook.ts`, and the automated checks agree.
- Do **not** modify `.github/` workflows.

#### Acceptance criteria

1. `design/DESIGN.md` `### Elevation` accurately matches every export and formula in `web/console-nsh/components/elevation.ts` (`elev1`, `elev2`, `elev3`, `elevPress`), clearly states the site-wide mandatory scope, shade token source (`solid-shadow` via `shadowColor(alpha)`), and the "no `shadowColor(` outside `elevation.ts`" hard rule.
2. `design/DESIGN.md` explicitly distinguishes control-state shadows (`solidLook.ts`: inset top sheen, keyboard focus ring, tactile rest/hover/pressed shadows) from E0–E3 elevation, and states that they must apply consistently on all platforms and must not be disabled on Android.
3. Zero stale "Android disables shadows" / `SOLID_SHADOWS = platform.os !== "android"` wording remains in `design/DESIGN.md`, `design/mobile-popups.md`, or `web/console-nsh/PORTING.md`.
4. `design/DESIGN.md` documents the automated enforcement (`scripts/elevation.test.mjs` via `scripts/test.sh`, plus `tests/bar-shadows.test.tsx`) and the requirement that new floating components import recipes from `components/elevation.ts`.
5. `node --test scripts/elevation.test.mjs` and `web/console-nsh/scripts/test.sh` pass cleanly.

## factory · 2026-12-16 20:45
Built (fix round 1). Branch `factory/FT311-android-shadow-workaround-removal` at `745c4156`, based on `origin/elevation-scale` (`00fd7ab2`).

What was built
- `components/solidLook.ts`: `SOLID_SHADOWS` and its `platform` import are gone; `solidStateStyles` (inset sheen, keyboard-focus ring, rest/hover/pressed shadows) now applies on Android too.
- `components/ui.tsx`: `BUTTON_SHADOWS` removed, so outlined buttons draw `outlinedShadow` on Android; the `platform.os === "android" ? undefined :` gate and stale workaround comment on `DialogLayer` are gone.
- `components/chat/JumpToLatest.tsx`: `boxShadow: elev1()` applied unconditionally.
- `components/frame/MobileBottomNav.tsx` (`SheetLayer` `MENU_POPUP_STYLE`), `components/settings/CoContributors.tsx` and `pages/contacts/ContactsPage.tsx` (E3 `elev3()` panels): the remaining Android shadow conditionals removed, with their now-unused `platform` imports.
- Tests: `tests/fixtures/solid-buttons-app.tsx` and `tests/solid-buttons.test.tsx` — the `out-shadows` flag assertion replaced by `out-finish`, which checks full `solidStateStyles` parity between Android and Linux; `tests/bar-shadows.test.tsx` typing tightened for `nsh check`.
- Docs: `design/DESIGN.md` `### Elevation` promoted to the mandatory site-wide spec (E0–E3 1:1 with `components/elevation.ts`, `solid-shadow` colour source, the no-direct-`shadowColor(` hard rule, control-state vs elevation boundary, cross-platform parity, automated enforcement); the stale Android note removed. `design/mobile-popups.md` "none on Android" removed. `web/console-nsh/PORTING.md` nsh 0.4.0 bullet marked resolved in nsh 0.6.0.
- `web/console-nsh/nsh.lock`: `nsh-extra` 0.8.0 → 0.9.0, its own commit: the installed toolchain (`nsh 0.9.0`) rewrites the lock on `nsh check`.

Decisions
- All four remaining Android E3 overlay conditionals removed (`SheetLayer`, `DialogLayer`, `CoContributors`, `ContactsPage`): each existed only for the pre-0.6.0 clipping/press reparenting and pre-0.8.0 non-rounded-corner Android bugs. Note 2 requires cross-platform parity for elevation shadows too, so removing them follows the owner's words; the plan's "keep surface-elevation gates" line does not survive Note 2. The review should judge this.
- Non-shadow Android gates kept untouched: safe-area, keyboard, `ArtifactPreviewCard` `IN_WINDOW`, `corners.ts` WebView clip guard.
- Kept `nsh.lock` in its own commit, separate from code and docs.

Installs
- None.

Test result
- `node --test scripts/elevation.test.mjs`: pass (1/1).
- `nsh check` in `web/console-nsh`: pass, 0 errors.
- `nsh test --web-host tests/noHost.js tests/solid-buttons.test.tsx`: pass (9/9), including "Android draws the full solid finish (same as linux), and its solid buttons still take presses".
- `nsh test --web-host tests/noHost.js tests/bar-shadows.test.tsx`: pass (4/4).
- `web/console-nsh/scripts/test.sh`: 245 files, 17 failed. The failing set is byte-identical to the same run on the unmodified start point `00fd7ab2` (verified by running the suite in a separate worktree at that commit): all 17 fail as pre-existing `nsh 0.9.0` headless hit-test errors (`is covered: a press there reaches …`). None is a shadow, dialog, sheet, nav or contacts test this item touches.
- `test = gofmt/vet/go test`: gofmt clean, `go vet ./...` clean, `go test ./...` green except one pre-existing failure in `internal/rolesets` (`TestMigrationAddsTheTables`: `migration 15 (give jobs a direct coder): SQL logic error: duplicate column name: coder`), reproduced identically on the unmodified start point.

Not checked
- No Android device: an on-device check is left for the owner — button presses still register, and no flicker on the overflow-hidden + active clip switch.

## factory · review · 2026-12-16 21:20
head: 745c4156a3d7…
verdict: pass
notes:
- [P3] design/DESIGN.md:202: the new spec says the bar tests verify the E1–E3 formulas and `elevPress`; they only sample layer geometry, endpoints/clamping, E1 palette split and per-platform consistency, and the E3 regex would accept a fully transparent ambient alpha (`0 12px 28px …00`). Weaken the wording, or assert an intermediate progress value and the ambient alphas.

## factory · review · 2026-12-16 22:27
head: 745c4156eea72…
verdict: fix
fix:
- [P2] web/console-nsh/nsh.lock:6: the lock now pins `nsh-extra 0.9.0`, but the console's `nsh.json` declares `"nsh-extra": "^0.8.0"`, `desktop/nsh/Cargo.toml` pins `nsh-extra = "=0.8.0"` and `desktop/nsh/Cargo.lock` holds 0.8.0, and CI installs nsh `v0.8.0` (the `setup-desktop-build` action's default, which no workflow overrides). The lock commit `745c4156` rides an unrelated toolchain bump on a shadow-removal item and leaves the console lock inconsistent with the version the repository declares and CI installs. Drop the lock commit and keep `nsh.lock` at 0.8.0; if a bump is genuinely wanted, it goes in its own item together with `nsh.json`, `desktop/nsh/Cargo.toml` and `Cargo.lock`.
notes:
- [P3] web/console-nsh/tests/solid-buttons.test.tsx:202: the test is named "Android draws the full solid finish", but the fixture's `out-finish` reads `solidStateStyles()` directly (`tests/fixtures/solid-buttons-app.tsx:24`), never through `Button`/`CircleButton`. It therefore proves the style function is platform-independent, not that the controls draw it: re-adding a `platform.os === "android"` override inside `Button` would leave it green. Read the drawn `boxShadow` off the rendered controls (as `bar-shadows.test.tsx` does for its bars), or narrow the name.
- [P3] design/DESIGN.md:202: this line, added with the spec, still overstates the automated coverage: `bar-shadows.test.tsx` samples layer geometry, the `elevPress` endpoints and clamping, the E1 palette split and per-platform equality, but asserts no intermediate `elevPress` value, and its E3 regex would accept a fully transparent ambient alpha. Same note as the previous review, carried forward: weaken the wording, or assert an intermediate progress value and the ambient alphas.

## factory · 2026-12-16 22:40
Built (fix round 2). Branch `factory/FT311-android-shadow-workaround-removal` at `d6b8a5ac`, based on `origin/elevation-scale` (`00fd7ab2`).

What was built
- `web/console-nsh/nsh.lock`: restored to `nsh-extra 0.8.0` in a new forward commit (`04f916f8`), so the branch no longer rides a toolchain bump. `git diff origin/elevation-scale -- web/console-nsh/nsh.lock` is empty.
- `web/console-nsh/components/ui.tsx`: added `ButtonShadowSnapshot` and `probeButtonShadows` on `TipButton` (inert unless a test registers a listener), so tests can read the actual `boxShadow` props passed to `BaseButton` by rendered `Button`, `CircleButton` and `CapsuleButton`.
- `web/console-nsh/tests/solid-buttons.test.tsx` and its fixture: the direct `solidStateStyles()` readout is replaced by `probeButtonShadows` assertions on the drawn `boxShadow` of rendered controls (primary/danger/highlight/set-dark/selected, circle, capsule) on Android vs Linux — a platform override inside `Button` would now fail the test.
- `web/console-nsh/tests/bar-shadows.test.tsx` and its fixture: loose regexes tightened to the exact two-layer E1-E3 formulas (non-zero contact and ambient alphas, strictly darker alphas in dark palettes), plus intermediate `elevPress(0.5)` interpolation checks on android/ios/linux, so `design/DESIGN.md` does not overstate what the test proves.

Decisions
- The `nsh.lock` bump was dropped by a new revert commit rather than by rewriting the pushed history.
- Both P3 notes were fixed by strengthening the tests rather than weakening the wording. Expected elevation colours in `bar-shadows.test.tsx` are computed from `theme.json` without calling `shadowColor(`, keeping the `elevation.test.mjs` invariant green.

Installs
- None.

Test result
- `node --test scripts/elevation.test.mjs`: pass (1/1).
- `nsh check` in `web/console-nsh`: pass, 0 errors. Note: the installed `nsh 0.9.0` on this host rewrites `nsh.lock` on every `nsh` invocation; the file was restored to the 0.8.0 state after the runs, and the committed tree is pinned to 0.8.0.
- `web/console-nsh/scripts/test.sh tests/solid-buttons.test.tsx tests/bar-shadows.test.tsx`: pass (2 files, 0 failed).
- `test = gofmt/vet/go test`: gofmt clean, `go vet ./...` clean; `go test ./...` green except the pre-existing `internal/rolesets` `TestMigrationAddsTheTables` failure, verified to reproduce on the unmodified start point `00fd7ab2` in a separate worktree.

Not checked
- No Android device: an on-device check is left for the owner — button presses still register, and no flicker on the overflow-hidden + active clip switch.

## factory · review · 2026-12-16 23:45
head: d6b8a5acec75…
verdict: pass
notes:
- [P2] web/console-nsh/components/frame/MobileBottomNav.tsx:255: the `SheetLayer` gate that came off is the one that mattered on Android: `MENU_POPUP_STYLE.boxShadow` is `inset 0 1px 0 ${token("sheen")}, ${elev3()}`, so the phone popup sheet now casts an outer E3 shadow while it is `overflow-hidden`, and its children are pressed (`mobile-nav-more`, `mobile-nav-agent`). The nsh 0.4.0 measurement shield existed exactly for that combination on Android (PORTING.md, `### Android (nsh 0.4.0)`), and FT296's own review note (2026-12-13) flagged this sheet as still unverified before FT296 left it out of scope. Nothing in this item re-verifies it: no Android device, and headless press tests do not exercise Android's touch dispatch. Settle it on a device (or with nsh's Android build) and record the result, or keep the sheet's gate and lift it in the item that verifies it.
- [P2] web/console-nsh/components/ui.tsx:2628: same question in the `DialogLayer` narrow branch: the phone popup's box is `overflow-hidden` (ui.tsx:2623) and now draws `MENU_POPUP_STYLE.boxShadow` on Android, with presses inside it (the scrim's own comment, ui.tsx:2604, says Android hands an untaken touch to the views behind).
- [P2] web/console-nsh/components/chat/JumpToLatest.tsx:53 and the `Fab` (ui.tsx:3510): the E1 shadows the item asks for are correct, but that box is `overflow-hidden` and pressable, so if the old Android reparenting bug still has any reach past the nsh 0.6.0 fix the press goes, not the shadow. A device check covers both this and the two above in one pass.
- [P3] the Android coverage the tests now give is headless: `probeButtonShadows` reads the `boxShadow` props `Button`/`CircleButton`/`CapsuleButton` pass, and the Android runs use the Android host (`tests/solid-buttons.test.tsx:202`, `tests/bar-shadows.test.tsx:70`), so real touch dispatch stays uncovered. Same gap as the item's own "not checked" note.
- [P3] web/console-nsh/PORTING.md:464: the `### Android (nsh 0.4.0)` heading still says 0.4.0 while paragraph 2 under it now reads as resolved (`…used to lose its presses… now keep their shadows on Android too`). The heading is a catalog of that version's quirks, so this is wording only.

## factory · 2026-12-17 00:10
Shipped. Merged into master as 439c6d4ed (no conflicts; the branch's base origin/elevation-scale came along, as the item asked). Tagged v0.3.196 and pushed atomically with master. No linked issue or PR to close; no clean in ship, branch factory/FT311-android-shadow-workaround-removal kept.

Test note on the merged base: gofmt and go vet clean; go test green except the pre-existing internal/rolesets TestMigrationAddsTheTables failure, reproduced on a clean origin/master worktree (base failure, not fixed on this branch). Console: nsh check pass; scripts/test.sh 245 files 17 failed, the same pre-existing nsh 0.9.0 headless hit-test set recorded at the build and review; the two test files this item changes (solid-buttons, bar-shadows) pass, and scripts/elevation.test.mjs passes. nsh.lock restored to the committed 0.8.0 state after the nsh runs. Owner's hand check on an Android device still open.

## factory · review · 2026-12-17 00:05
head: d6b8a5acec75…
verdict: pass
notes:
- [P3] web/console-nsh/components/frame/MobileBottomNav.tsx:258: on Android the More and Agent popup sheets now keep `MENU_POPUP_STYLE.boxShadow` (`inset 0 1px 0 sheen`, `elev3()`) on an `overflow-hidden` box, and their inner options are pressed. The original gate was for the pre-0.8.0 corner-following bug, and the clip-swallows-presses bug is recorded as fixed in nsh 0.6.0 (PORTING.md), so nothing here points at a live Android defect; but no Android device or native build was run, and headless press tests do not exercise Android's touch dispatch. Settle it on a device — sheet options respond, no flicker on the overflow-hidden + active clip switch — and check DialogLayer and the solid buttons in the same pass.

## factory · 2026-12-17 00:15
The 00:04 review run re-reviewed head d6b8a5acec75, already passed at 23:45, and left its section as a fragment file in review/ (no header, no thread) because the item had already moved to ready/. Its section is appended above verbatim; the fragment file is removed. Nothing else changed.
