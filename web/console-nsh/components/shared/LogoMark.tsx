// The plate under a provider's or a model's mark, and under the mark of an LLM profile: a filled
// shape of one light fill per theme (the `logo` token). Brand marks keep their own colours, and
// several are near black, so dark themes fill the plate light too instead of recolouring the mark.
// An LLM profile's mark is always a circle (docs/console/logo-marks.md); a provider's is a square.
import { Image, Text, View } from "nsh";
import { cornersClass, fittingRadius, RADIUS } from "../corners";
import type { IconName } from "../icons";
import { Icon } from "../ui";

export type LogoShape = "circle" | "square";

/** The mark's side on a plate of `size`: a circle leaves more room, so a square mark's corners stay inside it. Even steps from the plate, so the mark is centred on whole points. */
export function logoMarkSize(size: number, shape: LogoShape): number {
  return size - 2 * Math.round((size * (shape === "circle" ? 0.36 : 0.28)) / 2);
}

export function LogoMark(props: {
  /** The mark's image; without one, the fallback shows on the same plate. */
  src?: any;
  shape: LogoShape;
  size: number;
  /** What a mark that is not known shows: initials, else an icon (a chip). */
  fallbackText?: string;
  fallbackIcon?: IconName;
  /** The mark's name for screen readers; without one it is hidden from them (its row names it). */
  label?: string;
  testID?: string;
}) {
  const mark = () => logoMarkSize(props.size, props.shape);
  return (
    <View
      // For tests, which read no shapes: the plate is named by its own.
      testID={props.testID ? `${props.testID}.${props.shape}` : undefined}
      class={`shrink-0 items-center justify-center overflow-hidden border border-line bg-logo ${
        props.shape === "circle" ? "rounded-full" : cornersClass(fittingRadius(RADIUS.control, props.size))
      }`}
      style={{ width: props.size, height: props.size }}
      accessibilityElementsHidden={!props.label}
    >
      <If
        when={props.src}
        else={
          <If when={props.fallbackText} else={<Icon name={props.fallbackIcon ?? "PhCpu"} size={mark()} color="logo-foreground" />}>
            {/* Three initials across a circle need the smaller size. */}
            <Text class={`font-mono font-medium text-logo-foreground ${props.shape === "circle" ? "text-(--text-10)" : "text-xs text-(--text-xs)"}`}>{props.fallbackText ?? ""}</Text>
          </If>
        }
      >
        <Image
          class="overflow-hidden"
          src={props.src}
          accessibilityLabel={props.label}
          accessibilityElementsHidden={!props.label}
          style={{ width: mark(), height: mark(), objectFit: "contain" }}
        />
      </If>
    </View>
  );
}
