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
import { backButtonCircle, circleButtonClass, CIRCLE_BUTTON_SIZES, type CircleButtonSize } from "../components/ui";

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
