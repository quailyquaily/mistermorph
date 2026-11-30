// The Models page's arithmetic (lib/core/models-library.js).
//   node --test lib/core/models-library.test.mjs
import assert from "node:assert/strict";
import test from "node:test";
import {
  buildLibrary,
  formatCost,
  formatRate,
  formatTimes,
  formatTokens,
  groupCounts,
  INPUT_SCALE,
  logPosition,
  mapScales,
  matchesFilter,
  normalizeModels,
  priceRequest,
  ratesFor,
  sliderToTokens,
  tokensToSlider,
} from "./models-library.js";

const PAYLOAD = {
  models: [
    {
      provider: "openai",
      model: "gpt-6.2-astra",
      input: 8,
      output: 40,
      cached_input: 0.4,
      cache_write: 10,
      context_window_tokens: 1050000,
      latest: true,
      tiers: [
        { max_input_tokens: 272000, input: 8, output: 40, cached_input: 0.4 },
        { input: 16, output: 60, cached_input: 0.8 },
      ],
    },
    { provider: "anthropic", model: "claude-fable-5-2", input: 8, output: 40, cached_input: 0.2, context_window_tokens: 1000000, latest: true },
    { provider: "openai", model: "gpt-5.5-pro", input: 30, output: 180, latest: false },
    { provider: "deepseek", model: "deepseek-v4-pro", input: 0.66, output: 1.98, cached_input: 0.022, latest: true },
    { provider: "openai", model: "unpriced", input: 0, output: 5 },
    { provider: "openai", model: "", input: 1, output: 1 },
  ],
};
const MODELS = normalizeModels(PAYLOAD);
const byName = (name) => MODELS.find((model) => model.name === name);
const AGENT = { input: 400000, output: 20000, cache: 85 };

test("the models of a response: priced ones only, a provider group each, tiers only where the price changes", () => {
  assert.deepEqual(MODELS.map((model) => model.name), ["gpt-6.2-astra", "claude-fable-5-2", "gpt-5.5-pro", "deepseek-v4-pro"]);
  assert.equal(byName("gpt-6.2-astra").group, "openai");
  assert.equal(byName("deepseek-v4-pro").group, "other");
  assert.equal(byName("gpt-6.2-astra").tiers.length, 2);
  assert.equal(byName("claude-fable-5-2").tiers.length, 0);
  assert.equal(byName("gpt-5.5-pro").context, 0);
  assert.deepEqual(normalizeModels(null), []);
  assert.deepEqual(normalizeModels({ models: "nope" }), []);
});

test("a request is billed at the tier its input falls in", () => {
  const astra = byName("gpt-6.2-astra");
  assert.deepEqual([ratesFor(astra, 272000).input, ratesFor(astra, 272000).long], [8, false]);
  assert.deepEqual([ratesFor(astra, 272001).input, ratesFor(astra, 272001).output, ratesFor(astra, 272001).long], [16, 60, true]);
  assert.equal(ratesFor(byName("claude-fable-5-2"), 900000).long, false);
});

test("a request's cost: fresh input, cached input and output, at the rates it was billed at", () => {
  // 400k in (85% cached) and 20k out past the 272k tier: 60k at $16, 340k at $0.80, 20k at $60.
  const astra = priceRequest(byName("gpt-6.2-astra"), AGENT);
  assert.equal(astra.long, true);
  assert.ok(Math.abs(astra.parts.input - 0.96) < 1e-9);
  assert.ok(Math.abs(astra.parts.cached - 0.272) < 1e-9);
  assert.ok(Math.abs(astra.parts.output - 1.2) < 1e-9);
  assert.ok(Math.abs(astra.cost - 2.432) < 1e-9);
  // One rate at every size.
  const fable = priceRequest(byName("claude-fable-5-2"), AGENT);
  assert.ok(Math.abs(fable.cost - (0.48 + 0.068 + 0.8)) < 1e-9);
  // A model with no cached rate does not cache: the whole input is at the input rate.
  const pro = priceRequest(byName("gpt-5.5-pro"), AGENT);
  assert.ok(Math.abs(pro.parts.input + pro.parts.cached - 12) < 1e-9);
});

test("the filter: the latest generation unless every one is asked for, a provider group, a search", () => {
  const pro = byName("gpt-5.5-pro");
  assert.equal(matchesFilter(pro, { scope: "latest" }), false);
  assert.equal(matchesFilter(pro, { scope: "all" }), true);
  assert.equal(matchesFilter(pro, { scope: "all", group: "anthropic" }), false);
  assert.equal(matchesFilter(byName("deepseek-v4-pro"), { scope: "latest", group: "other" }), true);
  assert.equal(matchesFilter(byName("claude-fable-5-2"), { scope: "latest", query: " FABLE " }), true);
  // By the provider's name as it is written, too.
  assert.equal(matchesFilter(byName("claude-fable-5-2"), { scope: "latest", query: "anthropic" }), true);
  assert.equal(matchesFilter(byName("claude-fable-5-2"), { scope: "latest", query: "gpt" }), false);
});

test("the lists: ranks within the scope, rows by the sort, the scope's ends for the bars", () => {
  const latest = buildLibrary(MODELS, AGENT, { scope: "latest", group: "all" });
  assert.equal(latest.all.length, 4);
  assert.deepEqual(latest.scope.map((model) => model.name), ["gpt-6.2-astra", "claude-fable-5-2", "deepseek-v4-pro"]);
  assert.equal(latest.ranks.get("openai/gpt-6.2-astra"), 1);
  assert.equal(latest.ranks.has("openai/gpt-5.5-pro"), false);
  assert.ok(latest.dearest > latest.cheapest && latest.cheapest > 0);
  const every = buildLibrary(MODELS, AGENT, { scope: "all", group: "openai" }, "input");
  assert.deepEqual(every.rows.map((model) => model.name), ["gpt-5.5-pro", "gpt-6.2-astra"]);
  assert.equal(every.ranks.get("openai/gpt-5.5-pro"), 1);
  assert.deepEqual(buildLibrary(MODELS, AGENT, { scope: "latest", query: "nothing" }).rows, []);
  assert.deepEqual(groupCounts(MODELS, "latest"), { all: 3, other: 1, openai: 1, anthropic: 1, zai: 0, gemini: 0, moonshot: 0, minimax: 0, xai: 0 });
  assert.equal(groupCounts(MODELS, "all").openai, 2);
});

test("the map's scales hold every model, and the sliders' scales round to two figures", () => {
  const priced = buildLibrary(MODELS, AGENT, { scope: "all" }).all;
  const scales = mapScales(priced);
  for (const model of priced) {
    const x = logPosition(model.rates.input, scales.input.low, scales.input.high);
    const y = logPosition(model.rates.output, scales.output.low, scales.output.high);
    assert.ok(x > 0 && x < 1 && y > 0 && y < 1, model.name);
  }
  assert.ok(scales.input.ticks.includes(1) && scales.output.ticks.includes(20));
  assert.equal(logPosition(0, 1, 10), 0);
  assert.equal(sliderToTokens(0, INPUT_SCALE), 1000);
  assert.equal(sliderToTokens(100, INPUT_SCALE), 1000000);
  assert.equal(sliderToTokens(tokensToSlider(400000, INPUT_SCALE), INPUT_SCALE), 410000);
  assert.equal(tokensToSlider(1000000, INPUT_SCALE), 100);
});

test("the words: costs, rates, tokens and how many times the cheapest", () => {
  assert.deepEqual([formatCost(123.4), formatCost(2.432), formatCost(0.0867), formatCost(0.0034), formatCost(0)], ["$123", "$2.43", "$0.087", "$0.0034", "$0"]);
  assert.deepEqual([formatRate(8), formatRate(0.4), formatRate(0.022), formatRate(0)], ["$8.00", "$0.4", "$0.022", "—"]);
  assert.deepEqual([formatTokens(1050000), formatTokens(1000000), formatTokens(272000), formatTokens(0)], ["1.05M", "1M", "272k", "—"]);
  assert.deepEqual([formatTimes(7.2, 0.1), formatTimes(0.34, 0.1), formatTimes(0.1, 0.1), formatTimes(1, 0)], ["×72", "×3.4", "", ""]);
});
