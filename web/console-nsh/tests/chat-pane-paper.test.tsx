// The phone's conversation over the topic list (FT129): a new topic, or an open one, slides in
// over the list as a pane of the chat page (components/motion/PaneStack.tsx). The pane draws on
// the page's paper, opaque, so the list shows only where the moving pane is not; with no fill of
// its own the list's rows showed through the new topic's empty page. Headless nsh has no style
// query: the fill is checked on the class the pane stack gives (`paper`, held mid-slide on
// tests/fixtures/pane-stack-app.tsx), on the theme's colour, and on the real page through the
// pane's test id (`chat-conversation-pane.paper`, from the same value as its class). The frames
// in between were looked at in Chrome.
import { expect, test } from "nsh/test";
import theme from "../theme.json";
import { PANE_PAPER } from "../components/motion/PaneStack";
import { conversationPaneTestID } from "../pages/chat/ChatPage";
import { openConsole } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } };
const EMPTY = { body: { items: [] } };
const api = (topics = TOPICS) => ({ "GET /proxy:/topics": topics, "GET /proxy:/tasks": EMPTY, "GET /proxy:/todo/tasks": EMPTY });
const PAPER = "id:chat-conversation-pane.paper";
const LIST = "id:chat-topic-sidebar";

test("a sliding pane's paper is the frame's, opaque in every theme", () => {
  expect(PANE_PAPER).toBe("bg-paper");
  // No tint: a `/NN` fill is a glass bar's, see-through.
  expect(PANE_PAPER).not.toContain("/");
  const vars = (theme as { cssVars: Record<string, Record<string, string>> }).cssVars;
  for (const scheme of ["light", "dark"]) {
    // #rrggbb: no alpha.
    expect(vars[scheme].background).toMatch(/^#[0-9a-f]{6}$/i);
  }
  expect(conversationPaneTestID(PANE_PAPER)).toBe("chat-conversation-pane.paper");
  expect(conversationPaneTestID("")).toBe("chat-conversation-pane");
});

test("a phone with no topics yet shows the new topic as the page, usable", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", width: 390, height: 844, api: api(EMPTY) });
  await app.waitFor("id:chat-placeholder");
  await app.waitFor("id:chat-composer-input");
  expect(app.count(PAPER)).toBe(1);
  expect(app.count(LIST)).toBe(0);
  expect(app.shows("id:chat-back")).toBe(false);
  await app.waitFor("id:mobile-bottom-nav");
});
