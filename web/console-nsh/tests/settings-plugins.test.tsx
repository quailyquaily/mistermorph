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
  await app.waitFor("id:plugins-update");
  await app.waitFor("id:plugins-remove");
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
  await app.waitFor("id:plugins-remove");
  await app.waitFor("id:plugins-update", { state: "gone" });
  await app.press("id:plugins-remove");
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
  await app.waitFor("id:plugins-update", { state: "gone" });
  await app.waitFor("id:plugins-remove", { state: "gone" });
});
