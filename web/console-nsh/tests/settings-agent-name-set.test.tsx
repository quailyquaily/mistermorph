// The agent name set, on the Persona page below the persona: saved by the page's save bar through
// /settings/agent on its own (tools.agent_name_set, and none of the tool switches), kept across a
// reload, the scientists for an unknown stored value, the draft kept when a save fails, and hidden
// for a runtime that does not report one. The Tools page has it no more.
import { expect, test } from "nsh/test";
import { type ApiHandler, openConsole } from "./harness";

function agentSettings(tools: Record<string, unknown> = {}) {
  return {
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    llm: { inference_provider: "openai", model: "gpt-5.2", current_profile: "", profiles: [], fallback_profiles: [] },
    tools: { write_file: { enabled: true }, bash: { enabled: true }, web_search: { enabled: false }, ...tools },
    mcp: { servers: [] },
    config_values: {},
    field_states: {},
  };
}

function open(api: Record<string, ApiHandler>) {
  return openConsole({ location: "/e/default/settings/persona", api });
}

function openTools(api: Record<string, ApiHandler>) {
  return openConsole({ location: "/e/default/settings/tools", api });
}

test("the name set sits below the persona, saves on its own and survives a reload", async () => {
  // The runtime's stored value, as the PUT handler writes it.
  let stored = "scientists";
  let body: any = null;
  const api: Record<string, ApiHandler> = {
    "GET /settings/agent": () => ({ body: agentSettings({ agent_name_set: stored }) }),
    "PUT /settings/agent": (request) => {
      body = request.json;
      stored = body.tools.agent_name_set;
      return { body: agentSettings({ agent_name_set: stored }) };
    },
  };
  const { app } = await open(api);
  await app.waitFor("id:settings-agent-name-set");
  // A panel of its own below the persona's (its soul is the last thing above; panel titles are
  // set in capitals), quiet: its title, the set, and what picking does; no row label repeating the
  // title.
  const texts = app.texts();
  const at = (text: string) => texts.indexOf(text);
  expect(at("NAMES AND ROLES")).toBeGreaterThan(at("Soul"));
  expect(app.shows("id:settings-persona >> id:settings-agent-name-set")).toBe(true);
  expect(app.shows("text:Agent name set")).toBe(false);
  expect(app.shows("text:Great scientists")).toBe(true);
  expect(app.shows("text:/takes a name set or a role set/i")).toBe(true);
  expect(app.shows("id:settings-save-bar")).toBe(false);

  // All four sets are offered.
  await app.press("label:Subagents and coders");
  for (const title of ["Great scientists", "Great musicians", "Great artists", "Rare names"]) {
    expect(app.shows(`text:${title}`)).toBe(true);
  }
  await app.press("text:Great musicians");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => body !== null);
  expect(body.config_revision).toBe("rev-1");
  // Only the name set: the tool switches are the Tools page's.
  expect(body.tools).toEqual({ agent_name_set: "musicians" });
  expect(body.llm).toBeUndefined();
  await app.waitFor("id:settings-save-bar", { state: "gone" });

  // A reload reads the saved set back.
  const { app: reloaded } = await open(api);
  await reloaded.waitFor("id:settings-agent-name-set");
  await reloaded.waitFor("text:Great musicians");
  expect(reloaded.shows("text:Great musicians")).toBe(true);
  expect(reloaded.shows("id:settings-save-bar")).toBe(false);
});

test("picking the saved set again leaves nothing to save", async () => {
  const { app } = await open({ "GET /settings/agent": { body: agentSettings({ agent_name_set: "artists" }) } });
  await app.waitFor("id:settings-agent-name-set");
  await app.press("label:Subagents and coders");
  await app.press("text:Great scientists");
  await app.waitFor("id:settings-save-bar");
  await app.press("label:Subagents and coders");
  await app.press("text:Great artists");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
});

test("an unknown stored set shows as the scientists", async () => {
  const { app } = await open({ "GET /settings/agent": { body: agentSettings({ agent_name_set: "poets" }) } });
  await app.waitFor("id:settings-agent-name-set");
  expect(app.shows("text:Great scientists")).toBe(true);
  expect(app.shows("id:settings-save-bar")).toBe(false);
});

test("a failed save shows the error and keeps the picked set", async () => {
  const { app } = await open({
    "GET /settings/agent": { body: agentSettings({ agent_name_set: "scientists" }) },
    "PUT /settings/agent": { status: 500, body: { error: "disk full" } },
  });
  await app.waitFor("id:settings-agent-name-set");
  await app.press("label:Subagents and coders");
  await app.press("text:Great artists");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("id:settings-save-bar-failed");
  expect(app.shows("text:/disk full/")).toBe(true);
  expect(app.shows("text:Great artists")).toBe(true);
});

test("the set's title follows the Console language, and no example names are shown", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/persona",
    kv: { "quail-language": "zh" },
    api: { "GET /settings/agent": { body: agentSettings({ agent_name_set: "musicians" }) } },
  });
  await app.waitFor("id:settings-agent-name-set");
  await app.waitFor("text:伟大的音乐家");
  expect(app.texts().some((text) => /例如|巴赫/.test(text))).toBe(false);
});

test("a runtime that reports no name set shows no control and is sent none", async () => {
  let body: any = null;
  const { app: persona } = await open({ "GET /settings/agent": { body: agentSettings() } });
  await persona.waitFor("id:settings-persona-name");
  expect(persona.shows("id:settings-agent-name-set")).toBe(false);
  const { app } = await openTools({
    "GET /settings/agent": { body: agentSettings() },
    "PUT /settings/agent": (request) => {
      body = request.json;
      return { body: agentSettings() };
    },
  });
  await app.waitFor("id:settings-tool-web_search");
  expect(app.shows("id:settings-agent-name-set")).toBe(false);
  await app.press("id:settings-tool-web_search-switch");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => body !== null);
  expect(body.tools.web_search).toEqual({ enabled: true });
  expect("agent_name_set" in body.tools).toBe(false);
});

test("the Tools page has no name set, and saving a tool sends none", async () => {
  let body: any = null;
  const { app } = await openTools({
    "GET /settings/agent": { body: agentSettings({ agent_name_set: "artists" }) },
    "PUT /settings/agent": (request) => {
      body = request.json;
      return { body: agentSettings({ agent_name_set: "artists" }) };
    },
  });
  await app.waitFor("id:settings-tool-web_search");
  expect(app.shows("id:settings-agent-name-set")).toBe(false);
  await app.press("id:settings-tool-web_search-switch");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => body !== null);
  expect(body.tools.web_search).toEqual({ enabled: true });
  expect("agent_name_set" in body.tools).toBe(false);
});

test("a persona edit and a new name set save together from the one save bar", async () => {
  let agentBody: any = null;
  let identity: any = null;
  const { app } = await open({
    "PUT /proxy:/persona/identity": (request) => {
      identity = request.json ?? request.body;
      return { body: { ok: true } };
    },
    "GET /settings/agent": { body: agentSettings({ agent_name_set: "scientists" }) },
    "PUT /settings/agent": (request) => {
      agentBody = request.json;
      return { body: agentSettings({ agent_name_set: request.json.tools.agent_name_set }) };
    },
  });
  await app.waitFor("id:settings-agent-name-set");
  await app.waitFor("id:settings-persona-name");
  await app.type("id:settings-persona-name", "Nova");
  await app.press("label:Subagents and coders");
  await app.press("text:Great artists");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => agentBody !== null);
  expect(agentBody.tools).toEqual({ agent_name_set: "artists" });
  // The persona went to its own endpoint.
  await app.waitUntil(() => identity !== null);
  expect(JSON.stringify(identity)).toContain("Nova");
});

test("search finds the name set and opens the Persona page", async () => {
  const { app } = await openTools({ "GET /settings/agent": { body: agentSettings({ agent_name_set: "scientists" }) } });
  await app.waitFor("id:settings-tool-web_search");
  await app.type("id:settings-search", "names and roles");
  await app.waitFor("id:settings-search-results");
  await app.press("role:option[Names and roles]");
  await app.waitFor("id:settings-persona");
  await app.waitFor("id:settings-agent-name-set");
});

/** The agent's settings with the avatars' set too, as a runtime that knows avatars reports them. */
function withAvatars(tools: Record<string, unknown>, avatars: string) {
  return { ...agentSettings(tools), avatars: { name_set: avatars } };
}

test("the avatars and the subagents each pick a set, never the same one, and save together", async () => {
  let body: any = null;
  let stored = { workers: "scientists", avatars: "rare" };
  const { app } = await open({
    "GET /settings/agent": () => ({ body: withAvatars({ agent_name_set: stored.workers }, stored.avatars) }),
    "PUT /settings/agent": (request) => {
      body = request.json;
      stored = { workers: body.tools.agent_name_set, avatars: body.avatars.name_set };
      return { body: withAvatars({ agent_name_set: stored.workers }, stored.avatars) };
    },
  });
  await app.waitFor("id:settings-avatar-name-set-select");
  // Side by side: the avatars' rare names, the subagents' scientists.
  expect(app.shows("id:settings-agent-name-set >> text:Avatars")).toBe(true);
  expect(app.shows("id:settings-agent-name-set >> text:Subagents and coders")).toBe(true);
  expect(app.shows("text:Rare names")).toBe(true);
  expect(app.shows("text:Great scientists")).toBe(true);

  // The avatars cannot take the subagents' set, nor the subagents the avatars'.
  await app.press("label:Avatars");
  expect(app.enabled("role:option[Great scientists]")).toBe(false);
  expect(app.enabled("role:option[Great musicians]")).toBe(true);
  await app.press("role:option[Great musicians]");
  await app.waitFor("id:settings-save-bar");
  await app.press("label:Subagents and coders");
  expect(app.enabled("role:option[Great musicians]")).toBe(false);
  expect(app.enabled("role:option[Rare names]")).toBe(true);
  await app.press("role:option[Rare names]");

  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => body !== null);
  expect(body.tools).toEqual({ agent_name_set: "rare" });
  expect(body.avatars).toEqual({ name_set: "musicians" });
  await app.waitFor("id:settings-save-bar", { state: "gone" });

  const { app: reloaded } = await open({ "GET /settings/agent": () => ({ body: withAvatars({ agent_name_set: stored.workers }, stored.avatars) }) });
  await reloaded.waitFor("id:settings-avatar-name-set-select");
  await reloaded.waitFor("text:Great musicians");
  expect(reloaded.shows("text:Rare names")).toBe(true);
});

test("a runtime that reports no avatars' set shows the subagents' alone and sends none", async () => {
  let body: any = null;
  const { app } = await open({
    "GET /settings/agent": { body: agentSettings({ agent_name_set: "scientists" }) },
    "PUT /settings/agent": (request) => {
      body = request.json;
      return { body: agentSettings({ agent_name_set: request.json.tools.agent_name_set }) };
    },
  });
  await app.waitFor("id:settings-agent-name-set-select");
  expect(app.shows("id:settings-avatar-name-set-select")).toBe(false);
  await app.press("label:Subagents and coders");
  // With no avatars' set to keep clear of, every set is open.
  expect(app.enabled("role:option[Rare names]")).toBe(true);
  await app.press("role:option[Great artists]");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => body !== null);
  expect(body.tools).toEqual({ agent_name_set: "artists" });
  expect(body.avatars).toBeUndefined();
});

test("when the agent's settings cannot be read the Persona page stands without the panel, and says nothing of it", async () => {
  const { app } = await open({ "GET /settings/agent": { status: 500, body: { error: "unreadable" } } });
  await app.waitFor("id:settings-persona-name");
  await app.wait(300);
  expect(app.shows("id:settings-agent-name-set")).toBe(false);
  expect(app.shows("text:/unreadable/")).toBe(false);
  expect(app.count("role:button[Dismiss]")).toBe(0);
});
