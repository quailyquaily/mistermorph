// A side pane's width on a wide window (components/ui.tsx `SidePane`):
// its left edge is dragged, or moved with the arrow keys, and the width is kept for every pane and
// across visits. On a phone the pane is a share of the window and has no edge to drag.
import { cleanup, keymap, PanResponder, signal, untracked, View, windowSize } from "nsh";
import { translate } from "../../lib/core/context.js";
import { localStore } from "../../lib/platform";
import { isMobile } from "../../lib/shell";

const t = (key: string) => String(translate(key, null as never));
const STORAGE_KEY = "mistermorph_console_side_pane_width_v1";
/** The width it has until it is dragged (the drawer's old `max-w-md`). */
export const SIDE_PANE_WIDTH = 448;
const MIN_WIDTH = 360;
/** What it leaves of the window at its widest, so the scrim can still be pressed to close it. */
const MIN_BESIDE = 160;
/** How wide the strip that takes the drag is; half of it lies outside the pane's hairline. */
const GRAB = 10;
/** An arrow key's step. */
const KEY_STEP = 24;

const stored = Number(localStore.getItem(STORAGE_KEY));
const kept = signal(Number.isFinite(stored) && stored > 0 ? stored : SIDE_PANE_WIDTH);

/** `width` within what a window `room` wide allows. */
export function clampSidePaneWidth(width: number, room: number) {
  const most = Math.max(MIN_WIDTH, room - MIN_BESIDE);
  return Math.round(Math.min(most, Math.max(MIN_WIDTH, Number.isFinite(width) ? width : SIDE_PANE_WIDTH)));
}

/** On a wide window the pane is a card this far off the window's top, right and bottom (the Contacts panel's gap). */
export const SIDE_PANE_INSET = 12;

/** A side pane's width now: the kept one within the window on a wide window, a phone's share otherwise. */
export function sidePaneWidth() {
  const room = windowSize().width;
  return isMobile() ? Math.min(room * 0.88, SIDE_PANE_WIDTH) : clampSidePaneWidth(kept(), room);
}

/** What the pane takes of the window's width: its card and the gap at its right on a wide window. */
export function sidePaneRoom() {
  return sidePaneWidth() + (isMobile() ? 0 : SIDE_PANE_INSET);
}

function setWidth(next: number, remember: boolean) {
  const value = clampSidePaneWidth(next, untracked(() => windowSize().width));
  kept.set(value);
  if (remember) localStore.setItem(STORAGE_KEY, String(value));
}

/**
 * The pane's left edge, to drag: put it last inside the pane's popup (which is `relative`). Nothing
 * on a phone. It draws nothing at rest (the pane's hairline is the edge); a line shows on hover,
 * focus and while dragged. `offset` moves it in from the popup's left (a pane with a gap around
 * its card).
 */
export function SidePaneResizer(props: { offset?: number }) {
  const dragging = signal(false);
  let start = 0;
  const end = () => {
    if (!untracked(dragging)) return;
    dragging.set(false);
    setWidth(untracked(kept), true);
  };
  const pan = PanResponder.create({
    onStartShouldSetPanResponder: () => true,
    onMoveShouldSetPanResponder: () => true,
    onPanResponderGrant: () => {
      start = untracked(sidePaneWidth);
      dragging.set(true);
    },
    // The pane is at the right: a drag to the left widens it.
    onPanResponderMove: (_event, gesture) => setWidth(start - gesture.dx, false),
    onPanResponderTerminationRequest: () => false,
    onPanResponderRelease: end,
    onPanResponderTerminate: end,
  });
  const step = (by: number) => setWidth(untracked(sidePaneWidth) + by, true);
  let unbind: (() => void) | null = null;
  const stopKeys = () => {
    unbind?.();
    unbind = null;
  };
  cleanup(() => {
    stopKeys();
    end();
  });
  return (
    <If when={!isMobile()}>
      <View
        {...pan.panHandlers}
        role="adjustable"
        focusable
        accessibilityLabel={t("side_pane_resize")}
        accessibilityValue={{ min: MIN_WIDTH, max: clampSidePaneWidth(Infinity, windowSize().width), now: sidePaneWidth() }}
        onFocus={() => {
          stopKeys();
          unbind = keymap.bind({ left: () => step(KEY_STEP), right: () => step(-KEY_STEP) });
        }}
        onBlur={stopKeys}
        class="group absolute bottom-0 top-0 items-center"
        style={{ left: (props.offset ?? 0) - GRAB / 2, width: GRAB, cursor: "col-resize" }}
        testID="side-pane-edge"
      >
        <View class={`h-full w-0.5 transition-colors duration-160 group-hover:bg-blue-light/70 group-focus:bg-blue-light/70 ${dragging() ? "bg-blue-light/70" : ""}`} />
      </View>
    </If>
  );
}
