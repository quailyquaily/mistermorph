// What a failed login says, and where (pages/login/LoginPage.tsx, lib/core/request-error.js): a
// connection that failed is the server's, told under its address in written words with the raw
// error folded away, and never marks the password field or loses the typed password; a password
// that was not taken is the password field's alone, in one line. The page goes by the error's type
// (no answer, or an answer's status) and by what the Android app's native part diagnosed
// (`morph.net.diagnose`), never by the error's words: the stubs here word their errors misleadingly
// on purpose.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { type ApiHandler, MOBILE_SERVER_KEY, openConsole } from "./harness";

const TAILNET = "http://nest.tail5e263.ts.net:10060";
/** What Android's HttpURLConnection says of a name that does not resolve: never shown as the message. */
const RAW_DNS = 'Unable to resolve host "nest.tail5e263.ts.net": No address associated with hostname';

interface LoginOptions {
  server?: string;
  /** What the native part answers `morph.net.diagnose` with; without it, it does not answer. */
  diagnosis?: Record<string, unknown>;
  api?: Record<string, ApiHandler>;
  language?: string;
  platform?: "android" | "ios";
  width?: number;
  height?: number;
}

async function openLogin(options: LoginOptions = {}) {
  const opened = await openConsole({
    platform: options.platform ?? "android",
    password: true,
    location: "/login",
    width: options.width,
    height: options.height,
    kv: { [MOBILE_SERVER_KEY]: options.server ?? TAILNET, ...(options.language ? { "quail-language": options.language } : {}) },
    host: options.diagnosis ? { "morph.net.diagnose": options.diagnosis } : undefined,
    api: options.api,
  });
  await opened.app.waitFor("id:login-password");
  return opened;
}

async function logIn(app: App, password = "secret") {
  if (password) await app.type("id:login-password", password);
  await app.press("id:login-submit");
}

/** Whether the password's box is drawn as wrong (components/ui.tsx names it by that). */
const passwordMarked = (app: App) => app.count("id:login-password-fieldbox-invalid") > 0;
const serverSays = (app: App, text: string) => app.shows(`id:login-server-error >> text:${text}`);

test("an unresolvable host is told under the server, leaves the password field unmarked and the typed password in it", async () => {
  const { app, calls } = await openLogin({
    diagnosis: { kind: "dns", detail: "java.net.UnknownHostException: nest.tail5e263.ts.net" },
    api: { "POST /auth/login": { error: RAW_DNS } },
  });
  await logIn(app, "my typed password");
  await app.waitFor("id:login-server-error");
  // Written words: a title and what to do, for a Tailscale name the thing most often wrong with it.
  expect(serverSays(app, "Server not found")).toBe(true);
  expect(serverSays(app, "Check that Tailscale is connected and the address is right, then try again.")).toBe(true);
  // Not the exception, anywhere on the page.
  expect(app.texts().filter((text) => text.includes("Unable to resolve host") || text.includes("UnknownHostException"))).toEqual([]);
  // The password field: no line under it, its box as before, and what was typed still there.
  expect(app.count("id:login-password-error")).toBe(0);
  expect(passwordMarked(app)).toBe(false);
  expect(app.count("id:login-password-fieldbox")).toBe(1);
  expect(app.value("id:login-password")).toBe("my typed password");
  // The address is still the card's, in full and in one text.
  expect(app.shows(`id:login-server >> text:${TAILNET}`)).toBe(true);
  // The native part was asked about the console's own address.
  const asked = app.host.calls().filter((call) => call.name === "morph.net.diagnose");
  expect(asked.map((call) => call.data)).toEqual([{ url: `${TAILNET}/api/auth/config` }]);
  expect(calls.filter((call) => call.path === "/auth/login")).toHaveLength(1);
});

test("the raw error is folded away under Show details, and can be shown and hidden", async () => {
  const { app } = await openLogin({
    diagnosis: { kind: "dns", detail: "java.net.UnknownHostException: nest.tail5e263.ts.net" },
    api: { "POST /auth/login": { error: RAW_DNS } },
  });
  await logIn(app);
  await app.waitFor("role:button[Show details]");
  expect(app.count("id:login-server-error-raw")).toBe(0);
  await app.press("role:button[Show details]");
  await app.waitFor("id:login-server-error-raw");
  // What the transport said (as nsh's fetch words it) and what the native part did, each once.
  expect(app.texts().filter((text) => text.includes("Unable to resolve host"))).toEqual([`Network request failed: ${RAW_DNS}\njava.net.UnknownHostException: nest.tail5e263.ts.net`]);
  await app.press("role:button[Hide details]");
  await app.waitFor("id:login-server-error-raw", { state: "gone" });
  await app.waitFor("role:button[Show details]");
  // A new failure starts folded again.
  await app.press("role:button[Show details]");
  await app.waitFor("id:login-server-error-raw");
  await app.press("id:login-submit");
  await app.waitFor("role:button[Show details]");
  expect(app.count("id:login-server-error-raw")).toBe(0);
});

test("each kind of failed connection has its own words, and one nobody diagnosed is only unreachable", async () => {
  const cases: { diagnosis?: Record<string, unknown>; title: string; hint: string }[] = [
    { diagnosis: { kind: "dns" }, title: "Server not found", hint: "Check the server address, then try again." },
    { diagnosis: { kind: "timeout" }, title: "The server didn't respond", hint: "Check your connection and that the server is running, then try again." },
    { diagnosis: { kind: "refused" }, title: "Couldn't connect to the server", hint: "Check the port and that the server is running, then try again." },
    { diagnosis: { kind: "tls" }, title: "Secure connection failed", hint: "Check whether the address should start with http:// or https:// and that the server's certificate is valid." },
    // The native part does not know, answers something else, says the server answers now, or is not there.
    { diagnosis: { kind: "unknown" }, title: "Couldn't reach the server", hint: "Check the address and your connection, then try again." },
    { diagnosis: { kind: "weather" }, title: "Couldn't reach the server", hint: "Check the address and your connection, then try again." },
    { diagnosis: { kind: "http", status: 200 }, title: "Couldn't reach the server", hint: "Check the address and your connection, then try again." },
    { title: "Couldn't reach the server", hint: "Check the address and your connection, then try again." },
  ];
  for (const item of cases) {
    // The transport's words name another failure than the diagnosis: they decide nothing.
    const { app } = await openLogin({ server: "http://192.168.1.20:9080", diagnosis: item.diagnosis, api: { "POST /auth/login": { error: "invalid password (HTTP 401)" } } });
    await logIn(app);
    await app.waitFor("id:login-server-error");
    expect({ diagnosis: item.diagnosis, title: serverSays(app, item.title), hint: serverSays(app, item.hint) }).toEqual({
      diagnosis: item.diagnosis,
      title: true,
      hint: true,
    });
    expect({ diagnosis: item.diagnosis, marked: passwordMarked(app), line: app.count("id:login-password-error") }).toEqual({ diagnosis: item.diagnosis, marked: false, line: 0 });
    expect(app.value("id:login-password")).toBe("secret");
  }
});

test("the Tailscale line is for a Tailscale name whose connection failed, not for another host or a TLS failure", async () => {
  const tailscale = "Check that Tailscale is connected and the address is right, then try again.";
  for (const item of [
    { server: TAILNET, diagnosis: { kind: "timeout" }, says: true },
    { server: TAILNET, diagnosis: { kind: "refused" }, says: true },
    { server: TAILNET, diagnosis: undefined, says: true },
    { server: TAILNET, diagnosis: { kind: "tls" }, says: false },
    { server: "http://ts.net.example.com:9080", diagnosis: { kind: "dns" }, says: false },
  ]) {
    const { app } = await openLogin({ server: item.server, diagnosis: item.diagnosis, api: { "POST /auth/login": { error: "x" } } });
    await logIn(app);
    await app.waitFor("id:login-server-error");
    expect({ ...item, says: serverSays(app, tailscale) }).toEqual(item);
  }
});

test("a server that answers with an error is the server's too: a 5xx by its status, anything unexpected as not recognised", async () => {
  for (const item of [
    // Worded as a wrong password: the status decides.
    { status: 502, error: "invalid password", title: "The server ran into a problem", hint: "It answered with an error (502). Try again in a moment.", raw: "HTTP 502: invalid password" },
    { status: 500, error: "", title: "The server ran into a problem", hint: "It answered with an error (500). Try again in a moment.", raw: "HTTP 500" },
    { status: 404, error: "not found", title: "Couldn't log in", hint: "Check the server address, then try again.", raw: "HTTP 404: not found" },
    // A server that cannot read its saved password names that by a code: it has its own words.
    {
      status: 503,
      error: "the saved console password cannot be read",
      code: "config_unavailable",
      title: "The server cannot read its saved password",
      hint: "Its saved settings are unavailable right now, so it takes no logins. Try again once the server is repaired and restarted.",
      raw: "HTTP 503: the saved console password cannot be read",
    },
  ]) {
    const body = { ...(item.error ? { error: item.error } : {}), ...("code" in item ? { code: item.code } : {}) };
    const { app } = await openLogin({ api: { "POST /auth/login": { status: item.status, body } } });
    await logIn(app);
    await app.waitFor("id:login-server-error");
    expect({ status: item.status, title: serverSays(app, item.title), hint: serverSays(app, item.hint) }).toEqual({ status: item.status, title: true, hint: true });
    expect({ status: item.status, marked: passwordMarked(app), line: app.count("id:login-password-error") }).toEqual({ status: item.status, marked: false, line: 0 });
    expect(app.value("id:login-password")).toBe("secret");
    // The server answered: nothing to diagnose.
    expect(app.host.calls().filter((call) => call.name === "morph.net.diagnose")).toHaveLength(0);
    await app.press("role:button[Show details]");
    await app.waitFor(`id:login-server-error-raw >> text:${item.raw}`);
  }
});

test("a wrong password marks the password field alone, with one line", async () => {
  // Worded as a DNS failure: the 401 decides.
  const { app } = await openLogin({ api: { "POST /auth/login": { status: 401, body: { error: RAW_DNS } } } });
  await logIn(app, "nope");
  await app.waitFor("id:login-password-error >> text:Incorrect password");
  expect(passwordMarked(app)).toBe(true);
  expect(app.count("id:login-server-error")).toBe(0);
  expect(app.texts().filter((text) => text.includes("Unable to resolve host"))).toEqual([]);
  expect(app.count("role:button[Show details]")).toBe(0);
  expect(app.value("id:login-password")).toBe("nope");

  // No password at all: the password field's as well.
  const empty = await openLogin();
  await logIn(empty.app, "");
  await empty.app.waitFor("id:login-password-error >> text:Please enter password");
  expect({ marked: passwordMarked(empty.app), server: empty.app.count("id:login-server-error") }).toEqual({ marked: true, server: 0 });

  // Too many attempts (429) is the server taking no logins, not a rejected password: the server's,
  // as anything not recognised, and the password field stays as it is.
  const locked = await openLogin({ api: { "POST /auth/login": { status: 429, body: { error: "too many failed attempts" } } } });
  await logIn(locked.app);
  await locked.app.waitFor("id:login-server-error >> text:Couldn't log in");
  expect({ marked: passwordMarked(locked.app), line: locked.app.count("id:login-password-error") }).toEqual({ marked: false, line: 0 });
  expect(locked.app.value("id:login-password")).toBe("secret");
  await locked.app.press("role:button[Show details]");
  await locked.app.waitFor("id:login-server-error-raw >> text:HTTP 429: too many failed attempts");
});

test("without a password typed, a console that cannot be reached is still the server's failure", async () => {
  const { app } = await openLogin({ diagnosis: { kind: "refused" }, api: { "GET /auth/config": { error: "Connection refused" } } });
  await app.press("id:login-submit");
  await app.waitFor("id:login-server-error >> text:Couldn't connect to the server");
  expect({ marked: passwordMarked(app), line: app.count("id:login-password-error") }).toEqual({ marked: false, line: 0 });
  expect(app.texts().includes("Please enter password")).toBe(false);
});

test("logging in again clears what was said, typing a password only the password's line, and a changed server the server's", async () => {
  let answer: "offline" | "wrong" = "offline";
  const { app } = await openLogin({
    diagnosis: { kind: "dns" },
    api: {
      "POST /auth/login": () => (answer === "offline" ? { error: RAW_DNS } : { status: 401, body: { error: "invalid credentials" } }),
    },
  });
  await logIn(app, "one");
  await app.waitFor("id:login-server-error");

  // Typing a password leaves what was said of the server.
  await app.type("id:login-password", "two");
  expect(app.value("id:login-password")).toBe("onetwo");
  expect(app.count("id:login-server-error")).toBe(1);

  // Logging in again: the server's error goes, and what this login failed of takes its place.
  answer = "wrong";
  await app.press("id:login-submit");
  await app.waitFor("id:login-password-error");
  expect(app.count("id:login-server-error")).toBe(0);
  expect(passwordMarked(app)).toBe(true);

  // Typing clears the password's line and its mark.
  await app.type("id:login-password", "3");
  await app.waitFor("id:login-password-error", { state: "gone" });
  expect(passwordMarked(app)).toBe(false);

  // A server error again, then another server: nothing of the last one stays, and the password does.
  answer = "offline";
  await app.press("id:login-submit");
  await app.waitFor("id:login-server-error");
  await app.press("id:login-server-open");
  await app.waitFor("id:login-server-input");
  await app.clear("id:login-server-input");
  await app.type("id:login-server-input", "192.168.1.20:9080");
  await app.press("id:login-server-save");
  await app.waitFor("id:login-server-dialog", { state: "gone" });
  await app.waitFor("id:login-server >> text:http://192.168.1.20:9080");
  expect(app.count("id:login-server-error")).toBe(0);
  expect(app.count("id:login-password-error")).toBe(0);
  expect(app.value("id:login-password")).toBe("onetwo3");
});

test("closing the server dialog without saving keeps what was said of the server", async () => {
  const { app } = await openLogin({ diagnosis: { kind: "dns" }, api: { "POST /auth/login": { error: RAW_DNS } } });
  await logIn(app);
  await app.waitFor("id:login-server-error");
  await app.press("id:login-server-open");
  await app.waitFor("id:login-server-input");
  await app.press("role:button[Cancel]");
  await app.waitFor("id:login-server-dialog", { state: "gone" });
  expect(app.count("id:login-server-error")).toBe(1);
});

test("the errors read in the interface's language", async () => {
  const offline = await openLogin({ language: "zh", diagnosis: { kind: "dns" }, api: { "POST /auth/login": { error: RAW_DNS } } });
  await logIn(offline.app);
  await offline.app.waitFor("id:login-server-error >> text:找不到服务器");
  expect(serverSays(offline.app, "请确认 Tailscale 已连接且地址正确，然后重试。")).toBe(true);
  await offline.app.waitFor("role:button[显示详情]");
  expect(offline.app.texts().filter((text) => text.includes("Unable to resolve host"))).toEqual([]);

  const wrong = await openLogin({ language: "zh" });
  await logIn(wrong.app, "nope");
  await wrong.app.waitFor("id:login-password-error >> text:密码不正确");
});

test("the iPhone app, which has no native part to ask, says the server could not be reached", async () => {
  const { app } = await openLogin({ platform: "ios", api: { "POST /auth/login": { error: "The Internet connection appears to be offline." } } });
  await logIn(app);
  await app.waitFor("id:login-server-error >> text:Couldn't reach the server");
  expect(passwordMarked(app)).toBe(false);
  expect(app.value("id:login-password")).toBe("secret");
});

// The card's spacing, in points: 8 from a label to what it names, 24 between the server box and
// the password, 6 from the password field to its line, 20 above the button. A server error expands
// the server box downward, pushing what follows down by what it adds.
test("the card keeps its spacing with and without an error, and an error pushes what follows down", async () => {
  let answer: "offline" | "wrong" = "offline";
  const { app } = await openLogin({
    diagnosis: { kind: "dns" },
    api: { "POST /auth/login": () => (answer === "offline" ? { error: RAW_DNS } : { status: 401, body: { error: "invalid credentials" } }) },
  });
  const box = (id: string) => {
    const at = app.layout(`id:${id}`)!;
    return { top: at.y, bottom: at.y + at.height, left: at.x, right: at.x + at.width, height: at.height, width: at.width };
  };
  const gap = (above: string, below: string) => Math.round(box(below).top - box(above).bottom);
  const passwordBox = () => (passwordMarked(app) ? "login-password-fieldbox-invalid" : "login-password-fieldbox");
  const passwordLabelBottom = () => {
    const label = app.layout("text:PASSWORD")!;
    return label.y + label.height;
  };

  // No error: the server readout box, 24pt, the password's label, 8pt, its field, 20pt, the button.
  await app.waitFor("id:login-server-box");
  const before = { serverBox: box("login-server-box"), address: box("login-server-address"), field: box(passwordBox()), submit: box("login-submit") };
  expect(Math.round(passwordLabelBottom() - app.layout("text:PASSWORD")!.height - before.serverBox.bottom)).toBe(24);
  expect(Math.round(before.field.top - passwordLabelBottom())).toBe(8);
  expect(gap(passwordBox(), "login-submit")).toBe(20);
  // The address has the readout box's width, on one line.
  expect(Math.round(before.address.height)).toBeLessThanOrEqual(18);
  // Change server is a 32pt icon button at the end of the Console head row, aligned to the card's inner edge.
  const change = box("login-server-open");
  const head = app.layout("role:header[CONSOLE]")!;
  expect(Math.abs(change.top + change.height / 2 - (head.y + head.height / 2))).toBeLessThanOrEqual(1);
  expect(change.left).toBeGreaterThan(head.x + head.width);
  expect(Math.abs(change.right - before.serverBox.right)).toBeLessThanOrEqual(1);
  const label = app.layout("id:login-server >> text:SERVER")!;
  expect(Math.round(before.serverBox.top - (label.y + label.height))).toBe(8);

  // A server error: framed inside login-server-box below the address strip, still 24pt above PASSWORD.
  await logIn(app);
  await app.waitFor("id:login-server-error");
  const withServer = { serverBox: box("login-server-box"), error: box("login-server-error"), field: box(passwordBox()), submit: box("login-submit") };
  expect(withServer.error.top).toBeGreaterThanOrEqual(before.address.bottom);
  expect(withServer.error.bottom).toBeLessThanOrEqual(withServer.serverBox.bottom + 0.5);
  expect(Math.round(passwordLabelBottom() - app.layout("text:PASSWORD")!.height - withServer.serverBox.bottom)).toBe(24);
  expect(gap(passwordBox(), "login-submit")).toBe(20);
  // Everything after login-server-box moved down in the card by the exact height added to the server box.
  const added = withServer.serverBox.height - before.serverBox.height;
  expect(added).toBeGreaterThan(40);
  expect(Math.abs((withServer.field.top - withServer.serverBox.top) - (before.field.top - before.serverBox.top) - added)).toBeLessThanOrEqual(1);
  expect(Math.abs((withServer.submit.top - withServer.serverBox.top) - (before.submit.top - before.serverBox.top) - added)).toBeLessThanOrEqual(1);
  // The error's own parts: 15pt icon + 8pt gap before the 13pt/18pt title and 12pt/17.4pt hint, plus the compact details toggle.
  const title = box("login-server-error-title");
  const hint = box("login-server-error-hint");
  expect(Math.round(title.height) % 18).toBe(0);
  expect(hint.top).toBeGreaterThanOrEqual(title.bottom);
  expect(title.left).toBeGreaterThanOrEqual(withServer.error.left + 12 + 15 + 8 - 0.5);
  expect(Math.round(box("login-server-error-details").height)).toBeGreaterThanOrEqual(20);
  // Showing the details pushes the rest down again.
  await app.press("id:login-server-error-details");
  await app.waitFor("id:login-server-error-raw");
  expect(box("login-submit").top).toBeGreaterThan(withServer.submit.top);
  expect(gap(passwordBox(), "login-submit")).toBe(20);

  // A password error: one line 6pt under the field, then 20pt to the button; the server's is gone,
  // and the field is back where it was without it.
  answer = "wrong";
  await app.press("id:login-submit");
  await app.waitFor("id:login-password-error");
  expect(app.count("id:login-server-error")).toBe(0);
  expect(Math.round(box(passwordBox()).top)).toBe(Math.round(before.field.top));
  expect(gap(passwordBox(), "login-password-error")).toBe(6);
  expect(gap("login-password-error", "login-submit")).toBe(20);
  expect(Math.round(box("login-password-error").height)).toBeLessThanOrEqual(18);

  // Outside the card: the product's name over it, and the language centred under it.
  expect(app.count("id:login-title")).toBe(1);
  expect(app.texts().includes("Mister Morph")).toBe(true);
  expect(box("login-title").bottom).toBeLessThanOrEqual(box("login-server").top);
  const card = box("login-server");
  const english = app.layout("role:button[English]")!;
  const language = { left: english.x, right: english.x + english.width, top: english.y };
  expect(Math.abs((language.left + language.right) / 2 - (card.left + card.right) / 2)).toBeLessThanOrEqual(1);
  expect(language.top).toBeGreaterThan(box("login-submit").bottom);
});

test("an address too long for the card wraps and is shown whole, and the page scrolls when the card is taller than the window", async () => {
  const long = `https://${"a-very-long-machine-name.".repeat(4)}tail5e263.ts.net:10060`;
  const { app } = await openLogin({ server: long, width: 320, height: 420, diagnosis: { kind: "dns" }, api: { "POST /auth/login": { error: RAW_DNS } } });
  await app.waitFor(`id:login-server >> text:${long}`);
  const address = app.layout("id:login-server-address")!;
  const card = app.layout("id:login-server")!;
  // More than one line, inside the card.
  expect(address.height).toBeGreaterThan(18);
  expect(address.x + address.width).toBeLessThanOrEqual(card.x + card.width + 0.5);
  await logIn(app);
  await app.waitFor("id:login-server-error");
  // The whole page is the scroller's content: the button is laid out below the error, not on it.
  const error = app.layout("id:login-server-error")!;
  const submit = app.layout("id:login-submit")!;
  expect(submit.y).toBeGreaterThan(error.y + error.height);
  expect(app.count("id:login-scroll")).toBe(1);
});
