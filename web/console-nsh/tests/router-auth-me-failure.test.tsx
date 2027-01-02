// What the router's guard makes of a `GET /auth/me` that failed (lib/router.ts): only the server's
// 401 ends the session. No answer at all (the network is away as the phone app starts or wakes) and
// any other answer (a 5xx) leave the stored session as it is and open the page that was asked for,
// with no login page in between and no Setup or overview in its place; the next navigation that
// reaches the server reads the session again. The guard goes by the error's type (no answer, or an
// answer's status), never by its words: the stubs here word their errors misleadingly on purpose.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { type ApiHandler, type ApiRequest, LOCAL_REF, localEndpoint, MOBILE_LOCATION_KEY, openConsole } from "./harness";

const AUTH_KEY = "mistermorph_console_auth_v1";
/** The agent last selected (lib/stores/endpointStore.js). */
const ENDPOINT_KEY = "mistermorph_console_endpoint_ref_v1";
const DAY = 24 * 60 * 60 * 1000;
const STORED = { token: "token-stored", expiresAt: new Date(Date.now() + DAY).toISOString(), account: "console" };
const PAGE = "/e/default/chat";

/** No answer: what a stub's `error` is to the app, worded like a rejected session. */
const NO_ANSWER = { error: "401 unauthorized" };
/** An answer that is not about the session, worded like one that is. */
const UNAVAILABLE = { status: 503, body: { error: "unauthorized" } };

const EMPTY = { body: { items: [] } };
const QUIET = { "GET /proxy:/tasks": EMPTY, "GET /proxy:/todo/tasks": EMPTY };
/** Everything else the app asks as it opens (tests/harness.ts `defaults`). */
const REST = [
  "GET /setup/integrity",
  "GET /endpoints",
  "POST /stream/ticket",
  "GET /proxy:/state/files",
  "GET /proxy:/state/files/identity.yaml",
  "GET /proxy:/state/files/soul.md",
  "GET /proxy:/persona/identity",
  "GET /proxy:/contacts/list",
  "GET /proxy:/topics",
  "GET /proxy:/topics/activity",
  "GET /proxy:/todo/tasks",
  "GET /proxy:/heartbeat/workflows",
  "GET /proxy:/tasks",
];

type Platform = "android" | "web";

interface Opened {
  app: App;
  calls: ApiRequest[];
  platform: Platform;
}

/** The app opened at an agent's page with a session it stored before, valid for a day more. */
async function openStored(options: {
  platform?: Platform;
  password?: boolean;
  location?: string;
  kv?: Record<string, string>;
  api: Record<string, ApiHandler>;
  otherwise?: (request: ApiRequest) => any;
}): Promise<Opened> {
  const platform = options.platform ?? "android";
  const { app, calls } = await openConsole({
    platform: platform === "android" ? "android" : undefined,
    password: options.password ?? true,
    location: options.location ?? PAGE,
    kv: { [AUTH_KEY]: JSON.stringify(STORED), ...(options.kv || {}) },
    api: { ...QUIET, ...options.api },
    otherwise: options.otherwise,
  });
  return { app, calls, platform };
}

/** The session as it is stored now, null when there is none. */
function storedAuth({ app, platform }: Opened): typeof STORED | null {
  let raw: unknown = JSON.stringify(STORED);
  if (platform === "android") {
    raw = app.storage()[AUTH_KEY];
  } else {
    for (const { name, data } of app.host.calls() as { name: string; data: any }[]) {
      if (name === "morph.kv.set" && data?.key === AUTH_KEY && data?.area !== "session") raw = data.value;
    }
  }
  return typeof raw === "string" && raw ? JSON.parse(raw) : null;
}

/** Where the app is: the phone app saves it for its next launch, a browser has it in its address. */
function location({ app, platform }: Opened) {
  if (platform === "android") return String(app.storage()[MOBILE_LOCATION_KEY] || "");
  const steps = (app.host.calls() as { name: string; data: any }[]).filter((call) => call.name === "morph.history");
  return String(steps.at(-1)?.data?.location ?? steps.at(-1)?.data?.url ?? "");
}

const paths = (calls: ApiRequest[], path: string) => calls.filter((call) => call.path === path);
const bearer = (call: ApiRequest) => String(call.headers.authorization || call.headers.Authorization || "");
/** The page of an agent is up: its navigation is there. */
const shell = ({ platform }: Opened) => (platform === "android" ? "id:mobile-bottom-nav" : "id:nav-chat");

/**
 * Watches for `ms`: the login page (its Log in button) is never there, and neither is Setup, the
 * overview's place or Troubleshooting.
 */
async function expectNoDetour(opened: Opened, ms = 900) {
  const { app } = opened;
  const seen = new Set<string>();
  for (let waited = 0; waited <= ms; waited += 30) {
    if (app.count("id:login-submit") > 0) seen.add("login");
    if (app.count("id:login-password") > 0) seen.add("login");
    for (const stage of ["user", "appearance", "llm", "voice", "persona", "done"]) {
      if (app.count(`id:setup-stage-${stage}`) > 0) seen.add("setup");
    }
    if (opened.platform === "android") {
      const at = location(opened);
      if (at && at !== PAGE) seen.add(at);
    }
    await app.wait(30);
  }
  expect([...seen]).toEqual([]);
}

/** What the session and the requests are after a failure that says nothing of the session. */
function expectSessionKept(opened: Opened) {
  expect(storedAuth(opened)).toEqual(STORED);
  expect(paths(opened.calls, "/auth/login")).toHaveLength(0);
  // Nobody asked whether the console has a password either: no login was thought of.
  expect(paths(opened.calls, "/auth/config")).toHaveLength(0);
  expect(paths(opened.calls, "/auth/me").length).toBeGreaterThan(0);
  expect(paths(opened.calls, "/auth/me").every((call) => bearer(call) === "Bearer token-stored")).toBe(true);
}

/** `/auth/me` and everything else the app asks answer `failure`: the server is away. */
function away(failure: ApiHandler): { api: Record<string, ApiHandler>; otherwise: () => any } {
  return {
    api: { "GET /auth/me": failure, ...Object.fromEntries(REST.map((key) => [key, failure])) },
    otherwise: () => failure,
  };
}

/* ---------- a rejected session ends ---------- */

test("a 401 from /auth/me ends the session: the stored token goes and the login page opens", async () => {
  const opened = await openStored({
    api: {
      "GET /auth/me": (request) =>
        bearer(request as ApiRequest) === "Bearer token-1"
          ? { body: { account: "console", expires_at: new Date(Date.now() + DAY).toISOString() } }
          : { status: 401, body: { error: "unauthorized" } },
    },
  });
  const { app, calls } = opened;
  await app.waitFor("id:login-password");
  expect(storedAuth(opened)).toBe(null);
  expect(paths(calls, "/auth/login")).toHaveLength(0);
  // It comes back to the page that was asked for.
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor(shell(opened));
  await app.waitUntil(() => location(opened) === PAGE);
});

test("a 401 from /auth/me on a console without a password makes a new session and opens the page", async () => {
  const opened = await openStored({
    password: false,
    api: {
      "GET /auth/me": (request) =>
        bearer(request as ApiRequest) === "Bearer token-1"
          ? { body: { account: "console", expires_at: new Date(Date.now() + DAY).toISOString() } }
          : { status: 401, body: { error: "unauthorized" } },
    },
  });
  const { app, calls } = opened;
  await app.waitFor(shell(opened));
  await app.waitUntil(() => location(opened) === PAGE);
  expect(paths(calls, "/auth/login")).toHaveLength(1);
  expect(storedAuth(opened)?.token).toBe("token-1");
  expect(app.count("id:login-submit")).toBe(0);
});

/* ---------- any other failure keeps it ---------- */

for (const platform of ["android", "web"] as Platform[]) {
  for (const [what, failure] of [
    ["gets no answer", NO_ANSWER],
    ["answers 503", UNAVAILABLE],
  ] as [string, ApiHandler][]) {
    test(`${platform}: /auth/me that ${what} keeps the session and opens the page asked for`, async () => {
      const opened = await openStored({ platform, api: { "GET /auth/me": failure } });
      const { app } = opened;
      await app.waitFor(shell(opened));
      await expectNoDetour(opened);
      expectSessionKept(opened);
      expect(location(opened)).toBe(PAGE);
      expect(app.shows(shell(opened))).toBe(true);
    });

    test(`${platform}: with the whole server away (${what}) the page asked for still opens, not Setup or the overview`, async () => {
      const opened = await openStored({ platform, ...away(failure) });
      const { app } = opened;
      await app.waitFor(shell(opened));
      await expectNoDetour(opened);
      expectSessionKept(opened);
      expect(location(opened)).toBe(PAGE);
    });
  }
}

test("a console without a password keeps the session it had when /auth/me gets no answer: no new one is asked for", async () => {
  for (const failure of [NO_ANSWER, UNAVAILABLE]) {
    const opened = await openStored({ password: false, ...away(failure) });
    await opened.app.waitFor(shell(opened));
    await expectNoDetour(opened);
    expectSessionKept(opened);
    expect(storedAuth(opened)?.token).toBe("token-stored");
    expect(location(opened)).toBe(PAGE);
  }
});

/* ---------- it heals by itself ---------- */

/** A server that is away until `back()`, and then answers `/auth/me` with `me`. */
function comingBack(failure: ApiHandler, me: Record<string, unknown>) {
  let up = false;
  const meAnswer: ApiHandler = () => (up ? { body: me } : (failure as any));
  return {
    api: { "GET /auth/me": meAnswer } as Record<string, ApiHandler>,
    back() {
      up = true;
    },
  };
}

for (const [what, failure] of [
  ["no answer", NO_ANSWER],
  ["a 503", UNAVAILABLE],
] as [string, ApiHandler][]) {
  test(`after ${what} the next navigation that reaches the server reads the session again`, async () => {
    const later = new Date(Date.now() + 3 * DAY).toISOString();
    const server = comingBack(failure, { account: "lyra", expires_at: later, user_name: "Lyra", display_name: "Lyra" });
    const opened = await openStored({ api: server.api });
    const { app, calls } = opened;
    await app.waitFor(shell(opened));
    await expectNoDetour(opened, 300);
    expectSessionKept(opened);

    server.back();
    const before = paths(calls, "/auth/me").length;
    await app.press("id:mobile-nav-more");
    await app.press("id:mobile-more-contacts");
    await app.waitUntil(() => location(opened) === "/e/default/contacts");
    expect(paths(calls, "/auth/me").length).toBeGreaterThan(before);
    // The same session, now as the server says it is.
    expect(storedAuth(opened)).toEqual({ token: "token-stored", expiresAt: later, account: "lyra" });
    expect(paths(calls, "/auth/login")).toHaveLength(0);
    expect(app.count("id:login-submit")).toBe(0);
  });
}

for (const [name, stage] of [
  ["", "user"],
  ["Lyra", "appearance"],
] as [string, string][]) {
  test(`the user's name is the server's again after the failure: with ${name ? "a name" : "none"} saved an unfinished Setup opens at its ${stage} step`, async () => {
    // The name is read with the session, and where an unfinished Setup starts goes by it. While
    // the server could not be asked, neither was decided: the page stayed.
    const server = comingBack(NO_ANSWER, { account: "console", expires_at: STORED.expiresAt, user_name: name });
    const opened = await openStored({
      api: { ...server.api, "GET /endpoints": { body: { items: [localEndpoint({ can_submit: false })] } } },
    });
    const { app } = opened;
    await app.waitFor(shell(opened));
    await expectNoDetour(opened, 300);

    server.back();
    await app.press("id:mobile-nav-more");
    await app.press("id:mobile-more-contacts");
    await app.waitFor(`id:setup-stage-${stage}`);
    // The same session still (its expiry may have moved: using the app renews it).
    expect(storedAuth(opened)?.token).toBe("token-stored");
  });
}

test("a 401 seen once the server answers again still ends the session", async () => {
  let rejects = false;
  const opened = await openStored({
    api: { "GET /auth/me": () => (rejects ? { status: 401, body: { error: "unauthorized" } } : NO_ANSWER) },
  });
  const { app } = opened;
  await app.waitFor(shell(opened));
  expectSessionKept(opened);

  rejects = true;
  await app.press("id:mobile-nav-more");
  await app.press("id:mobile-more-contacts");
  await app.waitFor("id:login-password");
  expect(storedAuth(opened)).toBe(null);
});

/* ---------- the root, and a normal start ---------- */

test("the root opens the chat of the agent last selected when /auth/me gets no answer", async () => {
  const opened = await openStored({ location: "/", kv: { [ENDPOINT_KEY]: LOCAL_REF }, ...away(NO_ANSWER) });
  const { app } = opened;
  await app.waitFor(shell(opened));
  await app.waitUntil(() => location(opened) === PAGE);
  expectSessionKept(opened);
  expect(app.count("id:login-submit")).toBe(0);
});

test("the root with no agent known opens the overview, which says the server cannot be reached", async () => {
  const opened = await openStored({ location: "/", ...away(NO_ANSWER) });
  const { app } = opened;
  await app.waitUntil(() => location(opened) === "/overview");
  await app.waitFor("text:/reach the server/i");
  expectSessionKept(opened);
  expect(app.count("id:login-submit")).toBe(0);
});

for (const platform of ["android", "web"] as Platform[]) {
  test(`${platform}: a normal start with a stored session opens the page directly`, async () => {
    const opened = await openStored({ platform, api: {} });
    const { app, calls } = opened;
    await app.waitFor(shell(opened));
    await expectNoDetour(opened, 400);
    expect(storedAuth(opened)?.token).toBe("token-stored");
    expect(paths(calls, "/auth/login")).toHaveLength(0);
    expect(location(opened)).toBe(PAGE);
  });
}

test("android: waking with a locally expired stored session while the server is temporarily unreachable stays on the page instead of flashing /login", async () => {
  const expired = { token: "token-expired", expiresAt: new Date(Date.now() - DAY).toISOString(), account: "console" };
  let online = false;
  const freshExpires = new Date(Date.now() + DAY).toISOString();
  const opened = await openConsole({
    platform: "android",
    password: false,
    location: PAGE,
    kv: { [AUTH_KEY]: JSON.stringify(expired) },
    api: {
      ...QUIET,
      "GET /auth/config": () => (online ? { body: { password_required: false } } : NO_ANSWER),
      "POST /auth/login": () =>
        online
          ? { body: { access_token: "token-fresh", expires_at: freshExpires, account: "console" } }
          : NO_ANSWER,
      "GET /auth/me": () =>
        online
          ? { body: { account: "console", expires_at: freshExpires } }
          : NO_ANSWER,
    },
    otherwise: () => (online ? { body: { items: [] } } : NO_ANSWER),
  });
  const handle: Opened = { app: opened.app, calls: opened.calls, platform: "android" };
  await handle.app.waitFor(shell(handle));
  await expectNoDetour(handle, 500);
  expect(storedAuth(handle)?.token).toBe("token-expired");
  expect(location(handle)).toBe(PAGE);

  // Once the network comes back, background recovery silently replaces the expired session without ever showing /login.
  online = true;
  await handle.app.waitUntil(() => storedAuth(handle)?.token === "token-fresh", { timeout: 5000 });
  expect(handle.app.count("id:login-submit")).toBe(0);
  expect(location(handle)).toBe(PAGE);
});
