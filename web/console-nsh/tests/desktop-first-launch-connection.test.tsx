// The desktop app's first launch (pages/login/ConnectionChoicePage.tsx, lib/platform.ts
// `awaitingConnectionChoice`): its host started no local core, says so in its boot data
// (`firstLaunchConnection`, an origin of "") and opens the Console on the choice between the local
// core and a remote server. The local core is asked of the host (`morph.desktop.useLocal`), which
// saves the choice, starts the core and opens the app again on it. A remote server goes on to
// onboarding's Remote server page (pages/login/RemoteServerPage.tsx): the host is never asked for the
// local core, nothing is saved before an address was checked, and Back comes to the choice again. A launch that is not a first one
// (a saved remote server, a running local core, no mark from the host, a browser) never shows it.
// The host's side of it (what a first launch is, what it saves) is desktop/nsh src/connection.rs
// and src/host.rs, with their own tests.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { type ApiRequest, LAST_SERVER_KEY, MOBILE_SERVER_KEY, openConsole, ORIGIN } from "./harness";
import { APPEARANCE_DONE, setupWorld, without } from "./setupStub";

const FEATURES = ["pickFile", "saveFile", "restart", "remoteServer"];
const REMOTE = "http://192.168.1.20:9080";
const CHOICE = "/connection-choice";

/** The values the app saved (`morph.kv.set`): as the next launch finds them. */
function saved(app: App) {
  const kv: Record<string, string> = {};
  for (const { name, data } of app.host.calls() as { name: string; data: any }[]) {
    if (name !== "morph.kv.set" || data?.area === "session") continue;
    kv[data.key] = typeof data.value === "string" ? data.value : "";
  }
  return kv;
}
/** How often the app asked its host for the local core. */
const localAsked = (app: App) => app.host.calls().filter((call) => call.name === "morph.desktop.useLocal").length;
const sentTo = (calls: ApiRequest[], host: string) => calls.filter((call) => String(call.url).includes(host));

/** A first launch as the host opens it: no local core, the mark, the choice's address. */
function openFresh(options: Parameters<typeof openConsole>[0] = {}) {
  return openConsole({
    runtime: "desktop",
    features: FEATURES,
    origin: "",
    location: CHOICE,
    boot: { firstLaunchConnection: true },
    host: { "morph.desktop.useLocal": true },
    ...options,
  });
}

async function chooseRemote(app: App) {
  await app.waitFor("id:connection-choice");
  await app.press("id:connection-choice-option-remote");
  await app.press("id:connection-choice-next");
  // The Remote server page, on the address.
  await app.waitFor("id:remote-server-input");
}

test("a first launch shows the title, the two places and Next, which waits for a choice", async () => {
  const { app, calls } = await openFresh();
  await app.waitFor("id:connection-choice");
  await app.waitFor("id:connection-choice-title");
  await app.waitFor("role:header[Where should Morph run?]");
  await app.waitFor("text:Run it on this computer, or connect to a Morph already running on another machine.");
  await app.waitFor("role:radiogroup[Where should Morph run?]");
  await app.waitFor("id:connection-choice-option-local >> text:This computer");
  await app.waitFor("id:connection-choice-option-remote >> text:Remote server");
  await app.waitFor("role:radio[This computer]");
  await app.waitFor("role:radio[Remote server]");
  // A title, the two names and Next: no line of description anywhere.
  expect(app.texts().filter((text) => text.trim() !== "").sort()).toEqual(["Next", "Remote server", "Run it on this computer, or connect to a Morph already running on another machine.", "This computer", "Where should Morph run?"]);
  // Nothing is chosen, so Next does nothing yet.
  expect(app.count("id:connection-choice-chosen-local")).toBe(0);
  expect(app.count("id:connection-choice-chosen-remote")).toBe(0);
  expect(app.enabled("id:connection-choice-next")).toBe(false);

  // A choice shows on its card, and can be changed before Next.
  await app.press("id:connection-choice-option-remote");
  await app.waitFor("id:connection-choice-chosen-remote");
  expect(app.enabled("id:connection-choice-next")).toBe(true);
  await app.press("id:connection-choice-option-local");
  await app.waitFor("id:connection-choice-chosen-local");
  expect(app.count("id:connection-choice-chosen-remote")).toBe(0);
  expect(app.enabled("id:connection-choice-next")).toBe(true);

  // Looking and choosing asked no server and no local core, and saved nothing.
  expect(calls).toHaveLength(0);
  expect(localAsked(app)).toBe(0);
  expect(saved(app)).toEqual({});
});

test("the choice is made from the keyboard", async () => {
  const { app } = await openFresh();
  await app.waitFor("id:connection-choice");
  await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  await app.waitFor("id:connection-choice-chosen-local");
  await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  await app.waitFor("id:connection-choice-chosen-remote");
  expect(app.count("id:connection-choice-chosen-local")).toBe(0);
  // Next, the next stop: on to the Remote server page.
  await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  await app.waitFor("id:remote-server-input");
});

test("the local core: Next asks the host to start it, and the app opened again on it goes on as any local run", async () => {
  const { app, calls } = await openFresh();
  await app.waitFor("id:connection-choice");
  await app.press("id:connection-choice-option-local");
  await app.press("id:connection-choice-next");
  await app.waitUntil(() => localAsked(app) === 1);
  // The host starts the core and opens the app again: the page waits for it, busy, and asks once.
  await app.wait(300);
  expect(app.shows("id:connection-choice")).toBe(true);
  expect(app.enabled("id:connection-choice-next")).toBe(false);
  expect(localAsked(app)).toBe(1);
  // No remote server was saved or asked on the way.
  expect(saved(app)[MOBILE_SERVER_KEY] || "").toBe("");
  expect(calls).toHaveLength(0);

  // What the host opens next: the core runs, the choice is saved, no mark. The automatic login
  // goes on as before, wherever the app is told it was.
  const again = await openConsole({
    runtime: "desktop",
    features: FEATURES,
    kv: { mistermorph_desktop_connection_v1: "local" },
    location: CHOICE,
  });
  await again.app.waitFor("id:nav-chat");
  expect(again.app.shows("id:connection-choice")).toBe(false);
  expect(again.calls.every((call) => String(call.url).startsWith(ORIGIN))).toBe(true);
});

test("the local core that the host cannot start says so and keeps the choice to try again", async () => {
  let refuse = true;
  const { app } = await openFresh({
    host: {
      "morph.desktop.useLocal": () => {
        if (refuse) throw new Error("save kv.json: disk full");
        return true;
      },
    },
  });
  await app.waitFor("id:connection-choice");
  await app.press("id:connection-choice-option-local");
  await app.press("id:connection-choice-next");
  await app.waitFor("id:connection-choice-error");
  await app.waitFor("role:alert");
  expect(app.shows("id:connection-choice-chosen-local")).toBe(true);
  expect(app.enabled("id:connection-choice-next")).toBe(true);
  refuse = false;
  await app.press("id:connection-choice-next");
  await app.waitFor("id:connection-choice-error", { state: "gone" });
  expect(app.enabled("id:connection-choice-next")).toBe(false);
});

test("a remote server: Next opens the Remote server page without the local core, and Back returns to the choice", async () => {
  const { app, calls } = await openFresh({ password: true });
  await chooseRemote(app);
  // The address is asked for at once, on a page of its own: there is nothing to log in to yet.
  await app.waitFor("role:header[Remote server]");
  expect(app.value("id:remote-server-input")).toBe("");
  expect(app.enabled("id:remote-server-next")).toBe(false);
  expect(app.shows("id:login-password")).toBe(false);
  // The desktop app has no scanner.
  expect(app.shows("id:remote-server-scan")).toBe(false);
  // Nothing was saved, asked of a server, or started.
  expect(saved(app)[MOBILE_SERVER_KEY] || "").toBe("");
  expect(calls).toHaveLength(0);
  expect(localAsked(app)).toBe(0);

  await app.press("id:remote-server-back");
  await app.waitFor("id:connection-choice");
  expect(app.enabled("id:connection-choice-next")).toBe(false);
  expect(saved(app)[MOBILE_SERVER_KEY] || "").toBe("");
  expect(localAsked(app)).toBe(0);
});

test("the Remote server page starts from the server last connected to, and saves an address that answers as the last one", async () => {
  const { app } = await openFresh({ password: true, kv: { [LAST_SERVER_KEY]: REMOTE } });
  await chooseRemote(app);
  // Not the saved server: only what the field starts from.
  expect(app.value("id:remote-server-input")).toBe(REMOTE);
  expect(app.enabled("id:remote-server-next")).toBe(true);
  expect(saved(app)[MOBILE_SERVER_KEY] || "").toBe("");
  await app.press("id:remote-server-next");
  await app.waitFor("id:login-password");
  expect(saved(app)[MOBILE_SERVER_KEY]).toBe(REMOTE);
  expect(saved(app)[LAST_SERVER_KEY]).toBe(REMOTE);
});

test("a remote server that is no address or does not answer says so; back at the choice the local core still works", async () => {
  const { app, calls } = await openFresh({
    password: true,
    api: { "GET /auth/config": (request) => (String(request.url).includes("192.168.1.99") ? { status: 502, body: {} } : { body: { password_required: true } }) },
  });
  await chooseRemote(app);
  // Not an http(s) address: said under the field, nothing asked or saved.
  await app.type("id:remote-server-input", "ftp://files.example.com");
  await app.press("id:remote-server-next");
  await app.waitFor("Enter the console's address (http:// or https://)");
  expect(calls).toHaveLength(0);
  // Nothing answers as a console there: said too, and the page stays for another address.
  await app.clear("id:remote-server-input");
  await app.type("id:remote-server-input", "192.168.1.99:9080");
  await app.press("id:remote-server-next");
  await app.waitUntil(() => sentTo(calls, "192.168.1.99").length === 1);
  await app.waitUntil(() => app.enabled("id:remote-server-input"));
  expect(app.shows("id:remote-server")).toBe(true);
  expect(app.texts().some((text) => text.includes("http://192.168.1.99:9080") && text.includes("HTTP 502"))).toBe(true);
  expect(saved(app)[MOBILE_SERVER_KEY] || "").toBe("");

  // Still a first launch: the way back is there, and the other choice works.
  await app.press("id:remote-server-back");
  await app.waitFor("id:connection-choice");
  expect(localAsked(app)).toBe(0);
  await app.press("id:connection-choice-option-local");
  await app.press("id:connection-choice-next");
  await app.waitUntil(() => localAsked(app) === 1);
  expect(saved(app)[MOBILE_SERVER_KEY] || "").toBe("");
});

test("a failed address can be corrected in place: the checked one is saved, logged in to, and opened on the next launch", async () => {
  const { app, calls } = await openFresh({
    api: { "GET /auth/config": (request) => (String(request.url).includes("192.168.1.99") ? { status: 502, body: {} } : { body: { password_required: false } }) },
  });
  await chooseRemote(app);
  await app.type("id:remote-server-input", "192.168.1.99:9080");
  await app.press("id:remote-server-next");
  await app.waitUntil(() => sentTo(calls, "192.168.1.99").length === 1);
  await app.waitUntil(() => app.enabled("id:remote-server-input"));
  await app.clear("id:remote-server-input");
  await app.type("id:remote-server-input", "192.168.1.20:9080");
  await app.press("id:remote-server-next");
  // Checked there, saved, and the console without a password logs in by itself: on to the app.
  await app.waitFor("id:nav-chat");
  expect(String(sentTo(calls, "192.168.1.20:9080")[0].url)).toBe(`${REMOTE}/api/auth/config`);
  expect(saved(app)[MOBILE_SERVER_KEY]).toBe(REMOTE);
  expect(calls.every((call) => String(call.url).startsWith(REMOTE) || String(call.url).includes("192.168.1.99"))).toBe(true);
  // The local core was never asked for, and no local choice was saved.
  expect(localAsked(app)).toBe(0);
  expect(saved(app).mistermorph_desktop_connection_v1).toBe(undefined);

  // The next launch finds the saved server: the host starts no core and sets no mark, and the
  // app opens on that server, also when told it was last at the choice.
  const again = await openConsole({ runtime: "desktop", features: FEATURES, origin: "", kv: saved(app), location: CHOICE });
  await again.app.waitFor("id:nav-chat");
  expect(again.app.shows("id:connection-choice")).toBe(false);
  expect(again.calls.length).toBeGreaterThan(0);
  expect(again.calls.every((call) => String(call.url).startsWith(REMOTE))).toBe(true);
  expect(localAsked(again.app)).toBe(0);
});

test("a saved remote server with a password: the login page has no way back to the choice", async () => {
  const { app } = await openFresh({ password: true });
  await chooseRemote(app);
  await app.type("id:remote-server-input", "192.168.1.20:9080");
  await app.press("id:remote-server-next");
  // On to the login page for that server's password.
  await app.waitFor("id:login-password");
  await app.waitFor(`id:login-server >> text:${REMOTE}`);
  // The choice is made: no way back to it, and the server is changed where it always was.
  expect(app.shows("id:remote-server")).toBe(false);
  await app.waitFor("role:button[Change server]");
  expect(saved(app)[MOBILE_SERVER_KEY]).toBe(REMOTE);
});

test("a launch that is not a first one never shows the choice", async () => {
  // An existing installation: its local core runs, the host sets no mark.
  const local = await openConsole({ runtime: "desktop", features: FEATURES, location: CHOICE });
  await local.app.waitFor("id:nav-chat");
  expect(local.app.shows("id:connection-choice")).toBe(false);
  expect(localAsked(local.app)).toBe(0);

  // The same at the address the app opens by itself, and on its login page: no way to the choice.
  const login = await openConsole({ runtime: "desktop", features: FEATURES, password: true, location: "/login" });
  await login.app.waitFor("id:login-password");
  await login.app.waitFor("id:login-server >> text:This computer");
  expect(login.app.shows("id:remote-server")).toBe(false);
  expect(login.app.shows("id:login-server-dialog")).toBe(false);

  // A mark beside a running local core, or beside a saved remote server, is no first launch.
  const running = await openConsole({ runtime: "desktop", features: FEATURES, boot: { firstLaunchConnection: true }, location: CHOICE });
  await running.app.waitFor("id:nav-chat");
  expect(running.app.shows("id:connection-choice")).toBe(false);
  const remote = await openFresh({ kv: { [MOBILE_SERVER_KEY]: REMOTE } });
  await remote.app.waitFor("id:nav-chat");
  expect(remote.app.shows("id:connection-choice")).toBe(false);
  expect(remote.calls.every((call) => String(call.url).startsWith(REMOTE))).toBe(true);
  expect(localAsked(remote.app)).toBe(0);

  // A browser has no such choice, whatever its address says.
  const web = await openConsole({ location: CHOICE, boot: { firstLaunchConnection: true } });
  await web.app.waitFor("id:nav-chat");
  expect(web.app.shows("id:connection-choice")).toBe(false);

  // Nor a Remote server page: the address opens the app, on the desktop's local core and in a browser.
  for (const opened of [
    await openConsole({ runtime: "desktop", features: FEATURES, location: "/connection-remote" }),
    await openConsole({ location: "/connection-remote" }),
  ]) {
    await opened.app.waitFor("id:nav-chat");
    expect(opened.app.shows("id:remote-server")).toBe(false);
  }
});

// Setup's first step, in the desktop app: Previous goes back to the choice of where it connects.
const SETUP_FIRST = "/e/default/setup/user";

test("Setup's first step on the local core: Previous opens the choice, and the local core again goes back to Setup", async () => {
  // A first run: no name and nothing of the agent set up.
  const { api } = setupWorld({ userName: "", local: without("llm", "persona", "soul") });
  const { app, calls } = await openConsole({ runtime: "desktop", features: FEATURES, location: SETUP_FIRST, api, kv: APPEARANCE_DONE });
  await app.waitFor("id:setup-stage-user");
  await app.waitFor("id:setup-actions >> text:Previous");
  await app.press("id:setup-previous");
  await app.waitFor("id:connection-choice");
  // Nothing is chosen at first, and the running local core is used again without the host.
  expect(app.enabled("id:connection-choice-next")).toBe(false);
  await app.press("id:connection-choice-option-local");
  await app.press("id:connection-choice-next");
  await app.waitFor("id:setup-stage-user");
  expect(localAsked(app)).toBe(0);
  expect(calls.every((call) => String(call.url).startsWith(ORIGIN))).toBe(true);
});

test("Setup's first step on the local core: Previous, then a remote server, asks for its address instead of logging in to the local core", async () => {
  const { api } = setupWorld();
  const { app } = await openConsole({ runtime: "desktop", features: FEATURES, location: SETUP_FIRST, api, kv: APPEARANCE_DONE });
  await app.waitFor("id:setup-stage-user");
  await app.press("id:setup-previous");
  await chooseRemote(app);
  // The address is asked for, and the local core's session does not log in by itself meanwhile.
  expect(app.value("id:remote-server-input")).toBe("");
  await app.wait(300);
  expect(app.shows("id:setup-page")).toBe(false);
  // Back comes to the choice again.
  await app.press("id:remote-server-back");
  await app.waitFor("id:connection-choice");
  expect(localAsked(app)).toBe(0);
});

test("Setup's first step on a remote server: Previous opens the Remote server page on its address, and the choice is behind it", async () => {
  const { api } = setupWorld();
  const { app } = await openConsole({
    runtime: "desktop",
    features: FEATURES,
    origin: "",
    location: SETUP_FIRST,
    api,
    kv: { ...APPEARANCE_DONE, [MOBILE_SERVER_KEY]: REMOTE },
    host: { "morph.desktop.useLocal": true },
  });
  await app.waitFor("id:setup-stage-user");
  await app.press("id:setup-previous");
  await app.waitFor("id:remote-server");
  // The address it was on, to correct or keep; forgotten until Next saves one again.
  expect(app.value("id:remote-server-input")).toBe(REMOTE);
  expect(saved(app)[MOBILE_SERVER_KEY] || "").toBe("");
  await app.press("id:remote-server-back");
  await app.waitFor("id:connection-choice");
  await app.press("id:connection-choice-option-local");
  await app.press("id:connection-choice-next");
  await app.waitUntil(() => localAsked(app) === 1);
});

test("Setup's first step has no Previous in a browser", async () => {
  const { api } = setupWorld();
  const web = await openConsole({ location: SETUP_FIRST, api, kv: APPEARANCE_DONE });
  await web.app.waitFor("id:setup-stage-user");
  await web.app.waitFor("id:setup-submit");
  expect(web.app.shows("id:setup-previous")).toBe(false);
});
