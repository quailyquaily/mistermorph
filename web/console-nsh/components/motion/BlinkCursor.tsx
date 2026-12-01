// A terminal's blinking block cursor, for a wait: a reply on its way, before its first text. It sits
// where the text's first line will, at its height, so the text comes in where the cursor was. On and
// off at a terminal's pace (530 ms each), with no fade between. Reduced motion: it stays on.
import { cleanup, createAnimatedValue, Easing, reduceMotion, untracked, View } from "nsh";

/** How long the cursor is on, and then off. */
export const BLINK_CURSOR_HALF_MS = 530;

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
    const hold = Easing.steps(1, "jump-end");
    void shown.keyframes(
      [
        { offset: 0, value: 1, easing: hold },
        { offset: 0.5, value: 0, easing: hold },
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
      <View accessibilityElementsHidden class="rounded-[1px] bg-foreground" style={{ width: 9, height: Math.round(line * 0.66), opacity: shown }} />
    </View>
  );
}
