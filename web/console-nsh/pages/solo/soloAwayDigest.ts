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
import { runtimeApiFetchForEndpoint } from "../../lib/core/context.js";
import { soloJobRows, soloThreadRows, unlistedTopicIDs } from "../../lib/core/solo-overview.js";
import { normalizeFinishedTodoRuns, todoRunList, TODO_RUN_RUNNING } from "../../lib/core/todo-runs.js";
import { todoTopicID } from "../../lib/core/todo-topic.js";
import { TOPIC_PAGE_LIMIT } from "../../lib/core/topic-metadata.js";
import { hasFocus, isVisible, onVisibilityChange } from "../../lib/platform";
import { SystemBackScope } from "../../lib/systemBack";
import {
  refreshTopicActivity,
  topicActivity,
  topicActivityLoaded,
  topicActivityServerClockOffset,
  topicLatestDoneAt,
  topicsEndpointRef,
} from "../../lib/topicActivity";
import {
  refreshSoloWorkNow,
  soloFinishedRuns,
  soloJobEnded,
  soloJobs,
  soloJobsPlaced,
  soloJobTitle,
  soloThreads,
  soloThreadsPlaced,
  soloThreadsStatus,
  soloWorkActive,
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
  failedThreads: Map<string, string>;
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
  fallbackTopics: Map<string, any>;
  fallbackRuns: any[];
  fallbackFinishedByRun: Map<string, { id: string; status: string }>;
  fallbackEndedByJob: Map<string, string>;
  fallbackRunsLoaded: boolean;
}

interface ReturnWindow {
  token: number;
  endpointRef: string;
  awaySince: number;
  returnedAt: number;
  baseline: BaselineSnapshot;
  returnSynced: boolean;
  sealed: boolean;
  frozenDigest: SoloAwayDigest | null;
  dismissed: boolean;
}

function emptyBaseline(): BaselineSnapshot {
  return {
    knownThreads: new Set(),
    threadWait: new Map(),
    threadActive: new Set(),
    threadUpdatedAt: new Map(),
    failedThreads: new Map(),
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
    failedThreads: new Map(src.failedThreads),
    jobWait: new Map(src.jobWait),
    jobUnread: new Set(src.jobUnread),
    jobUpdatedAt: new Map(src.jobUpdatedAt),
    failedRunIDs: new Set(src.failedRunIDs),
    failedJobs: new Set(src.failedJobs),
  };
}

let returnSeq = 0;
let activeTrackerCount = 0;
const endpointStates = new Map<string, EndpointAwayState>();
const activeWindow = signal<ReturnWindow | null>(null);

function stateForEndpoint(ref: string): EndpointAwayState {
  let st = endpointStates.get(ref);
  if (!st) {
    st = {
      lastSoloSeenAt: null,
      frozenBaseline: emptyBaseline(),
      liveBaseline: emptyBaseline(),
      fallbackTopics: new Map(),
      fallbackRuns: [],
      fallbackFinishedByRun: new Map(),
      fallbackEndedByJob: new Map(),
      fallbackRunsLoaded: false,
    };
    endpointStates.set(ref, st);
  }
  return st;
}

function parseTimestamp(raw: unknown): number {
  const ms = Date.parse(String(raw || "").trim());
  return Number.isFinite(ms) ? ms : -Infinity;
}

function putFresherTopic(byID: Map<string, any>, id: string, topic: any) {
  if (!id || !topic) return;
  const prev = byID.get(id);
  if (!prev) {
    byID.set(id, topic);
    return;
  }
  const prevTs = parseTimestamp(prev?.updated_at);
  const nextTs = parseTimestamp(topic?.updated_at);
  if (!Number.isFinite(prevTs) || (Number.isFinite(nextTs) && nextTs >= prevTs)) {
    byID.set(id, topic);
  }
}

function mergeKnownTopics(st: EndpointAwayState, extraTopics: any[]): any[] {
  const byID = new Map<string, any>();
  for (const topic of extraTopics || []) {
    putFresherTopic(byID, normalizeTopicID(topic?.id), topic);
  }
  for (const [id, topic] of st.fallbackTopics) {
    putFresherTopic(byID, id, topic);
  }
  for (const row of soloThreads("all")) {
    putFresherTopic(byID, row.id, row.topic);
  }
  for (const row of soloJobs("all")) {
    putFresherTopic(byID, row.topicID, row.topic);
  }
  return [...byID.values()];
}

function currentThreadRows(st: EndpointAwayState, extraTopics: any[]): SoloThreadRow[] {
  const merged = mergeKnownTopics(st, extraTopics);
  return soloThreadRows(merged, topicActivity()) as SoloThreadRow[];
}

function currentJobRows(st: EndpointAwayState, extraTopics: any[]): {
  rows: SoloJobRow[];
  finishedRuns: Map<string, { id: string; status: string }>;
  jobEnded: (jobID: string) => string;
} {
  if (soloWorkActive() && soloJobsPlaced()) {
    return {
      rows: soloJobs("all"),
      finishedRuns: soloFinishedRuns(),
      jobEnded: soloJobEnded,
    };
  }
  const merged = mergeKnownTopics(st, extraTopics);
  return {
    rows: soloJobRows(merged, topicActivity(), st.fallbackRuns) as SoloJobRow[],
    finishedRuns: st.fallbackFinishedByRun,
    jobEnded: (jobID: string) => st.fallbackEndedByJob.get(jobID) || "",
  };
}

async function syncFallbackSoloSnapshot(ref: string, st: EndpointAwayState, extraTopics: any[]) {
  if (!ref) return;
  await Promise.allSettled([
    (async () => {
      const data: any = await runtimeApiFetchForEndpoint(ref, `/topics?limit=${TOPIC_PAGE_LIMIT}`);
      if (Array.isArray(data?.items)) {
        const next = new Map(st.fallbackTopics);
        for (const topic of data.items) {
          const id = normalizeTopicID(topic?.id);
          if (id) next.set(id, topic);
        }
        st.fallbackTopics = next;
      }
    })(),
    (async () => {
      try {
        const data: any = await runtimeApiFetchForEndpoint(ref, "/todo/runs");
        const list = todoRunList(data?.runs);
        const normalizedFinished = normalizeFinishedTodoRuns(data?.finished) as Map<string, { id: string; status: string }>;
        const ended = new Map<string, string>();
        for (const entry of normalizedFinished.values()) {
          if (entry.id) ended.set(entry.id, entry.status);
        }
        st.fallbackRuns = list;
        st.fallbackFinishedByRun = normalizedFinished;
        st.fallbackEndedByJob = ended;
        st.fallbackRunsLoaded = true;
      } catch {
        st.fallbackRunsLoaded = true;
      }
    })(),
  ]);
  // Look up any active/waiting topic IDs reported by activity or running jobs not yet in fallbackTopics.
  const knownSet = new Set<string>(mergeKnownTopics(st, extraTopics).map((t) => normalizeTopicID(t?.id)).filter(Boolean));
  const missing = new Set<string>(unlistedTopicIDs(untracked(topicActivity), (id: string) => knownSet.has(id)) as string[]);
  for (const run of st.fallbackRuns) {
    if (run?.state === TODO_RUN_RUNNING && run.jobID) {
      const tid = String(todoTopicID(run.jobID) || "");
      if (tid && !knownSet.has(tid)) missing.add(tid);
    }
  }
  if (missing.size > 0) {
    await Promise.allSettled(
      [...missing].map(async (id) => {
        const topic: any = await runtimeApiFetchForEndpoint(ref, `/topics/${encodeURIComponent(id)}`);
        if (normalizeTopicID(topic?.id) === id) {
          st.fallbackTopics.set(id, topic);
        }
      }),
    );
  }
}

function captureCurrentBaseline(st: EndpointAwayState, extraTopics: any[]): BaselineSnapshot {
  const snap = emptyBaseline();
  for (const row of currentThreadRows(st, extraTopics)) {
    snap.knownThreads.add(row.id);
    if (row.state === "approval" || row.state === "pending" || row.state === "answer" || row.state === "done") {
      snap.threadWait.set(row.id, row.state);
    } else if (row.state === "running" || row.state === "queued") {
      snap.threadActive.add(row.id);
    }
    const updated = parseTimestamp(row.topic?.updated_at);
    if (Number.isFinite(updated)) snap.threadUpdatedAt.set(row.id, updated);
    if (String(row.topic?.last_task_status || row.topic?.last_run_status || "").trim().toLowerCase() === "failed") {
      snap.failedThreads.set(row.id, String(row.topic?.updated_at || "failed"));
    }
  }
  const jobInfo = currentJobRows(st, extraTopics);
  for (const row of jobInfo.rows) {
    if (row.waiting) snap.jobWait.set(row.key, row.waiting);
    if (row.unread) snap.jobUnread.add(row.key);
    const updated = parseTimestamp(row.topic?.updated_at);
    if (Number.isFinite(updated)) snap.jobUpdatedAt.set(row.key, updated);
    if (jobInfo.jobEnded(row.jobID) === "failed") {
      snap.failedJobs.add(row.jobID);
    }
  }
  for (const [runID, entry] of jobInfo.finishedRuns) {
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

function isSettledThreadFailureCandidate(
  row: SoloThreadRow,
  awaySinceBound: number,
  returnedBound: number,
  baseline: BaselineSnapshot,
): boolean {
  if (row.state !== "") return false;
  if (baseline.threadActive.has(row.id)) return true;
  const updated = parseTimestamp(row.topic?.updated_at);
  const prevUpdated = baseline.threadUpdatedAt.get(row.id) ?? -Infinity;
  const updatedWhileAway = Number.isFinite(updated) && updated >= awaySinceBound && updated <= returnedBound && updated > prevUpdated;
  if (updatedWhileAway) return true;
  if (!baseline.knownThreads.has(row.id) && Number.isFinite(updated) && updated >= awaySinceBound && updated <= returnedBound) {
    return true;
  }
  return false;
}

async function probeFailedSettledThreads(
  endpointRef: string,
  rows: SoloThreadRow[],
  awaySinceBound: number,
  returnedBound: number,
  baseline: BaselineSnapshot,
): Promise<Map<string, { taskID: string; at: number }>> {
  const verified = new Map<string, { taskID: string; at: number }>();
  const candidates = rows.filter((row) =>
    isSettledThreadFailureCandidate(row, awaySinceBound, returnedBound, baseline),
  );
  if (candidates.length === 0) return verified;
  await Promise.allSettled(
    candidates.map(async (row) => {
      const data: any = await runtimeApiFetchForEndpoint(
        endpointRef,
        `/tasks?topic_id=${encodeURIComponent(row.id)}&limit=1`,
      );
      const latest = Array.isArray(data?.items) ? data.items[0] : null;
      const status = String(latest?.status || "").trim().toLowerCase();
      const taskID = String(latest?.id || "").trim();
      if (status !== "failed" || !taskID) return;
      const finishedAt = parseTimestamp(latest?.finished_at || latest?.created_at);
      verified.set(row.id, { taskID, at: finishedAt });
    }),
  );
  return verified;
}

function computeThreadTransition(
  row: SoloThreadRow,
  awaySinceBound: number,
  returnedBound: number,
  baseline: BaselineSnapshot,
  failures: Map<string, { taskID: string; at: number }>,
): SoloAwayItem["state"] | null {
  const updated = parseTimestamp(row.topic?.updated_at);
  const prevUpdated = baseline.threadUpdatedAt.get(row.id) ?? -Infinity;
  // Strictly enforce the [awaySince, returnedAt] upper bound even during the return refresh:
  // any topic update or completion timestamp strictly after returnedBound occurred after return.
  if (Number.isFinite(updated) && updated > returnedBound) {
    return null;
  }
  const updatedWhileAway = Number.isFinite(updated) && updated >= awaySinceBound && updated <= returnedBound && updated > prevUpdated;

  if (row.state === "approval" || row.state === "pending" || row.state === "answer" || row.state === "done") {
    if (row.state === "done") {
      const doneAt = topicLatestDoneAt(row.id);
      if (Number.isFinite(doneAt) && doneAt > returnedBound) {
        return null;
      }
    }
    if (baseline.threadWait.get(row.id) !== row.state || updatedWhileAway) {
      return row.state;
    }
    return null;
  }
  if (row.state === "") {
    // Only report failed when actual failed task evidence exists (never default settled "" to failed,
    // since viewed done completions and canceled runs also settle to "").
    const failInfo = failures.get(row.id);
    if (failInfo && failInfo.taskID && failInfo.taskID !== baseline.failedThreads.get(row.id)) {
      if (!Number.isFinite(failInfo.at) || failInfo.at <= returnedBound) {
        return "failed";
      }
    }
    const explicitFailed =
      String(row.topic?.last_task_status || row.topic?.last_run_status || "").trim().toLowerCase() === "failed";
    if (explicitFailed) {
      const marker = String(row.topic?.updated_at || "failed");
      if (baseline.failedThreads.get(row.id) !== marker && (!Number.isFinite(updated) || updated <= returnedBound)) {
        return "failed";
      }
    }
  }
  return null;
}

function computeJobTransition(
  row: SoloJobRow,
  awaySinceBound: number,
  returnedBound: number,
  baseline: BaselineSnapshot,
  finishedRuns: Map<string, { id: string; status: string }>,
  jobEnded: (jobID: string) => string,
): SoloAwayItem["state"] | null {
  const updated = parseTimestamp(row.topic?.updated_at);
  const prevUpdated = baseline.jobUpdatedAt.get(row.key) ?? -Infinity;
  if (Number.isFinite(updated) && updated > returnedBound) {
    return null;
  }
  const startedAt = parseTimestamp(row.startedAt);
  if (Number.isFinite(startedAt) && startedAt > returnedBound) {
    return null;
  }
  const updatedWhileAway = Number.isFinite(updated) && updated >= awaySinceBound && updated <= returnedBound && updated > prevUpdated;

  if (row.waiting === "approval" || row.waiting === "answer") {
    if (baseline.jobWait.get(row.key) !== row.waiting || updatedWhileAway) {
      return row.waiting;
    }
    return null;
  }
  if (row.state === "running" || row.state === "queued") {
    return null;
  }
  if (jobEnded(row.jobID) === "failed") {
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
    const doneAt = row.topicID ? topicLatestDoneAt(row.topicID) : -Infinity;
    if (Number.isFinite(doneAt) && doneAt > returnedBound) {
      return null;
    }
    if (!baseline.jobUnread.has(row.key) || updatedWhileAway) {
      return "done";
    }
  }
  return null;
}

function evaluateAwayDigest(
  st: EndpointAwayState,
  extraTopics: any[],
  awaySinceBound: number,
  returnedBound: number,
  baseline: BaselineSnapshot,
  failures: Map<string, { taskID: string; at: number }>,
): SoloAwayDigest | null {
  const items: SoloAwayItem[] = [];
  let threadCount = 0;
  let jobCount = 0;

  for (const row of currentThreadRows(st, extraTopics)) {
    const state = computeThreadTransition(row, awaySinceBound, returnedBound, baseline, failures);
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

  const jobInfo = currentJobRows(st, extraTopics);
  for (const row of jobInfo.rows) {
    const state = computeJobTransition(row, awaySinceBound, returnedBound, baseline, jobInfo.finishedRuns, jobInfo.jobEnded);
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

/**
 * Tracks Solo page presence and window visibility/focus independently of whether `SoloDashboard`
 * (which on phones is a right-side sheet mounted only when opened) is currently mounted.
 */
export function useSoloAwayTracker(options: { active?: () => boolean; topics?: () => any[] } = {}) {
  const pageShown = SystemBackScope();
  const isPageActive = () => (pageShown ? pageShown() : true);
  const isSoloActive = () => (options.active ? options.active() : true);
  const readExtraTopics = () => (options.topics ? options.topics() : []);
  let wasSeeingSolo = false;
  let lastRef = untracked(topicsEndpointRef);
  let fallbackSeededRef = "";

  activeTrackerCount += 1;

  function markLeavingSolo(ref: string) {
    if (!ref) return;
    const st = stateForEndpoint(ref);
    st.lastSoloSeenAt = Date.now();
    st.frozenBaseline = cloneBaseline(st.liveBaseline);
  }

  let sealingToken = 0;
  function trySealReturnWindow(token: number) {
    const win = untracked(activeWindow);
    if (!win || win.token !== token || !win.returnSynced || win.sealed || sealingToken === win.token) return;
    if (!untracked(topicActivityLoaded)) return;
    if (untracked(soloJobsPlaced) && untracked(() => soloThreadsStatus("waiting")) === "loading") return;
    sealingToken = win.token;
    const st = stateForEndpoint(win.endpointRef);
    const extraTopics = untracked(readExtraTopics);
    const offset = topicActivityServerClockOffset();
    const awaySinceBound = win.awaySince + offset;
    const returnedBound = win.returnedAt + offset;
    const rows = untracked(() => currentThreadRows(st, extraTopics));
    void probeFailedSettledThreads(win.endpointRef, rows, awaySinceBound, returnedBound, win.baseline).then((failures) => {
      const cur = untracked(activeWindow);
      if (!cur || cur.token !== win.token || cur.sealed) return;
      const frozenDigest = untracked(() =>
        evaluateAwayDigest(st, readExtraTopics(), awaySinceBound, returnedBound, cur.baseline, failures),
      );
      activeWindow.set({
        ...cur,
        sealed: true,
        frozenDigest,
      });
    });
  }

  function markEnteringSolo(ref: string) {
    if (!ref) return;
    const st = stateForEndpoint(ref);
    if (st.lastSoloSeenAt === null) {
      if (!untracked(soloWorkActive) && fallbackSeededRef !== ref) {
        queueMicrotask(() => {
          if (!wasSeeingSolo || untracked(topicsEndpointRef) !== ref) return;
          if (untracked(soloWorkActive) || fallbackSeededRef === ref) return;
          fallbackSeededRef = ref;
          void syncFallbackSoloSnapshot(ref, st, untracked(readExtraTopics)).then(() => {
            if (wasSeeingSolo && untracked(topicsEndpointRef) === ref && untracked(topicActivityLoaded)) {
              st.liveBaseline = captureCurrentBaseline(st, untracked(readExtraTopics));
            }
          });
        });
      }
      return;
    }
    const awaySince = st.lastSoloSeenAt;
    const returnedAt = Date.now();
    st.lastSoloSeenAt = null;
    const thresholdMs = clampAwayRecapQuietMinutes(untracked(awayRecapQuietMinutes)) * 60_000;
    if (!untracked(awayRecapEnabled) || returnedAt - awaySince < thresholdMs) {
      return;
    }
    const token = ++returnSeq;
    activeWindow.set({
      token,
      endpointRef: ref,
      awaySince,
      returnedAt,
      baseline: cloneBaseline(st.frozenBaseline),
      returnSynced: false,
      sealed: false,
      frozenDigest: null,
      dismissed: false,
    });
    const syncWork = untracked(soloWorkActive)
      ? refreshSoloWorkNow()
      : Promise.allSettled([refreshSoloWorkNow(), syncFallbackSoloSnapshot(ref, st, untracked(readExtraTopics))]);
    void Promise.allSettled([refreshTopicActivity(), syncWork]).then(() => {
      const cur = untracked(activeWindow);
      if (!cur || cur.token !== token || cur.sealed) return;
      activeWindow.set({ ...cur, returnSynced: true });
      trySealReturnWindow(token);
    });
  }

  function syncAttention() {
    const ref = untracked(topicsEndpointRef);
    const seeingNow = Boolean(ref) && untracked(isSoloActive) && untracked(isPageActive) && isVisible() && hasFocus();
    if (ref !== lastRef) {
      if (wasSeeingSolo && lastRef) {
        markLeavingSolo(lastRef);
      }
      lastRef = ref;
      fallbackSeededRef = "";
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

  // Keep live baseline current while the user is actively viewing Solo (including on phone before
  // the SoloDashboard sheet is opened) so pre-existing waiting items are not counted on return.
  effect(() => {
    const ref = topicsEndpointRef();
    void isSoloActive();
    void isPageActive();
    const extraTopics = readExtraTopics();
    void topicActivity();
    void topicActivityLoaded();
    void soloThreadsPlaced();
    void soloJobsPlaced();
    void soloThreads("all");
    void soloJobs("all");
    void soloFinishedRuns();
    void soloThreadsStatus("waiting");
    untracked(() => {
      syncAttention();
      const win = activeWindow();
      if (win && win.returnSynced && !win.sealed) {
        trySealReturnWindow(win.token);
      }
      if (!ref || !wasSeeingSolo) return;
      if (topicActivityLoaded()) {
        const st = stateForEndpoint(ref);
        st.liveBaseline = captureCurrentBaseline(st, extraTopics);
      }
    });
  });

  cleanup(
    onVisibilityChange(() => {
      syncAttention();
      const ref = untracked(topicsEndpointRef);
      if (ref && wasSeeingSolo && untracked(topicActivityLoaded)) {
        const st = stateForEndpoint(ref);
        st.liveBaseline = captureCurrentBaseline(st, untracked(readExtraTopics));
      }
    }),
  );

  cleanup(() => {
    activeTrackerCount = Math.max(0, activeTrackerCount - 1);
    if (wasSeeingSolo && lastRef) {
      if (untracked(topicActivityLoaded)) {
        const st = stateForEndpoint(lastRef);
        st.liveBaseline = captureCurrentBaseline(st, untracked(readExtraTopics));
      }
      markLeavingSolo(lastRef);
      wasSeeingSolo = false;
    }
  });
}

export function useSoloAwayDigest() {
  if (activeTrackerCount === 0) {
    useSoloAwayTracker();
  }

  const digest = computed((): SoloAwayDigest | null => {
    if (!awayRecapEnabled()) return null;
    const win = activeWindow();
    const ref = topicsEndpointRef();
    if (!win || !win.sealed || win.dismissed || !ref || win.endpointRef !== ref) return null;
    return win.frozenDigest;
  });

  return {
    digest,
    dismiss: () => batch(dismissSoloAwayDigest),
  };
}
