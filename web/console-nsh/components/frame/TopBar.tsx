// A bar across the top of the window, over the frame (components/Shell.tsx): the incognito bar
// (IncognitoBar.tsx) and the unencrypted-connection bar (InsecureBanner.tsx). They differ in their
// fill, their ink and what they say, and share the rest: one line, centred in the bar's height (an icon,
// then the text, at one size and the regular weight), a round cross at the end, and a height that eases as
// the bar comes and goes.
import type { JSX } from "nsh";
import { LayoutAnimation, Text, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import type { IconName } from "../icons";
import { Icon } from "../ui";
import { MOTION_SLOW, motionMs } from "../motion/tokens";

type IconColor = Parameters<typeof Icon>[0]["color"];

/** Eases the next layout: call it right before the state that shows or hides a bar changes. */
export function easeTopBar() {
  const duration = motionMs(MOTION_SLOW);
  if (duration > 0) LayoutAnimation.configureNext({ duration, update: { type: "easeInEaseOut" } });
}

export function TopBar(props: {
  shown: boolean;
  height: number;
  /** The bar's fill and its ink: classes, and the ink as an icon colour. */
  fill: string;
  inkClass: string;
  ink: IconColor;
  /** The cross's ground under the pointer and a press: the ink, thin. */
  pressClass: string;
  icon: IconName;
  text: string;
  /** Over the text (a longer wording). */
  tooltip?: JSX.Element;
  /** The text's accessible name, when it is not the text itself. */
  textLabel?: string;
  role?: "alert";
  closeLabel: string;
  onClose: () => void;
  /** The bar's own box beside its fill (its top corners, rounded under another bar). */
  rowClass?: string;
  testID: string;
  closeTestID: string;
}) {
  // Always there (0 tall while off), so its height eases as it comes and goes.
  return (
    <View class={`overflow-hidden ${props.fill} ${props.rowClass ?? ""}`} style={{ height: props.shown ? props.height : 0 }}>
      <If when={props.shown}>
        <View role={props.role} class="flex-row items-center gap-2 pl-4 pr-1.5" style={{ height: props.height }} testID={props.testID}>
          <Icon name={props.icon} size={15} color={props.ink} />
          <View class="min-w-0 flex-1" tooltip={props.tooltip} accessibilityLabel={props.textLabel}>
            <Text class={`text-sm text-(--text-sm) ${props.inkClass}`} style={{ numberOfLines: 1 }}>
              {props.text}
            </Text>
          </View>
          <BaseButton
            onPress={() => props.onClose()}
            accessibilityLabel={props.closeLabel}
            class={`size-7 shrink-0 items-center justify-center rounded-full ${props.pressClass}`}
            testID={props.closeTestID}
          >
            <Icon name="PhX" size={14} color={props.ink} />
          </BaseButton>
        </View>
      </If>
    </View>
  );
}
