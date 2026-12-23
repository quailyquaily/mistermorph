import { normalizeActivityWorkers } from "./chat-workers.js";
import { readWorkerIndices, workerDisplayName } from "./worker-identity.js";
import { taskApprovalState } from "./chat-approvals.js";
import { placeSteeredAgentsAfterUsers } from "./chat-history-steering.js";
import { formatDate } from "./intl-format.js";
import { soloSourcesOf, soloThreadOf } from "./solo.js";

const AWARENESS_TOPIC_ID = "_awareness";
const LEGACY_HEARTBEAT_TOPIC_ID = "_heartbeat";
const POLLING_ACTION_KEYS = [
  "chat_polling_action_ponder",
  "chat_polling_action_think",
  "chat_polling_action_research",
  "chat_polling_action_weigh",
  "chat_polling_action_reflect",
  "chat_polling_action_tinker",
];

function normalizeTaskStatus(raw) {
  const value = String(raw || "").trim().toLowerCase();
  switch (value) {
    case "queued":
    case "running":
    case "pending":
    case "done":
    case "failed":
    case "canceled":
      return value;
    default:
      return "queued";
  }
}

function isTerminalStatus(status) {
  return status === "done" || status === "failed" || status === "canceled";
}

function normalizeTopicID(raw) {
  const topicID = String(raw || "").trim();
  return topicID === LEGACY_HEARTBEAT_TOPIC_ID ? AWARENESS_TOPIC_ID : topicID;
}

function normalizeHistoryFileReferences(rawItems) {
  if (!Array.isArray(rawItems)) {
    return [];
  }
  return rawItems
    .map((item, index) => {
      const dirName = String(item?.dir_name || item?.dirName || "").trim();
      const path = String(item?.path || "").trim();
      if (!path || (dirName !== "workspace_dir" && dirName !== "file_cache_dir")) {
        return null;
      }
      const pathParts = path.split(/[\\/]/u).filter(Boolean);
      const name = String(item?.name || "").trim() || pathParts[pathParts.length - 1] || path;
      return {
        id: `history-file-${dirName}-${path}-${index}`,
        name,
        dirName,
        path,
        status: "ready",
        sourceFile: item?.sourceFile || null,
      };
    })
    .filter(Boolean);
}

function stringifyResult(result) {
  if (typeof result === "string") {
    return result.trim();
  }
  if (result === undefined || result === null) {
    return "";
  }
  try {
    return JSON.stringify(result, null, 2);
  } catch {
    return String(result);
  }
}

function historyTimeLabel(raw, locale = "en-US", now = new Date()) {
  const text = String(raw || "").trim();
  if (!text) {
    return "";
  }
  const date = new Date(text);
  if (Number.isNaN(date.getTime())) {
    return text;
  }
  const current = now instanceof Date ? now : new Date(now);
  const sameDay =
    !Number.isNaN(current.getTime()) &&
    current.getFullYear() === date.getFullYear() &&
    current.getMonth() === date.getMonth() &&
    current.getDate() === date.getDate();
  const timeLabel = formatDate(date, locale, {
    hour: "2-digit",
    minute: "2-digit",
  });
  if (sameDay) {
    return timeLabel;
  }
  const dayLabel = formatDate(date, locale, {
    month: "short",
    day: "numeric",
  });
  return `${dayLabel} ${timeLabel}`;
}

function timestampMs(raw) {
  const text = String(raw || "").trim();
  if (!text) {
    return 0;
  }
  const value = Date.parse(text);
  return Number.isFinite(value) ? value : 0;
}

function taskDurationMs(task, now = Date.now()) {
  const status = normalizeTaskStatus(task?.status);
  const finishedMs = timestampMs(task?.finished_at);
  const startedMs = timestampMs(task?.started_at) || (finishedMs > 0 ? timestampMs(task?.created_at) : 0);
  if (startedMs <= 0) {
    return 0;
  }
  const currentMs = now instanceof Date ? now.getTime() : Number(now);
  const endMs = finishedMs > 0 ? finishedMs : isTerminalStatus(status) ? 0 : currentMs;
  if (!Number.isFinite(endMs) || endMs <= startedMs) {
    return 0;
  }
  return endMs - startedMs;
}

// Compact and unit-lettered, the same in every locale: "45s", "2m23s", "1h5m0s".
function durationPartsLabel(durationMs) {
  const totalSeconds = Math.max(1, Math.round(Number(durationMs || 0) / 1000));
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  if (hours > 0) {
    return `${hours}h${minutes}m${seconds}s`;
  }
  if (minutes > 0) {
    return `${minutes}m${seconds}s`;
  }
  return `${seconds}s`;
}

// Shown beside a thinking icon; the icon's label spells it out ("Thought for 2m23s").
function taskDurationLabel(task, now = Date.now()) {
  const durationMs = taskDurationMs(task, now);
  if (durationMs <= 0) {
    return "";
  }
  return durationPartsLabel(durationMs);
}

function taskRawJSON(task) {
  return task ? stringifyResult(task) : "";
}

// A list of strings, the shape a model most often returns instead of text, shows as a Markdown
// list, like the server's outputfmt.FormatFinalOutput.
function markdownList(items) {
  if (!Array.isArray(items) || items.length === 0 || !items.every((item) => typeof item === "string")) {
    return "";
  }
  return items.map((item) => `- ${item.trim()}`).join("\n");
}

// What the runtime's check said a scheduled TODO run came to: "result", "nothing" or "problem",
// or "" for a run that was not checked.
function taskOutcome(task) {
  const outcome = String(task?.result?.outcome || "").trim();
  return ["result", "nothing", "problem"].includes(outcome) ? outcome : "";
}

function taskOutputText(task) {
  const finalOutput = task?.result?.final?.output;
  if (typeof finalOutput === "string") {
    return finalOutput.trim();
  }
  const list = markdownList(finalOutput);
  if (list) {
    return list;
  }
  if (finalOutput !== undefined && finalOutput !== null) {
    return stringifyResult(finalOutput);
  }
  // Tasks an embedding program ran through the integration package used to store a plain
  // result.output summary instead.
  const legacyOutput = task?.result?.output;
  if (typeof legacyOutput === "string") {
    return legacyOutput.trim();
  }
  return "";
}

function isContextCompactCommand(raw) {
  return /^\/ctx(?:@\S+)?\s+compact$/iu.test(String(raw || "").trim());
}

function normalizePlanStatus(raw) {
  const value = String(raw || "").trim().toLowerCase();
  switch (value) {
    case "completed":
    case "in_progress":
    case "pending":
      return value;
    default:
      return "pending";
  }
}

function normalizePlan(raw) {
  const steps = Array.isArray(raw?.steps)
    ? raw.steps
        .map((step) => {
          const out = { step: String(step?.step || "").trim(), status: normalizePlanStatus(step?.status) };
          const note = String(step?.note || "").trim();
          return note ? { ...out, note } : out;
        })
        .filter((step) => step.step)
    : [];
  return steps.length > 0 ? { steps } : null;
}

function taskPlan(task) {
  return normalizePlan(task?.result?.plan || task?.result?.final?.plan);
}

// The messages the agent sent before its reply (insights), in order; null when there are none.
function normalizeInsights(raw) {
  const insights = Array.isArray(raw) ? raw.map((text) => String(text || "").trim()).filter(Boolean) : [];
  return insights.length > 0 ? insights : null;
}

function taskInsights(task) {
  return normalizeInsights(task?.result?.insights);
}

// The questions the agent asked while working (ask_user or a coder worker), in order; null when there are none.
function normalizeQuestionWorker(raw) {
  if (!raw || typeof raw !== "object") {
    return null;
  }
  const id = String(raw.id || "").trim();
  const name = String(raw.name || "").trim();
  if (!id && !name) {
    return null;
  }
  return {
    id,
    name,
    ...readWorkerIndices(raw),
  };
}

function normalizeQuestions(raw) {
  const questions = (Array.isArray(raw) ? raw : [])
    .map((question) => {
      const id = String(question?.id || "").trim();
      const text = String(question?.text || "").trim();
      if (!id || !text) {
        return null;
      }
      const options = (Array.isArray(question?.options) ? question.options : [])
        .map((option) => ({
          label: String(option?.label || "").trim(),
          description: String(option?.description || "").trim(),
        }))
        .filter((option) => option.label);
      const status = ["open", "answered", "expired"].includes(question?.status) ? question.status : "expired";
      const worker = normalizeQuestionWorker(question?.worker);
      const out = {
        id,
        text,
        options,
        choices_only: question.choices_only === true,
        status,
        answer: String(question?.answer || "").trim(),
        option: Number.isInteger(question?.option) ? question.option : null,
      };
      if (worker) {
        out.worker = worker;
      }
      return out;
    })
    .filter(Boolean);
  return questions.length > 0 ? questions : null;
}

function taskQuestions(task) {
  return normalizeQuestions(task?.result?.questions);
}

const ELEVATION_STATUSES = ["open", "allowed", "declined", "expired", "rejected"];

// The elevated commands that asked for the sudo password here, in order; null when there are none.
function normalizeElevations(raw) {
  const elevations = (Array.isArray(raw) ? raw : [])
    .map((elevation) => {
      const id = String(elevation?.id || "").trim();
      const command = String(elevation?.command || "");
      if (!id || !command.trim()) {
        return null;
      }
      const status = ELEVATION_STATUSES.includes(elevation?.status) ? elevation.status : "expired";
      // The command and directory stay as sent: they are what the person approves.
      return {
        id,
        command,
        cwd: String(elevation?.cwd || ""),
        host: String(elevation?.host || "").trim(),
        deadline: Number.isFinite(Number(elevation?.deadline)) ? Math.trunc(Number(elevation.deadline)) : 0,
        attempt: Number.isInteger(elevation?.attempt) ? elevation.attempt : 0,
        status,
      };
    })
    .filter(Boolean);
  return elevations.length > 0 ? elevations : null;
}

function taskElevations(task) {
  return normalizeElevations(task?.result?.elevations);
}

function normalizeActivityKind(raw) {
  const value = String(raw || "").trim().toLowerCase();
  return value === "tool" || value === "subtask" || value === "retry" ? value : "";
}

// Process records describe what ran; task completion does not remove them.
function normalizeActivityWorker(raw) {
  const id = String(raw?.id || "").trim();
  const name = String(raw?.name || "").trim();
  if (!id || !name) return null;
  const processes = Array.isArray(raw?.processes)
    ? raw.processes
        .filter((process) => Number.isSafeInteger(process?.pid) && process.pid > 0)
        .map((process) => ({
          pid: process.pid,
          program: String(process.program || "").trim(),
          // Server records use activity_id; entries normalized here before use activityId.
          activityId: String(process.activity_id || process.activityId || "").trim(),
        }))
    : [];
  return { id, name, ...readWorkerIndices(raw), processes };
}

// activityWorkerLabel names the worker an activity entry belongs to, in lang, with the processes
// that entry started.
export function activityWorkerLabel(entry, lang) {
  const worker = entry?.worker;
  if (!worker?.name) return "";
  const wholeWorker = entry.kind === "subtask" || entry.name === "spawn" || entry.name === "coder";
  const processes = (worker.processes || [])
    .filter((process) => wholeWorker || process.activityId === entry.id)
    .map((process) => `${process.program ? process.program + " " : ""}PID ${process.pid}`);
  return [workerDisplayName(worker, lang), ...processes].join(" · ");
}

// normalizeActivityEntry reads an entry of the runtime's activity, or one this function already
// returned: a running task's activity is normalized again as updates arrive (a poll that brings
// none keeps what the page shows), so a field it renames must still read under its new name, or a
// subtask's task_id (and output kind, omitted calls, shell result) would blank until the next
// update.
function normalizeActivityEntry(raw) {
  const id = String(raw?.id || "").trim();
  const kind = normalizeActivityKind(raw?.kind);
  if (!id || !kind) {
    return null;
  }
  const args =
    raw?.args && typeof raw.args === "object" && !Array.isArray(raw.args)
      ? Object.fromEntries(
          Object.entries(raw.args)
            .map(([key, value]) => [String(key || "").trim(), value])
            .filter(([key]) => key)
        )
      : null;
  const rawUpdatedBy = raw?.input_updated_by ?? raw?.inputUpdatedBy;
  const inputUpdatedBy = Array.isArray(rawUpdatedBy)
    ? rawUpdatedBy.map((item) => String(item || "").trim()).filter(Boolean)
    : [];
  return {
    id,
    kind,
    name: String(raw?.name || "").trim(),
    worker: normalizeActivityWorker(raw?.worker),
    status: normalizeTaskStatus(raw?.status),
    at: String(raw?.at || "").trim(),
    stream: String(raw?.stream || "").trim(),
    output: String(raw?.output || ""),
    args: args && Object.keys(args).length > 0 ? args : null,
    inputUpdatedBy,
    summary: String(raw?.summary || "").trim(),
    error: String(raw?.error || "").trim(),
    taskId: String(raw?.task_id || raw?.taskId || "").trim(),
    mode: String(raw?.mode || "").trim(),
    profile: String(raw?.profile || "").trim(),
    outputKind: String(raw?.output_kind || raw?.outputKind || "").trim(),
    children: Array.isArray(raw?.children) ? raw.children.map((child) => normalizeActivityEntry(child)).filter(Boolean) : [],
    childrenOmitted: Math.max(0, Number(raw?.children_omitted ?? raw?.childrenOmitted) || 0),
    messages: normalizeActivityMessages(raw?.messages),
    shell: normalizeShellResult(raw?.shell),
  };
}

// How a failed bash or powershell call ended: its exit code and what it printed to each stream,
// as the server kept them (each stream's end; `*Omitted` counts the characters before it not
// kept, `*Truncated` that the tool's output limit cut the stream). Empty streams stay "". A
// result this function already returned reads the same.
function normalizeShellResult(raw) {
  if (!raw || typeof raw !== "object") {
    return null;
  }
  const exitCode = raw.exit_code ?? raw.exitCode;
  if (!Number.isInteger(exitCode)) {
    return null;
  }
  const count = (value) => Math.max(0, Number(value) || 0);
  return {
    exitCode,
    stdout: String(raw.stdout ?? ""),
    stderr: String(raw.stderr ?? ""),
    stdoutTruncated: (raw.stdout_truncated ?? raw.stdoutTruncated) === true,
    stderrTruncated: (raw.stderr_truncated ?? raw.stderrTruncated) === true,
    stdoutOmitted: count(raw.stdout_omitted ?? raw.stdoutOmitted),
    stderrOmitted: count(raw.stderr_omitted ?? raw.stderrOmitted),
    reason: String(raw.reason || "").trim(),
  };
}

// The messages agent_send exchanged with another agent over Agent Link.
function normalizeActivityMessages(raw) {
  if (!Array.isArray(raw)) {
    return [];
  }
  return raw
    .map((message) => ({
      direction: String(message?.direction || "").trim(),
      peer: String(message?.peer || "").trim(),
      text: String(message?.text || "").trim(),
      at: String(message?.at || "").trim(),
    }))
    .filter((message) => ["sent", "reply", "pending"].includes(message.direction));
}

// What the task exchanged with other agents over Agent Link, in order, including the sends a
// codemode script made. A pending note is dropped once that agent's answer is in.
function agentLinkMessages(activity) {
  const history = Array.isArray(activity?.history) ? activity.history : [];
  const out = [];
  const collect = (entry) => {
    const messages = Array.isArray(entry?.messages) ? entry.messages : [];
    messages.forEach((message, index) => {
      out.push({ ...message, key: `${entry.id}:agentlink:${index}` });
    });
    (Array.isArray(entry?.children) ? entry.children : []).forEach(collect);
  };
  history.forEach(collect);
  return out.filter(
    (message, index) =>
      message.direction !== "pending" ||
      !out.slice(index + 1).some((later) => later.direction === "reply" && later.peer === message.peer)
  );
}

function normalizeActivity(raw) {
  const history = Array.isArray(raw?.history)
    ? raw.history.map((entry) => normalizeActivityEntry(entry)).filter(Boolean)
    : [];
  const current = normalizeActivityEntry(raw?.current) || history[history.length - 1] || null;
  const workers = normalizeActivityWorkers(raw?.workers);
  const workersOmitted = Math.max(0, Number(raw?.workers_omitted ?? raw?.workersOmitted) || 0);
  return current || history.length > 0 || workers.length > 0 ? { current, history, workers, workersOmitted } : null;
}

function taskActivity(task) {
  return normalizeActivity(task?.result?.activity);
}

function normalizeReasoning(raw) {
  return typeof raw === "string" ? raw.trim() : "";
}

function taskReasoning(task) {
  return normalizeReasoning(task?.result?.reasoning);
}

function chatApprovalReasonText(raw, t) {
  const reason = String(raw || "").trim().toLowerCase();
  switch (reason) {
    case "bash_requires_approval":
      return t("audit_reason_bash_requires_approval");
    case "powershell_requires_approval":
      return t("chat_approval_reason_powershell");
    default:
      return reason.replaceAll("_", " ");
  }
}

function stableHash(raw) {
  const text = String(raw || "");
  let hash = 2166136261;
  for (let index = 0; index < text.length; index += 1) {
    hash ^= text.charCodeAt(index);
    hash = Math.imul(hash, 16777619);
  }
  return hash >>> 0;
}

function agentDisplayName(agentName, t) {
  const value = String(agentName || "").trim();
  return value || t("chat_agent_name_fallback");
}

function buildPollingHint(agentName, t, seed) {
  const actionKey = POLLING_ACTION_KEYS[stableHash(seed || "agent") % POLLING_ACTION_KEYS.length];
  return t("chat_polling_hint", {
    name: agentDisplayName(agentName, t),
    action: t(actionKey),
  });
}

// Whether a task's reply has nothing to show yet: no output, no error, no approval to answer, and
// still running. Its text is then the polling hint.
function taskAwaitingReply(task) {
  if (taskApprovalState(task)) return false;
  if (taskOutputText(task) || String(task?.error || "").trim()) return false;
  return !isTerminalStatus(normalizeTaskStatus(task?.status));
}

// Whether a task waits for the person's answer to a question it asked (ask_user). Only a running
// task can: a queued one has not started, a pending one waits on an approval, and a finished one
// keeps its own status. The questions the chat holds (the stream's, the latest) decide when there
// are any: waiting while one is open. Without them, the task's awaiting_answer (`awaitingAnswer`
// on a history item), the server's view of the run, decides.
function taskWaitingForAnswer(item) {
  if (normalizeTaskStatus(item?.status) !== "running") return false;
  const questions = Array.isArray(item?.questions) ? item.questions : [];
  if (questions.length > 0) return questions.some((question) => question?.status === "open");
  return item?.awaitingAnswer === true || item?.awaiting_answer === true;
}

function historyPendingSeed(item, fallback = "agent") {
  const candidates = [item?.pendingSeed, item?.taskId, item?.id, fallback];
  for (const candidate of candidates) {
    const value = String(candidate || "").trim();
    if (value) {
      return value;
    }
  }
  return "agent";
}

function taskAgentText(task, t, options = {}) {
  const approval = taskApprovalState(task);
  if (approval?.status === "pending") {
    return approval.message || t("chat_approval_waiting_text");
  }
  if (approval?.status === "denied") {
    return t("chat_approval_denied");
  }
  if (approval?.status === "expired") {
    return t("chat_approval_expired");
  }
  const output = taskOutputText(task);
  if (output) {
    return output;
  }
  const errorText = String(task?.error || "").trim();
  if (errorText) {
    if (errorText === "Approval denied. Task canceled.") {
      return t("chat_approval_denied");
    }
    if (errorText === "Approval expired. Task canceled.") {
      return t("chat_approval_expired");
    }
    return errorText;
  }
  if (isTerminalStatus(normalizeTaskStatus(task?.status))) {
    return task?.user_reaction ? "" : t("chat_result_empty");
  }
  const pendingText = String(options.pendingText || "").trim();
  if (pendingText) {
    return pendingText;
  }
  return buildPollingHint(options.agentName, t, options.pendingSeed || task?.id || task?.created_at);
}

function taskHistoryItems(task, t, options = {}) {
  const taskID = String(task?.id || "").trim();
  if (!taskID) {
    return [];
  }
  const items = [];
  const userText = String(task?.task || "").trim();
  const presentation = isContextCompactCommand(userText) ? "context-compact" : "";
  const locale = String(options.locale || "en-US");
  const now = options.now || new Date();
  if (userText) {
    items.push({
      id: `${taskID}:user`,
      role: "user",
      text: userText,
      reaction: String(task?.user_reaction || "").trim(),
      files: normalizeHistoryFileReferences(task?.file_references),
      endpointRef: String(options.endpointRef || "").trim(),
      topicID: normalizeTopicID(task?.topic_id),
      status: "",
      timeText: historyTimeLabel(task?.created_at, locale, now),
      durationText: "",
      durationVisible: false,
      durationVisibleManual: false,
      taskId: "",
      rawJSON: "",
      steerTargetTaskID: String(task?.steer_target_task_id || "").trim(),
    });
  }
  if (options.includeAgent !== false) {
    items.push({
      id: `${taskID}:agent`,
      role: "agent",
      // The task a steered message went into: this reply is part of that task's run.
      steeredInto: String(task?.steer_target_task_id || "").trim(),
      attachments: Array.isArray(task?.attachments) ? task.attachments : [],
      topicID: normalizeTopicID(task?.topic_id),
      text: taskAgentText(task, t, {
        agentName: options.agentName,
        pendingSeed: taskID,
      }),
      awaiting: taskAwaitingReply(task),
      awaitingAnswer: task?.awaiting_answer === true,
      plan: taskPlan(task),
      insights: taskInsights(task),
      questions: taskQuestions(task),
      elevations: taskElevations(task),
      activity: taskActivity(task),
      reasoning: taskReasoning(task),
      approval: taskApprovalState(task),
      approvalBusy: false,
      approvalError: "",
      status: normalizeTaskStatus(task?.status),
      outcome: taskOutcome(task),
      timeText: historyTimeLabel(task?.finished_at || task?.started_at || task?.created_at, locale, now),
      durationText: taskDurationLabel(task, now),
      durationVisible: false,
      durationVisibleManual: false,
      taskId: taskID,
      rawJSON: taskRawJSON(task),
      pendingSeed: taskID,
      presentation,
      // Solo (FT186): a work thread's card or summary, and the chips of what a reply used.
      soloThread: soloThreadOf(task),
      sources: soloSourcesOf(task),
    });
  }
  return items;
}

// What each finished plan step produced, in the agent's words: the agent reports a step done with a
// line of text, and the chat shows each as a message of its own, before the task's reply. They come
// from the plan, so they appear as the plan streams in.
function planStepMessages(plan) {
  const steps = Array.isArray(plan?.steps) ? plan.steps : [];
  const out = [];
  steps.forEach((step, index) => {
    if (step?.status === "completed" && step.note) {
      out.push({ key: `step:${index}`, text: step.note });
    }
  });
  return out;
}

// The agent's insights, each a message of its own before the plan step messages and the reply.
function insightMessages(insights) {
  return (normalizeInsights(insights) || []).map((text, index) => ({ key: `insight:${index}`, text }));
}

// A message steered into a running task gets a reply of its own, written while the task runs. A
// steered message from before such replies has only an acknowledgement, which stays hidden.
function steerTaskHasReply(task) {
  if (!isTerminalStatus(normalizeTaskStatus(task?.status))) return true;
  return String(task?.result?.steer_reply_status || "").trim() !== "";
}

function taskListHistoryItems(tasks, t, options = {}) {
  const sortedTasks = Array.isArray(tasks) ? [...tasks] : [];
  sortedTasks.sort((left, right) => {
    const leftTime = Date.parse(String(left?.created_at || "").trim());
    const rightTime = Date.parse(String(right?.created_at || "").trim());
    return (Number.isFinite(leftTime) ? leftTime : 0) - (Number.isFinite(rightTime) ? rightTime : 0);
  });

  const items = [];
  for (const task of sortedTasks) {
    const targetTaskID = String(task?.steer_target_task_id || "").trim();
    items.push(
      ...taskHistoryItems(task, t, {
        ...options,
        includeAgent: !targetTaskID || steerTaskHasReply(task),
      })
    );
  }
  return placeSteeredAgentsAfterUsers(items);
}

// Merges a fresh load of a topic's latest tasks into the history on screen. The fresh items replace
// the ones on screen for the same tasks, and older items loaded beyond that page stay before them.
// overlap is false when no task on screen is in the fresh page; the older items are then dropped,
// since tasks may be missing between them and the page.
// A running task's live state (the reply streamed so far, insights, questions, elevations, plan,
// activity, reasoning) comes over its stream and is stored only when the task ends, so the task
// list does not have it yet. A reload keeps what the page already shows for each running task, instead of
// blanking it until the stream replays it.
//
// `snapshotItems` is the conversation's live snapshot (liveHistorySnapshot), for a page that was
// left and opened again: what the rows on screen do not have for a running task comes from it.
function keepLiveTaskState(currentItems, nextItems, snapshotItems) {
  const runningAgents = (items) => {
    const out = new Map();
    for (const item of Array.isArray(items) ? items : []) {
      const taskID = String(item?.taskId || "").trim();
      if (item?.role === "agent" && taskID && !isTerminalStatus(item.status)) {
        out.set(taskID, item);
      }
    }
    return out;
  };
  const live = runningAgents(currentItems);
  const kept = runningAgents(snapshotItems);
  const next = Array.isArray(nextItems) ? nextItems : [];
  if (live.size === 0 && kept.size === 0) {
    return next;
  }
  return next.map((item) => {
    const taskID = item?.role === "agent" && !isTerminalStatus(item.status) ? String(item?.taskId || "").trim() : "";
    // The row on screen is the newer of the two: the snapshot fills only what it lacks.
    const sources = taskID ? [live.get(taskID), kept.get(taskID)].filter(Boolean) : [];
    if (sources.length === 0) {
      return item;
    }
    const out = { ...item };
    for (const key of ["insights", "questions", "elevations", "plan", "activity", "reasoning"]) {
      if (out[key]) continue;
      const source = sources.find((current) => current[key]);
      if (source) out[key] = source[key];
    }
    const spoken = sources.find((current) => current.awaiting === false && current.text);
    if (spoken && out.awaiting !== false) {
      out.text = spoken.text;
      out.awaiting = false;
    }
    return out;
  });
}

/* ---------- the live snapshot: the runs under way, kept while the page is away ---------- */

// A conversation's runs still under way live in the page's rows alone: the task list has the
// message and the status, the stream replays the rest a moment after it connects. A page left and
// opened again in the same session shows them at once from a snapshot of those rows, kept in
// memory only (the history kept on disk holds finished runs only, so an app opened again never
// shows a reply stopped half way). These functions are that snapshot's rules; the chat controller
// owns where it is kept.

function historyItemTaskID(item) {
  const key = historyItemTaskKey(item);
  return key ? key.slice(0, key.indexOf("\0")) : "";
}

function isPlainData(value) {
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

// A copy holding plain data only. A file's `sourceFile` (a browser File, a host handle) and any
// other object that is not plain data becomes null; functions and symbols are left out.
function plainDataCopy(value, depth = 0) {
  if (value === null || value === undefined) return value;
  const type = typeof value;
  if (type === "string" || type === "number" || type === "boolean") return value;
  if (type !== "object" || depth > 32) return undefined;
  if (Array.isArray(value)) {
    return value.map((entry) => {
      const copy = plainDataCopy(entry, depth + 1);
      return copy === undefined ? null : copy;
    });
  }
  if (!isPlainData(value)) return null;
  const out = {};
  for (const key of Object.keys(value)) {
    if (key === "sourceFile") {
      out[key] = null;
      continue;
    }
    const copy = plainDataCopy(value[key], depth + 1);
    if (copy !== undefined) out[key] = copy;
  }
  return out;
}

// The rows of the runs still under way, in the order shown: each such task's message and reply,
// and the messages steered into it with their replies. A row whose task the runtime has not
// confirmed yet (no task id) is not one of them.
function liveHistoryRows(items) {
  const list = Array.isArray(items) ? items : [];
  const running = new Set();
  for (const item of list) {
    const taskID = String(item?.taskId || "").trim();
    if (item?.role === "agent" && taskID && !isTerminalStatus(item.status)) running.add(taskID);
  }
  if (running.size === 0) return [];
  return list.filter((item) => {
    const taskID = historyItemTaskID(item);
    if (!taskID) return false;
    if (running.has(taskID)) return true;
    const target = String((item.role === "user" ? item.steerTargetTaskID : item.steeredInto) || "").trim();
    return target !== "" && running.has(target);
  });
}

// What is kept of them: plain data copies, with nothing a request was still waiting on.
function liveHistorySnapshot(items) {
  return liveHistoryRows(items).map((item) => {
    const copy = plainDataCopy(item);
    if (copy.role === "agent") {
      copy.approvalBusy = false;
      copy.approvalError = "";
    }
    return copy;
  });
}

// The first frame of a conversation opened again: its finished runs as they were last time, then
// the snapshot's rows. A task the history already has is the history's (a finished run is never
// replaced by what it looked like while it ran).
function mergeLiveHistoryItems(historyItems, snapshotItems) {
  const history = Array.isArray(historyItems) ? historyItems : [];
  const snapshot = Array.isArray(snapshotItems) ? snapshotItems : [];
  if (snapshot.length === 0) return history;
  const have = new Set(history.map(historyItemTaskID).filter(Boolean));
  const live = snapshot.filter((item) => {
    const taskID = historyItemTaskID(item);
    return taskID !== "" && !have.has(taskID);
  });
  if (live.length === 0) return history;
  return placeSteeredAgentsAfterUsers([...history, ...live]);
}

// The snapshot without the rows of `taskIDs` (tasks that ended, or are gone), and without the rows
// that only stood beside them: what is left is again the rows of runs under way.
function withoutLiveHistoryTasks(snapshotItems, taskIDs) {
  const snapshot = Array.isArray(snapshotItems) ? snapshotItems : [];
  const gone = new Set([...(taskIDs || [])].map((id) => String(id || "").trim()).filter(Boolean));
  if (gone.size === 0 || snapshot.length === 0) return snapshot;
  const left = snapshot.filter((item) => !gone.has(historyItemTaskID(item)));
  return left.length === snapshot.length ? snapshot : liveHistoryRows(left);
}

// The task and role a history item shows: a message sent from this page carries its task in taskId
// (set once the task is created), a loaded one in its id ("<task>:user", "<task>:agent").
function historyItemTaskKey(item) {
  const role = String(item?.role || "");
  if (role !== "user" && role !== "agent") {
    return "";
  }
  let taskID = String(item?.taskId || "").trim();
  const id = String(item?.id || "");
  if (!taskID && id.endsWith(`:${role}`)) {
    taskID = id.slice(0, -(role.length + 1));
  }
  return taskID ? `${taskID}\0${role}` : "";
}

// Replace the user item as well as the array: the chat keeps history in a shallowRef.
function applyUserReaction(items, taskID, emoji, endpointRef) {
  if (typeof emoji !== "string" || !emoji.trim()) return items;
  const index = items.findIndex((item) =>
    item.endpointRef === endpointRef && historyItemTaskKey(item) === `${taskID}\0user`
  );
  if (index < 0 || items[index].reaction === emoji.trim()) return items;
  const next = items.slice();
  next[index] = { ...items[index], reaction: emoji.trim() };
  return next;
}

// A message sent from this page is shown before its task exists, under an id of its own; once the
// task is loaded it comes back as "<task>:user" and "<task>:agent". Those keep the ids already on
// screen, so the list updates the items in place: a new id would rebuild them, rendering the reply
// (Markdown, highlighting) a second time just as it lands, and drop state kept by id.
function keepHistoryItemIDs(currentItems, nextItems) {
  const next = Array.isArray(nextItems) ? nextItems : [];
  const onScreen = new Map();
  for (const item of Array.isArray(currentItems) ? currentItems : []) {
    const key = historyItemTaskKey(item);
    if (key && item?.id && !onScreen.has(key)) {
      onScreen.set(key, item.id);
    }
  }
  if (onScreen.size === 0) {
    return next;
  }
  const taken = new Set(next.map((item) => item?.id));
  return next.map((item) => {
    const id = onScreen.get(historyItemTaskKey(item));
    if (!id || id === item.id || taken.has(id)) {
      return item;
    }
    taken.add(id);
    // A message keeps its task with the id: under an id of the page's own, nothing else names it.
    return item.role === "user" && !item.taskId ? { ...item, id, taskId: historyItemTaskID(item) } : { ...item, id };
  });
}

function mergeRefreshedHistoryItems(currentItems, freshItems) {
  const current = Array.isArray(currentItems) ? currentItems : [];
  const fresh = Array.isArray(freshItems) ? freshItems : [];
  const freshTaskIDs = new Set(fresh.map((item) => String(item?.taskId || "").trim()).filter(Boolean));
  const firstShared = current.findIndex((item) => freshTaskIDs.has(String(item?.taskId || "").trim()));
  if (firstShared < 0) {
    return { items: fresh, overlap: false };
  }
  const older = current
    .slice(0, firstShared)
    .filter((item) => String(item?.taskId || "").trim() !== "");
  return { items: [...older, ...fresh], overlap: true };
}

export {
  applyUserReaction,
  agentDisplayName,
  buildPollingHint,
  taskAwaitingReply,
  taskWaitingForAnswer,
  chatApprovalReasonText,
  historyPendingSeed,
  historyTimeLabel,
  isContextCompactCommand,
  isTerminalStatus,
  keepHistoryItemIDs,
  keepLiveTaskState,
  liveHistoryRows,
  liveHistorySnapshot,
  mergeLiveHistoryItems,
  mergeRefreshedHistoryItems,
  normalizeActivity,
  normalizeElevations,
  normalizeHistoryFileReferences,
  normalizeInsights,
  normalizePlan,
  normalizeQuestions,
  normalizeReasoning,
  normalizeTaskStatus,
  normalizeTopicID,
  taskActivity,
  taskAgentText,
  taskDurationLabel,
  taskElevations,
  taskInsights,
  taskListHistoryItems,
  taskOutcome,
  taskPlan,
  taskQuestions,
  taskRawJSON,
  taskReasoning,
  withoutLiveHistoryTasks,
  planStepMessages,
  insightMessages,
  agentLinkMessages,
};
