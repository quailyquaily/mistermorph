// The Plugins section's panel (components/settings/PluginsPanel.tsx) against the agent's
// /settings/plugins routes.
import { expect, test } from "nsh/test";
import { openFixture } from "./fixtures/integrations-harness";

const ADECK = {
  name: "adeck",
  source: "https://github.com/acme/adeck.git",
  enabled: true,
  version: "0.4.1",
  description: "Pages the agent can show.",
  skills: [{ name: "adeck:deck", description: "Builds a deck." }],
  hooks: ["SessionStart", "Stop"],
  skipped: ["monitors"],
};
const LOCAL = { name: "notes", source: "~/plugins/notes", linked: true, enabled: false, skills: [], hooks: [] };
const list = (...items: unknown[]) => ({ status: 200, body: { ok: true, active: true, items } });

test("Plugins: an empty list says so; installing needs a source, shows the agent's error, then opens the plugin", async () => {
  let attempt = 0;
  const { app, calls } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": list(),
      "POST /settings/plugins/install": () => {
        attempt += 1;
        return attempt === 1 ? { status: 400, body: { ok: false, error: "git clone: repository not found" } } : list(ADECK);
      },
    },
  });
  await app.waitFor("No plugins");
  await app.press("id:plugins-add");
  await app.waitFor("id:plugins-pane");
  await app.press("id:plugins-install");
  await app.waitFor("Enter a source.");
  await app.type("id:plugins-source", "acme/adeck");
  await app.press("id:plugins-install");
  await app.waitFor("git clone: repository not found");
  await app.press("id:plugins-install");
  await app.waitFor("Pages the agent can show.");
  expect(calls.filter((call) => call.path === "/settings/plugins/install").at(-1)?.json).toEqual({ source: "acme/adeck", plugin: "" });
  const texts = app.texts();
  for (const want of ["0.4.1", "adeck:deck", "Builds a deck.", "SessionStart\nStop", "monitors"]) {
    expect(texts).toContain(want);
  }
  // Update is in the head's menu; Remove starts the pane's action row.
  expect(app.shows("id:plugins-remove")).toBe(true);
  await app.press("id:plugins-menu");
  await app.waitFor("role:menuitem[Update]");
  expect(app.shows("role:menuitem[Remove]")).toBe(false);
});

test("Plugins: the switch sends at once; a linked folder has no Update; Remove closes the pane", async () => {
  const { app, calls } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": list(ADECK, LOCAL),
      "POST /settings/plugins/enable": list(ADECK, { ...LOCAL, enabled: true }),
      "POST /settings/plugins/remove": list(ADECK),
    },
  });
  await app.waitFor("~/plugins/notes");
  await app.press("id:plugins-enable-1");
  await app.waitUntil(() => calls.some((call) => call.path === "/settings/plugins/enable"));
  expect(calls.find((call) => call.path === "/settings/plugins/enable")?.json).toEqual({ name: "notes", enabled: true });
  await app.press("label:notes");
  // A linked folder has nothing in a menu, so it has none.
  expect(app.shows("id:plugins-menu")).toBe(false);
  // Removing asks first; Cancel leaves the plugin.
  await app.press("id:plugins-remove");
  await app.waitFor("text:Remove notes?");
  await app.waitFor("text:The agent stops using this folder. The folder itself is left alone.");
  await app.press("id:dialog-action-cancel");
  await app.waitFor("id:plugins-remove-dialog", { state: "gone" });
  expect(calls.some((call) => call.path === "/settings/plugins/remove")).toBe(false);
  await app.press("id:plugins-remove");
  await app.press("id:dialog-action-remove");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  expect(calls.find((call) => call.path === "/settings/plugins/remove")?.json).toEqual({ name: "notes" });
  expect(app.texts()).not.toContain("~/plugins/notes");
});

test("Plugins: a runtime with plugins off, or without the routes, says so", async () => {
  const off = await openFixture({ view: "plugins", api: { "GET /settings/plugins": { status: 200, body: { ok: true, active: false, items: [ADECK] } } } });
  await off.app.waitFor("id:plugins-inactive");
  const old = await openFixture({ view: "plugins" });
  await old.app.waitFor("id:plugins-error");
});

test("Plugins: a built-in plugin says so in place of a source, and has a switch but no Update or Remove", async () => {
  const BUILTIN = {
    name: "achievements",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "1.0.0",
    skills: [{ name: "achievements:show" }],
    hooks: ["UserPromptSubmit"],
  };
  const { app, calls } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": list(BUILTIN),
      "POST /settings/plugins/enable": list({ ...BUILTIN, enabled: false }),
    },
  });
  await app.waitFor("Built in");
  expect(app.texts()).not.toContain("builtin");
  await app.press("id:plugins-enable-0");
  await app.waitUntil(() => calls.some((call) => call.path === "/settings/plugins/enable"));
  expect(calls.find((call) => call.path === "/settings/plugins/enable")?.json).toEqual({ name: "achievements", enabled: false });
  await app.press("label:achievements");
  await app.waitFor("id:plugins-skills");
  expect(app.shows("id:plugins-menu")).toBe(false);
  // It comes inside the program: nothing removes it.
  expect(app.shows("id:plugins-remove")).toBe(false);
});

test("Plugins: a plugin's page opens in a dialog or in the chat, while the plugin is on", async () => {
  const PAGE = { ...ADECK, canvas: { entry: "canvas/index.html", title: "Deck" } };
  const BROKEN = { ...LOCAL, enabled: true, canvas_problem: "canvas entry must be an HTML file" };
  const { app, calls } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": list(PAGE, BROKEN),
      "POST /settings/plugins/enable": list({ ...PAGE, enabled: false }, BROKEN),
      "GET /settings/plugins/canvas": {
        status: 200,
        body: { id: "adeck", name: "Deck", entry: "canvas/index.html", source: "plugin", html: "<!doctype html><p>Deck</p>", actions: [], state: null, state_revision: "" },
      },
      "GET /settings/plugins/canvas/state": { status: 200, body: { state: null, state_revision: "" } },
    },
  });
  await app.press("label:adeck");
  await app.waitFor("id:plugins-canvas-open");
  await app.waitFor("id:plugins-canvas-open");
  await app.waitFor("id:plugins-canvas-open-chat");
  // Open shows the page here, in a dialog named as the page is.
  expect(calls.some((call) => call.path === "/settings/plugins/canvas")).toBe(false);
  await app.press("id:plugins-canvas-open");
  await app.waitFor("id:plugins-canvas-dialog >> id:plugin-canvas-web");
  expect(app.shows("id:plugins-canvas-dialog >> text:Deck")).toBe(true);
  expect(calls.some((call) => call.path === "/settings/plugins/canvas" && call.query.get("name") === "adeck")).toBe(true);
  await app.press("id:plugins-canvas-dialog-close");
  await app.waitFor("id:plugin-canvas-web", { state: "gone" });
  // A claim that does not read says why, and has nothing to open. (The pane is a drawer over the
  // list: it is shut before another row is pressed.)
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("label:notes");
  await app.waitFor("canvas entry must be an HTML file");
  expect(app.shows("id:plugins-canvas-open")).toBe(false);
  // Switched off, the plugin's page is not served.
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("id:plugins-enable-0");
  await app.waitUntil(() => calls.some((call) => call.path === "/settings/plugins/enable"));
  await app.press("label:adeck");
  await app.waitFor("id:plugins-skills");
  expect(app.shows("id:plugins-canvas-open")).toBe(false);
});

test("a pane's left edge is dragged to set its width, within what the window allows; the next pane has it", async () => {
  const { app } = await openFixture({ view: "plugins", api: { "GET /settings/plugins": list(ADECK, LOCAL) } });
  await app.waitFor("label:adeck");
  await app.press("label:adeck");
  await app.waitFor("id:plugins-pane");
  const width = () => app.layout("id:plugins-pane")!.width;
  const right = () => app.layout("id:plugins-pane")!.x + width();
  const before = width();
  expect(Math.abs(before - 447)).toBeLessThan(1.5);
  // The pane is at the right: a drag to the left widens it, and its right edge stays at the window's.
  await app.drag("id:side-pane-edge", { x: -120, y: 0 });
  await app.waitUntil(() => Math.abs(width() - (before + 120)) < 1.5);
  expect(Math.abs(right() - 1280)).toBeLessThan(1);
  // Never narrower than its least, nor so wide that no page is left to press.
  await app.drag("id:side-pane-edge", { x: 4000, y: 0 });
  await app.waitUntil(() => Math.abs(width() - 359) < 1.5);
  await app.drag("id:side-pane-edge", { x: -4000, y: 0 });
  await app.waitUntil(() => Math.abs(width() - (1280 - 160 - 1)) < 1.5);
  await app.drag("id:side-pane-edge", { x: 520, y: 0 });
  await app.waitUntil(() => Math.abs(width() - 599) < 1.5);
  // Another plugin's pane opens as wide.
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("label:notes");
  await app.waitFor("id:plugins-pane");
  expect(Math.abs(width() - 599)).toBeLessThan(1.5);
});
