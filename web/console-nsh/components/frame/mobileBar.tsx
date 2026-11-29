// The phone's floating bottom bar's room (components/frame/MobileBottomNav.tsx): the bar floats
// over the foot of the page, so each page's main list ends with MobileBarSpacer to scroll its last
// row clear of it.
import type { JSX } from "nsh";
import { platform, safeArea, signal, untracked, View } from "nsh";
import { textPoints } from "../../lib/stores/index.js";
import { shadowColor } from "../solidLook";
import { glassClass, glassEnabled, glassStyle } from "../../lib/glass";
import { mobileBottomNavVisible, mobileNavState, mobileNavSunk, phoneWorkbenchOpen, systemInsets } from "../../lib/shell";
import { mobilePopupFrame, type MobilePopupFrame } from "../../lib/mobilePopup";
import type { Edges } from "../../lib/systemInsets";

/** The capsule's height, compact (icons only): 50pt slots inset 4pt all round. */
export const MOBILE_NAV_HEIGHT = 58;
/**
 * The capsule's height expanded (icons over their labels): 56pt slots inset 4pt all round. The
 * most it takes, so the pages' room for it (mobileBarRoom) is this whichever way it shows: the
 * capsule compacting or expanding never moves the page.
 */
export const MOBILE_NAV_EXPANDED_HEIGHT = 64;
/** A label's line in the expanded capsule and what its text is drawn in, at the standard font size. */
export const NAV_LABEL_LINE = 14;
const PEEK_NOTE_LINE = 15.4;
/** The room an enlarged line of text takes past the standard one (none when it is smaller). */
const growth = (line: number) => Math.max(0, textPoints(line) - line);
/** The expanded capsule's height at the font size shown: its labels' line grows it. */
export const mobileNavExpandedHeight = () => MOBILE_NAV_EXPANDED_HEIGHT + growth(NAV_LABEL_LINE);
/** The height of what the sunk navigation's panel shows, at the font size shown: its note's line grows it. */
export const mobileNavPeekHeight = () => MOBILE_NAV_PEEK_HEIGHT + growth(PEEK_NOTE_LINE);
/** What the sunk navigation's panel shows at the window's foot: its handle over the page's note. */
export const MOBILE_NAV_PEEK_HEIGHT = 40;
/** The handle above the navigation brought back up, which sends it down again. */
export const MOBILE_NAV_HANDLE_HEIGHT = 22;
// The room the navigation has just now, without the bottom inset, while it is mounted (MobileBottomNav).
const navRoomNow = signal<(() => number) | null>(null);
/** The navigation, as it is mounted, says the room it has just now; the function returned lets go of it. */
export function noteNavRoom(room: () => number) {
  navRoomNow.set(room);
  return () => {
    if (untracked(navRoomNow) === room) navRoomNow.set(null);
  };
}
/** The capsule's gap above the bottom safe area. */
export const BAR_BELOW = 8;
/** Room left between the end of a page's list and the capsule's top. */
const BAR_CLEARANCE = 12;
/** The difference between the navigation's room brought back up (its handle included) and sunk. */
export const MOBILE_NAV_SINK_TRAVEL =
  MOBILE_NAV_EXPANDED_HEIGHT + BAR_BELOW + BAR_CLEARANCE + MOBILE_NAV_HANDLE_HEIGHT - MOBILE_NAV_PEEK_HEIGHT;
/** The room of the navigation up over a page of its own, without the bottom inset, at the font size shown. */
const mobileNavUpRoom = () => mobileNavExpandedHeight() + BAR_BELOW + BAR_CLEARANCE;

/** The capsule's inset from the window's sides (a phone's chat gutter, components/chat/ChatHistoryList.tsx
 * `chatGutter`: the navigation spread out and the composer are one width, edge on edge), its padding
 * round the slots, and its hairline. */
export const BAR_SIDE = 16;
export const BAR_INSET = 4;
const BAR_BORDER = 0.5;
/** The capsule's outer shadow (none on Android, where it would not follow the corners). */
export const barShadow = () => `0 6px 20px ${shadowColor(0.1)}, 0 1px 3px ${shadowColor(0.06)}`;
/**
 * The navigation panel's shadow at `progress` (0 up, 1 sunk): the capsule's own while it floats over
 * the page, and lighter and closer as it sinks to the strip at the window's foot, which lies almost
 * on the page.
 */
export function navPanelShadow(progress: number) {
  const p = Math.max(0, Math.min(1, progress));
  const round = (value: number) => Math.round(value * 1000) / 1000;
  return `0 ${round(6 - 4 * p)}px ${round(20 - 12 * p)}px ${shadowColor(round(0.1 - 0.065 * p))}, 0 1px 3px ${shadowColor(round(0.06 - 0.035 * p))}`;
}
/** A slot's width where the window has room for it (the compact capsule). */
export const NAV_SLOT_MAX = 60;
/** A slot's width, expanded, before the capsule knows how many slots it has. */
export const NAV_SLOT_EXPANDED_MAX = 76;
/** The widest the capsule spreads: the chat column (832pt) less a phone's chat gutters, the composer's width there. */
export const NAV_EXPANDED_MAX_WIDTH = 832 - 2 * BAR_SIDE;

/**
 * The capsule's slots in a strip `width` wide: `count` slots side by side, none reaching under its
 * neighbour. Compact, each is as wide as the room allows up to NAV_SLOT_MAX, on whole points, so
 * the row never outgrows the capsule; `expanded`, they share the composer's width. Slot `i` starts at `slot * i`; the
 * active pill is one slot, placed the same way.
 */
export function mobileNavSlots(width: number, count: number, expanded = false) {
  const edge = 2 * (BAR_INSET + BAR_BORDER);
  const room = width - 2 * BAR_SIDE - edge;
  if (expanded) {
    // Spread out, the capsule is as wide as the composer over it (the chat column's width less
    // its gutters), edge on edge: its slots share all of that room, in tenths of a point.
    const share = Math.max(0, Math.min(room, NAV_EXPANDED_MAX_WIDTH - edge));
    const slot = count > 0 ? Math.floor((share / count) * 10) / 10 : NAV_SLOT_EXPANDED_MAX;
    return { slot, rowWidth: slot * Math.max(0, count), left: (index: number) => slot * index };
  }
  const slot = count > 0 ? Math.max(0, Math.min(NAV_SLOT_MAX, Math.floor(room / count))) : NAV_SLOT_MAX;
  return { slot, rowWidth: slot * Math.max(0, count), left: (index: number) => slot * index };
}

/* ---------- the navigation's panel, up to sunk ---------- */

/** The corners of the sunk navigation's panel. */
const SUNK_RADIUS = 20;
/** How far past the window's foot the sunk navigation's slots are. */
const SINK_MARGIN = 8;
/** The part of the way the sinking takes, and where on the way the growing starts: they overlap in between. */
const SINK_END = 0.85;
const GROW_START = 0.2;
/** The end of the way over which the panel's handle and note have their room. */
const REVEAL_START = 0.65;
const NAV_EDGE = 2 * (BAR_INSET + BAR_BORDER);

const part = (from: number, to: number, share: number) => from + (to - from) * share;
const clamp01 = (value: number) => Math.max(0, Math.min(1, value));
const smooth = (x: number) => x * x * (3 - 2 * x);

/** The navigation's panel somewhere between up (0) and sunk (1), in a strip at the window's foot. */
export interface NavPanelFrame {
  left: number;
  /** How far its lower edge is above the window's foot (below it, when negative). */
  bottom: number;
  width: number;
  height: number;
  radius: number;
  /** The room it has grown at its top, over its slots: the handle's and the note's. */
  top: number;
}

/** How far the navigation's slots go down to be out of the window. */
export const navSinkWay = (rowHeight: number, below: number) => below + BAR_BELOW + rowHeight + NAV_EDGE + SINK_MARGIN;

/**
 * The outline of the navigation's one panel at `progress` (0: the capsule round its slots; 1: sunk,
 * its slots out of the window and its grown top at the window's foot), for a strip `width` wide,
 * slots `rowWidth` by `rowHeight` (whichever of the capsule's two sizes) and `below` of bottom inset
 * under it. Every number of it changes continuously with `progress`: the panel goes down with its
 * slots, and grows upward from them, wider and with the sunk panel's corners, while it still goes.
 */
export function navPanelFrame(progress: number, at: { width: number; rowWidth: number; rowHeight: number; below: number }): NavPanelFrame {
  const p = clamp01(progress);
  const sink = clamp01(p / SINK_END);
  const grow = smooth(clamp01((p - GROW_START) / (1 - GROW_START)));
  const way = navSinkWay(at.rowHeight, at.below);
  const capsule = at.rowHeight + NAV_EDGE;
  const bottom = at.below + BAR_BELOW - sink * way;
  // Sunk, the panel's top stands mobileNavPeekHeight() over the inset.
  const top = grow * (mobileNavPeekHeight() + SINK_MARGIN + at.below);
  const full = Math.max(0, at.width - 2 * BAR_SIDE);
  const width = part(Math.min(full, at.rowWidth + NAV_EDGE), full, grow);
  return { left: (at.width - width) / 2, bottom, width, height: capsule + top, radius: part(capsule / 2, SUNK_RADIUS, grow), top };
}

/** Whether the navigation's slots are out of the window at `progress`. */
export const navSlotsOut = (progress: number) => progress >= SINK_END;

/** The most the panel's handle and note may show at `progress`: they are gone well before the navigation is up. */
export const navRevealRoom = (progress: number) => clamp01((progress - REVEAL_START) / (1 - REVEAL_START));

/** How much of the handle over the navigation (brought back up over Solo) shows at `progress`. */
export const navHandleInk = (progress: number) => clamp01(1 - progress / (1 - REVEAL_START));

/**
 * The room the page's foot leaves the navigation at `progress`, without the bottom inset: from the
 * capsule's (with `handle`, 0 to 1, of the room of the handle over it) to the sunk panel's.
 */
export const navRoomAt = (progress: number, handle: number) =>
  part(mobileNavUpRoom() + handle * MOBILE_NAV_HANDLE_HEIGHT, mobileNavPeekHeight(), clamp01(progress));

/** The share of the page's height More's and the agents' popup may take. */
export const SHEET_MAX_SHARE = 0.62;

/**
 * Where More's and the agents' popup goes (MobileBottomNav) in a page `width` by `height` whose
 * bar takes `barRoom` (mobileBarRoom()): the shared phone paper (lib/mobilePopup.ts), a small gap
 * in from the page's sides and above the bar (the bar's room ends with that gap; without a bar,
 * above the bottom inset), 62% of the page at most. `area` is the system's insets the page lies
 * under (none of those Android's frame takes), `keyboard` the keyboard's height over its foot.
 */
export function mobileSheetFrame(width: number, height: number, barRoom: number, area: Partial<Edges> = {}, keyboard = 0): MobilePopupFrame {
  return mobilePopupFrame({ width, height, area, keyboard, below: barRoom, share: SHEET_MAX_SHARE });
}

/** The bottom inset under the bar, unless the open workbench below the page takes it. */
export const barBelow = () => (systemInsets() ? systemInsets()!.bottomNav : phoneWorkbenchOpen() ? 0 : safeArea().bottom);

/**
 * The room the floating bar takes at the foot of the window, clearance included (0 while it is not
 * shown): for the expanded capsule, the taller, whether it is expanded or compact now.
 */
export function mobileBarRoom() {
  if (!mobileBottomNavVisible()) return 0;
  const below = barBelow();
  // Sunk, only the top of its panel is left at the foot of the window (MobileBottomNav).
  if (mobileNavSunk()) return mobileNavPeekHeight() + below;
  // Brought back up over a page that sinks it, it has its handle above it.
  return mobileNavUpRoom() + below + (mobileNavState() === "raised" ? MOBILE_NAV_HANDLE_HEIGHT : 0);
}

/**
 * The room a foot that goes with the navigation leaves it (the chat's: its composer and the end of
 * its history). `mobileBarRoom` changes at once as the navigation is told to sink or to come back;
 * this is where the navigation is on its way there, so nothing on that foot jumps. The same at rest.
 */
export function mobileFootRoom() {
  const room = navRoomNow();
  return room && mobileBottomNavVisible() ? room() + barBelow() : mobileBarRoom();
}

/**
 * The end of a page's main list on a phone: as tall as the floating bar's room, so the last row
 * scrolls clear of it. Put it last in the list's content (a `List`'s `footer`), or last in a column
 * whose foot holds a fixed control (the chat's composer); nothing shows while the bar is not there.
 */
export function MobileBarSpacer(props: { testID?: string; /** The room, where it is not the bar's now (a page or a pane going out keeps its own). */ room?: number } = {}) {
  const room = () => props?.room ?? mobileBarRoom();
  return (
    <If when={room() > 0}>
      <View accessibilityElementsHidden testID={props?.testID} style={{ height: room() }} />
    </If>
  );
}

/**
 * The bottom navigation's capsule (MobileBottomNav), for any bar of controls that floats over a page
 * the same way (a TODO topic's toolbar, TodoJobBar): a pill with the navigation's hairline, inset and
 * shadow, glass where the window draws it (lib/glass.ts), else the card's own opaque fill. Its test
 * id gains `.glass` while it is glass.
 */
export function GlassCapsule(props: {
  testID: string;
  role?: "toolbar" | "group";
  accessibilityLabel?: string;
  class?: string;
  style?: Record<string, unknown>;
  /** Its frame in its parent as it lays out (layout checks in tests). */
  onLayout?: (event: { bounds: { origin: { x: number; y: number }; size: { width: number; height: number } } }) => void;
  children?: JSX.Element;
}) {
  return (
    <View
      role={props.role}
      onLayout={props.onLayout}
      accessibilityLabel={props.accessibilityLabel}
      class={`max-w-full rounded-full border-[0.5px] border-line ${glassClass("nav")} ${props.class ?? ""}`}
      testID={glassEnabled() ? `${props.testID}.glass` : props.testID}
      style={{
        padding: BAR_INSET,
        ...glassStyle(),
        boxShadow: platform.os === "android" ? undefined : barShadow(),
        ...props.style,
      }}
    >
      {props.children}
    </View>
  );
}
