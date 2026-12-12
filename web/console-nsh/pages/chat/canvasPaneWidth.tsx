// The canvas sidebar's width on a wide window (ChatPage's right column while it shows a plugin's
// page): its left edge is dragged, or moved with the arrow keys, from the width it has always had
// up to the conversation's own (the two then share their room in halves). The width is kept for
// every conversation and across visits. Built as the side panes' edge is
// (components/shared/sidePaneWidth.tsx).
import { cleanup, keymap, PanResponder, signal, untracked, View } from "nsh";
import { translate } from "../../lib/core/context.js";
import { localStore } from "../../lib/platform";
import { Tip } from "../../components/ui";

const t = (key: string) => String(translate(key, null as never));
const STORAGE_KEY = "mistermorph_console_canvas_pane_width_v1";
/** The width it has until it is dragged, and its least. */
export const CANVAS_PANE_WIDTH = 440;
/** How wide the strip that takes the drag is; half of it lies outside the pane. */
const GRAB = 10;
/** An arrow key's step. */
const KEY_STEP = 24;

const stored = Number(localStore.getItem(STORAGE_KEY));
const kept = signal(Number.isFinite(stored) && stored > 0 ? stored : CANVAS_PANE_WIDTH);

/** `width` within what `room` allows: the room is the conversation's and the pane's together. */
export function clampCanvasPaneWidth(width: number, room: number) {
  const most = Math.max(CANVAS_PANE_WIDTH, Math.floor(room / 2));
  return Math.round(Math.min(most, Math.max(CANVAS_PANE_WIDTH, Number.isFinite(width) ? width : CANVAS_PANE_WIDTH)));
}

/** The pane's width now: the kept one within the room. */
export function canvasPaneWidth(room: number) {
  return clampCanvasPaneWidth(kept(), room);
}

/**
 * The pane's left edge, to drag: put it last inside the pane (which is `relative`). Its handle is
 * the workbench's pill, upright in the middle of the gap at the pane's left, shown only on hover,
 * focus and while dragged. `room` is the width the
 * conversation and the pane share; `offset` moves the edge in from the pane's left (its gap).
 */
export function CanvasPaneResizer(props: { room: () => number; offset?: number }) {
  const dragging = signal(false);
  let start = 0;
  const now = () => canvasPaneWidth(props.room());
  const set = (next: number, remember: boolean) => {
    const value = clampCanvasPaneWidth(next, untracked(props.room));
    kept.set(value);
    if (remember) localStore.setItem(STORAGE_KEY, String(value));
  };
  const end = () => {
    if (!untracked(dragging)) return;
    dragging.set(false);
    set(untracked(now), true);
  };
  const pan = PanResponder.create({
    onStartShouldSetPanResponder: () => true,
    onMoveShouldSetPanResponder: () => true,
    onPanResponderGrant: () => {
      start = untracked(now);
      dragging.set(true);
    },
    // The pane is at the right: a drag to the left widens it.
    onPanResponderMove: (_event, gesture) => set(start - gesture.dx, false),
    onPanResponderTerminationRequest: () => false,
    onPanResponderRelease: end,
    onPanResponderTerminate: end,
  });
  const step = (by: number) => set(untracked(now) + by, true);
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
    <View
      {...pan.panHandlers}
      role="adjustable"
      focusable
      accessibilityLabel={t("side_pane_resize")}
      accessibilityValue={{ min: CANVAS_PANE_WIDTH, max: clampCanvasPaneWidth(Infinity, props.room()), now: now() }}
      onFocus={() => {
        stopKeys();
        unbind = keymap.bind({ left: () => step(KEY_STEP), right: () => step(-KEY_STEP) });
      }}
      onBlur={stopKeys}
      tooltip={<Tip text={t("side_pane_resize")} placement="left" />}
      class="group absolute bottom-0 top-0 z-20 items-center justify-center"
      style={{ left: (props.offset ?? 0) / 2 - GRAB / 2, width: GRAB, cursor: "col-resize" }}
      testID="chat-canvas-edge"
    >
      {/* The workbench's pill (components/frame/Workbench.tsx), upright and on the page's paper. */}
      <View
        class={`h-9 w-1 rounded-full transition-colors duration-160 group-hover:bg-foreground/50 group-focus:bg-foreground/50 ${dragging() ? "bg-foreground/50" : ""}`}
        testID="chat-canvas-handle"
      />
    </View>
  );
}
