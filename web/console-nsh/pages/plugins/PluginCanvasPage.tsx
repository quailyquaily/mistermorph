// Standalone top-level Plugin Canvas workbench page (`/e/:endpoint_ref/plugins/:plugin`).
// Renders the plugin's sandboxed HTML page outside any adjacent chat (`inChat={false}`), while
// wiring live `/topics/activity` watching and `open_session` navigation to `/e/:endpoint_ref/chat/:topic_id`.
import { computed, effect, signal, untracked, View } from "nsh";
import { MobileBarSpacer } from "../../components/frame/mobileBar";
import { createStandaloneCanvasSessionHost } from "../../components/plugins/canvasSessionHost";
import { PluginCanvasView } from "../../components/plugins/PluginCanvasView";
import { runtimeApiFetchForEndpoint, runtimeEndpointByRef } from "../../lib/core/context.js";
import { endpointRefFromRouteParam } from "../../lib/core/endpoint-routes.js";
import { todoTopicsEndpointRef } from "../../lib/core/todo-topic.js";
import { currentRoute } from "../../lib/router";
import { useTopicActivity } from "../../lib/topicActivity";

export function PluginCanvasPage() {
  useTopicActivity();

  const endpointRef = computed(() => String(endpointRefFromRouteParam(currentRoute().params.endpoint_ref) || "").trim());
  const pluginName = computed(() => String(currentRoute().params.plugin || "").trim());
  const knownTopics = signal<Set<string>>(new Set());
  let topicsLoadSeq = 0;

  async function loadKnownTopics(ref: string) {
    const seq = ++topicsLoadSeq;
    const topicsRef = String(todoTopicsEndpointRef(ref, runtimeEndpointByRef) || "").trim();
    if (!topicsRef) {
      knownTopics.set(new Set());
      return;
    }
    try {
      const data: any = await runtimeApiFetchForEndpoint(topicsRef, "/topics?limit=200");
      if (seq !== topicsLoadSeq) return;
      const next = new Set<string>();
      for (const item of Array.isArray(data?.items) ? data.items : []) {
        const id = typeof item?.id === "string" ? item.id.trim() : "";
        if (id) next.add(id);
      }
      knownTopics.set(next);
    } catch {
      // Activity entries still report live and finished topics even if /topics fails.
    }
  }

  effect(() => {
    const ref = endpointRef();
    untracked(() => {
      knownTopics.set(new Set());
      if (ref) void loadKnownTopics(ref);
    });
  });

  const sessions = createStandaloneCanvasSessionHost({
    endpointRef,
    knownTopic: (topicId) => knownTopics().has(topicId),
    track: () => void knownTopics(),
    onUnknownWatched: () => {
      const ref = untracked(endpointRef);
      if (ref) void loadKnownTopics(ref);
    },
  });

  return (
    <View class="flex-1 bg-card" testID="plugin-canvas-page">
      <PluginCanvasView
        endpointRef={endpointRef()}
        plugin={pluginName()}
        topicId=""
        inChat={false}
        sessions={sessions}
        class="flex-1 overflow-hidden"
      />
      <MobileBarSpacer />
    </View>
  );
}
