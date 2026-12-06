// A confirm's rows (components/ui.tsx `confirm({ rows })`, drawn by `ConfirmHost`): the skill run
// dialog shows a skill page's arguments as name-and-value rows in an inset under its sentence, as
// wide as the buttons, which scrolls once it is taller than 240pt; with no rows there is no inset.
// On a phone with enlarged text a row stacks, its name above its value.
import { expect, open, test } from "nsh/test";

const SENTENCE = "This skill's page asks to start a task in this chat.";
const NOTE = "Ship only what the review still holds for, and leave the Android build for the next run.";

async function openFixture(options: { width?: number; height?: number } = {}) {
  const app = await open("./fixtures/confirm-rows-app.tsx", { width: options.width ?? 1280, height: options.height ?? 800, locale: "en-US" });
  await app.waitFor("id:open-one");
  return app;
}

type App = Awaited<ReturnType<typeof openFixture>>;
const at = (app: App, selector: string) => {
  const box = app.layout(selector);
  if (!box) throw new Error(`no layout for ${selector}`);
  return box;
};
/** The row at `index` holds `name`, and `value` as one whole text. */
const holds = (app: App, index: number, name: string, value: string) =>
  app.shows(`id:confirm-row-${index} >> text:${name}`) && app.texts().includes(value) && app.count(`id:confirm-row-${index} >> text:${value}`) === 1;

test("each argument is a row, in the page's order, its value shown by its kind", async () => {
  const app = await openFixture();
  await app.press("id:open-several");
  await app.waitFor("id:confirm-rows");
  expect(app.shows(`text:${SENTENCE}`)).toBe(true);
  expect(app.count("id:confirm-rows >> id:confirm-row-3")).toBe(1);
  expect(app.count("id:confirm-row-4")).toBe(0);
  expect(holds(app, 0, "repo", "legiod/legiod")).toBe(true);
  expect(holds(app, 1, "items", "FT265, FT266")).toBe(true);
  expect(holds(app, 2, "note", NOTE)).toBe(true);
  expect(app.shows("id:confirm-row-3 >> text:options")).toBe(true);
  expect(app.texts()).toContain('{\n  "tag": true,\n  "push": false\n}');
  // In the page's order, top to bottom.
  const tops = [0, 1, 2, 3].map((index) => at(app, `id:confirm-row-${index}`).y);
  expect([...tops].sort((a, b) => a - b)).toEqual(tops);

  // As wide as the buttons, between the sentence and them.
  const inset = at(app, "id:confirm-rows");
  const cancel = at(app, "id:dialog-action-cancel");
  const run = at(app, "id:dialog-action-confirm");
  expect(inset.x).toBe(cancel.x);
  expect(inset.x + inset.width).toBe(run.x + run.width);
  expect(cancel.y - (inset.y + inset.height)).toBe(24);
  const sentence = at(app, `text:${SENTENCE}`);
  expect(inset.y - (sentence.y + sentence.height)).toBe(16);
  // Name at the left, its value beside it at the same top; the long value wraps, not one line.
  const name = at(app, "id:confirm-row-2-name");
  const value = at(app, "id:confirm-row-2-value");
  expect(value.y).toBe(name.y);
  expect(value.x - (name.x + name.width)).toBe(16);
  expect(name.width).toBe(88);
  expect(value.height).toBeGreaterThan(name.height);
  expect(value.x + value.width).toBeLessThanOrEqual(inset.x + inset.width - 12);

  await app.press("id:dialog-action-confirm");
  await app.waitFor("text:answer=true");
  expect(app.count("id:confirm-rows")).toBe(0);
});

test("no arguments, no inset: the dialog is as it is without rows", async () => {
  const app = await openFixture();
  await app.press("id:open-none");
  await app.waitFor("id:dialog-action-confirm");
  expect(app.shows(`text:${SENTENCE}`)).toBe(true);
  expect(app.count("id:confirm-rows")).toBe(0);
  const sentence = at(app, `text:${SENTENCE}`);
  const bare = at(app, "id:dialog-action-cancel").y - sentence.y;
  expect(bare - sentence.height).toBe(24);
  await app.press("id:dialog-action-cancel");
  await app.waitFor("text:answer=false");

  await app.press("id:open-plain");
  await app.waitFor("id:dialog-action-confirm");
  expect(app.count("id:confirm-rows")).toBe(0);
  expect(at(app, "id:dialog-action-cancel").y - at(app, `text:${SENTENCE}`).y).toBe(bare);
});

test("a word longer than the row breaks inside the row", async () => {
  const app = await openFixture({ width: 390, height: 844 });
  await app.press("id:open-word");
  await app.waitFor("id:confirm-rows");
  const inset = at(app, "id:confirm-rows");
  const value = at(app, "id:confirm-row-0-value");
  expect(value.x + value.width).toBeLessThanOrEqual(inset.x + inset.width);
  expect(value.height).toBeGreaterThan(18 * 3);
});

test("many rows scroll in an inset no taller than 240pt, the buttons under it", async () => {
  const app = await openFixture();
  await app.press("id:open-many");
  await app.waitFor("id:confirm-rows");
  const inset = at(app, "id:confirm-rows");
  expect(inset.height).toBe(240);
  expect(app.layout("id:dialog-action-confirm")).toMatchObject({ hidden: false, clipped: false });
  expect(at(app, "id:dialog-action-confirm").y).toBe(inset.y + inset.height + 24);

  // A short window: the inset gives up its room, not the buttons.
  const short = await openFixture({ width: 1280, height: 420 });
  await short.press("id:open-many");
  await short.waitFor("id:confirm-rows");
  expect(at(short, "id:confirm-rows").height).toBeLessThan(240);
  expect(short.layout("id:dialog-action-confirm")).toMatchObject({ hidden: false, clipped: false });
  const button = at(short, "id:dialog-action-confirm");
  expect(button.y + button.height).toBeLessThanOrEqual(420);
});

test("on a phone a row keeps its name beside its value, and stacks them with enlarged text", async () => {
  const app = await openFixture({ width: 390, height: 844 });
  await app.press("id:open-one");
  await app.waitFor("id:confirm-rows");
  expect(at(app, "id:confirm-row-0-value").y).toBe(at(app, "id:confirm-row-0-name").y);
  await app.press("id:dialog-action-cancel");
  await app.waitFor("text:answer=false");

  await app.press("id:enlarge");
  await app.press("id:open-one");
  await app.waitFor("id:confirm-rows");
  const name = at(app, "id:confirm-row-0-name");
  const value = at(app, "id:confirm-row-0-value");
  expect(value.x).toBe(name.x);
  expect(value.y).toBeGreaterThan(name.y + name.height - 1);
});
