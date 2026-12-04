// The Usage page's Coding agents button and the page it opens (pages/coders/CodersPage.tsx): each
// local coding CLI's subscription quota, a tank of water per window with the share left and when it
// resets. Opening the page shows the saved quotas and reads the installed coders' now, the panels
// saying "Reading…" meanwhile. No button for agents without the CLIs, nor for agents built before
// the route.
import { expect, test } from "nsh/test";
import { normalizeCoderQuota, runsOutAt, shownCoders, untilText, windowExpired, windowGroups, windowLabel, windowTone } from "../components/observe/coder-quota";
import { CIRCLE_BUTTON_SIZES } from "../components/ui";
import { TOOLBAR_PILL_HEIGHT, toolbarPillWidth } from "../components/shared/ToolbarPill";
import { openConsole } from "./harness";

const USAGE = { "GET /proxy:/stats/llm/usage": { body: { summary: {}, api_hosts: [], models: [] } }, "GET /proxy:/stats/llm/daily": { body: { days: [], summary: {}, models: [] } } };
// 3 hours 10 minutes (and a little) from now: "resets in 3h10m".
const LATER = new Date(Date.now() + (190 * 60 + 20) * 1000).toISOString();

/** Waits, with plain timers, until `ok` holds (the app's steps would wait for it to be quiet). */
async function until(ok: () => boolean, ms = 5000) {
  const end = Date.now() + ms;
  while (!ok()) {
    if (Date.now() > end) throw new Error("timed out");
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
}

const CLAUDE = {
  backend: "claude",
  status: "allowed_warning",
  observed_at: "2026-11-13T09:00:00Z",
  source: "run",
  windows: [
    { kind: "five_hour", window_minutes: 300, used_percent: 92, resets_at: LATER, status: "allowed_warning" },
    { kind: "seven_day", window_minutes: 10080, used_percent: 30, resets_at: LATER, status: "allowed" },
  ],
};
const CODEX = {
  backend: "codex",
  plan: "pro",
  status: "allowed",
  observed_at: "2026-11-13T10:00:00Z",
  source: "read",
  windows: [{ kind: "primary", window_minutes: 10080, used_percent: 9, resets_at: LATER, status: "allowed" }],
};

// The Antigravity CLI's quota: its limits are per model group. Here the Gemini group has a 5-hour
// and a weekly window, and the other group's week is used up.
const AGY = {
  backend: "agy",
  status: "allowed_warning",
  observed_at: "2026-11-15T12:00:00Z",
  source: "read",
  groups: [
    { name: "Gemini Models", models: ["Gemini 3.8 Flash", "Gemini 3.8 Pro"] },
    { name: "Claude and GPT models", models: ["Claude Sonnet 4.6", "GPT-OSS 120B"] },
  ],
  windows: [
    { kind: "gemini-5h", group: "Gemini Models", window_minutes: 300, used_percent: 41, resets_at: LATER, status: "allowed" },
    { kind: "gemini-weekly", group: "Gemini Models", window_minutes: 10080, used_percent: 7, resets_at: LATER, status: "allowed" },
    { kind: "3p-weekly", group: "Claude and GPT models", window_minutes: 10080, used_percent: 100, resets_at: LATER, status: "rejected" },
  ],
};

// Grok Build's plan limit as `grok usage --json` gave it for a Free plan: one window, no period
// named, so no length.
const GROK = {
  backend: "grok",
  plan: "Free",
  status: "allowed",
  observed_at: "2026-12-03T11:15:00Z",
  source: "read",
  windows: [{ kind: "usage", used_percent: 0, resets_at: LATER, status: "allowed" }],
};

test("windows are named by their length, and the bars warn near the limit", () => {
  expect(windowLabel({ kind: "five_hour", window_minutes: 300 })).toBe("5h");
  expect(windowLabel({ kind: "primary", window_minutes: 10080 })).toBe("7d");
  expect(windowLabel({ kind: "seven_day_opus", window_minutes: 10080 })).toBe("7d opus");
  expect(windowLabel({ kind: "seven_day_fable", window_minutes: 10080 })).toBe("7d fable");
  expect(windowLabel({ kind: "odd" })).toBe("odd");
  expect(windowTone({ kind: "a", used_percent: 50 })).toBe(undefined);
  expect(windowTone({ kind: "a", used_percent: 70 })).toBe("warn");
  expect(windowTone({ kind: "a", used_percent: 10, status: "allowed_warning" })).toBe("warn");
  expect(windowTone({ kind: "a", used_percent: 90 })).toBe("danger");
  expect(windowTone({ kind: "a", used_percent: 10, status: "rejected" })).toBe("danger");
  const now = new Date("2026-11-13T10:00:00Z");
  expect(untilText("2026-11-13T13:10:00Z", now)).toBe("3h10m");
  expect(untilText("2026-11-18T14:00:00Z", now)).toBe("5d 4h");
  expect(untilText("2026-11-13T10:12:00Z", now)).toBe("12m");
  expect(untilText("2026-11-13T09:00:00Z", now)).toBe("");
  expect(untilText("", now)).toBe("");
  expect(windowExpired({ kind: "a", resets_at: "2026-11-13T09:00:00Z" }, now)).toBe(true);
  expect(windowExpired({ kind: "a", resets_at: LATER }, now)).toBe(false);
  // Run out before the reset at the pace so far: 110 of 300 minutes gone with 92% used leaves
  // some 10 minutes; with 30% used it lasts past the reset; unused or used up, nothing to say.
  const five = { kind: "a", window_minutes: 300, resets_at: "2026-11-13T13:10:00Z" };
  expect(untilText(runsOutAt({ ...five, used_percent: 92 }, now), now)).toBe("10m");
  expect(runsOutAt({ ...five, used_percent: 30 }, now)).toBe("");
  expect(runsOutAt({ ...five, used_percent: 0 }, now)).toBe("");
  expect(runsOutAt({ ...five, used_percent: 100 }, now)).toBe("");
  expect(runsOutAt({ ...five, used_percent: 92, resets_at: "2026-11-13T09:00:00Z" }, now)).toBe("");
});

test("the coders shown: installed here or with a quota, in a fixed order", () => {
  const payload = normalizeCoderQuota({ quotas: [CLAUDE, { backend: "" }, null], available: { codex: true, claude: false }, errors: { codex: "not logged in" } });
  const shown = shownCoders(payload);
  expect(shown.map((c) => c.backend)).toEqual(["codex", "claude"]);
  expect(shown[0].quota).toBe(null);
  expect(shown[0].error).toBe("not logged in");
  expect(shown[1].quota?.windows.length).toBe(2);
  expect(shownCoders(normalizeCoderQuota({ quotas: [], available: {} }))).toEqual([]);
  expect(shownCoders(normalizeCoderQuota(null))).toEqual([]);
  // Grok Build is the fourth, when installed or with a quota; why it has none to read is a note.
  const four = shownCoders(
    normalizeCoderQuota({ quotas: [], available: { codex: true, claude: true, agy: true, grok: true }, notes: { grok: "grok is not signed in", agy: 3, codex: "" } }),
  );
  expect(four.map((c) => [c.backend, c.title])).toEqual([["codex", "Codex"], ["claude", "Claude Code"], ["agy", "Antigravity CLI"], ["grok", "Grok Build"]]);
  expect(four.map((c) => c.note)).toEqual(["", "", "", "grok is not signed in"]);
  expect(four[3].error).toBe("");
  expect(shownCoders(normalizeCoderQuota({ quotas: [GROK], available: {} })).map((c) => c.backend)).toEqual(["grok"]);
  expect(shownCoders(normalizeCoderQuota({ quotas: [], available: { grok: false } }))).toEqual([]);
});

test("the page shows the saved quotas at once and reads them now, each panel saying so meanwhile", async () => {
  let reads = 0;
  let answer: (() => void) | null = null;
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      ...USAGE,
      "GET /proxy:/stats/coder/quota": { body: { quotas: [CLAUDE], available: { codex: true, claude: true } } },
      // Held until the test lets it answer: the read under way.
      "POST /proxy:/stats/coder/quota/refresh": () => {
        reads++;
        return new Promise((resolve) => {
          answer = () => resolve({ body: { quotas: [CLAUDE, CODEX], available: { codex: true, claude: true } } });
        });
      },
    },
  });
  // A button in Usage's bar, and nothing read before the page opens.
  await app.waitFor("id:stats-coders-open");
  expect(reads).toBe(0);

  // A step waits for the app to be quiet, and the held read keeps it busy: the press is awaited
  // once the read answers, and the screen meanwhile is watched with plain timers.
  const pressed = app.press("id:stats-coders-open");
  await until(() => reads === 1 && app.shows("id:stats-coder-codex-loading"));
  // While it reads: Claude Code's saved windows show, its panel says it is reading, and Codex,
  // with nothing saved, has a scanning line.
  expect(app.shows("id:coders-page")).toBe(true);
  expect(app.shows("id:stats-coder-claude-five_hour-tank")).toBe(true);
  expect(app.shows("id:stats-coder-claude >> text:Reading…")).toBe(true);

  answer!();
  await pressed;
  await app.waitFor("id:stats-coder-codex-primary");
  await app.waitFor("id:stats-coder-codex-loading", { state: "gone" });
  expect(app.shows("text:Reading…")).toBe(false);
  // Each window: the share left, large, and when it starts again.
  expect(app.shows("id:stats-coder-claude-five_hour >> text:8%")).toBe(true);
  expect(app.shows("id:stats-coder-claude-seven_day >> text:70%")).toBe(true);
  expect(app.shows("id:stats-coder-codex-primary >> text:91%")).toBe(true);
  expect(app.texts()).toContain("Resets in 3h10m");
  // The tank says it all to a screen reader.
  expect(app.shows("label:7d: 70% left, Resets in 3h10m")).toBe(true);
  // The 5-hour window is used faster than its time runs: it says when it runs out, not when it resets.
  expect(app.shows("id:stats-coder-claude-five_hour >> text:Runs out in ~10m")).toBe(true);
  // A tap on it shows when the window resets instead, and another switches back.
  await app.press("id:stats-coder-claude-five_hour-detail");
  expect(app.shows("id:stats-coder-claude-five_hour >> text:Resets in 3h10m")).toBe(true);
  expect(app.shows("id:stats-coder-claude-five_hour >> text:Runs out in ~10m")).toBe(false);
  await app.press("id:stats-coder-claude-five_hour-detail");
  expect(app.shows("id:stats-coder-claude-five_hour >> text:Runs out in ~10m")).toBe(true);
  // Codex's plan, by its name.
  expect(app.shows("id:stats-coder-codex >> text:Pro")).toBe(true);
  expect(reads).toBe(1);
});

test("the page opens from Usage's bar, and its back arrow goes back to Usage", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      ...USAGE,
      "GET /proxy:/stats/coder/quota": { body: { quotas: [CODEX], available: { codex: true } } },
      "POST /proxy:/stats/coder/quota/refresh": { body: { quotas: [CODEX], available: { codex: true } } },
    },
  });
  await app.press("id:stats-coders-open");
  await app.waitFor("id:stats-coder-codex-primary");
  await app.press("id:coders-back");
  await app.waitFor("id:stats-page");
  expect(app.shows("id:coders-page")).toBe(false);
});

test("a failed read says why under the coder, and one with nothing reported says so", async () => {
  const { app } = await openConsole({
    location: "/e/default/coders",
    api: {
      ...USAGE,
      "GET /proxy:/stats/coder/quota": { body: { quotas: [], available: { codex: true, claude: true } } },
      "POST /proxy:/stats/coder/quota/refresh": {
        body: { quotas: [], available: { codex: true, claude: true }, errors: { codex: "codex app-server: not logged in" } },
      },
    },
  });
  await app.waitFor("id:stats-coder-codex-error");
  expect(app.texts()).toContain("codex app-server: not logged in");
  expect(app.shows("id:stats-coder-claude-empty")).toBe(true);
  expect(app.texts()).toContain("Nothing reported yet.");
});

test("an agent with a saved quota and neither CLI here shows it without a read", async () => {
  let reads = 0;
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      ...USAGE,
      "GET /proxy:/stats/coder/quota": { body: { quotas: [CODEX], available: {} } },
      "POST /proxy:/stats/coder/quota/refresh": () => {
        reads++;
        return { body: { quotas: [CODEX], available: {} } };
      },
    },
  });
  await app.press("id:stats-coders-open");
  await app.waitFor("id:stats-coder-codex-primary");
  await app.wait(100);
  expect(reads).toBe(0);
  expect(app.shows("text:Reading…")).toBe(false);
});

test("Usage's two actions are one toolbar pill at the bar's right: round icon buttons named by what they open", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: { ...USAGE, "GET /proxy:/stats/coder/quota": { body: { quotas: [CLAUDE], available: { claude: true } } } },
  });
  await app.waitFor("id:stats-toolbar >> id:stats-coders-open");
  expect(app.shows("id:stats-toolbar >> id:stats-open-models")).toBe(true);
  // The pill the chat page has: 44pt tall, as wide as its two 38pt buttons, 2pt in and apart.
  const pill = app.layout("id:stats-toolbar")!;
  expect([pill.width, pill.height]).toEqual([toolbarPillWidth(2), TOOLBAR_PILL_HEIGHT]);
  // At the bar's right end, its gutter from the page's edge.
  const page = app.layout("id:stats-page")!;
  expect(page.x + page.width - (pill.x + pill.width)).toBeLessThanOrEqual(32);
  expect(pill.x).toBeGreaterThan(page.x + page.width / 2);
  const models = app.layout("id:stats-open-models")!;
  const coders = app.layout("id:stats-coders-open")!;
  for (const button of [models, coders]) expect([button.width, button.height]).toEqual([CIRCLE_BUTTON_SIZES.md, CIRCLE_BUTTON_SIZES.md]);
  expect(models.x).toBeLessThan(coders.x);
  expect(coders.x + coders.width).toBeLessThanOrEqual(pill.x + pill.width);
  // No drawn labels: the names are the buttons' accessible names.
  expect(app.shows("id:stats-toolbar >> text:Model prices")).toBe(false);
  expect(app.shows("id:stats-toolbar >> text:Coding agents")).toBe(false);
  expect(app.shows("role:button[Model prices]")).toBe(true);
  expect(app.shows("role:button[Coding agents]")).toBe(true);
  // Each still opens its page.
  await app.press("role:button[Coding agents]");
  await app.waitFor("id:coders-page");
  app.dispose();
});

test("without the coders the pill holds Models alone", async () => {
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: { ...USAGE, "GET /proxy:/stats/coder/quota": { status: 404, body: { error: "not found" } } },
  });
  await app.waitFor("id:stats-toolbar >> id:stats-open-models");
  await app.wait(100);
  expect(app.count("id:stats-coders-open")).toBe(0);
  expect(app.layout("id:stats-toolbar")!.width).toBe(toolbarPillWidth(1));
  app.dispose();
});

test("no button where neither CLI is installed, nor for an agent without the route", async () => {
  for (const quota of [
    { body: { quotas: [], available: { codex: false, claude: false } } },
    { status: 404, body: { error: "not found" } },
  ]) {
    const { app } = await openConsole({ location: "/e/default/stats", api: { ...USAGE, "GET /proxy:/stats/coder/quota": quota } });
    await app.waitFor("NO USAGE RECORDS");
    await app.wait(100);
    expect(app.shows("id:stats-coders-open")).toBe(false);
    await app.dispose();
  }
});

test("a coder's windows by model group: one unnamed group without groups, one per group with them", () => {
  const payload = normalizeCoderQuota({ quotas: [CODEX, AGY, { backend: "claude", windows: [], groups: [null, { name: "" }, { name: "G", models: [1, "m"] }] }], available: { agy: true } });
  expect(shownCoders(payload).map((c) => c.backend)).toEqual(["codex", "claude", "agy"]);
  const [codex, agy, claude] = payload.quotas;
  expect(windowGroups(codex).map((g) => [g.name, g.models, g.windows.map((w) => w.kind)])).toEqual([["", [], ["primary"]]]);
  expect(windowGroups(agy).map((g) => [g.name, g.models, g.windows.map((w) => w.kind)])).toEqual([
    ["Gemini Models", ["Gemini 3.8 Flash", "Gemini 3.8 Pro"], ["gemini-5h", "gemini-weekly"]],
    ["Claude and GPT models", ["Claude Sonnet 4.6", "GPT-OSS 120B"], ["3p-weekly"]],
  ]);
  expect(claude.groups).toEqual([{ name: "G", models: ["m"] }]);
  expect(windowGroups(claude)).toEqual([]);
  expect(windowGroups(null)).toEqual([]);
  // A window whose group the quota does not list still shows, under its group's name.
  expect(windowGroups({ ...agy, groups: [] }).map((g) => [g.name, g.models])).toEqual([["Gemini Models", []], ["Claude and GPT models", []]]);
});

test("the Antigravity CLI is a third coder: a tank per window, each named with its model group", async () => {
  let reads = 0;
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      ...USAGE,
      // Only agy is installed here: the button shows for it, and the page reads its quota.
      "GET /proxy:/stats/coder/quota": { body: { quotas: [CODEX], available: { codex: false, claude: false, agy: true } } },
      "POST /proxy:/stats/coder/quota/refresh": () => {
        reads++;
        return { body: { quotas: [AGY, CODEX], available: { codex: false, claude: false, agy: true } } };
      },
    },
  });
  await app.press("id:stats-coders-open");
  await app.waitFor("id:stats-coder-agy-gemini-weekly");
  expect(reads).toBe(1);
  // Codex first, agy after it, under its own name.
  expect(app.shows("id:stats-coder-codex-primary")).toBe(true);
  expect(app.shows("id:stats-coder-claude")).toBe(false);
  expect(app.shows("id:stats-coder-agy >> text:Antigravity CLI")).toBe(true);
  // Each window: its length and its group over its tank, the share left under it.
  expect(app.shows("id:stats-coder-agy-gemini-5h >> text:Gemini Models")).toBe(true);
  expect(app.shows("id:stats-coder-agy-3p-weekly >> text:Claude and GPT models")).toBe(true);
  expect(app.shows("id:stats-coder-agy-gemini-5h >> text:59%")).toBe(true);
  expect(app.shows("id:stats-coder-agy-gemini-weekly >> text:93%")).toBe(true);
  expect(app.shows("id:stats-coder-agy-3p-weekly >> text:0%")).toBe(true);
  // The tanks say their group to a screen reader.
  expect(app.shows("label:Gemini Models 7d: 93% left, Resets in 3h10m")).toBe(true);
  expect(app.shows("label:Claude and GPT models 7d: 0% left, Resets in 3h10m")).toBe(true);
  // Gemini's 5 hours are going faster than they pass: it says when they run out.
  expect(app.shows("id:stats-coder-agy-gemini-5h >> text:/^Runs out in ~2h/")).toBe(true);
});

test("the Antigravity CLI not signed in: the read's reason shows under it", async () => {
  const { app } = await openConsole({
    location: "/e/default/coders",
    api: {
      ...USAGE,
      "GET /proxy:/stats/coder/quota": { body: { quotas: [], available: { agy: true } } },
      "POST /proxy:/stats/coder/quota/refresh": {
        body: { quotas: [], available: { agy: true }, errors: { agy: "agy is not signed in: run `agy` once in a terminal and sign in with a Google account, then try again" } },
      },
    },
  });
  await app.waitFor("id:stats-coder-agy-error");
  expect(app.texts().some((text) => text.startsWith("agy is not signed in"))).toBe(true);
  expect(app.shows("id:stats-coder-agy-empty")).toBe(true);
});

test("Grok Build is a fourth coder: its plan and its one window, read with the others", async () => {
  let reads = 0;
  const { app } = await openConsole({
    location: "/e/default/stats",
    api: {
      ...USAGE,
      // Only grok is installed here: the button shows for it, and the page reads its quota.
      "GET /proxy:/stats/coder/quota": { body: { quotas: [], available: { codex: false, claude: false, agy: false, grok: true } } },
      "POST /proxy:/stats/coder/quota/refresh": () => {
        reads++;
        return { body: { quotas: [GROK], available: { codex: false, claude: false, agy: false, grok: true } } };
      },
    },
  });
  await app.press("id:stats-coders-open");
  await app.waitFor("id:stats-coder-grok-usage");
  expect(reads).toBe(1);
  expect(app.shows("id:stats-coder-grok >> text:Grok Build")).toBe(true);
  expect(app.shows("id:stats-coder-grok >> text:Free")).toBe(true);
  expect(app.shows("id:stats-coder-codex")).toBe(false);
  // The window is named as the CLI names the figure, with all of it left.
  expect(app.shows("id:stats-coder-grok-usage >> text:usage")).toBe(true);
  expect(app.shows("id:stats-coder-grok-usage >> text:100%")).toBe(true);
  expect(app.shows("label:usage: 100% left, Resets in 3h10m")).toBe(true);
  expect(app.shows("id:stats-coder-grok-note")).toBe(false);
  expect(app.shows("id:stats-coder-grok-error")).toBe(false);
});

test("Grok Build with nothing to read says why in a note, not as an error, and keeps what it had", async () => {
  const note = "grok is not signed in: run `grok login` in a terminal, then try again";
  const { app } = await openConsole({
    location: "/e/default/coders",
    api: {
      ...USAGE,
      "GET /proxy:/stats/coder/quota": { body: { quotas: [CODEX], available: { codex: true, grok: true } } },
      "POST /proxy:/stats/coder/quota/refresh": { body: { quotas: [CODEX], available: { codex: true, grok: true }, notes: { grok: note } } },
    },
  });
  await app.waitFor("id:stats-coder-grok-note");
  expect(app.texts()).toContain(note);
  // The note is all its panel says: no red error, and no "Nothing reported yet." beside it.
  expect(app.shows("id:stats-coder-grok-error")).toBe(false);
  expect(app.shows("id:stats-coder-grok-empty")).toBe(false);
  expect(app.shows("id:stats-coder-codex-primary")).toBe(true);
  expect(app.shows("id:stats-coder-codex-note")).toBe(false);
  await app.dispose();

  // With a quota saved earlier, the tank stays and the note is under it.
  const kept = await openConsole({
    location: "/e/default/coders",
    api: {
      ...USAGE,
      "GET /proxy:/stats/coder/quota": { body: { quotas: [GROK], available: { grok: true } } },
      "POST /proxy:/stats/coder/quota/refresh": {
        body: { quotas: [GROK], available: { grok: true }, notes: { grok: "grok usage limits are managed by your team" } },
      },
    },
  });
  await kept.app.waitFor("id:stats-coder-grok-note");
  expect(kept.app.shows("id:stats-coder-grok-usage-tank")).toBe(true);
  expect(kept.app.texts()).toContain("grok usage limits are managed by your team");
});
