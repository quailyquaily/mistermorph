// The console's elevation scale (design/DESIGN.md): a drop shadow says one thing alone, that a
// surface floats above the content at height N (E0 in flow: hairline, no shadow; E1–E3 floating).
// Every level pairs a tight contact layer with a wider ambient layer, coloured from `solid-shadow`
// via `shadowColor` so light and dark palettes keep their own depth.
//
// Control-state shadows on solid and outlined buttons live in `components/solidLook.ts`: those are
// tactile press/hover states, not surface elevation, and stay separate from this scale.
import { shadowColor } from "./solidLook";

type TokenReader = Parameters<typeof shadowColor>[1];

const round = (value: number) => Math.round(value * 1000) / 1000;

/** E1: small floating controls close to the page (JumpToLatest, tooltips, SaveBar, FAB). */
export function elev1(read?: TokenReader): string {
  return `0 1px 3px ${shadowColor(0.08, read)}, 0 4px 14px ${shadowColor(0.1, read)}`;
}

/** E2: floating bars and capsules (PhoneBar, GlassCapsule, floating CapsuleToolbar, MobileBottomNav). */
export function elev2(read?: TokenReader): string {
  return `0 6px 20px ${shadowColor(0.1, read)}, 0 1px 3px ${shadowColor(0.06, read)}`;
}

/** E3: overlays above the page (menus with their inset sheen, dialogs, floating side panels). */
export function elev3(read?: TokenReader): string {
  return `0 1px 2px ${shadowColor(0.05, read)}, 0 12px 28px ${shadowColor(0.14, read)}`;
}

/**
 * Interpolates from E2 (`progress = 0`) down to E1 (`progress = 1`), clamped to [0, 1].
 * Used by the sinking mobile bottom navigation as it settles closer to the page.
 */
export function elevPress(progress: number, read?: TokenReader): string {
  const p = Math.max(0, Math.min(1, progress));
  return `0 ${round(6 - 2 * p)}px ${round(20 - 6 * p)}px ${shadowColor(0.1, read)}, 0 1px 3px ${shadowColor(round(0.06 + 0.02 * p), read)}`;
}
