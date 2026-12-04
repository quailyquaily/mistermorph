// The toolbar pill: a few round toggles in one pill, at the end of a head's line. The chat page has
// one at its top right corner (Solo's dashboard and the workspace panel), and in a phone's bar in
// Solo mode; the Usage page has one of plain buttons (its Models and Coding agents pages). With its hairline the pill is 44pt tall, a button's default height and the head tabs'
// circle (components/shared/HeadTabs.tsx), beside which it sits; its toggles are the middle round
// button (38pt), a blue icon on a blue tint while on. Each toggle's target is 44pt
// tall (lib/touchTarget.ts), reaching past the pill; side by side they keep to half their gap.
import type { JSX } from "nsh";
import { View } from "nsh";
import { touchSlop } from "../../lib/touchTarget";
import { islandClass, islandStyle } from "../frame/phoneBar";
import { BAR_ICON_SIZE, CIRCLE_BUTTON_ON_FILL, CIRCLE_BUTTON_SIZES, circleButtonClass, Icon, type IconName, Tip, TipButton } from "../ui";

/** The pill's box: its buttons 2pt in and 2pt apart. */
export const TOOLBAR_PILL_PAD = 2;
export const TOOLBAR_PILL_GAP = 2;
/** The pill's height, hairline included. */
export const TOOLBAR_PILL_HEIGHT = CIRCLE_BUTTON_SIZES.md + 2 * TOOLBAR_PILL_PAD + 2;
/** How wide the pill is with `count` toggles (its hairline included); 0 for none. */
export const toolbarPillWidth = (count: number) =>
  count <= 0 ? 0 : count * CIRCLE_BUTTON_SIZES.md + (count - 1) * TOOLBAR_PILL_GAP + 2 * TOOLBAR_PILL_PAD + 2;

/** The pill. `class` places it (the chat page: `absolute right-3 top-[6px]`). */
/** `glass`: an island of the phone's floating page bar (components/frame/phoneBar.tsx): the capsule's glass and shadow in place of the card's fill. */
export function ToolbarPill(props: { class?: string; testID?: string; glass?: boolean; children?: JSX.Element }) {
  return (
    <View
      class={`flex-row items-center ${props.glass ? islandClass() : "rounded-full border border-line-faint bg-card"} ${props.class ?? ""}`}
      style={{ padding: TOOLBAR_PILL_PAD, gap: TOOLBAR_PILL_GAP, ...(props.glass ? islandStyle() : {}) }}
      testID={props.testID}
    >
      {props.children}
    </View>
  );
}

/** A toggle of the pill: its icon, its name (the accessible name and the tooltip), and whether it is on. */
export function ToolbarPillToggle(props: {
  icon: IconName;
  label: string;
  selected: boolean;
  onPress: () => void;
  /** The icon drawn mirrored (a sidebar that opens at the right). */
  mirrored?: boolean;
  /** No tooltip (a phone's bar). */
  plain?: boolean;
  testID?: string;
}) {
  return (
    <TipButton
      selected={props.selected}
      accessibilityLabel={props.label}
      tooltip={props.plain ? undefined : <Tip text={props.label} />}
      onPress={() => props.onPress()}
      testID={props.testID}
      hitSlop={touchSlop(CIRCLE_BUTTON_SIZES.md, CIRCLE_BUTTON_SIZES.md, TOOLBAR_PILL_GAP)}
      class={`${circleButtonClass({ size: "md" })} selected:${CIRCLE_BUTTON_ON_FILL}`}
    >
      <View style={props.mirrored ? { scale: [-1, 1] } : undefined}>
        <Icon name={props.icon} size={BAR_ICON_SIZE} color={props.selected ? "blue" : "subtle"} />
      </View>
    </TipButton>
  );
}

/** A plain button of the pill, for an action that is not a toggle (it opens a page): its icon, and its name (the accessible name and the tooltip). */
export function ToolbarPillButton(props: { icon: IconName; label: string; onPress: () => void; testID?: string }) {
  return (
    <TipButton
      accessibilityLabel={props.label}
      tooltip={<Tip text={props.label} />}
      onPress={() => props.onPress()}
      testID={props.testID}
      hitSlop={touchSlop(CIRCLE_BUTTON_SIZES.md, CIRCLE_BUTTON_SIZES.md, TOOLBAR_PILL_GAP)}
      class={circleButtonClass({ size: "md" })}
    >
      <Icon name={props.icon} size={BAR_ICON_SIZE} color="subtle" />
    </TipButton>
  );
}
