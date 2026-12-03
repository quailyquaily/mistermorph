// Settings › Runtime's app VM card: in the desktop app, the JS VM the Console runs in, its heap and
// nodes against its limits, as the shell reports them (`morph.desktop.vm`, desktop/nsh/src/host.rs).
// The shell samples the VM only while the card is open (`morph.desktop.vm.watch`).
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";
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
const LOCATION = "/e/default/settings/runtime";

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

test("an answer that is not the VM's is none", () => {
  expect(parseVmStats({ limits: LIMITS, usage: USAGE })).toEqual({ limits: LIMITS, usage: USAGE });
  expect(parseVmStats({ limits: LIMITS, usage: null })).toEqual({ limits: LIMITS, usage: null });
  expect(parseVmStats({ limits: { ...LIMITS, maxNodes: null }, usage: null })?.limits.maxNodes).toBe(null);
  expect(parseVmStats(null)).toBe(null);
  expect(parseVmStats({ usage: USAGE })).toBe(null);
  expect(parseVmStats({ limits: { ...LIMITS, memoryBytes: "256MB" }, usage: null })).toBe(null);
  expect(parseVmStats({ limits: LIMITS, usage: { ...USAGE, nodes: -1 } })).toBe(null);
  expect(parseVmStats({ limits: LIMITS, usage: 3 })).toBe(null);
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

/** The desktop shell's side: the VM answers with `usage`, and the watches are counted. */
function shell(usage: typeof USAGE | null) {
  const watches: boolean[] = [];
  return {
    watches,
    host: {
      "morph.desktop.vm.watch": (data: any) => {
        watches.push(data?.on);
        return null;
      },
      "morph.desktop.vm": () => ({ limits: LIMITS, usage }),
    },
  };
}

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

for (const [name, runtime, features] of [
  ["a desktop app without the feature", "desktop", []],
  ["the web", "web", ["vmStats"]],
] as const) {
  test(`no VM card in ${name}, and no watch`, async () => {
    const fake = shell(USAGE);
    const { app } = await openConsole({
      location: LOCATION,
      runtime,
      features: [...features],
      host: fake.host,
      api: { "GET /proxy:/overview": { body: OVERVIEW } },
    });
    await app.waitFor("id:runtime-metrics");
    expect(app.count("id:runtime-vm")).toBe(0);
    expect(fake.watches).toEqual([]);
    app.dispose();
  });
}
