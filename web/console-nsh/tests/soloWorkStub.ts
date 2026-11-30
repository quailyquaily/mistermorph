// An agent with Solo's work for the dashboard's and the overviews' tests: topics (in pages), their
// activity and the jobs' runs, all changed by the test as it goes (`world`), and the requests it got.
import type { App } from "nsh/test";
import { openConsole, type ApiHandler, type ApiRequest, type ConsoleOptions } from "./harness";

export const NOW = Date.now();
export const at = (minutesAgo: number) => new Date(NOW - minutesAgo * 60_000).toISOString();
export const topic = (id: string, title: string, minutesAgo: number, more: object = {}) => ({ id, title, created_at: at(minutesAgo), updated_at: at(minutesAgo), ...more });
export const thread = (id: string, title: string, minutesAgo: number, more: object = {}) => topic(id, title, minutesAgo, { started_from: "_solo", ...more });
export const jobTopic = (jobID: string, title: string, minutesAgo: number, more: object = {}) => topic(`_cron_${jobID}`, title, minutesAgo, { job_id: jobID, ...more });
export const SOLO = topic("_solo", "Solo", 0);
/** Activity entries, as the runtime sends them. */
export const idle = (id: string, doneTask = "", doneMinutesAgo = 0) => ({
  id,
  status: "",
  running: 0,
  queued: 0,
  pending: 0,
  approvals: 0,
  ...(doneTask ? { latest_done_task_id: doneTask, latest_done_at: at(doneMinutesAgo) } : {}),
});
export const running = (id: string, more: object = {}) => ({ ...idle(id), status: "running", running: 1, ...more });
export const queued = (id: string) => ({ ...idle(id), status: "running", running: 1, queued: 1 });
export const asking = (id: string) => ({ ...idle(id), status: "waiting", running: 1, waiting: 1 });
export const approving = (id: string) => ({ ...idle(id), status: "pending", pending: 1, approvals: 1 });
export const run = (jobID: string, runID: string, more: object = {}) => ({ id: jobID, run_id: runID, state: "running", started_at: at(1), queued_at: at(1), ...more });

export interface World {
  /** Solo is put first by itself. */
  topics: any[];
  /** How many topics a page has. */
  pageSize: number;
  activity: any[];
  runs: any[];
  finished: any[];
  tasks: any[];
  /** What fails now, by its path ("/topics", "/topics/activity", "/todo/runs", "/topics/<id>"). */
  fail: Set<string>;
  /** Topics the runtime has but does not give by ID yet. */
  hidden: Set<string>;
  /** For an agent: another world (by its endpoint). */
  others: Record<string, World>;
}

export function world(partial: Partial<World> = {}): World {
  return { topics: [], pageSize: 100, activity: [], runs: [], finished: [], tasks: [], fail: new Set(), hidden: new Set(), others: {}, ...partial };
}

const text = (id: string) => (id === "_solo" ? "Solo answers here." : `Conversation of ${id}.`);

export function soloApi(all: World): Record<string, ApiHandler> {
  const of = (request: ApiRequest) => all.others[request.endpoint || ""] || all;
  const failing = (request: ApiRequest, path: string) => (of(request).fail.has(path) ? { status: 502, body: { error: "agent is down" } } : null);
  const sorted = (w: World) => [...w.topics].sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at));
  const api: Record<string, ApiHandler> = {
    "GET /proxy:/topics": (request) => {
      const failed = failing(request, "/topics");
      if (failed) return failed;
      const w = of(request);
      const from = Number(new URLSearchParams((request.uri || "").split("?")[1] || "").get("cursor") || 0);
      const list = sorted(w);
      const items = list.slice(from, from + w.pageSize);
      return { body: { items: from === 0 ? [SOLO, ...items] : items, next_cursor: from + w.pageSize < list.length ? String(from + w.pageSize) : "" } };
    },
    "GET /proxy:/topics/activity": (request) => failing(request, "/topics/activity") ?? { body: { topics: of(request).activity } },
    "GET /proxy:/todo/runs": (request) => failing(request, "/todo/runs") ?? { body: { runs: of(request).runs, finished: of(request).finished } },
    "GET /proxy:/todo/tasks": (request) => ({ body: { tasks: of(request).tasks, runs: of(request).runs } }),
    "GET /proxy:/tasks": (request) => {
      const id = /topic_id=([^&]+)/.exec(request.uri || "")?.[1] || "";
      return {
        body: {
          items: id
            ? [{ id: `t-${id}`, task: `ask ${id}`, topic_id: id, status: "done", created_at: at(90), started_at: at(90), finished_at: at(90), result: { final: { output: text(id) } } }]
            : [],
        },
      };
    },
  };
  return api;
}

/** A topic asked for by its ID. */
function soloTopic(all: World, request: ApiRequest) {
  const id = /^\/topics\/([^/?]+)$/.exec(request.uri || "")?.[1];
  if (request.method.toUpperCase() !== "GET" || !id) return undefined;
  const w = all.others[request.endpoint || ""] || all;
  if (w.fail.has(`/topics/${id}`)) return { status: 502, body: { error: "agent is down" } };
  const found = w.hidden.has(decodeURIComponent(id)) ? null : [SOLO, ...w.topics].find((item) => item.id === decodeURIComponent(id));
  return found ? { body: found } : undefined;
}

export const SOLO_MODE = { "mistermorph.chatMode": "solo" };

/** The console with that agent, in Solo mode on Solo unless told otherwise, on a manual clock. */
export async function openSoloWork(all: World, options: ConsoleOptions = {}) {
  const opened = await openConsole({
    location: "/e/default/chat/_solo",
    clock: true,
    ...options,
    kv: { ...SOLO_MODE, ...(options.kv || {}) },
    api: { ...soloApi(all), ...(options.api || {}) },
    otherwise: (request) => soloTopic(all, request),
  });
  await settle(opened.app);
  return opened;
}
export const settle = (app: App, ms = 800) => app.clock!.runFor(ms);
/** A look at what the runtime says now, and what it brings. */
export const poll = (app: App) => app.clock!.runFor(6200);

export const historyOf = (app: App) =>
  app.host
    .calls()
    .filter((call) => call.name === "morph.history")
    .map((call) => call.data as { op: string; url: string });
export const lastURL = (app: App) => String(historyOf(app).at(-1)?.url || "");
