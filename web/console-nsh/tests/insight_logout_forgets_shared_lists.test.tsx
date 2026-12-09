// Logging out forgets what the session was shown, the lists every page shares included: the next
// login asks the agent for its contacts again instead of showing the ones the last session loaded
// (lib/logout.ts; lib/stores/contactsStore.js, lib/stores/personaStore.js, lib/core/resources.js).
import { expect, test } from "nsh/test";
import { type ApiRequest, openConsole } from "./harness";

const NOW = new Date().toISOString();

test("the contacts loaded in one session are asked for again after a logout and the next login", async () => {
  const expiresAt = new Date(Date.now() + 86400000).toISOString();
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    password: true,
    kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-1", expiresAt, account: "console" }) },
    api: {
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/contacts/list": { body: { items: [] } },
    },
  });
  const asked = () => calls.filter((call: ApiRequest) => call.uri?.split("?")[0] === "/contacts/list").length;
  await app.waitFor("id:chat-composer-input");
  await app.waitUntil(() => asked() === 1);

  await app.host.send("morph.pop", { location: "/e/default/settings/general" });
  await app.waitFor("id:settings-logout");
  await app.press("id:settings-logout");
  await app.waitFor("id:login-password");
  const before = asked();

  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:chat-composer-input");
  await app.wait(1000);
  expect(asked()).toBe(before + 1);
});
