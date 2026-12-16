# Codify site-wide elevation & shadow design specification

## lyric · 2026-12-16 19:56
Promote the elevation and shadow scale from an internal `console-nsh` convention to a **mandatory site-wide design specification** in `design/DESIGN.md`, and remove all stale "shadows disabled on Android" notes across the design and porting docs.

### Background (already landed on `origin/elevation-scale` at `00fd7ab2e`)

- `design/DESIGN.md` (`### Elevation`, lines 179–193) already introduces the **"Shadow = floats"** principle, the E0–E3 elevation table, and consumer inventory.
- `web/console-nsh/components/elevation.ts` exports the canonical helpers `elev1`, `elev2`, `elev3`, and `elevPress`, sourcing every shadow colour from the theme's `solid-shadow` token via `shadowColor(alpha)` (`web/console-nsh/components/solidLook.ts`).
- `web/console-nsh/scripts/elevation.test.mjs` (wired into `web/console-nsh/scripts/test.sh` under `checks`) enforces that no `shadowColor(` call exists outside `components/elevation.ts` (other than the `export function shadowColor(` definition in `components/solidLook.ts`), and `web/console-nsh/tests/bar-shadows.test.tsx` tests the scale and cross-platform consistency.
- However, `design/DESIGN.md` line 193 still carries an **outdated** note claiming solid and outlined controls draw no outer shadows on Android (`SOLID_SHADOWS = platform.os !== "android"`) because of a now-fixed nsh 0.4.0 Android runtime bug (fixed in nsh 0.6.0; code removal tracked in FT311). Stale Android shadow-disabled notes also remain in `design/mobile-popups.md` (line 61) and `web/console-nsh/PORTING.md` (lines 464–466).

### 1. Promote elevation & shadow rules to a mandatory site-wide spec (`design/DESIGN.md`)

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

### 2. Explicitly separate control-state shadows from elevation — and forbid disabling them on Android

Spell out the boundary clearly in `design/DESIGN.md`:

- **Inset top highlight (sheen) and keyboard focus ring are NOT elevation.** Alongside tactile rest/hover/pressed button shadows, they are **control-state feedback** owned by `web/console-nsh/components/solidLook.ts` (`solidShadow`, `outlinedShadow`, `solidStateStyles`), intentionally separate from E0–E3.
- **Cross-platform parity (owner decision):** Control-state shadows (inset top sheen, keyboard focus ring, and rest/hover/pressed shadows) and elevation shadows **must NOT be disabled on Android**. They apply consistently across all platforms (web, desktop, iOS, and Android).

### 3. Remove outdated "Android disables shadows" wording across docs

- **`design/DESIGN.md` (line 193):** Delete the stale `SOLID_SHADOWS = platform.os !== "android"` / "Android draws no outer shadows" sentence and replace it with the cross-platform control-state rule above (inset sheen, focus ring, and pressed/hover/rest shadows apply identically on all platforms).
- **`design/mobile-popups.md` (line 61):** Remove `(none on Android, where it would not follow the corners)` so the mobile popup surface table matches the cross-platform elevation spec.
- **`web/console-nsh/PORTING.md` (lines 464–466):** Remove (or mark resolved in nsh 0.6.0) the obsolete `Android (nsh 0.4.0)` bullet stating that `Button` drops its shadow on Android and forbidding `overflow-hidden` + outer shadow on pressables.

### 4. Document machine enforcement

Document in `design/DESIGN.md` how the spec is enforced automatically in CI / local tests:

- `web/console-nsh/scripts/elevation.test.mjs` (run by `web/console-nsh/scripts/test.sh` as part of `checks`) scans `components/`, `pages/`, `lib/`, `tests/`, `App.tsx`, and `host.js` and fails if any `shadowColor(` call exists outside `components/elevation.ts` (other than its definition in `components/solidLook.ts`).
- `web/console-nsh/tests/bar-shadows.test.tsx` verifies the two-layer E1–E3 formulas, `elevPress` interpolation/clamping, light/dark token differentiation, and cross-platform (`android`, `ios`, `linux`) shadow parity.
- New floating components must consume `components/elevation.ts` directly so every check stays green without exceptions.

### Context and constraints

- Start from `origin/elevation-scale` (commit `00fd7ab2e`, pushed to origin, not yet merged to `master`) — or on top of FT311 once merged — so `design/DESIGN.md` does not conflict with the elevation-scale changes.
- Code removal of `SOLID_SHADOWS` and Android shadow conditionals is owned by FT311 (`FT311-android-shadow-workaround-removal.md`); this item owns the authoritative spec wording, doc cleanup, and verification that the spec matches `elevation.ts` and the automated checks.
- Do **not** modify `.github/` workflows.

### Acceptance criteria

1. `design/DESIGN.md` `### Elevation` accurately matches every export and formula in `web/console-nsh/components/elevation.ts` (`elev1`, `elev2`, `elev3`, `elevPress`), clearly states the site-wide mandatory scope, shade token source (`solid-shadow` via `shadowColor(alpha)`), and the "no `shadowColor(` outside `elevation.ts`" hard rule.
2. `design/DESIGN.md` explicitly distinguishes control-state shadows (`solidLook.ts`: inset top sheen, keyboard focus ring, tactile rest/hover/pressed shadows) from E0–E3 elevation, and states that they must apply consistently on all platforms and must not be disabled on Android.
3. Zero stale "Android disables shadows" / `SOLID_SHADOWS = platform.os !== "android"` wording remains in `design/DESIGN.md`, `design/mobile-popups.md`, or `web/console-nsh/PORTING.md`.
4. `design/DESIGN.md` documents the automated enforcement (`scripts/elevation.test.mjs` via `scripts/test.sh`, plus `tests/bar-shadows.test.tsx`) and the requirement that new floating components import recipes from `components/elevation.ts`.
5. `node --test scripts/elevation.test.mjs` and `web/console-nsh/scripts/test.sh` pass cleanly.
