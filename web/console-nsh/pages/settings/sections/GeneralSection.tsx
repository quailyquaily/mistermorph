// General: this device's own settings, the same whichever agent is selected: the interface language,
// the chat and composer modes, the theme and the font size, notifications, the desktop app's network proxy, the console session,
// and, in a web browser, installing the selected agent as an app. Setup is opened again from here too:
// its steps are this device's appearance and the selected agent's own.
import { Text, untracked, View } from "nsh";
import { Button } from "../../../components/ui";
import { localeState, voiceVisualState } from "../../../lib/stores/index.js";
import { VOICE_VISUALS } from "../../../lib/stores/voiceVisualStore.js";
import { ChatModeSetting } from "../../../components/settings/ChatModeSetting";
import { ComposerModeSetting } from "../../../components/settings/ComposerModeSetting";
import { SettingSelect } from "../../../components/settings/SettingFields";
import { FontSizeSetting } from "../../../components/settings/FontSize";
import { ThemeSetting } from "../../../components/settings/ThemePicker";
import { NetworkProxySetting } from "../../../components/settings/NetworkProxySetting";
import { SettingsAppPanel } from "../../../components/settings/SettingsAppPanel";
import { TopicNotificationSetting } from "../../../components/settings/TopicNotificationSetting";
import { InlineNotice } from "../../../components/settings/DialogShell";
import { settingControlBox, SettingRow, SettingsCard } from "../../../components/settings-page/parts";
import { endpointRefFromRouteParam } from "../../../lib/core/endpoint-routes.js";
import { setupReentryPath } from "../../../lib/core/setup.js";
import { currentRoute, navigate } from "../../../lib/router";
import { isMobile } from "../../../lib/shell";
import { hasFeature, isBrowser } from "../../../lib/platform";
import type { SettingsStore } from "../store";
import { t } from "../i18n";

// The interface languages with the Vue selector's emblems (AppLanguageSelector), the ones this
// console has strings for.
const LANGUAGES = [
  { title: "🗽 English", value: "en" },
  { title: "🐼 简体中文", value: "zh" },
  { title: "🧋 繁體中文（台灣）", value: "zh-tw" },
  { title: "🌸 日本語", value: "ja" },
  { title: "💃 Español", value: "es" },
  { title: "🐯 한국어", value: "ko" },
  { title: "🥐 Français", value: "fr" },
];

/** A row's control at the right (`.settings-console-control`): at least 180pt, full width on phones. */
const control = () => (isMobile() ? "self-stretch" : "min-w-[180px]");

/**
 * Setup, for an agent that is set up already: opens its steps again with what is saved. It is the
 * agent of this page's address, never another one; an agent whose settings cannot be read or changed
 * here has no setup to run, and the row says why.
 */
function RunSetupRow(props: { s: SettingsStore }) {
  const s = props.s;
  const endpointRef = () => endpointRefFromRouteParam(currentRoute().params.endpoint_ref);
  const blocked = () => {
    if (!endpointRef()) return t("msg_select_endpoint");
    if (s.agentSettingsUnsupported()) return t("settings_agent_endpoint_unsupported");
    return s.agentSettingsReadOnly() ? s.agentSettingsReadOnlyMessage() : "";
  };
  const failed = () => (s.agentLoading() || blocked() ? "" : s.agentSettingsError());
  return (
    <SettingRow
      title={t("settings_setup_row_title")}
      note={t("settings_setup_row_note")}
      status={
        <If when={blocked() || failed()}>
          <InlineNotice type="warning" text={blocked() || failed()} testID="settings-setup-blocked" />
        </If>
      }
      testID="settings-setup"
    >
      <If
        when={!failed()}
        else={
          <Button
            variant="outlined"
            size="md"
            class={control()}
            label={t("setup_action_retry")}
            onPress={() => s.ensureSettingsSectionData("general")}
            testID="settings-setup-retry"
          />
        }
      >
        <Button
          variant="outlined"
          size="md"
          class={control()}
          label={t("settings_setup_action")}
          disabled={!s.agentSettingsLoaded() || s.agentLoading() || s.agentSaving() || blocked() !== ""}
          onPress={() => void navigate(setupReentryPath(untracked(endpointRef)))}
          testID="settings-setup-open"
        />
      </If>
    </SettingRow>
  );
}

export function GeneralSection(props: { s: SettingsStore }) {
  const s = props.s;
  return (
    <View class="gap-4" testID="settings-general">
      <SettingsCard title={s.selectedSection()?.title} list>
        <View>
          <SettingRow first title={t("settings_language_title")} note={t("settings_language_hint")}>
            <View class={settingControlBox()}>
              <SettingSelect
                value={localeState.lang}
                options={LANGUAGES}
                onChange={(value) => localeState.setLanguage(value)}
                label={t("settings_language_title")}
                testID="settings-language"
              />
            </View>
          </SettingRow>
          <ChatModeSetting />
          <ComposerModeSetting />
          <ThemeSetting />
          <FontSizeSetting />
          <SettingRow title={t("settings_voice_visual_title")} note={t("settings_voice_visual_hint")}>
            <View class={settingControlBox()}>
              <SettingSelect
                value={voiceVisualState.visual}
                options={VOICE_VISUALS.map((visual) => ({ title: t(`settings_voice_visual_${visual}`), value: visual }))}
                onChange={(value) => voiceVisualState.setVisual(value)}
                label={t("settings_voice_visual_title")}
                testID="settings-voice-visual"
              />
            </View>
          </SettingRow>
          <RunSetupRow s={s} />
          <View class="border-t border-line-soft">
            <TopicNotificationSetting />
          </View>
          {/* The desktop app's own proxy setting: only a host that has it shows the row. */}
          <If when={hasFeature("networkProxy")}>
            <NetworkProxySetting />
          </If>
          <SettingRow title={t("settings_session_title")} note={t("settings_session_hint")}>
            <Button
              variant="outlined"
              size="md"
              class={`${control()} border-danger/35 hover:border-danger/60`}
              loading={s.loggingOut()}
              onPress={() => void s.logout()}
              testID="settings-logout"
            >
              <If when={!s.loggingOut()}>
                <Text class="text-sm text-(--text-sm) font-medium text-danger">{t("action_logout")}</Text>
              </If>
            </Button>
          </SettingRow>
        </View>
      </SettingsCard>
      {/* The desktop and phone apps are the installed app already: no App card, nor its gap. */}
      <If when={isBrowser()}>
        <SettingsAppPanel />
      </If>
    </View>
  );
}
