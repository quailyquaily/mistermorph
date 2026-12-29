// The app frame's state, as the Vue console's useAppShell had it: which endpoint is selected,
// the navigation, and the shared data every workspace page preloads.
import { batch, cleanup, computed, effect, keyboardFrame, LayoutAnimation, platform, reduceMotion, safeArea, signal, untracked } from "nsh";
import defaultEndpointProfileImage from "../assets/images/app_logo_current.svg";
import { lastTopicID } from "./core/chat-topic-memory.js";
import { isSoloTopicID } from "./core/solo.js";
import { endpointDisplayItem, visibleEndpoints } from "./core/endpoints.js";
import { endpointPagePath, endpointRefFromRouteParam, endpointRoutePath, endpointSwitchPath } from "./core/endpoint-routes.js";
import { authValid, endpointApiFetch, endpointState, ensureEndpointsLoaded, runtimeEndpointByRef, translate } from "./core/context.js";
import { NAV_ITEMS_META, navigate, pageInstanceKey, route, currentPath, type Route } from "./router";
import { presentedPage } from "./pagePresented";
import { NAV_TAB_PATHS } from "./navOrder";
import { chatModeState } from "./stores/chatModeStore.js";
import { useContactsStore } from "./stores/contactsStore.js";
import { usePersonaStore } from "./stores/personaStore.js";
import { isMobile, MOBILE_BREAKPOINT } from "./layout";
import { localStore } from "./platform";
import { frameInsets, rightSheetInsets, rightSheetPadding } from "./systemInsets";
import { openParentPage, setRootBack, SystemBackScope } from "./systemBack";

export { currentPath };

// The layout's breakpoint and signal (lib/layout.ts), handed on to the frame and the pages.
export { isMobile, MOBILE_BREAKPOINT };

const SIDEBAR_COLLAPSED_STORAGE_KEY = "mistermorph.sidebarCollapsed";
/** The sidebar's two widths: unfolded, and folded to its icons. */
export const SIDEBAR_WIDTH = 200;
export const SIDEBAR_COLLAPSED_WIDTH = 52;
const SIDEBAR_MIDPOINT = (SIDEBAR_WIDTH + SIDEBAR_COLLAPSED_WIDTH) / 2;

// The sidebar folds to its icons by dragging its right edge (or with the keyboard on the edge);
// the choice is remembered. While dragged it follows the pointer, and on release it settles on
// the nearer width.
const collapsed = signal(false);
const dragWidth = signal<number | null>(null);
export const sidebarCollapsed = () => collapsed();
/** The width the sidebar follows while its edge is dragged, else null. */
export const sidebarDragWidth = () => dragWidth();
/** Whether the sidebar draws folded now: while dragged, by the nearer width. */
export const sidebarShowsCollapsed = computed(() => {
  const width = dragWidth();
  return width === null ? collapsed() : width < SIDEBAR_MIDPOINT;
});
/** The sidebar's width now. */
export const sidebarWidth = computed(() => {
  const width = dragWidth();
  if (width !== null) return width;
  return collapsed() ? SIDEBAR_COLLAPSED_WIDTH : SIDEBAR_WIDTH;
});
export function setSidebarCollapsed(next: boolean) {
  // The column eases to its new width (200 ms, as the Vue grid's transition), unless it follows a
  // drag, which is already where the pointer put it.
  if (untracked(() => dragWidth()) === null && untracked(() => collapsed()) !== Boolean(next) && !reduceMotion()) {
    LayoutAnimation.configureNext({ duration: 200, update: { type: "easeInEaseOut" } });
  }
  collapsed.set(Boolean(next));
  localStore.setItem(SIDEBAR_COLLAPSED_STORAGE_KEY, next ? "1" : "0");
}
export function loadSidebarCollapsed() {
  collapsed.set(localStore.getItem(SIDEBAR_COLLAPSED_STORAGE_KEY) === "1");
}

// The sidebar's Plugins group (components/frame/Sidebar.tsx) folds to its header, the plugins'
// rows gone until it is opened again; the choice is remembered, as the sidebar's own fold is.
const SIDEBAR_PLUGINS_COLLAPSED_STORAGE_KEY = "mistermorph.sidebarPluginsCollapsed";
const pluginsCollapsed = signal(false);
/** Whether the sidebar's Plugins group shows its header alone. */
export const sidebarPluginsCollapsed = () => pluginsCollapsed();
export function setSidebarPluginsCollapsed(next: boolean) {
  // The rows under the group ease to their new place (as the sidebar's fold: 200 ms).
  if (untracked(() => pluginsCollapsed()) !== Boolean(next) && !reduceMotion()) {
    LayoutAnimation.configureNext({ duration: 200, update: { type: "easeInEaseOut" } });
  }
  pluginsCollapsed.set(Boolean(next));
  localStore.setItem(SIDEBAR_PLUGINS_COLLAPSED_STORAGE_KEY, next ? "1" : "0");
}
export function loadSidebarPluginsCollapsed() {
  pluginsCollapsed.set(localStore.getItem(SIDEBAR_PLUGINS_COLLAPSED_STORAGE_KEY) === "1");
}

let dragStartWidth = SIDEBAR_WIDTH;
/** The edge drag began. */
export function startSidebarDrag() {
  dragStartWidth = untracked(() => (collapsed() ? SIDEBAR_COLLAPSED_WIDTH : SIDEBAR_WIDTH));
}
/** The edge moved by `dx` points since the drag began. */
export function moveSidebarDrag(dx: number) {
  dragWidth.set(Math.min(SIDEBAR_WIDTH, Math.max(SIDEBAR_COLLAPSED_WIDTH, dragStartWidth + dx)));
}
/** The edge was released: the sidebar settles on the nearer width. */
export function endSidebarDrag() {
  const width = untracked(() => dragWidth());
  batch(() => {
    if (width !== null) setSidebarCollapsed(width < SIDEBAR_MIDPOINT);
    dragWidth.set(null);
  });
}

/** Whether the phone's More menu is open; it closes on any navigation. */
const mobileMore = signal(false);
export const mobileMoreOpen = () => mobileMore();
export function setMobileMoreOpen(open: boolean) {
  // One sheet at a time: More takes the Plugins sheet's place.
  if (open) mobilePlugins.set(false);
  mobileMore.set(Boolean(open));
}
export function closeMobileMore() {
  mobileMore.set(false);
}

/** Whether the phone's Plugins menu is open; as More, it closes on any navigation. */
const mobilePlugins = signal(false);
export const mobilePluginsOpen = () => mobilePlugins();
export function setMobilePluginsOpen(open: boolean) {
  if (open) mobileMore.set(false);
  mobilePlugins.set(Boolean(open));
}
export function closeMobilePlugins() {
  mobilePlugins.set(false);
}

export const inShellless = () => route()?.meta.shellless === true;

export const inOverview = () => route()?.path === "/overview";
export const inSetup = () => {
  const path = route()?.path || "";
  const page = endpointPagePath(path) || path;
  return page === "/setup" || page.startsWith("/setup/");
};
export const inStandalone = () => inOverview() || inSetup();

/**
 * Whether `route` is one of the navigation's own pages (lib/navOrder.ts), the pages the phone's
 * bottom navigation belongs to: `/e/<ref>/contacts` is, an open topic or a page
 * reached from Settings (logs) are not, and neither is an address that matches no page. A route's
 * `mobileBottomNav` meta overrides the address: `true` for an address below a navigation page that
 * still shows that page (Settings' section address, whose sections list shows after Back), `false`
 * for one that never does. Where the page's own list gives way to one of its items, the page says
 * so as well (`markMobileDetail`).
 */
export function isMobileNavRoot(route: Pick<Route, "path" | "meta" | "page"> | null | undefined) {
  if (!route || route.page === "notFound") return false;
  if (route.meta.mobileBottomNav !== undefined) return route.meta.mobileBottomNav;
  const page = normalizeNavPath(endpointPagePath(route.path) || route.path);
  return NAV_TAB_PATHS.includes(page);
}

// The pages' own detail levels on phones: a navigation page whose list gave way to one of its
// items (an open contact, a subject, a task, a skill, a log, a settings section, a new topic over
// the topic list) is no longer the navigation's page, whatever its address says.
const mobileDetails = signal<(() => boolean)[]>([]);

/**
 * While the calling component lives, `when` says whether its page shows one of its items in place
 * of its list on a phone (the level its bar's back arrow leaves), which hides the bottom
 * navigation. Call it in a page's body; it is removed with the page, and a page on its way out
 * (SystemBackScope) no longer counts, so it never hides the navigation of the page coming in.
 */
export function markMobileDetail(when: () => boolean) {
  const shown = SystemBackScope();
  const entry = shown ? () => shown() && when() : when;
  mobileDetails.update((list) => [...list, entry]);
  cleanup(() => mobileDetails.update((list) => list.filter((item) => item !== entry)));
}

/** Whether a page shown now has one of its items open in place of its list (`markMobileDetail`). */
export const mobileDetailOpen = computed(() => mobileDetails().some((when) => when()));

// A detail the bottom navigation does not leave but sinks under: the navigation's own panel goes
// down until its slots are out of the window, and grows a top that stays at the foot of the page
// (components/frame/MobileBottomNav.tsx) with a handle; a press on it brings the navigation back,
// and the handle over the navigation sends it down again. Solo's conversation is one
// (pages/chat/ChatPage.tsx): a place to stay in, whose composer should have the room, with the other
// pages still a press away.
const mobileNavPeeks = signal<{ when: () => boolean; still: () => boolean }[]>([]);
/**
 * While the calling component lives, `when` says its open detail keeps the bottom navigation,
 * sunk; `still`, whether the page shows it in place (not its list, nor sliding in over that).
 */
export function markMobileNavPeek(when: () => boolean, still: () => boolean = () => true) {
  const shown = SystemBackScope();
  const entry = { when: shown ? () => shown() && when() : when, still: shown ? () => !shown() || still() : still };
  mobileNavPeeks.update((list) => [...list, entry]);
  cleanup(() => mobileNavPeeks.update((list) => list.filter((item) => item !== entry)));
}
// Solo's conversation is known by its address, so the navigation knows in the same tick as the
// page changes that it sinks and does not leave: were it told a moment later by the page, it would
// be taken away and put back, and its way down would never show. Only of a chat page that is open:
// an address asked for from another page is not where the app is until its guard lets it through.
const chatPage = (path: string) => /^\/chat(\/|$)/.test(endpointPagePath(path) || path);
const soloAddress = computed(() => {
  // Within the chat page `currentPath` (the address being opened while its guard still runs) is
  // what the page already shows; on the way to another page Solo stays until that page has come.
  const committed = route()?.path || "";
  if (committed && !chatPage(committed)) return false;
  const path = committed && !chatPage(currentPath()) ? committed : currentPath();
  const parts = String(path || "").split("/").filter(Boolean);
  const at = parts.lastIndexOf("chat");
  return at >= 0 && at === parts.length - 2 && isSoloTopicID(decodeURIComponent(parts[at + 1]));
});
/** Whether the page shown keeps the bottom navigation sunk under one of its items (Solo's conversation, `markMobileNavPeek`). */
export const mobileNavPeek = computed(
  () => isMobile() && !inStandalone() && !inShellless() && (soloAddress() || mobileNavPeeks().some((entry) => entry.when())),
);
// Whether the reader brought the sunk navigation back up. It goes down again by its handle, when
// the keyboard comes (typing is when the room matters), and each time the page sinks it anew.
const mobileNavRaised = signal(false);
/** Brings the sunk navigation up (`true`) or sends it back down. */
export function raiseMobileNav(up: boolean) {
  mobileNavRaised.set(up);
}
effect(() => {
  if (!mobileNavPeek() || keyboardFrame().height > 0) untracked(() => mobileNavRaised.set(false));
});

/**
 * Whether the page the route names is in place: the page host has ended its slide (and a conversation
 * over the topic list its own). Visual completion only: the page may still be loading its data. False
 * in the very change of the route that starts a switch (lib/pagePresented.ts).
 */
const presentationStill = computed(() => {
  const now = route();
  const key = presentedPage();
  if (key !== undefined && now && key !== pageInstanceKey(now)) return false;
  return mobileNavPeeks().every((entry) => entry.still());
});

/**
 * Whether the phone's bottom navigation shows: on a phone, on a navigation page's own list, or
 * sunk under an item the page keeps it for (`markMobileNavPeek`). Its
 * room at the foot of the pages (components/frame/mobileBar.tsx) and Android's bottom inset
 * (`systemInsets`) follow the same answer.
 */
export const mobileBottomNavVisible = computed(
  // An open topic has an address of its own, which is not a navigation page's: the page that sinks
  // the navigation under it says so itself.
  () => isMobile() && !inStandalone() && !inShellless() && ((isMobileNavRoot(route()) && !mobileDetailOpen()) || mobileNavPeek()),
);

/**
 * Where the bottom navigation stands:
 * - `none`: it does not show;
 * - `up`: over a page of its own;
 * - `entering`: Solo's conversation is the page now, reached with the navigation up, and still
 *   on its way in: the navigation stays as it was until it has come;
 * - `sunk`: under Solo's conversation, only its panel's top shows (also at once where the
 *   navigation did not show before: a page opened there has no switch to wait for);
 * - `raised`: brought back up by the reader over the same conversation.
 * Derived, so a page switch that is cancelled or replaced leaves nothing behind to sink it later.
 */
export type MobileNavState = "none" | "up" | "entering" | "sunk" | "raised";
export const mobileNavState = computed<MobileNavState>((before) => {
  if (!mobileBottomNavVisible()) return "none";
  if (!mobileNavPeek()) return "up";
  if (mobileNavRaised()) return "raised";
  return (before === "up" || before === "entering") && !presentationStill() ? "entering" : "sunk";
});
/** Whether the bottom navigation is sunk: only its panel's top shows. */
export const mobileNavSunk = computed(() => mobileNavState() === "sunk");

// Followed always: where it stood before is part of where it stands.
effect(() => void mobileNavState());

// Back's last resort in the phone apps (lib/systemBack.ts, FT204): from a navigation page's own
// list that is not the chat page's (Contacts, TODO, Memories, Skills, Stats, Audit, Settings'
// sections), Back opens the chat page of the same agent instead of leaving the app. That is the
// topic list, or Solo's conversation in Solo mode: the chat page's own address, which the page
// resolves by the mode in use and whether the agent has Solo (never a remembered topic, which
// `goTo` would reopen). On the chat page it does not apply, also while that page is still being
// opened, so Back leaves the app from there as before. The page decides, not the history: an
// open item of a page, Settings' section over its sections and Logs have their
// own Back, which goes first. Not in a browser or on a desktop, whatever the window's width.
const rootBackTarget = computed(() => {
  if (platform.os !== "android" && platform.os !== "ios") return "";
  const at = route();
  if (!at || at.meta.endpointScoped !== true || inStandalone() || inShellless()) return "";
  if (!isMobileNavRoot(at) || mobileDetailOpen()) return "";
  const page = normalizeNavPath(endpointPagePath(at.path) || at.path);
  const opening = normalizeNavPath(endpointPagePath(currentPath()) || currentPath());
  if (page === "/chat" || opening === "/chat" || opening.startsWith("/chat/")) return "";
  const ref = endpointRefFromRouteParam(at.params.endpoint_ref);
  return ref ? String(endpointRoutePath(ref, "/chat") || "") : "";
});
setRootBack({
  when: () => rootBackTarget() !== "",
  run: () => {
    const to = untracked(rootBackTarget);
    if (to) void openParentPage(to);
  },
});

/** Whether a page has put something in the frame's workbench (components/frame/Workbench.tsx). */
const workbenchFilled = signal(false);
/** The workbench says when it opens and shuts, in the same tick as its own change. */
export function noteWorkbenchOpen(open: boolean) {
  workbenchFilled.set(open);
}
/**
 * Whether the phone's workbench is open: its sheet then runs to the bottom edge of the frame and
 * takes the bottom inset itself, so the page column's foot and the navigation strip (over the foot
 * of the page, above the sheet) take none (lib/systemInsets.ts).
 */
export const phoneWorkbenchOpen = computed(() => workbenchFilled() && isMobile() && !inStandalone() && !inShellless());

/** Android draws the app under its status and navigation bars (lib/systemInsets.ts). */
export const EDGE_TO_EDGE = platform.os === "android";
/**
 * The frame's, the navigation strip's and (on phones) the page column's foot room for the system
 * bars on Android; null elsewhere.
 */
export const systemInsets = computed(() =>
  EDGE_TO_EDGE
    ? frameInsets(safeArea(), keyboardFrame().height, mobileBottomNavVisible(), isMobile() ? { workbench: phoneWorkbenchOpen() } : undefined)
    : null,
);
/**
 * A right-docked sheet's room for the system bars and cutouts (lib/systemInsets.ts): the sheet is
 * a layer over the whole surface on Android and on iOS, outside the frame, so it takes them
 * itself. On Android its window already ends above the keyboard; on iOS nsh lifts the panel. null
 * elsewhere (the desktops, the web: unchanged).
 */
export const rightSheetSystemInsets = computed(() =>
  EDGE_TO_EDGE ? rightSheetInsets(safeArea(), keyboardFrame().height) : platform.os === "ios" ? rightSheetInsets(safeArea()) : null,
);
/**
 * The padding style of a right-docked sheet's popup (WorkspaceSheet, a SidePane sheet, the skill
 * store's panel): the system's insets, once, plus the popup's `own` padding. The one owner of
 * a drawer's insets: nothing inside the drawer adds them again.
 */
export function rightSheetPopupStyle(own?: { top?: number; right?: number; bottom?: number }) {
  return rightSheetPadding(rightSheetSystemInsets(), own);
}

function normalizeNavPath(path: string) {
  const normalized = String(path || "").trim().replace(/\/+$/, "");
  return normalized || "/";
}

/** Whether `path` is the nav item's page or a page below it. */
export function isNavPathActive(item: { id?: string } | null | undefined, path: string) {
  if (!item || typeof item.id !== "string" || !item.id) return false;
  // Solo's overviews are pages of the chat page's.
  const current = normalizeNavPath(path).replace(/^((?:\/e\/[^/]+)?)\/solo(?=\/|$)/, "$1/chat");
  const target = normalizeNavPath(item.id);
  return current === target || current.startsWith(`${target}/`);
}

export interface NavItem {
  id: string;
  pagePath: string;
  title: string;
  icon: string;
  separator?: boolean;
  plugin?: string;
  logoHash?: string;
}

interface NavPluginEntry {
  name: string;
  title: string;
  logoHash?: string;
}

const pluginNav = signal<{ endpointRef: string; loaded: boolean; items: NavPluginEntry[] }>({
  endpointRef: "",
  loaded: false,
  items: [],
});
let pluginNavLoadingRef = "";
let pluginNavSeq = 0;

function extractNavPlugins(payload: any): NavPluginEntry[] {
  const items: NavPluginEntry[] = [];
  if (payload?.active === false || !Array.isArray(payload?.items)) return items;
  for (const item of payload.items) {
    const name = String(item?.name || "").trim();
    const surface = String(item?.canvas?.surface || "").trim();
    if (!name || item?.enabled !== true || !item?.canvas || (surface !== "nav" && surface !== "both")) continue;
    const title = String(item.canvas.title || item.title || "").trim() || name;
    const logoHash = String(item.logo_hash || "").trim() || undefined;
    items.push({ name, title, logoHash });
  }
  // By name, as the runtime lists them (internal/plugins/store.go): the order the navigation shows
  // them in, and the one their pages move in (lib/navMotion.ts).
  items.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  return items;
}

/** Updates the navigation's workbench plugin entries from an already-fetched `/settings/plugins` payload. */
export function applyPluginNavFromList(endpointRef: string, payload: any) {
  const ref = String(endpointRef || "").trim();
  if (!ref) return;
  pluginNavSeq += 1;
  if (pluginNavLoadingRef === ref) pluginNavLoadingRef = "";
  pluginNav.set({ endpointRef: ref, loaded: true, items: extractNavPlugins(payload) });
}

/** Reloads the navigation's workbench plugin entries (`surface: "nav" | "both"`) for `endpointRef`. */
export async function refreshPluginNav(endpointRef = String(endpointState.selectedRef || "").trim()) {
  const ref = String(endpointRef || "").trim();
  if (!ref) {
    pluginNav.set({ endpointRef: "", loaded: false, items: [] });
    return;
  }
  const seq = ++pluginNavSeq;
  pluginNavLoadingRef = ref;
  const payload = await endpointApiFetch(ref, "/settings/plugins").catch(() => null);
  if (seq !== pluginNavSeq) return;
  if (pluginNavLoadingRef === ref) pluginNavLoadingRef = "";
  pluginNav.set({ endpointRef: ref, loaded: true, items: extractNavPlugins(payload) });
}

/**
 * The navigation's own pages, in order, with the separator between its two groups: the workspace's
 * pages before it, Usage and Settings after it. Plugins are not among them (`pluginNavItems`).
 */
export const navItems = computed<NavItem[]>(() => {
  const selectedRef = String(endpointState.selectedRef || "").trim();
  return NAV_ITEMS_META.map((item) =>
    "separator" in item
      ? { id: item.id, pagePath: "", title: "", icon: "", separator: true }
      : {
          id: endpointRoutePath(selectedRef, item.id),
          pagePath: item.id,
          // The chat page is Solo's in Solo mode (lib/stores/chatModeStore.js): one item, named
          // by the mode in use.
          title: translate(item.id === "/chat" && chatModeState.mode === "solo" ? "chat_topic_solo" : item.titleKey),
          icon: item.id === "/chat" && chatModeState.mode === "solo" ? "PhUserCircle" : item.icon,
        },
  );
});

/**
 * The selected agent's workbench plugins (enabled, `surface: "nav" | "both"`), by name as the
 * runtime lists them: the sidebar's Plugins group and the phone's Plugins slot and sheet.
 */
export const pluginNavItems = computed<NavItem[]>(() => {
  const selectedRef = String(endpointState.selectedRef || "").trim();
  const dynamic = pluginNav();
  if (!selectedRef || dynamic.endpointRef !== selectedRef) return [];
  return dynamic.items.map((entry) => {
    const pagePath = `/plugins/${encodeURIComponent(entry.name)}`;
    return {
      id: endpointRoutePath(selectedRef, pagePath),
      pagePath,
      title: entry.title,
      icon: "PhPuzzlePiece",
      plugin: entry.name,
      logoHash: entry.logoHash,
    };
  });
});

/** The sidebar's two groups of `items` (`navItems`): the rows before its separator, and those after it. */
export function splitNavItems(items: NavItem[]): { primary: NavItem[]; system: NavItem[] } {
  const at = items.findIndex((item) => item.separator);
  if (at < 0) return { primary: items, system: [] };
  return { primary: items.slice(0, at), system: items.slice(at + 1).filter((item) => !item.separator) };
}

export interface EndpointItem {
  id: string;
  title: string;
  value: string;
  /** The profile image: a URL, or the app's logo. */
  image: string | typeof defaultEndpointProfileImage;
  connected: boolean;
}

export const endpointItems = computed<EndpointItem[]>(() =>
  visibleEndpoints(endpointState.items).map((item: { agent_name?: string; profile_image_url?: string; connected?: boolean }) => {
    const display = endpointDisplayItem(item, translate);
    return {
      id: display.value,
      title: String(item?.agent_name || "").trim() || display.title,
      value: display.value,
      image: String(item?.profile_image_url || "").trim() || defaultEndpointProfileImage,
      connected: item?.connected === true,
    };
  }),
);

export const selectedEndpointItem = computed(
  () => endpointItems().find((item) => item.value === endpointState.selectedRef) || null,
);

function chatPagePath(topicID = "") {
  const id = String(topicID || "").trim();
  return id ? `/chat/${encodeURIComponent(id)}` : "/chat";
}

/** The endpoint chat submits to: its mapped submit endpoint, or itself when it can submit. */
export function chatSubmitEndpointRef(endpointRef: string) {
  const selected = runtimeEndpointByRef(endpointRef);
  if (!selected) {
    return "";
  }
  const mapped = String(selected.submit_endpoint_ref || "").trim();
  if (mapped) {
    return mapped;
  }
  return selected.can_submit ? String(selected.endpoint_ref || "").trim() : "";
}

function navTargetPath(item: NavItem, restoreChatTopic = true) {
  if (!item?.id) return "";
  if (restoreChatTopic && item.pagePath === "/chat") {
    return endpointRoutePath(
      endpointState.selectedRef,
      chatPagePath(lastTopicID(chatSubmitEndpointRef(endpointState.selectedRef))),
    );
  }
  return item.id;
}

/** Opens a nav item; chat reopens its last topic. */
export function goTo(item: NavItem, restoreChatTopic = true) {
  const next = navTargetPath(item, restoreChatTopic);
  if (!next) return;
  closeMobileMore();
  closeMobilePlugins();
  if (untracked(() => route()?.path) !== next) {
    // The navigation's pages move in its order (lib/navMotion.ts).
    void navigate(next, { tab: true });
  }
}

/**
 * Switches to another endpoint, staying on the same page where it can. Chat reopens that agent's
 * last topic on wide windows; on a phone it opens the topic list.
 */
export function switchEndpoint(value: string) {
  closeMobileMore();
  closeMobilePlugins();
  const targetRef = String(value || "").trim();
  const canSelect = visibleEndpoints(endpointState.items, { connectedOnly: true }).some(
    (endpoint: { endpoint_ref: string }) => endpoint.endpoint_ref === targetRef,
  );
  if (!canSelect) return;
  const path = untracked(() => route()?.path) || "";
  const topicID = untracked(isMobile) ? "" : lastTopicID(chatSubmitEndpointRef(targetRef));
  const next = endpointSwitchPath(targetRef, path, topicID);
  if (next && next !== path) void navigate(next);
}

/** Opens the overview of every agent. */
export function goOverview() {
  closeMobileMore();
  closeMobilePlugins();
  if (untracked(() => route()?.path) !== "/overview") void navigate("/overview");
}

function preloadSharedResources() {
  if (!authValid.value) {
    if (pluginNav().loaded || pluginNav().items.length > 0) {
      pluginNavSeq += 1;
      pluginNavLoadingRef = "";
      pluginNav.set({ endpointRef: "", loaded: false, items: [] });
    }
    return;
  }
  if (inShellless() || inSetup()) return;
  const endpointRef = String(endpointState.selectedRef || "").trim();
  if (!endpointRef) return;
  const contacts = useContactsStore();
  const persona = usePersonaStore();
  if (!(contacts.loaded && contacts.endpointRef === endpointRef)) {
    void contacts.load({ endpointRef, perfSource: "shared-preload" }).catch(() => {});
  }
  if (!(persona.endpointRef === endpointRef && persona.identityLoaded && persona.profileImageLoaded)) {
    void persona.loadSummary({ endpointRef, perfSource: "shared-preload" }).catch(() => {});
  }
  const currentPluginNav = pluginNav();
  if (!(currentPluginNav.loaded && currentPluginNav.endpointRef === endpointRef) && pluginNavLoadingRef !== endpointRef) {
    void refreshPluginNav(endpointRef);
  }
}

async function refreshEndpointsAndPreload() {
  if (!inShellless() && authValid.value) {
    if (endpointState.items.length > 0) {
      endpointState.ensureEndpointSelection();
    } else {
      try {
        await ensureEndpointsLoaded();
      } catch {
        endpointState.items = [];
      }
    }
  }
  preloadSharedResources();
}

/** Keeps the shared data fresh as the route and the endpoint change. Call once in the shell. */
export function startShell() {
  loadSidebarCollapsed();
  loadSidebarPluginsCollapsed();
  effect(() => {
    void route()?.fullPath;
    untracked(() => {
      closeMobileMore();
      closeMobilePlugins();
      void refreshEndpointsAndPreload();
    });
  });
  // The More menu belongs to the phone layout.
  effect(() => {
    if (!isMobile()) untracked(closeMobileMore);
  });
  // So does the Plugins menu, which has nothing to list without a plugin.
  effect(() => {
    if (!isMobile() || pluginNavItems().length === 0) untracked(closeMobilePlugins);
  });
  effect(() => {
    void endpointState.selectedRef;
    untracked(preloadSharedResources);
  });
}
