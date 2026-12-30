#!/usr/bin/env node
// Builds the real web/console-nsh app into a temporary directory, serves it against an isolated
// in-memory mock API (100% synthetic data — zero local state, zero real endpoints), drives
// headless Chrome over native DevTools WebSocket at 390x780 @ 3x Retina (1170x2340, 2:1 modern
// phone portrait ratio), and saves five 24-bit RGB PNG screenshots for Google Play:
//   01-overview-agents.png  Multi-agent pen-plotter constellation network
//   02-usage-chart.png      Dual-axis Agent + Coder stacked daily usage bar chart
//   03-solo-threads.png     Solo conversation with autonomous work thread cards & source chips
//   04-model-routes.png     Model Routes Bezier traffic-split & fallback routing map
//   05-models-matrix.png    Models 2D pricing crosshair plot & context window catalog
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, unlinkSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, extname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const ROOT = resolve(HERE, "..", "..", "..");
const CONSOLE_DIR = join(ROOT, "web", "console-nsh");
const BRAND_ICONS_DIR = join(ROOT, "design", "brand", "icons");
const OUT_DIR = join(HERE, "screenshots");

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".wasm": "application/wasm",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".woff2": "font/woff2",
  ".ico": "image/x-icon",
};

const EXPIRES = "2030-01-01T00:00:00.000Z";

// Multiple connected mock agents for the Overview constellation network
const ENDPOINTS = [
  {
    endpoint_ref: "ep_console_local",
    name: "Console",
    url: "in-process://console-local",
    connected: true,
    agent_name: "Morph",
    mode: "console",
    can_submit: true,
    health_pending: false,
    submit_endpoint_ref: "",
    profile_image_url: "/mock-avatars/aojashin.png",
    instance_id: "local",
  },
  {
    endpoint_ref: "ep_kestrel",
    name: "Kestrel",
    url: "https://kestrel.example.com:8443",
    connected: true,
    agent_name: "Kestrel",
    mode: "console",
    can_submit: true,
    health_pending: false,
    submit_endpoint_ref: "",
    profile_image_url: "/mock-avatars/suimen.png",
    instance_id: "kestrel",
  },
  {
    endpoint_ref: "ep_sable",
    name: "Sable",
    url: "https://sable.example.com:8443",
    connected: true,
    agent_name: "Sable",
    mode: "console",
    can_submit: true,
    health_pending: false,
    submit_endpoint_ref: "",
    profile_image_url: "/mock-avatars/bunko.png",
    instance_id: "sable",
  },
  {
    endpoint_ref: "ep_vesper",
    name: "Vesper",
    url: "https://vesper.example.com:8443",
    connected: true,
    agent_name: "Vesper",
    mode: "console",
    can_submit: true,
    health_pending: false,
    submit_endpoint_ref: "",
    profile_image_url: "/mock-avatars/rinko.png",
    instance_id: "vesper",
  },
];

const OVERVIEW_BY_ENDPOINT = {
  ep_console_local: {
    health: "ok",
    uptime_sec: 14 * 86400 + 6 * 3600,
    llm: { model: "claude-opus-4-6" },
    channel: { telegram_running: true, slack_running: true },
  },
  ep_kestrel: {
    health: "ok",
    uptime_sec: 9 * 86400 + 14 * 3600,
    llm: { model: "gpt-5.2" },
    channel: { discord_running: true, lark_running: true, line_running: true },
  },
  ep_sable: {
    health: "ok",
    uptime_sec: 6 * 86400 + 2 * 3600,
    llm: { model: "gemini-3-pro" },
    channel: { telegram_running: true, x_running: true },
  },
  ep_vesper: {
    health: "ok",
    uptime_sec: 3 * 86400 + 19 * 3600,
    llm: { model: "deepseek-v4-pro" },
    channel: { slack_running: true, mixin_running: true },
  },
};

function makeTotals(requests, cost, inputTokens, outputTokens, cachedTokens, extra = {}) {
  return {
    requests,
    input_tokens: inputTokens,
    output_tokens: outputTokens,
    total_tokens: inputTokens + outputTokens,
    cached_input_tokens: cachedTokens,
    cache_creation_input_tokens: Math.round(inputTokens * 0.05),
    cost_currency: "USD",
    input_cost: +(cost * 0.42).toFixed(4),
    cached_input_cost: +(cost * 0.09).toFixed(4),
    cache_creation_input_cost: +(cost * 0.05).toFixed(4),
    output_cost: +(cost * 0.44).toFixed(4),
    total_cost: +cost.toFixed(4),
    ...extra,
  };
}

const ENDPOINT_USAGE_SUMMARY = {
  ep_console_local: makeTotals(1180, 38.4, 9400000, 1420000, 8272000),
  ep_kestrel: makeTotals(740, 21.9, 6100000, 910000, 4941000),
  ep_sable: makeTotals(420, 12.6, 3800000, 560000, 2850000),
  ep_vesper: makeTotals(310, 5.18, 4200000, 610000, 3906000),
};

const READY_FILES = ["identity.yaml", "soul.md", "HEARTBEAT.md", "cron.yaml"].map((name) => ({
  name,
  exists: true,
  path: `/state/${name}`,
  group: "persona",
}));

// Solo mode + work threads
const TOPICS = [
  { id: "_solo", title: "Solo", created_at: "2026-11-12T08:00:00Z", updated_at: "2026-11-12T09:42:00Z" },
  { id: "thread-canary", title: "Canary v2.4 rollout & latency audit", started_from: "_solo", created_at: "2026-11-12T09:30:00Z", updated_at: "2026-11-12T09:42:00Z" },
  { id: "thread-bench", title: "Index benchmark & migration dry-run", started_from: "_solo", created_at: "2026-11-12T08:40:00Z", updated_at: "2026-11-12T09:15:00Z" },
  { id: "topic-arch", title: "Gateway architecture notes", tags: ["pinned"], created_at: "2026-11-11T14:00:00Z", updated_at: "2026-11-11T16:20:00Z" },
];

const SOLO_TASKS = [
  {
    id: "solo-1",
    task: "Verify the migration benchmark and start the v2.4 canary rollout in ~/acme/gateway.",
    topic_id: "_solo",
    status: "done",
    created_at: "2026-11-12T09:10:00Z",
    started_at: "2026-11-12T09:10:01Z",
    finished_at: "2026-11-12T09:10:12Z",
    result: {
      final: {
        output: "Migration benchmark passed with zero lock contention. I started a dedicated work thread to shift canary traffic and watch p95 latency.",
      },
      solo_sources: [
        { kind: "workspace", id: "/workspace/acme/gateway", label: "~/acme/gateway" },
        { kind: "thread", id: "thread-bench", label: "Index benchmark" },
        { kind: "topic", id: "topic-arch", label: "Gateway architecture" },
        { kind: "memory" },
      ],
    },
  },
  {
    id: "solosummary_bench",
    task: "",
    topic_id: "_solo",
    status: "done",
    created_at: "2026-11-12T09:15:00Z",
    started_at: "2026-11-12T09:15:00Z",
    finished_at: "2026-11-12T09:15:00Z",
    result: {
      final: { output: "Index benchmark & migration dry-run finished." },
      solo_thread: {
        kind: "summary",
        topic_id: "thread-bench",
        task_id: "tb-1",
        title: "Index benchmark & migration dry-run",
        workspace: "~/acme/gateway",
        state: "done",
        summary: "Composite index cut `events` p95 from **84 ms → 12 ms** across `184 / 184` checks (`0.4s` online DDL).",
      },
    },
  },
  {
    id: "solothread_canary",
    task: "",
    topic_id: "_solo",
    status: "done",
    created_at: "2026-11-12T09:38:00Z",
    started_at: "2026-11-12T09:38:00Z",
    finished_at: "2026-11-12T09:38:00Z",
    result: {
      final: { output: "Running Canary v2.4 rollout & latency audit." },
      solo_thread: {
        kind: "card",
        topic_id: "thread-canary",
        task_id: "tc-1",
        title: "Canary v2.4 rollout & latency audit",
        workspace: "~/acme/gateway",
        state: "running",
      },
    },
  },
];

// Jobs with `uses` DAG links so the Flow graph draws rich multi-stage pipelines
const TODO_BODY = {
  tasks: [
    {
      id: "job-10000000-0000-4000-8000-000000000001",
      title: "Collect staging metrics",
      content: "Sample p95 latency, error budget and queue depth across regions.",
      cron: "0 8 * * 1-5",
      tz: "UTC+9",
    },
    {
      id: "job-10000000-0000-4000-8000-000000000002",
      title: "Dependency advisory scan",
      content: "Check Go and npm manifests against published security advisories.",
      cron: "15 8 * * 1-5",
      tz: "UTC+9",
    },
    {
      id: "job-10000000-0000-4000-8000-000000000003",
      title: "Latency anomaly triage",
      content: "Correlate slow endpoints against recent commits.",
      uses: [{ job_id: "job-10000000-0000-4000-8000-000000000001" }],
      join: "all",
    },
    {
      id: "job-10000000-0000-4000-8000-000000000004",
      title: "Morning release digest",
      content: "Post unified rollout readiness report to #engineering.",
      uses: [
        { job_id: "job-10000000-0000-4000-8000-000000000002" },
        { job_id: "job-10000000-0000-4000-8000-000000000003" },
      ],
      join: "all",
    },
    {
      id: "job-10000000-0000-4000-8000-000000000005",
      title: "Draft changelog notes",
      content: "Prepare user-facing release highlights when digest is green.",
      uses: [{ job_id: "job-10000000-0000-4000-8000-000000000004" }],
      join: "all",
    },
  ],
  system_tasks: [{ id: "__heartbeat__", cron: "*/30 * * * *" }],
  chat_options: [],
  llm_profiles: [],
  heartbeat_enabled: true,
  runs: [
    {
      id: "run-live-1",
      task_id: "job-10000000-0000-4000-8000-000000000003",
      title: "Latency anomaly triage",
      status: "running",
      started_at: "2026-11-12T08:02:00+09:00",
    },
  ],
};

// 7-day split Agent (above 0) + Coder (below 0) usage chart with 5 colorful model series
const AGENT_SERIES = [
  [1.9, 1.4, 0.8, 0.4],
  [2.8, 1.9, 1.1, 0.5],
  [2.2, 1.6, 0.9, 0.6],
  [3.6, 2.4, 1.3, 0.7],
  [3.1, 2.1, 1.0, 0.5],
  [3.4, 2.2, 1.2, 0.6],
  [2.6, 1.7, 0.9, 0.5],
];
const CODER_SERIES = [
  [2.4, 1.1],
  [3.2, 1.6],
  [2.7, 1.3],
  [4.5, 2.1],
  [3.8, 1.8],
  [4.1, 1.9],
  [3.1, 1.4],
];

const MODEL_NAMES = ["claude-opus-4-6", "gpt-5.2", "gemini-3-pro", "deepseek-v4-pro"];

function buildSplitDaily() {
  const agentByModel = new Map();
  const coderByModel = new Map();
  const allByModel = new Map();
  const bump = (map, name, reqs, cost) => {
    const prev = map.get(name) || { reqs: 0, cost: 0 };
    map.set(name, { reqs: prev.reqs + reqs, cost: +(prev.cost + cost).toFixed(4) });
  };

  const days = AGENT_SERIES.map((aCosts, idx) => {
    const cCosts = CODER_SERIES[idx];
    const date = `2026-11-${String(idx + 6).padStart(2, "0")}`;
    const agentModels = aCosts.map((c, mIdx) => {
      const name = MODEL_NAMES[mIdx];
      const reqs = Math.max(4, Math.round(c * 18));
      bump(agentByModel, name, reqs, c);
      bump(allByModel, name, reqs, c);
      return { model: name, ...makeTotals(reqs, c, reqs * 8000, reqs * 1200, Math.round(reqs * 8000 * 0.84)) };
    });
    const coderModels = [
      { name: "claude-opus-4-6", c: cCosts[0] },
      { name: "gpt-5.2", c: cCosts[1] },
    ].map(({ name, c }) => {
      const reqs = Math.max(3, Math.round(c * 12));
      bump(coderByModel, name, reqs, c);
      bump(allByModel, name, reqs, c);
      return { model: name, ...makeTotals(reqs, c, reqs * 9500, reqs * 1500, Math.round(reqs * 9500 * 0.86), { cost_estimated: true }) };
    });

    const sumRows = (rows, extra = {}) => {
      const reqs = rows.reduce((s, r) => s + r.requests, 0);
      const cost = rows.reduce((s, r) => s + r.total_cost, 0);
      const inp = rows.reduce((s, r) => s + r.input_tokens, 0);
      const out = rows.reduce((s, r) => s + r.output_tokens, 0);
      const cached = rows.reduce((s, r) => s + r.cached_input_tokens, 0);
      return makeTotals(reqs, cost, inp, out, cached, extra);
    };

    const agentTot = sumRows(agentModels);
    const coderTot = sumRows(coderModels, { cost_estimated: true });
    const combinedMap = new Map();
    for (const r of [...agentModels, ...coderModels]) {
      const cur = combinedMap.get(r.model);
      combinedMap.set(
        r.model,
        cur
          ? {
              model: r.model,
              ...makeTotals(
                cur.requests + r.requests,
                cur.total_cost + r.total_cost,
                cur.input_tokens + r.input_tokens,
                cur.output_tokens + r.output_tokens,
                cur.cached_input_tokens + r.cached_input_tokens,
              ),
            }
          : r,
      );
    }
    const dayModels = Array.from(combinedMap.values());
    const dayTot = sumRows(dayModels);

    return {
      date,
      ...dayTot,
      models: dayModels,
      sources: {
        agent: { totals: agentTot, models: agentModels },
        coder: { totals: coderTot, models: coderModels },
      },
    };
  });

  const toModelList = (map, extra = {}) =>
    Array.from(map.entries()).map(([model, { reqs, cost }]) => ({
      model,
      ...makeTotals(reqs, cost, reqs * 8500, reqs * 1300, Math.round(reqs * 8500 * 0.84), extra),
    }));

  const models = toModelList(allByModel);
  const agentModels = toModelList(agentByModel);
  const coderModels = toModelList(coderByModel, { cost_estimated: true });
  const sumList = (rows, extra = {}) =>
    makeTotals(
      rows.reduce((s, r) => s + r.requests, 0),
      rows.reduce((s, r) => s + r.total_cost, 0),
      rows.reduce((s, r) => s + r.input_tokens, 0),
      rows.reduce((s, r) => s + r.output_tokens, 0),
      rows.reduce((s, r) => s + r.cached_input_tokens, 0),
      extra,
    );

  return {
    to: days[days.length - 1].date,
    days,
    summary: sumList(models),
    models,
    sources: {
      agent: { summary: sumList(agentModels), models: agentModels },
      coder: { summary: sumList(coderModels, { cost_estimated: true }), models: coderModels },
    },
  };
}

const SPLIT_DAILY_BODY = buildSplitDaily();

const USAGE_BODY = {
  updated_at: "2026-11-12T09:42:00Z",
  projected_records: 1180,
  skipped_records: 0,
  summary: ENDPOINT_USAGE_SUMMARY.ep_console_local,
  api_hosts: [
    { api_host: "api.anthropic.com", ...SPLIT_DAILY_BODY.models[0], models: [SPLIT_DAILY_BODY.models[0]] },
    { api_host: "api.openai.com", ...SPLIT_DAILY_BODY.models[1], models: [SPLIT_DAILY_BODY.models[1]] },
  ],
  models: SPLIT_DAILY_BODY.models,
};

// Models library for /e/default/models (2D pricing scatter crosshair + provider logos)
const MODELS_LIBRARY = {
  latest_checked_at: "2026-12-01",
  models: [
    { provider: "anthropic", model: "claude-opus-4-6", input: 5, output: 25, cached_input: 0.5, context_window_tokens: 1000000, latest: true },
    { provider: "openai", model: "gpt-5.2", input: 2.5, output: 12, cached_input: 0.25, context_window_tokens: 400000, latest: true },
    { provider: "gemini", model: "gemini-3-pro", input: 1.25, output: 10, cached_input: 0.31, context_window_tokens: 1048576, latest: true },
    { provider: "xai", model: "grok-4", input: 3, output: 15, cached_input: 0.75, context_window_tokens: 256000, latest: true },
    { provider: "deepseek", model: "deepseek-v4-pro", input: 0.55, output: 2.19, cached_input: 0.07, context_window_tokens: 128000, latest: true },
    { provider: "anthropic", model: "claude-haiku-4-5", input: 0.8, output: 4, cached_input: 0.08, context_window_tokens: 200000, latest: true },
  ],
};

// Settings -> Models -> Model Routes Bezier graph payload
const AGENT_SETTINGS_BODY = {
  config_revision: "rev-mock-1",
  config_path: "/state/config.yaml",
  llm: {
    inference_provider: "anthropic",
    model: "claude-opus-4-6",
    current_profile: "",
    profiles: [
      { name: "reasoning", inference_provider: "openai", model: "gpt-5.2", reasoning_effort: "high" },
      { name: "fast", inference_provider: "anthropic", model: "claude-haiku-4-5" },
      { name: "vision", inference_provider: "gemini", model: "gemini-3-pro", abilities: ["image"] },
      { name: "voice", inference_provider: "openai", model: "gpt-4o-mini-tts", abilities: ["transcription", "speech"] },
    ],
    fallback_profiles: ["reasoning"],
  },
  tools: { write_file: { enabled: true }, bash: { enabled: true }, web_search: { enabled: true } },
  mcp: { servers: [] },
  config_values: {
    "llm.routes.main_loop": {
      candidates: [
        { profile: "default", weight: 65 },
        { profile: "reasoning", weight: 35 },
      ],
      fallback_profiles: ["fast"],
    },
    "llm.routes.decision": { profile: "fast" },
    "llm.routes.awareness": { profile: "fast" },
    "llm.routes.think": { profile: "reasoning" },
    "llm.routes.plan_create": { profile: "default", fallback_profiles: ["fast"] },
    "llm.routes.image": { profile: "vision" },
    "llm.routes.transcription": { profile: "voice" },
    "llm.routes.speech": { profile: "voice" },
  },
  field_states: {},
};

const CONSOLE_SETTINGS_BODY = {
  config_revision: "rev-mock-1",
  managed_runtimes: ["telegram", "slack"],
  telegram: { bot_token: "", allowed_chat_ids: ["1001"], group_trigger_mode: "smart" },
  slack: {},
  discord: {},
  guard: { enabled: true, network: { url_fetch: { allowed_url_prefixes: ["https://"] } } },
  secret_fields: {},
  env_managed: {},
  config_values: {},
  field_states: {},
  endpoints: ENDPOINTS,
  auth_profiles: [],
};

function handleApi(urlObj) {
  const path = urlObj.pathname.replace(/^\/api/, "") || "/";
  if (path === "/auth/config") return { password_required: false };
  if (path === "/auth/login") return { access_token: "mock-token", expires_at: EXPIRES, account: "console" };
  if (path === "/auth/me") return { account: "console", expires_at: EXPIRES };
  if (path === "/setup/integrity") return { items: [] };
  if (path === "/endpoints") return { items: ENDPOINTS };
  if (path === "/stream/ticket") return { ticket: "mock-ticket" };
  if (path === "/settings/agent") return AGENT_SETTINGS_BODY;
  if (path === "/settings/console") return CONSOLE_SETTINGS_BODY;
  if (path === "/settings/tools/schemas") return { tools: {}, channels: {} };

  if (path === "/proxy") {
    const endpoint = urlObj.searchParams.get("endpoint") || "ep_console_local";
    const rawUri = urlObj.searchParams.get("uri") || "/";
    const [bare, qs = ""] = rawUri.split("?");
    const q = new URLSearchParams(qs);
    switch (bare) {
      case "/overview":
        return OVERVIEW_BY_ENDPOINT[endpoint] || OVERVIEW_BY_ENDPOINT.ep_console_local;
      case "/state/files":
        return { items: READY_FILES };
      case "/state/files/identity.yaml":
        return { content: "name: Morph\n" };
      case "/state/files/soul.md":
        return { content: "# Soul\n" };
      case "/persona/identity":
        return { exists: true, identity: { name: "Morph", name_alts: [], creature: "", vibe: "", emoji: "", soul: "# Soul", extra: {} } };
      case "/topics":
        return { items: TOPICS };
      case "/topics/_solo":
        return TOPICS[0];
      case "/topics/activity":
        return { topics: [{ topic_id: "thread-canary", running: true }] };
      case "/tasks":
        if (q.get("topic_id") === "_solo") return { items: SOLO_TASKS };
        return { items: [] };
      case "/approvals":
      case "/contacts/list":
        return { items: [] };
      case "/todo/tasks":
        return TODO_BODY;
      case "/todo/runs":
        return { runs: TODO_BODY.runs };
      case "/heartbeat/workflows":
        return { items: [{ id: "hb-1", title: "Service health check", instructions: "Verify endpoints respond under 200 ms.", enabled: true }] };
      case "/stats/llm/usage": {
        const sum = ENDPOINT_USAGE_SUMMARY[endpoint] || ENDPOINT_USAGE_SUMMARY.ep_console_local;
        return { ...USAGE_BODY, summary: sum };
      }
      case "/stats/llm/daily":
        return SPLIT_DAILY_BODY;
      case "/stats/coder/quota":
        return { items: [] };
      case "/models/library":
        return MODELS_LIBRARY;
      case "/llm/profiles":
        return { items: [{ name: "default", provider: "anthropic", model: "claude-opus-4-6", is_default: true }] };
      default:
        return { items: [] };
    }
  }
  return {};
}

function findChrome() {
  for (const bin of ["/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"]) {
    if (existsSync(bin)) return bin;
  }
  throw new Error("Chrome/Chromium not found");
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function launchChromeWithCdp(chromeBin, profileDir) {
  const child = spawn(
    chromeBin,
    [
      "--headless=new",
      "--disable-gpu",
      "--no-sandbox",
      "--hide-scrollbars",
      "--lang=en-US",
      "--remote-debugging-port=0",
      `--user-data-dir=${profileDir}`,
      "about:blank",
    ],
    { stdio: ["ignore", "ignore", "pipe"] },
  );
  const browserWsUrl = await new Promise((resolveUrl, rejectUrl) => {
    let stderr = "";
    child.stderr.on("data", (chunk) => {
      stderr += chunk.toString("utf8");
      const m = /DevTools listening on (ws:\/\/[^\s]+)/.exec(stderr);
      if (m) resolveUrl(m[1]);
    });
    child.on("exit", (code) => rejectUrl(new Error(`Chrome exited early (${code}): ${stderr}`)));
  });
  const port = new URL(browserWsUrl).port;
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const pageTarget = targets.find((t) => t.type === "page");
  const ws = new WebSocket(pageTarget.webSocketDebuggerUrl);
  await new Promise((res, rej) => {
    ws.addEventListener("open", res, { once: true });
    ws.addEventListener("error", rej, { once: true });
  });
  let seq = 0;
  const pending = new Map();
  ws.addEventListener("message", (ev) => {
    const msg = JSON.parse(String(ev.data));
    if (msg.id && pending.has(msg.id)) {
      const { res, rej } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) rej(new Error(JSON.stringify(msg.error)));
      else res(msg.result);
    } else if (msg.method === "Runtime.exceptionThrown") {
      console.error("Page exception:", JSON.stringify(msg.params));
    }
  });
  const send = (method, params = {}) =>
    new Promise((res, rej) => {
      const id = ++seq;
      pending.set(id, { res, rej });
      ws.send(JSON.stringify({ id, method, params }));
    });
  return {
    send,
    close: async () => {
      ws.close();
      child.kill();
    },
  };
}

async function waitForPageText(cdp, needle, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const res = await cdp.send("Runtime.evaluate", {
      expression: `Boolean(document.body && document.body.innerText && document.body.innerText.includes(${JSON.stringify(needle)}))`,
      returnByValue: true,
    });
    if (res?.result?.value === true) return;
    await sleep(120);
  }
  const dump = await cdp.send("Runtime.evaluate", {
    expression: `document.body ? document.body.innerText.slice(0, 800) : "<no body>"`,
    returnByValue: true,
  });
  throw new Error(`Timed out waiting for ${JSON.stringify(needle)}; body text was:\n${dump?.result?.value}`);
}

async function main() {
  const tmpBuild = mkdtempSync(join(tmpdir(), "morph-play-shots-"));
  const chromeProfile = mkdtempSync(join(tmpdir(), "morph-play-chrome-"));
  let cdp = null;
  let server = null;
  try {
    console.log("Building web console bundle...");
    execFileSync(join(CONSOLE_DIR, "scripts", "build-web.sh"), [tmpBuild], { stdio: "inherit" });
    const indexHtml = readFileSync(join(tmpBuild, "index.html"), "utf8")
      .replace(/__MISTERMORPH_BASE_PATH__/g, "/")
      .replace(/__MISTERMORPH_BASE_HREF__/g, "/");

    server = createServer((req, res) => {
      const urlObj = new URL(req.url || "/", "http://127.0.0.1");
      if (urlObj.pathname.startsWith("/mock-avatars/")) {
        const pal = urlObj.pathname.replace("/mock-avatars/", "").replace(/\.png$/, "");
        const iconFile = join(BRAND_ICONS_DIR, pal, "icon-circle-256.png");
        if (existsSync(iconFile)) {
          res.writeHead(200, { "Content-Type": "image/png" });
          res.end(readFileSync(iconFile));
          return;
        }
      }
      if (urlObj.pathname.startsWith("/api/")) {
        const body = JSON.stringify(handleApi(urlObj));
        res.writeHead(200, { "Content-Type": "application/json; charset=utf-8", "Cache-Control": "no-store" });
        res.end(body);
        return;
      }
      const cleanPath = urlObj.pathname === "/" ? "/index.html" : urlObj.pathname;
      const candidate = join(tmpBuild, cleanPath);
      if (candidate.startsWith(tmpBuild) && existsSync(candidate) && statSync(candidate).isFile()) {
        const ext = extname(candidate);
        if (cleanPath === "/index.html") {
          res.writeHead(200, { "Content-Type": MIME[".html"] });
          res.end(indexHtml);
          return;
        }
        res.writeHead(200, { "Content-Type": MIME[ext] || "application/octet-stream" });
        res.end(readFileSync(candidate));
        return;
      }
      res.writeHead(200, { "Content-Type": MIME[".html"] });
      res.end(indexHtml);
    });

    await new Promise((resolveListen) => server.listen(0, "127.0.0.1", resolveListen));
    const port = server.address().port;

    const VIEW_W = 390;
    const VIEW_H = 780; // 3x -> 1170 x 2340 (2:1 modern phone ratio, right at Google Play's max 2:1 limit)

    cdp = await launchChromeWithCdp(findChrome(), chromeProfile);
    await cdp.send("Page.enable");
    await cdp.send("Runtime.enable");
    await cdp.send("Emulation.setDeviceMetricsOverride", {
      width: VIEW_W,
      height: VIEW_H,
      deviceScaleFactor: 3,
      mobile: true,
    });

    mkdirSync(OUT_DIR, { recursive: true });
    for (const old of readdirSync(OUT_DIR)) {
      if (old.endsWith(".png")) unlinkSync(join(OUT_DIR, old));
    }

    const shots = [
      {
        file: "01-overview-agents.png",
        route: "/overview",
        waitFor: "Vesper",
        settleMs: 2200, // let pen-plotter lines finish drawing in + traffic pulses start
        afterReady: `(() => {
          const all = Array.from(document.querySelectorAll('*'));
          const scrollers = all.filter((el) => {
            const st = getComputedStyle(el);
            return (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 4;
          });
          for (const s of scrollers) s.scrollTop = 36;
          window.scrollTo(0, 36);
        })()`,
      },
      {
        file: "02-usage-chart.png",
        route: "/e/default/stats",
        waitFor: "CODER TOTAL",
        settleMs: 900,
        afterReady: `(() => {
          const all = Array.from(document.querySelectorAll('*'));
          const target = all.find((el) => el.textContent && el.textContent.trim() === '7D');
          const scroller = all.find((el) => {
            const st = getComputedStyle(el);
            return (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 40;
          });
          if (scroller && target) {
            const top = target.getBoundingClientRect().top - scroller.getBoundingClientRect().top + scroller.scrollTop;
            scroller.scrollTop = Math.max(0, top - 34);
          } else if (scroller) {
            scroller.scrollTop = 400;
          }
        })()`,
      },
      {
        file: "03-solo-threads.png",
        route: "/e/default/chat",
        localStorage: { "mistermorph.chatMode": "solo" },
        waitFor: "Canary v2.4 rollout",
        settleMs: 900,
      },
      {
        file: "04-model-routes.png",
        route: "/e/default/settings/agent",
        waitFor: "MODEL ROUTES",
        settleMs: 1800,
        afterReady: `(() => {
          const all = Array.from(document.querySelectorAll('*'));
          const target = all.find((el) => el.children.length === 0 && el.textContent && el.textContent.trim().toUpperCase() === 'MODEL ROUTES');
          const scrollers = all.filter((el) => {
            const st = getComputedStyle(el);
            return (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 40;
          });
          const scroller = scrollers.find((s) => target && s.contains(target)) || scrollers[scrollers.length - 1];
          if (scroller && target) {
            const top = target.getBoundingClientRect().top - scroller.getBoundingClientRect().top + scroller.scrollTop;
            scroller.scrollTop = Math.max(0, top - 62);
          }
        })()`,
      },
      {
        file: "05-models-matrix.png",
        route: "/e/default/models",
        waitFor: "claude-opus-4-6",
        settleMs: 900,
        afterReady: `(() => {
          const all = Array.from(document.querySelectorAll('*'));
          const scroller = all.find((el) => {
            const st = getComputedStyle(el);
            return (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 40;
          });
          if (scroller) scroller.scrollTop = 540;
        })()`,
      },
    ];

    // Prime origin so we can seed localStorage per shot when needed
    await cdp.send("Page.navigate", { url: `http://127.0.0.1:${port}/favicon.ico` });
    await sleep(200);

    for (const shot of shots) {
      const outPath = join(OUT_DIR, shot.file);
      if (shot.localStorage) {
        for (const [k, v] of Object.entries(shot.localStorage)) {
          await cdp.send("Runtime.evaluate", {
            expression: `localStorage.setItem(${JSON.stringify(k)}, ${JSON.stringify(v)})`,
          });
        }
      } else {
        await cdp.send("Runtime.evaluate", {
          expression: `localStorage.removeItem("mistermorph.chatMode")`,
        });
      }
      const url = `http://127.0.0.1:${port}${shot.route}`;
      console.log(`Capturing ${shot.file} (${url})...`);
      await cdp.send("Page.navigate", { url });
      await waitForPageText(cdp, shot.waitFor);
      if (shot.afterReady) {
        await sleep(300);
        await cdp.send("Runtime.evaluate", { expression: shot.afterReady });
      }
      await sleep(shot.settleMs || 700);
      const snap = await cdp.send("Page.captureScreenshot", {
        format: "png",
        clip: { x: 0, y: 0, width: VIEW_W, height: VIEW_H, scale: 1 },
      });
      writeFileSync(outPath, Buffer.from(snap.data, "base64"));
      execFileSync(
        "python3",
        [
          "-c",
          `from PIL import Image; p=${JSON.stringify(outPath)}; im=Image.open(p).convert("RGB"); im=im.resize((1170,2340), Image.LANCZOS) if im.size!=(1170,2340) else im; im.save(p, "PNG", optimize=True); print(p, im.size, im.mode)`,
        ],
        { stdio: "inherit" },
      );
    }
  } finally {
    if (cdp) await cdp.close();
    if (server) await new Promise((r) => server.close(r));
    rmSync(tmpBuild, { recursive: true, force: true });
    rmSync(chromeProfile, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
