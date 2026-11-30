// A press target's size. A finger needs 44pt (Apple's guideline, and the head tabs' circle on a
// phone: components/shared/HeadTabs.tsx `HEAD_TAB_TOUCH`); the console's default button is 38pt
// tall, and so are the controls drawn to its height (a round button, the toolbar pill, a bar's
// capsule toolbar). Those take their presses in the room around them too (`hitSlop`), up to 44pt:
// nothing is drawn larger and nothing moves. One rule for every window, the phone's and the
// desktop's: a wide window may be a touch screen too, and a pointer loses nothing by it.

/** The side a finger needs, in points. */
export const TOUCH_TARGET = 44;
/** The most room a control takes on one side: a 24pt button reaches 36pt, not into the row above it. */
export const TOUCH_SLOP_MAX = 6;

export interface TouchSlop {
  top: number;
  bottom: number;
  left: number;
  right: number;
}

/**
 * The room around a control `height` tall that takes its presses too, so its target is 44pt tall;
 * given its `width` (a square or round one), 44pt wide as well. Beside neighbours `gap` apart it
 * takes at most half the gap on each side, so two targets never overlap. Nothing (`undefined`) for
 * a control that is large enough.
 */
export function touchSlopFor(height: number, width?: number, gap?: number): TouchSlop | undefined {
  const room = (side: number) => Math.min(TOUCH_SLOP_MAX, Math.max(0, Math.ceil((TOUCH_TARGET - side) / 2)));
  const vertical = room(height);
  const horizontal = width === undefined ? 0 : Math.min(room(width), gap === undefined ? TOUCH_SLOP_MAX : Math.max(0, gap / 2));
  if (vertical <= 0 && horizontal <= 0) return undefined;
  return { top: vertical, bottom: vertical, left: horizontal, right: horizontal };
}

/** A control's room for presses (`touchSlopFor`), in every window. */
export const touchSlop = touchSlopFor;
