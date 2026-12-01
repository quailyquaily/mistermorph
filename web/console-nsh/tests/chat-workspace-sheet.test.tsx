// The chat's topic and workspace panel on phones, a sheet from the right: its tabs are round icon
// tabs (components/shared/HeadTabs.tsx, 44pt circles) from the 16pt gutter of a 57pt row, each a 44pt press
// target, and on Android the sheet (a layer outside the app's frame) keeps its tabs and content out
// from under the status bar and the navigation bar by itself, once. The wide window's panel row has
// the same circles on the toolbar pill's line, flush, with its trailing view at the right. Both rows
// end in the head tabs' hairline, which dips under the current tab's circle. Frames come from tests/fixtures/workspace-sheet-app.tsx;
// the rest runs the whole console (lib/systemInsets.ts, pages/chat/WorkspacePanel.tsx).
import type { App, SafeArea } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { rightSheetInsets } from "../lib/systemInsets";
import { openConsole } from "./harness";

type Frame = { x: number; y: number; w: number; h: number; px?: number; py?: number };

/** A phone with gesture navigation: a 24pt status bar, a 16pt gesture handle. */
const BARS = { top: 24, right: 0, bottom: 16, left: 0 };
const NOW = new Date().toISOString();
const topic = (id: string, title: string) => ({ id, title, created_at: NOW, updated_at: NOW });
const QUIET = { "GET /proxy:/todo/tasks": { body: { items: [] } }, "GET /proxy:/tasks": { body: { items: [] } } };

async function openGallery(options: { platform: "android" | "linux"; safeArea?: SafeArea }) {
  const app = await open("./fixtures/workspace-sheet-app.tsx", { width: 390, height: 844, locale: "en-US", ...options });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  const placed = (name: string) => frames()[name]?.py !== undefined;
  const PARTS = ["phone", "wide"].flatMap((row) => ["topic", "workspace"].flatMap((id) => ["", "-box", "-icon"].map((part) => `${row}-tab-${id}${part}`)));
  await app.waitUntil(() => ["page", "sheet-body", "phone-row", "wide-row", "wide-trailing"].every(placed) && PARTS.every((name) => Boolean(frames()[name])));
  return { app, frames };
}

const near = (actual: number, expected: number) => expect(Math.abs(actual - expected)).toBeLessThan(0.5);

for (const [name, safeArea, top, bottom] of [
  ["a status bar and a gesture handle", BARS, 24, 16],
  ["no insets", undefined, 0, 0],
] as const) {
  test(`on Android with ${name} the sheet keeps out from under the system bars once`, async () => {
    const { frames } = await openGallery({ platform: "android", safeArea });
    const f = frames();
    // The frame moves the page below the status bar...
    near(f.page.py!, top);
    // ...but the sheet covers the whole surface: its own padding takes the status bar, so its
    // tabs start right under it, not under the frame's inset again (2 × top) nor under the bar (0).
    near(f["sheet-body"].y, top);
    near(f["sheet-body"].py!, top);
    near(f["phone-row"].py!, top);
    // And at the bottom it keeps above the gesture handle.
    near(f["sheet-body"].h, 844 - top - bottom);
  });
}

test("off Android the sheet adds no inset", async () => {
  const { frames } = await openGallery({ platform: "linux" });
  near(frames().page.py!, 0);
  near(frames()["sheet-body"].py!, 0);
  near(frames()["sheet-body"].h, 844);
});

test("the sheet's tabs are a 57pt row of round icon tabs from its left: 44pt press targets, 44pt circles, the first one's left edge on the 16pt gutter", async () => {
  const { app, frames } = await openGallery({ platform: "android", safeArea: BARS });
  const f = frames();
  const row = f["phone-row"];
  const left = row.px!;
  const top = row.py!;
  // As tall as a page's bar, as wide as the sheet.
  near(row.h, 57);
  near(row.w, f["sheet-body"].w);
  for (const [index, id] of ["topic", "workspace"].entries()) {
    const target = f[`phone-tab-${id}`];
    const box = f[`phone-tab-${id}-box`];
    const icon = f[`phone-tab-${id}-icon`];
    // A 44pt press target, flush with the next, in the middle of the row.
    near(target.w, 44);
    near(target.h, 44);
    near(target.x, left + 16 + 44 * index);
    expect(Math.abs(target.y - (top + (row.h - 44) / 2))).toBeLessThanOrEqual(0.5);
    // The head tabs' 44pt circle in its middle, the 16pt glyph in the circle's.
    near(box.w, 44);
    near(box.h, 44);
    near(box.x, target.x);
    near(box.y, target.y);
    near(icon.w, 16);
    near(icon.h, 16);
    near(icon.x + icon.w / 2, box.x + 22);
    near(icon.y + icon.h / 2, box.y + 22);
    // Where the row's hairline dips for this tab (16 + 44 × index + 22 along the row): its circle's middle.
    near(box.x + box.w / 2, left + 16 + 44 * index + 22);
  }
  // The hairline with its dip is the row's own, once.
  expect(app.count("id:phone-row >> id:chat-workspace-tabs-rule")).toBe(1);
  // The first circle's left edge on the panel's 16pt gutter, in line with the text below; its glyph 14pt in.
  near(f["phone-tab-topic-box"].x, left + 16);
  near(f["phone-tab-topic-icon"].x, left + 30);
  // They keep to the left: the row is not shared between them.
  expect(f["phone-tab-workspace"].x + 44).toBeLessThan(left + row.w / 2);
  // A tab's name is its accessible name, never drawn.
  expect(app.count("id:phone-row >> role:tab")).toBe(2);
  expect(app.count("id:phone-row >> text:Topic")).toBe(0);
  expect(app.count("id:phone-row >> text:Workspace")).toBe(0);
});

test("the wide window's panel row: 57pt, the 44pt circles flush from 2pt at its left with their centres 28pt down, the trailing view at its right", async () => {
  const { app, frames } = await openGallery({ platform: "linux", safeArea: undefined });
  const f = frames();
  const row = f["wide-row"];
  const left = row.px!;
  const top = row.py!;
  near(row.h, 57);
  for (const [index, id] of ["topic", "workspace"].entries()) {
    const target = f[`wide-tab-${id}`];
    const box = f[`wide-tab-${id}-box`];
    const icon = f[`wide-tab-${id}-icon`];
    // The tab is its circle: flush, 6pt down, its centre on the toolbar pill's buttons' line (28pt).
    near(box.w, 44);
    near(box.h, 44);
    near(box.x, left + 2 + 44 * index);
    near(box.y, top + 6);
    near(box.y + box.h / 2, top + 28);
    for (const key of ["x", "y", "w", "h"] as const) near(target[key], box[key]);
    near(icon.w, 16);
    near(icon.x + icon.w / 2, box.x + 22);
    near(icon.y + icon.h / 2, box.y + 22);
    // Where the row's hairline dips for this tab (2 + 44 × index + 22 along the row): its circle's middle.
    near(box.x + box.w / 2, left + 2 + 44 * index + 22);
  }
  expect(app.count("id:wide-row >> id:chat-workspace-tabs-rule")).toBe(1);
  // The first glyph on the panel's 16pt gutter.
  near(f["wide-tab-topic-icon"].x, left + 16);
  // The trailing view ends 12pt from the row's right, clear of the tabs.
  const trailing = f["wide-trailing"];
  near(trailing.px! + trailing.w, left + row.w - 12);
  expect(f["wide-tab-workspace-box"].x + 38).toBeLessThan(trailing.px!);
  expect(app.count("id:wide-row >> text:Topic")).toBe(0);
});

test("a press on a sheet's tab selects it once, and the pressed one is the selected tab", async () => {
  const { app } = await openGallery({ platform: "android", safeArea: BARS });
  const state = (id: string) => (app.count(`id:phone-row >> id:chat-workspace-tab-${id}-selected`) ? "selected" : app.count(`id:phone-row >> id:chat-workspace-tab-${id}-idle`) ? "idle" : "none");
  expect([state("topic"), state("workspace")]).toEqual(["selected", "idle"]);
  await app.press("id:phone-row >> role:tab[Workspace]");
  await app.waitFor("text:Workspace body");
  expect(app.texts()).toContain("open=true tab=workspace presses=1 wide=topic");
  expect([state("topic"), state("workspace")]).toEqual(["idle", "selected"]);
  // The hairline stays the row's one rule (its dip, drawn on a canvas, is not read here).
  expect(app.count("id:phone-row >> id:chat-workspace-tabs-rule")).toBe(1);
  // The current tab pressed again changes nothing.
  await app.press("id:phone-row >> id:chat-workspace-tab-workspace");
  expect(app.texts()).toContain("open=true tab=workspace presses=1 wide=topic");
  await app.press("id:phone-row >> role:tab[Topic]");
  await app.waitFor("text:Topic body");
  expect(app.texts()).toContain("open=true tab=topic presses=2 wide=topic");
  expect([state("topic"), state("workspace")]).toEqual(["selected", "idle"]);
});

test("the keyboard: the tabs are one Tab stop at the current tab, and the arrows choose the other", async () => {
  const { app } = await openGallery({ platform: "linux" });
  // The open sheet keeps the focus: its tab list is the first stop.
  await app.keyboard.press("tab");
  await app.keyboard.press("right");
  await app.waitFor("text:Workspace body");
  expect(app.count("id:phone-row >> id:chat-workspace-tab-workspace-selected")).toBe(1);
  await app.keyboard.press("left");
  await app.waitFor("text:Topic body");
  expect(app.texts()).toContain("open=true tab=topic presses=2 wide=topic");
});

test("the right sheet's insets: the status bar, its side, the bottom bar unless the keyboard covers it; never its open side", () => {
  expect(rightSheetInsets(BARS, 0)).toEqual({ top: 24, right: 0, bottom: 16, left: 0 });
  // Zero or unreported insets: nothing at all.
  expect(rightSheetInsets({}, 0)).toEqual({ top: 0, right: 0, bottom: 0, left: 0 });
  expect(rightSheetInsets({ top: 0, right: 0, bottom: 0, left: 0 }, 0)).toEqual({ top: 0, right: 0, bottom: 0, left: 0 });
  // The keyboard covers the navigation bar, and the sheet's window already ends at the keyboard's
  // top: no bottom inset, and not the keyboard's height again.
  expect(rightSheetInsets(BARS, 300)).toEqual({ top: 24, right: 0, bottom: 0, left: 0 });
  // Landscape with button navigation: the bar at the right is the sheet's edge, the cutout at the
  // left is under the scrim.
  expect(rightSheetInsets({ top: 24, right: 48, bottom: 0, left: 32 }, 0)).toEqual({ top: 24, right: 48, bottom: 0, left: 0 });
  // Garbage from the platform is no room.
  expect(rightSheetInsets({ top: Number.NaN, bottom: -4 }, Number.NaN)).toEqual({ top: 0, right: 0, bottom: 0, left: 0 });
});

/* ---------- the whole console ---------- */

async function openTopic(app: App) {
  await app.waitFor("id:chat-workspace-toggle");
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
}

for (const safeArea of [BARS, undefined]) {
  test(`the Android phone's sheet opens, switches tabs and keeps them, closes and reopens (${safeArea ? "insets" : "no insets"})`, async () => {
    const { app } = await openConsole({
      platform: "android",
      safeArea,
      location: "/e/default/chat/topic-1",
      api: {
        ...QUIET,
        "GET /proxy:/topics": { body: { items: [topic("topic-1", "Ops")] } },
        "GET /proxy:/topic/topic-1/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
      },
    });
    // A first open: the topic tab, with both tabs offered.
    await openTopic(app);
    expect(app.count("role:tab")).toBe(2);
    expect(app.count("id:chat-workspace-tabs >> id:chat-workspace-tabs-rule")).toBe(1);
    await app.waitFor("id:chat-topic-panel");
    // The workspace tab: nothing attached yet, and attaching is offered.
    await app.press("role:tab[Workspace]");
    await app.waitFor("No workspace attached");
    await app.waitFor("id:chat-workspace-attach");
    expect(app.shows("id:chat-topic-panel")).toBe(false);
    // Back closes the sheet, not the topic.
    await app.back();
    await app.waitFor("id:chat-workspace-panel", { state: "gone" });
    expect(app.shows("id:chat-back")).toBe(true);
    // Reopened, it is on the tab it was left on.
    await openTopic(app);
    await app.waitFor("id:chat-workspace-attach");
    await app.press("role:tab[Topic]");
    await app.waitFor("id:chat-topic-panel");
    await app.back();
    await app.waitFor("id:chat-workspace-panel", { state: "gone" });
  });
}

test("a TODO item's topic with no workspace has one tab in the sheet, and it works", async () => {
  const { app } = await openConsole({
    platform: "android",
    safeArea: BARS,
    location: "/e/default/chat/_cron_job1",
    api: {
      ...QUIET,
      "GET /proxy:/topics": { body: { items: [topic("_cron_job1", "Daily digest")] } },
      "GET /proxy:/topic/_cron_job1/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
    },
  });
  await openTopic(app);
  await app.waitFor("id:chat-topic-panel");
  expect(app.count("role:tab")).toBe(1);
  await app.press("role:tab[Topic]");
  expect(app.shows("id:chat-topic-panel")).toBe(true);
  await app.back();
  await app.waitFor("id:chat-workspace-panel", { state: "gone" });
});

test("on a wide window the panel stays beside the conversation with its toggle in the tab row", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    kv: { mistermorph_console_workspace_sidebar_open_v1: "true" },
    api: {
      ...QUIET,
      "GET /proxy:/topics": { body: { items: [topic("topic-1", "Ops")] } },
      "GET /proxy:/topic/topic-1/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
    },
  });
  await app.waitFor("id:chat-workspace-panel");
  expect(app.count("role:tab")).toBe(2);
  expect(app.shows("id:chat-workspace-toggle")).toBe(true);
  await app.press("role:tab[Workspace]");
  await app.waitFor("No workspace attached");
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel", { state: "gone" });
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  await app.waitFor("No workspace attached");
});
