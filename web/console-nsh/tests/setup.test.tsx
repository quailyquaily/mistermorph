// First-run setup: the model, the persona, the soul and done, each a route; where a fresh console
// starts; and what it says when a request fails.
import { expect, test } from "nsh/test";
import type { ApiRequest } from "./harness";
import { continueAppearance, localEndpoint, openConsole } from "./harness";

/** The last location the app wrote to the address bar. */
function lastLocation(app: { host: { calls(): { name: string; data: any }[] } }) {
  const writes = app.host.calls().filter((call) => call.name === "morph.history");
  return String(writes.at(-1)?.data?.url || "");
}

const STATE_FILES = (names: string[]) => ({
  body: { items: names.map((name) => ({ name, exists: true, path: `/state/${name}`, group: "persona" })) },
});

type Identity = { name: string; creature: string; vibe: string; emoji: string };

/**
 * A console that has no model yet: the agent cannot take chats until setup saves one. Its runtime
 * keeps the persona in agent.db (/persona/identity); with `legacy` it is a runtime from before
 * agent.db, which has only identity.yaml and soul.md.
 */
function freshConsole(extra: Record<string, any> = {}, options: { legacy?: boolean } = {}) {
  const state = {
    configured: false,
    identity: null as Identity | null,
    soul: "",
    identityYAML: "",
    identityPuts: [] as any[],
    savedLLM: null as any,
  };
  const persona: Record<string, any> = options.legacy
    ? {
        "GET /proxy:/persona/identity": { status: 404, body: { error: "404 page not found" } },
        "GET /proxy:/persona/files/identity.yaml": () =>
          state.identityYAML ? { body: { content: state.identityYAML } } : { status: 404, body: { error: "not found" } },
        "PUT /proxy:/persona/files/identity.yaml": (request: ApiRequest) => {
          state.identityYAML = String(request.json?.content || "");
          return { body: {} };
        },
        "GET /proxy:/persona/files/soul.md": () =>
          state.soul ? { body: { content: state.soul } } : { status: 404, body: { error: "not found" } },
        "PUT /proxy:/persona/files/soul.md": (request: ApiRequest) => {
          state.soul = String(request.json?.content || "");
          return { body: {} };
        },
      }
    : {
        "GET /proxy:/persona/identity": () => ({
          body: {
            exists: state.identity !== null,
            identity: { name: "", creature: "", vibe: "", emoji: "", ...(state.identity || {}), name_alts: [], soul: state.soul, extra: {} },
          },
        }),
        "PUT /proxy:/persona/identity": (request: ApiRequest) => {
          const body = request.json || {};
          state.identityPuts.push(body);
          const next: Identity = { name: "", creature: "", vibe: "", emoji: "", ...(state.identity || {}) };
          for (const key of ["name", "creature", "vibe", "emoji"] as const) {
            if (typeof body[key] === "string") next[key] = body[key];
          }
          state.identity = next;
          if (typeof body.soul === "string") state.soul = body.soul.trim();
          return { body: { exists: true, identity: { ...next, name_alts: [], soul: state.soul, extra: {} } } };
        },
      };
  const api: Record<string, any> = {
    "GET /endpoints": () => ({ body: { items: [localEndpoint({ can_submit: state.configured })] } }),
    "GET /settings/agent": { body: { config_source: "defaults", config_revision: "rev-1", llm: {}, tools: {} } },
    "PUT /settings/agent": (request: ApiRequest) => {
      state.savedLLM = request.json;
      state.configured = true;
      return { body: { config_source: "config", config_revision: "rev-2", llm: request.json?.llm || {}, tools: {} } };
    },
    "GET /proxy:/state/files": () =>
      STATE_FILES([
        ...(state.identity || state.identityYAML ? ["identity.yaml"] : []),
        ...(state.soul ? ["soul.md"] : []),
        "HEARTBEAT.md",
        "cron.yaml",
      ]),
    ...persona,
    "GET /proxy:/persona/profile_image": { status: 404, body: { error: "not found" } },
    "GET /proxy:/topics": { body: { items: [] } },
    ...extra,
  };
  return { state, api };
}

test("a fresh console walks through the model, optional voice, and persona with soul dialog, then opens chat", async () => {
  const { state, api } = freshConsole();
  const { app, calls } = await openConsole({ location: "/", api });
  // Nothing can chat yet: setup starts at the appearance, then the model.
  await continueAppearance(app);
  await app.waitFor("id:setup-stage-llm");
  expect(lastLocation(app).startsWith("/e/default/setup/llm")).toBe(true);
  await app.waitFor("text:/setup // step 2/i");
  expect(app.enabled("id:setup-submit")).toBe(false);

  await app.type("id:setup-endpoint", "https://api.example.com/v1");
  await app.type("id:setup-api-key-input", "sk-test");
  await app.type("id:setup-model", "gpt-test");
  await app.waitUntil(() => app.enabled("id:setup-submit"));
  await app.press("id:setup-submit");

  // Step 3 (without user name): optional voice input & output, skipped by default with no write.
  await app.waitFor("id:setup-stage-voice");
  expect(lastLocation(app).startsWith("/e/default/setup/voice")).toBe(true);
  await app.waitFor("id:setup-submit >> text:Skip");
  await app.press("id:setup-submit");

  await app.waitFor("id:setup-stage-persona");
  expect(state.savedLLM?.config_revision).toBe("rev-1");
  expect(state.savedLLM?.llm?.model).toBe("gpt-test");
  expect(state.savedLLM?.llm?.endpoint).toBe("https://api.example.com/v1");
  expect(state.savedLLM?.llm?.api_key).toBe("sk-test");
  expect(lastLocation(app).startsWith("/e/default/setup/persona")).toBe(true);

  // The name is required; the dice fill in a random persona; the soul row opens a picker dialog (default Blank).
  expect(app.enabled("id:setup-submit")).toBe(false);
  await app.waitFor("id:setup-soul >> text:Blank");
  await app.press("id:setup-soul-row");
  await app.waitFor("id:setup-soul-dialog");
  await app.press("id:setup-soul-cat");
  await app.waitFor("id:setup-soul-dialog", { state: "gone" });
  await app.waitFor("id:setup-soul >> text:Cat");

  await app.press("id:setup-persona-random");
  await app.waitUntil(() => (app.value("id:setup-persona-name") || "") !== "");
  await app.clear("id:setup-persona-name");
  await app.type("id:setup-persona-name", "Nova");
  await app.press("id:setup-submit");

  await app.waitFor("id:setup-stage-done");
  expect(state.identity?.name).toBe("Nova");
  // The persona and soul are saved together as fields, not as identity.yaml.
  expect(calls.some((call) => call.uri?.startsWith("/persona/files/"))).toBe(false);
  expect(state.soul.length).toBeGreaterThan(10);
  await app.waitFor("text:/Nova/");
  await app.press("id:setup-enter-chat");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/default/chat"));
  expect(calls.some((call) => call.method === "PUT" && call.path === "/settings/agent")).toBe(true);
});

test("voice step configures speech-to-text and text-to-speech profiles using ui Tabs, or reuses main provider credentials", async () => {
  const puts: any[] = [];
  const { api } = freshConsole({
    "GET /settings/agent": {
      body: {
        config_source: "config",
        config_revision: "rev-1",
        config_values: {},
        llm: { inference_provider: "openai", model: "gpt-5.4" },
        secret_fields: { llm: { api_key: { configured: true, editable: true, source: "os" } } },
        tools: {},
      },
    },
    "PUT /settings/agent": (request: ApiRequest) => {
      puts.push(request.json);
      return {
        body: {
          config_source: "config",
          config_revision: `rev-${puts.length + 1}`,
          config_values: request.json?.config_changes || {},
          llm: { inference_provider: "openai", model: "gpt-5.4" },
          secret_fields: { llm: { api_key: { configured: true, editable: true, source: "os" } } },
          tools: {},
        },
      };
    },
  });
  const { app } = await openConsole({ location: "/e/default/setup/voice", api });
  await app.waitFor("id:setup-stage-voice");
  await app.waitFor("id:setup-submit >> text:Skip");

  // Enable Voice Input (reusing OpenAI credentials via Tabs by default) and Voice Output
  await app.press("id:setup-voice-stt-toggle");
  await app.waitFor("id:setup-voice-stt-source");
  await app.waitFor("id:setup-submit >> text:Next");
  expect(app.value("id:setup-voice-stt-model")).toBe("gpt-4o-mini-transcribe");

  // Switch STT source tab to Separate provider, then back to Reuse OpenAI
  await app.press("id:setup-voice-stt-source >> role:tab[Separate provider]");
  await app.waitFor("id:setup-voice-stt-api-key-input");
  expect(app.enabled("id:setup-submit")).toBe(false);
  await app.press("id:setup-voice-stt-source >> role:tab[Reuse OpenAI]");
  await app.waitUntil(() => app.enabled("id:setup-submit"));

  await app.press("id:setup-voice-tts-toggle");
  await app.waitFor("id:setup-voice-tts-source");
  expect(app.value("id:setup-voice-tts-model")).toBe("gpt-realtime-2.1-mini");

  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-persona");
  expect(puts).toHaveLength(2);
  expect(puts[0].llm.profile).toMatchObject({
    name: "ears",
    copy_secret_from: "default",
    abilities: ["transcription"],
    inference_provider: "openai",
    model: "gpt-4o-mini-transcribe",
  });
  expect(puts[1].llm.profile).toMatchObject({
    name: "voice",
    copy_secret_from: "default",
    abilities: ["speech"],
    inference_provider: "openai",
    model: "gpt-realtime-2.1-mini",
  });
  expect(puts[1].config_changes).toMatchObject({
    "llm.routes.transcription": { profile: "ears" },
    "llm.routes.speech": { profile: "voice" },
  });
});

test("voice step Test button runs transcription and speech benchmarks via /settings/agent/test", async () => {
  const testBodies: any[] = [];
  const { api } = freshConsole({
    "GET /settings/agent": {
      body: {
        config_source: "config",
        config_revision: "rev-1",
        config_values: {},
        llm: { inference_provider: "openai", model: "gpt-5.4" },
        secret_fields: { llm: { api_key: { configured: true, editable: true, source: "os" } } },
        tools: {},
      },
    },
    "POST /settings/agent/test": (request: ApiRequest) => {
      testBodies.push(request.json);
      const ability = request.json?.llm?.abilities?.[0] || "transcription";
      return {
        body: {
          provider: "openai",
          api_base: "https://api.openai.com/v1",
          model: request.json?.llm?.model || "gpt-test",
          benchmarks: [{ id: ability, ok: true, duration_ms: 420, detail: "OK", raw_response: "OK" }],
        },
      };
    },
  });
  const { app } = await openConsole({ location: "/e/default/setup/voice", api });
  await app.waitFor("id:setup-stage-voice");
  expect(app.enabled("id:setup-voice-test")).toBe(false);

  await app.press("id:setup-voice-stt-toggle");
  await app.press("id:setup-voice-tts-toggle");
  await app.waitUntil(() => app.enabled("id:setup-voice-test"));
  await app.press("id:setup-voice-test");

  await app.waitFor("id:connection-test-dialog");
  await app.waitFor("id:connection-test-transcription");
  await app.waitFor("id:connection-test-speech");
  expect(testBodies).toHaveLength(2);
  expect(testBodies[0].llm.abilities).toEqual(["transcription"]);
  expect(testBodies[1].llm.abilities).toEqual(["speech"]);
});

test("a console with a model but no identity starts at the persona, and Previous goes back to voice then llm", async () => {
  const { state, api } = freshConsole();
  state.configured = true;
  const { app } = await openConsole({ location: "/e/default/setup", api });
  await app.waitFor("id:setup-stage-persona");
  expect(lastLocation(app).startsWith("/e/default/setup/persona")).toBe(true);
  await app.press("id:setup-previous");
  await app.waitFor("id:setup-stage-voice");
  await app.press("id:setup-previous");
  await app.waitFor("id:setup-stage-llm");
});

test("a failed save says why and stays on the step", async () => {
  const { api } = freshConsole({
    "PUT /settings/agent": { status: 500, body: { error: "disk full" } },
  });
  const { app } = await openConsole({ location: "/e/default/setup/llm", api });
  await app.waitFor("id:setup-stage-llm");
  await app.type("id:setup-endpoint", "https://api.example.com/v1");
  await app.type("id:setup-api-key-input", "sk-test");
  await app.type("id:setup-model", "gpt-test");
  await app.waitUntil(() => app.enabled("id:setup-submit"));
  await app.press("id:setup-submit");
  await app.waitFor("text:disk full");
  expect(app.shows("id:setup-stage-llm")).toBe(true);
});

test("a settings load that fails shows the error on the form", async () => {
  const { api } = freshConsole({
    "GET /settings/agent": { status: 500, body: { error: "config unreadable" } },
  });
  const { app } = await openConsole({ location: "/e/default/setup/llm", api });
  await app.waitFor("id:setup-error >> text:config unreadable");
});

test("the model picker lists the provider's models and fills the field", async () => {
  const { api } = freshConsole({
    "POST /settings/agent/models": { body: { models: [{ id: "alpha-1" }, { id: "beta-2" }] } },
  });
  const { app, calls } = await openConsole({ location: "/e/default/setup/llm", api });
  await app.waitFor("id:setup-stage-llm");
  expect(app.enabled("id:setup-model-picker")).toBe(false);
  await app.type("id:setup-endpoint", "https://api.example.com/v1");
  await app.type("id:setup-api-key-input", "sk-test");
  await app.waitUntil(() => app.enabled("id:setup-model-picker"));
  await app.press("id:setup-model-picker");
  await app.waitUntil(() => calls.some((call) => call.path === "/settings/agent/models"));
  const request = calls.find((call) => call.path === "/settings/agent/models");
  expect(request?.json?.api_key).toBe("sk-test");
  expect(request?.json?.endpoint).toBe("https://api.example.com/v1");
  await app.press("text:beta-2");
  await app.waitUntil(() => app.value("id:setup-model") === "beta-2");
});

test("the connection test sends the form and shows a failure", async () => {
  const { api } = freshConsole({
    "POST /settings/agent/test": { status: 502, body: { error: "upstream refused" } },
  });
  const { app, calls } = await openConsole({ location: "/e/default/setup/llm", api });
  await app.waitFor("id:setup-stage-llm");
  await app.type("id:setup-endpoint", "https://api.example.com/v1");
  await app.type("id:setup-api-key-input", "sk-test");
  await app.type("id:setup-model", "gpt-test");
  await app.waitUntil(() => app.enabled("id:setup-test-connection"));
  await app.press("id:setup-test-connection");
  await app.waitUntil(() => calls.some((call) => call.path === "/settings/agent/test"));
  const request = calls.find((call) => call.path === "/settings/agent/test");
  expect(request?.json?.llm?.model).toBe("gpt-test");
  await app.waitFor("text:upstream refused");
});

test("the connection test shows what the speed benchmark measured", async () => {
  const { api } = freshConsole({
    "POST /settings/agent/test": {
      body: {
        provider: "meta",
        api_base: "https://api.example.com/v1",
        model: "gpt-test",
        benchmarks: [
          { id: "text_reply", ok: true, duration_ms: 1000, detail: "OK", raw_response: "OK" },
          { id: "speed", ok: true, duration_ms: 2680, detail: "370.9 tokens/s", raw_response: "1", first_token_ms: 1900, tokens_per_second: 370.9, output_tokens: 994 },
        ],
      },
    },
  });
  const { app } = await openConsole({ location: "/e/default/setup/llm", api });
  await app.waitFor("id:setup-stage-llm");
  await app.type("id:setup-endpoint", "https://api.example.com/v1");
  await app.type("id:setup-api-key-input", "sk-test");
  await app.type("id:setup-model", "gpt-test");
  await app.waitUntil(() => app.enabled("id:setup-test-connection"));
  await app.press("id:setup-test-connection");
  await app.waitFor("text:371 tokens/s · first token in 1.9s");
});

test("a repair from troubleshooting saves one step and goes back to setup", async () => {
  const { state, api } = freshConsole();
  state.configured = true;
  state.identity = { name: "Old", creature: "", vibe: "", emoji: "" };
  state.soul = "# Soul";
  const { app } = await openConsole({ location: "/e/default/setup/persona?repair=identity", api });
  await app.waitFor("id:setup-stage-persona");
  await app.waitUntil(() => app.value("id:setup-persona-name") === "Old");
  // A repair has no Previous.
  expect(app.shows("id:setup-previous")).toBe(false);
  await app.clear("id:setup-persona-name");
  await app.type("id:setup-persona-name", "Fixed");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(state.identity?.name).toBe("Fixed");
});

test("on a runtime from before agent.db, setup saves identity.yaml and soul.md", async () => {
  const { state, api } = freshConsole({}, { legacy: true });
  state.configured = true;
  const { app, calls } = await openConsole({ location: "/e/default/setup", api });
  await app.waitFor("id:setup-stage-persona");
  await app.press("id:setup-soul-row");
  await app.waitFor("id:setup-soul-dialog");
  await app.press("id:setup-soul-cat");
  await app.waitFor("id:setup-soul-dialog", { state: "gone" });
  await app.type("id:setup-persona-name", "Nova");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-done");
  expect(state.identityYAML).toContain("name: Nova");
  expect(state.soul.length).toBeGreaterThan(10);
  expect(calls.some((call) => call.method === "PUT" && call.uri === "/persona/identity")).toBe(false);
});

test("a history step that stays on the page (a dialog closing in a browser) keeps what was chosen", async () => {
  const { api } = freshConsole();
  const { app, calls } = await openConsole({ location: "/", api });
  await continueAppearance(app);
  await app.waitFor("id:setup-stage-llm");
  await app.press("id:setup-provider-trigger");
  await app.waitFor("id:inference-provider-dialog");
  await app.press("role:tab[API Access]");
  await app.press("id:inference-provider-dialog >> label:Google Gemini");
  await app.waitFor("id:inference-provider-dialog", { state: "gone" });
  const loads = () => calls.filter((call) => call.method === "GET" && call.path === "/settings/agent").length;
  const before = loads();
  // The browser tells the page of the step back over the dialog's history entry.
  await app.host.send("morph.pop", { location: lastLocation(app) });
  await app.wait(300);
  expect(loads()).toBe(before);
  await app.press("id:setup-provider-trigger");
  await app.waitFor("id:inference-provider-dialog");
  const texts = app.texts();
  expect(texts[texts.indexOf("SELECTED") - 1]).toBe("Google Gemini");
});
