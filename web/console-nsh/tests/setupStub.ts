// A console whose Setup steps keep what is saved, for the Setup tests: one world of values per agent,
// with reads and writes that can be late or fail.
import type { ApiHandler, ApiRequest } from "./harness";
import { LOCAL_REF, localEndpoint } from "./harness";

const DAY = 24 * 60 * 60 * 1000;
export const REMOTE_REF = "ep_remote";
export const APPEARANCE_DONE = { "mistermorph.setupAppearance": "1", "mistermorph.setupVoice": "1" };

export interface AgentWorld {
  /** What GET /settings/agent answers beside the revision. */
  source: "config" | "defaults" | "runtime";
  llm: Record<string, unknown>;
  profiles: Record<string, any>[];
  configValues: Record<string, unknown>;
  envManaged: Record<string, unknown>;
  secrets: Record<string, unknown>;
  profileSecrets: Record<string, Record<string, unknown>>;
  readOnly: string;
  identity: { name: string; creature: string; vibe: string; emoji: string };
  personaExists: boolean;
  soul: string;
  revision: number;
}

export type World = {
  /** The saved name; null is a server that keeps none. */
  userName: string | null;
  agents: Record<string, AgentWorld>;
  codex: Record<string, unknown>;
  xai: Record<string, unknown>;
  /** Requests that answer late (ms) or fail, by "METHOD what": me, name, agent, persona, profile_image, codex, xai, endpoints. */
  late: Record<string, number>;
  fail: Record<string, { status: number; error: string }>;
  /** Every write asked for, also one that failed, in order. */
  writes: { what: string; endpoint: string; body: any }[];
};

export function agentWorld(overrides: Partial<AgentWorld> = {}): AgentWorld {
  return {
    source: "config",
    llm: { inference_provider: "openai_compatible", provider: "openai", endpoint: "https://api.example.com/v1", model: "saved-model" },
    profiles: [],
    configValues: {},
    envManaged: {},
    secrets: { api_key: { configured: true, editable: true, source: "os" } },
    profileSecrets: {},
    readOnly: "",
    identity: { name: "Nova", creature: "fox", vibe: "calm", emoji: "" },
    personaExists: true,
    soul: "# Soul\n\nMy own words.",
    revision: 1,
    ...overrides,
  };
}

/** A set-up agent with nothing saved of `parts`. */
export function without(...parts: ("llm" | "persona" | "soul")[]): AgentWorld {
  const world = agentWorld();
  if (parts.includes("llm")) Object.assign(world, { source: "defaults", llm: {}, secrets: {} });
  if (parts.includes("persona")) Object.assign(world, { personaExists: false, identity: { name: "", creature: "", vibe: "", emoji: "" } });
  if (parts.includes("soul")) world.soul = "";
  return world;
}

export function setupWorld(initial: Partial<World> & { local?: AgentWorld; remote?: AgentWorld } = {}) {
  const { local = agentWorld(), remote, ...rest } = initial;
  const world: World = {
    userName: "Lyra",
    agents: { [LOCAL_REF]: local, ...(remote ? { [REMOTE_REF]: remote } : {}) },
    codex: { logged_in: false },
    xai: { logged_in: false },
    late: {},
    fail: {},
    writes: [],
    ...rest,
  };
  const agentOf = (request: ApiRequest) => world.agents[request.endpoint || LOCAL_REF];
  const answer = (what: string, body: (request: ApiRequest) => unknown, status = 200) => (request: ApiRequest) => {
    const key = `${request.method.toUpperCase()} ${what}`;
    if (request.method.toUpperCase() !== "GET") {
      world.writes.push({ what: key, endpoint: request.endpoint || LOCAL_REF, body: request.json });
    }
    const delay = world.late[key];
    const fail = world.fail[key];
    const response = fail ? { status: fail.status, body: { error: fail.error } } : { status, body: body(request) as any };
    return delay ? { ...response, delay } : response;
  };
  const settings = (request: ApiRequest) => {
    const agent = agentOf(request);
    return {
      config_source: agent.source,
      config_revision: `rev-${agent.revision}`,
      config_values: agent.configValues,
      llm: { ...agent.llm, ...(agent.profiles.length ? { profiles: agent.profiles } : {}) },
      tools: { bash: { enabled: false } },
      env_managed: { llm: agent.envManaged },
      secret_fields: { llm: agent.secrets, llm_profiles: agent.profileSecrets },
      ...(agent.readOnly ? { read_only: true, read_only_reason: agent.readOnly } : {}),
    };
  };
  const identity = (request: ApiRequest) => {
    const agent = agentOf(request);
    return { exists: agent.personaExists, identity: { ...agent.identity, name_alts: [], soul: agent.soul, extra: {} } };
  };
  const saveSettings = (request: ApiRequest) => {
    const agent = agentOf(request);
    const { api_key: key, profile, delete_profile: delProfile, ...llm } = request.json?.llm || {};
    if (key) agent.secrets = { ...agent.secrets, api_key: { configured: true, editable: true } };
    if (delProfile) {
      agent.profiles = agent.profiles.filter((item) => item.name !== delProfile);
      delete agent.profileSecrets[delProfile];
    }
    if (profile && typeof profile === "object") {
      const { original_name: orig, copy_secret_from: copyFrom, api_key: pKey, cloudflare_api_token: pCf, ...pRest } = profile;
      const targetName = String(pRest.name || orig || "").trim();
      agent.profiles = [...agent.profiles.filter((item) => item.name !== orig && item.name !== targetName), { ...pRest, name: targetName }];
      if (pKey || copyFrom === "default") {
        agent.profileSecrets[targetName] = { ...(agent.profileSecrets[targetName] || {}), api_key: { configured: true, editable: true } };
      }
      if (pCf || (copyFrom === "default" && agent.secrets.cloudflare_api_token)) {
        agent.profileSecrets[targetName] = { ...(agent.profileSecrets[targetName] || {}), cloudflare_api_token: { configured: true, editable: true } };
      }
    }
    if (Object.keys(llm).length > 0) agent.llm = { ...agent.llm, ...llm };
    if (request.json?.config_changes && typeof request.json.config_changes === "object") {
      agent.configValues = { ...agent.configValues, ...request.json.config_changes };
    }
    agent.source = "config";
    agent.revision += 1;
    return settings(request);
  };
  const saveIdentity = (request: ApiRequest) => {
    const agent = agentOf(request);
    const body = request.json || {};
    for (const key of ["name", "creature", "vibe", "emoji"] as const) {
      if (typeof body[key] === "string") agent.identity = { ...agent.identity, [key]: body[key] };
    }
    if (typeof body.soul === "string") agent.soul = body.soul.trim();
    agent.personaExists = true;
    return identity(request);
  };
  const ready = (agent: AgentWorld) => agent.source !== "defaults";
  const api: Record<string, ApiHandler> = {
    "GET /auth/me": (request) => {
      if (!(request.headers.authorization || request.headers.Authorization)) return { status: 401, body: { error: "unauthorized" } };
      return answer("me", () => ({
        account: "console",
        expires_at: new Date(Date.now() + DAY).toISOString(),
        ...(world.userName === null ? {} : { user_name: world.userName, display_name: world.userName || "Console User" }),
      }))(request);
    },
    "PUT /settings/console": answer("name", (request) => {
      world.userName = String(request.json?.config_changes?.["console.user_name"] || "").trim();
      return { ok: true, config_values: { "console.user_name": world.userName }, apply_mode: "immediate" };
    }),
    "GET /endpoints": answer("endpoints", () => ({
      items: [
        localEndpoint({ can_submit: ready(world.agents[LOCAL_REF]) }),
        ...(world.agents[REMOTE_REF]
          ? [localEndpoint({ endpoint_ref: REMOTE_REF, name: "Remote", agent_name: "Remote", url: "https://remote.example", instance_id: "remote", can_submit: ready(world.agents[REMOTE_REF]) })]
          : []),
      ],
    })),
    "GET /proxy/download:/persona/profile_image": answer("profile_image", () => ({ error: "not found" }), 404),
    "GET /proxy:/topics": { body: { items: [] } },
    "GET /proxy:/persona/identity": answer("persona", identity),
    "PUT /proxy:/persona/identity": answer("persona", saveIdentity),
  };
  for (const prefix of ["", "/proxy:"]) {
    api[`GET ${prefix}/settings/agent`] = answer("agent", settings);
    api[`PUT ${prefix}/settings/agent`] = answer("agent", saveSettings);
    api[`GET ${prefix}/auth/codex/status`] = answer("codex", () => world.codex);
    api[`POST ${prefix}/auth/codex/refresh`] = answer("codex refresh", () => world.codex);
    api[`GET ${prefix}/auth/xai/status`] = answer("xai", () => world.xai);
  }
  return { world, api, local: world.agents[LOCAL_REF], remote: world.agents[REMOTE_REF] };
}

/** The last location the app wrote to the address bar. */
export function lastLocation(app: { host: { calls(): { name: string; data: any }[] } }) {
  const writes = app.host.calls().filter((call) => call.name === "morph.history");
  return String(writes.at(-1)?.data?.url || "");
}

/** Every Setup step's page the app showed so far, in order, as the addresses it wrote. */
export function setupStages(app: { host: { calls(): { name: string; data: any }[] } }) {
  return app.host
    .calls()
    .filter((call) => call.name === "morph.history")
    .map((call) => /\/setup\/([a-z]+)/.exec(String(call.data?.url || ""))?.[1] || "")
    .filter(Boolean);
}
