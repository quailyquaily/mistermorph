// The lines of a stack gliding to their new places when one joins or leaves it, where they would
// jump: the floating notices (NoticeHost in components/ui.tsx).
//
// Why it is built this way: easing the frames themselves (`LayoutAnimation`) takes every frame
// change of the commit, all over the app, and a notice's time is up whatever else is going on (an
// answer arriving, the composer growing). And a stack anchored at its end carries a new line up with
// its own frame, so that line would not come in where it belongs. So it is a FLIP, as the sliding
// selection is: each line takes its new frame at once, and only a transform carries it from where
// it was drawn. The places are worked out from the lines' heights: a line's frame in its parent does
// not change when a stack anchored at its end grows, though the line moves on the screen. A new
// line's height comes with its first `onLayout`, which nsh hands over before the frame is drawn.
import { type AnimatedValue, cleanup, createAnimatedValue, effect, untracked, type ViewStyle } from "nsh";
import { MOTION_EASE, MOTION_NORMAL, motionMs } from "./tokens";

/** A line of the stack as laid out. */
export type StackLine = { id: string; height: number };

/**
 * How far each line of both stacks was from its place in `after` while the stack was `before` (down
 * is positive); a line that did not move is left out. `atEnd`: the stack is anchored at its end (it
 * grows upwards), so a line's place is what it has below it and not above it.
 */
export function stackShifts(before: StackLine[], after: StackLine[], gap: number, atEnd: boolean): Map<string, number> {
  const places = (lines: StackLine[]) => {
    const found = new Map<string, number>();
    let edge = 0;
    for (const line of atEnd ? [...lines].reverse() : lines) {
      found.set(line.id, atEnd ? -edge - line.height : edge);
      edge += line.height + gap;
    }
    return found;
  };
  const [old, now] = [places(before), places(after)];
  const shifts = new Map<string, number>();
  for (const [id, place] of now) {
    const by = (old.get(id) ?? place) - place;
    if (by) shifts.set(id, by);
  }
  return shifts;
}

/**
 * The glide of a stack's lines, over MOTION_NORMAL on MOTION_EASE; at once under reduced motion.
 * `ids` are the lines in order, `gap` the points between two, `atEnd` whether the stack is anchored
 * at its end. Call `line(id)` once where a line is made, and give what it returns to the view around
 * the line, a child of the stack. Only a line joining or leaving moves the others so: one that is
 * laid out at another height (its text changed, the window was resized) is followed at once.
 */
export function createStackGlide(options: { ids: () => string[]; gap: number; atEnd: () => boolean }) {
  const heights = new Map<string, number>();
  const shifts = new Map<string, AnimatedValue>();
  let settled: StackLine[] = [];
  const settle = () =>
    untracked(() => {
      const ids = options.ids();
      // A new line is not laid out yet: its first layout comes back here.
      if (ids.some((id) => !heights.has(id))) return;
      const before = settled;
      settled = ids.map((id) => ({ id, height: heights.get(id)! }));
      if (ids.length === before.length && ids.every((id, i) => id === before[i].id)) return;
      const duration = motionMs(MOTION_NORMAL);
      if (duration === 0) return;
      for (const [id, by] of stackShifts(before, settled, options.gap, options.atEnd())) {
        const shift = shifts.get(id);
        if (!shift) continue;
        // Added to where the line is drawn now, so one still gliding from the change before goes on
        // from there.
        shift.setOffset(by);
        shift.flattenOffset();
        void shift.timing(0, { duration, easing: MOTION_EASE });
      }
    });
  effect(() => {
    void options.ids();
    settle();
  });
  return {
    line(id: string) {
      const shift = createAnimatedValue(0);
      shifts.set(id, shift);
      cleanup(() => {
        void shift.stop();
        if (shifts.get(id) !== shift) return;
        shifts.delete(id);
        heights.delete(id);
      });
      return {
        /** Its distance from its place, in points. */
        shift,
        onLayout: (event: { bounds: { size: { height: number } } }) => {
          const { height } = event.bounds.size;
          if (heights.get(id) === height) return;
          heights.set(id, height);
          settle();
        },
        style: { transform: [{ translateY: shift }] } satisfies ViewStyle,
      };
    },
  };
}
