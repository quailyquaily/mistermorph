// Blurred glass (lib/glassPolicy.ts, lib/glass.ts, components/frame/glassBar.tsx): the composer's
// frame, the bars over scrolling lists and the phone's bottom navigation share one tint and one
// blur where the window draws glass, and are opaque where it does not (no `backdrop-filter`, the
// reader asked for less transparency, Android before 12, the desktop app). A glass bar's scroller
// runs on under the bar and starts with the bar's room, so nothing moves at the top of a list; a
// window without glass is laid out exactly as before. Headless nsh has no style query: the look is
// checked on the classes and style the surfaces draw with, the layout on frames, and the real
// pages on the marks the surfaces carry (`bar-room-<pt>`, `chat-composer-frame.glass`,
// `mobile-nav-capsule.glass`).
import { expect, test } from "nsh/test";
import { browserBackdropFilter, GLASS_TINT, glassAvailable, glassFill } from "../lib/glassPolicy";
import { composerFrameClass } from "../components/chat/composerField";

/* ---------- the policy ---------- */

test("glass is drawn only where the window blurs a backdrop", () => {
  // A browser: by `backdrop-filter`.
  expect(glassAvailable({ os: "web", backdropFilter: true })).toBe(true);
  expect(glassAvailable({ os: "web", backdropFilter: false })).toBe(false);
  expect(glassAvailable({ os: "web" })).toBe(false);
  // Android: from API 31, where nsh draws the blur.
  expect(glassAvailable({ os: "android", version: "31" })).toBe(true);
  expect(glassAvailable({ os: "android", version: "35" })).toBe(true);
  expect(glassAvailable({ os: "android", version: "30" })).toBe(false);
  expect(glassAvailable({ os: "android", version: "" })).toBe(false);
  expect(glassAvailable({ os: "android" })).toBe(false);
  expect(glassAvailable({ os: "ios", version: "17.5" })).toBe(true);
  // The desktop app's renderer draws no backdrop blur.
  for (const os of ["linux", "macos", "windows"]) expect(glassAvailable({ os, backdropFilter: true })).toBe(false);
});

test("a reader who asked for less transparency gets opaque surfaces everywhere", () => {
  expect(glassAvailable({ os: "web", backdropFilter: true, reducedTransparency: true })).toBe(false);
  expect(glassAvailable({ os: "android", version: "35", reducedTransparency: true })).toBe(false);
  expect(glassAvailable({ os: "ios", reducedTransparency: true })).toBe(false);
});

test("a browser is asked for backdrop-filter, by its prefixed name too", () => {
  const asked: string[] = [];
  const css = (known: string[]) => ({
    supports: (property: string, value: string) => {
      asked.push(`${property}: ${value}`);
      return known.includes(property);
    },
  });
  expect(browserBackdropFilter({ CSS: css(["backdrop-filter"]) })).toBe(true);
  expect(browserBackdropFilter({ CSS: css(["-webkit-backdrop-filter"]) })).toBe(true);
  expect(browserBackdropFilter({ CSS: css([]) })).toBe(false);
  expect(asked).toContain("backdrop-filter: blur(1px)");
  // No CSS object (a window that is not a browser), or one that throws.
  expect(browserBackdropFilter({})).toBe(false);
  expect(browserBackdropFilter({ CSS: {} })).toBe(false);
  expect(
    browserBackdropFilter({
      CSS: {
        supports: () => {
          throw new Error("no");
        },
      },
    }),
  ).toBe(false);
});

test("the surfaces share one tint, and are opaque without glass", () => {
  expect(glassFill("bar", true)).toBe(`bg-paper/${GLASS_TINT}`);
  expect(glassFill("nav", true)).toBe(`bg-card/${GLASS_TINT}`);
  expect(glassFill("composer", true)).toBe(`bg-dialog/${GLASS_TINT}`);
  // The tint keeps most of the fill, so text on it stays readable over busy content.
  expect(GLASS_TINT).toBeGreaterThanOrEqual(70);
  expect(GLASS_TINT).toBeLessThan(100);
  // Without glass: the navigation's card, opaque (no tint with nothing blurred behind it); the
  // composer's own field fill; a bar adds nothing to the page's paper.
  expect(glassFill("nav", false)).toBe("bg-card");
  expect(glassFill("composer", false)).toBe("bg-field");
  expect(glassFill("bar", false)).toBe("");
  for (const surface of ["bar", "nav", "composer"] as const) expect(glassFill(surface, false)).not.toContain("/");
});

test("the composer's frame changes only its fill for glass", () => {
  for (const mobile of [true, false]) {
    const plain = composerFrameClass(mobile).split(" ");
    const glass = composerFrameClass(mobile, true).split(" ");
    expect(plain).toContain("bg-field");
    expect(glass).toContain(`bg-dialog/${GLASS_TINT}`);
    expect(glass).not.toContain("bg-field");
    // The border, the radius, the focus shadow and its easing are the same.
    expect(glass.filter((name) => !name.startsWith("bg-"))).toEqual(plain.filter((name) => !name.startsWith("bg-")));
  }
});
