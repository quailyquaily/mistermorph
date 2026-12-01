import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

const usage = {
  updated_at: "2026-11-06T08:00:00Z",
  projected_records: 1234,
  skipped_records: 2,
  summary: {
    requests: 42,
    total_tokens: 8404,
    input_tokens: 6000,
    output_tokens: 2404,
    cached_input_tokens: 3000,
    total_cost: 53.58,
    input_cost: 40,
    output_cost: 13.58,
    cost_currency: "USD",
  },
  api_hosts: [
    {
      api_host: "api.openai.com",
      requests: 40,
      total_tokens: 8000,
      input_tokens: 5800,
      output_tokens: 2200,
      total_cost: 50,
      cost_currency: "USD",
      models: [{ model: "gpt-5.2", requests: 40, total_tokens: 8000, input_tokens: 5800, cached_input_tokens: 2900, total_cost: 50 }],
    },
  ],
  models: [
    { model: "gpt-5.2", requests: 40, total_tokens: 8000, input_tokens: 5800, cached_input_tokens: 2900, total_cost: 50 },
    { model: "claude-sonnet-4", requests: 2, total_tokens: 404, input_tokens: 200, total_cost: 3.58 },
  ],
};

function day(date: string, cost: number, extra: Record<string, unknown> = {}) {
  return {
    date,
    requests: cost > 0 ? 3 : 0,
    input_tokens: cost * 100,
    output_tokens: cost * 10,
    total_tokens: cost * 110,
    cached_input_tokens: cost * 20,
    total_cost: cost,
    models:
      cost > 0
        ? [
            { model: "gpt-5.2", requests: 2, total_tokens: cost * 100, input_tokens: cost * 90, total_cost: cost - 0.5 },
            { model: "claude-sonnet-4", requests: 1, total_tokens: cost * 10, input_tokens: cost * 10, total_cost: 0.5 },
          ]
        : [],
    ...extra,
  };
}

function daily(days: number) {
  const list = Array.from({ length: days }, (_, i) => {
    const d = new Date(Date.UTC(2026, 10, 7 - (days - 1 - i)));
    return day(d.toISOString().slice(0, 10), i % 3 === 0 ? 2 : 0);
  });
  return {
    to: list[list.length - 1].date,
    days: list,
    summary: { requests: 30, input_tokens: 2000, cached_input_tokens: 400, total_cost: 20, cost_currency: "USD" },
    models: [
      { model: "gpt-5.2", requests: 20, total_tokens: 2000, input_tokens: 1800, cached_input_tokens: 400, total_cost: 15 },
      { model: "claude-sonnet-4", requests: 10, total_tokens: 200, input_tokens: 200, total_cost: 5 },
    ],
  };
}

test("usage shows the summary, the daily chart, and the hosts and models", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { body: usage },
      "GET /proxy:/stats/llm/daily": (request) => ({ body: daily(Number(new URLSearchParams(request.uri!.split("?")[1]).get("days"))) }),
    },
  });
  await app.waitFor("id:stats-page");
  await app.waitFor("$53.58");
  await app.waitFor("8,404"); // total tokens
  await app.waitFor("api.openai.com");
  await app.waitFor("id:stats-daily-plot");
  // The chart opens on the last 7 days.
  await app.waitFor("3/7"); // active days
  // A payload without sources (an older agent) is the single stack: one total, no halves.
  await app.waitFor("RANGE TOTAL");
  expect(await app.shows("id:stats-daily-axis-coder")).toBe(false);
  expect(await app.shows("AGENT TOTAL")).toBe(false);
  const dailyCall = calls.find((call) => call.uri?.startsWith("/stats/llm/daily"));
  expect(dailyCall?.uri).toContain("days=7");

  // Another range asks again for that many days.
  await app.press("role:tab[30D]");
  await app.waitUntil(() => calls.some((call) => call.uri?.includes("days=30")));
  await app.waitFor("10/30"); // active days
  await app.waitFor("$20.00"); // range total

  // Hovering a day shows its models in the tooltip; pressing pins it.
  await app.hover("id:stats-daily-plot");
  await app.waitFor("2 req");
  await app.press("id:stats-daily-plot");

  // A legend entry shows only that model: the range total is its own.
  await app.press("id:stats-daily-legend-claude-sonnet-4");
  await app.waitFor("$0.1667"); // its average per day
  await app.press("id:stats-daily-legend-claude-sonnet-4");
  await app.waitFor("$0.6667");

  // The cache view shows the cache figures.
  await app.press("role:tab[Cache]");
  await app.waitFor("Uncached");

  // By model lists every model.
  await app.press("role:tab[By Model]");
  await app.waitFor("claude-sonnet-4");
});

test("an agent without the daily route says so, and a failing usage call shows its error", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { status: 500, body: { error: "usage store unavailable" } },
      "GET /proxy:/stats/llm/daily": { status: 404, body: { error: "not found" } },
    },
  });
  await app.waitFor("usage store unavailable");
  // Shown in mono caps, as Vue's .stats-daily-empty.
  await app.waitFor("THIS AGENT DOES NOT REPORT DAILY USAGE YET. UPDATE IT TO SEE THIS CHART.");
  await app.waitFor("NO USAGE RECORDS");
});

test("an empty range says there were no requests", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { body: { summary: {}, api_hosts: [], models: [] } },
      "GET /proxy:/stats/llm/daily": { body: { days: [], summary: {}, models: [] } },
    },
  });
  await app.waitFor("NO REQUESTS IN THIS RANGE");
  await app.waitFor("NO USAGE RECORDS");
});

// A range as an agent that splits the usage by source reports it: every day has the agent's own
// calls and coder runs, with claude-opus-5-5 on both sides.
function sourcedDaily(days: number, withCoder = true) {
  const totals = (requests: number, cost: number, extra: Record<string, unknown> = {}) => ({
    requests,
    total_cost: cost,
    total_tokens: cost * 100,
    input_tokens: cost * 100,
    cost_currency: "USD",
    ...extra,
  });
  const model = (name: string, requests: number, cost: number) => ({ model: name, ...totals(requests, cost) });
  const coderCost = withCoder ? 3 : 0;
  const agentDay = { totals: totals(3, 2), models: [model("claude-opus-5-5", 1, 0.5), model("gpt-5.2", 2, 1.5)] };
  const coderDay = withCoder
    ? { totals: totals(2, 3, { cost_estimated: true }), models: [model("claude-opus-5-5", 2, 3)] }
    : { totals: { requests: 0 }, models: [] };
  const list = Array.from({ length: days }, (_, i) => ({
    date: new Date(Date.UTC(2026, 10, 15 - (days - 1 - i))).toISOString().slice(0, 10),
    ...totals(withCoder ? 5 : 3, 2 + coderCost),
    models: [model("claude-opus-5-5", withCoder ? 3 : 1, 0.5 + coderCost), model("gpt-5.2", 2, 1.5)],
    sources: { agent: agentDay, coder: coderDay },
  }));
  return {
    to: list[list.length - 1].date,
    days: list,
    summary: totals(days * (withCoder ? 5 : 3), days * (2 + coderCost)),
    models: [model("claude-opus-5-5", days * (withCoder ? 3 : 1), days * (0.5 + coderCost)), model("gpt-5.2", days * 2, days * 1.5)],
    sources: {
      agent: { summary: totals(days * 3, days * 2), models: [model("claude-opus-5-5", days, days * 0.5), model("gpt-5.2", days * 2, days * 1.5)] },
      coder: withCoder
        ? { summary: totals(days * 2, days * 3, { cost_estimated: true }), models: [model("claude-opus-5-5", days * 2, days * 3)] }
        : { summary: { requests: 0 }, models: [] },
    },
  };
}

test("the daily chart shows agent and coder apart when the range has coder runs", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { body: usage },
      "GET /proxy:/stats/llm/daily": (request) => ({ body: sourcedDaily(Number(new URLSearchParams(request.uri!.split("?")[1]).get("days"))) }),
    },
  });
  await app.waitFor("id:stats-daily-plot");
  // The two halves are named at the ends of the value axis.
  await app.waitFor("id:stats-daily-axis-agent");
  await app.waitFor("id:stats-daily-axis-coder");
  // Two totals and two averages, in place of the one; the coder's cost is marked as list price.
  await app.waitFor("AGENT TOTAL");
  await app.waitFor("CODER TOTAL");
  await app.waitFor("$14.00"); // the agent's 7 days
  await app.waitFor("$21.00"); // the coder's
  await app.waitFor("list price");
  await app.waitFor("AGENT AVG / DAY");
  await app.waitFor("CODER AVG / DAY");
  await app.waitFor("$2.00");
  await app.waitFor("$3.00");
  expect(await app.shows("RANGE TOTAL")).toBe(false);

  // The tooltip has a group per source, each under its subtotal.
  await app.hover("id:stats-daily-plot");
  await app.waitFor("id:stats-daily-tip-agent:head");
  await app.waitFor("id:stats-daily-tip-coder:head");
  await app.waitFor("1 req"); // the agent's claude-opus-5-5
  await app.waitFor("2 req"); // gpt-5.2, and the coder's claude-opus-5-5
  await app.press("id:stats-daily-plot");

  // A legend entry isolates that model on both sides: each total is its own.
  await app.press("id:stats-daily-legend-claude-opus-5-5");
  await app.waitFor("$3.50"); // the agent's claude-opus-5-5 over the range
  await app.waitFor("$21.00");
  await app.press("id:stats-daily-legend-claude-opus-5-5");
  await app.press("id:stats-daily-legend-gpt-5.2");
  await app.waitFor("$10.50"); // the agent's gpt-5.2; the coder ran none
  expect(await app.shows("$21.00")).toBe(false);
  await app.press("id:stats-daily-legend-gpt-5.2");
  await app.waitFor("$14.00");

  // Tokens are not money: no list price mark.
  await app.press("role:tab[Tokens]");
  await app.waitFor("CODER TOTAL");
  expect(await app.shows("list price")).toBe(false);
  // The cache view keeps the two halves and its own figures.
  await app.press("role:tab[Cache]");
  await app.waitFor("Uncached");
  await app.waitFor("id:stats-daily-axis-coder");

  // The other ranges ask again and stay split.
  await app.press("role:tab[Cost]");
  await app.press("role:tab[90D]");
  await app.waitFor("$180.00"); // the agent's 90 days
  await app.waitFor("$270.00");
  await app.waitFor("id:stats-daily-axis-coder");
});

test("a range without coder runs draws the single stack", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { body: usage },
      "GET /proxy:/stats/llm/daily": (request) => ({ body: sourcedDaily(Number(new URLSearchParams(request.uri!.split("?")[1]).get("days")), false) }),
    },
  });
  await app.waitFor("id:stats-daily-plot");
  await app.waitFor("RANGE TOTAL");
  await app.waitFor("$14.00");
  await app.waitFor("7/7");
  expect(await app.shows("id:stats-daily-axis-agent")).toBe(false);
  expect(await app.shows("id:stats-daily-axis-coder")).toBe(false);
  expect(await app.shows("CODER TOTAL")).toBe(false);
  // The tooltip is the day's models under its one total, without groups.
  await app.hover("id:stats-daily-plot");
  await app.waitFor("2 req");
  expect(await app.shows("id:stats-daily-tip-agent:head")).toBe(false);
});

test("the daily chart has no head, and today reads as any other day", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { body: usage },
      "GET /proxy:/stats/llm/daily": { body: daily(7) },
    },
  });
  await app.waitFor("id:stats-daily-readout");
  const texts = app.texts().map((text) => text.toLowerCase());
  expect(texts).not.toContain("daily");
  expect(texts).not.toContain(new Intl.DateTimeFormat().resolvedOptions().timeZone.toLowerCase());
  // The last day, which the readout shows, is today.
  expect(app.shows("id:stats-daily-readout >> text:2026-11-07")).toBe(true);
  expect(texts.some((text) => text.includes("today, so far"))).toBe(false);
});

test("six models have their own legend entry and the seventh is in Other", async () => {
  const models = ["a", "b", "c", "d", "e", "f", "g"].map((name, i) => ({ model: `model-${name}`, requests: 1, total_tokens: 700 - i * 100, input_tokens: 700 - i * 100, total_cost: 7 - i }));
  const total = { requests: 7, total_tokens: 2800, input_tokens: 2800, total_cost: 28, cost_currency: "USD" };
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { body: usage },
      "GET /proxy:/stats/llm/daily": { body: { to: "2026-11-07", days: [{ date: "2026-11-07", ...total, models }], summary: total, models } },
    },
  });
  await app.waitFor("id:stats-daily-legend");
  for (const name of ["a", "b", "c", "d", "e", "f"]) expect(app.count(`id:stats-daily-legend-model-${name}`)).toBe(1);
  expect(app.count("id:stats-daily-legend-model-g")).toBe(0);
  expect(app.shows("id:stats-daily-legend-__other__ >> text:$1.00")).toBe(true);
  await app.press("id:stats-daily-legend-model-f");
  await app.waitFor("id:stats-daily-figures >> text:$2.00");
});

test("the top figures and the range's are placeholders until they arrive, never zeros", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { delay: 3000, body: usage },
      "GET /proxy:/stats/llm/daily": (request) => ({
        delay: request.uri!.includes("days=30") ? 2500 : 6000,
        body: daily(Number(new URLSearchParams(request.uri!.split("?")[1]).get("days"))),
      }),
    },
  });
  await app.waitFor("id:stats-total-cost-skeleton");
  expect(app.count("id:stats-total_tokens-skeleton")).toBe(1);
  expect(app.count("id:stats-requests-skeleton")).toBe(1);
  expect(app.count("id:stats-total-cost")).toBe(0);
  expect(app.count("id:stats-daily-figures")).toBe(1);
  expect(app.count("id:stats-daily-figure-skeleton-total")).toBe(1);
  const zeros = () => app.texts().filter((text) => /^(\$?0(\.0+)?|0\/0|0%)$/.test(text));
  expect(zeros()).toEqual([]);

  await app.waitFor("id:stats-total-cost");
  await app.waitFor("$53.58");
  await app.waitFor("id:stats-requests >> text:42");
  expect(app.count("id:stats-total-cost-skeleton")).toBe(0);
  expect(app.count("id:stats-total_tokens-skeleton")).toBe(0);
  // The two loads are apart: the range's figures still wait.
  expect(app.count("id:stats-daily-figure-skeleton-total")).toBe(1);
  await app.waitFor("id:stats-daily-figures >> text:3/7");
  expect(app.count("id:stats-daily-figure-skeleton-total")).toBe(0);

  // Another range: placeholders again, under the labels now known.
  await app.press("role:tab[30D]");
  await app.waitFor("id:stats-daily-figure-skeleton-total");
  expect(app.shows("RANGE TOTAL")).toBe(true);
  expect(app.shows("3/7")).toBe(false);
  await app.waitFor("10/30");
  expect(app.count("id:stats-daily-figure-skeleton-total")).toBe(0);
});

test("figures of a call that failed are not zeros", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      "GET /proxy:/stats/llm/usage": { status: 500, body: { error: "usage store unavailable" } },
      "GET /proxy:/stats/llm/daily": { status: 500, body: { error: "daily unavailable" } },
    },
  });
  await app.waitFor("daily unavailable");
  await app.waitFor("id:stats-total-cost");
  expect(app.count("id:stats-total-cost-skeleton")).toBe(0);
  expect(app.shows("id:stats-daily-figures >> text:-")).toBe(true);
  expect(app.shows("$0.00")).toBe(false);
  expect(app.shows("0/0")).toBe(false);
});
