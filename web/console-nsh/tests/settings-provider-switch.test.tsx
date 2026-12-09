// Settings > Model: a form keeps what it had for each provider within one visit. Switching the
// provider away and back gives back its API base, model and key; a provider not seen yet takes the
// model and API base last set for it on this agent (llm_last_models, llm_last_api_bases).
import { expect, test } from "nsh/test";
import type { App } from "nsh/test";
import { openConsole } from "./harness";

function agentSettings(llm: Record<string, unknown>, extra: Record<string, unknown> = {}) {
  return {
    config_revision: "rev-1",
    config_path: "/state/agent.db",
    llm: { current_profile: "", profiles: [], fallback_profiles: [], ...llm },
    tools: {},
    mcp: { servers: [] },
    config_values: {},
    field_states: {},
    ...extra,
  };
}

async function openModels(settings: Record<string, unknown>) {
  const puts: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/agent",
    api: {
      "GET /settings/agent": { body: settings },
      "GET /auth/codex/status": { body: { status: { logged_in: false, access_token_present: false } } },
      "POST /settings/agent/models": { body: { items: [] } },
      "PUT /settings/agent": (request) => {
        puts.push(request.json);
        return { body: settings };
      },
    },
  });
  await app.waitFor("id:settings-llm-form");
  return { app, puts };
}

/** Picks a provider in the form under `scope` ("" for the page's default model form). */
async function pickProvider(app: App, scope: string, filter: string, title: string) {
  await app.press(`${scope}id:llm-provider-trigger`);
  await app.waitFor("id:inference-provider-dialog");
  await app.type("id:inference-provider-filter", filter);
  await app.press(`id:inference-provider-dialog >> text:${title}`);
  await app.waitFor("id:inference-provider-dialog", { state: "gone" });
}

const DEFAULT = "id:settings-llm-form >> ";
const PANE = "id:settings-profile-pane >> ";

test("Models: the default model's form gets its API base, model and key back after switching to Codex and back", async () => {
  const { app, puts } = await openModels(
    agentSettings({ inference_provider: "openai_response_compatible", endpoint: "https://gw.example/v1", model: "m-gw" }),
  );
  await app.waitUntil(() => app.value(`${DEFAULT}id:llm-endpoint`) === "https://gw.example/v1");
  expect(app.value(`${DEFAULT}id:llm-model`)).toBe("m-gw");
  await app.type(`${DEFAULT}id:llm-api_key-input`, "sk-gw");

  await pickProvider(app, DEFAULT, "Codex", "OpenAI Codex");
  await app.waitFor(`${DEFAULT}id:llm-endpoint`, { state: "gone" });
  expect(app.value(`${DEFAULT}id:llm-model`)).toBe("");
  await app.type(`${DEFAULT}id:llm-model`, "gpt-c");

  await pickProvider(app, DEFAULT, "Response", "OpenAI Response Compatible");
  await app.waitUntil(() => app.value(`${DEFAULT}id:llm-endpoint`) === "https://gw.example/v1");
  expect(app.value(`${DEFAULT}id:llm-model`)).toBe("m-gw");
  expect(app.value(`${DEFAULT}id:llm-api_key-input`)).toBe("sk-gw");

  // Codex keeps what it had too.
  await pickProvider(app, DEFAULT, "Codex", "OpenAI Codex");
  await app.waitUntil(() => app.value(`${DEFAULT}id:llm-model`) === "gpt-c");
  await pickProvider(app, DEFAULT, "Response", "OpenAI Response Compatible");
  await app.waitUntil(() => app.value(`${DEFAULT}id:llm-model`) === "m-gw");

  // What was given back is what is saved.
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > 0);
  const llm = puts[puts.length - 1].llm;
  expect(llm.inference_provider).toBe("openai_response_compatible");
  expect(llm.endpoint).toBe("https://gw.example/v1");
  expect(llm.model).toBe("m-gw");
  expect(llm.api_key).toBe("sk-gw");
});

test("Models: a profile's form gets its fields back, and a provider not seen yet takes its last API base and model", async () => {
  const { app } = await openModels(
    agentSettings(
      {
        inference_provider: "openai",
        model: "gpt-5.2",
        profiles: [{ name: "side", inference_provider: "openai_response_compatible", endpoint: "https://p.example/v1", model: "m-p", headers: {} }],
      },
      {
        // The record names the provider as the config did: openai_compatible is OpenAI Chat Compatible.
        llm_last_models: { openai_compatible: "m-rec", openai_response_compatible: "m-old" },
        llm_last_api_bases: { openai_compatible: "https://rec.example/v1", openai_response_compatible: "https://old.example/v1" },
      },
    ),
  );
  await app.press("id:settings-profile-side");
  await app.waitFor("id:settings-profile-pane");
  await app.waitUntil(() => app.value(`${PANE}id:llm-endpoint`) === "https://p.example/v1");
  await app.type(`${PANE}id:llm-api_key-input`, "sk-p");

  // Not seen in this visit: the record's API base and model, not the ones of the provider left.
  await pickProvider(app, PANE, "Chat Compatible", "OpenAI Chat Compatible");
  await app.waitUntil(() => app.value(`${PANE}id:llm-endpoint`) === "https://rec.example/v1");
  expect(app.value(`${PANE}id:llm-model`)).toBe("m-rec");

  await pickProvider(app, PANE, "Claude", "Claude AI");
  await app.waitFor(`${PANE}id:llm-endpoint`, { state: "gone" });
  expect(app.value(`${PANE}id:llm-model`)).toBe("claude-sonnet-5-5");

  // Seen: the form's own draft wins over the record.
  await pickProvider(app, PANE, "Response", "OpenAI Response Compatible");
  await app.waitUntil(() => app.value(`${PANE}id:llm-endpoint`) === "https://p.example/v1");
  expect(app.value(`${PANE}id:llm-model`)).toBe("m-p");
  expect(app.value(`${PANE}id:llm-api_key-input`)).toBe("sk-p");

  await pickProvider(app, PANE, "Chat Compatible", "OpenAI Chat Compatible");
  await app.waitUntil(() => app.value(`${PANE}id:llm-endpoint`) === "https://rec.example/v1");
  expect(app.value(`${PANE}id:llm-model`)).toBe("m-rec");

  // The default model's form is a form of its own: untouched.
  expect(app.value(`${DEFAULT}id:llm-model`)).toBe("gpt-5.2");
});

test("Models: Qwen asks for the workspace's API base, starts from its default model and names where its keys are made", async () => {
  const { app, puts } = await openModels(agentSettings({ inference_provider: "openai", model: "gpt-6.2-sol" }));
  await app.waitUntil(() => app.value(`${DEFAULT}id:llm-model`) === "gpt-6.2-sol");
  expect(app.shows(`${DEFAULT}id:llm-endpoint`)).toBe(false);

  await pickProvider(app, DEFAULT, "Qwen", "Qwen");
  await app.waitFor(`${DEFAULT}id:llm-endpoint`);
  expect(app.value(`${DEFAULT}id:llm-endpoint`)).toBe("");
  await app.waitUntil(() => app.value(`${DEFAULT}id:llm-model`) === "qwen4-35b-a3b");
  // A provider that needs an API base can still have a page of its own for keys.
  await app.waitUntil(() => app.texts().some((text) => text.includes("Alibaba Cloud Model Studio")));

  await app.type(`${DEFAULT}id:llm-endpoint`, "https://ws-1.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1");
  await app.type(`${DEFAULT}id:llm-api_key-input`, "sk-qwen");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > 0);
  const llm = puts[puts.length - 1].llm;
  expect(llm.inference_provider).toBe("qwen");
  expect(llm.endpoint).toBe("https://ws-1.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1");
  expect(llm.model).toBe("qwen4-35b-a3b");
});

test("Models: Meta's models are listed from its API once it has a key", async () => {
  const lookups: any[] = [];
  const settings = agentSettings({ inference_provider: "openai", model: "gpt-6.2-sol" });
  const { app } = await openConsole({
    location: "/e/default/settings/agent",
    api: {
      "GET /settings/agent": { body: settings },
      "GET /auth/codex/status": { body: { status: { logged_in: false, access_token_present: false } } },
      "POST /settings/agent/models": (request) => {
        lookups.push(request.json);
        return { body: { items: ["muse-spark-1.3", "muse-ember-1.1"] } };
      },
    },
  });
  await app.waitFor("id:settings-llm-form");
  await pickProvider(app, DEFAULT, "Meta", "Meta");
  await app.waitUntil(() => app.value(`${DEFAULT}id:llm-model`) === "muse-spark-1.3");
  // Meta has an address of its own: no API base is asked for.
  expect(app.shows(`${DEFAULT}id:llm-endpoint`)).toBe(false);
  await app.type(`${DEFAULT}id:llm-api_key-input`, "sk-meta");
  await app.waitUntil(() => app.enabled(`${DEFAULT}id:llm-model-picker`));
  await app.press(`${DEFAULT}id:llm-model-picker`);
  await app.waitUntil(() => lookups.some((body) => JSON.stringify(body).includes('"meta"')));
  await app.waitFor("text:muse-ember-1.1");
});
