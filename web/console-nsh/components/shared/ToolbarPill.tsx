// The toolbar pill: a few round toggles in one pill, at the end of a head's line. The chat page has
// one at its top right corner (Solo's dashboard and the workspace panel), and in a phone's bar in
// Solo mode; the Usage page has one of plain buttons (its Models and Coding agents pages). With its hairline the pill is 44pt tall, a button's default height and the head tabs'
// circle (components/shared/HeadTabs.tsx), beside which it sits; its toggles are the middle round
// button (38pt), a blue icon on a blue tint while on. Each toggle's target is 44pt
// tall (lib/touchTarget.ts), reaching past the pill; side by side they keep to half their gap.
import type { JSX } from "nsh";
import { View } from "nsh";
import { touchSlop } from "../../lib/touchTarget";
import { CAPSULE_GAP, CAPSULE_HEIGHT, CAPSULE_ITEM_SIZE, CAPSULE_PAD, capsuleClass, capsuleStyle, capsuleWidth } from "../capsuleLook";
import { BAR_ICON_SIZE, CIRCLE_BUTTON_ON_FILL, circleButtonClass, Icon, type IconName, Tip, TipButton } from "../ui";

/** The pill's box: its buttons 2pt in and 2pt apart (`components/capsuleLook.ts`). */
export const TOOLBAR_PILL_PAD = CAPSULE_PAD;
export const TOOLBAR_PILL_GAP = CAPSULE_GAP;
/** The pill's height, hairline included. */
export const TOOLBAR_PILL_HEIGHT = CAPSULE_HEIGHT;
/** How wide the pill is with `count` toggles (its hairline included); 0 for none. */
export const toolbarPillWidth = capsuleWidth;

/** The shared capsule look of every toolbar pill, head tab pill and capsule toolbar. */
export const toolbarPillClass = capsuleClass;
export const toolbarPillStyle = capsuleStyle;

/** The pill. `class` places it (the chat page: `absolute right-3 top-[6px]`). */
/** `glass`: an island of the phone's floating page bar (components/frame/phoneBar.tsx): the capsule's glass and shadow in place of the card's fill. */
export function ToolbarPill(props: { class?: string; testID?: string; glass?: boolean; children?: JSX.Element }) {
  const glass = () => Boolean(props.glass);
  return (
    <View
      class={`flex-row items-center ${toolbarPillClass(glass())} ${props.class ?? ""}`}
      style={{ padding: TOOLBAR_PILL_PAD, gap: TOOLBAR_PILL_GAP, ...toolbarPillStyle(glass()) }}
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
      hitSlop={touchSlop(CAPSULE_ITEM_SIZE, CAPSULE_ITEM_SIZE, TOOLBAR_PILL_GAP)}
      class={`${circleButtonClass({ size: "md" })} selected:${CIRCLE_BUTTON_ON_FILL}`}
    >
      <View style={props.mirrored ? { scale: [-1, 1] } : undefined}>
        <Icon name={props.icon} size={BAR_ICON_SIZE} color={props.selected ? "blue" : "subtle"} />
      </View>
    </TipButton>
  );
}

/** A plain button of the pill, for an action that is not a toggle (it opens a page or picker): its icon, and its name (the accessible name and the tooltip). */
export function ToolbarPillButton(props: {
  icon: IconName;
  label: string;
  disabled?: boolean;
  /** No tooltip (a phone's bar). */
  plain?: boolean;
  onPress: () => void;
  testID?: string;
}) {
  return (
    <TipButton
      disabled={props.disabled}
      accessibilityLabel={props.label}
      tooltip={props.plain ? undefined : <Tip text={props.label} />}
      onPress={() => props.onPress()}
      testID={props.testID}
      hitSlop={touchSlop(CAPSULE_ITEM_SIZE, CAPSULE_ITEM_SIZE, TOOLBAR_PILL_GAP)}
      class={`${circleButtonClass({ size: "md" })} disabled:opacity-50`}
    >
      <Icon name={props.icon} size={BAR_ICON_SIZE} color="subtle" testID={props.testID ? `${props.testID}-glyph.subtle` : undefined} />
    </TipButton>
  );
}
