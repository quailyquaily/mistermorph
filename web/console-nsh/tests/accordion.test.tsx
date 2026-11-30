// The shared Accordion (components/shared/Accordion.tsx, FT218): sections that fold each on its own, by
// a press or the keyboard, open or shut only as the app says, what is shut out of everyone's way.
import { expect, open, test, type App } from "nsh/test";

const IDS = ["one", "two", "three"];
const LONG = "A section with a title much longer than the column it is in, which goes on over the next lines";
const start = async (options: Record<string, unknown> = {}) => {
  const app = await open("./fixtures/accordion-app.tsx", { width: 400, height: 800, locale: "en-US", platform: "web", ...options } as any);
  await app.waitFor("id:acc-one");
  return app;
};
/** What is open, by the panels that are there, and by what the app was told. */
function isOpen(app: App, ids: string[]) {
  expect(IDS.filter((id) => app.count(`id:acc-${id}-panel`) === 1)).toEqual(ids);
  expect(IDS.filter((id) => app.count(`id:in-${id}`) === 1)).toEqual(ids);
}
const told = (app: App) => app.texts().find((text) => text.startsWith("open: "))!;

for (const reducedMotion of [false, true]) {
  test(`${reducedMotion ? "reduced motion: " : ""}any number is open; a press folds one section at once, and opens it again`, async () => {
    const app = await start({ reducedMotion });
    isOpen(app, IDS);
    await app.press("id:acc-two");
    isOpen(app, ["one", "three"]);
    await app.press("id:acc-one");
    isOpen(app, ["three"]);
    await app.press("id:acc-three");
    isOpen(app, []);
    await app.press("id:acc-two");
    await app.press("id:acc-one");
    isOpen(app, ["one", "two"]);
    expect(told(app)).toBe("open: two one; changes: 5; presses: 0");
  });
}

test("a heading with a button in it, named by its title and count; what it opens is named by the title", async () => {
  const app = await start();
  for (const name of ["One, 0 so far", "Two", `${LONG}, 3 or more`]) expect([name, app.count(`role:button[${name}]`)]).toEqual([name, 1]);
  expect(app.count("role:header")).toBe(3);
  expect(["0", "3+"].map((text) => app.count(`text:${text}`))).toEqual([1, 1]);
  // Not known: no count.
  expect(app.count("id:acc-two-count")).toBe(0);
});

test("a refresh opens and shuts nothing, and a shut section comes back with what is in it now", async () => {
  const app = await start();
  await app.press("id:acc-one");
  for (let i = 0; i < 3; i += 1) await app.press("id:refresh");
  isOpen(app, ["two", "three"]);
  expect(app.count("role:button[One, 3 so far]")).toBe(1);
  await app.press("id:acc-one");
  isOpen(app, IDS);
  expect(app.count("text:in one 3")).toBe(1);
  expect(told(app)).toBe("open: two three one; changes: 2; presses: 0");
});

test("the keyboard: Tab goes through the headings and what is open, in order; Space and Enter fold once and keep the focus", async () => {
  const app = await start();
  // refresh, One, its button, Two.
  for (let i = 0; i < 2; i += 1) await app.keyboard.press("tab");
  await app.keyboard.press("space");
  isOpen(app, ["two", "three"]);
  // One's button is no stop any more: Two, then its button.
  for (let i = 0; i < 2; i += 1) await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  expect(told(app)).toBe("open: two three; changes: 1; presses: 1");
  for (let i = 0; i < 2; i += 1) await app.keyboard.press("shift+tab");
  await app.keyboard.press("enter");
  isOpen(app, IDS);
  await app.keyboard.press("enter");
  isOpen(app, ["two", "three"]);
  expect(told(app)).toBe("open: two three; changes: 3; presses: 1");
});
