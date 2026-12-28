// Runtime activity and session-only acknowledgements are kept separate from task history.
export const TOPIC_ACTIVITY_RUNNING = "running";
export const TOPIC_ACTIVITY_PENDING = "pending";
// A running task waits for the person's answer to a question it asked (ask_user).
export const TOPIC_ACTIVITY_WAITING = "waiting";
export const TOPIC_ACTIVITY_DONE = "done";

function knownCount(value) {
  return typeof value === "number" && Number.isFinite(value) && value >= 0;
}

export function normalizeTopicActivity(raw) {
  const activity = new Map();
  if (!Array.isArray(raw)) return activity;
  for (const item of raw) {
    const id = typeof item?.id === "string" ? item.id.trim() : "";
    const status = item?.status;
    if (!id || !["", TOPIC_ACTIVITY_RUNNING, TOPIC_ACTIVITY_PENDING, TOPIC_ACTIVITY_WAITING].includes(status)) continue;
    const latestOutcome = item?.latest_outcome === "done" || item?.latest_outcome === "error" ? item.latest_outcome : undefined;
    activity.set(id, {
      status,
      running: Math.max(0, Number(item.running) || 0),
      // How much of `running` has not started, and how much of `pending` is an approval to decide. An
      // earlier runtime sends neither: they are then not known, which is not the same as none.
      ...(knownCount(item.queued) ? { queued: Math.floor(item.queued) } : {}),
      ...(knownCount(item.approvals) ? { approvals: Math.floor(item.approvals) } : {}),
      pending: Math.max(0, Number(item.pending) || 0),
      waiting: Math.max(0, Math.floor(Number(item.waiting) || 0)),
      // TODO items' runs running now, from their schedule or Run now; the server counts them apart
      // from queued ones.
      cronRunning: Math.max(0, Math.floor(Number(item.cron_running) || 0)),
      ...(latestOutcome ? { latestOutcome } : {}),
    });
  }
  return activity;
}

export function topicActivitySignature(activity) {
  return [...activity.entries()]
    .map(([id, item]) => `${id}:${item.status}:${item.running}:${item.pending}:${item.waiting || 0}:${item.cronRunning || 0}${item.queued === undefined ? "" : `:q${item.queued}`}${item.approvals === undefined ? "" : `:a${item.approvals}`}`)
    .sort()
    .join("|");
}

export function rawTopicActivitySignature(activity) {
  return [...activity.entries()]
    .map(([id, item]) => `${id}:${item.status}:${item.running}:${item.pending}:${item.waiting || 0}:${item.cronRunning || 0}:${item.latestOutcome || ""}${item.queued === undefined ? "" : `:q${item.queued}`}${item.approvals === undefined ? "" : `:a${item.approvals}`}`)
    .sort()
    .join("|");
}

/**
 * Maps a raw `/topics/activity` entry (and optional topic-list existence flag) to a Canvas
 * `watch` session status (`"running" | "waiting" | "done" | "error" | "idle" | ""`).
 */
export function canvasTopicSessionStatus(entry, exists = false) {
  if (entry?.status === TOPIC_ACTIVITY_RUNNING) return "running";
  if (entry?.status === TOPIC_ACTIVITY_PENDING || entry?.status === TOPIC_ACTIVITY_WAITING) return "waiting";
  if (entry?.latestOutcome === "done" || entry?.latestOutcome === "error") return entry.latestOutcome;
  if (entry || exists) return "idle";
  return "";
}

// The TODO runs running now across every topic in the activity, listed in the sidebar or not.
export function cronRunningCount(activity) {
  let count = 0;
  for (const item of activity?.values?.() || []) count += Math.max(0, Number(item?.cronRunning) || 0);
  return count;
}

// Selecting a topic is not showing it, for example while the mobile sidebar is open.
export function shownConversationTopic({ topicID, viewActive, showChatPane, creatingTopic }) {
  return viewActive && showChatPane && !creatingTopic ? topicID : "";
}

// Where the history before the first look ends, by the runtime's clock: the time there when the look
// was asked for, so a reply that finished while the answer was on its way is after it. An earlier
// runtime does not say its time: the newest completion it reports stands in, and none of them is new.
function firstLookAt(raw, serverNow, elapsed) {
  const answeredAt = Date.parse(serverNow);
  if (Number.isFinite(answeredAt)) return answeredAt - elapsed;
  let newest = -Infinity;
  for (const item of raw) {
    const at = Date.parse(item?.latest_done_at);
    if (at > newest) newest = at;
  }
  return newest;
}

// `now` is this device's clock, which may be behind or ahead of the runtime's. It only measures how
// long a request took, and is never compared with a completion's time.
export function createTopicActivityTracker(now = Date.now) {
  let endpoint = "";
  let request = 0;
  let requestedAt = 0;
  let baselineAt;
  let activity = new Map();
  const completions = new Map();
  // Replies shown in history but not yet reported by activity, by topic and task ID.
  const readAhead = new Map();
  const unread = new Set();
  return {
    setEndpoint(next) {
      if (endpoint === next) return;
      endpoint = next;
      request++;
      baselineAt = undefined;
      activity = new Map();
      completions.clear();
      readAhead.clear();
      unread.clear();
    },
    // Also invalidates outstanding requests when the view is unmounted.
    beginRequest() {
      requestedAt = now();
      return ++request;
    },
    isLatest(token) { return token === request; },
    // How long ago the latest request was made, in milliseconds: read it when the answer comes.
    elapsed() { return Math.max(0, now() - requestedAt); },
    // True when the answer was taken (false: an older request's, or not a list). `serverNow` is the
    // runtime's time in the answer ("" when it sent none) and `elapsed` how long the answer took.
    apply(token, raw, viewedTopicID = "", { serverNow = "", elapsed = 0 } = {}) {
      if (token !== request || !Array.isArray(raw)) return false;
      baselineAt ??= firstLookAt(raw, serverNow, elapsed);
      activity = normalizeTopicActivity(raw);
      for (const item of raw) {
        const id = typeof item?.id === "string" ? item.id.trim() : "";
        if (!activity.has(id)) continue;
        const taskID = typeof item.latest_done_task_id === "string" ? item.latest_done_task_id.trim() : "";
        const at = Date.parse(item.latest_done_at);
        const previous = completions.get(id);
        // A thread can start and finish between polls. The history before our first look
        // is the baseline, not everything a previously unknown thread has done.
        const completion = previous ?? { at: -Infinity, taskID: "", seen: new Set() };
        if (!previous) completions.set(id, completion);
        if (!taskID || !Number.isFinite(at) || completion.seen.has(taskID)) continue;
        completion.seen.add(taskID);
        const read = readAhead.get(id);
        const wasRead = read?.delete(taskID);
        if (read?.size === 0) readAhead.delete(id);
        // Retention or deletion may expose an older successful task again.
        if (at < completion.at) continue;
        completion.at = at;
        completion.taskID = taskID;
        if (wasRead) unread.delete(id);
        else if (previous || at > baselineAt) unread.add(id);
      }
      if (viewedTopicID) unread.delete(viewedTopicID);
      return true;
    },
    acknowledge(topicID) { unread.delete(topicID); },
    // The conversation can show a reply before activity reports it. Remember the exact task IDs,
    // not the whole topic: a different reply can still make it unread after the reader leaves.
    acknowledgeCompletions(topicID, taskIDs) {
      const completion = completions.get(topicID);
      for (const taskID of taskIDs) {
        if (!taskID) continue;
        if (completion?.taskID === taskID) unread.delete(topicID);
        if (completion?.seen.has(taskID)) continue;
        let read = readAhead.get(topicID);
        if (!read) readAhead.set(topicID, (read = new Set()));
        read.add(taskID);
      }
    },
    snapshot() {
      const result = new Map([...activity].filter(([, item]) => item.status));
      for (const id of unread) {
        if (!result.has(id)) result.set(id, { status: TOPIC_ACTIVITY_DONE, running: 0, pending: 0, waiting: 0, cronRunning: 0 });
      }
      return result;
    },
    entries() {
      return new Map(activity);
    },
  };
}
