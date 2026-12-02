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

test("the focus and the first key move the composer once; cleared it stays, and a menu leaves it so", async () => {
  const app = await openComposer();
  await app.wait(250);
  const [compact, expanded, ...more] = heights(app);
  expect(expanded).toBeGreaterThan(compact);
  expect(more).toEqual([]);
  // The second line grows the field once; cleared, it is one line again, still two rows. (Under nsh
  // 0.8 the sentence without its last words fits one line of the field.)
  await app.type("id:chat-composer-input", "The quick brown fox jumps over the lazy dog and keeps running across the wide green field until the long summer evening finally comes");
  await app.wait(250);
  const [, , grown, ...after] = heights(app);
  expect(grown).toBeGreaterThan(expanded);
  expect(after).toEqual([]);
  await app.clear("id:chat-composer-input");
  await app.wait(250);
  expect(heights(app)).toEqual([compact, expanded, grown, expanded]);
  for (const [trigger, item] of [["id:chat-composer-add", "text:Upload Files"], ["id:chat-composer-profile", "text:Second"]]) {
    await app.press(trigger);
    await app.waitFor(item);
    await app.wait(250);
    await app.keyboard.press("escape");
    await app.waitFor(item, { state: "gone" });
    await app.wait(250);
  }
  expect(heights(app)).toEqual([compact, expanded, grown, expanded]);
});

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
