// Centralized visual tokens and helpers for the console's capsule controls, concentric switches,
// and field/composer focus halos. Keep every capsule surface, compact pill metric, switch track,
// and 3pt focus aura defined here so components share one source of truth alongside `corners.ts`,
// `elevation.ts`, and `solidLook.ts`.
import { token, type ViewStyle } from "nsh";
import { glassClass, glassStyle } from "../lib/glass";
import { elev2 } from "./elevation";
import { withAlpha } from "./motion/color";
import { motionMs } from "./motion/tokens";

/* ---------- capsule containers & compact pill geometry ---------- */

/** Inner padding and inter-item gap of a compact 44pt capsule pill (`ToolbarPill`, `HeadTabs`, compact `CapsuleToolbar`, `Tabs iconOnly`). */
export const CAPSULE_PAD = 2;
export const CAPSULE_GAP = 2;
/** Diameter of each circular control inside a 44pt capsule pill (`CIRCLE_BUTTON_SIZES.md`). */
export const CAPSULE_ITEM_SIZE = 38;
/** Total outer height of a compact capsule pill, 1pt hairline border included (`38 + 2*2 + 2 = 44`). */
export const CAPSULE_HEIGHT = CAPSULE_ITEM_SIZE + 2 * CAPSULE_PAD + 2;

/** Unified height for search and filter inputs: 38pt (`sm`) on desktop, 44pt (`md`, touch target) on mobile. */
export const FILTER_DESKTOP_HEIGHT = CAPSULE_ITEM_SIZE;
export const FILTER_MOBILE_HEIGHT = CAPSULE_HEIGHT;
export const filterFieldSize = (mobile: boolean): "md" | "sm" => (mobile ? "md" : "sm");

/** Outer width of a compact capsule pill holding `count` circular items; 0 for none. */
export const capsuleWidth = (count: number): number =>
  count <= 0 ? 0 : count * CAPSULE_ITEM_SIZE + (count - 1) * CAPSULE_GAP + 2 * CAPSULE_PAD + 2;

/**
 * Shared class list for every capsule / island container:
 * - `floating = false` (bars, desktop headers, inline icon tabs): flat `bg-card` with `border-line-faint` and no shadow.
 * - `floating = true` (`PhoneBar`, floating `CapsuleToolbar`, `JumpToLatest`, `SettingsSaveBar`): glass fill where available (`bg-card/78` over blur, solid `bg-card` otherwise) with `border-line-faint`.
 */
export function capsuleClass(floating = false): string {
  return `rounded-full border border-line-faint ${floating ? glassClass("nav") : "bg-card"}`;
}

/** Capsule container class on the dark terminal surface (`Workbench` `#1b1f3b`). */
export const CAPSULE_DARK_CLASS = "rounded-full border border-white/10 bg-white/6";

/**
 * Shared inline style for every capsule / island container:
 * - `floating = false`: `{}` (no backdrop blur and no drop shadow).
 * - `floating = true`: backdrop blur (where enabled) + E2 floating shadow (`elev2()`).
 */
export function capsuleStyle(floating = false): Record<string, unknown> {
  return floating ? { ...glassStyle(), boxShadow: elev2() } : {};
}

/* ---------- field & composer focus halo ---------- */

/** Crisp 1pt `blue` accent border + 3pt 12% soft halo (no drop shadow), evaluated at focus time for active theme support. */
export const FIELD_FOCUS = {
  get borderColor() {
    return String(token("blue"));
  },
  get boxShadow() {
    return `0 0 0 3px ${withAlpha(String(token("blue")), 0.12)}`;
  },
};

/** Matching 3pt soft focus halo on the dark terminal surface (`Workbench` `#1b1f3b`). */
export const FIELD_DARK_FOCUS = {
  borderColor: "rgba(232, 238, 245, 0.55)",
  boxShadow: "0 0 0 3px rgba(232, 238, 245, 0.12)",
} as const;

/** Shared transition for inputs, pickers, and composers taking `FIELD_FOCUS`. */
export const FIELD_FOCUS_TRANSITION = {
  transitionProperty: "colors, box-shadow",
  transitionDuration: 200,
  transitionTimingFunction: "ease-in-out",
} as const;

/* ---------- concentric capsule switch ---------- */

/** A switch's track: 38 by 22pt full capsule pill (`rounded-full`). */
export const SWITCH_TRACK_CORNERS = "rounded-full";
/** A switch's thumb: 16pt concentric circle (`rounded-full`, inset 3pt by 1pt hairline + 2pt padding). */
export const SWITCH_THUMB_CORNERS = "rounded-full";

export const SWITCH_TRACK_CLASS =
  `h-[22px] w-[38px] ${SWITCH_TRACK_CORNERS} border border-line-soft bg-segment p-[2px] transition duration-180 ` +
  `group-hover:border-line group-focus-visible:ring-2 group-focus-visible:ring-ring/40 ` +
  `checked:border-primary-line checked:bg-primary group-hover:checked:bg-primary-hover`;

export const SWITCH_THUMB_CLASS =
  `size-4 ${SWITCH_THUMB_CORNERS} bg-white/95 ring-1 ring-black/6 shadow-xs ` +
  `checked:translate-x-4 checked:bg-primary-foreground checked:ring-transparent`;

/** The switch knob's spring across the track (none under reduced motion). */
export function switchThumbStyle(): ViewStyle {
  return {
    transitionProperty: "transform, background-color",
    transitionDuration: motionMs(240),
    transitionTimingFunction: "cubic-bezier(0.3, 1.35, 0.5, 1)",
  };
}
