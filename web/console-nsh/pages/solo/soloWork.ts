// What Solo's dashboard and its two overview pages know of the agent's work: the topics (Solo's
// threads and the jobs' topics among them) and the jobs' runs, beside the shared activity
// (lib/topicActivity.ts). One copy and one poll for all of them, so a count, a preview and a full page
// never differ; what each lists is decided in lib/core/solo-overview.js.
//
// - Topics come from GET /topics, a page at a time: the first one again at each poll, the older ones as
//   the reader (or a short list) asks for them. A topic the activity or a run speaks of that is on no
//   page read so far is asked for by its ID, once, so an older thread that waits or a job at work is
//   never missing for being on a later page.
// - Pinned topics are those of them with the pinned tag, in the order GET /topics/layout has for the
//   topic list's pinned group. That is read once each time the dashboard comes.
// - Runs come from GET /todo/runs. A runtime without it leaves `cron_running` of the activity.
// - Everything here only reads: no topic, run or job is made, started or changed by being looked at.
//
// Answers are for the endpoint they were asked of (`generation`), and an answer asked for earlier never
// takes the place of one asked for later (`asOf`). A failed look keeps what is known and says so.
import { batch, cleanup, computed, effect, signal, untracked } from "nsh";
import { normalizeTopicID } from "../../lib/core/chat-task-history.js";
import { isCronTopicID, topicJobID } from "../../lib/core/chat-cron-topics.js";
import { runtimeApiFetchForEndpoint } from "../../lib/core/context.js";
import { peekResource, readResource, resourceKey } from "../../lib/core/resources.js";
import {
  groupSoloJobs,
  groupSoloThreads,
  isJobTopic,
  isPinnedTopic,
  soloJobRows,
  soloPinnedRows,
  soloThreadRows,
  unlistedTopicIDs,
} from "../../lib/core/solo-overview.js";
import { isSoloTopicID, topicStartedFromSolo } from "../../lib/core/solo.js";
import { normalizeFinishedTodoRuns, todoRunList, TODO_RUN_RUNNING } from "../../lib/core/todo-runs.js";
import { todoTopicID } from "../../lib/core/todo-topic.js";
import { EMPTY_TOPIC_LAYOUT, normalizeTopicLayout, orderGroupTopics } from "../../lib/core/topic-layout.js";
import { TOPIC_PAGE_LIMIT } from "../../lib/core/topic-metadata.js";
import { sameTopicTags } from "../../lib/core/topic-tags.js";
import { isDesktop, isVisible, onVisibilityChange } from "../../lib/platform";
import { authState } from "../../lib/stores/index.js";
import { topicActivity, topicActivityError, topicActivityLoaded, topicsEndpointRef, useTopicActivity } from "../../lib/topicActivity";
import { createOlderTopicPages } from "../chat/olderTopics";

const REFRESH_INTERVAL_MS = 5000;
/** A first page read this short ago (the chat page reads it too) is not read again. */
const PAGE_FRESH_MS = 4000;
/** A read of the pages that takes longer does not hold the next one back. */
const PAGE_WAIT_MS = 15000;
/** Every how many looks the older pages that were read are read again, to notice what was deleted. */
const FULL_EVERY = 6;
// Keep the topic records and activity in step on desktop, even after a stale window event.
const canRefreshWork = () => isDesktop() || isVisible();

/** A thread's row (or a pinned topic's): its topic and what it asks of the reader (lib/core/solo-overview.js `topicAttention`). */
export interface SoloThreadRow {
  id: string;
  topic: any;
  state: "" | "approval" | "answer" | "running" | "done" | "queued" | "pending";
}

/** A job's row (lib/core/solo-overview.js `soloJobRows`). */
export interface SoloJobRow {
  key: string;
  jobID: string;
  topicID: string;
  topic: any;
  state: "" | "running" | "queued";
  running: number;
  queued: number;
  runIDs: string[];
  startedAt: string;
  stopping: boolean;
  waiting: "" | "answer" | "approval";
  unread: boolean;
}

export type SoloThreadGroup = "waiting" | "working" | "other";
export type SoloJobGroup = "working" | "other";

interface Known {
  topic: any;
  asOf: number;
}

/** A list that shows all of a kind wants at least so many rows read. */
interface Demand {
  kind: "threads" | "jobs";
  rows: number;
}

const text = (value: unknown) => String(value ?? "").trim();
const message = (error: unknown) => text((error as Error)?.message) || "-";
const statusOf = (error: unknown) => Number((error as { status?: number })?.status) || 0;

/* ---------- what is known, of one endpoint ---------- */

let generation = 0;
let clock = 0;
const known = signal<Map<string, Known>>(new Map());
const cursor = signal("");
/** How many pages were read, from the first. */
let depth = 0;
const pagesLoaded = signal(false);
const pagesError = signal("");
let pageAt = 0;
let pageAsOf = 0;
/** The pages being read, and since when. */
let reading: { since: number; promise: Promise<void> } | null = null;
/** Whether the list read last (asked for at `pageAsOf`) leaves a topic out that it would have. */
let leftOut: (id: string, entry: Known) => boolean = () => false;
/** Which topics an answer said are not there any more, and when that was asked for. */
let removed = new Map<string, number>();
const runs = signal<any[]>([]);
let runsKey = "";
const finished = signal<Map<string, string>>(new Map());
const finishedByRun = signal<Map<string, { id: string; status: string }>>(new Map());
const runsLoaded = signal(false);
const runsError = signal("");
let runsAsOf = 0;
/** Counts the looks: what is asked for again at each one follows it. */
const look = signal(0);
/** Topics being asked for by their IDs, and those the last ask failed for. */
const lookingUp = signal<Set<string>>(new Set());
const lookupFailed = signal<Set<string>>(new Set());
/** Topics the runtime does not have, as it last said: by what was known of them then. */
let gone = new Map<string, string>();
/** At which look a topic was last asked for. */
let askedAt = new Map<string, number>();
/** Job names, for a run whose topic is not there yet. */
const jobTitles = signal<Map<string, string>>(new Map());
let titlesAsked = "";
/** How the topic list's groups are arranged, and the endpoint it was asked of ("" while it is to be asked for). */
const layout = signal<any>(EMPTY_TOPIC_LAYOUT);
let layoutOf = "";
const users = signal(0);
const demands = signal<(() => Demand | null)[]>([]);

const topics = computed(() => [...known().values()].map((entry) => entry.topic));

const older = createOlderTopicPages({
  cursor: () => untracked(cursor),
  blocked: () => !untracked(pagesLoaded) || untracked(topicsEndpointRef) === "",
  fetch: async (after) => {
    const asOf = ++clock;
    const data = await runtimeApiFetchForEndpoint(untracked(topicsEndpointRef), `/topics?limit=${TOPIC_PAGE_LIMIT}&cursor=${encodeURIComponent(after)}`);
    return { items: (Array.isArray(data?.items) ? data.items : []).map((topic: any) => ({ topic, asOf })), nextCursor: text(data?.next_cursor) };
  },
  land: (page) => {
    learn(page.items.map((item: Known) => item.topic), page.items[0]?.asOf ?? 0);
    depth += 1;
    // A cursor that stays the same would be read for ever.
    cursor.set(page.nextCursor === untracked(cursor) ? "" : page.nextCursor);
  },
  errorText: message,
});

function reset() {
  generation += 1;
  depth = 0;
  pageAt = 0;
  pageAsOf = 0;
  reading = null;
  removed = new Map();
  leftOut = () => false;
  runsAsOf = 0;
  runsKey = "";
  gone = new Map();
  askedAt = new Map();
  titlesAsked = "";
  layoutOf = "";
  older.reset();
  batch(() => {
    known.set(new Map());
    cursor.set("");
    pagesLoaded.set(false);
    pagesError.set("");
    runs.set([]);
    finished.set(new Map());
    finishedByRun.set(new Map());
    runsLoaded.set(false);
    runsError.set("");
    lookingUp.set(new Set());
    lookupFailed.set(new Set());
    jobTitles.set(new Map());
    layout.set(EMPTY_TOPIC_LAYOUT);
  });
}

const sameTopic = (a: any, b: any) =>
  a?.title === b?.title &&
  a?.updated_at === b?.updated_at &&
  a?.icon === b?.icon &&
  a?.job_id === b?.job_id &&
  a?.started_from === b?.started_from &&
  // (Tagging a topic is no update of it.)
  sameTopicTags(a?.tags, b?.tags);

/**
 * Takes the topics an answer asked for at `asOf` has. `drop`: which known topics that answer says are
 * not there any more. What was learnt from a later request stays as it is, and what a later one said
 * is gone does not come back.
 */
function learn(items: any[], asOf: number, drop: (id: string, entry: Known) => boolean = () => false) {
  const before = untracked(known);
  const next = new Map(before);
  let changed = false;
  for (const topic of items) {
    const id = normalizeTopicID(topic?.id);
    if (!id) continue;
    const had = next.get(id);
    if ((had && had.asOf > asOf) || (removed.get(id) ?? -1) > asOf) continue;
    if (asOf < pageAsOf && leftOut(id, { topic, asOf })) continue;
    removed.delete(id);
    gone.delete(id);
    if (had && sameTopic(had.topic, topic)) {
      had.asOf = asOf;
      continue;
    }
    next.set(id, { topic, asOf });
    changed = true;
  }
  for (const [id, entry] of before) {
    if (entry.asOf < asOf && drop(id, entry)) {
      next.delete(id);
      removed.set(id, asOf);
      changed = true;
    }
  }
  if (changed) known.set(next);
}

/** Which known topics a list of the newest ones (`items`, up to its end or with nothing after it) leaves out. */
function missingFrom(items: any[], complete: boolean) {
  const there = new Set(items.map((topic) => normalizeTopicID(topic?.id)));
  // Solo is put before the others on the first page, whatever its time.
  const last = items.filter((topic) => !isSoloTopicID(topic?.id)).at(-1);
  const end = Date.parse(last?.updated_at);
  return (id: string, entry: Known) => {
    if (there.has(id) || isSoloTopicID(id)) return false;
    return complete || (Number.isFinite(end) && Date.parse(entry.topic?.updated_at) > end);
  };
}

/** The first page of topics, read at `asOf`. */
function takeFirstPage(data: any, asOf: number) {
  if (asOf < pageAsOf || !Array.isArray(data?.items)) return;
  pageAsOf = asOf;
  pageAt = Date.now();
  const items = data.items as any[];
  const next = text(data.next_cursor);
  const listed = untracked(known);
  // So many new ones that none of the page was known: what was read before does not follow it.
  const follows = items.some((topic) => !isSoloTopicID(topic?.id) && listed.has(normalizeTopicID(topic?.id)));
  leftOut = missingFrom(items, next === "");
  batch(() => {
    learn(items, asOf, leftOut);
    if (depth <= 1 || !follows) {
      depth = 1;
      if (!untracked(older.loading)) cursor.set(next);
    }
    pagesLoaded.set(true);
    pagesError.set("");
    if (!untracked(older.loading) && depth <= 1) older.clearError();
  });
}

/**
 * The chat page reads the first page of topics as well (its own poll): `begin` as it asks, and what
 * that gives takes the answer, so it is not read twice.
 */
export function beginTopicsPage(endpointRef: string) {
  const gen = generation;
  const asOf = ++clock;
  return (data: unknown) => {
    if (gen !== generation || untracked(users) === 0 || endpointRef !== untracked(topicsEndpointRef)) return;
    takeFirstPage(data, asOf);
  };
}

async function readPages(ref: string, full: boolean, force = false) {
  // One at a time, unless it has not come for long.
  if (reading && Date.now() - reading.since < PAGE_WAIT_MS) {
    await reading.promise;
    return;
  }
  const gen = generation;
  const pages = full ? Math.max(1, depth) : 1;
  if (!force && !full && Date.now() - pageAt < PAGE_FRESH_MS) return;
  let resolveMine = () => {};
  const promise = new Promise<void>((resolve) => {
    resolveMine = resolve;
  });
  const mine = { since: Date.now(), promise };
  reading = mine;
  const asOf = ++clock;
  const here = () => gen === generation && untracked(users) > 0;
  try {
    const first = await runtimeApiFetchForEndpoint(ref, `/topics?limit=${TOPIC_PAGE_LIMIT}`);
    if (!here()) return;
    if (!full) {
      takeFirstPage(first, asOf);
      return;
    }
    const items: any[] = Array.isArray(first?.items) ? [...first.items] : [];
    let next = text(first?.next_cursor);
    let read = 1;
    for (; read < pages && next; read += 1) {
      const page = await runtimeApiFetchForEndpoint(ref, `/topics?limit=${TOPIC_PAGE_LIMIT}&cursor=${encodeURIComponent(next)}`);
      if (!here()) return;
      items.push(...(Array.isArray(page?.items) ? page.items : []));
      const after = text(page?.next_cursor);
      if (after === next) break;
      next = after;
    }
    const missing = missingFrom(items, next === "");
    if (asOf >= pageAsOf) {
      pageAsOf = asOf;
      leftOut = missing;
    }
    batch(() => {
      learn(items, asOf, missing);
      // Not under an older page on its way, which goes on from where the list ended.
      if (!untracked(older.loading) && depth <= read) {
        depth = read;
        cursor.set(next);
      }
      pageAt = Date.now();
      pagesLoaded.set(true);
      pagesError.set("");
    });
    // A thread, a pinned topic or a job's topic past the pages read, known by its ID: whether it is still there.
    for (const [id, entry] of untracked(known)) {
      if (entry.asOf < asOf && !untracked(lookingUp).has(id) && (topicStartedFromSolo(entry.topic) || isPinnedTopic(entry.topic) || isJobTopic(entry.topic))) void lookUp(id, ref);
    }
  } catch (error) {
    // Not over a page that was asked for later and came.
    if (here() && asOf > pageAsOf) pagesError.set(message(error));
  } finally {
    if (reading === mine) reading = null;
    resolveMine();
  }
}

async function readRuns(ref: string) {
  const gen = generation;
  const asOf = ++clock;
  const here = () => gen === generation && untracked(users) > 0 && asOf > runsAsOf;
  try {
    const data = await runtimeApiFetchForEndpoint(ref, "/todo/runs");
    if (!here()) return;
    runsAsOf = asOf;
    const list = todoRunList(data?.runs);
    const key = list.map((run: any) => `${run.jobID}:${run.state}:${run.runID}:${run.stopping ? 1 : 0}`).join("|");
    const ended = new Map<string, string>();
    const normalizedFinished = normalizeFinishedTodoRuns(data?.finished) as Map<string, { id: string; status: string }>;
    // Newest last: how a job's latest known run ended.
    for (const entry of normalizedFinished.values()) {
      if (entry.id) ended.set(entry.id, entry.status);
    }
    const endedKey = (map: Map<string, string>) => [...map].map(([id, status]) => `${id}:${status}`).join("|");
    const runEndedKey = (map: Map<string, { id: string; status: string }>) =>
      [...map].map(([runID, entry]) => `${runID}:${entry.id}:${entry.status}`).join("|");
    batch(() => {
      if (key !== runsKey) {
        runsKey = key;
        runs.set(list);
      }
      if (endedKey(ended) !== endedKey(untracked(finished))) finished.set(ended);
      if (runEndedKey(normalizedFinished) !== runEndedKey(untracked(finishedByRun))) finishedByRun.set(normalizedFinished);
      runsLoaded.set(true);
      runsError.set("");
    });
  } catch (error) {
    if (!here()) return;
    runsAsOf = asOf;
    if (statusOf(error) === 404) {
      // A runtime from before the route: what runs is what the activity counts.
      batch(() => {
        runsKey = "";
        runs.set([]);
        finished.set(new Map());
        finishedByRun.set(new Map());
        runsLoaded.set(true);
        runsError.set("");
      });
      return;
    }
    runsError.set(message(error));
  }
}

/**
 * How the topic list is arranged, in the order this device last had meanwhile. Asked for once: again
 * only after a look that failed, not where the runtime has none.
 */
async function readLayout(ref: string) {
  if (!ref || layoutOf === ref) return;
  layoutOf = ref;
  const gen = generation;
  const here = () => gen === generation && layoutOf === ref;
  // The chat page's own copy, which follows what is moved there.
  const key = resourceKey("chat", "topic-layout", ref);
  try {
    const last = peekResource(key) ?? (await readResource(key));
    if (!here()) return;
    if (last !== undefined) layout.set(normalizeTopicLayout(last));
    const data = await runtimeApiFetchForEndpoint(ref, "/topics/layout");
    if (here()) layout.set(normalizeTopicLayout(data));
  } catch (error) {
    if (!here()) return;
    if (statusOf(error) === 404) layout.set(EMPTY_TOPIC_LAYOUT);
    else layoutOf = "";
  }
}

/* ---------- topics by their IDs ---------- */

const signatureOf = (id: string) => {
  const item = untracked(topicActivity).get(id);
  return item ? `${item.status}:${item.running}:${item.pending}:${item.waiting || 0}:${item.cronRunning || 0}` : "";
};

/** The topics to ask for by ID: live (or new) in the activity, or a run's, and not known. */
const unlisted = computed(() => {
  if (users() === 0 || !pagesLoaded()) return [] as string[];
  const entries = known();
  const ids = new Set<string>(unlistedTopicIDs(topicActivity(), (id: string) => entries.has(id)) as string[]);
  const jobs = new Set(topics().filter(isJobTopic).map((topic) => topicJobID(topic) as string));
  for (const run of runs()) {
    if (run.state === TODO_RUN_RUNNING && !jobs.has(run.jobID)) ids.add(todoTopicID(run.jobID) as string);
  }
  return [...ids];
});

async function lookUp(id: string, ref: string) {
  const gen = generation;
  const asOf = ++clock;
  const signature = signatureOf(id);
  lookingUp.set(new Set([...untracked(lookingUp), id]));
  let failed = false;
  let topic: any = null;
  try {
    topic = await runtimeApiFetchForEndpoint(ref, `/topics/${encodeURIComponent(id)}`);
  } catch (error) {
    failed = statusOf(error) !== 404;
  }
  if (gen !== generation) return;
  batch(() => {
    const asking = new Set(untracked(lookingUp));
    asking.delete(id);
    lookingUp.set(asking);
    const failures = new Set(untracked(lookupFailed));
    if (failed) failures.add(id);
    else failures.delete(id);
    if (failures.size !== untracked(lookupFailed).size) lookupFailed.set(failures);
    if (failed) return;
    if (normalizeTopicID(topic?.id) === id) {
      learn([topic], asOf);
      return;
    }
    // Not there. A job's topic comes with its run, so it is asked for at the next look again.
    gone.set(id, isCronTopicID(id) ? `${untracked(look)}` : signature);
    // (Not over an answer asked for later that has it.)
    if ((removed.get(id) ?? -1) < asOf) removed.set(id, asOf);
    if (untracked(known).has(id)) learn([], asOf, (other) => other === id);
  });
}

effect(() => {
  const ids = unlisted();
  void look();
  const ref = topicsEndpointRef();
  untracked(() => {
    // Nothing to ask for any more: an earlier failure says nothing now.
    const failures = [...lookupFailed()].filter((id) => ids.includes(id));
    if (failures.length !== lookupFailed().size) lookupFailed.set(new Set(failures));
    if (!ref || !canRefreshWork()) return;
    for (const id of ids) {
      if (lookingUp().has(id)) continue;
      const was = gone.get(id);
      if (was !== undefined && was === (isCronTopicID(id) ? `${look()}` : signatureOf(id))) continue;
      // Once a look: one that failed waits for the next.
      if (askedAt.get(id) === look()) continue;
      askedAt.set(id, look());
      void lookUp(id, ref);
    }
  });
});

/* ---------- the rows ---------- */

const allThreads = computed(() => soloThreadRows(topics(), topicActivity()) as SoloThreadRow[]);
const pinned = computed(() => orderGroupTopics(soloPinnedRows(topics(), topicActivity()), layout().topic_order.pinned) as SoloThreadRow[]);
const allJobs = computed(() => soloJobRows(topics(), topicActivity(), runs()) as SoloJobRow[]);
/** Whether what a topic does is known, and with it which group it is in: without, it is no "other" one. */
export const soloThreadsPlaced = () => topicActivityLoaded();
export const soloJobsPlaced = () => topicActivityLoaded() && runsLoaded();
// While that is on its way the rest waits with it. Where it failed, the topics are there to open all the
// same, under the notice that says so, and are not counted.
const threadGroups = computed(() => {
  const groups = groupSoloThreads(allThreads()) as Record<SoloThreadGroup, SoloThreadRow[]>;
  return soloThreadsPlaced() || topicActivityError() ? groups : { ...groups, other: [] };
});
const jobGroups = computed(() => {
  const groups = groupSoloJobs(allJobs()) as Record<SoloJobGroup, SoloJobRow[]>;
  return soloJobsPlaced() || topicActivityError() || runsError() ? groups : { ...groups, other: [] };
});
/** A group's rows; "all": every topic of the kind. */
export const soloThreads = (group: SoloThreadGroup | "all") => (group === "all" ? allThreads() : threadGroups()[group]);
export const soloJobs = (group: SoloJobGroup | "all") => (group === "all" ? allJobs() : jobGroups()[group]);
/** The pinned topics among those read, in the topic list's order. */
export const soloPinned = () => pinned();
/** How a job's latest run the runtime still remembers ended: "done", "failed", "canceled", or "". */
export const soloJobEnded = (jobID: string) => finished().get(jobID) || "";
/** All finished TODO runs reported by GET /todo/runs, keyed by run ID -> { id (jobID), status }. */
export const soloFinishedRuns = () => finishedByRun();
/** A job's name, for a run whose topic is not there yet ("" while it is not known). */
export const soloJobTitle = (jobID: string) => jobTitles().get(jobID) || "";
/** Whether the topic a run would open is still being asked for. */
export const soloJobTopicPending = (jobID: string) => lookingUp().has(todoTopicID(jobID));

export const soloHasOlder = () => cursor() !== "";
export const soloLoadingOlder = () => older.loading();
export const soloOlderError = () => older.error();

/**
 * `unavailable`: the agent lists no topics here; `loading`: what it needs has not all come; `partial`:
 * all that was asked for came, and there are older topics nobody asked for; `ready` otherwise.
 */
export type SoloWorkStatus = "unavailable" | "loading" | "partial" | "ready";

const base = (): SoloWorkStatus => {
  if (topicsEndpointRef() === "") return "unavailable";
  return topicActivityLoaded() && pagesLoaded() ? "ready" : "loading";
};
/** The rest of a kind is what was read of the topic list: there may be more on its older pages. */
const rest = (): SoloWorkStatus => (!soloHasOlder() ? "ready" : soloLoadingOlder() ? "loading" : "partial");
/** Whether a group is known whole: one that shows no row is empty then, and not known yet before. */
export function soloThreadsStatus(group: SoloThreadGroup): SoloWorkStatus {
  const status = base();
  if (status !== "ready") return status;
  // One of the topics not read yet may belong here. (A job's is asked for again and again while it runs.)
  if (unlisted().some((id) => !isCronTopicID(id) && lookingUp().has(id))) return "loading";
  return group === "other" ? rest() : "ready";
}
export function soloJobsStatus(group: SoloJobGroup): SoloWorkStatus {
  const status = base();
  if (status !== "ready") return status;
  if (!runsLoaded()) return "loading";
  return group === "other" ? rest() : "ready";
}
/** (An older page on its way says nothing of those read.) */
export function soloPinnedStatus(): SoloWorkStatus {
  const status = base();
  return status === "ready" && soloHasOlder() ? "partial" : status;
}
/** Why the threads (or the jobs) may not be as they are now: the last look failed ("" when it did not). */
export const soloThreadsError = () => topicActivityError() || pagesError() || (lookupFailed().size > 0 ? "-" : "");
export const soloPinnedError = () => topicActivityError() || pagesError();
export const soloJobsError = () => runsError() || topicActivityError() || pagesError();

/* ---------- following it ---------- */

async function refresh(full: boolean, force = false) {
  const ref = untracked(topicsEndpointRef);
  if (!ref || untracked(users) === 0 || !canRefreshWork()) return;
  look.update((count) => count + 1);
  await Promise.all([readPages(ref, full, force), readRuns(ref)]);
}

/** Triggers or awaits an immediate Solo topics + runs snapshot refresh on return to Solo. */
export async function refreshSoloWorkNow() {
  await refresh(false, true);
}

const following = computed(() => users() > 0);
/** Whether at least one mounted view (`SoloDashboard` or Solo overview page) is actively polling `useSoloWork`. */
export const soloWorkActive = () => following();
let boundRef = "";
effect(() => {
  const ref = topicsEndpointRef();
  untracked(() => {
    if (ref === boundRef) return;
    boundRef = ref;
    reset();
    void refresh(true);
  });
});
effect(() => {
  if (!authState.token) untracked(reset);
});
effect(() => {
  const ref = topicsEndpointRef();
  if (!following() || !ref) return;
  let looks = 0;
  const timer = setInterval(() => {
    looks += 1;
    void refresh(looks % FULL_EVERY === 0);
  }, REFRESH_INTERVAL_MS);
  cleanup(() => clearInterval(timer));
});
onVisibilityChange(() => {
  if (canRefreshWork()) void refresh(false);
});

// A run whose topic is not there yet is named by its job. Read once for each such job.
effect(() => {
  if (!following()) return;
  const named = jobTitles();
  const wanted = soloJobs("working")
    .filter((row) => !row.topic && !named.has(row.jobID))
    .map((row) => row.jobID)
    .sort()
    .join("|");
  const ref = topicsEndpointRef();
  untracked(() => {
    if (!wanted || !ref || wanted === titlesAsked) return;
    titlesAsked = wanted;
    const gen = generation;
    void (runtimeApiFetchForEndpoint(ref, "/todo/tasks") as Promise<any>).then(
      (data) => {
        if (gen !== generation) return;
        const next = new Map(untracked(jobTitles));
        for (const task of Array.isArray(data?.tasks) ? data.tasks : []) {
          if (text(task?.id) && text(task?.title)) next.set(text(task.id), text(task.title));
        }
        jobTitles.set(next);
      },
      () => {
        // The row says it is a job; its topic brings the name.
        if (gen === generation) titlesAsked = "";
      },
    );
  });
});

// Lists that show all of a kind read older pages until they have what they ask for, or there is no more.
// A page that failed is tried again at the next look.
let demandLook = -1;
effect(() => {
  const at = look();
  if (!following() || older.loading() || !soloHasOlder() || !pagesLoaded()) return;
  const short = demands().some((demand) => {
    const want = demand();
    if (!want) return false;
    return (want.kind === "threads" ? soloThreads("all").length : soloJobs("all").length) < want.rows;
  });
  const failed = older.error() !== "";
  untracked(() => {
    if (!short || (failed && demandLook === at)) return;
    demandLook = at;
    void older.load();
  });
});

/** What a list's "load older" row looks for. */
export type SoloOlderKind = "threads" | "jobs";

/**
 * Loads older topics until `rows` more of the kind are there, or there are no more: for a list's own
 * "load older" row. One page at a time, and none after one that failed.
 */
export async function loadOlderSolo(kind: SoloOlderKind, rows = 10) {
  const count = () => untracked(() => (kind === "threads" ? soloThreads("all").length : soloJobs("all").length));
  const gen = generation;
  const start = count();
  while (gen === generation && untracked(users) > 0 && untracked(soloHasOlder) && count() - start < rows) {
    if (!(await older.load())) return;
  }
}

/** Keeps what is known of Solo's work up to date while the calling component lives; `demand`: see `Demand`. */
export function useSoloWork(demand: () => Demand | null = () => null) {
  useTopicActivity();
  users.set(untracked(users) + 1);
  demands.set([...untracked(demands), demand]);
  cleanup(() => {
    demands.set(untracked(demands).filter((item) => item !== demand));
    users.set(untracked(users) - 1);
    if (untracked(users) > 0) return;
    // What ran when nobody looked is not known to run at the next visit. The topics stay.
    runsKey = "";
    runs.set([]);
    finished.set(new Map());
    finishedByRun.set(new Map());
    runsLoaded.set(false);
    runsError.set("");
  });
  effect(() => {
    untracked(() => void refresh(true));
  });
}

/** Keeps the pinned topics in the topic list's order while the calling component lives (beside `useSoloWork`). */
export function useSoloPinnedOrder() {
  // They may have been moved since an earlier visit.
  layoutOf = "";
  effect(() => {
    void look();
    const ref = topicsEndpointRef();
    untracked(() => void readLayout(ref));
  });
}
