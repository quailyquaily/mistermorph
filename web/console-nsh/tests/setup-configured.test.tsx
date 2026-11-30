// Next in the ordinary Setup goes past the steps that are set up already: what counts as set up, what
// is waited for, what a read that fails does, and that nothing is written for it.
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";
import { agentWorld, APPEARANCE_DONE, lastLocation, REMOTE_REF, setupStages, setupWorld, without, type AgentWorld, type World } from "./setupStub";

type Setup = Parameters<typeof setupWorld>[0];

/** Opens the name page of a console, ready to go on from. */
async function nameStep(initial: Setup = {}, options: { done?: boolean; location?: string; kv?: Record<string, string> } = {}) {
  const setup = setupWorld(initial);
  const opened = await openConsole({
    location: options.location ?? "/e/default/setup/user",
    api: setup.api,
    kv: { ...(options.done === false ? {} : APPEARANCE_DONE), ...(options.kv || {}) },
  });
  await opened.app.waitFor("id:setup-stage-user");
  await opened.app.waitUntil(() => opened.app.enabled("id:setup-submit"));
  return { ...setup, ...opened };
}

test("with everything set up, Next goes straight to the last page, and writes nothing", async () => {
  const { app, world } = await nameStep();
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(setupStages(app)).toEqual(["user", "done"]);
  expect(lastLocation(app)).toBe("/e/default/setup/done");
  expect(world.writes).toEqual([]);
  // Every step can still be opened from there.
  for (const stage of ["user", "appearance", "llm", "persona", "soul"]) expect(app.shows(`id:setup-done-edit-${stage}`)).toBe(true);
});

test("Next stops at the appearance while this device has not been through it, whatever is chosen", async () => {
  const { app } = await nameStep({}, { done: false, kv: { "mistermorph.fontSize": "4" } });
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-appearance");
  expect(app.host.calls().some((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.setupAppearance")).toBe(false);
  // Gone on from, it counts, and the rest is set up.
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(app.host.calls().some((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.setupAppearance")).toBe(true);
  expect(setupStages(app)).toEqual(["user", "appearance", "done"]);
});

test("nothing set up: every step in order", async () => {
  const { app, world } = await nameStep({ local: without("llm", "persona", "soul") }, { done: false });
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-appearance");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-llm");
  await app.type("id:setup-endpoint", "https://api.example.com/v1");
  await app.type("id:setup-api-key-input", "sk-test");
  await app.type("id:setup-model", "m");
  await app.waitUntil(() => app.enabled("id:setup-submit"));
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-persona");
  await app.waitUntil(() => app.enabled("id:setup-persona-random"));
  await app.type("id:setup-persona-name", "Nova");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-soul");
  await app.waitUntil(() => app.enabled("id:setup-soul-cat"));
  expect(app.enabled("id:setup-submit")).toBe(false);
  await app.press("id:setup-soul-cat");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(setupStages(app)).toEqual(["user", "appearance", "llm", "persona", "soul", "done"]);
  expect(world.writes.map((write) => write.what)).toEqual(["PUT agent", "PUT persona", "PUT persona"]);
});

const ENV = (value: string) => ({ env_name: "MISTER_MORPH_X", value, raw_value: value });
const llm = (provider: string, rest: Record<string, unknown> = {}) => ({ inference_provider: provider, model: "m", ...rest });
const NO_SECRETS = { secrets: {} };

const MODELS: [string, Partial<AgentWorld>, Partial<World>, "llm" | "done"][] = [
  ["a stored key that is only said to be there", { llm: llm("openai") }, {}, "done"],
  ["no key", { llm: llm("openai"), ...NO_SECRETS }, {}, "llm"],
  ["no model", { llm: llm("openai", { model: " " }) }, {}, "llm"],
  ["no provider", { llm: { model: "m" } }, {}, "llm"],
  ["a compatible provider without its API base", { llm: llm("openai_compatible") }, {}, "llm"],
  ["its API base the environment's", { llm: llm("openai_compatible"), envManaged: { endpoint: ENV("https://env") } }, {}, "done"],
  ["a key and a model the environment sets", { llm: { inference_provider: "openai" }, secrets: {}, envManaged: { api_key: { env_name: "K" }, model: ENV("m") } }, {}, "done"],
  ["everything the environment's, with no config", { source: "defaults", llm: llm("openai"), secrets: {}, envManaged: { inference_provider: ENV("openai"), api_key: { env_name: "K" }, model: ENV("m") } }, {}, "done"],
  ["the defaults of no config", { source: "defaults", llm: llm("openai", { endpoint: "https://a" }) }, {}, "llm"],
  ["an Evaluate-only provider", { llm: llm("typesafe") }, {}, "llm"],
  ["a keyless gateway", { llm: llm("magpie"), ...NO_SECRETS }, {}, "done"],
  ["Cloudflare", { llm: llm("cloudflare", { cloudflare_account_id: "a" }), secrets: { cloudflare_api_token: { configured: true } } }, {}, "done"],
  ["Cloudflare without an account", { llm: llm("cloudflare"), secrets: { cloudflare_api_token: { configured: true } } }, {}, "llm"],
  ["Cloudflare without its token", { llm: llm("cloudflare", { cloudflare_account_id: "a" }), ...NO_SECRETS }, {}, "llm"],
  ["Bedrock", { llm: llm("bedrock", { bedrock_region: "r" }), secrets: { bedrock_aws_key: { configured: true }, bedrock_aws_secret: { configured: true } } }, {}, "done"],
  ["Bedrock without a region", { llm: llm("bedrock"), secrets: { bedrock_aws_key: { configured: true }, bedrock_aws_secret: { configured: true } } }, {}, "llm"],
  ["Codex signed in", { llm: llm("openai_codex"), ...NO_SECRETS }, { codex: { status: { logged_in: true } } }, "done"],
  ["Codex signed out", { llm: llm("openai_codex"), ...NO_SECRETS }, { codex: { status: { logged_in: false } } }, "llm"],
  ["Codex on a runtime without its sign-in", { llm: llm("openai_codex"), ...NO_SECRETS }, { fail: { "GET codex": { status: 404, error: "gone" } } }, "llm"],
  ["xAI signed in", { llm: llm("xai_oauth"), ...NO_SECRETS }, { xai: { logged_in: true } }, "done"],
  ["xAI with an unsafe token file", { llm: llm("xai_oauth"), ...NO_SECRETS }, { xai: { logged_in: true, file_mode_ok: false } }, "llm"],
];

for (const [label, agent, rest, where] of MODELS) {
  test(`the model: ${label} ${where === "done" ? "is gone past" : "is stopped at"}`, async () => {
    const { app, world, calls } = await nameStep({ local: agentWorld(agent), ...rest });
    await app.press("id:setup-submit");
    await app.waitFor(`id:setup-stage-${where}`);
    expect(setupStages(app)).toEqual(["user", where]);
    expect(world.writes).toEqual([]);
    // No stored secret is read out for it, and no model is asked.
    expect(calls.some((call) => /reveal|\/test$|\/models$/.test(call.path))).toBe(false);
  });
}

const PERSONAS: [string, Partial<AgentWorld>, "persona" | "soul"][] = [
  ["no persona", { personaExists: false, identity: { name: "", creature: "", vibe: "", emoji: "" } }, "persona"],
  ["a persona without a name", { identity: { name: "  ", creature: "fox", vibe: "", emoji: "" } }, "persona"],
  ["no soul", { soul: "" }, "soul"],
  ["a blank soul", { soul: "\n \n" }, "soul"],
];
for (const [label, agent, where] of PERSONAS) {
  test(`${label} is stopped at`, async () => {
    const { app, world } = await nameStep({ local: agentWorld(agent) });
    await app.press("id:setup-submit");
    await app.waitFor(`id:setup-stage-${where}`);
    expect(setupStages(app)).toEqual(["user", where]);
    expect(world.writes).toEqual([]);
  });
}

test("a soul file that is there and empty, on a runtime from before agent.db, is stopped at", async () => {
  const setup = setupWorld();
  Object.assign(setup.api, {
    "GET /proxy:/persona/identity": { status: 404, body: { error: "not found" } },
    "GET /proxy:/persona/files/identity.yaml": { body: { content: "name: Nova\n" } },
    "GET /proxy:/persona/files/soul.md": { body: { content: "\n" } },
  });
  const { app } = await openConsole({ location: "/e/default/setup/user", api: setup.api, kv: APPEARANCE_DONE });
  await app.waitUntil(() => app.shows("id:setup-submit") && app.enabled("id:setup-submit"));
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-soul");
  // Kept as it is, it is no soul either.
  await app.waitFor("id:setup-soul-spotlight");
  expect(app.enabled("id:setup-submit")).toBe(false);
});

test("a server without names starts its walk at the appearance, and goes past what is set up", async () => {
  const setup = setupWorld({ userName: null, local: without("soul") });
  const { app } = await openConsole({ location: "/e/default/setup/appearance", api: setup.api });
  await app.waitFor("id:setup-stage-appearance");
  expect(app.shows("id:setup-previous")).toBe(false);
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-soul");
  // Previous is the step before it, set up or not, and stays there.
  await app.press("id:setup-previous");
  await app.waitFor("id:setup-stage-persona");
  await app.waitUntil(() => app.value("id:setup-persona-name") === "Nova");
  await app.wait(300);
  expect(app.shows("id:setup-stage-persona")).toBe(true);
});

test("a step opened by its address stays open, set up as it is", async () => {
  for (const stage of ["user", "appearance", "llm", "persona", "soul"]) {
    const { api } = setupWorld();
    const { app } = await openConsole({ location: `/e/default/setup/${stage}`, api, kv: APPEARANCE_DONE });
    await app.waitFor(`id:setup-stage-${stage}`);
    await app.waitUntil(() => app.enabled("id:setup-submit"));
    expect(lastLocation(app)).toBe(`/e/default/setup/${stage}`);
  }
});

test("the next step is decided before anything moves: a late sign-in status is waited for", async () => {
  const { app, calls } = await nameStep({
    local: agentWorld({ llm: llm("openai_codex"), secrets: {} }),
    codex: { status: { logged_in: true } },
    late: { "GET codex": 1200, "GET agent": 300 },
  });
  await app.press("id:setup-submit");
  await app.waitUntil(() => calls.some((call) => call.path === "/auth/codex/status"));
  expect(app.shows("id:setup-stage-user")).toBe(true);
  expect(app.enabled("id:setup-submit")).toBe(false);
  expect(app.enabled("id:setup-user-name")).toBe(false);
  await app.waitFor("id:setup-stage-done");
  expect(setupStages(app)).toEqual(["user", "done"]);
  // One decision, though Next was there to press all along.
  expect(calls.filter((call) => call.path === "/auth/codex/status")).toHaveLength(1);
});

test("values that cannot be read block Next with the reason and a retry, after the step itself is saved", async () => {
  const { app, world } = await nameStep({ fail: { "GET agent": { status: 500, error: "config unreadable" } } });
  await app.clear("id:setup-user-name");
  await app.type("id:setup-user-name", "Ming");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-error >> text:config unreadable");
  expect(app.shows("id:setup-stage-user")).toBe(true);
  expect(world.userName).toBe("Ming");
  // Still failing: still here.
  await app.press("id:setup-next-retry");
  await app.waitUntil(() => app.shows("id:setup-next-retry") && app.enabled("id:setup-next-retry"));
  expect(app.shows("id:setup-stage-user")).toBe(true);
  world.fail = { "GET codex": { status: 500, error: "auth down" } };
  world.agents.ep_console_local.llm = llm("openai_codex");
  await app.press("id:setup-next-retry");
  await app.waitFor("id:setup-error >> text:auth down");
  expect(app.shows("id:setup-stage-user")).toBe(true);
  world.fail = {};
  world.codex = { logged_in: true };
  await app.press("id:setup-next-retry");
  await app.waitFor("id:setup-stage-done");
  // The name was saved once.
  expect(world.writes.map((write) => write.what)).toEqual(["PUT name"]);
});

test("leaving while the next step is decided is not undone by the decision", async () => {
  const { app } = await nameStep({ late: { "GET agent": 900 } }, { location: "/e/default/setup/user" });
  await app.press("id:setup-submit");
  await app.host.send("morph.pop", { location: "/e/default/chat" });
  await app.waitUntil(() => app.shows("id:nav-todo") && !app.shows("id:setup-page"));
  const at = lastLocation(app);
  await app.wait(1200);
  expect(app.shows("id:setup-page")).toBe(false);
  expect(lastLocation(app)).toBe(at);
});

test("two agents: what is set up on the one says nothing of the other", async () => {
  const setup = setupWorld({ remote: without("persona") });
  const remote = await openConsole({ location: `/e/${REMOTE_REF}/setup/user`, api: setup.api, kv: APPEARANCE_DONE });
  await remote.app.waitUntil(() => remote.app.shows("id:setup-submit") && remote.app.enabled("id:setup-submit"));
  await remote.app.press("id:setup-submit");
  await remote.app.waitFor("id:setup-stage-persona");
  expect(lastLocation(remote.app)).toBe(`/e/${REMOTE_REF}/setup/persona`);
  // Every value it was decided by was this agent's own (the console's setup state is asked of its own).
  const reads = remote.calls.filter((call) => call.path.endsWith("/settings/agent") || call.uri === "/settings/agent");
  expect(reads.map((call) => call.endpoint)).toEqual([REMOTE_REF]);
});

test("a repair is not gone past because its file is there: it saves and comes back", async () => {
  const setup = setupWorld();
  const { app } = await openConsole({ location: "/e/default/setup/soul?repair=soul", api: setup.api, kv: APPEARANCE_DONE });
  await app.waitFor("id:setup-stage-soul");
  await app.waitUntil(() => app.enabled("id:setup-soul-cat"));
  expect(app.shows("id:setup-previous")).toBe(false);
  await app.press("id:setup-soul-cat");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(setup.world.writes.map((write) => write.what)).toEqual(["PUT persona"]);
});

for (const locale of ["en", "zh", "ja"]) {
  test(`Previous and Next are these words on every step (${locale})`, async () => {
    const { api } = setupWorld();
    const { app } = await openConsole({ location: "/e/default/setup/soul", api, kv: { ...APPEARANCE_DONE, "quail-language": locale } });
    for (const stage of ["soul", "persona", "llm", "appearance"]) {
      await app.waitFor(`id:setup-stage-${stage}`);
      await app.waitFor("id:setup-actions >> text:Previous");
      await app.waitFor("id:setup-submit >> text:Next");
      await app.press("id:setup-previous");
    }
    await app.waitFor("id:setup-stage-user");
    expect(app.shows("id:setup-previous")).toBe(false);
    await app.waitFor("id:setup-submit >> text:Next");
  });
}
