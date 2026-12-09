// Elapsed times in Settings: the duration control on its own (tests/fixtures/settings-fields-app.tsx,
// /durations), and on the real Settings page what each form saves.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";
import { openFixture, out } from "./fixtures/settings-fields-open";

async function retype(app: App, selector: string, text: string) {
  await app.clear(selector);
  await app.type(selector, text);
}

/** Chooses an option of the list that is open (over the page, so the last of its text). */
async function choose(app: App, title: string) {
  await app.press(`text:${title} >> nth=${app.count(`text:${title}`) - 1}`);
}

test("a preset is kept as it is stored: the custom editor changes nothing until an amount is typed", async () => {
  const { app } = await openFixture("/durations");
  await app.waitFor("id:cache");
  expect(app.shows("text:Short (5 minutes)")).toBe(true);
  await app.press("id:cache");
  await app.press("text:Custom duration");
  // The amount has the focus, and the empty box says what is still chosen.
  await app.waitFor("label:cache (minutes)");
  expect(app.value("id:cache")).toBe("");
  expect(app.shows("text:Short (5 minutes)")).toBe(true);
  expect(out(app, "cache-sent")).toBe("0");
  await app.press("label:cache: unit, minutes");
  await app.press("text:hours");
  await app.waitFor("label:cache (hours)");
  expect(out(app, "cache")).toBe("short");
  expect(out(app, "cache-sent")).toBe("0");
  await app.type("id:cache", "2");
  await app.waitUntil(() => out(app, "cache") === "2h");
  // Cleared: unset, which is Default, not zero.
  await app.clear("id:cache");
  await app.waitUntil(() => out(app, "cache") === "");
  expect(app.shows("text:Default")).toBe(true);
  for (const [title, value] of [["Off", "off"], ["Long (1 hour)", "long"], ["Short (5 minutes)", "short"], ["Default", ""]]) {
    await app.press(app.shows("label:cache: show choices") ? "label:cache: show choices" : "label:cache");
    await choose(app, title);
    await app.waitUntil(() => out(app, "cache") === value);
  }
});

test("a custom value shows as an amount and a unit, and a value set from outside shows as what it is", async () => {
  const { app } = await openFixture("/durations");
  await app.waitFor("id:cache-custom");
  expect(app.value("id:cache-custom")).toBe("10");
  await retype(app, "id:cache-custom", "15");
  await app.waitUntil(() => out(app, "cache-custom") === "15m");
  await app.press("id:discard-cache-custom");
  await app.waitUntil(() => app.value("id:cache-custom") === "10");
  await app.press("label:cache-custom: show choices");
  await app.press("text:Off");
  await app.waitUntil(() => out(app, "cache-custom") === "off");
  await app.waitFor("label:cache-custom (minutes)", { state: "gone" });
  await app.press("id:discard-cache-custom");
  await app.waitUntil(() => app.value("id:cache-custom") === "10");
  // Text the units cannot show stays text, with the presets beside it.
  expect(app.value("id:cache-raw")).toBe("500ms");
  await app.type("id:cache-raw", "0");
  await app.waitUntil(() => out(app, "cache-raw") === "500ms0");
  await app.press("label:cache-raw: show choices");
  await app.press("text:Long (1 hour)");
  await app.waitUntil(() => out(app, "cache-raw") === "long");
});

test("an amount on the way through a preset's stays in the editor; discarding shows the preset", async () => {
  const { app } = await openFixture("/durations");
  await app.waitFor("text:Every 30 minutes");
  await app.press("id:beat");
  await app.press("text:Custom duration");
  await app.waitFor("label:beat (minutes)");
  // A preset that is a duration is where the editor starts.
  expect(app.value("id:beat")).toBe("30");
  expect(out(app, "beat-sent")).toBe("0");
  await retype(app, "id:beat", "150");
  await app.waitUntil(() => out(app, "beat") === "2h30m");
  expect(app.value("id:beat")).toBe("150");
  await retype(app, "id:beat", "15");
  await app.waitUntil(() => out(app, "beat") === "15m");
  expect(app.shows("label:beat (minutes)")).toBe(true);
  await app.press("id:discard-beat");
  await app.waitFor("text:Every 30 minutes");
  expect(app.shows("label:beat (minutes)")).toBe(false);
});

test("days: whole days in any unit are the integer, anything else is never rounded", async () => {
  const { app } = await openFixture("/durations");
  await app.waitFor("id:days");
  expect(app.value("id:days")).toBe("7");
  expect(app.value("id:days-zero")).toBe("0");
  await retype(app, "id:days", "48");
  await app.press("label:days: unit, days");
  await app.press("text:hours");
  await app.waitUntil(() => out(app, "days") === "2");
  await retype(app, "id:days", "36");
  await app.waitUntil(() => out(app, "days") === "36h");
  await retype(app, "id:days", "0");
  await app.waitUntil(() => out(app, "days") === "0");
  await app.clear("id:days");
  await app.waitUntil(() => out(app, "days") === "");
  await app.press("id:discard-days");
  await app.waitUntil(() => app.value("id:days") === "7");
  expect(app.shows("label:days (days)")).toBe(true);
  // A sign cannot be typed.
  await retype(app, "id:days", "-3");
  await app.waitUntil(() => out(app, "days") === "3");
});

test("a duration keeps its text until it changes, and an edit back restores it", async () => {
  const { app } = await openFixture("/durations");
  await app.waitFor("id:time");
  expect(app.value("id:time")).toBe("90");
  expect(app.value("id:compound")).toBe("90");
  expect(app.shows("label:compound (minutes)")).toBe(true);
  await retype(app, "id:time", "91");
  await app.waitUntil(() => out(app, "time") === "1m31s");
  await retype(app, "id:time", "90");
  await app.waitUntil(() => out(app, "time") === "90s");
  // Unset and zero are two things.
  await app.clear("id:time");
  await app.waitUntil(() => out(app, "time") === "");
  expect(app.shows("text:Not set")).toBe(true);
  await app.type("id:time", "0");
  await app.waitUntil(() => out(app, "time") === "0s");
  await retype(app, "id:time", "1.5");
  await app.waitUntil(() => out(app, "time") === "1.5s");
  await app.press("id:discard-time");
  await app.waitUntil(() => app.value("id:time") === "90");
  await app.press("label:compound: unit, minutes");
  await choose(app, "days");
  await app.waitUntil(() => out(app, "compound") === "2160h");
});

test("disabled, none of them takes input or opens a list", async () => {
  const { app } = await openFixture("/durations");
  await app.waitFor("id:toggle-disabled");
  await app.press("id:toggle-disabled");
  await app.waitFor("text:disabled=true");
  const open = ["label:cache", "id:cache-custom", "id:cache-raw", "label:beat", "id:days", "id:time", "label:cache-custom: show choices", "label:days: unit, days"].filter((id) => app.enabled(id));
  expect(open).toEqual([]);
});

test("the unit list closes with Escape and changes nothing", async () => {
  const { app } = await openFixture("/durations");
  await app.waitFor("id:days");
  const shown = app.count("text:hours");
  await app.press("label:days: unit, days");
  await app.waitUntil(() => app.count("text:hours") === shown + 1);
  await app.keyboard.press("escape");
  await app.waitUntil(() => app.count("text:hours") === shown);
  expect(out(app, "days-sent")).toBe("0");
});

test("phones: the choices and the units open as the shared sheet, and back closes it", async () => {
  const { app } = await openFixture("/durations", {}, { width: 390, height: 2400, platform: "android" });
  await app.waitFor("id:days");
  await app.press("label:days: unit, days");
  await app.waitFor("id:days-unit-popup-list");
  await app.back();
  await app.waitFor("id:days-unit-popup-list", { state: "gone" });
  expect(out(app, "days-sent")).toBe("0");
  await app.press("id:cache");
  await app.waitFor("id:cache-popup-list");
  await choose(app, "Custom duration");
  await app.waitFor("label:cache (minutes)");
  await app.type("id:cache", "8");
  await app.waitUntil(() => out(app, "cache") === "8m");
  await app.press("label:cache: show choices");
  await app.waitFor("id:cache-choices-popup-list");
  await choose(app, "Long (1 hour)");
  await app.waitUntil(() => out(app, "cache") === "long");
});

/* ---------- the real Settings page ---------- */

const PROFILE = { name: "cheap", inference_provider: "openai", model: "gpt-5-mini", request_timeout: "90s", cache_ttl: "short", headers: {} };

function agentSettings(profiles: any[], values: Record<string, unknown> = {}, extra: Record<string, unknown> = {}) {
  return {
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    llm: { inference_provider: "openai", model: "gpt-5.2", current_profile: "", profiles, fallback_profiles: [] },
    tools: {},
    mcp: { servers: [] },
    config_values: { "llm.request_timeout": "1m30s", "llm.cache_ttl": "", ...values },
    field_states: {},
    ...extra,
  };
}

/** Settings > Models with these profiles; `puts` are the saves, answered with what was sent. */
async function openModels(profiles: any[], extra: Record<string, unknown> = {}) {
  const puts: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/agent",
    api: {
      "GET /settings/agent": { body: agentSettings(profiles, {}, extra) },
      "PUT /settings/agent": (request) => {
        puts.push(request.json);
        return { body: agentSettings(profiles, request.json.config_changes, extra) };
      },
    },
  });
  await app.waitFor("id:settings-llm-form");
  return { app, puts };
}

const PANE = "id:settings-profile-pane >> ";

async function openProfile(app: App, name: string) {
  await app.press(`id:settings-profile-${name}`);
  await app.waitFor("id:settings-profile-pane");
  await app.press("id:settings-profile-advanced");
  await app.waitFor(`${PANE}id:llm-request_timeout`);
}

const sentProfile = (puts: any[]) => puts[puts.length - 1].llm.profile;

test("Models: a profile's request timeout is an amount and a unit, saved as a Go duration", async () => {
  const { app, puts } = await openModels([PROFILE]);
  await openProfile(app, "cheap");
  expect(app.value(`${PANE}id:llm-request_timeout`)).toBe("90");
  expect(app.shows("label:Request timeout (seconds)")).toBe(true);
  // Typed and typed back: nothing to save.
  await retype(app, `${PANE}id:llm-request_timeout`, "91");
  await app.waitFor("id:settings-save-bar");
  await retype(app, `${PANE}id:llm-request_timeout`, "90");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  await retype(app, `${PANE}id:llm-request_timeout`, "2");
  await app.press("label:Request timeout: unit, seconds");
  await app.press("role:option[minutes]");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > 0);
  expect(sentProfile(puts).request_timeout).toBe("2m");
  expect(sentProfile(puts).cache_ttl).toBe("short");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  expect(app.value(`${PANE}id:llm-request_timeout`)).toBe("2");
});

test("Models: clearing a profile's timeout unsets it", async () => {
  const { app, puts } = await openModels([PROFILE]);
  await openProfile(app, "cheap");
  await app.clear(`${PANE}id:llm-request_timeout`);
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > 0);
  expect(sentProfile(puts).request_timeout).toBe("");
});

test("Models: a profile's cache TTL takes a custom duration and gives its presets back exactly", async () => {
  const { app, puts } = await openModels([PROFILE]);
  await openProfile(app, "cheap");
  await app.press(`${PANE}id:llm-cache_ttl`);
  await app.press("text:Custom duration");
  await app.waitFor(`${PANE}label:Cache TTL (minutes)`);
  expect(app.shows("id:settings-save-bar")).toBe(false);
  await app.type(`${PANE}id:llm-cache_ttl`, "20");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > 0);
  expect(sentProfile(puts).cache_ttl).toBe("20m");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  await app.press(`${PANE}label:Cache TTL: show choices`);
  await choose(app, "Off");
  await app.waitFor("id:settings-save-bar");
  const before = puts.length;
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > before);
  expect(sentProfile(puts).cache_ttl).toBe("off");
});

test("Models: a profile just added has the same control", async () => {
  const { app, puts } = await openModels([PROFILE]);
  await app.press("id:settings-profile-add");
  await app.waitFor("id:settings-add-profile-name");
  await app.type("id:settings-add-profile-name", "fresh");
  await app.press("id:settings-add-profile >> id:llm-provider-trigger");
  await app.waitFor("id:inference-provider-dialog");
  await app.press("id:inference-provider-dialog >> text:OpenAI >> nth=0");
  await app.waitFor("id:inference-provider-dialog", { state: "gone" });
  await app.clear("id:settings-add-profile >> id:llm-model");
  await app.type("id:settings-add-profile >> id:llm-model", "deepseek-test");
  await app.type("id:settings-add-profile >> id:llm-api_key-input", "sk-1");
  await app.press("id:settings-add-profile-save");
  await app.waitUntil(() => puts.length > 0);
  // Nothing was set.
  expect(sentProfile(puts).request_timeout).toBe("");
  expect(sentProfile(puts).cache_ttl).toBe("");
  await app.waitFor("id:settings-profile-fresh");
  await openProfile(app, "fresh");
  expect(app.value(`${PANE}id:llm-request_timeout`)).toBe("");
  await app.type(`${PANE}id:llm-request_timeout`, "3");
  await app.waitFor("id:settings-save-bar");
  const before = puts.length;
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > before);
  expect(sentProfile(puts).request_timeout).toBe("3m");
});

test("Models: the default model's timeout and cache TTL, in the Advanced dialog", async () => {
  const { app, puts } = await openModels([PROFILE]);
  const open = async () => {
    await app.press("id:settings-llm-menu");
    await choose(app, "Advanced settings");
    await app.waitFor("label:Request timeout (seconds)");
  };
  await open();
  expect(app.value("label:Request timeout (seconds)")).toBe("90");
  await app.press("label:Cache TTL");
  await app.press("text:Custom duration");
  await app.type("label:Cache TTL (minutes)", "45");
  // Cancelled: nothing is sent, and the dialog opens on what is stored.
  await app.press("id:settings-advanced >> text:Cancel");
  await app.waitFor("label:Request timeout (seconds)", { state: "gone" });
  expect(puts).toHaveLength(0);
  await open();
  expect(app.shows("label:Cache TTL (minutes)")).toBe(false);
  await app.press("label:Cache TTL");
  await app.press("text:Long (1 hour)");
  await app.press("id:settings-advanced-save");
  await app.waitUntil(() => puts.length === 1);
  expect(puts[0].config_changes).toEqual({ "llm.cache_ttl": "long" });
});

test("Models: a timeout and a cache TTL that come from the environment stay locked", async () => {
  const { app } = await openModels([PROFILE], {
    field_states: {
      "llm.request_timeout": { source: "environment_override", env_name: "MISTER_MORPH_LLM_REQUEST_TIMEOUT", editable: false },
      "llm.cache_ttl": { source: "environment_override", env_name: "MISTER_MORPH_LLM_CACHE_TTL", editable: false },
      "timeout": { editable: false },
    },
  });
  await app.waitFor("label:Run timeout (minutes)");
  expect(app.enabled("label:Run timeout (minutes)")).toBe(false);
  await app.press("id:settings-llm-menu");
  await choose(app, "Advanced settings");
  await app.waitFor("text:MISTER_MORPH_LLM_REQUEST_TIMEOUT");
  expect(app.shows("text:MISTER_MORPH_LLM_CACHE_TTL")).toBe(true);
  expect(app.shows("label:Request timeout (seconds)")).toBe(false);
  expect(app.shows("label:Cache TTL")).toBe(false);
});

test("Models: read-only settings lock a profile's timeout; a decision-only profile has it too", async () => {
  const judge = { ...PROFILE, name: "judge", inference_provider: "typesafe", abilities: ["decision"], request_timeout: "500ms" };
  const locked = await openModels([PROFILE], { read_only: true, read_only_reason: "Managed by the host." });
  await openProfile(locked.app, "cheap");
  expect(locked.app.enabled(`${PANE}id:llm-request_timeout`)).toBe(false);
  expect(locked.app.enabled(`${PANE}label:Request timeout: unit, seconds`)).toBe(false);
  expect(locked.app.enabled(`${PANE}label:Cache TTL`)).toBe(false);
  const { app } = await openModels([judge]);
  await openProfile(app, "judge");
  // No cache for a decision model, and a timeout the units cannot show stays text.
  expect(app.shows(`${PANE}id:llm-cache_ttl`)).toBe(false);
  expect(app.value(`${PANE}id:llm-request_timeout`)).toBe("500ms");
});

test("Automation: heartbeat presets and a custom interval are saved as durations", async () => {
  const puts: any[] = [];
  const body = (changes: Record<string, unknown> = {}) => ({
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    managed_runtimes: [],
    endpoints: [],
    config_values: { "cron.enabled": true, "heartbeat.enabled": true, "heartbeat.interval": "30m0s", ...changes },
    field_states: {},
  });
  const { app } = await openConsole({
    location: "/e/default/settings/automation",
    api: {
      "GET /settings/console": { body: body() },
      "PUT /settings/console": (request) => {
        puts.push(request.json);
        return { body: body(request.json.config_changes) };
      },
    },
  });
  await app.waitFor("text:Every 30 minutes");
  await app.press("label:Heartbeat interval");
  await app.press("text:Custom duration");
  await app.waitFor("label:Heartbeat interval (minutes)");
  expect(app.shows("id:settings-save-bar")).toBe(false);
  await retype(app, "label:Heartbeat interval (minutes)", "45");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length === 1);
  expect(puts[0].config_changes).toEqual({ "heartbeat.interval": "45m" });
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  await app.press("label:Heartbeat interval: show choices");
  await app.press("text:Every 2 hours");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length === 2);
  expect(puts[1].config_changes).toEqual({ "heartbeat.interval": "2h" });
  // Heartbeat off: the interval cannot be changed.
  await app.press("id:setting-heartbeat.enabled-switch");
  await app.waitFor("text:Turn on Heartbeat to change this.");
  expect(app.enabled("label:Heartbeat interval")).toBe(false);
});

test("System: retention is saved as an integer of days, and a fraction of one is refused", async () => {
  const puts: any[] = [];
  const PATH = "stats.llm_usage.retention_days";
  const body = (changes: Record<string, unknown> = {}) => ({
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    config_values: { [PATH]: 0, "logging.file.max_age": "168h0m0s", ...changes },
    field_states: {},
  });
  const { app } = await openConsole({
    location: "/e/default/settings/system",
    api: {
      "GET /settings/system": { body: body() },
      "PUT /settings/system": (request) => {
        puts.push(request.json);
        return { body: body(request.json.config_changes) };
      },
    },
  });
  await app.waitFor("id:settings-system-advanced");
  await app.press("id:settings-system-advanced");
  const field = "label:LLM usage retention (0 keeps all) (days)";
  await app.waitFor(field);
  expect(app.value(field)).toBe("0");
  expect(app.value("label:Log retention (days)")).toBe("7");
  await retype(app, field, "1.5");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("text:/must be a whole number of days, 0 or more/");
  await app.clear(field);
  await app.press("id:settings-save-bar-save");
  expect(puts).toHaveLength(0);
  await app.type(field, "48");
  await app.press("label:LLM usage retention (0 keeps all): unit, days");
  await app.press("text:hours");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length === 1);
  expect(puts[0].config_changes).toEqual({ [PATH]: 2 });
});
