// Standalone top-level Plugin Canvas workbench page (`/e/:endpoint_ref/plugins/:plugin`).
// Renders the plugin's sandboxed HTML page outside any adjacent chat (`inChat={false}`), while
// wiring live `/topics/activity` watching and `open_session` navigation to `/e/:endpoint_ref/chat/:topic_id`.
import { computed, View } from "nsh";
import { MobileBarSpacer } from "../../components/frame/mobileBar";
import { createStandaloneCanvasSessionHost } from "../../components/plugins/canvasSessionHost";
import { PluginCanvasView } from "../../components/plugins/PluginCanvasView";
import { endpointRefFromRouteParam } from "../../lib/core/endpoint-routes.js";
import { currentRoute } from "../../lib/router";

export function PluginCanvasPage() {
  const endpointRef = computed(() => String(endpointRefFromRouteParam(currentRoute().params.endpoint_ref) || "").trim());
  const pluginName = computed(() => String(currentRoute().params.plugin || "").trim());
  const sessions = createStandaloneCanvasSessionHost({ endpointRef });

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
