// Plugins (the `plugins` section, /settings/plugins): the selected agent's installed plugins, with
// the open plugin, or the install form, in the page's pane column. Nothing here is a draft: each
// change is sent as it is made.
import { View } from "nsh";
import { isMobile } from "../../../lib/shell";
import { PluginsPanel } from "../../../components/settings/PluginsPanel";
import type { PaneTarget } from "../../../components/settings/PaneTarget";
import type { SettingsStore } from "../store";

export function PluginsSection(props: { s: SettingsStore; pane: PaneTarget }) {
  return (
    <View class="gap-5" testID="settings-plugins">
      <PluginsPanel endpointRef={props.s.settingsEndpointRef()} mobile={isMobile()} paneTarget={props.pane} />
    </View>
  );
}
