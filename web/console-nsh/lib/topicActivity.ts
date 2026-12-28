// What the topics' tasks do now (GET /topics/activity), one answer for every view that shows it: the
// chat page's topic list, Solo's dashboard and its overview pages. One poll while any of them is on
// screen, and one tracker (lib/core/topic-activity.js) with the session's baselines and
// acknowledgements, so going from one of them to another neither forgets nor acknowledges anything.
// It is of one endpoint at a time, the one whose topics the selected agent lists; another's answer, or
// an older one, never lands.
//
// A completion is acknowledged by the topic itself being viewed, which only a conversation knows: it
// says so (`viewed`). Looking at a list, a summary or a title is not viewing the topic.
import { cleanup, computed, effect, signal, untracked } from "nsh";
import { endpointState, runtimeApiFetchForEndpoint, runtimeEndpointByRef } from "./core/context.js";
import { todoTopicsEndpointRef } from "./core/todo-topic.js";
import { canvasTopicSessionStatus as mapCanvasTopicSessionStatus, createTopicActivityTracker, rawTopicActivitySignature, topicActivitySignature } from "./core/topic-activity.js";
import type { CanvasSessionStatus } from "./pluginCanvas";
import { canReadLiveWindowAttention, hasFocus, isDesktop, isVisible, onVisibilityChange, readLiveWindowAttention } from "./platform";
import { authState } from "./stores/index.js";

const REFRESH_INTERVAL_MS = 5000;

const tracker = createTopicActivityTracker();
const current = signal<Map<string, any>>(new Map());
let currentKey = "";
const rawCurrent = signal<Map<string, any>>(new Map());
let rawCurrentKey = "";
const latestDoneTimestamps = new Map<string, number>();
let serverClockOffsetMs = 0;
const answered = signal(false);
const failure = signal("");
/** The views on screen that follow the activity, and what each says is being viewed. */
const viewers = signal<(() => string)[]>([]);
const followed = computed(() => viewers().length > 0);

/** The agent whose topics the selected endpoint lists ("" when it lists none), as the chat page has it. */
export const topicsEndpointRef = computed(() => String(todoTopicsEndpointRef(endpointState.selectedRef, runtimeEndpointByRef) || ""));
/** Each topic's activity, by its ID (topic-activity.js `snapshot`). */
export const topicActivity = () => current();
/** Every topic returned by `/topics/activity` (including idle/terminal topics omitted from `snapshot`). */
export const rawTopicActivity = () => rawCurrent();
/** Maps a raw `/topics/activity` entry (and optional topic-list existence flag) to a Canvas session status. */
export const canvasTopicSessionStatus = (entry: any, exists = false): CanvasSessionStatus | "" =>
  mapCanvasTopicSessionStatus(entry, exists) as CanvasSessionStatus | "";
/** Latest reported `latest_done_at` timestamp (ms) for `topicID`, or -Infinity when unknown. */
export const topicLatestDoneAt = (topicID: string) => latestDoneTimestamps.get(String(topicID || "").trim()) ?? -Infinity;
/** Estimated `serverNow - clientNow` offset (ms) from the latest `/topics/activity` response (0 when `now` is absent). */
export const topicActivityServerClockOffset = () => serverClockOffsetMs;
/** Whether this endpoint's activity has come at least once. */
export const topicActivityLoaded = () => answered();
/** Why the last look failed ("" when it did not): what it said before stays. */
export const topicActivityError = () => failure();

function publish() {
  const next = tracker.snapshot();
  const key = topicActivitySignature(next);
  if (key !== currentKey) {
    currentKey = key;
    current.set(next);
  }
  const rawNext = tracker.entries();
  const rawKey = rawTopicActivitySignature(rawNext);
  if (rawKey !== rawCurrentKey) {
    rawCurrentKey = rawKey;
    rawCurrent.set(rawNext);
  }
}

/** The topic shown in the current conversation, independently of window attention. */
function shownTopicID() {
  for (const viewed of untracked(viewers)) {
    const id = untracked(viewed);
    if (id) return id;
  }
  return "";
}

let boundRef = "";
/** Takes up the endpoint: another one's activity, baselines and acknowledgements are gone. */
function bind(ref: string) {
  if (ref === boundRef) return;
  boundRef = ref;
  tracker.setEndpoint(ref);
  latestDoneTimestamps.clear();
  serverClockOffsetMs = 0;
  answered.set(false);
  failure.set("");
  publish();
}

/** A desktop reads the window at the point of acknowledgement, not from a possibly missed event. */
async function liveViewedTopicID() {
  const shown = shownTopicID();
  if (!shown) return "";
  const attention = await readLiveWindowAttention();
  // Don't acknowledge either conversation if the user switched while the request was in flight.
  return attention?.visible && attention.focused && shownTopicID() === shown ? shown : "";
}

function cachedViewedTopicID() {
  return isVisible() && hasFocus() ? shownTopicID() : "";
}

/** Opening a conversation or interacting in it on desktop is direct evidence of a view, even
 *  when the window attention check says otherwise. Remember shown replies by task ID even if
 *  activity has yet to report them. Not for passive navigation. */
export function acknowledgeExplicitTopicView(ref: string, id: string, taskIDs?: string[]) {
  if (!isDesktop() || !ref || ref !== boundRef || ref !== untracked(topicsEndpointRef) || shownTopicID() !== id) return;
  if (taskIDs) tracker.acknowledgeCompletions(id, taskIDs);
  else tracker.acknowledge(id);
  publish();
}

/** The topic being viewed is acknowledged, now. */
export function acknowledgeViewedTopic() {
  const ack = (id: string) => {
    tracker.acknowledge(id);
    publish();
  };
  if (!canReadLiveWindowAttention()) return ack(cachedViewedTopicID());
  const ref = boundRef;
  void liveViewedTopicID().then((id) => {
    if (id && ref === boundRef && ref === untracked(topicsEndpointRef)) ack(id);
  });
}

let asking = 0;
/** Asks the runtime now. */
export async function refreshTopicActivity() {
  const ref = untracked(topicsEndpointRef);
  if (!untracked(followed)) return;
  bind(ref);
  if (!ref) return;
  const request = tracker.beginRequest();
  asking += 1;
  const here = () => untracked(followed) && boundRef === ref && untracked(topicsEndpointRef) === ref;
  try {
    const live = canReadLiveWindowAttention();
    // Native visibility can be stale or the host can fail to answer, even while Solo is shown.
    // A mounted desktop view must still learn what is running. Window attention only decides
    // whether a reply was viewed, not whether it can appear in the dashboard.
    if (!isDesktop() && !isVisible()) return;
    if (!here() || !tracker.isLatest(request)) return;
    const data = await runtimeApiFetchForEndpoint(ref, "/topics/activity");
    if (!here() || !tracker.isLatest(request)) return;
    // Before the window is asked below: that is not part of how long the runtime took.
    const elapsed = tracker.elapsed();
    const viewed = live ? await liveViewedTopicID() : cachedViewedTopicID();
    if (!here()) return;
    const clientReceivedAt = Date.now();
    if (!tracker.apply(request, data?.topics, viewed, { serverNow: data?.now, elapsed })) {
      if (tracker.isLatest(request)) failure.set("-");
      return;
    }
    const parsedServerNow = Date.parse(String(data?.now || ""));
    serverClockOffsetMs = Number.isFinite(parsedServerNow) ? parsedServerNow - clientReceivedAt : 0;
    latestDoneTimestamps.clear();
    if (Array.isArray(data?.topics)) {
      for (const item of data.topics) {
        const id = typeof item?.id === "string" ? item.id.trim() : "";
        const doneAt = Date.parse(String(item?.latest_done_at || ""));
        if (id && Number.isFinite(doneAt)) {
          latestDoneTimestamps.set(id, doneAt);
        }
      }
    }
    answered.set(true);
    failure.set("");
    publish();
  } catch (error) {
    // A failed look leaves the baselines, the acknowledgements and what is known as they were.
    if (here() && tracker.isLatest(request)) failure.set(String((error as Error)?.message || "").trim() || "-");
  } finally {
    asking -= 1;
  }
}

/**
 * Follows activity while the component lives. `shown` says which conversation is on screen,
 * or "" for none; the tracker checks window attention separately before treating it as viewed.
 */
export function useTopicActivity(shown: () => string = () => "") {
  viewers.set([...untracked(viewers), shown]);
  cleanup(() => {
    viewers.set(untracked(viewers).filter((item) => item !== shown));
  });
  // Once the component is up: what it reads is there then. (The first one has been asked for above.)
  effect(() => {
    untracked(() => {
      if (asking === 0) void refreshTopicActivity();
    });
  });
}

effect(() => {
  const ref = topicsEndpointRef();
  if (!followed()) {
    // Nobody follows: what is still on its way lands nowhere.
    untracked(() => void tracker.beginRequest());
    return;
  }
  untracked(() => {
    if (ref === boundRef) return;
    bind(ref);
    void refreshTopicActivity();
  });
  if (!ref) return;
  // Not while an answer is on its way: only the latest request's answer is taken, so on a
  // connection slower than the interval a new request each tick would leave none to take.
  const timer = setInterval(() => {
    if (asking === 0) void refreshTopicActivity();
  }, REFRESH_INTERVAL_MS);
  cleanup(() => clearInterval(timer));
});

// The session ended: the next one starts from its own baselines.
effect(() => {
  if (authState.token) return;
  untracked(() => bind(""));
});

onVisibilityChange(() => {
  if (!untracked(followed)) return;
  acknowledgeViewedTopic();
  if (isVisible()) void refreshTopicActivity();
});
