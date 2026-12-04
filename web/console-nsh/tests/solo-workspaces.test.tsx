// Solo's page of the agent's known workspaces (pages/solo/SoloWorkspacesPage.tsx, FT221): the composer's
// menu that leads to it, the list, the two changes to it, and the way back to the draft as it was.
import { expect, test } from "nsh/test";
import { normalizeKnownWorkspaces, workspaceName } from "../pages/solo/knownWorkspaces";
import { dropComposerDrafts, forgetKeptComposerDrafts, keepComposerDrafts, takeComposerDrafts } from "../lib/composerDrafts";
import { classifyPageMotion } from "../lib/navMotion";
import { LOCAL_REF, localEndpoint, MOBILE_LOCATION_KEY, type ApiRequest, type ConsoleOptions } from "./harness";
import { lastURL, openSoloWork, settle, tabHistory, thread, topic, world, type World } from "./soloWorkStub";

type App = Awaited<ReturnType<typeof openSoloWork>>["app"];
const PHONE = { width: 390, height: 844 };
const SOLO_AT = "/e/default/chat/_solo";
const PAGE = "/e/default/solo/workspaces";
const SOLO_SAYS = "text:Solo answers here.";
const row = (path: string) => `id:solo-workspace-${path}`;
const source = (path: string) => `id:solo-workspace-source-${path}`;
const forget = (path: string) => `id:solo-workspace-forget-${path}`;
// A path is said as a pattern: in a selector, one that starts with a slash is one.
const says = (app: App, part: string, text: string) => app.count(`${part} >> text:${text.startsWith("/") ? `/^${text.replaceAll("/", "\\/")}$/` : text}`) > 0;

interface Entry {
  path: string;
  display?: string;
  exists?: boolean;
  kinds: string[];
  topics?: { id: string; title?: string }[];
  topics_more?: number;
}

/** An agent's runtime with a list of known workspaces, as `/workspace/known` answers it. */
function runtime(entries: Entry[] = []) {
  const state = {
    entries,
    /** What fails now, by method. */
    fail: new Map<string, { status: number; error: string }>(),
    /** What is slow now, by method: answered as it was when asked for, so many milliseconds later. */
    slow: new Map<string, number>(),
  };
  const list = () => state.entries.map((entry) => ({ display: entry.path.replace(/^\/home\/u(?=\/|$)/, "~"), exists: true, ...entry }));
  const answer = (method: string, body: () => unknown) => {
    const failed = state.fail.get(method);
    const delay = state.slow.get(method);
    const late = delay === undefined ? {} : { delay };
    return failed ? { status: failed.status, body: { error: failed.error }, ...late } : { body: body(), ...late };
  };
  return {
    ...state,
    state,
    get: () => answer("GET", () => ({ workspaces: list() })),
    post: (request: ApiRequest) =>
      answer("POST", () => {
        const path = String(request.json?.path || "");
        const known = state.entries.find((entry) => entry.path === path);
        if (known && !known.kinds.includes("recent")) known.kinds = [...known.kinds, "recent"];
        if (!known) state.entries = [{ path, kinds: ["recent"] }, ...state.entries];
        return { path, changed: !known, workspaces: list() };
      }),
    del: (request: ApiRequest) =>
      answer("DELETE", () => {
        const path = new URLSearchParams((request.uri || "").split("?")[1]).get("path") || "";
        const before = state.entries.find((entry) => entry.path === path);
        const changed = Boolean(before?.kinds.includes("recent"));
        state.entries = state.entries
          .map((entry) => (entry.path === path ? { ...entry, kinds: entry.kinds.filter((kind) => kind !== "recent") } : entry))
          .filter((entry) => entry.kinds.length > 0);
        return { path, changed, workspaces: list() };
      }),
  };
}

type Runtime = ReturnType<typeof runtime>;
const REMOTE = localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other", url: "http://other.test" });

async function openWith(known: Runtime, options: ConsoleOptions & { world?: World; others?: Record<string, Runtime> } = {}) {
  const of = (request: ApiRequest) => options.others?.[request.endpoint || ""] ?? known;
  return openSoloWork(options.world ?? world({ topics: [thread("api", "API work", 1), topic("plain", "Trip plans", 2)] }), {
    ...options,
    api: {
      "GET /proxy:/workspace/known": (request) => of(request).get(),
      "POST /proxy:/workspace/known": (request) => of(request).post(request),
      "DELETE /proxy:/workspace/known": (request) => of(request).del(request),
      "GET /proxy:/workspace/browse": (request) => ({
        body: { items: [{ name: request.endpoint === "ep_other" ? "there" : "new", path: request.endpoint === "ep_other" ? "/srv/there" : "/home/u/new", is_dir: true }] },
      }),
      ...(options.api || {}),
    },
  });
}

/** What was asked of the list, and of anything that would attach, send or touch a folder. */
const asked = (calls: ApiRequest[], method: string) => calls.filter((call) => call.method.toUpperCase() === method && call.uri?.startsWith("/workspace/known"));
const meddled = (calls: ApiRequest[]) =>
  calls.filter((call) => call.method.toUpperCase() !== "GET" && call.uri && !call.uri.startsWith("/workspace/known") && !call.uri.startsWith("/files/upload"));
const rows = (app: App) => app.texts().filter((text) => /^[~/]\S*$/.test(text));

async function menu(app: App) {
  await app.press("id:chat-composer-add");
  await app.waitFor("text:Upload Files");
  await settle(app, 600);
}
async function fromMenu(app: App) {
  await menu(app);
  await app.press("text:Manage workspaces");
  await settle(app, 2000);
  await app.waitFor("id:solo-workspaces-page");
}
async function choose(app: App, path = "/home/u/new") {
  await app.press("id:solo-workspaces-add");
  await app.waitFor(`id:workspace-row-${path}`);
  await settle(app, 600);
  await app.press(`id:workspace-row-${path}`);
  await app.press("id:workspace-confirm");
}

/* ---------- the menu ---------- */

for (const [name, size] of [["desktop", {}], ["phone", { ...PHONE, platform: "android" }]] as const) {
  test(`${name}: Solo's menu manages workspaces and attaches none; ordinary conversations attach as before`, async () => {
    for (const world_ of [undefined, world({ topics: [] })]) {
      // An established conversation, and Solo before its first message.
      const { app, calls } = await openWith(runtime(), { ...size, world: world_, api: world_ ? { "GET /proxy:/tasks": { body: { items: [] } } } : {} });
      await app.waitFor("id:chat-composer-add");
      await menu(app);
      expect(app.texts().includes("Attach Workspace")).toBe(false);
      expect(app.texts().includes("Upload Files")).toBe(true);
      await app.press("text:Manage workspaces");
      await settle(app, 2000);
      await app.waitFor("id:solo-workspaces-page");
      expect(app.count("text:Upload Files")).toBe(0);
      expect(app.count("id:workspace-dir-picker")).toBe(0);
      expect(meddled(calls)).toEqual([]);
    }
    // One of Solo's threads, in Solo mode; a topic in Topics mode; a new topic there.
    for (const more of [
      { location: "/e/default/chat/api" },
      { location: "/e/default/chat/plain", kv: { "mistermorph.chatMode": "topics" } },
      { location: "/e/default/chat", kv: { "mistermorph.chatMode": "topics" }, world: world() },
    ]) {
      const { app } = await openWith(runtime(), { ...size, ...more });
      if (app.count("id:chat-composer-add") === 0) await app.press("role:button[New Topic]");
      await settle(app);
      await app.waitFor("id:chat-composer-add");
      await menu(app);
      expect([app.texts().includes("Attach Workspace"), app.texts().includes("Manage workspaces")]).toEqual([true, false]);
      await app.press("text:Attach Workspace");
      await settle(app, 1500);
      await app.waitFor("id:workspace-dir-picker");
      expect(app.count("id:solo-workspaces-page")).toBe(0);
    }
    // Solo's own conversation is Solo's, also by its address in Topics mode.
    const topics = await openWith(runtime(), { ...size, kv: { "mistermorph.chatMode": "topics" } });
    await topics.app.waitFor("id:chat-composer-add");
    await menu(topics.app);
    expect([topics.app.texts().includes("Attach Workspace"), topics.app.texts().includes("Manage workspaces")]).toEqual([false, true]);
  });
}

/* ---------- the list ---------- */

test("the list: every entry by its name, with where each is known from, its path and what is missing, but not its topics", async () => {
  const many: Entry[] = Array.from({ length: 70 }, (_, n) => ({ path: `/home/u/many/w${String(n).padStart(2, "0")}`, kinds: ["recent"] }));
  const entries: Entry[] = [
    { path: "/home/u/api", kinds: ["attached", "recent"], topics: [{ id: "a", title: "API work" }, { id: "b" }], topics_more: 3 },
    { path: "/mnt/away/api", exists: false, kinds: ["recent"] },
    ...many,
    { path: "/home/u/default", kinds: ["default"] },
    { path: "/home/u/all", exists: false, kinds: ["recent", "attached", "default"], topics: [{ id: "n", title: "Notes" }] },
    { path: "/home/u/site", kinds: ["attached"], topics: [{ id: "s", title: "Website" }] },
  ];
  const { app, calls } = await openWith(runtime(entries), { location: PAGE });
  await app.waitFor(row("/home/u/api"));
  expect(asked(calls, "GET").map((call) => [call.endpoint, call.uri])).toEqual([[LOCAL_REF, "/workspace/known"]]);
  for (const entry of entries) expect([entry.path, app.count(row(entry.path))]).toEqual([entry.path, 1]);
  // One word for where each is known from, the one that says most; all of them in its name. That a
  // topic has it attached is not said: an entry known from that alone has no word.
  for (const [path, words, without, sources] of [
    ["/home/u/api", ["api", "~/api", "Recent"], ["Default", "Attached", "Unavailable", "Topics: API work, Untitled Topic and 3 more", "API work"], "Recent"],
    ["/mnt/away/api", ["api", "/mnt/away/api", "Recent", "Unavailable"], ["Attached", "Default"], "Recent"],
    ["/home/u/default", ["default", "~/default", "Default"], ["Attached", "Recent", "Unavailable"], "Default"],
    ["/home/u/all", ["all", "~/all", "Default", "Unavailable"], ["Attached", "Recent", "Topics: Notes", "Notes"], "Default, Recent"],
    ["/home/u/site", ["site", "~/site"], ["Default", "Attached", "Recent", "Unavailable", "Topics: Website", "Website"], ""],
  ] as const) {
    for (const word of words) expect([path, word, says(app, row(path), word)]).toEqual([path, word, true]);
    for (const word of without) expect([path, word, says(app, row(path), word)]).toEqual([path, word, false]);
    if (sources) expect([path, app.count(`${source(path)} >> text:/^(Default|Recent)$/`), app.count(`label:/^${sources}$/`) > 0]).toEqual([path, 1, true]);
    else expect([path, app.count(source(path))]).toEqual([path, 0]);
    // The topics a workspace is attached to are not shown on its row.
    expect([path, app.count(`${row(path)} >> text:/^Topics/`), app.count(`id:solo-workspace-topics-${path}`)]).toEqual([path, 0, 0]);
  }
  expect(app.texts().some((text) => text.includes("Attached"))).toBe(false);
  expect(app.count("label:/Attached/")).toBe(0);
  // The others are in the word's tooltip.
  await app.hover(source("/home/u/all"));
  await app.waitUntil(() => app.texts().includes("Default, Recent"));
  expect(app.texts().some((text) => text.includes("Attached"))).toBe(false);
  // No paragraph explains the list.
  expect(app.texts().some((text) => text.startsWith("The folders this agent knows"))).toBe(false);
  // Only a recent use can be forgotten; each button says which.
  for (const entry of entries) expect([entry.path, app.count(forget(entry.path))]).toEqual([entry.path, entry.kinds.includes("recent") ? 1 : 0]);
  expect(app.count("role:button[Forget the recent use of /mnt/away/api]")).toBe(1);
  // By name, not as the runtime has them; two of one name by their paths.
  expect(rows(app)).toEqual(["~/all", "~/api", "/mnt/away/api", "~/default", "~/site", ...many.map((entry) => entry.path.replace("/home/u", "~"))]);
  // The last of them is reached by scrolling.
  await app.scroll("id:solo-workspaces-list", 20000);
  await settle(app);
  expect(rows(app).at(-1)).toBe("~/many/w69");
  // A press on an entry does nothing: there is nothing to choose.
  expect(meddled(calls)).toEqual([]);
  expect(app.texts().some((text) => /current/i.test(text))).toBe(false);
});

test("the order is the names', whatever their case and the runtime's order; two of one name are by their paths, the same on every open", async () => {
  const entries: Entry[] = [
    { path: "/srv/b/Zeta", kinds: ["recent"] },
    { path: "/srv/b/docs", kinds: ["attached"] },
    { path: "/home/u/\u00e9mile", kinds: ["recent"] },
    { path: "/srv/b/API", kinds: ["default"] },
    { path: "/home/u/alpha", kinds: ["attached", "recent"] },
    { path: "/srv/a/Docs", kinds: ["recent"] },
    { path: "/home/u/Beta", kinds: ["recent"] },
    { path: "/srv/a/api", kinds: ["recent"] },
    { path: "/home/u/delta", kinds: ["attached"] },
  ];
  // Capitals do not come first, nor an accented letter last; "api" and "API", "Docs" and "docs" are by their paths.
  const order = ["~/alpha", "/srv/a/api", "/srv/b/API", "~/Beta", "~/delta", "/srv/a/Docs", "/srv/b/docs", "~/\u00e9mile", "/srv/b/Zeta"];
  for (const list of [entries, [...entries].reverse(), [...entries].sort((a, b) => (a.path < b.path ? -1 : 1))]) {
    const { app } = await openWith(runtime(list), { location: PAGE });
    await app.waitFor(row("/srv/b/Zeta"));
    expect(rows(app)).toEqual(order);
  }
});

test("the runtime's list as it is read: no blank or second path, unknown kinds and missing fields left out", () => {
  expect(normalizeKnownWorkspaces(null)).toEqual([]);
  expect(
    normalizeKnownWorkspaces([
      { path: " /a ", kinds: ["recent", "later"], current: true, topic_workspace: true },
      { path: "/a", kinds: ["default"] },
      { path: "" },
      null,
      { path: "/b", display: "~/b", exists: false, kinds: null, topics: [{ id: "t" }, { title: "no id" }], topics_more: 2 },
    ]),
  ).toEqual([
    { path: "/a", display: "/a", exists: true, attached: false, recent: true, isDefault: false, topics: [], topicsMore: 0 },
    { path: "/b", display: "~/b", exists: false, attached: false, recent: false, isDefault: false, topics: [{ id: "t", title: "" }], topicsMore: 2 },
  ]);
  // By the name a row shows, not by the path; case apart; one name's two by their paths.
  const sorted = (paths: string[]) => normalizeKnownWorkspaces(paths.map((path) => ({ path, kinds: ["recent"] }))).map((item) => item.path);
  expect(sorted(["/z/beta", "/y/Gamma", "/b/web", "/x/alpha", "/a/web", "/w/Delta", "/v/web10", "/v/Web2"])).toEqual(["/x/alpha", "/z/beta", "/w/Delta", "/y/Gamma", "/a/web", "/b/web", "/v/web10", "/v/Web2"]);
  expect(sorted(["/n/zeta", "/n/Éclair", "/n/eclair", "/n/delta"])).toEqual(["/n/delta", "/n/eclair", "/n/Éclair", "/n/zeta"]);
  expect(normalizeKnownWorkspaces([{ path: "/home/u/zed", display: "~/zed" }, { path: "/srv/Abc/", display: "/srv/Abc/" }, { path: "/" }]).map((item) => item.path)).toEqual(["/", "/srv/Abc/", "/home/u/zed"]);
  expect(["~/a/b", "/", "~", "C:\\work\\repo", "/a/b/"].map(workspaceName)).toEqual(["b", "/", "~", "repo", "b"]);
});

test("loading, empty, failed and unsupported are told apart; Retry reads the list again, and Back needs none of it", async () => {
  const known = runtime();
  known.state.slow.set("GET", 3000);
  const { app } = await openWith(known, { location: PAGE });
  await app.waitFor("id:solo-workspaces-loading");
  expect(app.count("id:solo-workspaces-empty") + app.count("id:solo-workspaces-error")).toBe(0);
  await settle(app, 4000);
  await app.waitFor("id:solo-workspaces-empty");
  expect(app.count("id:solo-workspaces-loading")).toBe(0);
  expect(app.enabled("id:solo-workspaces-empty-add") && app.enabled("id:solo-workspaces-add")).toBe(true);

  const broken = runtime([{ path: "/home/u/api", kinds: ["recent"] }]);
  broken.state.fail.set("GET", { status: 502, error: "agent is down" });
  const second = await openWith(broken, { location: PAGE });
  await second.app.waitFor("id:solo-workspaces-error");
  expect(second.app.texts().includes("The workspaces could not be loaded: agent is down")).toBe(true);
  expect(second.app.count("id:solo-workspaces-empty")).toBe(0);
  await second.app.press("id:solo-workspaces-retry");
  await settle(second.app);
  expect(asked(second.calls, "GET").length).toBe(2);
  await second.app.waitFor("id:solo-workspaces-error");
  broken.state.fail.clear();
  await second.app.press("id:solo-workspaces-retry");
  await settle(second.app);
  await second.app.waitFor(row("/home/u/api"));
  expect(second.app.count("id:solo-workspaces-error")).toBe(0);

  for (const [status, error] of [[404, "404 page not found"], [503, "the workspace list is unavailable"]] as const) {
    const old = runtime();
    old.state.fail.set("GET", { status, error });
    const { app } = await openWith(old, { location: PAGE });
    await app.waitFor("id:solo-workspaces-error");
    expect(app.texts().some((text) => text.startsWith("This agent's runtime does not offer"))).toBe(true);
    await app.press("id:solo-workspaces-back");
    await settle(app, 2000);
    await app.waitFor(SOLO_SAYS);
    expect(lastURL(app)).toBe(SOLO_AT);
  }
});

/* ---------- adding ---------- */

test("a folder chosen with the picker joins the list, and is there when the page is opened again; no topic is attached, nothing is sent", async () => {
  const known = runtime([{ path: "/home/u/api", kinds: ["attached"], topics: [{ id: "api", title: "API work" }] }]);
  const { app, calls } = await openWith(known);
  await app.waitFor(SOLO_SAYS);
  await fromMenu(app);
  await choose(app);
  await settle(app);
  await app.waitFor(row("/home/u/new"));
  expect(app.count("id:workspace-dir-picker")).toBe(0);
  expect(asked(calls, "POST").map((call) => [call.endpoint, call.json])).toEqual([[LOCAL_REF, { path: "/home/u/new" }]]);
  expect(app.texts().includes("~/new is in the list now.")).toBe(true);
  expect(rows(app)).toEqual(["~/api", "~/new"]);
  await app.press("id:solo-workspaces-back");
  await settle(app, 2000);
  await app.waitFor(SOLO_SAYS);
  await fromMenu(app);
  await app.waitFor(row("/home/u/new"));
  // Once more: it is told from a new one, and is one entry still.
  await choose(app);
  await settle(app);
  expect(app.texts().includes("~/new was in the list already.")).toBe(true);
  expect(app.count(row("/home/u/new"))).toBe(1);
  expect(meddled(calls)).toEqual([]);
  expect(calls.some((call) => call.uri?.startsWith("/workspace?"))).toBe(false);
});

test("an add under way starts no second one and no forgetting; one that fails keeps the list, the picker and its selection", async () => {
  const known = runtime([{ path: "/home/u/api", kinds: ["recent"] }]);
  known.state.slow.set("POST", 5000);
  known.state.fail.set("POST", { status: 400, error: "workspace dir is not readable: /home/u/new" });
  const { app, calls } = await openWith(known, { location: PAGE });
  await app.waitFor(row("/home/u/api"));
  await choose(app);
  await settle(app, 1000);
  expect(app.enabled("id:workspace-confirm")).toBe(false);
  expect(app.enabled(forget("/home/u/api"))).toBe(false);
  expect(app.enabled("id:solo-workspaces-add")).toBe(false);
  await settle(app, 6000);
  await app.waitFor("id:workspace-dir-picker-error");
  expect(app.texts().includes("The workspace could not be added: workspace dir is not readable: /home/u/new")).toBe(true);
  expect(app.count("text:~/new is in the list now.")).toBe(0);
  expect([app.count(row("/home/u/api")), app.count(row("/home/u/new"))]).toEqual([1, 0]);
  expect(asked(calls, "POST").length).toBe(1);
  // The same folder, once more.
  known.state.fail.clear();
  known.state.slow.clear();
  await app.press("id:workspace-confirm");
  await settle(app);
  await app.waitFor(row("/home/u/new"));
  expect(app.count("id:workspace-dir-picker")).toBe(0);
});

test("an add that fails once its picker was closed says so on the page; the next picker opens without it", async () => {
  const known = runtime();
  known.state.slow.set("POST", 4000);
  known.state.fail.set("POST", { status: 503, error: "the database is away" });
  const { app } = await openWith(known, { location: PAGE });
  await app.waitFor("id:solo-workspaces-empty");
  await choose(app);
  await settle(app, 500);
  await app.keyboard.press("escape");
  await settle(app, 800);
  expect(app.count("id:workspace-dir-picker")).toBe(0);
  await settle(app, 4000);
  expect(app.texts().includes("The workspace could not be added: the database is away")).toBe(true);
  await app.press("id:solo-workspaces-add");
  await settle(app);
  await app.waitFor("id:workspace-dir-picker");
  expect(app.count("id:workspace-dir-picker-error")).toBe(0);
});

/* ---------- forgetting ---------- */

test("forgetting asks first, says no file goes, and takes a recent use only", async () => {
  const known = runtime([
    { path: "/home/u/old", kinds: ["recent"] },
    { path: "/home/u/api", kinds: ["attached", "recent"], topics: [{ id: "api", title: "API work" }] },
    { path: "/home/u/default", kinds: ["recent", "default"] },
  ]);
  const { app, calls } = await openWith(known, { location: PAGE });
  await app.waitFor(row("/home/u/old"));
  await app.press(forget("/home/u/old"));
  await settle(app);
  expect(app.texts().some((text) => text.includes("The folder and its files stay as they are."))).toBe(true);
  await app.press("role:button[Cancel]");
  await settle(app);
  expect(asked(calls, "DELETE")).toEqual([]);
  expect(app.count(row("/home/u/old"))).toBe(1);

  const confirmForget = async (path: string) => {
    await app.press(forget(path));
    await settle(app);
    await app.press("role:dialog >> role:button[Forget]");
    await settle(app);
  };
  await confirmForget("/home/u/old");
  expect(app.count(row("/home/u/old"))).toBe(0);
  // What stays is in the list for another reason; an attached one says none, before or after.
  for (const [path, before, after] of [["/home/u/api", "Recent", ""], ["/home/u/default", "Default, Recent", "Default"]] as const) {
    expect([path, app.count(`${source(path)} >> text:${before.split(", ")[0]}`), app.count(`label:/^${before}$/`)]).toEqual([path, 1, 1]);
    await app.press(forget(path));
    await settle(app);
    expect(app.texts().some((text) => text.includes("It stays in the list"))).toBe(true);
    await app.press("role:dialog >> role:button[Forget]");
    await settle(app);
    expect([path, app.count(row(path)), app.count(`label:/^${before}$/`), app.count(forget(path))]).toEqual([path, 1, 0, 0]);
    if (after) expect([path, app.count(`${source(path)} >> text:${after}`), app.count(`label:/^${after}$/`)]).toEqual([path, 1, 1]);
    else expect([path, app.count(source(path))]).toEqual([path, 0]);
    expect(app.texts().some((text) => text.includes("Attached"))).toBe(false);
  }
  expect(asked(calls, "DELETE").map((call) => new URLSearchParams(call.uri!.split("?")[1]).get("path"))).toEqual(["/home/u/old", "/home/u/api", "/home/u/default"]);
  expect(meddled(calls)).toEqual([]);

  // One that fails says so, and stays.
  known.state.entries = [{ path: "/home/u/late", kinds: ["recent"] }, { path: "/home/u/other", kinds: ["recent"] }];
  known.state.fail.set("DELETE", { status: 503, error: "the database is away" });
  known.state.slow.set("DELETE", 3000);
  const again = await openWith(known, { location: PAGE });
  await again.app.waitFor(row("/home/u/late"));
  await again.app.press(forget("/home/u/late"));
  await settle(again.app);
  await again.app.press("role:dialog >> role:button[Forget]");
  await settle(again.app, 1000);
  expect([again.app.enabled(forget("/home/u/late")), again.app.enabled(forget("/home/u/other")), again.app.enabled("id:solo-workspaces-add")]).toEqual([false, false, false]);
  await settle(again.app, 4000);
  expect(again.app.texts().includes("~/late could not be forgotten: the database is away. Try again.")).toBe(true);
  expect([again.app.count(row("/home/u/late")), again.app.enabled(forget("/home/u/late"))]).toEqual([1, true]);
  known.state.fail.clear();
  known.state.slow.clear();
  await again.app.press(forget("/home/u/late"));
  await settle(again.app);
  await again.app.press("role:dialog >> role:button[Forget]");
  await settle(again.app);
  expect([again.app.count(row("/home/u/late")), again.app.count(row("/home/u/other"))]).toEqual([0, 1]);
});

/* ---------- agents and late answers ---------- */

test("another agent's list is its own: late answers land nowhere, a change goes to the agent it was made for, the picker browses that agent", async () => {
  const here = runtime([{ path: "/home/u/api", kinds: ["recent"] }]);
  const there = runtime([{ path: "/srv/site", kinds: ["recent"] }]);
  here.state.slow.set("GET", 4000);
  const { app, calls } = await openWith(here, { location: PAGE, endpoints: [localEndpoint(), REMOTE], others: { ep_other: there } });
  await app.waitFor("id:solo-workspaces-loading");
  await app.host.send("morph.pop", { location: "/e/ep_other/solo/workspaces" });
  await settle(app, 1500);
  await app.waitFor(row("/srv/site"));
  await settle(app, 5000);
  expect([app.count(row("/srv/site")), app.count(row("/home/u/api"))]).toEqual([1, 0]);

  // A change under way when the agent changes, and one asked about.
  here.state.slow.clear();
  await app.host.send("morph.pop", { location: PAGE });
  await settle(app, 1500);
  await app.waitFor(row("/home/u/api"));
  here.state.slow.set("POST", 4000);
  await choose(app);
  await settle(app, 500);
  await app.host.send("morph.pop", { location: "/e/ep_other/solo/workspaces" });
  await settle(app, 1500);
  await app.waitFor(row("/srv/site"));
  expect(app.count("id:workspace-dir-picker")).toBe(0);
  await settle(app, 5000);
  expect(rows(app)).toEqual(["/srv/site"]);
  expect(app.texts().some((text) => text.includes("in the list now"))).toBe(false);
  expect(asked(calls, "POST").map((call) => call.endpoint)).toEqual([LOCAL_REF]);

  // This agent's folders, this agent's list.
  await choose(app, "/srv/there");
  await settle(app);
  await app.waitFor(row("/srv/there"));
  expect(calls.filter((call) => call.uri?.startsWith("/workspace/browse")).map((call) => call.endpoint)).toEqual([LOCAL_REF, "ep_other"]);
  expect(asked(calls, "POST").at(-1)!.endpoint).toBe("ep_other");
  // Back is to this agent's Solo.
  await app.press("id:solo-workspaces-back");
  await settle(app, 2000);
  expect(lastURL(app)).toBe("/e/ep_other/chat/_solo");
});

test("a list read before a change does not come back over it; an answer after the page was left does nothing", async () => {
  const known = runtime([{ path: "/home/u/api", kinds: ["recent"] }]);
  known.state.slow.set("GET", 6000);
  const { app } = await openWith(known, { location: PAGE });
  await app.waitFor("id:solo-workspaces-loading");
  await choose(app);
  await settle(app, 1000);
  await app.waitFor(row("/home/u/new"));
  await settle(app, 7000);
  expect(rows(app)).toEqual(["~/api", "~/new"]);

  known.state.slow.set("POST", 4000);
  known.state.fail.set("POST", { status: 503, error: "too late" });
  await choose(app);
  await settle(app, 500);
  await app.host.send("morph.pop", { location: SOLO_AT });
  await settle(app, 6000);
  await app.waitFor(SOLO_SAYS);
  expect(app.texts().some((text) => text.includes("too late"))).toBe(false);
});

/* ---------- the way there and back ---------- */

test("the browser's history: one entry there, Back is a step back, and the address opens the page with Solo as the way back", async () => {
  const tab = tabHistory(SOLO_AT);
  const { app } = await openWith(runtime([{ path: "/home/u/api", kinds: ["recent"] }]), { host: tab.host });
  tab.attach(app);
  await app.waitFor(SOLO_SAYS);
  await fromMenu(app);
  expect(tab.entries()).toEqual([SOLO_AT, PAGE]);
  await app.press("id:solo-workspaces-back");
  await tab.idle();
  await settle(app, 2000);
  await app.waitFor(SOLO_SAYS);
  expect([tab.here(), tab.entries(), tab.steps()]).toEqual([SOLO_AT, [SOLO_AT, PAGE], 1]);
  await tab.forward();
  await settle(app, 2000);
  await app.waitFor(row("/home/u/api"));
  await tab.back();
  await settle(app, 2000);
  await app.waitFor(SOLO_SAYS);

  // Its address, and the one without an agent: no step to take back, Solo takes its place.
  for (const location of [PAGE, "/solo/workspaces"]) {
    const direct = tabHistory(location);
    const opened = await openWith(runtime(), { location, host: direct.host });
    direct.attach(opened.app);
    await opened.app.waitFor("id:solo-workspaces-empty");
    expect(direct.here()).toBe(PAGE);
    await opened.app.press("id:solo-workspaces-back");
    await settle(opened.app, 2000);
    await opened.app.waitFor(SOLO_SAYS);
    expect([direct.entries(), direct.steps()]).toEqual([[SOLO_AT], 0]);
  }
  expect(classifyPageMotion("/e/default/chat", PAGE)).toBe("forward");
});

test("a phone's browser: the page opens once the menu's own history entry has been stepped back over, and the draft is there", async () => {
  // nsh keeps an entry for an open sheet: the step back over it is told as a step to the same address.
  const tab = tabHistory(SOLO_AT);
  const { app } = await openWith(runtime([{ path: "/home/u/api", kinds: ["recent"] }]), { ...PHONE, host: tab.host });
  tab.attach(app);
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "read it");
  await menu(app);
  await app.press("text:Manage workspaces");
  await settle(app, 200);
  expect(tab.entries()).toEqual([SOLO_AT]);
  await app.host.send("morph.pop", { location: SOLO_AT });
  await settle(app, 2000);
  await app.waitFor(row("/home/u/api"));
  expect([tab.entries(), tab.here()]).toEqual([[SOLO_AT, PAGE], PAGE]);
  await tab.back();
  await settle(app, 2000);
  await app.waitFor(SOLO_SAYS);
  expect(app.value("id:chat-composer-input")).toBe("read it");
  // Somewhere else meanwhile: the page does not come after it.
  await menu(app);
  await app.press("text:Manage workspaces");
  await settle(app, 100);
  await app.host.send("morph.pop", { location: "/e/default/contacts" });
  await settle(app, 3000);
  expect(app.count("id:solo-workspaces-page")).toBe(0);
});

test("the page asks for a session first, and comes after the login", async () => {
  const { app, calls } = await openWith(runtime([{ path: "/home/u/api", kinds: ["recent"] }]), { location: PAGE, password: true });
  await app.waitFor("id:login-password");
  expect(asked(calls, "GET")).toEqual([]);
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await settle(app, 1500);
  await app.waitFor(row("/home/u/api"));
});

test("a phone: the page slides over Solo without the bottom navigation, Android's Back and the arrow slide it out", async () => {
  const { app } = await openWith(runtime([{ path: `/home/u/${"a-long-folder-name/".repeat(8)}end`, kinds: ["recent"] }]), { width: 320, height: 640, platform: "android" });
  await app.waitFor(SOLO_SAYS);
  for (const back of [() => app.back(), () => app.press("id:solo-workspaces-back")]) {
    await fromMenu(app);
    expect(app.count("id:page-layer.in.push")).toBe(1);
    expect(app.count("id:mobile-nav-chat")).toBe(0);
    expect(app.storage()[MOBILE_LOCATION_KEY]).toBe(PAGE);
    await back();
    await settle(app, 2000);
    await app.waitFor(SOLO_SAYS);
    expect(app.count("id:page-layer.in.pop")).toBe(1);
    expect(app.storage()[MOBILE_LOCATION_KEY]).toBe(SOLO_AT);
  }
});

test("the keyboard reaches Back, Add and each Forget, by their names", async () => {
  const { app } = await openWith(runtime([{ path: "/home/u/api", kinds: ["recent"] }]), { location: PAGE });
  await app.waitFor(row("/home/u/api"));
  for (const name of ["Back to Solo", "Add workspace", "Forget the recent use of ~/api"]) expect([name, app.count(`role:button[${name}]`)]).toEqual([name, 1]);
  expect(app.count("role:header[Manage workspaces]")).toBe(1);
});

/* ---------- the draft ---------- */

// An image: the host keeps it for its preview for as long as the draft has it.
const picked = (id: string, name: string) => ({ id, name, size: 10, type: "image/png", preview: `blob:host/${id}` });
const FILE = "label:Preview file: photo.png";

const FEATURES = ["pickFile", "saveFile", "pickDirectory", "fileDrop"];

async function openDraft(options: ConsoleOptions & { slowUpload?: boolean } = {}) {
  const released: string[] = [];
  const opened = await openWith(runtime([{ path: "/home/u/api", kinds: ["recent"] }]), {
    runtime: "desktop",
    features: FEATURES,
    ...options,
    api: { "GET /proxy:/topic/_solo/metadata": { body: { workspace: { workspace_dir: "/home/u/solo", source: "attachment" } } }, ...(options.api || {}) },
    host: {
      "morph.file.drop": ({ uris }: any) =>
        uris[0].endsWith("/proj") ? { ok: true, files: [], directory: "/home/u/proj" } : { ok: true, files: [picked("f1", "photo.png")], directory: "" },
      "morph.file.upload": (data: any) => ({ ok: true, status: 200, statusText: "OK", body: JSON.stringify({ files: [{ name: "photo.png", dir_name: "file_cache_dir", path: `console/${data.id}.png` }] }) }),
      "morph.file.release": (data: any) => (released.push(data.id), null),
      ...(options.host || {}),
    },
  });
  await opened.app.waitFor("id:chat-composer-input");
  return { ...opened, released };
}

async function draftUp(app: App) {
  await app.type("id:chat-composer-input", "look at this");
  await app.dropFiles("id:chat-composer-input", ["file:///home/u/proj"]);
  await settle(app);
  await app.dropFiles("id:chat-composer-input", ["file:///home/u/photo.png"]);
  await settle(app);
  await app.waitFor(FILE);
  expect(app.count("id:chat-composer-workspace")).toBe(1);
}
const draftIs = (app: App) => [app.value("id:chat-composer-input"), app.count(FILE), app.count("label:Workspace for the next message: /home/u/proj")];
const WHOLE = ["look at this", 1, 1];

test("the draft's text, files and workspace are as they were, after every way back and the changes in between, and go with the message", async () => {
  const posts: any[] = [];
  const { app, calls, released } = await openDraft({
    api: { "POST /proxy:/tasks": (request) => (posts.push(request.json), { body: { id: "t9", status: "queued", topic_id: "_solo" } }) },
  });
  await draftUp(app);
  await fromMenu(app);
  await choose(app);
  await settle(app);
  await app.press(forget("/home/u/api"));
  await settle(app);
  await app.press("role:dialog >> role:button[Forget]");
  await settle(app);
  expect(released).toEqual([]);
  await app.press("id:solo-workspaces-back");
  await settle(app, 2000);
  await app.waitFor(FILE);
  expect(draftIs(app)).toEqual(WHOLE);
  // There and back by the history, twice.
  for (let n = 0; n < 2; n += 1) {
    await app.host.send("morph.pop", { location: PAGE });
    await settle(app, 2000);
    await app.waitFor("id:solo-workspaces-page");
    await app.host.send("morph.pop", { location: SOLO_AT });
    await settle(app, 2000);
    await app.waitFor(FILE);
    expect(draftIs(app)).toEqual(WHOLE);
  }
  expect(meddled(calls)).toEqual([]);
  await app.press("id:chat-composer-send");
  await settle(app);
  expect(posts.length).toBe(1);
  expect([posts[0].topic_id, posts[0].workspace_dir]).toEqual(["_solo", "/home/u/proj"]);
  expect(JSON.stringify(posts[0])).toContain("console/f1.png");
  expect(draftIs(app).slice(1)).toEqual([0, 0]);
});

test("a message on its way when the page opens was sent: its files and workspace are not the next one's", async () => {
  const { app } = await openDraft({ api: { "POST /proxy:/tasks": { body: { id: "t9", status: "queued", topic_id: "_solo" }, delay: 4000 } } });
  await draftUp(app);
  await app.press("id:chat-composer-send");
  await settle(app, 300);
  await app.host.send("morph.pop", { location: PAGE });
  await settle(app, 1500);
  await app.waitFor("id:solo-workspaces-page");
  await settle(app, 4000);
  await app.press("id:solo-workspaces-back");
  await settle(app, 2000);
  await app.waitFor("id:chat-composer-input");
  expect(draftIs(app).slice(1)).toEqual([0, 0]);
});

test("the draft waits for its own conversation and agent; leaving the chat for good lets its files go", async () => {
  const { app, released } = await openDraft({ endpoints: [localEndpoint(), REMOTE] });
  await draftUp(app);
  await fromMenu(app);
  // Another conversation: no workspace of Solo's draft, nor its files.
  await app.host.send("morph.pop", { location: "/e/default/chat/api" });
  await settle(app, 2000);
  await app.waitFor("id:chat-composer-input");
  expect([app.count(FILE), app.count("id:chat-composer-workspace"), released]).toEqual([0, 0, []]);
  await app.host.send("morph.pop", { location: SOLO_AT });
  await settle(app, 2000);
  await app.waitFor(FILE);
  expect(app.value("id:chat-composer-input")).toBe("look at this");
  // Another agent's Solo.
  await app.host.send("morph.pop", { location: PAGE });
  await settle(app, 2000);
  await app.host.send("morph.pop", { location: "/e/ep_other/chat/_solo" });
  await settle(app, 2000);
  await app.waitFor("id:chat-composer-input");
  expect([app.value("id:chat-composer-input"), app.count(FILE)]).toEqual(["", 0]);
  await app.host.send("morph.pop", { location: SOLO_AT });
  await settle(app, 2000);
  await app.waitFor(FILE);
  expect(released).toEqual([]);
  await app.press("role:button[Remove from task: photo.png]");
  await settle(app);
  expect([app.count(FILE), released]).toEqual([0, ["f1"]]);
  // Left for another page than the workspaces': its files go with it.
  await app.dropFiles("id:chat-composer-input", ["file:///home/u/photo.png"]);
  await settle(app);
  await app.waitFor(FILE);
  await app.press("id:nav-contacts");
  await settle(app, 2000);
  expect(released).toEqual(["f1", "f1"]);
});

test("a phone: the draft's text and file are there on the way back", async () => {
  const { app } = await openWith(runtime(), {
    ...PHONE,
    platform: "android",
    api: { "POST /proxy:/files/upload": { body: { files: [{ name: "report.pdf", dir_name: "file_cache_dir", path: "console/report.pdf" }] } } },
  });
  app.onPick(() => [{ name: "report.pdf", type: "application/pdf", data: new TextEncoder().encode("%PDF-1.4") }]);
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "read it");
  await menu(app);
  await app.press("text:Upload Files");
  await settle(app);
  await app.press("id:chat-attach-source-files");
  await settle(app, 1500);
  await app.waitFor("text:report.pdf");
  await fromMenu(app);
  await app.back();
  await settle(app, 2000);
  await app.waitFor("text:report.pdf");
  expect(app.value("id:chat-composer-input")).toBe("read it");
  expect(app.enabled("id:chat-composer-send")).toBe(true);
});

test("kept drafts: the next holder has what ended meanwhile, and one goes only with nobody to hold it", () => {
  const item = (status: string) => ({ id: "f", name: "a.txt", status, dirName: "", path: "" }) as any;
  const heard: string[] = [];
  const first = takeComposerDrafts("ep");
  const leave = first.hold((key) => heard.push(`first ${key}`));
  first.files.set("k", [item("uploading")]);
  first.workspaceDir.set("/w");
  keepComposerDrafts("ep", first);
  // The next page is there before the first has gone (a slide), or after.
  const next = takeComposerDrafts("ep");
  expect(next).toBe(first);
  const leaveNext = next.hold((key) => heard.push(`next ${key}`));
  leave();
  dropComposerDrafts(first);
  first.files.set("k", [item("ready")]);
  first.notify("k");
  expect(heard).toEqual(["next k"]);
  expect([next.files.get("k")![0].status, next.workspaceDir()]).toEqual(["ready", "/w"]);
  // Another agent has its own.
  expect(takeComposerDrafts("other").files.size).toBe(0);
  // Kept with nobody there; gone once a page leaves with them.
  keepComposerDrafts("ep", next);
  leaveNext();
  dropComposerDrafts(next);
  expect(next.files.size).toBe(1);
  forgetKeptComposerDrafts();
  expect([next.files.size, next.workspaceDir()]).toEqual([0, ""]);
  const last = takeComposerDrafts("ep");
  expect(last === next).toBe(false);
  const leaveLast = last.hold(() => {});
  last.files.set("k", [item("ready")]);
  leaveLast();
  dropComposerDrafts(last);
  expect(last.files.size).toBe(0);
});

for (const [lang, title] of [["en", "Manage workspaces"], ["zh", "管理 Workspace"], ["ja", "Workspace を管理"]] as const) {
  test(`${lang}: the page's words, wide and on phones`, async () => {
    for (const size of [{}, PHONE, { width: 320, height: 640 }]) {
      const { app } = await openWith(runtime([{ path: "/home/u/api", exists: false, kinds: ["attached", "recent", "default"], topics: [{ id: "a", title: "A" }], topics_more: 1 }]), {
        ...size,
        location: PAGE,
        kv: { "quail-language": lang, "mistermorph.fontSize": "5" },
      });
      await app.waitFor(row("/home/u/api"));
      expect(app.texts().includes(title)).toBe(true);
      expect(app.texts().filter((text) => /solo_workspaces|chat_composer_manage/.test(text))).toEqual([]);
    }
  });
}
