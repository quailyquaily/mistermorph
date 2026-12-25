// Artifact previews (components/chat/ArtifactPreviewCard.tsx). The console server answers a preview
// ticket with the page's path on the console (`/api/artifacts/preview/<ticket>/<file>`); nsh refuses
// a web view's URL without a host (ERR_ACCESS_DENIED), and the card ignored the refusal, so the
// preview was an empty box (in the phone app, and on every other platform). Now the path is made
// absolute on the console's origin, the card says it loads until the page has loaded, and a page
// that fails (or that the app refuses) says why, with a retry.
//
// The fixture runs the real card on stand-in tickets; headless runs load no pages, so the web
// view's load reports are played by buttons there. The console tests below go through the whole
// chat, where a refusal is nsh's own.
import { expect, open, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";
import { resolveConsoleURL } from "../lib/core/context.js";

const PHONE = { width: 390, height: 844, platform: "android" as const, locale: "en-US" };
// Full screen is a dialog everywhere but on Android (below): the iPhone is the phone that has one.
const IPHONE = { ...PHONE, platform: "ios" as const };
const DESKTOP = { width: 1280, height: 800, locale: "en-US" };
const PAGE_URL = "http://console.test/api/artifacts/preview/tk-1/hello-world-20261117-185430.html";

const frames = (app: { texts(): string[] }) =>
  JSON.parse(app.texts().find((text) => text.startsWith("frames="))!.slice("frames=".length)) as Record<string, { x: number; y: number; w: number; h: number }>;

async function openCard(options: Parameters<typeof open>[1] = PHONE) {
  const app = await open("./fixtures/artifact-preview-app.tsx", options);
  // The latest reply's artifact asks for its ticket by itself.
  await app.waitUntil(() => app.texts().includes("tickets=1"));
  return app;
}

test("the server's preview path becomes a URL on the console", () => {
  expect(resolveConsoleURL("http://192.168.1.20:9080", "/api/artifacts/preview/tk/hello.html")).toBe("http://192.168.1.20:9080/api/artifacts/preview/tk/hello.html");
  // A console under a base path: the server's path already has it.
  expect(resolveConsoleURL("https://box.example/", "/console/api/artifacts/preview/tk/site/index.html")).toBe("https://box.example/console/api/artifacts/preview/tk/site/index.html");
  // Escaped names stay escaped once.
  expect(resolveConsoleURL("http://h:1", "/api/artifacts/preview/tk/my%20page.html")).toBe("http://h:1/api/artifacts/preview/tk/my%20page.html");
  // A URL with a scheme stays as it is; without an origin there is nothing to resolve against.
  expect(resolveConsoleURL("http://h:1", "https://cdn.example/x.html")).toBe("https://cdn.example/x.html");
  expect(resolveConsoleURL("", "/api/artifacts/preview/tk/a.html")).toBe("/api/artifacts/preview/tk/a.html");
  expect(resolveConsoleURL("http://h:1", "")).toBe("");
});

test("the first opening says it loads, then shows the page in a sized frame", async () => {
  const app = await openCard();
  // The ticket is on its way: the frame is there, saying so.
  await app.waitFor("id:chat-artifact-loading");
  expect(app.count("id:chat-artifact-web")).toBe(0);
  expect(app.shows("Loading preview…")).toBe(true);

  await app.press("id:ticket-ok");
  // The web view gets the page's URL on the console, not the bare path.
  await app.waitFor("id:chat-artifact-web");
  expect(app.texts()).toContain(`entry=${PAGE_URL}`);
  expect(app.texts()).toContain("page=loading");
  expect(app.shows("id:chat-artifact-loading")).toBe(true);
  await app.waitUntil(() => !!frames(app)["chat-artifact-frame"]);
  const frame = frames(app)["chat-artifact-frame"];
  expect(frame.h).toBe(384);
  expect(frame.w).toBeGreaterThan(300);

  await app.press("id:page-load");
  expect(app.texts()).toContain("page=loaded");
  expect(app.count("id:chat-artifact-loading")).toBe(0);
  expect(app.count("id:chat-artifact-failed")).toBe(0);
  expect(app.count("id:chat-artifact-web")).toBe(1);
});

test("full screen shows the page in a frame of the window's size, loading again there", async () => {
  const app = await openCard(IPHONE);
  await app.press("id:ticket-ok");
  await app.press("id:page-load");
  await app.press("label:Fullscreen preview");
  await app.waitFor("id:chat-artifact-fullscreen-web");
  expect(app.count("id:chat-artifact-web")).toBe(0);
  expect(app.texts()).toContain("page=loading");
  expect(app.shows("id:chat-artifact-fullscreen-loading")).toBe(true);
  await app.waitUntil(() => !!frames(app)["chat-artifact-fullscreen-frame"]);
  const full = frames(app)["chat-artifact-fullscreen-frame"];
  expect(full.h).toBeGreaterThan(600);
  expect(full.w).toBeGreaterThan(300);

  // Phone dialog title bar aligns with maximized Canvas: 57pt tall, 38pt plain PhX in a 44pt pill, 16pt from right edge (button 19pt in).
  const bar = app.layout("id:chat-artifact-fullscreen-bar")!;
  const pill = app.layout("id:chat-artifact-fullscreen-close-pill")!;
  const close = app.layout("id:chat-artifact-fullscreen-dialog-close")!;
  const glyph = app.layout("id:chat-artifact-fullscreen-dialog-close-glyph.subtle")!;
  expect(bar.height).toBe(57);
  expect(Math.abs(pill.width - 44)).toBeLessThan(0.5);
  expect(Math.abs(pill.height - 44)).toBeLessThan(0.5);
  expect(Math.abs(close.width - 38)).toBeLessThan(0.5);
  expect(Math.abs(close.height - 38)).toBeLessThan(0.5);
  expect(Math.abs(glyph.width - 16)).toBeLessThan(0.5);
  expect(Math.abs(glyph.height - 16)).toBeLessThan(0.5);
  expect(Math.abs(bar.x + bar.width - (pill.x + pill.width) - 16)).toBeLessThan(0.5);
  expect(Math.abs(bar.x + bar.width - (close.x + close.width) - 19)).toBeLessThan(0.5);
  expect(Math.abs(close.y + close.height / 2 - (bar.y + 28))).toBeLessThanOrEqual(0.5);

  await app.press("id:chat-artifact-fullscreen-dialog-close");
  await app.waitFor("id:chat-artifact-web");
  // The dialog's web view goes with the dialog, once it has gone out.
  await app.waitUntil(() => app.count("id:chat-artifact-fullscreen-web") === 0);
  expect(app.texts()).toContain("page=loading");
  // The same ticket: nothing asked again.
  expect(app.texts()).toContain("tickets=1");
});

test("on desktop full screen aligns title bar height (57pt) and close button geometry with maximized Canvas", async () => {
  const app = await openCard(DESKTOP);
  await app.press("id:ticket-ok");
  await app.press("id:page-load");
  await app.press("label:Fullscreen preview");
  await app.waitFor("id:chat-artifact-fullscreen-web");

  const bar = app.layout("id:chat-artifact-fullscreen-bar")!;
  const pill = app.layout("id:chat-artifact-fullscreen-close-pill")!;
  const close = app.layout("id:chat-artifact-fullscreen-dialog-close")!;
  const glyph = app.layout("id:chat-artifact-fullscreen-dialog-close-glyph.subtle")!;
  expect(bar.height).toBe(57);
  expect(Math.abs(pill.width - 44)).toBeLessThan(0.5);
  expect(Math.abs(pill.height - 44)).toBeLessThan(0.5);
  expect(Math.abs(pill.y - bar.y - 6)).toBeLessThan(0.5);
  expect(Math.abs(close.width - 38)).toBeLessThan(0.5);
  expect(Math.abs(close.height - 38)).toBeLessThan(0.5);
  expect(Math.abs(glyph.width - 16)).toBeLessThan(0.5);
  expect(Math.abs(glyph.height - 16)).toBeLessThan(0.5);
  // Desktop Canvas right pill sits 12pt from the right edge (button 15pt in) on the 28pt centre line.
  expect(Math.abs(bar.x + bar.width - (pill.x + pill.width) - 12)).toBeLessThan(0.5);
  expect(Math.abs(bar.x + bar.width - (close.x + close.width) - 15)).toBeLessThan(0.5);
  expect(Math.abs(close.y + close.height / 2 - (bar.y + 28))).toBeLessThan(0.5);

  await app.press("id:chat-artifact-fullscreen-dialog-close");
  await app.waitFor("id:chat-artifact-web");
  await app.waitUntil(() => app.count("id:chat-artifact-fullscreen-web") === 0);
});

type Box = { x: number; y: number; w: number; h: number };

/* ---------- Android: full screen in the window (FT261) ---------- */

// On Android the app died each time a web artifact went full screen: a second web view, in the
// dialog's own window, while the card's was destroyed. There full screen is now the card's own
// preview laid over the window (`position: fixed`, which nsh mounts in the window's root view):
// the one web view stays, with its page as loaded as it was, and no dialog opens. The crash itself
// needs a phone; what is checked here is that nothing the dialog did is left.
const text = (app: { texts(): string[] }, name: string) => app.texts().find((line) => line.startsWith(`${name}=`));
const box = (app: { layout(selector: string): { x: number; y: number; width: number; height: number } | null }, selector: string): Box => {
  const at = app.layout(selector)!;
  return { x: at.x, y: at.y, w: at.width, h: at.height };
};

async function openLoaded(options: Parameters<typeof open>[1] = PHONE) {
  const app = await openCard(options);
  await app.press("id:ticket-ok");
  await app.waitFor("id:chat-artifact-web");
  await app.press("id:page-load");
  return app;
}

test("on Android full screen keeps the one web view and its loaded page, in no dialog", async () => {
  const app = await openLoaded();
  expect(text(app, "webs")).toBe("webs=1");
  expect(text(app, "page")).toBe("page=loaded");
  const inline = box(app, "id:chat-artifact-frame");
  const card = box(app, "id:chat-artifact");

  await app.press("label:Fullscreen preview");
  await app.waitFor("id:chat-artifact-fullscreen-web");
  // The same web view, under its full-screen name: none made, none left behind in the card.
  expect(app.count("id:chat-artifact-fullscreen-web")).toBe(1);
  expect(app.count("id:chat-artifact-web")).toBe(0);
  expect(text(app, "webs")).toBe("webs=1");
  // The page did not load again, and no ticket was asked.
  expect(text(app, "page")).toBe("page=loaded");
  expect(app.count("id:chat-artifact-fullscreen-loading")).toBe(0);
  expect(text(app, "tickets")).toBe("tickets=1");
  // No dialog: the preview covers the window, and the frame fills it below the bar.
  expect(app.count("id:chat-artifact-fullscreen-dialog")).toBe(0);
  expect(app.count("id:chat-artifact-fullscreen-dialog-close")).toBe(0);
  expect(box(app, "id:chat-artifact-fullscreen-cover")).toEqual({ x: 0, y: 0, w: 390, h: 844 });
  expect(app.layout("id:chat-artifact-fullscreen-web")).toMatchObject({ hidden: false, clipped: false });
  expect(app.shows("id:chat-artifact-fullscreen-bar >> text:hello-world-20261117-185430.html")).toBe(true);
  // Android in-window cover title bar matches phone Canvas maximized: 57pt tall, 38pt plain PhX in 44pt pill, 16pt from right edge (button 19pt in).
  const bar = app.layout("id:chat-artifact-fullscreen-bar")!;
  const pill = app.layout("id:chat-artifact-fullscreen-close-pill")!;
  const close = app.layout("id:chat-artifact-fullscreen-close")!;
  const glyph = app.layout("id:chat-artifact-fullscreen-close-glyph.subtle")!;
  expect(bar.height).toBe(57);
  expect(Math.abs(pill.width - 44)).toBeLessThan(0.5);
  expect(Math.abs(pill.height - 44)).toBeLessThan(0.5);
  expect(Math.abs(close.width - 38)).toBeLessThan(0.5);
  expect(Math.abs(close.height - 38)).toBeLessThan(0.5);
  expect(Math.abs(glyph.width - 16)).toBeLessThan(0.5);
  expect(Math.abs(glyph.height - 16)).toBeLessThan(0.5);
  expect(Math.abs(bar.x + bar.width - (pill.x + pill.width) - 16)).toBeLessThan(0.5);
  expect(Math.abs(bar.x + bar.width - (close.x + close.width) - 19)).toBeLessThan(0.5);
  expect(Math.abs(close.y + close.height / 2 - (bar.y + 28))).toBeLessThanOrEqual(0.5);
  // The card under it keeps its height: the conversation does not move.
  expect(box(app, "id:chat-artifact")).toEqual(card);

  await app.press("id:chat-artifact-fullscreen-close");
  await app.waitFor("id:chat-artifact-web");
  expect(app.count("id:chat-artifact-fullscreen-web")).toBe(0);
  expect(app.count("id:chat-artifact-fullscreen-cover")).toBe(0);
  expect(text(app, "webs")).toBe("webs=1");
  expect(text(app, "page")).toBe("page=loaded");
  expect(text(app, "tickets")).toBe("tickets=1");
  expect(box(app, "id:chat-artifact-frame")).toEqual(inline);
  expect(box(app, "id:chat-artifact")).toEqual(card);
});

test("on Android a page still loading goes on loading in full screen, in the same web view", async () => {
  const app = await openCard();
  await app.press("id:ticket-ok");
  await app.waitFor("id:chat-artifact-web");
  expect(text(app, "page")).toBe("page=loading");
  await app.press("label:Fullscreen preview");
  await app.waitFor("id:chat-artifact-fullscreen-web");
  expect(app.shows("id:chat-artifact-fullscreen-loading")).toBe(true);
  expect(text(app, "webs")).toBe("webs=1");
  await app.press("id:chat-artifact-fullscreen-close");
  await app.waitFor("id:chat-artifact-web");
  expect(app.shows("id:chat-artifact-loading")).toBe(true);
  expect(text(app, "webs")).toBe("webs=1");
});

test("on Android Back leaves full screen, and then is the system's again", async () => {
  const app = await openLoaded();
  await expect(app.back()).rejects.toMatchObject({ code: "ERR_NSH_TEST_NO_BACK" });
  await app.press("label:Fullscreen preview");
  await app.waitFor("id:chat-artifact-fullscreen-web");
  await app.back();
  await app.waitFor("id:chat-artifact-web");
  expect(app.count("id:chat-artifact-fullscreen-cover")).toBe(0);
  expect(text(app, "webs")).toBe("webs=1");
  expect(text(app, "page")).toBe("page=loaded");
  await expect(app.back()).rejects.toMatchObject({ code: "ERR_NSH_TEST_NO_BACK" });
});

test("on Android a failed page says why in full screen too, and its retry loads a new page there", async () => {
  const app = await openLoaded();
  await app.press("id:page-fail");
  await app.waitFor("id:chat-artifact-failed");
  await app.press("label:Fullscreen preview");
  await app.waitFor("id:chat-artifact-fullscreen-failed");
  expect(app.shows("id:chat-artifact-fullscreen-failed >> text:The preview could not be shown. net::ERR_CONNECTION_REFUSED")).toBe(true);
  expect(text(app, "page")).toBe("page=failed");
  expect(app.count("id:chat-artifact-fullscreen-web")).toBe(0);

  // A retry is a new ticket and a new page (the failed web view went with its page): still full screen.
  await app.press("id:chat-artifact-fullscreen-retry");
  await app.waitUntil(() => text(app, "tickets") === "tickets=2");
  expect(app.count("id:chat-artifact-fullscreen-cover")).toBe(1);
  expect(app.shows("id:chat-artifact-fullscreen-loading")).toBe(true);
  await app.press("id:chat-artifact-fullscreen-close");
  await app.waitFor("id:chat-artifact-loading");
  await app.press("id:ticket-ok");
  await app.waitFor("id:chat-artifact-web");
  expect(text(app, "entry")).toBe(`entry=${PAGE_URL.replace("tk-1", "tk-2")}`);
});

test("a page that fails says why instead of a blank box, and retries with a new ticket", async () => {
  const app = await openCard();
  await app.press("id:ticket-ok");
  await app.press("id:page-fail");
  await app.waitFor("id:chat-artifact-failed");
  expect(app.shows("The preview could not be shown. net::ERR_CONNECTION_REFUSED")).toBe(true);
  expect(app.count("id:chat-artifact-web")).toBe(0);
  expect(app.count("id:chat-artifact-loading")).toBe(0);
  // A web view finishes its own error page after the error: that is no page of the artifact.
  await app.press("id:page-load");
  expect(app.texts()).toContain("page=failed");
  expect(app.count("id:chat-artifact-failed")).toBe(1);

  await app.press("id:chat-artifact-retry");
  expect(app.texts()).toContain("tickets=2");
  await app.waitFor("id:chat-artifact-loading");
  await app.press("id:ticket-ok");
  await app.waitFor("id:chat-artifact-web");
  expect(app.texts()).toContain(`entry=${PAGE_URL.replace("tk-1", "tk-2")}`);
  expect(app.count("id:chat-artifact-failed")).toBe(0);
  expect(app.shows("id:chat-artifact-loading")).toBe(true);
});

test("a platform without web views says so", async () => {
  const app = await openCard();
  await app.press("id:ticket-ok");
  await app.press("id:page-unsupported");
  await app.waitFor("Web previews cannot be shown on this device.");
  expect(app.count("id:chat-artifact-web")).toBe(0);
});

test("a ticket that fails says why, and no empty frame stays", async () => {
  const app = await openCard();
  await app.press("id:ticket-fail");
  await app.waitFor("invalid dir_name");
  expect(app.count("id:chat-artifact-frame")).toBe(0);
  expect(app.count("id:chat-artifact-loading")).toBe(0);
});

/* ---------- the whole chat ---------- */

const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Project", created_at: NOW, updated_at: NOW }] } };
const ARTIFACT_REPLY = ["Here it is:", "", "```artifact", "dir_name=file_cache_dir", "path=hello-world-20261117-185430.html", "```"].join("\n");
const DONE = { id: "t1", task: "Make a Hello World page", topic_id: "topic-1", status: "done", created_at: NOW, finished_at: NOW, result: { final: { output: ARTIFACT_REPLY } } };

function listOf(...items: unknown[]) {
  return (request: ApiRequest) => (request.uri?.includes("topic_id=topic-1") ? { body: { items } } : { body: { items: [] } });
}

/** As the console server answers: the page's path on the console, with a new ticket each time. */
function tickets(entry: (n: number) => string) {
  let n = 0;
  return () => {
    n += 1;
    return { body: { ticket: `tk-${n}`, entry_url: entry(n), expires_at: new Date(Date.now() + 300000).toISOString() } };
  };
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 300));

for (const phone of [true, false]) {
  test(`the server's preview path shows the page ${phone ? "in the phone app" : "in the browser"}`, async () => {
    const { app, calls } = await openConsole({
      location: "/e/default/chat/topic-1",
      ...(phone ? { platform: "android" as const, width: 390, height: 844 } : {}),
      api: {
        "GET /proxy:/topics": TOPICS,
        "GET /proxy:/tasks": listOf(DONE),
        "POST /artifacts/preview-ticket": tickets((n) => `/api/artifacts/preview/tk-${n}/hello-world-20261117-185430.html`),
      },
    });
    await app.waitFor("id:chat-artifact");
    await app.waitUntil(() => calls.some((call) => call.path === "/artifacts/preview-ticket"));
    await app.waitFor("id:chat-artifact-web");
    await settle();
    // nsh took the URL: no refusal, and the card waits for the page (headless runs load none).
    expect(app.count("id:chat-artifact-failed")).toBe(0);
    expect(app.shows("id:chat-artifact-loading")).toBe(true);
    expect(app.count("id:chat-artifact-web")).toBe(1);
  });
}

test("a preview URL the app may not show says so, and retries", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    platform: "android",
    width: 390,
    height: 844,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": listOf(DONE),
      // nsh refuses a web view's file: URL (ERR_ACCESS_DENIED): the card hears it from the web view.
      "POST /artifacts/preview-ticket": tickets((n) => (n === 1 ? "file:///etc/hosts" : `/api/artifacts/preview/tk-${n}/hello-world-20261117-185430.html`)),
    },
  });
  await app.waitFor("id:chat-artifact-failed");
  expect(app.shows("id:chat-artifact-failed >> text:/^The preview could not be shown\\. .*not granted/")).toBe(true);
  expect(app.count("id:chat-artifact-web")).toBe(0);
  await app.press("id:chat-artifact-retry");
  await app.waitUntil(() => calls.filter((call) => call.path === "/artifacts/preview-ticket").length === 2);
  await app.waitFor("id:chat-artifact-web");
  await settle();
  expect(app.count("id:chat-artifact-failed")).toBe(0);
});

// The card in the conversation's list, in the phone app on Android: its preview leaves the row and
// the list (which clip) for the window's root view, covers the whole window over the page's bars,
// and Back brings it back into its row; no dialog opens and no second ticket is asked.
test("on Android full screen covers the whole window from inside the conversation, and Back leaves it", async () => {
  const area = { top: 24, right: 0, bottom: 48, left: 0 };
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    platform: "android",
    width: 390,
    height: 844,
    safeArea: area,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": listOf(DONE),
      "POST /artifacts/preview-ticket": tickets((n) => `/api/artifacts/preview/tk-${n}/hello-world-20261117-185430.html`),
    },
  });
  await app.waitFor("id:chat-artifact-web");
  await settle();
  const inline = app.layout("id:chat-artifact-frame")!;
  await app.press("label:Fullscreen preview");
  await app.waitFor("id:chat-artifact-fullscreen-web");
  expect(app.count("id:chat-artifact-web")).toBe(0);
  expect(app.count("id:chat-artifact-fullscreen-dialog")).toBe(0);
  expect(app.layout("id:chat-artifact-fullscreen-cover")).toMatchObject({ x: 0, y: 0, width: 390, height: 844, hidden: false, clipped: false });
  const bar = app.layout("id:chat-artifact-fullscreen-bar")!;
  expect(bar).toMatchObject({ x: 0, y: area.top, width: 390, height: 57, clipped: false });
  expect(app.layout("id:chat-artifact-fullscreen-web")).toMatchObject({ x: 0, y: bar.y + bar.height, width: 390, height: 844 - area.bottom - bar.y - bar.height, hidden: false, clipped: false });

  await app.back();
  await app.waitFor("id:chat-artifact-web");
  expect(app.count("id:chat-artifact-fullscreen-cover")).toBe(0);
  expect(app.layout("id:chat-artifact-frame")).toEqual(inline);
  expect(calls.filter((call) => call.path === "/artifacts/preview-ticket").length).toBe(1);
});
