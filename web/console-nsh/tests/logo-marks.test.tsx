// The marks of providers, models and LLM profiles as drawn (components/shared/LogoMark.tsx): every
// LLM profile's, its fallback included, on a filled circle in each theme, wherever profiles show;
// and the one artwork each vendor has, whichever surface asks.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { logoMarkSize } from "../components/shared/LogoMark";
import { inferenceProviderLogo } from "../lib/core/inference-provider-logos.js";
import { modelVendorMeta } from "../lib/core/model-vendor.js";
import { SETUP_PROVIDER_OPTIONS } from "../lib/core/setup-contract.js";
import { THEMES } from "../lib/core/themes.js";
import { openConsole } from "./harness";

const NOW = new Date().toISOString();
const MODELS: [name: string, model: string][] = [
  ["claude", "claude-opus-5-5"],
  ["routed", "anthropic/claude-sonnet-5-5"],
  ["grok", "grok-4"],
  ["cheap", "gpt-5-mini"],
  // No known vendor: the chip, on the same circle.
  ["house", "house-model-7"],
];
const LLM_PROFILES = {
  body: { default: { model: "gpt-5.2", provider: "openai" }, items: MODELS.map(([name, model]) => ({ name, model, provider: "openai" })) },
};
// The Settings profiles: the composer's models, each under a provider that says nothing of its mark
// (another vendor's, a relay, none), and one without a model.
const SETTINGS_PROFILES: [name: string, model: string, provider: string][] = [
  ["claude", "claude-opus-5-5", "openai"],
  ["routed", "anthropic/claude-sonnet-5-5", "anthropic_compatible"],
  ["grok", "grok-4", "xai"],
  ["cheap", "gpt-5-mini", ""],
  // No known vendor under a provider that has a mark: the chip, never the provider's mark or initials.
  ["house", "house-model-7", "anthropic"],
  ["blank", "", "openai"],
];
/** What a profile of `model` draws on either surface: its vendor's mark, or the chip. */
const markOf = (model: string) => {
  const meta = modelVendorMeta(model) as { vendor: string; icon: unknown };
  return meta.icon ? meta.vendor : "PhCpu";
};

const themes = THEMES as { id: string; scheme: string; vars: Record<string, string> }[];
const kvOf = (theme: string) => ({ "mistermorph.theme": theme });
const fill = (theme: (typeof themes)[number]) => `${theme.vars.logo.toLowerCase()}ff`;

/** `id` shows as a plate filled with the theme's `logo`: a circle, or a square. */
function expectPlate(app: App, theme: (typeof themes)[number], id: string, shape: "circle" | "square" = "circle") {
  const at = `${id}.${shape}`;
  expect(`${at} ${app.viewStyle(`id:${at}`)?.backgroundColor}`).toBe(`${at} ${fill(theme)}`);
  expect(`${at} ${app.viewStyle(`id:${at}`)?.effectiveOpacity}`).toBe(`${at} 1`);
}

const chatApi = {
  "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
  "GET /proxy:/tasks": { body: { items: [] } },
  "GET /proxy:/llm/profiles": LLM_PROFILES,
};

function agentSettings() {
  return {
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    llm: {
      inference_provider: "anthropic_compatible",
      model: "claude-opus-5-5",
      current_profile: "",
      profiles: SETTINGS_PROFILES.map(([name, model, provider]) => ({ name, inference_provider: provider, model })),
      fallback_profiles: [],
    },
    tools: {},
    mcp: { servers: [] },
    config_values: {},
    field_states: {},
  };
}

test("a vendor has one artwork for its providers and its models", () => {
  const orange = inferenceProviderLogo("anthropic").src;
  expect(!!orange).toBe(true);
  for (const value of ["anthropic_compatible", " Anthropic_Compatible ", "claude_compatible", "claude_ai_compatible"]) {
    expect(inferenceProviderLogo(value).src).toBe(orange);
  }
  for (const model of ["claude-opus-5-5", "Claude-3-Haiku", "anthropic/claude-sonnet-5-5", "openrouter/anthropic/claude-opus-5-5"]) {
    expect(modelVendorMeta(model).icon).toBe(orange);
    expect(modelVendorMeta(model).label).toBe("Anthropic");
  }
  // Other vendors show their own, the same on both sides, and what is not known shows none.
  for (const [provider, model] of [["openai", "gpt-5.2"], ["gemini", "gemini-3"], ["xai", "grok-4"], ["kimi", "kimi-k2"], ["meta", "muse-spark-1"]]) {
    expect(inferenceProviderLogo(provider).src).toBe(modelVendorMeta(model).icon);
    expect(inferenceProviderLogo(provider).src === orange).toBe(false);
  }
  expect(inferenceProviderLogo("someone_else").src).toBe("");
  expect(modelVendorMeta("house-model-7").icon).toBe("");
});

test("a mark keeps inside its plate: a square one's corners inside a circle", () => {
  for (const size of [20, 22, 24, 28, 32]) {
    const inCircle = logoMarkSize(size, "circle");
    // Padded on every side, by whole points, and its diagonal within the circle.
    expect((size - inCircle) % 2).toBe(0);
    expect(inCircle * Math.SQRT2 < size).toBe(true);
    expect(inCircle >= size * 0.6).toBe(true);
    const inSquare = logoMarkSize(size, "square");
    expect((size - inSquare) % 2).toBe(0);
    expect(inSquare > inCircle && inSquare <= size - 4).toBe(true);
  }
});

for (const theme of themes) {
  test(`${theme.id}: the composer's picker and its list draw every profile on a filled circle`, async () => {
    for (const width of [1280, 390]) {
      const { app } = await openConsole({ location: "/e/default/chat/topic-1", kv: kvOf(theme.id), width, height: 844, api: chatApi });
      await app.waitFor("id:chat-composer-profile");
      expectPlate(app, theme, "chat-composer-profile-logo");
      await app.press("label:LLM profile: Default");
      await app.waitFor("text:house");
      for (const value of ["default", ...MODELS.map(([name]) => name)]) expectPlate(app, theme, `chat-composer-profile-logo-${value}`);
      // The names stay in the list; the row is chosen by name as before.
      for (const [name] of MODELS) expect(app.count(`label:${name}`) > 0).toBe(true);
      await app.press("text:house");
      await app.waitFor("label:LLM profile: house");
      expectPlate(app, theme, "chat-composer-profile-logo");
      expect(app.count("id:chat-composer-profile-icon.PhCpu")).toBe(1);
      expect(app.count("id:chat-composer-profile-name")).toBe(width === 390 ? 0 : 1);
    }
  });

  test(`${theme.id}: Settings draws every profile on a filled circle, its fallback included`, async () => {
    const { app } = await openConsole({
      location: "/e/default/settings/agent",
      kv: kvOf(theme.id),
      height: 1600,
      api: { "GET /settings/agent": { body: agentSettings() } },
    });
    await app.waitFor("id:settings-profile-claude");
    for (const [name] of SETTINGS_PROFILES) expectPlate(app, theme, `settings-profile-logo-${name}`);
    // A model of no known vendor, and no model: the chip, with no initials on the plate.
    for (const name of ["house", "blank"]) {
      expect(app.count(`id:settings-profile-icon-${name}.PhCpu`)).toBe(1);
      for (const initials of ["LLM", "A", "O"]) expect(app.shows(`id:settings-profile-logo-${name}.circle >> text:${initials}`)).toBe(false);
    }
    // The profile open beside the list (selected) keeps its circle.
    await app.press("id:settings-profile-routed");
    await app.waitFor("id:settings-profile-pane");
    expectPlate(app, theme, "settings-profile-logo-routed");
  });
}

test("a profile shows one mark in the composer's list and in Settings: its model's, whatever its provider", async () => {
  // The same models on both sides, and the one rule both follow.
  for (const [name, model] of MODELS) expect(SETTINGS_PROFILES.find((item) => item[0] === name)?.[1]).toBe(model);
  expect(SETTINGS_PROFILES.map(([name, model]) => `${name} ${markOf(model)}`)).toEqual([
    "claude anthropic", "routed anthropic", "grok xai", "cheap openai", "house PhCpu", "blank PhCpu",
  ]);

  const settings = (await openConsole({ location: "/e/default/settings/agent", height: 1600, api: { "GET /settings/agent": { body: agentSettings() } } })).app;
  await settings.waitFor("id:settings-profile-claude");
  // Settings names each row's mark by its vendor: the model's, not the provider's.
  for (const [name, model] of SETTINGS_PROFILES) expect(`${name} ${settings.count(`id:settings-profile-icon-${name}.${markOf(model)}`)}`).toBe(`${name} 1`);

  const chat = (await openConsole({ location: "/e/default/chat/topic-1", width: 1280, height: 844, api: chatApi })).app;
  await chat.waitFor("id:chat-composer-profile");
  let chosen = "Default";
  for (const [name, model] of MODELS) {
    await chat.press(`label:LLM profile: ${chosen}`);
    await chat.waitFor(`text:${name}`);
    await chat.press(`text:${name}`);
    await chat.waitFor(`label:LLM profile: ${name}`);
    chosen = name;
    // The composer draws an image or the chip (it names no vendor): the same as Settings' row does.
    const drawn = chat.count("id:chat-composer-profile-icon.PhCpu") === 1 ? "PhCpu" : chat.count("id:chat-composer-profile-icon.image") === 1 ? "image" : "none";
    const inSettings = settings.count(`id:settings-profile-icon-${name}.PhCpu`) === 1 ? "PhCpu" : "image";
    expect(`${name} ${drawn}`).toBe(`${name} ${markOf(model) === "PhCpu" ? "PhCpu" : "image"}`);
    expect(`${name} ${drawn}`).toBe(`${name} ${inSettings}`);
  }
  // No known vendor: the chip on both sides.
  expect(chat.count("id:chat-composer-profile-icon.PhCpu")).toBe(1);
  expect(settings.count("id:settings-profile-icon-house.PhCpu")).toBe(1);
  expect(settings.shows("id:settings-profile-logo-house.circle >> text:A")).toBe(false);
});

test("the provider picker draws every provider on a filled square, the chosen one included", async () => {
  for (const theme of themes) {
    const { app } = await openConsole({
      location: "/e/default/settings/agent",
      kv: kvOf(theme.id),
      height: 1600,
      api: { "GET /settings/agent": { body: agentSettings() } },
    });
    await app.waitFor("id:llm-provider-trigger");
    expectPlate(app, theme, "llm-provider-logo", "square");
    await app.press("id:llm-provider-trigger");
    await app.waitFor("id:inference-provider-dialog");
    for (const group of ["compatible", "api"]) {
      if (group === "api") await app.press("text:API Access");
      const values = (SETUP_PROVIDER_OPTIONS as { value: string; group: string }[]).filter((item) => item.group === group).map((item) => item.value)
        // Not offered for a model (the decision model's own).
        .filter((value) => value !== "typesafe");
      expect(values.length > 1).toBe(true);
      for (const value of values) {
        await app.waitFor(`id:inference-provider-logo-${value}.square`);
        expectPlate(app, theme, `inference-provider-logo-${value}`, "square");
      }
    }
  }
});

test("a TODO's profile list draws every profile on a filled circle", async () => {
  for (const theme of themes) {
    const { app } = await openConsole({
      location: "/e/default/todo",
      kv: kvOf(theme.id),
      api: {
        "GET /proxy:/todo/tasks": {
          body: { path: "/state/TODO.md", tasks: [{ id: "task-1", title: "Review", enabled: true, cron: "0 9 * * *", tz: "UTC", content: "", llm_profile: "gone" }], system_tasks: [], chat_options: [], runs: [], llm_default_model: "gpt-5.2", llm_profiles: LLM_PROFILES.body.items },
        },
        "GET /proxy:/todo/runs": { body: { runs: [] } },
        "GET /proxy:/heartbeat/workflows": { body: { items: [] } },
        "GET /proxy:/llm/profiles": LLM_PROFILES,
      },
    });
    await app.waitFor("id:todo-item-task-1");
    await app.press("id:todo-item-task-1");
    await app.waitFor("id:todo-llm-profile");
    await app.press("id:todo-llm-profile");
    await app.waitFor("text:house");
    for (const value of ["default", ...MODELS.map(([name]) => name)]) expectPlate(app, theme, `todo-profile-logo-${value}`);
  }
});

test("the Stats ledger draws every model on a filled circle", async () => {
  const models = [
    { model: "claude-opus-5-5", requests: 2, total_tokens: 4, input_tokens: 2, total_cost: 1 },
    { model: "house-model-7", requests: 1, total_tokens: 2, input_tokens: 1, total_cost: 1 },
  ];
  for (const theme of themes) {
    const { app } = await openConsole({
      location: "/e/default/stats",
      kv: kvOf(theme.id),
      height: 2400,
      api: {
        "GET /proxy:/stats/llm/usage": { body: { updated_at: NOW, summary: { requests: 3, total_tokens: 6, input_tokens: 3, total_cost: 2, cost_currency: "USD" }, api_hosts: [], models } },
      },
    });
    await app.press("role:tab[By Model]");
    await app.waitFor("id:stats-ledger-models-cost-logo-claude-opus-5-5.circle");
    for (const item of models) expectPlate(app, theme, `stats-ledger-models-cost-logo-${item.model}`);
  }
});
