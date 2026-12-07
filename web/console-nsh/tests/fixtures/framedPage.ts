// For tests/fixtures/dialog-keyboard-app.tsx: the app in a browser page as nsh's web runtime runs
// it, in a hidden frame (nsh-platform-web, browser/runtime.js). With `host.params.framed` the
// app's `globalThis` becomes that frame's window, 0 tall, its visual viewport too, never resized,
// and the page's window, `host.params.height` tall, is the frame's `ownerDocument`'s: the one whose
// visual viewport a keyboard shrinks (lib/softKeyboard.ts `pageWindow`). Imported before anything
// that reads the keyboard: lib/softKeyboard.ts reads the page as it loads.
import { host } from "nsh";

type Listener = () => void;

/** A window with a visual viewport, and its "resize" and "scroll" listeners. */
function fakeWindow(innerHeight: number) {
  const listeners: Record<string, Listener[]> = {};
  const vvListeners: Record<string, Listener[]> = {};
  const on = (all: Record<string, Listener[]>) => (type: string, listener: Listener) => {
    (all[type] ??= []).push(listener);
  };
  const fire = (all: Record<string, Listener[]>, type: string) => {
    for (const listener of all[type] ?? []) listener();
  };
  const visualViewport = { height: innerHeight, offsetTop: 0, scale: 1, addEventListener: on(vvListeners) };
  return {
    innerHeight,
    visualViewport,
    addEventListener: on(listeners),
    /** The visual viewport moves (a keyboard, a pan): its events, as a browser fires them. */
    move(height: number, offsetTop: number) {
      visualViewport.height = height;
      visualViewport.offsetTop = offsetTop;
      fire(vvListeners, "resize");
      fire(vvListeners, "scroll");
    },
  };
}

const params = host.params as { framed?: boolean; height?: number };

/** The page's window while the app runs framed, else null. */
export const framedPage = params.framed ? fakeWindow(params.height ?? 0) : null;

if (framedPage) {
  // The hidden frame's own window: nothing to see, and nothing a keyboard moves.
  const frame = fakeWindow(0);
  Object.assign(globalThis, {
    innerHeight: frame.innerHeight,
    visualViewport: frame.visualViewport,
    frameElement: { ownerDocument: { defaultView: framedPage } },
  });
}
