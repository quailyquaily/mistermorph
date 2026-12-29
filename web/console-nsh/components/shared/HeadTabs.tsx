// A page head's tabs between views of the same thing (the Contacts head's humans and agents, the
// Jobs head's list and flow): icons only, drawn as the head's round buttons are, with the
// head's bottom hairline dipping under the current tab and gliding to the next one.
//
// - `HeadTabs`: the strip. Each tab is the standard round 44pt button (`circleButtonClass`) with a
//   16pt icon (BAR_ICON_SIZE), the circles flush; the current tab a blue icon on a
//   blue tint (`bg-blue/12`), the others quiet with the plain button's hover and press fills. A
//   tab's name is its accessible name and its tooltip, never drawn.
// - `HeadTabsRule`: the hairline with its dip (the soft sag, components/motion/Sag.tsx), for a
//   head that draws its own bottom edge. `headTabsSagCenter` says where the dip goes: along the
//   strip, or along a head whose row ends with the strip.
//
// The strip is nsh/base's `Tabs` and `Tab` (ui.tsx's `Tabs` has no roving focus), so assistive tech
// hears a tab list whose current tab is selected, and the keyboard works as WAI-ARIA's tab list
// pattern says: the list is one Tab stop (at the current tab), Left/Right (and Up/Down, Home/End)
// move to another tab and select it, Space and Return press the focused one; a keyboard focus draws
// a blue ring round the tab's circle. A tab is its 44pt circle, a finger's target, on a desktop and
// on a phone alike; the small tabs (`size="sm"`) are 38pt circles, in a 44pt square of presses on a
// phone.
import type { JSX } from "nsh";
import { cleanup, effect, View, type ViewRef, windowSize, platform } from "nsh";
import { Tab, Tabs } from "nsh/base";
import { touchSlop } from "../../lib/touchTarget";
import { BAR_ICON_SIZE, CIRCLE_BUTTON_ON_FILL, CIRCLE_BUTTON_SIZES, circleButtonClass, Icon, type IconName, Tip } from "../ui";
import { boundsFrame, createPartProbe, type PartFrame, type PartLayoutListener } from "./partProbe";
import { TOOLBAR_PILL_GAP, TOOLBAR_PILL_HEIGHT, TOOLBAR_PILL_PAD, toolbarPillClass, toolbarPillStyle } from "./ToolbarPill";

/** A tab: what it shows, and its name (its accessible name and tooltip). */
export interface HeadTab<T extends string = string> {
  id: T;
  icon: IconName;
  label: string;
  /** Optional custom icon renderer inside the 38pt circular tab (preserves selection tint and focus ring). */
  renderIcon?: (opts: { selected: () => boolean; onLayout: (event: any) => void }) => JSX.Element;
  /**
   * The tab's circle takes no tint or fill, only its 2pt ring under the pointer, pressed and under
   * the keyboard (a Canvas tab, whose 34pt logo fills the circle inside the ring). What the tab
   * shows tells whether it is selected (`renderIcon`'s `selected`): the circle draws nothing for
   * that. See `HEAD_TAB_RING_CIRCLE_CLASS`.
   */
  ringOnly?: boolean;
}

/** The capsule strip's height (44pt, matching `ToolbarPill`), and each tab's press target. */
export const HEAD_TAB_SIZE = TOOLBAR_PILL_HEIGHT;
/** A tab's press target on a phone. */
export const HEAD_TAB_TOUCH = TOOLBAR_PILL_HEIGHT;
/** Each tab's circular button inside the 44pt capsule (38pt, matching `ToolbarPillToggle`). */
export const HEAD_TAB_SMALL_SIZE = CIRCLE_BUTTON_SIZES.md;

/**
 * A tab's circle: a 38pt round button inside the 44pt capsule (`ToolbarPill`'s geometry), with its
 * icon in the middle, the blue tint while its tab is selected, and a ring while the keyboard is on
 * the tab.
 */
const headTabCircleClass = (size: "lg" | "md" = "md", ringOnly = false) =>
  ringOnly
    ? `${circleButtonClass({ size })
        .split(/\s+/)
        .filter((cls) => !/^(hover|active):/.test(cls))
        .join(" ")} border-2 border-transparent group-hover:border-line group-active:border-line group-focus-visible:border-blue`
    : `${circleButtonClass({ size })
        .split(/\s+/)
        .map((cls) => (/^(hover|active):/.test(cls) ? `group-${cls}` : cls))
        .join(" ")} border-2 border-transparent group-selected:${CIRCLE_BUTTON_ON_FILL} group-focus-visible:border-blue`;
export const HEAD_TAB_CIRCLE_CLASS = headTabCircleClass("md");
/**
 * A ring-only tab's circle (`HeadTab.ringOnly`): the same 38pt circle, with a 2pt ring round the
 * 34pt that is left for what the tab shows. No ring at rest, selected or not (what the tab shows
 * tells the selected tab), a line under the pointer and pressed, and blue while the keyboard is on
 * it, as on every other head tab. No tint and no hover or press fill: they would lie under what
 * fills the circle.
 */
export const HEAD_TAB_RING_CIRCLE_CLASS = headTabCircleClass("md", true);

/** The icons' colours: the current tab blue, the others quiet. */
export const HEAD_TAB_ICON = { selected: "blue", idle: "subtle" } as const;

/** A tab's step along the capsule strip (38pt circle + 2pt gap). */
export const headTabSize = (_mobile: boolean) => HEAD_TAB_SMALL_SIZE + TOOLBAR_PILL_GAP;

/** No negative pull needed: the capsule's own outer edge aligns directly with the head's gutter. */
export const headTabsPull = (_mobile: boolean) => 0;

/**
 * Kept for callers that compute a centre along the strip; the capsule now frames the active tab directly,
 * so the head's bottom hairline stays straight.
 */
export function headTabsSagCenter(index: number, _mobile: boolean, head?: { count: number; width: number; end: number }): number | null {
  if (index < 0) return null;
  const step = HEAD_TAB_SMALL_SIZE + TOOLBAR_PILL_GAP;
  const along = TOOLBAR_PILL_PAD + 1 + index * step + HEAD_TAB_SMALL_SIZE / 2;
  if (!head) return along;
  if (head.width <= 0) return null;
  const stripWidth = head.count * HEAD_TAB_SMALL_SIZE + Math.max(0, head.count - 1) * TOOLBAR_PILL_GAP + 2 * TOOLBAR_PILL_PAD + 2;
  return head.width - head.end - stripWidth + along;
}

/**
 * The straight 1pt hairline on a head's bottom edge (no V-dip: the capsule pill frames the tabs).
 */
export function HeadTabsRule(props: { center?: () => number | null; color?: string; testID?: string; size?: number }) {
  return (
    <View
      class="absolute bottom-0 left-0 right-0 h-px"
      style={{ backgroundColor: props.color ?? "rgba(0, 0, 0, 0)", pointerEvents: "none" }}
      testID={props.testID}
    />
  );
}

export function HeadTabs<T extends string>(props: {
  tabs: readonly HeadTab<T>[];
  value: T;
  onChange: (id: T) => void;
  /** A phone: 44pt press targets. */
  mobile?: boolean;
  /** Kept for compatibility; all head tabs share the 38pt-in-44pt capsule size. */
  size?: "md" | "sm";
  /** `glass`: floating island style; `false` (default): flat `bg-card` pill matching `ToolbarPill`. */
  glass?: boolean;
  /** The strip's test id; a tab's is `<name>-<id>`, and the view around it `<name>-<id>-selected` or `-idle`. */
  testID?: string;
  name: string;
  /** A tab's menu is asked for: a right click (or the Menu key) on it, and a long press on a touch screen. */
  onMenu?: (id: T) => void;
  /** The tab whose menu is open: its tooltip is not shown over the menu. */
  menuOf?: string;
  /** Hears where parts lie on the page (tests): for tab `id`, `part(id)` (its press target), `part(id) + "-box"` (its circle) and `part(id) + "-icon"`; and the last tab's circle again as `lastPart`. */
  onPartLayout?: PartLayoutListener;
  part?: (id: T) => string;
  lastPart?: string;
}) {
  const parts = createPartProbe(() => props.onPartLayout);
  // Every tab's report, told again when the window's size changes: the strip moves in its head
  // with its tabs where they were in it, so no tab is laid out again and their places on the page
  // would stay as told. Only where somebody listens (tests).
  const reports = new Map<string, () => void>();
  let sized: string | undefined;
  effect(() => {
    if (!props.onPartLayout) return;
    const { width, height } = windowSize();
    const size = `${width}x${height}`;
    // Not as the strip mounts (its tabs tell their places as they are laid out, and a page may
    // still be on its way in): only when the size is another one.
    const changed = sized !== undefined && sized !== size;
    sized = size;
    if (!changed) return;
    // Once the new layout is in.
    const timer = setTimeout(() => reports.forEach((report) => report()), 60);
    cleanup(() => clearTimeout(timer));
  });
  const glass = () => Boolean(props.glass);
  return (
    <Tabs
      class={`flex-row items-center ${toolbarPillClass(glass())}`}
      style={{ padding: TOOLBAR_PILL_PAD, gap: TOOLBAR_PILL_GAP, ...toolbarPillStyle(glass()) }}
      testID={props.testID}
    >
      <Each of={props.tabs as HeadTab<T>[]} key={(tab) => tab.id}>
        {(tab) => {
          const selected = () => props.value === tab().id;
          let node: ViewRef | undefined;
          let box: PartFrame | undefined;
          let icon: PartFrame | undefined;
          const report = () => {
            const id = tab().id;
            const name = props.part ? props.part(id) : `tab-${id}`;
            parts.report(name, node);
            parts.report(`${name}-box`, node, () => box);
            parts.report(`${name}-icon`, node, () => (box && icon ? { ...icon, x: box.x + icon.x, y: box.y + icon.y } : undefined));
            if (props.lastPart && props.tabs[props.tabs.length - 1]?.id === id) parts.report(props.lastPart, node, () => box);
          };
          reports.set(tab().id, report);
          return (
            // The tooltip's view (nsh/base's pressables drop a `tooltip` of their own), which also
            // says the tab's state to tests.
            <View
              ref={(value: ViewRef) => {
                node = value;
              }}
              onLayout={() => report()}
              onContextMenu={props.onMenu ? () => props.onMenu?.(tab().id) : undefined}
              onLongPress={props.onMenu && !platform.desktop ? () => props.onMenu?.(tab().id) : undefined}
              tooltip={props.menuOf === tab().id ? undefined : <Tip text={tab().label} />}
              testID={`${props.name}-${tab().id}-${selected() ? "selected" : "idle"}`}
            >
              <Tab
                selected={selected()}
                accessibilityLabel={tab().label}
                onPress={() => {
                  if (!selected()) props.onChange(tab().id);
                }}
                testID={`${props.name}-${tab().id}`}
                hitSlop={touchSlop(HEAD_TAB_SMALL_SIZE, HEAD_TAB_SMALL_SIZE, TOOLBAR_PILL_GAP)}
                class="group size-[38px] items-center justify-center rounded-full"
              >
                <View
                  class={tab().ringOnly ? HEAD_TAB_RING_CIRCLE_CLASS : HEAD_TAB_CIRCLE_CLASS}
                  onLayout={(event) => {
                    box = boundsFrame(event);
                    report();
                  }}
                >
                  <If
                    when={tab().renderIcon}
                    else={
                      <Icon
                        name={tab().icon}
                        size={BAR_ICON_SIZE}
                        color={selected() ? HEAD_TAB_ICON.selected : HEAD_TAB_ICON.idle}
                        onLayout={(event) => {
                          icon = boundsFrame(event);
                          report();
                        }}
                      />
                    }
                  >
                    {(render) =>
                      render()({
                        selected,
                        onLayout: (event) => {
                          icon = boundsFrame(event);
                          report();
                        },
                      })
                    }
                  </If>
                </View>
              </Tab>
            </View>
          );
        }}
      </Each>
    </Tabs>
  );
}
