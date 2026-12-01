// A blinking block cursor, for a wait: a reply on its way, before its first text. It sits where the
// text's first line will, at its height, so the text comes in where the cursor was. It breathes
// rather than blinks: it fades down to faint and back up on a soft in-out curve, at a terminal's
// pace (530 ms each way), in the quiet text colour. Reduced motion: it stays on.
import { cleanup, createAnimatedValue, Easing, reduceMotion, untracked, View } from "nsh";

/** How long the cursor takes to fade down, and then back up. */
export const BLINK_CURSOR_HALF_MS = 530;
/** How faint it gets at the bottom of a breath. */
const FAINT = 0.18;

export function BlinkCursor(props: {
  /** What a screen reader says in its place (the cursor itself says nothing). */
  label?: string;
  /** The line it sits on, in points (the reply's text: 27.2). */
  lineHeight?: number;
  testID?: string;
}) {
  const shown = createAnimatedValue(1);
  cleanup(() => void shown.stop());
  if (!untracked(reduceMotion)) {
    const soft = Easing.bezier(0.45, 0, 0.55, 1);
    void shown.keyframes(
      [
        { offset: 0, value: 1, easing: soft },
        { offset: 0.5, value: FAINT, easing: soft },
        { offset: 1, value: 1 },
      ],
      { duration: BLINK_CURSOR_HALF_MS * 2, iterations: "infinite" },
    );
  }
  const line = untracked(() => props.lineHeight ?? 27.2);
  return (
    <View
      class="justify-center"
      style={{ height: line }}
      role="text"
      accessible={Boolean(props.label)}
      accessibilityLabel={props.label}
      testID={props.testID}
    >
      <View accessibilityElementsHidden class="rounded-[2px] bg-muted-foreground" style={{ width: 9, height: Math.round(line * 0.66), opacity: shown }} />
    </View>
  );
}
