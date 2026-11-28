// Android's Back while a page or a pane is still sliding out (components/frame/PageStack.tsx,
// components/motion/PaneStack.tsx, lib/systemBack.ts), in the whole console with its slides
// stretched to a minute (tests/slowSlidesConsole.tsx), so each step acts mid-slide:
// - a settings section going back to the sections keeps showing that section as it slides out,
//   never the sections' own (Persona);
// - a page going out no longer takes Back: over a navigation page coming in, which takes none
//   itself, Back is the system's at once, not what the outgoing page's own back arrow did.
// A resize ends a running slide at once (both hosts), which the tests use to let one end.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { PANE_ARRIVAL_MS } from "../components/motion/PaneStack";
import { MOBILE_LOCATION_KEY, openConsole } from "./harness";

const EMPTY = { body: { items: [] } };
const QUIET = { "GET /proxy:/todo/tasks": EMPTY, "GET /proxy:/tasks": EMPTY, "GET /proxy:/topics": EMPTY };
const SKILLS = {
  "GET /settings/agent/skills/store": { status: 404, body: { error: "not found" } },
  "GET /settings/agent/skills/detail": { body: { content: "# Weather skill\n", revision: "doc-1" } },
  "GET /settings/agent/skills": {
    body: {
      enabled: true,
      load: [],
      roots: ["/home/me/.morph/skills"],
      config_revision: "rev-1",
      skills: [{ id: "weather", name: "Weather", description: "Forecasts", dir: "/home/me/.morph/skills/weather", loaded: true, files: [] }],
    },
  },
};

const location = (app: App) => String(app.storage()[MOBILE_LOCATION_KEY] || "");

/** Ends the running slides at once: a change of the window's size does (as a rotation would). */
async function endSlides(app: App, height: number) {
  await app.setViewport(390, height);
}

/** Back with nothing in the app to take it: the system's own back, which leaves the app. */
async function expectSystemBack(app: App) {
  await expect(app.back()).rejects.toMatchObject({ code: "ERR_NSH_TEST_NO_BACK" });
}

/** Back on a navigation page's own list other than the chat page's opens the chat page (FT204); there it is the system's. */
async function expectBackToChat(app: App) {
  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/chat");
  await expectSystemBack(app);
  expect(location(app)).toBe("/e/default/chat");
}

async function openSystemSection() {
  const { app } = await openConsole({ platform: "android", location: "/e/default/settings", api: QUIET, slowSlides: true });
  await app.waitFor("id:settings-section-system");
  // Past the page's arrival: opening a section now slides it in (PaneStack).
  await app.wait(PANE_ARRIVAL_MS + 100);
  await app.press("id:settings-section-system");
  await app.waitUntil(() => location(app) === "/e/default/settings/system");
  await app.waitFor("id:settings-open-logs");
  return app;
}

/** The section pane is sliding out over the sections, still showing System, never Persona. */
function expectSystemGoingOut(app: App) {
  expect(location(app)).toBe("/e/default/settings");
  expect(app.count("id:settings-index")).toBe(1);
  expect(app.count("id:settings-panel")).toBe(1);
  expect(app.count("id:settings-open-logs")).toBe(1);
  expect(app.count("id:settings-persona")).toBe(0);
}

test("Back from a settings section slides that section out, not the sections' first one", async () => {
  const app = await openSystemSection();
  await endSlides(app, 843);
  await app.waitFor("id:settings-index", { state: "gone" });

  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/settings");
  expectSystemGoingOut(app);

  await endSlides(app, 844);
  await app.waitFor("id:settings-panel", { state: "gone" });
  expect(app.count("id:settings-persona")).toBe(0);
  expect(app.count("id:settings-index")).toBe(1);
  // The section left the history with it: the next Back is the sections' own, to the chat page,
  // not the section again.
  await expectBackToChat(app);
});

test("Back while a settings section still slides in turns it round with that section on it", async () => {
  const app = await openSystemSection();
  // The section's slide in is still running.
  expect(app.count("id:settings-index")).toBe(1);

  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/settings");
  expectSystemGoingOut(app);

  await endSlides(app, 843);
  await app.waitFor("id:settings-panel", { state: "gone" });
  expect(app.count("id:settings-persona")).toBe(0);
  await expectBackToChat(app);
});

test("a page going out does not take Back: over a navigation page it is that page's, to the chat page, not the outgoing page's own back", async () => {
  // The shortcut below needs the hardware keyboard the native part tells of (lib/shortcutPolicy.ts).
  const { app } = await openConsole({ platform: "android", location: "/e/default/skills?skill=weather", api: { ...QUIET, ...SKILLS }, slowSlides: true, keyboard: "connected" });
  await app.waitFor("id:skill-detail");
  await app.waitUntil(() => location(app) === "/e/default/skills?skill=weather");

  // An open skill has no bottom navigation (lib/shell.ts markMobileDetail): leave through the
  // navigation's keyboard shortcut (a hardware keyboard), which opens TODO as its slot does.
  expect(app.count("id:mobile-bottom-nav")).toBe(0);
  await app.keyboard.press("ctrl+3");
  await app.waitUntil(() => location(app) === "/e/default/todo");
  await app.waitFor("id:todo-page");
  // Skills, with its skill and the skill's back arrow, is still sliding out.
  expect(app.count("id:page-layer-out")).toBe(1);
  expect(app.count("id:skill-detail")).toBe(1);

  // The skill going out no longer takes Back: closing it would have shown Skills' list in the
  // layer going out, and the history would have reopened Skills. Back is TODO's own, the page
  // shown, and from its list it opens the chat page (FT204).
  expect(location(app)).toBe("/e/default/todo");
  expect(app.count("id:todo-page")).toBe(1);
  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/chat");
  expect(app.count("id:skills-index")).toBe(0);

  await endSlides(app, 843);
  await app.waitFor("id:skill-detail", { state: "gone" });
  // On the chat page nothing of the app's takes Back.
  await expectSystemBack(app);
  expect(location(app)).toBe("/e/default/chat");
});
