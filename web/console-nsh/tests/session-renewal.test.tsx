import { expect, test } from "nsh/test";
import { type ApiRequest, MOBILE_LOCATION_KEY, openConsole } from "./harness";

const AUTH_KEY = "mistermorph_console_auth_v1";

function latestSavedAuth(app: { host: { calls(): { name: string; data: any }[] } }) {
  const writes = app.host
    .calls()
    .filter((call) => call.name === "morph.kv.set" && call.data?.key === AUTH_KEY);
  const last = writes.at(-1)?.data?.value;
  if (last === null || last === undefined) return null;
  return JSON.parse(String(last)) as { token: string; expiresAt: string; account: string };
}

test("active use renews the session with the same token and keeps the user signed in past the initial TTL", async () => {
  const ttlMs = 60_000;
  let nowMs = Date.now();
  let serverExpiresAt = new Date(nowMs + ttlMs).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/todo",
    password: true,
    clock: true,
    api: {
      "POST /auth/login": (request: ApiRequest) => {
        if (request.json?.password !== "secret") return { status: 401, body: { error: "invalid password" } };
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { access_token: "token-stable", expires_at: serverExpiresAt, account: "console" } };
      },
      "GET /auth/me": () => ({ body: { account: "console", expires_at: serverExpiresAt } }),
      "POST /auth/renew": (request: ApiRequest) => {
        expect(request.headers.authorization || request.headers.Authorization).toBe("Bearer token-stable");
        expect(request.url.includes("token-stable")).toBe(false);
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { ok: true, authenticated: true, expires_at: serverExpiresAt } };
      },
    },
  });

  await app.waitFor("id:login-password");
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:nav-todo");

  const initialExpiry = serverExpiresAt;
  const renewCalls = () => calls.filter((c) => c.method === "POST" && c.path === "/auth/renew");

  // Immediate interactions after login are throttled: zero renew requests.
  await app.host.send("morph.activity", {});
  await app.clock!.runFor(5_000);
  nowMs += 5_000;
  await app.host.send("morph.activity", {});
  expect(renewCalls().length).toBe(0);

  // Advance past the 15s (60s / 4) client throttle window and interact.
  await app.clock!.runFor(15_000);
  nowMs += 15_000;
  await app.host.send("morph.activity", {});
  await app.waitUntil(() => renewCalls().length === 1);

  const saved = latestSavedAuth(app);
  expect(saved?.token).toBe("token-stable");
  expect(Date.parse(saved!.expiresAt)).toBeGreaterThan(Date.parse(initialExpiry));

  // Rapid repeated activity immediately after renewal is throttled.
  await app.host.send("morph.activity", {});
  await app.clock!.runFor(2_000);
  nowMs += 2_000;
  await app.host.send("morph.activity", {});
  expect(renewCalls().length).toBe(1);

  // Advance past the original 60s expiry (to 70s total): still logged in!
  await app.clock!.runFor(48_000);
  nowMs += 48_000;
  expect(app.shows("id:nav-todo")).toBe(true);
  expect(app.count("id:login-password")).toBe(0);
});

test("passive polling alone does not renew the session, and inactivity returns to login", async () => {
  const ttlMs = 20_000;
  const startMs = Date.now();
  const initialExpiry = new Date(startMs + ttlMs).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/chat",
    password: true,
    clock: true,
    kv: { [AUTH_KEY]: JSON.stringify({ token: "token-idle", expiresAt: initialExpiry, account: "console" }) },
    api: {
      "GET /auth/me": () => ({ body: { account: "console", expires_at: initialExpiry } }),
    },
  });

  await app.waitFor("id:chat-composer-input");

  // Let background polling (/topics/activity every 5s) run with zero user activity.
  await app.clock!.runFor(16_000);
  expect(calls.filter((c) => c.uri === "/topics/activity").length).toBeGreaterThanOrEqual(2);
  expect(calls.filter((c) => c.path === "/auth/renew").length).toBe(0);
  expect(app.count("id:login-password")).toBe(0);

  // Cross the 20s inactivity deadline: session clears and redirects to /login.
  await app.clock!.runFor(5_000);
  await app.waitFor("id:login-password");
  expect(calls.filter((c) => c.path === "/auth/renew").length).toBe(0);
  expect(latestSavedAuth(app)).toBe(null);
});

test("multi-tab kv sync adopts a peer tab renewal without duplicate requests and follows peer logout", async () => {
  const startMs = Date.now();
  const initialExpiry = new Date(startMs + 20_000).toISOString();
  const extendedExpiry = new Date(startMs + 90_000).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/todo",
    password: true,
    clock: true,
    kv: { [AUTH_KEY]: JSON.stringify({ token: "token-shared", expiresAt: initialExpiry, account: "console" }) },
    api: {
      "GET /auth/me": () => ({ body: { account: "console", expires_at: initialExpiry } }),
    },
  });

  await app.waitFor("id:nav-todo");

  // Peer tab renews the shared session at t = 10s.
  await app.clock!.runFor(10_000);
  await app.host.send("morph.kv", {
    key: AUTH_KEY,
    value: JSON.stringify({ token: "token-shared", expiresAt: extendedExpiry, account: "console" }),
  });

  // Activity right after peer renewal uses the synced baseline (no redundant renew request).
  await app.host.send("morph.activity", {});
  expect(calls.filter((c) => c.path === "/auth/renew").length).toBe(0);

  // Advance past the original 20s expiry (to t = 30s): tab stays signed in.
  await app.clock!.runFor(20_000);
  expect(app.shows("id:nav-todo")).toBe(true);
  expect(app.count("id:login-password")).toBe(0);

  // Peer tab logs out: this tab clears and navigates to /login.
  await app.host.send("morph.kv", { key: AUTH_KEY, value: null });
  await app.waitFor("id:login-password");
});

test("a slow renew response finishing after logout never revives the session", async () => {
  const startMs = Date.now();
  const initialExpiry = new Date(startMs + 60_000).toISOString();
  const laterExpiry = new Date(startMs + 300_000).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/settings/general",
    password: true,
    kv: { [AUTH_KEY]: JSON.stringify({ token: "token-logout", expiresAt: initialExpiry, account: "console" }) },
    api: {
      "GET /auth/me": () => ({ body: { account: "console", expires_at: initialExpiry } }),
      "POST /auth/renew": () => ({ delay: 500, body: { ok: true, authenticated: true, expires_at: laterExpiry } }),
    },
  });

  await app.waitFor("id:settings-logout");
  // Trigger a slow renew, then immediately log out before it returns.
  await app.host.send("morph.activity", {});
  await app.waitUntil(() => calls.some((c) => c.path === "/auth/renew"));
  await app.press("id:settings-logout");
  await app.waitFor("id:login-password");

  // Wait for the slow renew response to arrive and verify it does NOT revive the cleared session.
  await app.wait(700);
  expect(app.count("id:login-password")).toBe(1);
  expect(latestSavedAuth(app)).toBe(null);
});

test("password-disabled mode renews its automatic session on activity without dropping the user", async () => {
  const ttlMs = 40_000;
  let nowMs = Date.now();
  let serverExpiresAt = new Date(nowMs + ttlMs).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/todo",
    password: false,
    clock: true,
    api: {
      "POST /auth/login": () => {
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { access_token: "token-nopw", expires_at: serverExpiresAt, account: "console" } };
      },
      "GET /auth/me": () => ({ body: { account: "console", expires_at: serverExpiresAt } }),
      "POST /auth/renew": () => {
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { ok: true, authenticated: true, expires_at: serverExpiresAt } };
      },
    },
  });

  await app.waitFor("id:nav-todo");
  const initialExpiry = serverExpiresAt;

  // Advance past 10s (40s / 4) throttle window and interact.
  await app.clock!.runFor(12_000);
  nowMs += 12_000;
  await app.host.send("morph.activity", {});
  await app.waitUntil(() => calls.some((c) => c.path === "/auth/renew"));

  const saved = latestSavedAuth(app);
  expect(saved?.token).toBe("token-nopw");
  expect(Date.parse(saved!.expiresAt)).toBeGreaterThan(Date.parse(initialExpiry));

  // Advance past original 40s expiry (to 45s): still signed in without re-logging in.
  await app.clock!.runFor(33_000);
  nowMs += 33_000;
  expect(app.shows("id:nav-todo")).toBe(true);
  expect(calls.filter((c) => c.path === "/auth/login").length).toBe(1);
});

test("Android mobile client renews session on touch interaction", async () => {
  const ttlMs = 40_000;
  let nowMs = Date.now();
  let serverExpiresAt = new Date(nowMs + ttlMs).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/todo",
    platform: "android",
    password: true,
    clock: true,
    api: {
      "POST /auth/login": (request: ApiRequest) => {
        if (request.json?.password !== "secret") return { status: 401, body: { error: "invalid password" } };
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { access_token: "token-mobile", expires_at: serverExpiresAt, account: "console" } };
      },
      "GET /auth/me": () => ({ body: { account: "console", expires_at: serverExpiresAt } }),
      "POST /auth/renew": (request: ApiRequest) => {
        expect(request.headers.authorization || request.headers.Authorization).toBe("Bearer token-mobile");
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { ok: true, authenticated: true, expires_at: serverExpiresAt } };
      },
    },
  });

  await app.waitFor("id:login-password");
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:todo-page");

  // Advance past 10s throttle window and tap a pressable control (triggers Shell's onTouchStartCapture).
  await app.clock!.runFor(12_000);
  nowMs += 12_000;
  await app.press("id:mobile-nav-more");
  await app.waitUntil(() => calls.some((c) => c.path === "/auth/renew"));

  // Advance past original 40s expiry: still signed in, not redirected to login.
  await app.clock!.runFor(33_000);
  nowMs += 33_000;
  expect(app.shows("id:todo-page")).toBe(true);
  expect(app.count("id:login-password")).toBe(0);
});

test("out-of-order older renew or /auth/me expiry never moves stored expiry backward", async () => {
  const startMs = Date.now();
  const initialExpiry = new Date(startMs + 60_000).toISOString();
  const staleExpiry = new Date(startMs + 30_000).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/todo",
    password: true,
    clock: true,
    kv: { [AUTH_KEY]: JSON.stringify({ token: "token-mono", expiresAt: initialExpiry, account: "console" }) },
    api: {
      "GET /auth/me": () => ({ body: { account: "console", expires_at: staleExpiry } }),
      "POST /auth/renew": () => ({ body: { ok: true, authenticated: true, expires_at: staleExpiry } }),
    },
  });

  await app.waitFor("id:nav-todo");

  // Trigger a renew that responds with an older timestamp than the one already held.
  await app.host.send("morph.activity", {});
  await app.waitUntil(() => calls.some((c) => c.path === "/auth/renew"));

  // Advance past the stale 30s expiry (to 45s): session stays valid until the original 60s expiry.
  await app.clock!.runFor(45_000);
  expect(app.shows("id:nav-todo")).toBe(true);
  expect(app.count("id:login-password")).toBe(0);
});

test("desktop runtime renews session on navigation and interaction without browser host events", async () => {
  const ttlMs = 40_000;
  let nowMs = Date.now();
  let serverExpiresAt = new Date(nowMs + ttlMs).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/todo",
    runtime: "desktop",
    password: true,
    clock: true,
    api: {
      "POST /auth/login": (request: ApiRequest) => {
        if (request.json?.password !== "secret") return { status: 401, body: { error: "invalid password" } };
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { access_token: "token-desktop", expires_at: serverExpiresAt, account: "console" } };
      },
      "GET /auth/me": () => ({ body: { account: "console", expires_at: serverExpiresAt } }),
      "POST /auth/renew": (request: ApiRequest) => {
        expect(request.headers.authorization || request.headers.Authorization).toBe("Bearer token-desktop");
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { ok: true, authenticated: true, expires_at: serverExpiresAt } };
      },
    },
  });

  await app.waitFor("id:login-password");
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:nav-todo");

  // Advance past 10s throttle window and navigate via sidebar press.
  await app.clock!.runFor(12_000);
  nowMs += 12_000;
  await app.press("id:nav-chat");
  await app.waitUntil(() => calls.some((c) => c.path === "/auth/renew"));

  // Advance past original 40s expiry: still signed in.
  await app.clock!.runFor(33_000);
  nowMs += 33_000;
  expect(app.count("id:login-password")).toBe(0);
});

test("Android passwordless session expiry and 401 on renew recover silently in place without visiting /login", async () => {
  const ttlMs = 20_000;
  let nowMs = Date.now();
  let loginSeq = 0;
  let serverExpiresAt = new Date(nowMs + ttlMs).toISOString();

  const { app, calls } = await openConsole({
    location: "/e/default/todo",
    platform: "android",
    password: false,
    clock: true,
    kv: { [AUTH_KEY]: JSON.stringify({ token: "token-initial", expiresAt: serverExpiresAt, account: "console" }) },
    api: {
      "POST /auth/login": () => {
        loginSeq += 1;
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { access_token: `token-recovered-${loginSeq}`, expires_at: serverExpiresAt, account: "console" } };
      },
      "GET /auth/me": () => ({ body: { account: "console", expires_at: serverExpiresAt } }),
      // Simulate server restart / pruned session rejecting the renewed token once with 401.
      "POST /auth/renew": (request: ApiRequest) => {
        const auth = String(request.headers.authorization || request.headers.Authorization || "");
        if (auth === "Bearer token-recovered-1") {
          return { status: 401, body: { error: "unauthorized" } };
        }
        serverExpiresAt = new Date(nowMs + ttlMs).toISOString();
        return { body: { ok: true, authenticated: true, expires_at: serverExpiresAt } };
      },
    },
  });

  await app.waitFor("id:todo-page");
  expect(app.count("id:login-submit")).toBe(0);

  // 1) Let the local TTL expire with zero user activity: recovers silently without mounting /login.
  nowMs += 21_000;
  await app.clock!.runFor(21_000);
  await app.waitUntil(() => app.storage()[AUTH_KEY]?.includes("token-recovered-1") === true);
  expect(app.shows("id:todo-page")).toBe(true);
  expect(app.count("id:login-submit")).toBe(0);
  expect(app.storage()[MOBILE_LOCATION_KEY]).toBe("/e/default/todo");

  // 2) Advance past throttle window and tap so POST /auth/renew returns 401: also recovers silently in place.
  nowMs += 6_000;
  await app.clock!.runFor(6_000);
  await app.press("id:mobile-nav-more");
  await app.waitUntil(() => calls.some((c) => c.path === "/auth/renew"));
  await app.waitUntil(() => app.storage()[AUTH_KEY]?.includes("token-recovered-2") === true);
  expect(app.count("id:login-submit")).toBe(0);
  expect(app.storage()[MOBILE_LOCATION_KEY]).toBe("/e/default/todo");
});

test("Android reopening on a stale /login?redirect against a passwordless console bypasses /login without mounting LoginPage", async () => {
  const reopened = await openConsole({
    location: `/login?redirect=${encodeURIComponent("/e/default/todo")}`,
    platform: "android",
    password: false,
    api: {
      // Delay /auth/config slightly so any accidental LoginPage mount would be observable.
      "GET /auth/config": { delay: 120, body: { password_required: false } },
    },
  });
  let sawLoginButton = false;
  for (let elapsed = 0; elapsed < 240; elapsed += 20) {
    if (reopened.app.count("id:login-submit") > 0) sawLoginButton = true;
    await reopened.app.wait(20);
  }
  await reopened.app.waitFor("id:todo-page");
  expect(sawLoginButton).toBe(false);
  expect(reopened.app.count("id:login-submit")).toBe(0);
  expect(reopened.app.storage()[MOBILE_LOCATION_KEY]).toBe("/e/default/todo");
});
