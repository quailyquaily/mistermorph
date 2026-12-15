// Settings sections: tools, channels, security, models, search, the restart banner, phones.
import { expect, test } from "nsh/test";
import { type ApiHandler, openConsole } from "./harness";
import { CARD_CORNERS } from "../components/corners";
import { BOX_FOLD_BAR_CLASS } from "../components/settings-page/parts";

/** The last address the app wrote to the address bar. */
const lastURL = (app: Awaited<ReturnType<typeof openConsole>>["app"]) =>
  String((app.host.calls().filter((call) => call.name === "morph.history").at(-1)?.data as any)?.url || "");

const PERSONA: Record<string, ApiHandler> = {
  "GET /proxy:/persona/identity": {
    body: { exists: true, identity: { name: "Morph", name_alts: [], creature: "", vibe: "", emoji: "", soul: "# Soul", extra: {} } },
  },
  "GET /proxy/download:/persona/profile_image": { status: 404, body: { error: "not found" } },
};

function agentSettings(overrides: Record<string, unknown> = {}) {
  return {
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    llm: {
      inference_provider: "openai",
      model: "gpt-5.2",
      current_profile: "",
      profiles: [{ name: "cheap", inference_provider: "openai", model: "gpt-5-mini" }],
      fallback_profiles: [],
    },
    tools: { write_file: { enabled: true }, bash: { enabled: true }, web_search: { enabled: false } },
    mcp: { servers: [] },
    config_values: {},
    field_states: {},
    ...overrides,
  };
}

function consoleSettings(overrides: Record<string, unknown> = {}) {
  return {
    config_revision: "rev-1",
    managed_runtimes: ["telegram"],
    telegram: { bot_token: "", allowed_chat_ids: ["42"], group_trigger_mode: "smart" },
    slack: {},
    discord: {},
    guard: { enabled: true, network: { url_fetch: { allowed_url_prefixes: ["https://"] } } },
    secret_fields: { telegram: { bot_token: { configured: true, editable: true } } },
    env_managed: {},
    config_values: {},
    field_states: {},
    endpoints: [],
    auth_profiles: [],
    ...overrides,
  };
}

test("Tools: a switch joins the save bar and Save sends the tools", async () => {
  let body: any = null;
  const { app } = await openConsole({
    location: "/e/default/settings/tools",
    api: {
      "GET /settings/agent": { body: agentSettings() },
      "PUT /settings/agent": (request) => {
        body = request.json;
        return { body: agentSettings() };
      },
      "GET /settings/tools/schemas": { body: { tools: { bash: { name: "bash", parameters: {} } }, channels: {} } },
    },
  });
  await app.waitFor("id:settings-tool-web_search");
  expect(app.shows("id:settings-save-bar")).toBe(false);
  await app.press("id:settings-tool-web_search-switch");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => body !== null);
  expect(body.config_revision).toBe("rev-1");
  expect(body.tools.web_search).toEqual({ enabled: true });
  expect(body.tools.bash).toEqual({ enabled: true });
  expect(body.llm).toBeUndefined();
  await app.waitFor("id:settings-save-bar", { state: "gone" });

  // The schema of a tool, in a dialog.
  await app.press("id:settings-tool-bash-schema");
  await app.waitFor("id:settings-tool-schema");
  await app.waitUntil(() => app.texts().some((text) => text.includes('"name": "bash"')));
});

test("Channels: tiles by state; a channel's pane edits its draft, and Save sends one request", async () => {
  let body: any = null;
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings() },
      "PUT /settings/console": (request) => {
        body = request.json;
        return { body: consoleSettings({ managed_runtimes: [] }) };
      },
    },
  });
  await app.waitFor("id:settings-channel-telegram");
  // Telegram has a stored token: configured, and running in the console.
  await app.waitFor("text:/^configured$/i");
  expect(app.shows("id:settings-channel-telegram-running")).toBe(true);
  await app.press("id:settings-channel-telegram");
  await app.waitFor("id:settings-channel-pane");
  expect(app.value("id:settings-telegram-allowed_chat_ids_text")).toBe("42");
  await app.type("id:settings-telegram-allowed_chat_ids_text", "\n7");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.waitFor("id:settings-save-bar");
  // Closing the pane keeps the draft; the tile says it is unsaved.
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-telegram-dirty");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => body !== null);
  expect(body.telegram.allowed_chat_ids).toEqual(["42", "7"]);
  expect(body.telegram.group_trigger_mode).toBe("smart");
  // A stored secret that was not edited is not sent.
  expect(body.telegram.bot_token).toBeUndefined();
  expect(body.managed_runtimes).toEqual([]);
  await app.waitFor("id:settings-save-bar", { state: "gone" });
});

test("Channels: WeCom's Run in Console switch alone saves, survives reload and can be turned off", async () => {
  let runtimes = ["telegram"];
  const writes: unknown[] = [];
  const settings = () => consoleSettings({
    managed_runtimes: runtimes,
    field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
  });
  const api: Record<string, ApiHandler> = {
    "GET /settings/console": () => ({ body: settings() }),
    "GET /settings/wecom": { body: { connection: "disabled" } },
    "PUT /settings/console": (request) => {
      writes.push(request.json);
      runtimes = request.json.managed_runtimes;
      return { body: settings() };
    },
  };
  for (const enable of [true, false]) {
    const { app } = await openConsole({ location: "/e/default/settings/channels", api });
    await app.waitFor("id:settings-channel-telegram-running");
    expect(app.shows("id:settings-channel-wecom-running")).toBe(!enable);
    await app.press("id:settings-channel-wecom");
    await app.waitFor("id:settings-channel-run-in-console-switch");
    expect(app.shows("id:settings-save-bar")).toBe(false);
    await app.press("id:settings-channel-run-in-console-switch");
    await app.waitFor("id:settings-save-bar");
    await app.press("id:settings-channel-close");
    await app.press("id:settings-save-bar-save");
    await app.waitFor("id:settings-save-bar", { state: "gone" });
    expect(app.shows("id:settings-channel-wecom-running")).toBe(enable);
  }
  expect(writes).toEqual([
    { config_revision: "rev-1", managed_runtimes: ["telegram", "wecom"] },
    { config_revision: "rev-1", managed_runtimes: ["telegram"] },
  ]);
});

test("Channels: WeCom confirmed chat is opt-in and pairing follows runtime status, not the draft", async () => {
  let saved: any = null;
  let active = false;
  const settings = () => consoleSettings({
    managed_runtimes: ["wecom"],
    config_values: { "wecom.confirmed_chat": active },
    field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
  });
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": () => ({ body: settings() }),
      "GET /settings/wecom": () => ({ body: { connection: "unpaired", freshness_verified: false, confirmed_chat: active } }),
      "PUT /settings/console": (request) => {
        saved = request.json;
        active = saved.config_changes["wecom.confirmed_chat"];
        return { body: settings() };
      },
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
  await app.waitFor("id:setting-wecom.confirmed_chat-switch");
  expect(app.shows("id:settings-wecom-pair")).toBe(false);
  await app.press("id:setting-wecom.confirmed_chat-switch");
  await app.waitFor("id:settings-save-bar");
  expect(app.shows("id:settings-wecom-pair")).toBe(false);
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved.config_changes).toEqual({ "wecom.confirmed_chat": true });
  await app.waitFor("id:settings-wecom-chat-active");
  await app.waitFor("id:settings-wecom-pair");
});

test("Channels: WeCom owner tasks are opt-in and pairing follows runtime status, not the draft", async () => {
  let saved: any = null;
  let active = false;
  const settings = () => consoleSettings({
    managed_runtimes: ["wecom"],
    config_values: { "wecom.confirmed_owner": active },
    field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
  });
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": () => ({ body: settings() }),
      "GET /settings/wecom": () => ({ body: {
        connection: "unpaired", freshness_verified: false, confirmed_owner: active,
        delayed_delivery: false, owner_access: active ? { workspace: "", commands: false, peers: [] } : undefined,
      } }),
      "PUT /settings/console": (request) => {
        saved = request.json;
        active = saved.config_changes["wecom.confirmed_owner"];
        return { body: settings() };
      },
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
  await app.waitFor("id:setting-wecom.confirmed_owner-switch");
  expect(app.shows("id:settings-wecom-pair")).toBe(false);
  await app.press("id:setting-wecom.confirmed_owner-switch");
  await app.waitFor("id:settings-save-bar");
  expect(app.shows("id:settings-wecom-pair")).toBe(false);
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved.config_changes).toEqual({ "wecom.confirmed_owner": true });
  await app.waitFor("id:settings-wecom-owner-active");
  await app.waitFor("id:settings-wecom-owner-passive");
  await app.waitFor("text:File reads off");
  expect(app.shows("text:Commands off")).toBe(true);
  expect(app.shows("text:Agent requests off")).toBe(true);
  expect(app.shows("id:settings-wecom-chat-active")).toBe(false);
  await app.waitFor("id:settings-wecom-pair");
});

async function openWeComOwner(status: () => any) {
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings({
        managed_runtimes: ["wecom"], config_values: { "wecom.confirmed_owner": true },
        field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
      }) },
      "GET /settings/wecom": () => status(),
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
  await app.waitFor("id:settings-wecom-owner-active");
  return app;
}

test("Channels: WeCom hands-free consent starts off and only applies to the displayed pairing", async () => {
  let candidate = { id: "a", bot: "robot", organization: "org", user: "one" };
  const posted: unknown[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings({
        managed_runtimes: ["wecom"], config_values: { "wecom.confirmed_owner": true, "wecom.hands_free": true },
        field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
      }) },
      "GET /settings/wecom": () => ({ body: {
        connection: "awaiting_confirmation", candidate, confirmed_owner: true,
        hands_free: true, hands_free_mac: false, hands_free_files: false,
        delayed_delivery: false, owner_access: { workspace: "", commands: false, peers: [] },
      } }),
      "POST /settings/wecom": (request) => {
        posted.push(request.json);
        return { status: 409, body: { error: "expired" } };
      },
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
  const toggle = "id:settings-wecom-accept-undated-switch";
  const confirm = "id:settings-wecom-confirm";
  await app.waitFor(toggle);
  await app.waitFor("text:Private messages without a send time can reach the AI model even if sent before pairing. They cannot run Mac actions.");
  expect(app.enabled(confirm)).toBe(false);
  await app.press(toggle);
  await app.waitUntil(() => app.enabled(confirm));
  candidate = { ...candidate, id: "b", user: "two" };
  await app.waitUntil(() => !app.enabled(confirm), { timeout: 5500 });
  expect(posted.length).toBe(0);
  await app.press(toggle);
  await app.waitUntil(() => app.enabled(confirm));
  await app.press(confirm);
  await app.waitFor("id:settings-wecom-error");
  expect(posted).toEqual([{ action: "confirm", candidate, accept_undated_chat: true }]);
  expect(app.enabled(confirm)).toBe(false);
});

test("Channels: WeCom web permissions require current web-specific consent", async () => {
  const candidate = { id: "a", bot: "robot", organization: "org", user: "one" };
  const posted: unknown[] = [];
  let web = false;
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings({
        managed_runtimes: ["wecom"], config_values: { "wecom.confirmed_owner": true, "wecom.hands_free": true, "wecom.web_shortcuts": true },
        field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
      }) },
      "GET /settings/wecom": () => ({ body: {
        connection: "awaiting_confirmation", candidate, confirmed_owner: true,
        hands_free: true, hands_free_mac: false, hands_free_files: false, web_shortcuts: web,
        delayed_delivery: false, owner_access: { workspace: "", commands: false, peers: [] },
      } }),
      "POST /settings/wecom": (request) => { posted.push(request.json); return { status: 409, body: { error: "expired" } }; },
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
  const toggle = "id:settings-wecom-accept-undated-switch";
  const confirm = "id:settings-wecom-confirm";
  await app.waitFor(toggle);
  await app.press(toggle);
  await app.waitUntil(() => app.enabled(confirm));
  const allowWeb = "id:settings-wecom-accept-web-switch";
  expect(app.shows(allowWeb)).toBe(false);
  web = true;
  await app.waitFor(allowWeb);
  expect(app.enabled(confirm)).toBe(false);
  expect(app.shows("id:settings-wecom-shortcuts-chat-only")).toBe(false);
  await app.waitFor("text:Undated messages, even from before pairing, can reach the AI or trigger a public GitHub check. Only a fresh confirmation can open a GitHub page in your Chrome. Other Mac shortcuts still require verified times.");
  await app.press(toggle);
  expect(app.enabled(confirm)).toBe(false);
  expect(posted.length).toBe(0);
  await app.press(allowWeb);
  await app.waitUntil(() => app.enabled(confirm));
  await app.press(toggle);
  await app.waitUntil(() => !app.enabled(confirm));
  await app.press(toggle);
  await app.waitUntil(() => app.enabled(confirm));
  await app.press(confirm);
  await app.waitFor("id:settings-wecom-error");
  expect(posted).toEqual([{ action: "confirm", candidate, accept_undated_chat: true, accept_web_shortcuts: true }]);
  expect(app.enabled(confirm)).toBe(false);
  await app.press(toggle);
  expect(app.enabled(confirm)).toBe(false);
});

test("Channels: WeCom cannot arm web shortcuts while hands-free chat is off", async () => {
  const app = await openWeComOwner(() => ({ body: {
    connection: "unpaired", confirmed_owner: true, delayed_delivery: false,
    owner_access: { workspace: "", commands: false, peers: [] },
  } }));
  const web = "id:setting-wecom.web_shortcuts-switch";
  await app.waitFor(web);
  expect(app.enabled(web)).toBe(false);
  await app.press("id:setting-wecom.hands_free-switch");
  await app.waitUntil(() => app.enabled(web));
});

test("Channels: WeCom standard pairing needs no hands-free consent", async () => {
  const app = await openWeComOwner(() => ({ body: {
    connection: "awaiting_confirmation", confirmed_owner: true, delayed_delivery: false,
    candidate: { id: "c", bot: "robot", organization: "org", user: "one" },
    owner_access: { workspace: "", commands: false, peers: [] },
  } }));
  await app.waitFor("id:settings-wecom-confirm");
  expect(app.texts()).toContain("Confirm this owner");
  expect(app.enabled("id:settings-wecom-confirm")).toBe(true);
  expect(app.shows("id:settings-wecom-accept-undated-switch")).toBe(false);
});

test("Channels: WeCom draws the action labels, including the resend confirmation", async () => {
  const app = await openWeComOwner(() => ({ body: {
    connection: "ready", bound: true, confirmed_owner: true, delayed_delivery: true,
    owner_access: { workspace: "/trial", commands: true, peers: [] }, job_target: "wecom:owner",
    approvals: [{ id: "a", tool: "example", summary: "Review request" }],
    tasks: [
      { id: "a", state: "running" },
      { id: "b", state: "completed", resend: { final: "r", destination: "owner", part: 1 } },
    ],
  } }));
  for (const label of ["Approve action", "Deny action", "Send this job’s reminders to my WeCom", "Stop task", "Review resend"]) {
    expect(app.texts()).toContain(label);
  }
  await app.press("Review resend");
  await app.waitFor("text:Confirm one resend");
  expect(app.texts()).toContain("Cancel");

  const displaced = await openWeComOwner(() => ({ body: {
    connection: "displaced", confirmed_owner: true, delayed_delivery: false,
    owner_access: { workspace: "", commands: false, peers: [] },
  } }));
  expect(displaced.texts()).toContain("Reconnect");
});

test("Channels: WeCom distinguishes a pending reply from a write without delivery proof", async () => {
  const app = await openWeComOwner(() => ({ body: {
    connection: "ready", bound: true, confirmed_owner: true, delayed_delivery: false,
    hands_free: true, hands_free_mac: false, hands_free_files: false,
    owner_access: { workspace: "", commands: false, peers: [] },
    tasks: [{ id: "a", state: "reply_pending" }, { id: "b", state: "sent_unverified" }],
  } }));
  await app.waitFor("text:a · Reply waiting to be sent");
  expect(app.shows("text:b · Reply sent · Delivery not verified")).toBe(true);
  expect(app.shows("id:settings-wecom-accept-undated-switch")).toBe(false);
});

test("Channels: WeCom hands-free access is distinct from approved shell commands", async () => {
  const state = {
    connection: "unpaired", confirmed_owner: true, hands_free: true, hands_free_mac: true, hands_free_files: true,
    delayed_delivery: false, owner_access: { workspace: "", commands: false, peers: [] },
  };
  const app = await openWeComOwner(() => ({ body: state }));
  await app.waitFor("id:settings-wecom-shortcuts-files");
  expect(app.shows("id:settings-wecom-shortcuts-mac")).toBe(true);
  expect(app.shows("id:settings-wecom-owner-passive")).toBe(false);
  expect(app.shows("id:settings-wecom-files")).toBe(false);
  expect(app.shows("id:settings-wecom-pair")).toBe(true);
  expect(app.texts()).toContain("Create pairing code");
  const invalid = await openWeComOwner(() => ({ body: { ...state, hands_free_files: undefined } }));
  await invalid.waitFor("id:settings-wecom-access-unknown");
  expect(invalid.shows("id:settings-wecom-pair")).toBe(false);
});

test("Channels: WeCom distinguishes private chat from verified shortcuts and rejects ambiguous grants", async () => {
  const state = {
    connection: "unpaired", confirmed_owner: true, hands_free: true, hands_free_mac: false, hands_free_files: false,
    delayed_delivery: false, owner_access: { workspace: "", commands: false, peers: [] },
  };
  const app = await openWeComOwner(() => ({ body: state }));
  await app.waitFor("id:settings-wecom-shortcuts-chat-only");
  expect(app.shows("id:settings-wecom-shortcuts-mac")).toBe(false);
  expect(app.shows("id:settings-wecom-pair")).toBe(true);
  for (const override of [{ hands_free_mac: undefined }, { hands_free_files: true }, { hands_free_mac: "true" }, { web_shortcuts: "true" }, { hands_free: false, web_shortcuts: true }]) {
    const invalid = await openWeComOwner(() => ({ body: { ...state, ...override } }));
    await invalid.waitFor("id:settings-wecom-access-unknown");
    expect(invalid.shows("id:settings-wecom-pair")).toBe(false);
  }
});

test("Channels: WeCom shows file reads even on the five-second reply path", async () => {
  const app = await openWeComOwner(() => ({ body: {
    connection: "unpaired", confirmed_owner: true, delayed_delivery: false,
    owner_access: { workspace: "/trial/notes", commands: false, peers: [] },
  } }));
  await app.waitFor("id:settings-wecom-owner-passive");
  await app.waitFor("text:File reads on · /trial/notes");
  expect(app.shows("text:Commands off")).toBe(true);
  expect(app.shows("text:Agent requests off")).toBe(true);
  expect(app.shows("id:settings-wecom-pair")).toBe(true);
});

test("Channels: WeCom shows command scope and named agents, then drops stale grants on failure", async () => {
  let offline = false;
  const app = await openWeComOwner(() => offline ? { status: 503, body: { error: "offline" } } : { body: {
    connection: "unpaired", confirmed_owner: true, delayed_delivery: true,
    owner_access: { workspace: "/trial/notes", commands: true, peers: ["Ada", "Sam"] },
  } });
  await app.waitFor("id:settings-wecom-owner-delayed");
  expect(app.shows("id:settings-wecom-owner-passive")).toBe(false);
  await app.waitFor("text:Commands require approval and run as the host account, not in a sandbox.");
  expect(app.shows("text:Allowed agents · @Ada, @Sam")).toBe(true);
  expect(app.shows("id:settings-wecom-pair")).toBe(true);
  offline = true;
  await app.waitFor("id:settings-wecom-error");
  expect(app.shows("id:settings-wecom-pair")).toBe(false);
  expect(app.shows("id:settings-wecom-files")).toBe(false);
  expect(app.shows("id:settings-wecom-peers")).toBe(false);
});

test("Channels: WeCom never treats missing or inconsistent owner grants as all off", async () => {
  const app = await openWeComOwner(() => ({ body: {
    connection: "unpaired", confirmed_owner: true, delayed_delivery: false,
  } }));
  await app.waitFor("id:settings-wecom-access-unknown");
  expect(app.shows("id:settings-wecom-pair")).toBe(false);
  expect(app.shows("text:File reads off")).toBe(false);
  const candidate = { id: "c", bot: "bot", user: "user", organization: "" };
  const pending = await openWeComOwner(() => ({ body: {
    connection: "awaiting_confirmation", candidate, confirmed_owner: true, delayed_delivery: false,
    owner_access: { workspace: "/trial", commands: true, peers: [] },
  } }));
  await pending.waitFor("id:settings-wecom-access-unknown");
  expect(pending.shows("id:settings-wecom-confirm")).toBe(false);
});

test("Security: a failed save shows the error and keeps the change", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/security",
    api: {
      "GET /settings/console": { body: consoleSettings() },
      "PUT /settings/console": { status: 409, body: { error: "config changed on disk" } },
    },
  });
  await app.waitFor("id:settings-guard-approvals_enabled");
  await app.press("id:settings-guard-approvals_enabled-switch");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("config changed on disk");
  await app.waitFor("id:settings-save-bar-failed");
});

test("Models: a profile opens in its pane; deleting it asks first and saves", async () => {
  let body: any = null;
  const { app } = await openConsole({
    location: "/e/default/settings/agent",
    api: {
      "GET /settings/agent": { body: agentSettings() },
      "PUT /settings/agent": (request) => {
        body = request.json;
        return { body: { config_revision: "rev-2" } };
      },
    },
  });
  await app.waitFor("id:settings-profile-cheap");
  await app.press("id:settings-profile-cheap");
  await app.waitFor("id:settings-profile-pane");
  expect(app.value("id:settings-profile-name")).toBe("cheap");
  await app.press("id:settings-profile-delete");
  await app.waitFor("id:settings-delete-profile");
  await app.press("id:dialog-action-delete");
  await app.waitUntil(() => body !== null);
  expect(body.llm).toEqual({ delete_profile: "cheap" });
  await app.waitFor("id:settings-profile-cheap", { state: "gone" });
  await app.waitFor("id:settings-profile-pane", { state: "gone" });
});

test("Models: a remote agent without the settings routes shows a hint", async () => {
  const { app } = await openConsole({
    location: "/e/ep_remote/settings/agent",
    endpoints: [
      {
        endpoint_ref: "ep_remote",
        name: "Remote",
        url: "http://remote.test",
        connected: true,
        agent_name: "Remote",
        mode: "serve",
        can_submit: true,
      },
    ],
    api: { "GET /proxy:/settings/agent": { status: 404, body: { error: "not found" } } },
  });
  await app.waitFor("id:settings-unsupported");
  // A remote agent that is not a console has no console sections.
  expect(app.shows("id:settings-section-channels")).toBe(false);
  expect(app.shows("id:settings-section-system")).toBe(false);
  // This device's settings do not depend on the agent: the language is still there.
  await app.press("id:settings-section-general");
  await app.waitFor("id:settings-language");
  expect(app.shows("id:settings-logout")).toBe(true);
});

test("the sections are grouped: the agent's, its capabilities, the server's, then this device's", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings",
    api: { ...PERSONA, "GET /settings/console": { body: consoleSettings() } },
  });
  await app.waitFor("id:settings-section-security");
  // The group headings are set in capitals.
  const order = [
    "AGENT",
    "Persona",
    "Models",
    "Automation",
    "CAPABILITIES",
    "Tools",
    "Skills",
    "MCP",
    "Plugins",
    "Channels",
    "SERVER",
    "Status",
    "Security",
    "Audit",
    "Remote Control",
    "System",
    "THIS DEVICE",
    "General",
    "Keyboard shortcuts",
    "Credits",
  ];
  for (const text of order) expect(app.shows(`id:settings-index >> text:${text}`)).toBe(true);
  const texts = app.texts();
  const at = order.map((text) => texts.indexOf(text));
  expect(at).toEqual([...at].sort((a, b) => a - b));
  // Model Routes and App are no longer sections of their own.
  expect(app.shows("id:settings-section-routes")).toBe(false);
  expect(app.shows("id:settings-section-app")).toBe(false);
});

test("the App JS VM card is in Status, the section whose id is `usage`, and not in System", async () => {
  // The host reports a VM (`vmStats`, `morph.vm`): the desktop shell's, or a browser's page heap.
  const vm = {
    limits: { memoryBytes: 268435456, callBudgetMs: 2000, maxNodes: 200000 },
    usage: { jsHeapBytes: 48234496, jsObjects: 312004, nodes: 18342, nodeIds: 20480 },
  };
  const browser = {
    limits: { memoryBytes: 4294705152, callBudgetMs: null, maxNodes: null },
    usage: { jsHeapBytes: 48300000, jsObjects: null, nodes: null, nodeIds: null },
  };
  for (const [runtime, report, heap] of [
    ["desktop", vm, "46.0 MiB of 256 MiB (18%)"],
    ["web", browser, "46.1 MiB of 4.00 GiB (1%)"],
  ] as const) {
    const { app } = await openConsole({
      location: "/e/default/settings/system",
      runtime,
      features: ["pickFile", "saveFile", "vmStats"],
      host: { "morph.vm.watch": null, "morph.vm": report },
      api: {
        ...PERSONA,
        "GET /settings/console": { body: consoleSettings() },
        "GET /settings/system": { body: { config_path: "/etc/morph/config.yaml", config_revision: "rev-1", config_values: {}, field_states: {} } },
        "GET /settings/auto-update": { body: { auto_update: { enabled: false, channel: "" }, channels: [] } },
      },
    });
    // System, the other server section, has no such card.
    await app.waitFor("id:settings-open-logs");
    expect([runtime, app.count("id:runtime-vm")]).toEqual([runtime, 0]);
    // The index names the `usage` section "Status"; the card is in its panel.
    expect(app.shows("id:settings-section-usage >> text:Status")).toBe(true);
    await app.press("id:settings-section-usage");
    await app.waitUntil(() => lastURL(app) === "/e/default/settings/usage");
    await app.waitFor(`id:runtime-vm-rows >> text:${heap}`);
    expect(app.shows("id:runtime-vm >> text:APP JS VM")).toBe(true);
    expect(app.count("id:settings-open-logs")).toBe(0);
    app.dispose();
  }
});

test("the old addresses of merged sections open the section that holds them now", async () => {
  const routes = await openConsole({ location: "/e/default/settings/routes", api: { "GET /proxy:/settings/agent": { body: agentSettings() } } });
  await routes.app.waitFor("id:settings-agent");
  await routes.app.waitFor("id:settings-routes");
  const app = await openConsole({ location: "/e/default/settings/app" });
  await app.app.waitFor("id:settings-general");
  await app.app.waitFor("id:settings-app");
  // Status was at /settings/runtime, and at /runtime before that: both open it at /settings/usage.
  for (const old of ["/e/default/settings/runtime", "/runtime"]) {
    const status = await openConsole({ location: old, api: { "GET /proxy:/overview": { body: { version: "1.2.3", health: "ok", mode: "console" } } } });
    await status.app.waitFor("id:runtime-panel");
    await status.app.waitUntil(() => /\/settings\/usage$/.test(lastURL(status.app)));
    expect(status.app.shows("id:settings-section-usage")).toBe(true);
    status.app.dispose();
  }
});

const AUDIT_API: Record<string, ApiHandler> = {
  "GET /proxy:/audit/files": { body: { default_file: "guard_audit.jsonl", items: [{ name: "guard_audit.jsonl" }, { name: "guard_audit.deny.jsonl" }] } },
  "GET /proxy:/audit/logs": { body: { exists: true, items: [] } },
};

test("Audit is a section of Settings, after Security: its files and ledger beside the sections, also by its old address", async () => {
  const { app } = await openConsole({
    // Room for the files beside the ledger (narrower, they are a select in its head: below).
    width: 1800,
    location: "/e/default/settings",
    api: { ...PERSONA, ...AUDIT_API, "GET /settings/console": { body: consoleSettings() } },
  });
  await app.waitFor("id:settings-section-audit");
  expect(app.shows("id:settings-section-audit >> text:Audit")).toBe(true);
  await app.press("id:settings-section-audit");
  await app.waitFor("id:settings-audit >> id:audit-ledger");
  expect(lastURL(app)).toBe("/e/default/settings/audit");
  // The whole page, in the section's place: the sections stay at its left.
  expect(app.shows("id:settings-index")).toBe(true);
  expect(app.shows("id:audit-index >> id:audit-file-guard_audit.deny.jsonl")).toBe(true);
  expect(app.shows("id:audit-index >> id:audit-tasks")).toBe(true);
  const sections = app.layout("id:settings-index")!;
  const files = app.layout("id:audit-index")!;
  const ledger = app.layout("id:audit-ledger")!;
  expect(files.x).toBeGreaterThanOrEqual(sections.x + sections.width - 0.5);
  expect(ledger.x).toBeGreaterThanOrEqual(files.x + files.width - 0.5);
  // The navigation has no Audit page: Settings is the page it marks.
  expect(app.count("id:nav-audit")).toBe(0);
  expect(app.shows("id:nav-settings")).toBe(true);
  // Another section and back: the page is there again.
  await app.press("id:settings-section-persona");
  await app.waitFor("id:settings-persona");
  expect(app.count("id:audit-page")).toBe(0);
  await app.press("id:settings-section-audit");
  await app.waitFor("id:audit-ledger");
  app.dispose();

  // The address Audit had as a page of the navigation, for this agent and without one.
  for (const old of ["/e/default/audit", "/audit"]) {
    const opened = await openConsole({ location: old, api: { ...PERSONA, ...AUDIT_API } });
    await opened.app.waitFor("id:settings-audit >> id:audit-ledger");
    await opened.app.waitUntil(() => /\/settings\/audit$/.test(lastURL(opened.app)));
    opened.app.dispose();
  }
});

// The least the ledger keeps on a wide window with an event open (pages/audit/AuditPage.tsx LEDGER_MIN_WIDTH).
const AUDIT_LEDGER_USABLE = 360;
const AUDIT_EVENT = JSON.stringify({
  event_id: "evt_one",
  run_id: "run_one",
  ts: "2026-09-21T08:00:00Z",
  step: 1,
  action_type: "ToolCallPre",
  tool_name: "url_fetch",
  decision: "allow",
  risk_level: "low",
  action_summary_redacted: "GET https://example.com/report",
});

for (const width of [1000, 1280]) {
  test(`Settings > Audit keeps a usable ledger with an event open, in a ${width} window`, async () => {
    const { app, calls } = await openConsole({
      width,
      location: "/e/default/settings/audit",
      api: { ...PERSONA, ...AUDIT_API, "GET /proxy:/audit/logs": { body: { exists: true, items: [AUDIT_EVENT] } } },
    });
    await app.waitFor("id:settings-audit >> id:audit-ledger");
    await app.waitFor("label:url_fetch");
    // No room for the files beside the ledger and an event: they are a select in the ledger's head,
    // and the ledger follows the sections.
    const sections = app.layout("id:settings-index")!;
    const before = app.layout("id:audit-ledger")!;
    expect(app.count("id:audit-index")).toBe(0);
    expect(app.shows("id:audit-ledger >> id:audit-index-select")).toBe(true);
    expect(before.x).toBeGreaterThanOrEqual(sections.x + sections.width - 0.5);
    expect(before.width).toBeGreaterThanOrEqual(AUDIT_LEDGER_USABLE);
    await app.press("label:url_fetch");
    await app.waitFor("id:audit-pane");
    await app.waitFor("id:audit-pane-json");
    const ledger = app.layout("id:audit-ledger")!;
    const pane = app.layout("id:audit-pane")!;
    expect(ledger.width).toBeGreaterThanOrEqual(AUDIT_LEDGER_USABLE);
    expect(ledger.x + ledger.width).toBeLessThanOrEqual(width);
    expect(Math.abs(pane.x + pane.width - width)).toBeLessThan(1);
    expect(app.count("id:audit-index")).toBe(0);
    // The event is a drawer over the page at any width: the ledger is as it was, under it.
    expect(Math.abs(ledger.width - before.width)).toBeLessThan(1);
    expect(pane.x).toBeLessThan(ledger.x + ledger.width);
    await app.press("id:audit-pane-close");
    await app.waitUntil(() => !app.shows("id:audit-pane"));
    expect(Math.abs(app.layout("id:audit-ledger")!.width - before.width)).toBeLessThan(1);
    // The select opens the other logs and Tasks, as the index's rows do.
    await app.press("id:audit-index-select");
    await app.waitFor("text:Deny");
    await app.press("text:Deny");
    await app.waitUntil(() => calls.some((call) => /guard_audit\.deny\.jsonl/.test(JSON.stringify(call))));
    await app.press("id:audit-index-select");
    await app.waitFor("text:Tasks");
    await app.press("text:Tasks");
    await app.waitUntil(() => app.shows("id:audit-index-select >> text:Tasks"));
  });
}

test("Settings > Audit: a wide window has the files beside the ledger; an open event is a drawer that moves neither", async () => {
  const { app } = await openConsole({
    width: 1800,
    location: "/e/default/settings/audit",
    api: { ...PERSONA, ...AUDIT_API, "GET /proxy:/audit/logs": { body: { exists: true, items: [AUDIT_EVENT] } } },
  });
  await app.waitFor("label:url_fetch");
  const before = app.layout("id:audit-ledger")!;
  await app.press("label:url_fetch");
  await app.waitFor("id:audit-pane");
  const ledger = app.layout("id:audit-ledger")!;
  const pane = app.layout("id:audit-pane")!;
  const files = app.layout("id:audit-index")!;
  expect(app.count("id:audit-index-select")).toBe(0);
  expect(ledger.x).toBeGreaterThanOrEqual(files.x + files.width - 0.5);
  expect(Math.abs(ledger.width - before.width)).toBeLessThan(1);
  // The drawer is over the page, at the window's right edge.
  expect(Math.abs(pane.x + pane.width - 1800)).toBeLessThan(1);
});

test("a remote agent's Settings has Audit too, after Status", async () => {
  const { app } = await openConsole({ location: "/e/default/settings", api: { ...PERSONA, ...AUDIT_API } });
  await app.waitFor("id:settings-section-audit");
  const texts = app.texts();
  expect(texts.indexOf("Audit")).toBeGreaterThan(texts.indexOf("Status"));
  expect(texts.indexOf("Audit")).toBeLessThan(texts.indexOf("General"));
});

test("Remote Control: the Web Console panel is open, its sign-in row first, with nothing folded", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/console",
    api: { ...PERSONA, "GET /settings/console": { body: consoleSettings({ config_values: { "console.listen": "127.0.0.1:9080" } }) } },
  });
  // Shown at once: there is no Advanced to open.
  await app.waitFor("id:setting-console.listen");
  expect(app.count("id:settings-console-advanced")).toBe(0);
  expect(app.shows("text:Advanced")).toBe(false);
  for (const id of ["console.base_path", "console.session_ttl", "console.static_dir"]) expect(app.shows(`id:setting-${id}`)).toBe(true);
  // One Web Console panel: its head, the sign-in row, then the fields.
  const texts = app.texts();
  const at = ["WEB CONSOLE", "Web Console sign-in", "Set password", "Listen address"].map((text) => texts.indexOf(text));
  expect(at.every((index) => index >= 0)).toBe(true);
  expect(at).toEqual([...at].sort((a, b) => a - b));
  expect(texts.filter((text) => text === "WEB CONSOLE" || text === "WEB CONSOLE SIGN-IN")).toEqual(["WEB CONSOLE"]);
  const row = app.layout("id:console-password")!;
  const field = app.layout("id:setting-console.listen")!;
  expect(row.y + row.height).toBeLessThanOrEqual(field.y);
  // The row still sets the password.
  await app.press("id:console-password-open");
  await app.waitFor("id:console-password-dialog");
});

test("System: the Logs row is the Logging panel's first; there is no System panel", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/system",
    api: {
      "GET /settings/system": { body: { config_path: "/etc/morph/config.yaml", config_revision: "rev-1", config_values: {}, field_states: {} } },
      "GET /settings/auto-update": { body: { auto_update: { enabled: false, channel: "" }, channels: [] } },
    },
  });
  await app.waitFor("id:settings-open-logs");
  await app.waitFor("id:setting-logging.level");
  const texts = app.texts();
  // No card under the section's own name; Logs follows the Logging head, over its fields.
  expect(app.count("id:settings-system >> text:SYSTEM")).toBe(0);
  const at = ["LOGGING", "Logs", "Open the latest runtime log stream.", "Level"].map((text) => texts.indexOf(text));
  expect(at.every((index) => index >= 0)).toBe(true);
  expect(at).toEqual([...at].sort((a, b) => a - b));
  const row = app.layout("id:settings-open-logs")!;
  const field = app.layout("id:setting-logging.level")!;
  expect(row.y + row.height).toBeLessThanOrEqual(field.y);
  // Still the way to the logs.
  await app.press("id:settings-open-logs");
  await app.waitUntil(() => lastURL(app) === "/e/default/logs");
});

test("System keeps the server's settings; language, notifications and Log out are in General", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/system",
    api: {
      "GET /settings/system": { body: { config_path: "/etc/morph/config.yaml", config_revision: "rev-1", config_values: {}, field_states: {} } },
      "GET /settings/auto-update": { body: { auto_update: { enabled: false, channel: "" }, channels: [] } },
    },
  });
  await app.waitFor("id:settings-open-logs");
  expect(app.shows("id:settings-language")).toBe(false);
  expect(app.shows("id:settings-logout")).toBe(false);
  await app.press("id:settings-section-general");
  await app.waitFor("id:settings-language");
  expect(app.shows("id:settings-logout")).toBe(true);
  expect(app.shows("id:settings-app")).toBe(true);
  // The notifications row says its state once, on its button (Enable notifications, Enabled,
  // Blocked, Unavailable): one note under the title, and no line for the state.
  expect(app.shows("id:topic-notifications-enable")).toBe(true);
  expect(app.count("id:topic-notifications-state")).toBe(0);
  expect(["default", "granted", "denied", "unsupported"].reduce((n, state) => n + app.count(`id:topic-notifications-note.${state}`), 0)).toBe(1);
  for (const text of ["Notifications are enabled.", "Notification permission has not been granted."]) expect(app.texts()).not.toContain(text);
});

const GENERAL = "/e/default/settings/general";

test("in a web browser General ends with the App card, over HTTPS or plain HTTP, and search finds it", async () => {
  for (const [origin, hint] of [
    ["https://console.example", "The browser has not offered to install yet."],
    [undefined, "Installing needs HTTPS (or localhost)."],
  ] as const) {
    const { app } = await openConsole({ location: GENERAL, origin });
    await app.waitFor("id:settings-app");
    expect(app.shows("id:settings-general >> id:settings-app")).toBe(true);
    expect(app.texts().some((text) => text.startsWith(hint))).toBe(true);
    // The other General settings stay.
    expect(app.shows("id:settings-language")).toBe(true);
    expect(app.shows("id:settings-logout")).toBe(true);
    await app.type("id:settings-search", "App");
    await app.waitFor("id:settings-search-results");
    await app.waitFor("role:option[App]");
    expect(app.shows("role:option[Approval timeout]")).toBe(true);
  }
});

test("General chooses the voice screen's visual: the vector scope until another is chosen, kept on this device, and search finds it", async () => {
  const { app } = await openConsole({ location: GENERAL });
  await app.waitFor("id:settings-voice-visual");
  expect(app.shows("id:settings-voice-visual >> text:Vector scope")).toBe(true);
  await app.press("id:settings-voice-visual");
  await app.waitFor("text:Oscilloscope");
  await app.press("text:Ridgelines");
  await app.waitFor("id:settings-voice-visual >> text:Ridgelines");
  const saved = app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.voiceVisual").map((call) => (call.data as any)?.value);
  expect(saved).toEqual(["ridgelines"]);
  await app.type("id:settings-search", "Voice screen");
  await app.waitFor("id:settings-search-results");
  await app.waitFor("role:option[Voice screen visual]");
});

test("the desktop and phone apps have no App card in General, and search does not offer it", async () => {
  const shell = { "morph.shell.info": { version: "0.3.80", build: "3080" } };
  const cases: [string, Parameters<typeof openConsole>[0]][] = [
    ["desktop", { runtime: "desktop" }],
    ["desktop over HTTPS", { runtime: "desktop", origin: "https://console.example" }],
    ["Android with its version", { platform: "android", host: shell }],
    ["Android without the native part", { platform: "android" }],
    ["Android tablet", { platform: "android", host: shell, width: 1280, height: 800 }],
  ];
  for (const [name, options] of cases) {
    const { app } = await openConsole({ location: GENERAL, ...options });
    await app.waitFor("id:settings-logout");
    expect(app.shows("id:settings-language")).toBe(true);
    expect([name, app.shows("id:settings-app")]).toEqual([name, false]);
    expect([name, app.shows("text:App")]).toEqual([name, false]);
    expect([name, app.texts().some((text) => text.startsWith("Install this agent as an app"))]).toEqual([name, false]);
    // Search where the page has it at hand (not under a phone's pull-to-reveal list).
    if (options?.platform === "android" && !options.width) continue;
    await app.type("id:settings-search", "App");
    await app.waitFor("id:settings-search-results");
    await app.waitFor("role:option[Approval timeout]");
    expect([name, app.shows("role:option[App]")]).toEqual([name, false]);
  }
});

test("Log out in General is the console's logout: the session ends here too, even when the request fails, and the login page replaces Settings", async () => {
  for (const failed of [false, true]) {
    const expiresAt = new Date(Date.now() + 86400000).toISOString();
    const { app, calls } = await openConsole({
      location: "/e/default/settings/general",
      password: true,
      kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-1", expiresAt, account: "console" }) },
      api: failed ? { "POST /auth/logout": { status: 500, body: { error: "logout failed" } } } : {},
    });
    await app.waitFor("id:settings-logout");
    expect(app.enabled("id:settings-logout")).toBe(true);
    await app.press("id:settings-logout");
    await app.waitFor("id:login-password");
    expect(calls.filter((call) => call.method === "POST" && call.path === "/auth/logout").length).toBe(1);
    const saved = app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as { key?: string })?.key === "mistermorph_console_auth_v1");
    expect((saved.at(-1)?.data as { value?: unknown })?.value).toBe(null);
    const history = app.host.calls().filter((call) => call.name === "morph.history");
    expect(history.at(-1)?.data).toEqual({ op: "replace", url: "/login" });
  }
});

test("search lists matching settings and opens the one chosen", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings",
    api: { ...PERSONA, "GET /settings/console": { body: consoleSettings() } },
  });
  await app.waitFor("id:settings-persona");
  await app.type("id:settings-search", "private ip");
  await app.waitFor("id:settings-search-results");
  await app.waitFor("Deny Private IPs");
  await app.press("role:option[Deny Private IPs]");
  await app.waitFor("id:settings-security");
  await app.waitFor("id:settings-guard-deny_private_ips");
  await app.clear("id:settings-search");
  await app.type("id:settings-search", "zzzz no such setting");
  await app.waitFor("No settings match.");
});

// Settings' search is Topics' and Contacts' field (IndexSearch; its look and metrics are in
// tests/index-search.test.tsx), keeping its own keys: Enter opens the first result, Escape and the
// clear button empty it, and the clear button gives the focus back to the field.
for (const viewport of [
  { name: "desktop", width: 1280, height: 800 },
  { name: "phone", width: 390, height: 844 },
] as const) {
  test(`on a ${viewport.name} the search is the shared index search and keeps Enter, Escape and clear`, async () => {
    const { app } = await openConsole({
      location: "/e/default/settings",
      width: viewport.width,
      height: viewport.height,
      api: { ...PERSONA, "GET /settings/console": { body: consoleSettings() } },
    });
    await app.waitFor("id:settings-search-box");
    await app.waitFor("id:settings-section-security");
    // One field, named by its placeholder, in the shared box, with no clear button while empty.
    expect(app.count("id:settings-search")).toBe(1);
    expect(app.shows("id:settings-search-box >> id:settings-search")).toBe(true);
    expect(app.shows("text:Search settings")).toBe(true);
    expect(app.shows("label:Search settings")).toBe(true);
    expect(app.shows("id:settings-search-clear")).toBe(false);

    // Spaces alone are no search: the sections stay.
    await app.type("id:settings-search", "   ");
    expect(app.shows("id:settings-search-results")).toBe(false);
    expect(app.shows("id:settings-section-security")).toBe(true);
    await app.clear("id:settings-search");

    // Escape empties it while it has the focus and holds text.
    await app.type("id:settings-search", "private ip");
    await app.waitFor("id:settings-search-results");
    expect(app.shows("id:settings-section-security")).toBe(false);
    await app.keyboard.press("escape");
    await app.waitUntil(() => app.value("id:settings-search") === "");
    await app.waitFor("id:settings-section-security");

    // Enter with no match opens nothing (and, as a one-line field does, lets go of the focus).
    await app.type("id:settings-search", "zzzz no such setting");
    await app.waitFor("No settings match.");
    await app.keyboard.press("enter");
    expect(app.shows("id:settings-security")).toBe(false);
    expect(app.shows("No settings match.")).toBe(true);
    await app.keyboard.press("q");
    expect(app.value("id:settings-search")).toBe("zzzz no such setting");

    // The clear button (named as before) empties the field and gives it the focus back.
    expect(app.shows("label:Clear filter")).toBe(true);
    await app.press("id:settings-search-clear");
    await app.waitUntil(() => app.value("id:settings-search") === "");
    await app.waitFor("id:settings-search-results", { state: "gone" });
    await app.waitFor("id:settings-section-security");
    await app.keyboard.press("p");
    await app.waitUntil(() => app.value("id:settings-search") === "p");

    // Enter opens the first result.
    await app.clear("id:settings-search");
    await app.type("id:settings-search", "private ip");
    await app.waitFor("role:option[Deny Private IPs]");
    await app.keyboard.press("enter");
    await app.waitFor("id:settings-security");
    await app.waitFor("id:settings-guard-deny_private_ips");
  });
}

test("a save that needs a restart shows the banner, and Restart now restarts", async () => {
  let restarted = false;
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings() },
      "PUT /settings/console": { body: { ...consoleSettings(), apply_mode: "process_restart" } },
      "POST /system/restart": () => {
        restarted = true;
        return { body: {} };
      },
    },
  });
  await app.waitFor("id:settings-channel-telegram");
  await app.press("id:settings-channel-telegram");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("id:settings-restart-banner");
  // The banner is on the page, behind the channel's drawer.
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-pane", { state: "gone" });
  await app.press("id:settings-restart-now");
  await app.waitUntil(() => restarted);
  // When the console answers again, the banner goes and the section loads again.
  await app.waitFor("id:settings-restart-banner", { state: "gone", timeout: 8000 });
});

test("a restart refused while tasks run offers Restart anyway", async () => {
  const forced: boolean[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings() },
      "PUT /settings/console": { body: { ...consoleSettings(), apply_mode: "runtime_restart" } },
      "POST /system/restart": (request) => {
        forced.push(request.json?.force === true);
        return request.json?.force ? { body: {} } : { status: 409, body: { error: "tasks running" } };
      },
    },
  });
  await app.waitFor("id:settings-channel-telegram");
  await app.press("id:settings-channel-telegram");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.press("id:settings-save-bar-save");
  // The banner is on the page, behind the channel's drawer.
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-pane", { state: "gone" });
  await app.press("id:settings-restart-now");
  await app.waitFor("id:settings-restart-anyway");
  await app.press("id:settings-restart-anyway");
  await app.waitUntil(() => forced.length === 2);
  expect(forced).toEqual([false, true]);
});

test("on a phone the sections come first, then a section with a back button", async () => {
  const { app } = await openConsole({ location: "/e/default/settings", width: 420, height: 800, api: PERSONA });
  await app.waitFor("id:settings-index");
  expect(app.shows("id:settings-persona")).toBe(false);
  await app.press("id:settings-section-persona");
  await app.waitFor("id:settings-persona");
  // The section slides in over the sections, which go once the slide has ended; back, the reverse.
  await app.waitFor("id:settings-index", { state: "gone" });
  await app.press("id:settings-back");
  await app.waitFor("id:settings-index");
  await app.waitFor("id:settings-persona", { state: "gone" });
});

// The row that only said where the config is kept is gone; the forms that edit the config stay.
for (const configPath of ["/home/u/.morph/agent.db#config.yaml", "/etc/morph/config.yaml"]) {
  test(`System: no row about where the config is kept (${configPath.endsWith("#config.yaml") ? "agent.db" : "--config file"}); Logs and the config forms stay`, async () => {
    const { app } = await openConsole({
      location: "/e/default/settings/system",
      api: {
        "GET /settings/system": {
          body: { config_path: configPath, config_revision: "rev-1", config_values: { "logging.format": "json" }, field_states: {} },
        },
        "GET /settings/auto-update": { body: { auto_update: { enabled: false, channel: "" }, channels: [] } },
      },
    });
    await app.waitFor("id:settings-open-logs");
    await app.waitFor("id:setting-logging.level");
    expect(app.count("id:settings-config-store")).toBe(0);
    const texts = app.texts().join("\n");
    for (const gone of ["Kept in agent.db", "morph config export", "The file named with --config", configPath, "agent.db"]) {
      expect(texts.includes(gone)).toBe(false);
    }
    // The card starts with Logs; the config groups are still forms.
    expect(app.shows("text:Logs")).toBe(true);
    expect(app.shows("id:setting-logging.format")).toBe(true);
  });
}

test("System: Advanced is a rounded bar that still opens and closes its config groups", async () => {
  // The bar is a box of the cards' radius, like the cards above it (a headless test reads no
  // radius back from a view: the class the bar is built from is checked).
  for (const part of CARD_CORNERS.split(" ")) expect(BOX_FOLD_BAR_CLASS.split(" ")).toContain(part);
  for (const part of ["border", "border-line-soft", "bg-card", "min-h-[54px]", "px-5"]) expect(BOX_FOLD_BAR_CLASS.split(" ")).toContain(part);

  const { app } = await openConsole({
    location: "/e/default/settings/system",
    api: {
      "GET /settings/system": { body: { config_path: "", config_revision: "rev-1", config_values: {}, field_states: {} } },
      "GET /settings/auto-update": { body: { auto_update: { enabled: false, channel: "" }, channels: [] } },
    },
  });
  await app.waitFor("id:settings-system-advanced");
  expect(app.shows("role:button[Advanced settings]")).toBe(true);
  expect(app.shows("id:setting-logging.file.dir")).toBe(false);
  await app.press("role:button[Advanced settings]");
  await app.waitFor("id:setting-logging.file.dir");
  await app.press("id:settings-system-advanced");
  await app.waitFor("id:setting-logging.file.dir", { state: "gone" });
});

test("Channels: WeCom memory requires a separate click on the current private binding", async () => {
  let enabled = false;
  const posted: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings({
        managed_runtimes: ["wecom"], config_values: { "wecom.confirmed_owner": true, "wecom.hands_free": true },
        field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
      }) },
      "GET /settings/wecom": () => ({ body: {
        connection: "ready", bound: true, confirmed_owner: true, hands_free: true, hands_free_mac: false, hands_free_files: false,
        delayed_delivery: false, owner_access: { workspace: "", commands: false, peers: [] },
        memory: { bot: "robot", user: "private-user", organization: "org", enabled, revision: enabled ? "second" : "first" },
      } }),
      "POST /settings/wecom": (request) => {
        posted.push(request.json);
        enabled = request.json.action === "enable_memory";
        return { body: { ok: true } };
      },
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
  const toggle = "id:settings-wecom-memory-switch";
  await app.waitFor(toggle);
  expect(app.texts().some((text) => text.startsWith("This switch saves automatically."))).toBe(true);
  // Check drawn text, not just a press target or its accessible name.
  for (const label of ["Clear conversation", "Revoke pairing"]) {
    expect(app.texts()).toContain(label);
    expect(app.shows(`label:${label}`)).toBe(true);
  }
  expect(posted.length).toBe(0);
  await app.press(toggle);
  await app.waitUntil(() => posted.length === 1 && app.enabled(toggle));
  expect(posted[0]).toEqual({ action: "enable_memory", memory_revision: "first" });
  expect(app.texts()).toContain("Clear conversation");
  expect(app.texts()).toContain("Revoke pairing");
  expect(app.shows("id:settings-save-bar")).toBe(false);
  await app.press(toggle);
  await app.waitUntil(() => posted.length === 2);
  expect(posted[1]).toEqual({ action: "disable_memory", memory_revision: "second" });
});

test("WeCom persistent access discloses delayed actions, survives reconnect and allows offline revocation", async () => {
  let full = false;
  let connection = "ready";
  const posted: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings({
        managed_runtimes: ["wecom"], config_values: { "wecom.confirmed_owner": true, "wecom.hands_free": true },
        field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
      }) },
      "GET /settings/wecom": () => ({ body: {
        connection, bound: true, confirmed_owner: true, hands_free: true, hands_free_mac: false, hands_free_files: false,
        delayed_delivery: false, owner_access: connection === "disabled" ? undefined : { workspace: "", commands: false, peers: [] },
        memory: { bot: "robot", user: "private-user", organization: "org", enabled: true, revision: "memory" },
        persistent_console: { enabled: full, revision: full ? connection : "inactive", paused: connection === "disabled" },
      } }),
      "POST /settings/wecom": (request) => {
        posted.push(request.json);
        full = request.json.action === "enable_persistent_console";
        return { body: { ok: true } };
      },
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
  const toggle = "id:settings-wecom-console-switch";
  await app.waitFor(toggle);
  for (const phrase of ["No WeCom confirmation", "run commands, publish posts or schedule jobs", "before pairing or enabling access", "survives reconnects and Morph restarts"]) {
    expect(app.texts().some((text) => text.includes(phrase))).toBe(true);
  }
  expect(posted.length).toBe(0);
  await app.press(toggle);
  await app.waitUntil(() => posted.length === 1 && app.enabled(toggle));
  expect(posted[0]).toEqual({ action: "enable_persistent_console", console_revision: "inactive" });
  expect(app.texts().some((text) => text.includes("Full Console access is on"))).toBe(true);
  expect(app.shows("id:settings-wecom-owner-active")).toBe(false);
  expect(app.texts().some((text) => text.includes("They cannot run Mac actions"))).toBe(false);
  expect(app.shows("id:settings-save-bar")).toBe(false);
  expect(app.enabled("id:settings-wecom-memory-switch")).toBe(false);
  expect(app.texts().some((text) => text.includes("delayed messages without a send time"))).toBe(true);
  connection = "reconnecting";
  await app.waitFor("text:Reconnecting");
  expect(app.enabled(toggle)).toBe(true);
  expect(posted.length).toBe(1);
  await app.press(toggle);
  await app.waitUntil(() => posted.length === 2);
  expect(posted[1]).toEqual({ action: "disable_console", console_revision: "reconnecting" });
  full = true;
  connection = "disabled";
  await app.waitUntil(() => app.texts().some((text) => text.includes("Full access is paused")));
  expect(app.texts().some((text) => text.includes("delayed messages without a send time"))).toBe(true);
  expect(app.texts().some((text) => text.includes("Full Console access is on"))).toBe(false);
  expect(app.enabled(toggle)).toBe(true);
  await app.press(toggle);
  await app.waitUntil(() => posted.length === 3);
  expect(posted[2]).toEqual({ action: "disable_console", console_revision: "disabled" });
});
