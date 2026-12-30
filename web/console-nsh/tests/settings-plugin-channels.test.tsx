import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

const DISCORD_SVG_DATA_URL =
  "data:image/svg+xml;base64," +
  Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><circle cx="16" cy="16" r="14" fill="#5865F2"/></svg>', "utf8").toString(
    "base64",
  );

test("installed JS channel plugins appear on Settings › Channels, open their config drawer, and save Run in Console", async () => {
  let savedManagedRuntimes: string[] = [];

  const pluginsList = {
    ok: true,
    active: true,
    items: [
      {
        name: "channel-discord",
        source: "builtin",
        builtin: true,
        enabled: true,
        version: "0.1.0",
        description: "Discord Gateway v10 JS channel plugin.",
        skills: [],
        hooks: [],
        channel: {
          id: "discord",
          title: "Discord",
          entry: "channel.js",
          icon: "icon.svg",
          icon_data_url: DISCORD_SVG_DATA_URL,
          contact_protocols: ["discord", "discord_user"],
          capabilities: ["dm", "group", "stream"],
        },
        config_fields: [
          { key: "bot_token", label: "Bot Token", type: "secret", required: true, placeholder: "Bot token from the Discord Developer Portal" },
          { key: "allowed_guild_ids", label: "Allowed Server IDs", type: "string", placeholder: "Comma-separated server IDs" },
        ],
        config: { allowed_guild_ids: "100" },
        config_secrets: { bot_token: { configured: true, source: "file" } },
        config_missing: [],
      },
      {
        name: "channel-custom",
        source: "/plugins/channel-custom",
        linked: true,
        enabled: true,
        version: "0.1.0",
        description: "Unconfigured custom JS channel without icon.",
        skills: [],
        hooks: [],
        channel: {
          id: "custom_js",
          title: "Custom JS",
          entry: "channel.js",
          contact_protocols: ["custom_js"],
          capabilities: ["dm"],
        },
        config_fields: [{ key: "api_key", label: "API Key", type: "secret", required: true }],
        config: {},
        config_secrets: { api_key: { configured: false } },
        config_missing: ["api_key"],
      },
    ],
  };

  const consolePayload = () => ({
    config_revision: "rev-1",
    managed_runtimes: savedManagedRuntimes.length ? savedManagedRuntimes : ["telegram"],
    telegram: { bot_token: "", allowed_chat_ids: ["42"], group_trigger_mode: "smart" },
    secret_fields: {
      telegram: { bot_token: { configured: true, editable: true } },
    },
    env_managed: {},
    config_values: {},
    field_states: {},
    endpoints: [],
    auth_profiles: [],
  });

  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      "GET /settings/console": () => ({ body: consolePayload() }),
      "GET /settings/plugins": () => ({ body: pluginsList }),
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        savedManagedRuntimes = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        return { body: { ...consolePayload(), apply_mode: "runtime_restart" } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:discord");
  await app.waitFor("id:settings-channel-plugin:custom_js");
  // The Channels page has no "Add Plugin" button; that lives on the Plugins page.
  expect(app.shows("id:settings-channels-add-plugin")).toBe(false);
  expect(app.shows("text:Add Plugin")).toBe(false);
  expect(app.shows("id:settings-channel-plugin:discord-running")).toBe(false);

  // Open the configured Discord JS plugin tile and enable "Run in Console".
  // The channel drawer hides the plugin manifest description and forwards field placeholders.
  await app.press("id:settings-channel-plugin:discord");
  await app.waitFor("id:settings-channel-plugin-discord");
  expect(app.shows("id:settings-channel-plugin-enable")).toBe(false);
  expect(app.shows("text:Discord Gateway v10 JS channel plugin.")).toBe(false);
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");

  // Closing the pane shows the unsaved dot on the plugin tile, and saving persists "plugin:discord".
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-plugin:discord-dirty");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => savedManagedRuntimes.includes("plugin:discord"));
  expect(savedManagedRuntimes).toEqual(["telegram", "plugin:discord"]);
  await app.waitFor("id:settings-channel-plugin:discord-running");
});

function channelPlugin(id: string, title: string, enabled: boolean | undefined) {
  return {
    name: `channel-${id}`,
    source: `/plugins/channel-${id}`,
    linked: true,
    ...(enabled === undefined ? {} : { enabled }),
    version: "0.1.0",
    description: `${title} JS channel plugin.`,
    skills: [],
    hooks: [],
    channel: { id, title, entry: "channel.js", contact_protocols: [id], capabilities: ["dm"] },
    config_fields: [{ key: "api_key", label: `${title} API Key`, type: "secret", required: true }],
    config: {},
    config_secrets: { api_key: { configured: true, source: "file" } },
    config_missing: [],
  };
}

function channelsConsolePayload(managed: string[] = []) {
  return {
    config_revision: "rev-1",
    managed_runtimes: managed,
    telegram: { bot_token: "", allowed_chat_ids: [], group_trigger_mode: "smart" },
    secret_fields: {},
    env_managed: {},
    config_values: {},
    field_states: {},
    endpoints: [],
    auth_profiles: [],
  };
}

test("a JS channel plugin that is turned off has no entry on Settings › Channels", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      "GET /settings/console": () => ({ body: channelsConsolePayload(["plugin:off_js"]) }),
      "GET /settings/plugins": () => ({
        body: {
          ok: true,
          active: true,
          items: [channelPlugin("on_js", "On JS", true), channelPlugin("off_js", "Off JS", false), channelPlugin("plain_js", "Plain JS", undefined)],
        },
      }),
    },
  });

  // A plugin that is on, or says nothing about it, keeps its tile.
  await app.waitFor("id:settings-channel-plugin:on_js");
  await app.waitFor("id:settings-channel-plugin:plain_js");
  // The one that is off is in neither group, even though it is listed as running in the Console.
  expect(app.shows("id:settings-channel-plugin:off_js")).toBe(false);
  expect(app.shows("id:settings-channel-plugin:off_js-running")).toBe(false);
  expect(app.shows("text:Off JS")).toBe(false);
  expect(app.shows("id:settings-channels-add-plugin")).toBe(false);

  // The plugin that is on opens as before, without a switch for the plugin itself.
  await app.press("id:settings-channel-plugin:on_js");
  await app.waitFor("id:settings-channel-plugin-on_js");
  await app.waitFor("text:On JS API Key");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  expect(app.shows("id:settings-channel-plugin-enable")).toBe(false);
});

test("Slack is a plugin channel: one tile, the plugin's fields, and a legacy runtime entry saved as plugin:slack", async () => {
  let saved: string[] | null = null;
  const slack = {
    name: "channel-slack",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.1.0",
    description: "Slack Socket Mode JS channel plugin.",
    skills: [],
    hooks: [],
    channel: {
      id: "slack",
      title: "Slack",
      entry: "channel.js",
      contact_protocols: ["slack"],
      capabilities: ["dm", "group", "files"],
    },
    config_fields: [
      { key: "bot_token", label: "Bot Token", type: "secret", required: true },
      { key: "app_token", label: "App Token", type: "secret", required: true },
      { key: "group_trigger_mode", label: "Group Trigger Mode", type: "select", options: ["strict", "smart", "talkative"], default: "strict" },
      { key: "allowed_team_ids", label: "Allowed Team IDs", type: "string" },
      { key: "allowed_channel_ids", label: "Allowed Channel IDs", type: "string" },
      { key: "owner_user_ids", label: "Owner User IDs", type: "string" },
      { key: "base_url", label: "API Base URL", type: "string" },
    ],
    config: { allowed_team_ids: "T1" },
    // The tokens set before the plugin existed (slack.bot_token, slack.app_token) still count.
    config_secrets: { bot_token: { configured: true, source: "legacy" }, app_token: { configured: true, source: "legacy" } },
    config_missing: [],
  };
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      // "slack" is how the runtime was listed before it became a plugin.
      "GET /settings/console": () => ({ body: channelsConsolePayload(saved || ["slack"]) }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [slack] } }),
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        saved = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        expect("slack" in body).toBe(false);
        return { body: { ...channelsConsolePayload(saved || []), apply_mode: "runtime_restart" } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:slack");
  await app.waitFor("id:settings-channel-plugin:slack-running");
  // No tile of the Console's own beside the plugin's.
  expect(app.shows("id:settings-channel-slack")).toBe(false);

  await app.press("id:settings-channel-plugin:slack");
  await app.waitFor("id:settings-channel-plugin-slack");
  for (const label of ["Bot Token", "App Token", "Group Trigger Mode", "Allowed Team IDs", "Allowed Channel IDs", "Owner User IDs", "API Base URL"]) {
    await app.waitFor(`text:${label}`);
  }
  // The Console's own Slack fields are gone.
  expect(app.shows("id:settings-slack-allowed_team_ids_text")).toBe(false);
  expect(app.shows("id:settings-slack-group-trigger")).toBe(false);

  // Turning it off and on again saves the plugin's own runtime name.
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved).toEqual([]);
  await app.waitFor("id:settings-channel-plugin:slack-running", { state: "gone" });

  await app.press("id:settings-channel-plugin:slack");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => (saved || []).includes("plugin:slack"));
  expect(saved).toEqual(["plugin:slack"]);
});

test("a channel pane open on a plugin shuts when that plugin is turned off", async () => {
  let enabled = true;
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      "GET /settings/console": () => ({ body: channelsConsolePayload() }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [channelPlugin("on_js", "On JS", enabled)] } }),
      // The plugin was turned off elsewhere; a settings save brings back the new list.
      "POST /settings/plugins/config": () => {
        enabled = false;
        return { body: { ok: true, active: true, items: [channelPlugin("on_js", "On JS", enabled)] } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:on_js");
  await app.press("id:settings-channel-plugin:on_js");
  await app.waitFor("id:settings-channel-plugin-on_js");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  expect(app.shows("id:settings-channel-menu")).toBe(true);

  await app.press("id:plugin-config-api_key-clear");
  await app.waitUntil(() => !app.shows("id:settings-channel-plugin:on_js"));
  // Nothing of it is left: no pane body, no "Run in Console" row, no "···" menu, no pane.
  await app.waitUntil(() => !app.shows("id:settings-channel-close"));
  expect(app.shows("id:settings-channel-plugin-on_js")).toBe(false);
  expect(app.shows("id:settings-channel-run-in-console-switch")).toBe(false);
  expect(app.shows("id:settings-channel-menu")).toBe(false);
  expect(app.shows("text:On JS")).toBe(false);
});

test("Settings › Channels without any channel plugin has no Add Plugin button", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      "GET /settings/console": () => ({ body: channelsConsolePayload() }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [] } }),
    },
  });

  await app.waitFor("id:settings-channel-telegram");
  expect(app.shows("id:settings-channels-add-plugin")).toBe(false);
  expect(app.shows("text:Add Plugin")).toBe(false);
});
