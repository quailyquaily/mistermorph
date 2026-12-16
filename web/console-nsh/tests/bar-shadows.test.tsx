// The elevation scale (components/elevation.ts) and the phone's floating bars: the bars cast the
// same E2 shadow on every platform, Android included (its runtime draws a shadow by the box's
// corners), and take their presses with it. Headless nsh has no query for a shadow: the scale and
// an island's shadow are read from the style they draw with. What only a device shows (the pixels,
// Android's own touch dispatch) is not.
import { expect, open, test } from "nsh/test";
import { elev1, elev2, elev3, elevPress } from "../components/elevation";
import theme from "../theme.json";

type BarShadowsReport = {
  island: string | null;
  bar: string;
  e1: string;
  e2: string;
  e3: string;
  press0: string;
  press1: string;
  menu: string;
  presses: string[];
};

test("the E1–E3 elevation scale has two layers per level and monotonic ambient blur/offset", () => {
  const vars = theme.cssVars as Record<"light" | "dark", Record<string, string>>;
  for (const scheme of ["light", "dark"] as const) {
    const read = (name: string) => vars[scheme][name];
    const s1 = elev1(read);
    const s2 = elev2(read);
    const s3 = elev3(read);
    expect(s1).toMatch(/^0 1px 3px .+, 0 4px 14px .+$/);
    expect(s2).toMatch(/^0 6px 20px .+, 0 1px 3px .+$/);
    expect(s3).toMatch(/^0 1px 2px .+, 0 12px 28px .+$/);
    expect(elevPress(0, read)).toBe(s2);
    expect(elevPress(-0.5, read)).toBe(s2);
    expect(elevPress(1, read)).toMatch(/^0 4px 14px .+, 0 1px 3px .+$/);
    expect(elevPress(1.5, read)).toBe(elevPress(1, read));
    // Monotonic ambient offset/blur: E1 (4/14) < E2 (6/20) < E3 (12/28).
    const e1Ambient = /0 4px 14px /.exec(s1);
    const e2Ambient = /0 6px 20px /.exec(s2);
    const e3Ambient = /0 12px 28px /.exec(s3);
    expect(Boolean(e1Ambient && e2Ambient && e3Ambient)).toBe(true);
  }
  // Light and dark palettes derive different colours from `solid-shadow`.
  expect(elev1((n) => vars.light[n])).not.toBe(elev1((n) => vars.dark[n]));
});

for (const platform of ["android", "ios", "linux"] as const) {
  test(`the elevation scale, page bar, toolbar and navigation work together (${platform})`, async () => {
    const app = await open("./fixtures/bar-shadows-app.tsx", { width: 390, height: 844, platform, locale: "en-US" });
    const read = () => JSON.parse(app.texts().find((text) => text.startsWith('{"island"')) ?? "{}") as BarShadowsReport;
    await app.waitFor("id:mobile-bottom-nav");
    const report = read();
    expect(report.e1).toMatch(/^0 1px 3px .+, 0 4px 14px .+$/);
    expect(report.e2).toMatch(/^0 6px 20px .+, 0 1px 3px .+$/);
    expect(report.e3).toMatch(/^0 1px 2px .+, 0 12px 28px .+$/);
    expect(report.bar).toBe(report.e2);
    expect(report.island).toBe(report.e2);
    expect(report.press0).toBe(report.e2);
    expect(report.press1).toMatch(/^0 4px 14px .+, 0 1px 3px .+$/);
    expect(report.menu).toMatch(/^inset 0 1px 0 .+, /);
    expect(report.menu.endsWith(`, ${report.e3}`)).toBe(true);
    for (const id of ["bars-back", "bars-panel", "bars-start"]) await app.press(`id:${id}`);
    expect(read().presses).toEqual(["back", "panel", "start"]);
    // The navigation's panel clips and casts its shadow at once: its slots still open what they name.
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more");
    await app.press("id:mobile-nav-agent");
    await app.waitFor("id:mobile-agents-list");
  });
}
