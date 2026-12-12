// Settings › General's Theme row and the Themes dialog (components/settings/ThemePicker.tsx).
// The row is quiet: the Theme label, the current theme's name, line and picture, no light/dark word
// and no "Change theme" button; the whole row is one button (its label, its empty middle and its
// trailing picture all open the same dialog; Enter and Space too) and the dialog sits beside it, not
// in it. The dialog lays every theme out in equal columns: two on phones, three on desktops, by the
// layout's own breakpoint (lib/layout.ts, 980pt), changing with the window; a short last row keeps
// its cards the others' width at its start, long names wrap inside their card, and nothing passes
// the dialog's sides. Frames come from tests/fixtures/theme-picker-app.tsx (`onPartLayout`); the
// whole console's row is checked last.
import type { App, Platform } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { THEMES } from "../lib/core/themes.js";
import { MOBILE_BREAKPOINT } from "../lib/layout";
import { openConsole } from "./harness";

type Frame = { x: number; y: number; w: number; h: number };

const KEY = "mistermorph.theme";
const LIGHT = ["light1", "light2", "light3", "light4", "light5", "light6", "light7"];
const DARK = ["dark1", "dark2", "dark3", "dark4", "dark5"];
const REAL_LIGHT = THEMES.filter((theme) => theme.scheme === "light").map((theme) => theme.id);
const REAL_DARK = THEMES.filter((theme) => theme.scheme === "dark").map((theme) => theme.id);
/** The gap between cards (`gap-3`). */
const GAP = 12;

async function openPicker(width: number, options: { platform?: Platform; height?: number } = {}) {
  const app = await open("./fixtures/theme-picker-app.tsx", {
    width,
    height: options.height ?? 844,
    platform: options.platform ?? "linux",
    locale: "en-US",
    reducedMotion: true,
    host: {
      handlers: {
        "morph.boot": {
          runtime: "web",
          origin: "http://console.test",
          basePath: "/",
          location: "/",
          kv: { "quail-language": "en" },
          session: {},
          languages: ["en-US"],
          desktopVersion: "",
          features: [],
        },
        "morph.kv.set": null,
        "morph.themeColor": null,
      },
    },
  });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  await app.waitFor("id:settings-theme-row");
  return { app, frames };
}

const say = (what: string, value: unknown) => `${what}: ${JSON.stringify(value)}`;
function check(ok: boolean, what: string, value: unknown) {
  const at = say(what, value);
  expect({ at, ok }).toEqual({ at, ok: true });
}
function expectInside(inner: Frame, outer: Frame, what: string) {
  const ok =
    inner.x >= outer.x - 0.5 && inner.y >= outer.y - 0.5 && inner.x + inner.w <= outer.x + outer.w + 0.5 && inner.y + inner.h <= outer.y + outer.h + 0.5;
  check(ok, `${what} inside`, { inner, outer });
}

/** Waits until every card of `ids` and its group have reported, at the given column count. */
async function measured(app: App, frames: () => Record<string, Frame>, groups: Record<string, string[]>, columns: number) {
  await app.waitUntil(() =>
    Object.entries(groups).every(([scheme, ids]) => {
      const group = frames()[`group:${scheme}`];
      const first = frames()[`card:${ids[0]}`];
      return group && first && ids.every((id) => frames()[`card:${id}`] && frames()[`copy:${id}`]) && Math.abs(first.w - cardWidth(group, columns)) <= 1;
    }),
  );
  await app.wait(100);
  return frames();
}

const cardWidth = (group: Frame, columns: number) => (group.w - GAP * (columns - 1)) / columns;

/** The cards `ids` of a group laid out in rows of `columns` equal cards, the last row short. */
function expectGrid(all: Record<string, Frame>, scheme: string, ids: string[], columns: number, windowWidth: number) {
  const group = all[`group:${scheme}`];
  check(group.x >= 0 && group.x + group.w <= windowWidth + 0.5, `the ${scheme} group in the window`, { group, windowWidth });
  const width = cardWidth(group, columns);
  const rows: number[] = [];
  // Headless frames are whole points: a third of a width may be one point off.
  ids.forEach((id, index) => {
    const card = all[`card:${id}`];
    const column = index % columns;
    const row = Math.floor(index / columns);
    rows[row] = (rows[row] ?? 0) + 1;
    check(Math.abs(card.w - width) <= 1, `card ${id} one column wide`, { card, width });
    check(Math.abs(card.x - (group.x + column * (width + GAP))) <= 1, `card ${id} in column ${column}`, { card, group });
    expectInside(card, group, `card ${id}`);
    if (column > 0) {
      const before = all[`card:${ids[index - 1]}`];
      check(Math.abs(card.y - before.y) <= 0.5 && Math.abs(card.h - before.h) <= 1, `card ${id} beside the one before, as tall`, { card, before });
    } else if (index > 0) {
      const above = all[`card:${ids[index - columns]}`];
      check(card.y >= above.y + above.h + GAP - 1, `card ${id} under the row before`, { card, above });
    }
    // Its name and line: inside the card, clear of its border.
    expectInside(all[`copy:${id}`], { x: card.x + 1, y: card.y + 1, w: card.w - 2, h: card.h - 2 }, `the text of ${id}`);
  });
  const expected = Array.from({ length: Math.ceil(ids.length / columns) }, (_, row) => Math.min(columns, ids.length - row * columns));
  check(JSON.stringify(rows) === JSON.stringify(expected), `${scheme} rows`, { rows, expected });
}

for (const width of [320, 390, 430, MOBILE_BREAKPOINT]) {
  test(`a ${width}pt phone: the dialog has two columns, short last rows, long names inside their cards`, async () => {
    const { app, frames } = await openPicker(width, { platform: "android" });
    await app.press("id:use-many");
    await app.press("id:settings-theme-row");
    await app.waitFor("id:settings-themes");
    const all = await measured(app, frames, { light: LIGHT, dark: DARK }, 2);
    expectGrid(all, "light", LIGHT, 2, width);
    expectGrid(all, "dark", DARK, 2, width);
    // A long name wraps onto more lines than a short one beside it.
    check(all["copy:light1"].h > all["copy:light2"].h, "a long name wraps", { long: all["copy:light1"], short: all["copy:light2"] });
    check(all["copy:light3"].h > all["copy:light4"].h, "an unbroken long name wraps", { long: all["copy:light3"], short: all["copy:light4"] });
    // Every name is laid out inside the window (texts past its right edge are left out).
    for (const name of ["Paper", "Last light", "Dark 5"]) expect(app.texts()).toContain(name);
  });
}

for (const width of [MOBILE_BREAKPOINT + 1, 1280]) {
  test(`a ${width}pt desktop: the dialog has three columns, short last rows`, async () => {
    const { app, frames } = await openPicker(width);
    await app.press("id:use-many");
    await app.press("id:settings-theme-row");
    await app.waitFor("id:settings-themes");
    const all = await measured(app, frames, { light: LIGHT, dark: DARK }, 3);
    expectGrid(all, "light", LIGHT, 3, width);
    expectGrid(all, "dark", DARK, 3, width);
  });
}

test("the columns follow the window across the breakpoint while the dialog is open", async () => {
  const { app, frames } = await openPicker(1280);
  await app.press("id:use-many");
  await app.press("id:settings-theme-row");
  await app.waitFor("id:settings-themes");
  expectGrid(await measured(app, frames, { light: LIGHT, dark: DARK }, 3), "light", LIGHT, 3, 1280);
  await app.setViewport(390, 844);
  expectGrid(await measured(app, frames, { light: LIGHT, dark: DARK }, 2), "light", LIGHT, 2, 390);
  await app.setViewport(MOBILE_BREAKPOINT + 1, 844);
  expectGrid(await measured(app, frames, { light: LIGHT, dark: DARK }, 3), "dark", DARK, 3, MOBILE_BREAKPOINT + 1);
  await app.setViewport(MOBILE_BREAKPOINT, 844);
  expectGrid(await measured(app, frames, { light: LIGHT, dark: DARK }, 2), "dark", DARK, 2, MOBILE_BREAKPOINT);
});

test("the real themes: each group in rows of equal cards, every theme once, the current one ticked", async () => {
  for (const [width, columns] of [
    [390, 2],
    [1280, 3],
  ] as const) {
    const { app, frames } = await openPicker(width, { platform: width > MOBILE_BREAKPOINT ? "linux" : "android" });
    await app.press("id:settings-theme-row");
    await app.waitFor("id:settings-themes");
    const all = await measured(app, frames, { light: REAL_LIGHT, dark: REAL_DARK }, columns);
    expectGrid(all, "light", REAL_LIGHT, columns, width);
    expectGrid(all, "dark", REAL_DARK, columns, width);
    for (const theme of THEMES) expect(app.count(`id:settings-theme-${theme.id}`)).toBe(1);
    // The groups keep their light and dark heads.
    expect(app.shows("id:settings-themes-light >> text:/^light · 3$/i")).toBe(true);
    expect(app.shows("id:settings-themes-dark >> text:/^dark · 2$/i")).toBe(true);
    expect(app.count("id:settings-theme-current")).toBe(1);
    expect(app.shows("id:settings-theme-aojashin >> id:settings-theme-current")).toBe(true);
  }
});

test("a group with no themes is left out", async () => {
  const { app } = await openPicker(1280);
  await app.press("id:use-light");
  await app.press("id:settings-theme-row");
  await app.waitFor("id:settings-themes");
  expect(app.count("id:settings-themes-light")).toBe(1);
  expect(app.count("id:settings-themes-dark")).toBe(0);
});

test("the row is quiet: the Theme label and the current theme, no light/dark word, no Change theme button", async () => {
  for (const width of [390, 1280]) {
    const { app } = await openPicker(width, { platform: width > MOBILE_BREAKPOINT ? "linux" : "android" });
    expect(app.texts().slice(1, 4)).toEqual(["Theme", "Aojashin", "Slate blue on cool paper"]);
    expect(app.shows("id:settings-theme >> text:Slate blue on cool paper")).toBe(true);
    expect(app.shows("id:settings-theme-preview")).toBe(true);
    for (const word of ["Light", "Dark", "Change theme"]) expect(app.shows(`id:settings-theme >> text:${word}`)).toBe(false);
    expect(app.count("id:settings-theme-change")).toBe(0);
    // One control: the row, named by its label and the current theme.
    expect(app.count("id:settings-theme >> role:button")).toBe(1);
    expect(app.count("role:button[Theme, Aojashin]")).toBe(1);
  }
});

test("the label, the empty middle and the trailing picture each open the one dialog; it closes back to the row", async () => {
  const { app } = await openPicker(1280);
  for (const part of ["id:settings-theme-label", "id:settings-theme-row", "id:settings-theme-preview", "id:settings-theme-trailing"]) {
    await app.press(part);
    await app.waitFor("id:settings-themes");
    expect(app.count("id:settings-themes")).toBe(1);
    // The dialog is not inside the row's button: its cards are no controls in a control.
    expect(app.count("id:settings-theme-row >> id:settings-themes")).toBe(0);
    expect(app.count("id:settings-theme-row >> id:settings-theme-aojashin")).toBe(0);
    await app.press("id:settings-themes >> label:Close");
    await app.waitFor("id:settings-themes", { state: "gone" });
  }
  // Escape closes it too.
  await app.press("id:settings-theme-row");
  await app.waitFor("id:settings-themes");
  await app.keyboard.press("escape");
  await app.waitFor("id:settings-themes", { state: "gone" });
});

for (const key of ["enter", "space"]) {
  test(`the keyboard: the row is one Tab stop, ${key} opens the dialog, and closing it gives the row the focus back`, async () => {
    const { app } = await openPicker(1280);
    // Tab: the button before the row, then the row.
    await app.keyboard.press("tab");
    await app.keyboard.press("tab");
    await app.keyboard.press(key);
    await app.waitFor("id:settings-themes");
    expect(app.shows("text:before=0")).toBe(true);
    await app.keyboard.press("escape");
    await app.waitFor("id:settings-themes", { state: "gone" });
    // Back on the row: the same key opens the dialog again.
    await app.keyboard.press(key);
    await app.waitFor("id:settings-themes");
    await app.press("id:settings-themes >> label:Close");
    await app.waitFor("id:settings-themes", { state: "gone" });
    // One stop: the next one is the button after the row.
    await app.keyboard.press("tab");
    await app.keyboard.press(key);
    await app.press("id:settings-theme-row");
    await app.waitFor("id:settings-theme-light1");
  });
}

test("many choices on a small phone: the dialog scrolls to the last card and no further", async () => {
  const height = 480;
  const { app, frames } = await openPicker(320, { platform: "android", height });
  await app.press("id:use-many");
  await app.press("id:settings-theme-row");
  await app.waitFor("id:settings-themes");
  const all = await measured(app, frames, { light: LIGHT, dark: DARK }, 2);
  const last = all["card:dark5"];
  check(last.y + last.h > height, "the last card starts below the window", last);
  await app.scroll("id:settings-themes-dark", 100000);
  // At its end: how far it went (the refused step names it), which brings the last card in whole.
  const refused = await app.scroll("id:settings-themes-dark", 1).then(() => "", String);
  const end = Number(/it is at ([\d.]+)/.exec(refused)?.[1] ?? NaN);
  check(last.y + last.h - end <= height && last.y - end >= 0, "the last card on screen at the end", { last, end, refused });
  await app.press("id:settings-theme-dark5");
});

test("choosing a theme ticks it, survives closing and reopening, is kept, and comes back on the next start", async () => {
  for (const platform of ["android", undefined] as const) {
    const setup = { location: "/e/default/settings/general", platform, width: platform ? 390 : 1280 };
    const { app } = await openConsole(setup);
    /** What the device keeps: the phone app's storage, the browser's through its host. */
    const kept = () =>
      platform
        ? app.storage()[KEY]
        : app.host
            .calls()
            .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === KEY)
            .map((call) => String((call.data as any)?.value))
            .join();
    const ticked = (of: App) => {
      expect(of.count("id:settings-theme-current")).toBe(1);
      expect(of.shows("id:settings-theme-bunko >> id:settings-theme-current")).toBe(true);
    };
    await app.waitFor("id:settings-theme-row");
    await app.press("id:settings-theme-row");
    await app.waitFor("id:settings-theme-bunko");
    await app.press("id:settings-theme-bunko");
    await app.waitUntil(() => kept() === "bunko");
    ticked(app);
    await app.press("id:settings-themes >> label:Close");
    await app.waitFor("id:settings-themes", { state: "gone" });
    expect(app.count("role:button[Theme, Bunkō]")).toBe(1);
    // A dark theme: the row still says nothing of light or dark.
    expect(app.shows("id:settings-theme >> text:Dark")).toBe(false);
    await app.press("id:settings-theme-row");
    await app.waitFor("id:settings-themes");
    ticked(app);
    // A new start with what was kept.
    const again = await openConsole({ ...setup, kv: platform ? app.storage() : { [KEY]: kept() } });
    await again.app.waitFor("id:settings-theme-row");
    expect(again.app.shows("id:settings-theme >> text:Bunkō")).toBe(true);
    await again.app.press("id:settings-theme-row");
    await again.app.waitFor("id:settings-themes");
    ticked(again.app);
  }
});

test("the whole console: Settings › General's row opens the Themes dialog, on a phone and on a desktop", async () => {
  for (const platform of ["android", undefined] as const) {
    const { app } = await openConsole({ location: "/e/default/settings/general", platform, width: platform ? 390 : 1280 });
    await app.waitFor("id:settings-theme-row");
    expect(app.count("id:settings-theme-change")).toBe(0);
    expect(app.shows("id:settings-theme >> text:Light")).toBe(false);
    await app.press("id:settings-theme >> text:Theme");
    await app.waitFor("id:settings-themes");
    for (const theme of THEMES) expect(app.count(`id:settings-theme-${theme.id}`)).toBe(1);
    await app.press("id:settings-themes >> label:Close");
    await app.waitFor("id:settings-themes", { state: "gone" });
  }
});
