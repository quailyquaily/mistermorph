import { expect, test } from "nsh/test";
import { type ApiHandler, openConsole } from "./harness";

const PERSONA: Record<string, ApiHandler> = {
  "GET /proxy:/persona/identity": {
    body: { exists: true, identity: { name: "Morph", name_alts: [], creature: "", vibe: "", emoji: "", soul: "# Soul", extra: {} } },
  },
  "GET /proxy/download:/persona/profile_image": { status: 404, body: { error: "not found" } },
};

function remoteControlPayload(overrides: Record<string, unknown> = {}) {
  return {
    config_revision: "rev-1",
    managed_runtimes: [],
    telegram: {},
    slack: {},
    discord: {},
    guard: { enabled: true, network: { url_fetch: { allowed_url_prefixes: ["https://"] } } },
    secret_fields: {},
    env_managed: {},
    config_values: {
      "server.auth_token": "",
      "server.relay.enabled": false,
      "server.relay.url": "",
      "server.relay.token": "",
      "server.relay.endpoint_id": "",
    },
    field_states: {
      "server.auth_token": { configured: true, sensitive: true, editable: true, apply_mode: "runtime_restart" },
      "server.relay.enabled": { editable: true, apply_mode: "runtime_restart" },
      "server.relay.url": { editable: true, apply_mode: "runtime_restart" },
      "server.relay.token": { configured: false, sensitive: true, editable: true, apply_mode: "runtime_restart" },
      "server.relay.endpoint_id": { editable: true, apply_mode: "runtime_restart" },
    },
    relay_status: {
      enabled: false,
      state: "disabled",
      endpoint_id: "inst_0123456789abcdef0123456789abcdef",
      instance_id: "inst_0123456789abcdef0123456789abcdef",
      endpoint_url: "",
      error: "",
    },
    endpoints: [],
    auth_profiles: [],
    ...overrides,
  };
}

test("Remote Control: enable relay tunnel, poll connecting -> connected, and copy external runtime URL", async () => {
  let savedBody: any = null;
  let statusPolls = 0;
  const relayedURL = "https://relay.example.com/e/inst_0123456789abcdef0123456789abcdef/runtime";

  const { app } = await openConsole({
    location: "/e/default/settings/console",
    api: {
      ...PERSONA,
      "GET /settings/console": { body: remoteControlPayload() },
      "PUT /settings/console": (request) => {
        savedBody = request.json;
        return {
          body: remoteControlPayload({
            config_revision: "rev-2",
            apply_mode: "runtime_restart",
            config_values: {
              "server.auth_token": "",
              "server.relay.enabled": true,
              "server.relay.url": "https://relay.example.com",
              "server.relay.token": "",
              "server.relay.endpoint_id": "",
            },
            field_states: {
              "server.auth_token": { configured: true, sensitive: true, editable: true, apply_mode: "runtime_restart" },
              "server.relay.enabled": { explicit: true, editable: true, apply_mode: "runtime_restart" },
              "server.relay.url": { explicit: true, editable: true, apply_mode: "runtime_restart" },
              "server.relay.token": { configured: true, sensitive: true, editable: true, apply_mode: "runtime_restart" },
              "server.relay.endpoint_id": { editable: true, apply_mode: "runtime_restart" },
            },
            relay_status: {
              enabled: true,
              state: "connecting",
              endpoint_id: "inst_0123456789abcdef0123456789abcdef",
              instance_id: "inst_0123456789abcdef0123456789abcdef",
              endpoint_url: relayedURL,
              error: "",
            },
          }),
        };
      },
      "GET /settings/console/relay-status": () => {
        statusPolls += 1;
        return {
          body: {
            enabled: true,
            state: "connected",
            endpoint_id: "inst_0123456789abcdef0123456789abcdef",
            instance_id: "inst_0123456789abcdef0123456789abcdef",
            endpoint_url: relayedURL,
            error: "",
          },
        };
      },
    },
  });

  await app.waitFor("id:setting-server.relay.enabled-switch");
  expect(app.shows("id:console-relay-status")).toBe(false);

  await app.press("id:setting-server.relay.enabled-switch");
  await app.type("id:setting-server.relay.url-input", "https://relay.example.com");
  await app.type("id:setting-server.relay.token-input", "relay-reg-secret");

  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => savedBody !== null);
  expect(savedBody.config_changes).toEqual({
    "server.relay.enabled": true,
    "server.relay.url": "https://relay.example.com",
    "server.relay.token": "relay-reg-secret",
  });

  await app.waitFor("id:console-relay-status");
  await app.waitUntil(() => statusPolls >= 1 && app.texts().includes("Connected"));
  expect(app.texts()).toContain(relayedURL);
  expect(app.texts()).toContain("Copy");
  expect(app.texts()).not.toContain("Copied");

  await app.press("id:console-relay-copy-url");
  await app.waitUntil(() => app.texts().includes("Copied"));
});

test("Remote Control: relay tunnel error is displayed when incoming access token is missing", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/console",
    api: {
      ...PERSONA,
      "GET /settings/console": {
        body: remoteControlPayload({
          config_values: {
            "server.auth_token": "",
            "server.relay.enabled": true,
            "server.relay.url": "https://relay.example.com",
            "server.relay.token": "",
            "server.relay.endpoint_id": "home-mac",
          },
          relay_status: {
            enabled: true,
            state: "error",
            endpoint_id: "home-mac",
            instance_id: "inst_0123456789abcdef0123456789abcdef",
            endpoint_url: "https://relay.example.com/e/home-mac/runtime",
            error: "Incoming access token (server.auth_token) is required before enabling the relay tunnel",
          },
        }),
      },
    },
  });

  await app.waitFor("id:console-relay-error");
  expect(app.texts()).toContain("Error");
  expect(app.texts().some((text) => text.includes("server.auth_token"))).toBe(true);
});

test("Remote Control: a settled tunnel is still read, so a recovery and a later drop both show", async () => {
  const relayedURL = "https://relay.example.com/e/home-mac/runtime";
  const live = (state: string, error = "") => ({
    enabled: true,
    state,
    endpoint_id: "home-mac",
    instance_id: "inst_0123456789abcdef0123456789abcdef",
    endpoint_url: relayedURL,
    error,
  });
  let current = live("error", "relay rejected connection (HTTP 401): unauthorized");
  let statusPolls = 0;

  const { app } = await openConsole({
    location: "/e/default/settings/console",
    clock: true,
    api: {
      ...PERSONA,
      "GET /settings/console": {
        body: remoteControlPayload({
          config_values: {
            "server.auth_token": "",
            "server.relay.enabled": true,
            "server.relay.url": "https://relay.example.com",
            "server.relay.token": "",
            "server.relay.endpoint_id": "home-mac",
          },
          relay_status: current,
        }),
      },
      "GET /settings/console/relay-status": () => {
        statusPolls += 1;
        return { body: current };
      },
    },
  });

  // An error is not the end: the tunnel retries by itself, so the page keeps reading its state.
  await app.waitFor("id:console-relay-error");
  expect(app.texts().some((text) => text.includes("HTTP 401"))).toBe(true);
  expect(statusPolls).toBe(0);

  current = live("connected");
  await app.clock!.runFor(5100);
  await app.waitUntil(() => app.texts().includes("Connected"));
  expect(statusPolls).toBe(1);
  expect(app.shows("id:console-relay-error")).toBe(false);

  // Connected is not the end either: the relay going away shows without a reload.
  current = live("error", "connection closed");
  await app.clock!.runFor(5100);
  await app.waitUntil(() => app.texts().includes("connection closed"));
  expect(app.texts()).toContain("Error");

  // Reconnecting is read quickly, as right after a save.
  current = live("connecting", "connection closed");
  await app.clock!.runFor(5100);
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("Connecting")));
  const before = statusPolls;
  current = live("connected");
  await app.clock!.runFor(1600);
  await app.waitUntil(() => app.texts().includes("Connected"));
  expect(statusPolls).toBe(before + 1);
});

test("Remote Control: a disabled tunnel is not polled", async () => {
  let statusPolls = 0;
  const { app } = await openConsole({
    location: "/e/default/settings/console",
    clock: true,
    api: {
      ...PERSONA,
      "GET /settings/console": { body: remoteControlPayload() },
      "GET /settings/console/relay-status": () => {
        statusPolls += 1;
        return { body: remoteControlPayload().relay_status };
      },
    },
  });
  await app.waitFor("id:setting-server.relay.enabled-switch");
  await app.clock!.runFor(12000);
  expect(statusPolls).toBe(0);
});
