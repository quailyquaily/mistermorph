// The login page's password field (pages/login/LoginPage.tsx): there for a console that asks for a
// password, and not there at all (no label, no field, no eye, no line under it) for one that says
// it has none (`GET /auth/config`, `password_required: false`, what the automatic login goes by
// too: lib/core/context.js). Such a console logs in by itself, so its login page is only seen where
// that is held back: after a logout by hand (logout-stays.test.tsx) and at /login?stay. A console
// that could not be asked keeps the field: one that needs a password is never left without it.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { type ApiHandler, type ApiRequest, openConsole } from "./harness";

const QUIET = {
  "GET /proxy:/topics": { body: { items: [] } },
  "GET /proxy:/tasks": { body: { items: [] } },
  "GET /proxy:/todo/tasks": { body: { items: [] } },
};
const logins = (calls: ApiRequest[]) => calls.filter((call) => call.path === "/auth/login");
const asked = (calls: ApiRequest[]) => calls.filter((call) => call.path === "/auth/config").length;

/** The login page, kept open (`?stay`), once the console was asked whether it has a password. */
async function openLogin(options: { password?: boolean; api?: Record<string, ApiHandler>; kv?: Record<string, string> } = {}) {
  const opened = await openConsole({ location: "/login?stay=1", password: options.password, kv: options.kv, api: { ...QUIET, ...options.api } });
  await opened.app.waitFor("id:login-submit");
  await opened.app.waitUntil(() => asked(opened.calls) > 0);
  await opened.app.wait(200);
  return opened;
}

/** Everything of the password on the page. */
const passwordParts = (app: App) => ({
  field: app.count("id:login-password"),
  box: app.count("id:login-password-fieldbox") + app.count("id:login-password-fieldbox-invalid"),
  reveal: app.count("id:login-password-reveal"),
  error: app.count("id:login-password-error"),
  label: app.texts().filter((text) => text.toLowerCase() === "password").length,
});
const NONE = { field: 0, box: 0, reveal: 0, error: 0, label: 0 };

test("a console without a password shows no password field, and Log in alone logs in", async () => {
  const { app, calls } = await openLogin();
  expect(passwordParts(app)).toEqual(NONE);
  // The rest of the card is as ever.
  expect(app.shows("id:login-server")).toBe(true);
  expect(app.shows("id:login-submit")).toBe(true);
  // Kept open: nobody was logged in behind the page.
  expect(logins(calls)).toHaveLength(0);

  await app.press("id:login-submit");
  await app.waitFor("id:nav-chat");
  expect(logins(calls)).toHaveLength(1);
  // No password was made up for it: the login says only what device this is.
  expect(Object.keys(logins(calls)[0].json)).toEqual(["device"]);
  expect(logins(calls)[0].json.device).toMatchObject({ name: "", platform: "web" });
  expect(logins(calls)[0].json.device.id).toMatch(/^[0-9a-f]{32}$/);
});

test("after a logout by hand a console without a password shows no password field either", async () => {
  const { app, calls } = await openConsole({ location: "/e/default/settings/general", api: QUIET });
  await app.waitFor("id:settings-logout");
  await app.press("id:settings-logout");
  await app.waitFor("id:login-submit");
  await app.waitFor("id:login-password", { state: "gone" });
  await app.wait(400);
  expect(passwordParts(app)).toEqual(NONE);
  expect(app.texts()).not.toContain("Please enter password");

  await app.press("id:login-submit");
  await app.waitFor("id:nav-chat");
  expect(logins(calls)).toHaveLength(2);
  expect(app.texts()).not.toContain("Please enter password");
});

test("a console with a password shows the field, asks for it, and takes it", async () => {
  const { app, calls } = await openLogin({ password: true });
  expect(passwordParts(app)).toEqual({ field: 1, box: 1, reveal: 1, error: 0, label: 1 });

  await app.press("id:login-submit");
  await app.waitFor("Please enter password");
  expect(app.count("id:login-password-error")).toBe(1);
  expect(app.count("id:login-password-fieldbox-invalid")).toBe(1);
  expect(logins(calls)).toHaveLength(0);

  await app.type("id:login-password", "nope");
  await app.press("id:login-submit");
  await app.waitFor("Incorrect password");
  await app.clear("id:login-password");
  await app.type("id:login-password", "secret");
  await app.press("id:login-submit");
  await app.waitFor("id:nav-chat");
});

test("a console that cannot be asked keeps the password field", async () => {
  const cases: Record<string, ApiHandler> = {
    "an error answer": { status: 503, body: { error: "starting" } },
    "no answer": { error: "connect ECONNREFUSED" },
    "an answer that does not say": { body: {} },
    "an answer that is not a plain no": { body: { password_required: "false" } },
  };
  for (const [name, handler] of Object.entries(cases)) {
    const { app } = await openLogin({ api: { "GET /auth/config": handler } });
    expect({ name, ...passwordParts(app) }).toEqual({ name, field: 1, box: 1, reveal: 1, error: 0, label: 1 });
    // And still works: a password can be typed.
    await app.type("id:login-password", "secret");
    expect(app.value("id:login-password")).toBe("secret");
  }
  // Also where the page was opened without `?stay` and the automatic login could not ask.
  const kept = await openConsole({ location: "/login", api: { ...QUIET, "GET /auth/config": { status: 503, body: { error: "starting" } } } });
  await kept.app.waitFor("id:login-submit");
  await kept.app.waitUntil(() => asked(kept.calls) > 1);
  await kept.app.wait(300);
  expect(passwordParts(kept.app)).toEqual({ field: 1, box: 1, reveal: 1, error: 0, label: 1 });
});

test("a console that says it has no password but refuses the login gets the field back, with the error on it", async () => {
  const { app } = await openLogin({
    api: { "POST /auth/login": (request) => (request.json?.password === "secret" ? { body: { access_token: "token-1", expires_at: new Date(Date.now() + 86400000).toISOString(), account: "console" } } : { status: 401, body: { error: "invalid password" } }) },
  });
  expect(passwordParts(app)).toEqual(NONE);
  await app.press("id:login-submit");
  await app.waitFor("id:login-password");
  await app.waitFor("id:login-password-error");
  expect(app.count("id:login-server-error")).toBe(0);
  // And it logs in from there.
  await app.type("id:login-password", "secret");
  await app.press("id:login-submit");
  await app.waitFor("id:nav-chat");
});

test("a server failure without a password field is told under the server, and the field stays away", async () => {
  let down = true;
  const { app } = await openLogin({
    api: {
      "POST /auth/login": () => (down ? { status: 502, body: { error: "bad gateway" } } : { body: { access_token: "token-1", expires_at: new Date(Date.now() + 86400000).toISOString(), account: "console" } }),
    },
  });
  await app.press("id:login-submit");
  await app.waitFor("id:login-server-error");
  expect(passwordParts(app)).toEqual(NONE);
  down = false;
  await app.press("id:login-submit");
  await app.waitFor("id:nav-chat");
});
