// The phone's floating bars cast the same soft shadow on every platform, Android included (its
// runtime draws a shadow by the box's corners), and take their presses with it. Headless nsh has no
// query for a shadow: an island's is read from the style it draws with, and the shadows mounted for
// the bars opened here are checked by scripts/bar-shadows.test.mjs, from this file's `--trace`.
// What only a device shows (the pixels, Android's own touch dispatch) is not.
import { expect, open, test } from "nsh/test";

for (const platform of ["android", "ios", "linux"] as const) {
  test(`the page bar, a toolbar and the navigation take their presses under their shadow (${platform})`, async () => {
    const app = await open("./fixtures/bar-shadows-app.tsx", { width: 390, height: 844, platform, locale: "en-US" });
    const read = () => JSON.parse(app.texts().find((text) => text.startsWith('{"island"')) ?? "{}") as { island: string | null; bar: string; presses: string[] };
    await app.waitFor("id:mobile-bottom-nav");
    expect(read().bar).toMatch(/^0 6px 20px .+, 0 1px 3px .+$/);
    expect(read().island).toBe(read().bar);
    for (const id of ["bars-back", "bars-panel", "bars-start"]) await app.press(`id:${id}`);
    expect(read().presses).toEqual(["back", "panel", "start"]);
    // The navigation's panel clips and casts its shadow at once: its slots still open what they name.
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more");
    await app.press("id:mobile-nav-agent");
    await app.waitFor("id:mobile-agents-list");
  });
}
