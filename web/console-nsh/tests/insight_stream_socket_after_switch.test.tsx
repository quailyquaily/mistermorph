// A conversation's task streams go with it: opening another topic closes them (loadHistory calls
// clearStreamSockets, pages/chat/chatController.ts). A stream whose ticket is still being fetched
// has no socket to close then, so startTaskStream looks again when the ticket comes: it opens the
// socket only when the conversation is the same one (`pollGeneration`), the task is still followed
// (`trackedTasks`) and no other request has opened the task's socket meanwhile.
import type { StubRequest, StubResponse } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { localEndpoint, ORIGIN } from "./harness";

const NOW = new Date().toISOString();
const DAY = 24 * 60 * 60 * 1000;

test("no task stream is open for a conversation that was left while its stream ticket was on its way", async () => {
  const running = { id: "t1", task: "Write a report", topic_id: "topic-1", status: "running", created_at: NOW, started_at: NOW };
  const topics = [
    { id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW },
    { id: "topic-2", title: "Garden", created_at: NOW, updated_at: NOW },
  ];
  const expires = new Date(Date.now() + DAY).toISOString();
  let slowTickets = false;
  const answer = (raw: StubRequest): StubResponse => {
    const url = new URL(raw.url);
    const path = url.pathname.replace(/^\/api/, "");
    const uri = url.searchParams.get("uri") || "";
    const key = `${raw.method.toUpperCase()} ${path === "/proxy" ? `proxy:${uri.split("?")[0]}` : path}`;
    switch (key) {
      case "GET /auth/config":
        return { body: { password_required: false } };
      case "POST /auth/login":
        return { body: { access_token: "token-1", expires_at: expires, account: "console" } };
      case "GET /auth/me":
        return { body: { account: "console", expires_at: expires } };
      case "GET /setup/integrity":
        return { body: { items: [] } };
      case "GET /endpoints":
        return { body: { items: [localEndpoint()] } };
      case "POST /stream/ticket":
        // A slow console: the ticket takes two seconds.
        return { delay: slowTickets ? 2000 : 0, body: { ticket: "ticket-1" } };
      case "GET proxy:/state/files":
        return { body: { items: ["identity.yaml", "soul.md", "HEARTBEAT.md", "cron.yaml"].map((name) => ({ name, exists: true, path: `/state/${name}`, group: "persona" })) } };
      case "GET proxy:/state/files/identity.yaml":
        return { body: { content: "name: Morph\n" } };
      case "GET proxy:/state/files/soul.md":
        return { body: { content: "# Soul\n" } };
      case "GET proxy:/persona/identity":
        return { body: { exists: true, identity: { name: "Morph", name_alts: [], creature: "", vibe: "", emoji: "", soul: "# Soul", extra: {} } } };
      case "GET proxy:/contacts/list":
        return { body: { items: [] } };
      case "GET proxy:/topics":
        return { body: { items: topics } };
      case "GET proxy:/topics/activity":
        return { body: { topics: [] } };
      case "GET proxy:/tasks":
        return { body: { items: uri.includes("topic_id=topic-1") ? [running] : [] } };
      case "GET proxy:/tasks/t1":
        return { body: running };
      default:
        return { status: 404, body: { error: `no stub for ${key}` } };
    }
  };
  const app = await open("./insight_socketConsole.tsx", {
    width: 1280,
    height: 800,
    platform: "linux",
    locale: "en-US",
    host: {
      handlers: {
        "morph.boot": {
          runtime: "web",
          origin: ORIGIN,
          basePath: "/",
          location: "/e/default/chat/topic-2",
          kv: { "quail-language": "en" },
          session: {},
          languages: ["en-US"],
          desktopVersion: "",
          features: ["pickFile", "saveFile"],
        },
        "morph.kv.set": null,
        "morph.history": null,
        "morph.history.back": null,
        "morph.title": null,
        "morph.dropHiddenFocus": null,
        "morph.themeColor": null,
        "morph.favicon": null,
        "morph.language": null,
        "morph.notify.state": "default",
        "morph.desktop.ready": null,
        "morph.fixture.socket": null,
      },
    },
    network: Object.fromEntries(["GET", "POST", "PUT", "PATCH", "DELETE"].map((method) => [`${method} *`, answer])),
  });
  /** The task streams open now, by their sockets' URLs. */
  const openStreams = () => {
    const live = new Map<number, string>();
    for (const post of app.host.posts()) {
      if (post.name !== "morph.fixture.socket") continue;
      const data = post.data as { id: number; url: string; event: string };
      if (!data.url.includes("/stream/ws")) continue;
      if (data.event === "open") live.set(data.id, data.url);
      else live.delete(data.id);
    }
    return [...live.values()];
  };

  await app.waitFor("text:Garden");
  await app.waitFor("id:chat-composer-input");
  expect(openStreams()).toEqual([]);

  // Ops has a running task: its stream's ticket is asked for, and is slow.
  slowTickets = true;
  await app.press("text:Ops");
  await app.waitFor("text:Write a report");
  expect(openStreams()).toEqual([]);
  // Back to Garden before the ticket has come: Ops' conversation, its polls and its streams are left.
  await app.press("text:Garden");
  await app.waitFor("text:Write a report", { state: "gone" });

  // The ticket comes now.
  await app.wait(3000);
  // Garden has no task running: no task stream is open.
  expect(openStreams()).toEqual([]);
});

test("task stream renders incremental chunks even when hidden-iframe requestAnimationFrame never fires", async () => {
  const running = { id: "t1", task: "Stream a story", topic_id: "topic-1", status: "running", created_at: NOW, started_at: NOW };
  const topics = [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }];
  const expires = new Date(Date.now() + DAY).toISOString();
  const answer = (raw: StubRequest): StubResponse => {
    const url = new URL(raw.url);
    const path = url.pathname.replace(/^\/api/, "");
    const uri = url.searchParams.get("uri") || "";
    const key = `${raw.method.toUpperCase()} ${path === "/proxy" ? `proxy:${uri.split("?")[0]}` : path}`;
    switch (key) {
      case "GET /auth/config":
        return { body: { password_required: false } };
      case "POST /auth/login":
        return { body: { access_token: "token-1", expires_at: expires, account: "console" } };
      case "GET /auth/me":
        return { body: { account: "console", expires_at: expires } };
      case "GET /setup/integrity":
        return { body: { items: [] } };
      case "GET /endpoints":
        return { body: { items: [localEndpoint()] } };
      case "POST /stream/ticket":
        return { body: { ticket: "ticket-1" } };
      case "GET proxy:/state/files":
        return { body: { items: ["identity.yaml", "soul.md", "HEARTBEAT.md", "cron.yaml"].map((name) => ({ name, exists: true, path: `/state/${name}`, group: "persona" })) } };
      case "GET proxy:/state/files/identity.yaml":
        return { body: { content: "name: Morph\n" } };
      case "GET proxy:/state/files/soul.md":
        return { body: { content: "# Soul\n" } };
      case "GET proxy:/persona/identity":
        return { body: { exists: true, identity: { name: "Morph", name_alts: [], creature: "", vibe: "", emoji: "", soul: "# Soul", extra: {} } } };
      case "GET proxy:/contacts/list":
        return { body: { items: [] } };
      case "GET proxy:/topics":
        return { body: { items: topics } };
      case "GET proxy:/topics/activity":
        return { body: { topics: [] } };
      case "GET proxy:/tasks":
        return { body: { items: [running] } };
      case "GET proxy:/tasks/t1":
        return { body: running };
      default:
        return { status: 404, body: { error: `no stub for ${key}` } };
    }
  };
  const app = await open("./insight_socketConsole.tsx", {
    width: 1280,
    height: 800,
    platform: "linux",
    locale: "en-US",
    host: {
      handlers: {
        "morph.boot": {
          runtime: "web",
          origin: ORIGIN,
          basePath: "/",
          location: "/e/default/chat/topic-1",
          kv: { "quail-language": "en" },
          session: {},
          languages: ["en-US"],
          desktopVersion: "",
          features: ["pickFile", "saveFile"],
        },
        "morph.kv.set": null,
        "morph.history": null,
        "morph.history.back": null,
        "morph.title": null,
        "morph.dropHiddenFocus": null,
        "morph.themeColor": null,
        "morph.favicon": null,
        "morph.language": null,
        "morph.notify.state": "default",
        "morph.desktop.ready": null,
        "morph.fixture.socket": null,
      },
    },
    network: Object.fromEntries(["GET", "POST", "PUT", "PATCH", "DELETE"].map((method) => [`${method} *`, answer])),
  });

  await app.waitFor("text:Stream a story");
  // Simulate Gecko/Firefox hidden-iframe behavior where requestAnimationFrame never fires.
  await app.host.send("morph.fixture.freezeRaf", {});

  // Leading-edge chunk renders immediately before done: true.
  await app.host.send("morph.fixture.socket.frame", {
    frame: { task_id: "t1", status: "running", text: "First streamed sentence." },
  });
  await app.waitFor("text:First streamed sentence.");

  // Sub-32ms burst chunks coalesce and flush via setTimeout (~32ms), still while running (done: false).
  await app.host.send("morph.fixture.socket.frame", {
    frame: { task_id: "t1", status: "running", text: "First streamed sentence. Second" },
  });
  await app.host.send("morph.fixture.socket.frame", {
    frame: { task_id: "t1", status: "running", text: "First streamed sentence. Second chunk live!" },
  });
  await app.wait(40);
  await app.waitFor("text:First streamed sentence. Second chunk live!");

  // Terminal frame flushes immediately and closes the socket.
  await app.host.send("morph.fixture.socket.frame", {
    frame: { task_id: "t1", status: "done", text: "First streamed sentence. Second chunk live! All done.", done: true },
  });
  await app.waitFor("text:First streamed sentence. Second chunk live! All done.");
});
