// Settings sections: tools, channels, security, models, search, the restart banner, phones.
import { expect, test } from "nsh/test";
import { type ApiHandler, openConsole } from "./harness";
import { CARD_CORNERS } from "../components/corners";
import { BOX_FOLD_BAR_CLASS } from "../components/settings-page/parts";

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

test("the sections are grouped: the agent's, the server's, then this device's", async () => {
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
    "Tools",
    "SKILLs & MCP",
    "Automation",
    "SERVER",
    "Status",
    "Channels",
    "Security",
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

test("the App JS VM card is in Status, the section whose id is `runtime`, and not in System", async () => {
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
    // The index names the `runtime` section "Status"; the card is in its panel.
    expect(app.shows("id:settings-section-runtime >> text:Status")).toBe(true);
    await app.press("id:settings-section-runtime");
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
