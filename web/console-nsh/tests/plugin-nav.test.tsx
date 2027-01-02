// The navigation's plugins (FT386, FT389): an agent's enabled workbench plugins (`canvas.surface`
// "nav" or "both") have places of their own. In the sidebar, rows as the pages' between the pages
// and the line above Usage, under a line of their own, with 18pt logos or monograms: no header, no
// folding, and on the folded sidebar's rail each its own button. On a phone, a Plugins slot between
// Jobs and More that opens their sheet; More keeps the navigation's own four pages. Without such a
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

// What the sidebar had before FT389 and has no more: the Plugins header (its count and caret) and the rail's one button.
const GONE = ["nav-plugins-group", "nav-plugins-count", "nav-plugins-caret.open", "nav-plugins-caret.folded", "nav-plugins-rail", "nav-plugins-popover-list"];
const noneOf = (app: App, ids: string[]) => ids.map((id) => app.count(`id:${id}`)).every((count) => count === 0);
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

test("the sidebar lists the workbench plugins as flat rows between two lines, under Memories and over Usage, with 18pt logos and monograms", async () => {
  const { app } = await openDesktop();
  await app.waitFor("id:nav-plugin-workbench");
  // Enabled "nav" and "both" plugins, by name; a topic-only or disabled one is none of the navigation's.
  expect(app.count("id:nav-plugin-hybrid")).toBe(1);
  expect(app.count("id:nav-plugin-notes")).toBe(0);
  expect(app.count("id:nav-plugin-disabled_wb")).toBe(0);
  const order = ["nav-chat", "nav-todo", "nav-memories", "nav-plugins-separator", "nav-plugin-hybrid", "nav-plugin-workbench", "nav-separator", "nav-stats", "nav-settings"];
  const tops = order.map((id) => top(app, id));
  expect([...tops].sort((a, b) => a - b)).toEqual(tops);
  expect(new Set(tops).size).toBe(order.length);
  // One line above the plugins, of the same geometry as the one under them (above Usage).
  expect(app.count("id:nav-plugins-separator")).toBe(1);
  expect(app.count("id:nav-separator")).toBe(1);
  expect([box(app, "nav-plugins-separator").x, ...size(app, "nav-plugins-separator")]).toEqual([box(app, "nav-separator").x, ...size(app, "nav-separator")]);
  // No header, count or caret, and no rail button: the rows start right under their line (12pt, as
  // Usage under its own), one after the other, and the second line is 12pt under the last.
  expect(noneOf(app, GONE)).toBe(true);
  expect(app.count("id:sidebar >> text:PLUGINS")).toBe(0);
  expect(top(app, "nav-plugin-hybrid") - top(app, "nav-plugins-separator")).toBe(top(app, "nav-stats") - top(app, "nav-separator"));
  expect(top(app, "nav-plugin-workbench") - top(app, "nav-plugin-hybrid")).toBe(42);
  expect(top(app, "nav-separator") - (top(app, "nav-plugin-workbench") + 42)).toBe(12);
  // Rows as the pages': as tall and as wide, named by their titles, with an 18pt mark: the logo, or the title's initial on a plate.
  expect(size(app, "nav-plugin-workbench")).toEqual(size(app, "nav-memories"));
  expect(box(app, "nav-plugin-workbench").height).toBe(42);
  expect(app.accessibility("id:nav-plugin-workbench")).toMatchObject({ role: "button", label: "Ops Workbench" });
  expect(size(app, "nav-plugin-workbench-logo")).toEqual([18, 18]);
  expect(size(app, "nav-plugin-hybrid-logo")).toEqual([18, 18]);
  expect(size(app, "nav-plugin-hybrid-logo-monogram")).toEqual([18, 18]);
  expect(app.shows("id:nav-plugin-hybrid-logo-monogram >> text:/^H$/")).toBe(true);
  expect(app.shows("id:nav-plugin-workbench >> text:Ops Workbench")).toBe(true);
  // The titles start where the pages' do.
  const titleLeft = (row: string, text: string) => app.layout(`id:${row} >> text:${text}`)!.x;
  expect(titleLeft("nav-plugin-workbench", "Ops Workbench")).toBe(titleLeft("nav-memories", "Memories"));
});

test("a plugin's row opens its page and carries the band, which goes on to the next page's row", async () => {
  const { app } = await openDesktop();
  await app.waitFor("id:nav-plugin-workbench");
  // The page is a topic: the band is on Topics.
  await app.waitUntil(() => bandOn(app, "nav-chat"));
  await app.press("id:nav-plugin-workbench");
  await app.waitFor("id:plugin-canvas-page");
  expect(lastLocation(app).endsWith("/e/default/plugins/workbench")).toBe(true);
  await app.waitUntil(() => bandOn(app, "nav-plugin-workbench"));
  expect(app.accessibility("id:nav-plugin-workbench")).toMatchObject({ selected: true });
  expect(app.accessibility("id:nav-plugin-hybrid")).toMatchObject({ selected: false });
  // Another plugin, then a page of the Console's own.
  await app.press("id:nav-plugin-hybrid");
  await app.waitUntil(() => lastLocation(app).endsWith("/e/default/plugins/hybrid"));
  await app.waitUntil(() => bandOn(app, "nav-plugin-hybrid"));
  await app.press("id:nav-memories");
  await app.waitUntil(() => bandOn(app, "nav-memories"));
  // The rows stayed, and nothing folded them away.
  expect(app.count("id:nav-plugin-workbench")).toBe(1);
  expect(app.count("id:nav-plugin-hybrid")).toBe(1);
  expect(noneOf(app, GONE)).toBe(true);
});

test("a fold of the old Plugins group saved on the device hides no row", async () => {
  // Before FT389 the group could be folded, and the choice was kept under this key.
  const { app } = await openDesktop({ kv: { "mistermorph.sidebarPluginsCollapsed": "1" } });
  await app.waitFor("id:nav-plugin-workbench");
  expect(app.count("id:nav-plugin-hybrid")).toBe(1);
  expect(noneOf(app, GONE)).toBe(true);
});

test("the folded sidebar keeps each plugin's own button on its rail, its mark with the title as a tooltip", async () => {
  const { app } = await openDesktop({ kv: { "mistermorph.sidebarCollapsed": "1" } });
  await app.waitFor("id:nav-plugin-workbench");
  await app.waitUntil(() => app.layout("id:sidebar")?.width === 52);
  // The same rows between the same two lines: no single Plugins button, no bubble.
  expect(noneOf(app, GONE)).toBe(true);
  const order = ["nav-memories", "nav-plugins-separator", "nav-plugin-hybrid", "nav-plugin-workbench", "nav-separator", "nav-stats", "nav-settings"];
  const tops = order.map((id) => top(app, id));
  expect([...tops].sort((a, b) => a - b)).toEqual(tops);
  expect(new Set(tops).size).toBe(order.length);
  expect(app.count("id:nav-plugins-separator")).toBe(1);
  expect([box(app, "nav-plugins-separator").x, ...size(app, "nav-plugins-separator")]).toEqual([box(app, "nav-separator").x, ...size(app, "nav-separator")]);
  // Each a button of the rail, as the pages': 52 by 42, its 18pt mark in the middle, no title beside it.
  for (const name of ["hybrid", "workbench"]) {
    expect(size(app, `nav-plugin-${name}`)).toEqual([52, 42]);
    expect(size(app, `nav-plugin-${name}`)).toEqual(size(app, "nav-memories"));
    expect(size(app, `nav-plugin-${name}-logo`)).toEqual([18, 18]);
    const row = box(app, `nav-plugin-${name}`);
    const logo = box(app, `nav-plugin-${name}-logo`);
    expect(logo.x + logo.width / 2).toBe(row.x + row.width / 2);
    expect(logo.y + logo.height / 2).toBe(row.y + row.height / 2);
  }
  expect(app.shows("id:nav-plugin-hybrid-logo-monogram >> text:/^H$/")).toBe(true);
  expect(app.count("id:nav-plugin-workbench >> text:Ops Workbench")).toBe(0);
  expect(app.accessibility("id:nav-plugin-workbench")).toMatchObject({ role: "button", label: "Ops Workbench" });
  expect(app.accessibility("id:nav-plugin-hybrid")).toMatchObject({ role: "button", label: "hybrid board" });
  // The title is the button's tooltip.
  expect(app.count("text:Ops Workbench")).toBe(0);
  await app.hover("id:nav-plugin-workbench");
  await app.waitFor("text:Ops Workbench");

  // A press opens the plugin's page at once, and the band is on its button.
  await app.press("id:nav-plugin-hybrid");
  await app.waitFor("id:plugin-canvas-page");
  expect(lastLocation(app).endsWith("/e/default/plugins/hybrid")).toBe(true);
  await app.waitUntil(() => bandOn(app, "nav-plugin-hybrid"));
  expect(app.accessibility("id:nav-plugin-hybrid")).toMatchObject({ selected: true });
  await app.press("id:nav-plugin-workbench");
  await app.waitUntil(() => lastLocation(app).endsWith("/e/default/plugins/workbench"));
  await app.waitUntil(() => bandOn(app, "nav-plugin-workbench"));
  // Unfolded with a plugin's page open: the band stays on its row.
  await app.keyboard.press("ctrl+\\");
  await app.waitUntil(() => app.layout("id:sidebar")?.width !== 52);
  await app.waitUntil(() => app.shows("id:nav-plugin-workbench >> text:Ops Workbench"));
  await app.waitUntil(() => bandOn(app, "nav-plugin-workbench"));
});

test("many plugins are as many rows, folded too", async () => {
  const many = Array.from({ length: 9 }, (_, index) => plugin(`p${index}`, `Plugin ${index}`, "nav"));
  const { app } = await openDesktop({ kv: { "mistermorph.sidebarCollapsed": "1" }, items: many });
  await app.waitFor("id:nav-plugin-p8");
  const ids = many.map((item) => `nav-plugin-${item.name}`);
  expect(ids.map((id) => app.count(`id:${id}`))).toEqual(ids.map(() => 1));
  const tops = ids.map((id) => top(app, id));
  expect(tops.map((y) => y - tops[0])).toEqual(ids.map((_, index) => index * 42));
  expect(noneOf(app, GONE)).toBe(true);
  expect(top(app, "nav-separator")).toBeGreaterThan(top(app, "nav-plugin-p8"));
});

test("without a workbench plugin the sidebar and the phone's bar are the navigation's own", async () => {
  const { app } = await openDesktop({ items: [plugin("notes", "Topic Notes", "topic"), plugin("disabled_wb", "Disabled WB", "nav", { enabled: false })] });
  expect(noneOf(app, ["nav-plugins-separator", ...GONE])).toBe(true);
  // The pages, the line, Usage and Settings, at the places they always had: 42pt rows, the line 12pt under them.
  expect(top(app, "nav-todo") - top(app, "nav-chat")).toBe(42);
  expect(top(app, "nav-separator") - (top(app, "nav-memories") + 42)).toBe(12);
  expect(top(app, "nav-stats") - top(app, "nav-separator")).toBe(13);
  await app.keyboard.press("ctrl+\\");
  await app.waitUntil(() => app.layout("id:sidebar")?.width === 52);
  expect(noneOf(app, ["nav-plugins-separator", ...GONE])).toBe(true);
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
    // Side by side, none under its neighbour, each a 50pt-tall icon-only press target, all in the window.
    const expectedSlotWidth = width === 390 ? 60 : 55;
    for (let i = 1; i < slots.length; i++) expect(lefts[i]).toBeGreaterThanOrEqual(lefts[i - 1] + box(app, slots[i - 1]).width - 0.5);
    for (const id of slots) {
      expect(box(app, id).width).toBe(expectedSlotWidth);
      expect(box(app, id).height).toBe(50);
    }
    expect(lefts[0]).toBeGreaterThanOrEqual(0);
    expect(lefts[4] + box(app, slots[4]).width).toBeLessThanOrEqual(width);
    // No plugin is the page: the puzzle piece, named for the group, with no visible caption text in the capsule.
    expect(app.accessibility("id:mobile-nav-plugins")).toMatchObject({ role: "button", label: "Plugins" });
    expect(app.count("id:mobile-nav-plugins-icon.muted-foreground")).toBe(1);
    expect(app.count("id:mobile-bottom-nav >> text:Plugins")).toBe(0);
    expect(app.count("id:mobile-bottom-nav >> text:Contacts")).toBe(0);
    expect(app.accessibility("id:mobile-nav-more")?.label).toBe("Contacts · More");

    // More: the navigation's own four pages with full text labels, no plugin.
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more-sheet");
    for (const [page, label] of [
      ["contacts", "Contacts"],
      ["memories", "Memories"],
      ["stats", "Usage"],
      ["settings", "Settings"],
    ] as const) {
      expect(app.count(`id:mobile-more-${page}`)).toBe(1);
      expect(app.shows(`id:mobile-more-${page} >> text:${label}`)).toBe(true);
    }
    expect(app.count("id:mobile-more-plugin-workbench")).toBe(0);
    expect(app.count("id:mobile-more-plugin-hybrid")).toBe(0);
    expect(app.count("id:mobile-more-sheet >> role:button")).toBe(4);

    // Plugins takes More's place (one sheet at a time): the plugins by name with 20pt marks and full labels, then Manage plugins.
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
    expect(app.shows("id:mobile-plugins-plugin-hybrid >> text:hybrid board")).toBe(true);
    expect(app.shows("id:mobile-plugins-plugin-workbench >> text:Ops Workbench")).toBe(true);
    expect(app.shows("id:mobile-plugins-manage >> text:Manage plugins")).toBe(true);
    expect(box(app, "mobile-plugins-manage").height).toBeGreaterThanOrEqual(44);
    // And More takes its place back.
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more-sheet");
    await app.waitFor("id:mobile-plugins-sheet", { state: "gone" });
    await app.press("id:mobile-nav-plugins");
    await app.waitFor("id:mobile-plugins-plugin-workbench");

    // A plugin's page: the Plugins slot is the current one, with the plugin's 22pt logo and accessible "<title> · Plugins" label (no caption text in the strip); More is More.
    await app.press("id:mobile-plugins-plugin-workbench");
    await app.waitFor("id:plugin-canvas-page");
    expect(lastLocation(app).endsWith("/e/default/plugins/workbench")).toBe(true);
    await app.waitFor("id:mobile-plugins-sheet", { state: "gone" });
    await app.waitFor("id:mobile-nav-plugins-logo");
    expect(app.accessibility("id:mobile-nav-plugins")).toMatchObject({ role: "button", label: "Ops Workbench · Plugins", selected: true });
    expect(size(app, "mobile-nav-plugins-logo")).toEqual([22, 22]);
    expect(app.count("id:mobile-nav-plugins-icon.primary") + app.count("id:mobile-nav-plugins-icon.muted-foreground")).toBe(0);
    expect(app.count("id:mobile-bottom-nav >> text:Ops Workbench")).toBe(0);
    expect(app.accessibility("id:mobile-nav-more")).toMatchObject({ label: "More", selected: false });
    expect(app.count("id:mobile-nav-more-icon.muted-foreground")).toBe(1);
    expect(app.count("id:mobile-bottom-nav >> text:More")).toBe(0);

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
