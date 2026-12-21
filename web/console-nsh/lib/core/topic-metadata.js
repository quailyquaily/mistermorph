import { cleanup, effect } from "nsh";
import topicIcons from "../generated/topic-icons.js";
import topicIconFills from "../generated/topic-icons-fill.js";
import { isVisible } from "../platform";
import { runtimeApiFetchForEndpoint } from "./context";
import { loadResource, resourceKey } from "./resources";
import { mergeTopicMetadata } from "./topic-metadata-merge.js";

/**
 * How many topics a page of the topic list asks for. One number for the chat's list, Solo's and the
 * poll below: what the poll gets is Solo's first page too, and its cursor says whether older topics
 * are left.
 */
export const TOPIC_PAGE_LIMIT = 50;

export function topicIcon(topic) {
  return topicIcons[topic?.icon] || topicIcons.chat;
}

/** The fill weight of `topicIcon(topic)`: the selected topic's. */
export function topicIconFill(topic) {
  return topicIconFills[topic?.icon] || topicIconFills.chat;
}

// `topics` is a signal of the loaded topics and `endpointRef` an accessor of the endpoint.
// Merge naming results without resetting pagination, selection, or drafts. followsActivity says
// which topics also take a newer updated_at (see mergeTopicMetadata). beginPage, if given, is called
// with the endpoint as the page is asked for; what it returns takes the page that comes.
export function useTopicMetadata(topics, endpointRef, followsActivity = () => false, beginPage = null) {
  let timer;
  let version = 0;
  let loading = false;
  let disposed = false;
  effect(() => {
    endpointRef();
    version += 1;
  });

  async function refresh() {
    const endpoint = endpointRef();
    if (disposed || loading || !isVisible() || !endpoint || !topics().length) return;
    const requestVersion = version;
    const original = new Map(topics().map((topic) => [topic.id, topic]));
    loading = true;
    const takePage = beginPage?.(endpoint);
    try {
      const data = await loadResource(resourceKey("topic-metadata", endpoint), () =>
        runtimeApiFetchForEndpoint(endpoint, `/topics?limit=${TOPIC_PAGE_LIMIT}`)
      );
      if (disposed || version !== requestVersion || endpoint !== endpointRef()) return;
      takePage?.(data);
      const updated = new Map((data?.items || []).map((topic) => [topic.id, topic]));
      const current = topics();
      let changed = false;
      const next = current.map((topic) => {
        if (topic !== original.get(topic.id)) return topic;
        const merged = mergeTopicMetadata(topic, updated.get(topic.id), followsActivity(topic));
        if (merged !== topic) changed = true;
        return merged;
      });
      if (changed) topics.set(next);
    } catch {
      // Keep the current metadata; the next poll will retry.
    } finally {
      loading = false;
    }
  }

  timer = setInterval(refresh, 5000);
  cleanup(() => {
    disposed = true;
    clearInterval(timer);
  });
}
