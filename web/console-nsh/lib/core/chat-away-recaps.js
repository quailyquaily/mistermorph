// Away recaps in Console conversations (FT369): pure helpers for normalizing recaps from
// GET/POST /topics/{topic_id}/recaps, splicing synthetic `recap:<id>` rows immediately after the
// matching task row without mutating history caches or row IDs, and deciding whether a loaded
// topic's state is streaming/running vs settled/blocked or trivial (1-turn tool-less).
import { isCommandMessage } from "./chat-message-edit.js";
import { isQuietRunItem } from "./chat-quiet-runs.js";
import { taskWaitingForAnswer } from "./chat-task-history.js";

export const AWAY_RECAP_ROLE = "recap";
export const AWAY_RECAP_POST_THROTTLE_MS = 60_000;
export const DEFAULT_AWAY_RECAP_QUIET_MINUTES = 5;
export const MIN_AWAY_RECAP_QUIET_MINUTES = 1;
export const MAX_AWAY_RECAP_QUIET_MINUTES = 1440;

function text(value) {
  return String(value ?? "").trim();
}

export function clampAwayRecapQuietMinutes(raw) {
  const num = Number(raw);
  if (!Number.isFinite(num)) return DEFAULT_AWAY_RECAP_QUIET_MINUTES;
  const n = Math.trunc(num);
  if (n < MIN_AWAY_RECAP_QUIET_MINUTES) return MIN_AWAY_RECAP_QUIET_MINUTES;
  if (n > MAX_AWAY_RECAP_QUIET_MINUTES) return MAX_AWAY_RECAP_QUIET_MINUTES;
  return n;
}

export function isAwayRecapItem(item) {
  return text(item?.role).toLowerCase() === AWAY_RECAP_ROLE;
}

export function normalizeTopicRecaps(raw) {
  if (!Array.isArray(raw)) return [];
  const out = [];
  const seen = new Set();
  for (const entry of raw) {
    const id = text(entry?.id);
    const afterTaskID = text(entry?.after_task_id || entry?.afterTaskId);
    const recap = text(entry?.recap);
    if (!id || !afterTaskID || !recap || seen.has(id)) continue;
    seen.add(id);
    out.push({
      id,
      topic_id: text(entry?.topic_id || entry?.topicID),
      after_task_id: afterTaskID,
      ask: text(entry?.ask),
      recap,
      model: text(entry?.model),
      created_at: text(entry?.created_at || entry?.createdAt),
    });
  }
  return out;
}

function rowTaskID(item) {
  if (!item || isAwayRecapItem(item)) return "";
  const direct = text(item.taskId);
  if (direct) return direct;
  const id = text(item.id);
  if (id.endsWith(":agent")) return id.slice(0, -":agent".length);
  if (id.endsWith(":user")) return id.slice(0, -":user".length);
  return "";
}

/**
 * Splices synthetic `{ id: "recap:" + recap.id, role: "recap", ... }` rows immediately after the
 * last row matching `recap.after_task_id` — ONLY when that task row is present in `items`.
 * Never mutates `items` or any element inside `items`.
 */
export function spliceTopicRecaps(items, recaps) {
  const list = Array.isArray(items) ? items : [];
  const validRecaps = Array.isArray(recaps) ? recaps : [];
  if (list.length === 0 || validRecaps.length === 0) return list;

  // Map each task ID in list to the index of its final row in timeline order.
  const lastRowByTaskID = new Map();
  for (let i = 0; i < list.length; i += 1) {
    const taskID = rowTaskID(list[i]);
    if (taskID) lastRowByTaskID.set(taskID, i);
  }
  if (lastRowByTaskID.size === 0) return list;

  const afterIndex = new Map();
  for (const recap of validRecaps) {
    const afterTaskID = text(recap?.after_task_id);
    const id = text(recap?.id);
    const recapText = text(recap?.recap);
    if (!id || !afterTaskID || !recapText) continue;
    const idx = lastRowByTaskID.get(afterTaskID);
    if (idx === undefined) continue;
    let bucket = afterIndex.get(idx);
    if (!bucket) {
      bucket = [];
      afterIndex.set(idx, bucket);
    }
    bucket.push({
      id: `recap:${id}`,
      role: AWAY_RECAP_ROLE,
      recapId: id,
      topicID: text(recap?.topic_id),
      afterTaskId: afterTaskID,
      ask: text(recap?.ask),
      text: recapText,
      model: text(recap?.model),
      createdAt: text(recap?.created_at),
    });
  }
  if (afterIndex.size === 0) return list;

  const out = [];
  for (let i = 0; i < list.length; i += 1) {
    out.push(list[i]);
    const inserted = afterIndex.get(i);
    if (inserted) out.push(...inserted);
  }
  return out;
}

function normalizeStatus(raw) {
  const s = text(raw).toLowerCase();
  return ["queued", "running", "pending", "done", "failed", "canceled"].includes(s) ? s : "queued";
}

function agentItemBlocked(item) {
  const status = normalizeStatus(item?.status);
  if (status === "pending") return true;
  if (status !== "running") return false;
  if (taskWaitingForAnswer(item)) return true;
  const questions = Array.isArray(item?.questions) ? item.questions : [];
  if (questions.some((q) => q?.status === "open")) return true;
  const elevations = Array.isArray(item?.elevations) ? item.elevations : [];
  return elevations.some((ev) => ev?.status === "open");
}

function agentItemHasToolOrWorkerSteps(item) {
  if (!item) return false;
  if (text(item?.approval?.approvalRequestID)) return true;
  if (normalizeStatus(item?.status) === "pending") return true;
  if (taskWaitingForAnswer(item)) return true;
  if (Array.isArray(item?.questions) && item.questions.length > 0) return true;
  if (Array.isArray(item?.elevations) && item.elevations.length > 0) return true;
  if (item?.soloThread) return true;
  if (Array.isArray(item?.sources) && item.sources.length > 0) return true;
  const activity = item?.activity;
  if (Array.isArray(activity?.workers) && activity.workers.length > 0) return true;
  const entries = [
    ...(Array.isArray(activity?.history) ? activity.history : []),
    ...(activity?.current ? [activity.current] : []),
  ];
  return entries.some((entry) => {
    const kind = text(entry?.kind).toLowerCase();
    return kind === "tool" || kind === "subtask";
  });
}

/**
 * Classifies loaded conversation rows for client away-recap triggering:
 * - `streamingOrRunning`: a send is under way, or a task is queued or running without being blocked
 *   on pending approval / awaiting_answer.
 * - `hasTasks`: at least one real task row is present.
 * - `allQuietCron`: all agent replies are quiet cron runs ("nothing").
 * - `trivial`: when `!hasOlder`, fewer than 2 user turns AND 0 tool/subagent/coder steps.
 */
export function classifyHistoryRecapState(items, { sending = false, hasOlder = false } = {}) {
  const list = Array.isArray(items) ? items : [];
  let streamingOrRunning = Boolean(sending);
  let userTurns = 0;
  let toolSteps = 0;
  let agentCount = 0;
  let quietAgentCount = 0;
  const taskIDs = new Set();

  for (const item of list) {
    if (!item || isAwayRecapItem(item)) continue;
    const role = text(item.role).toLowerCase();
    const taskID = rowTaskID(item);
    if (taskID) taskIDs.add(taskID);
    if (role === "user") {
      const body = text(item.text);
      const files = Array.isArray(item.files) ? item.files : [];
      if (!isCommandMessage(body) && (body !== "" || files.length > 0)) {
        userTurns += 1;
      }
      continue;
    }
    if (role === "agent" && taskID) {
      agentCount += 1;
      if (isQuietRunItem(item)) quietAgentCount += 1;
      const status = normalizeStatus(item.status);
      if (status === "queued" || (status === "running" && !agentItemBlocked(item))) {
        streamingOrRunning = true;
      }
      if (agentItemHasToolOrWorkerSteps(item)) {
        toolSteps += 1;
      }
    }
  }

  const hasTasks = taskIDs.size > 0;
  const allQuietCron = agentCount > 0 && quietAgentCount === agentCount;
  const trivial = !hasOlder && userTurns < 2 && toolSteps === 0;
  return {
    streamingOrRunning,
    hasTasks,
    allQuietCron,
    trivial,
    userTurns,
    toolSteps,
  };
}
