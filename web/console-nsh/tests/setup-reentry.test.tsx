// Setup opened again from Settings, on an agent that is set up already: the entry in General, the
// steps with their saved values, what continuing and leaving write (nothing but a changed step),
// which agent it is all for, and the guards that still hold.
import { expect, test } from "nsh/test";
import type { ApiHandler, ApiRequest } from "./harness";
import { continueAppearance, localEndpoint, openConsole } from "./harness";
import { agentWorld, APPEARANCE_DONE, REMOTE_REF, setupStages, setupWorld } from "./setupStub";

/** The last location the app wrote to the address bar. */
function lastLocation(app: { host: { calls(): { name: string; data: any }[] } }) {
  const writes = app.host.calls().filter((call) => call.name === "morph.history");
  return String(writes.at(-1)?.data?.url || "");
}

type Identity = { name: string; creature: string; vibe: string; emoji: string };

interface AgentState {
  llm: Record<string, string>;
  /** Fields the environment sets: the form shows them, and never sends them. */
  envManaged: Record<string, unknown>;
  identity: Identity;
  soul: string;
  llmPuts: any[];
  identityPuts: any[];
  revision: number;
}

function agent(overrides: Partial<AgentState> = {}): AgentState {
  return {
    llm: { inference_provider: "openai_compatible", provider: "openai", endpoint: "https://api.example.com/v1", model: "saved-model", reasoning_effort: "high" },
    envManaged: {},
    identity: { name: "Nova", creature: "fox", vibe: "calm", emoji: "🦊" },
    soul: "# Soul\n\nMy own words.",
    llmPuts: [],
    identityPuts: [],
    revision: 1,
    ...overrides,
  };
}

/** What /settings/agent answers: the saved model, its key only as "configured", never its value. */
function settingsBody(state: AgentState) {
  return {
    config_source: "config",
    config_revision: `rev-${state.revision}`,
    llm: { ...state.llm },
    tools: { bash: { enabled: false } },
    env_managed: { llm: state.envManaged },
    secret_fields: { llm: { api_key: { configured: true, editable: true, source: "os" } } },
  };
}

function settingsRoutes(prefix: string, state: AgentState): Record<string, ApiHandler> {
  return {
    [`GET ${prefix}/settings/agent`]: () => ({ body: settingsBody(state) }),
    [`PUT ${prefix}/settings/agent`]: (request: ApiRequest) => {
      state.llmPuts.push(request.json);
      Object.assign(state.llm, request.json?.llm || {});
      state.revision += 1;
      return { body: settingsBody(state) };
    },
  };
}

/** A console whose local agent (and, with `remote`, a second one) is set up, each with its own values. */
function readyConsole(options: { local?: AgentState; remote?: AgentState; extra?: Record<string, ApiHandler> } = {}) {
  const local = options.local ?? agent();
  const remote = options.remote;
  const of = (request: ApiRequest) => (request.endpoint === REMOTE_REF && remote ? remote : local);
  const identityBody = (state: AgentState) => ({
    exists: true,
    identity: { ...state.identity, name_alts: [], soul: state.soul, extra: {} },
  });
  const api: Record<string, ApiHandler> = {
    "GET /endpoints": {
      body: {
        items: [
          localEndpoint(),
          ...(remote ? [localEndpoint({ endpoint_ref: REMOTE_REF, name: "Remote", agent_name: "Remote", url: "https://remote.example", instance_id: "remote" })] : []),
        ],
      },
    },
    ...settingsRoutes("", local),
    ...(remote ? settingsRoutes("/proxy:", remote) : {}),
    "GET /proxy:/persona/identity": (request: ApiRequest) => ({ body: identityBody(of(request)) }),
    "PUT /proxy:/persona/identity": (request: ApiRequest) => {
      const state = of(request);
      const body = request.json || {};
      state.identityPuts.push(body);
      for (const key of ["name", "creature", "vibe", "emoji"] as const) {
        if (typeof body[key] === "string") state.identity[key] = body[key];
      }
      if (typeof body.soul === "string") state.soul = body.soul.trim();
      return { body: identityBody(state) };
    },
    "GET /proxy/download:/persona/profile_image": { status: 404, body: { error: "not found" } },
    ...(options.extra || {}),
  };
  return { local, remote, api };
}

/** The requests that could change something an agent keeps (the session's own are not such). */
function changing(calls: ApiRequest[]) {
  return calls.filter(
    (call) => call.method.toUpperCase() !== "GET" && !call.path.startsWith("/auth/") && call.path !== "/stream/ticket",
  );
}

function writes(calls: ApiRequest[]) {
  return changing(calls).map((call) => `${call.method.toUpperCase()} ${call.uri ?? call.path}`);
}

test("Settings offers Setup for a set-up agent: the appearance, then the model step with what is saved", async () => {
  const { api } = readyConsole();
  const { app, calls } = await openConsole({ location: "/e/default/settings/general", api });
  await app.waitFor("id:settings-setup");
  await app.waitFor("text:Run Setup again");
  await app.waitUntil(() => app.enabled("id:settings-setup-open"));
  await app.press("id:settings-setup-open");

  // The first step, editable: not the Done page a set-up agent's bare /setup shows.
  await app.waitFor("id:setup-stage-appearance");
  expect(lastLocation(app)).toBe("/e/default/setup/appearance?reentry=device");
  await continueAppearance(app);
  await app.waitFor("id:setup-stage-llm");
  expect(lastLocation(app)).toBe("/e/default/setup/llm?reentry=device");
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  expect(app.value("id:setup-endpoint")).toBe("https://api.example.com/v1");
  // The stored key is not asked for again: the step can go on as it is.
  await app.waitUntil(() => app.enabled("id:setup-submit"));

  // Back goes to the same agent's settings, and nothing was written on the way in or out.
  await app.press("id:setup-back-to-settings");
  await app.waitFor("id:settings-general");
  expect(lastLocation(app)).toBe("/e/default/settings/general");
  expect(writes(calls)).toEqual([]);
});

test("continuing through every step unchanged writes nothing and ends in the console", async () => {
  const { local, api } = readyConsole();
  const { app, calls } = await openConsole({ location: "/e/default/setup/llm?reentry=settings", api });
  await app.waitFor("id:setup-stage-llm");
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  await app.press("id:setup-submit");

  await app.waitFor("id:setup-stage-voice");
  expect(lastLocation(app)).toBe("/e/default/setup/voice?reentry=settings");
  await app.waitFor("id:setup-submit >> text:Skip");
  await app.press("id:setup-submit");

  // The saved persona and custom soul show as chosen, and Next goes on with them: no preset replaces it.
  await app.waitFor("id:setup-stage-persona");
  expect(lastLocation(app)).toBe("/e/default/setup/persona?reentry=settings");
  await app.waitUntil(() => app.value("id:setup-persona-name") === "Nova");
  await app.waitFor("id:setup-soul >> text:Keep current soul.md");
  await app.waitFor("id:setup-submit >> text:Next");
  await app.press("id:setup-submit");

  await app.waitFor("id:setup-stage-done");
  expect(lastLocation(app)).toBe("/e/default/setup/done?reentry=settings");
  expect(app.shows("id:setup-back-to-settings")).toBe(true);
  await app.press("id:setup-enter-chat");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/default/chat"));

  expect(writes(calls)).toEqual([]);
  expect(local.llm.model).toBe("saved-model");
  expect(local.identity.name).toBe("Nova");
  expect(local.soul).toBe("# Soul\n\nMy own words.");
});

test("a reload stays in the reopened step; without the mark a set-up agent's setup is Done", async () => {
  const { api } = readyConsole();
  // Reloaded midway: the same step, the saved persona, the way back.
  const midway = await openConsole({ location: "/e/default/setup/persona?reentry=settings", api });
  await midway.app.waitFor("id:setup-stage-persona");
  await midway.app.waitUntil(() => midway.app.value("id:setup-persona-name") === "Nova");
  expect(midway.app.shows("id:setup-back-to-settings")).toBe(true);
  expect(lastLocation(midway.app)).toBe("/e/default/setup/persona?reentry=settings");
  // Previous goes back a step and stays in the reopened setup.
  await midway.app.press("id:setup-previous");
  await midway.app.waitFor("id:setup-stage-voice");
  expect(lastLocation(midway.app)).toBe("/e/default/setup/voice?reentry=settings");
  expect(writes(midway.calls)).toEqual([]);

  // The bare address with the mark starts at the first step.
  const bare = await openConsole({ location: "/e/default/setup?reentry=settings", api });
  await bare.app.waitFor("id:setup-stage-appearance");
  expect(lastLocation(bare.app)).toBe("/e/default/setup/appearance?reentry=settings");

  // Without it nothing changed: Done, and no way "back" to a Settings it was not opened from.
  const plain = await openConsole({ location: "/e/default/setup", api });
  await plain.app.waitFor("id:setup-stage-done");
  expect(lastLocation(plain.app)).toBe("/e/default/setup/done");
  expect(plain.app.shows("id:setup-back-to-settings")).toBe(false);
});

test("one changed field saves that step only: the key stays out, and leaving later keeps the save", async () => {
  const { local, api } = readyConsole({
    local: agent({ envManaged: { endpoint: { env_name: "MISTER_MORPH_LLM_ENDPOINT", value: "https://env.example/v1", raw_value: "https://env.example/v1" } } }),
  });
  const { app, calls } = await openConsole({ location: "/e/default/setup/llm?reentry=settings", api });
  await app.waitFor("id:setup-stage-llm");
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  await app.clear("id:setup-model");
  await app.type("id:setup-model", "new-model");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-voice");

  expect(local.llmPuts).toHaveLength(1);
  const sent = local.llmPuts[0];
  expect(sent.config_revision).toBe("rev-1");
  expect(sent.llm.model).toBe("new-model");
  // The stored key was not typed again: it is left out, not sent blank or as a mask.
  expect("api_key" in sent.llm).toBe(false);
  // What the environment sets is not written to the config.
  expect("endpoint" in sent.llm).toBe(false);
  // Settings the step does not show go back as they were loaded.
  expect("reasoning_effort" in sent.llm).toBe(false);
  expect(sent.tools.bash).toEqual({ enabled: false });
  // No plaintext key came with the settings, and none went to the address.
  expect(JSON.stringify(calls.map((call) => call.url))).not.toContain("sk-");

  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-persona");

  // An edit that is not continued from is not saved; the model saved above stays.
  await app.waitUntil(() => app.value("id:setup-persona-name") === "Nova");
  await app.clear("id:setup-persona-name");
  await app.type("id:setup-persona-name", "Dropped");
  await app.press("id:setup-back-to-settings");
  await app.waitFor("id:settings-agent");
  expect(writes(calls)).toEqual(["PUT /settings/agent"]);
  expect(local.identity.name).toBe("Nova");
  expect(local.llm.model).toBe("new-model");
});

test("with two agents, the reopened setup reads and saves the one Settings was open for", async () => {
  const { local, remote, api } = readyConsole({
    remote: agent({
      llm: { inference_provider: "openai_compatible", provider: "openai", endpoint: "https://remote.example/v1", model: "remote-model" },
      identity: { name: "Rhea", creature: "owl", vibe: "dry", emoji: "🦉" },
      soul: "# Remote soul",
    }),
  });
  const { app, calls } = await openConsole({ location: `/e/${REMOTE_REF}/settings/general`, api });
  await app.waitFor("id:settings-setup");
  await app.waitUntil(() => app.enabled("id:settings-setup-open"));
  await app.press("id:settings-setup-open");
  await continueAppearance(app);
  await app.waitFor("id:setup-stage-llm");
  expect(lastLocation(app)).toBe(`/e/${REMOTE_REF}/setup/llm?reentry=device`);
  await app.waitUntil(() => app.value("id:setup-model") === "remote-model");

  await app.clear("id:setup-model");
  await app.type("id:setup-model", "remote-next");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-voice");
  expect(lastLocation(app)).toBe(`/e/${REMOTE_REF}/setup/voice?reentry=device`);
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-persona");
  expect(lastLocation(app)).toBe(`/e/${REMOTE_REF}/setup/persona?reentry=device`);
  await app.waitUntil(() => app.value("id:setup-persona-name") === "Rhea");
  await app.clear("id:setup-persona-name");
  await app.type("id:setup-persona-name", "Rhea II");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");

  expect(remote!.llm.model).toBe("remote-next");
  expect(remote!.identity.name).toBe("Rhea II");
  // The local agent was neither read for the form nor written.
  expect(local.llmPuts).toEqual([]);
  expect(local.identityPuts).toEqual([]);
  expect(local.llm.model).toBe("saved-model");
  expect(local.identity.name).toBe("Nova");
  expect(changing(calls).map((call) => call.endpoint)).toEqual([REMOTE_REF, REMOTE_REF]);

  // Back goes to the same agent's settings.
  await app.press("id:setup-back-to-settings");
  await app.waitFor("id:settings-general");
  expect(lastLocation(app)).toBe(`/e/${REMOTE_REF}/settings/general`);
});

test("a step whose saved values did not load cannot be saved until a retry reads them", async () => {
  let failing = true;
  const state = agent();
  const { api } = readyConsole({
    local: state,
    extra: {
      "GET /settings/agent": () => (failing ? { status: 500, body: { error: "config unreadable" } } : { body: settingsBody(state) }),
    },
  });
  const { app, calls } = await openConsole({ location: "/e/default/setup/llm?reentry=settings", api });
  await app.waitFor("id:setup-error >> text:config unreadable");
  // Nothing can be filled in or saved: it would replace settings nobody has seen.
  for (const id of ["setup-endpoint", "setup-api-key-input", "setup-model"]) expect([id, app.enabled(`id:${id}`)]).toEqual([id, false]);
  for (const id of ["setup-provider-trigger", "setup-test-connection", "setup-submit"]) expect([id, app.enabled(`id:${id}`)]).toEqual([id, false]);
  expect(writes(calls)).toEqual([]);

  failing = false;
  await app.press("id:setup-load-retry");
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  expect(app.shows("id:setup-load-retry")).toBe(false);
  expect(app.shows("id:setup-error")).toBe(false);
  await app.waitUntil(() => app.enabled("id:setup-submit"));
  expect(state.llmPuts).toEqual([]);
});

test("a persona that did not load cannot be saved over, including its soul trigger", async () => {
  const { local, api } = readyConsole({
    extra: { "GET /proxy:/persona/identity": { status: 500, body: { error: "agent.db is locked" } } },
  });
  const persona = await openConsole({ location: "/e/default/setup/persona?reentry=settings", api });
  await persona.app.waitFor("id:setup-error >> text:agent.db is locked");
  for (const id of ["setup-soul-row", "setup-persona-name", "setup-persona-vibe", "setup-persona-random", "setup-submit"]) {
    expect([id, persona.app.enabled(`id:${id}`)]).toEqual([id, false]);
  }
  expect(local.identityPuts).toEqual([]);
});

test("a failed save says why, stays on the step, and can be tried again", async () => {
  let failing = true;
  const state = agent();
  const { api } = readyConsole({
    local: state,
    extra: {
      "PUT /settings/agent": (request: ApiRequest) => {
        if (failing) return { status: 500, body: { error: "disk full" } };
        state.llmPuts.push(request.json);
        Object.assign(state.llm, request.json?.llm || {});
        return { body: settingsBody(state) };
      },
    },
  });
  const { app } = await openConsole({ location: "/e/default/setup/llm?reentry=settings", api });
  await app.waitFor("id:setup-stage-llm");
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  await app.clear("id:setup-model");
  await app.type("id:setup-model", "new-model");
  await app.press("id:setup-submit");
  await app.waitFor("text:disk full");
  expect(app.shows("id:setup-stage-llm")).toBe(true);
  expect(app.value("id:setup-model")).toBe("new-model");
  expect(state.llm.model).toBe("saved-model");

  failing = false;
  await app.waitUntil(() => app.enabled("id:setup-submit"));
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-voice");
  expect(state.llm.model).toBe("new-model");
});

test("an agent whose settings are read-only has the Setup row, disabled, with the reason", async () => {
  const state = agent();
  const { api } = readyConsole({
    local: state,
    extra: {
      "GET /settings/agent": () => ({ body: { ...settingsBody(state), read_only: true, read_only_reason: "Managed by the host." } }),
    },
  });
  const { app } = await openConsole({ location: "/e/default/settings/general", api });
  await app.waitFor("id:settings-setup");
  await app.waitFor("id:settings-setup-blocked >> text:Managed by the host.");
  expect(app.enabled("id:settings-setup-open")).toBe(false);
});

test("the reopened setup keeps the guards: a session, an agent that is there, and repairs first", async () => {
  // No session: the login page, which comes back to the same step afterwards.
  const { api } = readyConsole();
  const locked = await openConsole({ location: "/e/default/setup/llm?reentry=settings", api, password: true });
  await locked.app.waitUntil(() => lastLocation(locked.app).startsWith("/login"));
  expect(lastLocation(locked.app)).toBe(`/login?redirect=${encodeURIComponent("/e/default/setup/llm?reentry=settings")}`);

  // An agent that is not there: the overview, not another agent's setup.
  const gone = await openConsole({ location: "/e/ep_gone/setup/llm?reentry=settings", api });
  await gone.app.waitUntil(() => lastLocation(gone.app).startsWith("/overview"));
  expect(gone.app.shows("id:setup-page")).toBe(false);

  // A broken file blocks it as it blocks every page: troubleshooting comes first.
  const broken = readyConsole({
    extra: {
      "GET /setup/integrity": {
        body: { items: [{ key: "identity", code: "identity_invalid", name: "identity.yaml", path: "/state/identity.yaml", error: "bad yaml", stage: "persona", status: "malformed" }] },
      },
    },
  });
  const repair = await openConsole({ location: "/e/default/setup/llm?reentry=settings", api: broken.api });
  await repair.app.waitFor("id:repair-page");
  expect(lastLocation(repair.app).startsWith("/e/default/troubleshooting")).toBe(true);
});

test("an agent that is not set up yet takes the first-run steps, mark or no mark", async () => {
  const state = agent();
  const { api } = readyConsole({
    local: state,
    extra: {
      "GET /proxy:/persona/identity": { body: { exists: false, identity: { name: "", creature: "", vibe: "", emoji: "", name_alts: [], soul: "", extra: {} } } },
    },
  });
  const { app } = await openConsole({ location: "/e/default/setup?reentry=settings", api });
  // The step it still needs, not the first one.
  await app.waitFor("id:setup-stage-persona");
  expect(app.enabled("id:setup-submit")).toBe(false);
});

for (const width of [360, 390]) {
  test(`on a ${width}pt phone the reopened setup shows the way back, and it returns to the agent's settings`, async () => {
    const { api } = readyConsole();
    const { app, calls } = await openConsole({ location: "/e/default/setup/llm?reentry=settings", api, platform: "android", width });
    await app.waitFor("id:setup-stage-llm");
    await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
    // A round icon button named by its label, above the panel, with no copy of its own.
    expect(app.count("id:setup-reentry >> label:Back to Settings")).toBe(1);
    expect(app.count("id:setup-back-to-settings")).toBe(1);
    expect(app.count("id:setup-stage-llm >> id:setup-back-to-settings")).toBe(0);
    expect(app.count("text:Back to Settings")).toBe(0);
    expect(app.texts().join("\n").includes("Your saved settings are shown")).toBe(false);
    await app.press("id:setup-back-to-settings");
    await app.waitFor("id:settings-agent");
    expect(writes(calls)).toEqual([]);
  });
}

for (const [locale, label, row] of [
  ["zh", "返回设置", "重新运行 Setup"],
  ["ja", "設定に戻る", "Setup をもう一度実行"],
] as const) {
  test(`the Settings row and the way back are translated (${locale})`, async () => {
    const { api } = readyConsole();
    const { app } = await openConsole({ location: "/e/default/settings/general", api, kv: { "quail-language": locale } });
    await app.waitFor(`text:${row}`);
    await app.waitUntil(() => app.enabled("id:settings-setup-open"));
    await app.press("id:settings-setup-open");
    await app.waitFor("id:setup-stage-appearance");
    await app.waitFor(`id:setup-reentry >> label:${label}`);
    expect(app.count(`text:${label}`)).toBe(0);
  });
}

/* ---------- the model follows the provider ---------- */

/** A set-up agent with a record of the models last set per provider, and a list for the models route. */
function modelConsole(lastModels: Record<string, string>, models: string[], extra: Record<string, ApiHandler> = {}) {
  const local = agent();
  return readyConsole({
    local,
    extra: {
      "GET /settings/agent": () => ({ body: { ...settingsBody(local), llm_last_models: lastModels } }),
      "POST /settings/agent/models": { body: { items: models, models: models.map((id) => ({ id })) } },
      ...extra,
    },
  });
}

/** Opens the model step with its saved values and picks `title` from the provider dialog's `tab`. */
async function pickProvider(app: Awaited<ReturnType<typeof openConsole>>["app"], tab: string, title: string) {
  await app.press("id:setup-provider-trigger");
  await app.waitFor("id:inference-provider-dialog");
  await app.press(`role:tab[${tab}]`);
  await app.press(`id:inference-provider-dialog >> label:${title}`);
  await app.waitFor("id:inference-provider-dialog", { state: "gone" });
}

const MODEL_STEP = "/e/default/setup/llm?reentry=settings";

test("another provider takes the model last set for it, when its list still has it", async () => {
  const { api } = modelConsole({ openai: "gpt-old" }, ["gpt-6.2-sol", "gpt-old"]);
  const { app, calls } = await openConsole({ location: MODEL_STEP, api });
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  await pickProvider(app, "API Access", "OpenAI");
  await app.waitUntil(() => app.value("id:setup-model") === "gpt-old");
  await app.waitUntil(() => calls.some((call) => call.path === "/settings/agent/models"));
  await app.wait(300);
  expect(app.value("id:setup-model")).toBe("gpt-old");
  expect(app.count("id:model-missing-dialog")).toBe(0);
});

test("a remembered model that is gone from the provider's list is reported, with its replacement one press away", async () => {
  const { api } = modelConsole({ openai: "gpt-gone" }, ["gpt-6.2-sol", "gpt-x"]);
  const { app } = await openConsole({ location: MODEL_STEP, api });
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  await pickProvider(app, "API Access", "OpenAI");
  await app.waitFor("id:model-missing-dialog");
  expect(app.shows("id:model-missing-dialog >> text:OpenAI no longer lists gpt-gone, the model last used with it.")).toBe(true);
  // Until then the field keeps the remembered model.
  expect(app.value("id:setup-model")).toBe("gpt-gone");
  await app.press("id:model-missing-dialog >> text:Use gpt-6.2-sol");
  await app.waitFor("id:model-missing-dialog", { state: "gone" });
  expect(app.value("id:setup-model")).toBe("gpt-6.2-sol");
});

test("a provider nobody set a model for takes its default; one without a default is left to the user", async () => {
  // The list has the default: it stays.
  const listed = modelConsole({}, ["claude-sonnet-5-5", "claude-x"]);
  const first = await openConsole({ location: MODEL_STEP, api: listed.api });
  await first.app.waitUntil(() => first.app.value("id:setup-model") === "saved-model");
  await pickProvider(first.app, "API Access", "Claude AI");
  await first.app.waitUntil(() => first.app.value("id:setup-model") === "claude-sonnet-5-5");
  // This account's list does not have it: the field is left empty, with no notice.
  const unlisted = modelConsole({}, ["claude-x"]);
  const second = await openConsole({ location: MODEL_STEP, api: unlisted.api });
  await second.app.waitUntil(() => second.app.value("id:setup-model") === "saved-model");
  await pickProvider(second.app, "API Access", "Claude AI");
  await second.app.waitUntil(() => second.app.value("id:setup-model") === "");
  expect(second.app.count("id:model-missing-dialog")).toBe(0);
  // No default known for OpenRouter: the other provider's model does not stay.
  const none = modelConsole({}, ["a/b"]);
  const third = await openConsole({ location: MODEL_STEP, api: none.api });
  await third.app.waitUntil(() => third.app.value("id:setup-model") === "saved-model");
  await pickProvider(third.app, "API Access", "OpenRouter");
  await third.app.waitUntil(() => third.app.value("id:setup-model") === "");
});

test("a provider that lists no models takes its remembered model unchecked", async () => {
  const { api } = modelConsole({ xai_oauth: "grok-mine" }, ["never-asked"]);
  const { app, calls } = await openConsole({ location: MODEL_STEP, api });
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  await pickProvider(app, "Account Sign-in", "xAI Grok OAuth");
  await app.waitUntil(() => app.value("id:setup-model") === "grok-mine");
  await app.wait(300);
  expect(calls.some((call) => call.path === "/settings/agent/models")).toBe(false);
});

test("Codex signs in with the account: no API base or key, and its model is its own list's first", async () => {
  const { api } = modelConsole({}, ["gpt-first", "gpt-second"], {
    "GET /auth/codex/status": { body: { logged_in: true, access_token_present: true, refresh_token_present: true } },
  });
  const { app, calls } = await openConsole({ location: MODEL_STEP, api });
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model");
  expect(app.shows("id:setup-endpoint")).toBe(true);
  await pickProvider(app, "Account Sign-in", "OpenAI Codex");
  await app.waitUntil(() => app.value("id:setup-model") === "gpt-first");
  expect(app.count("id:setup-endpoint")).toBe(0);
  expect(app.count("id:setup-api-key-input")).toBe(0);
  const request = calls.find((call) => call.path === "/settings/agent/models");
  expect(request?.json?.inference_provider).toBe("openai_codex");
  expect(request?.json?.endpoint).toBe("");
  expect(request?.json?.api_key).toBe("");
});

/* ---------- the walk, from General ---------- */

for (const userName of ["Lyra", null]) {
  test(`General's Setup walks every step in order though all is set up, and back (${userName === null ? "a server without names" : "with the name"})`, async () => {
    const { api, world } = setupWorld({ userName });
    const { app } = await openConsole({ location: "/e/default/settings/general", api, kv: APPEARANCE_DONE });
    await app.waitUntil(() => app.shows("id:settings-setup-open") && app.enabled("id:settings-setup-open"));
    await app.press("id:settings-setup-open");
    const order = [...(userName === null ? [] : ["user"]), "appearance", "llm", "voice", "persona"];
    for (const [at, stage] of order.entries()) {
      await app.waitFor(`id:setup-stage-${stage}`);
      expect(lastLocation(app)).toBe(`/e/default/setup/${stage}?reentry=device`);
      await app.waitUntil(() => app.enabled("id:setup-submit"));
      expect(app.shows("id:setup-previous")).toBe(at > 0);
      await app.waitFor(`id:setup-submit >> text:${stage === "voice" ? "Skip" : "Next"}`);
      await app.press("id:setup-submit");
    }
    await app.waitFor("id:setup-stage-done");
    expect(setupStages(app)).toEqual([...order, "done"]);
    expect(lastLocation(app)).toBe("/e/default/setup/done?reentry=device");
    for (const stage of order) expect([stage, app.shows(`id:setup-done-edit-${stage}`)]).toEqual([stage, true]);
    await app.press("id:setup-back-to-settings");
    await app.waitFor("id:settings-general");
    expect(lastLocation(app)).toBe("/e/default/settings/general");
    expect(world.writes).toEqual([]);
  });
}

test("a walk reloaded midway goes on step by step, and Previous goes back step by step", async () => {
  const { api, world } = setupWorld();
  const { app } = await openConsole({ location: "/e/default/setup/llm?reentry=device", api, kv: APPEARANCE_DONE });
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model" && app.enabled("id:setup-submit"));
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-voice");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-persona");
  for (const stage of ["voice", "llm", "appearance", "user"]) {
    await app.press("id:setup-previous");
    await app.waitFor(`id:setup-stage-${stage}`);
    expect(lastLocation(app)).toBe(`/e/default/setup/${stage}?reentry=device`);
  }
  expect(app.shows("id:setup-previous")).toBe(false);
  expect(world.writes).toEqual([]);
});

test("a walk does not read ahead: a step that cannot be read stops only itself, a save that fails stays", async () => {
  const { api, world } = setupWorld({ fail: { "GET persona": { status: 500, error: "agent.db is locked" }, "PUT agent": { status: 500, error: "disk full" } } });
  const { app } = await openConsole({ location: "/e/default/setup/llm?reentry=device", api, kv: APPEARANCE_DONE });
  await app.waitUntil(() => app.value("id:setup-model") === "saved-model" && app.enabled("id:setup-submit"));
  await app.clear("id:setup-model");
  await app.type("id:setup-model", "next-model");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-error >> text:disk full");
  expect(app.value("id:setup-model")).toBe("next-model");
  expect(lastLocation(app)).toBe("/e/default/setup/llm?reentry=device");
  delete world.fail["PUT agent"];
  await app.waitUntil(() => app.enabled("id:setup-submit"));
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-voice");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-persona");
  await app.waitFor("id:setup-error >> text:agent.db is locked");
  expect(app.enabled("id:setup-submit")).toBe(false);
  world.fail = {};
  await app.press("id:setup-load-retry");
  await app.waitUntil(() => app.value("id:setup-persona-name") === "Nova" && app.enabled("id:setup-submit"));
  expect(world.agents.ep_console_local.llm.model).toBe("next-model");
});

test("the earlier entry's links still walk step by step and go back to Models; any other mark is none", async () => {
  const { api } = setupWorld();
  const legacy = await openConsole({ location: "/e/default/setup/llm?reentry=settings", api, kv: APPEARANCE_DONE });
  await legacy.app.waitUntil(() => legacy.app.shows("id:setup-submit") && legacy.app.enabled("id:setup-submit"));
  await legacy.app.press("id:setup-submit");
  await legacy.app.waitFor("id:setup-stage-voice");
  await legacy.app.press("id:setup-back-to-settings");
  await legacy.app.waitFor("id:settings-agent");
  expect(lastLocation(legacy.app)).toBe("/e/default/settings/agent");
  for (const mark of ["https%3A%2F%2Fevil.test", "%2Fe%2Fdefault%2Fchat", "constructor", "__proto__"]) {
    const { app } = await openConsole({ location: `/e/default/setup/llm?reentry=${mark}`, api, kv: APPEARANCE_DONE });
    await app.waitFor("id:setup-stage-llm");
    expect(app.shows("id:setup-back-to-settings")).toBe(false);
    await app.waitUntil(() => app.enabled("id:setup-submit"));
    await app.press("id:setup-submit");
    await app.waitFor("id:setup-stage-done");
    expect(app.shows("id:setup-back-to-settings")).toBe(false);
  }
});

test("Models has no Setup entry; the settings search finds it in General", async () => {
  const { api } = setupWorld();
  const { app } = await openConsole({ location: "/e/default/settings/agent", api });
  await app.waitFor("id:settings-agent");
  await app.waitFor("id:settings-llm-form");
  expect(app.count("id:settings-setup")).toBe(0);
  await app.press("id:settings-section-general");
  await app.waitFor("id:settings-setup");
  expect(app.count("id:settings-setup")).toBe(1);
  // With the other preferences of the device: after the font size, before the session.
  const texts = app.texts();
  const at = (text: string) => texts.indexOf(text);
  expect(at("Font size")).toBeLessThan(at("Run Setup again"));
  expect(at("Run Setup again")).toBeLessThan(at("Session"));
});

test("General's entry waits for the agent's settings, and says when they cannot be read", async () => {
  const { api, world } = setupWorld({ late: { "GET agent": 800 }, fail: { "GET agent": { status: 500, error: "config unreadable" } } });
  const { app, calls } = await openConsole({ location: "/e/default/settings/general", api });
  await app.waitFor("id:settings-setup-open");
  expect(app.enabled("id:settings-setup-open")).toBe(false);
  await app.waitFor("id:settings-setup-blocked >> text:config unreadable");
  // Said in its row alone, not as a notice over the device's settings.
  expect(app.texts().filter((text) => text === "config unreadable")).toHaveLength(1);
  expect(app.shows("id:settings-setup-open")).toBe(false);
  world.fail = {};
  await app.press("id:settings-setup-retry");
  await app.waitUntil(() => app.shows("id:settings-setup-open") && app.enabled("id:settings-setup-open"));
  expect(writes(calls)).toEqual([]);
});

test("General asks for no sign-in of an account provider, and neither does the walk past its step", async () => {
  const { api, world } = setupWorld({
    local: agentWorld({ llm: { inference_provider: "openai_codex", model: "m" }, secrets: {} }),
    codex: { logged_in: true, refresh_token_present: true, access_token_present: true, access_token_expired: true },
  });
  const { app, calls } = await openConsole({ location: "/e/default/settings/general", api, kv: APPEARANCE_DONE });
  await app.waitUntil(() => app.shows("id:settings-setup-open") && app.enabled("id:settings-setup-open"));
  expect(calls.some((call) => call.path.startsWith("/auth/codex"))).toBe(false);
  // The ordinary walk looks the status up, and refreshes nothing for it.
  const walk = await openConsole({ location: "/e/default/setup/appearance", api, kv: APPEARANCE_DONE });
  await walk.app.waitFor("id:setup-stage-appearance");
  await walk.app.press("id:setup-submit");
  await walk.app.waitFor("id:setup-stage-done");
  expect(world.writes).toEqual([]);
});

test("an agent without settings routes has General's entry disabled, with the reason", async () => {
  const { api } = setupWorld({ remote: agentWorld(), fail: {} });
  const { app } = await openConsole({
    location: `/e/${REMOTE_REF}/settings/general`,
    api: { ...api, "GET /proxy:/settings/agent": { status: 404, body: { error: "not found" } } },
  });
  await app.waitFor("id:settings-setup-blocked");
  expect(app.enabled("id:settings-setup-open")).toBe(false);
});

for (const platform of ["android", "ios"] as const) {
  test(`on a phone (${platform}) General's entry opens the walk, and Back to Settings returns to General`, async () => {
    const { api } = setupWorld();
    const { app } = await openConsole({ location: "/e/default/settings/general", api, platform, width: 360 });
    await app.waitUntil(() => app.count("id:settings-setup-open") > 0 && app.enabled("id:settings-setup-open"));
    await app.press("id:settings-setup-open");
    await app.waitFor("id:setup-stage-user");
    await app.press("id:setup-back-to-settings");
    await app.waitFor("id:settings-general");
  });
}
