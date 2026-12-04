// Settings › Status's app VM card (the section's id is `usage`): the JS VM the Console runs in, as
// its host reports it (`morph.vm`). In the desktop app, its heap and nodes against its limits, as the
// shell reads them (desktop/nsh/src/host.rs), sampled only while the card is open (`morph.vm.watch`).
// In a browser that tells its page's heap (`performance.memory`, host.js `browserVm`), that heap
// against the browser's limit, and "Not measured yet" for what a browser does not count. No card
// where the host reports nothing: a browser without `performance.memory`, the phone app.
// The browser's side is host.js's function on stand-in `performance.memory` values and a stand-in
// host: no real browser ran here.
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";
import { browserVm } from "../host.js";
import { vmRows } from "../pages/settings/RuntimePanel";
import { parseVmStats, type VmStats, watchCounter } from "../lib/platform";

const OVERVIEW = {
  version: "1.2.3",
  health: "ok",
  mode: "console",
  agent_name: "Morph",
  llm: { provider: "openai", model: "gpt-5.2" },
  channel: {},
  runtime: { go_version: "go1.25" },
};

const LIMITS = { memoryBytes: 268435456, callBudgetMs: 2000, maxNodes: 200000 };
const USAGE = { jsHeapBytes: 48234496, jsObjects: 312004, nodes: 18342, nodeIds: 20480 };
const LOCATION = "/e/default/settings/usage";

const values = (stats: VmStats | null) => Object.fromEntries(vmRows(stats).map((row) => [row.key, row.value]));

test("the VM's lines: heap and nodes against their limits, the objects, a call's time", () => {
  expect(values({ limits: LIMITS, usage: USAGE })).toEqual({
    heap: "46.0 MiB of 256 MiB (18%)",
    nodes: "18,342 of 200,000 (9%)",
    objects: "312,004",
    call: "2 s per call",
  });
});

test("before a sample the figures say so, never 0; before an answer the limit is unknown", () => {
  expect(values({ limits: LIMITS, usage: null })).toEqual({
    heap: "Not measured yet",
    nodes: "Not measured yet",
    objects: "Not measured yet",
    call: "2 s per call",
  });
  expect(values(null).call).toBe("-");
  expect(values(null).heap).toBe("Not measured yet");
});

test("a VM without a limit shows the figure alone, and a tiny share is not 0%", () => {
  const none = { memoryBytes: null, callBudgetMs: null, maxNodes: null };
  expect(values({ limits: none, usage: USAGE })).toEqual({
    heap: "46.0 MiB",
    nodes: "18,342",
    objects: "312,004",
    call: "No limit",
  });
  expect(values({ limits: { ...LIMITS, callBudgetMs: 1500 }, usage: { ...USAGE, nodes: 12 } })).toMatchObject({
    nodes: "12 of 200,000 (<1%)",
    call: "1.5 s per call",
  });
});

// What Chrome's `performance.memory` reads like: whole numbers of bytes.
const CHROME_MEMORY = { usedJSHeapSize: 48300000, totalJSHeapSize: 61700000, jsHeapSizeLimit: 4294705152 };
const BROWSER_VM = {
  limits: { memoryBytes: 4294705152, callBudgetMs: null, maxNodes: null },
  usage: { jsHeapBytes: 48300000, jsObjects: null, nodes: null, nodeIds: null },
};

test("a figure the host cannot read says so, never 0: a browser's heap, and no nodes or objects", () => {
  expect(values(BROWSER_VM)).toEqual({
    heap: "46.1 MiB of 4.00 GiB (1%)",
    nodes: "Not measured yet",
    objects: "Not measured yet",
    call: "No limit",
  });
  // The heap alone unknown, beside counts that are known.
  expect(values({ limits: LIMITS, usage: { ...USAGE, jsHeapBytes: null } })).toMatchObject({
    heap: "Not measured yet",
    nodes: "18,342 of 200,000 (9%)",
    objects: "312,004",
  });
  // A heap that holds nothing is 0, which is not unknown.
  expect(values({ limits: LIMITS, usage: { ...USAGE, jsHeapBytes: 0, jsObjects: 0 } })).toMatchObject({ heap: "0 B of 256 MiB (0%)", objects: "0" });
});

test("a browser reports its page's heap against its limit, and nothing where it tells none", () => {
  expect(browserVm(CHROME_MEMORY)).toEqual(BROWSER_VM);
  // What it reports is an answer the app takes.
  expect(parseVmStats(browserVm(CHROME_MEMORY))).toEqual(BROWSER_VM);
  // Firefox and Safari have no `performance.memory`.
  expect(browserVm(undefined)).toBe(null);
  expect(browserVm(null as any)).toBe(null);
  for (const odd of [
    {},
    { ...CHROME_MEMORY, usedJSHeapSize: undefined },
    { ...CHROME_MEMORY, usedJSHeapSize: -1 },
    { ...CHROME_MEMORY, usedJSHeapSize: Number.NaN },
    { ...CHROME_MEMORY, usedJSHeapSize: "48300000" },
    { ...CHROME_MEMORY, jsHeapSizeLimit: 0 },
    { ...CHROME_MEMORY, jsHeapSizeLimit: 1.5 },
  ]) {
    expect([odd, browserVm(odd as any)]).toEqual([odd, null]);
  }
});

test("an answer that is not the VM's is none", () => {
  expect(parseVmStats({ limits: LIMITS, usage: USAGE })).toEqual({ limits: LIMITS, usage: USAGE });
  expect(parseVmStats({ limits: LIMITS, usage: null })).toEqual({ limits: LIMITS, usage: null });
  expect(parseVmStats({ limits: { ...LIMITS, maxNodes: null }, usage: null })?.limits.maxNodes).toBe(null);
  expect(parseVmStats(null)).toBe(null);
  expect(parseVmStats({ usage: USAGE })).toBe(null);
  expect(parseVmStats({ limits: { ...LIMITS, memoryBytes: "256MB" }, usage: null })).toBe(null);
  expect(parseVmStats({ limits: LIMITS, usage: { ...USAGE, nodes: -1 } })).toBe(null);
  expect(parseVmStats({ limits: LIMITS, usage: 3 })).toBe(null);
  // A figure the host has not is null, not a wrong answer; one that is no whole number still is.
  expect(parseVmStats(BROWSER_VM)).toEqual(BROWSER_VM);
  expect(parseVmStats({ limits: LIMITS, usage: { jsHeapBytes: 5 } })?.usage).toEqual({ jsHeapBytes: 5, jsObjects: null, nodes: null, nodeIds: null });
  expect(parseVmStats({ limits: LIMITS, usage: { ...USAGE, jsObjects: 1.5 } })).toBe(null);
  expect(parseVmStats({ limits: LIMITS, usage: { ...USAGE, jsHeapBytes: "48234496" } })).toBe(null);
  expect(parseVmStats({ limits: LIMITS, usage: { ...BROWSER_VM.usage, jsHeapBytes: -5 } })).toBe(null);
  // A reading with no figure at all is no reading.
  expect(parseVmStats({ limits: LIMITS, usage: { jsHeapBytes: null, jsObjects: null, nodes: null, nodeIds: null } })).toEqual({ limits: LIMITS, usage: null });
});

test("the host samples while anything watches: the first watch starts it, the last stop ends it", async () => {
  const sent: boolean[] = [];
  const watch = watchCounter(async (on) => {
    sent.push(on);
  });
  const panel = watch();
  const other = watch();
  await panel.started;
  await other.started;
  expect(sent).toEqual([true]);
  panel.stop();
  panel.stop();
  expect(sent).toEqual([true]);
  other.stop();
  expect(sent).toEqual([true, false]);
  watch().stop();
  expect(sent).toEqual([true, false, true, false]);
});

/** The host's side: the VM answers with `usage` (the desktop shell's limits) or `report`, and the watches are counted. */
function shell(usage: typeof USAGE | null, report?: unknown) {
  const watches: boolean[] = [];
  const reads = { count: 0 };
  return {
    watches,
    reads,
    host: {
      "morph.vm.watch": (data: any) => {
        watches.push(data?.on);
        return null;
      },
      "morph.vm": () => {
        reads.count += 1;
        return report === undefined ? { limits: LIMITS, usage } : report;
      },
    },
  };
}

const DESKTOP_HINT = "text:/as read after it last went idle/";
const BROWSER_HINT = "text:/The browser may round the figures/";

test("in the desktop app the card shows the VM against its limits, and is watched while open", async () => {
  const fake = shell(USAGE);
  const { app } = await openConsole({
    location: LOCATION,
    runtime: "desktop",
    features: ["vmStats"],
    host: fake.host,
    api: { "GET /proxy:/overview": { body: OVERVIEW } },
  });
  await app.waitFor("id:runtime-vm-rows >> text:46.0 MiB of 256 MiB (18%)");
  // The card head sets its title in capitals.
  expect(app.shows("id:runtime-vm >> text:APP JS VM")).toBe(true);
  expect(app.shows("id:runtime-vm-rows >> text:18,342 of 200,000 (9%)")).toBe(true);
  expect(app.shows("id:runtime-vm-rows >> text:312,004")).toBe(true);
  expect(app.shows("id:runtime-vm-rows >> text:2 s per call")).toBe(true);
  expect(app.shows(`id:runtime-vm >> ${DESKTOP_HINT}`)).toBe(true);
  expect(app.count("id:runtime-vm-hint")).toBe(1);
  expect(app.shows(`id:runtime-vm >> ${BROWSER_HINT}`)).toBe(false);
  expect(fake.watches).toEqual([true]);

  // Another section: the panel goes, and the shell stops sampling.
  await app.press("id:settings-section-general");
  await app.waitUntil(() => app.count("id:runtime-vm") === 0);
  await app.waitUntil(() => fake.watches.length === 2);
  expect(fake.watches).toEqual([true, false]);
  app.dispose();
});

test("until the shell has a sample the card says the VM is not measured yet", async () => {
  const fake = shell(null);
  const { app } = await openConsole({
    location: LOCATION,
    runtime: "desktop",
    features: ["vmStats"],
    host: fake.host,
    api: { "GET /proxy:/overview": { body: OVERVIEW } },
  });
  await app.waitFor("id:runtime-vm-rows >> text:2 s per call");
  expect(app.count("id:runtime-vm-rows >> text:Not measured yet")).toBe(3);
  app.dispose();
});

test("the card shows without the agent's overview: it is the app's VM, not the agent's", async () => {
  const fake = shell(USAGE);
  const { app } = await openConsole({
    location: LOCATION,
    runtime: "desktop",
    features: ["vmStats"],
    host: fake.host,
    api: { "GET /proxy:/overview": { status: 500, body: { error: "down" } } },
  });
  await app.waitFor("id:runtime-vm-rows >> text:46.0 MiB of 256 MiB (18%)");
  expect(app.count("id:runtime-metrics")).toBe(0);
  app.dispose();
});

test("in a browser that tells its heap the card shows it against the browser's limit, and says what it cannot read", async () => {
  const fake = shell(null, browserVm(CHROME_MEMORY));
  const { app } = await openConsole({
    location: LOCATION,
    runtime: "web",
    features: ["pickFile", "saveFile", "vmStats"],
    host: fake.host,
    api: { "GET /proxy:/overview": { body: OVERVIEW } },
  });
  await app.waitFor("id:runtime-vm-rows >> text:46.1 MiB of 4.00 GiB (1%)");
  expect(app.shows("id:runtime-vm >> text:APP JS VM")).toBe(true);
  // Nodes and objects: a browser counts neither, and the card does not make them 0.
  expect(app.count("id:runtime-vm-rows >> text:Not measured yet")).toBe(2);
  expect(app.shows("id:runtime-vm-rows >> text:No limit")).toBe(true);
  expect(app.count("id:runtime-vm-rows >> text:0")).toBe(0);
  // A browser tab's card has no note: its lines only.
  expect(app.count("id:runtime-vm-hint")).toBe(0);
  expect(app.shows(`id:runtime-vm >> ${BROWSER_HINT}`)).toBe(false);
  expect(app.shows(`id:runtime-vm >> ${DESKTOP_HINT}`)).toBe(false);
  expect(app.texts().some((text) => /not the agent/.test(text))).toBe(false);
  // The card is in the Status section, beside the agent's own figures.
  expect(app.shows("id:runtime-metrics")).toBe(true);
  app.dispose();
});

test("a browser's card shows without the agent's overview too", async () => {
  const fake = shell(null, browserVm(CHROME_MEMORY));
  const { app } = await openConsole({
    location: LOCATION,
    runtime: "web",
    features: ["vmStats"],
    host: fake.host,
    api: { "GET /proxy:/overview": { status: 500, body: { error: "down" } } },
  });
  await app.waitFor("id:runtime-vm-rows >> text:46.1 MiB of 4.00 GiB (1%)");
  expect(app.count("id:runtime-metrics")).toBe(0);
  app.dispose();
});

// A host without the feature is never asked, whatever it could answer.
for (const [name, options] of [
  ["a desktop app without the feature", { runtime: "desktop", features: [] }],
  ["a browser that does not tell its heap", { runtime: "web", features: ["pickFile", "saveFile"] }],
  // The phone app's own host (lib/mobileHost.ts) answers `morph.boot`: nsh tells an app nothing of its VM.
  ["the Android app", { platform: "android" }],
  ["the Android app on a tablet", { platform: "android", width: 1280, height: 800 }],
  ["the iOS app", { platform: "ios" }],
] as [string, Parameters<typeof openConsole>[0]][]) {
  test(`no VM card in ${name}, and the host is not asked`, async () => {
    const fake = shell(USAGE);
    const { app } = await openConsole({
      location: LOCATION,
      ...options,
      host: fake.host,
      api: { "GET /proxy:/overview": { body: OVERVIEW } },
    });
    await app.waitFor("id:runtime-metrics");
    expect(app.count("id:runtime-vm")).toBe(0);
    expect(app.shows("text:APP JS VM")).toBe(false);
    expect(fake.watches).toEqual([]);
    expect(fake.reads.count).toBe(0);
    app.dispose();
  });
}
