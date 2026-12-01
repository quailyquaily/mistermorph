// The Models page (pages/models/ModelsPage.tsx): what the models cost. It opens from Usage, prices
// one request on every model the catalog prices, shows the latest generation unless every one is
// asked for, pins the model looked at when the filter leaves it out, and scrolls as one page.
import { type App, expect, test } from "nsh/test";
import { LOCAL_REF, openConsole, scrollProbe } from "./harness";

const tier = (max: number | undefined, input: number, output: number, cached: number) => ({ ...(max ? { max_input_tokens: max } : {}), input, output, cached_input: cached });
const MODELS = [
  { provider: "openai", model: "gpt-6.2-astra", input: 8, output: 40, cached_input: 0.4, context_window_tokens: 1050000, latest: true, tiers: [tier(272000, 8, 40, 0.4), tier(undefined, 16, 60, 0.8)] },
  { provider: "anthropic", model: "claude-fable-5-2", input: 8, output: 40, cached_input: 0.2, context_window_tokens: 1000000, latest: true },
  { provider: "anthropic", model: "claude-haiku-5-5", input: 0.1, output: 0.5, cached_input: 0.01, context_window_tokens: 1000000, latest: true },
  { provider: "deepseek", model: "deepseek-v4-pro", input: 0.66, output: 1.98, cached_input: 0.022, context_window_tokens: 1000000, latest: true },
  { provider: "openai", model: "gpt-5.5-pro", input: 30, output: 180, latest: false },
  // Enough older ones for the page to scroll well past the list's first rows.
  ...Array.from({ length: 12 }, (_, i) => ({ provider: "zai", model: `GLM-4.${i}`, input: 0.5 + i * 0.1, output: 2 + i * 0.2, latest: false })),
];
const USAGE = { body: { summary: { requests: 1, total_tokens: 2, total_cost: 0.5 }, api_hosts: [], models: [] } };
const API = { "GET /proxy:/models/library": { body: { models: MODELS, latest_checked_at: "2026-12-01" } }, "GET /proxy:/stats/llm/usage": USAGE };

const open = (location = "/e/default/models", extra = {}) => openConsole({ location, api: API, ...extra });
const row = (id: string) => `id:models-row-${id}`;
/** Opens the dropdown with test id `id` and chooses the option that reads `option`. */
const choose = async (app: App, id: string, option: string) => {
  await app.press(`id:${id}`);
  await app.waitFor(`text:${option}`);
  await app.press(`text:${option}`);
};
/** Whether the text with test id `id` is there and `text` is on screen (a caps label is drawn in capitals). */
const reads = (app: { count(selector: string): number; texts(): string[] }, id: string, text: string) =>
  app.count(`id:${id}`) > 0 && app.texts().some((shown) => shown === text || shown === text.toUpperCase());

test("Usage's bar opens the Models page, and its back arrow goes back to Usage", async () => {
  const { app } = await open("/e/default/stats");
  await app.waitFor("id:stats-open-models");
  await app.press("id:stats-open-models");
  await app.waitFor("id:models-page");
  await app.waitFor("id:models-selected-name");
  await app.press("id:models-back");
  await app.waitFor("id:stats-page");
  expect(app.shows("id:models-page")).toBe(false);
});

test("the latest generation by default, by what the request costs; every generation on request", async () => {
  const { app } = await open();
  await app.waitFor(row("openai/gpt-6.2-astra"));
  // The four latest, the dearest first and looked at: an agent run past GPT-6.2 Astra's 272k tier.
  expect(reads(app, "models-shown", "4 models")).toBe(true);
  expect(app.count(row("openai/gpt-5.5-pro"))).toBe(0);
  expect(reads(app, "models-selected-name", "gpt-6.2-astra")).toBe(true);
  expect(reads(app, "models-selected-rank", "#1 of 4")).toBe(true);
  expect(app.texts()).toContain("$2.43");
  expect(app.texts().some((text) => text.startsWith("Billed at the long-context rates: over 272k input tokens"))).toBe(true);
  // Its dot stands at the long-context rates, and a ring where it stood before.
  expect(reads(app, "models-cross-input", "$16.00")).toBe(true);
  expect(reads(app, "models-cross-output", "$60.00")).toBe(true);
  expect(app.count("id:models-ghost-openai/gpt-6.2-astra")).toBe(1);
  expect(app.shows("id:models-scope >> text:Latest · 4")).toBe(true);
  // The provider chips count the scope, and are the map's legend: none for a provider with no model in it.
  expect(app.shows("id:models-group-all >> text:4")).toBe(true);
  expect(app.shows("id:models-group-anthropic >> text:2")).toBe(true);
  expect(app.count("id:models-group-zai")).toBe(0);

  // Pressed, it is the one looked at whatever joins the list (unpressed, the top of the list is).
  await app.press(row("openai/gpt-6.2-astra"));
  await choose(app, "models-scope", "Every generation · 17");
  await app.waitFor(row("openai/gpt-5.5-pro"));
  expect(reads(app, "models-shown", "17 models")).toBe(true);
  expect(app.shows("id:models-scope >> text:Every generation · 17")).toBe(true);
  expect(app.shows("id:models-group-zai >> text:12")).toBe(true);
  // The older one is dearer: the model looked at is second now, and stays looked at.
  expect(reads(app, "models-selected-name", "gpt-6.2-astra")).toBe(true);
  expect(reads(app, "models-selected-rank", "#2 of 17")).toBe(true);
});

test("a workload under the tier bills the standard rates, and the page says where they end", async () => {
  const { app } = await open();
  await app.waitFor(row("openai/gpt-6.2-astra"));
  expect(app.shows("id:models-presets >> text:An agent run")).toBe(true);
  await choose(app, "models-presets", "A chat turn");
  await app.waitUntil(() => reads(app, "models-cross-input", "$8.00"));
  expect(app.count("id:models-ghost-openai/gpt-6.2-astra")).toBe(0);
  expect(app.texts().some((text) => text.startsWith("At the standard rates. Over 272k input tokens"))).toBe(true);
  expect(reads(app, "models-input-tokens-value", "12,000")).toBe(true);
  expect(reads(app, "models-cache-share-value", "50%")).toBe(true);
  expect(app.shows("id:models-presets >> text:A chat turn")).toBe(true);
  // A model with one price says so.
  await app.press(row("anthropic/claude-fable-5-2"));
  await app.waitUntil(() => reads(app, "models-selected-name", "claude-fable-5-2"));
  expect(app.texts()).toContain("One rate at every request size.");
});

test("a request the faders made is no workload: the dropdown says Custom, and a workload takes it back", async () => {
  const { app } = await open();
  await app.waitFor(row("openai/gpt-6.2-astra"));
  expect(app.shows("id:models-presets >> text:An agent run")).toBe(true);
  // By keyboard, as far as the first fader (the headless engine drags no Slider).
  for (let i = 0; i < 30 && !app.shows("id:models-presets >> text:Custom"); i += 1) {
    await app.keyboard.press("tab");
    await app.keyboard.press("right");
  }
  await app.waitFor("id:models-presets >> text:Custom");
  await choose(app, "models-presets", "An agent run");
  await app.waitUntil(() => reads(app, "models-cache-share-value", "85%"));
  expect(app.count("id:models-presets >> text:Custom")).toBe(0);
});

test("the providers are apart from the generations and the search", async () => {
  const { app } = await open();
  await app.waitFor(row("openai/gpt-6.2-astra"));
  expect(app.count("id:models-filter >> id:models-provider")).toBe(1);
  expect(app.count("id:models-provider >> id:models-group-all")).toBe(1);
  expect(app.count("id:models-provider >> id:models-scope") + app.count("id:models-provider >> id:models-search")).toBe(0);
});

test("a provider and a search narrow the list; the model looked at stays in sight, and nothing found says so", async () => {
  const { app } = await open();
  await app.waitFor(row("openai/gpt-6.2-astra"));
  await app.press(row("openai/gpt-6.2-astra"));
  await app.press("id:models-group-anthropic");
  await app.waitFor(row("openai/gpt-6.2-astra"), { state: "gone" });
  expect(reads(app, "models-shown", "2 of 4")).toBe(true);
  expect(app.count(row("anthropic/claude-fable-5-2")) + app.count(row("anthropic/claude-haiku-5-5"))).toBe(2);
  // The model looked at is not in the list: it is pinned over it.
  expect(app.count("id:models-pinned-openai/gpt-6.2-astra")).toBe(1);
  expect(reads(app, "models-selected-name", "gpt-6.2-astra")).toBe(true);
  await app.press(row("anthropic/claude-haiku-5-5"));
  await app.waitUntil(() => reads(app, "models-selected-name", "claude-haiku-5-5"));
  expect(app.count("id:models-pinned-openai/gpt-6.2-astra")).toBe(0);

  await app.press("id:models-group-all");
  await app.type("id:models-search", "deepseek");
  await app.waitFor(row("anthropic/claude-fable-5-2"), { state: "gone" });
  expect(app.count(row("deepseek/deepseek-v4-pro"))).toBe(1);
  await app.clear("id:models-search");
  await app.type("id:models-search", "no such model");
  await app.waitFor("id:models-none");
  expect(reads(app, "models-shown", "0 of 4")).toBe(true);
  // The model looked at is still there, over the empty list.
  expect(app.count("id:models-pinned-anthropic/claude-haiku-5-5")).toBe(1);
});

test("the list sorts by a price, and a model among the rows is never pinned, however far down", async () => {
  const { app } = await open();
  await app.waitFor(row("openai/gpt-6.2-astra"));
  expect(app.count("id:models-pinned-openai/gpt-6.2-astra")).toBe(0);
  await app.press(row("anthropic/claude-haiku-5-5"));
  await choose(app, "models-scope", "Every generation · 17");
  await app.waitFor(row("openai/gpt-5.5-pro"));
  // Seventeen rows, and the one looked at is the last of them: its row is there, so none is pinned.
  expect(reads(app, "models-selected-rank", "#17 of 17")).toBe(true);
  expect(app.count(row("anthropic/claude-haiku-5-5"))).toBe(1);
  expect(app.count("id:models-pinned-anthropic/claude-haiku-5-5")).toBe(0);
  await app.press("id:models-sort >> text:Input");
  await app.waitFor(row("openai/gpt-5.5-pro"));
  const names = app.texts().filter((text) => /^(gpt|claude|deepseek|GLM)-/.test(text));
  // After the readout's: the dearest input first.
  expect(names.indexOf("gpt-5.5-pro")).toBeGreaterThan(-1);
  expect(names.indexOf("gpt-5.5-pro")).toBeLessThan(names.lastIndexOf("gpt-6.2-astra"));
});

// Where the page is scrolled (lib/scrollMemory.ts, through tests/scrollProbeConsole.tsx).
const PAGE_AREA = `models|${LOCAL_REF}|2|body`;
for (const { name, rowHeight, size } of [
  { name: "desktop", rowHeight: 44, size: { width: 1280, height: 600 } },
  { name: "phone", rowHeight: 52, size: { platform: "android" as const, width: 390, height: 844 } },
]) {
  test(`${name}: every row is laid out, and a scroll over the list is the page's`, async () => {
    const { app } = await open("/e/default/models", { scrollProbe: true, ...size });
    const probe = scrollProbe(app);
    const pageAt = () => probe.live(PAGE_AREA) ?? 0;
    // The probe's posts come without a change of the app, which `waitUntil` waits for.
    const settled = async () => {
      for (let last = -1; last !== pageAt(); ) {
        last = pageAt();
        await app.wait(300);
      }
      return pageAt();
    };
    await app.waitFor(row("openai/gpt-6.2-astra"));
    // Pressed, it stays the one looked at: the hero over the list keeps its height.
    await app.press(row("openai/gpt-6.2-astra"));
    // The foot of the page with the latest generation's four rows.
    await app.scroll("id:models-rows", 5000);
    const four = await settled();
    expect(four).toBeGreaterThan(0);
    await choose(app, "models-scope", "Every generation · 17");
    await app.waitFor(row("zai/GLM-4.11"));
    for (const model of MODELS) expect(app.count(row(`${model.provider}/${model.model}`))).toBe(1);
    // A short scroll over the rows moves the page, and by all of it: the list takes none.
    const before = await settled();
    await app.scroll("id:models-rows", 200);
    expect((await settled()) - before).toBe(200);
    // The page's foot is further down by all thirteen rows that joined, none of them cut off.
    await app.scroll("id:models-rows", 5000);
    expect((await settled()) - four).toBeGreaterThanOrEqual(13 * rowHeight);
  });
}

test("on a phone the page is one column with the same parts, and Back goes to Usage", async () => {
  const { app } = await open("/e/default/models", { platform: "android", width: 390, height: 844 });
  await app.waitFor("id:models-selected-name");
  expect(app.shows("id:models-map")).toBe(true);
  expect(app.shows("id:models-presets")).toBe(true);
  // The dropdowns' lists are the phone's floating paper.
  await app.press("id:models-presets");
  await app.waitFor("id:models-presets-popup");
  await app.press("id:models-presets-popup >> text:A chat turn");
  await app.waitUntil(() => reads(app, "models-input-tokens-value", "12,000"));
  expect(app.shows("id:models-presets >> text:A chat turn")).toBe(true);
  await app.press("id:models-scope");
  await app.waitFor("id:models-scope-popup");
  await app.press("id:models-scope-popup >> text:Every generation · 17");
  await app.waitFor("id:models-group-zai");
  // Back to the request and the generations it opened with.
  await app.press("id:models-presets");
  await app.waitFor("id:models-presets-popup");
  await app.press("id:models-presets-popup >> text:An agent run");
  await app.press("id:models-scope");
  await app.waitFor("id:models-scope-popup");
  await app.press("id:models-scope-popup >> text:Latest · 4");
  await app.waitUntil(() => reads(app, "models-shown", "4 models"));
  // No room for the price columns: a row's two prices are under its name.
  expect(app.texts()).toContain("$16.00 · $60.00");
  await app.press("id:models-back");
  await app.waitFor("id:stats-page");
});

test("a failed load says so, and a catalog with no model has nothing to show", async () => {
  const failed = await openConsole({ location: "/e/default/models", api: { "GET /proxy:/models/library": { status: 500, body: { error: "catalog unreadable" } } } });
  await failed.app.waitFor("id:models-page");
  await failed.app.waitUntil(() => failed.app.texts().some((text) => text.includes("catalog unreadable") || text.includes("Load failed")));
  expect(failed.app.count("id:models-hero")).toBe(0);
  const empty = await openConsole({ location: "/e/default/models", api: { "GET /proxy:/models/library": { body: { models: [] } } } });
  await empty.app.waitFor("text:No prices");
  expect(empty.app.count("id:models-list")).toBe(0);
});
