// The fader: a value on a scale as one bar that fills to it, with a handle at the fill's edge and
// the value read out inside the bar's far end. The settings' thresholds are one (a 0–1 ratio,
// components/settings/SettingFields.tsx `SettingPercent`), the interface's font size another (five
// levels, components/settings/FontSize.tsx).
//
// It draws; what takes the presses, the drags, the keys and the screen reader is the caller's:
// - `Fader` is the bar with that layer as its children (an nsh/base `Slider` with clear parts, as
//   wide and tall as the bar, so the fill's edge is where the finger is);
// - a control that is its own slider puts `FADER_BOX_CLASS` on its view and `FaderFace` inside it.
import type { JSX } from "nsh";
import { View } from "nsh";
import { CONTROL_CORNERS } from "../corners";

/** The bar's box: the fields' corners and hairline on the muted fill, darker on hover. Give it a height: a button's default, 38pt. */
export const FADER_BOX_CLASS = `overflow-hidden ${CONTROL_CORNERS} border border-input bg-muted transition-colors duration-120`;
export const FADER_HOVER_CLASS = "hover:border-ink/32";

/** The least width of the fill, so its handle shows at the scale's start too. */
export const FADER_MIN_FILL = 22;

/**
 * The fill to `fraction` (0–1) with its handle, and `readout` at the far end; it takes no presses.
 * `readoutAt="start"` puts the readout at the bar's near end instead, on the fill: for a readout
 * of words, which the handle would otherwise run under once the fill is past the bar's middle.
 */
export function FaderFace(props: { fraction: number; readout?: JSX.Element; readoutAt?: "start" | "end"; fillTestID?: string; readoutTestID?: string }) {
  const percent = () => Math.min(100, Math.max(0, props.fraction * 100));
  return (
    <View class="absolute inset-0" style={{ pointerEvents: "none" }} accessibilityElementsHidden importantForAccessibility="no-hide-descendants">
      <View
        class={`absolute inset-y-0 left-0 ${CONTROL_CORNERS} bg-foreground/12`}
        style={{ width: `${percent()}%`, minWidth: FADER_MIN_FILL }}
        testID={props.fillTestID}
      >
        <View class="absolute inset-y-0 right-2 justify-center">
          <View class="h-4 w-1.5 rounded-full bg-foreground/40" />
        </View>
      </View>
      <If when={props.readout}>
        <View class={`absolute inset-y-0 flex-row items-center ${props.readoutAt === "start" ? "left-4" : "right-4"}`} testID={props.readoutTestID}>
          {props.readout}
        </View>
      </If>
    </View>
  );
}

/** The bar with its face; `children` is the layer that takes the input, over the whole bar. */
export function Fader(props: {
  fraction: number;
  readout?: JSX.Element;
  disabled?: boolean;
  fillTestID?: string;
  readoutTestID?: string;
  class?: string;
  children?: JSX.Element;
}) {
  return (
    <View class={`w-full ${FADER_BOX_CLASS} ${props.disabled ? "opacity-50" : FADER_HOVER_CLASS} ${props.class ?? ""}`}>
      <FaderFace fraction={props.fraction} readout={props.readout} fillTestID={props.fillTestID} readoutTestID={props.readoutTestID} />
      {props.children}
    </View>
  );
}
