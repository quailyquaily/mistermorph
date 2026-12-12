// A step opened from Setup's last page: its Save-only row, what saving writes, where it leads, and what
// a failed save keeps. Reloaded, with two agents, and inside a Setup opened again from Settings.
import { expect, test } from "nsh/test";
import type { App } from "nsh/test";
import { openConsole } from "./harness";
import { agentWorld, APPEARANCE_DONE, lastLocation, REMOTE_REF, setupWorld, type AgentWorld } from "./setupStub";

const STAGES = ["user", "appearance", "llm", "persona", "soul"] as const;

/** Opens the last page and, from its list, the step. */
async function edit(stage: (typeof STAGES)[number], initial: Parameters<typeof setupWorld>[0] = {}, base = "/e/default", query = "") {
  const setup = setupWorld(initial);
  const opened = await openConsole({ location: `${base}/setup/done${query}`, api: setup.api, kv: APPEARANCE_DONE });
  await opened.app.waitFor("id:setup-stage-done");
  await opened.app.press(`id:setup-done-edit-${stage}`);
  await opened.app.waitFor(`id:setup-stage-${stage}`);
  await opened.app.waitUntil(() => opened.app.enabled("id:setup-submit"));
  return { ...setup, ...opened };
}

/** The step's last row has Save and nothing else. */
async function saveOnly(app: App) {
  await app.waitFor("id:setup-submit >> text:Save");
  expect(app.count("id:setup-actions >> role:button")).toBe(1);
  expect(app.shows("id:setup-previous")).toBe(false);
  for (const word of ["Previous", "Next", "Continue", "Finish"]) expect([word, app.texts().includes(word)]).toEqual([word, false]);
}

for (const stage of STAGES) {
  test(`${stage} edited from the last page: Save alone, back with nothing changed and nothing written`, async () => {
    const { app, world } = await edit(stage);
    expect(lastLocation(app)).toBe(`/e/default/setup/${stage}?edit=overview`);
    await saveOnly(app);
    await app.press("id:setup-submit");
    await app.waitFor("id:setup-stage-done");
    expect(lastLocation(app)).toBe("/e/default/setup/done");
    expect(world.writes).toEqual([]);
  });

  test(`${stage} edited and reloaded is still an edit, with the saved values`, async () => {
    const { api, world } = setupWorld();
    const { app } = await openConsole({ location: `/e/default/setup/${stage}?edit=overview`, api, kv: APPEARANCE_DONE });
    await app.waitFor(`id:setup-stage-${stage}`);
    await app.waitUntil(() => app.enabled("id:setup-submit"));
    await saveOnly(app);
    if (stage === "user") expect(app.value("id:setup-user-name")).toBe("Lyra");
    if (stage === "llm") expect(app.value("id:setup-model")).toBe("saved-model");
    if (stage === "persona") expect(app.value("id:setup-persona-name")).toBe("Nova");
    await app.press("id:setup-submit");
    await app.waitFor("id:setup-stage-done");
    expect(world.writes).toEqual([]);
  });
}

for (const locale of ["zh", "ja"]) {
  test(`Save is this word in ${locale} too`, async () => {
    const { api } = setupWorld();
    const { app } = await openConsole({ location: "/e/default/setup/persona?edit=overview", api, kv: { "quail-language": locale } });
    await app.waitFor("id:setup-submit >> text:Save");
    expect(app.count("id:setup-actions >> role:button")).toBe(1);
  });
}

test("the fields' own controls stay: the test, the dice, the picture, the soul's editor", async () => {
  const llm = await edit("llm");
  expect(llm.app.enabled("id:setup-test-connection")).toBe(true);
  const persona = await edit("persona");
  expect(persona.app.enabled("id:setup-persona-random")).toBe(true);
  expect(persona.app.shows("id:setup-profile-image")).toBe(true);
  const soul = await edit("soul");
  await soul.app.press("id:setup-soul-edit");
  await soul.app.waitFor("id:setup-soul-editor");
  await saveOnly(soul.app);
});

test("a changed name is saved and shown on the last page", async () => {
  const { app, world } = await edit("user");
  await app.clear("id:setup-user-name");
  await app.type("id:setup-user-name", "Ming");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-done-value-user >> text:Ming");
  expect(world.writes.map((write) => write.what)).toEqual(["PUT name"]);
  // Enter saves like the button.
  await app.press("id:setup-done-edit-user");
  await app.waitUntil(() => app.shows("id:setup-user-name") && app.value("id:setup-user-name") === "Ming" && app.enabled("id:setup-submit"));
  await app.clear("id:setup-user-name");
  await app.type("id:setup-user-name", "Ada");
  await app.keyboard.press("enter");
  await app.waitFor("id:setup-done-value-user >> text:Ada");
});

test("the appearance applies as it is chosen; Save only goes back", async () => {
  const { app, world } = await edit("appearance");
  // The theme is one row, as in Settings: its dialog has the themes.
  expect(app.count("id:settings-theme-midnight")).toBe(0);
  await app.press("id:settings-theme-row");
  await app.waitFor("id:settings-theme-midnight");
  await app.press("id:settings-theme-midnight");
  await app.press("id:settings-themes >> label:Close");
  await app.waitFor("id:settings-themes", { state: "gone" });
  // The chat's mode is one row too: its dialog has the mode menu's cards.
  expect(app.count("id:settings-chat-mode-option-solo")).toBe(0);
  await app.press("id:settings-chat-mode-row");
  await app.press("id:settings-chat-mode-option-solo >> text:Solo");
  await app.press("id:settings-chat-modes >> label:Close");
  await app.waitFor("id:settings-chat-modes", { state: "gone" });
  expect(app.host.calls().some((call) => call.name === "morph.kv.set" && (call.data as any)?.value === "solo")).toBe(true);
  expect(app.host.calls().some((call) => call.name === "morph.kv.set" && (call.data as any)?.value === "midnight")).toBe(true);
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-done-value-appearance >> text:/Midnight/");
  expect(world.writes).toEqual([]);
});

test("a changed model is saved with nothing else: the stored key stays, other values go back as loaded", async () => {
  const { app, world, local } = await edit("llm", {
    local: agentWorld({ envManaged: { endpoint: { env_name: "E", value: "https://env", raw_value: "https://env" } } }),
  });
  await app.clear("id:setup-model");
  await app.type("id:setup-model", "next-model");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(world.writes).toHaveLength(1);
  const { body } = world.writes[0];
  expect(body.llm.model).toBe("next-model");
  expect("api_key" in body.llm).toBe(false);
  expect("endpoint" in body.llm).toBe(false);
  expect(body.tools.bash).toEqual({ enabled: false });
  expect(local.secrets.api_key).toEqual({ configured: true, editable: true, source: "os" });
});

const CHANGES: [string, string, (app: App) => Promise<void>, (app: App) => string, (local: AgentWorld, name: string | null) => string, string][] = [
  [
    "user",
    "PUT name",
    async (app) => {
      await app.clear("id:setup-user-name");
      await app.type("id:setup-user-name", "Ming");
    },
    (app) => app.value("id:setup-user-name") || "",
    (_local, name) => name || "",
    "Ming",
  ],
  [
    "llm",
    "PUT agent",
    async (app) => {
      await app.clear("id:setup-model");
      await app.type("id:setup-model", "next-model");
    },
    (app) => app.value("id:setup-model") || "",
    (local) => String(local.llm.model),
    "next-model",
  ],
  [
    "persona",
    "PUT persona",
    async (app) => {
      await app.clear("id:setup-persona-name");
      await app.type("id:setup-persona-name", "Vega");
    },
    (app) => app.value("id:setup-persona-name") || "",
    (local) => local.identity.name,
    "Vega",
  ],
  [
    "soul",
    "PUT persona",
    async (app) => {
      await app.press("id:setup-soul-edit");
      await app.waitFor("id:setup-soul-markdown");
      await app.type("id:setup-soul-markdown", "# Draft\n");
    },
    (app) => (app.value("id:setup-soul-markdown") || "").trim(),
    (local) => local.soul,
    "# Draft\n# Soul\n\nMy own words.",
  ],
];

for (const [stage, what, change, draft, saved, value] of CHANGES) {
  test(`${stage}: a save that fails stays with the draft and the reason, and every retry writes again`, async () => {
    const { app, world, local } = await edit(stage as (typeof STAGES)[number], { fail: { [what]: { status: 500, error: "disk full" } } });
    await change(app);
    const before = saved(local, world.userName);
    for (const tries of [1, 2, 3]) {
      await app.press("id:setup-submit");
      await app.waitUntil(() => world.writes.length === tries && app.shows("id:setup-error") && app.enabled("id:setup-submit"));
      await app.waitFor("id:setup-error >> text:disk full");
      expect(app.shows(`id:setup-stage-${stage}`)).toBe(true);
      expect(lastLocation(app)).toBe(`/e/default/setup/${stage}?edit=overview`);
      expect(draft(app)).toBe(value);
      expect(saved(local, world.userName)).toBe(before);
    }
    world.fail = {};
    await app.press("id:setup-submit");
    await app.waitFor("id:setup-stage-done");
    expect(saved(local, world.userName)).toBe(value);
    expect(world.writes).toHaveLength(4);
  });
}

test("a soul whose write failed is not taken for saved: not as a preset, nor by going back to the kept one", async () => {
  const { app, world, local } = await edit("soul", { fail: { "PUT persona": { status: 500, error: "disk full" } } });
  await app.press("id:setup-soul-cat");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-error >> text:disk full");
  // The preset is still the choice, and the saved soul is still what it was.
  await app.waitUntil(() => app.enabled("id:setup-submit"));
  await app.press("id:setup-soul-custom");
  await app.waitFor("id:setup-soul-edit");
  // What the server has after the failure is not known: keeping the old soul writes it again.
  world.fail = {};
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(world.writes).toHaveLength(2);
  expect(world.writes[1].body.soul).toBe("# Soul\n\nMy own words.\n");
  expect(local.soul).toBe("# Soul\n\nMy own words.");
});

test("a blank soul cannot be saved", async () => {
  const { app, world } = await edit("soul");
  await app.press("id:setup-soul-edit");
  await app.waitFor("id:setup-soul-markdown");
  await app.type("id:setup-soul-markdown", " ");
  // The editor cannot be cleared at once here: the caret is after the space, the words before it go one by one.
  for (let i = 0; i < 30; i += 1) await app.keyboard.press("delete");
  await app.waitUntil(() => !app.enabled("id:setup-submit"));
  expect(world.writes).toEqual([]);
});

test("invalid values stay: an empty name, a persona without one, a model without a model", async () => {
  for (const [stage, field] of [["user", "setup-user-name"], ["persona", "setup-persona-name"], ["llm", "setup-model"]] as const) {
    const { app, world } = await edit(stage);
    await app.clear(`id:${field}`);
    await app.waitUntil(() => !app.enabled("id:setup-submit"));
    await app.submit(`id:${field}`);
    await app.wait(200);
    expect(app.shows(`id:setup-stage-${stage}`)).toBe(true);
    expect(world.writes).toEqual([]);
  }
});

test("a save the server refuses as a conflict stays with the draft, and offers to read what is saved", async () => {
  const { app, world, local } = await edit("llm", { fail: { "PUT agent": { status: 409, error: "config changed" } } });
  await app.clear("id:setup-model");
  await app.type("id:setup-model", "mine");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-error >> text:config changed");
  expect(app.value("id:setup-model")).toBe("mine");
  Object.assign(local, { llm: { ...local.llm, model: "theirs" }, revision: 7 });
  world.fail = {};
  await app.press("id:setup-conflict-reload");
  await app.waitUntil(() => app.value("id:setup-model") === "theirs" && app.enabled("id:setup-submit"));
  expect(app.shows("id:setup-conflict-reload")).toBe(false);
  await app.clear("id:setup-model");
  await app.type("id:setup-model", "mine");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(world.writes.at(-1)?.body.config_revision).toBe("rev-7");
});

test("Save pressed while it saves is one save, and its answer does not move a page that was left", async () => {
  const { app, world } = await edit("persona", { late: { "PUT persona": 900 } });
  await app.clear("id:setup-persona-name");
  await app.type("id:setup-persona-name", "Vega");
  await app.press("id:setup-submit");
  expect(app.enabled("id:setup-submit")).toBe(false);
  expect(app.enabled("id:setup-persona-name")).toBe(false);
  await app.keyboard.press("enter");
  expect(world.writes).toHaveLength(1);
  await app.host.send("morph.pop", { location: "/e/default/setup/user?edit=overview" });
  await app.waitFor("id:setup-stage-user");
  await app.wait(1200);
  expect(app.shows("id:setup-stage-user")).toBe(true);
  expect(lastLocation(app)).not.toContain("/setup/done");
  // The step shown is free again, with its own values.
  await app.waitUntil(() => app.enabled("id:setup-submit"));
  expect(app.value("id:setup-user-name")).toBe("Lyra");
  expect(world.writes).toHaveLength(1);
});

test("with two agents an edit saves the one whose last page it came from, and returns to it", async () => {
  const { app, world, local, remote } = await edit("persona", { remote: agentWorld({ identity: { name: "Rhea", creature: "", vibe: "", emoji: "" } }) }, `/e/${REMOTE_REF}`);
  expect(app.value("id:setup-persona-name")).toBe("Rhea");
  await app.clear("id:setup-persona-name");
  await app.type("id:setup-persona-name", "Rhea II");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(lastLocation(app)).toBe(`/e/${REMOTE_REF}/setup/done`);
  expect(world.writes.map((write) => write.endpoint)).toEqual([REMOTE_REF]);
  expect(remote.identity.name).toBe("Rhea II");
  expect(local.identity.name).toBe("Nova");
});

for (const [origin, section] of [["device", "general"], ["settings", "agent"]] as const) {
  test(`inside Setup opened again (${origin}) an edit is Save alone, and keeps the way back to ${section}`, async () => {
    const { app, world } = await edit("llm", { fail: { "PUT agent": { status: 500, error: "disk full" } } }, "/e/default", `?reentry=${origin}`);
    expect(lastLocation(app)).toBe(`/e/default/setup/llm?reentry=${origin}&edit=overview`);
    await saveOnly(app);
    await app.clear("id:setup-model");
    await app.type("id:setup-model", "next-model");
    await app.press("id:setup-submit");
    await app.waitFor("id:setup-error >> text:disk full");
    expect(app.value("id:setup-model")).toBe("next-model");
    world.fail = {};
    await app.waitUntil(() => app.enabled("id:setup-submit"));
    await app.press("id:setup-submit");
    await app.waitFor("id:setup-stage-done");
    expect(lastLocation(app)).toBe(`/e/default/setup/done?reentry=${origin}`);
    await app.press("id:setup-back-to-settings");
    await app.waitFor(`id:settings-${section}`);
    expect(lastLocation(app)).toBe(`/e/default/settings/${section}`);
  });
}

test("the mark of an edit is no way past the name, and means nothing at Setup's entry or in a repair", async () => {
  const fresh = setupWorld({ userName: "" , local: agentWorld({ source: "defaults", llm: {}, secrets: {} }) });
  const first = await openConsole({ location: "/e/default/setup/llm?edit=overview", api: fresh.api });
  await first.app.waitFor("id:setup-stage-user");
  expect(lastLocation(first.app)).toBe("/e/default/setup/user");
  await first.app.waitFor("id:setup-submit >> text:Next");

  const { api } = setupWorld();
  const entry = await openConsole({ location: "/e/default/setup?edit=overview", api });
  await entry.app.waitFor("id:setup-stage-user");
  expect(lastLocation(entry.app)).toBe("/e/default/setup/user");

  const repair = await openConsole({ location: "/e/default/setup/persona?repair=identity&edit=overview", api });
  await repair.app.waitFor("id:setup-stage-persona");
  await repair.app.waitFor("id:setup-submit >> text:Next");
});
