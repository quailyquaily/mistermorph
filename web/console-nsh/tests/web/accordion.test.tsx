// The shared Accordion (components/shared/Accordion.tsx, FT218) in Chrome, where what is shut is out of
// the page's layout and focus goes where the browser puts it. Run: `nsh test --target web
// tests/web/accordion.test.tsx` (scripts/test.sh does with the whole suite).
import { expect, open, test, type App } from "nsh/test";

const start = async () => {
  const app = await open("../fixtures/accordion-app.tsx", { width: 400, height: 800, locale: "en-US" } as any);
  await app.waitFor("id:acc-one");
  return app;
};
const told = (app: App) => app.texts().find((text) => text.startsWith("open: "))!;
const says = async (app: App, text: string) => {
  await app.waitUntil(() => told(app) === text);
};

test("the headings show the keyboard's focus; Space and Enter fold a section once", async () => {
  const app = await start();
  const rest = app.viewStyle("id:acc-one")?.backgroundColor;
  for (let i = 0; i < 2; i += 1) await app.keyboard.press("tab");
  await app.waitUntil(() => app.viewStyle("id:acc-one")?.backgroundColor !== rest);
  await app.keyboard.press("space");
  await says(app, "open: two three; changes: 1; presses: 0");
  // Its button is no stop any more: Two, its button.
  for (let i = 0; i < 2; i += 1) await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  await says(app, "open: two three; changes: 1; presses: 1");
});

test("a section folded by a press with the focus in it leaves the focus on its heading", async () => {
  const app = await start();
  // refresh, One, its button.
  for (let i = 0; i < 3; i += 1) await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  await says(app, "open: one two three; changes: 0; presses: 1");
  await app.press("id:acc-one");
  await says(app, "open: two three; changes: 1; presses: 1");
  await app.keyboard.press("enter");
  await says(app, "open: two three one; changes: 2; presses: 1");
});
