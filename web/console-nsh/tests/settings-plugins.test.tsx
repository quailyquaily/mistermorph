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

const PREVIEW = {
  preview_id: "pp_1",
  name: "adeck",
  version: "0.4.1",
  description: "Pages the agent can show.",
  source: { url: "https://github.com/acme/adeck.git", commit: "0123456789abcdef0123456789abcdef01234567", subdir: "plugins/adeck" },
  skills: [{ name: "adeck:deck", description: "Builds a deck." }],
  hooks: [{ event: "Stop", command: "bash hooks/stop.sh" }],
  expires_at: "2099-01-01T00:00:00Z",
};

test("Plugins: an empty list says so; a source is previewed first, and Install installs what was shown", async () => {
  let attempt = 0;
  const { app, calls } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": list(),
      "POST /settings/plugins/preview": () => {
        attempt += 1;
        return attempt === 1 ? { status: 400, body: { ok: false, error: "git clone: repository not found" } } : { status: 200, body: { ok: true, preview: PREVIEW } };
      },
      "POST /settings/plugins/install": list(ADECK),
    },
  });
  const installs = () => calls.filter((call) => call.path === "/settings/plugins/install");
  await app.waitFor("No plugins");
  await app.press("id:plugins-add");
  await app.waitFor("id:plugins-pane");
  await app.press("id:plugins-preview");
  await app.waitFor("Enter a source.");
  await app.type("id:plugins-source", "https://github.com/acme/adeck/tree/main/plugins/adeck");
  await app.press("id:plugins-preview");
  await app.waitFor("git clone: repository not found");
  await app.press("id:plugins-preview");
  // The plugin is shown, with the command its hook runs, and nothing is installed yet.
  await app.waitFor("bash hooks/stop.sh");
  expect(calls.filter((call) => call.path === "/settings/plugins/preview").at(-1)?.json).toEqual({ source: "https://github.com/acme/adeck/tree/main/plugins/adeck" });
  for (const want of ["adeck", "0.4.1", "plugins/adeck", "@0123456789ab"]) expect(app.texts()).toContain(want);
  expect(installs().length).toBe(0);
  // Back keeps the source; the preview is asked for again.
  await app.press("id:plugins-preview-back");
  await app.waitFor("id:plugins-source");
  await app.press("id:plugins-preview");
  await app.waitFor("bash hooks/stop.sh");
  await app.press("id:plugins-install");
  await app.waitFor("Builds a deck.");
  expect(installs().at(-1)?.json).toEqual({ preview_id: "pp_1", name: "adeck", source: PREVIEW.source.url, commit: PREVIEW.source.commit });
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

test("Plugins: browsing a local folder, upgrading an installed plugin, and previewing Update from the menu", async () => {
  const UPGRADED = { ...ADECK, version: "0.5.0" };
  const UPGRADE_PREVIEW = {
    ...PREVIEW,
    preview_id: "pp_2",
    version: "0.5.0",
    source: { url: "https://github.com/acme/adeck.git", commit: "fedcba9876543210fedcba9876543210fedcba98", subdir: "plugins/adeck" },
    installed: true,
    installed_source: "https://github.com/acme/adeck.git",
    installed_version: "0.4.1",
  };
  const LOCAL_PREVIEW = {
    preview_id: "pp_local",
    name: "adeck",
    version: "0.6.0-local",
    description: "Local dev checkout.",
    source: { url: "/home/u/morph-plugins/adeck", commit: "", linked: true },
    skills: [{ name: "adeck:deck" }],
    hooks: [],
    installed: true,
    installed_source: "https://github.com/acme/adeck.git",
    installed_version: "0.5.0",
    expires_at: "2099-01-01T00:00:00Z",
  };
  let current: Record<string, unknown> = ADECK;
  const { app, calls } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": () => list(current),
      "GET /proxy": () => ({
        status: 200,
        body: { items: [{ name: "adeck", path: "/home/u/morph-plugins/adeck", is_dir: true, has_children: false }] },
      }),
      "POST /settings/plugins/preview": (req) => {
        if (req.json?.name === "adeck") return { status: 200, body: { ok: true, preview: UPGRADE_PREVIEW } };
        if (req.json?.source === "/home/u/morph-plugins/adeck") return { status: 200, body: { ok: true, preview: LOCAL_PREVIEW } };
        return { status: 400, body: { ok: false, error: "unexpected preview" } };
      },
      "POST /settings/plugins/install": (req) => {
        current = req.json?.preview_id === "pp_local"
          ? { ...ADECK, source: "/home/u/morph-plugins/adeck", linked: true, version: "0.6.0-local" }
          : UPGRADED;
        return list(current);
      },
    },
  });

  // 1) Previewing Update from the installed plugin's menu shows the new commit and replaces with keep_enabled.
  await app.waitFor("label:adeck");
  await app.press("label:adeck");
  await app.waitFor("id:plugins-menu");
  await app.press("id:plugins-menu");
  await app.waitFor("role:menuitem[Update]");
  await app.press("role:menuitem[Update]");
  await app.waitFor("text:Replaces the installed plugin adeck 0.4.1 (https://github.com/acme/adeck.git) (keeps its data).");
  expect(calls.filter((c) => c.path === "/settings/plugins/preview").at(-1)?.json).toEqual({ name: "adeck" });
  await app.press("id:plugins-install");
  await app.waitFor("text:0.5.0");
  expect(calls.filter((c) => c.path === "/settings/plugins/install").at(-1)?.json).toEqual({
    preview_id: "pp_2",
    name: "adeck",
    source: UPGRADE_PREVIEW.source.url,
    commit: UPGRADE_PREVIEW.source.commit,
    replace: true,
    keep_enabled: true,
  });

  // 2) Picking a local folder via the folder picker button and replacing an already-installed plugin from `+`.
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("id:plugins-add");
  await app.waitFor("id:plugins-source-browse");
  await app.press("id:plugins-source-browse");
  await app.waitFor("id:workspace-row-/home/u/morph-plugins/adeck");
  await app.press("id:workspace-row-/home/u/morph-plugins/adeck");
  await app.press("id:workspace-confirm");
  await app.waitFor("id:plugins-preview");
  await app.press("id:plugins-preview");
  await app.waitFor("text:Replaces the installed plugin adeck 0.5.0 (https://github.com/acme/adeck.git) (keeps its data).");
  await app.press("id:plugins-install");
  await app.waitFor("text:0.6.0-local");
  expect(calls.filter((c) => c.path === "/settings/plugins/install").at(-1)?.json).toEqual({
    preview_id: "pp_local",
    name: "adeck",
    source: "/home/u/morph-plugins/adeck",
    commit: "",
    replace: true,
  });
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
