// Popups on phones (design/mobile-popups.md): every menu, select, date picker, picker bubble and
// dialog the console draws is the floating paper of More and the agent switcher there. The paper's
// place and entrance are lib/mobilePopup.ts's numbers, checked here as such; with the papers of
// tests/fixtures/mobile-popup-app.tsx this file checks what they do: choosing, cancelling, a long
// list scrolled to its end, and the desktops' dropdowns at their triggers, with no paper.
import type { Platform, SafeArea } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { mobilePopupEntrance, mobilePopupFrame, POPUP_MAX_WIDTH, POPUP_MIN_HEIGHT } from "../lib/mobilePopup";
import { layerEndsAboveKeyboard } from "../lib/softKeyboard";
import { joinDateValue, splitDateValue } from "../components/shared/DateField";

type Frame = { x: number; y: number; w: number; h: number };

/** A phone with three-button navigation: a 24pt status bar, a 48pt navigation bar. */
const BUTTONS = { top: 24, right: 0, bottom: 48, left: 0 };
/** An iPhone: its notch and home indicator. */
const HOME_INDICATOR = { top: 47, right: 0, bottom: 34, left: 0 };
/** A phone on its side: the notch at the left, the navigation bar at the right, a gesture handle. */
const SIDEWAYS = { top: 0, right: 48, bottom: 21, left: 44 };

interface Options {
  platform?: Platform;
  width?: number;
  height?: number;
  safeArea?: SafeArea | null;
  long?: boolean;
}

// What a paper does, not how it moves: reduced motion puts each in its place at once.
async function openFixture(options: Options = {}) {
  const width = options.width ?? 390;
  const height = options.height ?? 844;
  const platform = options.platform ?? "android";
  const app = await open("./fixtures/mobile-popup-app.tsx", {
    width,
    height,
    locale: "en-US",
    platform,
    safeArea: options.safeArea ?? null,
    reducedMotion: true,
    host: { params: { long: !!options.long } },
  });
  const report = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, unknown>;
  const frame = (name: string) => report()[`${name}.panel`] as Frame | undefined;
  await app.waitFor("id:close-all");
  /** Opens a popup and waits for its paper: `name` is its layer's test id or label. */
  const show = async (trigger: string, name: string) => {
    await app.press(trigger);
    await app.waitFor(name);
  };
  /** Closes what `name` names: Back on Android (the system's dismissal), Escape's owner elsewhere. */
  const dismiss = async (name: string) => {
    if (platform === "android") await app.back();
    else await app.press("id:close-all");
    await app.waitFor(name, { state: "gone" });
  };
  return { app, report, frame, show, dismiss, width, height };
}

test("the paper's place: a gap outside every inset, the keyboard in place of the bottom one", () => {
  // No insets: the gap alone, on every side; the paper is as tall as what is left.
  expect(mobilePopupFrame({ width: 390, height: 844 })).toEqual({ top: 12, right: 12, bottom: 12, left: 12, maxHeight: 820, maxWidth: 366 });
  // A status bar and a navigation bar: the gap is added to each, so the bottom one shows above the bar.
  expect(mobilePopupFrame({ width: 390, height: 844, area: BUTTONS })).toEqual({ top: 36, right: 12, bottom: 60, left: 12, maxHeight: 748, maxWidth: 366 });
  expect(mobilePopupFrame({ width: 390, height: 844, area: HOME_INDICATOR }).bottom).toBe(46);
  // The keyboard covers the navigation bar: its height replaces the inset, never both.
  expect(mobilePopupFrame({ width: 390, height: 844, area: BUTTONS, keyboard: 300 })).toEqual({ top: 36, right: 12, bottom: 312, left: 12, maxHeight: 496, maxWidth: 366 });
  // A keyboard lower than the bar (a floating one): the bar still.
  expect(mobilePopupFrame({ width: 390, height: 844, area: BUTTONS, keyboard: 20 }).bottom).toBe(60);
  // Landscape: the notch and the navigation bar at the sides, the paper no wider than its widest.
  expect(mobilePopupFrame({ width: 844, height: 390, area: SIDEWAYS })).toEqual({ top: 12, right: 60, bottom: 33, left: 56, maxHeight: 345, maxWidth: POPUP_MAX_WIDTH });
  // A narrow phone: the gaps stay, the paper takes what is left.
  expect(mobilePopupFrame({ width: 288, height: 624 }).maxWidth).toBe(264);
  // Over the bottom navigation: its room (which ends with the gap) replaces the inset and the gap,
  // unless the keyboard reaches higher; More and the agents take 62% of the page at most.
  expect(mobilePopupFrame({ width: 390, height: 844, area: { bottom: 34 }, below: 124 }).bottom).toBe(124);
  expect(mobilePopupFrame({ width: 390, height: 844, below: 78, keyboard: 300 }).bottom).toBe(312);
  expect(mobilePopupFrame({ width: 390, height: 844, below: 78, share: 0.62 }).maxHeight).toBe(523);
  // Hardly any room (a keyboard on a phone on its side): a least height, scrolling inside; never negative.
  expect(mobilePopupFrame({ width: 844, height: 390, keyboard: 320 }).maxHeight).toBe(POPUP_MIN_HEIGHT);
  expect(mobilePopupFrame({ width: 0, height: 0 }).maxWidth).toBe(0);
  // Android's dialog layer, which nsh lays out above the keyboard: the paper keeps only the gap from
  // the keyboard's top (no keyboard and no navigation bar again), and is as tall as before.
  expect(mobilePopupFrame({ width: 390, height: 844, area: BUTTONS, keyboard: 300, layerAboveKeyboard: true })).toEqual({ top: 36, right: 12, bottom: 12, left: 12, maxHeight: 496, maxWidth: 366 });
  expect(mobilePopupFrame({ width: 390, height: 844, area: BUTTONS, keyboard: 0, layerAboveKeyboard: true }).bottom).toBe(60);
  // Insets that are not numbers count for nothing.
  expect(mobilePopupFrame({ width: 390, height: 844, area: { top: Number.NaN, bottom: -3 }, keyboard: Number.NaN }).bottom).toBe(12);
});

test("an Android dialog layer is measured: one the system leaves as tall as the screen counts the keyboard itself", () => {
  // A Pixel 8a (edge to edge): the layer is the window's 914 points with a 365-point keyboard over
  // its foot. Not above the keyboard: the paper pads by the keyboard, and ends above it.
  expect(layerEndsAboveKeyboard(914, 914, 365)).toBe(false);
  expect(mobilePopupFrame({ width: 411, height: 914, area: { top: 52, bottom: 24 }, keyboard: 365, layerAboveKeyboard: false }).bottom).toBe(377);
  // A window the system resized for the keyboard: the layer is short of it by the keyboard.
  expect(layerEndsAboveKeyboard(549, 914, 365)).toBe(true);
  // Part-way through the keyboard's rise the layer may trail it: still the resized kind.
  expect(layerEndsAboveKeyboard(700, 914, 365)).toBe(true);
  // No keyboard, or no layout yet: nothing is told.
  expect(layerEndsAboveKeyboard(914, 914, 0)).toBe(false);
  expect(layerEndsAboveKeyboard(0, 914, 365)).toBe(false);
});

test("the paper comes from below the window's bottom edge, wherever it lands", () => {
  // A paper 300pt tall whose top is at 484: out of sight once its top is at the foot, 360pt (and a point) down.
  expect(mobilePopupEntrance(484, 300, 844)).toBe(361);
  // One at the top of the layer goes the whole layer down.
  expect(mobilePopupEntrance(0, 100, 844)).toBe(845);
  // Not laid out yet: a window's height down, never in view, and never the other way.
  expect(mobilePopupEntrance(0, 0, 844)).toBe(844);
  expect(mobilePopupEntrance(0, 0, 0)).toBe(1);
  expect(mobilePopupEntrance(Number.NaN, Number.NaN, Number.NaN)).toBe(1);
  // A layer whose height is unknown, or a paper hanging out of it: its own height down at least.
  expect(mobilePopupEntrance(484, 300, 0)).toBe(301);
  expect(mobilePopupEntrance(700, 300, 844)).toBe(301);
  expect(mobilePopupEntrance(-20, 300, 844)).toBe(845);
  // Tall, short, as tall as the window, in a window resized: always positive, the top past the foot.
  for (const layer of [844, 360, 1200]) {
    for (const [y, height] of [[36, 748], [500, 120], [0, 844], [200, 100]] as const) {
      if (y + height > layer) continue;
      expect(mobilePopupEntrance(y, height, layer)).toBeGreaterThan(0);
      expect(y + mobilePopupEntrance(y, height, layer)).toBeGreaterThan(layer);
    }
  }
});

test("a date picker's value: the date, and the time when it has a time field", () => {
  expect(splitDateValue("2026-03-04T09:30")).toEqual({ date: "2026-03-04", time: "09:30" });
  expect(splitDateValue("2026-03-04 09:30:15")).toEqual({ date: "2026-03-04", time: "09:30:15" });
  expect(splitDateValue("2026-03-04")).toEqual({ date: "2026-03-04", time: "" });
  expect(splitDateValue(null)).toEqual({ date: "", time: "" });
  expect(splitDateValue(["2026-03-04", null])).toEqual({ date: "", time: "" });
  expect(joinDateValue("2026-03-17", "09:30", true, "2026-01-01")).toBe("2026-03-17T09:30");
  expect(joinDateValue("2026-03-17", "09:30", false, "2026-01-01")).toBe("2026-03-17");
  // A time set before any date: today's; a date with no time yet: midnight.
  expect(joinDateValue("", "10:15", true, "2026-01-01")).toBe("2026-01-01T10:15");
  expect(joinDateValue("2026-03-17", "", true, "2026-01-01")).toBe("2026-03-17T00:00");
});

test("a tall list scrolls inside the paper: its last rows are reached, and a long dialog's actions", async () => {
  const run = await openFixture({ safeArea: BUTTONS, long: true });
  // The last of a long menu's commands is chosen from inside the paper (it scrolls there).
  await run.show("id:menu", "Topic");
  await run.app.scroll("label:Rename", 4000);
  await run.app.press("label:More 29");
  await run.app.waitUntil(() => run.report().chosen === "more29");
  // A long dialog: its body scrolls, its actions stay in the paper and are pressed there.
  await run.show("id:open-modal", "modal");
  await run.app.press("id:modal-save");
  await run.app.waitFor("id:modal-save", { state: "gone" });
  run.app.dispose();
});

test("the papers keep what their popups do: choosing, cancelling, their names and roles", async () => {
  const run = await openFixture({ safeArea: BUTTONS });
  const { app } = run;
  const chosen = () => run.report().chosen;

  // A menu: its commands are menu items by name, a disabled one inert, a choice closes the paper.
  await run.show("id:menu", "Topic");
  await app.waitFor("text:TOPIC");
  await expect(app.press("role:menuitem[Locked]")).rejects.toThrow();
  await app.press("role:menuitem[Delete]");
  await app.waitUntil(() => chosen() === "delete");
  await app.waitFor("text:TOPIC", { state: "gone" });
  // Cancelled (Back): nothing chosen, the paper gone.
  await run.show("id:menu", "Topic");
  await run.dismiss("Topic");
  await app.waitFor("text:TOPIC", { state: "gone" });
  expect(chosen()).toBe("delete");

  // A select: a row pressed is reported, and the paper goes.
  await run.show("label:Plain", "select-popup");
  await app.press("role:option[Choice 3]");
  await app.waitUntil(() => chosen() === "select:v3");
  await app.waitFor("id:select-popup-list", { state: "gone" });

  // A searchable select: its filter narrows the rows.
  await run.show("label:Searchable", "search-popup");
  await app.type("id:search-popup-filter", "Choice 2");
  await app.waitFor("role:option[Choice 0]", { state: "gone" });
  await app.press("role:option[Choice 2]");
  await app.waitUntil(() => chosen() === "search:v2");

  // A settings list and a picker bubble.
  await run.show("label:Unit", "unit-popup");
  await app.press("role:option[hours]");
  await app.waitUntil(() => chosen() === "unit:3600");
  await run.show("id:picker", "picker-popup");
  await app.press("id:picker-option-v0");
  await app.waitUntil(() => chosen() === "picker:v0");
  await app.waitFor("id:picker-option-v0", { state: "gone" });

  // A date and time picker: a day sets the date, keeps the time and closes the paper.
  await run.show("label:Run at", "date-popup");
  await app.press("id:date-popup-content >> text:17");
  await app.waitUntil(() => chosen() === "date:2026-03-17T09:30");
  await app.waitFor("id:date-popup-content", { state: "gone" });
  // One that clears: no button while there is no date, then it clears and closes.
  await run.show("label:Since", "since-popup");
  expect(app.count("id:since-popup-clear")).toBe(0);
  await app.press("id:since-popup-content >> text:17");
  await app.waitUntil(() => String(chosen()).startsWith("since:20"));
  await app.waitFor("id:since-popup-content", { state: "gone" });
  await run.show("label:Since", "since-popup");
  await app.press("id:since-popup-clear");
  await app.waitUntil(() => chosen() === "since:");

  // The attachment sources: a choice is reported.
  await run.show("id:open-attach", "attach");
  await app.press("id:attach-files");
  await app.waitUntil(() => chosen() === "attach:files");
  app.dispose();
});

for (const [label, options] of [
  ["a desktop window", { platform: "linux", width: 1280, height: 800 }],
  ["a tablet-wide desktop window", { platform: "linux", width: 800, height: 800 }],
] as const) {
  test(`${label} keeps its dropdowns at their triggers: no paper is made`, async () => {
    const run = await openFixture(options);
    const { app } = run;
    // The menu, the lists and the calendars are nsh/base's popups at the trigger: no paper is made.
    await app.press("id:menu");
    await app.waitFor("role:menuitem[Rename]");
    expect(run.frame("Topic")).toBeUndefined();
    await app.press("role:menuitem[Rename]");
    await app.waitUntil(() => run.report().chosen === "rename");
    await app.press("label:Plain");
    await app.waitFor("role:menuitemcheckbox[Choice 3]");
    await app.press("role:menuitemcheckbox[Choice 3]");
    await app.waitUntil(() => run.report().chosen === "select:v3");
    await app.press("id:picker");
    await app.waitFor("id:picker-tail");
    await app.press("id:picker-option-v0");
    await app.waitUntil(() => run.report().chosen === "picker:v0");
    for (const name of ["Topic", "select-popup", "picker-popup", "unit-popup", "date-popup"]) expect(run.frame(name)).toBeUndefined();
    app.dispose();
  });
}
