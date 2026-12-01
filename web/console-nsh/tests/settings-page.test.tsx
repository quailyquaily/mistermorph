// Settings: loading a section, editing it, the save bar (a save, a failed save, discarding), and
// leaving a section with unsaved changes.
import { expect, test } from "nsh/test";
import { type ApiHandler, openConsole } from "./harness";

const IDENTITY = { name: "Morph", name_alts: ["Mo"], creature: "fox", vibe: "calm", emoji: "🦊", soul: "# Soul\n\nBe kind.", extra: { pronouns: "they" } };

const PERSONA: Record<string, ApiHandler> = {
  "GET /proxy:/persona/identity": { body: { exists: true, identity: IDENTITY } },
  "GET /proxy/download:/persona/profile_image": { status: 404, body: { error: "not found" } },
};

// A runtime from before agent.db: no /persona/identity, only identity.yaml and soul.md.
const LEGACY_PERSONA: Record<string, ApiHandler> = {
  "GET /proxy:/persona/identity": { status: 404, body: { error: "404 page not found" } },
  "GET /proxy:/persona/files/identity.yaml": { body: { content: "name: Morph\nemoji: 🦊\ncreature: fox\nvibe: calm\n" } },
  "GET /proxy:/persona/files/soul.md": { body: { content: "# Soul\n\nBe kind.\n" } },
  "GET /proxy/download:/persona/profile_image": { status: 404, body: { error: "not found" } },
};

const AGENT_SETTINGS = {
  config_revision: "rev-1",
  config_path: "/state/config.yaml",
  llm: { inference_provider: "openai", model: "gpt-5.2", profiles: [], fallback_profiles: [] },
  tools: {},
  mcp: { servers: [] },
  config_values: {},
  field_states: {},
};

test("the persona section loads the identity and soul", async () => {
  const { app, calls } = await openConsole({ location: "/e/default/settings", api: PERSONA });
  await app.waitFor("id:settings-persona");
  await app.waitUntil(() => app.value("id:settings-persona-name") === "Morph");
  expect(app.value("id:settings-persona-creature")).toBe("fox");
  expect(app.value("id:settings-persona-vibe")).toBe("calm");
  expect(app.value("id:settings-persona-emoji")).toBe("🦊");
  // The identity and the soul come from one structured request, not the file endpoints.
  expect(calls.some((call) => call.uri === "/persona/identity")).toBe(true);
  expect(calls.some((call) => call.uri?.startsWith("/persona/files/"))).toBe(false);
  // The section list beside it, with the selected section marked.
  expect(app.shows("id:settings-section-persona")).toBe(true);
  expect(app.shows("id:settings-section-agent")).toBe(true);
  expect(app.shows("id:settings-save-bar")).toBe(false);
});

test("an edit shows the save bar, and Save sends the changed identity fields", async () => {
  let saved: any = null;
  const { app } = await openConsole({
    location: "/e/default/settings",
    api: {
      ...PERSONA,
      "PUT /proxy:/persona/identity": (request) => {
        saved = request.json;
        return { body: { exists: true, identity: { ...IDENTITY, ...request.json } } };
      },
    },
  });
  await app.waitUntil(() => app.value("id:settings-persona-name") === "Morph");
  await app.type("id:settings-persona-name", " Two");
  await app.waitFor("id:settings-save-bar");
  expect(app.shows("Unsaved changes (1)")).toBe(true);
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  // The four fields the form edits; the soul (unchanged), name_alts and extra are left alone.
  expect(saved).toEqual({ name: "Morph Two", creature: "fox", vibe: "calm", emoji: "🦊" });
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  await app.waitFor("Saved");
});

test("on a runtime from before agent.db, the persona loads and saves identity.yaml", async () => {
  let saved = "";
  const { app } = await openConsole({
    location: "/e/default/settings",
    api: {
      ...LEGACY_PERSONA,
      "PUT /proxy:/persona/files/identity.yaml": (request) => {
        saved = String(request.json?.content || "");
        return { body: { ok: true } };
      },
    },
  });
  await app.waitUntil(() => app.value("id:settings-persona-name") === "Morph");
  expect(app.value("id:settings-persona-creature")).toBe("fox");
  await app.type("id:settings-persona-name", " Two");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== "");
  expect(saved).toContain("name: Morph Two");
  // Fields it does not edit stay as they were.
  expect(saved).toContain("creature: fox");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
});

test("a failed save keeps the draft and says what was not saved", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings",
    api: {
      ...PERSONA,
      "PUT /proxy:/persona/identity": { status: 500, body: { error: "disk full" } },
    },
  });
  await app.waitUntil(() => app.value("id:settings-persona-name") === "Morph");
  await app.clear("id:settings-persona-name");
  await app.type("id:settings-persona-name", "Nova");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("disk full");
  await app.waitFor("id:settings-save-bar-failed");
  expect(app.value("id:settings-persona-name")).toBe("Nova");
});

test("leaving a section with unsaved changes asks first; Keep editing stays, Discard leaves", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/settings",
    api: { ...PERSONA, "GET /settings/agent": { body: AGENT_SETTINGS } },
  });
  await app.waitUntil(() => app.value("id:settings-persona-name") === "Morph");
  await app.type("id:settings-persona-name", " Edited");
  await app.waitFor("id:settings-save-bar");
  // The Persona page reads the agent's settings too (its name set): count from here.
  const agentReads = () => calls.filter((call) => call.path === "/settings/agent").length;
  const readsBefore = agentReads();

  await app.press("id:settings-section-agent");
  await app.waitFor("Unsaved changes");
  await app.waitFor("id:dialog-action-cancel");
  await app.press("id:dialog-action-cancel");
  await app.waitFor("id:dialog-action-cancel", { state: "gone" });
  expect(app.shows("id:settings-persona")).toBe(true);
  expect(app.value("id:settings-persona-name")).toBe("Morph Edited");
  expect(agentReads()).toBe(readsBefore);

  await app.press("id:settings-section-agent");
  await app.waitFor("id:dialog-action-confirm");
  await app.press("id:dialog-action-confirm");
  await app.waitFor("id:settings-agent");
  await app.waitUntil(() => agentReads() > readsBefore);
  expect(app.shows("id:settings-save-bar")).toBe(false);
});

test("a section that fails to load says so", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/agent",
    api: { "GET /settings/agent": { status: 500, body: { error: "config unreadable" } } },
  });
  await app.waitFor("id:settings-agent");
  await app.waitFor("config unreadable");
});
