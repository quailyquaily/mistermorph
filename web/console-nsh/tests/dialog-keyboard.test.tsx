// A dialog with a text field while the software keyboard is up (components/ui.tsx DialogLayer,
// lib/softKeyboard.ts keyboardCover): every dialog layer stands on the same keyboard. The centred
// panel of a wide window (a tablet, a browser) is pushed up so that it ends, its footer included,
// a margin above the keyboard, no taller than the room left; the phone's paper ends a gap above it
// (design/mobile-popups.md). A browser's pan (iOS Safari scrolls the page up under its fixed
// layers to show the focused field) is room taken at the layer's top. The focused field is brought
// back into view in the shrunk body, above the footer. With the keyboard down every frame is what
// it was. Headless engines draw no keyboard: tests/fixtures/dialog-keyboard-app.tsx stands one in
// as the field takes the focus, or, for a browser, moves the visual viewport of the page that the
// app's hidden frame is in (`framed`, as nsh's web runtime runs it: the app's own window is 0 tall
// and no keyboard moves it). The dialogs' frames with the keyboard down are in
// tests/dialog-sheet.test.tsx and tests/mobile-popup.test.tsx.
import type { Platform, SafeArea } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { browserKeyboardCover, pageWindow, watchBrowserKeyboard, type BrowserWindow } from "../lib/softKeyboard";
import { mobilePopupFrame, POPUP_GAP } from "../lib/mobilePopup";

type Frame = { x: number; y: number; w: number; h: number };

/** An iPad on its side: the status bar and the home indicator. */
const IPAD = { top: 24, right: 0, bottom: 20, left: 0 };
/** An Android tablet or phone with three-button navigation. */
const BUTTONS = { top: 24, right: 0, bottom: 48, left: 0 };
/** An iPhone: its notch and home indicator. */
const HOME_INDICATOR = { top: 47, right: 0, bottom: 34, left: 0 };
/** The centred layer's margin round its panel. */
const MARGIN = 16;

interface Options {
  platform: Platform;
  width: number;
  height: number;
  safeArea: SafeArea | null;
  keyboard?: number;
  pan?: number;
  reducedMotion?: boolean;
  /** A browser's page, the app in its hidden frame: the real keyboard path, no stand-in. */
  framed?: boolean;
}

async function openFixture(options: Options) {
  const app = await open("./fixtures/dialog-keyboard-app.tsx", {
    width: options.width,
    height: options.height,
    locale: "en-US",
    platform: options.platform,
    safeArea: options.safeArea,
    reducedMotion: options.reducedMotion ?? false,
    host: { params: { keyboard: options.keyboard ?? 300, pan: options.pan ?? 0, framed: options.framed ?? false, height: options.height } },
  });
  const report = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, unknown>;
  const panel = (name: string) => report()[`${name}.panel`] as Frame | undefined;
  await app.waitFor("id:open-message");
  /** Opens a dialog and waits for its panel to have come in. */
  const show = async (name: string) => {
    await app.press(`id:open-${name}`);
    await app.waitUntil(() => panel(name) !== undefined);
    await app.wait(500);
    return panel(name)!;
  };
  /** Focuses a field (typing in it), which brings the stand-in keyboard up; waits for the panel to settle. */
  const focus = async (name: string, field: string) => {
    await app.type(`id:${field}`, "a");
    await app.waitUntil(() => report().keyboard === true);
    await app.wait(500);
    return panel(name)!;
  };
  /** Takes the keyboard away (the field keeps the focus) and waits for the panel to settle. */
  const lower = async (name: string) => {
    await app.host.send("morph.test.keyboard", { up: false });
    await app.waitUntil(() => report().keyboard === false);
    await app.wait(500);
    return panel(name)!;
  };
  const close = async () => {
    await app.host.send("morph.test.close", {});
    await app.wait(400);
  };
  return { app, report, panel, show, focus, lower, close };
}

const near = (a: number, b: number) => expect(Math.abs(a - b)).toBeLessThan(0.75);

/** The field shows whole in the dialog's body, above the footer, and the footer above `foot`. */
function expectFieldAndFooter(app: Awaited<ReturnType<typeof openFixture>>["app"], field: string, footer: string | null, foot: number, top: number) {
  const box = app.layout(`id:${field}`)!;
  expect(box.clipped).toBe(false);
  expect(box.y).toBeGreaterThanOrEqual(top - 0.5);
  expect(box.y + box.height).toBeLessThanOrEqual(foot + 0.5);
  if (footer) {
    const row = app.layout(`id:${footer}`)!;
    expect(box.y + box.height).toBeLessThanOrEqual(row.y + 0.5);
    expect(row.y + row.height).toBeLessThanOrEqual(foot + 0.5);
  }
}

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

for (const [label, options] of [
  ["an iPad on its side", { platform: "ios", width: 1024, height: 768, safeArea: IPAD }],
  ["a wide browser window", { platform: "web", width: 1024, height: 768, safeArea: null }],
  ["a wide browser window, its page's keyboard read past the hidden frame", { platform: "web", width: 1024, height: 768, safeArea: null, framed: true }],
  ["an Android tablet", { platform: "android", width: 1024, height: 768, safeArea: BUTTONS }],
] as const) {
  test(`on ${label} the centred dialog rises above the keyboard, its field and footer in view, and comes back as it was`, async () => {
    const run = await openFixture(options);
    const keyboard = 300;
    // A dialog with its body, field and footer.
    const down = await run.show("modal");
    const up = await run.focus("modal", "field");
    // The layer's margin stands on the keyboard (never on the bottom inset as well), the panel is
    // no taller than the room left and stays below the top margin: below the status bar where the
    // layer covers it (Android, iOS), a browser's has none.
    const top = options.platform === "android" ? BUTTONS.top + MARGIN : options.platform === "ios" ? IPAD.top + MARGIN : MARGIN;
    near(up.y + up.h, options.height - keyboard - MARGIN);
    expect(up.y).toBeGreaterThanOrEqual(top - 0.5);
    expect(up.h).toBeLessThan(down.h);
    near(up.w, down.w);
    near(up.x, down.x);
    expectFieldAndFooter(run.app, "field", "modal-footer", options.height - keyboard, top);
    // Keyboard down: the frame it had.
    expect(await run.lower("modal")).toEqual(down);
    await run.close();

    // A short dialog (a message with a field; a browser focuses the field as it opens) only moves
    // up, as tall as it is without the keyboard: in the middle of the room left above it.
    await run.show("message");
    const raised = await run.focus("message", "message-field");
    expectFieldAndFooter(run.app, "message-field", null, options.height - keyboard - MARGIN, top);
    near(raised.y + raised.h / 2, (top + options.height - keyboard - MARGIN) / 2);
    const message = await run.lower("message");
    // Without it: in the middle of the layer's room (Android's keeps the bars' insets).
    const head = options.platform === "android" ? BUTTONS.top + MARGIN : MARGIN;
    const foot = options.platform === "android" ? BUTTONS.bottom + MARGIN : MARGIN;
    near(message.y + message.h / 2, (head + options.height - foot) / 2);
    near(raised.h, message.h);
    run.app.dispose();
  });
}

test("with the keyboard down the centred dialog is where it always was: in the middle of the window", async () => {
  for (const options of [
    { platform: "ios", width: 1024, height: 768, safeArea: IPAD },
    { platform: "web", width: 1024, height: 768, safeArea: null },
    { platform: "linux", width: 1280, height: 800, safeArea: null },
  ] as const) {
    const run = await openFixture(options);
    const frame = await run.show("modal");
    near(frame.y + frame.h / 2, options.height / 2);
    near(frame.x + frame.w / 2, options.width / 2);
    run.app.dispose();
  }
});

test("a browser's pan is room taken at the top of the centred layer: the panel stays in the band in sight", async () => {
  for (const framed of [false, true]) {
    // A 300pt keyboard of which iOS Safari scrolled 120 under the top of the screen.
    const run = await openFixture({ platform: "web", width: 1024, height: 768, safeArea: null, keyboard: 180, pan: 120, framed });
    const down = await run.show("modal");
    const up = await run.focus("modal", "field");
    expect(up.y).toBeGreaterThanOrEqual(120 + MARGIN - 0.5);
    near(up.y + up.h, 768 - 180 - MARGIN);
    expectFieldAndFooter(run.app, "field", "modal-footer", 768 - 180, 120 + MARGIN);
    expect(await run.lower("modal")).toEqual(down);
    run.app.dispose();
  }
});

for (const [label, options] of [
  ["an iPhone", { platform: "ios", width: 390, height: 844, safeArea: HOME_INDICATOR }],
  ["a phone's browser", { platform: "web", width: 390, height: 844, safeArea: null }],
  ["a phone's browser, its page's keyboard read past the hidden frame", { platform: "web", width: 390, height: 844, safeArea: null, framed: true }],
  ["an Android phone", { platform: "android", width: 390, height: 844, safeArea: BUTTONS }],
] as const) {
  test(`on ${label} the dialog's paper ends a gap above the keyboard, its field and footer in view, and comes back as it was`, async () => {
    const run = await openFixture(options);
    const keyboard = 300;
    const area = options.safeArea ?? { top: 0, right: 0, bottom: 0, left: 0 };
    const down = await run.show("modal");
    // The paper's foot before: a gap above the bottom inset.
    near(down.y + down.h, options.height - area.bottom - POPUP_GAP);
    const up = await run.focus("modal", "field");
    // The keyboard covers the bottom inset: its height, not both, and the gap above it.
    near(up.y + up.h, options.height - keyboard - POPUP_GAP);
    expect(up.y).toBeGreaterThanOrEqual(area.top + POPUP_GAP - 0.5);
    expect(up.h).toBeLessThanOrEqual(mobilePopupFrame({ width: options.width, height: options.height, area, keyboard }).maxHeight + 0.5);
    expectFieldAndFooter(run.app, "field", "modal-footer", options.height - keyboard - POPUP_GAP, area.top + POPUP_GAP);
    expect(await run.lower("modal")).toEqual(down);
    run.app.dispose();
  });
}

test("on a phone's browser scrolled by its keyboard the paper stays in the band in sight", async () => {
  for (const framed of [false, true]) {
    const run = await openFixture({ platform: "web", width: 390, height: 844, safeArea: null, keyboard: 180, pan: 120, framed });
    const down = await run.show("modal");
    const up = await run.focus("modal", "field");
    near(up.y + up.h, 844 - 180 - POPUP_GAP);
    expect(up.y).toBeGreaterThanOrEqual(120 + POPUP_GAP - 0.5);
    expectFieldAndFooter(run.app, "field", "modal-footer", 844 - 180 - POPUP_GAP, 120 + POPUP_GAP);
    expect(await run.lower("modal")).toEqual(down);
    run.app.dispose();
  }
});

test("with reduced motion the dialog lands in the same place above the keyboard", async () => {
  for (const base of [
    { platform: "ios", width: 1024, height: 768, safeArea: IPAD },
    { platform: "ios", width: 390, height: 844, safeArea: HOME_INDICATOR },
  ] as const) {
    const moving = await openFixture(base);
    const still = await openFixture({ ...base, reducedMotion: true });
    await moving.show("modal");
    await still.show("modal");
    const a = await moving.focus("modal", "field");
    const b = await still.focus("modal", "field");
    expect(b).toEqual(a);
    expectFieldAndFooter(still.app, "field", "modal-footer", base.height - 300, 0);
    moving.app.dispose();
    still.app.dispose();
  }
});
