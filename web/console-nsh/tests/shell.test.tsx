// The frame: the sidebar's agent switcher, its foldable edge, the phone's bottom navigation with
// its More and agent sheets, and the insecure-connection banner.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { LOCAL_REF, localEndpoint, openConsole } from "./harness";

const REMOTE = {
  endpoint_ref: "ep_remote",
  name: "Remote",
  url: "https://agent.example.com",
  connected: true,
  agent_name: "Atlas",
  mode: "console",
  can_submit: true,
  profile_image_url: "",
};
const THIRD = {
  endpoint_ref: "ep_third",
  name: "Third",
  url: "https://third.example.com",
  connected: true,
  agent_name: "Borealis",
  mode: "console",
  can_submit: true,
  profile_image_url: "",
};
const OFFLINE = {
  endpoint_ref: "ep_offline",
  name: "Sleepy",
  url: "https://sleepy.example.com",
  connected: false,
  agent_name: "Sleepy",
  mode: "console",
  can_submit: true,
  profile_image_url: "",
};

/** The last location the app wrote to the address bar. */
function lastLocation(app: { host: { calls(): { name: string; data: any }[] } }) {
  const writes = app.host.calls().filter((call) => call.name === "morph.history");
  return String(writes.at(-1)?.data?.url || "");
}

test("the agent switcher's bubble switches to each online agent, again and again, and opens the overview", async () => {
  const { app } = await openConsole({
    location: "/e/default/todo",
    endpoints: [localEndpoint(), REMOTE, THIRD, OFFLINE],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:nav-todo");
  // The trigger shows the persona's name from identity.yaml.
  await app.waitFor("id:agent-switcher-trigger >> text:Morph");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-list");
  // The bubble's tail, the section label, the agents and the overview row.
  expect(app.shows("id:agent-switcher-tail")).toBe(true);
  expect(app.shows("id:agent-switcher-list >> text:AGENTS")).toBe(true);
  expect(app.shows("id:agent-switcher-option-ep_remote")).toBe(true);
  expect(app.shows("id:agent-switcher-overview")).toBe(true);
  // Online agents first, the offline one last, shown but not selectable.
  const texts = app.texts();
  expect(texts.indexOf("Atlas")).toBeLessThan(texts.indexOf("Sleepy"));
  expect(texts.indexOf("Borealis")).toBeLessThan(texts.indexOf("Sleepy"));
  expect(app.enabled("id:agent-switcher-option-ep_offline")).toBe(false);
  await expect(app.press("label:Sleepy")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  expect(app.shows("text:No matching agents")).toBe(false);
  // No filter for a short list.
  expect(app.shows("id:agent-switcher-filter")).toBe(false);

  // Each agent row switches and closes the bubble; the switcher then shows the new agent's name.
  await app.press("id:agent-switcher-option-ep_remote");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/ep_remote/todo"));
  await app.waitFor("id:agent-switcher-list", { state: "gone" });
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-list");
  await app.press("label:Borealis");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/ep_third/todo"));
  await app.waitFor("id:agent-switcher-list", { state: "gone" });
  await app.press("id:agent-switcher-trigger");
  // Back to the local agent, whose routes say "default".
  await app.press("id:agent-switcher-option-ep_console_local");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/default/todo"));
  await app.waitFor("id:agent-switcher-list", { state: "gone" });

  await app.press("id:agent-switcher-trigger");
  await app.press("label:Overview");
  await app.waitUntil(() => lastLocation(app) === "/overview");
  // The overview stands alone: no sidebar.
  await app.waitFor("id:sidebar", { state: "gone" });
});

test("the agent switcher's keys pass over offline agents to the overview, and Escape closes it", async () => {
  const { app } = await openConsole({
    location: "/e/default/todo",
    endpoints: [localEndpoint(), REMOTE, OFFLINE],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:agent-switcher-trigger >> text:Morph");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-list");
  await app.keyboard.press("escape");
  await app.waitFor("id:agent-switcher-list", { state: "gone" });
  expect(lastLocation(app)).toBe("/e/default/todo");

  // The highlight starts on the current agent: Down goes to Atlas, Down again past Sleepy
  // (offline) to the overview, Up back to Atlas, which Enter picks.
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-list");
  await app.keyboard.press("down");
  await app.keyboard.press("down");
  await app.keyboard.press("up");
  await app.keyboard.press("enter");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/ep_remote/todo"));
  await app.waitFor("id:agent-switcher-list", { state: "gone" });

  // From Atlas (current now), Down twice: past Sleepy to the overview, and Enter opens it.
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-list");
  await app.keyboard.press("down");
  await app.keyboard.press("enter");
  await app.waitUntil(() => lastLocation(app) === "/overview");
});

test("more than eight agents put a filter in the bubble; the overview stays when nothing matches", async () => {
  const many = Array.from({ length: 9 }, (_, index) => ({
    ...REMOTE,
    endpoint_ref: `ep_${index}`,
    agent_name: `Agent ${index}`,
  }));
  const { app } = await openConsole({ location: "/e/default/todo", endpoints: [localEndpoint(), ...many] });
  await app.waitFor("id:nav-todo");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-filter");
  await app.type("id:agent-switcher-filter", "Agent 7");
  await app.waitFor("id:agent-switcher-list >> text:Agent 7");
  expect(app.shows("id:agent-switcher-list >> text:Agent 3")).toBe(false);
  // The filter matches refs too.
  await app.clear("id:agent-switcher-filter");
  await app.type("id:agent-switcher-filter", "ep_5");
  await app.waitFor("id:agent-switcher-list >> text:Agent 5");
  expect(app.shows("id:agent-switcher-list >> text:Agent 7")).toBe(false);
  await app.press("id:agent-switcher-option-ep_5");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/ep_5/"));
  await app.waitFor("id:agent-switcher-list", { state: "gone" });

  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-filter");
  await app.type("id:agent-switcher-filter", "nobody");
  await app.waitFor("text:No matching agents");
  expect(app.shows("id:agent-switcher-overview")).toBe(true);
  await app.press("id:agent-switcher-overview");
  await app.waitUntil(() => lastLocation(app) === "/overview");
});

test("the folded sidebar's switcher opens the same bubble", async () => {
  const { app } = await openConsole({
    location: "/e/default/todo",
    kv: { "mistermorph.sidebarCollapsed": "1" },
    endpoints: [localEndpoint(), REMOTE],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:agent-switcher-trigger");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-list");
  await app.press("label:Atlas");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/ep_remote/todo"));
});

test("dragging the sidebar's edge folds it to its icons, and the choice is remembered", async () => {
  const { app } = await openConsole({ location: "/e/default/todo", api: { "GET /proxy:/tasks": { body: { items: [] } } } });
  await app.waitFor("id:nav-todo >> text:Jobs");
  await app.drag("id:sidebar-edge", { x: -120, y: 0 });
  await app.waitFor("id:nav-todo >> text:Jobs", { state: "gone" });
  const saved = app.host
    .calls()
    .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.sidebarCollapsed");
  expect((saved.at(-1)?.data as any)?.value).toBe("1");
  // A short drag back that stays nearer the folded width keeps it folded.
  await app.drag("id:sidebar-edge", { x: 30, y: 0 });
  expect(app.shows("id:nav-todo >> text:Jobs")).toBe(false);
  await app.drag("id:sidebar-edge", { x: 140, y: 0 });
  await app.waitFor("id:nav-todo >> text:Jobs");
});

test("pressing the sidebar's edge toggles it", async () => {
  const { app } = await openConsole({ location: "/e/default/todo", api: { "GET /proxy:/tasks": { body: { items: [] } } } });
  await app.waitFor("id:nav-todo >> text:Jobs");
  await app.press("id:sidebar-edge");
  await app.waitFor("id:nav-todo >> text:Jobs", { state: "gone" });
  await app.press("id:sidebar-edge");
  await app.waitFor("id:nav-todo >> text:Jobs");
});

test("a folded sidebar starts folded", async () => {
  const { app } = await openConsole({
    location: "/e/default/todo",
    kv: { "mistermorph.sidebarCollapsed": "1" },
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:nav-todo");
  expect(app.shows("id:nav-todo >> text:Jobs")).toBe(false);
});

test("on a phone the bottom navigation opens More and the agents", async () => {
  const { app } = await openConsole({
    location: "/e/default/todo",
    width: 420,
    height: 860,
    endpoints: [localEndpoint(), REMOTE, THIRD, OFFLINE],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:mobile-bottom-nav");
  expect(app.shows("id:sidebar")).toBe(false);
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more");
  await app.press("id:mobile-more-memories");
  await app.waitFor("id:mobile-more", { state: "gone" });
  await app.waitUntil(() => lastLocation(app) === `/e/default/memories`);
  // On a page kept under More, the More slot says where you are.
  await app.waitFor("label:Memories · More");

  // The agent slot opens the agents' sheet, as More does (no bubble, no tail).
  await app.press("id:mobile-nav-agent");
  await app.waitFor("id:mobile-agents-list");
  expect(app.shows("id:mobile-agents-sheet")).toBe(true);
  expect(app.shows("id:mobile-agents-tail")).toBe(false);
  expect(app.shows("id:mobile-more")).toBe(false);
  await app.keyboard.press("escape");
  await app.waitFor("id:mobile-agents-list", { state: "gone" });

  await app.press("id:mobile-nav-agent");
  await app.waitFor("id:mobile-agents-list");
  await expect(app.press("id:mobile-agent-option-ep_offline")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  await app.press("id:mobile-agent-option-ep_remote");
  await app.waitUntil(() => lastLocation(app) === "/e/ep_remote/memories");
  await app.waitFor("id:mobile-agents-list", { state: "gone" });

  // Again, to another agent.
  await app.press("id:mobile-nav-agent");
  await app.press("id:mobile-agent-option-ep_third");
  await app.waitUntil(() => lastLocation(app) === "/e/ep_third/memories");

  await app.press("id:mobile-nav-agent");
  await app.press("id:mobile-agents-overview");
  await app.waitUntil(() => lastLocation(app) === "/overview");
  // The overview has no bottom navigation.
  await app.waitFor("id:mobile-bottom-nav", { state: "gone" });
});

test("the navigation lists Jobs before Contacts; on a phone Contacts is More's first row, not a slot", async () => {
  const api = { "GET /proxy:/tasks": { body: { items: [] } }, "GET /proxy:/contacts/list": { body: { items: [] } } };
  const wide = await openConsole({ location: "/e/default/todo", api });
  await wide.app.waitFor("id:nav-todo");
  const inOrder = (app: App, ids: string[], axis: "x" | "y") => {
    const at = ids.map((id) => app.layout(`id:${id}`)![axis]);
    expect(at).toEqual([...at].sort((a, b) => a - b));
    expect(new Set(at).size).toBe(ids.length);
  };
  inOrder(wide.app, ["nav-chat", "nav-todo", "nav-contacts", "nav-memories", "nav-stats", "nav-settings"], "y");

  const { app } = await openConsole({ location: "/e/default/todo", width: 390, height: 844, api });
  await app.waitFor("id:mobile-bottom-nav");
  inOrder(app, ["mobile-nav-chat", "mobile-nav-todo", "mobile-nav-more", "mobile-nav-agent"], "x");
  expect(app.count("id:mobile-nav-contacts")).toBe(0);
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more-sheet");
  inOrder(app, ["mobile-more-contacts", "mobile-more-memories", "mobile-more-stats", "mobile-more-settings"], "y");
  // The pages with a slot are not listed again.
  expect(app.count("id:mobile-more-chat") + app.count("id:mobile-more-todo")).toBe(0);

  // Contacts is still a page of the navigation: its list has the bar, whose More slot names it.
  await app.press("id:mobile-more-contacts");
  await app.waitFor("id:mobile-more", { state: "gone" });
  await app.waitUntil(() => lastLocation(app) === "/e/default/contacts");
  await app.waitFor("id:contacts-page");
  await app.waitFor("label:Contacts · More");
  expect(app.shows("id:mobile-bottom-nav")).toBe(true);
});

test("on a 320pt phone every slot of the bottom navigation takes its press", async () => {
  const { app } = await openConsole({
    location: "/e/default/todo",
    width: 320,
    height: 640,
    endpoints: [localEndpoint(), REMOTE],
    api: {
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/todo/tasks": { body: { items: [] } },
      "GET /proxy:/topics": { body: { items: [] } },
    },
  });
  await app.waitFor("id:mobile-bottom-nav");
  await app.press("id:mobile-nav-chat");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/default/chat"));
  await app.press("id:mobile-nav-todo");
  await app.waitUntil(() => lastLocation(app) === "/e/default/todo");
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more");
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more", { state: "gone" });
  // Contacts, through More; then TODO again for the agent's switch below.
  await app.press("id:mobile-nav-more");
  await app.press("id:mobile-more-contacts");
  await app.waitUntil(() => lastLocation(app) === "/e/default/contacts");
  await app.press("id:mobile-nav-todo");
  await app.waitUntil(() => lastLocation(app) === "/e/default/todo");
  await app.press("id:mobile-nav-agent");
  await app.waitFor("id:mobile-agents-list");
  await app.press("id:mobile-agent-option-ep_remote");
  await app.waitUntil(() => lastLocation(app) === "/e/ep_remote/todo");
});

test("the banner says which hop is unencrypted, and closing it lasts", async () => {
  const { app } = await openConsole({
    location: "/e/default/todo",
    endpoints: [localEndpoint({ url: "http://10.0.0.9:8080" })],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:insecure-banner");
  // The test page is on plain HTTP too.
  await app.waitFor("text:This page and the runtime at 10.0.0.9:8080 are on plain HTTP. Others on the network can read what you send.");
  await app.press("id:insecure-banner-close");
  await app.waitFor("id:insecure-banner", { state: "gone" });
  await app.press("id:nav-memories");
  await app.waitUntil(() => lastLocation(app) === "/e/default/memories");
  expect(app.shows("id:insecure-banner")).toBe(false);
});

test("an HTTPS page to a loopback runtime shows no banner", async () => {
  const { app } = await openConsole({
    location: "/e/default/todo",
    host: {
      "morph.boot": {
        runtime: "web",
        origin: "https://console.example.com",
        basePath: "/",
        location: "/e/default/todo",
        kv: { "quail-language": "en" },
        session: {},
        languages: ["en-US"],
        desktopVersion: "",
        features: [],
      },
    },
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:nav-todo");
  expect(app.shows("id:insecure-banner")).toBe(false);
  expect(LOCAL_REF).toBe("ep_console_local");
});
