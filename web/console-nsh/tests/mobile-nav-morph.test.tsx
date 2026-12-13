// The phone's bottom navigation sinking under Solo's conversation and coming back (FT210): it waits
// for the page to have come, one panel changes shape all the way (tests/navPanelConsole.tsx reports
// every moment of it), its handle comes once it has its shape and goes as it turns back, and whatever turns it round goes on from where it is. What a browser alone shows (the
// pixels, a touch the system takes away, reduced motion switched on part-way) is listed in
// docs/console/mobile-bottom-nav.md.
import { expect, test } from "nsh/test";
import { barShadow, BAR_SIDE, mobileNavSlots, navHandleInk, navPanelFrame, navPanelShadow, navRevealRoom, navRoomAt, navSinkWay, navSlotsOut, MOBILE_NAV_HANDLE_HEIGHT, MOBILE_NAV_PEEK_HEIGHT } from "../components/frame/mobileBar";
import { shadowColor } from "../components/solidLook";
import { PANE_ARRIVAL_MS } from "../components/motion/PaneStack";
import { navPanel, openConsole, type ApiHandler, type ApiRequest, type ConsoleOptions, type NavPanelReport } from "./harness";

const T0 = new Date(Date.now() - 60_000).toISOString();
const TOPICS = [
  { id: "_solo", title: "Solo", created_at: T0, updated_at: T0 },
  { id: "topic-1", title: "Trip plans", created_at: T0, updated_at: T0 },
];
const CONTACTS = Array.from({ length: 40 }, (_, at) => ({ contact_id: `c${at}`, kind: "human", contact_nickname: `Person ${at}`, status: "active", channel: "telegram" }));
const API: Record<string, ApiHandler> = {
  "GET /proxy:/topics": { body: { items: TOPICS } },
  "GET /proxy:/tasks": (request: ApiRequest) => ({
    body: {
      items: (request.uri || "").includes("topic_id=_solo")
        ? [{ id: "t1", task: "ask t1", topic_id: "_solo", status: "done", created_at: T0, started_at: T0, finished_at: T0, result: { final: { output: "Answer t1." } } }]
        : [],
    },
  }),
  "GET /proxy:/contacts/list": { body: { items: CONTACTS } },
};
const CONTACTS_PAGE = "/e/default/contacts";
const SOLO_PAGE = "/e/default/chat/_solo";
const NOTE = "can make mistakes";

async function openPhone(options: Partial<ConsoleOptions> = {}) {
  const { app, calls } = await openConsole({
    width: 390,
    height: 844,
    location: CONTACTS_PAGE,
    kv: { "mistermorph.chatMode": "solo" },
    navPanel: true,
    ...options,
    api: { ...API, ...options.api },
  });
  await app.waitFor("id:mobile-bottom-nav");
  const nav = navPanel(app);
  const settled = (state: NavPanelReport["state"]) =>
    app.waitUntil(() => {
      const at = nav.now();
      const sunk = state === "sunk" ? 1 : 0;
      return at.state === state && at.progress === sunk && at.reveal === sunk;
    });
  const pushes = () => app.host.calls().concat(app.host.posts()).filter((entry) => entry.name === "morph.history" && (entry.data as { op?: string }).op === "push").length;
  return { app, calls, nav, settled, pushes };
}

/** The first report after each change of state is where the panel was before it. */
function expectTurnsInPlace(all: NavPanelReport[]) {
  for (let i = 1; i < all.length; i += 1) {
    if (all[i].state === all[i - 1].state) continue;
    expect(Math.abs(all[i].progress - all[i - 1].progress)).toBeLessThan(0.02);
    expect(Math.abs(all[i].edge - all[i - 1].edge)).toBeLessThan(2);
    expect(Math.abs(all[i].room - all[i - 1].room)).toBeLessThan(3);
    expect(Math.abs(all[i].reveal - all[i - 1].reveal)).toBeLessThan(0.05);
  }
}

/* ---------- the outline ---------- */

// Expanded 4-slot capsules (room-limited at 320pt, capped at 288pt row / 297pt capsule from 360pt up)
// and a compact 4-slot capsule (240pt row / 249pt capsule).
const CASES = [
  { width: 320, rowWidth: mobileNavSlots(320, 4, true).rowWidth, rowHeight: 56, below: 0 },
  { width: 360, rowWidth: mobileNavSlots(360, 4, true).rowWidth, rowHeight: 56, below: 24 },
  { width: 390, rowWidth: mobileNavSlots(390, 4, true).rowWidth, rowHeight: 56, below: 34 },
  { width: 390, rowWidth: mobileNavSlots(390, 4, false).rowWidth, rowHeight: 50, below: 34 },
  { width: 844, rowWidth: mobileNavSlots(844, 4, true).rowWidth, rowHeight: 56, below: 21 },
];

test("the panel's outline goes from the capsule round its slots to the sunk panel without a jump", () => {
  for (const at of CASES) {
    const up = navPanelFrame(0, at);
    expect(up).toEqual({ left: (at.width - at.rowWidth - 9) / 2, bottom: at.below + 8, width: at.rowWidth + 9, height: at.rowHeight + 9, radius: (at.rowHeight + 9) / 2, top: 0 });
    const sunk = navPanelFrame(1, at);
    // Its top stands over the inset, its lower edge and its slots are out of the window.
    expect(Math.round((sunk.bottom + sunk.height) * 100) / 100).toBe(MOBILE_NAV_PEEK_HEIGHT + at.below);
    expect(sunk.bottom + 9 + at.rowHeight).toBeLessThanOrEqual(0);
    expect([sunk.left, sunk.width, sunk.radius]).toEqual([BAR_SIDE, at.width - 2 * BAR_SIDE, 20]);
    // Up or sunk, it keeps the window's 16pt sides (the phone's chat gutter).
    expect(BAR_SIDE).toBe(16);
    expect(up.left).toBeGreaterThanOrEqual(BAR_SIDE);
    expect(up.left + up.width).toBeLessThanOrEqual(at.width - BAR_SIDE);
    // Past the ends it stays at them.
    expect(navPanelFrame(-0.2, at)).toEqual(up);
    expect(navPanelFrame(1.2, at)).toEqual(sunk);
    let before = up;
    let overlapped = 0;
    for (let step = 1; step <= 200; step += 1) {
      const now = navPanelFrame(step / 200, at);
      const way = navSinkWay(at.rowHeight, at.below);
      for (const key of ["left", "bottom", "width", "height", "radius", "top"] as const) {
        expect(Math.abs(now[key] - before[key])).toBeLessThan(Math.max(way, at.width) / 40);
      }
      // Never much less of it in the window than sunk, never a gap under it.
      expect(now.bottom + now.height).toBeGreaterThan(at.below + MOBILE_NAV_PEEK_HEIGHT - 8);
      expect(now.bottom).toBeLessThanOrEqual(before.bottom);
      expect(now.top).toBeGreaterThanOrEqual(before.top);
      // The slots are the same ones, as far above the panel's foot all the way.
      expect(Math.abs(now.height - now.top - (at.rowHeight + 9))).toBeLessThan(1e-9);
      if (now.bottom < before.bottom && now.top > before.top) overlapped += 1;
      before = now;
    }
    // It grows while it sinks, for most of the way.
    expect(overlapped).toBeGreaterThan(100);
  }
  // Expanded at 390pt: starts centred at 297pt (left 46.5) and grows smoothly to the sunk panel [16, 358].
  const expanded390 = CASES[2];
  const up390 = navPanelFrame(0, expanded390);
  const sunk390 = navPanelFrame(1, expanded390);
  expect([up390.left, up390.width]).toEqual([46.5, 297]);
  expect([sunk390.left, sunk390.width]).toEqual([16, 358]);
  let prev390 = up390;
  for (let step = 1; step <= 20; step += 1) {
    const now = navPanelFrame(step / 20, expanded390);
    expect(now.width).toBeGreaterThanOrEqual(prev390.width);
    expect(now.left).toBeLessThanOrEqual(prev390.left);
    prev390 = now;
  }
  // A row the window has no room for is held to the window's sides.
  expect(navPanelFrame(0, { width: 320, rowWidth: 300, rowHeight: 56, below: 0 })).toMatchObject({ left: 16, width: 288 });
});

test("the panel's shadow is the capsule's while it is up, and lighter and closer as it sinks", () => {
  expect(navPanelShadow(0)).toBe(barShadow());
  expect(navPanelShadow(1)).toBe(`0 2px 8px ${shadowColor(0.035)}, 0 1px 3px ${shadowColor(0.025)}`);
  // Past the ends it stays at them.
  expect(navPanelShadow(-0.5)).toBe(navPanelShadow(0));
  expect(navPanelShadow(1.5)).toBe(navPanelShadow(1));
  // On the way: its offset and blur only shrink, never below the sunk panel's.
  const size = (progress: number) => (/^0 ([\d.]+)px ([\d.]+)px /.exec(navPanelShadow(progress)) || []).slice(1).map(Number);
  let before = size(0);
  expect(before).toEqual([6, 20]);
  for (let step = 1; step <= 20; step += 1) {
    const now = size(step / 20);
    expect(now[0]).toBeLessThan(before[0]);
    expect(now[1]).toBeLessThan(before[1]);
    before = now;
  }
  expect(before).toEqual([2, 8]);
  expect(new Set(Array.from({ length: 21 }, (_, step) => navPanelShadow(step / 20))).size).toBe(21);
});

test("the handle has room only near the end, the handle over the navigation only near the start", () => {
  expect([navRevealRoom(1), navRevealRoom(0.65), navRevealRoom(0)]).toEqual([1, 0, 0]);
  expect([navHandleInk(0), navHandleInk(0.35), navHandleInk(1)]).toEqual([1, 0, 0]);
  for (let step = 0; step <= 100; step += 1) expect(navRevealRoom(step / 100) * navHandleInk(step / 100)).toBe(0);
  expect([navSlotsOut(0.5), navSlotsOut(1)]).toEqual([false, true]);
  expect(navRoomAt(0, 0)).toBe(84);
  expect(navRoomAt(0, 1)).toBe(84 + MOBILE_NAV_HANDLE_HEIGHT);
  expect(navRoomAt(1, 1)).toBe(MOBILE_NAV_PEEK_HEIGHT);
});

/* ---------- into Solo ---------- */

for (const [name, from, slot] of [
  ["Contacts", CONTACTS_PAGE, "mobile-nav-chat"],
  ["the jobs", "/e/default/todo", "mobile-nav-chat"],
] as const) {
  test(`Solo from ${name}: the page first, then one panel sinking as it grows, then its handle`, async () => {
    const { app, nav, settled, pushes } = await openPhone({ location: from });
    expect(nav.now().state).toBe("up");
    const before = pushes();
    nav.mark();
    await app.press(`id:${slot}`);
    await settled("sunk");
    const all = nav.all();
    // The navigation stands as it was until the page has come.
    const first = all.findIndex((at) => at.progress > 0);
    expect(all.slice(0, first).every((at) => at.edge === 73 && at.reveal === 0 && at.hide === 0)).toBe(true);
    expect(all.slice(0, first).some((at) => at.state === "entering" && !at.still)).toBe(true);
    expect(all.slice(first).every((at) => at.still && at.state === "sunk")).toBe(true);
    // One panel: always there, at every size in between, on its way and back on none of it.
    const moving = all.slice(first).filter((at) => at.progress < 1);
    expect(moving.length).toBeGreaterThan(4);
    for (let i = 1; i < all.length; i += 1) {
      expect(all[i].progress).toBeGreaterThanOrEqual(all[i - 1].progress);
      expect(all[i].height).toBeGreaterThanOrEqual(all[i - 1].height);
      expect(all[i].room).toBeLessThanOrEqual(all[i - 1].room + 0.01);
    }
    // Nothing of the handle before it has its shape; the handle over the navigation never.
    expect(moving.every((at) => at.reveal === 0)).toBe(true);
    expect(all.every((at) => at.hide === 0)).toBe(true);
    const revealing = all.filter((at) => at.reveal > 0 && at.reveal < 1);
    expect(revealing.length).toBeGreaterThan(1);
    expect(revealing.every((at) => at.progress === 1 && at.edge === MOBILE_NAV_PEEK_HEIGHT && at.height === 97)).toBe(true);
    expectTurnsInPlace(all);
    // No note, the address Solo's, one entry of the history for the press (its redirect replaces it).
    expect(app.texts().some((text) => text.includes(NOTE))).toBe(false);
    expect(app.shows("id:mobile-nav-peek-handle")).toBe(true);
    expect(app.enabled("id:mobile-nav-peek-button")).toBe(true);
    expect(pushes()).toBe(before + 1);
    await app.dispose();
  });
}

test("the navigation waits for the end of the slide, however long it is", async () => {
  const { app, nav, settled } = await openPhone({ slowSlides: true });
  nav.mark();
  await app.press("id:mobile-nav-chat");
  await app.waitUntil(() => nav.now().state === "entering");
  await app.wait(1200);
  expect(nav.all().every((at) => at.progress === 0 && at.reveal === 0 && at.hide === 0 && at.edge === 73)).toBe(true);
  // Its slots take presses meanwhile; nothing says it can be brought back, as it never left.
  expect(app.enabled("id:mobile-nav-todo")).toBe(true);
  expect(app.enabled("id:mobile-nav-handle")).toBe(false);
  expect(app.shows("id:mobile-nav-peek-button")).toBe(false);
  // A resize ends the slide: it sinks then.
  await app.setViewport(390, 840);
  await settled("sunk");
  expectTurnsInPlace(nav.all());
});

test("leaving before the page has come, it never sinks", async () => {
  const { app, nav } = await openPhone({ slowSlides: true });
  nav.mark();
  await app.press("id:mobile-nav-chat");
  await app.waitUntil(() => nav.now().state === "entering");
  await app.press("id:mobile-nav-more");
  await app.press("id:mobile-more-contacts");
  await app.waitUntil(() => nav.now().state === "up");
  await app.setViewport(390, 840);
  await app.wait(900);
  expect(nav.all().every((at) => at.progress === 0 && at.reveal === 0)).toBe(true);
  // Again: the second entry waits for its own page.
  await app.press("id:mobile-nav-chat");
  await app.waitUntil(() => nav.now().state === "entering");
  await app.wait(600);
  expect(nav.now().progress).toBe(0);
  await app.setViewport(390, 836);
  await app.waitUntil(() => nav.now().progress === 1);
});

test("an address asked for is not a page: while the guard runs the navigation stays", async () => {
  let slow = false;
  const { app, nav, settled } = await openPhone({
    api: { "GET /auth/me": () => ({ delay: slow ? 900 : 0, body: { account: "console", expires_at: new Date(Date.now() + 86_400_000).toISOString() } }) },
  });
  nav.mark();
  slow = true;
  // A link to Solo's own address, from another page.
  await app.host.send("morph.pop", { location: SOLO_PAGE });
  await app.wait(400);
  expect(nav.all().every((at) => at.state === "up" && at.progress === 0)).toBe(true);
  await settled("sunk");
  const all = nav.all();
  expect(all.filter((at) => at.progress > 0).every((at) => at.still)).toBe(true);
  expectTurnsInPlace(all);
});

test("a conversation still loading, empty or failed sinks it all the same", async () => {
  for (const tasks of [
    { delay: 3000, body: { items: [] } },
    { body: { items: [] } },
    { status: 500, body: { error: "no" } },
  ]) {
    const { app, nav, settled } = await openPhone({ api: { "GET /proxy:/tasks": tasks } });
    const started = Date.now();
    nav.mark();
    await app.press("id:mobile-nav-chat");
    await settled("sunk");
    if ("delay" in tasks) expect(Date.now() - started).toBeLessThan(2900);
    expect(nav.all().filter((at) => at.progress > 0).every((at) => at.still)).toBe(true);
    await app.dispose();
  }
});

test("over the topic list, Solo's conversation slides in before it sinks", async () => {
  const { app, nav, settled } = await openPhone({ location: "/e/default/chat", kv: { "mistermorph.chatMode": "topics" } });
  // Past the page's arrival: opening a conversation now slides it in (PaneStack).
  await app.wait(PANE_ARRIVAL_MS + 200);
  nav.mark();
  await nav.play([{ at: 0, go: SOLO_PAGE }]);
  await settled("sunk");
  const all = nav.all();
  expect(all.some((at) => at.state === "entering")).toBe(true);
  expect(all.filter((at) => at.state === "entering").every((at) => at.progress === 0 && at.reveal === 0)).toBe(true);
  expect(all.filter((at) => at.state === "none")).toEqual([]);
  expectTurnsInPlace(all);
});

test("opened at Solo's address it is sunk from the first moment", async () => {
  const { app, nav } = await openPhone({ location: SOLO_PAGE });
  await app.waitFor("id:mobile-nav-peek-button");
  await app.wait(600);
  expect(nav.all().every((at) => at.state === "sunk" && at.progress === 1 && at.reveal === 1)).toBe(true);
});

test("from a compact capsule it sinks as from an expanded one", async () => {
  const { app, nav, settled } = await openPhone();
  await app.scroll("id:contacts-list", 400);
  await app.waitFor("id:mobile-nav-row.compact");
  nav.mark();
  await app.press("id:mobile-nav-chat");
  await settled("sunk");
  const all = nav.all();
  // The capsule's own resize (the route's reset) and the sinking: no step of its height or its edge.
  for (let i = 1; i < all.length; i += 1) {
    const ms = Math.max(17, all[i].t - all[i - 1].t);
    expect(Math.abs(all[i].edge - all[i - 1].edge)).toBeLessThan(ms * 1.5);
  }
  expect(all.filter((at) => at.progress > 0).every((at) => at.still)).toBe(true);
  expectTurnsInPlace(all);
});

/* ---------- and back ---------- */

test("a press on the panel's top brings the navigation back on the same page, and its handle sinks it again", async () => {
  const { app, nav, settled, pushes } = await openPhone({ location: SOLO_PAGE });
  await app.waitFor("id:mobile-nav-peek-button");
  await app.type("id:chat-composer-input", "a draft");
  const before = pushes();
  nav.mark();
  await app.press("id:mobile-nav-peek-button");
  await settled("raised");
  const up = nav.all();
  for (let i = 1; i < up.length; i += 1) {
    expect(up[i].progress).toBeLessThanOrEqual(up[i - 1].progress);
    expect(up[i].reveal).toBeLessThanOrEqual(up[i - 1].reveal);
    expect(up[i].room).toBeGreaterThanOrEqual(up[i - 1].room - 0.01);
  }
  // Gone well before the slots are back, and the panel's growth with it.
  expect(up.filter((at) => at.progress < 0.65).every((at) => at.reveal === 0)).toBe(true);
  expect(nav.now()).toMatchObject({ edge: 73, height: 65, hide: 1, room: 106, radius: 32.5 });
  expectTurnsInPlace(up);
  expect(app.enabled("id:mobile-nav-todo")).toBe(true);
  expect(app.shows("id:mobile-nav-peek-button")).toBe(false);

  nav.mark();
  await app.press("id:mobile-nav-handle");
  await settled("sunk");
  const down = nav.all();
  expect(down.filter((at) => at.progress < 1).every((at) => at.reveal === 0)).toBe(true);
  expectTurnsInPlace(down);
  // The same page: no history, the draft as it was.
  expect(pushes()).toBe(before);
  expect(app.value("id:chat-composer-input")).toBe("a draft");
});

test("the panel's top pulled up follows the finger; let go early it goes back, else it goes on", async () => {
  const { app, nav, settled, pushes } = await openPhone({ location: SOLO_PAGE });
  await app.waitFor("id:mobile-nav-peek-button");
  const before = pushes();
  nav.mark();
  await app.dragAndHold("id:mobile-nav-peek-button", { y: -20 });
  const held = nav.now();
  expect(held.state).toBe("sunk");
  expect(held.progress).toBeGreaterThan(0.7);
  expect(held.progress).toBeLessThan(1);
  expect(held.reveal).toBeLessThan(1);
  await app.wait(300);
  expect(nav.now().progress).toBe(held.progress);
  await app.drop();
  await settled("sunk");
  // What had gone came back only once the panel had its shape.
  const back = nav.all().slice(nav.all().findIndex((at) => at.progress === held.progress));
  expect(back.filter((at) => at.progress < 1).every((at) => at.reveal <= held.reveal)).toBe(true);

  await app.dragAndHold("id:mobile-nav-peek-button", { y: -50 });
  expect(nav.now().reveal).toBe(0);
  await app.wait(300);
  await app.drop();
  await settled("raised");
  expectTurnsInPlace(nav.all());

  // Down again: a third of the way goes on, less goes back; a tab pulled is not pressed.
  await app.dragAndHold("id:mobile-nav-todo", { y: 20 });
  expect(nav.now().progress).toBeGreaterThan(0.1);
  await app.wait(300);
  await app.drop();
  await settled("raised");
  await app.dragAndHold("id:mobile-nav-todo", { y: 50 });
  await app.wait(300);
  await app.drop();
  await settled("sunk");
  expect(app.shows("id:chat-history")).toBe(true);
  expect(pushes()).toBe(before);
});

test("a short quick pull goes on, either way", async () => {
  const { app, nav, settled } = await openPhone({ location: SOLO_PAGE });
  await app.waitFor("id:mobile-nav-peek-button");
  await app.drag("id:mobile-nav-peek-button", { y: -20 });
  await settled("raised");
  await app.drag("id:mobile-nav-handle", { y: 20 });
  await settled("sunk");
  expectTurnsInPlace(nav.all());
});

test("sideways, and the wrong way, it is no pull", async () => {
  const { app, nav, settled } = await openPhone({ location: SOLO_PAGE });
  await app.waitFor("id:mobile-nav-peek-button");
  nav.mark();
  await app.drag("id:mobile-nav-peek-button", { x: 80, y: -20 });
  await app.drag("id:mobile-nav-peek-button", { y: 30 });
  await app.wait(300);
  expect(nav.all().every((at) => at.progress === 1 && at.state === "sunk")).toBe(true);
  await app.press("id:mobile-nav-peek-button");
  await settled("raised");
  nav.mark();
  await app.drag("id:mobile-nav-handle", { y: -40 });
  await app.drag("id:mobile-nav-todo", { x: 60, y: 20 });
  await app.wait(300);
  expect(nav.all().every((at) => at.progress === 0 && at.state === "raised")).toBe(true);
});

/* ---------- turned round ---------- */

test("turned round at any moment it goes on from there, and the last word counts", async () => {
  const { app, nav, settled } = await openPhone({ location: SOLO_PAGE });
  await app.waitFor("id:mobile-nav-peek-button");
  for (const at of [40, 120, 200]) {
    nav.mark();
    await nav.play([
      { at: 0, up: true },
      { at, up: false },
    ]);
    await settled("sunk");
    expect(nav.all().some((moment) => moment.state === "raised" && moment.progress < 1)).toBe(true);
    expectTurnsInPlace(nav.all());
    const turned = nav.all().findLastIndex((moment) => moment.state === "raised");
    const reveal = nav.all()[turned].reveal;
    expect(nav.all().slice(turned).filter((moment) => moment.progress < 1).every((moment) => moment.reveal <= reveal)).toBe(true);
  }
  nav.mark();
  await nav.play([0, 60, 130, 210, 260, 350, 420].map((at, i) => ({ at, up: i % 2 === 0 })));
  await settled("raised");
  expectTurnsInPlace(nav.all());
  // During the reveal.
  await nav.play([{ at: 0, up: false }, { at: 470, up: true }]);
  await settled("raised");
  await app.wait(700);
  expect(nav.now()).toMatchObject({ state: "raised", progress: 0, reveal: 0, hide: 1 });
  expectTurnsInPlace(nav.all());
  // The same again asks for nothing.
  nav.mark();
  await nav.play([0, 30, 60].map((at) => ({ at, up: true })));
  await app.wait(300);
  expect(nav.all()).toEqual([]);
});

test("left while it sinks or shows its handle, the next page has the navigation as always", async () => {
  for (const at of [120, 300, 480]) {
    const { app, nav } = await openPhone();
    await app.press("id:mobile-nav-chat");
    await app.waitUntil(() => nav.now().reveal === 1);
    await nav.play([{ at: 0, up: true }]);
    await app.waitUntil(() => nav.now().state === "raised" && nav.now().progress === 0);
    nav.mark();
    await nav.play([
      { at: 0, up: false },
      { at, go: CONTACTS_PAGE },
    ]);
    await app.waitUntil(() => nav.now().state === "up" && nav.now().progress === 0);
    await app.wait(700);
    expect(nav.now()).toMatchObject({ state: "up", progress: 0, reveal: 0, hide: 0, edge: 73, room: 84 });
    expectTurnsInPlace(nav.all());
    expect(app.texts().some((text) => text.includes(NOTE))).toBe(false);
    // And Solo again.
    await app.press("id:mobile-nav-chat");
    await app.waitUntil(() => nav.now().state === "sunk" && nav.now().reveal === 1);
    await app.dispose();
  }
});

test("another topic and a desktop window take it away with nothing left over", async () => {
  const { app, nav, settled } = await openPhone({ location: SOLO_PAGE, kv: { "mistermorph.chatMode": "topics" } });
  await app.waitFor("id:mobile-nav-peek-button");
  await nav.play([
    { at: 0, up: true },
    { at: 100, go: "/e/default/chat/topic-1" },
  ]);
  await app.waitFor("id:mobile-bottom-nav", { state: "gone" });
  await app.waitFor("id:chat-composer-input");
  // Back at Solo it is sunk from the start: no page came in over a navigation that was up.
  nav.mark();
  await nav.play([{ at: 0, go: SOLO_PAGE }]);
  await settled("sunk");
  expect(nav.all().every((at) => at.progress === 1)).toBe(true);
  await app.setViewport(1200, 800);
  await app.waitFor("id:mobile-bottom-nav", { state: "gone" });
  await app.setViewport(390, 844);
  await settled("sunk");
});

test("with less motion it moves nothing in between, after the page as ever", async () => {
  const { app, nav, settled } = await openPhone({ reducedMotion: true });
  nav.mark();
  await app.press("id:mobile-nav-chat");
  await settled("sunk");
  expect(nav.all().every((at) => at.progress === 0 || at.progress === 1)).toBe(true);
  expect(nav.all().filter((at) => at.progress === 1).every((at) => at.still && at.reveal === 1)).toBe(true);
  nav.mark();
  await app.press("id:mobile-nav-peek-button");
  await settled("raised");
  await app.press("id:mobile-nav-handle");
  await settled("sunk");
  expect(nav.all().every((at) => at.progress === 0 || at.progress === 1)).toBe(true);
});

test("the bottom inset is under the panel once, up and sunk", async () => {
  const { app, nav, settled } = await openPhone({ safeArea: { top: 0, right: 0, bottom: 34, left: 0 } });
  expect(nav.now()).toMatchObject({ edge: 107, room: 118 });
  await app.press("id:mobile-nav-chat");
  await settled("sunk");
  expect(nav.now()).toMatchObject({ edge: 58, room: 58 });
  await app.press("id:mobile-nav-peek-button");
  await settled("raised");
  expect(nav.now()).toMatchObject({ edge: 107, room: 140 });
});
