// FT201, in Chrome (headless runs load no image): a contact's photo, once it has loaded, shows on
// its white backing in every theme, without the initial; taking it away leaves the theme's
// placeholder. Run: `nsh test --target web tests/web/contact-profile-image.test.tsx` (scripts/test.sh does
// with the whole suite).
import { expect, open, test } from "nsh/test";
import { themeOf } from "../../lib/core/themes.js";

const fillOf = (id: string) => `${(themeOf(id).vars as Record<string, string>)["profile-image"].toLowerCase()}ff`;

test("a loaded photo keeps its white backing in every theme; a broken or missing one is the theme's placeholder", async () => {
  const app = await open("../fixtures/contact-profile-image-app.tsx", { width: 1280, height: 1000, locale: "en-US" });
  const initials = (text: string) => ["row", "row-notched"].map((id) => app.shows(`id:${id} >> text:${text}`));
  for (const theme of ["midnight", "aojashin", "bunko", "spqr"]) {
    await app.press(`id:theme-${theme}`);
    await app.press("id:subject-photo");
    // The photo's own backing is written without an alpha; the theme's fill with one.
    await app.waitFor("id:row-notched-disc.#ffffff");
    await app.waitUntil(() => app.viewStyle("id:row")?.backgroundColor === "#ffffffff" && !app.shows("id:row >> text:P"));
    expect(initials("P")).toEqual([false, false]);
    for (const [subject, initial] of [["broken", "B"], ["ada", "A"]]) {
      await app.press(`id:subject-${subject}`);
      await app.waitFor(`id:row-notched-disc.${fillOf(theme)}`);
      await app.waitUntil(() => app.viewStyle("id:row")?.backgroundColor === fillOf(theme));
      expect(initials(initial)).toEqual([true, true]);
    }
  }
});

test("an image that loads but draws nothing is no photo, given or downloaded; the next contact's is", async () => {
  const app = await open("../fixtures/contact-profile-image-app.tsx", { width: 1280, height: 1000, locale: "en-US" });
  for (const theme of ["midnight", "aojashin"]) {
    await app.press(`id:theme-${theme}`);
    for (const [subject, initial] of [["damaged", "D"], ["clear", "C"], ["damaged-download", "D"], ["empty", "E"]]) {
      for (const good of ["photo", "partial", "stored"]) {
        await app.press(`id:subject-${good}`);
        await app.waitFor("id:row-notched-disc.#ffffff");
        await app.waitUntil(() => app.viewStyle("id:row")?.backgroundColor === "#ffffffff");
        await app.press(`id:subject-${subject}`);
        await app.waitFor(`id:row-notched-disc.${fillOf(theme)}`);
        await app.waitUntil(() => app.viewStyle("id:row")?.backgroundColor === fillOf(theme));
        for (const id of ["row", "row-notched"]) expect(app.shows(`id:${id} >> text:${initial}`)).toBe(true);
      }
    }
  }
});

test("a damaged download is fetched again past the browser's cache, and shows once it is whole", async () => {
  const app = await open("../fixtures/contact-profile-image-app.tsx", { width: 1280, height: 1000, locale: "en-US" });
  await app.press("id:theme-midnight");
  await app.press("id:subject-mended");
  await app.waitFor("id:row >> text:M");
  // The damage shows in nothing but the next request: the profile image was a placeholder all along.
  const asked = (text: string) => app.texts().some((line) => line.startsWith("requests: ") && line.includes(text));
  for (let i = 0; i < 20 && !asked("ep /mended reload"); i += 1) {
    await app.press("id:subject-ada");
    await app.press("id:subject-mended");
  }
  expect(asked("ep /mended reload")).toBe(true);
  expect(app.shows(`id:row-notched-disc.${fillOf("midnight")}`)).toBe(true);
  await app.press("id:mend");
  for (let i = 0; i < 20 && !app.shows("id:row-notched-disc.#ffffff"); i += 1) {
    await app.press("id:subject-ada");
    await app.press("id:subject-mended");
  }
  await app.waitFor("id:row-notched-disc.#ffffff");
  await app.waitUntil(() => app.viewStyle("id:row")?.backgroundColor === "#ffffffff");
});

test("a downloaded photo is a placeholder until it comes, then the photo, and stays one through a theme switch", async () => {
  const app = await open("../fixtures/contact-profile-image-app.tsx", { width: 1280, height: 1000, locale: "en-US" });
  await app.press("id:theme-midnight");
  await app.press("id:subject-held");
  await app.waitFor(`id:row-notched-disc.${fillOf("midnight")}`);
  expect(app.shows("id:row >> text:H")).toBe(true);
  await app.press("id:release");
  await app.waitFor("id:row-notched-disc.#ffffff");
  await app.press("id:theme-bunko");
  await app.waitFor("id:row-notched-disc.#ffffff");
  expect(app.shows("id:row-notched >> text:H")).toBe(false);
});
