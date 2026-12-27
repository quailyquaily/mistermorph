// Solo "While you were away" digest (FT369): tracks `lastSoloSeenAt` when leaving Solo or losing
// window visibility/focus, and on returning after >= `quiet_minutes` away surfaces work threads and
// non-quiet scheduled jobs that transitioned to Wait-for-you (pending / awaiting_answer / unviewed
// done / failed) since `lastSoloSeenAt`, with zero LLM calls.
import { batch, cleanup, computed, effect, signal, untracked } from "nsh";
import { t } from "../../components/chat/i18n";
import { awayRecapEnabled, awayRecapQuietMinutes } from "../../lib/awayRecapConfig";
import { clampAwayRecapQuietMinutes } from "../../lib/core/chat-away-recaps.js";
import { isCronTopicID } from "../../lib/core/chat-cron-topics.js";
import { normalizeTopicID } from "../../lib/core/chat-task-history.js";
import { hasFocus, isVisible, onVisibilityChange } from "../../lib/platform";
import { SystemBackScope } from "../../lib/systemBack";
import { topicsEndpointRef } from "../../lib/topicActivity";
import {
  soloFinishedRuns,
  soloJobEnded,
  soloJobs,
  soloJobsPlaced,
  soloJobTitle,
  soloThreads,
  soloThreadsPlaced,
  type SoloJobRow,
  type SoloThreadRow,
} from "./soloWork";

export interface SoloAwayItem {
  key: string;
  kind: "thread" | "job";
  topicID: string;
  topic: any;
  title: string;
  state: "approval" | "answer" | "done" | "failed" | "pending";
  note: string;
}

export interface SoloAwayDigest {
  total: number;
  threads: number;
  jobs: number;
  items: SoloAwayItem[];
}

interface BaselineSnapshot {
  knownThreads: Set<string>;
  threadWait: Map<string, string>;
  threadActive: Set<string>;
  threadUpdatedAt: Map<string, number>;
  jobWait: Map<string, string>;
  jobUnread: Set<string>;
  jobUpdatedAt: Map<string, number>;
  failedRunIDs: Set<string>;
  failedJobs: Set<string>;
}

interface EndpointAwayState {
  lastSoloSeenAt: number | null;
  frozenBaseline: BaselineSnapshot;
  liveBaseline: BaselineSnapshot;
}

function emptyBaseline(): BaselineSnapshot {
  return {
    knownThreads: new Set(),
    threadWait: new Map(),
    threadActive: new Set(),
    threadUpdatedAt: new Map(),
    jobWait: new Map(),
    jobUnread: new Set(),
    jobUpdatedAt: new Map(),
    failedRunIDs: new Set(),
    failedJobs: new Set(),
  };
}

function cloneBaseline(src: BaselineSnapshot): BaselineSnapshot {
  return {
    knownThreads: new Set(src.knownThreads),
    threadWait: new Map(src.threadWait),
    threadActive: new Set(src.threadActive),
    threadUpdatedAt: new Map(src.threadUpdatedAt),
    jobWait: new Map(src.jobWait),
    jobUnread: new Set(src.jobUnread),
    jobUpdatedAt: new Map(src.jobUpdatedAt),
    failedRunIDs: new Set(src.failedRunIDs),
    failedJobs: new Set(src.failedJobs),
  };
}

const endpointStates = new Map<string, EndpointAwayState>();
const activeWindow = signal<{ endpointRef: string; awaySince: number; baseline: BaselineSnapshot; dismissed: boolean } | null>(null);

function stateForEndpoint(ref: string): EndpointAwayState {
  let st = endpointStates.get(ref);
  if (!st) {
    st = {
      lastSoloSeenAt: null,
      frozenBaseline: emptyBaseline(),
      liveBaseline: emptyBaseline(),
    };
    endpointStates.set(ref, st);
  }
  return st;
}

function parseTimestamp(raw: unknown): number {
  const ms = Date.parse(String(raw || "").trim());
  return Number.isFinite(ms) ? ms : -Infinity;
}

function captureCurrentBaseline(): BaselineSnapshot {
  const snap = emptyBaseline();
  for (const row of soloThreads("all")) {
    snap.knownThreads.add(row.id);
    if (row.state === "approval" || row.state === "pending" || row.state === "answer" || row.state === "done") {
      snap.threadWait.set(row.id, row.state);
    } else if (row.state === "running" || row.state === "queued") {
      snap.threadActive.add(row.id);
    }
    const updated = parseTimestamp(row.topic?.updated_at);
    if (Number.isFinite(updated)) snap.threadUpdatedAt.set(row.id, updated);
  }
  for (const row of soloJobs("all")) {
    if (row.waiting) snap.jobWait.set(row.key, row.waiting);
    if (row.unread) snap.jobUnread.add(row.key);
    const updated = parseTimestamp(row.topic?.updated_at);
    if (Number.isFinite(updated)) snap.jobUpdatedAt.set(row.key, updated);
    if (soloJobEnded(row.jobID) === "failed") {
      snap.failedJobs.add(row.jobID);
    }
  }
  for (const [runID, entry] of soloFinishedRuns()) {
    if (entry.status === "failed") {
      snap.failedRunIDs.add(runID);
      if (entry.id) snap.failedJobs.add(entry.id);
    }
  }
  return snap;
}

function titleOfTopic(topic: any, fallbackJobID = "") {
  const title = String(topic?.title || "").trim();
  if (title) return title;
  if (fallbackJobID) {
    const named = soloJobTitle(fallbackJobID);
    if (named) return named;
  }
  const id = normalizeTopicID(topic?.id);
  return t(isCronTopicID(id) || Boolean(fallbackJobID) ? "chat_topic_cron_untitled" : "chat_topic_untitled");
}

function stateNote(state: SoloAwayItem["state"]) {
  switch (state) {
    case "approval":
    case "pending":
      return t("solo_state_approval");
    case "answer":
      return t("solo_state_answer");
    case "failed":
      return t("chat_solo_thread_state_failed");
    case "done":
    default:
      return t("solo_state_done");
  }
}

function computeThreadTransition(row: SoloThreadRow, awaySince: number, baseline: BaselineSnapshot): SoloAwayItem["state"] | null {
  const updated = parseTimestamp(row.topic?.updated_at);
  const prevUpdated = baseline.threadUpdatedAt.get(row.id) ?? -Infinity;
  const updatedWhileAway = Number.isFinite(updated) && updated >= awaySince && updated > prevUpdated;

  if (row.state === "approval" || row.state === "pending" || row.state === "answer" || row.state === "done") {
    if (baseline.threadWait.get(row.id) !== row.state || updatedWhileAway) {
      return row.state;
    }
    return null;
  }
  if (row.state === "") {
    const explicitFailed =
      String(row.topic?.last_task_status || row.topic?.last_run_status || "").trim().toLowerCase() === "failed";
    if (explicitFailed && (updatedWhileAway || !baseline.knownThreads.has(row.id) || baseline.threadActive.has(row.id))) {
      return "failed";
    }
    // A thread that was running/queued when leaving Solo and settled to "" (not "done", so it did
    // not complete with a normal unread done result) failed while away.
    if (baseline.threadActive.has(row.id)) {
      return "failed";
    }
    if (!baseline.knownThreads.has(row.id) && Number.isFinite(updated) && updated >= awaySince) {
      return "failed";
    }
  }
  return null;
}

function computeJobTransition(
  row: SoloJobRow,
  awaySince: number,
  baseline: BaselineSnapshot,
  finishedRuns: Map<string, { id: string; status: string }>,
): SoloAwayItem["state"] | null {
  const updated = parseTimestamp(row.topic?.updated_at);
  const prevUpdated = baseline.jobUpdatedAt.get(row.key) ?? -Infinity;
  const updatedWhileAway = Number.isFinite(updated) && updated >= awaySince && updated > prevUpdated;

  if (row.waiting === "approval" || row.waiting === "answer") {
    if (baseline.jobWait.get(row.key) !== row.waiting || updatedWhileAway) {
      return row.waiting;
    }
    return null;
  }
  if (row.state === "running" || row.state === "queued") {
    return null;
  }
  if (soloJobEnded(row.jobID) === "failed") {
    let hasNewFailedRun = false;
    for (const [runID, entry] of finishedRuns) {
      if (entry.id === row.jobID && entry.status === "failed" && !baseline.failedRunIDs.has(runID)) {
        hasNewFailedRun = true;
        break;
      }
    }
    if (hasNewFailedRun || (!baseline.failedJobs.has(row.jobID) && (updatedWhileAway || !Number.isFinite(prevUpdated))) || updatedWhileAway) {
      return "failed";
    }
  }
  if (row.unread) {
    if (!baseline.jobUnread.has(row.key) || updatedWhileAway) {
      return "done";
    }
  }
  return null;
}

/** Resets tracked Solo away state (for isolated headless tests if needed). */
export function resetSoloAwayState() {
  endpointStates.clear();
  activeWindow.set(null);
}

export function dismissSoloAwayDigest() {
  const current = untracked(activeWindow);
  if (!current || current.dismissed) return;
  activeWindow.set({ ...current, dismissed: true });
}

export function useSoloAwayDigest() {
  const pageShown = SystemBackScope();
  const isPageActive = () => (pageShown ? pageShown() : true);
  let wasSeeingSolo = false;
  let lastRef = untracked(topicsEndpointRef);

  function markLeavingSolo(ref: string) {
    if (!ref) return;
    const st = stateForEndpoint(ref);
    st.lastSoloSeenAt = Date.now();
    st.frozenBaseline = cloneBaseline(st.liveBaseline);
  }

  function markEnteringSolo(ref: string) {
    if (!ref) return;
    const st = stateForEndpoint(ref);
    if (st.lastSoloSeenAt === null) return;
    const awaySince = st.lastSoloSeenAt;
    st.lastSoloSeenAt = null;
    const thresholdMs = clampAwayRecapQuietMinutes(untracked(awayRecapQuietMinutes)) * 60_000;
    if (!untracked(awayRecapEnabled) || Date.now() - awaySince < thresholdMs) {
      return;
    }
    activeWindow.set({
      endpointRef: ref,
      awaySince,
      baseline: cloneBaseline(st.frozenBaseline),
      dismissed: false,
    });
  }

  function syncAttention() {
    const ref = untracked(topicsEndpointRef);
    const seeingNow = Boolean(ref) && untracked(isPageActive) && isVisible() && hasFocus();
    if (ref !== lastRef) {
      if (wasSeeingSolo && lastRef) {
        markLeavingSolo(lastRef);
      }
      lastRef = ref;
      wasSeeingSolo = false;
    }
    if (seeingNow && !wasSeeingSolo) {
      wasSeeingSolo = true;
      markEnteringSolo(ref);
    } else if (!seeingNow && wasSeeingSolo) {
      wasSeeingSolo = false;
      markLeavingSolo(ref);
    }
  }

  // Keep live baseline current while the user is actively viewing Solo so items already waiting
  // before they leave are not treated as new transitions when they come back.
  effect(() => {
    const ref = topicsEndpointRef();
    void isPageActive();
    void soloThreadsPlaced();
    void soloJobsPlaced();
    void soloThreads("all");
    void soloJobs("all");
    void soloFinishedRuns();
    untracked(() => {
      syncAttention();
      if (!ref || !wasSeeingSolo) return;
      if (soloThreadsPlaced()) {
        stateForEndpoint(ref).liveBaseline = captureCurrentBaseline();
      }
    });
  });

  cleanup(
    onVisibilityChange(() => {
      syncAttention();
      const ref = untracked(topicsEndpointRef);
      if (ref && wasSeeingSolo && untracked(soloThreadsPlaced)) {
        stateForEndpoint(ref).liveBaseline = captureCurrentBaseline();
      }
    }),
  );

  cleanup(() => {
    if (wasSeeingSolo && lastRef) {
      if (untracked(soloThreadsPlaced)) {
        stateForEndpoint(lastRef).liveBaseline = captureCurrentBaseline();
      }
      markLeavingSolo(lastRef);
      wasSeeingSolo = false;
    }
  });

  const digest = computed((): SoloAwayDigest | null => {
    if (!awayRecapEnabled()) return null;
    const win = activeWindow();
    const ref = topicsEndpointRef();
    if (!win || win.dismissed || !ref || win.endpointRef !== ref) return null;
    if (!soloThreadsPlaced()) return null;

    const items: SoloAwayItem[] = [];
    let threadCount = 0;
    let jobCount = 0;

    for (const row of soloThreads("all")) {
      const state = computeThreadTransition(row, win.awaySince, win.baseline);
      if (!state) continue;
      threadCount += 1;
      items.push({
        key: `thread:${row.id}`,
        kind: "thread",
        topicID: row.id,
        topic: row.topic,
        title: titleOfTopic(row.topic),
        state,
        note: stateNote(state),
      });
    }

    const finishedRuns = soloFinishedRuns();
    for (const row of soloJobs("all")) {
      const state = computeJobTransition(row, win.awaySince, win.baseline, finishedRuns);
      if (!state) continue;
      jobCount += 1;
      items.push({
        key: `job:${row.key}`,
        kind: "job",
        topicID: row.topicID,
        topic: row.topic,
        title: titleOfTopic(row.topic, row.jobID),
        state,
        note: stateNote(state),
      });
    }

    const total = threadCount + jobCount;
    if (total === 0) return null;
    return {
      total,
      threads: threadCount,
      jobs: jobCount,
      items,
    };
  });

  return {
    digest,
    dismiss: () => batch(dismissSoloAwayDigest),
  };
}
