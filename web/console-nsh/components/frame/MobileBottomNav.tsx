// The phone navigation (the Vue console's AppMobileBottomNav, AppMobileBottomMenu and
// AppMobileAgentSwitcher): icons at the foot of the window, the primary pages, More, and the agent,
// in a capsule that floats on the page (the layout of Telegram's tab bar; design/ui-refresh.html
// §4). Expanded, each page's icon has its label under it; reading down into a page's content
// compacts it to the icons alone, and going back up (or reaching the top) expands it again
// (lib/navScroll.ts, docs/console/mobile-bottom-nav.md). A lighter pill behind the active slot
// slides to it, and its icon fills. Under Solo's conversation the same panel sinks and grows a top
// that stays at the window's foot, once the page has come.
// With a workbench plugin enabled (`pluginNavItems`), a Plugins slot stands between the pages and
// More: it opens the plugins' sheet, and is the current slot, with the plugin's logo and title,
// while one of them is the page shown. Without any there is no such slot.
// More, Plugins and the agent open the same popup, over a scrim: the phone's floating paper
// (design/mobile-popups.md, lib/mobilePopup.ts), which every other popup on phones follows: all
// four corners round, a small gap in from the window's sides and above the bar, sliding up from
// below the window's bottom edge; More's lists the other pages, the agent's the agents
// (AgentSwitcher's `AgentList`, the sidebar switcher's rows). Escape, Android's Back or a press
// outside closes either.
import type { JSX, ViewRef } from "nsh";
import { batch, cleanup, computed, createAnimatedValue, effect, keyboardFrame, keymap, LayoutAnimation, PanResponder, reduceMotion, safeArea, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { endpointState, translate } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { navigate } from "../../lib/router";
import {
  closeMobileMore,
  closeMobilePlugins,
  currentPath,
  endpointItems,
  goOverview,
  goTo,
  isNavPathActive,
  mobileMoreOpen,
  mobilePluginsOpen,
  navItems,
  pluginNavItems,
  selectedEndpointItem,
  setMobileMoreOpen,
  setMobilePluginsOpen,
  switchEndpoint,
  EDGE_TO_EDGE,
  mobileNavPeek,
  mobileNavState,
  mobileNavSunk,
  raiseMobileNav,
  type MobileNavState,
  type NavItem,
} from "../../lib/shell";
import { navCompact, resetNavScroll } from "../../lib/navScroll";
import { onSystemBack } from "../../lib/systemBack";
import { bezier, easeProgress, MOTION_EASE, MOTION_EXIT_EASE, MOTION_SHEET_IN, MOTION_SHEET_OUT, motionMs } from "../motion/tokens";
import defaultEndpointProfileImage from "../../assets/images/app_logo_current.svg";
import { mobilePopupEntrance } from "../../lib/mobilePopup";
import { CONTINUOUS } from "../corners";
import { holdEscape, Icon, MENU_POPUP_STYLE, POPUP_RADIUS, POPUP_TITLE_HEIGHT, PopupTitle, trackOverlayLayer, type IconName } from "../ui";
import { PluginNavLogo } from "../plugins/PluginNavLogo";
import { AgentProfileImage, AgentList } from "./AgentSwitcher";
import { usePersonaSummary } from "./personaSummary";
import { NavList } from "./Sidebar";
import { uiSlots } from "./slots";
import { CapsuleNav, type CapsuleNavSlot } from "../shared/CapsuleBar";
import {
  BAR_BELOW,
  BAR_INSET,
  barBelow,
  GlassCapsule,
  mobileBarRoom,
  mobileFootRoom,
  mobileSheetFrame,
  mobileNavExpandedHeight,
  MOBILE_NAV_HANDLE_HEIGHT,
  MOBILE_NAV_HEIGHT,
  MOBILE_NAV_PEEK_HEIGHT,
  mobileNavSlots,
  navHandleInk,
  navPanelShadow,
  navPanelFrame,
  navRevealRoom,
  navRoomAt,
  navSinkWay,
  navSlotsOut,
  noteNavRoom,
} from "./mobileBar";

export { MOBILE_NAV_HEIGHT };

/** How long the capsule takes to expand or compact (none with reduced motion). */
export const NAV_RESIZE_MS = 160;
/** Lead delay before the capsule rises back when returning from a detail pane, so the outgoing composer clears rightward first. */
export const NAV_ENTER_DELAY_MS = 65;
/** How long the capsule takes to rise from the foot on return, and to sink away when entering a detail pane. */
export const NAV_ENTER_MS = 235;
export const NAV_EXIT_MS = 165;
/** How far the capsule travels vertically as it enters or leaves at the foot of the page. */
export const NAV_FOOT_TRAVEL = 44;

const between = (from: number, to: number, progress: number) => from + (to - from) * progress;
const clamp = (value: number) => Math.max(0, Math.min(1, value));
/** The navigation's own curve, the whole way down or up: a slow start, a clear travel, a soft landing. */
const wholeWayEase = bezier(0.5, 0, 0.3, 1);
/** The strip the navigation floats in, over the bottom inset: the capsule (at the font size shown), its gap, the handle over it and its shadow. */
const stripHeight = () => mobileNavExpandedHeight() + BAR_BELOW + MOBILE_NAV_HANDLE_HEIGHT + 26;

const t = translate as (key: string, vars?: Record<string, unknown>) => string;

// The pages with a slot of their own; the navigation's others (Contacts first) are in More.
const PRIMARY_PAGE_PATHS = ["/chat", "/todo"];

// The agents' sheet; More's and the Plugins sheet's state is lib/shell's (navigation closes them).
// One sheet at a time: opening any of the three closes the other two.
const agentMenuOpen = signal(false);

function setAgentMenuOpen(open: boolean) {
  if (open) {
    closeMobileMore();
    closeMobilePlugins();
  }
  agentMenuOpen.set(open);
}

function toggleAgents() {
  setAgentMenuOpen(!agentMenuOpen());
}

function toggleMore() {
  if (mobileMoreOpen()) {
    closeMobileMore();
    return;
  }
  agentMenuOpen.set(false);
  setMobileMoreOpen(true);
}

function togglePlugins() {
  if (mobilePluginsOpen()) {
    closeMobilePlugins();
    return;
  }
  agentMenuOpen.set(false);
  setMobilePluginsOpen(true);
}

const primaryItems = computed(() =>
  PRIMARY_PAGE_PATHS.map((pagePath) => navItems().find((item) => item.pagePath === pagePath)).filter(
    (item): item is NavItem => Boolean(item),
  ),
);
// More's pages: the navigation's own that have no slot. A plugin is never one of them.
const moreItems = computed(() =>
  navItems().filter((item) => !item.separator && !item.plugin && typeof item.pagePath === "string" && !PRIMARY_PAGE_PATHS.includes(item.pagePath)),
);
const isActive = (item: NavItem) => isNavPathActive(item, currentPath());
/** The plugin whose workbench is the page shown, if it is one the navigation lists. */
const activePluginItem = () => pluginNavItems().find((item) => isActive(item)) || null;
/** The Plugins slot's glyph while a plugin is the page shown: its logo in the icons' box. */
const PLUGIN_SLOT_ICON_BOX = 24;
const PLUGIN_SLOT_LOGO = 22;
const moreCurrentItem = () => moreItems().find((item) => isActive(item)) || null;
const moreActive = () => moreCurrentItem() !== null;

function navigateTo(item: NavItem) {
  closeMobileMore();
  closeMobilePlugins();
  agentMenuOpen.set(false);
  goTo(item, false);
}

// The sheets slide up from below the page's bottom edge to float above the bar, and slide back
// down (MOTION_SHEET_IN in, MOTION_SHEET_OUT out on MOTION_EXIT_EASE, as every popup on phones).
// Reopening one while it slides out turns it round from where it is, as the motion runs from the
// animated value's current position. A closing sheet takes no presses; with reduced motion it
// appears and goes at once.
/** The sheet's title row (min-h-9.5) and its hairline. */
const SHEET_HEADER = POPUP_TITLE_HEIGHT;

/** A sheet floating above the bar, over a scrim; kept until it has slid out. `children` gets the
 * tallest its content may be. */
function BottomSheet(props: {
  open: boolean;
  label: string;
  onClose: () => void;
  testID?: string;
  children: (contentMax: number) => JSX.Element;
  /** Hears the sheet's frame in the page (layout checks). */
  onFrame?: (frame: MobileNavFrame) => void;
  /** For tests: the sheet's progress (0 out of sight below the page, 1 in its place), each time it
   * is told to open or close. */
  onProgress?: (progress: ReturnType<typeof createAnimatedValue>, open: boolean) => void;
}) {
  const shown = signal(untracked(() => props.open));
  const closing = signal(false);
  // 0 hidden below the page's bottom edge, 1 in its place; the scrim fades with it.
  const progress = createAnimatedValue(0);
  const box = signal({ y: 0, height: 0 });
  let generation = 0;

  effect(() => {
    const open = props.open;
    untracked(() => {
      const run = ++generation;
      if (open || shown()) props.onProgress?.(progress, open);
      if (open) {
        closing.set(false);
        if (!shown()) shown.set(true);
        void progress.timing(1, { duration: motionMs(MOTION_SHEET_IN), easing: MOTION_EASE });
      } else if (shown()) {
        closing.set(true);
        void progress.timing(0, { duration: motionMs(MOTION_SHEET_OUT), easing: MOTION_EXIT_EASE }).then(() => {
          if (run === generation) {
            closing.set(false);
            shown.set(false);
          }
        });
      }
    });
  });

  return (
    <If when={shown()}>
      <SheetLayer {...props} closing={closing()} progress={progress} box={box()} onBox={(value) => box.set(value)} />
    </If>
  );
}

function SheetLayer(props: {
  label: string;
  onClose: () => void;
  testID?: string;
  children: (contentMax: number) => JSX.Element;
  onFrame?: (frame: MobileNavFrame) => void;
  closing: boolean;
  progress: ReturnType<typeof createAnimatedValue>;
  /** The sheet's top in the layer and its height: what it slides by. */
  box: { y: number; height: number };
  onBox: (box: { y: number; height: number }) => void;
}) {
  keymap.bind("escape", () => props.onClose());
  holdEscape(() => true);
  trackOverlayLayer(() => true);
  // Android's Back closes the sheet before it leaves the page.
  onSystemBack(() => !props.closing, () => props.onClose());
  // The page's size (the layer covers it), the window's until the layer's first layout.
  const room = signal({ width: 0, height: 0 });
  const layerHeight = () => room().height || windowSize().height;
  // The insets the page lies under: Android's frame takes the top and the sides (and stands on the
  // keyboard), so only the bar's room is left there (lib/systemInsets.ts).
  const frame = () =>
    mobileSheetFrame(
      room().width || windowSize().width,
      layerHeight(),
      mobileBarRoom(),
      EDGE_TO_EDGE ? {} : safeArea(),
      EDGE_TO_EDGE ? 0 : keyboardFrame().height,
    );
  const sheetMax = () => frame().maxHeight;
  return (
    <View
      // The paper at the foot of the layer, centred, inside the layer's padding (the frame).
      class="absolute inset-0 z-40 items-center justify-end"
      testID={props.closing ? undefined : props.testID}
      onLayout={({ bounds }) => room.set({ width: bounds.size.width, height: bounds.size.height })}
      style={{
        paddingTop: frame().top,
        paddingRight: frame().right,
        paddingBottom: frame().bottom,
        paddingLeft: frame().left,
        pointerEvents: props.closing ? "none" : undefined,
      }}
    >
      <View
        class="absolute inset-0 bg-scrim"
        accessibilityElementsHidden
        style={{ opacity: props.progress }}
        onPress={() => props.onClose()}
        testID={props.testID && !props.closing ? `${props.testID}-mask` : undefined}
      />
      <View
        role="menu"
        accessibilityLabel={props.label}
        class={`w-full overflow-hidden ${CONTINUOUS} border border-line-faint bg-dialog`}
        // Until its first layout the sheet's place is unknown: it starts a page's height down.
        onLayout={({ bounds }) => {
          props.onBox({ y: bounds.origin.y, height: bounds.size.height });
          props.onFrame?.({
            x: bounds.origin.x,
            y: bounds.origin.y,
            w: bounds.size.width,
            h: bounds.size.height,
            from: mobilePopupEntrance(bounds.origin.y, bounds.size.height, untracked(layerHeight)),
          });
        }}
        testID={props.testID && !props.closing ? `${props.testID}-sheet` : undefined}
        style={{
          maxWidth: frame().maxWidth,
          maxHeight: sheetMax(),
          borderRadius: POPUP_RADIUS,
          boxShadow: MENU_POPUP_STYLE.boxShadow,
          transform: [
            {
              translateY: props.progress.interpolate({
                inputRange: [0, 1],
                outputRange: [mobilePopupEntrance(props.box.y, props.box.height, layerHeight()), 0],
              }),
            },
          ],
        }}
      >
        <PopupTitle label={props.label} />
        {props.children(sheetMax() - SHEET_HEADER - 2)}
      </View>
    </View>
  );
}

/** The More, Plugins and agent sheets over the page; put them last in the content area so they cover the
 * page, not the strip. `onSheetLayout` hears each sheet's frame in the page ("mobile-more",
 * "mobile-plugins", "mobile-agents"; tests/mobile-bottom-nav.test.tsx), `onSheetProgress` gets each sheet's progress
 * (0 out of sight below the page, 1 in its place: it is `from * (1 - progress)` below its place) each time it is told to open or close. */
export function MobileBottomMenus(
  props: {
    onSheetLayout?: (name: string, frame: MobileNavFrame) => void;
    onSheetProgress?: (name: string, progress: ReturnType<typeof createAnimatedValue>, open: boolean) => void;
  } = {},
) {
  const BottomLeft = uiSlots["sidebar.bottom_left"];
  return (
    <>
      <BottomSheet open={mobileMoreOpen()} label={t("nav_more")} onClose={closeMobileMore} testID="mobile-more" onFrame={(frame) => props.onSheetLayout?.("mobile-more", frame)}
        onProgress={(progress, open) => props.onSheetProgress?.("mobile-more", progress, open)}
      >
        {(contentMax) => (
          // As tall as its rows, up to the sheet's room; past that (a phone on its side) they scroll,
          // as the agents do. The view in it clips, so no icon adds its own size to what scrolls
          // (PickerList, PORTING.md).
          <Scroll class="shrink" style={{ maxHeight: contentMax }} testID="mobile-more-scroll">
            <View class="overflow-hidden">
              <NavList items={moreItems()} mobile onNavigate={navigateTo} testPrefix="mobile-more" />
              <If when={BottomLeft}>
                <View class="border-t border-line-soft px-3 pb-3 pt-2">
                  {BottomLeft?.({ selectedEndpointItem: selectedEndpointItem(), currentPath: currentPath(), t })}
                </View>
              </If>
            </View>
          </Scroll>
        )}
      </BottomSheet>
      {/* The agent's workbench plugins, and a way to where they are installed and switched. */}
      <BottomSheet
        open={mobilePluginsOpen() && pluginNavItems().length > 0}
        label={t("settings_plugins_title")}
        onClose={closeMobilePlugins}
        testID="mobile-plugins"
        onFrame={(frame) => props.onSheetLayout?.("mobile-plugins", frame)}
        onProgress={(progress, open) => props.onSheetProgress?.("mobile-plugins", progress, open)}
      >
        {(contentMax) => (
          <Scroll class="shrink" style={{ maxHeight: contentMax }} testID="mobile-plugins-scroll">
            <View class="overflow-hidden">
              <NavList items={pluginNavItems()} mobile onNavigate={navigateTo} testPrefix="mobile-plugins" />
              <View class="border-t border-line-soft py-1">
                <View
                  role="button"
                  accessibilityLabel={t("nav_manage_plugins")}
                  testID="mobile-plugins-manage"
                  onPress={() => {
                    closeMobilePlugins();
                    void navigate(endpointRoutePath(String(endpointState.selectedRef || "").trim(), "/settings/plugins"), { tab: true });
                  }}
                  class="min-h-11 flex-row items-center gap-2.5 px-4 hover:bg-hover-soft focus-visible:bg-hover-soft active:bg-hover-soft"
                >
                  {/* On the rows' logos' column (20pt). */}
                  <View class="w-5 items-center">
                    <Icon name="PhGearSix" size={16} color="muted-foreground" />
                  </View>
                  <Text class="flex-1 text-sm text-(--text-sm) font-medium leading-(--leading-16-8) text-subtle" style={{ numberOfLines: 1 }}>
                    {t("nav_manage_plugins")}
                  </Text>
                </View>
              </View>
            </View>
          </Scroll>
        )}
      </BottomSheet>
      <BottomSheet open={agentMenuOpen()} label={t("endpoint_switcher_title")} onClose={() => setAgentMenuOpen(false)} testID="mobile-agents"
        onFrame={(frame) => props.onSheetLayout?.("mobile-agents", frame)}
        onProgress={(progress, open) => props.onSheetProgress?.("mobile-agents", progress, open)}
      >
        {(contentMax) => (
          <View class="p-2">
            <AgentList
              items={endpointItems()}
              selectedValue={String(selectedEndpointItem()?.value || "").trim()}
              onSelect={(item) => {
                setAgentMenuOpen(false);
                switchEndpoint(item.value);
              }}
              onOverview={() => {
                setAgentMenuOpen(false);
                goOverview();
              }}
              open={agentMenuOpen()}
              // The sheet's padding (p-2) round it.
              maxHeight={contentMax - 16}
              partID="mobile-agents"
              optionPrefix="mobile-agent-option"
              overviewTestID="mobile-agents-overview"
            />
          </View>
        )}
      </BottomSheet>
    </>
  );
}

/** A frame the strip reports for layout checks (tests/mobile-bottom-nav.test.tsx); a sheet's also
 * says where it slides in from (`from`: its translation while out of sight, below the page). */
export type MobileNavFrame = { x: number; y: number; w: number; h: number; from?: number };

/** The navigation's panel as it is drawn at one moment (`watchNavPanel`). */
export interface NavPanelMoment {
  state: MobileNavState;
  /** 0 up, 1 sunk. */
  progress: number;
  /** How much of the panel's handle shows, and of the handle over the navigation. */
  reveal: number;
  hide: number;
  /** Its outline: its upper edge over the window's foot, its height, width and corners. */
  edge: number;
  height: number;
  width: number;
  radius: number;
  /** The room the page's foot leaves it just now. */
  room: number;
}
let panelWatcher: ((moment: NavPanelMoment) => void) | null = null;
/** For tests (tests/navPanelConsole.tsx): hears every moment of the panel from now on; `null` stops it. */
export function watchNavPanel(listener: ((moment: NavPanelMoment) => void) | null) {
  panelWatcher = listener;
}

/** Keeps MobileBottomNav mounted while it glides down out of sight on detail push, and rises back
 * after a brief lead delay when popping back to a root list. */
export function MobileBottomNavHost(props: {
  visible: boolean;
  animate?: boolean;
  onPresence?: (presence: ReturnType<typeof createAnimatedValue>, visible: boolean, delayed: boolean) => void;
}) {
  const shown = signal(untracked(() => props.visible));
  const closing = signal(false);
  const presence = createAnimatedValue(untracked(() => (props.visible ? 1 : 0)));
  let generation = 0;
  let enterTimer: ReturnType<typeof setTimeout> | undefined;
  let first = true;

  const clearEnterTimer = () => {
    if (enterTimer !== undefined) {
      clearTimeout(enterTimer);
      enterTimer = undefined;
    }
  };

  effect(() => {
    const visible = props.visible;
    const canAnimate = props.animate !== false;
    untracked(() => {
      if (first) {
        first = false;
        return;
      }
      clearEnterTimer();
      const run = ++generation;
      if (visible) {
        const wasClosing = closing();
        closing.set(false);
        if (!shown()) {
          presence.set(0);
          shown.set(true);
        }
        const enterMs = canAnimate ? motionMs(NAV_ENTER_MS) : 0;
        if (enterMs <= 0) {
          presence.set(1);
          props.onPresence?.(presence, true, false);
          return;
        }
        if (wasClosing) {
          props.onPresence?.(presence, true, false);
          void presence.timing(1, { duration: enterMs, easing: MOTION_EASE });
          return;
        }
        const delayMs = motionMs(NAV_ENTER_DELAY_MS);
        props.onPresence?.(presence, true, delayMs > 0);
        if (delayMs <= 0) {
          void presence.timing(1, { duration: enterMs, easing: MOTION_EASE });
          return;
        }
        enterTimer = setTimeout(() => {
          enterTimer = undefined;
          if (run !== generation) return;
          void presence.timing(1, { duration: enterMs, easing: MOTION_EASE });
        }, delayMs);
      } else if (shown()) {
        closeMobileMore();
        closeMobilePlugins();
        setAgentMenuOpen(false);
        const exitMs = canAnimate ? motionMs(NAV_EXIT_MS) : 0;
        if (exitMs <= 0) {
          closing.set(false);
          shown.set(false);
          presence.set(0);
          props.onPresence?.(presence, false, false);
          return;
        }
        closing.set(true);
        props.onPresence?.(presence, false, false);
        void presence.timing(0, { duration: exitMs, easing: MOTION_EXIT_EASE }).then(() => {
          if (run === generation) {
            closing.set(false);
            shown.set(false);
          }
        });
      }
    });
  });

  cleanup(() => {
    clearEnterTimer();
    generation += 1;
  });

  return (
    <>
      <If when={props.visible}>
        <MobileBottomMenus />
      </If>
      <If when={shown()}>
        <MobileBottomNav closing={closing()} presence={presence} />
      </If>
    </>
  );
}

/** The strip itself. `onSlotLayout` hears each slot's frame in the row (by its test id) and the
 * active pill's ("highlight", where its slide puts it); `onResize` each time the capsule expands
 * or compacts, with how long it takes (0: at once, reduced motion). */
export function MobileBottomNav(
  props: {
    onSlotLayout?: (name: string, frame: MobileNavFrame) => void;
    onResize?: (expanded: boolean, ms: number) => void;
    closing?: boolean;
    presence?: ReturnType<typeof createAnimatedValue>;
  } = {},
) {
  const { personaProfileImageURL } = usePersonaSummary();
  // Expanded on each page the navigation shows on: shown again, or another page, starts there, and
  // whatever the last page's scroller said is forgotten (lib/navScroll.ts).
  effect(() => {
    void currentPath();
    untracked(resetNavScroll);
  });
  // The capsule follows the scrolling (`expanded`: where it is going), and glides between its two
  // sizes: `openness` is 0 (compact) or 1 (expanded), set at once, and the change of layout it
  // makes (the slots' width, the row's and the capsule's size, the captions' height) is eased by
  // the system over NAV_RESIZE_MS on MOTION_EASE (`LayoutAnimation`), every frame of the display;
  // the captions' fade and the pill's slide ride with it as style transitions (CapsuleNav). At
  // once with reduced motion. It used to be drawn from here, a new openness and a new layout per
  // animation frame: on a phone (a Pixel 8a) each of those reached the screen every second frame,
  // four or five jumps beside a list scrolling at the display's rate. Turned round half-way, the
  // system eases back from where it is.
  const expanded = signal(!untracked(navCompact));
  const openness = signal(untracked(expanded) ? 1 : 0);
  /** While it glides: the pill moves with its slot (in the glide's time, not its own slide's). */
  const resizing = signal(false);
  let glide = 0;
  const glideTo = (to: number, ms: number) => {
    const run = ++glide;
    if (ms <= 0 || untracked(openness) === to) {
      openness.set(to);
      resizing.set(false);
      return;
    }
    LayoutAnimation.configureNext({ duration: ms, update: { type: "bezier", bezier: MOTION_EASE } });
    batch(() => {
      resizing.set(true);
      openness.set(to);
    });
    setTimeout(() => {
      if (run === glide) resizing.set(false);
    }, ms);
  };
  effect(() => {
    const next = !navCompact();
    untracked(() => {
      if (next === expanded()) return;
      const ms = motionMs(NAV_RESIZE_MS);
      expanded.set(next);
      glideTo(next ? 1 : 0, ms);
      props.onResize?.(next, ms);
    });
  });
  cleanup(() => {
    glide += 1;
  });
  const moreIcon = (): IconName => (moreCurrentItem()?.icon as IconName) || "PhSquaresFour";
  const moreLabel = () =>
    moreActive() ? `${moreCurrentItem()?.title} · ${t("nav_more")}` : t("nav_more");
  const moreTitle = () => moreCurrentItem()?.title || t("nav_more");

  const selectedName = () => selectedEndpointItem()?.title || t("nav_agent");
  const selectedProfileImage = () => personaProfileImageURL() || selectedEndpointItem()?.image || defaultEndpointProfileImage;

  // The capsule holds its slots and no more, centred (the shared CapsuleNav): each slot has its
  // own stretch of the row, NAV_SLOT_MAX wide where the strip has room and narrower on a narrow
  // phone, so all of them fit; the active pill slides to the slot's place in the same geometry.
  // Expanded, the slots are wider (NAV_SLOT_EXPANDED_MAX) and the pages' icons have their captions
  // under them; the capsule draws whatever `openness` says between the two sizes.
  // The strip's own width (the frame it floats in), the window's until its first layout.
  const stripWidth = signal(0);
  const AGENT_SLOT = "agent";
  const MORE_SLOT = "more";
  const PLUGINS_SLOT = "plugins";
  const hasPlugins = () => pluginNavItems().length > 0;
  // The slot's face: the plugin shown (its logo, or its monogram, and its title), else the puzzle
  // piece and the group's name. Its accessible name says both, as More's does.
  const pluginsSlot = (): CapsuleNavSlot => {
    const item = activePluginItem();
    if (!item) {
      return { id: PLUGINS_SLOT, label: t("settings_plugins_title"), caption: t("settings_plugins_title"), icon: "PhPuzzlePiece", testID: slotTestID("mobile-nav-plugins") };
    }
    return {
      id: PLUGINS_SLOT,
      label: `${item.title} · ${t("settings_plugins_title")}`,
      caption: item.title,
      glyph: () => (
        <View class="items-center justify-center" style={{ width: PLUGIN_SLOT_ICON_BOX, height: PLUGIN_SLOT_ICON_BOX }}>
          <PluginNavLogo
            endpointRef={String(endpointState.selectedRef || "")}
            name={item.plugin}
            title={item.title}
            logoHash={item.logoHash}
            size={PLUGIN_SLOT_LOGO}
            testID={slotTestID("mobile-nav-plugins-logo")}
          />
        </View>
      ),
      testID: slotTestID("mobile-nav-plugins"),
    };
  };
  const isClosing = () => Boolean(props.closing);
  const slotTestID = (base: string) => (isClosing() ? `${base}-out` : base);
  const slots = computed<CapsuleNavSlot[]>(() => [
    ...primaryItems().map((item) => ({
      id: item.id,
      label: item.title,
      caption: item.title,
      icon: item.icon as IconName,
      testID: slotTestID(`mobile-nav-${item.pagePath.slice(1)}`),
    })),
    // The plugins' slot, only while the agent has one to show.
    ...(hasPlugins() ? [pluginsSlot()] : []),
    // More's caption names the page its icon shows (the accessible name says both).
    { id: MORE_SLOT, label: moreLabel(), caption: moreTitle(), icon: moreIcon(), testID: slotTestID("mobile-nav-more") },
    // The portrait alone, as Telegram's profile slot: selecting or pressing it adds nothing to it
    // (no ring, no status mark, no press fill); the pill behind it marks it selected, and the list
    // shows whether the agent is connected. It is not a page, so it takes no caption in the
    // expanded capsule either: the portrait is its name there, centred in its slot.
    {
      id: AGENT_SLOT,
      label: `${t("nav_agent")}: ${selectedName()}`,
      glyph: () => <AgentProfileImage image={selectedProfileImage()} size={28} />,
      testID: slotTestID("mobile-nav-agent"),
    },
  ]);
  // The current slot: an open sheet's, else the page's (a plugin's workbench is the Plugins slot's).
  const activeId = () => {
    if (agentMenuOpen()) return AGENT_SLOT;
    if (mobileMoreOpen()) return MORE_SLOT;
    if (hasPlugins() && (mobilePluginsOpen() || activePluginItem() !== null)) return PLUGINS_SLOT;
    const primary = primaryItems().find((item) => isActive(item));
    if (primary) return primary.id;
    return moreActive() ? MORE_SLOT : null;
  };
  const pressSlot = (id: string) => {
    if (id === AGENT_SLOT) return toggleAgents();
    if (id === MORE_SLOT) return toggleMore();
    if (id === PLUGINS_SLOT) return togglePlugins();
    const item = primaryItems().find((entry) => entry.id === id);
    if (item) navigateTo(item);
  };

  /* --- sinking (lib/shell.ts `markMobileNavPeek`, docs/console/mobile-bottom-nav.md) ---
     Over a page that keeps the navigation but wants its room (Solo's conversation), the capsule goes
     down until its slots are out of the window, and while it goes it grows upward from them: the
     same panel, wider and with other corners, whose new top stays at the foot of the window. Once it
     has its shape, that top's handle fades in. Back up, the same way in reverse. One number says
     where it is, `progress` (0 up, 1 sunk); the panel's whole outline (navPanelFrame) and the page's
     foot (mobileFootRoom) are read off it, so whatever turns it round (a press, a pull, another page)
     goes on from what is on screen. */
  /** The whole way down: as long as the two overlapping moves it was before. */
  const NAV_SINK_MS = 390;
  const NAV_RISE_MS = MOTION_SHEET_IN;
  /** The handle fading in, once the panel has its shape; it goes in half of that. */
  const NAV_REVEAL_MS = 160;
  // Shown already sunk (a page opened there), it is simply where it belongs.
  const startState = untracked(mobileNavState);
  const progress = signal(startState === "sunk" ? 1 : 0);
  /** How much of the panel's handle shows. */
  const reveal = signal(startState === "sunk" ? 1 : 0);
  /** How much of the handle over the navigation is there: none until the reader brought it back up. */
  const raisedHandle = signal(startState === "raised" ? 1 : 0);
  const shownReveal = () => Math.min(reveal(), navRevealRoom(progress()));
  const frame = computed(() => {
    const rowSlots = (wide: boolean) => mobileNavSlots(stripWidth() || windowSize().width, slots().length, wide).rowWidth;
    return navPanelFrame(progress(), {
      width: stripWidth() || windowSize().width,
      rowWidth: between(rowSlots(false), rowSlots(true), openness()),
      rowHeight: rowHeight(),
      below: barBelow(),
    });
  });
  /** The height of the slots' row, whichever of the capsule's sizes shows. */
  function rowHeight() {
    return between(MOBILE_NAV_HEIGHT, mobileNavExpandedHeight(), openness()) - 2 * BAR_INSET;
  }
  // The page's foot keeps to the navigation, not to where it is going.
  const releaseRoom = noteNavRoom(() => navRoomAt(progress(), raisedHandle()));

  effect(() => {
    if (!panelWatcher) return;
    const at = frame();
    const moment: NavPanelMoment = {
      state: mobileNavState(),
      progress: progress(),
      reveal: shownReveal(),
      hide: raisedHandle() * navHandleInk(progress()),
      edge: at.bottom + at.height,
      height: at.height,
      width: at.width,
      radius: at.radius,
      room: mobileFootRoom(),
    };
    untracked(() => panelWatcher?.(moment));
  });

  // The move under way: a new one, a pull or the end of the strip makes it obsolete.
  let moveSeq = 0;
  let moving = false;
  let pulling = false;
  const stopMove = () => {
    moveSeq += 1;
    moving = false;
  };
  /** Where `state` has everything once still. */
  const settle = (state: MobileNavState) => {
    stopMove();
    batch(() => {
      progress.set(state === "sunk" ? 1 : 0);
      reveal.set(state === "sunk" ? 1 : 0);
      raisedHandle.set(state === "raised" ? 1 : 0);
    });
  };
  /** Moves to where `state` has the navigation, from wherever it is now. */
  const moveTo = (state: MobileNavState) => {
    stopMove();
    pulling = false;
    if (motionMs(NAV_SINK_MS) <= 0) return settle(state);
    const sunk = state === "sunk";
    const from = { progress: progress(), reveal: reveal(), handle: raisedHandle() };
    const to = sunk ? 1 : 0;
    const left = Math.abs(to - from.progress);
    if (left === 0 && from.reveal === to && from.handle === (state === "raised" ? 1 : 0)) return;
    // The rest of the way is quicker, as there is less of it.
    const ms = left === 0 ? 0 : (sunk ? NAV_SINK_MS : NAV_RISE_MS) * Math.max(0.45, left);
    // The handle over the navigation: there for the way up, kept for the way down (both fade it by
    // where the navigation is); where the navigation is sunk its coming moves nothing.
    const handleTo = sunk ? from.handle : state === "raised" ? 1 : 0;
    const handleFrom = from.progress >= 1 ? handleTo : from.handle;
    const ease = left === 1 ? wholeWayEase : easeProgress;
    const run = ++moveSeq;
    moving = true;
    const start = Date.now();
    const step = () => {
      if (run !== moveSeq) return;
      const gone = Date.now() - start;
      const share = ms > 0 ? Math.min(1, gone / ms) : 1;
      const eased = share >= 1 ? 1 : ease(share);
      const shown = sunk ? clamp((gone - ms) / NAV_REVEAL_MS) : clamp(gone / (NAV_REVEAL_MS / 2));
      batch(() => {
        progress.set(between(from.progress, to, eased));
        raisedHandle.set(share >= 1 ? (state === "raised" ? 1 : 0) : between(handleFrom, handleTo, eased));
        // Down, it comes once the panel has its shape, never before; up, it goes at once.
        reveal.set(sunk ? (share >= 1 ? between(from.reveal, 1, shown) : from.reveal) : between(from.reveal, 0, shown));
      });
      if (share < 1 || shown < 1) requestAnimationFrame(step);
      else moving = false;
    };
    step();
  };
  let stateShown: MobileNavState = startState;
  effect(() => {
    const state = mobileNavState();
    untracked(() => {
      if (state === stateShown) return;
      stateShown = state;
      moveTo(state);
    });
  });
  // Less motion asked for while it moves: it is there at once.
  effect(() => {
    if (reduceMotion()) untracked(() => moving && settle(mobileNavState()));
  });
  cleanup(() => {
    stopMove();
    pulling = false;
    releaseRoom();
  });

  /* --- pulling ---
     The panel's top pulled up brings the navigation back; the navigation (its handle, or the capsule
     itself) pulled down sinks it. It follows the finger from where it is, also in the middle of a
     move; let go, it goes on if it was pulled a third of the way or flicked that way, and back
     otherwise, as it does when the system takes the touch away. A touch taken as a pull is no press
     any more (nsh cancels it). */
  const PULL_SLOP = 6;
  const FLICK = 0.35;
  const PULL_COMMIT = 1 / 3;
  const pull = (() => {
    // The state it started in, where the navigation was then, and the pull's own speed, from its
    // last two moves: a finger that stopped before letting go has none, whatever speed it had.
    let start: "sunk" | "raised" = "sunk";
    let startAt = 1;
    let before = { y: 0, at: 0 };
    let last = { y: 0, at: 0 };
    const sample = (y: number) => {
      const at = Date.now();
      // Moves that came together are one.
      if (at - last.at >= 4) before = last;
      last = { y, at };
    };
    const wanted = () => {
      const state = untracked(mobileNavState);
      return state === "sunk" || state === "raised" ? state : null;
    };
    const finish = (released: boolean) => {
      if (!pulling) return;
      pulling = false;
      const span = last.at - before.at;
      const speed = released && Date.now() - last.at < 80 && span > 0 ? (last.y - before.y) / span : 0;
      const toSunk = start === "sunk";
      const way = toSunk ? -1 : 1;
      const gone = (untracked(progress) - startAt) * way;
      const on = released && (speed * way > FLICK || (speed * way >= -FLICK && gone > PULL_COMMIT));
      // On: the state changes, and its effect moves everything on from here. Else back.
      if (on) raiseMobileNav(toSunk);
      else moveTo(start);
    };
    return PanResponder.create({
      onMoveShouldSetPanResponder: (event, gesture) => {
        sample(event.pageY);
        const state = wanted();
        return (
          state !== null &&
          Math.abs(gesture.dy) > PULL_SLOP &&
          Math.abs(gesture.dy) > Math.abs(gesture.dx) &&
          (state === "sunk" ? gesture.dy < 0 : gesture.dy > 0)
        );
      },
      onPanResponderGrant: (_event, gesture) => {
        const state = wanted();
        if (!state) return;
        stopMove();
        pulling = true;
        start = state;
        startAt = untracked(progress);
        // The pull is taken once it has moved past the slop: that first stretch counts as a move
        // of one frame, so a short quick flick still has its speed.
        before = { y: gesture.y0, at: last.at - 16 };
        // Sunk, the handle over the navigation comes with it: here its coming moves nothing.
        if (state === "sunk" && startAt >= 1) raisedHandle.set(1);
      },
      onPanResponderMove: (event, gesture) => {
        if (!pulling) return;
        sample(event.pageY);
        const at = clamp(startAt + gesture.dy / navSinkWay(untracked(rowHeight), untracked(barBelow)));
        batch(() => {
          progress.set(at);
          // What has gone does not come back until the panel has its shape again (moveTo).
          reveal.set(Math.min(untracked(reveal), navRevealRoom(at)));
        });
      },
      onPanResponderRelease: () => finish(true),
      onPanResponderTerminate: () => finish(false),
    });
  })();

  /* --- the two buttons --- */
  // The keyboard's focus goes from one to the other as they change places (the one left takes none).
  let focused: "show" | "hide" | null = null;
  let showRef: ViewRef | undefined;
  let hideRef: ViewRef | undefined;
  effect(() => {
    const state = mobileNavState();
    untracked(() => {
      const next = focused === "show" && state === "raised" ? hideRef : focused === "hide" && state === "sunk" ? showRef : null;
      if (next) void Promise.resolve().then(() => next.focus());
    });
  });
  const sunk = () => mobileNavSunk();
  const raised = () => mobileNavState() === "raised";
  const FOCUS_RING = "absolute rounded-full border-2 border-transparent group-focus-visible:border-blue-lighter";

  const presenceStyle = () =>
    props.presence
      ? {
          opacity: props.presence,
          transform: [
            {
              translateY: props.presence.interpolate({
                inputRange: [0, 1],
                outputRange: [NAV_FOOT_TRAVEL, 0],
              }),
            },
            {
              scale: props.presence.interpolate({
                inputRange: [0, 1],
                outputRange: [0.96, 1],
              }),
            },
          ],
        }
      : {};

  return (
    <View
      role="navigation"
      accessibilityLabel={t("mobile_nav")}
      testID={isClosing() ? "mobile-bottom-nav-out" : "mobile-bottom-nav"}
      accessibilityElementsHidden={isClosing() || undefined}
      importantForAccessibility={isClosing() ? "no-hide-descendants" : undefined}
      // The capsule floats over the foot of the page, which scrolls on under it (each page's main
      // list ends with MobileBarSpacer). It sits above the bottom system bar: on Android by the
      // room lib/systemInsets.ts gives it (none while the keyboard is up), elsewhere by the safe
      // area; over an open workbench (phones), which takes that inset, by none. Only the capsule
      // takes presses; the page shows and works round it. The strip is as tall as anything of the
      // navigation reaches, and cuts off what has sunk past its foot (a workbench may be there).
      class="absolute bottom-0 left-0 right-0 z-50 overflow-hidden"
      onLayout={({ bounds }) => stripWidth.set(bounds.size.width)}
      style={{ height: barBelow() + stripHeight(), pointerEvents: isClosing() ? "none" : "box-none", ...presenceStyle() }}
      {...(isClosing() ? {} : pull.panHandlers)}
    >
      {/* Brought back up over a page that sinks it, its handle: a press sends it down again. Before the slots, as Tab goes. */}
      <If when={mobileNavPeek()}>
        <View
          role="button"
          ref={(node: ViewRef) => {
            hideRef = node;
          }}
          disabled={!raised() || isClosing()}
          onPress={() => raiseMobileNav(false)}
          onFocus={() => {
            focused = "hide";
          }}
          onBlur={() => {
            if (focused === "hide") focused = null;
          }}
          accessibilityLabel={t("mobile_nav_hide")}
          accessibilityState={{ expanded: true }}
          accessibilityElementsHidden={!raised() || isClosing()}
          importantForAccessibility={raised() && !isClosing() ? undefined : "no-hide-descendants"}
          testID={isClosing() ? undefined : "mobile-nav-handle"}
          hitSlop={{ left: 24, right: 24, top: 8 }}
          class="group absolute w-20 items-center justify-center"
          style={{
            left: (stripWidth() || windowSize().width) / 2 - 40,
            bottom: frame().bottom + frame().height,
            height: MOBILE_NAV_HANDLE_HEIGHT,
            opacity: raisedHandle() * navHandleInk(progress()),
            pointerEvents: raised() && !isClosing() ? "auto" : "none",
          }}
        >
          <View accessibilityElementsHidden class={`${FOCUS_RING} inset-0`} style={{ pointerEvents: "none" }} testID={isClosing() ? undefined : "mobile-nav-handle-focus-ring"} />
          <View class="h-1 w-9 rounded-full bg-line" accessibilityElementsHidden />
        </View>
      </If>
      <CapsuleNav
        slots={slots()}
        active={activeId()}
        onPress={pressSlot}
        width={stripWidth() || windowSize().width}
        testID={isClosing() ? "mobile-nav-capsule-out" : "mobile-nav-capsule"}
        onSlotLayout={props.onSlotLayout}
        expansion={{ openness: openness(), expanded: expanded(), resizing: resizing(), resizeMs: motionMs(NAV_RESIZE_MS), rowTestID: isClosing() ? undefined : "mobile-nav-row" }}
        // Still in the window on their way down, they take their presses.
        inert={isClosing() || (sunk() && navSlotsOut(progress()))}
        frame={(row) => (
          // The navigation's one panel: its outline is navPanelFrame's, its slots at its foot, what
          // it grew at its top.
          <GlassCapsule
            testID={isClosing() ? "mobile-nav-capsule-out" : "mobile-nav-capsule"}
            class="items-center justify-end overflow-hidden"
            style={{
              position: "absolute",
              left: frame().left,
              bottom: frame().bottom,
              width: frame().width,
              height: frame().height,
              borderRadius: frame().radius,
              // Lighter as it sinks.
              boxShadow: navPanelShadow(progress()),
            }}
          >
            {row()}
            <View
              testID={isClosing() ? undefined : "mobile-nav-peek"}
              class="absolute left-0 right-0 top-0 overflow-hidden"
              style={{ height: Math.min(frame().top, MOBILE_NAV_PEEK_HEIGHT + barBelow()), pointerEvents: sunk() && !isClosing() ? "auto" : "none" }}
              accessibilityElementsHidden={!sunk() || isClosing()}
              importantForAccessibility={sunk() && !isClosing() ? undefined : "no-hide-descendants"}
            >
              <View
                role="button"
                ref={(node: ViewRef) => {
                  showRef = node;
                }}
                disabled={!sunk() || isClosing()}
                onPress={() => raiseMobileNav(true)}
                onFocus={() => {
                  focused = "show";
                }}
                onBlur={() => {
                  if (focused === "show") focused = null;
                }}
                accessibilityLabel={t("mobile_nav_show")}
                accessibilityState={{ expanded: false }}
                testID={isClosing() ? undefined : "mobile-nav-peek-button"}
                class="group items-center"
                style={{ height: MOBILE_NAV_PEEK_HEIGHT + barBelow() }}
              >
                <View
                  accessibilityElementsHidden
                  class={`${FOCUS_RING} left-1 right-1 top-1`}
                  style={{ height: MOBILE_NAV_PEEK_HEIGHT - 8, pointerEvents: "none" }}
                  testID={isClosing() ? undefined : "mobile-nav-peek-focus-ring"}
                />
                {/* In the middle of the panel's room over the inset. */}
                <View
                  accessibilityElementsHidden
                  class="mt-2.5 h-1 w-9 rounded-full bg-line"
                  style={{ opacity: shownReveal() }}
                  testID={isClosing() ? undefined : "mobile-nav-peek-handle"}
                />
              </View>
            </View>
          </GlassCapsule>
        )}
      />
    </View>
  );
}
