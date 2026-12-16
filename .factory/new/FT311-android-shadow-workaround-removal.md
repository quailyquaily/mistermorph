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
