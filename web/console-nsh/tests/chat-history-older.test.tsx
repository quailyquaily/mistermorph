// The row above the oldest loaded message (FT145), through the real chat page and controller: a topic
// opens with its last 50 tasks (FT293), and the row is there only while the runtime has an older page
// (`next_cursor`), asks for that page with the cursor, puts it before the messages already loaded,
// goes with the last page, and stays for a retry when the page fails to load. Its own layout and
// states: fixtures/chat-history-older-app.tsx.
// Where pages land on screen: tests/chat-scroll-anchor.test.tsx.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: "2025-01-01T00:00:00Z", updated_at: "2025-01-03T00:00:00Z" }] } };
const CHAT = "/e/default/chat/topic-1";

function task(n: number) {
  const at = `2025-01-0${n}T10:00:00Z`;
  return {
    id: `t${n}`,
    task: `Question ${n}`,
    topic_id: "topic-1",
    status: "done",
    created_at: at,
    started_at: at,
    finished_at: at,
    result: { final: { output: `Answer ${n}` } },
  };
}

/** A query parameter of the agent request a console proxy call carries. */
const param = (request: ApiRequest, name: string) => new URLSearchParams((request.uri ?? "").split("?")[1] ?? "").get(name);

/** The topic's tasks in pages, newest first: `pages[cursor]` (the first page under ""). */
function paged(pages: Record<string, { items: unknown[]; next?: string } | { status: number }>) {
  return (request: ApiRequest) => {
    if (!request.uri?.includes("topic_id=topic-1")) return { body: { items: [] } };
    const page = pages[param(request, "cursor") ?? ""];
    if (!page) return { status: 404, body: { error: "no such page" } };
    if ("status" in page) return { status: page.status, body: { error: "history store down" } };
    return { body: { items: page.items, next_cursor: page.next ?? "" } };
  };
}

const olderRequests = (calls: ApiRequest[]) => calls.filter((call) => call.uri?.startsWith("/tasks?") && param(call, "cursor"));

test("with no older page there is no row above the conversation", async () => {
  const { app } = await openConsole({
    location: CHAT,
    api: { "GET /proxy:/topics": TOPICS, "GET /proxy:/tasks": paged({ "": { items: [task(3)] } }) },
  });
  await app.waitFor("text:Answer 3");
  expect(app.shows("id:chat-history-older")).toBe(false);
  expect(app.shows("id:chat-history-load-older")).toBe(false);
});

test("a topic opens with its last 50 tasks, and older pages are as long", async () => {
  // 60 tasks, newest first, as many to a page as are asked for (as the runtime pages them).
  const all = Array.from({ length: 60 }, (_, at) => {
    const when = new Date(Date.parse("2025-01-03T00:00:00Z") - at * 60_000).toISOString();
    return { ...task(1), id: `t${60 - at}`, task: `Ask ${60 - at}.`, created_at: when, started_at: when, finished_at: when, result: { final: { output: `Reply ${60 - at}.` } } };
  });
  const { app, calls } = await openConsole({
    location: CHAT,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": (request: ApiRequest) => {
        if (!request.uri?.includes("topic_id=topic-1")) return { body: { items: [] } };
        const from = Number(param(request, "cursor") || 0);
        const end = from + Number(param(request, "limit"));
        return { body: { items: all.slice(from, end), next_cursor: end < all.length ? String(end) : "" } };
      },
    },
  });
  await app.waitFor("text:Reply 60.");
  const asked = () => calls.filter((call) => call.uri?.startsWith("/tasks?") && param(call, "topic_id") === "topic-1").map((call) => [param(call, "limit"), param(call, "cursor")]);
  expect(asked().length).toBeGreaterThan(0);
  expect(asked().every(([limit, cursor]) => limit === "50" && cursor === null)).toBe(true);
  await app.scroll("id:chat-history", -100_000);
  await app.waitFor("text:Ask 11.");
  expect(app.shows("text:Ask 10.")).toBe(false);
  await app.press("role:button[Load older messages]");
  await app.waitFor("text:Ask 10.");
  await app.waitFor("id:chat-history-older", { state: "gone" });
  expect(olderRequests(calls).map((call) => [param(call, "limit"), param(call, "cursor")])).toEqual([["50", "50"]]);
});

test("older pages load by cursor, oldest first, and the row goes with the last one", async () => {
  const { app, calls } = await openConsole({
    location: CHAT,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": paged({
        "": { items: [task(5), task(4)], next: "c2" },
        c2: { items: [task(3), task(2)], next: "c3" },
        c3: { items: [task(1)] },
      }),
    },
  });
  await app.waitFor("text:Answer 5");
  await app.waitFor("role:button[Load older messages]");
  await app.press("role:button[Load older messages]");
  await app.waitFor("text:Answer 2");
  // The page the cursor named, for this topic, asked for once; the row stays for the next.
  expect(olderRequests(calls).map((call) => [param(call, "cursor"), param(call, "topic_id")])).toEqual([["c2", "topic-1"]]);
  await app.waitFor("role:button[Load older messages]");
  await app.press("role:button[Load older messages]");
  await app.waitFor("text:Answer 1");
  await app.waitFor("id:chat-history-older", { state: "gone" });
  expect(olderRequests(calls).map((call) => param(call, "cursor"))).toEqual(["c2", "c3"]);
  // Oldest first, the pages before the messages that were loaded.
  const texts = app.texts();
  const order = [1, 2, 3, 4, 5].map((n) => texts.indexOf(`Question ${n}`));
  expect(order.every((at) => at >= 0)).toBe(true);
  expect([...order].sort((a, b) => a - b)).toEqual(order);
});

test("an older page that fails to load leaves the row for a retry", async () => {
  let fail = true;
  const pages = paged({ "": { items: [task(5)], next: "c2" }, c2: { items: [task(4)] } });
  const { app, calls } = await openConsole({
    location: CHAT,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": (request: ApiRequest) => {
        if (param(request, "cursor") && fail) return { status: 500, body: { error: "history store down" } };
        return pages(request);
      },
    },
  });
  await app.waitFor("text:Answer 5");
  await app.press("role:button[Load older messages]");
  await app.waitFor("text:history store down");
  // Idle again, the messages on screen kept.
  await app.waitFor("role:button[Load older messages]");
  expect(app.shows("text:Answer 5")).toBe(true);
  expect(olderRequests(calls).length).toBe(1);
  fail = false;
  await app.press("role:button[Load older messages]");
  await app.waitFor("text:Answer 4");
  await app.waitFor("id:chat-history-older", { state: "gone" });
  expect(olderRequests(calls).length).toBe(2);
});

type Frame = { x: number; y: number; w: number; h: number };
type RowReport = { frames: Record<"row" | "rule-start" | "button" | "rule-end", Frame>; loading: boolean; presses: number };

function rowReport(app: App): RowReport {
  return JSON.parse(app.texts().find((text) => text.startsWith('{"frames"')) ?? "{}") as RowReport;
}

test("the keyboard reaches the button and presses it; loading, it takes no key", async () => {
  const app = await open("./fixtures/chat-history-older-app.tsx", { width: 1000, height: 600, platform: "linux", locale: "en-US" });
  await app.waitUntil(() => Boolean(rowReport(app).frames?.["rule-end"]));
  // Third in the Tab order, after the fixture's two switches.
  for (let i = 0; i < 3; i++) await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  await app.waitUntil(() => rowReport(app).presses === 1);
  expect(rowReport(app).loading).toBe(false);
  await app.keyboard.press("space");
  await app.waitUntil(() => rowReport(app).presses === 2);
  await app.press("id:do-loading");
  await app.waitFor("role:button[Loading older messages...]");
  await app.keyboard.press("enter");
  await app.keyboard.press("space");
  await app.wait(100);
  expect(rowReport(app).presses).toBe(2);
  expect(rowReport(app).loading).toBe(true);
});
