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
  /** Topics the runtime gives by their IDs, on no page. */
  byID: any[];
  /** Solo is put first by itself. */
  topics: any[];
  /** The most topics a page has, whatever is asked for. */
  pageSize: number;
  activity: any[];
  /** The runtime's time as its activity says it (left out: an earlier runtime, which does not). */
  now?: string;
  runs: any[];
  finished: any[];
  tasks: any[];
  /** What fails now, by its path ("/topics", "/topics/activity", "/todo/runs", "/topics/<id>"). */
  fail: Set<string>;
  /** What is slow now: answered as it was when asked for, this many milliseconds later. */
  slow: Map<string, number>;
  /** Topics the runtime has but does not give by ID yet. */
  hidden: Set<string>;
  /** For an agent: another world (by its endpoint). */
  others: Record<string, World>;
}

export function world(partial: Partial<World> = {}): World {
  return { byID: [], topics: [], pageSize: 100, activity: [], runs: [], finished: [], tasks: [], fail: new Set(), slow: new Map(), hidden: new Set(), others: {}, ...partial };
}

const text = (id: string) => (id === "_solo" ? "Solo answers here." : `Conversation of ${id}.`);

/** How late an answer comes, once: the next one asked for is on time. */
function late(w: World, path: string) {
  const delay = w.slow.get(path);
  w.slow.delete(path);
  return delay === undefined ? {} : { delay };
}

export function soloApi(all: World): Record<string, ApiHandler> {
  const of = (request: ApiRequest) => all.others[request.endpoint || ""] || all;
  const failing = (request: ApiRequest, path: string) => (of(request).fail.has(path) ? { status: 502, body: { error: "agent is down" }, ...late(of(request), path) } : null);
  const sorted = (w: World) => [...w.topics].sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at));
  const api: Record<string, ApiHandler> = {
    "GET /proxy:/topics": (request) => {
      const failed = failing(request, "/topics");
      if (failed) return failed;
      const w = of(request);
      const asked = new URLSearchParams((request.uri || "").split("?")[1] || "");
      const from = Number(asked.get("cursor") || 0);
      const size = Math.min(w.pageSize, Number(asked.get("limit") || w.pageSize));
      const list = sorted(w);
      const items = list.slice(from, from + size);
      return { body: { items: from === 0 ? [SOLO, ...items] : items, next_cursor: from + size < list.length ? String(from + size) : "" }, ...late(w, "/topics") };
    },
    "GET /proxy:/topics/activity": (request) =>
      failing(request, "/topics/activity") ?? { body: { now: of(request).now, topics: of(request).activity }, ...late(of(request), "/topics/activity") },
    "GET /proxy:/todo/runs": (request) =>
      failing(request, "/todo/runs") ?? { body: { runs: of(request).runs, finished: of(request).finished }, ...late(of(request), "/todo/runs") },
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
  const found = w.hidden.has(decodeURIComponent(id)) ? null : [SOLO, ...w.topics, ...w.byID].find((item) => item.id === decodeURIComponent(id));
  const when = late(w, `/topics/${id}`);
  return found ? { body: found, ...when } : "delay" in when ? { status: 404, body: { error: "not found" }, ...when } : undefined;
}

export const SOLO_MODE = { "mistermorph.chatMode": "solo" };

/**
 * A browser tab's history as the console writes it: the entries, where the tab is, and its buttons. A
 * button's step is told to the page (`morph.pop`), as the page's own step back is.
 */
export function tabHistory(location: string) {
  const entries = [location];
  let index = 0;
  let app: App | null = null;
  let stepping: Promise<unknown> = Promise.resolve();
  let steps = 0;
  const go = async (by: number) => {
    if (!entries[index + by]) return false;
    index += by;
    await app!.host.send("morph.pop", { location: entries[index] });
    return true;
  };
  return {
    attach: (opened: App) => {
      app = opened;
    },
    entries: () => [...entries],
    here: () => entries[index],
    /** How many steps back the page took of its own. */
    steps: () => steps,
    /** The last of them has come. (It takes real time; the page's clock is the test's.) */
    idle: () => stepping,
    back: () => go(-1),
    forward: () => go(1),
    host: {
      "morph.history": ({ op, url }: any) => {
        if (entries[index] === url) return null;
        if (op === "push") entries.splice(++index, entries.length, url);
        else entries[index] = url;
        return null;
      },
      "morph.history.back": () => {
        steps += 1;
        stepping = go(-1);
        return null;
      },
    },
  };
}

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

const THREAD_GROUPS = ["waiting", "working", "other"];
/** Opens the dashboard's shut groups of threads (a group is shut at first, but the one that waits and the one at work with a thread in it). */
export async function openGroups(app: App, ids = THREAD_GROUPS) {
  for (const id of ids) {
    await app.waitFor(`id:solo-group-${id}`);
    if (app.count(`id:solo-group-${id}-panel`) > 0) continue;
    await app.press(`id:solo-group-${id}`);
    await app.waitFor(`id:solo-group-${id}-panel`);
  }
}

export const historyOf = (app: App) =>
  app.host
    .calls()
    .filter((call) => call.name === "morph.history")
    .map((call) => call.data as { op: string; url: string });
export const lastURL = (app: App) => String(historyOf(app).at(-1)?.url || "");
