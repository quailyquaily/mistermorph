// Coding-agent brand marks on subagents/workers and Solo avatars (work threads).
// Whenever a worker runs via the `coder` tool (directly or via a `coder:<backend>` role) or a
// topic/work-thread runs via coding agent passthrough, its avatar renders that coding agent's
// circular LogoMark instead of a Morph colourway.
import { expect, test } from "nsh/test";
import { openConsole, type ApiHandler, type ApiRequest } from "./harness";

const T0 = new Date(Date.now() - 60_000).toISOString();
const T1 = new Date(Date.now() - 40_000).toISOString();

const TOPICS = [
  { id: "_solo", title: "Solo", created_at: T0, updated_at: T1 },
  {
    id: "thread-coder",
    title: "Refactor auth in Claude",
    created_at: T0,
    updated_at: T1,
    started_from: "_solo",
    icon: "code",
    avatar: { role: "builder", role_set: "eng", name: "Builder", profile_image_index: 2 },
    coder: { backend: "claude", workspace_dir: "/home/u/proj", session_id: "sess-1", bypass_approvals: false },
  },
  {
    id: "thread-llm",
    title: "Summarize notes",
    created_at: T0,
    updated_at: T0,
    started_from: "_solo",
    avatar: { name_set: "rare", name_index: 0, profile_image_index: 3 },
  },
];

const SOLO_TASKS = [
  {
    id: "solo-reply-1",
    task: "Start work",
    topic_id: "_solo",
    status: "done",
    created_at: T0,
    started_at: T0,
    finished_at: T0,
    result: {
      final: { output: "Dispatched both helpers and a coding-agent work thread." },
      activity: {
        history: [
          { id: "s-1", kind: "tool", name: "spawn", status: "done", args: { task: "read docs" } },
          { id: "c-1", kind: "tool", name: "coder", status: "done", args: { task: "patch auth", coder: "codex" } },
        ],
        workers: [
          { id: "worker-1", name: "Einstein", name_set: "scientists", name_index: 0, profile_image_index: 1, kind: "subagent", status: "done", activity_id: "s-1", task: "read docs", result: "docs ok" },
          { id: "worker-2", name: "Curie", name_set: "scientists", name_index: 1, profile_image_index: 4, kind: "coder", coder: "codex", status: "done", activity_id: "c-1", task: "patch auth", result: "patched" },
        ],
      },
      solo_sources: [
        { kind: "thread", id: "thread-llm", label: "Summarize notes", task_id: "task-llm", uses: [{ action: "start", count: 1 }] },
      ],
    },
  },
  {
    id: "solothread_task-coder",
    task: "",
    topic_id: "_solo",
    status: "done",
    created_at: T1,
    started_at: T1,
    finished_at: T1,
    result: {
      final: { output: "Started work thread." },
      solo_thread: {
        kind: "card",
        topic_id: "thread-coder",
        task_id: "task-coder",
        title: "Refactor auth in Claude",
        workspace: "~/proj",
        coder: "claude",
        state: "running",
        avatar: { role: "builder", role_set: "eng", name: "Builder", profile_image_index: 2 },
      },
    },
  },
  {
    id: "solothread_task-llm",
    task: "",
    topic_id: "_solo",
    status: "done",
    created_at: T0,
    started_at: T0,
    finished_at: T0,
    result: {
      final: { output: "Started LLM work thread." },
      solo_thread: {
        kind: "card",
        topic_id: "thread-llm",
        task_id: "task-llm",
        title: "Summarize notes",
        workspace: "~/notes",
        state: "done",
        avatar: { name_set: "rare", name_index: 0, profile_image_index: 3 },
        participants: [
          { id: "worker-1", name: "Turing", name_set: "scientists", name_index: 6, profile_image_index: 2, kind: "subagent", status: "done" },
          { id: "worker-2", name: "Builder", role: "builder", role_set: "eng", profile_image_index: 5, kind: "coder", coder: "agy", status: "done" },
        ],
      },
    },
  },
];

function createApi(): Record<string, ApiHandler> {
  return {
    "GET /proxy:/topics": { body: { items: TOPICS } },
    "GET /proxy:/tasks": (req: ApiRequest) => {
      const uri = req.uri || "";
      if (uri.includes("topic_id=_solo")) return { body: { items: SOLO_TASKS } };
      if (uri.includes("topic_id=thread-coder")) {
        return {
          body: {
            items: [
              {
                id: "task-coder",
                task: "Refactor auth",
                topic_id: "thread-coder",
                status: "done",
                created_at: T1,
                started_at: T1,
                finished_at: T1,
                result: { final: { output: "Auth refactored cleanly in Claude Code." } },
              },
            ],
          },
        };
      }
      return { body: { items: [] } };
    },
    "GET /proxy:/todo/tasks": { body: { tasks: [] } },
  };
}

test("coder workers and direct-coder Solo avatars render the coding agent's logo across roster, cards, sidebar, reply header, and mobile bar", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/_solo",
    width: 1280,
    height: 860,
    kv: { "mistermorph.chatMode": "solo" },
    api: createApi(),
  });

  // 1. Reply worker roster: coder worker uses Codex's circle LogoMark; native subagent keeps Morph colourway.
  await app.waitFor("id:chat-worker-roster");
  expect(app.count("id:chat-worker-chip-avatar")).toBe(2);
  expect(app.count("id:chat-worker-chip-avatar-coder-codex.circle")).toBe(1);

  // Opening the coder worker's detail panel renders Codex's LogoMark in the detail header too.
  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:chat-detail-worker-avatar-coder-codex.circle");
  await app.press("id:chat-detail-close");

  // 2. Solo thread cards & participant chips:
  //    - Direct-coder thread card ("thread-coder") renders Claude's LogoMark as its thread avatar.
  //    - LLM thread card ("thread-llm") keeps its Morph colourway avatar, while its `agy` coder participant
  //      chip and Solo source participant stack render Antigravity's LogoMark.
  await app.waitFor("id:chat-solo-thread.card.running >> id:chat-solo-thread-avatar-coder-claude.circle");
  expect(app.count("id:chat-solo-thread.card.done >> id:chat-solo-thread-avatar")).toBe(1);
  expect(app.count("id:chat-solo-thread.card.done >> id:chat-solo-thread-avatar-coder-claude.circle")).toBe(0);
  expect(app.count("id:chat-solo-participant-profile-image.bunko-coder-agy.circle")).toBe(1);
  expect(app.count("id:chat-solo-source-participant.coder.bunko-coder-agy.circle")).toBe(1);

  // 3. Solo sidebar thread row ("solo-thread-thread-coder"): uses Claude's 20pt LogoMark directly as
  //    its avatar without stacking a redundant 12pt corner coder badge on top of it.
  await app.press("text:Other threads");
  await app.waitFor("id:solo-thread-thread-coder-avatar-coder-claude.circle");
  expect(app.count("id:solo-thread-thread-coder-coder-logo.circle")).toBe(0);

  // 4. Inside the direct-coder thread: reply author header above replies uses Claude's LogoMark.
  await app.press("id:solo-thread-thread-coder");
  await app.waitFor("id:chat-reply-author >> id:chat-reply-author-logo-coder-claude.circle");

  // 5. Phone floating top bar island for the direct-coder thread also uses Claude's LogoMark.
  const phone = await openConsole({
    location: "/e/default/chat/thread-coder",
    width: 390,
    height: 844,
    kv: { "mistermorph.chatMode": "solo" },
    api: createApi(),
  });
  await phone.app.waitFor("id:chat-bar-island-image >> id:chat-bar-avatar.paper-coder-claude.circle");
});

test("copilot workers normalize and render GitHub Copilot's circular LogoMark", async () => {
  const { normalizeWorkerCoder } = await import("../lib/core/worker-identity.js");
  const { coderMeta, coderBackendOfProfileValue } = await import("../lib/coderTopics");
  expect(normalizeWorkerCoder("copilot")).toBe("copilot");
  expect(normalizeWorkerCoder("COPILOT")).toBe("copilot");
  expect(coderBackendOfProfileValue("coder:copilot")).toBe("copilot");
  const meta = coderMeta("copilot");
  expect(meta?.backend).toBe("copilot");
  expect(meta?.title).toBe("GitHub Copilot");
  expect(Boolean(meta?.logo)).toBe(true);
});

test("muse workers normalize and take Muse Code's name and maker's mark", async () => {
  const { normalizeWorkerCoder } = await import("../lib/core/worker-identity.js");
  const { coderMeta, coderMetaByTitleOrBackend, coderBackendOfProfileValue, coderProfileValue } = await import("../lib/coderTopics");
  expect(normalizeWorkerCoder("muse")).toBe("muse");
  expect(normalizeWorkerCoder(" MUSE ")).toBe("muse");
  expect(normalizeWorkerCoder("muse-code")).toBe("");
  expect(coderBackendOfProfileValue("coder:muse")).toBe("muse");
  expect(coderProfileValue("muse")).toBe("coder:muse");
  const meta = coderMeta("muse");
  expect(meta?.backend).toBe("muse");
  expect(meta?.title).toBe("Muse Code");
  expect(Boolean(meta?.logo)).toBe(true);
  expect(meta?.logo).not.toBe(coderMeta("copilot")?.logo);
  expect(coderMetaByTitleOrBackend("Muse Code")?.backend).toBe("muse");
});
