// nsh's web runtime executes app JS inside `<iframe hidden aria-hidden="true">`. In Gecko/Firefox,
// a `display: none` iframe's own `requestAnimationFrame` never fires (0 Hz), freezing every
// frame-driven tween and layout pass in the app (DailyUsagePanel's rolling figures, VoiceVisuals,
// ModelRoutesPanel, DialogLayer's reopen entrance, ComposerMeasure/composerRows, MobileBottomNav).
// Forward the hidden frame's `requestAnimationFrame`/`cancelAnimationFrame` to the visible parent
// page (`pageWindow`), falling back to a 16 ms timer while the tab itself is hidden so pending
// state transitions still finish in background tabs.
import { pageWindow } from "./softKeyboard";

export interface AnimationFrameHost {
  document?: { hidden?: boolean } | null;
  requestAnimationFrame?: (callback: (now: number) => void) => number;
  cancelAnimationFrame?: (id: number) => void;
}

const nowInRealm = () =>
  typeof performance === "object" && performance !== null && typeof performance.now === "function"
    ? performance.now()
    : Date.now();

const isNativeFn = (fn: unknown): fn is (...args: unknown[]) => unknown =>
  typeof fn === "function" && Function.prototype.toString.call(fn).includes("[native code]");

export function installPageAnimationFrame(
  realm: AnimationFrameHost = globalThis as unknown as AnimationFrameHost,
  page: AnimationFrameHost = pageWindow(realm as never) as unknown as AnimationFrameHost,
  options: { force?: boolean } = {},
): boolean {
  if ((page as unknown) === (realm as unknown)) return false;
  const pageRaf = page.requestAnimationFrame;
  if (typeof pageRaf !== "function") return false;
  // Respect nsh's manual test clock (`installTesting` replaces `requestAnimationFrame` with a
  // non-native wrapper when `clock: true`).
  if (!options.force && realm.requestAnimationFrame && !isNativeFn(realm.requestAnimationFrame)) {
    return false;
  }
  const boundPageRaf = pageRaf.bind(page);
  const boundPageCaf = typeof page.cancelAnimationFrame === "function" ? page.cancelAnimationFrame.bind(page) : null;
  let nextId = 1;
  const active = new Map<number, () => void>();

  realm.requestAnimationFrame = (callback: (now: number) => void): number => {
    if (typeof callback !== "function") {
      throw new TypeError("requestAnimationFrame: callback must be a function");
    }
    const id = nextId++;
    if (page.document?.hidden) {
      const timer = setTimeout(() => {
        active.delete(id);
        callback(nowInRealm());
      }, 16);
      active.set(id, () => clearTimeout(timer));
      return id;
    }
    const handle = boundPageRaf(() => {
      active.delete(id);
      callback(nowInRealm());
    });
    active.set(id, () => {
      if (boundPageCaf) boundPageCaf(handle);
    });
    return id;
  };

  realm.cancelAnimationFrame = (id: number): void => {
    const key = Number(id);
    const cancel = active.get(key);
    if (!cancel) return;
    active.delete(key);
    cancel();
  };

  return true;
}

installPageAnimationFrame();
