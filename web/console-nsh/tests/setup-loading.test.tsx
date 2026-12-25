// Setup's steps while their saved values load, and when they cannot be read: nothing can be changed or
// sent, by pointer, by Enter or by a write that comes back late, until every read has answered.
import { expect, test } from "nsh/test";
import type { App, StubResponse } from "nsh/test";
import type { ApiRequest } from "./harness";
import { openConsole } from "./harness";
import { agentWorld, APPEARANCE_DONE, REMOTE_REF, setupWorld } from "./setupStub";

const LATE = 900;

/** Each step: the read it waits for, what it holds, and the controls that must stay locked. */
const STEPS: { stage: string; read: string; controls: string[]; input?: string; loaded: (app: App) => boolean }[] = [
  {
    stage: "user",
    read: "GET me",
    controls: ["setup-user-name"],
    input: "setup-user-name",
    loaded: (app) => app.value("id:setup-user-name") === "Lyra",
  },
  {
    stage: "llm",
    read: "GET agent",
    controls: ["setup-provider-trigger", "setup-endpoint", "setup-api-base-picker", "setup-api-key-input", "setup-model", "setup-model-picker", "setup-test-connection"],
    input: "setup-model",
    loaded: (app) => app.value("id:setup-model") === "saved-model",
  },
  {
    stage: "voice",
    read: "GET agent",
    controls: ["setup-voice-stt-toggle", "setup-voice-tts-toggle"],
    loaded: (app) => app.enabled("id:setup-voice-stt-toggle"),
  },
  {
    stage: "persona",
    read: "GET persona",
    controls: ["setup-soul-row", "setup-persona-name", "setup-persona-emoji", "setup-persona-creature", "setup-persona-vibe", "setup-persona-random", "image-upload-preview"],
    input: "setup-persona-name",
    loaded: (app) => app.value("id:setup-persona-name") === "Nova",
  },
];

const locked = (app: App, controls: string[]) =>
  [...controls, "setup-submit"].filter((id) => app.shows(`id:${id}`) && app.enabled(`id:${id}`));

/** Whether the locked field takes neither typing nor Enter (a step without a field has none to take it). */
async function refuses(app: App, input?: string) {
  await app.keyboard.press("enter");
  if (!input) return true;
  try {
    await app.type(`id:${input}`, "x");
    return false;
  } catch (error) {
    return /not editable/.test(String(error));
  }
}

for (const { stage, read, controls, input, loaded } of STEPS) {
  for (const query of ["", "?edit=overview", "?reentry=device"]) {
    test(`${stage}${query}: locked from the start until its values are there`, async () => {
      const { api, world } = setupWorld();
      const { app, calls } = await openConsole({ location: "/e/default/chat", api, kv: APPEARANCE_DONE });
      await app.waitFor("id:nav-todo");
      world.late[read] = LATE;
      // The name is read by the session's own guard too: it answers late there first.
      await app.host.send("morph.pop", { location: `/e/default/setup/${stage}${query}` });
      await app.waitFor(`id:setup-stage-${stage}`);
      expect(loaded(app)).toBe(false);
      for (const id of controls) expect([id, app.count(`id:${id}`)]).toEqual([id, 1]);
      expect(locked(app, controls)).toEqual([]);
      // Enter neither saves nor goes on, and nothing types into it.
      expect(await refuses(app, input)).toBe(true);
      expect(world.writes).toEqual([]);
      await app.waitUntil(() => loaded(app));
      await app.waitUntil(() => app.enabled("id:setup-submit"));
      expect(app.shows(`id:setup-stage-${stage}`)).toBe(true);
      expect(world.writes).toEqual([]);
      expect(calls.some((call) => call.method === "PUT")).toBe(false);
    });
  }

  test(`${stage}: what could not be read stays locked through a retry that fails, and opens with one that works`, async () => {
    const { api, world } = setupWorld();
    // The name comes with the session as well: only the page's own read of it, the second, fails.
    let failing = true;
    let reads = 0;
    const me = api["GET /auth/me"] as (request: ApiRequest) => StubResponse;
    if (stage === "user") {
      api["GET /auth/me"] = (request) => ((reads += 1) > 1 && failing ? { status: 500, body: { error: "unreadable" } } : me(request));
    } else {
      world.fail[read] = { status: 500, error: "unreadable" };
    }
    const { app: page } = await openConsole({ location: `/e/default/setup/${stage}`, api, kv: APPEARANCE_DONE });
    await page.waitFor("id:setup-error >> text:unreadable");
    expect(locked(page, controls)).toEqual([]);
    await page.press("id:setup-load-retry");
    await page.waitUntil(() => page.shows("id:setup-load-retry") && page.enabled("id:setup-load-retry"));
    expect(locked(page, controls)).toEqual([]);
    expect(await refuses(page, input)).toBe(true);
    expect(world.writes).toEqual([]);
    failing = false;
    world.fail = {};
    await page.press("id:setup-load-retry");
    await page.waitUntil(() => loaded(page) && page.enabled("id:setup-submit"));
    expect(page.shows("id:setup-error")).toBe(false);
    expect(page.shows("id:setup-load-retry")).toBe(false);
    expect(world.writes).toEqual([]);
  });
}

test("the persona waits for its picture too: an earlier answer does not open the form", async () => {
  const { api } = setupWorld({ late: { "GET profile_image": LATE } });
  const { app } = await openConsole({ location: "/e/default/setup/persona", api, kv: APPEARANCE_DONE });
  await app.waitFor("id:setup-stage-persona");
  await app.wait(300);
  expect(locked(app, STEPS[3].controls)).toEqual([]);
  await app.waitUntil(() => app.value("id:setup-persona-name") === "Nova" && app.enabled("id:setup-submit"));
});

test("a picture that cannot be read is not replaced unseen; the rest goes on", async () => {
  const { api, world } = setupWorld({ fail: { "GET profile_image": { status: 500, error: "no" } } });
  const { app } = await openConsole({ location: "/e/default/setup/persona", api, kv: APPEARANCE_DONE });
  await app.waitFor("id:setup-profile-image-unknown");
  expect(app.enabled("id:image-upload-preview")).toBe(false);
  expect(app.enabled("id:setup-submit")).toBe(true);
  world.fail = {};
  await app.press("id:setup-profile-image-retry");
  await app.waitFor("id:setup-profile-image-unknown", { state: "gone" });
  await app.waitUntil(() => app.enabled("id:image-upload-preview"));
});

test("the agents' list is one of the reads: late it keeps the form locked", async () => {
  const { api, world } = setupWorld();
  const { app } = await openConsole({ location: "/e/default/chat", api, kv: APPEARANCE_DONE });
  await app.waitFor("id:nav-todo");
  world.late["GET endpoints"] = LATE;
  await app.host.send("morph.pop", { location: "/e/default/setup/persona" });
  await app.waitFor("id:setup-stage-persona");
  await app.wait(200);
  expect(locked(app, STEPS[3].controls)).toEqual([]);
  await app.waitUntil(() => app.value("id:setup-persona-name") === "Nova" && app.enabled("id:setup-submit"));
});

test("a read that answers after its step was left does not touch the step shown", async () => {
  const { api, world } = setupWorld({ late: { "GET persona": LATE } });
  const { app } = await openConsole({ location: "/e/default/setup/persona", api, kv: APPEARANCE_DONE });
  await app.waitFor("id:setup-stage-persona");
  await app.press("id:setup-previous");
  await app.waitFor("id:setup-stage-voice");
  await app.press("id:setup-previous");
  await app.waitFor("id:setup-stage-llm");
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model" && app.enabled("id:setup-submit"));
  await app.clear("id:setup-model");
  await app.type("id:setup-model", "typed");
  await app.wait(LATE + 300);
  expect(app.value("id:setup-model")).toBe("typed");
  expect(app.enabled("id:setup-submit")).toBe(true);
  // And a failure of it says nothing here.
  world.fail["GET persona"] = { status: 500, error: "late failure" };
  await app.host.send("morph.pop", { location: "/e/default/setup/persona" });
  await app.waitFor("id:setup-stage-persona");
  await app.host.send("morph.pop", { location: "/e/default/setup/user" });
  await app.waitFor("id:setup-stage-user");
  await app.wait(LATE + 300);
  expect(app.shows("id:setup-error")).toBe(false);
  expect(app.enabled("id:setup-submit")).toBe(true);
});

test("a read of one agent does not fill another's form", async () => {
  const { api, world } = setupWorld({
    remote: agentWorld({ llm: { inference_provider: "openai", model: "remote-model" } }),
  });
  const { app } = await openConsole({ location: "/e/default/chat", api, kv: APPEARANCE_DONE });
  await app.waitFor("id:nav-todo");
  world.late["GET agent"] = LATE;
  await app.host.send("morph.pop", { location: "/e/default/setup/llm" });
  await app.waitFor("id:setup-stage-llm");
  world.late = {};
  await app.host.send("morph.pop", { location: `/e/${REMOTE_REF}/setup/llm` });
  await app.waitUntil(() => app.value("id:setup-model") === "remote-model" && app.enabled("id:setup-submit"));
  await app.clear("id:setup-model");
  await app.type("id:setup-model", "typed");
  await app.wait(LATE + 300);
  expect(app.value("id:setup-model")).toBe("typed");
  await app.press("id:setup-submit");
  await app.waitUntil(() => world.writes.length === 1);
  expect(world.writes[0].endpoint).toBe(REMOTE_REF);
  expect(world.agents.ep_console_local.llm.model).toBe("saved-model");
});

test("an account sign-in that is not known yet does not save, and the appearance is not held up by any of it", async () => {
  const { api, world } = setupWorld({
    local: agentWorld({ llm: { inference_provider: "openai_codex", model: "m" }, secrets: {} }),
    codex: { logged_in: true },
    late: { "GET codex": LATE },
  });
  const { app } = await openConsole({ location: "/e/default/setup/llm?edit=overview", api, kv: APPEARANCE_DONE });
  await app.waitUntil(() => app.value("id:setup-model") === "m");
  expect(app.enabled("id:setup-submit")).toBe(false);
  await app.keyboard.press("enter");
  await app.submit("id:setup-model");
  expect(app.shows("id:setup-stage-llm")).toBe(true);
  await app.waitUntil(() => app.enabled("id:setup-submit"));

  world.late = { "GET endpoints": LATE, "GET agent": LATE };
  const appearance = await openConsole({ location: "/e/default/setup/appearance", api, kv: APPEARANCE_DONE });
  await appearance.app.waitFor("id:setup-stage-appearance");
  expect(appearance.app.enabled("id:setup-submit")).toBe(true);
});
