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
    managed_runtimes: ["wecom"],
    guard: { enabled: true, network: { url_fetch: { allowed_url_prefixes: ["https://"] } } },
    secret_fields: {},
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

const WECOM_SET_UP = { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } };

test("Channels: tiles by state; a channel's pane edits its draft, and Save sends one request", async () => {
  let body: any = null;
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": { body: consoleSettings({ field_states: WECOM_SET_UP }) },
      "GET /settings/wecom": { body: { connection: "disabled" } },
      "PUT /settings/console": (request) => {
        body = request.json;
        return { body: consoleSettings({ managed_runtimes: [], field_states: WECOM_SET_UP, config_values: { "wecom.confirmed_chat": true } }) };
      },
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  // WeCom has its bot: configured, and running in the console.
  await app.waitFor("text:/^configured$/i");
  expect(app.shows("id:settings-channel-wecom-running")).toBe(true);
  await app.press("id:settings-channel-wecom");
  await app.waitFor("id:settings-channel-pane");
  await app.waitFor("id:setting-wecom.confirmed_chat-switch");
  await app.press("id:setting-wecom.confirmed_chat-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.waitFor("id:settings-save-bar");
  // Closing the pane keeps the draft.
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-pane", { state: "gone" });
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => body !== null);
  expect(body.config_changes).toEqual({ "wecom.confirmed_chat": true });
  expect(body.managed_runtimes).toEqual([]);
  await app.waitFor("id:settings-save-bar", { state: "gone" });
});

test("Channels: WeCom's Run in Console switch alone saves, survives reload and can be turned off", async () => {
  let runtimes = ["plugin:discord"];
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
    await app.waitFor("id:settings-channel-wecom");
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
    { config_revision: "rev-1", managed_runtimes: ["wecom", "plugin:discord"] },
    { config_revision: "rev-1", managed_runtimes: ["plugin:discord"] },
  ]);
});

test("Channels: WeCom confirmed chat saves and reflects active runtime status", async () => {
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
      "GET /settings/wecom": () => ({ body: { connection: "unpaired", confirmed_chat: active } }),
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
  expect(app.shows("id:settings-wecom-chat-active")).toBe(false);
  await app.press("id:setting-wecom.confirmed_chat-switch");
  await app.waitFor("id:settings-save-bar");
  expect(app.shows("id:settings-wecom-chat-active")).toBe(false);
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved.config_changes).toEqual({ "wecom.confirmed_chat": true });
  await app.waitFor("id:settings-wecom-chat-active");
  await app.waitFor("id:settings-wecom-pair");
});

test("Channels: closing the WeCom pane keeps its draft and saves enable with restrictive config in one request", async () => {
  let runtimes = ["plugin:discord"];
  let confirmedChat = false;
  let failNextSave = true;
  const writes: any[] = [];
  let wecomPolls = 0;
  const settings = () => consoleSettings({
    config_revision: "rev-1",
    managed_runtimes: runtimes,
    config_values: { "wecom.confirmed_chat": confirmedChat },
    field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
  });
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api: {
      "GET /settings/console": () => ({ body: settings() }),
      "GET /settings/wecom": () => {
        wecomPolls += 1;
        return { body: { connection: "disabled", confirmed_chat: confirmedChat } };
      },
      "PUT /settings/console": (request) => {
        writes.push(request.json);
        if (failNextSave) {
          failNextSave = false;
          return { status: 503, body: { error: "WeCom secret store unavailable" } };
        }
        runtimes = request.json.managed_runtimes ?? runtimes;
        confirmedChat = request.json.config_changes?.["wecom.confirmed_chat"] ?? confirmedChat;
        return { body: settings() };
      },
    },
  });
  await app.waitFor("id:settings-channel-wecom");
  expect(wecomPolls).toBe(0);
  expect(app.shows("id:settings-channel-wecom-running")).toBe(false);

  await app.press("id:settings-channel-wecom");
  await app.waitFor("id:setting-wecom.confirmed_chat-switch");
  await app.waitUntil(() => wecomPolls >= 1);
  await app.press("id:setting-wecom.confirmed_chat-switch");
  await app.press("id:settings-channel-run-in-console-switch");
  await app.waitFor("id:settings-save-bar");

  // Closing the pane keeps the wecom.* draft registered and stops status polling.
  await app.press("id:settings-channel-close");
  await app.waitFor("id:settings-channel-pane", { state: "gone" });
  expect(app.shows("id:settings-save-bar")).toBe(true);

  // A 503 on the single merged request commits neither managed_runtimes nor config_changes.
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => writes.length === 1);
  expect(writes[0]).toEqual({
    config_revision: "rev-1",
    managed_runtimes: ["wecom", "plugin:discord"],
    config_changes: { "wecom.confirmed_chat": true },
    reset: [],
  });
  expect(runtimes).toEqual(["plugin:discord"]);
  expect(confirmedChat).toBe(false);
  expect(app.shows("id:settings-save-bar")).toBe(true);

  // Retrying commits both in one version-stamped request.
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => writes.length === 2);
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  expect(writes[1]).toEqual({
    config_revision: "rev-1",
    managed_runtimes: ["wecom", "plugin:discord"],
    config_changes: { "wecom.confirmed_chat": true },
    reset: [],
  });
  expect(app.shows("id:settings-channel-wecom-running")).toBe(true);
});

async function openWeComPane(status: () => any, post?: ApiHandler) {
  const api: Record<string, ApiHandler> = {
    "GET /settings/console": { body: consoleSettings({
      managed_runtimes: ["wecom"],
      field_states: { "wecom.bot_id": { configured: true }, "wecom.bot_secret": { configured: true } },
    }) },
    "GET /settings/wecom": () => status(),
  };
  if (post) api["POST /settings/wecom"] = post;
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    api,
  });
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
  await app.waitFor("id:setting-wecom.confirmed_chat-switch");
  expect(app.shows("id:setting-wecom.confirmed_owner-switch")).toBe(false);
  return app;
}

test("Channels: WeCom pairing shows the /pair steps, checks the pasted code and binds only on confirmation", async () => {
  const posted: any[] = [];
  const candidate = { id: "c", bot: "robot", organization: "org", user: "one" };
  let state: any = { connection: "unpaired", delayed_delivery: true };
  const app = await openWeComPane(() => ({ body: state }), (request) => {
    posted.push(request.json);
    if (request.json.action === "pair_code") {
      if (request.json.code !== "ABCD-EFGH") return { status: 409, body: { error: "WeCom control unavailable" } };
      state = { ...state, connection: "awaiting_confirmation", candidate };
      return { body: { ok: true, candidate } };
    }
    if (request.json.action === "pair_cancel") state = { connection: "unpaired", delayed_delivery: true };
    if (request.json.action === "confirm") state = { connection: "ready", bound: true, owner: { bot: "robot", organization: "org", user: "one" } };
    return { body: { ok: true } };
  });
  // The instructions are there without asking for them: nothing in the Console creates a code.
  await app.waitFor("id:settings-wecom-pair");
  expect(posted).toEqual([]);
  for (const text of [
    "1. In WeCom, open a private chat with the bot and send /pair as a message on its own.",
    "2. The bot replies in that chat with a one-time code, valid for five minutes.",
    "3. Enter the code here, then confirm the account shown.",
    "Pairing makes that WeCom account the owner: it can chat with the agent, run its tools in the configured workspace, approve actions, and receive reminders and proactive messages.",
    "Only enter a code you received yourself, in your own WeCom chat. Never enter a code someone else gave you: that would make them the owner.",
  ]) {
    expect(app.texts()).toContain(text);
  }
  expect(app.texts()).not.toContain("Create pairing code");
  expect(app.shows("id:settings-wecom-confirm")).toBe(false);
  expect(app.enabled("id:settings-wecom-pair-check")).toBe(false);

  // A refused code says why it may have failed, and names no one.
  await app.type("id:settings-wecom-pair-code", "WRONG");
  await app.press("id:settings-wecom-pair-check");
  await app.waitFor("id:settings-wecom-error");
  expect(app.texts()).toContain("That code was not accepted. It may be mistyped, expired or already used. After five wrong tries, send /pair again.");
  expect(posted).toEqual([{ action: "pair_code", code: "WRONG" }]);
  expect(app.shows("id:settings-wecom-confirm")).toBe(false);

  // The right code only names the candidate. "This is not me" drops it.
  await app.clear("id:settings-wecom-pair-code");
  await app.type("id:settings-wecom-pair-code", "ABCD-EFGH");
  await app.press("id:settings-wecom-pair-check");
  await app.waitFor("id:settings-wecom-confirm");
  expect(app.shows("id:settings-wecom-pair")).toBe(false);
  expect(app.shows("id:settings-wecom-error")).toBe(false);
  expect(app.texts()).toContain("Confirm this owner");
  expect(app.texts()).toContain("one");
  expect(app.shows("id:settings-wecom-confirm-access")).toBe(true);
  await app.press("id:settings-wecom-pair-cancel");
  await app.waitFor("id:settings-wecom-pair");
  expect(app.shows("id:settings-wecom-confirm")).toBe(false);
  expect(app.value("id:settings-wecom-pair-code")).toBe("");

  await app.type("id:settings-wecom-pair-code", "ABCD-EFGH");
  await app.press("id:settings-wecom-pair-check");
  await app.waitFor("id:settings-wecom-confirm");
  expect(app.enabled("id:settings-wecom-confirm")).toBe(true);
  await app.press("id:settings-wecom-confirm");
  await app.waitFor("id:settings-wecom-owner");
  expect(posted.slice(1)).toEqual([
    { action: "pair_code", code: "ABCD-EFGH" },
    { action: "pair_cancel" },
    { action: "pair_code", code: "ABCD-EFGH" },
    { action: "confirm", candidate },
  ]);
  // Bound: who the owner is, and the way to revoke it. No pairing form.
  expect(app.texts()).toContain("Paired owner");
  expect(app.shows("id:settings-wecom-owner-user")).toBe(true);
  expect(app.shows("id:settings-wecom-unpair")).toBe(true);
  expect(app.shows("id:settings-wecom-pair")).toBe(false);
});

test("Channels: WeCom pairing in confirmed chat states the narrower access", async () => {
  const app = await openWeComPane(() => ({ body: { connection: "unpaired", confirmed_chat: true } }));
  await app.waitFor("id:settings-wecom-pair");
  expect(app.texts()).toContain("Pairing makes that WeCom account the owner of a text-only chat with the agent: no tools, reminders or proactive messages.");
});

test("Channels: WeCom draws the action labels, including approvals, resend confirmation, reconnect, and error state", async () => {
  let offline = false;
  const app = await openWeComPane(() => offline ? { status: 503, body: { error: "offline" } } : { body: {
    connection: "ready", bound: true, delayed_delivery: true, job_target: "wecom:owner",
    approvals: [{ id: "a", tool: "example", summary: "Review request" }],
    tasks: [
      { id: "a", state: "running" },
      { id: "b", state: "completed", resend: { final: "r", destination: "owner", part: 1 } },
    ],
  } });
  await app.waitFor("id:settings-wecom-unpair");
  for (const label of ["Approve action", "Deny action", "Send this job’s reminders to my WeCom", "Stop task", "Review resend", "Clear conversation", "Revoke pairing"]) {
    expect(app.texts()).toContain(label);
  }
  await app.press("Review resend");
  await app.waitFor("text:Confirm one resend");
  expect(app.texts()).toContain("Cancel");

  offline = true;
  await app.waitFor("id:settings-wecom-error", { timeout: 5500 });
  expect(app.shows("id:settings-wecom-pair")).toBe(false);

  const displaced = await openWeComPane(() => ({ body: { connection: "displaced", delayed_delivery: false } }));
  await displaced.waitFor("text:Reconnect");
  expect(displaced.texts()).toContain("Reconnect");

  // The built-in plugin that holds the socket is off or did not start: the pane says so, and the
  // owner can ask for another try.
  const unavailable = await openWeComPane(() => ({ body: { connection: "transport_unavailable", delayed_delivery: false } }));
  await unavailable.waitFor("text:Reconnect");
  expect(unavailable.texts().join("\n")).toContain("Not connected: the built-in WeCom plugin is off or could not start");

  const ready = await openWeComPane(() => ({ body: { connection: "ready", bound: true, delayed_delivery: true } }));
  await ready.waitFor("id:settings-wecom-unpair");
  expect(ready.texts()).not.toContain("Reconnect");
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
  await app.press("id:settings-profile-pane-menu");
  await app.press("role:menuitem[Delete profile]");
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

{
  const width = 1000;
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
    // The event's card sits 12pt in from the window's right edge (the Contacts panel's gap).
    expect(Math.abs(pane.x + pane.width - (width - 12 - 1))).toBeLessThan(1);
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

test("General chooses the composer's mode under Chat mode: a row, a popup with two cards, the choice kept on this device, and search finds it", async () => {
  const { app } = await openConsole({ location: GENERAL });
  await app.waitFor("id:settings-composer-mode-row");
  // Directly under the Chat mode row, above the theme's.
  const top = (id: string) => app.layout(`id:${id}`)!.y;
  expect(top("settings-chat-mode") < top("settings-composer-mode")).toBe(true);
  expect(top("settings-composer-mode") < top("settings-theme")).toBe(true);
  // The row: the setting's name, the current mode and its line. Text until Voice is chosen.
  expect(app.shows("id:settings-composer-mode-row >> text:Composer mode")).toBe(true);
  expect(app.shows("id:settings-composer-mode-row >> text:/^Text$/")).toBe(true);
  expect(app.shows("id:settings-composer-mode-row >> text:Type your message.")).toBe(true);
  expect(app.accessibility("id:settings-composer-mode-row")).toMatchObject({ role: "button", name: "Composer mode, Text" });
  expect(app.count("id:settings-composer-mode-option-voice")).toBe(0);

  // The popup: two radio cards, both always there, the chosen one selected.
  await app.press("id:settings-composer-mode-row");
  await app.waitFor("id:settings-composer-mode-option-voice");
  expect(app.accessibility("id:settings-composer-mode-cards")).toMatchObject({ role: "radiogroup", name: "Composer mode" });
  expect(app.accessibility("id:settings-composer-mode-option-text")).toMatchObject({ role: "radio", name: "Text", description: "Type your message.", selected: true });
  expect(app.accessibility("id:settings-composer-mode-option-voice")).toMatchObject({
    role: "radio",
    name: "Voice",
    description: "Speak first, then check the words and send. Needs a transcription model.",
    selected: false,
  });
  // A choice applies at once, the popup still open, and is saved under the mode's own key.
  await app.press("id:settings-composer-mode-option-voice");
  await app.waitUntil(() => app.accessibility("id:settings-composer-mode-option-voice")?.selected === true);
  expect(app.accessibility("id:settings-composer-mode-option-text")?.selected).toBe(false);
  const saved = () => app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.composerMode").map((call) => (call.data as any)?.value);
  expect(saved()).toEqual(["voice"]);
  await app.press("id:settings-composer-modes >> label:Close");
  await app.waitFor("id:settings-composer-modes", { state: "gone" });
  expect(app.shows("id:settings-composer-mode-row >> text:/^Voice$/")).toBe(true);
  expect(app.accessibility("id:settings-composer-mode-row")?.name).toBe("Composer mode, Voice");
  // The chat's mode is another setting, and is as it was.
  expect(app.shows("id:settings-chat-mode >> text:Topics")).toBe(true);
  expect(app.host.calls().some((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.chatMode")).toBe(false);

  await app.type("id:settings-search", "Composer");
  await app.waitFor("id:settings-search-results");
  await app.waitFor("role:option[Composer mode]");
});

test("the composer's mode shows both cards where there is no voice input at all, and in every language's words", async () => {
  // No transcription route, no recorder: the cards are the same, and Voice can still be chosen.
  const { app } = await openConsole({ location: GENERAL, kv: { "quail-language": "zh" }, api: { "GET /proxy:/voice/transcribe": { body: { available: false } } } });
  await app.waitFor("id:settings-composer-mode-row");
  expect(app.shows("id:settings-composer-mode-row >> text:输入框模式")).toBe(true);
  await app.press("id:settings-composer-mode-row");
  await app.waitFor("id:settings-composer-mode-option-voice");
  expect(app.accessibility("id:settings-composer-mode-option-text")).toMatchObject({ name: "文字", description: "打字输入消息。" });
  expect(app.accessibility("id:settings-composer-mode-option-voice")).toMatchObject({ name: "语音", description: "先说话，确认文字后再发送。需要配置转写模型。", disabled: false });
  await app.press("id:settings-composer-mode-option-voice");
  await app.waitUntil(() => app.accessibility("id:settings-composer-mode-option-voice")?.selected === true);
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
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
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
  await app.waitFor("id:settings-channel-wecom");
  await app.press("id:settings-channel-wecom");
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
