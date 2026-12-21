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
        source: "/plugins/channel-discord",
        linked: true,
        enabled: true,
        version: "0.1.0",
        description: "Discord Gateway v10 JS channel plugin.",
        skills: [],
        hooks: [],
        channel: {
          id: "discord_js",
          title: "Discord (JS Plugin)",
          entry: "channel.js",
          icon: "icon.svg",
          icon_data_url: DISCORD_SVG_DATA_URL,
          contact_protocols: ["discord_js", "discord_js_user"],
          capabilities: ["dm", "group", "stream"],
        },
        config_fields: [
          { key: "bot_token", label: "Bot Token", type: "secret", required: true },
          { key: "allowed_guild_ids", label: "Allowed Guild IDs", type: "string" },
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

  await app.waitFor("id:settings-channel-plugin:discord_js");
  await app.waitFor("id:settings-channel-plugin:custom_js");
  await app.waitFor("id:settings-channels-add-plugin");
  expect(app.shows("id:settings-channel-plugin:discord_js-running")).toBe(false);

  // Open the configured Discord JS plugin tile and enable "Run in Console".
  await app.press("id:settings-channel-plugin:discord_js");
  await app.waitFor("id:settings-channel-plugin-discord_js");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");

  // Closing the pane shows the unsaved dot on the plugin tile, and saving persists "plugin:discord_js".
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-plugin:discord_js-dirty");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => savedManagedRuntimes.includes("plugin:discord_js"));
  expect(savedManagedRuntimes).toEqual(["telegram", "plugin:discord_js"]);
  await app.waitFor("id:settings-channel-plugin:discord_js-running");
});
