// Everything that differs between the browser, the desktop app and the phone app: the `morph.*`
// host contract. On the web, host.js (beside App.tsx) answers it inside the page; in the desktop
// app the GPUI shell in desktop/nsh answers it natively; in the phone app, which has no embedding
// app, lib/mobileHost.ts answers it inside the app. Pages never touch any of them directly: they use
// the functions below, and only this file knows a host exists.
import { Buffer } from "buffer";
import { Clipboard, host, locale, openUrl, platform, signal } from "nsh";
import { cacheClear } from "./core/resource-cache.js";
import { encodeMultipartFormData } from "./core/relayE2E.js";
import {
  buildRedactedPairingRef,
  clearPairingTransport,
  consoleFetch,
  isMorphE2EURL,
  isRedactedPairingURI,
  parsePairingURI,
  parseRedactedPairingURI,
  redactPairingURI,
  syncPairingTransport,
} from "./e2eTransport";
import * as mobileHost from "./mobileHost";
import { type BrowserInfo, browserTarget, type DownloadTarget, nativeTarget, UNKNOWN_TARGET } from "./downloadTarget";
import { type ShellInfo, shellFromBoot } from "./updateTargets";

/** The phone app: a client of a console server elsewhere, whose address the user enters. */
const MOBILE = platform.os === "android" || platform.os === "ios";
const hostChannel: { call: (name: string, data?: unknown, options?: { timeout?: number }) => Promise<unknown>; on: (name: string, listener: (data: unknown) => void) => () => void } =
  MOBILE ? { call: (name, data) => mobileHost.call(name, data), on: mobileHost.on } : host;

/** What the host tells the app before it mounts. */
export interface Boot {
  /** `"web"` in a browser, `"desktop"` inside the desktop app, `"mobile"` in the phone app. */
  runtime: "web" | "desktop" | "mobile";
  /** The console server's origin, without a trailing slash (`http://127.0.0.1:9080`). */
  origin: string;
  /** Where the console is mounted on that origin: `"/"` or `"/console"`. */
  basePath: string;
  /** Where the app opened, below the base path: path, query and hash (`/chat?x=1`). */
  location: string;
  /** Saved values (`localStorage` on the web, a file in the desktop app). */
  kv: Record<string, string>;
  /** Values that last for this tab or window. */
  session: Record<string, string>;
  /** The user's languages, best first. */
  languages: string[];
  /**
   * The desktop app's version, `""` on the web and in the phone app: the desktop host's name for
   * its shell's version (`shell` below), kept for desktop builds that predate `shell`.
   */
  desktopVersion: string;
  /**
   * The installed native app the Console runs in (its shell), as that app built it: `version` and
   * `build` ("" when the host cannot tell, as without the phone app's native part). Absent on the
   * web, which has no shell, and from desktop hosts that report `desktopVersion` instead.
   */
  shell?: { version?: string; build?: string; store?: string } | null;
  /** What the host can do beyond the basics (see `hasFeature`). */
  features: string[];
  /** Whether the browser treats the page as a secure context; absent from older hosts. */
  secureContext?: boolean;
  /**
   * The desktop app's first launch: nothing says yet whether it uses its local core or a remote
   * server, and its host started neither (`awaitingConnectionChoice`). Absent everywhere else.
   */
  firstLaunchConnection?: boolean;
}

let config: Boot = {
  runtime: "web",
  origin: "",
  basePath: "/",
  location: "/",
  kv: {},
  session: {},
  languages: ["en"],
  desktopVersion: "",
  features: [],
};

let hosted = false;

/**
 * The desktop app's own console server (its local core) as its host reported it at boot: origin ""
 * when the app opened on a remote server and has not started the local core. A remote server the
 * user chose on the login page takes its place in `config` (`setServer`), and `useLocalServer`
 * brings it back.
 */
let hostServer: { origin: string; basePath: string; secureContext?: boolean } = { origin: "", basePath: "/" };
let retainedPairingURI = "";
let serverRevision = 0;
const serverSeq = signal(0);
const touchServer = () => serverSeq.set(++serverRevision);

function clearRetainedPairingSecret() {
  retainedPairingURI = "";
  if (mobileHost.PAIRING_SESSION_KEY in config.session) {
    sessionStore.removeItem(mobileHost.PAIRING_SESSION_KEY);
  }
  if (/^morph:\/\//i.test(config.kv[mobileHost.LAST_SERVER_KEY] || "")) {
    localStore.removeItem(mobileHost.LAST_SERVER_KEY);
  }
}

function activePairingURIForRef(redactedRef: string): string {
  const candidate = retainedPairingURI || config.session[mobileHost.PAIRING_SESSION_KEY] || "";
  const parsed = parsePairingURI(candidate);
  if (!parsed) return "";
  const parsedRef = buildRedactedPairingRef(parsed);
  if (parsedRef === redactedRef) return parsed.uri;
  const target = parseRedactedPairingURI(redactedRef);
  if (target && !target.serverID && redactPairingURI(parsed.uri) === redactPairingURI(target.uri)) {
    return parsed.uri;
  }
  return "";
}

export type ResolvedPairingInput =
  | { kind: "full"; fullURI: string; redactedRef: string }
  | { kind: "redacted_missing" }
  | { kind: "not_pairing" };

/**
 * Classifies a user-entered or saved server string for `morph://connect` pairing:
 * - `"full"`: a full pairing URI, or a redacted reference matching the active in-memory/session secret.
 * - `"redacted_missing"`: a redacted `k=***` pairing URI whose secret key is not retained in memory/session.
 * - `"not_pairing"`: anything else (e.g. an `http(s)://` address or malformed text).
 */
export function resolvePairingInput(raw: string): ResolvedPairingInput {
  const text = String(raw || "").trim();
  if (!/^morph:\/\//i.test(text)) return { kind: "not_pairing" };
  const full = parsePairingURI(text);
  if (full) {
    return { kind: "full", fullURI: full.uri, redactedRef: buildRedactedPairingRef(full) };
  }
  const redacted = parseRedactedPairingURI(text);
  if (redacted) {
    const active = activePairingURIForRef(redacted.uri);
    if (active) {
      return { kind: "full", fullURI: active, redactedRef: buildRedactedPairingRef(active) };
    }
    return { kind: "redacted_missing" };
  }
  if (/([?&]k=)\*+(?=&|#|$)/i.test(text)) {
    return { kind: "redacted_missing" };
  }
  return { kind: "not_pairing" };
}

/** A saved server address as the place the Console talks to (`origin`, `basePath`, `secureContext`). */
function serverConfig(server: { origin: string; basePath: string; e2e?: boolean }): Partial<Boot> {
  // On a phone only HTTPS (or an end-to-end encrypted morph://connect session) is encrypted; on
  // the desktop a loopback HTTP origin is an SSH tunnel on this computer, which InsecureBanner
  // works out from `origin()` when `secureContext` is unset.
  return {
    origin: server.origin,
    basePath: server.basePath,
    secureContext: server.e2e ? true : config.runtime === "mobile" ? server.origin.startsWith("https:") : undefined,
  };
}

/** Reads the host's boot data; App.tsx mounts after it. Without a host (tests), defaults stay. */
export async function boot(overrides: Partial<Boot> = {}) {
  try {
    const answer = (await hostChannel.call("morph.boot")) as Partial<Boot>;
    config = { ...config, ...answer };
    hosted = true;
  } catch (error) {
    // `nsh test` without a host, or a host that does not speak morph.*: start empty.
    console.warn("no morph host; starting with defaults:", (error as Error)?.message || error);
    config = { ...config, languages: [locale()] };
  }
  config = { ...config, ...overrides };
  retainedPairingURI = "";
  hostServer = { origin: config.origin, basePath: config.basePath, secureContext: config.secureContext };
  if (/^morph:\/\//i.test(config.kv[mobileHost.LAST_SERVER_KEY] || "")) {
    localStore.removeItem(mobileHost.LAST_SERVER_KEY);
  }
  // The desktop app on a remote server the user chose: the Console talks to that one.
  if (config.runtime === "desktop" || config.runtime === "mobile") {
    const rawSaved = config.kv[mobileHost.SERVER_KEY] || "";
    const remote = mobileHost.parseServer(rawSaved);
    if (remote) {
      if (config.runtime === "desktop") config = { ...config, ...serverConfig(remote) };
      if (remote.e2e) {
        if (remote.fullURI) {
          // Migrate any legacy full URI out of persistent kv immediately into session-only memory.
          retainedPairingURI = remote.fullURI;
          sessionStore.setItem(mobileHost.PAIRING_SESSION_KEY, remote.fullURI);
          localStore.setItem(mobileHost.SERVER_KEY, remote.address);
        } else {
          const fromSession = activePairingURIForRef(remote.address);
          retainedPairingURI = fromSession;
        }
        syncPairingTransport(retainedPairingURI);
      } else {
        clearRetainedPairingSecret();
        clearPairingTransport();
      }
    } else {
      clearRetainedPairingSecret();
      clearPairingTransport();
    }
  } else {
    clearRetainedPairingSecret();
    clearPairingTransport();
  }
  touchServer();
  if (hosted) {
    hostChannel.on("morph.kv", (change: unknown) => {
      const { key, value } = (change || {}) as { key?: string; value?: string | null };
      if (!key) return;
      if (value === null || value === undefined) delete config.kv[key];
      else config.kv[key] = value;
      if (key === mobileHost.SERVER_KEY) touchServer();
      for (const listener of kvListeners) listener(key);
    });
    hostChannel.on("morph.activity", () => {
      for (const listener of activityListeners) listener();
    });
  }
}

export const runtime = () => config.runtime;
export const isDesktop = () => config.runtime === "desktop";
/** The phone app, which reaches a console server at the address the user entered. */
export const isMobile = () => config.runtime === "mobile";
/**
 * The shell the Console runs in (the desktop app, the Android app, the iOS app) and its version as
 * its host reports it, or null in a browser. Never the console server's version: a host that
 * cannot tell leaves the version "".
 */
export const shellInfo = (): ShellInfo | null =>
  shellFromBoot({ runtime: config.runtime, os: platform.os, shell: config.shell, desktopVersion: config.desktopVersion });
/**
 * A web browser: the web runtime with no shell of ours around it (not the desktop app, not the
 * phone app). A browser on a small screen is still a browser; lib/shell's `isMobile` is the layout.
 */
export const isBrowser = () => !MOBILE && config.runtime === "web" && shellInfo() === null;
export const languages = () => config.languages;
export const initialLocation = () => config.location || "/";
export const basePath = () => {
  void serverSeq();
  return config.basePath || "/";
};
export const origin = () => {
  void serverSeq();
  return config.origin;
};
/** The browser's `isSecureContext`, or null when the host did not report it. */
export const secureContext = (): boolean | null => {
  void serverSeq();
  return typeof config.secureContext === "boolean" ? config.secureContext : null;
};
/** Whether the host offers an optional feature: `remoteServer` (the desktop app can open on a remote server), `notifications`, `pickDirectory`, `checkUpdate`, `restart`, `quit`, `saveFile`, `pickFile`, `voiceRecord`, `voicePreview`, `backgroundTaskNotifications`, `shareTarget`, `fileDrop`, `filePaste`, `pasteIntent`, `vmStats`. */
export const hasFeature = (name: string) => config.features.includes(name);

/* ---------- the hardware keyboard (phone app) ---------- */

export type PhysicalKeyboard = mobileHost.PhysicalKeyboard;
/**
 * Whether a hardware keyboard is connected to the phone or tablet the phone app runs on, as its
 * native part says (a signal: it follows a keyboard connected or taken away, and is asked again
 * when the app comes back to the front). "unknown" where no native part tells: a browser and the
 * desktop app, which never need it (lib/shortcutPolicy.ts), an APK without the native part, iOS.
 */
export const physicalKeyboard = (): PhysicalKeyboard => (MOBILE ? mobileHost.physicalKeyboard() : "unknown");

/* ---------- why a connection failed (phone app) ---------- */

/**
 * Why nothing answered at `url`, from a host that can tell the kinds of failure apart (the Android
 * app's native part, which tries the address once itself): its answer for
 * lib/core/request-error.js `connectionDiagnosis`, or null where no host tells (a browser, the
 * desktop app, iOS, an APK without the native part).
 */
export const diagnoseConnection = (url: string): Promise<unknown> =>
  MOBILE && !isMorphE2EURL(url) ? mobileHost.diagnoseConnection(url) : Promise.resolve(null);

/* ---------- a trusted device's key (phone app; lib/deviceTrust.ts) ---------- */

export const trustSupported = (): Promise<boolean> => (MOBILE ? mobileHost.trustSupported() : Promise.resolve(false));
export const trustEnroll = (server: string): Promise<string | null> => (MOBILE ? mobileHost.trustEnroll(server) : Promise.resolve(null));
export const trustSign = (server: string, message: string, words: { title: string; subtitle: string }) =>
  MOBILE ? mobileHost.trustSign(server, message, words) : Promise.resolve({ error: "unavailable" as mobileHost.TrustRefusal });
export const trustForget = (server: string): Promise<void> => (MOBILE ? mobileHost.trustForget(server) : Promise.resolve());

/* ---------- the server (phone app) ---------- */

/**
 * The console server's address the user entered: the one the phone app talks to (`""` before the
 * user entered one), or the remote server the desktop app talks to instead of its own local core
 * (`""` on the local core).
 */
export const serverAddress = () => {
  void serverSeq();
  return isMobile() || isDesktop() ? (mobileHost.parseServer(config.kv[mobileHost.SERVER_KEY] || "")?.address ?? "") : "";
};

/**
 * The address a server address field starts from: the saved server, else the remote server last
 * connected to, which is kept when the app goes back to its local core or chooses again.
 */
export const lastServerAddress = () => {
  const current = serverAddress();
  if (current || !(isMobile() || isDesktop())) {
    if (isRedactedPairingURI(current)) {
      return activePairingURIForRef(current) ? redactPairingURI(current) : "";
    }
    return current;
  }
  const savedLast = mobileHost.parseServer(config.kv[mobileHost.LAST_SERVER_KEY] || "");
  if (!savedLast || savedLast.e2e) return "";
  return savedLast.address;
};

/** Forgets the saved server, keeping a non-secret plain address as the one last connected to and clearing any retained pairing secret. */
function forgetServer() {
  const current = mobileHost.parseServer(config.kv[mobileHost.SERVER_KEY] || "");
  clearRetainedPairingSecret();
  if (current && !current.e2e) {
    localStore.setItem(mobileHost.LAST_SERVER_KEY, current.address);
  }
  localStore.removeItem(mobileHost.SERVER_KEY);
}

/**
 * Whether the user may choose the console server on the login page: the phone app (it has no server
 * of its own), and the desktop app whose host can open on a remote server (`remoteServer`), which
 * then chooses between its local core and a remote server.
 */
export const canChooseServer = () => isMobile() || (isDesktop() && hasFeature("remoteServer"));

/** Setup's first step went back to the connection choice, and no place is chosen yet. */
const choosingAgain = signal(false);

/**
 * The desktop app's first launch, with the choice between its local core and a remote server
 * still to make (pages/login/ConnectionChoicePage.tsx): its host said so and started no local
 * core, and no remote server is saved. Over once a remote server is saved (`setServer`); choosing
 * the local core (`useLocalServer`) has the host start it and open the app again without the mark.
 * Also the choice made again from Setup's first step (`reopenConnectionChoice`), until a place is
 * chosen.
 */
export const awaitingConnectionChoice = () => {
  void serverSeq();
  if (!isDesktop() || serverAddress() !== "") return false;
  return choosingAgain() || (config.firstLaunchConnection === true && !hostServer.origin);
};

/** Whether Setup's first step leads back to the connection choice: the desktop app that can open on a remote server. */
export const canReopenConnectionChoice = () => isDesktop() && hasFeature("remoteServer");

/**
 * Where the app connects is chosen again, from Setup's first step (docs/console/onboarding.md): the
 * remote server is forgotten and the Console points at the desktop app's local core as the host
 * started it (or at none, when it opened on the remote server, and in the phone app). The caller
 * re-reads `origin()` (`configureApiBase`), drops a remote server's session and opens the choice or
 * the Remote server page. A local core that runs keeps running.
 */
export function reopenConnectionChoice() {
  cacheClear();
  clearPairingTransport();
  forgetServer();
  config = { ...config, origin: hostServer.origin, basePath: hostServer.basePath, secureContext: hostServer.secureContext };
  choosingAgain.set(true);
  touchServer();
}

/** The desktop app talks to a remote server, not to its own local core. */
export const onRemoteServer = () => isDesktop() && serverAddress() !== "";

/**
 * Points the app at another console server: saves the address and changes `origin()` and
 * `basePath()`. The caller re-reads them (`configureApiBase`) and drops the old server's session.
 * Returns the address as saved, or null when `raw` is no http(s) address. The desktop app opens on
 * it from then on, without starting its local core.
 */
export function setServer(raw: string): string | null {
  const pairing = resolvePairingInput(raw);
  if (pairing.kind === "redacted_missing") return null;
  const effectiveRaw = pairing.kind === "full" ? pairing.fullURI : raw;
  const server = mobileHost.parseServer(effectiveRaw);
  if (!server || (server.e2e && !server.fullURI)) return null;
  // Another server's answers are not this one's.
  cacheClear();
  if (server.e2e && server.fullURI) {
    retainedPairingURI = server.fullURI;
    sessionStore.setItem(mobileHost.PAIRING_SESSION_KEY, server.fullURI);
    syncPairingTransport(server.fullURI);
    config = { ...config, ...serverConfig(server) };
    // Persist ONLY the non-secret redacted reference; never store pairing URIs in LAST_SERVER_KEY.
    localStore.setItem(mobileHost.SERVER_KEY, server.address);
    if (/^morph:\/\//i.test(config.kv[mobileHost.LAST_SERVER_KEY] || "")) {
      localStore.removeItem(mobileHost.LAST_SERVER_KEY);
    }
  } else {
    clearRetainedPairingSecret();
    clearPairingTransport();
    config = { ...config, ...serverConfig(server) };
    localStore.setItem(mobileHost.SERVER_KEY, server.address);
    localStore.setItem(mobileHost.LAST_SERVER_KEY, server.address);
  }
  choosingAgain.set(false);
  touchServer();
  return server.address;
}

/**
 * Points the desktop app back at its own local core and forgets the remote server. `"here"`: the
 * local core runs, and `origin()` and `basePath()` are its own again (the caller re-reads them and
 * drops the remote server's session, as after `setServer`). `"starting"`: the app opened on the
 * remote server, so the local core is not running; the host starts it and opens the app again on it.
 */
export async function useLocalServer(): Promise<"here" | "starting"> {
  cacheClear();
  clearPairingTransport();
  forgetServer();
  choosingAgain.set(false);
  if (hostServer.origin) {
    config = { ...config, origin: hostServer.origin, basePath: hostServer.basePath, secureContext: hostServer.secureContext };
    touchServer();
    return "here";
  }
  touchServer();
  await hostChannel.call("morph.desktop.useLocal", {});
  return "starting";
}

/* ---------- saved values ---------- */

const kvListeners = new Set<(key: string) => void>();
/** Hears values another tab or window changed. */
export function onKvChange(listener: (key: string) => void) {
  kvListeners.add(listener);
  return () => {
    kvListeners.delete(listener);
  };
}

const activityListeners = new Set<() => void>();
/** Hears explicit user input reported by the host (e.g. web keyboard/pointer/wheel events). */
export function onUserActivity(listener: () => void) {
  activityListeners.add(listener);
  return () => {
    activityListeners.delete(listener);
  };
}

function persist(area: "local" | "session", key: string, value: string | null) {
  if (!hosted) return;
  void hostChannel.call("morph.kv.set", { area, key, value }).catch((error: Error) => {
    console.warn("could not save", key, error?.message);
  });
}

/** A synchronous store, written through to the host: the same shape as `localStorage`. */
function store(area: "local" | "session", values: () => Record<string, string>) {
  return {
    getItem: (key: string): string | null => values()[key] ?? null,
    setItem(key: string, value: string) {
      values()[key] = String(value);
      persist(area, key, String(value));
    },
    removeItem(key: string) {
      delete values()[key];
      persist(area, key, null);
    },
    keys: () => Object.keys(values()),
  };
}
/** What `localStorage` was to the Vue console. */
export const localStore = store("local", () => config.kv);
/** What `sessionStorage` was to the Vue console. */
export const sessionStore = store("session", () => config.session);

/* ---------- this client, as a device ---------- */

const DEVICE_ID_KEY = "morph-console-device-id";

/** What this client is, of the kinds the console tells apart in its list of devices. */
export type DevicePlatform = "web" | "desktop" | "android" | "ios";

/**
 * What this client says of itself when it logs in, so the console lists it as one device however
 * often it logs in (Settings, Devices). `id` is made once and kept with the saved values: it names
 * this install and proves nothing, a login still needs the password.
 */
export function deviceIdentity(): { id: string; name: string; platform: DevicePlatform } {
  let id = localStore.getItem(DEVICE_ID_KEY) || "";
  if (!/^[0-9a-f]{32}$/.test(id)) {
    const bytes = new Uint8Array(16);
    const random = (globalThis as { crypto?: { getRandomValues?: (into: Uint8Array) => void } }).crypto;
    if (typeof random?.getRandomValues === "function") random.getRandomValues(bytes);
    else for (let at = 0; at < bytes.length; at++) bytes[at] = Math.floor(Math.random() * 256);
    id = Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
    localStore.setItem(DEVICE_ID_KEY, id);
  }
  const os = platform.os;
  const kind: DevicePlatform = os === "android" || os === "ios" ? os : isDesktop() ? "desktop" : "web";
  return { id, name: "", platform: kind };
}

/* ---------- the address bar and the window ---------- */

/** Changes the address bar on the web; the desktop app keeps the location for its next launch. */
export function writeHistory(op: "push" | "replace", url: string) {
  if (hosted) void hostChannel.call("morph.history", { op, url }).catch(() => {});
}
/** Steps the browser tab's history back, as its back button does: heard as `onHistoryPop`. Only a browser has one. */
export function stepHistoryBack() {
  if (isBrowser()) void hostChannel.call("morph.history.back").catch(() => {});
}
/** Hears the browser's back and forward buttons. */
export function onHistoryPop(listener: (location: string) => void) {
  if (!hosted) return () => {};
  return hostChannel.on("morph.pop", (data: unknown) => listener(String((data as { location?: string })?.location || "/")));
}

/**
 * Whether the app keeps the run's history itself (the phone apps: no browser keeps one there).
 * False on the web and the desktop, whose back buttons are the browser's.
 */
export const OWN_HISTORY = MOBILE;
/** Goes back a place in the phone app's history; the router hears it as `onHistoryPop`. False when it cannot. */
export function goBack(): boolean {
  return MOBILE ? mobileHost.goBack() : false;
}
/** Where `goBack` would go (path, query and hash), or "" when it cannot. */
export const previousLocation = () => (MOBILE ? mobileHost.previousEntry() : "");

/**
 * Takes the keyboard's focus off what is hidden from assistive technology (a pane going out). Only
 * a browser keeps it on a control there; a text field's focus goes with `Keyboard.dismiss`.
 */
export function dropHiddenFocus() {
  if (isBrowser()) void hostChannel.call("morph.dropHiddenFocus").catch(() => {});
}

/** The web page's own title, as the build writes it into index.html (scripts/build-web.sh). */
export const APP_TITLE = "Mistermorph Console";
/** The browser tab's title, or the desktop app's window title; the phone app has none. */
export function setDocumentTitle(title: string) {
  if (hosted) void hostChannel.call("morph.title", { title }).catch(() => {});
}
/** The colour the browser draws around the page (its `theme-color`): the bars' own, in the theme shown, and that theme's id. */
export function setThemeColor(color: string, theme: string) {
  // An opaque token reads as #rrggbbff: the meta takes the plain six digits.
  const plain = /^#[0-9a-f]{6}ff$/i.test(color) ? color.slice(0, 7) : color;
  // `theme` has the host give the page under the app that theme's own colours too.
  if (hosted) void hostChannel.call("morph.themeColor", { color: plain, theme }).catch(() => {});
}
/**
 * The browser tab's icon: the image at `url` (a profile image), drawn small and round by the page, or
 * the app icon for "". Only the web has one; the desktop and phone apps keep their own icons.
 */
export function setFavicon(url: string) {
  if (hasFavicon()) void hostChannel.call("morph.favicon", { url }).catch(() => {});
}
/** Whether `setFavicon` changes anything here: the web only. */
export const hasFavicon = () => hosted && config.runtime === "web";
export function setDocumentLanguage(language: string) {
  if (hosted) void hostChannel.call("morph.language", { language }).catch(() => {});
}

let visible = true;
let focused = true;
const visibilityListeners = new Set<() => void>();
/** Whether the page or window is shown and has focus (for notifications and polling). */
export const isVisible = () => visible;
export const hasFocus = () => focused;
/** A desktop may have missed a focus event. Check the window itself before acknowledging a reply. */
export const canReadLiveWindowAttention = () => isDesktop() && hasFeature("windowAttention");
export async function readLiveWindowAttention(): Promise<{ visible: boolean; focused: boolean } | null> {
  try {
    const reading = (await hostChannel.call("morph.visibility.get", {}, { timeout: 1000 })) as { visible?: unknown; focused?: unknown } | null;
    if (typeof reading?.visible === "boolean" && typeof reading.focused === "boolean") {
      return { visible: reading.visible, focused: reading.focused };
    }
  } catch {
    // Without a reliable answer, leave the reply unread and try again on the next look.
  }
  return null;
}
export function onVisibilityChange(listener: () => void) {
  visibilityListeners.add(listener);
  return () => {
    visibilityListeners.delete(listener);
  };
}
export function startVisibilityTracking() {
  if (!hosted) return;
  hostChannel.on("morph.visibility", (data: unknown) => {
    const next = (data || {}) as { visible?: boolean; focused?: boolean };
    visible = next.visible !== false;
    focused = next.focused !== false;
    for (const listener of visibilityListeners) listener();
  });
}

/* ---------- links, clipboard, notifications ---------- */

/** Opens `url` outside the app: a new tab on the web, the system's browser on the desktop. */
export function openExternal(url: string) {
  void openUrl(url).catch((error: Error) => console.warn("could not open", url, error?.message));
}

export async function copyText(text: string) {
  await Clipboard.writeText(text);
}

export type NotificationPermission = "granted" | "denied" | "default" | "unsupported";

export async function notificationPermission(): Promise<NotificationPermission> {
  if (!hosted) return "unsupported";
  try {
    return (await hostChannel.call("morph.notify.state")) as NotificationPermission;
  } catch {
    return "unsupported";
  }
}
export async function requestNotificationPermission(): Promise<NotificationPermission> {
  if (!hosted) return "unsupported";
  return (await hostChannel.call("morph.notify.request", {}, { timeout: 0 })) as NotificationPermission;
}
export async function showNotification(options: { id: string; title: string; body: string; tag?: string }) {
  if (!hosted) return;
  await hostChannel.call("morph.notify.show", options);
}
/**
 * The phone app's background task notifications (`hasFeature("backgroundTaskNotifications")`):
 * the native part tells of finished tasks while the app is away, from the console server's
 * recent completions, with this session and these texts. An empty token stops it.
 */
export async function configureBackgroundTaskNotifications(settings: {
  api: string;
  token: string;
  texts: { untitled: string; done: string; failed: string; channel: string };
}) {
  if (!hosted || !hasFeature("backgroundTaskNotifications")) return;
  // Background TaskNotifier runs outside JS without the E2EE multiplexer: never hand it morph.e2e.
  const safe = isMorphE2EURL(settings.api) ? { ...settings, api: "", token: "" } : settings;
  await hostChannel.call("morph.notify.configure", safe);
}
/** The topic of the background task notification pressed last, once; "" when none. */
export async function takeOpenedNotification(): Promise<string> {
  if (!hosted || !hasFeature("backgroundTaskNotifications")) return "";
  const opened = (await hostChannel.call("morph.notify.take")) as { topic_id?: string } | null;
  return String(opened?.topic_id || "").trim();
}
/** Hears that a pressed background task notification brought the app back. */
export function onNotificationOpened(listener: () => void) {
  if (!hosted || !hasFeature("backgroundTaskNotifications")) return () => {};
  return hostChannel.on("morph.notify.opened", () => listener());
}
/**
 * Hears pasted images the phone app's runtime could not hand over (`morph.paste.refused`, the
 * Android native part's patched InputBox): too large to read (one image, or the paste's images
 * together), or unreadable (an expired grant, a
 * failing provider). `count` of them, in the paste the user just made; nothing else of them is told.
 */
export function onPasteRefused(listener: (refused: { reason: "too_large" | "batch_too_large" | "unreadable"; count: number }) => void) {
  if (!hosted) return () => {};
  return hostChannel.on("morph.paste.refused", (data: unknown) => {
    const reason = String((data as { reason?: unknown } | null)?.reason || "");
    const count = Math.max(0, Math.floor(Number((data as { count?: unknown } | null)?.count) || 0));
    if ((reason === "too_large" || reason === "batch_too_large" || reason === "unreadable") && count > 0) listener({ reason, count });
  });
}
/** What marks a paste among its `file:` URLs, before its id (host.js `watchPastes`). */
const PASTE_MARK = "file:#morph-paste-";

/**
 * The id the browser's page gave a paste as the user made it, which came with it; "" for a paste
 * without one (every app but the browser's hands a paste over as it is made, with its bytes).
 */
export function pasteID(uris: string[]): string {
  return !MOBILE && config.runtime === "web" && uris[0]?.startsWith(PASTE_MARK) ? uris[0].slice(PASTE_MARK.length) : "";
}

/**
 * Hears a paste with files being made in the browser's page, in any field (`morph.paste.start`),
 * before its bytes are read, and that its reads ended (`morph.paste.end`), after the paste was handed
 * to a field's `onPaste` if it ever is.
 */
export function onPasteMade(listener: { start: (id: string) => void; end: (id: string) => void }) {
  if (!hosted) return () => {};
  const id = (data: unknown) => String((data as { id?: unknown } | null)?.id || "");
  const stops = [
    hostChannel.on("morph.paste.start", (data: unknown) => id(data) && listener.start(id(data))),
    hostChannel.on("morph.paste.end", (data: unknown) => id(data) && listener.end(id(data))),
  ];
  return () => stops.forEach((stop) => stop());
}
/**
 * Hears that the key being pressed in the browser's page is already someone else's (host.js
 * `watchTakenKeys`), before a shortcut of the app that has that key acts.
 */
export function onKeyTaken(listener: () => void) {
  if (!hosted) return () => {};
  return hostChannel.on("morph.key.taken", () => listener());
}
/** Hears a press on a notification this app showed: its `id`. */
export function onNotificationPress(listener: (id: string) => void) {
  if (!hosted) return () => {};
  return hostChannel.on("morph.notify.press", (data: unknown) => listener(String((data as { id?: string })?.id || "")));
}

/* ---------- voice recording ---------- */

/**
 * The host's microphone (feature "voiceRecord"): nsh records no audio on the web and the phone, and
 * the desktop app's window recognizes no speech, so their hosts record (the page with
 * MediaRecorder, the desktop app with the system's recorder, the Android app with its native part:
 * lib/mobileHost.ts) and keep the recording as a file to upload to the agent's /voice/transcribe.
 * Elsewhere voice input uses nsh's Speech instead.
 */
export const voiceRecording = {
  available: () => hosted && hasFeature("voiceRecord"),
  /** Whether the host shows the words while it records (feature "voicePreview", the browser's). */
  previews: () => hasFeature("voicePreview"),
  /** Why the host cannot record: "" when it can, "insecure" or "unsupported" (a browser), "recorder" (no recorder program), "no_mic" (a phone without a microphone). */
  async support(): Promise<string> {
    return String((await hostChannel.call("morph.voice.support", {})) ?? "unsupported");
  },
  /**
   * Opens the microphone (asking for it first); `error` is the browser's error name when it cannot,
   * or the phone's `permission-denied` (asked again next time), `permission-blocked` (only the
   * system's Settings can allow it), `no_mic`, `busy` or `cancelled` (the app left the foreground).
   * `echoCancelled`: the host takes what its own speaker plays out of this recording (browsers, and
   * Android's source for calls). A host that says nothing records the speaker too (the desktop app).
   * `level`: the host also says how loud the microphone is (`onLevel`). `levelOnly`: the recording is
   * there for nothing else and is thrown away, so its silence says nothing about the microphone (the
   * Android app judges its sources by the others: android/src/.../DeafSource.java). `pitch`: each
   * level comes with the pitch of the voice in it, and twice as often (feature "voicePitch").
   */
  async start(options: { preview: boolean; lang: string; level?: boolean; levelOnly?: boolean; pitch?: boolean }): Promise<{ ok: boolean; echoCancelled?: boolean; error?: string; message?: string }> {
    return ((await hostChannel.call("morph.voice.start", options, { timeout: 0 })) ?? { ok: false, error: "failed" }) as {
      ok: boolean;
      echoCancelled?: boolean;
      error?: string;
      message?: string;
    };
  },
  /** Stops and returns the recording as a picked file, or null when nothing was recorded. */
  async stop(): Promise<PickedFile | null> {
    return ((await hostChannel.call("morph.voice.stop", {}, { timeout: 0 })) ?? null) as PickedFile | null;
  },
  cancel() {
    void hostChannel.call("morph.voice.cancel", {}).catch(() => {});
  },
  /** Whether the host says how loud the microphone is while it records (feature "voiceLevel"). */
  levels: () => hasFeature("voiceLevel"),
  /** Whether the host also says the pitch of the voice with each level (feature "voicePitch"). */
  pitches: () => hasFeature("voiceLevel") && hasFeature("voicePitch"),
  /**
   * How loud the microphone is, while a recording started with `level: true` runs: the largest
   * sample of about the last tenth of a second, 0 (silence) to 1 (full scale), about ten times a
   * second. A voice conversation hears from it when the person began and stopped speaking. With
   * `pitch: true` it comes about twenty times a second, and `pitch` is the pitch of the voice in
   * it in Hz, 0 where there is none (silence, breath, noise); undefined from a host that tells no pitch.
   */
  onLevel(listener: (level: number, pitch?: number) => void) {
    if (!hosted) return () => {};
    return hostChannel.on("morph.voice.level", (data: unknown) => {
      const told = (data || {}) as { level?: number; pitch?: number };
      const pitch = Number(told.pitch);
      listener(Number(told.level) || 0, told.pitch === undefined || !Number.isFinite(pitch) ? undefined : Math.max(0, pitch));
    });
  },
  /** The live preview of the words while recording, where the browser recognizes speech. */
  onPreview(listener: (text: string) => void) {
    return hostChannel.on("morph.voice.preview", (data: unknown) => listener(String((data as { text?: string })?.text || "")));
  },
  /**
   * Hears the host end a recording (or its upload) by itself, having let go of the microphone and
   * the file: `reason` "background" (the phone app left the foreground) or "error" (the recorder
   * failed, `message` says how). The web page and the desktop app never do.
   */
  onEnded(listener: (ended: { reason: string; message: string }) => void) {
    if (!hosted) return () => {};
    return hostChannel.on("morph.voice.ended", (data: unknown) => {
      const ended = (data || {}) as { reason?: string; message?: string };
      listener({ reason: String(ended.reason || ""), message: String(ended.message || "") });
    });
  },
};

/* ---------- audio playback ---------- */

/**
 * The host's speaker, for a voice conversation's replies (feature "audioPlay"). One clip plays at
 * a time: `play` answers when its clip ended, was stopped (`stop`) or could not be played.
 */
export const audioPlayback = {
  available: () => hosted && hasFeature("audioPlay"),
  /** Plays a clip: `data` is the file's bytes in base64 (WAV, or what `type` names). */
  async play(clip: { data: string; type: string }): Promise<{ ok: boolean; error?: string }> {
    return ((await hostChannel.call("morph.audio.play", clip, { timeout: 0 })) ?? { ok: false, error: "failed" }) as { ok: boolean; error?: string };
  },
  /** Stops the clip that plays; its `play` answers. */
  stop() {
    void hostChannel.call("morph.audio.stop", {}).catch(() => {});
  },
};

/* ---------- files ---------- */

/**
 * A file the user picked. Its bytes stay in the host (a browser cannot pass a `File` over the
 * host's JSON channel); upload it with `uploadFile`. `preview` is a URL an `Image` can show (an
 * image's), or "". The host owns it: it stays valid until `releaseFile`, which revokes it, and the
 * app never revokes it itself.
 */
export interface PickedFile {
  id: string;
  name: string;
  size: number;
  type: string;
  preview: string;
  /** The name to upload it under when it is not its own (a pasted image named after its bytes). */
  uploadName?: string;
  /**
   * A file another app shared that the host could not keep, told by name: why (`too_large`,
   * `unreadable`, `too_many`, `no_space`). It has no bytes: it is never uploaded.
   */
  refused?: string;
  /**
   * A file another app shared (`pendingShares`). The host keeps it over a restart of the app, and
   * until it is released: only a file that was sent, removed or discarded is given back, never one
   * that was merely uploaded, so a share that was not sent yet can be attached again.
   */
  shared?: boolean;
}

export interface UploadTarget {
  url: string;
  /** Send the file under this name instead of its own (desktop hosts with `filePaste`). */
  name?: string;
  method?: string;
  headers?: Record<string, string>;
  /** Send as multipart form data under this field name; without it the body is the file. */
  field?: string;
  /** Extra form fields, with `field`. */
  fields?: Record<string, string>;
  /**
   * Send the picked image cropped, scaled and re-encoded instead of the file itself (a profile image
   * must be image/webp): the crop in the image's pixels, the size to draw it at, the type and
   * quality to encode. The host does it, since the app cannot read the file's pixels.
   */
  image?: {
    crop: { sx: number; sy: number; sw: number; sh: number };
    width: number;
    height: number;
    type: string;
    quality: number;
  };
}
export interface UploadResult {
  ok: boolean;
  status: number;
  statusText: string;
  body: string;
}

/**
 * Where a pick comes from: `"gallery"` is the system's photo picker (images only), `"files"` the
 * system's document picker (files of any type). Without one the host shows its usual picker: the
 * desktop app's open dialog, the browser's file input.
 */
export type PickSource = "gallery" | "files";

export interface PickOptions {
  /** The browser input's `accept`; `source: "gallery"` defaults it to images. */
  accept?: string;
  multiple?: boolean;
  source?: PickSource;
}

/** What `pickFiles` asks the host for: a gallery pick offers images only, a files pick any file. */
export function pickRequest(options: PickOptions = {}): PickOptions {
  const request: PickOptions = { ...options };
  if (options.source === "gallery") request.accept = options.accept || "image/*";
  else if (options.source === "files") request.accept = options.accept ?? "";
  return request;
}

/** The host's picker: the files the user picked, `[]` when they cancel. */
export async function pickFiles(options: PickOptions = {}): Promise<PickedFile[]> {
  const picked = await hostChannel.call("morph.file.pick", pickRequest(options), { timeout: 0 });
  return Array.isArray(picked) ? (picked as PickedFile[]) : [];
}

/**
 * What the host made of a drop from the file manager (`morph.file.drop`). It looks at every entry
 * before any is used: `ok` with the files in the order they were dropped, held by the host as
 * picked files are (upload them with `uploadFile`, give back the unused with `releaseFile`), and
 * the one directory's path on this machine, or "". Else nothing of the drop is used and nothing is
 * held: `reason` is `invalid` (not a local path), `unreadable` (gone, no permission, neither a file
 * nor a directory) or `multiple_directories`, and `names` the entries it is about.
 */
export type DroppedFiles =
  | { ok: true; files: PickedFile[]; directory: string }
  | { ok: false; reason: "invalid" | "unreadable" | "multiple_directories" | string; names: string[] };

/**
 * Asks the host what the `file:` URLs of an `onFileDrop` are (feature `fileDrop`: the desktop app,
 * where the paths are this machine's). Only the host can tell a directory from a file.
 */
export async function resolveDroppedFiles(uris: string[]): Promise<DroppedFiles> {
  const answer = ((await hostChannel.call("morph.file.drop", { uris }, { timeout: 0 })) ?? {}) as Record<string, unknown>;
  if (answer.ok !== true) {
    return {
      ok: false,
      reason: String(answer.reason || "invalid"),
      names: Array.isArray(answer.names) ? answer.names.map((name) => String(name)) : [],
    };
  }
  return {
    ok: true,
    files: Array.isArray(answer.files) ? (answer.files as PickedFile[]) : [],
    directory: String(answer.directory || "").trim(),
  };
}

/** A local file a paste named: held by the host as a picked one is, with the first and last bytes of it. */
export interface PastedReference extends PickedFile {
  head: number[];
  tail: number[];
}

/**
 * What the host made of the entries of a paste (`morph.file.paste`). `ok`: every one is a readable
 * regular file of this device, held by the host and in the paste's order, each once, or (where the
 * host tells them, feature `pasteIntent`) the one directory of them, by its path. Else nothing of it
 * is held: `directories` names several directories, where nothing else was wrong, and is empty for
 * everything the host says nothing of.
 */
export type PastedNames = { ok: true; files: PastedReference[]; directory: string } | { ok: false; directories: string[] };

/** What the desktop app puts first among the URLs of a paste whose text went in as it was made (desktop/nsh's paste_gate.rs). */
const PASTE_INSERTED = "file:#morph-inserted";

/** Whether the desktop app says it put this paste's text in, though the field holds its pastes. */
export const pasteInserted = (uris: string[]) => isDesktop() && uris[0] === PASTE_INSERTED;

/**
 * Asks the host what a paste names (feature `filePaste`: the desktop app), each entry an absolute
 * path or a `file:` URL: all of them, or nothing. The files are looked at again when they are
 * uploaded; give back the unused with `releaseFile`.
 */
export async function resolvePastedPaths(entries: string[]): Promise<PastedNames> {
  if (!isDesktop() || !hasFeature("filePaste")) return { ok: false, directories: [] };
  const directories = hasFeature("pasteIntent");
  const answer = ((await hostChannel.call("morph.file.paste", directories ? { entries, directories } : { entries }, { timeout: 0 })) ?? {}) as Record<string, unknown>;
  if (answer.ok !== true) {
    const names = answer.reason === "multiple_directories" && Array.isArray(answer.names) ? answer.names : [];
    return { ok: false, directories: names.map((name) => String(name)) };
  }
  const bytes = (value: unknown) => (Array.isArray(value) ? value.map((byte) => Number(byte) & 0xff) : []);
  const files = Array.isArray(answer.files) ? (answer.files as PastedReference[]) : [];
  return {
    ok: true,
    files: files.map((file) => ({ ...file, head: bytes(file.head), tail: bytes(file.tail) })),
    directory: directories ? String(answer.directory || "") : "",
  };
}

const progressListeners = new Map<string, (loaded: number, total: number) => void>();
let progressListening = false;

export async function uploadFile(
  file: PickedFile,
  target: UploadTarget,
  onProgress?: (loaded: number, total: number) => void,
): Promise<UploadResult> {
  if (!MOBILE && config.runtime === "desktop" && isMorphE2EURL(target.url)) {
    const read = (await hostChannel.call(
      "morph.file.read",
      { id: file.id, name: target.name, image: target.image },
      { timeout: 0 },
    )) as { name?: string; type?: string; base64?: string } | null;
    const b64 = String(read?.base64 || "");
    const bytes = new Uint8Array(Buffer.from(b64, "base64"));
    const mime = String(read?.type || file.type || "application/octet-stream");
    const name = String(read?.name || target.name || file.uploadName || file.name || "file");
    const headers: Record<string, string> = { ...(target.headers ?? {}) };
    let body: BodyInit = bytes as unknown as BodyInit;
    if (target.field) {
      const encoded = encodeMultipartFormData({
        field: target.field,
        fields: target.fields ?? {},
        bytes,
        filename: name,
        contentType: mime,
      });
      body = encoded.body as unknown as BodyInit;
      headers["Content-Type"] = encoded.contentType;
    } else if (mime && !Object.keys(headers).some((k) => k.toLowerCase() === "content-type")) {
      headers["Content-Type"] = mime;
    }
    const resp = await consoleFetch(target.url, {
      method: target.method || "POST",
      headers,
      body,
    });
    onProgress?.(bytes.length, bytes.length);
    return {
      ok: resp.ok,
      status: resp.status,
      statusText: resp.statusText,
      body: await resp.text(),
    };
  }
  if (onProgress) {
    if (!progressListening) {
      progressListening = true;
      hostChannel.on("morph.file.progress", (data: unknown) => {
        const { id, loaded, total } = (data || {}) as { id: string; loaded: number; total: number };
        progressListeners.get(id)?.(loaded, total);
      });
    }
    progressListeners.set(file.id, onProgress);
  }
  try {
    return (await hostChannel.call("morph.file.upload", { id: file.id, ...target }, { timeout: 0 })) as UploadResult;
  } finally {
    progressListeners.delete(file.id);
  }
}

export function releaseFile(file: PickedFile) {
  void hostChannel.call("morph.file.release", { id: file.id }).catch(() => {});
}

/* ---------- files other apps shared (phone app) ---------- */

/**
 * What another app shared to this one through the system's share sheet (`hasFeature("shareTarget")`:
 * the Android app's native part). The files are held by the host as picked files are: upload them
 * with `uploadFile`, give each back with `releaseFile` once it is sent, removed or discarded (not
 * when it is uploaded: `PickedFile.shared`). A share may have words and no files (a link, text
 * alone), files and words (a caption), or neither: `text` is what was shared as text, as it came,
 * and `subject` its subject or title (a shared page's). Both are plain text whatever they hold: a
 * link in them is never opened here. Each is absent when the share has none.
 */
export interface IncomingShare {
  id: string;
  files: PickedFile[];
  text?: string;
  subject?: string;
}

/**
 * The most of a share's text the app takes, in UTF-16 units. The host owns the bound (the Android
 * part keeps 64 KiB of UTF-8, which is never more units than this); this one only holds for a host
 * that has none, so no share makes an unbounded draft.
 */
export const SHARE_TEXT_MAX = 64 * 1024;

/** A share's text as the host told it: a string within the bound, else nothing. */
function shareWords(value: unknown): string | undefined {
  if (typeof value !== "string" || !value.trim()) return undefined;
  if (value.length <= SHARE_TEXT_MAX) return value;
  // Not through the middle of a character of two units.
  const lead = value.charCodeAt(SHARE_TEXT_MAX - 1);
  return value.slice(0, lead >= 0xd800 && lead <= 0xdbff ? SHARE_TEXT_MAX - 1 : SHARE_TEXT_MAX);
}

/**
 * The shares that wait, oldest first. Asking takes nothing: a share waits, also over a restart of
 * the app, until its files are released (or `releaseShare`), or it is too old.
 */
export async function pendingShares(): Promise<IncomingShare[]> {
  if (!hosted || !hasFeature("shareTarget")) return [];
  const shares = await hostChannel.call("morph.share.pending", {}, { timeout: 0 });
  if (!Array.isArray(shares)) return [];
  return (shares as IncomingShare[]).map((share) => {
    const text = shareWords(share?.text);
    const subject = shareWords(share?.subject);
    return {
      id: share?.id,
      // Whatever the host says of them, a share's files are shared ones (PickedFile.shared).
      files: (Array.isArray(share?.files) ? share.files : []).map((file) => ({ ...file, shared: true })),
      ...(text ? { text } : {}),
      ...(subject ? { subject } : {}),
    };
  });
}

/** Lets a whole share go: what is left of its files, and its text, is deleted. */
export function releaseShare(id: string) {
  if (!hosted || !hasFeature("shareTarget")) return;
  void hostChannel.call("morph.share.release", { id }).catch(() => {});
}

/** Hears that another app shared files while the app runs. */
export function onShareArrived(listener: () => void) {
  if (!hosted || !hasFeature("shareTarget")) return () => {};
  return hostChannel.on("morph.share.arrived", () => listener());
}

/** What to save: a URL the host downloads (with headers), or text or base64 bytes the app has. */
export interface SaveRequest {
  name: string;
  url?: string;
  headers?: Record<string, string>;
  text?: string;
  base64?: string;
  type?: string;
}
/** The code of `saveFile`'s error where this app cannot save files (a phone app without the native part). */
export const SAVE_UNAVAILABLE = "save_unavailable";

/** Whether this app can save files: on the web and the desktop always, in the phone app where its native part can. */
const canSaveFiles = () => config.runtime !== "mobile" || hasFeature("saveFile");

/**
 * Saves a file: a download on the web, a save dialog on the desktop, the system's picker for a new
 * document in the phone app. "saved" once the file is written, "cancelled" when the user backed out;
 * a failure throws, with `code` SAVE_UNAVAILABLE where the app cannot save files at all.
 */
export async function saveFile(request: SaveRequest): Promise<"saved" | "cancelled"> {
  if (!canSaveFiles()) {
    throw Object.assign(new Error(mobileHost.SAVE_UNAVAILABLE), { code: SAVE_UNAVAILABLE });
  }
  if (
    !MOBILE &&
    typeof request.text !== "string" &&
    typeof request.base64 !== "string" &&
    request.url &&
    isMorphE2EURL(request.url)
  ) {
    let url: URL;
    try {
      url = new URL(request.url);
    } catch {
      throw new Error("The file's address is not a URL.");
    }
    if (!config.origin || url.origin !== config.origin) {
      throw new Error("The file is not on this console server.");
    }
    const resp = await consoleFetch(url.href, { method: "GET", headers: request.headers ?? {} });
    if (!resp.ok) {
      throw new Error(`HTTP ${resp.status}`);
    }
    const bytes = new Uint8Array(await resp.arrayBuffer());
    const answer = await hostChannel.call(
      "morph.file.save",
      {
        name: request.name,
        base64: Buffer.from(bytes).toString("base64"),
        type: request.type || "application/octet-stream",
      },
      { timeout: 0 },
    );
    return answer === "cancelled" ? "cancelled" : "saved";
  }
  const answer = await hostChannel.call("morph.file.save", request, { timeout: 0 });
  return answer === "cancelled" ? "cancelled" : "saved";
}

/* ---------- desktop only ---------- */

/** The native folder picker: the chosen folder, or "" when the user cancels. */
export async function pickDirectory(options: { title?: string; current?: string } = {}): Promise<string> {
  const picked = await hostChannel.call("morph.desktop.pickDirectory", options, { timeout: 0 });
  return typeof picked === "string" ? picked : "";
}
/** Checks for a desktop update; `channel` null uses the saved setting. */
export async function checkDesktopUpdate(channel: string | null = null): Promise<unknown> {
  return await hostChannel.call("morph.desktop.checkUpdate", { channel }, { timeout: 0 });
}
/**
 * Whether this desktop app stores its own local `auto_update` preference (`auto-update.json`) via
 * `morph.desktop.getAutoUpdate` / `morph.desktop.setAutoUpdate` (available on remote servers too).
 */
export const hasDesktopAutoUpdate = () => isDesktop() && hasFeature("desktopAutoUpdate");
export interface DesktopAutoUpdatePref {
  enabled?: boolean;
  channel?: string;
}
export async function getDesktopAutoUpdate(): Promise<DesktopAutoUpdatePref> {
  const answer = await hostChannel.call("morph.desktop.getAutoUpdate", {}, { timeout: 5000 });
  return answer && typeof answer === "object" ? (answer as DesktopAutoUpdatePref) : {};
}
export async function setDesktopAutoUpdate(next: DesktopAutoUpdatePref): Promise<DesktopAutoUpdatePref> {
  const answer = await hostChannel.call("morph.desktop.setAutoUpdate", next, { timeout: 5000 });
  return answer && typeof answer === "object" ? (answer as DesktopAutoUpdatePref) : {};
}
/**
 * Whether this desktop app installs a downloaded update itself and starts it
 * (`morph.desktop.installUpdate`). An older app does not: the Updates card keeps its download link.
 */
export const canInstallDesktopUpdate = () => isDesktop() && hasFeature("installUpdate");
/**
 * Installs the update the app's last check found installable (`installable` in
 * `checkDesktopUpdate`'s answer) and restarts into it: the app closes once this resolves. It
 * rejects with what failed, and the running app is then as it was.
 */
export async function installDesktopUpdate(): Promise<void> {
  await hostChannel.call("morph.desktop.installUpdate", {}, { timeout: 0 });
}
/**
 * The system this app runs on, for the Updates card's download (lib/downloadTarget.ts): the phone
 * and desktop apps know their OS (not the architecture); a browser tells what it can through the
 * web host (`morph.client.platform`). Unknown parts stay "".
 */
export async function downloadTarget(): Promise<DownloadTarget> {
  if (config.runtime === "mobile" || config.runtime === "desktop") return nativeTarget(platform.os);
  if (!hosted) return UNKNOWN_TARGET;
  try {
    return browserTarget((await hostChannel.call("morph.client.platform", {}, { timeout: 3000 })) as BrowserInfo);
  } catch {
    return UNKNOWN_TARGET;
  }
}
/** Restarts the bundled backend (after setup or a settings change that needs it). */
export async function restartDesktopApp() {
  await hostChannel.call("morph.desktop.restart", {}, { timeout: 0 });
}
export async function quitDesktopApp() {
  await hostChannel.call("morph.desktop.quit");
}

/* ---------- the desktop app's network proxy (`hasFeature("networkProxy")`) ---------- */

export type NetworkProxyType = "http" | "socks5";

/** The saved setting. The password never leaves the host: `hasPassword` says that one is stored. */
export interface NetworkProxySaved {
  mode: "system" | "explicit";
  type: NetworkProxyType;
  host: string;
  port: number | null;
  username: string;
  hasPassword: boolean;
}

/** What the app runs with since it was opened; a saved change applies after a quit and reopen. */
export interface NetworkProxyRunning {
  mode: "system" | "explicit";
  type?: NetworkProxyType;
  host?: string;
  port?: number;
  username?: string;
}

export interface NetworkProxyState {
  saved: NetworkProxySaved;
  running: NetworkProxyRunning;
  /** The saved setting differs from the running one. */
  pending: boolean;
  /** The system has a credential store for the password. */
  credentialStore: boolean;
}

export interface NetworkProxyChange {
  mode: "system" | "explicit";
  type: NetworkProxyType;
  host: string;
  port: string;
  username: string;
  /** A new password; leave it out to keep the stored one. */
  password?: string;
  /** Removes the stored password. */
  clearPassword?: boolean;
}

/** A save the host refused: nothing was saved. `fields` maps a field to its error code. */
export class NetworkProxyError extends Error {
  constructor(
    readonly code: "validation" | "credential_store" | "write" | "request",
    readonly fields: Record<string, string>,
    message: string,
  ) {
    super(message);
    this.name = "NetworkProxyError";
  }
}

export async function networkProxy(): Promise<NetworkProxyState> {
  return (await hostChannel.call("morph.desktop.networkProxy.get", {}, { timeout: 0 })) as NetworkProxyState;
}

/**
 * Saves the setting and nothing else: no restart, no interruption; the running app keeps the
 * route it started with. Rejects with a NetworkProxyError when the host refuses it.
 */
export async function saveNetworkProxy(change: NetworkProxyChange): Promise<NetworkProxyState> {
  const answer = (await hostChannel.call("morph.desktop.networkProxy.set", change, { timeout: 0 })) as
    | (NetworkProxyState & { ok: true })
    | { ok: false; error: NetworkProxyError["code"]; fields?: Record<string, string>; message?: string };
  if (!answer.ok) throw new NetworkProxyError(answer.error, answer.fields ?? {}, answer.message ?? "");
  return { saved: answer.saved, running: answer.running, pending: answer.pending, credentialStore: answer.credentialStore };
}

/* ---------- the app's own JS VM (`hasFeature("vmStats")`) ---------- */

/**
 * The JS VM the Console runs in, as its host reports it (`morph.vm`): the desktop shell reads its
 * embedded engine (desktop/nsh/src/host.rs), a browser its page's heap (host.js `browserVm`).
 */
export interface VmStats {
  /** The VM's limits; null for one it does not have, or one its host cannot tell. */
  limits: { memoryBytes: number | null; callBudgetMs: number | null; maxNodes: number | null };
  /**
   * What it holds, as the host last read it (the desktop engine after its last idle collection, not
   * this moment's); null until the first reading. A figure the host cannot read at all (a browser
   * counts no objects or nodes) is null: unknown, never 0.
   */
  usage: { jsHeapBytes: number | null; jsObjects: number | null; nodes: number | null; nodeIds: number | null } | null;
}

/**
 * The host reports the VM the Console runs in: the desktop app, which embeds it, and a browser that
 * tells its page's heap. A host with nothing to report (the phone app, other browsers) has no
 * `vmStats` feature.
 */
export const hasVmStats = () => hosted && hasFeature("vmStats");

const wholeOrNull = (value: unknown) => (typeof value === "number" && Number.isInteger(value) && value >= 0 ? value : null);
/** null or a whole number: what a host may send for a figure. */
const wholeOrAbsent = (value: unknown) => value === null || value === undefined || wholeOrNull(value) !== null;

/**
 * A host answer as VmStats; null when it is not one (a limit or a figure that is not a whole
 * number). A figure or a limit may be null (the host has none); a reading with no figure at all is
 * no reading.
 */
export function parseVmStats(raw: unknown): VmStats | null {
  if (!raw || typeof raw !== "object") return null;
  const { limits, usage } = raw as { limits?: unknown; usage?: unknown };
  if (!limits || typeof limits !== "object") return null;
  const l = limits as Record<string, unknown>;
  // A limit is a whole number, or null for one the VM does not have.
  const limitKeys = ["memoryBytes", "callBudgetMs", "maxNodes"] as const;
  if (limitKeys.some((key) => l[key] !== null && wholeOrNull(l[key]) === null)) return null;
  const parsedLimits = { memoryBytes: wholeOrNull(l.memoryBytes), callBudgetMs: wholeOrNull(l.callBudgetMs), maxNodes: wholeOrNull(l.maxNodes) };
  if (usage === null || usage === undefined) return { limits: parsedLimits, usage: null };
  if (typeof usage !== "object") return null;
  const u = usage as Record<string, unknown>;
  const usageKeys = ["jsHeapBytes", "jsObjects", "nodes", "nodeIds"] as const;
  if (usageKeys.some((key) => !wholeOrAbsent(u[key]))) return null;
  const parsedUsage = { jsHeapBytes: wholeOrNull(u.jsHeapBytes), jsObjects: wholeOrNull(u.jsObjects), nodes: wholeOrNull(u.nodes), nodeIds: wholeOrNull(u.nodeIds) };
  if (usageKeys.every((key) => parsedUsage[key] === null)) return { limits: parsedLimits, usage: null };
  return { limits: parsedLimits, usage: parsedUsage };
}

/**
 * Counts what watches something the host does while watched: `send(true)` when the first watcher
 * starts, `send(false)` when the last one stops. Each watch's `stop` counts once.
 */
export function watchCounter(send: (on: boolean) => Promise<void>) {
  let watchers = 0;
  return (): { started: Promise<void>; stop: () => void } => {
    watchers += 1;
    const started = watchers === 1 ? send(true) : Promise.resolve();
    let stopped = false;
    const stop = () => {
      if (stopped) return;
      stopped = true;
      watchers -= 1;
      if (watchers === 0) void send(false);
    };
    return { started, stop };
  };
}

/** Tells the host to sample the VM or to stop; a refusal is not the caller's to handle. */
async function sendVmWatch(on: boolean) {
  try {
    await hostChannel.call("morph.vm.watch", { on }, { timeout: 3000 });
  } catch {
    // The card says the VM is not measured yet: nothing else to tell.
  }
}

const watchVmCounted = watchCounter(sendVmWatch);

/**
 * Has the host sample the VM until the returned `stop` is called. The desktop shell wakes the engine
 * every second while it samples, so only what shows the VM watches it, and only while it does (a
 * browser reads its heap when asked, and has nothing to start). `started` settles once the host has
 * the request. Nothing without the feature.
 */
export function watchVm(): { started: Promise<void>; stop: () => void } {
  if (!hasVmStats()) return { started: Promise.resolve(), stop: () => {} };
  return watchVmCounted();
}

/** The VM's limits and last sample; null without the feature, or when the host does not answer one. */
export async function vmStats(): Promise<VmStats | null> {
  if (!hasVmStats()) return null;
  try {
    return parseVmStats(await hostChannel.call("morph.vm", {}, { timeout: 3000 }));
  } catch {
    return null;
  }
}

/** Tells the desktop shell the first screen is ready (it hides its splash). */
export function reportFrontendReady() {
  if (hosted) void hostChannel.call("morph.desktop.ready").catch(() => {});
}
