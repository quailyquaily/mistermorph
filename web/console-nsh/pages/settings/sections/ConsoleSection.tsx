// Remote access: the remote agents this console connects to, remote control, and the Web Console
// panel: its sign-in (the password) first, then the deployment settings.
import type { JSX } from "nsh";
import { View } from "nsh";
import { CONSOLE_DEPLOYMENT_CONFIG_GROUPS, REMOTE_CONTROL_CONFIG_GROUPS } from "../../../lib/core/config-field-groups.js";
import { currentRoute, locationOf, navigate } from "../../../lib/router";
import { isMobile } from "../../../lib/shell";
import { ConfigSettingsPanel, type ConfigGroup } from "../../../components/settings/ConfigSettingsPanel";
import { ConsoleEndpointsPanel } from "../../../components/settings/ConsoleEndpointsPanel";
import { ConsolePasswordPanel } from "../../../components/settings/ConsolePasswordPanel";
import type { PaneTarget } from "../../../components/settings/PaneTarget";
import type { SettingsStore } from "../store";

export function ConsoleSection(props: { s: SettingsStore; pane: PaneTarget }) {
  const s = props.s;
  const configPanel = (groups: ConfigGroup[], lead?: JSX.Element) => (
    <ConfigSettingsPanel
      groups={groups}
      lead={lead}
      values={s.consoleConfigValues()}
      fieldStates={s.consoleFieldStates()}
      loading={s.consoleLoading()}
      saving={s.consoleSaving() && s.consoleSavingTarget() === "config"}
      saveScope="console"
      onSave={(update) => void s.saveConfigSettings("console", update)}
    />
  );
  // ?add=agent (from the agent switcher) opens the add pane; then the query goes.
  const consumeAddRequest = () => {
    const now = currentRoute();
    const { add: _add, ...query } = now.query;
    void navigate(locationOf(now.path, query), { replace: true });
  };
  return (
    <View class="gap-5" testID="settings-console">
      <ConsoleEndpointsPanel
        endpoints={s.consoleEndpoints()}
        runtimeEndpoints={s.consoleRuntimeEndpoints()}
        loading={s.consoleLoading() || !s.consoleSettingsLoaded()}
        saving={s.consoleSaving()}
        addRequested={currentRoute().query.add === "agent"}
        mobile={isMobile()}
        paneTarget={props.pane}
        onAddOpened={consumeAddRequest}
        onSave={(values, onComplete, options) => void s.saveConsoleCollection("endpoints", values, onComplete, options)}
      />
      {configPanel(REMOTE_CONTROL_CONFIG_GROUPS as ConfigGroup[])}
      {configPanel(
        CONSOLE_DEPLOYMENT_CONFIG_GROUPS as ConfigGroup[],
        <ConsolePasswordPanel
          configured={s.consolePasswordConfigured()}
          saving={s.consoleSaving() && s.consoleSavingTarget() === "config"}
          onSave={(values) => void s.saveConfigSettings("console", values)}
        />,
      )}
    </View>
  );
}
