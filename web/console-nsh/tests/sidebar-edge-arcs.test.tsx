// The sidebar's edge (components/frame/Sidebar.tsx, drawn by BandEdge in components/motion/Sag.tsx):
// it bends into the window's top and bottom around the page's outermost corners (the card radius),
// and the line above Usage is a straight line that stops at the edge's own line. What is drawn is
// looked at in screenshots, and while the sidebar folds in tests/web/sidebar-edge-arcs.test.tsx;
// here is what can be measured without looking: the edge's path, that its drawing keeps its size
// whatever the sidebar's width (a drawing resized by a fold is stretched while the fold eases),
// that the line above Usage meets the edge and scrolls with the list, that
// the drawing takes no room and no presses (the sidebar, its switcher, its rows and the page are
// where they were, a press in the page's corners reaches the page, the edge still folds the
// sidebar), and that the phone's list keeps its own straight line. In a browser, where a press
// lands on what is drawn there: tests/web/sidebar-edge-arcs.test.tsx.
// Fixture: tests/fixtures/sidebar-edge-app.tsx (the real frame around a page that counts presses).
import { token } from "nsh";
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { RADIUS } from "../components/corners";
import { edgeGeometry, edgePath, type PathStep } from "../components/motion/Sag";
import { openConsole } from "./harness";

const WIDE = { width: 1000, height: 600, locale: "en-US" };
const readout = (app: App) => app.texts().find((text) => text.startsWith("presses=")) ?? "";
const frame = (app: App, id: string) => {
  const at = app.layout(`id:${id}`);
  return at ? [at.x, at.y, at.width, at.height] : null;
};
const near = (a: number, b: number) => Math.abs(a - b) < 1e-6;
/** Where an arc starts and where it ends. */
const arcEnds = (step: PathStep) =>
  step[0] === "A"
    ? [
        [step[1] + step[3] * Math.cos(step[4]), step[2] + step[3] * Math.sin(step[4])],
        [step[1] + step[3] * Math.cos(step[5]), step[2] + step[3] * Math.sin(step[5])],
      ]
    : [];

async function openFixture(params: Record<string, unknown> = {}, size: { width?: number; height?: number } = {}) {
  const app = await open("./fixtures/sidebar-edge-app.tsx", { ...WIDE, ...size, host: { params } });
  await app.waitFor("id:page");
  return app;
}

test("the edge's line is one path: straight down the column's last point, bent around a 12pt corner at the top and at the bottom", () => {
  const size = { width: 200 + RADIUS.card, height: 600 };
  const { x, radius } = edgeGeometry(size, RADIUS.card, RADIUS.card);
  // The line fills the sidebar's last point, as it did: its middle half a point in from 200.
  expect(x).toBe(199.5);
  expect(radius).toBe(12);
  const steps = edgePath(size.height, x, radius);
  expect(steps.map((step) => step[0])).toEqual(["M", "A", "L", "A"]);
  // One path from the top to the bottom: each step starts where the one before it ended.
  const [start, top, down, bottom] = steps;
  const [topFrom, topTo] = arcEnds(top);
  const [bottomFrom, bottomTo] = arcEnds(bottom);
  expect(near(topFrom[0], start[1])).toBe(true);
  expect(near(topFrom[1], start[2])).toBe(true);
  // The top bend meets the straight part 12pt down, upright; the bottom one leaves it 12pt up.
  expect(near(topTo[0], x)).toBe(true);
  expect(near(topTo[1], 12)).toBe(true);
  expect(down).toEqual(["L", x, 588]);
  expect(near(bottomFrom[0], x)).toBe(true);
  expect(near(bottomFrom[1], 588)).toBe(true);
  // Both bends run around the page's corner (centre 12pt into the page and 12pt from the frame's
  // edge), the line's inner side on it, and leave the canvas where the page's corner ends: half a
  // point outside the frame, so the line thins to nothing there and has no blunt end.
  expect([top[1], top[2], top[3]]).toEqual([212, 12, 12.5]);
  expect([bottom[1], bottom[2], bottom[3]]).toEqual([212, 588, 12.5]);
  expect(near(topFrom[0], size.width)).toBe(true);
  expect(near(topFrom[1], -0.5)).toBe(true);
  expect(near(bottomTo[0], size.width)).toBe(true);
  expect(near(bottomTo[1], size.height + 0.5)).toBe(true);
});

test("without a corner the edge is the straight line it was, and a window too low for two corners gets smaller ones", () => {
  expect(edgeGeometry({ width: 200, height: 600 })).toEqual({ x: 199.5, radius: 0 });
  expect(edgePath(600, 199.5, 0)).toEqual([
    ["M", 199.5, 0],
    ["L", 199.5, 600],
  ]);
  // A corner needs the canvas to reach as far over the page as it is wide.
  expect(edgeGeometry({ width: 206, height: 600 }, 6, 12).radius).toBe(6);
  expect(edgeGeometry({ width: 212, height: 15 }, 12, 12).radius).toBe(7);
  expect(edgeGeometry({ width: 212, height: 0 }, 12, 12).radius).toBe(0);
});

for (const folded of [false, true]) {
  test(`${folded ? "folded" : "unfolded"}, the edge's drawing hangs on the sidebar's right side at its own size, and the line above Usage meets the edge`, async () => {
    const app = await openFixture({ folded });
    const w = folded ? 52 : 200;
    await app.waitUntil(() => app.layout("id:sidebar")?.width === w);
    // The edge's drawing is as wide as the sidebar gets and the 12pt it reaches over the page,
    // whatever the sidebar's width: a fold moves it and never resizes it.
    expect(frame(app, "sidebar-edge-drawing")).toEqual([w - 200, 0, 212, 600]);
    // The line above Usage: straight from its inset up to the edge's own line, the sidebar's last
    // point (a translucent line painted twice there would show a darker dot).
    const inset = folded ? 10 : 14;
    expect(frame(app, "nav-separator")).toEqual([inset, 245, w - inset - 1, 1]);
    const line = String(token("mainnav-line")).toLowerCase();
    expect(app.viewStyle("id:nav-separator")?.backgroundColor?.slice(0, line.length)).toBe(line);
  });
}

test("folding moves the edge's drawing and the line's end with the sidebar's side, and unfolding moves them back", async () => {
  const app = await openFixture();
  for (const w of [52, 200, 52]) {
    await app.press("id:fold");
    await app.waitUntil(() => app.layout("id:sidebar")?.width === w);
    await app.waitUntil(() => app.layout("id:sidebar-edge-drawing")?.x === w - 200);
    expect(frame(app, "sidebar-edge-drawing")).toEqual([w - 200, 0, 212, 600]);
    const at = frame(app, "nav-separator")!;
    expect(at[0] + at[2]).toBe(w - 1);
  }
  // Held in a drag of the edge, between the two widths, the same.
  const held = await openFixture({ drag: -60 });
  await held.waitUntil(() => held.layout("id:sidebar")?.width === 140);
  expect(frame(held, "sidebar-edge-drawing")).toEqual([-60, 0, 212, 600]);
  const at = frame(held, "nav-separator")!;
  expect(at[0] + at[2]).toBe(139);
});

for (const folded of [false, true]) {
  test(`the ${folded ? "folded" : "unfolded"} sidebar, its switcher, its rows and its edge are where they were, from the banner's lower edge to the window's bottom`, async () => {
    const { app } = await openConsole({
      location: "/e/default/todo",
      width: 1200,
      height: 700,
      kv: folded ? { "mistermorph.sidebarCollapsed": "1" } : {},
      api: { "GET /proxy:/tasks": { body: { items: [] } } },
    });
    await app.waitFor("id:nav-todo");
    await app.wait(300);
    const w = folded ? 52 : 200;
    // The insecure-connection banner is 33pt tall here: the sidebar, and so its edge's top bend,
    // starts at the banner's lower edge and ends at the window's bottom.
    expect(frame(app, "insecure-banner")).toEqual([0, 0, 1200, 33]);
    expect(frame(app, "sidebar")).toEqual([0, 33, w, 667]);
    expect(frame(app, "agent-switcher")).toEqual([0, 33, w, 57]);
    expect(frame(app, "agent-switcher-trigger")).toEqual([0, 33, w, 56]);
    expect(["chat", "todo", "contacts", "memories", "stats", "settings"].map((page) => frame(app, `nav-${page}`))).toEqual(
      [98, 140, 182, 224, 291, 333].map((y) => [0, y, w, 42]),
    );
    // The line above Usage keeps its place, its inset and the room around it, and runs up to the edge's line.
    expect(frame(app, "nav-separator")).toEqual([folded ? 10 : 14, 278, w - (folded ? 10 : 14) - 1, 1]);
    expect(frame(app, "sidebar-edge")).toEqual([w - 6, 33, 6, 667]);
    expect(frame(app, "sidebar-handle")).toEqual([w - 5, 349, 4, 36]);
  });
}

test("the page starts at the sidebar's edge, and a press in its top-left and bottom-left corners reaches it", async () => {
  const app = await openFixture();
  expect(frame(app, "sidebar")).toEqual([0, 0, 200, 600]);
  expect(frame(app, "page")).toEqual([200, 0, 800, 600]);
  let presses = 0;
  // Inside the 12pt corners the edge's drawing reaches over, at the top and at the bottom.
  for (const position of [{ x: 1, y: 1 }, { x: 6, y: 3 }, { x: 11, y: 11 }, { x: 1, y: 599 }, { x: 6, y: 597 }, { x: 11, y: 589 }]) {
    await app.press("id:page", { position });
    await app.waitUntil(() => readout(app).startsWith(`presses=${presses + 1} `));
    presses += 1;
  }
  // Folded, the same.
  await app.press("id:fold");
  await app.waitUntil(() => readout(app).includes("folded=true"));
  await app.waitUntil(() => app.layout("id:page")?.x === 52);
  expect(frame(app, "sidebar")).toEqual([0, 0, 52, 600]);
  for (const position of [{ x: 1, y: 1 }, { x: 1, y: 599 }]) {
    await app.press("id:page", { position });
    await app.waitUntil(() => readout(app).startsWith(`presses=${presses + 1} `));
    presses += 1;
  }
});

test("the edge still folds the sidebar: by a press, by a drag and by the keyboard", async () => {
  const app = await openFixture();
  await app.press("id:sidebar-edge");
  await app.waitUntil(() => readout(app).includes("width=52 folded=true"));
  await app.press("id:sidebar-edge");
  await app.waitUntil(() => readout(app).includes("width=200 folded=false"));
  await app.drag("id:sidebar-edge", { x: -120, y: 0 });
  await app.waitUntil(() => readout(app).includes("width=52 folded=true"));
  await app.drag("id:sidebar-edge", { x: 140, y: 0 });
  await app.waitUntil(() => readout(app).includes("width=200 folded=false"));
  await app.waitUntil(() => app.layout("id:page")?.x === 200);
  expect(frame(app, "sidebar")).toEqual([0, 0, 200, 600]);
  // The keyboard's shortcut is the whole console's (components/frame/shortcutDispatch.ts).
  const { app: whole } = await openConsole({ location: "/e/default/todo", width: 1200, height: 700, api: { "GET /proxy:/tasks": { body: { items: [] } } } });
  await whole.waitFor("id:nav-todo >> text:Jobs");
  await whole.keyboard.press("ctrl+\\");
  await whole.waitUntil(() => whole.layout("id:sidebar")?.width === 52);
  await whole.keyboard.press("ctrl+\\");
  await whole.waitUntil(() => whole.layout("id:sidebar")?.width === 200);
});

test("under the incognito bar the sidebar starts at the bar's lower edge; with the workbench open it still ends at the window's bottom", async () => {
  const app = await openFixture({ incognito: true });
  await app.waitFor("id:chat-incognito-bar");
  await app.waitUntil(() => app.layout("id:sidebar")?.y === 36);
  expect(frame(app, "sidebar")).toEqual([0, 36, 200, 564]);
  expect(frame(app, "page")).toEqual([200, 36, 800, 564]);
  await app.press("id:workbench");
  await app.waitFor("id:bench-body");
  await app.waitUntil(() => (app.layout("id:page")?.height ?? 564) < 564);
  // The workbench is docked under the page only: the sidebar keeps the frame's whole height.
  expect(frame(app, "sidebar")).toEqual([0, 36, 200, 564]);
  expect(app.layout("id:page")!.x).toBe(200);
});

test("in a short window the line above Usage scrolls with the list", async () => {
  const app = await openFixture({}, { height: 260 });
  for (const by of [60, 25]) {
    const before = [frame(app, "nav-separator")!, frame(app, "nav-stats")!];
    await app.scroll("id:sidebar-list", by);
    await app.waitUntil(() => app.layout("id:nav-stats")!.y === before[1][1] - by);
    // The line is in the list: it moved as far as the row under it, and nowhere else.
    expect(frame(app, "nav-separator")).toEqual([before[0][0], before[0][1] - by, before[0][2], before[0][3]]);
  }
  // The edge's own drawing and the switcher are the sidebar's: they stay.
  expect(frame(app, "sidebar-edge-drawing")).toEqual([0, 0, 212, 260]);
  expect(frame(app, "agent-switcher")).toEqual([0, 0, 200, 57]);
});

test("the sidebar's separator is straight from its inset to the edge; the phone's list draws its line straight across", async () => {
  const wide = await openFixture();
  expect(frame(wide, "nav-separator")).toEqual([14, 245, 185, 1]);
  // A phone has no sidebar, and its list (the More menu's NavList) has a plain line of its own:
  // a 1pt view in the soft line colour from the list's left side to its right, with no inset.
  const phone = await openFixture({ phoneList: true }, { width: 390, height: 844 });
  await phone.waitFor("id:phone-list");
  expect(phone.shows("id:sidebar")).toBe(false);
  const list = phone.layout("id:phone-list")!;
  const line = phone.layout("id:mobile-more-separator")!;
  expect([line.x, line.width, line.height]).toEqual([list.x, list.width, 1]);
  const soft = String(token("line-soft")).toLowerCase();
  expect(phone.viewStyle("id:mobile-more-separator")?.backgroundColor?.slice(0, soft.length)).toBe(soft);
});

test("on a phone the console has no sidebar, and More lists its pages without one", async () => {
  const { app } = await openConsole({ location: "/e/default/todo", width: 420, height: 860, api: { "GET /proxy:/tasks": { body: { items: [] } } } });
  await app.waitFor("id:mobile-bottom-nav");
  expect(app.shows("id:sidebar")).toBe(false);
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more-settings");
  expect(app.count("id:nav-separator")).toBe(0);
});
