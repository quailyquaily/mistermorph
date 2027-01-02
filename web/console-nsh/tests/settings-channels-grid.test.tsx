// Settings › Channels' tiles on the real page (pages/settings/sections/ChannelsSection.tsx). On a
// phone they lie in a grid of equal square columns: three, and two only where three would be too
// narrow for the names (a window under `NARROW_PHONE` × the text scale, lib/layout.ts), in both
// groups alike and in a light and a dark theme. The squares, their logos, names and corner dots
// stay inside the page and inside each other. Desktops keep the row of 144pt squares.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { CHANNEL_LOGOS, MANAGED_RUNTIME_ITEMS } from "../pages/settings/constants";
import { CHANNEL_ITEMS } from "../pages/settings/constants";
import { MOBILE_BREAKPOINT } from "../lib/layout";
import { openConsole } from "./harness";

type Frame = { x: number; y: number; width: number; height: number };

/** The gap between tiles (`gap-3`) and the phone page's side padding (`px-3`). */
const GAP = 12;
const SIDE = 12;
// A channel plugin that is set up, and an unconfigured channel plugin (WeCom).
const CONFIGURED = ["plugin:discord"];
const UNCONFIGURED = ["plugin:wecom"];
const THEME = { light: "aojashin", dark: "bunko" };

test("channel tiles and runtime rows have logos, with a distinct WeCom mark", () => {
  for (const { id } of [...CHANNEL_ITEMS, ...MANAGED_RUNTIME_ITEMS]) {
    expect(Boolean(CHANNEL_LOGOS[id])).toBe(true);
  }
  expect(CHANNEL_LOGOS.wecom === CHANNEL_LOGOS.wechat).toBe(false);
});

const DISCORD = {
  name: "channel-discord",
  source: "builtin",
  builtin: true,
  enabled: true,
  version: "0.1.0",
  description: "",
  skills: [],
  hooks: [],
  channel: { id: "discord", title: "Discord", entry: "channel.js", contact_protocols: ["discord", "discord_user"], capabilities: ["dm", "group"] },
  config_fields: [{ key: "bot_token", label: "Bot Token", type: "secret", required: true }],
  config: {},
  config_secrets: { bot_token: { configured: true, source: "file" } },
  config_missing: [],
};

const WECOM = {
  name: "channel-wecom",
  source: "builtin",
  builtin: true,
  enabled: true,
  version: "0.2.0",
  description: "",
  skills: [],
  hooks: [],
  channel: { id: "wecom", title: "WeCom", entry: "channel.js", contact_protocols: ["wecom", "wecom_user"], capabilities: ["dm", "group"] },
  config_fields: [
    { key: "bot_id", label: "Bot ID", type: "string", required: true },
    { key: "bot_secret", label: "Bot Secret", type: "secret", required: true },
  ],
  config: {},
  config_secrets: { bot_secret: { configured: false } },
  config_missing: ["bot_id", "bot_secret"],
};

function consoleSettings() {
  return {
    config_revision: "rev-1",
    managed_runtimes: [],
    secret_fields: {},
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
    api: {
      "GET /settings/console": { body: consoleSettings() },
      "GET /settings/plugins": { body: { ok: true, active: true, items: [DISCORD, WECOM] } },
    },
  });
  await app.waitFor("id:settings-channel-plugin:discord");
  await app.waitFor("id:settings-channel-plugin:wecom");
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

test("a phone: a tile opens its channel, and its unsaved dot sits in the tile's other corner", async () => {
  const app = await openChannels(360);
  await settled(app, 3);
  await app.press("id:settings-channel-plugin:discord");
  await app.waitFor("id:settings-channel-pane");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-plugin:discord-dirty");
  await settled(app, 3);
  const tile = frame(app, "settings-channel-plugin:discord")!;
  const dot = frame(app, "settings-channel-plugin:discord-dirty")!;
  inside(dot, tile, "the unsaved dot");
  check(dot.x + dot.width < tile.x + tile.width / 2 && dot.y < tile.y + tile.height / 4, "the unsaved dot top left", { dot, tile });
  expectGrid(app, "unconfigured", UNCONFIGURED, 3, 360);
});
