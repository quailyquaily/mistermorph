// A channel plugin's interactive sign-in (components/settings/PluginLoginPanel.tsx) against the
// agent's /settings/plugins/login routes, on its own and where Settings shows it: the plugin's
// pane on the Plugins page and the channel's drawer on the Channels page.
import { expect, test } from "nsh/test";
import { openFixture } from "./fixtures/integrations-harness";
import { openConsole } from "./harness";
import { QR_DARK, QR_LIGHT } from "../components/settings/ChannelLoginPanels";

const START = "POST /settings/plugins/login/start";
const POLL = "POST /settings/plugins/login/poll";
const LOGOUT = "POST /settings/plugins/login/logout";
const polls = (calls: { path: string; json: any }[]) => calls.filter((call) => call.path === "/settings/plugins/login/poll");

test("QR sign-in: shows the code, follows the statuses, asks for the verification code, and reports the account", async () => {
  let asked = 0;
  const { app, calls, eventsNamed } = await openFixture({
    view: "plugin-login",
    // A wait between polls long enough for each status to be seen.
    params: { title: "Sign in to QR Chat", description: "Scan the code with the QR Chat app.", pollMs: 500 },
    api: {
      [START]: { body: { ok: true, session_id: "s-1", mode: "qr", qr_text: "https://login.example/qr/abc", expires_in_sec: 120 } },
      [POLL]: (request) => {
        asked += 1;
        if (asked === 1) return { delay: 40, body: { ok: true, status: "wait", done: false, connected: false } };
        if (asked === 2) return { delay: 40, body: { ok: true, status: "scanned", done: false, connected: false } };
        if (request.json?.verify_code === "246810") {
          return { body: { ok: true, status: "confirmed", done: true, connected: true, account: "bot-7" } };
        }
        return { body: { ok: true, status: "need_code", done: false, connected: false } };
      },
    },
  });
  await app.waitFor("Sign in to QR Chat");
  expect(app.texts()).toContain("Scan the code with the QR Chat app.");
  expect(app.shows("id:plugin-login-bound")).toBe(false);
  await app.press("Scan QR code");
  await app.waitFor("id:plugin-login-qr");
  await app.waitFor("Scanned. Confirm the sign-in on your phone.");
  await app.waitFor("Enter the verification code.");
  // It waits for the code: no poll goes out until one is submitted.
  const before = polls(calls).length;
  expect(app.enabled("id:plugin-login-code-submit")).toBe(false);
  await app.type("id:plugin-login-code", "246810");
  expect(polls(calls).length).toBe(before);
  await app.press("id:plugin-login-code-submit");
  await app.waitFor("Signed in as bot-7.");
  expect(eventsNamed("plugin-login.changed").length).toBe(1);
  expect(calls.find((call) => call.path === "/settings/plugins/login/start")?.json).toEqual({ name: "qr-chat" });
  expect(polls(calls)[0]?.json).toEqual({ name: "qr-chat", session_id: "s-1" });
  expect(polls(calls).at(-1)?.json).toEqual({ name: "qr-chat", session_id: "s-1", verify_code: "246810" });
  // The plugin was read again: it is bound now, with its account and the two actions.
  await app.waitFor("id:plugin-login-bound");
  expect(app.texts()).toContain("bot-7");
  expect(app.shows("Rebind")).toBe(true);
  expect(app.shows("Sign out")).toBe(true);
  expect(app.shows("id:plugin-login-qr")).toBe(false);
  expect(app.shows("id:plugin-login-start")).toBe(false);
});

test("the QR code is dark on light in a dark theme as in a light one", async () => {
  // A scanner reads dark modules on a light ground: the code's two colours are fixed ones, and
  // its ground does not follow the theme, as the page's own ground does.
  expect([QR_DARK, QR_LIGHT]).toEqual(["#000000", "#ffffff"]);
  const seen: Record<string, { ground: string; code: string }> = {};
  for (const theme of ["aojashin", "midnight"]) {
    const { app } = await openFixture({
      view: "plugin-login",
      params: { theme, pollMs: 500 },
      api: {
        [START]: { body: { ok: true, session_id: "s-1", mode: "qr", qr_text: "https://login.example/qr/abc", expires_in_sec: 120 } },
        [POLL]: { body: { ok: true, status: "wait", done: false, connected: false } },
      },
    });
    await app.press("Scan QR code");
    await app.waitFor("id:plugin-login-qr");
    seen[theme] = {
      ground: String(app.viewStyle("id:fixture-ground")?.backgroundColor ?? ""),
      code: String(app.viewStyle("id:plugin-login-qr")?.backgroundColor ?? ""),
    };
  }
  expect(seen.midnight.ground).not.toBe(seen.aojashin.ground);
  expect(seen.midnight.code).toBe(seen.aojashin.code);
  expect(sameColor(seen.midnight.code, QR_LIGHT)).toBe(true);
});

/** Whether a mounted view's colour, in whatever notation it is reported, is the hex colour `hex`. */
function sameColor(reported: string, hex: string): boolean {
  const want = [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16));
  const text = reported.trim().toLowerCase();
  if (text.startsWith("#")) return text.slice(0, 7) === hex.toLowerCase();
  const parts = text.match(/[\d.]+/g)?.map(Number) ?? [];
  return parts.length >= 3 && want.every((value, at) => Math.round(parts[at]) === value);
}

test("code sign-in: shows the code and the link, opens it, Cancel stops, and a failed start says why", async () => {
  let starts = 0;
  const { app, calls } = await openFixture({
    view: "plugin-login",
    params: { mode: "code" },
    api: {
      [START]: () => {
        starts += 1;
        return starts === 1
          ? { body: { ok: true, session_id: "s-2", mode: "code", auth_url: "https://login.example/device", user_code: "AB-12", message: "Use the phone app.", expires_in_sec: 300 } }
          : { status: 422, body: { ok: false, error: "the service is down" } };
      },
      [POLL]: { delay: 30, body: { ok: true, status: "wait", done: false, connected: false } },
    },
  });
  // Without a title of the plugin's own the panel has its own.
  await app.waitFor("id:plugin-login-title");
  await app.press("id:plugin-login-start");
  await app.waitFor("id:plugin-login-user-code");
  expect(app.texts()).toContain("AB-12");
  // What loginStart said stays while the sign-in waits.
  expect(app.texts()).toContain("Use the phone app.");
  expect(app.shows("id:plugin-login-qr")).toBe(false);
  await app.press("Open the sign-in page");
  expect(app.openedUrls()).toContain("https://login.example/device");
  // It goes on asking while it waits.
  await app.waitUntil(() => polls(calls).length >= 3);
  await app.press("Cancel");
  await app.waitFor("id:plugin-login-session", { state: "gone" });
  const stopped = polls(calls).length;
  await new Promise((resolve) => setTimeout(resolve, 200));
  expect(polls(calls).length).toBeLessThanOrEqual(stopped + 1);
  await app.press("id:plugin-login-start");
  await app.waitFor("the service is down");
  expect(app.shows("id:plugin-login-session")).toBe(false);
});

test("a sign-in that expires or fails ends with its message, and can be started again", async () => {
  let outcome: Record<string, unknown> = { status: "expired" };
  const { app, eventsNamed } = await openFixture({
    view: "plugin-login",
    api: {
      [START]: { body: { ok: true, session_id: "s-3", mode: "qr", qr_text: "https://login.example/qr/old", expires_in_sec: 60 } },
      [POLL]: () => ({ body: { ok: true, done: true, connected: false, ...outcome } }),
    },
  });
  await app.press("Scan QR code");
  await app.waitFor("id:channel-login-error");
  expect(app.texts()).toContain("The sign-in expired. Start again.");
  expect(app.shows("id:plugin-login-qr")).toBe(false);
  // The plugin's own words, when it gave some.
  outcome = { status: "error", message: "The account is locked." };
  await app.press("Scan QR code");
  await app.waitFor("The account is locked.");
  expect(app.shows("id:plugin-login-session")).toBe(false);
  expect(eventsNamed("plugin-login.changed").length).toBe(0);
  expect(app.shows("id:plugin-login-start")).toBe(true);
});

test("a session the agent no longer has ends the sign-in with the agent's message", async () => {
  const { app } = await openFixture({
    view: "plugin-login",
    api: {
      [START]: { body: { ok: true, session_id: "s-4", mode: "qr", qr_text: "https://login.example/qr/gone", expires_in_sec: 60 } },
      [POLL]: { status: 410, body: { ok: false, error: "this sign-in is no longer there: start again" } },
    },
  });
  await app.press("Scan QR code");
  await app.waitFor("this sign-in is no longer there: start again");
  expect(app.shows("id:plugin-login-session")).toBe(false);
});

test("signed in: the account shows, Sign out takes a second press, and Rebind starts a new sign-in", async () => {
  const { app, calls, eventsNamed } = await openFixture({
    view: "plugin-login",
    params: { bound: true },
    api: {
      [LOGOUT]: { body: { ok: true } },
      [START]: { body: { ok: true, session_id: "s-5", mode: "qr", qr_text: "https://login.example/qr/new", expires_in_sec: 60 } },
      [POLL]: { delay: 30, body: { ok: true, status: "wait", done: false, connected: false } },
    },
  });
  await app.waitFor("id:plugin-login-bound");
  expect(app.texts()).toContain("Signed-in account");
  expect(app.texts()).toContain("bot-7");
  await app.press("Rebind");
  await app.waitFor("id:plugin-login-qr");
  await app.press("Cancel");
  await app.waitFor("id:plugin-login-bound");
  await app.press("Sign out");
  await app.waitFor("Click again to sign out");
  expect(calls.some((call) => call.path === "/settings/plugins/login/logout")).toBe(false);
  await app.press("Click again to sign out");
  await app.waitUntil(() => eventsNamed("plugin-login.changed").length === 1);
  expect(calls.filter((call) => call.path === "/settings/plugins/login/logout").map((call) => call.json)).toEqual([{ name: "qr-chat" }]);
  await app.waitFor("Signed out.");
  await app.waitFor("id:plugin-login-start");
});

test("a failed sign-out shows the error and stays signed in", async () => {
  const { app, eventsNamed } = await openFixture({
    view: "plugin-login",
    params: { bound: true, accountKey: "" },
    api: { [LOGOUT]: { status: 500, body: { ok: false, error: "the settings could not be written" } } },
  });
  // No setting for the account: it is signed in all the same, by its secret.
  await app.waitFor("id:plugin-login-bound");
  expect(app.texts()).toContain("Signed in");
  await app.press("Sign out");
  await app.press("Click again to sign out");
  await app.waitFor("the settings could not be written");
  expect(eventsNamed("plugin-login.changed").length).toBe(0);
  expect(app.shows("id:plugin-login-bound")).toBe(true);
});

/** A channel plugin with a sign-in, as GET /settings/plugins lists it. */
function qrChat(signedIn: boolean) {
  return {
    name: "qr-chat",
    source: "/plugins/qr-chat",
    linked: true,
    enabled: true,
    version: "0.1.0",
    skills: [],
    hooks: [],
    channel: {
      id: "qr_chat",
      title: "QR Chat",
      entry: "channel.js",
      contact_protocols: ["qr_chat"],
      capabilities: ["dm"],
      login: { mode: "qr", account_key: "account", secret_key: "bot_token", title: "Sign in to QR Chat" },
    },
    config_fields: [
      { key: "bot_token", label: "Bot token", type: "secret" },
      { key: "account", label: "Account", type: "string" },
    ],
    config: signedIn ? { account: "bot-7" } : {},
    config_secrets: { bot_token: { configured: signedIn, source: signedIn ? "os" : undefined } },
    config_missing: [],
  };
}
const PLAIN = { name: "notes", source: "~/plugins/notes", linked: true, enabled: true, skills: [], hooks: [], config_fields: [{ key: "api_key", label: "API key", type: "secret" }], config_secrets: { api_key: { configured: false } } };

test("Settings › Plugins: a channel plugin with a login shows the sign-in above its settings and reads itself again after it", async () => {
  let signedIn = false;
  let lists = 0;
  const { app } = await openFixture({
    view: "plugins",
    api: {
      "GET /settings/plugins": () => {
        lists += 1;
        return { body: { ok: true, active: true, items: [PLAIN, qrChat(signedIn)] } };
      },
      [START]: { body: { ok: true, session_id: "s-6", mode: "qr", qr_text: "https://login.example/qr/pane", expires_in_sec: 60 } },
      [POLL]: () => {
        signedIn = true;
        return { body: { ok: true, status: "confirmed", done: true, connected: true, account: "bot-7" } };
      },
      [LOGOUT]: () => {
        signedIn = false;
        return { body: { ok: true } };
      },
    },
  });
  await app.press("label:qr-chat");
  await app.waitFor("id:plugin-login");
  expect(app.texts()).toContain("Sign in to QR Chat");
  // Above the settings: the sign-in's box starts higher than the first field's.
  expect(app.layout("id:plugin-login")!.y).toBeLessThan(app.layout("label:Account")!.y);
  const before = lists;
  await app.press("Scan QR code");
  await app.waitFor("Signed in as bot-7.");
  await app.waitFor("id:plugin-login-bound");
  expect(lists).toBe(before + 1);
  // The pane stayed open on the plugin, with what was saved.
  expect(app.shows("id:plugins-pane")).toBe(true);
  expect(app.texts()).toContain("bot-7");
  await app.press("Sign out");
  await app.press("Click again to sign out");
  await app.waitFor("id:plugin-login-start");
  expect(lists).toBe(before + 2);
});

test("Settings › Plugins: a plugin without a channel login has no sign-in", async () => {
  const { app } = await openFixture({
    view: "plugins",
    api: { "GET /settings/plugins": { body: { ok: true, active: true, items: [PLAIN, qrChat(false)] } } },
  });
  await app.press("label:notes");
  await app.waitFor("API key");
  expect(app.shows("id:plugin-login")).toBe(false);
});

test("Settings › Channels: the plugin channel's drawer shows the sign-in above its settings", async () => {
  let signedIn = false;
  const consolePayload = {
    config_revision: "rev-1",
    managed_runtimes: [],
    secret_fields: {},
    env_managed: {},
    config_values: {},
    field_states: {},
    endpoints: [],
    auth_profiles: [],
  };
  const { app } = await openConsole({
    location: "/e/default/settings/channels",
    width: 1100,
    height: 820,
    api: {
      "GET /settings/console": () => ({ body: consolePayload }),
      "GET /settings/plugins": () => ({ body: { ok: true, active: true, items: [qrChat(signedIn)] } }),
      [START]: () => ({ body: { ok: true, session_id: "s-7", mode: "qr", qr_text: "https://login.example/qr/drawer", expires_in_sec: 60 } }),
      [POLL]: () => {
        signedIn = true;
        return { body: { ok: true, status: "confirmed", done: true, connected: true, account: "bot-7" } };
      },
    },
  });
  await app.waitFor("id:settings-channel-plugin:qr_chat");
  await app.press("id:settings-channel-plugin:qr_chat");
  await app.waitFor("id:settings-channel-plugin-qr_chat");
  await app.waitFor("id:plugin-login");
  expect(app.layout("id:plugin-login")!.y).toBeLessThan(app.layout("label:Account")!.y);
  await app.press("id:plugin-login-start");
  await app.waitFor("Signed in as bot-7.");
  // The channel's plugins were read again: the drawer shows the bound account.
  await app.waitFor("id:plugin-login-bound");
  expect(app.shows("id:plugin-login-start")).toBe(false);
});
