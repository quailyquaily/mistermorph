// In a browser, the composer's rows and the keyboard focus: Tab from the empty, focused field goes to
// the next control, the composer becomes compact, and the control (the same view as before) still has
// the focus; and so back. Run: `nsh test --target web tests/web/chat-composer-rows.test.tsx`
// (scripts/test.sh does with the whole suite).
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";

const heights = (app: App) => JSON.parse(app.texts().find((text) => text.startsWith("heights="))!.slice(8)) as number[];
const height = (app: App) => heights(app).at(-1) ?? 0;
const heard = (app: App) => app.texts().find((text) => text.startsWith("heard="))!.slice(6);
/** The one row is 56pt with its border; the two 95.2pt (one line above the controls). */
const isOne = (app: App) => Math.abs(height(app) - 56) <= 1;
const isTwo = (app: App) => Math.abs(height(app) - 95.2) <= 1;

async function openComposer() {
  const app = await open("../fixtures/composer-rows-app.tsx", { width: 800, height: 700, locale: "en-US" });
  await app.waitUntil(() => isOne(app));
  await app.type("id:chat-composer-input", "h");
  await app.waitUntil(() => isTwo(app));
  return app;
}

test("Tab from the empty field collapses the composer under the control it goes to, which keeps the focus", async () => {
  const app = await openComposer();
  await app.clear("id:chat-composer-input");
  await app.wait(250);
  expect(isTwo(app)).toBe(true);
  // The stops after the field: the profile picker, the mic, Send.
  await app.keyboard.press("tab");
  await app.waitUntil(() => isOne(app));
  await app.wait(100);
  await app.keyboard.press("tab");
  await app.wait(100);
  expect(isOne(app)).toBe(true);
  await app.keyboard.press("space");
  await app.waitUntil(() => heard(app) === "voice");
  await app.keyboard.press("tab");
  await app.wait(100);
  await app.keyboard.press("space");
  await app.waitUntil(() => heard(app) === "voice,send");
  expect(isOne(app)).toBe(true);
  await app.keyboard.press("shift+tab");
  // Back into the field: expanded again, and the add button before it keeps the focus past the collapse.
  await app.keyboard.press("shift+tab");
  await app.keyboard.press("shift+tab");
  await app.waitUntil(() => isTwo(app));
  await app.keyboard.press("shift+tab");
  await app.waitUntil(() => isOne(app));
  await app.wait(100);
  await app.keyboard.press("enter");
  await app.waitFor("text:Upload Files");
  // Its menu is the composer's: in use again.
  await app.waitUntil(() => isTwo(app));
});
