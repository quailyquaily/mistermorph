// The interface's font size: the five levels and their multiples, what is stored and what an unknown
// value means, the fader in Settings and in Setup's appearance step (keys, presses, drags, focus;
// one bar that fills to the level and reads its value out inside itself), and the text it changes
// all over the console at once.
import { expect, test } from "nsh/test";
import type { App } from "nsh/test";
import { FONT_LEVELS, DEFAULT_FONT_LEVEL, clampFontLevel, fontLevelScale, scalePoints, sizeTokens, storedFontLevel } from "../lib/core/typography.js";
import { nshTheme, THEMES } from "../lib/core/themes.js";
import theme from "../theme.json" with { type: "json" };
import { fontSizeAt } from "../components/settings/fontSizeTrack";
import { composerFieldBox, COMPOSER_CONTROL_SIZE, COMPOSER_LINE_HEIGHT } from "../components/chat/composerField";
import { cardHeight, CARD_HEIGHT } from "../pages/contacts/ContactCard";
import { libraryGeometry } from "../pages/contacts/ContactsPage";
import type { ApiRequest } from "./harness";
import { localEndpoint, openConsole } from "./harness";

const FONT_KEY = "mistermorph.fontSize";
const THEME_KEY = "mistermorph.theme";
const DONE_KEY = "mistermorph.setupAppearance";
const SCALES = [0.9, 1, 1.15, 1.3, 1.5];
const NAMES = ["Small", "Standard", "Large", "Extra large", "Largest"];
// Inside the bar: the level's name alone (a screen reader hears "2 of 5 — Standard (default)").
const valueText = (level: number) => NAMES[level - 1];

/** The last value the app saved under `key`, undefined when it saved none. */
function saved(app: App, key: string): string | undefined {
  const calls = app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === key);
  return (calls.at(-1)?.data as any)?.value;
}
/** A text's size (the core keeps it as a 32-bit float: to a hundredth of a point here). */
const size = (app: App, selector: string) => Math.round(app.spanStyle(selector).fontSize * 100) / 100;
/** The fader's level, as its fill and the value inside the bar say it. */
async function at(app: App, level: number) {
  await app.waitFor(`id:font-size-slider >> id:font-size-thumb-${level}`);
  await app.waitFor(`id:font-size-slider >> id:font-size-value >> text:${valueText(level)}`);
  for (const other of [1, 2, 3, 4, 5]) expect(app.shows(`id:font-size-thumb-${other}`)).toBe(other === level);
}
const general = (kv: Record<string, string> = {}, extra = {}) => openConsole({ location: "/e/default/settings/general", kv, ...extra });
/** Requests that change something on the server, without the session's own. */
const writes = (calls: ApiRequest[]) =>
  calls.filter((call) => call.method.toUpperCase() !== "GET" && call.path !== "/auth/login" && call.path !== "/stream/ticket");
/** Tab until the slider has the focus. */
async function focusSlider(app: App) {
  for (let stop = 0; stop < 60; stop++) {
    await app.keyboard.press("tab");
    if (app.shows("id:font-size-slider-focused")) return;
  }
  throw new Error("Tab does not reach the slider");
}

/* ---------- the levels ---------- */

test("five levels in order, the second the default, at their multiples of today's sizes", () => {
  expect(FONT_LEVELS.map((item) => item.level)).toEqual([1, 2, 3, 4, 5]);
  expect(FONT_LEVELS.map((item) => item.scale)).toEqual(SCALES);
  expect(DEFAULT_FONT_LEVEL).toBe(2);
  expect([1, 2, 3, 4, 5].map((level) => scalePoints(16, level))).toEqual([14.4, 16, 18.4, 20.8, 24]);
  expect([1, 2, 3, 4, 5].map((level) => scalePoints(27.2, level))).toEqual([24.48, 27.2, 31.28, 35.36, 40.8]);
});

test("every size and line height of the theme is scaled, each larger at each level, and the second is the theme's own", () => {
  const vars = theme.cssVars.theme as Record<string, string>;
  const names = Object.keys(vars).filter((name) => /^(text|leading|col)-/.test(name));
  expect(names.length).toBeGreaterThan(60);
  for (const name of names) {
    const sizes = [1, 2, 3, 4, 5].map((level) => parseFloat(sizeTokens(level)[name]));
    expect(sizes[1]).toBe(parseFloat(vars[name]));
    if (name.startsWith("col-")) expect(sizes[0]).toBe(sizes[1]);
    else expect(sizes[0]).toBeLessThan(sizes[1]);
    for (let index = 2; index < 5; index++) expect(sizes[index]).toBeGreaterThan(sizes[index - 1]);
    if (!name.startsWith("col-")) for (const [index, scale] of SCALES.entries()) expect(Math.abs(sizes[index] - sizes[1] * scale)).toBeLessThanOrEqual(0.0051);
  }
});

test("a theme keeps its palette and corners at every size", () => {
  for (const item of THEMES) {
    for (const level of [1, 2, 3, 4, 5]) {
      const given = nshTheme(item, level);
      if (item.builtIn && level === 2) {
        expect(given).toBe(null);
        continue;
      }
      expect(given!.cssVars[item.scheme as "light" | "dark"].background).toBe(item.vars.background);
      const shared = given!.cssVars.theme as Record<string, string>;
      expect(shared["text-base"]).toBe(`${scalePoints(16, level)}px`);
      const corners = (item as { shared?: Record<string, string> }).shared?.["radius-control"] ?? theme.cssVars.theme["radius-control"];
      expect(shared["radius-control"]).toBe(corners);
    }
  }
});

test("a stored value is a level, or the default one", () => {
  for (const level of [1, 2, 3, 4, 5]) {
    expect(storedFontLevel(String(level))).toBe(level);
    expect(storedFontLevel(level)).toBe(level);
  }
  for (const bad of [null, undefined, "", "0", "6", "-1", "2.5", "2.0", "1e0", "large", "NaN", "{}", "[3]", "true", "３", {}, [], [3], true, NaN, Infinity, 2.5]) {
    expect(storedFontLevel(bad as never)).toBe(2);
    expect(fontLevelScale(bad as never)).toBe(1);
  }
  expect([-3, 0, 1, 3.4, 5, 9, NaN].map((value) => clampFontLevel(value))).toEqual([1, 1, 1, 3, 5, 5, 2]);
});

test("a press on the track is the level of the column it is in, the ends' past them", () => {
  expect([0, 59, 60, 150, 299, 300].map((x) => fontSizeAt(x, 300))).toEqual([1, 1, 2, 3, 5, 5]);
  expect([-40, 900].map((x) => fontSizeAt(x, 300))).toEqual([1, 5]);
  expect(fontSizeAt(20, 0)).toBe(null);
  expect(fontSizeAt(NaN, 300)).toBe(null);
});

/* ---------- the layout that follows ---------- */

test("the composer's line grows in its box, and the controls keep their size", () => {
  for (const scale of SCALES) {
    const line = COMPOSER_LINE_HEIGHT * scale;
    const box = composerFieldBox(false, line, undefined, line);
    expect(box.lineHeight).toBe(line);
    expect(box.height).toBeGreaterThanOrEqual(COMPOSER_CONTROL_SIZE);
    expect(box.paddingTop).toBeGreaterThanOrEqual(0);
    expect(box.height - box.paddingTop - box.paddingBottom).toBeGreaterThanOrEqual(line - 0.001);
    expect(composerFieldBox(true, 3 * line, undefined, line).height).toBeGreaterThanOrEqual(3 * line - 0.001);
  }
  expect(composerFieldBox(false, 22.12)).toEqual(composerFieldBox(false, 22.12, undefined, COMPOSER_LINE_HEIGHT));
});

test("a contact's card makes room for larger text and never shrinks", () => {
  expect([0.9, 1].map((scale) => cardHeight(false, scale))).toEqual([CARD_HEIGHT, CARD_HEIGHT]);
  expect(cardHeight(false, 1.5)).toBeGreaterThanOrEqual(CARD_HEIGHT + 24);
  for (const width of [320, 360, 390]) {
    expect(libraryGeometry(width, 12, true, 1)).toEqual(libraryGeometry(width, 12, true));
    expect(libraryGeometry(width, 12, true, 0.9).columns).toBe(3);
    const largest = libraryGeometry(width, 12, true, 1.5);
    expect(largest.columns).toBe(2);
    expect(largest.cell * 2 + largest.gap).toBeLessThanOrEqual(width - 24 + 0.001);
  }
});

/* ---------- what is kept ---------- */

test("no preference is the standard size, and opening the console saves none", async () => {
  const { app } = await general({ [THEME_KEY]: "midnight" });
  await at(app, 2);
  expect(size(app, "id:settings-theme >> text:Theme")).toBe(14);
  await app.waitFor("text:Midnight");
  expect(saved(app, FONT_KEY)).toBe(undefined);
  expect(saved(app, THEME_KEY)).toBe(undefined);
});

for (const level of [1, 2, 3, 4, 5]) {
  test(`a stored level ${level} is shown from the start`, async () => {
    const { app } = await general({ [FONT_KEY]: String(level), [THEME_KEY]: "spqr" });
    await at(app, level);
    expect(size(app, "id:settings-theme >> text:Theme")).toBe(scalePoints(14, level));
    await app.waitFor("text:S.P.Q.R.");
    expect(saved(app, FONT_KEY)).toBe(undefined);
  });
}

for (const bad of ["", "0", "6", "2.5", "huge", "null", "{\"level\":4}"]) {
  test(`a stored ${JSON.stringify(bad)} is the standard size`, async () => {
    const { app } = await general({ [FONT_KEY]: bad });
    await at(app, 2);
    expect(size(app, "id:settings-theme >> text:Theme")).toBe(14);
  });
}

test("on the phone app the level is read from the app's own storage", async () => {
  const { app } = await general({ [FONT_KEY]: "4" }, { platform: "android" });
  await at(app, 4);
  expect(size(app, "id:settings-theme >> text:Theme")).toBe(18.2);
  await focusByPress(app, 1);
  await app.waitUntil(() => app.storage()[FONT_KEY] === "1");
});

/** Moves the slider to `level` by a drag from its middle (the third stop) past the ends as needed. */
async function focusByPress(app: App, level: number) {
  await app.drag("id:font-size-slider", { x: level < 3 ? -1000 : 1000 });
  await at(app, level < 3 ? 1 : 5);
}

/* ---------- the slider ---------- */

test("the keyboard: Tab reaches it, arrows move one level, Home and End go to the ends, nothing goes past them", async () => {
  const { app, calls } = await general({ [THEME_KEY]: "bunko" });
  await at(app, 2);
  await focusSlider(app);
  const before = writes(calls).length;
  const keys: [string, number][] = [
    ["right", 3], ["right", 4], ["up", 5], ["right", 5], ["up", 5], ["left", 4], ["down", 3],
    ["home", 1], ["left", 1], ["down", 1], ["end", 5], ["home", 1], ["right", 2], ["end", 5], ["left", 4], ["left", 3], ["left", 2],
  ];
  for (const [key, level] of keys) {
    await app.keyboard.press(key);
    await at(app, level);
    // The text of the setting itself, at once; the focus stays; the choice is kept.
    expect(size(app, "id:settings-font-size >> text:Font size")).toBe(scalePoints(14, level));
    expect(size(app, "id:font-size-sample >> text:This is how messages and pages read.")).toBe(scalePoints(16, level));
    expect(app.shows("id:font-size-slider-focused")).toBe(true);
    expect(saved(app, FONT_KEY)).toBe(String(level));
  }
  // The theme is as it was, and nothing was asked of the server.
  expect(saved(app, THEME_KEY)).toBe(undefined);
  expect(writes(calls).length).toBe(before);
  // It is no trap, and its keys are its own only while it has the focus.
  await app.keyboard.press("tab");
  expect(app.shows("id:font-size-slider-focused")).toBe(false);
  await app.keyboard.press("right");
  await at(app, 2);
});

test("a press takes the stop under it, a drag every stop on the way, and no drag leaves the bounds", async () => {
  const { app } = await general();
  await at(app, 2);
  // The middle of the track is the third stop.
  await app.drag("id:font-size-slider", { x: 0 });
  await at(app, 3);
  await app.drag("id:font-size-slider", { x: 2000 });
  await at(app, 5);
  await app.drag("id:font-size-slider", { x: -2000 });
  await at(app, 1);
  const values = app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === FONT_KEY);
  // Only whole levels were ever saved.
  for (const call of values) expect(["1", "2", "3", "4", "5"]).toContain((call.data as any).value);
  expect(app.shows("id:font-size-slider-focused")).toBe(true);
});

test("the fader is named, reads its level out inside the bar, and has no value line or row of names beside it", async () => {
  const wide = await general();
  await at(wide.app, 2);
  expect(wide.app.shows("label:Font size")).toBe(true);
  // To assistive technology it is one adjustable of that name.
  expect(wide.app.count("role:adjustable[Font size]")).toBe(1);
  for (const { app, level } of [
    { app: wide.app, level: 2 },
    { ...(await general({ [FONT_KEY]: "5" }, { width: 320, height: 700 })), level: 5 },
    { ...(await general({ [FONT_KEY]: "4" }, { platform: "android", width: 320, height: 700 })), level: 4 },
  ]) {
    await at(app, level);
    // One value, in the bar; the fill and the value are the only parts.
    expect(app.count("id:font-size-value")).toBe(1);
    expect(app.count(`id:settings-font-size >> text:${valueText(level)}`)).toBe(1);
    expect(app.count("id:font-size-names-all") + app.count("id:font-size-names-ends")).toBe(0);
    // The other levels are not named anywhere in the control.
    for (const [index, name] of NAMES.entries()) {
      if (index + 1 !== level) expect(app.count(`id:settings-font-size >> text:/^${name}$/`)).toBe(0);
    }
    // The sample is under the row: a sent message in the chat's bubble, and the reply's text.
    expect(app.shows("id:settings-font-size >> id:font-size-sample >> id:font-size-sample-bubble >> text:How does this size read?")).toBe(true);
    expect(app.shows("id:settings-font-size >> id:font-size-sample >> text:This is how messages and pages read.")).toBe(true);
  }
});

for (const [lang, title, standard, largest] of [
  ["zh", "字体大小", "标准", "最大"],
  ["ja", "文字サイズ", "標準", "最大"],
] as const) {
  test(`the setting is translated (${lang})`, async () => {
    const { app } = await general({ "quail-language": lang });
    await app.waitFor(`id:settings-font-size >> text:${title}`);
    await app.waitFor(`id:font-size-value >> text:${standard}`);
    expect(app.shows(`label:${title}`)).toBe(true);
    await app.drag("id:font-size-slider", { x: 2000 });
    await app.waitFor(`id:font-size-value >> text:${largest}`);
  });
}

test("the settings search finds it", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/agent" });
  await app.type("id:settings-search", "font size");
  await app.waitFor("text:Font size");
});

test("choosing a theme keeps the size, and the size keeps the theme", async () => {
  const { app } = await general({ [FONT_KEY]: "4" });
  await at(app, 4);
  for (const id of ["midnight", "bunko", "spqr", "zumen", "aojashin"]) {
    await app.press("id:settings-theme-row");
    await app.press(`id:settings-theme-${id}`);
    await app.waitUntil(() => saved(app, THEME_KEY) === id);
    await app.keyboard.press("escape");
    await app.waitFor("id:settings-themes", { state: "gone" });
    await at(app, 4);
    expect(size(app, "id:settings-theme >> text:Theme")).toBe(18.2);
  }
  expect(saved(app, FONT_KEY)).toBe(undefined);
  await app.drag("id:font-size-slider", { x: -2000 });
  await at(app, 1);
  expect(saved(app, THEME_KEY)).toBe("aojashin");
});

/* ---------- the console's text ---------- */

const NOW = new Date().toISOString();
const REPLY = "Reading text.\n\n# Title\n\n## Second\n\n### Third\n\nSome `code` here.\n\n```js\nconst a = 1;\n```\n";
const CHAT = {
  "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Trip plans", created_at: NOW, updated_at: NOW }] } },
  "GET /proxy:/tasks": {
    body: {
      items: [
        { id: "t1", task_id: "t1", topic_id: "topic-1", status: "done", task: "Question text", created_at: NOW, finished_at: NOW, result: { final: { output: REPLY }, output: REPLY } },
      ],
    },
  },
};

for (const viewport of [
  { name: "desktop", width: 1280, height: 800, title: 14 },
  { name: "phone", width: 390, height: 844, title: 15 },
]) {
  for (const level of [1, 2, 3, 4, 5]) {
    test(`level ${level} on a ${viewport.name}: the list, the messages, the code and the composer`, async () => {
      const { width, height } = viewport;
      const list = await openConsole({ location: "/e/default/chat", width, height, kv: { [FONT_KEY]: String(level) }, api: CHAT });
      await list.app.waitFor("id:chat-topic-topic-1");
      expect(size(list.app, "id:chat-topic-topic-1 >> text:Trip plans")).toBe(scalePoints(viewport.title, level));
      if (viewport.name === "desktop") expect(size(list.app, "id:nav-settings >> text:Settings")).toBe(scalePoints(14, level));
      else expect(size(list.app, "id:mobile-nav-contacts >> text:Contacts")).toBeGreaterThanOrEqual(level === 1 ? 9.9 : 11);

      const topic = await openConsole({ location: "/e/default/chat/topic-1", width, height: 2400, kv: { [FONT_KEY]: String(level) }, api: CHAT });
      await topic.app.waitFor("text:Reading text.");
      expect(size(topic.app, "text:Reading text.")).toBe(scalePoints(16, level));
      expect(size(topic.app, "text:Title")).toBe(scalePoints(20, level));
      expect(size(topic.app, "text:Second")).toBe(scalePoints(18, level));
      expect(size(topic.app, "text:Third")).toBe(scalePoints(16, level));
      expect(size(topic.app, "text:code")).toBe(scalePoints(14, level));
      expect(size(topic.app, "id:chat-code-block >> text:const")).toBe(scalePoints(12.88, level));
      // The message being written is as large as the messages.
      expect(size(topic.app, "text:Tell Morph anything")).toBe(scalePoints(16, level));
    });
  }
}

test("a dialog's text follows too", async () => {
  for (const level of [1, 2, 5]) {
    const { app } = await general({ [FONT_KEY]: String(level) });
    await app.press("id:settings-theme-row");
    await app.waitFor("id:settings-themes >> text:Midnight");
    expect(size(app, "id:settings-themes >> text:/^Midnight$/")).toBe(scalePoints(14, level));
    expect(size(app, "id:settings-themes >> text:Midnight navy and gold")).toBe(scalePoints(12, level));
  }
});

test("a draft is kept through 1, 5 and 2, and a resize keeps the level", async () => {
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", api: CHAT });
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "Half a thought");
  for (const [drag, level] of [[-2000, 1], [2000, 5], [null, 2]] as const) {
    await app.press("id:nav-settings");
    await app.waitFor("id:settings-section-general");
    await app.press("id:settings-section-general");
    await app.waitFor("id:font-size-slider");
    if (drag === null) {
      await focusSlider(app);
      for (const key of ["home", "right"]) await app.keyboard.press(key);
    } else await app.drag("id:font-size-slider", { x: drag });
    await at(app, level);
    await app.press("id:nav-chat");
    await app.waitFor("id:chat-composer-input");
    if (app.shows("id:chat-topic-topic-1") && app.value("id:chat-composer-input") !== "Half a thought") await app.press("id:chat-topic-topic-1");
    await app.waitUntil(() => app.value("id:chat-composer-input") === "Half a thought");
  }
  const { app: turned } = await general({ [FONT_KEY]: "5" }, { width: 390, height: 844 });
  await at(turned, 5);
  for (const [width, height] of [[844, 390], [320, 700], [1280, 800]]) {
    await turned.setViewport(width, height);
    await at(turned, 5);
    expect(size(turned, "id:settings-theme >> text:Theme")).toBe(21);
  }
});

test("a phone makes room for enlarged text, and keeps its layout at the standard size", async () => {
  const days = Array.from({ length: 7 }, (_, index) => ({ date: `2026-11-0${index + 1}`, requests: 1, total_tokens: 10, input_tokens: 5, total_cost: 1, models: [] }));
  const api = {
    "GET /proxy:/overview": { body: { health: "ok", uptime_sec: 3700, llm: { model: "gpt-test" }, channel: {} } },
    "GET /proxy:/stats/llm/usage": { body: { summary: { requests: 42, total_tokens: 12345, total_cost: 1.5 }, api_hosts: [], models: [] } },
    "GET /proxy:/stats/llm/daily": { body: { to: "2026-11-07", days, summary: { requests: 7, total_cost: 7, cost_currency: "USD" }, models: [] } },
  };
  for (const [level, enlarged] of [["1", false], ["2", false], ["5", true]] as const) {
    const opened = (location: string, width = 320) => openConsole({ location, api, width, height: 1600, kv: { [FONT_KEY]: level } });
    // The console's readout under its portrait.
    const overview = await opened("/overview");
    await overview.app.waitFor(`id:overview-console-${enlarged ? "below" : "beside"} >> id:overview-readout`);
    const wide = await opened("/overview", 1280);
    await wide.app.waitFor("id:overview-console-beside >> id:overview-readout");
    // The calendar's month under its head.
    const calendar = await opened("/e/default/todo?view=calendar");
    await calendar.app.waitFor("id:todo-calendar-month");
    expect(calendar.app.shows("id:todo-calendar-month-room")).toBe(enlarged);
    // The dates under the chart that fit, the last always.
    const stats = await opened("/e/default/stats");
    await stats.app.waitUntil(() => stats.app.texts().includes("11-07"));
    for (const date of ["11-02", "11-03", "11-05", "11-06"]) expect(stats.app.texts().includes(date)).toBe(!enlarged);
  }
});

/* ---------- Setup ---------- */

interface SetupServer {
  configured: boolean;
  identity: boolean;
  puts: string[];
}
/** A console nothing is set up on, or all of it, with a server that keeps the user's name. */
function setupServer(ready: boolean) {
  const state: SetupServer = { configured: ready, identity: ready, puts: [] };
  const api = {
    "GET /auth/me": { body: { account: "console", expires_at: new Date(Date.now() + 864e5).toISOString(), user_name: "Lyra", display_name: "Lyra" } },
    "GET /endpoints": () => ({ body: { items: [localEndpoint({ can_submit: state.configured })] } }),
    "GET /settings/agent": { body: { config_source: "config", config_revision: "r", llm: { provider: "openai", endpoint: "https://api.example.com/v1", model: "gpt-test" }, tools: {} } },
    "GET /proxy:/state/files": () => ({ body: { items: (state.identity ? ["identity.yaml", "soul.md", "HEARTBEAT.md", "cron.yaml"] : ["HEARTBEAT.md", "cron.yaml"]).map((name) => ({ name, exists: true, path: `/s/${name}`, group: "persona" })) } }),
    "GET /proxy:/persona/identity": () => ({ body: { exists: state.identity, identity: { name: state.identity ? "Morph" : "", name_alts: [], creature: "", vibe: "", emoji: "", soul: state.identity ? "# Soul" : "", extra: {} } } }),
    "GET /proxy:/persona/profile_image": { status: 404, body: {} },
    "PUT /settings/console": { body: { ok: true, config_values: { "console.user_name": "Lyra" }, apply_mode: "immediate" } },
    "GET /proxy:/topics": { body: { items: [] } },
  };
  return { state, api };
}
const location = (app: App) => String((app.host.calls().filter((call) => call.name === "morph.history").at(-1)?.data as any)?.url || "");

test("Setup's appearance step has the theme and the font size, kept as they are chosen, and asks the server nothing", async () => {
  const { api } = setupServer(false);
  const { app, calls } = await openConsole({ location: "/", api });
  await app.waitFor("id:setup-stage-appearance");
  await app.waitFor("text:/setup // step 2/i");
  await at(app, 2);
  // The theme is one row, folded as in Settings: the themes are in its dialog.
  expect(app.shows("id:settings-theme-row")).toBe(true);
  expect(app.count("id:settings-theme-midnight")).toBe(0);
  expect(size(app, "text:Choose a look")).toBe(30);

  await app.drag("id:font-size-slider", { x: 2000 });
  await at(app, 5);
  expect(saved(app, FONT_KEY)).toBe("5");
  expect(size(app, "text:Choose a look")).toBe(45);
  await app.press("id:settings-theme-row");
  for (const id of ["aojashin", "spqr", "zumen", "midnight", "bunko"]) await app.waitFor(`id:settings-theme-${id}`);
  await app.press("id:settings-theme-midnight");
  expect(saved(app, THEME_KEY)).toBe("midnight");
  await app.press("id:settings-themes >> label:Close");
  await app.waitFor("id:settings-themes", { state: "gone" });
  await at(app, 5);
  await focusSlider(app);
  await app.keyboard.press("left");
  await at(app, 4);
  expect(saved(app, THEME_KEY)).toBe("midnight");
  // Nothing says the step is done until Next, and nothing went to the server.
  expect(saved(app, DONE_KEY)).toBe(undefined);
  expect(writes(calls)).toEqual([]);

  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-llm");
  expect(location(app).startsWith("/e/default/setup/llm")).toBe(true);
  expect(saved(app, DONE_KEY)).toBe("1");
  expect(size(app, "text:Connect AI")).toBe(39);
  expect(writes(calls)).toEqual([]);

  // Back shows what was chosen.
  await app.press("id:setup-previous");
  await app.waitFor("id:setup-stage-appearance");
  await at(app, 4);
});

test("left midway, the choices stay and the step comes again; once continued from, Setup goes on at the model", async () => {
  const { api } = setupServer(false);
  const left = await openConsole({ location: "/", api, kv: { [FONT_KEY]: "4", [THEME_KEY]: "bunko" } });
  await left.app.waitFor("id:setup-stage-appearance");
  await at(left.app, 4);
  expect(left.app.shows("id:settings-theme >> text:Bunkō")).toBe(true);
  const done = await openConsole({ location: "/", api, kv: { [FONT_KEY]: "4", [DONE_KEY]: "1" } });
  await done.app.waitFor("id:setup-stage-llm");
  await done.app.waitFor("text:/setup // step 3/i");
  // A link to a step opens that step, seen or not.
  const deep = await openConsole({ location: "/e/default/setup/llm", api });
  await deep.app.waitFor("id:setup-stage-llm");
  const link = await openConsole({ location: "/setup/appearance", api, kv: { [DONE_KEY]: "1" } });
  await link.app.waitFor("id:setup-stage-appearance");
});

test("a finished agent is not sent to the step, and its readiness does not depend on it", async () => {
  const { api } = setupServer(true);
  const { app, calls } = await openConsole({ location: "/", api });
  await app.waitUntil(() => location(app).startsWith("/e/default/chat"));
  expect(app.shows("id:setup-page")).toBe(false);
  expect(saved(app, FONT_KEY)).toBe(undefined);
  expect(saved(app, DONE_KEY)).toBe(undefined);
  expect(writes(calls)).toEqual([]);
  // The last page lists it and leads to it.
  const done = await openConsole({ location: "/e/default/setup/done", api, kv: { [FONT_KEY]: "3", [THEME_KEY]: "midnight" } });
  await done.app.waitFor("id:setup-done-value-appearance >> text:Midnight · Large");
  await done.app.press("id:setup-done-edit-appearance");
  await done.app.waitFor("id:setup-stage-appearance");
  await at(done.app, 3);
});

test("Settings and Setup show and change the one preference, across re-entry", async () => {
  const { api } = setupServer(true);
  const { app, calls } = await openConsole({ location: "/e/default/settings/general", api });
  await app.drag("id:font-size-slider", { x: 2000 });
  await at(app, 5);
  await app.waitFor("id:settings-setup-open");
  await app.waitUntil(() => app.enabled("id:settings-setup-open"));
  await app.press("id:settings-setup-open");
  await app.waitFor("id:setup-stage-user");
  await app.press("id:setup-submit");
  await app.waitFor("id:setup-stage-appearance");
  await at(app, 5);
  await app.drag("id:font-size-slider", { x: -2000 });
  await at(app, 1);
  await app.press("id:setup-back-to-settings");
  await app.waitFor("id:settings-general");
  await at(app, 1);
  expect(saved(app, FONT_KEY)).toBe("1");
  expect(writes(calls)).toEqual([]);
});

test("another agent has the same size", async () => {
  const remote = localEndpoint({ endpoint_ref: "ep_remote_1", name: "Remote", agent_name: "Remote", url: "https://remote.example", instance_id: "remote" });
  const { app } = await openConsole({ location: "/e/default/settings/general", endpoints: [localEndpoint(), remote], kv: { [FONT_KEY]: "3" } });
  await at(app, 3);
  const other = await openConsole({ location: "/e/ep_remote_1/settings/general", endpoints: [localEndpoint(), remote], kv: { [FONT_KEY]: "3" } });
  await at(other.app, 3);
});
