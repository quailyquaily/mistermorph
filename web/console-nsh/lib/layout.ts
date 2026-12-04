// The window's layout: the phone layout (bottom navigation, one column) at and below the
// breakpoint, the desktop layout (sidebar, columns) above it. Width alone decides it, on every
// platform: a narrow desktop window has the phone layout, a wide tablet the desktop one.
// lib/shell.ts hands these on to the frame; lib/shortcutPolicy.ts reads the same signal.
import { computed, platform, windowSize } from "nsh";

/** Below this width the sidebar gives way to the bottom navigation. */
export const MOBILE_BREAKPOINT = 980;
export const isMobile = computed(() => windowSize().width <= MOBILE_BREAKPOINT);

/**
 * At the standard text size, a phone this wide and up has room for a phone grid's full column
 * count (two theme cards, three channel tiles); multiply by `textScale()` for enlarged text.
 */
export const NARROW_PHONE = 300;

/** Below this window width every popup takes the phone's presentation, whatever points at it. */
export const DIALOG_SHEET_WIDTH = 720;

/**
 * Whether popups take the phone's presentation (design/mobile-popups.md): the floating paper of
 * More and the agent switcher, for every dialog, menu, select, date picker and picker bubble. A
 * window narrower than DIALOG_SHEET_WIDTH (a phone upright, a narrow browser window), or a touch
 * screen within the phone layout's width (a phone on its side: MOBILE_BREAKPOINT).
 * Wider windows keep the desktops' dialogs and dropdowns. Reactive.
 */
export function mobilePopups() {
  const width = windowSize().width;
  return width < DIALOG_SHEET_WIDTH || (!platform.desktop && width <= MOBILE_BREAKPOINT);
}

/**
 * Whether a dropdown (a menu, a select, a date picker) is a `PopupSheet`: on phones, and on every
 * other touch screen, where nsh/base cannot anchor it to its trigger and would draw a sheet flush
 * with the screen's bottom edge, sliding up. Reactive.
 */
export function popupSheets() {
  return !platform.desktop || mobilePopups();
}

/** Whether dialogs are the phone's floating paper (`mobilePopups`). Reactive. */
export function dialogIsSheet() {
  return mobilePopups();
}

/**
 * Whether a filter over a list (a picker, a picker dialog) takes the focus as it opens. On desktop
 * windows it does, so typing filters at once; with the phone's popups (`mobilePopups`) it does not,
 * so the software keyboard comes up only once the filter is pressed. Reactive.
 */
export function filtersTakeFocus() {
  return !mobilePopups();
}
