// The overview: every agent, its state and readout, masked addresses, and where each node goes.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { PHONE_BAR_SIDE, PHONE_BAR_TOP } from "../components/frame/phoneBar";
import { stepHistoryBack, writeHistoryEntry } from "../host.js";
import { localEndpoint, MOBILE_LOCATION_KEY, openConsole } from "./harness";
import { tabHistory } from "./soloWorkStub";

function lastLocation(app: { host: { calls(): { name: string; data: any }[] } }) {
  const writes = app.host.calls().filter((call) => call.name === "morph.history");
  return String(writes.at(-1)?.data?.url || "");
}

/** Browser tab history backed by host.js's own writeHistoryEntry and stepHistoryBack. */
function browserTab(initial: Array<{ url: string; state?: unknown }>, options: { deferPop?: boolean } = {}) {
  const entries: Array<{ state: unknown; url: string }> = initial.map((entry) => ({ state: entry.state ?? null, url: entry.url }));
  let index = entries.length - 1;
  let app: App | null = null;
  let backs = 0;
  let stepping: Promise<unknown> = Promise.resolve();
  const pendingPops: Array<() => Promise<void>> = [];
  const history = {
    get state() {
      return entries[index]?.state ?? null;
    },
    pushState(state: unknown, _title: string, url: string) {
      entries.splice(++index, entries.length, { state, url });
    },
    replaceState(state: unknown, _title: string, url: string) {
      entries[index] = { state, url };
    },
    back() {
      backs += 1;
      if (index <= 0) return;
      index -= 1;
      const deliver = async () => {
        await app?.host.send("morph.pop", { location: entries[index].url });
      };
      if (options.deferPop) pendingPops.push(deliver);
      else stepping = stepping.then(deliver);
    },
  };
  return {
    history,
    attach: (opened: App) => {
      app = opened;
    },
    here: () => entries[index].url,
    backs: () => backs,
    idle: () => stepping,
    flushPop: async () => {
      const next = pendingPops.shift();
      if (next) await next();
    },
    host: {
      "morph.history": ({ op, url }: any) => {
        if (entries[index].url === url) return null;
        writeHistoryEntry(op, url, history as any);
        return null;
      },
      "morph.history.back": () => {
        stepHistoryBack(history as any);
        return null;
      },
    },
  };
}

const REMOTE = {
  endpoint_ref: "ep_remote",
  name: "",
  url: "https://agent.example.com:8443",
  connected: true,
  agent_name: "",
  mode: "console",
  can_submit: true,
  profile_image_url: "",
};
const OFFLINE = { ...REMOTE, endpoint_ref: "ep_offline", url: "https://sleepy.example.com", connected: false, agent_name: "Sleepy" };
const CHECKING = {
  ...REMOTE,
  endpoint_ref: "ep_checking",
  url: "https://slow.example.com",
  connected: false,
  health_pending: true,
  agent_name: "Slowpoke",
};

test("the overview lists the console and its agents, with readouts for the online ones", async () => {
  const { app } = await openConsole({
    location: "/overview",
    endpoints: [localEndpoint(), REMOTE, OFFLINE, CHECKING],
    api: {
      "GET /proxy:/overview": {
        body: { health: "ok", uptime_sec: 3700, llm: { model: "gpt-test" }, channel: { telegram_running: true } },
      },
      "GET /proxy:/stats/llm/usage": {
        body: { summary: { requests: 42, total_tokens: 12345, total_cost: 1.5, input_tokens: 1000, cached_input_tokens: 500 } },
      },
    },
  });
  await app.waitFor("id:overview-page");
  await app.waitFor("id:overview-node-ep_console_local");
  await app.waitFor("text:Current console");
  await app.waitFor("text:Sleepy");
  await app.waitFor("text:Slowpoke");
  await app.waitFor("label:Checking connection");
  // An agent without a name shows its address, masked until asked.
  await app.waitFor("label:Address hidden");
  // Readouts for the console and the online agent.
  await app.waitUntil(() => app.count("id:overview-readout") === 2);
  await app.waitFor("text:gpt-test >> nth=0");
  await app.waitFor("label:42 >> nth=0");
  await app.waitFor("label:50% >> nth=0");
  await app.waitFor("label:1h 01m >> nth=0");
  // The address toggle unmasks, and is remembered.
  await app.press("id:overview-address-toggle");
  await app.waitUntil(() =>
    app.host
      .calls()
      .some((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph_console_overview_show_addresses" && (call.data as any)?.value === "true"),
  );
  await app.waitFor("id:overview-node-ep_remote", { timeout: 2000 });
  expect(app.shows("label:Address hidden")).toBe(false);
});

test("an online agent opens its chat; offline ones do not open", async () => {
  const { app } = await openConsole({ location: "/overview", endpoints: [localEndpoint(), { ...REMOTE, agent_name: "Atlas" }, OFFLINE] });
  await app.waitFor("id:overview-node-ep_offline");
  await expect(app.press("id:overview-node-ep_offline")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  expect(lastLocation(app)).toBe("/overview");
  await app.press("id:overview-node-ep_remote");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/ep_remote/chat"));
});

test("Add Agent opens the console's endpoint settings", async () => {
  const { app } = await openConsole({ location: "/overview" });
  await app.waitFor("id:overview-add");
  await app.press("id:overview-add");
  await app.waitUntil(() => lastLocation(app).startsWith("/e/default/settings/console"));
  expect(lastLocation(app)).toContain("add=agent");
});

test("with no endpoints the overview says so", async () => {
  const { app } = await openConsole({ location: "/overview", endpoints: [] });
  await app.waitFor("id:overview-empty");
  await app.waitFor("text:No endpoints");
  expect(app.shows("id:overview-address-toggle")).toBe(false);
});

test("a failed endpoint list shows its error", async () => {
  const { app } = await openConsole({
    location: "/overview",
    api: { "GET /endpoints": { status: 500, body: { error: "endpoints unavailable" } } },
  });
  await app.waitFor("text:endpoints unavailable");
  expect(app.shows("id:overview-empty")).toBe(false);
});

test("a remembered choice shows addresses from the start", async () => {
  const { app } = await openConsole({
    location: "/overview",
    endpoints: [localEndpoint(), REMOTE],
    kv: { mistermorph_console_overview_show_addresses: "true" },
  });
  await app.waitFor("id:overview-node-ep_remote");
  expect(app.shows("label:Address hidden")).toBe(false);
});

test("the back button returns to the previous page and stays put with none", async () => {
  const tab = tabHistory("/e/default/todo");
  const { app } = await openConsole({
    location: "/e/default/todo",
    endpoints: [localEndpoint(), REMOTE],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
    host: tab.host,
  });
  tab.attach(app);
  await app.waitFor("id:agent-switcher-trigger");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-overview");
  await app.press("id:agent-switcher-overview");
  await app.waitFor("id:overview-page");
  await app.waitFor("id:overview-back");
  expect(app.shows("label:Back to the previous page")).toBe(true);
  await app.press("id:overview-back");
  await tab.idle();
  await app.waitUntil(() => tab.here() === "/e/default/todo");
  await app.waitFor("id:overview-page", { state: "gone" });
  expect(tab.steps()).toBe(1);

  // Desktop has no browser history: goBackTo replaces with the previous page directly.
  const desktop = await openConsole({
    runtime: "desktop",
    location: "/e/default/todo",
    endpoints: [localEndpoint(), REMOTE],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await desktop.app.waitFor("id:agent-switcher-trigger");
  await desktop.app.press("id:agent-switcher-trigger");
  await desktop.app.waitFor("id:agent-switcher-overview");
  await desktop.app.press("id:agent-switcher-overview");
  await desktop.app.waitFor("id:overview-back");
  await desktop.app.press("id:overview-back");
  await desktop.app.waitUntil(() => lastLocation(desktop.app) === "/e/default/todo");
  await desktop.app.waitFor("id:overview-page", { state: "gone" });

  // Opened directly on /overview (depth 0) even with an earlier site in the tab: host does not step back.
  const directTab = browserTab([{ url: "https://example.com" }, { url: "/overview" }]);
  const direct = await openConsole({ location: "/overview", endpoints: [localEndpoint()], host: directTab.host });
  directTab.attach(direct.app);
  await direct.app.waitFor("id:overview-back");
  await direct.app.press("id:overview-back");
  await directTab.idle();
  await direct.app.wait(100);
  expect(directTab.backs()).toBe(0);
  expect(directTab.here()).toBe("/overview");
  expect(direct.app.shows("id:overview-page")).toBe(true);
});

test("on Android the back button and system back return to the previous page, or stay put with none", async () => {
  const { app } = await openConsole({
    platform: "android",
    location: "/e/default/todo",
    endpoints: [localEndpoint(), REMOTE],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  const at = () => String(app.storage()[MOBILE_LOCATION_KEY] || "");
  await app.waitFor("id:mobile-nav-agent");
  await app.press("id:mobile-nav-agent");
  await app.waitFor("id:mobile-agents-overview");
  await app.press("id:mobile-agents-overview");
  await app.waitFor("id:overview-back");
  await app.waitUntil(() => at() === "/overview");

  await app.press("id:overview-back");
  await app.waitUntil(() => at() === "/e/default/todo");
  await app.waitFor("id:overview-page", { state: "gone" });

  // Android system back does the same.
  await app.press("id:mobile-nav-agent");
  await app.waitFor("id:mobile-agents-overview");
  await app.press("id:mobile-agents-overview");
  await app.waitFor("id:overview-back");
  await app.waitUntil(() => at() === "/overview");
  await app.back();
  await app.waitUntil(() => at() === "/e/default/todo");
  await app.waitFor("id:overview-page", { state: "gone" });

  // Direct on /overview: the button stays put, and Android system back is left to the system.
  const direct = await openConsole({ platform: "android", location: "/overview", endpoints: [localEndpoint()] });
  await direct.app.waitFor("id:overview-back");
  await direct.app.press("id:overview-back");
  await direct.app.wait(100);
  await expect(direct.app.back()).rejects.toMatchObject({ code: "ERR_NSH_TEST_NO_BACK" });
  expect(String(direct.app.storage()[MOBILE_LOCATION_KEY] || "")).toBe("/overview");
  expect(direct.app.shows("id:overview-page")).toBe(true);
});

test("after a browser reload the back button still steps back through the tab's history", async () => {
  const tab = browserTab([{ url: "https://example.com" }, { url: "/e/default/todo" }]);
  writeHistoryEntry("push", "/overview", tab.history as any);
  const { app } = await openConsole({
    location: "/overview",
    endpoints: [localEndpoint(), REMOTE],
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
    host: tab.host,
  });
  tab.attach(app);
  await app.waitFor("id:overview-page");
  await app.waitFor("id:overview-back");
  await app.press("id:overview-back");
  await tab.idle();
  await app.waitUntil(() => tab.here() === "/e/default/todo");
  await app.waitFor("id:overview-page", { state: "gone" });
  expect(tab.backs()).toBe(1);
});

test("after a browser reload a double back press before popstate only steps back one page", async () => {
  const tab = browserTab([{ url: "/e/default/chat" }], { deferPop: true });
  writeHistoryEntry("push", "/e/default/todo", tab.history as any);
  writeHistoryEntry("push", "/overview", tab.history as any);
  const { app } = await openConsole({
    location: "/overview",
    endpoints: [localEndpoint(), REMOTE],
    api: { "GET /proxy:/tasks": { body: { items: [] } }, "GET /proxy:/topics": { body: { items: [] } } },
    host: tab.host,
  });
  tab.attach(app);
  await app.waitFor("id:overview-page");
  await app.waitFor("id:overview-back");

  // Two rapid presses while the first history.back() has not fired popstate yet: only one step back.
  await app.press("id:overview-back");
  await app.press("id:overview-back");
  expect(tab.backs()).toBe(1);
  expect(tab.here()).toBe("/e/default/todo");

  await tab.flushPop();
  await app.waitFor("id:overview-page", { state: "gone" });
  expect(tab.backs()).toBe(1);
  expect(tab.here()).toBe("/e/default/todo");
});

test("a second back press while the first navigation still loads only goes back one page", async () => {
  const expires = new Date(Date.now() + 86_400_000).toISOString();
  let slow = false;
  const authApi = {
    "GET /auth/me": () => {
      const delayed = slow;
      slow = false;
      return { delay: delayed ? 600 : 0, body: { account: "console", expires_at: expires } };
    },
    "GET /proxy:/tasks": { body: { items: [] } },
    "GET /proxy:/topics": { body: { items: [] } },
  };

  // Web: /e/default/chat -> /e/default/todo -> /overview, then double-press back while /auth/me waits.
  const tab = tabHistory("/e/default/chat");
  const { app } = await openConsole({
    location: "/e/default/chat",
    endpoints: [localEndpoint(), REMOTE],
    api: authApi,
    host: tab.host,
  });
  tab.attach(app);
  await app.waitFor("id:nav-todo");
  await app.press("id:nav-todo");
  await app.waitUntil(() => tab.here() === "/e/default/todo");
  await app.waitFor("id:agent-switcher-trigger");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-overview");
  await app.press("id:agent-switcher-overview");
  await app.waitFor("id:overview-back");
  await app.waitUntil(() => tab.here() === "/overview");

  slow = true;
  await app.press("id:overview-back");
  await tab.idle();
  // Still showing /overview while /auth/me waits: a second press must not pop a second entry.
  expect(app.shows("id:overview-page")).toBe(true);
  await app.press("id:overview-back");
  await tab.idle();
  expect(tab.steps()).toBe(1);
  expect(tab.here()).toBe("/e/default/todo");
  await app.waitFor("id:overview-page", { state: "gone" });
  expect(tab.here()).toBe("/e/default/todo");
  expect(tab.steps()).toBe(1);

  // Android: /e/default/chat -> /e/default/todo -> /overview, then double-press while /auth/me waits.
  const phone = await openConsole({
    platform: "android",
    location: "/e/default/chat",
    endpoints: [localEndpoint(), REMOTE],
    api: authApi,
  });
  const at = () => String(phone.app.storage()[MOBILE_LOCATION_KEY] || "");
  await phone.app.waitFor("id:mobile-nav-todo");
  await phone.app.press("id:mobile-nav-todo");
  await phone.app.waitUntil(() => at() === "/e/default/todo");
  await phone.app.press("id:mobile-nav-agent");
  await phone.app.waitFor("id:mobile-agents-overview");
  await phone.app.press("id:mobile-agents-overview");
  await phone.app.waitFor("id:overview-back");
  await phone.app.waitUntil(() => at() === "/overview");

  slow = true;
  await phone.app.press("id:overview-back");
  expect(phone.app.shows("id:overview-page")).toBe(true);
  await phone.app.press("id:overview-back");
  expect(at()).toBe("/e/default/todo");
  await phone.app.waitFor("id:overview-page", { state: "gone" });
  expect(at()).toBe("/e/default/todo");
});

test("on Android a quick second system Back while going back is handled, while a tapped agent does not swallow Back", async () => {
  const expires = new Date(Date.now() + 86_400_000).toISOString();
  let slow = false;
  const authApi = {
    "GET /auth/me": () => {
      const delayed = slow;
      slow = false;
      return { delay: delayed ? 1500 : 0, body: { account: "console", expires_at: expires } };
    },
    "GET /proxy:/tasks": { body: { items: [] } },
    "GET /proxy:/topics": { body: { items: [] } },
  };

  // TODO -> /overview, then two quick Android system Backs while /auth/me waits 1500 ms:
  // both presses are handled (no ERR_NSH_TEST_NO_BACK) and the app lands back on TODO.
  const phone = await openConsole({
    platform: "android",
    location: "/e/default/todo",
    endpoints: [localEndpoint(), REMOTE],
    api: authApi,
  });
  const at = () => String(phone.app.storage()[MOBILE_LOCATION_KEY] || "");
  await phone.app.waitFor("id:mobile-nav-agent");
  await phone.app.press("id:mobile-nav-agent");
  await phone.app.waitFor("id:mobile-agents-overview");
  await phone.app.press("id:mobile-agents-overview");
  await phone.app.waitFor("id:overview-back");
  await phone.app.waitUntil(() => at() === "/overview");

  slow = true;
  await phone.app.back();
  expect(phone.app.shows("id:overview-page")).toBe(true);
  await phone.app.back();
  expect(phone.app.shows("id:overview-page")).toBe(true);
  expect(at()).toBe("/e/default/todo");
  await phone.app.waitFor("id:overview-page", { state: "gone", timeout: 4000 });
  expect(at()).toBe("/e/default/todo");

  // Re-open /overview, tap an online agent while /auth/me waits 1500 ms: system Back is not swallowed.
  await phone.app.press("id:mobile-nav-agent");
  await phone.app.waitFor("id:mobile-agents-overview");
  await phone.app.press("id:mobile-agents-overview");
  await phone.app.waitFor("id:overview-node-ep_remote");
  await phone.app.waitUntil(() => at() === "/overview");

  slow = true;
  await phone.app.press("id:overview-node-ep_remote");
  expect(phone.app.shows("id:overview-page")).toBe(true);
  await expect(phone.app.back()).rejects.toMatchObject({ code: "ERR_NSH_TEST_NO_BACK" });
  await phone.app.waitFor("id:overview-page", { state: "gone", timeout: 4000 });
  expect(at().startsWith("/e/ep_remote/chat")).toBe(true);
});

test("the back button and address toggle sit at the phone bar's inset on a phone and at the desktop inset on wide windows", async () => {
  const phone = await openConsole({ width: 390, height: 844, location: "/overview", endpoints: [localEndpoint()] });
  await phone.app.waitFor("id:overview-back");
  await phone.app.waitFor("id:overview-address-toggle");
  const phonePage = phone.app.layout("id:overview-page")!;
  const phoneBack = phone.app.layout("id:overview-back")!;
  const phoneToggle = phone.app.layout("id:overview-address-toggle")!;
  expect(Math.abs(phoneBack.x - phonePage.x - PHONE_BAR_SIDE)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(phoneBack.y - phonePage.y - PHONE_BAR_TOP)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(phoneToggle.y - phonePage.y - PHONE_BAR_TOP)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(phonePage.x + phonePage.width - (phoneToggle.x + phoneToggle.width) - PHONE_BAR_SIDE)).toBeLessThanOrEqual(0.5);

  const desktop = await openConsole({ width: 1280, height: 800, location: "/overview", endpoints: [localEndpoint()] });
  await desktop.app.waitFor("id:overview-back");
  await desktop.app.waitFor("id:overview-address-toggle");
  const desktopPage = desktop.app.layout("id:overview-page")!;
  const desktopBack = desktop.app.layout("id:overview-back")!;
  const desktopToggle = desktop.app.layout("id:overview-address-toggle")!;
  expect(Math.abs(desktopBack.x - desktopPage.x - 20)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(desktopBack.y - desktopPage.y - 12)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(desktopToggle.y - desktopPage.y - 12)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(desktopPage.x + desktopPage.width - (desktopToggle.x + desktopToggle.width) - 20)).toBeLessThanOrEqual(0.5);
});
