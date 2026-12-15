// The marks of providers, models and LLM profiles as drawn (components/shared/LogoMark.tsx): every
// LLM profile's, its fallback included, on a filled circle in each theme, wherever profiles show;
// and the one artwork each vendor has, whichever surface asks.
import { expect, test } from "nsh/test";
import { logoMarkSize } from "../components/shared/LogoMark";
import { inferenceProviderLogo } from "../lib/core/inference-provider-logos.js";
import { modelVendorMeta } from "../lib/core/model-vendor.js";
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
