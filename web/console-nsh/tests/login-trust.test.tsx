// A trusted device (lib/deviceTrust.ts, pages/login/LoginPage.tsx): the phone app's login offers to
// trust the phone where its native part can hold the key (`morph.trust.*`,
// android/src/.../AndroidDeviceTrust.java), and a phone its console trusts logs in by signing the
// console's challenge, with the password field behind it for when that does not happen.
import { expect, test } from "nsh/test";
import { type ApiHandler, type ApiRequest, MOBILE_SERVER_KEY, openConsole } from "./harness";

const SERVER = "http://nest.tail5e263.ts.net:10060";
const DEVICE = "0123456789abcdef0123456789abcdef";
const TRUST_KEY = "morph-console-device-trust";
const QUIET = {
  "GET /proxy:/topics": { body: { items: [] } },
  "GET /proxy:/tasks": { body: { items: [] } },
  "GET /proxy:/todo/tasks": { body: { items: [] } },
};
const CAN_TRUST = { "morph.trust.support": { available: true }, "morph.trust.enroll": { public_key: "PUBLIC" }, "morph.trust.forget": { available: true } };
const TRUSTED_KV = { "morph-console-device-id": DEVICE, [TRUST_KEY]: JSON.stringify({ [SERVER]: "console-1" }) };
const CHALLENGE = { "POST /auth/trust/challenge": { body: { challenge: "CH", server_id: "console-1", expires_in: 120 } } };

const at = (calls: ApiRequest[], path: string) => calls.filter((call) => call.path === path);

function open(options: { host?: Record<string, unknown>; api?: Record<string, ApiHandler>; kv?: Record<string, string>; platform?: "android" | "web" } = {}) {
  const phone = options.platform !== "web";
  return openConsole({
    platform: phone ? "android" : undefined,
    password: true,
    location: "/login",
    kv: { ...(phone ? { [MOBILE_SERVER_KEY]: SERVER } : {}), ...options.kv },
    host: options.host,
    api: { ...QUIET, ...options.api },
  });
}

test("a phone that can hold the key is offered to be trusted, and is at the login it asks it with", async () => {
  const { app, calls } = await open({
    host: CAN_TRUST,
    api: { "POST /auth/devices/trust": { body: { ok: true, trusted: true, server_id: "console-1" } } },
  });
  await app.waitFor("id:login-trust");
  expect(app.shows("text:Trust this device")).toBe(true);
  await app.type("id:login-password", "secret");
  await app.press("id:login-trust");
  await app.press("id:login-submit");
  await app.waitFor("id:mobile-bottom-nav");
  // With the password of that login and the key the native part made for this console.
  expect(at(calls, "/auth/devices/trust").map((call) => call.json)).toEqual([{ password: "secret", public_key: "PUBLIC" }]);
  expect(app.host.calls().filter((call) => call.name === "morph.trust.enroll").map((call) => call.data)).toEqual([{ server: SERVER }]);
  // What is kept is that this console trusts the phone, and the console's id: nothing that logs in.
  expect(JSON.parse(app.storage()[TRUST_KEY])).toEqual({ [SERVER]: "console-1" });
});

test("the offer is off until it is turned on", async () => {
  const { app, calls } = await open({ host: CAN_TRUST });
  await app.waitFor("id:login-trust");
  await app.type("id:login-password", "secret");
  await app.press("id:login-submit");
  await app.waitFor("id:mobile-bottom-nav");
  expect(at(calls, "/auth/devices/trust")).toHaveLength(0);
  expect(app.host.calls().filter((call) => call.name === "morph.trust.enroll")).toHaveLength(0);
  expect(app.storage()[TRUST_KEY]).toBeUndefined();
});

test("a console that refuses to trust the phone still logs it in, and no key is left", async () => {
  const { app } = await open({ host: CAN_TRUST, api: { "POST /auth/devices/trust": { status: 400, body: { error: "the device names no id of its own" } } } });
  await app.waitFor("id:login-trust");
  await app.type("id:login-password", "secret");
  await app.press("id:login-trust");
  await app.press("id:login-submit");
  await app.waitFor("id:mobile-bottom-nav");
  expect(app.host.calls().filter((call) => call.name === "morph.trust.forget").map((call) => call.data)).toEqual([{ server: SERVER }]);
  expect(JSON.parse(app.storage()[TRUST_KEY] || "{}")).toEqual({});
});

test("no offer where the key cannot be held: a phone without the native part, a phone without a screen lock, a browser", async () => {
  for (const options of [{}, { host: { "morph.trust.support": { available: false } } }, { platform: "web" as const, host: CAN_TRUST }]) {
    const { app } = await open(options);
    await app.waitFor("id:login-password");
    await app.wait(300);
    expect({ options, offered: app.count("id:login-trust") }).toEqual({ options, offered: 0 });
  }
});

test("a trusted phone logs in by signing the console's challenge", async () => {
  const { app, calls } = await open({
    kv: TRUSTED_KV,
    host: { ...CAN_TRUST, "morph.trust.sign": { signature: "SIG" } },
    api: { ...CHALLENGE, "POST /auth/trust/login": { body: { ok: true, access_token: "token-trusted", expires_at: "2099-01-01T00:00:00Z" } } },
  });
  await app.waitFor("id:mobile-bottom-nav");
  expect(at(calls, "/auth/trust/challenge").map((call) => call.json)).toEqual([{ device_id: DEVICE }]);
  // Signed: this console, this phone, this challenge; the prompt names what is logged in to.
  expect(app.host.calls().filter((call) => call.name === "morph.trust.sign").map((call) => call.data)).toEqual([
    { server: SERVER, message: `mistermorph-console-device-trust-v1\nconsole-1\n${DEVICE}\nCH`, title: "Log in to Mister Morph", subtitle: SERVER },
  ]);
  const login = at(calls, "/auth/trust/login");
  expect(login).toHaveLength(1);
  expect(login[0].json).toMatchObject({ challenge: "CH", signature: "SIG", device: { id: DEVICE, platform: "android" } });
  expect(at(calls, "/auth/login")).toHaveLength(0);
});

test("a dismissed screen lock leaves the password, and the phone trusted", async () => {
  const { app, calls } = await open({ kv: TRUSTED_KV, host: { ...CAN_TRUST, "morph.trust.sign": { error: "cancelled" } }, api: CHALLENGE });
  await app.waitFor("id:login-password");
  await app.wait(300);
  expect(at(calls, "/auth/trust/login")).toHaveLength(0);
  expect(JSON.parse(app.storage()[TRUST_KEY])).toEqual({ [SERVER]: "console-1" });
  // Trusted already: nothing to offer.
  expect(app.count("id:login-trust")).toBe(0);
  await app.type("id:login-password", "secret");
  await app.press("id:login-submit");
  await app.waitFor("id:mobile-bottom-nav");
});

test("a console that no longer trusts the phone gets the password, and the phone forgets", async () => {
  const { app } = await open({
    kv: TRUSTED_KV,
    host: { ...CAN_TRUST, "morph.trust.sign": { signature: "SIG" } },
    api: { ...CHALLENGE, "POST /auth/trust/login": { status: 401, body: { error: "the device is not trusted", code: "trust_rejected" } } },
  });
  await app.waitFor("id:login-trust");
  expect(app.shows("id:login-password")).toBe(true);
  // Not the password's fault: nothing is marked.
  expect(app.count("id:login-password-error")).toBe(0);
  expect(JSON.parse(app.storage()[TRUST_KEY])).toEqual({});
  expect(app.host.calls().filter((call) => call.name === "morph.trust.forget").map((call) => call.data)).toEqual([{ server: SERVER }]);
});

test("another console at the trusted address gets no signature", async () => {
  const { app, calls } = await open({
    kv: TRUSTED_KV,
    host: { ...CAN_TRUST, "morph.trust.sign": { signature: "SIG" } },
    api: { "POST /auth/trust/challenge": { body: { challenge: "CH", server_id: "console-2", expires_in: 120 } } },
  });
  await app.waitFor("id:login-trust");
  expect(app.host.calls().filter((call) => call.name === "morph.trust.sign")).toHaveLength(0);
  expect(at(calls, "/auth/trust/login")).toHaveLength(0);
  expect(JSON.parse(app.storage()[TRUST_KEY])).toEqual({});
});

test("a console that cannot be reached leaves the password and the trust", async () => {
  const { app } = await open({ kv: TRUSTED_KV, host: { ...CAN_TRUST, "morph.trust.sign": { signature: "SIG" } }, api: { "POST /auth/trust/challenge": { error: "connection refused" } } });
  await app.waitFor("id:login-password");
  await app.wait(300);
  expect(JSON.parse(app.storage()[TRUST_KEY])).toEqual({ [SERVER]: "console-1" });
});
