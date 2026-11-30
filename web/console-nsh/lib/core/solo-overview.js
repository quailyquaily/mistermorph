// What Solo's dashboard and its two overview pages list: the work threads Solo started, by what they
// ask of the reader, and the topics of the TODO (cron) jobs, by what their runs do now. Pure: the
// dashboard and the pages read the same answers (lib/soloWork.ts), so they cannot disagree.
//
// The facts are the runtime's own:
//   - GET /topics/activity, as the shared tracker keeps it (topic-activity.js): what a topic's tasks do
//     now, and `done` while a completion after the topic's baseline has not been viewed. The tracker
//     shows `done` only where nothing is unfinished, so a run under way is never under a stale mark;
//   - GET /todo/runs: each job's executions, running or queued;
//   - GET /topics and GET /topics/<id>: the topics, with `started_from` and `job_id`.
//
// A topic that is none of these is not guessed at: no question is read from words, and no run from a
// schedule or a past one.
import { isCronTopicID, topicJobID } from "./chat-cron-topics.js";
import { normalizeTopicID } from "./chat-task-history.js";
import { topicStartedFromSolo } from "./solo.js";
import { TODO_RUN_QUEUED, TODO_RUN_RUNNING } from "./todo-runs.js";
import { TOPIC_ACTIVITY_DONE, TOPIC_ACTIVITY_RUNNING, TOPIC_ACTIVITY_WAITING } from "./topic-activity.js";

/** The three selections of Solo's threads, in their order. They overlap: All holds every thread. */
export const SOLO_FILTER_WAITING = "waiting";
export const SOLO_FILTER_WORKING = "working";
export const SOLO_FILTER_ALL = "all";
export const SOLO_THREAD_FILTERS = [SOLO_FILTER_WAITING, SOLO_FILTER_WORKING, SOLO_FILTER_ALL];
/** The two selections of the job topics' page. */
export const SOLO_JOB_FILTERS = [SOLO_FILTER_WORKING, SOLO_FILTER_ALL];
/** How many rows a section of the dashboard shows. */
export const SOLO_PREVIEW_ROWS = 5;

// The system's own awareness conversation (heartbeats): not a job's topic, whatever runs in it.
const AWARENESS_TOPIC_ID = "_awareness";

/** The thread selection a value names, or the first ("waiting"). */
export function soloThreadFilter(value) {
  const id = String(value || "").trim();
  return SOLO_THREAD_FILTERS.includes(id) ? id : SOLO_FILTER_WAITING;
}

/** The job selection a value names, or the first ("working"). */
export function soloJobFilter(value) {
  const id = String(value || "").trim();
  return SOLO_JOB_FILTERS.includes(id) ? id : SOLO_FILTER_WORKING;
}

/**
 * What a topic asks of the reader, from its entry in the shared activity (undefined: nothing
 * unfinished and nothing new):
 *
 * - `approval`: a task waits for an approval the person can decide. A pending task counts only with
 *   that evidence (`approvals`); a runtime from before the count says `pending` for approvals alone;
 * - `answer`: a running task waits for the answer to its question (ask_user);
 * - `running`: a task executes now. A queued one does not (`queued`, not known from an earlier runtime);
 * - `done`: a completion that has not been viewed, with nothing unfinished;
 * - `queued`, `pending`: unfinished, but neither running nor for the person;
 * - "": none of these.
 *
 * In this order: the person's turn first, as the runtime's own aggregation has it.
 */
export function topicAttention(item) {
  if (!item) return "";
  const running = Math.max(0, Number(item.running) || 0);
  const pending = Math.max(0, Number(item.pending) || 0);
  if ((item.approvals ?? pending) > 0) return "approval";
  if (Number(item.waiting) > 0 || item.status === TOPIC_ACTIVITY_WAITING) return "answer";
  const executing = item.queued === undefined ? running > 0 || item.status === TOPIC_ACTIVITY_RUNNING : running > item.queued;
  if (executing) return "running";
  if (item.status === TOPIC_ACTIVITY_DONE) return "done";
  if ((item.queued ?? 0) > 0) return "queued";
  return pending > 0 ? "pending" : "";
}

/** Whether a topic in this state is the person's to look at. */
export function attentionWaits(state) {
  return state === "approval" || state === "answer" || state === "done";
}

/** Whether a topic in this state is at work. */
export function attentionWorks(state) {
  return state === "running";
}

/** Whether a thread in this state belongs to a selection. */
export function attentionInFilter(state, filter) {
  if (filter === SOLO_FILTER_ALL) return true;
  return filter === SOLO_FILTER_WORKING ? attentionWorks(state) : attentionWaits(state);
}

function updatedAt(topic) {
  const at = Date.parse(topic?.updated_at);
  return Number.isFinite(at) ? at : -Infinity;
}

/** Latest update first; topics updated at the same time keep one order, by their IDs. */
export function compareTopicsByUpdate(a, b) {
  const left = updatedAt(a);
  const right = updatedAt(b);
  if (left !== right) return right > left ? 1 : -1;
  const idA = normalizeTopicID(a?.id);
  const idB = normalizeTopicID(b?.id);
  return idA < idB ? -1 : idA > idB ? 1 : 0;
}

/**
 * Solo's work threads among `topics` in a selection, each topic once: [{ id, topic, state }], latest
 * update first. Only what Solo started: not Solo itself, not ordinary, channel, agent or job topics.
 */
export function soloThreadRows(topics, activity, filter) {
  const rows = new Map();
  for (const topic of topics || []) {
    const id = normalizeTopicID(topic?.id);
    if (!id || rows.has(id) || !topicStartedFromSolo(topic) || topicJobID(topic) !== "") continue;
    const state = topicAttention(activity?.get?.(id));
    if (attentionInFilter(state, filter)) rows.set(id, { id, topic, state });
  }
  return [...rows.values()].sort((a, b) => compareTopicsByUpdate(a.topic, b.topic));
}

/** Whether a topic holds a job's runs. The awareness conversation is none, even were it to name a job. */
export function isJobTopic(topic) {
  return topicJobID(topic) !== "" && normalizeTopicID(topic?.id) !== AWARENESS_TOPIC_ID;
}

/**
 * The job topics' rows: [{ key, jobID, topicID, topic, state, running, queued, runIDs, stopping,
 * waiting, unread }], one per job. A job's ID, its topic's and each run's are three things: rows are joined
 * by the topic's `job_id` (an earlier agent's `_cron_<job id>`), never by a title or a run.
 *
 * `state` is `running` while an execution is running, by /todo/runs or by the topic's `cron_running`
 * (a stop that was taken included, until the runtime lets the run go), else `queued`, else "".
 * `running` counts the executions: the runs listed, or what the topic counts where that is more.
 * `waiting` is "answer" or "approval" while one of them waits for the person.
 *
 * Working holds the running ones, also a run whose topic is not there yet (`topicID` ""): it is live,
 * and has nowhere to go. All adds every known job topic, its job defined or not; a job that never ran
 * has no topic and is not listed.
 */
export function soloJobRows(topics, activity, runs, filter) {
  const byJob = new Map();
  const jobs = [...(topics || [])].filter(isJobTopic).sort(compareTopicsByUpdate);
  for (const topic of jobs) {
    const jobID = topicJobID(topic);
    // Two topics naming one job (never seen): the one updated last is the job's.
    if (!byJob.has(jobID)) byJob.set(jobID, topic);
  }
  const runsOf = new Map();
  for (const run of runs || []) {
    if (!run?.jobID) continue;
    if (!runsOf.has(run.jobID)) runsOf.set(run.jobID, []);
    runsOf.get(run.jobID).push(run);
  }
  // A job's topic with a run under way that was not read yet: the job is in its ID.
  const unread = new Map();
  for (const [id, item] of activity?.entries?.() || []) {
    if (!(Number(item?.cronRunning) > 0) || !isCronTopicID(id)) continue;
    const jobID = topicJobID({ id });
    if (jobID && !byJob.has(jobID)) unread.set(jobID, item);
  }
  const rows = [];
  for (const jobID of new Set([...byJob.keys(), ...runsOf.keys(), ...unread.keys()])) {
    const topic = byJob.get(jobID) || null;
    const topicID = normalizeTopicID(topic?.id);
    const live = runsOf.get(jobID) || [];
    const listed = live.filter((run) => run.state === TODO_RUN_RUNNING);
    const queued = live.filter((run) => run.state === TODO_RUN_QUEUED);
    const item = topicID ? activity?.get?.(topicID) : unread.get(jobID);
    const running = Math.max(listed.length, Number(item?.cronRunning) || 0);
    const state = running > 0 ? "running" : queued.length > 0 ? "queued" : "";
    if (filter === SOLO_FILTER_ALL ? !topic && running === 0 : running === 0) continue;
    const attention = topicAttention(item);
    rows.push({
      key: jobID,
      jobID,
      topicID,
      topic,
      state,
      running,
      queued: queued.length,
      runIDs: listed.map((run) => run.runID).filter(Boolean),
      startedAt: listed.map((run) => run.startedAt).filter(Boolean).sort().at(-1) || "",
      stopping: listed.length > 0 && listed.every((run) => run.stopping),
      waiting: attention === "answer" || attention === "approval" ? attention : "",
      // A completion that has not been viewed, with nothing unfinished.
      unread: attention === "done",
    });
  }
  // A run with no topic yet is the newest thing there is; then the topics, latest update first.
  return rows.sort((a, b) => {
    if (!a.topic !== !b.topic) return a.topic ? 1 : -1;
    if (!a.topic) return a.startedAt !== b.startedAt ? (b.startedAt > a.startedAt ? 1 : -1) : a.jobID < b.jobID ? -1 : 1;
    return compareTopicsByUpdate(a.topic, b.topic);
  });
}

/**
 * The topics the activity speaks of that are not known yet and may be listed: the IDs to ask the
 * runtime for, so an older thread that waits or works, or a job's topic, is never left out for being
 * past the first page of topics. `known` says whether a topic's ID is known.
 */
export function unlistedTopicIDs(activity, known) {
  const ids = new Set();
  for (const [id, item] of activity?.entries?.() || []) {
    if (id === "_solo" || id === AWARENESS_TOPIC_ID || id === "default" || id.startsWith("_agentlink_")) continue;
    const cron = Number(item?.cronRunning) > 0;
    if ((cron || topicAttention(item) !== "") && !known(id)) ids.add(id);
  }
  return [...ids];
}
