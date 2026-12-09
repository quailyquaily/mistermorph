// A rejection belongs to the session whose token the request carried: a 401 that comes back after
// the person has logged in again (a slow request of the session before) says nothing about the new
// session, and leaves it (lib/core/context.js `handleUnauthorized`).
import { expect, test } from "nsh/test";
import { type ApiRequest, openConsole } from "./harness";

const NOW = new Date().toISOString();
const UNAUTHORIZED = { status: 401, body: { error: "unauthorized" } };

test("a 401 for a request of the session before does not end the session logged in since", async () => {
  const expiresAt = new Date(Date.now() + 86400000).toISOString();
  let rejected = false;
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    password: true,
    kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-0", expiresAt, account: "console" }) },
    api: {
      "GET /proxy:/topics": {
        body: {
          items: [
            { id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW },
            { id: "topic-2", title: "Plans", created_at: NOW, updated_at: NOW },
          ],
        },
      },
      // The session ends while the other topic's history is asked for: that request is slow to say so.
      "GET /proxy:/tasks": (request: ApiRequest) => (request.uri?.includes("topic_id=topic-2") ? { delay: 3000, ...UNAUTHORIZED } : { body: { items: [] } }),
      "GET /auth/me": (_request: ApiRequest) => (rejected ? UNAUTHORIZED : { body: { account: "console", expires_at: expiresAt } }),
    },
  });
  await app.waitFor("id:chat-composer-input");

  // The other topic's history is asked for with the session that is about to end ...
  await app.host.send("morph.pop", { location: "/e/default/chat/topic-2" });
  await app.waitUntil(() => calls.some((call) => call.uri?.includes("topic_id=topic-2")));
  // ... and the next navigation's session check is told first that it has: the login page.
  rejected = true;
  await app.host.send("morph.pop", { location: "/e/default/settings/general" });
  await app.waitFor("id:login-password");
  rejected = false;
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:settings-logout");
  const logins = () => calls.filter((call) => call.method === "POST" && call.path === "/auth/login").length;
  expect(logins()).toBe(1);

  // The old session's slow request is answered now: 401. The new session stays.
  await app.wait(3500);
  expect(app.count("id:login-password")).toBe(0);
  expect(app.count("id:settings-logout")).toBe(1);
  expect(logins()).toBe(1);
});
