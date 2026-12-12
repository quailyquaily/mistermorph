// Every page-bar back arrow is the standard round icon button (CircleButton, plain), as the TODO
// head's view tabs are. On a phone it is the first island of the floating row
// (components/frame/phoneBar.tsx, design/floating-page-bar.md): a 44pt circle (BAR_BUTTON_SIZE, the
// 16pt arrow in its middle) on an island's ground, 12pt from the screen's side and 8pt below the
// row's top, in a row 52pt tall. For MobileBar (Contacts, Memories, Skills) and a PageBar with a
// `back` (Chat, TODO, Settings, the skill store). Context's arrow, the one that also shows on wide
// windows, keeps its 32pt desktop size there, round too, in the 57pt bar. Back presses and
// accessible names stay as they were. Headless nsh has no style query, so the circle is checked on
// the classes BackButton draws with (circleButtonClass of backButtonCircle) and its geometry on the
// frames, on Android and the web, light and dark. The real pages' back navigation: contacts,
// memories, todo, context, skills-store, audit and android tests.
import { expect, open, test } from "nsh/test";
import { backButtonCircle, BAR_ICON_SIZE, circleButtonClass, CIRCLE_BUTTON_SIZES, type CircleButtonSize } from "../components/ui";
import { PHONE_BAR_ISLAND, PHONE_BAR_SIDE, PHONE_BAR_TOP } from "../components/frame/phoneBar";

type Frame = { x: number; y: number; w: number; h: number };

const BARS = ["mobile-bar", "page-bar", "desktop-bar"];

async function openBars(width: number, platform: "linux" | "android", colorScheme: "light" | "dark" = "light") {
  const app = await open("./fixtures/mobile-back-button-app.tsx", { width, height: 900, platform, locale: "en-US", colorScheme });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  const needed = ["index", "head-action", ...BARS, ...BARS.flatMap((bar) => [`${bar}.back`, `${bar}.back-icon`])];
  await app.waitUntil(() => needed.every((name) => Boolean(frames()[name])));
  await app.wait(100);
  return { app, frames: frames() };
}

const centerX = (frame: Frame) => frame.x + frame.w / 2;
const centerY = (frame: Frame) => frame.y + frame.h / 2;
const right = (frame: Frame) => frame.x + frame.w;

/** A back arrow is a `side` circle with its 16pt arrow in the middle. */
function expectCircle(frames: Record<string, Frame>, bar: string, side: number) {
  const back = frames[`${bar}.back`];
  const icon = frames[`${bar}.back-icon`];
  expect(Math.abs(back.w - side)).toBeLessThan(0.5);
  expect(Math.abs(back.h - side)).toBeLessThan(0.5);
  expect(Math.abs(icon.w - BAR_ICON_SIZE)).toBeLessThan(0.5);
  expect(Math.abs(icon.h - BAR_ICON_SIZE)).toBeLessThan(0.5);
  expect(Math.abs(centerX(icon) - centerX(back))).toBeLessThanOrEqual(0.5);
  expect(Math.abs(centerY(icon) - centerY(back))).toBeLessThanOrEqual(0.5);
}

test("a back arrow is drawn as a plain circle button: round, the bar's side, the plain fills", () => {
  const classes = (size: CircleButtonSize) => circleButtonClass({ size, variant: "plain" }).split(/\s+/);
  // Phones: the bar size, a 44pt circle, whatever the page asks for on wide windows.
  expect(backButtonCircle(true)).toBe("lg");
  expect(backButtonCircle(true, "xs")).toBe("lg");
  // Wide windows: the bar size, or the page's (Context's 32pt).
  expect(backButtonCircle(false)).toBe("lg");
  expect(backButtonCircle(false, "sm")).toBe("md");
  expect(backButtonCircle(false, "xs")).toBe("sm");
  expect(CIRCLE_BUTTON_SIZES.lg).toBe(44);
  expect(CIRCLE_BUTTON_SIZES.md).toBe(38);
  expect(CIRCLE_BUTTON_SIZES.sm).toBe(32);
  for (const [size, side] of [["lg", "size-11"], ["md", "size-[38px]"], ["sm", "size-8"]] as const) {
    const look = classes(size);
    // Round, the glyph in the middle, as the TODO head's tabs; the plain button's hover and press.
    for (const c of ["rounded-full", side, "items-center", "justify-center", "hover:bg-hover", "active:bg-press"]) expect(look).toContain(c);
    // No square corners, no fill or ring at rest.
    for (const c of look) expect(/^rounded-\(|^bg-|^border/.test(c)).toBe(false);
  }
});

// The phone gutter (the TODO head's): 12pt up to 620pt wide, 14pt up to 980. The floating row is
// 12pt in from the screen's sides whatever the gutter.
const PHONES = [
  { name: "an Android phone", width: 390, platform: "android" as const, gutter: 12, colorScheme: "light" as const },
  { name: "an Android phone in dark mode", width: 390, platform: "android" as const, gutter: 12, colorScheme: "dark" as const },
  { name: "a phone-wide web window", width: 390, platform: "linux" as const, gutter: 12, colorScheme: "light" as const },
  { name: "a phone-wide web window in dark mode", width: 390, platform: "linux" as const, gutter: 12, colorScheme: "dark" as const },
  { name: "a tablet-wide phone layout", width: 800, platform: "linux" as const, gutter: 14, colorScheme: "light" as const },
];

for (const item of PHONES) {
  test(`on ${item.name} every page-bar back arrow is the floating row's 44pt circle, as big as the TODO head's view tab`, async () => {
    const { app, frames } = await openBars(item.width, item.platform, item.colorScheme);
    const toggle = frames["head-action"];
    // The reference: the last of the views' tabs, a 44pt circle, the phone gutter in from the head's end.
    expect(Math.abs(toggle.w - 44)).toBeLessThan(0.5);
    expect(Math.abs(toggle.h - 44)).toBeLessThan(0.5);
    expect(Math.abs(right(frames.index) - right(toggle) - item.gutter)).toBeLessThan(0.5);
    for (const bar of BARS) {
      const back = frames[`${bar}.back`];
      expect(Math.abs(back.w - toggle.w)).toBeLessThan(0.5);
      expect(Math.abs(back.h - toggle.h)).toBeLessThan(0.5);
      // The row: its 8pt top gap and its 44pt islands, the back circle 12pt in from the side.
      expect(Math.abs(frames[bar].h - (PHONE_BAR_TOP + PHONE_BAR_ISLAND))).toBeLessThan(0.5);
      expect(Math.abs(back.y - frames[bar].y - PHONE_BAR_TOP)).toBeLessThanOrEqual(0.5);
      expect(Math.abs(back.x - frames[bar].x - PHONE_BAR_SIDE)).toBeLessThan(0.5);
      expectCircle(frames, bar, 44);
    }
    // Each circle lies on an island's ground, and each bar has its title, plain.
    expect(app.count("id:phone-bar-title")).toBe(BARS.length);
    for (const id of ["mobile-back-island", "page-back-island", "desktop-back-island"]) expect(app.count(`id:${id}`)).toBe(1);
  });
}

for (const colorScheme of ["light", "dark"] as const) {
  test(`on a desktop (${colorScheme}) a page-bar back arrow keeps the size its page gives it`, async () => {
    const { frames } = await openBars(1280, "linux", colorScheme);
    // Context's arrow: the 32pt it always had on wide windows, now a 32pt circle.
    expectCircle(frames, "desktop-bar", 32);
    // With no desktop size the bar's size holds everywhere.
    expectCircle(frames, "page-bar", 44);
    expectCircle(frames, "mobile-bar", 44);
  });
}

test("the back arrows keep their accessible names and presses", async () => {
  const { app } = await openBars(390, "android");
  const presses = () => app.texts().find((text) => text.startsWith("presses:")) ?? "";
  // Named by their labels (MobileBar's backLabel, BackButton's title).
  expect(app.count("label:Contacts")).toBe(1);
  expect(app.count("label:Topics")).toBe(1);
  await app.press("id:mobile-back");
  await app.press("id:page-back");
  await app.press("id:desktop-back");
  await app.waitUntil(() => presses() === "presses:mobile-bar,page-bar,desktop-bar");
});
