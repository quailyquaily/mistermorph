// Standalone CanvasSessionHost shared by top-level workbench pages (pages/plugins/PluginCanvasPage.tsx)
// and the Settings › Plugins preview modal (components/settings/PluginsPanel.tsx).
import { effect, untracked } from "nsh";
import { runtimeEndpointByRef } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { todoTopicsEndpointRef } from "../../lib/core/todo-topic.js";
import { topicFromCanvasSession, type CanvasSessionHost, type CanvasSessionStatus } from "../../lib/pluginCanvas";
import { navigate } from "../../lib/router";
import { canvasTopicSessionStatus, rawTopicActivity, refreshTopicActivity, topicsEndpointRef } from "../../lib/topicActivity";

export function createStandaloneCanvasSessionHost(options: {
  endpointRef: () => string;
  /** Optional reactive predicate reporting whether `topicId` exists in a loaded topics list. */
  knownTopic?: (topicId: string) => boolean;
  /** Optional reactive dependency called inside the subscription effect so host topic-list updates push session notifications. */
  track?: () => void;
  /** Optional callback invoked when `watch` inspects an unknown session key. */
  onUnknownWatched?: () => void;
  /** Optional callback invoked right before `open_session` navigates to the target conversation (e.g. closing a preview dialog). */
  onBeforeOpen?: () => void;
}): CanvasSessionHost {
  const listeners = new Set<() => void>();
  const resolvedTopicsEndpoint = () => {
    const ref = String(options.endpointRef() || "").trim();
    if (!ref) return "";
    return String(todoTopicsEndpointRef(ref, runtimeEndpointByRef) || ref);
  };

  effect(() => {
    rawTopicActivity();
    topicsEndpointRef();
    options.endpointRef();
    options.track?.();
    untracked(() => {
      for (const notify of listeners) notify();
    });
  });

  const readStatus = (session: string): CanvasSessionStatus | "" => {
    const id = topicFromCanvasSession(session);
    if (!id) return "";
    const targetRef = untracked(resolvedTopicsEndpoint);
    if (!targetRef || targetRef !== untracked(topicsEndpointRef)) return "";
    const listed = options.knownTopic ? untracked(() => options.knownTopic!(id)) : false;
    return canvasTopicSessionStatus(untracked(rawTopicActivity).get(id), listed);
  };

  return {
    status: readStatus,
    sessionOf: (topicId) => (topicId ? `console:${topicId}` : ""),
    onWatch: (watched) => {
      if (watched.some((key) => topicFromCanvasSession(key) && !readStatus(key))) {
        void refreshTopicActivity();
        options.onUnknownWatched?.();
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
