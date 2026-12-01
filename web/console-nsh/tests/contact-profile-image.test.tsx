// FT201: a contact profile image without a photo takes its colours from the theme (fill `profile image`, initial
// `profile-image-foreground`), plain and notched, at every size, and both follow a change of theme without a reload.
// Loading and failing look the same as having none, and a row whose contact changes keeps nothing
// of the one before. Headless runs load no image: the photo itself, shown on its white backing, is
// tests/web/contact-profile-image.test.tsx.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { themeOf, THEMES } from "../lib/core/themes.js";

const varsOf = (id: string) => themeOf(id).vars as Record<string, string>;
const fillOf = (id: string) => `${varsOf(id)["profile-image"].toLowerCase()}ff`;
const inkOf = (id: string) => `${varsOf(id)["profile-image-foreground"].toLowerCase()}ff`;
const SIZES: Record<string, number> = { list: 15, compact: 15, detail: 22, panel: 30 };
const NAMES: Record<string, string> = { ada: "A", cjk: "林", blank: "?", none: "?" };

const openProfileImages = (options: { platform?: "linux" | "web" | "android" } = {}) => open("./fixtures/contact-profile-image-app.tsx", { width: 1280, height: 1000, locale: "en-US", ...options });

async function choose(app: App, theme: string) {
  await app.press(`id:theme-${theme}`);
  await app.waitUntil(() => app.viewStyle("id:ground")?.backgroundColor === `${varsOf(theme).background.toLowerCase()}ff`);
}

/** The profile image `id` is a placeholder in `theme`: that fill and, in that ink, `initial`. */
function placeholder(app: App, id: string, initial: string, theme: string, size?: number) {
  const where = `${theme} ${id}`;
  const text = app.spanStyle(`id:${id} >> text:${initial}`);
  expect(`${where} ${text.color}`).toBe(`${where} ${inkOf(theme)}`);
  if (size) expect(`${where} ${text.fontSize}`).toBe(`${where} ${size}`);
  if (id.includes("notched")) {
    // Its fill is its canvas's, whose testID carries it; nothing is painted behind the canvas, so
    // the notch stays open.
    expect(`${where} ${app.shows(`id:${id}-disc.${fillOf(theme)}`)}`).toBe(`${where} true`);
    expect(app.viewStyle(`id:${id}`)?.backgroundColor).toBe(undefined);
  } else {
    expect(`${where} ${app.viewStyle(`id:${id}`)?.backgroundColor}`).toBe(`${where} ${fillOf(theme)}`);
  }
}

test("the initial reads on the fill, and the fill on what is behind it, in every theme", () => {
  const luminance = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const contrast = (a: string, b: string) => {
    const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
    return (hi + 0.05) / (lo + 0.05);
  };
  /** `tint` (#rrggbbaa) over `base`. */
  const over = (tint: string, base: string) => {
    const alpha = parseInt(tint.slice(7, 9), 16) / 255;
    const channel = (hex: string, i: number) => parseInt(hex.slice(i, i + 2), 16);
    return `#${[1, 3, 5].map((i) => Math.round(channel(tint, i) * alpha + channel(base, i) * (1 - alpha)).toString(16).padStart(2, "0")).join("")}`;
  };
  for (const theme of THEMES) {
    const v = varsOf(theme.id);
    const ink = v["profile-image-foreground"];
    expect(`${theme.id} ${contrast(ink, v["profile-image"]) >= 4.5}`).toBe(`${theme.id} true`);
    // The selected card's profile image, under the library's selection tint.
    expect(`${theme.id} selected ${contrast(over(v.selection, ink), over(v.selection, v["profile-image"])) >= 4.5}`).toBe(`${theme.id} selected true`);
    if (theme.scheme === "light") {
      // As before the placeholder had colours of its own.
      expect(v["profile-image"]).toBe("#ffffff");
      expect(ink).toBe(v.blue);
      continue;
    }
    // A dark disc, not a light one on dark paper, and still told from each surface it sits on.
    expect(`${theme.id} ${luminance(v["profile-image"]) < 0.05}`).toBe(`${theme.id} true`);
    for (const surface of ["background", "card", "popover", "sidebar"]) {
      const ratio = contrast(v["profile-image"], v[surface]);
      expect(`${theme.id} ${surface} ${ratio >= 1.1 && ratio <= 2}`).toBe(`${theme.id} ${surface} true`);
    }
  }
});

test("the kind badge's icons read on its disc in every theme", () => {
  const luminance = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  for (const theme of THEMES) {
    const v = varsOf(theme.id);
    for (const icon of ["ink", "blue"]) {
      const [hi, lo] = [luminance(v[icon]), luminance(v["profile-image"])].sort((x, y) => y - x);
      expect(`${theme.id} ${icon} ${(hi + 0.05) / (lo + 0.05) >= 4.5}`).toBe(`${theme.id} ${icon} true`);
    }
  }
});

test("the kind badge's disc is the theme's, and follows a switch", async () => {
  const app = await openProfileImages();
  for (const theme of ["midnight", "aojashin", "bunko", "spqr"]) {
    await choose(app, theme);
    expect(`${theme} ${app.viewStyle("id:contact-kind-badge >> nth=0")?.backgroundColor}`).toBe(`${theme} ${fillOf(theme)}`);
  }
});

test("a download without a byte is a failed one", async () => {
  const app = await openProfileImages();
  await choose(app, "midnight");
  await app.press("id:subject-empty");
  for (const id of ["row", "row-notched"]) placeholder(app, id, "E", "midnight");
});

test("a download is an object URL in a browser only: a native canvas draws a notched profile image from its data URL", async () => {
  for (const [platform, urls] of [["web", 2], ["linux", 0], ["android", 0]] as const) {
    const app = await openProfileImages({ platform });
    await app.press("id:subject-stored");
    expect(`${platform} ${app.texts().find((text) => text.startsWith("object URLs: "))}`).toBe(`${platform} object URLs: ${urls}`);
  }
});

test("a download that gives no image is asked for anew, past the browser's cache; a good one is kept, and each endpoint has its own", async () => {
  const app = await openProfileImages();
  const asked = () => app.texts().find((text) => text.startsWith("requests: "))!.slice(10).split(", ").filter(Boolean);
  await app.press("id:subject-stored");
  expect(asked()).toEqual(["ep /stored force-cache", "ep /stored force-cache"]);
  await app.press("id:subject-ada");
  await app.press("id:subject-stored");
  expect(asked().length).toBe(2);
  // Another endpoint's profile image of the same path is another profile image.
  await app.press("id:other-endpoint");
  expect(asked().slice(2)).toEqual(["ep2 /stored force-cache", "ep2 /stored force-cache"]);
  // Its image fails: it alone is dropped.
  await app.failImages("*");
  await app.press("id:subject-ada");
  await app.press("id:subject-stored");
  expect(asked().slice(4)).toEqual(["ep2 /stored reload", "ep2 /stored reload"]);
  await app.press("id:subject-ada");
  await app.press("id:other-endpoint");
  await app.press("id:subject-stored");
  expect(asked().slice(6)).toEqual([]);
});

test("no photo: the theme's fill and initial at every size, with and without a name, plain and notched; a theme switch changes both", async () => {
  const app = await openProfileImages();
  for (const theme of ["aojashin", "midnight", "bunko", "spqr", "midnight", "aojashin"]) {
    await choose(app, theme);
    for (const size of Object.keys(SIZES))
      for (const name of Object.keys(NAMES))
        for (const kind of ["plain", "notched"]) placeholder(app, `${kind}-${size}-${name}`, NAMES[name], theme, SIZES[size]);
  }
});

test("a download under way and a failed one look as no photo does, through a theme switch", async () => {
  const app = await openProfileImages();
  for (const [subject, initial] of [["held", "H"], ["fails", "F"]]) {
    await choose(app, "midnight");
    await app.press(`id:subject-${subject}`);
    for (const id of ["row", "row-notched"]) placeholder(app, id, initial, "midnight");
    await choose(app, "aojashin");
    for (const id of ["row", "row-notched"]) placeholder(app, id, initial, "aojashin");
  }
});

test("an image still loading, then failing, is a placeholder throughout", async () => {
  const app = await openProfileImages();
  await choose(app, "bunko");
  await app.press("id:subject-photo");
  placeholder(app, "row", "P", "bunko");
  await app.failImages("data:*");
  for (const id of ["row", "row-notched"]) placeholder(app, id, "P", "bunko");
});

test("a recycled row keeps neither the last contact's initial nor its late image", async () => {
  const app = await openProfileImages();
  await choose(app, "midnight");
  await app.press("id:subject-held");
  await app.press("id:subject-blank");
  // The held download answers after the row is another contact's.
  await app.press("id:release");
  for (const id of ["row", "row-notched"]) {
    placeholder(app, id, "?", "midnight");
    expect(app.shows(`id:${id} >> text:H`)).toBe(false);
  }
  for (const subject of ["photo", "fails", "ada"]) await app.press(`id:subject-${subject}`);
  await choose(app, "spqr");
  for (const id of ["row", "row-notched"]) placeholder(app, id, "A", "spqr");
});
