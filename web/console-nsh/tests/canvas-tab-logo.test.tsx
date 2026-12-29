// A Canvas tab's plugin logo fills the tab's circle (pages/chat/WorkspacePanel.tsx's CanvasPanel): a
// 34pt round plate inside the 38pt circle's 2pt ring. The ring is for the pointer and the keyboard
// only: the logo tells the selected tab, in its own colours while the others are gray and faded.
// Headless runs read neither a corner nor a border's colour, so these are the classes the two are
// drawn with: the logo's corners by shape (`pluginLogoCornersClass`), and a ring-only tab's circle
// (`HEAD_TAB_RING_CIRCLE_CLASS`) beside every other head tab's (`HEAD_TAB_CIRCLE_CLASS`). Where the
// logo lies in its tab: tests/plugin-canvas.test.tsx.
import { expect, test } from "nsh/test";
import { cornersClass, fittingRadius, RADIUS } from "../components/corners";
import { pluginLogoCornersClass } from "../components/plugins/PluginLogo";
import { HEAD_TAB_CIRCLE_CLASS, HEAD_TAB_RING_CIRCLE_CLASS, HEAD_TAB_SMALL_SIZE } from "../components/shared/HeadTabs";
import { CIRCLE_BUTTON_ON_FILL } from "../components/ui";
import { CANVAS_TAB_LOGO_SIZE, canvasTabLogoStyle } from "../pages/chat/WorkspacePanel";

test("a circle logo is fully round and no squircle; a square one keeps its fitted control radius at every size", () => {
  expect(pluginLogoCornersClass("circle", 34)).toBe("rounded-full");
  expect(pluginLogoCornersClass("circle", 20).split(/\s+/)).toEqual(["rounded-full"]);
  // The sizes the logo is drawn at elsewhere: the sidebar, the Canvas dialog's title, lists, previews, the detail.
  for (const size of [14, 16, 20, 32, 36, 44]) {
    const square = cornersClass(fittingRadius(RADIUS.control, size));
    expect([size, pluginLogoCornersClass("square", size)]).toEqual([size, square]);
    // No shape is the square.
    expect([size, pluginLogoCornersClass(undefined, size)]).toEqual([size, square]);
    expect([size, square.includes("corner-squircle"), square.includes("rounded-full")]).toEqual([size, true, false]);
  }
});

test("a Canvas tab's logo is what the 38pt circle leaves inside its 2pt ring", () => {
  expect(HEAD_TAB_SMALL_SIZE).toBe(38);
  expect(CANVAS_TAB_LOGO_SIZE).toBe(HEAD_TAB_SMALL_SIZE - 2 * 2);
  expect(HEAD_TAB_RING_CIRCLE_CLASS.split(/\s+/).includes("border-2")).toBe(true);
});

test("a ring-only tab's circle has no ring or tint for the selected tab, and no hover or press fill", () => {
  const classes = HEAD_TAB_RING_CIRCLE_CLASS.split(/\s+/);
  // The same 38pt round box as every head tab's.
  for (const cls of ["relative", "size-[38px]", "rounded-full", "items-center", "justify-center", "border-2", "border-transparent"]) {
    expect([cls, classes.includes(cls)]).toEqual([cls, true]);
  }
  // Nothing fills it, in any state: the logo's plate does.
  expect(classes.filter((cls) => /(^|:)bg-/.test(cls))).toEqual([]);
  expect(classes.includes(`group-selected:${CIRCLE_BUTTON_ON_FILL}`)).toBe(false);
  // The ring: none at rest, a line under the pointer and pressed, blue for the keyboard.
  expect(classes.filter((cls) => /(^|:)border-(?!2$)/.test(cls))).toEqual([
    "border-transparent",
    "group-hover:border-line",
    "group-active:border-line",
    "group-focus-visible:border-blue",
  ]);
  // Being selected draws nothing on the circle: no ring, no tint.
  expect(classes.filter((cls) => /(^|:)group-selected:/.test(cls))).toEqual([]);
  expect(classes.includes("group-selected:border-blue")).toBe(false);
  expect(classes.includes("group-selected:bg-blue/12")).toBe(false);
  // The keyboard's ring is the last, over the pointer's line.
  expect(classes[classes.length - 1]).toBe("group-focus-visible:border-blue");
});

test("a Canvas tab's logo tells the selected tab: its own colours, the others gray and faded", () => {
  expect(canvasTabLogoStyle(true)).toEqual({ filter: undefined, opacity: 1 });
  expect(canvasTabLogoStyle(false)).toEqual({ filter: "grayscale(1)", opacity: 0.6 });
});

test("every other head tab keeps its circle: the blue tint while selected, the fills, a blue ring for the keyboard", () => {
  const classes = HEAD_TAB_CIRCLE_CLASS.split(/\s+/);
  expect(CIRCLE_BUTTON_ON_FILL).toBe("bg-blue/12");
  for (const cls of [
    "size-[38px]",
    "rounded-full",
    "group-hover:bg-hover",
    "group-active:bg-press",
    "border-2",
    "border-transparent",
    `group-selected:${CIRCLE_BUTTON_ON_FILL}`,
    "group-focus-visible:border-blue",
  ]) {
    expect([cls, classes.includes(cls)]).toEqual([cls, true]);
  }
  for (const cls of ["group-hover:border-line", "group-active:border-line", "group-selected:border-blue"]) {
    expect([cls, classes.includes(cls)]).toEqual([cls, false]);
  }
  expect(HEAD_TAB_CIRCLE_CLASS).not.toBe(HEAD_TAB_RING_CIRCLE_CLASS);
});
