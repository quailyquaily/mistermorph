// FT201: a contact avatar without a photo takes its colours from the theme (fill `avatar`, initial
// `avatar-foreground`), plain and notched, at every size, and both follow a change of theme without a reload.
// Loading and failing look the same as having none, and a row whose contact changes keeps nothing
// of the one before. Headless runs load no image: the photo itself, shown on its white backing, is
// tests/web/contact-avatar.test.tsx.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { themeOf, THEMES } from "../lib/core/themes.js";

const varsOf = (id: string) => themeOf(id).vars as Record<string, string>;
const fillOf = (id: string) => `${varsOf(id).avatar.toLowerCase()}ff`;
const inkOf = (id: string) => `${varsOf(id)["avatar-foreground"].toLowerCase()}ff`;
const SIZES: Record<string, number> = { list: 15, compact: 15, detail: 22, panel: 30 };
const NAMES: Record<string, string> = { ada: "A", cjk: "林", blank: "?", none: "?" };

const openAvatars = () => open("./fixtures/contact-avatar-app.tsx", { width: 1280, height: 1000, locale: "en-US" });

async function choose(app: App, theme: string) {
  await app.press(`id:theme-${theme}`);
  await app.waitUntil(() => app.viewStyle("id:ground")?.backgroundColor === `${varsOf(theme).background.toLowerCase()}ff`);
}

/** The avatar `id` is a placeholder in `theme`: that fill and, in that ink, `initial`. */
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
    const ink = v["avatar-foreground"];
    expect(`${theme.id} ${contrast(ink, v.avatar) >= 4.5}`).toBe(`${theme.id} true`);
    // The selected card's avatar, under the library's selection tint.
    expect(`${theme.id} selected ${contrast(over(v.selection, ink), over(v.selection, v.avatar)) >= 4.5}`).toBe(`${theme.id} selected true`);
    if (theme.scheme === "light") {
      // As before the placeholder had colours of its own.
      expect(v.avatar).toBe("#ffffff");
      expect(ink).toBe(v.blue);
      continue;
    }
    // A dark disc, not a light one on dark paper, and still told from each surface it sits on.
    expect(`${theme.id} ${luminance(v.avatar) < 0.05}`).toBe(`${theme.id} true`);
    for (const surface of ["background", "card", "popover", "sidebar"]) {
      const ratio = contrast(v.avatar, v[surface]);
      expect(`${theme.id} ${surface} ${ratio >= 1.1 && ratio <= 2}`).toBe(`${theme.id} ${surface} true`);
    }
  }
});

test("no photo: the theme's fill and initial at every size, with and without a name, plain and notched; a theme switch changes both", async () => {
  const app = await openAvatars();
  for (const theme of ["aojashin", "midnight", "bunko", "spqr", "midnight", "aojashin"]) {
    await choose(app, theme);
    for (const size of Object.keys(SIZES))
      for (const name of Object.keys(NAMES))
        for (const kind of ["plain", "notched"]) placeholder(app, `${kind}-${size}-${name}`, NAMES[name], theme, SIZES[size]);
  }
});

test("a download under way and a failed one look as no photo does, through a theme switch", async () => {
  const app = await openAvatars();
  for (const [subject, initial] of [["held", "H"], ["fails", "F"]]) {
    await choose(app, "midnight");
    await app.press(`id:subject-${subject}`);
    for (const id of ["row", "row-notched"]) placeholder(app, id, initial, "midnight");
    await choose(app, "aojashin");
    for (const id of ["row", "row-notched"]) placeholder(app, id, initial, "aojashin");
  }
});

test("an image still loading, then failing, is a placeholder throughout", async () => {
  const app = await openAvatars();
  await choose(app, "bunko");
  await app.press("id:subject-photo");
  placeholder(app, "row", "P", "bunko");
  await app.failImages("data:*");
  for (const id of ["row", "row-notched"]) placeholder(app, id, "P", "bunko");
});

test("a recycled row keeps neither the last contact's initial nor its late image", async () => {
  const app = await openAvatars();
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
