// What the chat's two sheets from the right are painted with on a phone, behind the status bar and
// down to the navigation bar: Solo's dashboard (its button in the bar's pill) and the workspace panel
// (the button beside it) are the same sheet (pages/chat/WorkspacePanel.tsx `WorkspaceSheet`), and the
// sheet's paper is the one ground of both. The paper runs under the system bars and pads its content
// out from under them (right-drawer-insets.test.tsx): a ground of the content's own ends below the
// status bar and leaves the paper there as a strip of another colour, as Solo's dashboard's did.
//
// The headless engine draws nothing and gives no view's padding: a ground is read off every view
// around a part deep inside the sheet. The status bar's own icons are the platform's, by nsh.json.
import { expect, test } from "nsh/test";
import { themeOf, THEMES } from "../lib/core/themes.js";
import manifest from "../nsh.json";
import type { ConsoleOptions } from "./harness";
import { openGroups, openSoloWork, settle, thread, world } from "./soloWorkStub";

type App = Awaited<ReturnType<typeof openSoloWork>>["app"];
type Sheet = { button: string; body: string; deep: string };
const DASHBOARD: Sheet = { button: "id:chat-solo-threads-button", body: "id:chat-solo-threads", deep: "id:solo-threads-section" };
const WORKSPACE: Sheet = { button: "id:chat-workspace-toggle", body: "id:chat-workspace-panel", deep: "id:chat-workspace-tabs" };
const colour = (theme: string, token: string) => {
  const hex = (themeOf(theme).vars as Record<string, string>)[token].toLowerCase();
  return hex.length === 7 ? `${hex}ff` : hex;
};
const paper = (theme: string) => colour(theme, "card");

/** Every view with a ground (`viewStyle` is cheap, a count is not). */
function filled(app: App): [string, string][] {
  const found: [string, string][] = [];
  for (let n = 1; n < 4000; n++) {
    const fill = app.viewStyle(`view:${n}`)?.backgroundColor;
    if (fill && !fill.endsWith("00")) found.push([`view:${n}`, fill]);
  }
  return found;
}
/** Every painted view of the open sheet that holds its `deep` part, from the outside in. */
const painted = (app: App, sheet: Sheet) =>
  // The app's own frame holds the sheet too, and the composer, which no sheet does.
  filled(app).filter(([id]) => app.count(`${id} >> ${sheet.deep}`) > 0 && app.count(`${id} >> id:chat-composer-input`) === 0);
const grounds = (app: App, sheet: Sheet) => painted(app, sheet).map(([, fill]) => fill);
/** Whether a scrim is over the conversation. */
const scrimmed = (app: App, theme: string) => filled(app).some(([, fill]) => fill === colour(theme, "scrim"));
/** The page under the sheets: the app's frame (App.tsx `bg-paper`; its testID says its foot). */
function page(app: App): string {
  for (let bottom = 0; bottom <= 120; bottom++) {
    const style = app.viewStyle(`id:app-frame.bottom-${bottom}`);
    if (style) return String(style.backgroundColor ?? "");
  }
  return "";
}

async function openSolo(options: ConsoleOptions = {}) {
  const { app } = await openSoloWork(world({ topics: [thread("run", "Build report", 5)] }), {
    width: 390,
    height: 844,
    popupProbe: true,
    ...options,
  });
  await app.waitFor(DASHBOARD.button);
  return app;
}
async function show(app: App, sheet: Sheet) {
  await app.press(sheet.button);
  await settle(app);
  expect([app.count("role:dialog"), app.count(sheet.body)]).toEqual([1, 1]);
}
const gone = (app: App) => expect([app.count("role:dialog"), app.count(DASHBOARD.body), app.count(WORKSPACE.body)]).toEqual([0, 0, 0]);

test("leaving by a thread and by See all leaves no sheet, scrim or ground behind", async () => {
  const app = await openSolo({ platform: "android", safeArea: { top: 24, right: 0, bottom: 16, left: 0 }, kv: { "mistermorph.theme": "midnight" } });
  const left = () => {
    gone(app);
    expect([page(app), scrimmed(app, "midnight")]).toEqual([colour("midnight", "paper"), false]);
  };
  await show(app, DASHBOARD);
  await openGroups(app, ["other"]);
  await app.waitFor("id:solo-thread-run");
  await app.press("id:solo-thread-run");
  await settle(app, 2000);
  await app.waitFor("text:Conversation of run.");
  left();
  await app.back();
  await settle(app);
  await show(app, DASHBOARD);
  await app.press("id:solo-threads-see-all");
  await settle(app, 2000);
  left();
  await app.back();
  await settle(app, 2000);
  await show(app, DASHBOARD);
  expect(grounds(app, DASHBOARD)).toEqual([paper("midnight")]);
});

test("the status bar icons read on every paper, and follow the theme's appearance", () => {
  // Without the default nsh's Android runtime is told nothing and takes the system's light or dark
  // mode for the icons, whatever the theme (PORTING.md); the capability alone asks for nothing.
  expect((manifest as any).statusBar).toEqual({ foreground: "auto" });
  expect((manifest as any).capabilities.statusBar).toBe(true);
  const luminance = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  for (const { id, scheme } of THEMES) {
    const ground = luminance(paper(id));
    // "auto" is dark icons for a light theme and light ones for a dark theme.
    const contrast = scheme === "light" ? (ground + 0.05) / 0.05 : 1.05 / (ground + 0.05);
    expect([id, contrast > 7]).toEqual([id, true]);
  }
});
