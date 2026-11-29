// The phone navigation (the Vue console's AppMobileBottomNav, AppMobileBottomMenu and
// AppMobileAgentSwitcher): icons at the foot of the window, the primary pages, More, and the agent,
// in a capsule that floats on the page (the layout of Telegram's tab bar; design/ui-refresh.html
// §4). Expanded, each page's icon has its label under it; reading down into a page's content
// compacts it to the icons alone, and going back up (or reaching the top) expands it again
// (lib/navScroll.ts, docs/console/mobile-bottom-nav.md). A lighter pill behind the active slot
// slides to it, and its icon fills.
// More and the agent open the same popup, over a scrim: the phone's floating paper
// (design/mobile-popups.md, lib/mobilePopup.ts), which every other popup on phones follows: all
// four corners round, a small gap in from the window's sides and above the bar, sliding up from
// below the window's bottom edge; More's lists the other pages, the agent's the agents
// (AgentSwitcher's `AgentList`, the sidebar switcher's rows). Escape, Android's Back or a press
// outside closes either.
import type { JSX } from "nsh";
import { cleanup, computed, createAnimatedValue, effect, keyboardFrame, keymap, PanResponder, platform, safeArea, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { translate } from "../../lib/core/context.js";
import {
  closeMobileMore,
  currentPath,
  endpointItems,
  goOverview,
  goTo,
  isNavPathActive,
  mobileMoreOpen,
  navItems,
  selectedEndpointItem,
  setMobileMoreOpen,
  switchEndpoint,
  phoneWorkbenchOpen,
  systemInsets,
  EDGE_TO_EDGE,
  mobileNavPeek,
  mobileNavPeekNote,
  mobileNavSunk,
  raiseMobileNav,
  type NavItem,
} from "../../lib/shell";
import { glassClass, glassStyle } from "../../lib/glass";
import { navCompact, resetNavScroll } from "../../lib/navScroll";
import { onSystemBack } from "../../lib/systemBack";
import { easeProgress, MOTION_EASE, MOTION_EXIT_EASE, MOTION_SHEET_IN, MOTION_SHEET_OUT, motionMs } from "../motion/tokens";
import defaultEndpointAvatar from "../../assets/images/app_logo_current.svg";
import { mobilePopupEntrance } from "../../lib/mobilePopup";
import { CONTINUOUS } from "../corners";
import { MENU_POPUP_STYLE, POPUP_RADIUS, POPUP_TITLE_HEIGHT, PopupTitle, type IconName } from "../ui";
import { AgentAvatar, AgentList } from "./AgentSwitcher";
import { usePersonaSummary } from "./personaSummary";
import { NavList } from "./Sidebar";
import { uiSlots } from "./slots";
import { CapsuleNav, type CapsuleNavSlot } from "../shared/CapsuleBar";
import {
  BAR_BELOW,
  BAR_SIDE,
  barShadow,
  mobileBarRoom,
  mobileSheetFrame,
  MOBILE_NAV_HANDLE_HEIGHT,
  MOBILE_NAV_HEIGHT,
  mobileNavPeekHeight,
  mobileNavSinkTravel,
  mobileBarShift,
  mobileNavSlots,
} from "./mobileBar";

export { MOBILE_NAV_HEIGHT };

/** How long the capsule takes to expand or compact (none with reduced motion). */
export const NAV_RESIZE_MS = 160;

const between = (from: number, to: number, progress: number) => from + (to - from) * progress;

const t = translate as (key: string, vars?: Record<string, unknown>) => string;

const PRIMARY_PAGE_PATHS = ["/chat", "/contacts", "/todo"];

// The agents' sheet; More's state is lib/shell's (navigation closes it).
const agentMenuOpen = signal(false);

function setAgentMenuOpen(open: boolean) {
  if (open) closeMobileMore();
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

const primaryItems = computed(() =>
  PRIMARY_PAGE_PATHS.map((pagePath) => navItems().find((item) => item.pagePath === pagePath)).filter(
    (item): item is NavItem => Boolean(item),
  ),
);
const moreItems = computed(() =>
  navItems().filter((item) => !item.separator && typeof item.pagePath === "string" && !PRIMARY_PAGE_PATHS.includes(item.pagePath)),
);
const isActive = (item: NavItem) => isNavPathActive(item, currentPath());
const moreCurrentItem = () => moreItems().find((item) => isActive(item)) || null;
const moreActive = () => moreCurrentItem() !== null;

function navigateTo(item: NavItem) {
  closeMobileMore();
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
          // As the bar: no outer shadow on Android, where it would not follow the corners.
          boxShadow: platform.os === "android" ? undefined : MENU_POPUP_STYLE.boxShadow,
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

/** The More and agent sheets over the page; put them last in the content area so they cover the
 * page, not the strip. `onSheetLayout` hears each sheet's frame in the page ("mobile-more",
 * "mobile-agents"; tests/mobile-bottom-nav.test.tsx), `onSheetProgress` gets each sheet's progress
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
        {() => (
          <View class="shrink">
            <NavList items={moreItems()} mobile onNavigate={navigateTo} testPrefix="mobile-more" />
            <If when={BottomLeft}>
              <View class="border-t border-line-soft px-3 pb-3 pt-2">
                {BottomLeft?.({ selectedEndpointItem: selectedEndpointItem(), currentPath: currentPath(), t })}
              </View>
            </If>
          </View>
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

/** The strip itself. `onSlotLayout` hears each slot's frame in the row (by its test id) and the
 * active pill's ("highlight", where its slide puts it); `onResize` each time the capsule expands
 * or compacts, with how long it takes (0: at once, reduced motion). */
export function MobileBottomNav(
  props: { onSlotLayout?: (name: string, frame: MobileNavFrame) => void; onResize?: (expanded: boolean, ms: number) => void } = {},
) {
  const { personaAvatarURL } = usePersonaSummary();
  // Expanded on each page the navigation shows on: shown again, or another page, starts there, and
  // whatever the last page's scroller said is forgotten (lib/navScroll.ts).
  effect(() => {
    void currentPath();
    untracked(resetNavScroll);
  });
  // The capsule follows the scrolling (`expanded`: where it is going), and glides between its two
  // sizes: `openness` runs from 0 (compact) to 1 (expanded) over NAV_RESIZE_MS on MOTION_EASE, at
  // once with reduced motion, and the slots' width, the row's height and the labels follow it. The
  // glide is the strip's own, frame by frame, so nothing else on the page moves with it (a layout
  // animation would ease whatever else the same commit moves, such as a list's rows; and the web
  // runtime's refs have no `animateLayout`). Turned round half-way, it goes back from where it is.
  const expanded = signal(!untracked(navCompact));
  const openness = signal(untracked(expanded) ? 1 : 0);
  /** While it glides: the pill follows its slot frame by frame (its own slide would lag). */
  const resizing = signal(false);
  let glide = 0;
  const glideTo = (to: number, ms: number) => {
    const run = ++glide;
    const from = openness();
    if (ms <= 0 || from === to) {
      openness.set(to);
      resizing.set(false);
      return;
    }
    resizing.set(true);
    const start = Date.now();
    const step = () => {
      if (run !== glide) return;
      const t = Math.min(1, (Date.now() - start) / ms);
      openness.set(t >= 1 ? to : between(from, to, easeProgress(t)));
      if (t < 1) requestAnimationFrame(step);
      else resizing.set(false);
    };
    requestAnimationFrame(step);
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
  const slotCount = () => primaryItems().length + 2;
  const activeSlot = () => {
    if (agentMenuOpen()) return slotCount() - 1;
    if (mobileMoreOpen()) return primaryItems().length;
    const primaryIndex = primaryItems().findIndex((item) => isActive(item));
    if (primaryIndex >= 0) return primaryIndex;
    return moreActive() ? primaryItems().length : -1;
  };
  const moreIcon = (): IconName => (moreCurrentItem()?.icon as IconName) || "PhSquaresFour";
  const moreLabel = () =>
    moreActive() ? `${moreCurrentItem()?.title} · ${t("nav_more")}` : t("nav_more");
  const moreTitle = () => moreCurrentItem()?.title || t("nav_more");

  const selectedName = () => selectedEndpointItem()?.title || t("nav_agent");
  const selectedAvatar = () => personaAvatarURL() || selectedEndpointItem()?.image || defaultEndpointAvatar;

  // The capsule holds its slots and no more, centred (the shared CapsuleNav): each slot has its
  // own stretch of the row, NAV_SLOT_MAX wide where the strip has room and narrower on a narrow
  // phone, so all five fit; the active pill slides to the slot's place in the same geometry.
  // Expanded, the slots are wider (NAV_SLOT_EXPANDED_MAX) and the pages' icons have their captions
  // under them; the capsule draws whatever `openness` says between the two sizes.
  // The strip's own width (the frame it floats in), the window's until its first layout.
  const stripWidth = signal(0);
  const AGENT_SLOT = "agent";
  const MORE_SLOT = "more";
  const slots = computed<CapsuleNavSlot[]>(() => [
    ...primaryItems().map((item) => ({ id: item.id, label: item.title, caption: item.title, icon: item.icon as IconName, testID: `mobile-nav-${item.pagePath.slice(1)}` })),
    // More's caption names the page its icon shows (the accessible name says both).
    { id: MORE_SLOT, label: moreLabel(), caption: moreTitle(), icon: moreIcon(), testID: "mobile-nav-more" },
    // The portrait alone, as Telegram's profile slot: selecting or pressing it adds nothing to it
    // (no ring, no status mark, no press fill); the pill behind it marks it selected, and the list
    // shows whether the agent is connected. It is not a page, so it takes no caption in the
    // expanded capsule either: the portrait is its name there, centred in its slot.
    { id: AGENT_SLOT, label: `${t("nav_agent")}: ${selectedName()}`, glyph: () => <AgentAvatar image={selectedAvatar()} size={28} />, testID: "mobile-nav-agent" },
  ]);
  const activeId = () => {
    const at = activeSlot();
    return at >= 0 ? (slots()[at]?.id ?? null) : null;
  };
  const pressSlot = (id: string) => {
    if (id === AGENT_SLOT) return toggleAgents();
    if (id === MORE_SLOT) return toggleMore();
    const item = primaryItems().find((entry) => entry.id === id);
    if (item) navigateTo(item);
  };

  /* --- sinking (lib/shell.ts `markMobileNavPeek`) ---
     Over a page that keeps the navigation but wants its room (Solo's conversation), the strip
     slides down out of the window, and what is left of it is its top edge: the peek, a tab at the
     foot of the window with a handle and the page's note. The two moves overlap so they read as
     one thing going down and settling: the navigation leaves on a curve that starts and ends
     gently, and while it is still on its way the peek comes up from the same edge, as wide as the
     capsule at first and widening as it rises; its handle and note show last, once it is still.
     Back up, the same in reverse and a little quicker: the note goes, the peek drops, and the
     navigation rises from where it went. With reduced motion both are simply where they belong. */
  const NAV_SINK_MS = 300;
  const NAV_RISE_MS = MOTION_SHEET_IN;
  const PEEK_RISE_MS = 240;
  const PEEK_DROP_MS = 170;
  const PEEK_INK_MS = 160;
  /** The navigation's own curve down: a slow start, a clear travel, a soft landing. */
  const NAV_SINK_EASE: [number, number, number, number] = [0.5, 0, 0.3, 1];
  /** Room past the window's edge for the shadows, so nothing of the part that left still shows. */
  const OUT_MARGIN = 24;
  /** How far the strip runs on below the window's foot, so its lower corners and edge are out of sight. */
  const PEEK_UNDER = 28;
  const below = () => (systemInsets() ? systemInsets()!.bottomNav : phoneWorkbenchOpen() ? 0 : safeArea().bottom);
  const peekHeight = () => mobileNavPeekHeight() + below();
  const stripHeight = signal(0);
  const navOut = () => (stripHeight() || MOBILE_NAV_HEIGHT + BAR_BELOW + below()) + OUT_MARGIN;
  const peekOut = () => peekHeight() + OUT_MARGIN;
  /** How narrow the peek starts: the compact capsule's width in its own. */
  const peekStartScale = () => {
    const width = stripWidth() || windowSize().width;
    const full = Math.max(1, width - 2 * BAR_SIDE);
    return Math.min(1, (mobileNavSlots(width, slots().length, false).rowWidth + 9) / full);
  };
  const sinkY = createAnimatedValue(0);
  const peekY = createAnimatedValue(untracked(peekOut));
  const peekScale = createAnimatedValue(1);
  const peekInk = createAnimatedValue(0);
  let sinkSeq = 0;
  let sinkTimers: ReturnType<typeof setTimeout>[] = [];
  let sunkShown: boolean | null = null;
  let moving = false;
  // Whether the page shown before this change already sank the navigation: then the change is the
  // reader's own (the strip pressed or pulled, the handle), on a page that stays, and the page's
  // foot travels with the navigation. Coming to such a page or leaving it, the page itself is on
  // its way.
  let peekShown = false;
  // Where a pull has the navigation now, 0 (up) to 1 (sunk), and how far that holds the page's foot
  // from its place; null and 0 when no pull moved it.
  let held: number | null = null;
  let shiftNow = 0;
  const later = (ms: number, run: () => void) => {
    const seq = sinkSeq;
    sinkTimers.push(setTimeout(() => seq === sinkSeq && run(), ms));
  };
  const stopMoves = () => {
    sinkSeq += 1;
    for (const timer of sinkTimers) clearTimeout(timer);
    sinkTimers = [];
    moving = false;
  };
  const settle = (sunk: boolean) => {
    sinkY.set(sunk ? untracked(navOut) : 0);
    peekY.set(sunk ? 0 : untracked(peekOut));
    peekScale.set(1);
    peekInk.set(sunk ? 1 : 0);
    mobileBarShift.set(0);
    shiftNow = 0;
    held = null;
  };
  /** The navigation, its strip and the page's foot as a pull holds them at `at` (0 up, 1 sunk). */
  const place = (at: number, sunk: boolean) => {
    const out = untracked(navOut);
    sinkY.set(at * out);
    // The strip shares the second half of the way: out of sight until the navigation is half down.
    const share = Math.max(0, Math.min(1, at * 2 - 1));
    peekY.set((1 - share) * untracked(peekOut));
    peekScale.set(untracked(peekStartScale) + (1 - untracked(peekStartScale)) * share);
    peekInk.set(share >= 1 ? 1 : 0);
    // The page's foot stands where its room has it for the state the pull started from.
    shiftNow = sunk ? -(1 - at) * untracked(mobileNavSinkTravel) : at * untracked(mobileNavSinkTravel);
    mobileBarShift.set(shiftNow);
    held = at;
  };
  /**
   * Moves to `sunk` from wherever things are: the whole way after a press, the rest of it after a
   * pull (quicker, as less is left). `foot` is how far the page's foot is from its place for
   * `sunk`, which the same move brings home.
   */
  const sinkTo = (sunk: boolean, foot: number) => {
    stopMoves();
    // How much of the way is left, for a pull let go part-way.
    const left = held === null ? 1 : sunk ? 1 - held : held;
    held = null;
    if (motionMs(NAV_SINK_MS) <= 0) return settle(sunk);
    const scale = Math.max(0.45, left);
    moving = true;
    later((NAV_SINK_MS + PEEK_RISE_MS + PEEK_INK_MS) * scale, () => {
      moving = false;
      // Where it belongs for the strip as it measures now.
      if (sunkShown) sinkY.set(navOut());
    });
    shiftNow = 0;
    if (sunk) {
      const ms = NAV_SINK_MS * scale;
      // In a tick of its own: started in the one that also changes the strip (its handle comes
      // with the page that sinks it), the web runtime lands the move at once.
      later(0, () => void sinkY.timing(navOut(), { duration: ms, easing: left < 1 ? MOTION_EASE : NAV_SINK_EASE }));
      if (foot !== 0) {
        mobileBarShift.set(foot);
        later(0, () => void mobileBarShift.timing(0, { duration: ms, easing: left < 1 ? MOTION_EASE : NAV_SINK_EASE }));
      } else mobileBarShift.set(0);
      later(left < 1 ? 0 : NAV_SINK_MS / 2, () => {
        if (left >= 1) {
          peekScale.set(peekStartScale());
          peekInk.set(0);
        }
        void peekY.timing(0, { duration: PEEK_RISE_MS * scale, easing: MOTION_EASE });
        void peekScale.timing(1, { duration: PEEK_RISE_MS * scale, easing: MOTION_EASE });
      });
      later((left < 1 ? 0 : NAV_SINK_MS / 2) + PEEK_RISE_MS * scale - 60, () => void peekInk.timing(1, { duration: PEEK_INK_MS, easing: MOTION_EASE }));
    } else {
      void peekInk.timing(0, { duration: PEEK_INK_MS / 2, easing: MOTION_EXIT_EASE });
      void peekY.timing(peekOut(), { duration: PEEK_DROP_MS, easing: MOTION_EXIT_EASE });
      void peekScale.timing(peekStartScale(), { duration: PEEK_DROP_MS, easing: MOTION_EXIT_EASE });
      const wait = left < 1 ? 0 : PEEK_DROP_MS / 2;
      const ms = NAV_RISE_MS * scale;
      later(wait, () => void sinkY.timing(0, { duration: ms, easing: MOTION_EASE }));
      if (foot !== 0) {
        mobileBarShift.set(foot);
        later(wait, () => void mobileBarShift.timing(0, { duration: ms, easing: MOTION_EASE }));
      } else mobileBarShift.set(0);
    }
  };
  effect(() => {
    const sunk = mobileNavSunk();
    // A new measure of the strip while it is down keeps it wholly out of the window.
    void stripHeight();
    void below();
    untracked(() => {
      const first = sunkShown === null;
      const changed = sunkShown !== sunk;
      sunkShown = sunk;
      const stays = peekShown && mobileNavPeek();
      peekShown = mobileNavPeek();
      if (!changed) {
        // Never while it is on its way: the strip grows as its handle comes, in the first frames
        // of the way down, and setting the end there would land it at once.
        if (sunk && !moving && held === null) sinkY.set(navOut());
        return;
      }
      // Shown already sunk (the page opened there): no travel to show.
      if (first) {
        stopMoves();
        return settle(sunk);
      }
      // The room at the page's foot changed with the state: its foot is carried from where it
      // stood (a pull may have moved it) to its new place.
      const foot = stays ? shiftNow + (sunk ? -untracked(mobileNavSinkTravel) : untracked(mobileNavSinkTravel)) : 0;
      sinkTo(sunk, foot);
    });
  });
  cleanup(stopMoves);

  /* --- pulling ---
     The strip pulled up brings the navigation back; the navigation (its handle, or the capsule
     itself) pulled down sinks it. The navigation follows the finger; let go, it goes on if it was
     pulled a third of the way or flicked that way, and back otherwise. A press
     that does not move is the strip's or the tab's own. */
  const PULL_SLOP = 6;
  const FLICK = 0.35;
  const PULL_COMMIT = 1 / 3;
  const pull = (fromSunk: boolean) => {
    let drawn = false;
    // The pull's own speed, from its last two moves: a finger that stopped before letting go has
    // none, whatever speed the gesture last had.
    let before = { dy: 0, at: 0 };
    let last = { dy: 0, at: 0 };
    const finish = () => {
      if (!drawn) return;
      drawn = false;
      const at = held ?? (fromSunk ? 1 : 0);
      const span = last.at - before.at;
      const speed = Date.now() - last.at < 80 && span > 0 ? (last.dy - before.dy) / span : 0;
      // Pulled a third of the way, it goes on: near the window's foot there is not the room to
      // pull the navigation half-way down.
      const gone = fromSunk ? 1 - at : at;
      const toSunk = speed > FLICK ? true : speed < -FLICK ? false : gone > PULL_COMMIT ? !fromSunk : fromSunk;
      if (toSunk === fromSunk) {
        // Back where it was: the state stays, so the move is only this one.
        const foot = shiftNow;
        sinkTo(fromSunk, foot);
      } else {
        // The state changes; its effect carries everything on from where the pull left it.
        raiseMobileNav(!toSunk);
      }
    };
    return PanResponder.create({
      onMoveShouldSetPanResponder: (_event, gesture) =>
        untracked(mobileNavPeek) &&
        untracked(mobileNavSunk) === fromSunk &&
        Math.abs(gesture.dy) > PULL_SLOP &&
        Math.abs(gesture.dy) > Math.abs(gesture.dx) &&
        (fromSunk ? gesture.dy < 0 : gesture.dy > 0),
      onPanResponderGrant: (_event, gesture) => {
        stopMoves();
        drawn = true;
        // The pull is taken once it has moved past the slop: that first stretch counts as a move
        // of one frame, so a short quick flick still has its speed.
        const now = Date.now();
        before = { dy: 0, at: now - 16 };
        last = { dy: gesture.dy, at: now };
      },
      onPanResponderMove: (_event, gesture) => {
        if (!drawn) return;
        before = last;
        last = { dy: gesture.dy, at: Date.now() };
        const way = untracked(navOut);
        const at = Math.max(0, Math.min(1, (fromSunk ? 1 : 0) + gesture.dy / way));
        place(at, fromSunk);
      },
      onPanResponderRelease: finish,
      onPanResponderTerminate: finish,
    });
  };
  const pullUp = pull(true);
  const pullDown = pull(false);

  return [
    // The sunk navigation's top edge: a press brings the navigation back.
    <View
      testID="mobile-nav-peek"
      accessibilityElementsHidden={!mobileNavSunk()}
      class="absolute bottom-0 left-0 right-0 z-50 items-center"
      style={{ paddingLeft: BAR_SIDE, paddingRight: BAR_SIDE, pointerEvents: "box-none", transform: [{ translateY: peekY }] }}
      {...pullUp.panHandlers}
    >
      <BaseButton
        disabled={!mobileNavSunk()}
        onPress={() => raiseMobileNav(true)}
        accessibilityLabel={t("mobile_nav_show")}
        testID="mobile-nav-peek-button"
        // Rounded and outlined all round, as the capsule is, with its lower part past the
        // window's foot: Android cuts the corners of a box whose outline leaves one side out.
        class={`w-full items-center rounded-[20px] border-[0.5px] border-line ${glassClass("nav")}`}
        style={{
          height: peekHeight() + PEEK_UNDER,
          marginBottom: -PEEK_UNDER,
          paddingBottom: below() + PEEK_UNDER,
          ...glassStyle(),
          boxShadow: platform.os === "android" ? undefined : barShadow(),
          transform: [{ scaleX: peekScale }],
        }}
      >
        <View class="mt-1.5 h-1 w-9 rounded-full bg-line" accessibilityElementsHidden />
        <Text
          class="mt-[7px] px-3 text-center font-mono text-(--text-11) leading-(--leading-15-4) tracking-[0.02em] text-muted-foreground"
          style={{ numberOfLines: 1, opacity: peekInk }}
          testID="mobile-nav-peek-note"
        >
          {mobileNavPeekNote()}
        </Text>
      </BaseButton>
    </View>,
    <View
      role="navigation"
      accessibilityLabel={t("mobile_nav")}
      accessibilityElementsHidden={mobileNavSunk()}
      testID="mobile-bottom-nav"
      // The capsule floats over the foot of the page, which scrolls on under it (each page's main
      // list ends with MobileBarSpacer). It sits above the bottom system bar: on Android by the
      // room lib/systemInsets.ts gives it (none while the keyboard is up), elsewhere by the safe
      // area; over an open workbench (phones), which takes that inset, by none. Only the capsule
      // takes presses; the page shows and works round it.
      class={`absolute bottom-0 left-0 right-0 z-50 items-center ${systemInsets() || phoneWorkbenchOpen() ? "" : "pb-[env(safe-area-inset-bottom)]"}`}
      onLayout={({ bounds }) => {
        stripWidth.set(bounds.size.width);
        stripHeight.set(bounds.size.height);
      }}
      style={{
        paddingLeft: BAR_SIDE,
        paddingRight: BAR_SIDE,
        paddingBottom: systemInsets() ? systemInsets()!.bottomNav + BAR_BELOW : undefined,
        pointerEvents: "box-none",
        transform: [{ translateY: sinkY }],
      }}
      {...pullDown.panHandlers}
    >
      {/* Over a page that sinks it, its handle: a press sends it down again. */}
      <If when={mobileNavPeek()}>
        <BaseButton
          disabled={mobileNavSunk()}
          onPress={() => raiseMobileNav(false)}
          accessibilityLabel={t("mobile_nav_hide")}
          testID="mobile-nav-handle"
          class="w-20 items-center justify-center"
          style={{ height: MOBILE_NAV_HANDLE_HEIGHT }}
        >
          <View class="h-1 w-9 rounded-full bg-line" accessibilityElementsHidden />
        </BaseButton>
      </If>
      <CapsuleNav
        slots={slots()}
        active={activeId()}
        onPress={pressSlot}
        width={stripWidth() || windowSize().width}
        testID="mobile-nav-capsule"
        style={{ marginBottom: systemInsets() ? 0 : BAR_BELOW }}
        onSlotLayout={props.onSlotLayout}
        expansion={{ openness: openness(), expanded: expanded(), resizing: resizing(), rowTestID: "mobile-nav-row" }}
      />
    </View>,
  ];
}
