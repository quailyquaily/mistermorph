// The phone's drawers from the right and the system's bars and cutouts (lib/systemInsets.ts
// `rightSheetInsets`, lib/shell.ts `rightSheetPopupStyle`): the shared `SidePane` sheet (Settings'
// panes, the channels' settings, Audit's details, ...) and the chat's
// workspace sheet are layers over the whole surface, outside the app's frame. Each pads its popup
// by the insets of the edges it touches, once: the paper runs under the bars, the head, the
// scrolling body and the foot's actions stay clear of them. A wide window's pane is the same drawer.
// Frames come from tests/fixtures/right-drawers-app.tsx, laid out by
// the headless engine: no device, no software keyboard (its part is checked on the numbers).
import type { Platform, SafeArea } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { rightSheetInsets, rightSheetPadding } from "../lib/systemInsets";

type Frame = { x: number; y: number; w: number; h: number; px?: number; py?: number };

const SHEETS = ["side", "workspace"] as const;
const PARTS = ["body", "head", "scroll", "foot"] as const;
/** A sheet whose card stands in from its edges by gaps of its own. */
const STORE_GAPS = { top: 6, right: 4, bottom: 4 };
const NONE = { top: 0, right: 0, bottom: 0, left: 0 };

async function openDrawers(options: { platform: Platform; width?: number; height?: number; safeArea?: SafeArea }) {
  const width = options.width ?? 390;
  const height = options.height ?? 844;
  const app = await open("./fixtures/right-drawers-app.tsx", { width, height, locale: "en-US", platform: options.platform, safeArea: options.safeArea });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  const placed = (name: string) => frames()[name]?.py !== undefined;
  await app.waitUntil(() => SHEETS.every((sheet) => PARTS.every((part) => placed(`${sheet}-${part}`))) && placed("page"));
  return { app, frames, width, height };
}

test("the drawers' actions are pressed where they are drawn, and each closes its own drawer", async () => {
  const { app } = await openDrawers({ platform: "android", safeArea: { top: 24, right: 0, bottom: 48, left: 0 } });
  // The newer sheet is on top: the side pane, then the workspace sheet.
  for (const [index, sheet] of ["side", "workspace"].entries()) {
    await app.press(`id:${sheet}-close`);
    await app.waitFor(`id:${sheet}-close`, { state: "gone" });
    expect(app.texts()).toContain(`closed=${["side", "workspace"].slice(0, index + 1).join(",")}`);
  }
});

test("the right sheet's insets: top, right and bottom from the system, nothing for the keyboard twice", () => {
  const bars = { top: 24, right: 0, bottom: 48, left: 0 };
  expect(rightSheetInsets(bars)).toEqual({ top: 24, right: 0, bottom: 48, left: 0 });
  expect(rightSheetInsets({})).toEqual(NONE);
  expect(rightSheetInsets(NONE, 0)).toEqual(NONE);
  // Android lays the sheet's window out above the keyboard, which covers the navigation bar: the
  // sheet's foot is the keyboard's top, with neither the inset nor the keyboard's height under it.
  expect(rightSheetInsets(bars, 320)).toEqual({ top: 24, right: 0, bottom: 0, left: 0 });
  // The keyboard goes down: the inset is back.
  expect(rightSheetInsets(bars, 0).bottom).toBe(48);
  // Landscape: the side the sheet is docked at, never the open one.
  expect(rightSheetInsets({ top: 0, right: 48, bottom: 0, left: 32 })).toEqual({ top: 0, right: 48, bottom: 0, left: 0 });
  expect(rightSheetInsets({ top: Number.NaN, right: -1, bottom: undefined }, Number.NaN)).toEqual(NONE);
});

test("the right sheet's padding: the insets once, on top of the sheet's own gaps; nothing where there are none", () => {
  // No insets on this platform, no padding of its own: no style at all (the classes stand).
  expect(rightSheetPadding(null)).toBe(undefined);
  // No insets, own gaps: the gaps alone.
  expect(rightSheetPadding(null, STORE_GAPS)).toEqual({ paddingTop: 6, paddingRight: 4, paddingBottom: 4 });
  // Zero insets: zero padding.
  expect(rightSheetPadding(NONE)).toEqual({ paddingTop: 0, paddingRight: 0, paddingBottom: 0 });
  expect(rightSheetPadding(NONE, STORE_GAPS)).toEqual({ paddingTop: 6, paddingRight: 4, paddingBottom: 4 });
  // Insets: each once, never a left one.
  const insets = rightSheetInsets({ top: 24, right: 48, bottom: 16, left: 32 });
  expect(rightSheetPadding(insets)).toEqual({ paddingTop: 24, paddingRight: 48, paddingBottom: 16 });
  expect(rightSheetPadding(insets, STORE_GAPS)).toEqual({ paddingTop: 30, paddingRight: 52, paddingBottom: 20 });
});
