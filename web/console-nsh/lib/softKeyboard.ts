// The software keyboard, for a back arrow that lowers it before it leaves the view: a phone's
// keyboard covers the view, and the first tap of the arrow closes it, as the system's Back does
// on Android (the system closes the keyboard itself before the app hears its Back).
//
// Whether the keyboard is up comes from its frame (`keyboardFrame()`, native on Android and iOS,
// the visual viewport on the web). A focused field alone is not a keyboard: with a hardware
// keyboard the field has the focus and nothing covers the view. The Android app reads the frame
// from the system's keyboard insets from the start, so there a zero frame is no software keyboard,
// whatever has the focus. On the web, until the frame has reported a keyboard once in this run,
// there is no telling that it reports one at all (a browser that does not shrink its visual
// viewport), and the focused field counts. The desktops have no software keyboard.
import { effect, Keyboard, keyboardFrame, platform, signal, untracked } from "nsh";

export interface SoftKeyboardState {
  /** The desktops' idiom: no software keyboard. */
  desktop: boolean;
  /** The host reports the keyboard's frame from the start (the Android app): a zero frame is no
   * keyboard, even before it has reported one, with a hardware keyboard typing in a focused field. */
  frameNative: boolean;
  /** The keyboard's height over the surface now (0 when hidden). While it is still going down it
   * counts as up: a second tap then only lowers it again, and never leaves by accident. */
  height: number;
  /** The frame has reported a keyboard in this run: it is the one to believe. */
  frameReported: boolean;
  /** A text field of the view has the focus. */
  fieldFocused: boolean;
}

/** Whether the software keyboard covers the view (see above). */
export function softKeyboardUp(state: SoftKeyboardState): boolean {
  if (state.desktop) return false;
  if (state.height > 0) return true;
  if (state.frameNative || state.frameReported) return false;
  return state.fieldFocused;
}

let frameReported = false;
effect(() => {
  if (keyboardFrame().height > 0) frameReported = true;
});

/**
 * Lowers the software keyboard if it is up and reports whether it did: a back arrow then stays
 * where it is, and its next tap goes back. The field loses the focus and keeps its text; nothing
 * gives the focus back. `fieldFocused` tells whether the view's text field has the focus.
 */
export function dismissSoftKeyboard(fieldFocused: boolean): boolean {
  const up = softKeyboardUp({
    desktop: platform.desktop,
    frameNative: platform.os === "android",
    height: untracked(keyboardFrame).height,
    frameReported,
    fieldFocused,
  });
  if (up) Keyboard.dismiss();
  return up;
}

// Where the software keyboard leaves a dialog's layer in view (components/ui.tsx DialogLayer: the
// phone paper and the centred panel). One answer for every layer, so that they all stand on the
// same keyboard:
//
// - Android app: nsh draws a dialog in a window of its own. Where the system resizes that window
//   for the keyboard, the layer already ends at the keyboard's top, and `keyboardFrame()` is only
//   what it is short of the window (`layerAboveKeyboard`). Where it does not (edge to edge, as
//   Android 15 enforces: the window keeps the screen's height and the keyboard lies over its
//   foot), the keyboard is counted as on iOS. Which one is measured, not assumed: a dialog's layer
//   reports its height while the keyboard is up (`noteDialogLayerHeight`). Assuming the first on a
//   Pixel 8a stood the paper under the keyboard, a bottom inset lower than without it.
// - iOS app: `keyboardFrame()`, the keyboard over the surface's foot; the layer does not shrink.
// - Browser: the layer is fixed to the layout viewport, which the keyboard does not shrink; the
//   keyboard shrinks the visual viewport only, and iOS Safari also scrolls that down the layer
//   (`visualViewport.offsetTop`) to bring the focused field into view. What is in sight of the
//   layer is then the band from `offsetTop` to `offsetTop + height`: the keyboard covers the
//   layer's foot below it (as nsh's `keyboardFrame()` measures it), and the pan hides as much of
//   its top. Counting only the first, a panel laid out in the rest stood partly above the top of
//   the screen. While the page is zoomed both are 0, as nsh's frame is. The viewport read is the
//   page's (`pageWindow`), not the app's own window: nsh runs the app in a hidden frame, whose
//   viewport is 0 tall and never moves.

/** What a browser tells of its visual viewport (the parts of `window` read here). */
export interface BrowserViewport {
  /** The layout viewport's height (`innerHeight`): a fixed layer's. */
  innerHeight?: number;
  visualViewport?: { height?: number; offsetTop?: number; scale?: number } | null;
}

/** Where the keyboard leaves a layer that fills the window in view. */
export interface KeyboardCover {
  /** The keyboard's height over the layer's foot (0 while it is down). */
  keyboard: number;
  /** How much of the layer's top is scrolled out of sight above the screen (a browser's pan, 0 elsewhere). */
  pan: number;
  /** The platform already lays the layer out above the keyboard (Android): `keyboard` is what the
   * layer is short of the window, never room to keep again (lib/mobilePopup.ts). */
  layerAboveKeyboard: boolean;
}

const finite = (value: unknown) => (typeof value === "number" && Number.isFinite(value) ? value : 0);

/** The keyboard's cover of a fixed layer as the browser's visual viewport tells it (see above). */
export function browserKeyboardCover(view: BrowserViewport): { keyboard: number; pan: number } {
  const vv = view.visualViewport;
  const layer = finite(view.innerHeight);
  const height = finite(vv?.height);
  if (!vv || layer <= 0 || height <= 0 || finite(vv.scale) > 1.01) return { keyboard: 0, pan: 0 };
  const pan = Math.max(0, Math.min(layer, finite(vv.offsetTop)));
  return { keyboard: Math.max(0, Math.round(layer - (pan + height))), pan: Math.round(pan) };
}

type Listens = { addEventListener?: (type: string, listener: () => void) => void };

/** A window as read here: its viewport, its events, and the frame it is in. */
export type BrowserWindow = BrowserViewport & Listens & { frameElement?: { ownerDocument?: { defaultView?: unknown } | null } | null };

/**
 * The page's window, whose viewport the keyboard shrinks. nsh's web runtime runs the app in a
 * hidden frame of the page (nsh-platform-web, browser/runtime.js): the app's `globalThis` is that
 * frame's window, 0 tall, its visual viewport too, and no keyboard ever resizes it. The page is
 * the window of the frame's `ownerDocument`. A page with an opaque origin (a `sandbox` without
 * `allow-same-origin`) runs the app in its own realm: no frame, and `realm` is the page.
 */
export function pageWindow(realm: BrowserWindow = globalThis as unknown as BrowserWindow): BrowserWindow {
  let page: unknown;
  try {
    page = realm.frameElement?.ownerDocument?.defaultView;
  } catch {
    // A frame in a page of another origin: there is only its own window to read.
  }
  return typeof page === "object" && page !== null ? (page as BrowserWindow) : realm;
}

/**
 * The keyboard's cover of a fixed layer as the visual viewport of `realm`'s page tells it, kept as
 * that viewport moves (reactive); null where the page has no visual viewport (an old or headless
 * engine).
 */
export function watchBrowserKeyboard(realm?: BrowserWindow): (() => { keyboard: number; pan: number }) | null {
  const page = pageWindow(realm);
  const vv = page.visualViewport as (BrowserViewport["visualViewport"] & Listens) | undefined;
  if (typeof vv !== "object" || vv === null) return null;
  const cover = signal(browserKeyboardCover(page));
  const read = () => {
    const next = browserKeyboardCover(page);
    const now = untracked(cover);
    if (next.keyboard !== now.keyboard || next.pan !== now.pan) cover.set(next);
  };
  vv.addEventListener?.("resize", read);
  vv.addEventListener?.("scroll", read);
  page.addEventListener?.("resize", read);
  return cover;
}

const browserCover = platform.os === "web" ? watchBrowserKeyboard() : null;

// Headless tests draw no software keyboard: a fixture stands one in (its height over the foot of
// the window, and a browser's pan), and every dialog layer then stands on it as on a real one. A
// stand-in shrinks no window, Android's either: it is counted wherever it is.
const keyboardStandIn = signal<{ keyboard: number; pan: number } | null>(null);

/** For tests: a software keyboard `height` tall over the foot of the window (null: the real one), the layers scrolled `pan` down. */
export function standInKeyboard(height: number | null, pan = 0) {
  keyboardStandIn.set(height === null ? null : { keyboard: Math.max(0, height), pan: Math.max(0, pan) });
}

/**
 * Whether a layer `layerHeight` tall in a window `windowHeight` tall ends above a keyboard
 * `keyboard` tall: it is short of the window by most of the keyboard's height. (Not all of it: the
 * two are not always reported in the same frame.)
 */
export function layerEndsAboveKeyboard(layerHeight: number, windowHeight: number, keyboard: number): boolean {
  return keyboard > 0 && layerHeight > 0 && layerHeight <= windowHeight - keyboard / 2;
}

// Android: whether the system lays a dialog's window out above the keyboard, as last measured.
// Until a dialog has stood over a keyboard it is taken not to (edge to edge).
const androidLayerShrinks = signal(false);

/**
 * A dialog layer's height in a window `windowHeight` tall (its `onLayout`): on Android, while the
 * keyboard is up, it tells whether the system ends the layer above the keyboard.
 */
export function noteDialogLayerHeight(layerHeight: number, windowHeight: number) {
  if (platform.os !== "android") return;
  const keyboard = untracked(keyboardFrame).height;
  if (!(keyboard > 0) || !(layerHeight > 0)) return;
  const shrinks = layerEndsAboveKeyboard(layerHeight, windowHeight, keyboard);
  if (shrinks !== untracked(androidLayerShrinks)) androidLayerShrinks.set(shrinks);
}

/** Where the software keyboard leaves a dialog's layer in view now (reactive; see above). */
export function keyboardCover(): KeyboardCover {
  const standIn = keyboardStandIn();
  if (standIn) return { ...standIn, layerAboveKeyboard: false };
  if (browserCover) return { ...browserCover(), layerAboveKeyboard: false };
  return { keyboard: keyboardFrame().height, pan: 0, layerAboveKeyboard: platform.os === "android" && androidLayerShrinks() };
}
