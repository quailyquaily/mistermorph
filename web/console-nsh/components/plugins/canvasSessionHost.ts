// Standalone CanvasSessionHost shared by top-level workbench pages (pages/plugins/PluginCanvasPage.tsx)
// and the Settings › Plugins preview modal (components/settings/PluginsPanel.tsx).
import { cleanup, computed, effect, signal, untracked } from "nsh";
import { runtimeApiFetchForEndpoint, runtimeEndpointByRef } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { todoTopicsEndpointRef } from "../../lib/core/todo-topic.js";
import { topicFromCanvasSession, type CanvasSessionHost, type CanvasSessionStatus } from "../../lib/pluginCanvas";
import { navigate } from "../../lib/router";
import { canvasTopicSessionStatus, rawTopicActivity, refreshTopicActivity, topicsEndpointRef, useTopicActivity } from "../../lib/topicActivity";

const TOPIC_LOOKUP_PAGE_LIMIT = 200;
const MAX_TOPIC_LOOKUP_PAGES = 50;

export function createStandaloneCanvasSessionHost(options: {
  endpointRef: () => string;
  /** Optional callback invoked right before `open_session` navigates to the target conversation (e.g. closing a preview dialog). */
  onBeforeOpen?: () => void;
}): CanvasSessionHost {
  useTopicActivity();

  const listeners = new Set<() => void>();
  const resolvedTopicsEndpoint = computed(() => {
    const ref = String(options.endpointRef() || "").trim();
    if (!ref) return "";
    return String(todoTopicsEndpointRef(ref, runtimeEndpointByRef) || "").trim();
  });

  const knownTopics = signal<Set<string>>(new Set());
  let disposed = false;
  let boundTopicsRef = "";
  let loadSeq = 0;
  let known = new Set<string>();
  let nextCursor = "";
  let pagesRead = 0;
  let firstPageLoaded = false;
  let activeRunId = 0;
  let loadingPromise: Promise<void> | null = null;
  let rerunQueued = false;
  let refreshFirstPageQueued = false;
  let watchedIds: string[] = [];

  cleanup(() => {
    disposed = true;
    loadSeq += 1;
  });

  const hasUnresolvedWatched = () =>
    watchedIds.some((id) => !untracked(rawTopicActivity).has(id) && !known.has(id));

  function mergePageItems(items: unknown) {
    let added = false;
    for (const item of Array.isArray(items) ? items : []) {
      const id = typeof item?.id === "string" ? item.id.trim() : "";
      if (id && !known.has(id)) {
        known.add(id);
        added = true;
      }
    }
    if (added) knownTopics.set(new Set(known));
  }

  function pumpTopics(topicsRef: string) {
    if (disposed || !topicsRef || topicsRef !== boundTopicsRef) return;
    if (loadingPromise) {
      rerunQueued = true;
      return;
    }
    const seq = loadSeq;
    const runId = ++activeRunId;
    rerunQueued = false;
    loadingPromise = (async () => {
      try {
        if (!firstPageLoaded) {
          refreshFirstPageQueued = false;
          const first: any = await runtimeApiFetchForEndpoint(topicsRef, `/topics?limit=${TOPIC_LOOKUP_PAGE_LIMIT}`);
          if (disposed || seq !== loadSeq) return;
          mergePageItems(first?.items);
          nextCursor = typeof first?.next_cursor === "string" ? first.next_cursor.trim() : "";
          pagesRead = 1;
          firstPageLoaded = true;
        }

        while (nextCursor && pagesRead < MAX_TOPIC_LOOKUP_PAGES && hasUnresolvedWatched()) {
          const cursor = nextCursor;
          const page: any = await runtimeApiFetchForEndpoint(
            topicsRef,
            `/topics?limit=${TOPIC_LOOKUP_PAGE_LIMIT}&cursor=${encodeURIComponent(cursor)}`,
          );
          if (disposed || seq !== loadSeq) return;
          pagesRead += 1;
          mergePageItems(page?.items);
          const after = typeof page?.next_cursor === "string" ? page.next_cursor.trim() : "";
          nextCursor = after && after !== cursor ? after : "";
        }

        if (refreshFirstPageQueued) {
          refreshFirstPageQueued = false;
          if (hasUnresolvedWatched()) {
            const first: any = await runtimeApiFetchForEndpoint(topicsRef, `/topics?limit=${TOPIC_LOOKUP_PAGE_LIMIT}`);
            if (disposed || seq !== loadSeq) return;
            mergePageItems(first?.items);
          }
        }
      } catch {
        // Activity entries still report live and finished topics even if /topics fails.
      } finally {
        if (activeRunId === runId) loadingPromise = null;
        if (!disposed && seq === loadSeq && topicsRef === boundTopicsRef && rerunQueued) {
          rerunQueued = false;
          pumpTopics(topicsRef);
        }
      }
    })();
  }

  effect(() => {
    const topicsRef = resolvedTopicsEndpoint();
    untracked(() => {
      if (topicsRef === boundTopicsRef) return;
      boundTopicsRef = topicsRef;
      loadSeq += 1;
      known = new Set();
      knownTopics.set(new Set());
      nextCursor = "";
      pagesRead = 0;
      firstPageLoaded = false;
      activeRunId += 1;
      loadingPromise = null;
      rerunQueued = false;
      refreshFirstPageQueued = false;
      if (topicsRef) pumpTopics(topicsRef);
    });
  });

  effect(() => {
    rawTopicActivity();
    topicsEndpointRef();
    resolvedTopicsEndpoint();
    knownTopics();
    untracked(() => {
      for (const notify of listeners) notify();
    });
  });

  const readStatus = (session: string): CanvasSessionStatus | "" => {
    const id = topicFromCanvasSession(session);
    if (!id) return "";
    const targetRef = untracked(resolvedTopicsEndpoint);
    if (!targetRef || targetRef !== untracked(topicsEndpointRef)) return "";
    return canvasTopicSessionStatus(untracked(rawTopicActivity).get(id), untracked(knownTopics).has(id));
  };

  return {
    status: readStatus,
    sessionOf: (topicId) => (topicId ? `console:${topicId}` : ""),
    onWatch: (watched) => {
      watchedIds = watched.map(topicFromCanvasSession).filter(Boolean);
      if (watched.some((key) => topicFromCanvasSession(key) && !readStatus(key))) {
        void refreshTopicActivity();
        const topicsRef = untracked(resolvedTopicsEndpoint);
        if (topicsRef) {
          if (firstPageLoaded) refreshFirstPageQueued = true;
          pumpTopics(topicsRef);
        }
      }
    },
    subscribe: (notify) => {
      listeners.add(notify);
      return () => void listeners.delete(notify);
    },
    open: (session) => {
      const id = topicFromCanvasSession(session);
      const ref = String(untracked(options.endpointRef) || "").trim();
      if (!id || !ref) return;
      options.onBeforeOpen?.();
      const target = endpointRoutePath(ref, `/chat/${encodeURIComponent(id)}`);
      if (target) void navigate(target);
    },
  };
}
