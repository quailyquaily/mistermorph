// Nothing written in a session is kept for another: logging out, and pointing the phone app at
// another server, forget the composer's drafts, their text (lib/core/chat-draft-memory.js) and
// each agent's last topic (lib/core/chat-topic-memory.js) with their files
// (lib/composerDrafts.ts `forgetKeptComposerDrafts`). A session the console rejected is not
// another one: the person logs in again and finds the draft.
import { expect, test } from "nsh/test";
import { type ApiRequest, openConsole } from "./harness";

const NOW = new Date().toISOString();
const INPUT = "id:chat-composer-input";
const DRAFT = "my half-written private note";

test("a draft typed before logging out is not in the composer after the next login", async () => {
  const expiresAt = new Date(Date.now() + 86400000).toISOString();
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    password: true,
    kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-1", expiresAt, account: "console" }) },
    api: {
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
      "GET /proxy:/tasks": { body: { items: [] } },
    },
  });
  await app.waitFor(INPUT);
  await app.type(INPUT, DRAFT);
  expect(app.value(INPUT)).toBe(DRAFT);

  // Settings › General, and Log out there.
  await app.host.send("morph.pop", { location: "/e/default/settings/general" });
  await app.waitFor("id:settings-logout");
  await app.press("id:settings-logout");
  await app.waitFor("id:login-password");
  expect(calls.filter((call) => call.method === "POST" && call.path === "/auth/logout").length).toBe(1);

  // The next session (the same person, or the next one at this device).
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor(INPUT);
  await app.host.send("morph.pop", { location: "/e/default/chat/topic-1" });
  await app.waitFor("text:Ops");
  await app.waitFor(INPUT);
  await app.wait(300);
  expect(app.value(INPUT)).toBe("");
});

/**
 * A chat with a draft typed in it, then a session the console no longer accepts: the login page.
 * On the web the next navigation finds out, in the phone app (`platform`) the topics' next poll.
 */
async function loginPageWithDraft(platform?: "android") {
  const expiresAt = new Date(Date.now() + 86400000).toISOString();
  let rejected = false;
  const opened = await openConsole({
    location: "/e/default/chat/topic-1",
    password: true,
    ...(platform ? { platform } : {}),
    kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-1", expiresAt, account: "console" }) },
    api: {
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /auth/me": (_request: ApiRequest) =>
        rejected ? { status: 401, body: { error: "unauthorized" } } : { body: { account: "console", expires_at: expiresAt } },
      "GET /proxy:/topics/activity": (_request: ApiRequest) => (rejected ? { status: 401, body: { error: "unauthorized" } } : { body: { items: [] } }),
    },
  });
  const { app } = opened;
  await app.waitFor(INPUT);
  await app.type(INPUT, DRAFT);
  rejected = true;
  if (!platform) await app.host.send("morph.pop", { location: "/e/default/settings/general" });
  await app.waitFor("id:login-password", { timeout: 12000 });
  rejected = false;
  return opened;
}

async function logInAndOpenTopic(app: Awaited<ReturnType<typeof openConsole>>["app"]) {
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:login-password", { state: "gone" });
  await app.host.send("morph.pop", { location: "/e/default/chat/topic-1" });
  await app.waitFor(INPUT);
  await app.wait(300);
}

test("a draft is still in the composer after a rejected session and the login that follows", async () => {
  const { app } = await loginPageWithDraft();
  await logInAndOpenTopic(app);
  expect(app.value(INPUT)).toBe(DRAFT);
});

test("a draft is not in the composer after the phone app was pointed at another server", async () => {
  const { app } = await loginPageWithDraft("android");
  // The page asks first whether this console logs in without a password; its buttons wait for that.
  await app.wait(1000);
  await app.press("id:login-server-open");
  await app.waitFor("id:login-server-input");
  await app.clear("id:login-server-input");
  await app.type("id:login-server-input", "192.168.1.20:9080");
  await app.press("id:login-server-save");
  await app.waitFor("id:login-server-dialog", { state: "gone" });
  await logInAndOpenTopic(app);
  expect(app.value(INPUT)).toBe("");
});
