// The desktop app's console server on the login page (pages/login/LoginPage.tsx, ServerDialog.tsx,
// lib/platform.ts `setServer` and `useLocalServer`): its own local core ("This computer") or a
// remote server. A remote server is checked, saved and talked to from then on; the app opens on it
// without starting its local core, which shows as an origin of "" from the host. Going back to the
// local core points the Console at it at once when it runs, and otherwise asks the host to start
// it (`morph.desktop.useLocal`), which opens the app again on it. A desktop host that cannot open
// on a remote server (no `remoteServer`) shows its own address and no choice, as before.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { type ApiRequest, LAST_SERVER_KEY, MOBILE_SERVER_KEY, openConsole, ORIGIN } from "./harness";

const FEATURES = ["pickFile", "saveFile", "restart", "remoteServer"];
const REMOTE = "http://192.168.1.20:9080";

/** The values the app saved (`morph.kv.set`): as the next launch finds them. */
function saved(app: App) {
  const kv: Record<string, string> = {};
  for (const { name, data } of app.host.calls() as { name: string; data: any }[]) {
    if (name !== "morph.kv.set" || data?.area === "session") continue;
    if (typeof data.value === "string") kv[data.key] = data.value;
    else kv[data.key] = "";
  }
  return kv;
}
const sentTo = (calls: ApiRequest[], host: string) => calls.filter((call) => String(call.url).includes(host));

async function openLogin(options: Parameters<typeof openConsole>[0] = {}) {
  const opened = await openConsole({ runtime: "desktop", features: FEATURES, password: true, location: "/login", ...options });
  await opened.app.waitFor("id:login-password");
  return opened;
}

test("on the local core the card says This computer; a remote server is checked, saved and logged in to", async () => {
  const { app, calls } = await openLogin();
  await app.waitFor("id:login-server >> text:This computer");
  expect(app.shows("id:insecure-banner")).toBe(false);
  await app.press("role:button[Change server]");
  await app.waitFor("id:login-server-dialog");
  await app.waitFor("Use the core built into this app, or connect to a morph console serve running elsewhere.");
  // This computer is chosen, with what it means; no address field and no scanner on the desktop.
  await app.waitFor("id:login-server-local-hint");
  expect(app.shows("id:login-server-input")).toBe(false);
  expect(app.shows("id:login-server-scan")).toBe(false);

  await app.press("id:login-server-place-remote");
  await app.waitFor("id:login-server-input");
  expect(app.value("id:login-server-input")).toBe("");
  expect(app.enabled("id:login-server-save")).toBe(false);
  expect(app.shows("id:login-server-scan")).toBe(false);
  await app.type("id:login-server-input", "192.168.1.20:9080");
  await app.press("id:login-server-save");
  await app.waitFor("id:login-server-dialog", { state: "gone" });
  expect(String(sentTo(calls, "192.168.1.20:9080")[0].url)).toBe(`${REMOTE}/api/auth/config`);
  expect(saved(app)[MOBILE_SERVER_KEY]).toBe(REMOTE);
  await app.waitFor(`id:login-server >> text:${REMOTE}`);
  // Plain HTTP across the network warns before the password is typed, unlike the local core.
  await app.waitFor("id:insecure-banner");

  // The password goes to the remote server, not to the local core.
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:nav-chat");
  expect(app.shows("id:insecure-banner")).toBe(true);
  const login = calls.find((call) => call.path === "/auth/login" && call.method === "POST" && call.json?.password === "secret");
  expect(String(login?.url)).toBe(`${REMOTE}/api/auth/login`);
});

test("opened on a remote server without the local core: going back asks the host to start it", async () => {
  const { app, calls } = await openLogin({ origin: "", kv: { [MOBILE_SERVER_KEY]: REMOTE }, host: { "morph.desktop.useLocal": true } });
  await app.waitFor(`id:login-server >> text:${REMOTE}`);
  // The page asked the remote server, not a local one.
  expect(calls.length).toBeGreaterThan(0);
  expect(calls.every((call) => String(call.url).startsWith(REMOTE))).toBe(true);

  await app.press("role:button[Change server]");
  await app.waitFor("id:login-server-input");
  expect(app.value("id:login-server-input")).toBe(REMOTE);
  await app.press("id:login-server-place-local");
  await app.waitFor("id:login-server-local-hint");
  await app.press("id:login-server-save");
  await app.waitUntil(() => app.host.calls().some((call) => call.name === "morph.desktop.useLocal"));
  expect(saved(app)[MOBILE_SERVER_KEY]).toBe("");
  // The app opens again on the started core: the dialog waits for it, busy.
  await app.wait(300);
  expect(app.shows("id:login-server-dialog")).toBe(true);
  expect(app.enabled("id:login-server-save")).toBe(false);
});

test("switched to a remote server in this run, back to the running local core at once", async () => {
  const { app, calls } = await openLogin({ kv: { [MOBILE_SERVER_KEY]: REMOTE } });
  await app.waitFor(`id:login-server >> text:${REMOTE}`);
  await app.waitFor("id:insecure-banner");
  await app.press("role:button[Change server]");
  await app.waitFor("id:login-server-input");
  await app.press("id:login-server-place-local");
  await app.press("id:login-server-save");
  await app.waitFor("id:login-server-dialog", { state: "gone" });
  await app.waitFor("id:login-server >> text:This computer");
  await app.waitFor("id:insecure-banner", { state: "gone" });
  expect(app.host.calls().some((call) => call.name === "morph.desktop.useLocal")).toBe(false);
  // The remote server is no longer the saved one, but its address is kept: the field starts from it.
  expect(saved(app)[MOBILE_SERVER_KEY]).toBe("");
  expect(saved(app)[LAST_SERVER_KEY]).toBe(REMOTE);
  await app.press("role:button[Change server]");
  await app.waitFor("id:login-server-place-remote");
  await app.press("id:login-server-place-remote");
  await app.waitFor("id:login-server-input");
  expect(app.value("id:login-server-input")).toBe(REMOTE);
  await app.press("id:login-server-place-local");
  await app.press("id:login-server-save");
  await app.waitFor("id:login-server-dialog", { state: "gone" });
  const before = calls.length;
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:nav-chat");
  expect(calls.slice(before).every((call) => String(call.url).startsWith(ORIGIN))).toBe(true);
});

test("a desktop host that cannot open on a remote server shows its own address and no choice", async () => {
  const { app } = await openLogin({ features: ["pickFile", "saveFile"] });
  await app.waitFor(`id:login-server >> text:${ORIGIN}`);
  expect(app.shows("id:login-server-open")).toBe(false);
});

test("an HTTPS remote server or a local SSH tunnel shows no unencrypted-connection banner", async () => {
  const https = await openLogin({ kv: { [MOBILE_SERVER_KEY]: "https://morph.example.com" } });
  await https.app.waitFor("id:login-server >> text:https://morph.example.com");
  expect(https.app.shows("id:insecure-banner")).toBe(false);

  const tunnel = await openLogin({ kv: { [MOBILE_SERVER_KEY]: "http://localhost:19080" } });
  await tunnel.app.waitFor("id:login-server >> text:http://localhost:19080");
  expect(tunnel.app.shows("id:insecure-banner")).toBe(false);
});
