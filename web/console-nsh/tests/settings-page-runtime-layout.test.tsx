// Settings › Runtime: the channels card holds all it shows, closed and with the unconfigured
// channels opened, on desktops and phones, beside the model card or stacked under it: nothing
// draws past its edges or under the next card. On phones the stacked cards used to share the
// column's height (flex-1 in a column), so the channels card was shorter than its lines and the
// opened list ran over the runtime metrics. Frames come from tests/fixtures/runtime-panel-app.tsx.
import type { App, StubRequest, StubResponse } from "nsh/test";
import { expect, open, test } from "nsh/test";

type Frame = { x: number; y: number; w: number; h: number };

const OVERVIEW = {
  health: "ok",
  mode: "console",
  agent_name: "Morph",
  llm: { provider: "openai", model: "gpt-5.2" },
  channel: {
    telegram_configured: true,
    telegram_running: true,
    x_configured: true,
    x_running: true,
    x_status: "reauth_needed",
    discord_configured: true,
    discord_running: false,
  },
  running_tasks: { console: 12, cli: 0, telegram: 3 },
  runtime: {
    go_version: "go1.25",
    databases: [
      { name: "agent", file: "agent.db", status: "ok", size_bytes: 1048576, tables: [{ name: "contacts", rows: 12 }, { name: "topic_contexts", rows: null }] },
      { name: "journal", file: "journal.db", status: "ok", size_bytes: 52428800, tables: [{ name: "journal_events", rows: 1234567 }] },
      { name: "memory", file: "memory.db", status: "missing", size_bytes: null, tables: [{ name: "memories", rows: null }] },
    ],
  },
};

const UNCONFIGURED = ["slack", "line", "lark", "mixin", "wechat", "whatsapp", "bluesky"];

/** The desktop app's VM card: its runtime, the feature and the shell's answers (`morph.vm`). */
const VM_SHELL = {
  runtime: "desktop",
  features: ["vmStats"],
  handlers: {
    "morph.vm.watch": null,
    "morph.vm": {
      limits: { memoryBytes: 268435456, callBudgetMs: 2000, maxNodes: 200000 },
      usage: { jsHeapBytes: 48234496, jsObjects: 312004, nodes: 18342, nodeIds: 20480 },
    },
  },
};

async function openPanel(width: number, language = "en", shell?: typeof VM_SHELL, height = 2000) {
  const app = await open("./fixtures/runtime-panel-app.tsx", {
    width,
    height,
    platform: "linux",
    locale: "en-US",
    host: {
      handlers: {
        "morph.boot": {
          runtime: shell?.runtime ?? "web",
          origin: "http://console.test",
          basePath: "/",
          location: "/",
          kv: { "quail-language": language },
          session: {},
          languages: ["en-US"],
          desktopVersion: "",
          features: shell?.features ?? [],
        },
        "morph.kv.set": null,
        ...(shell?.handlers ?? {}),
      },
    },
    network: Object.fromEntries(["GET", "POST"].map((method) => [`${method} *`, answer])),
  });
  return app;

  function answer(raw: StubRequest): StubResponse {
    const url = new URL(raw.url);
    const path = url.pathname.replace(/^\/api/, "");
    if (path === "/endpoints") {
      return { body: { items: [{ endpoint_ref: "ep_console_local", name: "Console", url: "in-process://console-local", connected: true, mode: "console" }] } };
    }
    if (path === "/proxy" && url.searchParams.get("uri") === "/overview") return { body: OVERVIEW };
    return { status: 404, body: { error: `no stub for ${path}` } };
  }
}

function frames(app: App): Record<string, Frame> {
  const text = app.texts().find((item) => item.startsWith("{")) ?? "{}";
  return JSON.parse(text);
}

/** `inner` lies within `outer` (to a hair: frames are in points with fractions). */
function expectInside(inner: Frame, outer: Frame, what: string) {
  const at = `${what}: ${JSON.stringify(inner)} in ${JSON.stringify(outer)}`;
  expect({ at, ok: inner.x >= outer.x - 0.5 }).toEqual({ at, ok: true });
  expect({ at, ok: inner.y >= outer.y - 0.5 }).toEqual({ at, ok: true });
  expect({ at, ok: inner.x + inner.w <= outer.x + outer.w + 0.5 }).toEqual({ at, ok: true });
  expect({ at, ok: inner.y + inner.h <= outer.y + outer.h + 0.5 }).toEqual({ at, ok: true });
}

/** Every line of the channels card in it, the card on the page and above the metrics card. */
function expectContained(app: App, width: number, opened: boolean) {
  const all = frames(app);
  const card = all.channels;
  const parts = ["entry-console", "entry-cli", "entry-telegram", "entry-discord", "entry-x"];
  if (opened) parts.push(...UNCONFIGURED.map((id) => `unconfigured-${id}`));
  for (const part of parts) {
    expect({ part, measured: !!all[part] }).toEqual({ part, measured: true });
    expectInside(all[part], card, part);
  }
  expectInside(card, { x: 0, y: 0, w: width, h: 1e6 }, "channels card on the page");
  expect(all.metrics.y).toBeGreaterThanOrEqual(card.y + card.h);
  expect(all.channels.y + all.channels.h).toBeLessThanOrEqual(all.panel.y + all.panel.h);
}

for (const [name, width] of [
  ["a desktop", 1100],
  ["a phone", 390],
  ["a narrow phone", 320],
] as const) {
  test(`on ${name} the channels card holds its lines, the unconfigured ones among them`, async () => {
    const app = await openPanel(width);
    await app.waitFor("id:runtime-unconfigured-list");
    await app.waitUntil(() => !!frames(app)["entry-x"] && !!frames(app).metrics && !!frames(app)["unconfigured-bluesky"]);
    // The databases are inside the metrics card, whose lines stay on the page at every width.
    await app.waitUntil(() => !!frames(app).databases);
    expectInside(frames(app).databases, frames(app).metrics, "databases in the metrics card");
    expectInside(frames(app).metrics, { x: 0, y: 0, w: width, h: 1e6 }, "metrics card on the page");
    expect(app.shows("id:runtime-db-journal.db >> text:journal.db")).toBe(true);
    expect(app.shows("id:runtime-db-journal.db >> text:50.0 MiB")).toBe(true);
    await app.press("id:runtime-db-journal.db-figure");
    await app.waitFor("id:runtime-db-journal.db >> text:1.23M records");
    await app.wait(100);
    expectContained(app, width, true);
    if (width < 980) {
      // Stacked, each card is as tall as what it holds: the model card no taller than its two
      // rows' card on a desktop would be, the channels card not squeezed.
      const all = frames(app);
      expect(all.channels.y).toBeGreaterThanOrEqual(all.model.y + all.model.h);
      expect(all.model.h).toBeLessThan(all.channels.h);
    } else {
      // Side by side, sharing the row.
      const all = frames(app);
      expect(Math.abs(all.model.w - all.channels.w)).toBeLessThanOrEqual(1);
      expect(Math.abs(all.model.y - all.channels.y)).toBeLessThanOrEqual(0.5);
    }
    app.dispose();
  });
}

test("the channels card holds its longer lines in Japanese on a narrow phone", async () => {
  const app = await openPanel(320, "ja");
  await app.waitFor("id:runtime-unconfigured-list");
  await app.waitUntil(() => !!frames(app)["unconfigured-bluesky"] && !!frames(app).metrics);
  await app.wait(100);
  expect(app.shows("text:12 件のタスクを実行中")).toBe(true);
  expectContained(app, 320, true);
  app.dispose();
});

for (const [name, width] of [
  ["a desktop", 1100],
  ["a narrow phone", 320],
] as const) {
  test(`on ${name} the app VM card holds its lines, under the agent's cards`, async () => {
    // Tall enough for the whole panel, the frames' JSON under it, on a phone's one column.
    const app = await openPanel(width, "en", VM_SHELL, 3200);
    await app.waitFor("id:runtime-vm-rows >> text:46.0 MiB of 256 MiB (18%)");
    await app.waitUntil(() => !!frames(app).vm && !!frames(app).metrics && !!frames(app).technical);
    await app.wait(100);
    const all = frames(app);
    expectInside(all.vm, { x: 0, y: 0, w: width, h: 1e6 }, "VM card on the page");
    // Directly under Runtime Metrics, over the technical details.
    expect(all.vm.y).toBeGreaterThanOrEqual(all.metrics.y + all.metrics.h);
    expect(all.technical.y).toBeGreaterThanOrEqual(all.vm.y + all.vm.h);
    expect(all.vm.y + all.vm.h).toBeLessThanOrEqual(all.panel.y + all.panel.h + 0.5);
    app.dispose();
  });
}
