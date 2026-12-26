// Post-turn Suggested Skill cards below completed turns in Console Chat:
// loaded from GET /topics/{topic_id}/skill-suggestions, expandable SKILL.md preview & inline editor,
// Save & Enable (POST /skill-suggestions/{id}/accept) and Dismiss (POST /skill-suggestions/{id}/dismiss).
import type { StubRequest, StubResponse } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { localEndpoint, openConsole, ORIGIN } from "./harness";

const NOW = new Date().toISOString();
const DRAFT_SKILL_MD = "---\nname: Bisect Helper\ndescription: Automate git bisect checks\n---\n\n# Bisect Helper\n\nRun `git bisect start`.\n";

function completedTask(id: string, topicID: string) {
  return {
    id,
    topic_id: topicID,
    task: "Isolate the regression commit across 40 commits",
    status: "done",
    created_at: NOW,
    finished_at: NOW,
    result: { final: { output: "Found regression in commit abc1234." } },
  };
}

test("completed turn shows Suggested Skill card with expandable SKILL.md preview/editor, Save & Enable, and Dismiss", async () => {
  const suggestions = [
    {
      id: "sks_create_1",
      topic_id: "topic-1",
      after_task_id: "t1",
      skill_id: "bisect-helper",
      name: "Bisect Helper",
      description: "Automate git bisect checks",
      content: DRAFT_SKILL_MD,
      action: "create",
      status: "pending",
      created_at: NOW,
    },
    {
      id: "sks_update_2",
      topic_id: "topic-1",
      after_task_id: "t2",
      skill_id: "release-verify",
      name: "Release Verify",
      description: "Add checksum step to release verification",
      content: "---\nname: Release Verify\ndescription: Add checksum step\n---\n\n# Release Verify\n",
      action: "update",
      status: "pending",
      created_at: NOW,
    },
  ];
  let acceptedBody: any = null;
  let dismissedID = "";

  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/topics": {
        body: { items: [{ id: "topic-1", title: "Debugging", created_at: NOW, updated_at: NOW }] },
      },
      "GET /proxy:/tasks": {
        body: { items: [completedTask("t2", "topic-1"), completedTask("t1", "topic-1")] },
      },
      "GET /topics/topic-1/skill-suggestions": () => ({
        body: { topic_id: "topic-1", suggestions },
      }),
      "POST /skill-suggestions/sks_create_1/accept": (req) => {
        acceptedBody = req.json;
        return {
          body: {
            ok: true,
            suggestion: {
              ...suggestions[0],
              skill_id: req.json?.skill_id || suggestions[0].skill_id,
              status: "accepted",
            },
          },
        };
      },
      "POST /skill-suggestions/sks_update_2/dismiss": () => {
        dismissedID = "sks_update_2";
        return { body: { ok: true, suggestion: { ...suggestions[1], status: "dismissed" } } };
      },
    },
  });

  await app.waitFor("id:chat-skill-suggestion:sks_create_1");
  await app.waitFor("id:chat-skill-suggestion:sks_update_2");
  expect(app.shows("text:Create skill: Bisect Helper")).toBe(true);
  expect(app.shows("text:Update skill: Release Verify")).toBe(true);
  expect(app.shows("text:Automate git bisect checks")).toBe(true);

  // Expand SKILL.md preview, switch to editor, tweak skill_id, and click Save & Enable.
  await app.press("id:chat-skill-suggestion-toggle:sks_create_1");
  await app.waitFor("id:chat-skill-suggestion-preview:sks_create_1");
  await app.press("id:chat-skill-suggestion-edit:sks_create_1");
  await app.waitFor("id:chat-skill-suggestion-skill-id:sks_create_1");
  await app.clear("id:chat-skill-suggestion-skill-id:sks_create_1");
  await app.type("id:chat-skill-suggestion-skill-id:sks_create_1", "git-bisect-helper");
  await app.press("id:chat-skill-suggestion-accept:sks_create_1");

  await app.waitUntil(() => acceptedBody !== null);
  expect(acceptedBody.skill_id).toBe("git-bisect-helper");
  expect(acceptedBody.content).toBe(DRAFT_SKILL_MD);
  await app.waitFor("id:chat-skill-suggestion-accepted:sks_create_1");
  expect(app.shows("text:Saved & enabled: Bisect Helper")).toBe(true);

  // Dismiss the second card and verify it disappears.
  await app.press("id:chat-skill-suggestion-dismiss:sks_update_2");
  await app.waitUntil(() => dismissedID === "sks_update_2");
  await app.waitFor("id:chat-skill-suggestion:sks_update_2", { state: "gone" });
});

test("live /api/stream/ws pushes Suggested Skill card after done:true when skill_extract_pending is armed, then closes socket", async () => {
  const expires = new Date(Date.now() + 86400000).toISOString();
  let taskDone = false;
  const running = { id: "t1", task: "Automate migration audit", topic_id: "topic-live", status: "running", created_at: NOW, started_at: NOW };
  const finished = {
    ...running,
    status: "done",
    finished_at: NOW,
    result: { final: { output: "Migration audit complete." } },
  };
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
        return { body: { items: [{ id: "topic-live", title: "Migrations", created_at: NOW, updated_at: NOW }] } };
      case "GET proxy:/topics/activity":
        return { body: { topics: [] } };
      case "GET proxy:/tasks":
        return { body: { items: [taskDone ? finished : running] } };
      case "GET proxy:/tasks/t1":
        return { body: taskDone ? finished : running };
      case "GET /topics/topic-live/skill-suggestions":
        return { body: { topic_id: "topic-live", suggestions: [] } };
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
          location: "/e/default/chat/topic-live",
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

  const openStreamCount = () => {
    const live = new Set<number>();
    for (const post of app.host.posts()) {
      if (post.name !== "morph.fixture.socket") continue;
      const d = post.data as { id: number; url: string; event: string };
      if (!d.url.includes("/stream/ws")) continue;
      if (d.event === "open") live.add(d.id);
      else live.delete(d.id);
    }
    return live.size;
  };

  await app.waitFor("text:Automate migration audit");
  await app.waitUntil(() => openStreamCount() === 1);

  // Task finishes with skill_extract_pending: true — reply renders immediately while stream stays open for suggestion.
  taskDone = true;
  await app.host.send("morph.fixture.socket.frame", {
    frame: {
      task_id: "t1",
      status: "done",
      text: "Migration audit complete.",
      done: true,
      skill_extract_pending: true,
    },
  });
  await app.waitFor("text:Migration audit complete.");
  expect(openStreamCount()).toBe(1);

  // Background extraction finishes and pushes the suggestion card, then closes the stream socket.
  await app.host.send("morph.fixture.socket.frame", {
    frame: {
      task_id: "t1",
      topic_id: "topic-live",
      status: "done",
      done: true,
      skill_extract_done: true,
      skill_suggestion: {
        id: "sks_live_1",
        topic_id: "topic-live",
        after_task_id: "t1",
        skill_id: "migration-audit",
        name: "Migration Audit",
        description: "Verify SQLite migrations end-to-end",
        content: DRAFT_SKILL_MD,
        action: "create",
        status: "pending",
      },
    },
  });
  await app.waitFor("id:chat-skill-suggestion:sks_live_1");
  expect(app.shows("text:Create skill: Migration Audit")).toBe(true);
  await app.waitUntil(() => openStreamCount() === 0);
});
