// The press targets (lib/touchTarget.ts): the default button and the controls at its height are
// drawn 44pt tall, in every window; a smaller control takes its presses in the room around it too.
import { expect, test } from "nsh/test";
import { BUTTON_HEIGHTS, CIRCLE_BUTTON_SIZES } from "../components/ui";
import { CAPSULE_COMPACT_HEIGHT, CAPSULE_COMPACT_INSET, CAPSULE_COMPACT_SIZE, CAPSULE_NAV_SIZE } from "../components/shared/CapsuleBar";
import { HEAD_TAB_SIZE } from "../components/shared/HeadTabs";
import { TOOLBAR_PILL_GAP, TOOLBAR_PILL_HEIGHT } from "../components/shared/ToolbarPill";
import { TOUCH_TARGET, touchSlopFor } from "../lib/touchTarget";

const tall = (height: number, width?: number, gap?: number) => {
  const slop = touchSlopFor(height, width, gap);
  return { height: height + (slop ? slop.top + slop.bottom : 0), width: width === undefined ? undefined : width + (slop ? slop.left + slop.right : 0) };
};

test("the default button is 44pt and takes no room; the smaller ones reach a 44pt target", () => {
  expect(BUTTON_HEIGHTS).toEqual({ md: 44, sm: 38, xs: 32, xxs: 24 });
  expect(touchSlopFor(BUTTON_HEIGHTS.md)).toBe(undefined);
  expect(tall(BUTTON_HEIGHTS.sm).height).toBe(TOUCH_TARGET);
  expect(tall(BUTTON_HEIGHTS.xs).height).toBe(TOUCH_TARGET);
  // The smallest takes 6pt a side at most, not the row above it.
  expect(tall(BUTTON_HEIGHTS.xxs).height).toBe(36);
  // A text button is wide already: no room at its sides.
  expect(touchSlopFor(BUTTON_HEIGHTS.sm)).toEqual({ top: 3, bottom: 3, left: 0, right: 0 });
});

test("a round button: the default is 44pt as it is drawn; the smaller ones reach 44pt both ways", () => {
  expect(CIRCLE_BUTTON_SIZES).toEqual({ lg: 44, md: 38, sm: 32 });
  expect(touchSlopFor(CIRCLE_BUTTON_SIZES.lg, CIRCLE_BUTTON_SIZES.lg)).toBe(undefined);
  expect(tall(CIRCLE_BUTTON_SIZES.md, CIRCLE_BUTTON_SIZES.md)).toEqual({ height: 44, width: 44 });
  expect(tall(CIRCLE_BUTTON_SIZES.sm, CIRCLE_BUTTON_SIZES.sm)).toEqual({ height: 44, width: 44 });
});

test("the controls drawn to the default button's height are 44pt tall: the toolbar pill, a bar's capsule toolbar, the head tabs", () => {
  expect(BUTTON_HEIGHTS.md).toBe(TOUCH_TARGET);
  expect(TOOLBAR_PILL_HEIGHT).toBe(TOUCH_TARGET);
  expect(CAPSULE_COMPACT_HEIGHT).toBe(TOUCH_TARGET);
  expect(HEAD_TAB_SIZE).toBe(TOUCH_TARGET);
});

test("controls side by side never overlap: each takes half the gap at most", () => {
  // The toolbar pill's toggles (38pt), 2pt apart.
  const toggle = touchSlopFor(CIRCLE_BUTTON_SIZES.md, CIRCLE_BUTTON_SIZES.md, TOOLBAR_PILL_GAP)!;
  expect(toggle.top + CIRCLE_BUTTON_SIZES.md + toggle.bottom).toBe(TOUCH_TARGET);
  expect(toggle.left + toggle.right).toBe(TOOLBAR_PILL_GAP);
  // A compact capsule toolbar's buttons (38pt circles, 2pt apart, matching ToolbarPill).
  const button = touchSlopFor(CAPSULE_COMPACT_SIZE.height, CAPSULE_COMPACT_SIZE.width, CAPSULE_COMPACT_INSET)!;
  expect(button.top + CAPSULE_COMPACT_SIZE.height + button.bottom).toBe(TOUCH_TARGET);
  expect(button.left + button.right).toBe(CAPSULE_COMPACT_INSET);
  // The navigation's own size is large enough.
  expect(touchSlopFor(CAPSULE_NAV_SIZE.height, CAPSULE_NAV_SIZE.width)).toBe(undefined);
});
