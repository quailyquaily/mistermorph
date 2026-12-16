// FT308: Dedicated direct-coder topics (Codex, Claude Code, Antigravity CLI, Grok Build) in Topics
// mode and Solo work threads, without outer Morph LLM turns.
import { expect, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const T0 = Date.parse("2026-12-16T09:00:00Z");
const at = (minutes: number) => new Date(T0 + minutes * 60_000).toISOString();

const PROFILES = {
  body: {
    default: { name: "default", inference_provider: "openai", model: "gpt-5.2" },
    items: [{ name: "fast", inference_provider: "openai", model: "gpt-5-mini" }],
  },
};

function createCoderTestRuntime() {
  let topics: any[] = [
    { id: "_solo", title: "Solo", created_at: at(0), updated_at: at(0) },
    { id: "topic-1", title: "Regular chat", created_at: at(1), updated_at: at(2) },
  ];
  let tasks: any[] = [];
  const sentTasks: any[] = [];
  const coderUpdates: any[] = [];
  let seq = 0;

  const api: Record<string, any> = {
    "GET /proxy:/topics": () => ({ body: { items: topics } }),
    "GET /proxy:/topics/activity": () => ({ body: { topics: [] } }),
    "GET /proxy:/llm/profiles": PROFILES,
    "GET /proxy:/stats/coder/quota": {
      body: {
        quotas: [],
        available: { codex: true, claude: true, agy: false, grok: false },
        errors: {},
        notes: {},
      },
    },
    "GET /proxy:/todo/tasks": { body: { tasks: [], runs: [] } },
    "GET /proxy:/todo/runs": { body: { runs: [], finished: [] } },
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const topic = /topic_id=([^&]+)/.exec(request.uri || "")?.[1] || "";
      return { body: { items: tasks.filter((item) => item.topic_id === decodeURIComponent(topic)).reverse() } };
    },
    "POST /proxy:/tasks": (request: ApiRequest) => {
      sentTasks.push(request.json);
      const text = String(request.json.task || "");
      let topicID = String(request.json.topic_id || "");
      if (!topicID) {
        topicID = `coder-topic-${++seq}`;
        const created: any = {
          id: topicID,
          title: text,
          created_at: at(10 + seq),
          updated_at: at(10 + seq),
        };
        if (request.json.started_from) created.started_from = request.json.started_from;
        if (request.json.coder) {
          created.icon = "code";
          created.coder = {
            backend: request.json.coder,
            workspace_dir: "/work/repo",
            session_id: "claude-sess-99",
            bypass_approvals: false,
          };
        }
        topics = [topics[0], created, ...topics.slice(1)];
      }
      const taskID = `task-${++seq}`;
      const doneTask = {
        id: taskID,
        task: text,
        topic_id: topicID,
        status: "done",
        created_at: at(20 + seq),
        started_at: at(20 + seq),
        finished_at: at(21 + seq),
        result: { final: { output: `Direct reply for: ${text}` } },
      };
      tasks = [...tasks, doneTask];
      return { body: { id: taskID, status: "queued", topic_id: topicID } };
    },
  };

  for (const idx of [1, 2, 3, 4]) {
    const taskID = `task-${idx}`;
    api[`GET /proxy:/tasks/${taskID}`] = () => ({ body: tasks.find((item) => item.id === taskID) });
    const topicID = `coder-topic-${idx}`;
    api[`GET /proxy:/topics/${topicID}/metadata`] = () => ({
      body: {
        topic_id: topicID,
        workspace: { workspace_dir: "/work/repo", source: "coder", home_dir: "/home/dev" },
        context: { available: true, used_input_tokens: 5000, context_window_tokens: 100000, usage_ratio: 0.05 },
      },
    });
    api[`PUT /proxy:/topics/${topicID}/coder`] = (putReq: ApiRequest) => {
      coderUpdates.push(putReq.json);
      topics = topics.map((item) => {
        if (item.id !== topicID || !item.coder) return item;
        return {
          ...item,
          coder: {
            ...item.coder,
            bypass_approvals:
              typeof putReq.json.bypass_approvals === "boolean" ? putReq.json.bypass_approvals : item.coder.bypass_approvals,
            session_id: putReq.json.reset_session ? "" : item.coder.session_id,
          },
        };
      });
      return { body: topics.find((item) => item.id === topicID) };
    };
  }
  return { api, sentTasks, coderUpdates };
}

test("new topic picker offers installed direct coding CLIs, binds the topic, and exposes session controls", async () => {
  const rt = createCoderTestRuntime();
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", width: 1280, height: 820, api: rt.api });
  await app.waitFor("id:chat-topic-new");

  // Regular existing topic picker does not offer direct coding CLIs or tabs.
  await app.press("label:LLM profile: Default");
  await app.waitFor("text:fast");
  expect(app.texts()).not.toContain("Coding agents");
  expect(app.texts()).not.toContain("Claude Code");
  await app.keyboard.press("escape");

  // New Topic landing groups Models and Coding agents in Tabs, hiding uninstalled CLIs.
  await app.press("id:chat-topic-new");
  await app.waitFor("id:chat-placeholder");
  await app.waitUntil(() => app.count("id:chat-composer-profile") === 1);
  await app.press("label:LLM profile: Default");
  await app.waitFor("id:chat-composer-profile-tabs");
  expect(app.texts()).toContain("Models");
  expect(app.texts()).toContain("Coding agents");
  expect(app.texts()).toContain("fast");
  expect(app.texts()).not.toContain("Claude Code");

  await app.press("text:Coding agents");
  await app.waitFor("text:Claude Code");
  expect(app.texts()).toContain("Codex");
  expect(app.texts()).not.toContain("Direct CLI");
  expect(app.texts()).not.toContain("Grok Build");
  expect(app.texts()).not.toContain("fast");

  await app.press("text:Claude Code");
  await app.waitFor("label:LLM profile: Claude Code");
  // Incognito toggle is hidden when a direct local CLI is selected.
  expect(app.shows("id:chat-incognito-toggle")).toBe(false);

  await app.type("id:chat-composer-input", "Inspect auth middleware");
  await app.press("id:chat-composer-send");
  await app.waitFor("Direct reply for: Inspect auth middleware", { timeout: 8000 });

  expect(rt.sentTasks.length).toBe(1);
  expect(rt.sentTasks[0].coder).toBe("claude");
  expect(rt.sentTasks[0].llm_profile).toBe(undefined);

  // Active direct-coder topic replaces the profile dropdown with the bound CLI badge and keeps the topic icon with a corner logo badge.
  expect(app.count("id:chat-composer-coder-badge")).toBe(1);
  expect(app.count("id:chat-composer-profile")).toBe(0);
  expect(app.count("id:chat-topic-icon-coder-topic-1")).toBe(1);
  expect(app.count("id:chat-topic-coder-logo-coder-topic-1.circle")).toBe(1);

  // Open the Topic panel: outer-LLM context meter is hidden, and coder session controls work.
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-topic-coder");
  expect(app.count("id:chat-topic-context-ratio")).toBe(0);
  expect(app.shows("id:chat-topic-coder-session-id")).toBe(true);
  expect(app.texts()).toContain("claude-sess-99");

  await app.press("id:chat-topic-coder-bypass");
  await app.waitUntil(() => rt.coderUpdates.length === 1);
  expect(rt.coderUpdates[0]).toEqual({ bypass_approvals: true });

  await app.press("id:chat-topic-coder-reset");
  await app.waitUntil(() => rt.coderUpdates.length === 2);
  expect(rt.coderUpdates[1]).toEqual({ reset_session: true });
  await app.waitFor("id:chat-topic-coder-session-empty");
});

test("Solo excludes direct coders on Solo itself, while Solo dashboard + starts a direct-coder work thread", async () => {
  const rt = createCoderTestRuntime();
  const { app } = await openConsole({
    location: "/e/default/chat/_solo",
    width: 1280,
    height: 820,
    kv: { "mistermorph.chatMode": "solo" },
    api: rt.api,
  });
  await app.waitFor("id:chat-solo-dashboard");
  await app.waitFor("id:chat-composer-profile");

  // Solo's own conversation never offers direct coding CLIs or tabs.
  await app.press("label:LLM profile: Default");
  await app.waitFor("text:fast");
  expect(app.texts()).not.toContain("Coding agents");
  expect(app.texts()).not.toContain("Claude Code");
  await app.keyboard.press("escape");

  // Press + in Solo's Work threads section to create a direct-coder work thread.
  await app.press("id:solo-threads-new");
  await app.waitFor("text:New thread");
  await app.press("label:LLM profile: Default");
  await app.waitFor("text:Coding agents");
  await app.press("text:Coding agents");
  await app.waitFor("text:Claude Code");
  await app.press("text:Claude Code");

  await app.type("id:chat-composer-input", "Fix race condition");
  await app.press("id:chat-composer-send");
  await app.waitFor("Direct reply for: Fix race condition", { timeout: 8000 });

  expect(rt.sentTasks.length).toBe(1);
  expect(rt.sentTasks[0].coder).toBe("claude");
  expect(rt.sentTasks[0].started_from).toBe("_solo");

  await app.press("text:Other threads");
  await app.waitFor("id:solo-thread-coder-topic-1-coder-logo.circle");
});
