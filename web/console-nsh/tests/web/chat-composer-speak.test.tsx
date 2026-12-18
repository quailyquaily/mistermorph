// In a browser, Voice mode's composer and the keyboard focus (what a headless run cannot show):
// the field hidden under the speak bar is no stop of Tab, the bar is one element that keeps the
// focus from idle through recording to transcribing, the keyboard button's press ends with the
// focus in the field, and a send hands the field's focus to the bar. From
// tests/fixtures/speak-composer-app.tsx. Run: `nsh test --target web
// tests/web/chat-composer-speak.test.tsx` (scripts/test.sh does with the whole suite).
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";

const BAR = "id:chat-composer-speak";
const INPUT = "id:chat-composer-input";

const line = (app: App, name: string) => app.texts().find((text) => text.startsWith(`${name}=`))!.slice(name.length + 1);
const heard = (app: App) => line(app, "heard");
const barFocused = (app: App) => app.count("id:chat-composer-speak-focused") === 1;
async function fieldFocused(app: App) {
  await app.press("id:probe");
  return line(app, "field") === "focused";
}

async function openComposer() {
  const app = await open("../fixtures/speak-composer-app.tsx", { width: 1200, height: 700, locale: "en-US" });
  await app.waitFor(BAR);
  // Past the moment the bar takes no press after it came.
  await app.wait(600);
  return app;
}

test("Tab goes through the composer's controls and never into the field under the bar", async () => {
  const app = await openComposer();
  // More stops than the composer has: the add button, the bar, the model picker, the keyboard button, the last button.
  let onBar = 0;
  for (let stop = 0; stop < 12; stop += 1) {
    await app.keyboard.press("tab");
    await app.wait(40);
    if (barFocused(app)) onBar += 1;
    // A key typed at any stop lands in no field, and the bar stays in the field's place.
    await app.keyboard.press("z");
    await app.wait(20);
    expect([stop, await fieldFocused(app), app.count(BAR), app.count(INPUT)]).toEqual([stop, false, 1, 0]);
  }
  // The bar itself is a stop.
  expect(onBar).toBeGreaterThan(0);
  expect(heard(app)).toBe("");
});

test("the bar is one element: focused, it records with Space, transcribes with Space, and has the focus all the way", async () => {
  const app = await openComposer();
  await app.press("id:focus");
  await app.waitUntil(() => barFocused(app));
  await app.wait(600);
  await app.keyboard.press("space");
  await app.waitFor("id:chat-composer-speak-state.recording");
  expect([heard(app), barFocused(app)]).toEqual(["voice", true]);
  await app.keyboard.press("space");
  await app.waitFor("id:chat-composer-speak-state.transcribing");
  expect([heard(app), barFocused(app)]).toEqual(["voice,voice", true]);
  // Transcribing takes no press, and still holds the focus.
  await app.keyboard.press("space");
  await app.wait(100);
  expect([heard(app), barFocused(app)]).toEqual(["voice,voice", true]);
  // The words arrive: the field, focused, with the draft.
  await app.press("id:words");
  await app.waitFor(INPUT);
  await app.waitUntil(() => app.value(INPUT) === "book a table");
  await app.wait(100);
  expect(await fieldFocused(app)).toBe(true);
});

test("the keyboard button ends with the focus in the field, and a send hands it to the bar", async () => {
  const app = await openComposer();
  await app.press("id:chat-composer-keyboard");
  await app.waitFor(INPUT);
  await app.wait(100);
  expect(await fieldFocused(app)).toBe(true);
  await app.keyboard.press("h");
  await app.keyboard.press("i");
  await app.waitUntil(() => app.value(INPUT) === "hi");
  await app.press("id:send");
  await app.waitFor(BAR);
  await app.waitUntil(() => barFocused(app));
  expect([await fieldFocused(app), app.count(INPUT)]).toEqual([false, 0]);
  // A key typed now lands nowhere, and brings no field back.
  await app.keyboard.press("z");
  await app.wait(100);
  expect([app.count(BAR), app.count(INPUT)]).toEqual([1, 0]);
  expect(heard(app)).toBe("");
});

test("pressing directly on the field at startup keeps the field when Voice mode arrives", async () => {
  const app = await openComposer();
  await app.press("id:toggle-voice-first");
  await app.waitFor(INPUT);
  await app.press(INPUT);
  await app.wait(50);
  await app.press("id:toggle-voice-first");
  await app.wait(300);
  expect([app.count(BAR), app.count(INPUT), await fieldFocused(app)]).toEqual([0, 1, true]);
});
