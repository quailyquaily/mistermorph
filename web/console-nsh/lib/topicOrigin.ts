// Where a topic was opened from, when that is one of Solo's overview pages (FT215): the way back from
// it (the bar's arrow, the list's "Back", Android's Back, iOS's swipe) then returns there, with its
// selection (in the address) and its place (lib/scrollMemory.ts), instead of to Solo or the topic
// list. It is read off the navigations the router commits, never put into the history: a topic opened
// any other way (a link, a reload, the list) has no such place, and goes back as before.
import { endpointRefFromRouteParam } from "./core/endpoint-routes.js";

export interface TopicOrigin {
  /** The agent, as its routes name it. */
  endpointRef: string;
  topicID: string;
  /** The overview page, with its selection. */
  location: string;
  page: "soloThreads" | "soloJobs";
}

/** What is read of a route. */
export interface OriginRoute {
  page: string;
  fullPath: string;
  params: Record<string, string>;
}

const endpointOf = (route: OriginRoute) => endpointRefFromRouteParam(route.params.endpoint_ref);
const topicOf = (route: OriginRoute) => (route.page === "chat" || route.page === "context" ? String(route.params.topic_id || "").trim() : "");

/** The origin after a navigation from `from` to `to`. */
export function nextTopicOrigin(origin: TopicOrigin | null, from: OriginRoute | null, to: OriginRoute): TopicOrigin | null {
  const topicID = topicOf(to);
  const endpointRef = endpointOf(to);
  if (!topicID) return null;
  if (from && (from.page === "soloThreads" || from.page === "soloJobs") && to.page === "chat" && topicID !== "_solo" && endpointOf(from) === endpointRef) {
    return { endpointRef, topicID, location: from.fullPath, page: from.page };
  }
  // Within the topic (its context page and back).
  return origin && origin.topicID === topicID && origin.endpointRef === endpointRef ? origin : null;
}
