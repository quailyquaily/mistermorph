// One current location, as vue-router had it, with the same paths and the same guard: a session,
// a setup that is complete, and an endpoint that can be selected, before any workspace page.
// On the web it mirrors the address bar (lib/platform.ts); the desktop app keeps it in memory.
import { batch, computed, context, effect, platform, signal, untracked } from "nsh";
import { AUTH_STORAGE_KEY, authState, authValid, endpointState } from "./stores/index.js";
import {
  apiFetch,
  ensureConsoleSession,
  ensureEndpointsLoaded,
  markSessionBaseline,
  noteUserActivity,
  onAuthExpired,
  startSessionActivity,
} from "./core/context.js";
import { cacheClear } from "./core/resource-cache.js";
import {
  blockingSetupIntegrityItems,
  fetchConsoleSetupIntegrity,
  isAllowedRepairSetupRoute,
  isSetupStageBeforeUserName,
  resolveConsoleSetupStage,
  setupEntryStage,
  setupStagePath,
  withoutSetupEdit,
} from "./core/setup.js";
import { applyConsoleUserFromMe, clearConsoleUser } from "./core/console-user.js";
import { CONSOLE_LOCAL_ENDPOINT_REF, isEndpointSelectable, rootEntryEndpoint } from "./core/endpoints.js";
import { ApiError } from "./core/request-error.js";
import {
  endpointPagePath,
  endpointRefFromRouteParam,
  endpointRoutePath,
  endpointRouteRef,
} from "./core/endpoint-routes.js";
import { nextTopicOrigin, type TopicOrigin } from "./topicOrigin";
import { routeExtensions } from "./ext/routes/index.js";
import { NAV_ITEMS_META } from "./navOrder";
import { classifyPageMotion, MotionHistory, type PageMotion } from "./navMotion";
import { E2EAuthError, PairingReplacedError } from "./e2eTransport";
import { initialLocation, isBrowser, isVisible, onHistoryPop, onKvChange, onVisibilityChange, stepHistoryBack, writeHistory } from "./platform";

/** Which page a route shows (pages/routes.tsx maps each to its component). */
export type PageKey =
  | "login"
  | "connectionChoice"
  | "remoteServer"
  | "onboardingChoicePreview"
  | "onboardingRemotePreview"
  | "onboardingRemotePhonePreview"
  | "debug"
  | "bootPreview"
  | "componentsPreview"
  | "uiComponents"
  | "overview"
  | "setup"
  | "repair"
  | "chat"
  | "soloThreads"
  | "soloJobs"
  | "soloWorkspaces"
  | "context"
  | "stats"
  | "coders"
  | "logs"
  | "todo"
  | "memories"
  | "contacts"
  | "pluginCanvas"
  | "settings"
  | "root"
  | "notFound";

export interface RouteMeta {
  public?: boolean;
  shellless?: boolean;
  endpointScoped?: boolean;
  setupStage?: string;
  /**
   * Whether the address is a page of the navigation for the phone's bottom navigation, where its
   * own path does not say (lib/shell.ts `isMobileNavRoot`).
   */
  mobileBottomNav?: boolean;
}

export interface Route {
  /** The path without query or hash: `/e/default/chat/abc`. */
  path: string;
  /** Path, query and hash. */
  fullPath: string;
  /** The query, one value per name (the first), as vue-router's `route.query` read for strings. */
  query: Record<string, string>;
  hash: string;
  /** Named path parts: `endpoint_ref`, `topic_id`, `section`. */
  params: Record<string, string>;
  meta: RouteMeta;
  page: PageKey;
}

interface RouteDef {
  pattern: string;
  page?: PageKey;
  meta?: RouteMeta;
  redirect?: string;
}

const ENDPOINT_SCOPE = "/e/:endpoint_ref";

const ROUTES: RouteDef[] = [
  { pattern: "/login", page: "login", meta: { public: true, shellless: true } },
  // The desktop app's first launch: its local core or a remote server, before either is used
  // (pages/login/ConnectionChoicePage.tsx). Public as the login page is: no server to ask yet.
  { pattern: "/connection-choice", page: "connectionChoice", meta: { public: true, shellless: true } },
  // Onboarding's remote server address, for the desktop app's remote choice and the phone app
  // without a server (pages/login/RemoteServerPage.tsx). Public: no server to ask yet.
  { pattern: "/connection-remote", page: "remoteServer", meta: { public: true, shellless: true } },
  // The index of the pages below for looking at and debugging the app (pages/debug/DebugPage.tsx).
  // Public, as the onboarding previews it lists.
  { pattern: "/__debug", page: "debug", meta: { public: true, shellless: true } },
  // Onboarding's pages to look at in any Console, the web one included (docs/console/onboarding.md):
  // the real pages, which neither redirect nor save anything there. Public, as the pages they show.
  // A page each: one page's instance is kept across its own addresses (`pageInstanceKey`).
  { pattern: "/__onboarding_route_choice", page: "onboardingChoicePreview", meta: { public: true, shellless: true } },
  { pattern: "/__onboarding_route_remote", page: "onboardingRemotePreview", meta: { public: true, shellless: true } },
  { pattern: "/__onboarding_route_remote_phone", page: "onboardingRemotePhonePreview", meta: { public: true, shellless: true } },
  { pattern: "/__boot-preview", page: "bootPreview", meta: { public: true, shellless: true } },
  { pattern: "/__components", page: "componentsPreview", meta: { public: true, shellless: true } },
  // The UI component gallery, a testing page (pages/ui-components): an underscore address beside the
  // other testing pages, and no navigation entry. Not public: the guard below asks for a session and
  // a finished setup, as for any page. Its old address, /ui-components, is unknown (no redirect).
  { pattern: "/__ui-components", page: "uiComponents", meta: { shellless: true } },
  { pattern: "/overview", page: "overview" },
  { pattern: `${ENDPOINT_SCOPE}/setup`, page: "setup", meta: { endpointScoped: true } },
  { pattern: `${ENDPOINT_SCOPE}/setup/user`, page: "setup", meta: { endpointScoped: true, setupStage: "user" } },
  { pattern: `${ENDPOINT_SCOPE}/setup/appearance`, page: "setup", meta: { endpointScoped: true, setupStage: "appearance" } },
  { pattern: `${ENDPOINT_SCOPE}/setup/llm`, page: "setup", meta: { endpointScoped: true, setupStage: "llm" } },
  { pattern: `${ENDPOINT_SCOPE}/setup/voice`, page: "setup", meta: { endpointScoped: true, setupStage: "voice" } },
  { pattern: `${ENDPOINT_SCOPE}/setup/persona`, page: "setup", meta: { endpointScoped: true, setupStage: "persona" } },
  { pattern: `${ENDPOINT_SCOPE}/setup/soul`, redirect: "/setup/persona" },
  { pattern: `${ENDPOINT_SCOPE}/setup/done`, page: "setup", meta: { endpointScoped: true, setupStage: "done" } },
  { pattern: `${ENDPOINT_SCOPE}/troubleshooting`, page: "repair", meta: { endpointScoped: true, shellless: true } },
  { pattern: `${ENDPOINT_SCOPE}/chat`, page: "chat", meta: { endpointScoped: true } },
  { pattern: `${ENDPOINT_SCOPE}/chat/:topic_id`, page: "chat", meta: { endpointScoped: true, mobileBottomNav: false } },
  {
    pattern: `${ENDPOINT_SCOPE}/chat/:topic_id/context`,
    page: "context",
    meta: { endpointScoped: true, mobileBottomNav: false },
  },
  // Solo's overviews, from its dashboard (FT215): its work threads, and the jobs' topics. What they show
  // (`?show=`) is in the address.
  { pattern: `${ENDPOINT_SCOPE}/solo/threads`, page: "soloThreads", meta: { endpointScoped: true } },
  { pattern: `${ENDPOINT_SCOPE}/solo/jobs`, page: "soloJobs", meta: { endpointScoped: true } },
  // The agent's known workspaces, from the composer's menu in Solo (FT221).
  { pattern: `${ENDPOINT_SCOPE}/solo/workspaces`, page: "soloWorkspaces", meta: { endpointScoped: true } },
  { pattern: `${ENDPOINT_SCOPE}/stats`, page: "stats", meta: { endpointScoped: true } },
  // Models is now the built-in `models` plugin Canvas; its old address redirects there.
  { pattern: `${ENDPOINT_SCOPE}/models`, redirect: "/plugins/models" },
  // The coding CLIs' subscription quotas, from Usage.
  { pattern: `${ENDPOINT_SCOPE}/coders`, page: "coders", meta: { endpointScoped: true } },
  // Audit is a section of Settings; its old address opens it there, for the same agent.
  { pattern: `${ENDPOINT_SCOPE}/audit`, redirect: "/settings/audit" },
  { pattern: `${ENDPOINT_SCOPE}/logs`, page: "logs", meta: { endpointScoped: true } },
  { pattern: `${ENDPOINT_SCOPE}/todo`, page: "todo", meta: { endpointScoped: true } },
  { pattern: `${ENDPOINT_SCOPE}/memories`, page: "memories", meta: { endpointScoped: true } },
  // Skills is a section of Settings; its old address opens it there, for the same agent. The
  // skill store is gone: its address opens Skills.
  { pattern: `${ENDPOINT_SCOPE}/skills`, redirect: "/settings/skills" },
  { pattern: `${ENDPOINT_SCOPE}/skills/store`, redirect: "/settings/skills" },
  { pattern: `${ENDPOINT_SCOPE}/contacts`, page: "contacts", meta: { endpointScoped: true } },
  { pattern: `${ENDPOINT_SCOPE}/plugins/:plugin`, page: "pluginCanvas", meta: { endpointScoped: true, mobileBottomNav: true } },
  // A section's address stays when Back shows the sections list again (SettingsPage), so the page
  // itself says whether a section is open (markMobileDetail).
  // A section's own pages (Credits' co-contributors, and one of them): the section's address, further in.
  { pattern: `${ENDPOINT_SCOPE}/settings/:section/:view/:item`, page: "settings", meta: { endpointScoped: true, mobileBottomNav: true } },
  { pattern: `${ENDPOINT_SCOPE}/settings/:section/:view`, page: "settings", meta: { endpointScoped: true, mobileBottomNav: true } },
  { pattern: `${ENDPOINT_SCOPE}/settings/:section`, page: "settings", meta: { endpointScoped: true, mobileBottomNav: true } },
  { pattern: `${ENDPOINT_SCOPE}/settings`, page: "settings", meta: { endpointScoped: true } },
  { pattern: "/setup", redirect: "/setup" },
  { pattern: "/setup/user", redirect: "/setup/user" },
  { pattern: "/setup/appearance", redirect: "/setup/appearance" },
  { pattern: "/setup/llm", redirect: "/setup/llm" },
  { pattern: "/setup/voice", redirect: "/setup/voice" },
  { pattern: "/setup/persona", redirect: "/setup/persona" },
  { pattern: "/setup/soul", redirect: "/setup/persona" },
  { pattern: "/setup/done", redirect: "/setup/done" },
  { pattern: "/troubleshooting", redirect: "/troubleshooting" },
  { pattern: "/chat", redirect: "/chat" },
  // Agent Desk was removed; its old address opens Chat.
  { pattern: "/chat/desk", redirect: "/chat" },
  { pattern: "/chat/:topic_id", redirect: "/chat/:topic_id" },
  { pattern: "/solo/threads", redirect: "/solo/threads" },
  { pattern: "/solo/jobs", redirect: "/solo/jobs" },
  { pattern: "/solo/workspaces", redirect: "/solo/workspaces" },
  { pattern: "/runtime", redirect: "/settings/usage" },
  { pattern: "/dashboard", redirect: "/settings/usage" },
  { pattern: "/stats", redirect: "/stats" },
  { pattern: "/models", redirect: "/plugins/models" },
  { pattern: "/coders", redirect: "/coders" },
  { pattern: "/audit", redirect: "/settings/audit" },
  { pattern: "/logs", redirect: "/logs" },
  { pattern: "/todo", redirect: "/todo" },
  { pattern: "/memories", redirect: "/memories" },
  { pattern: "/skills", redirect: "/settings/skills" },
  { pattern: "/skills/store", redirect: "/settings/skills" },
  { pattern: "/files", redirect: "/todo" },
  { pattern: "/contacts", redirect: "/contacts" },
  { pattern: "/plugins/:plugin", redirect: "/plugins/:plugin" },
  { pattern: "/settings/:section/:view/:item", redirect: "/settings/:section/:view/:item" },
  { pattern: "/settings/:section/:view", redirect: "/settings/:section/:view" },
  { pattern: "/settings/:section", redirect: "/settings/:section" },
  { pattern: "/settings", redirect: "/settings" },
  { pattern: "/", page: "root", meta: { shellless: true } },
];

const extensionSetupFreePaths: string[] = Array.isArray(routeExtensions.setupFreePaths)
  ? routeExtensions.setupFreePaths
  : [];

const SETUP_FREE_PATHS = new Set([
  "/setup",
  "/setup/user",
  "/setup/appearance",
  "/setup/llm",
  "/setup/voice",
  "/setup/persona",
  "/setup/soul",
  "/setup/done",
  "/troubleshooting",
  "/settings",
  "/settings/agent",
  "/settings/routes",
  "/settings/tools",
  "/settings/skills",
  "/settings/persona",
  "/settings/channels",
  "/settings/runtimes",
  "/settings/security",
  "/settings/automation",
  "/settings/system",
  "/settings/general",
  "/settings/console",
  "/settings/usage",
  // Its old address (pages/settings/constants.ts SETTINGS_SECTION_ALIASES).
  "/settings/runtime",
  "/settings/credits",
  "/settings/credits/co-contributors",
  ...extensionSetupFreePaths,
]);

export { NAV_ITEMS_META };

/* ---------- parsing ---------- */

function splitLocation(value: string) {
  const hashAt = value.indexOf("#");
  const hash = hashAt < 0 ? "" : value.slice(hashAt);
  const rest = hashAt < 0 ? value : value.slice(0, hashAt);
  const queryAt = rest.indexOf("?");
  return {
    path: normalizePath(queryAt < 0 ? rest : rest.slice(0, queryAt)),
    search: queryAt < 0 ? "" : rest.slice(queryAt),
    hash,
  };
}

function normalizePath(path: string) {
  let value = String(path || "/").trim() || "/";
  if (!value.startsWith("/")) value = `/${value}`;
  if (value.length > 1) value = value.replace(/\/+$/, "");
  return value || "/";
}

function parseQuery(search: string) {
  const query: Record<string, string> = {};
  for (const [key, value] of new URLSearchParams(search)) {
    if (!(key in query)) query[key] = value;
  }
  return query;
}

function matchPattern(pattern: string, path: string): Record<string, string> | null {
  const want = pattern.split("/").filter(Boolean);
  const have = path.split("/").filter(Boolean);
  if (want.length !== have.length) return null;
  const params: Record<string, string> = {};
  for (let i = 0; i < want.length; i += 1) {
    if (want[i].startsWith(":")) {
      try {
        params[want[i].slice(1)] = decodeURIComponent(have[i]);
      } catch {
        params[want[i].slice(1)] = have[i];
      }
    } else if (want[i] !== have[i]) {
      return null;
    }
  }
  return params;
}

function fillPattern(pattern: string, params: Record<string, string>) {
  return pattern.replace(/:([A-Za-z_][A-Za-z0-9_]*)/g, (_m, name) => encodeURIComponent(params[name] || ""));
}

interface Resolved {
  route?: Route;
  redirect?: string;
}

function resolve(location: string): Resolved {
  const { path, search, hash } = splitLocation(location);
  const query = parseQuery(search);
  for (const def of ROUTES) {
    const params = matchPattern(def.pattern, path);
    if (!params) continue;
    if (def.redirect) {
      // A redirect from an agent's own address stays with that agent.
      const endpointRef = params.endpoint_ref || CONSOLE_LOCAL_ENDPOINT_REF;
      return { redirect: `${endpointRoutePath(endpointRef, fillPattern(def.redirect, params))}${search}${hash}` };
    }
    return {
      route: { path, fullPath: `${path}${search}${hash}`, query, hash, params, meta: def.meta || {}, page: def.page || "notFound" },
    };
  }
  return { route: { path, fullPath: `${path}${search}${hash}`, query, hash, params: {}, meta: {}, page: "notFound" } };
}

function withQuery(path: string, query: Record<string, string>, hash = "") {
  const search = new URLSearchParams(query).toString();
  return `${path}${search ? `?${search}` : ""}${hash}`;
}

/* ---------- the guard ---------- */

function pagePath(path: string) {
  return endpointPagePath(path) || String(path || "").trim();
}

/**
 * Whether a failed `/auth/me` says the server no longer takes the session: its 401 and nothing
 * else. Decided on the error's type (lib/core/request-error.js), never on its words.
 */
function sessionRejected(error: unknown) {
  return error instanceof ApiError && error.kind === "http" && error.status === 401;
}

/**
 * Whether a failed automatic session recovery (`ensureConsoleSession`) proves the server refused
 * passwordless sign-in (HTTP 401/403 or an E2E pairing auth/replacement error), as opposed to a
 * transient network failure or 5xx while the phone or tunnel is waking up.
 */
function sessionRecoveryRejected(error: unknown) {
  if (error instanceof ApiError) {
    if (error.kind === "http" && (error.status === 401 || error.status === 403)) {
      return true;
    }
    if (error.cause instanceof PairingReplacedError || error.cause instanceof E2EAuthError) {
      return true;
    }
  }
  return error instanceof PairingReplacedError || error instanceof E2EAuthError;
}

/**
 * Where a navigation goes when the server could not be asked about the session: to the page asked
 * for, with what the app already holds. Nothing here is decided on an answer that did not come: no
 * list of agents is emptied, and no Setup, Troubleshooting or overview is opened in the page's place.
 */
function openUnconfirmed(to: Route, requestedEndpointRef: string, settled: Array<() => void>): true | string {
  const held = endpointState.items;
  if (requestedEndpointRef) {
    // The page is this agent's: it is the selected one, unless the list held says it cannot be.
    const endpoint = held.find((item: { endpoint_ref?: string }) => item?.endpoint_ref === requestedEndpointRef);
    if (held.length === 0 || isEndpointSelectable(endpoint)) {
      settled.push(() => endpointState.setSelectedEndpointRef(requestedEndpointRef));
    }
    return true;
  }
  if (to.path === "/") {
    // The root is no page of its own: it opens the agent's chat, here the agent last known.
    const endpointRef = rootEntryEndpoint(held)?.endpoint_ref || String(endpointState.selectedRef || "").trim();
    return withQuery(endpointRef ? endpointRoutePath(endpointRef, "/chat") : "/overview", to.query);
  }
  return true;
}

/**
 * What the Vue router's beforeEach decided: `true` to go on, or a location to go to instead.
 * `settled`: what the navigation sets in the state every page shares (the account, the selected
 * agent). The guard does not set that itself: `run` does, once it knows the navigation is still the
 * latest one, so a navigation that another one overtook changes nothing.
 */
async function guard(to: Route, settled: Array<() => void>): Promise<true | string> {
  if (to.path === "/login" && !to.query.stay && !authState.loggedOut()) {
    const redirect = String(to.query.redirect || "").trim();
    if (redirect.startsWith("/") && !redirect.startsWith("//") && !/^\/login(?:[?#]|$)/.test(redirect)) {
      try {
        if (await ensureConsoleSession()) {
          return redirect;
        }
      } catch {
        // Fall through and render `/login` when automatic sign-in cannot complete.
      }
    }
  }
  if (to.meta.public === true) {
    return true;
  }
  const loginRedirect = withQuery("/login", { redirect: to.fullPath });
  const toPagePath = pagePath(to.path);
  const requestedEndpointRef = to.meta.endpointScoped ? endpointRefFromRouteParam(to.params.endpoint_ref) : "";
  if (to.meta.endpointScoped) {
    if (!requestedEndpointRef) {
      return "/overview";
    }
    const canonicalRouteRef = endpointRouteRef(requestedEndpointRef);
    if (String(to.params.endpoint_ref || "").trim() !== canonicalRouteRef) {
      return withQuery(endpointRoutePath(requestedEndpointRef, toPagePath), to.query, to.hash);
    }
  }
  if (!authValid.value) {
    const hadStoredToken = Boolean(authState.token);
    try {
      if (!(await ensureConsoleSession())) {
        if (hadStoredToken) {
          authState.clear();
          clearConsoleUser();
        }
        return loginRedirect;
      }
    } catch (error) {
      if (hadStoredToken && !sessionRecoveryRejected(error)) {
        // A stored session's local expiry passed while the app was away, and the server could not
        // be reached yet (for example, mobile network or tunnel waking up). Keep the requested page
        // open and retry silent session recovery once the route commits and the server answers.
        settled.push(scheduleSessionRecoveryRetry);
        return openUnconfirmed(to, requestedEndpointRef, settled);
      }
      if (hadStoredToken) {
        authState.clear();
        clearConsoleUser();
      }
      return loginRedirect;
    }
  }
  const readMe = async () => {
    const sentToken = authState.token;
    const me = await apiFetch("/auth/me");
    settled.push(() => {
      authState.applyFromMe(sentToken, me);
    });
    // The name the Console's user is addressed by comes with the session, from the server. Set
    // here: where Setup starts is decided on it below, and it is the session's, the same for
    // whichever navigation asks.
    applyConsoleUserFromMe(me);
  };
  try {
    await readMe();
  } catch (error) {
    if (!sessionRejected(error)) {
      // The server did not say: no answer came (the network is away as the phone wakes, a timeout)
      // or it answered something else than "not your session" (a 5xx). The session stays as it is,
      // and the next navigation that reaches the server reads it again.
      return openUnconfirmed(to, requestedEndpointRef, settled);
    }
    authState.clear();
    clearConsoleUser();
    try {
      if (await ensureConsoleSession()) {
        await readMe();
      } else {
        return loginRedirect;
      }
    } catch (retryError) {
      if (authValid.value && !sessionRejected(retryError)) {
        return openUnconfirmed(to, requestedEndpointRef, settled);
      }
      return loginRedirect;
    }
  }
  try {
    const integrityItems = blockingSetupIntegrityItems(await fetchConsoleSetupIntegrity().catch(() => []));
    if (integrityItems.length > 0) {
      if (toPagePath === "/troubleshooting" || isAllowedRepairSetupRoute(to, integrityItems)) {
        return true;
      }
      return withQuery(setupStagePath("repair"), { redirect: to.fullPath });
    }
    await ensureEndpointsLoaded();
  } catch {
    endpointState.items = [];
  }
  if (requestedEndpointRef) {
    const endpoint = endpointState.items.find((item: { endpoint_ref?: string }) => item?.endpoint_ref === requestedEndpointRef);
    if (!isEndpointSelectable(endpoint)) {
      return "/overview";
    }
    settled.push(() => endpointState.setSelectedEndpointRef(requestedEndpointRef));
  }
  const setupState = await resolveConsoleSetupStage(endpointState.items);
  if (setupState.stage !== "ready") {
    // A Setup that has not asked the name yet starts there: its later steps do not open directly.
    if (isSetupStageBeforeUserName(toPagePath, setupState.stage)) {
      // A repair or an edit of one step is not a way past it either (and there is no file to repair here).
      const { repair: _repair, ...query } = withoutSetupEdit(to.query);
      return withQuery(setupStagePath(setupState.stage, requestedEndpointRef || undefined), query, to.hash);
    }
    if (SETUP_FREE_PATHS.has(toPagePath) || toPagePath.startsWith("/settings/credits/co-contributors/")) {
      return true;
    }
    return withQuery(setupStagePath(setupEntryStage(setupState.stage)), { redirect: to.fullPath });
  }
  if (to.path === "/") {
    const endpoint = rootEntryEndpoint(endpointState.items);
    if (endpoint?.endpoint_ref) {
      return withQuery(endpointRoutePath(endpoint.endpoint_ref, "/chat"), to.query);
    }
    return withQuery("/overview", to.query);
  }
  return true;
}

/* ---------- state ---------- */

const current = signal<Route | null>(null);
const pending = signal("");
let navigationSeq = 0;

/** A committed navigation: where from, where to, how it came and which way it moves (lib/navMotion.ts). */
export interface Navigation {
  /** Counts the commits of this run. */
  seq: number;
  from: Route | null;
  to: Route;
  /** A page or the app opened it, replaced the place, or a history step (back/forward buttons, Android's Back) came to it. */
  kind: "push" | "replace" | "pop";
  motion: PageMotion;
  /** For a history step: which way it went, null when not known (and for every other navigation). */
  step: "back" | "forward" | null;
}

const lastNavigation = signal<Navigation | null>(null);
let commitSeq = 0;
/** Where the open topic was opened from, when it is one of Solo's overview pages (lib/topicOrigin.ts). */
const openedFrom = signal<TopicOrigin | null>(null);
export const topicOrigin = () => openedFrom();
/** The last committed navigation (set with the route, in the same batch). */
export const navigation = () => lastNavigation();

// The history this run wrote, with each step's motion, for history steps to replay. The phone app's
// own history drops a place replaced by the one before it (lib/mobileHost.ts); browsers keep it.
const motionHistory = new MotionHistory(platform.os === "android" || platform.os === "ios");

/**
 * The route a page instance follows (pages/routes.tsx provides it): the current route while the
 * page is the one shown; a page on its way out keeps the last route that was its own, so it never
 * reacts to the next page's route as it leaves.
 */
export const PageRouteContext = context<(() => Route) | null>(null);

/** The current route, `null` until the first navigation settles (tracked where it is read). */
export const route = () => current();
/**
 * The route as a never-null value for pages, which only mount once there is one: the page's own
 * (PageRouteContext) inside a page, else the current one.
 */
export const currentRoute = () => {
  const own = PageRouteContext();
  return (own ? own() : current()) as Route;
};
/**
 * A page instance's identity: its kind and, for an agent's pages, the agent. The page host builds
 * a page per key (pages/routes.tsx), and what a page remembers in memory is kept under it
 * (lib/scrollMemory.ts).
 */
export function pageInstanceKey(route: Route) {
  return `${route.page}\u0000${route.meta.endpointScoped ? endpointRefFromRouteParam(route.params.endpoint_ref) : ""}`;
}
/** The path being opened while its guard runs, else the current path: the nav selects it at once. */
export const currentPath = computed(() => pending() || current()?.path || "");

/** Asked before leaving a page with unsaved work; false (or a promise of false) stays. */
type LeaveGuard = (to: string) => boolean | Promise<boolean>;
let leaveGuard: LeaveGuard | null = null;
/** Sets the page's leave guard; it goes when the page goes. Pass null to remove it. */
export function setLeaveGuard(next: LeaveGuard | null) {
  leaveGuard = next;
}

/** How a navigation came: its kind, whether the navigation itself asked, and a history step's known motion. */
interface Step {
  kind: Navigation["kind"];
  tab?: boolean;
  /** For a history step: the motion it replays, or null when not known. Else the one asked for. */
  motion?: PageMotion | null;
  /** For a history step: which way it goes, or null when not known. */
  way?: "back" | "forward" | null;
}

/** The address currently held by the host's address bar (updated on boot, `writeHistory`, and `onHistoryPop`). */
let addressLocation = "";

function commit(next: Route, mode: "push" | "replace" | "none", step: Step) {
  const from = untracked(current);
  let motion: PageMotion;
  if (step.motion && (step.kind === "pop" || from?.path !== next.path)) motion = step.motion;
  else motion = classifyPageMotion(from?.path ?? null, next.path, { tab: step.tab, pop: step.kind === "pop" });
  if (mode === "push") motionHistory.push(next.fullPath, motion);
  else if (mode === "replace") motionHistory.replace(next.fullPath, motion);
  batch(() => {
    pending.set("");
    lastNavigation.set({ seq: ++commitSeq, from, to: next, kind: step.kind, motion, step: step.way ?? null });
    openedFrom.set(step.tab ? null : nextTopicOrigin(untracked(openedFrom), from, next));
    current.set(next);
  });
  if (mode !== "none") {
    addressLocation = next.fullPath;
    writeHistory(mode, next.fullPath);
  }
  if (next.meta.public !== true && next.path !== "/login") {
    if (from !== null) {
      noteUserActivity();
    }
    if (!authValid.value) {
      scheduleSessionRecoveryRetry();
    }
  }
}

async function run(location: string, mode: "push" | "replace" | "none", hops = 0, step: Step = { kind: "push" }): Promise<void> {
  endBackStep();
  const seq = ++navigationSeq;
  const resolved = resolve(location);
  if (resolved.redirect) {
    return run(resolved.redirect, mode === "push" ? "push" : "replace", hops + 1, step);
  }
  const to = resolved.route!;
  pending.set(to.path);
  let decision: true | string;
  const settled: Array<() => void> = [];
  try {
    decision = await guard(to, settled);
  } catch (error) {
    console.warn("navigation failed", to.fullPath, (error as Error)?.message || error);
    decision = true;
  }
  if (seq !== navigationSeq) return; // A newer navigation took over.
  for (const apply of settled) apply();
  if (decision !== true) {
    if (hops > 8) {
      console.warn("too many redirects from", to.fullPath);
      pending.set("");
      return;
    }
    return run(decision, mode === "none" ? "replace" : mode, hops + 1, step);
  }
  commit(to, mode, step);
}

/**
 * Opens `to` (path, query and hash), as router.push or router.replace did. `tab`: the navigation
 * (sidebar, bottom bar, More) asked, so pages of the navigation move in its order. `motion`: which way
 * it goes, where the two addresses do not say (a topic opened from a page that is itself below Chat).
 */
export async function navigate(to: string, options: { replace?: boolean; force?: boolean; tab?: boolean; motion?: PageMotion } = {}) {
  const target = String(to || "").trim() || "/";
  if (!options.force && leaveGuard && !(await leaveGuard(target))) return;
  if (!options.force) leaveGuard = null;
  await run(target, options.replace ? "replace" : "push", 0, { kind: options.replace ? "replace" : "push", tab: options.tab, motion: options.motion });
}

/** How long a step of the browser's history is waited for before its place is taken instead. */
const BACK_STEP_WAIT_MS = 1000;
let backStep: ReturnType<typeof setTimeout> | undefined;
function endBackStep() {
  clearTimeout(backStep);
  backStep = undefined;
}

/** The location before the current one in this run's history, or "" when there is none. */
export function previousHistoryLocation(): string {
  navigation();
  return motionHistory.previous();
}

/**
 * Steps the browser tab's history back once when this run has no previous entry of its own (after
 * a reload). A second press while the step is on its way is ignored; does nothing outside a browser.
 */
export function stepBackInBrowser() {
  if (!isBrowser() || backStep !== undefined) return;
  backStep = setTimeout(() => {
    backStep = undefined;
  }, BACK_STEP_WAIT_MS);
  stepHistoryBack();
}

/**
 * Goes back to `to`, the page this one was opened from. Where that is the entry before in the history
 * this run wrote, a browser steps back to it, as its own back button would: the entry is there once,
 * and this page is the one forward leads to. Anywhere else (opened by its address, a reload, another
 * page in between, an app without a browser's history) `to` takes this page's place; the phone apps'
 * own history makes that the same step back (lib/mobileHost.ts).
 */
export async function goBackTo(to: string) {
  // A second press while the step is on its way is not another step.
  if (backStep !== undefined) return;
  const here = untracked(current)?.fullPath;
  const replace = () => navigate(to, { replace: true, motion: "back" });
  if (!isBrowser() || motionHistory.previous() !== historyLocation(to)) return replace();
  backStep = setTimeout(() => {
    backStep = undefined;
    // The tab stepped back over something else (a frame in the page has entries of its own).
    if (untracked(current)?.fullPath === here && untracked(pending) === "") void replace();
  }, BACK_STEP_WAIT_MS);
  stepHistoryBack();
}

/** The vue-router calls the copied logic makes. */
export const router = {
  push: (to: string | { path: string; query?: Record<string, string>; hash?: string }) =>
    navigate(typeof to === "string" ? to : withQuery(to.path, to.query || {}, to.hash || "")),
  replace: (to: string | { path: string; query?: Record<string, string>; hash?: string }) =>
    navigate(typeof to === "string" ? to : withQuery(to.path, to.query || {}, to.hash || ""), { replace: true }),
  back: () => {
    // The desktop app has no history of its own; go to the workspace's start instead.
    void navigate("/", { replace: true });
  },
  currentRoute: {
    get value() {
      return currentRoute();
    },
  },
};

/** Builds a location from a path and a query, leaving out empty values. */
export function locationOf(path: string, query: Record<string, string | undefined | null> = {}, hash = "") {
  const entries = Object.entries(query).filter(([, value]) => value !== undefined && value !== null && value !== "");
  return withQuery(path, Object.fromEntries(entries) as Record<string, string>, hash);
}

/** A location as the router writes it to the history (`fullPath`): normalized path, query and hash. */
export function historyLocation(location: string) {
  const { path, search, hash } = splitLocation(location);
  return `${path}${search}${hash}`;
}

/* ---------- the session's end ---------- */

// Only enter `/login` when a session cannot be established silently (for example, the console
// requires a password or the user signed out by hand). Passwordless consoles renew or recreate
// their session in place without visiting `/login`, and transient network errors wait for the
// connection to return rather than flashing the login screen.
function redirectToLogin() {
  clearSessionRecoveryRetry();
  const now = untracked(() => current());
  if (!now || now.meta.public === true || now.path === "/login") {
    return;
  }
  void navigate(withQuery("/login", { redirect: now.fullPath }), { replace: true, force: true });
}

const SESSION_RECOVERY_RETRY_MS = 3000;
let sessionRecoveryFlight: Promise<void> | null = null;
let sessionRecoveryRetryTimer: ReturnType<typeof setTimeout> | undefined;

function clearSessionRecoveryRetry() {
  clearTimeout(sessionRecoveryRetryTimer);
  sessionRecoveryRetryTimer = undefined;
}

function scheduleSessionRecoveryRetry() {
  if (sessionRecoveryRetryTimer !== undefined || sessionRecoveryFlight !== null || authValid.value) {
    return;
  }
  const now = untracked(() => current());
  if (!now || now.meta.public === true || now.path === "/login") {
    return;
  }
  sessionRecoveryRetryTimer = setTimeout(() => {
    sessionRecoveryRetryTimer = undefined;
    if (isVisible() && !authValid.value) {
      handleSessionEnded({ clearOnReject: Boolean(authState.token) });
    }
  }, SESSION_RECOVERY_RETRY_MS);
}

function clearRejectedSession(expectedToken: string, clearStored: boolean) {
  if (clearStored && authState.token === expectedToken) {
    authState.clear();
    markSessionBaseline("");
    cacheClear();
  }
  clearConsoleUser();
}

function handleSessionEnded({ clearOnReject = false }: { clearOnReject?: boolean } = {}) {
  clearSessionRecoveryRetry();
  if (authValid.value) {
    return;
  }
  const expiredToken = authState.token;
  const now = untracked(() => current());
  if (!now) {
    // Initial boot navigation is still in flight; `guard()` owns session validation and recovery.
    return;
  }
  if (now.meta.public === true || now.path === "/login") {
    if (clearOnReject && expiredToken) {
      clearRejectedSession(expiredToken, true);
    }
    return;
  }
  if (authState.loggedOut()) {
    clearRejectedSession(expiredToken, clearOnReject);
    redirectToLogin();
    return;
  }
  if (sessionRecoveryFlight !== null) {
    return;
  }
  sessionRecoveryFlight = (async () => {
    try {
      if (await ensureConsoleSession()) {
        return;
      }
      if (!authValid.value) {
        clearRejectedSession(expiredToken, clearOnReject);
        redirectToLogin();
      }
    } catch (error) {
      if (authValid.value) {
        return;
      }
      if (sessionRecoveryRejected(error)) {
        clearRejectedSession(expiredToken, clearOnReject);
        redirectToLogin();
        return;
      }
      scheduleSessionRecoveryRetry();
    } finally {
      sessionRecoveryFlight = null;
    }
  })();
}

// setTimeout waits at most about 24.8 days; a later expiry is checked again then.
const MAX_TIMER_MS = 2 ** 31 - 1;
let sessionExpiryTimer: ReturnType<typeof setTimeout> | undefined;

function scheduleSessionExpiry() {
  clearTimeout(sessionExpiryTimer);
  sessionExpiryTimer = undefined;
  const token = authState.token;
  const expiresAt = authState.expiresAt;
  if (!token || !expiresAt) return;
  const at = new Date(expiresAt).getTime();
  if (!Number.isFinite(at)) return;
  const ms = at - Date.now();
  if (ms <= 0) {
    // Another tab may have renewed or replaced the session while this tab slept; reconcile before
    // replacing or clearing shared storage.
    const synced = authState.syncFromStorage();
    if (synced === "renewed" || synced === "switched") {
      markSessionBaseline(authState.token);
      const nextAt = new Date(authState.expiresAt).getTime();
      if (Number.isFinite(nextAt) && nextAt > Date.now()) {
        sessionExpiryTimer = setTimeout(scheduleSessionExpiry, Math.min(nextAt - Date.now(), MAX_TIMER_MS));
        return;
      }
    }
    handleSessionEnded({ clearOnReject: true });
    return;
  }
  sessionExpiryTimer = setTimeout(scheduleSessionExpiry, Math.min(ms, MAX_TIMER_MS));
}

/** Starts at the location the host opened, and follows back and forward. Call once, after boot. */
export function startRouter() {
  addressLocation = historyLocation(initialLocation());
  onAuthExpired(() => handleSessionEnded({ clearOnReject: false }));
  startSessionActivity();
  onKvChange((key) => {
    if (key !== AUTH_STORAGE_KEY) return;
    const change = authState.syncFromStorage();
    if (change === "cleared") {
      markSessionBaseline("");
      cacheClear();
      redirectToLogin();
    } else if (change === "renewed" || change === "switched") {
      clearSessionRecoveryRetry();
      markSessionBaseline(authState.token);
    }
  });
  effect(() => {
    // Follow the session's token and expiry; the timer itself is not tracked.
    const valid = authValid.value;
    void authState.token;
    void authState.expiresAt;
    if (valid) {
      clearSessionRecoveryRetry();
    }
    untracked(scheduleSessionExpiry);
  });
  // Timers do not run while a computer or phone sleeps, so check again when the page comes back.
  onVisibilityChange(() => {
    if (!isVisible()) return;
    scheduleSessionExpiry();
    if (!authValid.value) {
      handleSessionEnded({ clearOnReject: Boolean(authState.token) });
    }
  });
  onHistoryPop((location) => {
    const target = historyLocation(location);
    // A step between entries of the address shown is not a navigation: a browser tells the page
    // of each one, also of those nsh makes for itself when a dialog or popover closes (it keeps a
    // history entry per overlay, and steps back over it while a chosen navigation's guard is still
    // in flight). Running the route again would reload the page or overtake what was just chosen.
    if (target === addressLocation) return;
    addressLocation = target;
    // The history moved already: note which way, whatever the leave guard says.
    const way = motionHistory.stepTo(target);
    const motion = motionHistory.pop(target);
    const step: Step = { kind: "pop", motion, way };
    if (leaveGuard) {
      const guardFn = leaveGuard;
      void Promise.resolve(guardFn(location)).then((leave) => {
        if (leave) {
          leaveGuard = null;
          void run(location, "none", 0, step);
        } else {
          const now = untracked(() => current());
          if (now) {
            addressLocation = now.fullPath;
            motionHistory.push(now.fullPath, "none");
            writeHistory("push", now.fullPath);
          }
        }
      });
      return;
    }
    void run(location, "none", 0, step);
  });
  void run(initialLocation(), "replace", 0, { kind: "replace" });
}
