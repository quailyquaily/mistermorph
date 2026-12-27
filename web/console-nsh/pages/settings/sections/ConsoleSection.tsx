// Remote access: the remote agents this console connects to, remote control, and the Web Console
// panel: its sign-in (the password) first, then the deployment settings.
import type { JSX } from "nsh";
import { cleanup, computed, effect, signal, Text, View } from "nsh";
import { CONSOLE_DEPLOYMENT_CONFIG_GROUPS, REMOTE_CONTROL_CONFIG_GROUPS } from "../../../lib/core/config-field-groups.js";
import { useNotice } from "../../../lib/core/notices.js";
import { copyText } from "../../../lib/platform";
import { currentRoute, locationOf, navigate } from "../../../lib/router";
import { isMobile } from "../../../lib/shell";
import { Button, StatusMark } from "../../../components/ui";
import { CARD_CORNERS } from "../../../components/corners";
import { ConfigSettingsPanel, type ConfigGroup } from "../../../components/settings/ConfigSettingsPanel";
import { ConsoleDevicesPanel } from "../../../components/settings/ConsoleDevicesPanel";
import { ConsoleEndpointsPanel } from "../../../components/settings/ConsoleEndpointsPanel";
import { ConsolePairingPanel } from "../../../components/settings/ConsolePairingPanel";
import { ConsolePasswordPanel } from "../../../components/settings/ConsolePasswordPanel";
import { t } from "../../../components/settings/DialogShell";
import type { PaneTarget } from "../../../components/settings/PaneTarget";
import type { SettingsStore } from "../store";

const RELAY_POLL_CONNECTING_MS = 1500;
const RELAY_POLL_SETTLED_MS = 5000;

export function ConsoleSection(props: { s: SettingsStore; pane: PaneTarget }) {
  const s = props.s;
  const notice = useNotice();
  const copied = signal(false);
  let copyResetTimer: ReturnType<typeof setTimeout> | null = null;
  cleanup(() => {
    if (copyResetTimer !== null) clearTimeout(copyResetTimer);
  });

  // The tunnel's state is live: it connects after a save, drops when the relay goes away, and comes
  // back on a retry. While it is enabled and this section is open, keep reading it: quickly while
  // it is connecting, slowly once it has settled, so a later drop or recovery still shows.
  const relayPollDelay = computed(() => {
    const st = s.consoleRelayStatus();
    if (!st.enabled || st.state === "replaced") return 0;
    return st.state === "connecting" ? RELAY_POLL_CONNECTING_MS : RELAY_POLL_SETTLED_MS;
  });
  effect(() => {
    const delay = relayPollDelay();
    if (delay <= 0) return;
    const timer = setInterval(() => {
      void s.refreshConsoleRelayStatus();
    }, delay);
    cleanup(() => clearInterval(timer));
  });

  const remoteControlGroups = computed<ConfigGroup[]>(() => {
    const inst = s.consoleRelayStatus().instance_id;
    return (REMOTE_CONTROL_CONFIG_GROUPS as ConfigGroup[]).map((group) => ({
      ...group,
      fields: group.fields.map((field) =>
        field.path === "server.relay.endpoint_id" && inst ? { ...field, placeholder: inst } : field,
      ),
    }));
  });

  const relayStatusMark = () => {
    const state = s.consoleRelayStatus().state;
    if (state === "connected") return "on" as const;
    if (state === "connecting") return "pending" as const;
    if (state === "error" || state === "replaced") return "error" as const;
    return "off" as const;
  };

  const relayStatusLabel = () => {
    const state = s.consoleRelayStatus().state;
    if (state === "connected") return t("remote_relay_status_connected");
    if (state === "connecting") return t("remote_relay_status_connecting");
    if (state === "replaced") return t("remote_relay_status_replaced");
    if (state === "error") return t("remote_relay_status_error");
    return t("remote_relay_status_disabled");
  };

  async function handleCopyRelayURL() {
    const url = s.consoleRelayStatus().endpoint_url;
    if (!url) return;
    try {
      await copyText(url);
      copied.set(true);
      if (copyResetTimer !== null) clearTimeout(copyResetTimer);
      copyResetTimer = setTimeout(() => {
        copyResetTimer = null;
        copied.set(false);
      }, 2000);
    } catch {
      notice.error(t("contacts_copy_failed"));
    }
  }

  const relayStatusFoot = (
    <If when={s.consoleRelayStatus().enabled || Boolean(s.consoleRelayStatus().endpoint_url)}>
      <View class="gap-2" testID="console-relay-status">
        <View class="flex-row items-center justify-between gap-3">
          <Text class="text-xs text-(--text-xs) font-medium text-subtle">{t("remote_relay_tunnel")}</Text>
          <View class="flex-row items-center gap-1.5">
            <StatusMark state={relayStatusMark()} />
            <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="console-relay-status-label">
              {relayStatusLabel()}
            </Text>
          </View>
        </View>
        <If when={Boolean(s.consoleRelayStatus().error)}>
          <Text class="text-xs text-(--text-xs) text-danger" testID="console-relay-error">
            {s.consoleRelayStatus().error}
          </Text>
        </If>
        <If when={s.consoleRelayStatus().state === "replaced"}>
          <View class="flex-row items-center justify-end">
            <Button
              variant="outlined"
              size="xs"
              label={t("remote_pairing_use_this_computer")}
              onPress={() => void s.reconnectConsolePairing()}
              testID="console-relay-reconnect"
            />
          </View>
        </If>
        <If when={Boolean(s.consoleRelayStatus().endpoint_url)}>
          <View class={`flex-row items-center justify-between gap-3 ${CARD_CORNERS} border border-line-soft bg-paper px-3 py-2.5`}>
            <View class="min-w-0 flex-1 gap-0.5">
              <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("remote_relay_endpoint_url")}</Text>
              <Text class="font-mono text-xs text-(--text-xs) text-foreground line-clamp-1" testID="console-relay-endpoint-url">
                {s.consoleRelayStatus().endpoint_url}
              </Text>
            </View>
            <Button
              variant="outlined"
              size="xs"
              pill
              label={copied() ? t("settings_env_managed_copied") : t("action_copy")}
              onPress={() => void handleCopyRelayURL()}
              testID="console-relay-copy-url"
            />
          </View>
        </If>
      </View>
    </If>
  );

  const configPanel = (groups: ConfigGroup[], lead?: JSX.Element, foot?: JSX.Element) => (
    <ConfigSettingsPanel
      groups={groups}
      lead={lead}
      foot={foot}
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
      <ConsolePairingPanel s={s} />
      <ConfigSettingsPanel
        groups={remoteControlGroups()}
        foot={relayStatusFoot}
        values={s.consoleConfigValues()}
        fieldStates={s.consoleFieldStates()}
        loading={s.consoleLoading()}
        saving={s.consoleSaving() && s.consoleSavingTarget() === "config"}
        saveScope="console"
        onSave={(update) => void s.saveConfigSettings("console", update)}
      />
      {configPanel(
        CONSOLE_DEPLOYMENT_CONFIG_GROUPS as ConfigGroup[],
        <ConsolePasswordPanel
          configured={s.consolePasswordConfigured()}
          saving={s.consoleSaving() && s.consoleSavingTarget() === "config"}
          onSave={(values) => void s.saveConfigSettings("console", values)}
        />,
      )}
      <ConsoleDevicesPanel revision={s.consoleDevicesRevision()} onRevoked={() => void s.refreshConsolePairingStatus()} />
    </View>
  );
}
