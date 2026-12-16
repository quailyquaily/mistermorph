// The elevation scale (components/elevation.ts) and the phone's floating bars: the bars cast the
// same E2 shadow on every platform, Android included (its runtime draws a shadow by the box's
// corners), and take their presses with it. Headless nsh has no query for a shadow: the scale and
// an island's shadow are read from the style they draw with. What only a device shows (the pixels,
// Android's own touch dispatch) is not.
import { expect, open, test } from "nsh/test";
import { elev1, elev2, elev3, elevPress } from "../components/elevation";
import theme from "../theme.json";

type Scheme = "light" | "dark";
const vars = theme.cssVars as Record<Scheme, Record<string, string>>;
const lightBaseAlpha = parseInt(vars.light["solid-shadow"].slice(7, 9), 16) / 255;

/** Expected `#rrggbbaa` colour for an elevation layer at `alpha` (scaled on dark as `solid-shadow` is). */
function expectedShadow(scheme: Scheme, alpha: number): string {
  const token = vars[scheme]["solid-shadow"];
  const baseAlpha = parseInt(token.slice(7, 9), 16) / 255;
  const byte = Math.round(Math.max(0, Math.min(255, baseAlpha * (alpha / lightBaseAlpha) * 255)));
  return `${token.slice(0, 7).toLowerCase()}${byte.toString(16).padStart(2, "0")}`;
}

const alphaOf = (hex: string) => parseInt(hex.slice(7, 9), 16) / 255;

type BarShadowsReport = {
  island: string | null;
  bar: string;
  e1: string;
  e2: string;
  e3: string;
  press0: string;
  pressHalf: string;
  press1: string;
  menu: string;
  presses: string[];
};

test("the E1–E3 elevation scale has two layers per level, exact alphas, monotonic ambient blur/offset, and smooth elevPress interpolation", () => {
  for (const scheme of ["light", "dark"] as const) {
    const read = (name: string) => vars[scheme][name];
    const s1 = elev1(read);
    const s2 = elev2(read);
    const s3 = elev3(read);
    expect(s1).toBe(`0 1px 3px ${expectedShadow(scheme, 0.08)}, 0 4px 14px ${expectedShadow(scheme, 0.1)}`);
    expect(s2).toBe(`0 6px 20px ${expectedShadow(scheme, 0.1)}, 0 1px 3px ${expectedShadow(scheme, 0.06)}`);
    expect(s3).toBe(`0 1px 2px ${expectedShadow(scheme, 0.05)}, 0 12px 28px ${expectedShadow(scheme, 0.14)}`);
    // Every layer has a non-zero alpha; E3's ambient layer is strictly deeper than E1/E2's.
    for (const alpha of [0.05, 0.06, 0.07, 0.08, 0.1, 0.14]) expect(alphaOf(expectedShadow(scheme, alpha))).toBeGreaterThan(0);
    expect(alphaOf(expectedShadow(scheme, 0.14))).toBeGreaterThan(alphaOf(expectedShadow(scheme, 0.1)));
    // elevPress interpolates smoothly from E2 (0) through midpoint (0.5) to E1 (1) and clamps outside [0, 1].
    expect(elevPress(0, read)).toBe(s2);
    expect(elevPress(-0.5, read)).toBe(s2);
    expect(elevPress(0.5, read)).toBe(`0 5px 17px ${expectedShadow(scheme, 0.1)}, 0 1px 3px ${expectedShadow(scheme, 0.07)}`);
    expect(elevPress(1, read)).toBe(`0 4px 14px ${expectedShadow(scheme, 0.1)}, 0 1px 3px ${expectedShadow(scheme, 0.08)}`);
    expect(elevPress(1.5, read)).toBe(elevPress(1, read));
    // Monotonic ambient offset/blur: E1 (4/14) < E2 (6/20) < E3 (12/28).
    const e1Ambient = /0 4px 14px /.exec(s1);
    const e2Ambient = /0 6px 20px /.exec(s2);
    const e3Ambient = /0 12px 28px /.exec(s3);
    expect(Boolean(e1Ambient && e2Ambient && e3Ambient)).toBe(true);
  }
  // Light and dark palettes derive different colours and strictly deeper dark alphas across E1–E3.
  const readLight = (n: string) => vars.light[n];
  const readDark = (n: string) => vars.dark[n];
  expect(elev1(readLight)).not.toBe(elev1(readDark));
  expect(elev2(readLight)).not.toBe(elev2(readDark));
  expect(elev3(readLight)).not.toBe(elev3(readDark));
  expect(alphaOf(expectedShadow("dark", 0.14))).toBeGreaterThan(alphaOf(expectedShadow("light", 0.14)));
});

for (const platform of ["android", "ios", "linux"] as const) {
  test(`the elevation scale, page bar, toolbar and navigation work together (${platform})`, async () => {
    const app = await open("./fixtures/bar-shadows-app.tsx", { width: 390, height: 844, platform, locale: "en-US" });
    const read = () => JSON.parse(app.texts().find((text) => text.startsWith('{"island"')) ?? "{}") as BarShadowsReport;
    await app.waitFor("id:mobile-bottom-nav");
    const report = read();
    expect(report.e1).toBe(`0 1px 3px ${expectedShadow("light", 0.08)}, 0 4px 14px ${expectedShadow("light", 0.1)}`);
    expect(report.e2).toBe(`0 6px 20px ${expectedShadow("light", 0.1)}, 0 1px 3px ${expectedShadow("light", 0.06)}`);
    expect(report.e3).toBe(`0 1px 2px ${expectedShadow("light", 0.05)}, 0 12px 28px ${expectedShadow("light", 0.14)}`);
    expect(report.bar).toBe(report.e2);
    expect(report.island).toBe(report.e2);
    expect(report.press0).toBe(report.e2);
    expect(report.pressHalf).toBe(`0 5px 17px ${expectedShadow("light", 0.1)}, 0 1px 3px ${expectedShadow("light", 0.07)}`);
    expect(report.press1).toBe(`0 4px 14px ${expectedShadow("light", 0.1)}, 0 1px 3px ${expectedShadow("light", 0.08)}`);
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
