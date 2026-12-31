// Opens the console headless as a browser would: a `morph.*` host that answers like host.js, and a
// console API that answers like a fresh, set-up local agent. Tests override what they need:
//
//   const { app, calls } = await openConsole({
//     location: "/e/default/todo",
//     api: { "GET /proxy:/tasks": { body: { items: [] } } },
//   });
//
// API keys are "METHOD /path" for console routes (`GET /auth/me`), and "METHOD /proxy:/uri" for
// what pages ask an agent through /api/proxy (`GET /proxy:/topics`): the uri without its query
// matches, or with it when the key has one. A value is a response, or a function of the request.
import type { App, SafeArea, StubRequest, StubResponse } from "nsh/test";
import { open } from "nsh/test";

export const ORIGIN = "http://console.test";
export const LOCAL_REF = "ep_console_local";

export interface ApiRequest extends StubRequest {
  /** The console route below /api, without its query. */
  path: string;
  query: URLSearchParams;
  /** For /api/proxy: the endpoint and the agent's uri. */
  endpoint?: string;
  uri?: string;
  /** The body parsed as JSON, or null. */
  json: any;
}

export type ApiHandler = StubResponse | ((request: ApiRequest) => StubResponse | Promise<StubResponse>);

export interface ConsoleOptions {
  /** Where the app opens (`/e/default/chat`). */
  location?: string;
  /** The system's appearance (light by default). The console shows its own choice whatever this is. */
  colorScheme?: "light" | "dark";
  /** Route overrides, merged over the defaults. */
  api?: Record<string, ApiHandler>;
  /** Answers a request no route has, or undefined (a 404 then): addresses with an ID in them. */
  otherwise?: (request: ApiRequest) => StubResponse | undefined;
  /** The console asks for a password: no automatic login. */
  password?: boolean;
  /** Saved values (`localStorage` on the web). */
  kv?: Record<string, string>;
  /** The endpoints /api/endpoints lists (default: the local agent, connected and ready). */
  endpoints?: Record<string, unknown>[];
  /** Window size (1280 × 800, the desktop layout). */
  width?: number;
  height?: number;
  /**
   * Extra host handlers (`morph.file.pick`, `morph.desktop.*`). With `platform: "android"`, the
   * native part's handlers the app's own host calls (`morph.voice.*`), as the APK's Java answers them.
   */
  host?: Record<string, unknown>;
  /** The host's runtime (`web`). */
  runtime?: "web" | "desktop";
  /** The console server's origin the host reports (`ORIGIN`, plain HTTP); API stubs answer any. */
  origin?: string;
  features?: string[];
  /** More of the host's boot data (`Boot` in lib/platform.ts), over the defaults: `{ firstLaunchConnection: true }`. */
  boot?: Record<string, unknown>;
  locale?: string;
  /**
   * `"android"`: the phone app on Android, whose own host (lib/mobileHost.ts) answers `morph.*`
   * from the app's storage, where `location` and the console server's address are saved. `"ios"`:
   * the iPhone app, the same app without Android's native part.
   */
  platform?: "android" | "ios";
  /**
   * The system bars' insets (`safeArea()`): Android's with `platform`; without it, a phone
   * browser's (`env(safe-area-inset-*)`, under its home indicator or a cutout).
   */
  safeArea?: SafeArea;
  /**
   * With `platform: "android"`: what the native part answers of a hardware keyboard
   * (`morph.keyboard.state`, android/src/.../HardwareKeyboard.java). Without it the app has no such
   * answer, as an APK without the native part: the state is unknown and the keyboard shortcuts are
   * off (lib/shortcutPolicy.ts). Tests that use the app's shortcuts on Android say "connected".
   */
  keyboard?: "connected" | "disconnected" | "unknown";
  /** The desktop's OS (default `linux`): `macos` has Apple's keys (`mod` is Command, ⌘ labels). */
  os?: "linux" | "macos" | "windows";
  /** The user asks for less motion. */
  reducedMotion?: boolean;
  /** A manual clock (`app.clock`): time moves only as the test moves it. */
  clock?: boolean;
  /** Page and pane slides last a minute (tests/slowSlidesConsole.tsx): steps act during one. */
  slowSlides?: boolean;
  /**
   * The console reports where its pages' remembered scrollers are (tests/scrollProbeConsole.tsx):
   * read them with `scrollProbe(app)`.
   */
  scrollProbe?: boolean;
  /**
   * The phone app keeps its cache on disk (tests/cacheFilesConsole.tsx): the store's files are in
   * the app's storage, so `kv: first.app.storage()` opens the app again as after it was closed.
   */
  cacheFiles?: boolean;
  /** The window draws glass (tests/glassConsole.tsx): bars over the lists, a glass composer and navigation. */
  glass?: boolean;
  /**
   * The console reports where the content of each scroller under a bar starts
   * (tests/barRoomConsole.tsx, with `glass` tests/glassBarRoomConsole.tsx): read them with `barRooms(app)`.
   */
  barRooms?: boolean;
  /**
   * The console reports each moment of the phone navigation's panel (tests/navPanelConsole.tsx; with
   * `slowSlides`, tests/navPanelSlowConsole.tsx): read them with `navPanel(app)`.
   */
  navPanel?: boolean;
  /**
   * The console reports the login card's layout and stands in for the QR scanner's page
   * (tests/loginProbeConsole.tsx): read and drive them with `loginProbe(app)`.
   */
  loginProbe?: boolean;
  /**
   * The console reports every popup's transitions (tests/popupProbeConsole.tsx): read them with
   * `popupMoves(app, name)`.
   */
  popupProbe?: boolean;
  /**
   * The console forwards `morph.fixture.canvas.say` to the newest `PluginCanvasView` session so
   * headless tests can drive an inline `<WebView>`'s page messages (tests/canvasProbeConsole.tsx).
   */
  canvasProbe?: boolean;
  /**
   * The console with a reader behind the iOS share probe's module (tests/shareProbeConsole.tsx):
   * the test's `host` answers `morph.fixture.share.pending` and `morph.fixture.share.release`.
   */
  shareProbe?: boolean;
  /** Stand-ins for native module exports (`open`'s `modules` option, e.g. `{ nsh: { "WebView.available": () => false } }`). */
  modules?: Record<string, Record<string, {} | null | ((...args: any[]) => unknown)>>;
}

/** Where the phone app keeps the console server's address and its last location (lib/mobileHost.ts). */
export const MOBILE_SERVER_KEY = "mistermorph_console_server_v1";
/** The remote server last connected to (lib/mobileHost.ts LAST_SERVER_KEY). */
export const LAST_SERVER_KEY = "mistermorph_console_last_server_v1";
export const MOBILE_LOCATION_KEY = "mistermorph_console_mobile_location_v1";

const DAY = 24 * 60 * 60 * 1000;

export function localEndpoint(overrides: Record<string, unknown> = {}) {
  return {
    endpoint_ref: LOCAL_REF,
    name: "Console",
    url: "in-process://console-local",
    connected: true,
    agent_name: "Morph",
    mode: "console",
    can_submit: true,
    health_pending: false,
    submit_endpoint_ref: "",
    profile_image_url: "",
    instance_id: "local",
    ...overrides,
  };
}

const READY_FILES = ["identity.yaml", "soul.md", "HEARTBEAT.md", "cron.yaml"].map((name) => ({
  name,
  exists: true,
  path: `/state/${name}`,
  group: "persona",
}));

function defaults(options: ConsoleOptions): Record<string, ApiHandler> {
  const expires = new Date(Date.now() + DAY).toISOString();
  return {
    "GET /auth/config": { body: { password_required: options.password === true } },
    "POST /auth/login": (request) =>
      options.password && request.json?.password !== "secret"
        ? { status: 401, body: { error: "invalid password" } }
        : { body: { access_token: "token-1", expires_at: expires, account: "console" } },
    "GET /auth/me": (request) =>
      request.headers.authorization || request.headers.Authorization
        ? { body: { account: "console", expires_at: expires } }
        : { status: 401, body: { error: "unauthorized" } },
    "POST /auth/renew": (request) =>
      request.headers.authorization || request.headers.Authorization
        ? { body: { ok: true, authenticated: true, expires_at: new Date(Date.now() + DAY).toISOString() } }
        : { status: 401, body: { error: "unauthorized" } },
    "POST /auth/logout": { body: {} },
    "GET /setup/integrity": { body: { items: [] } },
    "GET /endpoints": { body: { items: options.endpoints ?? [localEndpoint()] } },
    "POST /stream/ticket": { body: { ticket: "ticket-1" } },
    "GET /proxy:/state/files": { body: { items: READY_FILES } },
    "GET /proxy:/state/files/identity.yaml": { body: { content: "name: Morph\n" } },
    "GET /proxy:/state/files/soul.md": { body: { content: "# Soul\n" } },
    "GET /proxy:/persona/identity": {
      body: { exists: true, identity: { name: "Morph", name_alts: [], creature: "", vibe: "", emoji: "", soul: "# Soul", extra: {} } },
    },
    "GET /proxy:/contacts/list": { body: { items: [] } },
    "GET /proxy:/topics": { body: { items: [] } },
    "GET /proxy:/topics/activity": { body: { topics: [] } },
    // The TODO page loads its tasks and the heartbeat's workflows on every visit.
    "GET /proxy:/todo/tasks": { body: { tasks: [] } },
    "GET /proxy:/heartbeat/workflows": { body: { items: [] } },
  };
}

function toRequest(raw: StubRequest): ApiRequest {
  const url = new URL(raw.url);
  let path = url.pathname.replace(/^\/api/, "") || "/";
  const query = url.searchParams;
  let endpoint: string | undefined;
  let uri: string | undefined;
  if (path === "/proxy" || path === "/proxy/download") {
    endpoint = query.get("endpoint") || "";
    uri = query.get("uri") || "";
  }
  let json: any = null;
  if (raw.body) {
    try {
      json = JSON.parse(raw.body);
    } catch {
      json = null;
    }
  }
  return { ...raw, path, query, endpoint, uri, json };
}

function keysFor(request: ApiRequest) {
  const method = request.method.toUpperCase();
  if (request.uri !== undefined) {
    const download = request.path === "/proxy/download" ? "/proxy/download:" : "/proxy:";
    const bare = request.uri.split("?")[0];
    return [`${method} ${download}${request.uri}`, `${method} ${download}${bare}`];
  }
  return [`${method} ${request.path}`];
}

/** Opens the console; `calls` records every API request in order. */
export async function openConsole(options: ConsoleOptions = {}): Promise<{ app: App; calls: ApiRequest[] }> {
  const calls: ApiRequest[] = [];
  const routes = { ...defaults(options), ...(options.api || {}) };
  // A bare "*" is a GET of any URL; each method needs its own catch-all.
  const network = Object.fromEntries(["GET", "POST", "PUT", "PATCH", "DELETE"].map((method) => [`${method} *`, answer]));
  const entry = options.shareProbe
    ? "./shareProbeConsole.tsx"
    : options.canvasProbe
    ? "./canvasProbeConsole.tsx"
    : options.popupProbe
    ? "./popupProbeConsole.tsx"
    : options.loginProbe
    ? "./loginProbeConsole.tsx"
    : options.cacheFiles
    ? "./cacheFilesConsole.tsx"
    : options.navPanel
    ? options.slowSlides
      ? "./navPanelSlowConsole.tsx"
      : "./navPanelConsole.tsx"
    : options.slowSlides
    ? "./slowSlidesConsole.tsx"
    : options.scrollProbe
      ? "./scrollProbeConsole.tsx"
      : options.barRooms
        ? options.glass
          ? "./glassBarRoomConsole.tsx"
          : "./barRoomConsole.tsx"
        : options.glass
          ? "./glassConsole.tsx"
          : "../App.tsx";
  const probe: Record<string, null> = options.canvasProbe
    ? { "morph.fixture.canvas.posted": null }
    : options.loginProbe
    ? { "morph.fixture.login": null, "morph.fixture.scans": null }
    : options.scrollProbe
      ? { "morph.fixture.scroll": null, "morph.fixture.saved": null }
      : options.barRooms
        ? { "morph.fixture.room": null }
        : options.popupProbe
          ? { "morph.fixture.popup": null, "morph.fixture.mode": null, "morph.fixture.slowExits": null }
          : options.navPanel
            ? { "morph.fixture.nav": null, ...(options.slowSlides ? { "morph.fixture.slide": null } : {}) }
            : options.slowSlides
              ? { "morph.fixture.slide": null }
              : {};
  if (options.platform === "android" || options.platform === "ios") {
    const app = await open(entry, {
      width: options.width ?? 390,
      height: options.height ?? 844,
      platform: options.platform,
      locale: options.locale ?? "en-US",
      colorScheme: options.colorScheme ?? null,
      safeArea: options.safeArea ?? null,
      storage: {
        [MOBILE_SERVER_KEY]: ORIGIN,
        [MOBILE_LOCATION_KEY]: options.location ?? "/",
        "quail-language": "en",
        ...(options.kv || {}),
      },
      host:
        options.host || options.slowSlides || options.scrollProbe || options.barRooms || options.navPanel || options.loginProbe || options.popupProbe || options.keyboard
          ? { handlers: { ...probe, ...(options.keyboard ? { "morph.keyboard.state": { physical: options.keyboard } } : {}), ...(options.host || {}) } }
          : null,
      clock: options.clock ? {} : null,
      network,
    });
    return { app, calls };
  }
  const app = await open(entry, {
    width: options.width ?? 1280,
    height: options.height ?? 800,
    // A desktop idiom; "web" would load host.js, which needs a browser page.
    platform: options.os ?? "linux",
    locale: options.locale ?? "en-US",
    colorScheme: options.colorScheme ?? null,
    safeArea: options.safeArea ?? null,
    reducedMotion: options.reducedMotion ?? false,
    clock: options.clock ? {} : null,
    modules: options.modules ?? null,
    host: {
      handlers: {
        "morph.boot": {
          runtime: options.runtime ?? "web",
          origin: options.origin ?? ORIGIN,
          basePath: "/",
          location: options.location ?? "/",
          kv: { "quail-language": "en", ...(options.kv || {}) },
          session: {},
          languages: ["en-US"],
          desktopVersion: options.runtime === "desktop" ? "0.0.0-test" : "",
          features: options.features ?? ["pickFile", "saveFile"],
          ...(options.boot || {}),
        },
        "morph.kv.set": null,
        "morph.history": null,
        "morph.history.back": null,
        "morph.title": null,
        "morph.dropHiddenFocus": null,
        "morph.themeColor": null,
        "morph.favicon": null,
        "morph.language": null,
        "morph.notify.state": "default",
        "morph.desktop.ready": null,
        ...probe,
        ...(options.host || {}),
      },
    },
    network,
  });
  return { app, calls };

  async function answer(raw: StubRequest): Promise<StubResponse> {
    const request = toRequest(raw);
    calls.push(request);
    for (const key of keysFor(request)) {
      const handler = routes[key];
      if (handler !== undefined) {
        return typeof handler === "function" ? await handler(request) : handler;
      }
    }
    const other = options.otherwise?.(request);
    if (other) return other;
    return { status: 404, body: { error: `no stub for ${keysFor(request).at(-1)}` } };
  }
}

/**
 * Every move of a popup's paper so far, in order, as a console opened with `popupProbe` reports it:
 * `below` (put out of sight under the window, where an opening starts; not after it slid out there),
 * `in` and `out` (its slides).
 */
export function popupMoves(app: App, name: string): string[] {
  return app.host
    .posts()
    .filter((post) => post.name === "morph.fixture.popup" && (post.data as any)?.name === name)
    .map((post) => String((post.data as any).move));
}

/** Every message a canvas page was sent so far, in order, as a console opened with `canvasProbe` reports it. */
export function canvasPosts(app: App): any[] {
  return app.host
    .posts()
    .filter((post) => post.name === "morph.fixture.canvas.posted")
    .map((post) => post.data);
}

/** A scroller's content start under its bar, as a console opened with `barRooms` reports it (components/frame/glassBar.tsx `BarRoomFrame`). */
export type BarRoomReport = { x: number; y: number; w: number; h: number; room: number };

/** What a console opened with `barRooms` reports of the scrollers under its bars. */
export function barRooms(app: App) {
  const posts = () => app.host.posts().filter((post) => post.name === "morph.fixture.room");
  let mark = 0;
  return {
    /** Forgets the reports so far (before going to another page). */
    mark() {
      mark = posts().length;
    },
    /** Every report since `mark()`, in order. */
    all(): BarRoomReport[] {
      return posts()
        .slice(mark)
        .map((post) => post.data as BarRoomReport);
    },
    /** The last report since `mark()` that is at least `minWidth` wide, `null` when there is none. */
    last(minWidth = 1): BarRoomReport | null {
      return this.all().filter((frame) => frame.w >= minWidth).at(-1) ?? null;
    },
  };
}

/** A moment of the phone navigation's panel, as a console opened with `navPanel` reports it (components/frame/MobileBottomNav.tsx `NavPanelMoment`). */
export type NavPanelReport = import("../components/frame/MobileBottomNav").NavPanelMoment & { still: boolean; t: number };

/** What a console opened with `navPanel` reports of the phone navigation's panel. */
export function navPanel(app: App) {
  const posts = () => app.host.posts().filter((post) => post.name === "morph.fixture.nav");
  let mark = 0;
  return {
    /** Forgets the reports so far. */
    mark() {
      mark = posts().length;
    },
    /** Every report since `mark()`, in order. */
    all(): NavPanelReport[] {
      return posts()
        .slice(mark)
        .map((post) => post.data as NavPanelReport);
    },
    /** Sends acts ahead, each `at` ms from now (tests/navPanelConsole.tsx). */
    play(acts: { at: number; up?: boolean; go?: string }[]) {
      return app.host.send("morph.fixture.nav.play", acts);
    },
    /** Where the panel is now. */
    now(): NavPanelReport {
      return posts().at(-1)!.data as NavPanelReport;
    },
  };
}

export interface LoginFrame {
  x: number;
  y: number;
  w: number;
  h: number;
}

/** What the page of a QR scan may say (lib/qrScannerPage.js), or anything else it should not. */
export type ScanSaid = { type: "ready" } | { type: "result"; text: unknown } | { type: "error"; code: string } | string;

/** A console opened with `loginProbe`: the login card's frames, and the QR scans (tests/loginProbeConsole.tsx). */
export function loginProbe(app: App) {
  const posts = (name: string) => app.host.posts().filter((post) => post.name === name);
  const frames = () => {
    const all: Record<string, LoginFrame> = {};
    for (const post of posts("morph.fixture.login")) {
      const { part, ...frame } = post.data as LoginFrame & { part: string };
      all[part] = frame;
    }
    return all;
  };
  return {
    /** The card's parts as last laid out, each in its parent, once every one of `parts` reported. */
    async frames(parts: string[]): Promise<Record<string, LoginFrame>> {
      await app.waitUntil(() => parts.every((part) => Boolean(frames()[part])));
      // Let a second layout pass (fonts) report too.
      await app.wait(100);
      return frames();
    },
    /** Speaks as the page of the newest scan (or of scan `scan`, from 0). */
    async say(message: ScanSaid, scan?: number) {
      await app.host.send("morph.fixture.scan.say", scan === undefined ? { message } : { message, scan });
    },
    /** Every scan so far: its state, what its page was told, and whether its web view was made. */
    async scans(): Promise<{ state: "open" | "done" | "closed"; told: string[]; attached: boolean }[]> {
      const before = posts("morph.fixture.scans").length;
      await app.host.send("morph.fixture.scans");
      await app.waitUntil(() => posts("morph.fixture.scans").length > before);
      const all = posts("morph.fixture.scans");
      return all[all.length - 1].data as never;
    },
  };
}

/** What a console opened with `scrollProbe` reports of its remembered scrollers (lib/scrollMemory.ts). */
export function scrollProbe(app: App) {
  const posts = (name: string) => app.host.posts().filter((post) => post.name === name);
  let mark = 0;
  return {
    /** Forgets the offsets reported so far: what `live` gives after is reported from now on. */
    mark() {
      mark = posts("morph.fixture.scroll").length;
    },
    /** An area's last reported offset since `mark()`, `null` when it reported none. */
    live(key: string): number | null {
      const own = posts("morph.fixture.scroll")
        .slice(mark)
        .map((post) => post.data as { key: string; y: number })
        .filter((data) => data.key === key);
      return own.length ? own[own.length - 1].y : null;
    },
    /** What is remembered now, by area. */
    async saved(): Promise<Record<string, { y: number; selection: string; anchor?: { id: string; offset: number } }>> {
      const before = posts("morph.fixture.saved").length;
      await app.host.send("morph.fixture.saved");
      await app.waitUntil(() => posts("morph.fixture.saved").length > before);
      const all = posts("morph.fixture.saved");
      return all[all.length - 1].data as never;
    },
  };
}

/**
 * Chooses Solo or Topics in the mode menu beside the page's title (components/chat/ChatModeMenu.tsx):
 * a menu on a desktop, the floating list on a phone. `words` is the choice's label ("Solo", "Topics").
 * A wide window in Solo mode has no mode menu (its dashboard and thread list have no head): there
 * Topics is chosen in Settings › General, and the chat page is opened again from the sidebar.
 */
export async function chooseChatMode(app: App, mode: "solo" | "topics", words = mode === "solo" ? "Solo" : "Topics") {
  if (mode === "topics" && app.count("id:sidebar") > 0 && app.count("id:chat-mode-menu-trigger") === 0) {
    await app.press("id:nav-settings");
    await app.waitFor("id:settings-section-general");
    await app.press("id:settings-section-general");
    await app.waitFor("id:settings-chat-mode-row");
    await app.press("id:settings-chat-mode-row");
    await app.waitFor(`id:settings-chat-mode-option-${mode}`);
    await app.press(`id:settings-chat-mode-option-${mode} >> text:${words}`);
    await app.press("id:settings-chat-modes >> label:Close");
    await app.waitFor("id:settings-chat-modes", { state: "gone" });
    await app.waitUntil(() => app.count("id:nav-chat >> text:Solo") === 0);
    await app.press("id:nav-chat");
    await app.waitFor("id:chat-topic-sidebar");
    return;
  }
  await app.waitFor("id:chat-mode-menu-trigger");
  await app.press("id:chat-mode-menu-trigger");
  const item = `role:menuitemradio[${words}]`;
  const row = `id:chat-mode-menu-popup-option-${mode}`;
  await app.waitUntil(() => app.count(item) + app.count(row) > 0);
  const choice = app.count(row) > 0 ? row : item;
  await app.press(app.count(row) > 0 ? `${row} >> text:${words}` : item);
  await app.waitFor(choice, { state: "gone" });
}

/** Goes on from Setup's appearance step (the theme and the font size), which asks the server nothing. */
export async function continueAppearance(app: App) {
  await app.waitFor("id:setup-stage-appearance");
  await app.press("id:setup-submit");
}
