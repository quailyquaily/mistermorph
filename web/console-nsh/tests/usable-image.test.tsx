// FT217: when a profile image's image counts as one that can be shown (components/shared/usableImage.tsx):
// a load with a size, of the source there is now. What an earlier source still reports, a load
// without a size and a failure leave the profile image's default; a new source starts again.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";

const A = "https://a.test/a.png";
const B = "https://a.test/b.png";
const start = () => open("./fixtures/usable-image-app.tsx", { width: 600, height: 900, locale: "en-US" });
const state = (app: App) => app.texts()[0];
const log = (app: App) => app.texts().at(-1);

async function press(app: App, ...ids: string[]) {
  for (const id of ids) await app.press(`id:${id}`);
}

test("the default until the image has loaded with a size, and again once it fails", async () => {
  const app = await start();
  expect(state(app)).toBe(`default | ${A}`);
  await press(app, "load-last");
  expect(state(app)).toBe(`${A} | ${A}`);
  await press(app, "load-last");
  expect(log(app)).toBe(`usable ${A}`);
  await press(app, "fail-last");
  expect(state(app)).toBe("default | no view");
  expect(log(app)).toBe(`usable ${A}, failed ${A}`);
});

test("a load without a size fails, and nothing that comes later makes it good", async () => {
  for (const id of ["zero-last", "flat-last", "unsized-last"]) {
    const app = await start();
    await press(app, id, "load-last", id);
    expect(`${id}: ${state(app)}`).toBe(`${id}: default | no view`);
    expect(log(app)).toBe(`failed ${A}`);
  }
});

test("a failed source's replacement starts again and shows", async () => {
  const app = await start();
  await press(app, "fail-last", "b");
  expect(state(app)).toBe(`default | ${B}`);
  await press(app, "load-last");
  expect(state(app)).toBe(`${B} | ${B}`);
});

test("an earlier source's late load or failure changes nothing, also when its URL is back", async () => {
  const app = await start();
  await press(app, "b", "load-first");
  expect(state(app)).toBe(`default | ${B}`);
  await press(app, "load-last", "fail-first");
  expect(state(app)).toBe(`${B} | ${B}`);
  await press(app, "a", "load-first");
  expect(state(app)).toBe(`default | ${A}`);
  await press(app, "fail-first");
  expect(state(app)).toBe(`default | ${A}`);
  await press(app, "load-last");
  expect(state(app)).toBe(`${A} | ${A}`);
  expect(log(app)).toBe(`usable ${B}, usable ${A}`);
});

test("no source shows the default, whatever the last one reports", async () => {
  const app = await start();
  await press(app, "load-last", "none");
  expect(state(app)).toBe("default | no view");
  await press(app, "load-first", "fail-first");
  expect(state(app)).toBe("default | no view");
});

test("the same URL of another owner is tried anew", async () => {
  const app = await start();
  await press(app, "fail-last", "scope-two");
  expect(state(app)).toBe(`default | ${A}`);
  await press(app, "fail-first");
  expect(state(app)).toBe(`default | ${A}`);
  await press(app, "load-last");
  expect(state(app)).toBe(`${A} | ${A}`);
});
