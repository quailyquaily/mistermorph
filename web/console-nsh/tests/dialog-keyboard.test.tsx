// A dialog with a text field while the software keyboard is up (components/ui.tsx DialogLayer,
// lib/softKeyboard.ts keyboardCover): every dialog layer stands on the same keyboard. A browser's
// keyboard is read from the visual viewport of the page the app's hidden frame is in (as nsh's web
// runtime runs it: the app's own window is 0 tall and no keyboard moves it), and a browser's pan
// (iOS Safari scrolls the page up under its fixed layers to show the focused field) is room taken at
// the layer's top.
import { expect, test } from "nsh/test";
import { browserKeyboardCover, pageWindow, watchBrowserKeyboard, type BrowserWindow } from "../lib/softKeyboard";

test("a browser's keyboard: what its visual viewport leaves in sight of a fixed layer", () => {
  // No keyboard: nothing covered.
  expect(browserKeyboardCover({ innerHeight: 844, visualViewport: { height: 844, offsetTop: 0, scale: 1 } })).toEqual({ keyboard: 0, pan: 0 });
  // A keyboard over the foot (Android's Chrome): the visual viewport is shorter by its height.
  expect(browserKeyboardCover({ innerHeight: 844, visualViewport: { height: 544, offsetTop: 0, scale: 1 } })).toEqual({ keyboard: 300, pan: 0 });
  // iOS Safari scrolls the visual viewport 120 down the layer to show the field: the keyboard
  // covers 180 of the layer's foot, and 120 of its top are out of sight above the screen.
  expect(browserKeyboardCover({ innerHeight: 844, visualViewport: { height: 544, offsetTop: 120, scale: 1 } })).toEqual({ keyboard: 180, pan: 120 });
  // Scrolled the whole keyboard's height: none of the foot is covered, all of it is lost at the top.
  expect(browserKeyboardCover({ innerHeight: 844, visualViewport: { height: 544, offsetTop: 300, scale: 1 } })).toEqual({ keyboard: 0, pan: 300 });
  // Zoomed in, as nsh's own frame: nothing (the page is moved by the zoom, not the keyboard).
  expect(browserKeyboardCover({ innerHeight: 844, visualViewport: { height: 300, offsetTop: 200, scale: 2 } })).toEqual({ keyboard: 0, pan: 0 });
  // No visual viewport (an old engine, a headless one), or nonsense: nothing.
  expect(browserKeyboardCover({ innerHeight: 844 })).toEqual({ keyboard: 0, pan: 0 });
  expect(browserKeyboardCover({ innerHeight: Number.NaN, visualViewport: { height: 544 } })).toEqual({ keyboard: 0, pan: 0 });
  expect(browserKeyboardCover({ innerHeight: 844, visualViewport: { height: 544.4, offsetTop: -5 } })).toEqual({ keyboard: 300, pan: 0 });
});

/** A window with a visual viewport `height` tall over a layout `innerHeight` tall; `move` fires its events. */
function browserWindow(innerHeight: number, height = innerHeight, extra: Partial<BrowserWindow> = {}) {
  const listeners: Array<[string, () => void]> = [];
  const listen = (type: string, listener: () => void) => void listeners.push([type, listener]);
  const visualViewport = { height, offsetTop: 0, scale: 1, addEventListener: listen };
  const view = { innerHeight, visualViewport, addEventListener: listen, ...extra };
  const move = (next: number, offsetTop = 0) => {
    visualViewport.height = next;
    visualViewport.offsetTop = offsetTop;
    for (const [type, listener] of listeners) if (type === "resize" || type === "scroll") listener();
  };
  return { view, move, listeners };
}

test("a browser's keyboard is read from the page's window, not from the hidden frame nsh runs the app in", () => {
  // The page: 844 tall, a 300pt keyboard up. The app's own window is the hidden frame's: 0 tall,
  // its visual viewport too (nsh-platform-web's runtime.js), and its `frameElement` is in the page.
  const page = browserWindow(844, 544);
  const frame = browserWindow(0, 0, { frameElement: { ownerDocument: { defaultView: page.view } } });
  expect(browserKeyboardCover(frame.view)).toEqual({ keyboard: 0, pan: 0 });
  expect(pageWindow(frame.view)).toBe(page.view);
  expect(browserKeyboardCover(pageWindow(frame.view))).toEqual({ keyboard: 300, pan: 0 });
  // A frame with no viewport of its own at all (no `innerHeight`, no `visualViewport`) reads the page as well.
  expect(pageWindow({ frameElement: { ownerDocument: { defaultView: page.view } } })).toBe(page.view);
  // The app in the page's own realm (an opaque origin: no frame), or a frame nothing can be read
  // through: its own window.
  const top = browserWindow(844, 544, { frameElement: null });
  expect(pageWindow(top.view)).toBe(top.view);
  const throwing = browserWindow(844);
  Object.defineProperty(throwing.view, "frameElement", {
    get() {
      throw new Error("SecurityError");
    },
  });
  expect(pageWindow(throwing.view)).toBe(throwing.view);
});

test("the keyboard's cover follows the page's visual viewport as it moves, and none is read where there is none", () => {
  const page = browserWindow(844);
  const frame = browserWindow(0, 0, { frameElement: { ownerDocument: { defaultView: page.view } } });
  const cover = watchBrowserKeyboard(frame.view)!;
  expect(cover).not.toBe(null);
  // The listeners are the page's, never the frame's, whose viewport nothing moves.
  expect(page.listeners.map(([type]) => type).sort()).toEqual(["resize", "resize", "scroll"]);
  expect(frame.listeners.length).toBe(0);
  expect(cover()).toEqual({ keyboard: 0, pan: 0 });
  page.move(544);
  expect(cover()).toEqual({ keyboard: 300, pan: 0 });
  page.move(544, 120);
  expect(cover()).toEqual({ keyboard: 180, pan: 120 });
  page.move(844);
  expect(cover()).toEqual({ keyboard: 0, pan: 0 });
  // Neither the page nor the app's window has a visual viewport (a headless engine): nothing to watch.
  expect(watchBrowserKeyboard({ frameElement: { ownerDocument: { defaultView: { innerHeight: 844 } } } })).toBe(null);
  expect(watchBrowserKeyboard({ innerHeight: 844 })).toBe(null);
});
