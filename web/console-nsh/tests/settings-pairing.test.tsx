// Settings > Remote Control E2EE pairing panel (ConsolePairingPanel.tsx), paired devices in
// ConsoleDevicesPanel, and mobile QR/link pairing over WebCrypto morph-relay-e2e/v1.
import { expect, test } from "nsh/test";
import { buildPairingURI } from "../lib/core/relayE2E.js";
import { type ApiHandler, loginProbe, MOBILE_SERVER_KEY, openConsole } from "./harness";

const CODE_A = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA";
const CODE_B = "EEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEE";
const PAIRING_URI_A =
  buildPairingURI({
    relayURL: "wss://relay.example.com",
    connectCode: CODE_A,
    lanTargets: ["ws://192.168.1.20:23019"] as any,
  }) || "";
const PAIRING_URI_B =
  buildPairingURI({
    relayURL: "wss://relay.example.com",
    connectCode: CODE_B,
    lanTargets: ["ws://192.168.1.20:23019"] as any,
  }) || "";

const PERSONA: Record<string, ApiHandler> = {
  "GET /proxy:/persona/identity": {
    body: { exists: true, identity: { name: "Morph", name_alts: [], creature: "", vibe: "", emoji: "", soul: "# Soul", extra: {} } },
  },
  "GET /proxy/download:/persona/profile_image": { status: 404, body: { error: "not found" } },
};

interface PairingStatusFixture {
  enabled: boolean;
  state: string;
  lan_direct: boolean;
  lan_port: number;
  lan_hosts: string[];
  tailnet_hosts: string[];
  relay_enabled: boolean;
  relay_url: string;
  relay_state: string;
  active_sessions: number;
  pairing_uri: string;
  error: string;
}

function defaultPairingStatus(): PairingStatusFixture {
  return {
    enabled: false,
    state: "disabled",
    lan_direct: true,
    lan_port: 23019,
    lan_hosts: [],
    tailnet_hosts: [],
    relay_enabled: false,
    relay_url: "",
    relay_state: "disabled",
    active_sessions: 0,
    pairing_uri: "",
    error: "",
  };
}

function consolePayload(overrides: Record<string, unknown> = {}) {
  return {
    config_revision: "rev-1",
    managed_runtimes: [],
    telegram: {},
    slack: {},
    guard: { enabled: true, network: { url_fetch: { allowed_url_prefixes: ["https://"] } } },
    secret_fields: {},
    env_managed: {},
    config_values: {
      "server.auth_token": "",
      "server.relay.enabled": false,
      "server.relay.url": "",
      "server.relay.token": "",
      "server.relay.endpoint_id": "",
      "console.pairing.enabled": false,
      "console.pairing.lan_direct": true,
      "console.pairing.lan_port": 23019,
    },
    field_states: {
      "server.auth_token": { configured: false, sensitive: true, editable: true, apply_mode: "runtime_restart" },
      "server.relay.enabled": { editable: true, apply_mode: "runtime_restart" },
      "server.relay.url": { editable: true, apply_mode: "runtime_restart" },
      "server.relay.token": { configured: false, sensitive: true, editable: true, apply_mode: "runtime_restart" },
      "server.relay.endpoint_id": { editable: true, apply_mode: "runtime_restart" },
      "console.pairing.enabled": { editable: true, apply_mode: "immediate" },
      "console.pairing.lan_direct": { editable: true, apply_mode: "immediate" },
      "console.pairing.lan_port": { editable: true, apply_mode: "immediate" },
    },
    relay_status: {
      enabled: false,
      state: "disabled",
      endpoint_id: "inst_01",
      instance_id: "inst_01",
      endpoint_url: "",
      error: "",
    },
    pairing_status: defaultPairingStatus(),
    endpoints: [],
    auth_profiles: [],
    ...overrides,
  };
}

test("Remote Control: pairing is disabled by default, enables with SVG QR, copies link, rotates code, and shows paired devices", async () => {
  const saves: any[] = [];
  let rotated = 0;
  let devicesLoads = 0;
  let currentDevices: any[] = [
    {
      id: "d-phone",
      name: "Pixel 9",
      platform: "android",
      browser: "",
      system: "Android",
      last_ip: "e2e",
      last_seen_at: "2026-12-26T10:00:00Z",
      current: false,
      paired: true,
    },
  ];
  let currentStatus: PairingStatusFixture = defaultPairingStatus();

  const { app } = await openConsole({
    location: "/e/default/settings/console",
    clock: true,
    api: {
      ...PERSONA,
      "GET /settings/console": () => ({ body: consolePayload({ pairing_status: currentStatus }) }),
      "GET /settings/console/pairing-status": () => ({ body: currentStatus }),
      "PUT /settings/console": (req) => {
        const body = req.json as any;
        saves.push(body);
        const enabled = body?.config_changes?.["console.pairing.enabled"] ?? true;
        const lanDirect = body?.config_changes?.["console.pairing.lan_direct"] ?? true;
        const lanPort = body?.config_changes?.["console.pairing.lan_port"] ?? 23019;
        currentStatus = {
          enabled,
          state: enabled ? "connected_relay" : "disabled",
          lan_direct: lanDirect,
          lan_port: lanPort,
          lan_hosts: enabled && lanDirect ? ["192.168.1.20"] : [],
          tailnet_hosts: enabled && lanDirect ? ["100.88.1.4"] : [],
          relay_enabled: true,
          relay_url: "https://relay.example.com",
          relay_state: "connected",
          active_sessions: 1,
          pairing_uri: enabled ? PAIRING_URI_A : "",
          error: "",
        };
        return {
          body: consolePayload({
            config_revision: `rev-${saves.length + 1}`,
            apply_mode: "immediate",
            config_values: {
              ...consolePayload().config_values,
              "console.pairing.enabled": enabled,
              "console.pairing.lan_direct": lanDirect,
              "console.pairing.lan_port": lanPort,
            },
            pairing_status: currentStatus,
          }),
        };
      },
      "POST /settings/console/pairing/rotate": () => {
        rotated += 1;
        currentDevices = [];
        currentStatus = {
          ...currentStatus,
          pairing_uri: PAIRING_URI_B,
        };
        return { body: currentStatus };
      },
      "GET /auth/devices": () => {
        devicesLoads += 1;
        return { body: { managed: true, items: currentDevices } };
      },
    },
  });

  await app.waitFor("id:console-pairing");
  expect(app.shows("id:console-pairing-qr")).toBe(false);
  expect(app.shows("id:console-pairing-status >> text:Disabled")).toBe(true);

  // Paired device appears in ConsoleDevicesPanel with "Paired" badge.
  await app.waitFor("id:console-device-d-phone");
  expect(app.texts().some((text) => text.includes("Paired"))).toBe(true);

  // Enable pairing: QR code, redacted URI (never raw connectCode), direct addresses, and copy link appear.
  await app.press("id:console-pairing-enable-switch");
  await app.waitFor("id:console-pairing-qr");
  expect(saves[0]?.config_changes).toEqual({ "console.pairing.enabled": true });
  expect(app.shows("id:console-pairing-status >> text:Connected via relay")).toBe(true);
  expect(app.shows("id:console-pairing-addresses")).toBe(true);
  expect(app.texts().some((text) => text.includes("192.168.1.20:23019 · 100.88.1.4:23019"))).toBe(true);
  // Raw 43-char connectCode is never rendered as visible text.
  expect(app.texts().some((text) => text.includes(CODE_A))).toBe(false);

  await app.press("id:console-pairing-copy");
  await app.waitUntil(() => app.texts().includes("Copied"));

  // Rotate pairing code asks confirmation, updates URI, and reloads paired devices list.
  const loadsBeforeRotate = devicesLoads;
  await app.press("id:console-pairing-rotate");
  await app.waitFor("id:console-pairing-rotate-dialog");
  await app.press("id:console-pairing-rotate-confirm");
  await app.waitFor("id:console-pairing-rotate-dialog", { state: "gone" });
  expect(rotated).toBe(1);
  await app.waitUntil(() => devicesLoads > loadsBeforeRotate);
  await app.waitFor("id:console-device-d-phone", { state: "gone" });
});

test("Remote Control: 4000 takeover stands down in 'Replaced' state without polling until 'Use this computer' is pressed", async () => {
  let polls = 0;
  let reconnected = 0;
  let currentStatus: PairingStatusFixture = {
    enabled: true,
    state: "replaced",
    lan_direct: true,
    lan_port: 23019,
    lan_hosts: ["192.168.1.20"],
    tailnet_hosts: [],
    relay_enabled: true,
    relay_url: "https://relay.example.com",
    relay_state: "replaced",
    active_sessions: 0,
    pairing_uri: PAIRING_URI_A,
    error: "another Morph instance connected with this pairing ID",
  };

  const { app } = await openConsole({
    location: "/e/default/settings/console",
    clock: true,
    api: {
      ...PERSONA,
      "GET /settings/console": () => ({
        body: consolePayload({
          config_values: {
            ...consolePayload().config_values,
            "console.pairing.enabled": true,
          },
          pairing_status: currentStatus,
        }),
      }),
      "GET /settings/console/pairing-status": () => {
        polls += 1;
        return { body: currentStatus };
      },
      "POST /settings/console/pairing/reconnect": () => {
        reconnected += 1;
        currentStatus = {
          ...currentStatus,
          state: "connected_relay",
          relay_state: "connected",
          error: "",
        };
        return {
          body: {
            ok: true,
            pairing_status: currentStatus,
            relay_status: consolePayload().relay_status,
          },
        };
      },
      "GET /auth/devices": { body: { managed: false, items: [] } },
    },
  });

  await app.waitFor("id:console-pairing-replaced");
  expect(app.shows("id:console-pairing-status >> text:Replaced")).toBe(true);
  // While replaced, the page stands down and does not poll pairing-status.
  await app.clock!.runFor(12000);
  expect(polls).toBe(0);

  await app.press("id:console-pairing-reconnect");
  await app.waitUntil(() => reconnected === 1 && app.shows("id:console-pairing-status >> text:Connected via relay"));
  expect(app.shows("id:console-pairing-replaced")).toBe(false);
});

test("Mobile pairing: scanning morph://connect QR establishes WebCrypto E2EE session and logs in; retired code shows stand-down error", async () => {
  const { app } = await openConsole({
    platform: "android",
    password: true,
    loginProbe: true,
    location: "/login",
    kv: { [MOBILE_SERVER_KEY]: "" },
    api: { ...PERSONA },
  });
  await app.host.send("morph.fixture.e2e.configure", {
    activeCode: CODE_B,
    retiredCodes: [CODE_A],
  });

  const probe = loginProbe(app);
  await app.waitFor("id:remote-server-scan");
  await app.press("id:remote-server-scan");
  await app.waitFor("id:remote-server-camera");
  await probe.say({ type: "ready" });
  await probe.say({ type: "result", text: PAIRING_URI_A });
  await app.waitFor("id:remote-server-input");
  expect(app.value("id:remote-server-input")).toBe(PAIRING_URI_A);

  // 1. Retired pairing code verifies HMAC stand-down proof and reports clean rotation message.
  await app.press("id:remote-server-next");
  await app.waitFor("text:This pairing code was rotated on the server. Scan the new QR code in Settings > Remote Control.");

  // 2. Active pairing code verifies over WebCrypto E2EE, saves pairing URI, and logs straight into chat even when server has a password.
  await app.clear("id:remote-server-input");
  await app.type("id:remote-server-input", PAIRING_URI_B);
  await app.press("id:remote-server-next");
  await app.waitUntil(() => String(app.storage()[MOBILE_SERVER_KEY] || "") === PAIRING_URI_B);
  await app.waitFor("id:chat-composer-input");
});
