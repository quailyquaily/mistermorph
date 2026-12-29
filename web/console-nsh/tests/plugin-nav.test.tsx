// The navigation's plugins (FT386): an agent's enabled workbench plugins (`canvas.surface` "nav"
// or "both") are a group of their own. In the sidebar, between the pages and the line above Usage:
// a header that folds them away (remembered), their rows with 18pt logos or monograms, and on the
// folded sidebar one button that lists them in a bubble. On a phone, a Plugins slot between Jobs
// and More that opens their sheet; More keeps the navigation's own four pages. Without such a
// plugin neither is there. Where their pages sit in the navigation's order: tests/nav-motion.test.tsx.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { pluginMonogram } from "../components/plugins/PluginNavLogo";
import { openConsole } from "./harness";

const NOW = new Date().toISOString();
const plugin = (name: string, title: string, surface: string, overrides: Record<string, unknown> = {}) => ({
  name,
  enabled: true,
  canvas: { entry: "canvas/index.html", title, surface },
  ...overrides,
});
const CANVAS = { entry: "canvas/index.html", html: "<!doctype html><p>Canvas</p>", actions: [], state: {}, state_revision: "s1" };
// Listed out of order: the navigation shows them by name.
const PLUGINS = [
  plugin("workbench", "Ops Workbench", "nav", { logo: "logo.png", logo_hash: "1122334455667788" }),
  plugin("hybrid", "hybrid board", "both"),
  plugin("notes", "Topic Notes", "topic"),
  plugin("disabled_wb", "Disabled WB", "nav", { enabled: false }),
];
const api = (items: unknown[]) => ({
  "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
  "GET /proxy:/topic/topic-1/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
  "GET /proxy:/tasks": { body: { items: [] } },
  "GET /proxy:/todo/tasks": { body: { items: [] } },
  "GET /settings/plugins": { body: { ok: true, active: true, items } },
  "GET /proxy/download:/plugins/logo": { status: 200, headers: { "content-type": "image/png" }, body: "png-bytes" },
  "GET /settings/plugins/canvas": (req: any) => {
    const name = req.query.get("name");
    return { body: { ...CANVAS, id: name, name, surface: name === "workbench" ? "nav" : "both" } };
  },
  "GET /settings/plugins/canvas/state": { body: { state: {}, state_revision: "s1" } },
});

const COLLAPSED_KEY = "mistermorph.sidebarPluginsCollapsed";
function savedValue(app: App, key: string): string | null | undefined {
  const writes = app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === key);
  return writes.length ? ((writes.at(-1)!.data as any).value as string | null) : undefined;
}
function lastLocation(app: App) {
  const history = app.host.calls().filter((call) => call.name === "morph.history");
  return String((history.at(-1)?.data as { url?: string })?.url || "");
}
const box = (app: App, id: string) => app.layout(`id:${id}`)!;
const top = (app: App, id: string) => box(app, id).y;
const middle = (app: App, id: string) => box(app, id).y + box(app, id).height / 2;
const size = (app: App, id: string) => [box(app, id).width, box(app, id).height];
/** The sidebar's band is on `id`: its centre at the row's middle. */
const bandOn = (app: App, id: string) => app.count("id:sidebar-band-center") === 1 && Math.abs(top(app, "sidebar-band-center") - middle(app, id)) < 0.5;

async function openDesktop(options: { location?: string; kv?: Record<string, string>; items?: unknown[] } = {}) {
  const opened = await openConsole({
    location: options.location ?? "/e/default/chat/topic-1",
    width: 1400,
    height: 800,
    reducedMotion: true,
    kv: options.kv,
    api: api(options.items ?? PLUGINS),
  });
  await opened.app.waitFor("id:nav-settings");
  return opened;
}

test("a monogram is the title's first letter or digit, in capitals", () => {
  expect(pluginMonogram("hybrid board")).toBe("H");
  expect(pluginMonogram("  « sprint »")).toBe("S");
  expect(pluginMonogram("2048")).toBe("2");
  expect(pluginMonogram("éclair")).toBe("É");
  expect(pluginMonogram("看板")).toBe("看");
  // Neither a letter nor a digit: none (the plate shows the puzzle piece).
  expect(pluginMonogram("—")).toBe("");
  expect(pluginMonogram("")).toBe("");
});

test("the sidebar lists the workbench plugins as a group between Memories and the line above Usage, with 18pt logos and monograms", async () => {
  const { app } = await openDesktop();
  await app.waitFor("id:nav-plugin-workbench");
  // Enabled "nav" and "both" plugins, by name; a topic-only or disabled one is none of the navigation's.
  expect(app.count("id:nav-plugin-hybrid")).toBe(1);
  expect(app.count("id:nav-plugin-notes")).toBe(0);
  expect(app.count("id:nav-plugin-disabled_wb")).toBe(0);
  const order = ["nav-memories", "nav-plugins-separator", "nav-plugins-group", "nav-plugin-hybrid", "nav-plugin-workbench", "nav-separator", "nav-stats", "nav-settings"];
  const tops = order.map((id) => top(app, id));
  expect([...tops].sort((a, b) => a - b)).toEqual(tops);
  expect(new Set(tops).size).toBe(order.length);
  // One line above the group, of the same geometry as the one above Usage; no rail button unfolded.
  expect(app.count("id:nav-plugins-separator")).toBe(1);
  expect(app.count("id:nav-separator")).toBe(1);
  expect([box(app, "nav-plugins-separator").x, ...size(app, "nav-plugins-separator")]).toEqual([box(app, "nav-separator").x, ...size(app, "nav-separator")]);
  expect(app.count("id:nav-plugins-rail")).toBe(0);
  // The header: the group's name, how many it holds, open.
  expect(app.accessibility("id:nav-plugins-group")).toMatchObject({ role: "button", label: "Plugins" });
  expect(app.shows("id:nav-plugins-group >> text:PLUGINS")).toBe(true);
  expect(app.shows("id:nav-plugins-count >> text:/^2$/")).toBe(true);
  expect(app.count("id:nav-plugins-caret.open")).toBe(1);
  expect(box(app, "nav-plugins-group").height).toBe(32);
  // Rows as tall as the pages', with an 18pt mark: the logo, or the title's initial on a plate.
  expect(box(app, "nav-plugin-workbench").height).toBe(42);
  expect(size(app, "nav-plugin-workbench-logo")).toEqual([18, 18]);
  expect(size(app, "nav-plugin-hybrid-logo")).toEqual([18, 18]);
  expect(size(app, "nav-plugin-hybrid-logo-monogram")).toEqual([18, 18]);
  expect(app.shows("id:nav-plugin-hybrid-logo-monogram >> text:/^H$/")).toBe(true);
  expect(app.shows("id:nav-plugin-workbench >> text:Ops Workbench")).toBe(true);
  // The titles start where the pages' do.
  const titleLeft = (row: string, text: string) => app.layout(`id:${row} >> text:${text}`)!.x;
  expect(titleLeft("nav-plugin-workbench", "Ops Workbench")).toBe(titleLeft("nav-memories", "Memories"));
});

test("the group folds to its header and back, remembered; folded, the header is the open plugin's row and carries the band", async () => {
  const { app } = await openDesktop();
  await app.waitFor("id:nav-plugin-workbench");
  expect(savedValue(app, COLLAPSED_KEY)).toBe(undefined);
  // The page is a topic: the band is on Topics, and the folded header names no plugin.
  await app.waitUntil(() => bandOn(app, "nav-chat"));
  await app.press("id:nav-plugins-group");
  await app.waitFor("id:nav-plugin-workbench", { state: "gone" });
  expect(app.count("id:nav-plugin-hybrid")).toBe(0);
  expect(savedValue(app, COLLAPSED_KEY)).toBe("1");
  expect(app.count("id:nav-plugins-caret.folded")).toBe(1);
  expect(box(app, "nav-plugins-group").height).toBe(32);
  expect(app.count("id:nav-plugins-group-title")).toBe(0);
  // Usage and Settings come up under it.
  expect(top(app, "nav-separator")).toBeGreaterThan(top(app, "nav-plugins-group"));
  expect(top(app, "nav-separator") - (top(app, "nav-plugins-group") + 32)).toBe(12);
  await app.press("id:nav-plugins-group");
  await app.waitFor("id:nav-plugin-workbench");
  expect(savedValue(app, COLLAPSED_KEY)).toBe("0");

  // A plugin's page: its row carries the band.
  await app.press("id:nav-plugin-workbench");
  await app.waitFor("id:plugin-canvas-page");
  expect(lastLocation(app).endsWith("/e/default/plugins/workbench")).toBe(true);
  await app.waitUntil(() => bandOn(app, "nav-plugin-workbench"));
  // Folded now, the header stands for it: a row's height, the plugin's mark (14pt) and title, the band on it.
  await app.press("id:nav-plugins-group");
  await app.waitFor("id:nav-plugins-group-title");
  expect(app.count("id:nav-plugin-workbench")).toBe(0);
  expect(box(app, "nav-plugins-group").height).toBe(42);
  expect(app.shows("id:nav-plugins-group >> text:Ops Workbench")).toBe(true);
  expect(size(app, "nav-plugins-group-logo")).toEqual([14, 14]);
  await app.waitUntil(() => bandOn(app, "nav-plugins-group"));
  // Another page: the header is a header again, and the band is that page's.
  await app.press("id:nav-memories");
  await app.waitFor("id:nav-plugins-group-title", { state: "gone" });
  expect(box(app, "nav-plugins-group").height).toBe(32);
  await app.waitUntil(() => bandOn(app, "nav-memories"));
});

test("a group saved folded opens folded", async () => {
  const { app } = await openDesktop({ kv: { [COLLAPSED_KEY]: "1" } });
  await app.waitFor("id:nav-plugins-group");
  await app.waitFor("id:nav-plugins-caret.folded");
  expect(app.count("id:nav-plugin-workbench")).toBe(0);
  expect(app.count("id:nav-plugin-hybrid")).toBe(0);
  expect(app.accessibility("id:nav-plugins-group")).toMatchObject({ role: "button", label: "Plugins" });
});

test("the folded sidebar has one Plugins button, which lists them in a bubble with a way to Settings", async () => {
  const { app } = await openDesktop({ kv: { "mistermorph.sidebarCollapsed": "1" } });
  await app.waitFor("id:nav-plugins-rail");
  await app.waitUntil(() => app.layout("id:sidebar")?.width === 52);
  // One button between two lines, whatever the plugins' number: no rows, no header.
  expect(app.count("id:nav-plugins-rail")).toBe(1);
  expect(app.count("id:nav-plugin-workbench")).toBe(0);
  expect(app.count("id:nav-plugin-hybrid")).toBe(0);
  expect(app.count("id:nav-plugins-group")).toBe(0);
  const order = ["nav-memories", "nav-plugins-separator", "nav-plugins-rail", "nav-separator", "nav-stats", "nav-settings"];
  const tops = order.map((id) => top(app, id));
  expect([...tops].sort((a, b) => a - b)).toEqual(tops);
  expect(size(app, "nav-plugins-rail")).toEqual([52, 42]);
  // No plugin is the page: the puzzle piece, named for the group.
  expect(app.count("id:nav-plugins-rail-face.idle")).toBe(1);
  expect(app.count("id:nav-plugins-rail-icon")).toBe(1);
  expect(app.accessibility("id:nav-plugins-rail")).toMatchObject({ role: "button", label: "Plugins" });

  // Its list: the plugins by name with their 18pt marks, then Manage plugins.
  await app.press("id:nav-plugins-rail");
  await app.waitFor("id:nav-plugins-popover-list");
  expect(app.shows("id:nav-plugins-popover-list >> text:PLUGINS")).toBe(true);
  expect(top(app, "nav-plugins-option-hybrid")).toBeLessThan(top(app, "nav-plugins-option-workbench"));
  expect(top(app, "nav-plugins-option-workbench")).toBeLessThan(top(app, "nav-plugins-manage"));
  expect(size(app, "nav-plugins-option-workbench-logo")).toEqual([18, 18]);
  expect(app.shows("id:nav-plugins-option-hybrid-logo-monogram >> text:/^H$/")).toBe(true);
  expect(app.shows("id:nav-plugins-manage >> text:Manage plugins")).toBe(true);
  // Two plugins: no filter (more than eight get one).
  expect(app.count("id:nav-plugins-popover-filter")).toBe(0);
  await app.press("id:nav-plugins-option-hybrid");
  await app.waitFor("id:plugin-canvas-page");
  expect(lastLocation(app).endsWith("/e/default/plugins/hybrid")).toBe(true);
  await app.waitFor("id:nav-plugins-popover-list", { state: "gone" });
  // The button is the page's now: the plugin's mark, its name with the group's, the band on it.
  await app.waitFor("id:nav-plugins-rail-face.current");
  expect(size(app, "nav-plugins-rail-logo")).toEqual([18, 18]);
  expect(app.shows("id:nav-plugins-rail-logo-monogram >> text:/^H$/")).toBe(true);
  expect(app.accessibility("id:nav-plugins-rail")).toMatchObject({ role: "button", label: "hybrid board · Plugins" });
  await app.waitUntil(() => bandOn(app, "nav-plugins-rail"));

  // The last row opens Settings → Plugins.
  await app.press("id:nav-plugins-rail");
  await app.waitFor("id:nav-plugins-manage");
  await app.press("id:nav-plugins-manage");
  await app.waitUntil(() => lastLocation(app).endsWith("/e/default/settings/plugins"));
  await app.waitFor("id:nav-plugins-rail-face.idle");
});

test("more than eight plugins get a filter in the rail's list", async () => {
  const many = Array.from({ length: 9 }, (_, index) => plugin(`p${index}`, `Plugin ${index}`, "nav"));
  const { app } = await openDesktop({ kv: { "mistermorph.sidebarCollapsed": "1" }, items: many });
  await app.waitFor("id:nav-plugins-rail");
  await app.press("id:nav-plugins-rail");
  await app.waitFor("id:nav-plugins-popover-list");
  expect(app.count("id:nav-plugins-popover-filter")).toBe(1);
  expect(app.count("id:nav-plugins-option-p8")).toBe(1);
});

test("without a workbench plugin the sidebar and the phone's bar are the navigation's own", async () => {
  const { app } = await openDesktop({ items: [plugin("notes", "Topic Notes", "topic"), plugin("disabled_wb", "Disabled WB", "nav", { enabled: false })] });
  for (const id of ["nav-plugins-group", "nav-plugins-separator", "nav-plugins-rail"]) expect(app.count(`id:${id}`)).toBe(0);
  // The pages, the line, Usage and Settings, at the places they always had: 42pt rows, the line 12pt under them.
  expect(top(app, "nav-todo") - top(app, "nav-chat")).toBe(42);
  expect(top(app, "nav-separator") - (top(app, "nav-memories") + 42)).toBe(12);
  expect(top(app, "nav-stats") - top(app, "nav-separator")).toBe(13);
  await app.keyboard.press("ctrl+\\");
  await app.waitUntil(() => app.layout("id:sidebar")?.width === 52);
  for (const id of ["nav-plugins-group", "nav-plugins-separator", "nav-plugins-rail"]) expect(app.count(`id:${id}`)).toBe(0);
  // A phone: four slots.
  await app.setViewport(390, 844);
  await app.host.send("morph.pop", { location: "/e/default/contacts" });
  await app.waitFor("id:mobile-nav-more");
  expect(app.count("id:mobile-nav-plugins")).toBe(0);
  const slots = ["mobile-nav-chat", "mobile-nav-todo", "mobile-nav-more", "mobile-nav-agent"];
  expect(slots.map((id) => app.count(`id:${id}`))).toEqual([1, 1, 1, 1]);
});

for (const [width, height] of [
  [390, 844],
  [320, 640],
]) {
  test(`a ${width}×${height} phone has a Plugins slot between Jobs and More, with the plugins' sheet; More keeps its four pages`, async () => {
    const { app } = await openConsole({ location: "/e/default/contacts", width, height, reducedMotion: true, api: api(PLUGINS) });
    await app.waitFor("id:mobile-nav-plugins");
    const slots = ["mobile-nav-chat", "mobile-nav-todo", "mobile-nav-plugins", "mobile-nav-more", "mobile-nav-agent"];
    const lefts = slots.map((id) => box(app, id).x);
    expect([...lefts].sort((a, b) => a - b)).toEqual(lefts);
    expect(new Set(lefts).size).toBe(5);
    // Side by side, none under its neighbour, each a press target, all in the window.
    for (let i = 1; i < slots.length; i++) expect(lefts[i]).toBeGreaterThanOrEqual(lefts[i - 1] + box(app, slots[i - 1]).width - 0.5);
    for (const id of slots) expect(box(app, id).width).toBeGreaterThanOrEqual(44);
    expect(lefts[0]).toBeGreaterThanOrEqual(0);
    expect(lefts[4] + box(app, slots[4]).width).toBeLessThanOrEqual(width);
    // No plugin is the page: the puzzle piece, named for the group; the page (Contacts) is More's.
    expect(app.accessibility("id:mobile-nav-plugins")).toMatchObject({ role: "button", label: "Plugins" });
    expect(app.count("id:mobile-nav-plugins-icon.muted-foreground")).toBe(1);
    expect(app.shows("id:mobile-nav-plugins-label.shown >> text:Plugins")).toBe(true);
    expect(app.accessibility("id:mobile-nav-more")?.label).toBe("Contacts · More");

    // More: the navigation's own four pages, no plugin.
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more-sheet");
    for (const page of ["contacts", "memories", "stats", "settings"]) expect(app.count(`id:mobile-more-${page}`)).toBe(1);
    expect(app.count("id:mobile-more-plugin-workbench")).toBe(0);
    expect(app.count("id:mobile-more-plugin-hybrid")).toBe(0);
    expect(app.count("id:mobile-more-sheet >> role:button")).toBe(4);

    // Plugins takes More's place (one sheet at a time): the plugins by name with 20pt marks, then Manage plugins.
    await app.press("id:mobile-nav-plugins");
    await app.waitFor("id:mobile-plugins-sheet");
    await app.waitFor("id:mobile-more-sheet", { state: "gone" });
    expect(app.count("id:mobile-nav-plugins-icon.primary")).toBe(1);
    expect(app.count("id:mobile-plugins-plugin-notes")).toBe(0);
    expect(top(app, "mobile-plugins-plugin-hybrid")).toBeLessThan(top(app, "mobile-plugins-plugin-workbench"));
    expect(top(app, "mobile-plugins-plugin-workbench")).toBeLessThan(top(app, "mobile-plugins-manage"));
    expect(size(app, "mobile-plugins-plugin-workbench-logo")).toEqual([20, 20]);
    expect(size(app, "mobile-plugins-plugin-hybrid-logo-monogram")).toEqual([20, 20]);
    expect(app.shows("id:mobile-plugins-plugin-hybrid-logo-monogram >> text:/^H$/")).toBe(true);
    expect(app.shows("id:mobile-plugins-manage >> text:Manage plugins")).toBe(true);
    expect(box(app, "mobile-plugins-manage").height).toBeGreaterThanOrEqual(44);
    // And More takes its place back.
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more-sheet");
    await app.waitFor("id:mobile-plugins-sheet", { state: "gone" });
    await app.press("id:mobile-nav-plugins");
    await app.waitFor("id:mobile-plugins-plugin-workbench");

    // A plugin's page: the Plugins slot is the current one, with the plugin's 22pt logo and its title; More is More.
    await app.press("id:mobile-plugins-plugin-workbench");
    await app.waitFor("id:plugin-canvas-page");
    expect(lastLocation(app).endsWith("/e/default/plugins/workbench")).toBe(true);
    await app.waitFor("id:mobile-plugins-sheet", { state: "gone" });
    await app.waitFor("id:mobile-nav-plugins-logo");
    expect(app.accessibility("id:mobile-nav-plugins")).toMatchObject({ role: "button", label: "Ops Workbench · Plugins", selected: true });
    expect(size(app, "mobile-nav-plugins-logo")).toEqual([22, 22]);
    expect(app.count("id:mobile-nav-plugins-icon.primary") + app.count("id:mobile-nav-plugins-icon.muted-foreground")).toBe(0);
    expect(app.shows("id:mobile-nav-plugins-label.shown >> text:Ops Workbench")).toBe(true);
    expect(app.accessibility("id:mobile-nav-more")).toMatchObject({ label: "More", selected: false });
    expect(app.count("id:mobile-nav-more-icon.muted-foreground")).toBe(1);
    expect(app.shows("id:mobile-nav-more-label.shown >> text:More")).toBe(true);

    // The sheet's last row opens Settings → Plugins.
    await app.press("id:mobile-nav-plugins");
    await app.waitFor("id:mobile-plugins-manage");
    await app.press("id:mobile-plugins-manage");
    await app.waitUntil(() => lastLocation(app).endsWith("/e/default/settings/plugins"));
    await app.waitFor("id:mobile-plugins-sheet", { state: "gone" });
  });
}

test("a plugin without a logo shows its monogram in the phone's slot", async () => {
  const { app } = await openConsole({ location: "/e/default/plugins/hybrid", width: 390, height: 844, reducedMotion: true, api: api(PLUGINS) });
  await app.waitFor("id:mobile-nav-plugins-logo");
  expect(size(app, "mobile-nav-plugins-logo-monogram")).toEqual([22, 22]);
  expect(app.shows("id:mobile-nav-plugins-logo-monogram >> text:/^H$/")).toBe(true);
  expect(app.accessibility("id:mobile-nav-plugins")).toMatchObject({ label: "hybrid board · Plugins", selected: true });
});
