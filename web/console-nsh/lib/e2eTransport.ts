// Active client-side morph-relay-e2e/v1 transport manager for paired morph://connect servers.
// Routes Console HTTP fetch calls and /api/stream/ws + /api/notifications/ws WebSockets transparently
// over the authenticated WebCrypto E2EE multiplexer (with automatic /__morph_lan__ direct upgrade).
import { signal } from "nsh";
import {
  buildRedactedPairingRef,
  E2EAuthError,
  E2ETransportManager,
  isPairingURI,
  isRedactedPairingURI,
  PairingReplacedError,
  parsePairingURI,
  parseRedactedPairingURI,
  redactPairingURI,
} from "./core/relayE2E.js";

export const E2E_CONSOLE_ORIGIN = "https://morph.e2e";

export type E2ELinkState = {
  active: boolean;
  state: string;
  kind: string;
};

const linkState = signal<E2ELinkState>({ active: false, state: "idle", kind: "" });
export const e2eLinkState = () => linkState();

let currentURI = "";
let currentManager: any = null;
let stopManagerWatch: (() => void) | null = null;
let pendingProbe: { uri: string; manager: any } | null = null;
let customWebSocketImpl: any = null;

/** For headless UI tests: overrides the WebSocket constructor used by E2EE sessions. */
export function setE2EWebSocketFactory(wsImpl: any) {
  customWebSocketImpl = wsImpl || null;
}

function attachManager(uri: string, manager: any) {
  if (stopManagerWatch) {
    stopManagerWatch();
    stopManagerWatch = null;
  }
  if (currentManager && currentManager !== manager) {
    currentManager.close();
  }
  currentURI = uri;
  currentManager = manager;
  if (!manager) {
    linkState.set({ active: false, state: "idle", kind: "" });
    return;
  }
  const update = (st: { state?: string; kind?: string }) => {
    linkState.set({
      active: true,
      state: String(st?.state || "idle"),
      kind: String(st?.kind || ""),
    });
  };
  update(manager.status());
  stopManagerWatch = manager.onStatusChange(update);
}

/** Synchronizes the active E2EE transport with the saved Console server address (morph://connect or http(s)://). */
export function syncPairingTransport(rawAddress: string) {
  const parsed = parsePairingURI(rawAddress);
  if (!parsed) {
    if (pendingProbe) {
      pendingProbe.manager.close();
      pendingProbe = null;
    }
    attachManager("", null);
    return;
  }
  if (currentURI === parsed.uri && currentManager && !currentManager.closed) {
    return;
  }
  if (pendingProbe && pendingProbe.uri === parsed.uri && !pendingProbe.manager.closed) {
    const adopted = pendingProbe.manager;
    pendingProbe = null;
    attachManager(parsed.uri, adopted);
    return;
  }
  if (pendingProbe) {
    pendingProbe.manager.close();
    pendingProbe = null;
  }
  const mgr = new E2ETransportManager(parsed, customWebSocketImpl ? { WebSocket: customWebSocketImpl } : {});
  attachManager(parsed.uri, mgr);
}

export function clearPairingTransport() {
  syncPairingTransport("");
}

export function isE2EServerActive(): boolean {
  return Boolean(currentManager && !currentManager.closed);
}

export type PairingProbeResult =
  | { ok: true }
  | { ok: false; kind: "invalid" | "replaced" | "auth_failed" | "unreachable"; detail: string };

/**
 * Verifies a `morph://connect` pairing URI before saving it: completes the 3-message WebCrypto
 * handshake, checks for a signed `pairing-replaced` stand-down proof, and fetches `/api/auth/config`
 * inside the encrypted tunnel. Keeps the connected manager warm for `setServer` to adopt.
 */
export async function probePairingURI(rawURI: string, signal?: AbortSignal): Promise<PairingProbeResult> {
  const parsed = parsePairingURI(rawURI);
  if (!parsed) {
    return { ok: false, kind: "invalid", detail: "" };
  }
  if (pendingProbe) {
    pendingProbe.manager.close();
    pendingProbe = null;
  }
  const mgr = new E2ETransportManager(parsed, customWebSocketImpl ? { WebSocket: customWebSocketImpl } : {});
  try {
    const resp = await mgr.fetch("/api/auth/config", { method: "GET", signal });
    if (!resp.ok) {
      mgr.close();
      return { ok: false, kind: "unreachable", detail: `HTTP ${resp.status}` };
    }
    pendingProbe = { uri: parsed.uri, manager: mgr };
    return { ok: true };
  } catch (err: any) {
    mgr.close();
    if (err instanceof PairingReplacedError || err?.code === "pairing-replaced") {
      return { ok: false, kind: "replaced", detail: "pairing-replaced" };
    }
    if (err instanceof E2EAuthError || err?.code === "auth-failed") {
      return { ok: false, kind: "auth_failed", detail: "auth-failed" };
    }
    const reason = signal?.aborted ? "timeout" : String(err?.message || err || "unreachable");
    return { ok: false, kind: "unreachable", detail: reason };
  }
}

/** Reports whether url targets the virtual paired origin `morph.e2e` (must never be handed to native HTTP/WS). */
export function isMorphE2EURL(url: string): boolean {
  const text = String(url || "").trim();
  return /^(https?|wss?):\/\/morph\.e2e(?=[/:?#]|$)/i.test(text);
}

function shouldRouteOverE2E(url: string): boolean {
  if (!currentManager || currentManager.closed) return false;
  const text = String(url || "");
  return text.startsWith("/") || isMorphE2EURL(text);
}

/** Drop-in `fetch` wrapper that routes Console requests over the active WebCrypto E2EE multiplexer when paired. */
export async function consoleFetch(url: string, options?: RequestInit): Promise<Response> {
  if (shouldRouteOverE2E(url)) {
    return currentManager.fetch(url, options || {});
  }
  if (isMorphE2EURL(url)) {
    throw new E2EAuthError("pairing-session-unavailable");
  }
  return fetch(url, options);
}

function createUnavailableE2EWebSocket(url: string): WebSocket {
  const listeners: Record<string, Set<(ev: any) => void>> = {
    open: new Set(),
    message: new Set(),
    error: new Set(),
    close: new Set(),
  };
  const sock: any = {
    CONNECTING: 0,
    OPEN: 1,
    CLOSING: 2,
    CLOSED: 3,
    url,
    protocol: "",
    binaryType: "arraybuffer",
    readyState: 0,
    onopen: null,
    onmessage: null,
    onerror: null,
    onclose: null,
    addEventListener(type: string, fn: (ev: any) => void) {
      listeners[type]?.add(fn);
    },
    removeEventListener(type: string, fn: (ev: any) => void) {
      listeners[type]?.delete(fn);
    },
    send() {
      throw new Error("WebSocket is not open");
    },
    close() {
      sock.readyState = 3;
    },
  };
  queueMicrotask(() => {
    if (sock.readyState === 3) return;
    sock.readyState = 3;
    const errEv = { type: "error", target: sock };
    if (typeof sock.onerror === "function") sock.onerror(errEv);
    for (const fn of listeners.error) fn(errEv);
    const closeEv = { type: "close", code: 4001, reason: "pairing-session-unavailable", wasClean: false, target: sock };
    if (typeof sock.onclose === "function") sock.onclose(closeEv);
    for (const fn of listeners.close) fn(closeEv);
  });
  return sock as WebSocket;
}

/** Drop-in `WebSocket` constructor wrapper that opens multiplexed inner WebSockets over E2EE when paired. */
export function openConsoleWebSocket(url: string, protocols?: string | string[]): WebSocket {
  if (shouldRouteOverE2E(url)) {
    return currentManager.openWebSocket(url, protocols) as unknown as WebSocket;
  }
  if (isMorphE2EURL(url)) {
    return createUnavailableE2EWebSocket(url);
  }
  return protocols !== undefined ? new WebSocket(url, protocols) : new WebSocket(url);
}

export {
  buildRedactedPairingRef,
  isPairingURI,
  isRedactedPairingURI,
  parsePairingURI,
  parseRedactedPairingURI,
  redactPairingURI,
  PairingReplacedError,
  E2EAuthError,
};
