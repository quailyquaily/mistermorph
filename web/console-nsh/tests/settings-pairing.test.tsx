// Settings > Remote Control E2EE pairing panel (ConsolePairingPanel.tsx), paired devices in
// ConsoleDevicesPanel, and mobile QR/link pairing over WebCrypto morph-relay-e2e/v1.
import { Buffer } from "buffer";
import { expect, test } from "nsh/test";
import { buildPairingURI, buildRedactedPairingRef, redactPairingURI } from "../lib/core/relayE2E.js";
import { PAIRING_SESSION_KEY } from "../lib/mobileHost";
import { type ApiHandler, LAST_SERVER_KEY, loginProbe, MOBILE_SERVER_KEY, openConsole } from "./harness";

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

  // Live poll detecting a newly paired device (active_sessions 1 -> 2) refreshes ConsoleDevicesPanel automatically.
  currentDevices = [
    {
      id: "d-tablet",
      name: "iPad mini",
      platform: "ios",
      browser: "",
      system: "iOS",
      last_ip: "e2e",
      last_seen_at: "2026-12-26T10:05:00Z",
      current: false,
      paired: true,
    },
  ];
  currentStatus = { ...currentStatus, active_sessions: 2 };
  await app.clock!.runFor(5500);
  await app.waitFor("id:console-device-d-tablet");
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

  // 1a. Entering a redacted k=*** pairing URI without a retained secret shows a specific redacted-key error.
  await app.clear("id:remote-server-input");
  await app.type("id:remote-server-input", redactPairingURI(PAIRING_URI_B));
  await app.press("id:remote-server-next");
  await app.waitFor("text:This pairing link has its secret key redacted. Scan the QR code or use Copy pairing link in Settings > Remote Control.");

  // 2. Active pairing code verifies over WebCrypto E2EE, persists ONLY the non-secret redacted reference in storage,
  // never writes connectCode to SERVER_KEY or LAST_SERVER_KEY, and logs straight into chat even when server has a password.
  const expectedRedactedRef = buildRedactedPairingRef(PAIRING_URI_B);
  await app.clear("id:remote-server-input");
  await app.type("id:remote-server-input", PAIRING_URI_B);
  await app.press("id:remote-server-next");
  await app.waitUntil(() => String(app.storage()[MOBILE_SERVER_KEY] || "") === expectedRedactedRef);
  expect(String(app.storage()[MOBILE_SERVER_KEY] || "")).not.toContain(CODE_B);
  expect(app.storage()[LAST_SERVER_KEY]).toBeUndefined();
  expect(JSON.stringify(app.storage())).not.toContain(CODE_B);
  expect(JSON.stringify(app.storage())).not.toContain(CODE_A);
  await app.waitFor("id:chat-composer-input");
});

test("Desktop remote pairing: connectCode stays in session memory only and is wiped on switch-back to This computer", async () => {
  const { app } = await openConsole({
    runtime: "desktop",
    password: true,
    loginProbe: true,
    location: "/login",
    features: ["pickFile", "saveFile", "restart", "remoteServer"],
    api: { ...PERSONA },
  });
  await app.host.send("morph.fixture.e2e.configure", {
    activeCode: CODE_B,
    retiredCodes: [],
  });

  await app.waitFor("id:login-server-open");
  await app.press("id:login-server-open");
  await app.waitFor("id:login-server-dialog");
  await app.press("id:login-server-place-remote");
  await app.waitFor("id:login-server-input");
  await app.type("id:login-server-input", PAIRING_URI_B);
  await app.press("id:login-server-save");
  await app.waitFor("id:chat-composer-input");

  const kvCalls = () => app.host.calls().filter((c) => c.name === "morph.kv.set").map((c) => c.data as any);
  // No persistent local kv write ever contained CODE_B!
  const localWrites = kvCalls().filter((d) => d.area === "local");
  expect(JSON.stringify(localWrites)).not.toContain(CODE_B);
  expect(localWrites.some((d) => d.key === MOBILE_SERVER_KEY && d.value === buildRedactedPairingRef(PAIRING_URI_B))).toBe(true);
  expect(localWrites.some((d) => d.key === LAST_SERVER_KEY)).toBe(false);
  // Session-only memory holds the full URI while paired.
  expect(kvCalls().some((d) => d.area === "session" && d.key === PAIRING_SESSION_KEY && d.value === PAIRING_URI_B)).toBe(true);

  // Switch back to local core ("This computer"): retained session secret is cleared!
  await app.host.send("morph.fixture.navigate", { to: "/login?stay=1" });
  await app.waitFor("id:login-server-open");
  await app.press("id:login-server-open");
  await app.waitFor("id:login-server-dialog");
  await app.press("id:login-server-place-local");
  await app.press("id:login-server-save");
  await app.waitFor("id:login-server-dialog", { state: "gone" });

  const sessionWrites = kvCalls().filter((d) => d.area === "session" && d.key === PAIRING_SESSION_KEY);
  expect(sessionWrites.at(-1)?.value).toBeNull();
  const lastWrites = kvCalls().filter((d) => d.area === "local" && d.key === LAST_SERVER_KEY);
  expect(lastWrites).toHaveLength(0);
});

test("Mobile paired foreground transport: voice transcribe, shared file upload, and file save run over E2EE without handing morph.e2e to native HTTP", async () => {
  const NOW = new Date().toISOString();
  const sharedBytes = Buffer.from("shared-pdf-over-e2e", "utf8");
  const voiceBytes = Buffer.from("recorded-voice-over-e2e", "utf8");
  const savedPayloads: any[] = [];
  let transcribedUploads = 0;
  let sharedUploads = 0;

  const { app } = await openConsole({
    platform: "android",
    loginProbe: true,
    location: "/login",
    kv: { [MOBILE_SERVER_KEY]: "" },
    host: {
      "morph.notify.state": "granted",
      "morph.notify.configure": null,
      "morph.notify.take": null,
      "morph.voice.support": "",
      "morph.voice.start": { ok: true },
      "morph.voice.stop": { id: "voice-e2e-1", name: "voice.m4a", size: voiceBytes.length, type: "audio/mp4", preview: "" },
      "morph.voice.read": ({ id }: any) => {
        expect(id).toBe("voice-e2e-1");
        return { name: "voice.m4a", type: "audio/mp4", base64: voiceBytes.toString("base64") };
      },
      "morph.voice.upload": () => {
        throw new Error("morph.voice.upload must not be called for paired morph.e2e");
      },
      "morph.voice.cancel": null,
      "morph.voice.release": null,
      "morph.share.pending": [
        {
          id: "0001a2b3c4d5e6f7",
          files: [{ id: "0001a2b3c4d5e6f7/1", name: "shared.pdf", type: "application/pdf", size: sharedBytes.length }],
        },
      ],
      "morph.share.read": ({ id }: any) => {
        expect(id).toBe("0001a2b3c4d5e6f7/1");
        return { name: "shared.pdf", type: "application/pdf", size: sharedBytes.length, base64: sharedBytes.toString("base64"), eof: true };
      },
      "morph.share.upload": () => {
        throw new Error("morph.share.upload must not be called for paired morph.e2e");
      },
      "morph.share.release": null,
      "morph.file.saveSupport": "",
      "morph.file.save": (req: any) => {
        savedPayloads.push(req);
        return "saved";
      },
    },
    api: {
      ...PERSONA,
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Paired", created_at: NOW, updated_at: NOW }] } },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/todo/tasks": { body: { tasks: [] } },
      "GET /proxy:/voice/transcribe": { body: { available: true, profile: "ears", model: "whisper-1" } },
      "POST /proxy:/voice/transcribe": () => {
        transcribedUploads += 1;
        return { body: { text: "hello over e2ee" } };
      },
      "POST /proxy:/files/upload": () => {
        sharedUploads += 1;
        return { body: { files: [{ name: "shared.pdf", dir_name: "file_cache_dir", path: "shared/shared.pdf" }] } };
      },
      "GET /proxy:/topic/topic-1/metadata": {
        body: { workspace: { workspace_dir: "/srv/ws", source: "attachment" } },
      },
      "GET /proxy:/workspace/tree": {
        body: {
          items: [{ name: "out.txt", path: "out.txt", is_dir: false, size_bytes: 14 }],
        },
      },
      "GET /proxy/download:/files/download": {
        status: 200,
        headers: { "content-type": "text/plain" },
        body: "saved-over-e2e",
      },
    },
  });

  await app.host.send("morph.fixture.e2e.configure", {
    activeCode: CODE_B,
    retiredCodes: [],
  });

  await app.waitFor("id:remote-server-input");
  await app.type("id:remote-server-input", PAIRING_URI_B);
  await app.press("id:remote-server-next");
  await app.waitFor("id:chat-composer-files");

  // 1. Incoming shared file uploaded over JS E2EE via morph.share.read (never morph.share.upload).
  await app.waitUntil(() => sharedUploads === 1);
  expect(app.host.calls().filter((c) => c.name === "morph.share.upload")).toHaveLength(0);

  // 2. Foreground voice recording transcribed over JS E2EE via morph.voice.read (never morph.voice.upload).
  await app.host.send("morph.fixture.navigate", { to: "/e/default/chat/topic-1" });
  await app.waitFor("label:Voice input");
  await app.press("label:Voice input");
  await app.waitFor("id:chat-composer-voice-strip");
  await app.press("label:Stop and transcribe");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "hello over e2ee");
  expect(transcribedUploads).toBe(1);
  expect(app.host.calls().filter((c) => c.name === "morph.voice.upload")).toHaveLength(0);

  // 3. Background TaskNotifier never receives morph.e2e URL or paired session token.
  const notifyConfigs = app.host.calls().filter((c) => c.name === "morph.notify.configure").map((c) => c.data as any);
  for (const cfg of notifyConfigs) {
    expect(String(cfg?.api || "")).not.toContain("morph.e2e");
  }

  // 4. Foreground workspace file save downloads over JS E2EE and passes base64 bytes (never morph.e2e URL) to morph.file.save.
  await app.waitFor("id:chat-workspace-toggle");
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  await app.press("role:tab[Workspace]");
  await app.waitFor("out.txt");
  await app.press("label:out.txt");
  await app.waitFor("id:chat-workspace-download");
  await app.press("id:chat-workspace-download");
  await app.waitUntil(() => savedPayloads.length === 1);
  expect(savedPayloads[0]?.url).toBeUndefined();
  expect(savedPayloads[0]?.name).toBe("out.txt");
  expect(Buffer.from(String(savedPayloads[0]?.base64 || ""), "base64").toString("utf8")).toContain("saved-over-e2e");
});
