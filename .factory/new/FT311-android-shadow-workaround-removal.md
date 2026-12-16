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
