// The real composer between its compact row and its two rows (components/chat/composerRows.ts): the
// height of its box, from tests/fixtures/composer-rows-app.tsx. tests/web/chat-composer-rows.test.tsx
// has what only a browser shows.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { COMPOSER_LINE_HEIGHT } from "../components/chat/composerField";

/** The frame's 1pt border all round; the one row (8 + 38 + 8); the two, with their two lines. */
const ONE = 54 + 2;
const TWO = 12 + 2 * COMPOSER_LINE_HEIGHT + 8 + 38 + 8 + 2;

const heights = (app: App) => JSON.parse(app.texts().find((text) => text.startsWith("heights="))!.slice(8)) as number[];
const height = (app: App) => heights(app).at(-1) ?? 0;
const isOne = (app: App) => Math.abs(height(app) - ONE) <= 1;
const isTwo = (app: App) => Math.abs(height(app) - TWO) <= 1;

async function openComposer(options: Record<string, unknown> = {}) {
  const app = await open("./fixtures/composer-rows-app.tsx", { width: 800, height: 700, locale: "en-US", ...options } as any);
  await app.waitUntil(() => isOne(app));
  return app;
}

for (const [device, options] of [
  ["a desktop", { platform: "linux" }],
  ["a phone", { platform: "android", width: 390 }],
] as const) {
  test(`on ${device} the composer expands with the focus and the draft, and collapses only without both`, async () => {
    const app = await openComposer(options);
    const start = heights(app).length;
    await app.type("id:chat-composer-input", "h");
    await app.waitUntil(() => app.value("id:chat-composer-input") === "h" && isTwo(app));
    await app.wait(200);
    // The focus, then the key: one move between them.
    expect(heights(app).length).toBe(start + 1);
    await app.clear("id:chat-composer-input");
    await app.wait(200);
    expect(isTwo(app)).toBe(true);
    expect(heights(app).length).toBe(start + 1);
  });

  test(`on ${device} an edit keeps the empty composer expanded until it is left`, async () => {
    const app = await openComposer(options);
    const start = height(app);
    await app.press("id:edit");
    // The quote bar and the two rows.
    await app.waitUntil(() => height(app) > TWO);
    await app.press("id:edit");
    await app.waitUntil(() => isOne(app));
    expect(height(app)).toBe(start);
  });
}

test("a menu opened from the focused, empty field keeps the composer expanded, and so does closing it", async () => {
  const app = await openComposer({ platform: "linux" });
  await app.type("id:chat-composer-input", "h");
  await app.clear("id:chat-composer-input");
  await app.waitUntil(() => isTwo(app));
  const before = heights(app).length;
  for (const trigger of ["id:chat-composer-add", "id:chat-composer-profile"]) {
    await app.press(trigger);
    await app.waitFor(trigger === "id:chat-composer-add" ? "text:Upload Files" : "text:Second");
    await app.wait(250);
    expect(isTwo(app)).toBe(true);
    await app.keyboard.press("escape");
    await app.waitFor(trigger === "id:chat-composer-add" ? "text:Upload Files" : "text:Second", { state: "gone" });
    await app.wait(250);
  }
  // Never compact on the way, whoever had the focus meanwhile.
  expect(heights(app).slice(before)).toEqual([]);
  expect(isTwo(app)).toBe(true);
});
