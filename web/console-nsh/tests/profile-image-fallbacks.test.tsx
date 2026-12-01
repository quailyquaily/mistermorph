// FT217: the profile images that are not contacts' keep the default of their own while their image loads
// and when it fails: an agent's empty disc, the upload field's logo, markup or cube (in the page and
// in its dialog), a contributor's initials, the overview's drawing. Images that load are
// tests/web/profile-image-fallbacks.test.tsx (headless runs load none).
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { themeOf } from "../lib/core/themes.js";

const start = () => open("./fixtures/profile-image-fallbacks-app.tsx", { width: 900, height: 900, locale: "en-US" });
const discOf = (theme: string) => (themeOf(theme).vars as Record<string, string>)["line-soft"].toLowerCase();
const FIELDS = ["logo", "markup", "cube"];

function defaults(app: App, theme: string, where: string) {
  for (const id of ["agent", "agent-large", "agent-dim"]) expect(`${where} ${id} ${app.viewStyle(`id:${id}`)?.backgroundColor}`).toBe(`${where} ${id} ${discOf(theme)}`);
  for (const field of FIELDS) expect(`${where} ${field} ${app.shows(`id:upload-${field} >> id:image-upload-face-default`)}`).toBe(`${where} ${field} true`);
  expect(`${where} ${app.shows("id:credit >> text:AL")}`).toBe(`${where} true`);
  expect(`${where} ${app.shows("id:portrait.default")}`).toBe(`${where} true`);
}

test("without an image, while it loads, once it failed and while its replacement loads: each one's own default, in both appearances", async () => {
  const app = await start();
  await app.press("id:link-someone");
  for (const theme of ["aojashin", "midnight"]) {
    await app.press(`id:theme-${theme}`);
    await app.waitUntil(() => app.viewStyle("id:agent")?.backgroundColor === discOf(theme));
    await app.press("id:image-none");
    defaults(app, theme, `${theme} none`);
    await app.press("id:image-photo");
    defaults(app, theme, `${theme} loading`);
    await app.failImages("data:image/png*");
    defaults(app, theme, `${theme} failed`);
    await app.press("id:image-partial");
    defaults(app, theme, `${theme} replaced`);
  }
});

test("the upload field's dialog shows the same default for an image that fails", async () => {
  const app = await start();
  await app.press("id:image-broken");
  await app.failImages("data:image/png*");
  for (const field of FIELDS) {
    await app.press(`id:upload-${field} >> id:image-upload-preview`);
    await app.waitFor("id:image-upload-dialog-face-default");
    await app.press("label:Close");
    await app.waitUntil(() => !app.shows("id:image-upload-dialog-face-default"));
  }
});

test("a contributor whose picture failed gets another chance with another link", async () => {
  const app = await start();
  await app.press("id:link-someone");
  expect(app.shows("id:credit >> label:Ada Lovelace")).toBe(true);
  expect(app.shows("id:credit >> text:AL")).toBe(true);
  await app.failImages("https://github.com/someone.png*");
  expect(app.shows("id:credit >> text:AL")).toBe(true);
  expect(app.shows("id:credit >> label:Ada Lovelace")).toBe(false);
  await app.press("id:link-another");
  expect(app.shows("id:credit >> label:Ada Lovelace")).toBe(true);
});
