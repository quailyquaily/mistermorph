// Page transitions in the console on phones (components/frame/PageStack.tsx, lib/navMotion.ts):
// which way each committed navigation moves, through page controls, the bottom navigation, the
// browser's history and Android's Back (a page's own back: the navigation's pages take none,
// lib/systemBack.ts). The page host names its layers by how they came in
// (`page-layer.in.<presentation>`, the page going out `page-layer-out`); the layer that stays after
// a slide tells which slide it was. Mid-slide lifecycles are in tests/page-stack.test.tsx and
// tests/pane-stack.test.tsx.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { MOBILE_LOCATION_KEY, openConsole } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } };
const EMPTY = { body: { items: [] } };
const QUIET = { "GET /proxy:/todo/tasks": EMPTY, "GET /proxy:/tasks": EMPTY, "GET /proxy:/topics": TOPICS };

const location = (app: App) => String(app.storage()[MOBILE_LOCATION_KEY] || "");
const layer = (app: App, presentation: string) => app.count(`id:page-layer.in.${presentation}`);
/** The slide has ended: one page, none going out. */
const settled = (app: App) => app.waitUntil(() => app.count("id:page-layer-out") === 0);

test("rapid switches end on the last page, with nothing left behind", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/todo", api: QUIET });
  await app.waitFor("id:mobile-bottom-nav");
  await app.press("id:mobile-nav-more");
  await app.press("id:mobile-more-contacts");
  await app.press("id:mobile-nav-chat");
  await app.press("id:mobile-nav-todo");
  await app.waitUntil(() => location(app) === "/e/default/todo");
  await settled(app);
  expect(app.count("id:todo-page")).toBe(1);
  expect(app.count("id:contacts-page")).toBe(0);
  expect(app.count("id:chat-page")).toBe(0);
  expect(app.count("id:page-stack")).toBe(1);
});

test("a topic opens and closes within the chat page: its own slide, the same page", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/chat", api: QUIET });
  await app.waitFor("id:chat-topic-topic-1");
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("id:chat-back");
  await app.waitUntil(() => location(app) === "/e/default/chat/topic-1");
  // No new page: the chat page moved its own panes.
  expect(layer(app, "none")).toBe(1);
  await app.waitFor("id:chat-topic-sidebar", { state: "gone" });

  await app.back();
  await app.waitFor("id:chat-topic-sidebar");
  await app.waitUntil(() => location(app) === "/e/default/chat");
  await app.waitFor("id:chat-conversation-pane.paper", { state: "gone" });
  expect(layer(app, "none")).toBe(1);
  expect(app.count("id:page-layer-out")).toBe(0);
  // The topic is let go once the conversation has gone.
  await app.waitFor("id:chat-back", { state: "gone" });
});

test("a cancelled leave moves nothing", async () => {
  const { app } = await openConsole({
    platform: "android",
    // The shortcut below needs the hardware keyboard the native part tells of (lib/shortcutPolicy.ts).
    keyboard: "connected",
    location: "/e/default/settings",
    api: {
      ...QUIET,
      "GET /settings/agent": {
        body: {
          config_revision: "rev-1",
          llm: { inference_provider: "openai", model: "gpt-5.2", profiles: [], fallback_profiles: [] },
          tools: { web_search: { enabled: false } },
          mcp: { servers: [] },
          config_values: {},
          field_states: {},
        },
      },
    },
  });
  await app.waitFor("id:settings-section-tools");
  await app.press("id:settings-section-tools");
  await app.waitFor("id:settings-tool-web_search-switch");
  await app.press("id:settings-tool-web_search-switch");
  await app.waitFor("id:settings-save-bar");

  // An open section has no bottom navigation (lib/shell.ts markMobileDetail): leave through the
  // navigation's keyboard shortcut (a hardware keyboard), which opens Contacts as its row in More does.
  expect(app.count("id:mobile-bottom-nav")).toBe(0);
  await app.keyboard.press("ctrl+2");
  await app.waitFor("id:dialog-action-cancel");
  await app.press("id:dialog-action-cancel");
  await app.waitFor("id:dialog-action-cancel", { state: "gone" });
  expect(location(app)).toBe("/e/default/settings/tools");
  expect(app.count("id:page-layer-out")).toBe(0);
  expect(app.count("id:contacts-page")).toBe(0);
  expect(layer(app, "none")).toBe(1);
});
