// A hidden copy of the composer's field that lays the draft out at the width the field takes above
// the controls (two rows). Its width comes from the row's and the field's own classes, never from the
// rows the composer shows, so what it reports does not change when the layout does (composerRows.ts).
// It is an input like the field, so the text wraps as it does there on every platform. Hidden (it
// keeps its layout), it draws nothing and takes no focus (not even the browser's Tab order), presses
// or screen readers.
//
// Each report names the draft it measured. The copy reports only when its height changes, so a draft
// that leaves the height as it was reports nothing: two frames after it came, once it has been laid
// out, the height is taken as its own. Then too the report says the draft is settled.
//
// Placed as the first child of the composer's row view: absolute, so the row's flex layout and gap
// leave it out, and as wide as that row in both layouts.
import { cleanup, effect, untracked, View } from "nsh";
import { Input } from "nsh/base";
import { textPoints } from "../../lib/stores/index.js";
import { COMPOSER_FIELD_TEXT, COMPOSER_LINE_HEIGHT, COMPOSER_TWO_ROW_FIELD, composerRowClass } from "./composerField";
import type { ComposerMeasures } from "./composerRows";

/** Nothing measured yet: the composer keeps the rows it has (composerLayout). */
export const INITIAL_MEASURES: ComposerMeasures = { height: COMPOSER_LINE_HEIGHT, text: null, settled: false };

export function ComposerMeasure(props: {
  text: string;
  onMeasure: (measures: ComposerMeasures) => void;
  /** A probe for tests: the copy's width, which is the field's above the controls. */
  onWidth?: (width: number) => void;
}) {
  let current = INITIAL_MEASURES;
  const update = (patch: Partial<ComposerMeasures>) => {
    const next = { ...current, ...patch };
    if (next.height === current.height && next.text === current.text && next.settled === current.settled) return;
    current = next;
    props.onMeasure(next);
  };
  // The copy's report: settled only if the draft was already (a new width's height, not an edit's).
  const measured = (height: number) => {
    const text = untracked(() => props.text);
    update({ height, text, settled: current.settled && current.text === text });
  };
  effect(() => {
    const text = props.text;
    let frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(() => {
        frame = 0;
        if (current.text !== text || !current.settled) update({ text, settled: true });
      });
    });
    cleanup(() => {
      if (frame) cancelAnimationFrame(frame);
    });
  });
  return (
    <View
      class="pointer-events-none invisible absolute inset-x-0 top-0 h-0 overflow-hidden"
      accessibilityElementsHidden
      importantForAccessibility="no-hide-descendants"
      testID="chat-composer-measure"
    >
      {/* The two-row layout: the field's slot across the row, the field filling it. */}
      <View class={composerRowClass(true)}>
        <View class={COMPOSER_TWO_ROW_FIELD} onLayout={props.onWidth ? ({ bounds }) => props.onWidth?.(bounds.size.width) : undefined}>
          <Input
            value={props.text}
            multiline
            readonly
            focusable={false}
            caret={false}
            autoCorrect={false}
            onContentSizeChange={({ size }) => measured(Math.ceil(size.height))}
            class={`${COMPOSER_FIELD_TEXT} w-full`}
            style={{ height: textPoints(COMPOSER_LINE_HEIGHT), paddingTop: 0, paddingBottom: 0, lineHeight: textPoints(COMPOSER_LINE_HEIGHT) }}
          />
        </View>
      </View>
    </View>
  );
}
