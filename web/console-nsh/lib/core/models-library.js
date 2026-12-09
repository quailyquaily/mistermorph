// The Models page's arithmetic (pages/models/ModelsPage.tsx), with nothing of nsh in it: what a
// request costs on each priced model, which models a search and a provider leave, and where a
// model sits on the price map. GET /models/library gives the models (internal/modelslibrary):
// prices in USD per 1M tokens, the tiers of a model whose price grows with a request's input, its
// context window and whether it is of its provider's latest generation.

/** The providers with a colour of their own on the map, largest first; the rest share one (`other`). */
export const PROVIDER_GROUPS = ["openai", "anthropic", "zai", "gemini", "moonshot", "minimax", "xai"];
export const OTHER_GROUP = "other";
/** How each provider is written. One not named here is shown as the catalog writes it. */
export const PROVIDER_NAMES = {
  openai: "OpenAI",
  anthropic: "Anthropic",
  zai: "Z.ai",
  gemini: "Gemini",
  moonshot: "Moonshot",
  minimax: "MiniMax",
  xai: "xAI",
  deepseek: "DeepSeek",
  mistral: "Mistral",
  cohere: "Cohere",
  sakana: "Sakana",
  groq: "Groq",
  meta: "Meta",
  qwen: "Qwen",
};

/** A request to price: its input and output tokens, and the share of the input read from cache (0 to 100). */
export const REQUEST_PRESETS = [
  { id: "chat", input: 12000, output: 1000, cache: 50 },
  { id: "agent", input: 400000, output: 20000, cache: 85 },
  { id: "document", input: 800000, output: 4000, cache: 0 },
];
export const DEFAULT_REQUEST = { input: 400000, output: 20000, cache: 85 };

/** The sliders' scales: tokens on logarithmic ones (1k to 1M in, 100 to 100k out). */
export const INPUT_SCALE = { min: 1000, decades: 3 };
export const OUTPUT_SCALE = { min: 100, decades: 3 };

const number = (value) => {
  const n = Number(value);
  return Number.isFinite(n) && n > 0 ? n : 0;
};

const rates = (raw) => ({
  input: number(raw?.input),
  output: number(raw?.output),
  cached: number(raw?.cached_input),
  write: number(raw?.cache_write),
});

/** The models of a /models/library response, as the page uses them; anything unpriced is left out. */
export function normalizeModels(payload) {
  const list = Array.isArray(payload?.models) ? payload.models : [];
  const models = [];
  for (const raw of list) {
    const name = String(raw?.model || "").trim();
    const provider = String(raw?.provider || "").trim().toLowerCase();
    const base = rates(raw);
    if (!name || !base.input || !base.output) continue;
    const tiers = (Array.isArray(raw?.tiers) ? raw.tiers : []).map((tier) => ({ ...rates(tier), max: number(tier?.max_input_tokens) })).filter((tier) => tier.input && tier.output);
    models.push({
      id: `${provider}/${name}`,
      name,
      provider,
      group: PROVIDER_GROUPS.includes(provider) ? provider : OTHER_GROUP,
      ...base,
      // More than one tier: the price depends on the request's input tokens.
      tiers: tiers.length > 1 ? tiers : [],
      context: number(raw?.context_window_tokens),
      latest: raw?.latest === true,
    });
  }
  return models;
}

/** A provider's name as it is written. */
export function providerName(provider) {
  return PROVIDER_NAMES[provider] || provider || "";
}

/** The rates `model` bills a request of `input` tokens at, and whether they are past its first tier. */
export function ratesFor(model, input) {
  const tiers = model?.tiers || [];
  for (let i = 0; i < tiers.length; i++) {
    if (!tiers[i].max || input <= tiers[i].max) return { ...tiers[i], long: i > 0 };
  }
  if (tiers.length > 0) return { ...tiers[tiers.length - 1], long: true };
  return { input: model.input, output: model.output, cached: model.cached, write: model.write, long: false };
}

/**
 * What `request` costs on `model`, in USD: the input not read from cache at the input rate, the
 * rest at the cached rate (the input rate where the model has none: it does not cache), and the
 * output. `rates` are the ones it was billed at.
 */
export function priceRequest(model, request) {
  const now = ratesFor(model, request.input);
  const share = Math.min(100, Math.max(0, number(request.cache))) / 100;
  const cachedRate = now.cached || now.input;
  const parts = {
    input: (request.input * (1 - share) * now.input) / 1e6,
    cached: (request.input * share * cachedRate) / 1e6,
    output: (request.output * now.output) / 1e6,
  };
  return { ...model, rates: now, long: now.long, parts, cost: parts.input + parts.cached + parts.output };
}

/** Whether `model` is among those `filter` leaves: its scope (`latest` or `all`), provider group and search text. */
export function matchesFilter(model, filter) {
  if (filter.scope !== "all" && !model.latest) return false;
  if (filter.group && filter.group !== "all" && model.group !== filter.group) return false;
  const query = String(filter.query || "").trim().toLowerCase();
  if (!query) return true;
  return model.name.toLowerCase().includes(query) || model.provider.includes(query) || providerName(model.provider).toLowerCase().includes(query);
}

const SORT_KEYS = {
  cost: (model) => model.cost,
  input: (model) => model.rates.input,
  output: (model) => model.rates.output,
  context: (model) => model.context,
};
export const SORTS = Object.keys(SORT_KEYS);

/**
 * The page's lists for `request` and `filter`:
 * - `all`: every model priced, in the catalog's order (the map's dots: one stays where it is in
 *   the list, so it glides when its price changes);
 * - `scope`: the scope's models by cost, dearest first; a model's rank is its place here;
 * - `rows`: what the filter leaves, by `sort` (dearest or largest first);
 * - `cheapest` and `dearest`: the scope's ends, for the cost bars' scale.
 */
export function buildLibrary(models, request, filter, sort = "cost") {
  const all = models.map((model) => priceRequest(model, request));
  const inScope = all.filter((model) => filter.scope === "all" || model.latest);
  const scope = [...inScope].sort((a, b) => b.cost - a.cost);
  const ranks = new Map(scope.map((model, index) => [model.id, index + 1]));
  const key = SORT_KEYS[sort] || SORT_KEYS.cost;
  const rows = all.filter((model) => matchesFilter(model, filter)).sort((a, b) => key(b) - key(a) || b.cost - a.cost);
  return {
    all,
    scope,
    rows,
    ranks,
    cheapest: scope.length ? scope[scope.length - 1].cost : 0,
    dearest: scope.length ? scope[0].cost : 0,
  };
}

/** How many of `models` each provider group has within `scope`: `{ all, openai, …, other }`. */
export function groupCounts(models, scope) {
  const counts = { all: 0, [OTHER_GROUP]: 0 };
  for (const group of PROVIDER_GROUPS) counts[group] = 0;
  for (const model of models) {
    if (scope !== "all" && !model.latest) continue;
    counts.all += 1;
    counts[model.group] = (counts[model.group] || 0) + 1;
  }
  return counts;
}

/* ---------- scales ---------- */

/** Where `value` lies between `low` and `high` on a logarithmic scale, 0 to 1 (clamped). */
export function logPosition(value, low, high) {
  if (!(value > 0) || !(low > 0) || !(high > low)) return 0;
  return Math.min(1, Math.max(0, (Math.log10(value) - Math.log10(low)) / (Math.log10(high) - Math.log10(low))));
}

/**
 * The map's two scales for `models` (priced): from under the cheapest to over the dearest rate on
 * each axis, with room at both ends, and the round prices that lie inside as ticks.
 */
export function mapScales(models) {
  const axis = (pick) => {
    const values = models.map(pick).filter((value) => value > 0);
    if (values.length === 0) return { low: 0.1, high: 100, ticks: [1, 10] };
    const low = Math.min(...values) / 1.6;
    const high = Math.max(...values) * 1.6;
    const ticks = [0.1, 1, 5, 20, 100].filter((tick) => tick > low * 1.15 && tick < high / 1.15);
    return { low, high, ticks };
  };
  return { input: axis((model) => model.rates.input), output: axis((model) => model.rates.output) };
}

/** A slider's position (0 to 100) for `tokens` on a logarithmic `scale`. */
export function tokensToSlider(tokens, scale) {
  return Math.round(logPosition(tokens, scale.min, scale.min * 10 ** scale.decades) * 100);
}

/** The tokens at a slider's position, rounded to two figures (12,000, 400,000). */
export function sliderToTokens(position, scale) {
  const raw = scale.min * 10 ** ((Math.min(100, Math.max(0, Number(position) || 0)) / 100) * scale.decades);
  const unit = 10 ** Math.max(0, Math.floor(Math.log10(raw)) - 1);
  return Math.round(raw / unit) * unit;
}

/* ---------- words ---------- */

/** A cost in dollars: two decimals from a dollar up, more below it so a small one is not "$0.00". */
export function formatCost(value) {
  const n = Number(value) || 0;
  if (n >= 100) return `$${n.toFixed(0)}`;
  if (n >= 1) return `$${n.toFixed(2)}`;
  if (n >= 0.01) return `$${n.toFixed(3)}`;
  if (n > 0) return `$${n.toFixed(4)}`;
  return "$0";
}

/** A price per 1M tokens; a dash where there is none. */
export function formatRate(value) {
  const n = Number(value) || 0;
  if (!n) return "—";
  if (n >= 1) return `$${n.toFixed(2)}`;
  return `$${String(Number(n.toPrecision(3)))}`;
}

/** A token count in short: 272k, 1M, 1.05M; a dash for none. */
export function formatTokens(value) {
  const n = Number(value) || 0;
  if (!n) return "—";
  if (n >= 1e6) return `${Number((n / 1e6).toFixed(2))}M`;
  if (n >= 1000) return `${Math.round(n / 1000)}k`;
  return String(n);
}

/** How many times the cheapest a cost is: "×72", "×3.4", or "" for the cheapest itself. */
export function formatTimes(cost, cheapest) {
  if (!(cheapest > 0) || !(cost > 0)) return "";
  const times = cost / cheapest;
  if (times < 1.05) return "";
  return `×${times >= 10 ? Math.round(times) : times.toFixed(1)}`;
}
