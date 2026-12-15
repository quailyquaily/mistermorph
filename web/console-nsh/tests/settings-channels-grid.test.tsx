// Settings › Channels' tiles on the real page (pages/settings/sections/ChannelsSection.tsx). On a
// phone they lie in a grid of equal square columns: three, and two only where three would be too
// narrow for the names (a window under `NARROW_PHONE` × the text scale, lib/layout.ts), in both
// groups alike and in a light and a dark theme. The squares, their logos, names and corner dots
// stay inside the page and inside each other. Desktops keep the row of 144pt squares.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { CHANNEL_LOGOS, MANAGED_RUNTIME_ITEMS } from "../pages/settings/constants";
import { CHANNEL_ITEMS } from "../pages/settings/constants";
import { MOBILE_BREAKPOINT, NARROW_PHONE } from "../lib/layout";
import { FONT_LEVELS } from "../lib/core/typography.js";
import { openConsole } from "./harness";

type Frame = { x: number; y: number; width: number; height: number };

/** The gap between tiles (`gap-3`) and the phone page's side padding (`px-3`). */
const GAP = 12;
const SIDE = 12;
const CONFIGURED = ["telegram", "slack"];
const UNCONFIGURED = CHANNEL_ITEMS.map((item) => item.id).filter((id) => !CONFIGURED.includes(id));
const THEME = { light: "aojashin", dark: "bunko" };

test("channel tiles and runtime rows have logos, with a distinct WeCom mark", () => {
  for (const { id } of [...CHANNEL_ITEMS, ...MANAGED_RUNTIME_ITEMS]) {
    expect(Boolean(CHANNEL_LOGOS[id])).toBe(true);
  }
  expect(CHANNEL_LOGOS.wecom === CHANNEL_LOGOS.wechat).toBe(false);
});

function consoleSettings() {
  return {
    config_revision: "rev-1",
    managed_runtimes: ["telegram"],
    telegram: { bot_token: "", allowed_chat_ids: ["42"], group_trigger_mode: "smart" },
    slack: {},
    discord: {},
    secret_fields: {
      telegram: { bot_token: { configured: true, editable: true } },
      slack: { bot_token: { configured: true, editable: true }, app_token: { configured: true, editable: true } },
    },
    env_managed: {},
    config_values: {},
    field_states: {},
    endpoints: [],
    auth_profiles: [],
  };
}

async function openChannels(width: number, options: { scheme?: "light" | "dark"; level?: number } = {}) {
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    platform: width <= MOBILE_BREAKPOINT ? "android" : undefined,
    width,
    height: 844,
    kv: { "mistermorph.theme": THEME[options.scheme ?? "light"], "mistermorph.fontSize": String(options.level ?? 2) },
    api: { "GET /settings/console": { body: consoleSettings() } },
  });
  await app.waitFor("id:settings-channel-telegram");
  await app.waitFor("text:/^configured$/i");
  return app;
}

const say = (what: string, value: unknown) => `${what}: ${JSON.stringify(value)}`;
function check(ok: boolean, what: string, value: unknown) {
  const at = say(what, value);
  expect({ at, ok }).toEqual({ at, ok: true });
}
const frame = (app: App, id: string) => app.layout(`id:${id}`) as Frame | null;
function inside(inner: Frame, outer: Frame, what: string) {
  const ok =
    inner.x >= outer.x - 0.5 &&
    inner.y >= outer.y - 0.5 &&
    inner.x + inner.width <= outer.x + outer.width + 0.5 &&
    inner.y + inner.height <= outer.y + outer.height + 0.5;
  check(ok, `${what} inside`, { inner, outer });
}

const tileWidth = (group: Frame, columns: number) => (group.width - GAP * (columns - 1)) / columns;

/** Waits until the first tile of each group is a column of `columns` wide. */
async function settled(app: App, columns: number) {
  await app.waitUntil(() =>
    [
      ["configured", CONFIGURED[0]],
      ["unconfigured", UNCONFIGURED[0]],
    ].every(([group, id]) => {
      const grid = frame(app, `settings-channels-${group}`);
      const tile = frame(app, `settings-channel-${id}`);
      return grid && tile && Math.abs(tile.width - tileWidth(grid, columns)) <= 1;
    }),
  );
  await app.wait(100);
}

/** How many tiles of `ids` lie in the first row. */
function firstRow(app: App, ids: string[]) {
  const top = frame(app, `settings-channel-${ids[0]}`)!.y;
  return ids.filter((id) => Math.abs(frame(app, `settings-channel-${id}`)!.y - top) <= 0.5).length;
}

/** The group's tiles in rows of `columns` equal squares inside the page, each with its logo and name inside it. */
function expectGrid(app: App, group: string, ids: string[], columns: number, windowWidth: number) {
  const grid = frame(app, `settings-channels-${group}`)!;
  check(grid.x >= SIDE - 0.5 && grid.x + grid.width <= windowWidth - SIDE + 0.5, `the ${group} grid in the page`, { grid, windowWidth });
  const width = tileWidth(grid, columns);
  check(firstRow(app, ids) === Math.min(columns, ids.length), `${group} tiles in the first row`, { got: firstRow(app, ids), columns });
  // Headless frames are whole points: a third of a width may be one point off.
  ids.forEach((id, index) => {
    const tile = frame(app, `settings-channel-${id}`)!;
    const column = index % columns;
    check(Math.abs(tile.width - width) <= 1 && Math.abs(tile.height - tile.width) <= 1, `tile ${id} a square one column wide`, { tile, width });
    check(Math.abs(tile.x - (grid.x + column * (width + GAP))) <= 1, `tile ${id} in column ${column}`, { tile, grid });
    inside(tile, grid, `tile ${id}`);
    if (column > 0) {
      const before = frame(app, `settings-channel-${ids[index - 1]}`)!;
      check(Math.abs(tile.y - before.y) <= 0.5, `tile ${id} beside the one before`, { tile, before });
    } else if (index > 0) {
      const above = frame(app, `settings-channel-${ids[index - columns]}`)!;
      check(tile.y >= above.y + above.height + GAP - 1, `tile ${id} under the row before`, { tile, above });
    }
    // The logo and the name: inside the tile, clear of its border; the logo above the name.
    const within = { x: tile.x + 1, y: tile.y + 1, width: tile.width - 2, height: tile.height - 2 };
    const logo = frame(app, `settings-channel-${id}-logo`)!;
    const name = frame(app, `settings-channel-${id}-name`)!;
    inside(logo, within, `the logo of ${id}`);
    inside(name, within, `the name of ${id}`);
    check(Math.abs(logo.width - logo.height) <= 1 && logo.width >= 24 && logo.width <= 44, `the logo of ${id} square, 24 to 44pt`, logo);
    check(logo.y + logo.height <= name.y + 0.5, `the logo of ${id} above its name`, { logo, name });
  });
}

/** The phone page: both groups in `columns`, every tile there once, the running dot in its tile's corner. */
function expectPhone(app: App, columns: number, width: number) {
  expectGrid(app, "configured", CONFIGURED, columns, width);
  expectGrid(app, "unconfigured", UNCONFIGURED, columns, width);
  for (const item of CHANNEL_ITEMS) expect(app.count(`id:settings-channel-${item.id}`)).toBe(1);
  const tile = frame(app, "settings-channel-telegram")!;
  const dot = frame(app, "settings-channel-telegram-running")!;
  inside(dot, tile, "the running dot");
  check(dot.x > tile.x + tile.width / 2 && dot.y < tile.y + tile.height / 4, "the running dot top right", { dot, tile });
}

/** The columns a phone of `width` has at a text scale. */
const columnsAt = (width: number, scale = 1) => (width < NARROW_PHONE * scale ? 2 : 3);
const scaleOf = (level: number) => FONT_LEVELS[level - 1].scale;

for (const scheme of ["light", "dark"] as const) {
  for (const width of [320, 360, 390, 430]) {
    test(`a ${width}pt phone, ${scheme}: three tiles a row in both groups, inside the page`, async () => {
      const app = await openChannels(width, { scheme });
      await settled(app, 3);
      expectPhone(app, 3, width);
      expect(app.count("role:button[Telegram]")).toBe(1);
    });
  }
  test(`a genuinely narrow phone (${NARROW_PHONE - 20}pt), ${scheme}: two tiles a row`, async () => {
    const app = await openChannels(NARROW_PHONE - 20, { scheme });
    await settled(app, 2);
    expectPhone(app, 2, NARROW_PHONE - 20);
  });
}

for (const level of [3, 5]) {
  for (const width of [320, 360, 390, 430]) {
    const columns = columnsAt(width, scaleOf(level));
    test(`enlarged text (level ${level}) on a ${width}pt phone: ${columns} tiles a row, the names inside their tiles`, async () => {
      const app = await openChannels(width, { level });
      await settled(app, columns);
      expectPhone(app, columns, width);
    });
  }
}

test("the threshold: two columns just under NARROW_PHONE, three at it, following the window", async () => {
  const app = await openChannels(NARROW_PHONE - 1);
  await settled(app, 2);
  expectPhone(app, 2, NARROW_PHONE - 1);
  await app.setViewport(NARROW_PHONE, 844);
  await settled(app, 3);
  expectPhone(app, 3, NARROW_PHONE);
});

test("a phone: a tile opens its channel, and its unsaved dot sits in the tile's other corner", async () => {
  const app = await openChannels(360);
  await settled(app, 3);
  await app.press("id:settings-channel-telegram");
  await app.waitFor("id:settings-channel-pane");
  await app.type("id:settings-telegram-allowed_chat_ids_text", "\n7");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-telegram-dirty");
  await settled(app, 3);
  const tile = frame(app, "settings-channel-telegram")!;
  const dot = frame(app, "settings-channel-telegram-dirty")!;
  inside(dot, tile, "the unsaved dot");
  check(dot.x + dot.width < tile.x + tile.width / 2 && dot.y < tile.y + tile.height / 4, "the unsaved dot top left", { dot, tile });
  expectGrid(app, "unconfigured", UNCONFIGURED, 3, 360);
});

for (const width of [MOBILE_BREAKPOINT + 1, 1280]) {
  test(`a ${width}pt desktop: the row of 144pt squares, as before`, async () => {
    const app = await openChannels(width);
    for (const id of [...CONFIGURED, ...UNCONFIGURED]) {
      const tile = frame(app, `settings-channel-${id}`)!;
      check(tile.width === 144 && tile.height === 144, `tile ${id} 144pt square`, tile);
      const logo = frame(app, `settings-channel-${id}-logo`)!;
      check(logo.width === 44 && logo.height === 44, `the logo of ${id} 44pt`, logo);
    }
    for (const ids of [CONFIGURED, UNCONFIGURED]) {
      ids.slice(1).forEach((id, index) => {
        const tile = frame(app, `settings-channel-${id}`)!;
        const before = frame(app, `settings-channel-${ids[index]}`)!;
        // Beside the one before, 12pt on, or at the start of the next row.
        const beside = tile.y === before.y && tile.x === before.x + 144 + GAP;
        const wrapped = tile.y === before.y + 144 + GAP && tile.x === frame(app, `settings-channel-${ids[0]}`)!.x;
        check(beside || wrapped, `tile ${id} follows the one before`, { tile, before });
      });
    }
    check(firstRow(app, UNCONFIGURED) >= 3, "three or more in a row", firstRow(app, UNCONFIGURED));
    const tile = frame(app, "settings-channel-telegram")!;
    const dot = frame(app, "settings-channel-telegram-running")!;
    check(dot.x + dot.width === tile.x + 144 - 12 - 1 || dot.x + dot.width === tile.x + 144 - 12, "the running dot 12pt in", { dot, tile });
  });
}
