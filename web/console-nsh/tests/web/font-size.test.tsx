// The font size in a browser: the lines' heights at each level (a headless run measures no line
// heights), the fader's keys and its focus, the bounds it keeps to, and the room its value's text
// has inside the bar (real text widths).
import { expect, open, test } from "nsh/test";
import type { App } from "nsh/test";

const SCALES = [0.9, 1, 1.15, 1.3, 1.5];
const heights = (app: App) => JSON.parse(app.texts().find((text) => text.startsWith("heights="))!.slice(8)) as { reading: number; label: number };

test("the lines are as tall as the level says, as the slider moves over every stop", async () => {
  const app = await open("../fixtures/font-size-app.tsx", { width: 390, height: 1200 });
  await app.waitFor("id:font-size-thumb-2");
  await app.waitUntil(() => (heights(app).label ?? 0) > 0);
  const check = async (level: number) => {
    await app.waitFor(`id:font-size-thumb-${level}`);
    // Five lines of 27.2pt, and of 14pt at its named size's own 20/14 (whole points, as laid out).
    await app.waitUntil(() => Math.abs(heights(app).reading - 136 * SCALES[level - 1]) <= 1.01 && Math.abs(heights(app).label - 100 * SCALES[level - 1]) <= 1.01);
  };
  await check(2);
  for (let stop = 0; stop < 5 && !app.shows("id:font-size-slider-focused"); stop++) await app.keyboard.press("tab");
  expect(app.shows("id:font-size-slider-focused")).toBe(true);
  for (const [key, level] of [["home", 1], ["left", 1], ["right", 2], ["up", 3], ["right", 4], ["right", 5], ["right", 5], ["down", 4], ["end", 5], ["home", 1], ["end", 5]] as const) {
    await app.keyboard.press(key);
    await check(level);
    expect(app.shows("id:font-size-slider-focused")).toBe(true);
  }
  // A field keeps what was typed in it, and the arrows in it move no slider.
  await app.type("id:draft", "!");
  expect(app.value("id:draft")).toBe("a draft!");
  await app.keyboard.press("left");
  await check(5);
  expect(app.value("id:draft")).toBe("a draft!");
});

/** The fader's width and its value's text's (tests/fixtures/font-size-app.tsx), at the level shown. */
const fader = (app: App) => JSON.parse(app.texts().find((text) => text.startsWith("fader="))!.slice(6)) as { bar: number; value: number; level: number };
/**
 * Where the fader's parts lie along the bar (components/settings/FontSize.tsx): inside its 1pt
 * border the fill spans level/5, its 6pt handle ends 8pt before the fill's edge, and the value's
 * text ends 16pt before the bar's end, or starts 16pt after its start once the fill is past the middle.
 */
function faderParts(at: { bar: number; value: number; level: number }) {
  const inner = at.bar - 2;
  const fill = (inner * at.level) / 5;
  // Past the bar's middle (levels 3 to 5) the text is at the bar's start, on the fill.
  const text = at.level / 5 > 0.5 ? { left: 16, right: 16 + at.value } : { left: inner - 16 - at.value, right: inner - 16 };
  return { inner, handle: { left: fill - 14, right: fill - 8 }, text };
}
/** The fixture at `width`, the fader measured at each level in turn. */
async function eachLevel(width: number, check: (at: { bar: number; value: number; level: number }) => void) {
  const app = await open("../fixtures/font-size-app.tsx", { width, height: 1200 });
  await app.waitFor("id:font-size-thumb-2");
  for (let stop = 0; stop < 5 && !app.shows("id:font-size-slider-focused"); stop++) await app.keyboard.press("tab");
  await app.keyboard.press("home");
  for (const level of [1, 2, 3, 4, 5]) {
    await app.waitFor(`id:font-size-thumb-${level}`);
    await app.waitUntil(() => fader(app).level === level && fader(app).value > 0);
    await app.wait(150);
    check(fader(app));
    await app.keyboard.press("right");
  }
}

test("the value's text has room inside the bar at every level, on a 320pt phone too", async () => {
  for (const width of [320, 390, 700]) {
    await eachLevel(width, (at) => {
      const { text } = faderParts(at);
      // On one line of the bar, from at least 16pt inside its left edge.
      expect(text.left).toBeGreaterThanOrEqual(16);
    });
  }
});

// The bar shows the level's name alone ("Standard"), not the whole value ("2 of 5 — Standard
// (default)", which a screen reader hears): the whole value lay under the handle on phones.
test("the fill's handle is clear of the value's text at every level", async () => {
  for (const width of [320, 390, 700]) {
    await eachLevel(width, (at) => {
      const { handle, text } = faderParts(at);
      expect(handle.right <= text.left || handle.left >= text.right).toBe(true);
    });
  }
});
