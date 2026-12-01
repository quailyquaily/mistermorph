// Settings: loading a section, editing it, the save bar (a save, a failed save, discarding), and
// leaving a section with unsaved changes.
import type { App } from "nsh/test";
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

const VIBE = "settings-persona-vibe";
const SOUL = "settings-persona-soul";

/** Opens the dialog of a text row and waits for its field. */
async function editText(app: App, id: string) {
  await app.press(`id:${id}-edit`);
  await app.waitFor(`id:${id}-input`);
}

/** Replaces the dialog's draft. */
async function writeText(app: App, id: string, text: string) {
  await app.clear(`id:${id}-input`);
  if (text) await app.type(`id:${id}-input`, text);
}

async function applyText(app: App, id: string) {
  await app.press(`id:${id}-dialog-save`);
  await app.waitFor(`id:${id}-input`, { state: "gone" });
}

async function cancelText(app: App, id: string) {
  await app.press(`id:${id}-dialog >> text:Cancel`);
  await app.waitFor(`id:${id}-input`, { state: "gone" });
}

test("the persona section loads the identity and soul", async () => {
  const { app, calls } = await openConsole({ location: "/e/default/settings", api: PERSONA });
  await app.waitFor("id:settings-persona");
  await app.waitUntil(() => app.value("id:settings-persona-name") === "Morph");
  expect(app.value("id:settings-persona-creature")).toBe("fox");
  expect(app.value("id:settings-persona-emoji")).toBe("🦊");
  // The identity and the soul come from one structured request, not the file endpoints.
  expect(calls.some((call) => call.uri === "/persona/identity")).toBe(true);
  expect(calls.some((call) => call.uri?.startsWith("/persona/files/"))).toBe(false);
  // The vibe and the soul are rows with an edit button each: no text and no field of theirs on the page.
  for (const [id, name] of [[VIBE, "Vibe"], [SOUL, "Soul"]]) {
    expect(app.shows(`id:${id} >> text:${name}`)).toBe(true);
    expect(app.shows(`label:Edit ${name}`)).toBe(true);
    expect(app.enabled(`id:${id}-edit`)).toBe(true);
    expect(app.shows(`id:${id}-input`)).toBe(false);
  }
  expect(app.texts().some((text) => text === "calm" || text.includes("Be kind."))).toBe(false);
  // The soul's row says how long it is.
  expect(app.shows(`id:${SOUL} >> text:4 lines · 17 chars`)).toBe(true);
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

test("the vibe is edited in a dialog: Cancel and Escape drop the draft, Apply changes the section's, Save sends it", async () => {
  const saves: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings",
    api: {
      ...PERSONA,
      "PUT /proxy:/persona/identity": (request) => {
        saves.push(request.json);
        return { body: { exists: true, identity: { ...IDENTITY, ...request.json } } };
      },
    },
  });
  await app.waitUntil(() => app.value("id:settings-persona-name") === "Morph");
  await editText(app, VIBE);
  expect(app.value(`id:${VIBE}-input`)).toBe("calm");
  await writeText(app, VIBE, "stormy");
  await cancelText(app, VIBE);
  expect(app.shows("id:settings-save-bar")).toBe(false);
  // Opened again it is the vibe, not the draft that was dropped. (Headless, Escape does not reach
  // a focused field, so Tab leaves it first.)
  await editText(app, VIBE);
  expect(app.value(`id:${VIBE}-input`)).toBe("calm");
  await writeText(app, VIBE, "stormy");
  await app.keyboard.press("Tab");
  await app.keyboard.press("Escape");
  await app.waitFor(`id:${VIBE}-input`, { state: "gone" });
  expect(app.shows("id:settings-save-bar")).toBe(false);
  // Applied as it was: nothing to save.
  await editText(app, VIBE);
  expect(app.value(`id:${VIBE}-input`)).toBe("calm");
  await applyText(app, VIBE);
  await app.wait(200);
  expect(app.shows("id:settings-save-bar")).toBe(false);

  // Applied with a change: an unsaved change of the section, not a request.
  await editText(app, VIBE);
  await writeText(app, VIBE, "curious");
  await applyText(app, VIBE);
  await app.waitFor("id:settings-save-bar");
  expect(app.shows("Unsaved changes (1)")).toBe(true);
  expect(saves).toHaveLength(0);
  await editText(app, VIBE);
  expect(app.value(`id:${VIBE}-input`)).toBe("curious");
  await cancelText(app, VIBE);

  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saves.length > 0);
  // The identity's fields; the soul (unchanged) is left alone.
  expect(saves).toEqual([{ name: "Morph", creature: "fox", vibe: "curious", emoji: "🦊" }]);
  await app.waitFor("id:settings-save-bar", { state: "gone" });
});

test("the soul is edited in a dialog, as plain text, and Save sends the soul only", async () => {
  const saves: any[] = [];
  const { app, calls } = await openConsole({
    location: "/e/default/settings",
    api: {
      ...PERSONA,
      "PUT /proxy:/persona/identity": (request) => {
        saves.push(request.json);
        return { body: { exists: true, identity: { ...IDENTITY, ...request.json } } };
      },
    },
  });
  await app.waitUntil(() => app.value("id:settings-persona-name") === "Morph");
  await editText(app, SOUL);
  // A plain field with the soul as it is written, and no Markdown editor (its source, its toolbar).
  expect(app.value(`id:${SOUL}-input`)).toBe("# Soul\n\nBe kind.\n");
  expect(app.shows("label:/toolbar$/")).toBe(false);
  for (const part of ["settings-persona-soul-source", "markdown-editor-mention", "markdown-editor-conversation", "markdown-editor-job"]) {
    expect(app.count(`id:${part}`)).toBe(0);
  }
  await writeText(app, SOUL, "dropped");
  await cancelText(app, SOUL);
  expect(app.shows("id:settings-save-bar")).toBe(false);
  expect(app.shows(`id:${SOUL} >> text:4 lines · 17 chars`)).toBe(true);

  await editText(app, SOUL);
  await writeText(app, SOUL, "# Soul\n\nBe kind.\nBe brief.");
  await applyText(app, SOUL);
  await app.waitFor("id:settings-save-bar");
  // The row tells the draft's length.
  expect(app.shows(`id:${SOUL} >> text:4 lines · 26 chars`)).toBe(true);
  expect(saves).toHaveLength(0);
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saves.length > 0);
  expect(saves).toHaveLength(1);
  expect(Object.keys(saves[0])).toEqual(["soul"]);
  expect(String(saves[0].soul).trim()).toBe("# Soul\n\nBe kind.\nBe brief.");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  expect(calls.some((call) => call.uri?.startsWith("/persona/files/"))).toBe(false);
});

test("the vibe and the soul cannot be edited while the persona loads", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings",
    api: { ...PERSONA, "GET /proxy:/persona/identity": { delay: 1500, body: { exists: true, identity: IDENTITY } } },
  });
  await app.waitFor(`id:${VIBE}-edit`);
  expect(app.enabled(`id:${VIBE}-edit`)).toBe(false);
  expect(app.enabled(`id:${SOUL}-edit`)).toBe(false);
  await app.waitUntil(() => app.enabled(`id:${VIBE}-edit`) && app.enabled(`id:${SOUL}-edit`));
  await editText(app, VIBE);
  expect(app.value(`id:${VIBE}-input`)).toBe("calm");
});

test("on a phone the soul's dialog is the same flow", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/persona", width: 390, height: 844, api: PERSONA });
  await app.waitFor(`id:${SOUL}-edit`);
  await app.waitUntil(() => app.enabled(`id:${SOUL}-edit`));
  await editText(app, SOUL);
  expect(app.value(`id:${SOUL}-input`)).toBe("# Soul\n\nBe kind.\n");
  await writeText(app, SOUL, "Be brief.");
  await applyText(app, SOUL);
  await app.waitFor("id:settings-save-bar");
  expect(app.shows(`id:${SOUL} >> text:1 lines · 9 chars`)).toBe(true);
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
