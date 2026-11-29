// The font size in a browser: the lines' heights at each level (a headless run measures no line
// heights), the slider's keys and its focus, and the bounds it keeps to.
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
