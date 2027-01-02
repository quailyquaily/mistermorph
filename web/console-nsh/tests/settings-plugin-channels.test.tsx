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
    managed_runtimes: savedManagedRuntimes.length ? savedManagedRuntimes : ["wecom"],
    secret_fields: {},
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
  await app.waitFor("id:setting-discord.record_untriggered-switch");
  expect(app.shows("id:setting-discord.addressing_confidence_threshold")).toBe(false);
  expect(app.shows("id:setting-discord.addressing_interject_threshold")).toBe(false);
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
  expect(savedManagedRuntimes).toEqual(["plugin:discord", "plugin:wecom"]);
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

test("WhatsApp is a plugin channel: one tile, the plugin's fields, and a legacy runtime entry saved as plugin:whatsapp", async () => {
  let saved: string[] | null = null;
  const whatsapp = {
    name: "channel-whatsapp",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.1.0",
    description: "WhatsApp Agent Platform JS channel plugin.",
    skills: [],
    hooks: [],
    channel: {
      id: "whatsapp",
      title: "WhatsApp",
      entry: "channel.js",
      contact_protocols: ["whatsapp", "whatsapp_user"],
      capabilities: ["dm", "files", "photos", "voice"],
    },
    config_fields: [
      { key: "api_token", label: "API Key", type: "secret", required: true },
      { key: "owner_user_ids", label: "Owner User IDs", type: "string" },
      { key: "base_url", label: "API Base URL", type: "string", default: "https://api.whatsapp.com/agent/v1" },
    ],
    config: {},
    // The key set before the plugin existed (whatsapp.api_token) still counts.
    config_secrets: { api_token: { configured: true, source: "legacy" } },
    config_missing: [],
  };
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      // "whatsapp" is how the runtime was listed before it became a plugin.
      "GET /settings/console": () => ({ body: channelsConsolePayload(saved || ["whatsapp"]) }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [whatsapp] } }),
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        saved = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        expect("whatsapp" in body).toBe(false);
        return { body: { ...channelsConsolePayload(saved || []), apply_mode: "runtime_restart" } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:whatsapp");
  await app.waitFor("id:settings-channel-plugin:whatsapp-running");
  // No tile of the Console's own beside the plugin's.
  expect(app.shows("id:settings-channel-whatsapp")).toBe(false);

  await app.press("id:settings-channel-plugin:whatsapp");
  await app.waitFor("id:settings-channel-plugin-whatsapp");
  await app.waitFor("text:Owner User IDs");
  await app.waitFor("text:API Base URL");

  // Turning it off and on again saves the plugin's own runtime name.
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved).toEqual([]);
  await app.waitFor("id:settings-channel-plugin:whatsapp-running", { state: "gone" });

  await app.press("id:settings-channel-plugin:whatsapp");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => (saved || []).includes("plugin:whatsapp"));
  expect(saved).toEqual(["plugin:whatsapp"]);
});

test("WeChat is a plugin channel: one tile, the QR sign-in above the plugin's fields, and a legacy runtime entry saved as plugin:wechat", async () => {
  let saved: string[] | null = null;
  let bound = false;
  const wechat = () => ({
    name: "channel-wechat",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.1.0",
    description: "WeChat iLink JS channel plugin.",
    skills: [],
    hooks: [],
    channel: {
      id: "wechat",
      title: "WeChat",
      entry: "channel.js",
      contact_protocols: ["wechat", "wechat_user"],
      capabilities: ["dm", "typing", "files", "photos"],
      login: { mode: "qr", account_key: "bot_id", secret_key: "bot_token" },
    },
    config_fields: [
      { key: "bot_token", label: "Bot Token", type: "secret", required: true },
      { key: "bot_id", label: "Bot ID", type: "string" },
      { key: "base_url", label: "API Base URL", type: "string" },
      { key: "cdn_base_url", label: "CDN Base URL", type: "string" },
      { key: "owner_user_ids", label: "Owner User IDs", type: "string" },
    ],
    config: bound ? { bot_id: "bot-9@im.bot", base_url: "https://ilinkai.weixin.qq.com" } : {},
    config_secrets: { bot_token: { configured: bound, source: bound ? "os" : "" } },
    config_missing: bound ? [] : ["bot_token"],
  });
  const { app, calls } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      // "wechat" is how the runtime was listed before it became a plugin.
      "GET /settings/console": () => ({ body: channelsConsolePayload(saved || ["wechat"]) }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [wechat()] } }),
      "POST /settings/plugins/login/start": { body: { ok: true, session_id: "w-1", mode: "qr", qr_text: "https://weixin.example/qr/abc", expires_in_sec: 120 } },
      "POST /settings/plugins/login/poll": () => {
        bound = true;
        return { body: { ok: true, status: "confirmed", done: true, connected: true, account: "bot-9@im.bot" } };
      },
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        saved = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        expect("wechat" in body).toBe(false);
        return { body: { ...channelsConsolePayload(saved || []), apply_mode: "runtime_restart" } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:wechat");
  // No tile of the Console's own beside the plugin's.
  expect(app.shows("id:settings-channel-wechat")).toBe(false);

  await app.press("id:settings-channel-plugin:wechat");
  await app.waitFor("id:settings-channel-plugin-wechat");
  await app.waitFor("id:plugin-login-start");
  await app.waitFor("text:Owner User IDs");
  expect(app.shows("id:plugin-login-bound")).toBe(false);

  // The sign-in is the plugin's own: the agent's generic login routes, and none of WeChat's.
  await app.press("id:plugin-login-start");
  await app.waitFor("id:plugin-login-bound");
  await app.waitFor("text:bot-9@im.bot");
  expect(calls.some((call) => call.path === "/settings/plugins/login/start" && call.json?.name === "channel-wechat")).toBe(true);
  expect(calls.some((call) => call.path.startsWith("/settings/wechat/"))).toBe(false);
  // Signed in, it is set up, and the legacy "wechat" entry counts as the plugin running.
  await app.waitFor("id:settings-channel-plugin:wechat-running");

  // Turning it off and on again saves the plugin's own runtime name.
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved).toEqual([]);
  await app.waitFor("id:settings-channel-plugin:wechat-running", { state: "gone" });

  await app.press("id:settings-channel-plugin:wechat");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => (saved || []).includes("plugin:wechat"));
  expect(saved).toEqual(["plugin:wechat"]);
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

  await app.waitFor("id:settings-channels");
  expect(app.shows("id:settings-channel-wecom")).toBe(false);
  expect(app.shows("id:settings-channels-add-plugin")).toBe(false);
  expect(app.shows("text:Add Plugin")).toBe(false);
});

test("Telegram is a built-in channel plugin: one tile, the plugin's own fields, and the old `telegram` runtime name still counts", async () => {
  let saved: any = null;
  const telegram = {
    name: "channel-telegram",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.1.0",
    description: "Telegram Bot API channel plugin.",
    skills: [],
    hooks: [],
    channel: { id: "telegram", title: "Telegram", entry: "channel.js", contact_protocols: ["tg"], capabilities: ["dm", "group", "stream"] },
    config_fields: [
      { key: "bot_token", label: "Bot Token", type: "secret", required: true },
      { key: "allowed_chat_ids", label: "Allowed Chat IDs", type: "string" },
    ],
    config: { allowed_chat_ids: "42", group_trigger_mode: "talkative" },
    config_secrets: { bot_token: { configured: true, source: "file" } },
    config_missing: [],
  };
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      // A runtime list written before Telegram became a plugin.
      "GET /settings/console": () => ({ body: channelsConsolePayload(["telegram"]) }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [telegram] } }),
      "PUT /settings/console": (req: any) => {
        saved = req.json;
        return { body: channelsConsolePayload(saved.managed_runtimes) };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:telegram");
  await app.waitFor("id:settings-channel-plugin:telegram-running");
  // The native tile and its fields are gone.
  expect(app.shows("id:settings-channel-telegram")).toBe(false);

  await app.press("id:settings-channel-plugin:telegram");
  await app.waitFor("id:settings-channel-plugin-telegram");
  await app.waitFor("id:setting-telegram.record_untriggered-switch");
  await app.waitFor("id:setting-telegram.addressing_interject_threshold");
  expect(app.shows("id:setting-telegram.addressing_confidence_threshold")).toBe(false);
  await app.waitFor("text:Allowed Chat IDs");
  expect(app.shows("id:settings-telegram-allowed_chat_ids_text")).toBe(false);
  expect(app.shows("id:settings-telegram-group-trigger")).toBe(false);

  // Turning it off saves without the old name; the settings payload has no `telegram` part.
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved.managed_runtimes).toEqual([]);
  expect(saved.telegram).toBeUndefined();
  await app.waitUntil(() => !app.shows("id:settings-channel-plugin:telegram-running"));
});

test("Bluesky is a plugin channel: its fields come from the manifest, and a legacy runtime entry counts as running", async () => {
  const saved: Record<string, any>[] = [];
  let managed = ["telegram", "bluesky"];
  const bluesky = {
    name: "channel-bluesky",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.1.0",
    description: "Bluesky JS channel plugin.",
    skills: [],
    hooks: [],
    channel: {
      id: "bluesky",
      title: "Bluesky",
      entry: "channel.js",
      contact_protocols: ["bluesky", "bluesky_user"],
      capabilities: ["dm", "posts"],
    },
    config_fields: [
      { key: "identifier", label: "Handle", type: "string", required: true, placeholder: "agent.bsky.social" },
      { key: "app_password", label: "App Password", type: "secret", required: true },
      { key: "service_url", label: "PDS", type: "string", placeholder: "https://bsky.social" },
      { key: "dm_enabled", label: "Answer direct messages", type: "boolean", default: true },
    ],
    config: { identifier: "agent.bsky.social" },
    config_secrets: { app_password: { configured: true, source: "file" } },
    config_missing: [],
  };

  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      "GET /settings/console": () => ({ body: channelsConsolePayload(managed) }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [bluesky, channelPlugin("on_js", "On JS", true)] } }),
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        saved.push(body);
        managed = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        return { body: { ...channelsConsolePayload(managed), apply_mode: "runtime_restart" } };
      },
    },
  });

  // One Bluesky tile, the plugin's; a saved "bluesky" runtime is read as "plugin:bluesky".
  await app.waitFor("id:settings-channel-plugin:bluesky");
  await app.waitFor("id:settings-channel-plugin:bluesky-running");
  expect(app.shows("id:settings-channel-bluesky")).toBe(false);

  // Its pane is the plugin's config, not a form of the Console's own.
  await app.press("id:settings-channel-plugin:bluesky");
  await app.waitFor("id:settings-channel-plugin-bluesky");
  await app.waitFor("id:plugin-config-identifier");
  await app.waitFor("id:plugin-config-app_password");
  await app.waitFor("id:plugin-config-service_url");
  await app.waitFor("id:plugin-config-dm_enabled-switch");
  expect(app.shows("id:settings-bluesky-identifier")).toBe(false);
  expect(app.shows("id:settings-bluesky-app_password")).toBe(false);
  await app.press("id:settings-channel-close");

  // Saving the runtimes writes the plugin kind and sends no "bluesky" settings.
  await app.press("id:settings-channel-plugin:on_js");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved.length > 0);
  expect([...managed].sort()).toEqual(["plugin:bluesky", "plugin:on_js", "plugin:telegram"]);
  for (const body of saved) expect("bluesky" in body).toBe(false);
  await app.waitFor("id:settings-channel-plugin:bluesky-running");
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
    config: { allowed_team_ids: "T1", group_trigger_mode: "smart" },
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
  await app.waitFor("id:setting-slack.record_untriggered-switch");
  await app.waitFor("id:setting-slack.addressing_confidence_threshold");
  expect(app.shows("id:setting-slack.addressing_interject_threshold")).toBe(false);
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

test("Lark is a plugin channel: one tile, the plugin's fields, and a legacy runtime entry saved as plugin:lark", async () => {
  let saved: string[] | null = null;
  const lark = {
    name: "channel-lark",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.1.0",
    description: "Lark / Feishu long connection JS channel plugin.",
    skills: [],
    hooks: [],
    channel: {
      id: "lark",
      title: "Lark / Feishu",
      entry: "channel.js",
      contact_protocols: ["lark", "lark_user"],
      capabilities: ["dm", "group", "files"],
    },
    config_fields: [
      { key: "app_id", label: "App ID", type: "string", required: true },
      { key: "app_secret", label: "App Secret", type: "secret", required: true },
      { key: "group_trigger_mode", label: "Group Trigger Mode", type: "select", options: ["strict", "smart", "talkative"], default: "strict" },
      { key: "allowed_chat_ids", label: "Allowed Chat IDs", type: "string" },
      { key: "owner_user_ids", label: "Owner User IDs", type: "string" },
      { key: "base_url", label: "API Base URL", type: "string" },
    ],
    config: { app_id: "cli_1", allowed_chat_ids: "oc_1" },
    // The secret set before the plugin existed (lark.app_secret) still counts.
    config_secrets: { app_secret: { configured: true, source: "legacy" } },
    config_missing: [],
  };
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      // "lark" is how the runtime was listed before it became a plugin; a `lark` section an
      // older runtime still sends is ignored.
      "GET /settings/console": () => ({
        body: { ...channelsConsolePayload(saved || ["lark"]), lark: { app_id: "cli_old", allowed_chat_ids: ["42"], group_trigger_mode: "smart" } },
      }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [lark] } }),
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        saved = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        expect("lark" in body).toBe(false);
        return { body: { ...channelsConsolePayload(saved || []), apply_mode: "runtime_restart" } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:lark");
  await app.waitFor("id:settings-channel-plugin:lark-running");
  // No tile of the Console's own beside the plugin's.
  expect(app.shows("id:settings-channel-lark")).toBe(false);

  await app.press("id:settings-channel-plugin:lark");
  await app.waitFor("id:settings-channel-plugin-lark");
  for (const label of ["App ID", "App Secret", "Group Trigger Mode", "Allowed Chat IDs", "Owner User IDs", "API Base URL"]) {
    await app.waitFor(`text:${label}`);
  }
  // The Console's own Lark fields are gone.
  expect(app.shows("id:settings-lark-allowed_chat_ids_text")).toBe(false);
  expect(app.shows("id:settings-lark-group-trigger")).toBe(false);

  // Turning it off and on again saves the plugin's own runtime name.
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved).toEqual([]);
  await app.waitFor("id:settings-channel-plugin:lark-running", { state: "gone" });

  await app.press("id:settings-channel-plugin:lark");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => (saved || []).includes("plugin:lark"));
  expect(saved).toEqual(["plugin:lark"]);
});

test("LINE is a plugin channel: one tile, the plugin's fields, where its webhook is, and a legacy runtime entry saved as plugin:line", async () => {
  let saved: string[] | null = null;
  const line = {
    name: "channel-line",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.1.0",
    description: "LINE Messaging API JS channel plugin.",
    skills: [],
    hooks: [],
    channel: {
      id: "line",
      title: "LINE",
      entry: "channel.js",
      contact_protocols: ["line", "line_user"],
      capabilities: ["group", "typing", "approvals", "questions", "webhook"],
    },
    config_fields: [
      { key: "channel_access_token", label: "Channel Access Token", type: "secret", required: true },
      { key: "channel_secret", label: "Channel Secret", type: "secret", required: true },
      { key: "group_trigger_mode", label: "Group Trigger Mode", type: "select", options: ["strict", "smart", "talkative"], default: "strict" },
      { key: "allowed_group_ids", label: "Allowed Group IDs", type: "string" },
      { key: "owner_user_ids", label: "Owner User IDs", type: "string" },
      { key: "base_url", label: "API Base URL", type: "string" },
      { key: "data_base_url", label: "Content API Base URL", type: "string" },
    ],
    config: { allowed_group_ids: "C1", group_trigger_mode: "smart" },
    // The credentials set before the plugin existed (line.channel_access_token, line.channel_secret) still count.
    config_secrets: { channel_access_token: { configured: true, source: "legacy" }, channel_secret: { configured: true, source: "legacy" } },
    config_missing: [],
  };
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      // "line" is how the runtime was named before it became a plugin.
      "GET /settings/console": () => ({ body: channelsConsolePayload(saved || ["line"]) }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [line, channelPlugin("notes", "Notes", true)] } }),
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        saved = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        expect("line" in body).toBe(false);
        return { body: { ...channelsConsolePayload(saved || []), apply_mode: "runtime_restart" } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:line");
  await app.waitFor("id:settings-channel-plugin:line-running");
  // No tile of the Console's own beside the plugin's.
  expect(app.shows("id:settings-channel-line")).toBe(false);

  await app.press("id:settings-channel-plugin:line");
  await app.waitFor("id:settings-channel-plugin-line");
  for (const label of ["Channel Access Token", "Channel Secret", "Group Trigger Mode", "Allowed Group IDs", "Owner User IDs", "API Base URL", "Content API Base URL"]) {
    await app.waitFor(`text:${label}`);
  }
  // Where LINE is to send its webhook requests.
  await app.waitFor("id:settings-channel-webhook");
  expect(app.shows("id:settings-channel-webhook-path")).toBe(true);
  expect(app.texts().includes("/webhooks/channel/line")).toBe(true);
  expect(app.shows("id:settings-channel-webhook >> text:Webhook path")).toBe(true);
  // The group trigger settings of the config still apply, under the mode the plugin is in.
  await app.waitFor("id:setting-line.record_untriggered-switch");
  await app.waitFor("id:setting-line.addressing_confidence_threshold");
  expect(app.shows("id:setting-line.addressing_interject_threshold")).toBe(false);
  // The Console's own LINE fields are gone.
  expect(app.shows("id:settings-line-allowed_group_ids_text")).toBe(false);
  expect(app.shows("id:settings-line-group-trigger")).toBe(false);

  // Turning it off and on again saves the plugin's own runtime name.
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved).toEqual([]);
  await app.waitFor("id:settings-channel-plugin:line-running", { state: "gone" });

  await app.press("id:settings-channel-plugin:line");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => (saved || []).includes("plugin:line"));
  expect(saved).toEqual(["plugin:line"]);

  // A channel that takes no webhook requests shows no such path.
  await app.press("id:settings-channel-plugin:notes");
  await app.waitFor("id:settings-channel-plugin-notes");
  expect(app.shows("id:settings-channel-webhook")).toBe(false);
});

test("Mixin is a plugin channel: one tile, the plugin's fields, and a legacy runtime entry saved as plugin:mixin", async () => {
  let saved: string[] | null = null;
  const mixin = {
    name: "channel-mixin",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.1.0",
    description: "Mixin Messenger JS channel plugin.",
    skills: [],
    hooks: [],
    channel: {
      id: "mixin",
      title: "Mixin",
      entry: "channel.js",
      contact_protocols: ["mixin"],
      capabilities: ["dm", "group", "files"],
    },
    config_fields: [
      { key: "keystore_json", label: "Keystore JSON", type: "secret", required: true },
      { key: "group_trigger_mode", label: "Group Trigger Mode", type: "select", options: ["strict", "smart", "talkative"], default: "strict" },
      { key: "allowed_conversation_ids", label: "Allowed Conversation IDs", type: "string" },
      { key: "owner_user_ids", label: "Owner User IDs", type: "string" },
      { key: "api_base_url", label: "API Base URL", type: "string" },
      { key: "blaze_url", label: "Blaze URL", type: "string" },
    ],
    config: { allowed_conversation_ids: "c-1" },
    // The keystore set before the plugin existed (mixin.keystore_file) still counts.
    config_secrets: { keystore_json: { configured: true, source: "legacy" } },
    config_missing: [],
  };
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      // "mixin" is how the runtime was listed before it became a plugin; a `mixin` section an
      // older runtime still sends is ignored.
      "GET /settings/console": () => ({
        body: { ...channelsConsolePayload(saved || ["mixin"]), mixin: { keystore_file: "/keys/mixin.json", allowed_conversation_ids: ["42"] } },
      }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [mixin] } }),
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        saved = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        expect("mixin" in body).toBe(false);
        return { body: { ...channelsConsolePayload(saved || []), apply_mode: "runtime_restart" } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:mixin");
  await app.waitFor("id:settings-channel-plugin:mixin-running");
  // No tile of the Console's own beside the plugin's.
  expect(app.shows("id:settings-channel-mixin")).toBe(false);

  await app.press("id:settings-channel-plugin:mixin");
  await app.waitFor("id:settings-channel-plugin-mixin");
  for (const label of ["Keystore JSON", "Group Trigger Mode", "Allowed Conversation IDs", "Owner User IDs", "API Base URL", "Blaze URL"]) {
    await app.waitFor(`text:${label}`);
  }
  // The Console's own Mixin fields are gone.
  expect(app.shows("id:settings-mixin-keystore_file")).toBe(false);
  expect(app.shows("id:settings-mixin-allowed_conversation_ids_text")).toBe(false);

  // Turning it off and on again saves the plugin's own runtime name.
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved).toEqual([]);
  await app.waitFor("id:settings-channel-plugin:mixin-running", { state: "gone" });

  await app.press("id:settings-channel-plugin:mixin");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => (saved || []).includes("plugin:mixin"));
  expect(saved).toEqual(["plugin:mixin"]);
});

test("WeCom is a plugin channel: one tile, the plugin's fields, and a legacy runtime entry saved as plugin:wecom", async () => {
  let saved: string[] | null = null;
  const wecom = {
    name: "channel-wecom",
    source: "builtin",
    builtin: true,
    enabled: true,
    version: "0.2.0",
    description: "WeCom Intelligent Robot JS channel plugin.",
    skills: [],
    hooks: [],
    channel: {
      id: "wecom",
      title: "WeCom",
      entry: "channel.js",
      contact_protocols: ["wecom", "wecom_user"],
      capabilities: ["dm", "group", "approvals"],
    },
    config_fields: [
      { key: "bot_id", label: "Bot ID", type: "string", required: true },
      { key: "bot_secret", label: "Bot Secret", type: "secret", required: true },
      { key: "owner_user_ids", label: "Owner User IDs", type: "string" },
      { key: "allowed_chat_ids", label: "Allowed Chat IDs", type: "string" },
      { key: "endpoint", label: "WebSocket Endpoint", type: "string" },
    ],
    config: { bot_id: "aibot_1" },
    config_secrets: { bot_secret: { configured: true, source: "file" } },
    config_missing: [],
  };
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      "GET /settings/console": () => ({ body: channelsConsolePayload(saved || ["wecom"]) }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [wecom] } }),
      "PUT /settings/console": (req: any) => {
        const body = req.json || (typeof req.body === "string" ? JSON.parse(req.body) : req.body);
        saved = Array.isArray(body?.managed_runtimes) ? body.managed_runtimes : [];
        return { body: { ...channelsConsolePayload(saved || []), apply_mode: "runtime_restart" } };
      },
    },
  });

  await app.waitFor("id:settings-channel-plugin:wecom");
  await app.waitFor("id:settings-channel-plugin:wecom-running");
  expect(app.shows("id:settings-channel-wecom")).toBe(false);

  await app.press("id:settings-channel-plugin:wecom");
  await app.waitFor("id:settings-channel-plugin-wecom");
  for (const label of ["Bot ID", "Bot Secret", "Owner User IDs", "Allowed Chat IDs", "WebSocket Endpoint"]) {
    await app.waitFor(`text:${label}`);
  }
  expect(app.shows("id:settings-wecom-pair")).toBe(false);

  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved).toEqual([]);
  await app.waitFor("id:settings-channel-plugin:wecom-running", { state: "gone" });

  await app.press("id:settings-channel-plugin:wecom");
  await app.waitFor("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-save-bar-save");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => (saved || []).includes("plugin:wecom"));
  expect(saved).toEqual(["plugin:wecom"]);
});
