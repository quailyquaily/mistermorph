// FT217, in Chrome (headless runs load no image): the profile images that are not contacts' show an image
// that can be shown, and their own default for one that cannot: one that does not load, one that
// loads damaged and paints nothing, one with nothing in it. Run: `nsh test --target web
// tests/web/profile-image-fallbacks.test.tsx` (scripts/test.sh does with the whole suite).
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";

const FIELDS = ["logo", "markup", "cube"];
const photoShown = (app: App) =>
  app.shows("id:portrait.image") && FIELDS.every((field) => !app.shows(`id:upload-${field} >> id:image-upload-face-default`));
const defaultShown = (app: App) =>
  app.shows("id:portrait.default") && FIELDS.every((field) => app.shows(`id:upload-${field} >> id:image-upload-face-default`));

test("an image shows; a broken, damaged or empty one leaves each profile image's default, and the next good one shows again", async () => {
  const app = await open("../fixtures/profile-image-fallbacks-app.tsx", { width: 900, height: 900, locale: "en-US" });
  for (const theme of ["midnight", "aojashin"]) {
    await app.press(`id:theme-${theme}`);
    for (const bad of ["broken", "damaged", "clear"]) {
      for (const good of ["photo", "partial"]) {
        await app.press(`id:image-${good}`);
        await app.waitUntil(() => photoShown(app));
        await app.press(`id:image-${bad}`);
        await app.waitUntil(() => defaultShown(app));
      }
    }
  }
});

test("the upload field's dialog follows the same image", async () => {
  const app = await open("../fixtures/profile-image-fallbacks-app.tsx", { width: 900, height: 900, locale: "en-US" });
  await app.press("id:image-damaged");
  await app.press("id:upload-logo >> id:image-upload-preview");
  await app.waitFor("id:image-upload-dialog-face-default");
  await app.press("label:Close");
  await app.press("id:image-photo");
  await app.press("id:upload-logo >> id:image-upload-preview");
  await app.waitFor("id:image-upload-dialog");
  await app.waitUntil(() => !app.shows("id:image-upload-dialog-face-default"));
});
