// Logging out by hand keeps the login page, also for a console without a password, which otherwise
// logs in by itself (lib/logout.ts, lib/stores/authStore.js, lib/core/context.js
// `ensureConsoleSession`): until Log in is pressed, which needs no password there, and also after the
// app is opened again. Only a logout by hand does this: a first launch logs in by itself as before.
// The page a console without a password stays on has no password field (login-no-password.test.tsx).
import { expect, test } from "nsh/test";
import { type ApiRequest, openConsole } from "./harness";

const QUIET = {
  "GET /proxy:/topics": { body: { items: [] } },
  "GET /proxy:/tasks": { body: { items: [] } },
  "GET /proxy:/todo/tasks": { body: { items: [] } },
};

const logins = (calls: ApiRequest[]) => calls.filter((call) => call.path === "/auth/login").length;

/** The values the app saved (`morph.kv.set`), on top of those it opened with: as the next launch finds them. */
function saved(app: { host: { calls(): { name: string; data: any }[] } }, start: Record<string, string> = {}) {
  const kv = { ...start };
  for (const { name, data } of app.host.calls()) {
    if (name !== "morph.kv.set" || data?.area === "session") continue;
    if (typeof data.value === "string") kv[data.key] = data.value;
    else delete kv[data.key];
  }
  return kv;
}

test("after a logout a console without a password stays on the login page until Log in is pressed", async () => {
  const { app, calls } = await openConsole({ location: "/e/default/settings/general", api: QUIET });
  // A first launch: in by itself.
  await app.waitFor("id:settings-logout");
  expect(logins(calls)).toBe(1);

  await app.press("id:settings-logout");
  await app.waitFor("id:login-submit");
  await app.wait(800);
  // Not logged in again behind the user's back.
  expect(logins(calls)).toBe(1);
  expect(app.shows("id:login-submit")).toBe(true);
  // Nothing to type a password in: the console has none.
  expect(app.count("id:login-password")).toBe(0);

  // Log in alone is enough here.
  await app.press("role:button[Log in]");
  await app.waitFor("id:nav-chat");
  expect(logins(calls)).toBe(2);
  expect(app.texts()).not.toContain("Please enter password");
});

test("the logout holds when the app is opened again, and a login ends it", async () => {
  const first = await openConsole({ location: "/e/default/settings/general", api: QUIET });
  await first.app.waitFor("id:settings-logout");
  await first.app.press("id:settings-logout");
  await first.app.waitFor("id:login-submit");

  // Opened again where it was left, and at a page that needs a session: the login page, no login.
  const kv = saved(first.app);
  expect(kv.mistermorph_console_auth_v1).toBe(undefined);
  for (const location of ["/login", "/e/default/chat"]) {
    const again = await openConsole({ location, kv, api: QUIET });
    await again.app.waitFor("id:login-submit");
    await again.app.wait(600);
    expect({ location, logins: logins(again.calls) }).toEqual({ location, logins: 0 });
  }

  // Logging in ends it: the next launch logs in by itself again.
  const third = await openConsole({ location: "/login", kv, api: QUIET });
  await third.app.waitFor("id:login-submit");
  await third.app.press("role:button[Log in]");
  await third.app.waitFor("id:nav-chat");
  const fourth = await openConsole({ location: "/", kv: { ...saved(third.app, kv), mistermorph_console_auth_v1: "" }, api: QUIET });
  await fourth.app.waitFor("id:nav-chat");
  expect(logins(fourth.calls)).toBe(1);
});

test("a console with a password still asks for it after a logout", async () => {
  const expiresAt = new Date(Date.now() + 86400000).toISOString();
  const { app } = await openConsole({
    location: "/e/default/settings/general",
    password: true,
    kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-1", expiresAt, account: "console" }) },
    api: QUIET,
  });
  await app.waitFor("id:settings-logout");
  await app.press("id:settings-logout");
  await app.waitFor("id:login-password");
  await app.press("role:button[Log in]");
  await app.waitFor("Please enter password");
});
