// The Plugins section's panel (components/settings/PluginsPanel.tsx) against the agent's
// /settings/plugins routes.
import { expect, test } from "nsh/test";
import { openFixture } from "./fixtures/integrations-harness";

/** What the open plugin pane's ⋯ menu offers, read and closed again (none: no menu). */
async function paneMenu(app: any): Promise<string[]> {
  if (!app.shows("id:plugins-pane-menu")) return [];
  await app.press("id:plugins-pane-menu");
  await app.waitFor("role:menuitem");
  const labels = ["Update", "Remove"].filter((label) => app.shows(`role:menuitem[${label}]`));
  await app.press("id:plugins-pane-menu");
  await app.waitFor("role:menuitem", { state: "gone" });
  return labels;
}

async function pressPaneMenu(app: any, label: string) {
  await app.press("id:plugins-pane-menu");
  await app.press(`role:menuitem[${label}]`);
}

const ADECK = {
  name: "adeck",
  source: "https://github.com/acme/adeck.git",
  enabled: true,
  version: "0.4.1",
  description: "Pages the agent can show.",
  capabilities: ["voice"],
  skills: [{ name: "adeck:deck", description: "Builds a deck." }],
  hooks: ["SessionStart", "Stop"],
  skipped: ["monitors"],
  roles: ["auditor", "builder"],
  role_set: "plugin:adeck",
  jobs: ["Deck digest"],
};
const LOCAL = { name: "notes", source: "~/plugins/notes", linked: true, enabled: false, skills: [], hooks: [] };
const list = (...items: unknown[]) => ({ status: 200, body: { ok: true, active: true, items } });

const PREVIEW = {
  preview_id: "pp_1",
  name: "adeck",
  version: "0.4.1",
  description: "Pages the agent can show.",
  source: { url: "https://github.com/acme/adeck.git", commit: "0123456789abcdef0123456789abcdef01234567", subdir: "plugins/adeck" },
  capabilities: ["voice"],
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
  for (const want of ["adeck", "0.4.1", "plugins/adeck", "@0123456789ab", "voice"]) expect(app.texts()).toContain(want);
  expect(installs().length).toBe(0);
  // Back keeps the source; the preview is asked for again.
  await app.press("id:plugins-preview-back");
  await app.waitFor("id:plugins-source");
  await app.press("id:plugins-preview");
  await app.waitFor("bash hooks/stop.sh");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("Builds a deck.");
  expect(installs().at(-1)?.json).toEqual({ preview_id: "pp_1", name: "adeck", source: PREVIEW.source.url, commit: PREVIEW.source.commit });
  const texts = app.texts();
  for (const want of ["0.4.1", "voice", "adeck:deck", "Builds a deck.", "SessionStart, Stop", "monitors", "auditor, builder", "Deck digest"]) {
    expect(texts).toContain(want);
  }
  expect(app.shows("id:plugins-capabilities")).toBe(true);
  // Update and Remove are in the pane's menu.
  expect(await paneMenu(app)).toEqual(["Update", "Remove"]);
});

test("Plugins: browsing a local folder, upgrading an installed plugin, and previewing Update from the action row", async () => {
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
  await app.waitFor("id:plugins-pane-menu");
  await pressPaneMenu(app, "Update");
  await app.waitFor("text:Replaces the installed plugin adeck 0.4.1 (https://github.com/acme/adeck.git) (keeps its data).");
  expect(calls.filter((c) => c.path === "/settings/plugins/preview").at(-1)?.json).toEqual({ name: "adeck" });
  await app.press("id:settings-save-bar-save");
  await app.waitFor("text:0.5.0");
  expect(calls.filter((c) => c.path === "/settings/plugins/install").at(-1)?.json).toEqual({
    preview_id: "pp_2",
    name: "adeck",
    source: UPGRADE_PREVIEW.source.url,
    commit: UPGRADE_PREVIEW.source.commit,
    replace: true,
    keep_enabled: true,
  });

  // 2) Picking a local folder via "Load from folder" previews directly without a second Preview click, and replaces an already-installed plugin from `+`.
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("id:plugins-add");
  await app.waitFor("id:plugins-load-folder");
  // The URL field is clean: no embedded folder icon button.
  expect(app.shows("id:plugins-source-browse")).toBe(false);
  expect(app.shows("id:plugins-upload-zip")).toBe(true);
  await app.press("id:plugins-load-folder");
  await app.waitFor("id:workspace-row-/home/u/morph-plugins/adeck");
  await app.press("id:workspace-row-/home/u/morph-plugins/adeck");
  await app.press("id:workspace-confirm");
  // Transitions straight to ChatPluginInstallPreview once the folder picker closes.
  await app.waitFor("id:workspace-dir-picker-scrim", { state: "gone" });
  await app.waitFor("text:Replaces the installed plugin adeck 0.5.0 (https://github.com/acme/adeck.git) (keeps its data).");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("text:0.6.0-local");
  expect(calls.filter((c) => c.path === "/settings/plugins/install").at(-1)?.json).toEqual({
    preview_id: "pp_local",
    name: "adeck",
    source: "/home/u/morph-plugins/adeck",
    commit: "",
    replace: true,
  });
});

test("Plugins: Upload ZIP file uploads directly to preview-archive (local and remote proxy), releases file handle, and archive plugins hide Update", async () => {
  const ZIP_PREVIEW = {
    preview_id: "pp_zip",
    name: "zip-pack",
    version: "1.0.0",
    description: "Uploaded ZIP plugin.",
    source: { url: "zip-pack.zip", commit: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" },
    skills: [{ name: "zip-pack:hello", description: "Says hello." }],
    hooks: [{ event: "Stop", command: "bash hooks/stop.sh" }],
    expires_at: "2099-01-01T00:00:00Z",
  };
  const ARCHIVE_PLUGIN = {
    name: "zip-pack",
    source: "zip-pack.zip",
    kind: "archive",
    enabled: true,
    version: "1.0.0",
    description: "Uploaded ZIP plugin.",
    skills: [{ name: "zip-pack:hello", description: "Says hello." }],
    hooks: ["Stop"],
  };
  const ZIP_URL_PLUGIN = {
    name: "remote-zip",
    source: "https://example.test/remote-zip.zip",
    kind: "zip",
    enabled: true,
    version: "1.0.0",
    skills: [],
    hooks: [],
  };
  const MANIFEST_PLUGIN = {
    name: "web-manifest",
    source: "https://example.test/web-manifest",
    kind: "manifest",
    enabled: true,
    version: "1.0.0",
    skills: [],
    hooks: [],
  };
  const PICKED_ZIP = { id: "f-zip-1", name: "zip-pack.zip", size: 1024, type: "application/zip", preview: "" };

  let uploadAttempt = 0;
  const { app, calls } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": list(ZIP_URL_PLUGIN, MANIFEST_PLUGIN),
      "POST /settings/plugins/install": list(ARCHIVE_PLUGIN, ZIP_URL_PLUGIN, MANIFEST_PLUGIN),
    },
    host: {
      "morph.file.pick": [PICKED_ZIP],
      "morph.file.upload": () => {
        uploadAttempt += 1;
        if (uploadAttempt === 1) {
          return { ok: false, status: 400, statusText: "Bad Request", body: JSON.stringify({ ok: false, error: "invalid zip archive" }) };
        }
        return { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ ok: true, preview: ZIP_PREVIEW }) };
      },
      "morph.file.release": null,
    },
  });

  await app.waitFor("label:remote-zip");
  // Remote .zip and manifest URL plugins keep Update visible.
  await app.press("label:remote-zip");
  await app.waitFor("id:plugins-pane-menu");
  expect(await paneMenu(app)).toContain("Update");
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("label:web-manifest");
  await app.waitFor("id:plugins-pane-menu");
  expect(await paneMenu(app)).toContain("Update");
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });

  // Open `+`, try Upload ZIP file: first attempt surfaces error and still releases the picked file.
  await app.press("id:plugins-add");
  await app.waitFor("id:plugins-upload-zip");
  await app.press("id:plugins-upload-zip");
  await app.waitFor("text:invalid zip archive");
  const pickCall = app.host.calls().find((c) => c.name === "morph.file.pick");
  expect(pickCall?.data).toEqual({ accept: ".zip,application/zip", multiple: false });
  const uploadCall = app.host.calls().find((c) => c.name === "morph.file.upload");
  expect(uploadCall?.data).toEqual({
    id: "f-zip-1",
    url: "http://console.test/api/settings/plugins/preview-archive",
    method: "POST",
    headers: { Authorization: "Bearer token-1" },
    field: "file",
  });
  expect(app.host.calls().filter((c) => c.name === "morph.file.release").length).toBe(1);

  // Second attempt succeeds and transitions directly to the install preview card.
  await app.press("id:plugins-upload-zip");
  await app.waitFor("text:bash hooks/stop.sh");
  expect(app.host.calls().filter((c) => c.name === "morph.file.release").length).toBe(2);

  await app.press("id:settings-save-bar-save");
  await app.waitFor("text:Uploaded ZIP plugin.");
  expect(calls.filter((c) => c.path === "/settings/plugins/install").at(-1)?.json).toEqual({
    preview_id: "pp_zip",
    name: "zip-pack",
    source: "zip-pack.zip",
    commit: ZIP_PREVIEW.source.commit,
  });
  // Uploaded archive plugin has Remove, but hides Update.
  expect(await paneMenu(app)).toEqual(["Remove"]);

  // Remote endpoint uploads go through /api/proxy?endpoint=<ref>&uri=/settings/plugins/preview-archive.
  const remote = await openFixture({
    view: "plugins",
    params: { endpointRef: "ep_remote" },
    api: {
      "GET /proxy": list(),
    },
    host: {
      "morph.file.pick": [PICKED_ZIP],
      "morph.file.upload": { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ ok: true, preview: ZIP_PREVIEW }) },
      "morph.file.release": null,
    },
  });
  await remote.app.waitFor("No plugins");
  await remote.app.press("id:plugins-add");
  await remote.app.waitFor("id:plugins-upload-zip");
  await remote.app.press("id:plugins-upload-zip");
  await remote.app.waitFor("text:bash hooks/stop.sh");
  const remoteUpload = remote.app.host.calls().find((c) => c.name === "morph.file.upload");
  expect(remoteUpload?.data).toEqual({
    id: "f-zip-1",
    url: "http://console.test/api/proxy?endpoint=ep_remote&uri=%2Fsettings%2Fplugins%2Fpreview-archive",
    method: "POST",
    headers: { Authorization: "Bearer token-1" },
    field: "file",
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
  // A linked folder has Remove in the pane's menu, but no Update.
  await app.waitFor("id:plugins-pane-menu");
  expect(await paneMenu(app)).toEqual(["Remove"]);
  // Removing asks first; Cancel leaves the plugin.
  await pressPaneMenu(app, "Remove");
  await app.waitFor("text:Remove notes?");
  await app.waitFor("text:The agent stops using this folder. The folder itself is left alone.");
  await app.press("id:dialog-action-cancel");
  await app.waitFor("id:plugins-remove-dialog", { state: "gone" });
  expect(calls.some((call) => call.path === "/settings/plugins/remove")).toBe(false);
  await pressPaneMenu(app, "Remove");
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
  // It comes inside the program: neither Update nor Remove.
  expect(app.shows("id:plugins-pane-menu")).toBe(false);
});

test("Plugins: a plugin's page opens in a dialog while the plugin is on", async () => {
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
  expect(app.shows("id:plugins-canvas-open-chat")).toBe(false);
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
  // The pane is at the right: a drag to the left widens it, and its card's right edge stays 12pt
  // in from the window's (the Contacts panel's gap).
  await app.drag("id:side-pane-edge", { x: -120, y: 0 });
  await app.waitUntil(() => Math.abs(width() - (before + 120)) < 1.5);
  expect(Math.abs(right() - (1280 - 12 - 1))).toBeLessThan(1);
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

test("Plugins: configuration fields render, flag missing required fields, save values and secrets, and clear secrets", async () => {
  let configuredPlugin: Record<string, unknown> = {
    name: "lingo",
    source: "https://github.com/acme/lingo.git",
    enabled: true,
    version: "1.0.0",
    description: "Voice practice.",
    skills: [],
    hooks: ["SessionStart"],
    config_fields: [
      {
        key: "target_language",
        type: "select",
        label: "Target language",
        default: "ja",
        required: true,
        options: [
          { value: "ja", label: "Japanese" },
          { value: "de", label: "German" },
        ],
      },
      { key: "max_seconds", type: "number", label: "Max seconds", default: 180, min: 60, max: 600, integer: true },
      { key: "strict_mode", type: "boolean", label: "Strict mode", default: false },
      { key: "vocab_dir", type: "path", label: "Vocab folder" },
      { key: "api_key", type: "secret", label: "API Key", required: true, env: "LINGO_API_KEY" },
    ],
    config: { target_language: "ja", max_seconds: 180, strict_mode: false },
    config_secrets: { api_key: { configured: false } },
    config_missing: ["api_key"],
  };

  const { app, calls } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": () => list(configuredPlugin),
      "GET /secrets/info": { status: 200, body: { reveal: false, store: "keychain" } },
      "GET /proxy": () => ({
        status: 200,
        body: { items: [{ name: "vocab", path: "/home/u/vocab", is_dir: true, has_children: false }] },
      }),
      "POST /settings/plugins/config": (req) => {
        const nextValues = { ...(configuredPlugin.config as Record<string, unknown>), ...(req.json?.values || {}) };
        const secReq = req.json?.secrets || {};
        const prevSec = (configuredPlugin.config_secrets as Record<string, any>)?.api_key;
        const nextSec =
          "api_key" in secReq
            ? secReq.api_key
              ? { configured: true, source: "os" }
              : { configured: false }
            : prevSec;
        configuredPlugin = {
          ...configuredPlugin,
          config: nextValues,
          config_secrets: { api_key: nextSec },
          config_missing: nextSec?.configured ? [] : ["api_key"],
        };
        return list(configuredPlugin);
      },
    },
  });

  // Missing required field shows "Needs setup" on the enabled plugin row; there are no Save/Discard buttons.
  await app.waitFor("text:Needs setup");
  await app.press("label:lingo");
  await app.waitFor("id:plugins-config-section");
  expect(app.shows("id:plugin-config-save")).toBe(false);

  // Switch, folder picker, and debounced text/secret inputs each auto-save without a Save button.
  await app.press("id:plugin-config-strict_mode >> role:switch");
  await app.waitUntil(() => calls.some((c) => c.path === "/settings/plugins/config" && c.json?.values?.strict_mode === true));

  await app.press("id:plugin-config-vocab_dir-browse");
  await app.waitFor("id:workspace-row-/home/u/vocab");
  await app.press("id:workspace-row-/home/u/vocab");
  await app.press("id:workspace-confirm");
  await app.waitUntil(() => calls.some((c) => c.path === "/settings/plugins/config" && c.json?.values?.vocab_dir === "/home/u/vocab"));

  await app.type("id:plugin-config-max_seconds", "0");
  await app.type("id:plugin-config-api_key", "sk-secret-123");
  await app.waitUntil(
    () =>
      calls.some((c) => c.path === "/settings/plugins/config" && c.json?.values?.max_seconds === "1800") &&
      calls.some((c) => c.path === "/settings/plugins/config" && c.json?.secrets?.api_key === "sk-secret-123") &&
      !app.texts().includes("Needs setup"),
    { timeout: 3000 },
  );
  expect(app.texts()).not.toContain("Saved");

  // Clearing a stored secret clears it immediately without needing a Save button.
  await app.waitFor("id:plugin-config-api_key-clear");
  await app.press("id:plugin-config-api_key-clear");
  await app.waitFor("text:Needs setup");
  expect(calls.filter((c) => c.path === "/settings/plugins/config").at(-1)?.json).toEqual({
    name: "lingo",
    values: {},
    secrets: { api_key: "" },
  });
});

test("Plugins: a ZIP file or a plugin folder dropped on the section opens the Add pane on its preview; anything else says why and changes nothing", async () => {
  const DESKTOP = ["pickFile", "saveFile", "pickDirectory", "fileDrop"];
  const ZIP = { id: "f-drop-1", name: "adeck.zip", size: 2048, type: "application/zip", preview: "" };
  const TEXT = { id: "f-drop-2", name: "notes.txt", size: 12, type: "text/plain", preview: "" };
  const answers: unknown[] = [
    { ok: true, files: [ZIP], directory: "" },
    { ok: true, files: [], directory: "/home/me/plugins/adeck" },
    { ok: true, files: [TEXT], directory: "" },
    { ok: false, reason: "unreadable", names: ["gone.zip"] },
  ];
  const released: string[] = [];
  const { app, calls } = await openFixture({
    view: "plugins",
    runtime: "desktop",
    features: DESKTOP,
    api: {
      "GET /settings/plugins": list(LOCAL),
      "POST /settings/plugins/preview": { status: 200, body: { ok: true, preview: { ...PREVIEW, preview_id: "pp_dir", source: { url: "/home/me/plugins/adeck" } } } },
      "POST /settings/plugins/install": list(ADECK, LOCAL),
    },
    host: {
      "morph.file.drop": () => answers.shift(),
      "morph.file.upload": { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ ok: true, preview: PREVIEW }) },
      "morph.file.release": (data: any) => {
        released.push(data.id);
        return null;
      },
    },
  });
  const hostCalls = (name: string) => app.host.calls().filter((call) => call.name === name);
  const previews = () => calls.filter((call) => call.path === "/settings/plugins/preview");
  await app.waitFor("label:notes");

  // A ZIP file on the list: the Add pane opens on what the archive holds, and nothing is installed.
  await app.dropFiles("label:notes", ["file:///home/me/Downloads/adeck.zip"]);
  await app.waitFor("bash hooks/stop.sh");
  expect(hostCalls("morph.file.drop").at(-1)?.data).toEqual({ uris: ["file:///home/me/Downloads/adeck.zip"] });
  expect(hostCalls("morph.file.upload").at(-1)?.data).toEqual({
    id: "f-drop-1",
    url: "http://console.test/api/settings/plugins/preview-archive",
    method: "POST",
    headers: { Authorization: "Bearer token-1" },
    field: "file",
  });
  expect(released).toEqual(["f-drop-1"]);
  expect(calls.some((call) => call.path === "/settings/plugins/install")).toBe(false);

  // A folder on the open pane: a new source, read in place as Load from folder reads it.
  await app.dropFiles("id:plugins-pane", ["file:///home/me/plugins/adeck"]);
  await app.waitFor("id:settings-save-bar-save");
  expect(previews().at(-1)?.json).toEqual({ source: "/home/me/plugins/adeck" });
  expect(hostCalls("morph.file.upload").length).toBe(1);

  // A file that is no ZIP, items the host cannot read, and several items: the pane says why.
  await app.dropFiles("id:plugins-pane", ["file:///home/me/notes.txt"]);
  await app.waitFor("notes.txt is not a ZIP file. Drop a plugin's ZIP file or its folder.");
  expect(released).toEqual(["f-drop-1", "f-drop-2"]);
  expect(app.shows("id:plugins-upload-zip")).toBe(true);
  await app.dropFiles("id:plugins-pane", ["file:///home/me/gone.zip"]);
  await app.waitFor("Nothing was added: gone.zip could not be read. Check that it still exists and that this app may open it, then drop again.");
  const asked = hostCalls("morph.file.drop").length;
  await app.dropFiles("id:plugins-pane", ["file:///home/me/a.zip", "file:///home/me/b.zip"]);
  await app.waitFor("Drop one ZIP file or one plugin folder.");
  expect(hostCalls("morph.file.drop").length).toBe(asked);
  expect(hostCalls("morph.file.upload").length).toBe(1);
  expect(previews().length).toBe(1);

  // An agent on another machine cannot read a folder of this computer; a ZIP still goes to it.
  const remote = await openFixture({
    view: "plugins",
    runtime: "desktop",
    features: DESKTOP,
    params: { endpointRef: "ep_remote" },
    api: { "GET /proxy": list() },
    host: {
      "morph.file.drop": { ok: true, files: [], directory: "/home/me/plugins/adeck" },
      "morph.file.release": null,
    },
  });
  await remote.app.waitFor("No plugins");
  await remote.app.dropFiles("id:plugins-drop", ["file:///home/me/plugins/adeck"]);
  await remote.app.waitFor("This agent runs on another machine and cannot read a folder of this computer. Drop the plugin's ZIP file, or use Load from folder.");
  expect(remote.calls.some((call) => call.method === "POST")).toBe(false);

  // A host that reads no drops (not the desktop app): nothing is asked of it.
  const web = await openFixture({ view: "plugins", api: { "GET /settings/plugins": list() } });
  await web.app.waitFor("No plugins");
  await web.app.dropFiles("id:plugins-drop", ["file:///home/me/adeck.zip"]);
  await web.app.waitFor("The dropped items could not be read.");
  expect(web.app.host.calls().some((call) => call.name === "morph.file.drop")).toBe(false);
});

test("Plugins: square logos render in list, detail, install preview, and Canvas modal; logo_problem shows in detail and skips fetching", async () => {
  const WITH_LOGO = {
    ...ADECK,
    name: "withlogo",
    title: "With Logo",
    logo: "logo.png",
    logo_hash: "0123456789abcdef",
    canvas: { entry: "canvas/index.html", title: "Logo Deck", actions: [] },
  };
  const BAD_LOGO = {
    name: "badlogo",
    source: "https://github.com/acme/badlogo.git",
    enabled: true,
    skills: [],
    hooks: [],
    logo_problem: "SVG logos are not supported; use PNG, WebP, or JPEG",
  };
  const NO_LOGO = { ...LOCAL, name: "nologo" };
  const LOGO_PREVIEW = {
    ...PREVIEW,
    preview_id: "pp_logo",
    name: "newlogo",
    logo: "assets/logo.webp",
    logo_hash: "fedcba9876543210",
  };
  const logoDownloads: string[] = [];
  const { app } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": list(WITH_LOGO, BAD_LOGO, NO_LOGO),
      "GET /settings/plugins/canvas": {
        status: 200,
        body: {
          id: "withlogo",
          name: "Logo Deck",
          entry: "canvas/index.html",
          html: "<!doctype html><p>Deck</p>",
          actions: [],
          state: null,
          state_revision: "s1",
        },
      },
      "POST /settings/plugins/preview": { status: 200, body: { ok: true, preview: LOGO_PREVIEW } },
      "GET /proxy/download": (req) => {
        const uri = req.query.get("uri") || "";
        logoDownloads.push(uri);
        return { status: 200, headers: { "content-type": "image/png" }, body: "png-bytes" };
      },
    },
  });

  await app.waitFor("id:plugins-list-logo-withlogo");
  expect(app.layout("id:plugins-list-logo-withlogo")?.width).toBe(32);
  expect(app.layout("id:plugins-list-logo-withlogo")?.height).toBe(32);
  expect(app.shows("id:plugins-list-logo-badlogo")).toBe(true);
  expect(app.shows("id:plugins-list-logo-nologo")).toBe(true);

  // Only the plugin with a valid logo_hash fetches /plugins/logo.
  await app.waitUntil(() => logoDownloads.length === 1);
  expect(logoDownloads).toEqual(["/plugins/logo?name=withlogo&v=0123456789abcdef"]);
  await app.waitFor("id:plugins-list-logo-withlogo-image");
  const listPlate = app.layout("id:plugins-list-logo-withlogo")!;
  const listImage = app.layout("id:plugins-list-logo-withlogo-image")!;
  expect({ x: listImage.x, y: listImage.y, width: listImage.width, height: listImage.height }).toEqual({
    x: listPlate.x,
    y: listPlate.y,
    width: 32,
    height: 32,
  });

  // Opening detail shows the 44pt logo and reuses the module cache (no duplicate fetch).
  await app.press("label:withlogo");
  await app.waitFor("id:plugins-detail-logo");
  await app.waitFor("id:plugins-detail-logo-image");
  const detailPlate = app.layout("id:plugins-detail-logo")!;
  const detailImage = app.layout("id:plugins-detail-logo-image")!;
  expect({ x: detailImage.x, y: detailImage.y, width: detailImage.width, height: detailImage.height }).toEqual({
    x: detailPlate.x,
    y: detailPlate.y,
    width: 44,
    height: 44,
  });
  expect(app.shows("id:plugins-logo-problem")).toBe(false);
  expect(logoDownloads.length).toBe(1);

  // Opening the Settings Canvas modal shows a 20pt PluginLogo beside the title.
  await app.press("id:plugins-canvas-open");
  await app.waitFor("id:plugins-canvas-dialog");
  await app.waitFor("id:plugins-canvas-dialog-logo");
  await app.waitFor("id:plugins-canvas-dialog-logo-image");
  const modalPlate = app.layout("id:plugins-canvas-dialog-logo")!;
  const modalImage = app.layout("id:plugins-canvas-dialog-logo-image")!;
  expect({ x: modalImage.x, y: modalImage.y, width: modalImage.width, height: modalImage.height }).toEqual({
    x: modalPlate.x,
    y: modalPlate.y,
    width: 20,
    height: 20,
  });
  expect(app.shows("id:plugins-canvas-dialog >> text:Logo Deck")).toBe(true);
  await app.press("id:plugins-canvas-dialog-close");
  await app.waitFor("id:plugins-canvas-dialog", { state: "gone" });
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });

  // A degraded logo surfaces its problem in detail and never fetches /plugins/logo.
  await app.press("label:badlogo");
  await app.waitFor("id:plugins-logo-problem");
  expect(app.texts()).toContain("SVG logos are not supported; use PNG, WebP, or JPEG");
  expect(app.shows("id:plugins-detail-logo")).toBe(true);
  expect(logoDownloads.length).toBe(1);

  // Preview card renders a 36pt PluginLogo fetched via preview_id.
  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("id:plugins-add");
  await app.waitFor("id:plugins-source");
  await app.type("id:plugins-source", "https://github.com/acme/newlogo");
  await app.press("id:plugins-preview");
  await app.waitFor("id:chat-plugin-preview-logo");
  expect(app.layout("id:chat-plugin-preview-logo")?.width).toBe(36);
  expect(app.layout("id:chat-plugin-preview-logo")?.height).toBe(36);
  await app.waitUntil(() => logoDownloads.includes("/plugins/logo?preview_id=pp_logo&v=fedcba9876543210"));
});

test("Plugins: service entry and service_problem render in Settings detail and install preview", async () => {
  const WITH_SERVICE = {
    name: "poller",
    source: "https://github.com/acme/poller.git",
    enabled: true,
    version: "1.0.0",
    skills: [],
    hooks: [],
    tools: { entry: "tools/query.js" },
    service: { entry: "service/poller.js" },
  };
  const BROKEN_SERVICE = {
    name: "broken-svc",
    source: "https://github.com/acme/broken-svc.git",
    enabled: true,
    skills: [],
    hooks: [],
    service_problem: 'service.entry "missing.js" does not exist',
  };
  const SERVICE_PREVIEW = {
    ...PREVIEW,
    preview_id: "pp_svc",
    name: "poller",
    service: { entry: "service/poller.js" },
  };
  const { app } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": list(WITH_SERVICE, BROKEN_SERVICE),
      "POST /settings/plugins/preview": { status: 200, body: { ok: true, preview: SERVICE_PREVIEW } },
    },
  });

  await app.waitFor("label:poller");
  await app.press("label:poller");
  await app.waitFor("id:plugins-service");
  expect(app.shows("id:plugins-tools")).toBe(true);
  expect(app.texts()).toContain("service/poller.js");
  expect(app.texts()).toContain("tools/query.js");
  expect(app.shows("id:plugins-service-problem")).toBe(false);

  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("label:broken-svc");
  await app.waitFor("id:plugins-service-problem");
  expect(app.texts()).toContain('service.entry "missing.js" does not exist');
  expect(app.shows("id:plugins-service")).toBe(false);

  await app.press("id:plugins-pane-close");
  await app.waitFor("id:plugins-pane", { state: "gone" });
  await app.press("id:plugins-add");
  await app.waitFor("id:plugins-source");
  await app.type("id:plugins-source", "https://github.com/acme/poller");
  await app.press("id:plugins-preview");
  await app.waitFor("id:chat-plugin-preview");
  expect(app.texts()).toContain("Service");
  expect(app.texts()).toContain("service/poller.js");
});
