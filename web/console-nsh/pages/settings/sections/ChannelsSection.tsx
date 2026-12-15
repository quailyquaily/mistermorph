// Channels: a tile per channel (configured first), and the channel's settings in a pane at the
// right (a sheet on phones). Closing the pane keeps the draft: it stays in the save bar, and the
// tile shows it is unsaved.
import type { JSX } from "nsh";
import { Image, Scroll, cleanup, effect, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { endpointApiFetch } from "../../../lib/core/context.js";
import { CHANNEL_TRIGGER_CONFIG_GROUPS } from "../../../lib/core/config-field-groups.js";
import { Button, DropdownMenu, Kicker, MenuIconTrigger, SelectField, SidePane, TextField } from "../../../components/ui";
import { SCROLLBAR } from "../../../components/motion";
import { ConfigSettingsPanel, type ConfigGroup } from "../../../components/settings/ConfigSettingsPanel";
import { EnvManagedField } from "../../../components/settings/EnvManagedField";
import { InSidePane } from "../../../components/settings/SettingFields";
import { SecretInput } from "../../../components/settings/SecretInput";
import { WeChatLoginPanel, XLoginPanel } from "../../../components/settings/ChannelLoginPanels";
import { DirtyDot, PaneHead, SettingField, SettingToggleRow } from "../../../components/settings-page/parts";
import { NARROW_PHONE } from "../../../lib/layout";
import { isMobile } from "../../../lib/shell";
import { textScale } from "../../../lib/stores/index.js";
import { CHANNEL_LOGOS } from "../constants";
import type { SettingsStore } from "../store";
import { t } from "../i18n";
import { CARD_CORNERS } from "../../../components/corners";

type Field =
  | { kind: "secret"; field: string; key: string; note?: boolean }
  | { kind: "text"; field: string; key: string; note?: boolean }
  | { kind: "envText"; field: string; key: string; note?: boolean }
  | { kind: "list"; field: string; key: string; rows: number; placeholderKey?: string }
  | { kind: "trigger" }
  | { kind: "wecom" }
  | { kind: "wechat" }
  | { kind: "xlogin" };

// Each channel's fields, in the Vue page's order. `key` is the i18n stem: `<stem>_label`,
// `<stem>_placeholder`, `<stem>_note`.
const CHANNEL_FIELDS: Record<string, { metaKey: string; fields: Field[] }> = {
  telegram: {
    metaKey: "settings_console_telegram_token_note",
    fields: [
      { kind: "secret", field: "bot_token", key: "settings_console_telegram_bot_token" },
      { kind: "list", field: "allowed_chat_ids_text", key: "settings_console_telegram_allowed_chat_ids", rows: 4 },
      { kind: "trigger" },
    ],
  },
  slack: {
    metaKey: "settings_console_slack_token_note",
    fields: [
      { kind: "secret", field: "bot_token", key: "settings_console_slack_bot_token" },
      { kind: "secret", field: "app_token", key: "settings_console_slack_app_token" },
      { kind: "list", field: "allowed_team_ids_text", key: "settings_console_slack_allowed_team_ids", rows: 3 },
      { kind: "list", field: "allowed_channel_ids_text", key: "settings_console_slack_allowed_channel_ids", rows: 4 },
      { kind: "trigger" },
    ],
  },
  line: {
    metaKey: "settings_console_line_token_note",
    fields: [
      { kind: "secret", field: "channel_access_token", key: "settings_console_line_channel_access_token" },
      { kind: "secret", field: "channel_secret", key: "settings_console_line_channel_secret" },
      { kind: "list", field: "allowed_group_ids_text", key: "settings_console_line_allowed_group_ids", rows: 4 },
      { kind: "trigger" },
    ],
  },
  lark: {
    metaKey: "settings_console_lark_token_note",
    fields: [
      { kind: "envText", field: "app_id", key: "settings_console_lark_app_id" },
      { kind: "secret", field: "app_secret", key: "settings_console_lark_app_secret" },
      { kind: "list", field: "allowed_chat_ids_text", key: "settings_console_lark_allowed_chat_ids", rows: 4 },
      { kind: "trigger" },
    ],
  },
  mixin: {
    metaKey: "settings_console_mixin_note",
    fields: [
      { kind: "envText", field: "keystore_file", key: "settings_console_mixin_keystore_file", note: true },
      { kind: "list", field: "allowed_conversation_ids_text", key: "settings_console_mixin_allowed_conversation_ids", rows: 4 },
    ],
  },
  discord: {
    metaKey: "settings_console_discord_token_note",
    fields: [
      { kind: "secret", field: "bot_token", key: "settings_console_discord_bot_token" },
      {
        kind: "list",
        field: "allowed_guild_ids_text",
        key: "settings_console_discord_allowed_guild_ids",
        rows: 3,
        placeholderKey: "settings_console_discord_allowed_ids_placeholder",
      },
      {
        kind: "list",
        field: "allowed_channel_ids_text",
        key: "settings_console_discord_allowed_channel_ids",
        rows: 3,
        placeholderKey: "settings_console_discord_allowed_ids_placeholder",
      },
      {
        kind: "list",
        field: "allowed_user_ids_text",
        key: "settings_console_discord_allowed_user_ids",
        rows: 3,
        placeholderKey: "settings_console_discord_allowed_ids_placeholder",
      },
      { kind: "trigger" },
    ],
  },
  wecom: { metaKey: "settings_wecom_note", fields: [{ kind: "wecom" }] },
  wechat: { metaKey: "settings_console_wechat_note", fields: [{ kind: "wechat" }] },
  whatsapp: {
    metaKey: "settings_console_whatsapp_note",
    fields: [{ kind: "secret", field: "api_token", key: "settings_console_whatsapp_api_token", note: true }],
  },
  bluesky: {
    metaKey: "settings_console_bluesky_note",
    fields: [
      { kind: "text", field: "identifier", key: "settings_console_bluesky_identifier", note: true },
      { kind: "secret", field: "app_password", key: "settings_console_bluesky_app_password", note: true },
      { kind: "text", field: "service_url", key: "settings_console_bluesky_service_url", note: true },
    ],
  },
  x: {
    metaKey: "settings_console_x_note",
    fields: [
      { kind: "text", field: "client_id", key: "settings_console_x_client_id", note: true },
      { kind: "secret", field: "client_secret", key: "settings_console_x_client_secret", note: true },
      { kind: "xlogin" },
    ],
  },
};

/**
 * The phone's tile grid: three equal columns, and two only where three would be too narrow for the
 * names (a phone under `NARROW_PHONE` at the standard text size; the bar rises with enlarged text,
 * as the theme grid's does, components/settings/ThemePicker.tsx).
 */
function phoneColumns() {
  return windowSize().width < NARROW_PHONE * textScale() ? "grid-cols-2" : "grid-cols-3";
}

/**
 * A channel's tile (`.settings-channel-tile`): a square with the logo over the name, in colour
 * once the channel is configured and grey until then (in colour on hover); the frame turns blue on
 * hover and while its pane is open. Top right: running in Console; top left: unsaved. On desktops
 * the square is 144pt; on phones it is its grid column's width, and the logo, the padding and the
 * corner dots shrink with it. A name too long for the square wraps, and is cut after two lines.
 */
function ChannelTile(props: { s: SettingsStore; item: { id: string; titleKey: string; configured: boolean; running: boolean; dirty: boolean } }) {
  const s = props.s;
  const hovered = signal(false);
  const active = () => s.openChannel() === props.item.id;
  const lit = () => props.item.configured || hovered();
  const phone = () => isMobile();
  return (
    <View class={phone() ? "min-w-0" : ""} onMouseEnter={() => hovered.set(true)} onMouseLeave={() => hovered.set(false)}>
      <BaseButton
        onPress={() => s.openChannelPane(props.item.id)}
        selected={active()}
        accessibilityLabel={t(props.item.titleKey)}
        testID={`settings-channel-${props.item.id}`}
        class={`${phone() ? "w-full gap-1.5 p-2" : "size-36 gap-2.5 p-3"} items-center justify-center overflow-hidden ${CARD_CORNERS} border bg-card transition-colors duration-120 focus:outline-2 focus:outline-blue ${
          active() || hovered() ? "border-blue/45" : "border-line"
        }`}
        style={phone() ? { aspectRatio: 1 } : undefined}
      >
        <Image
          src={CHANNEL_LOGOS[props.item.id]}
          accessibilityElementsHidden
          testID={`settings-channel-${props.item.id}-logo`}
          class={`overflow-hidden ${lit() ? "" : "grayscale"}`}
          style={{
            ...(phone() ? { width: "44%", maxWidth: 44, maxHeight: 44, aspectRatio: 1 } : { width: 44, height: 44 }),
            opacity: props.item.configured ? 1 : hovered() ? 0.8 : 0.45,
          }}
        />
        <Text
          testID={`settings-channel-${props.item.id}-name`}
          class="max-w-full text-center text-xs text-(--text-xs) leading-(--leading-16-2) text-subtle"
          style={phone() ? { numberOfLines: 2 } : undefined}
        >
          {t(props.item.titleKey)}
        </Text>
        <If when={props.item.running}>
          <View
            accessibilityLabel={t("settings_channel_state_running")}
            testID={`settings-channel-${props.item.id}-running`}
            class={`absolute size-[7px] rounded-[1px] bg-info ${phone() ? "right-2 top-2" : "right-3 top-3"}`}
          />
        </If>
        <If when={props.item.dirty}>
          <DirtyDot
            label={t("settings_channel_unsaved")}
            testID={`settings-channel-${props.item.id}-dirty`}
            class={`absolute ${phone() ? "left-2 top-2" : "left-3 top-3"}`}
          />
        </If>
      </BaseButton>
    </View>
  );
}

export function ChannelsSection(props: { s: SettingsStore }) {
  const s = props.s;
  return (
    <View class="gap-[22px]" testID="settings-channels">
      <Each of={s.channelGroups()} key={(group) => group.id}>
        {(group) => (
          <View class="gap-2.5">
            <Kicker>{t(group().titleKey)}</Kicker>
            <View class={isMobile() ? `grid gap-3 ${phoneColumns()}` : "flex-row flex-wrap gap-3"} testID={`settings-channels-${group().id}`}>
              <Each of={group().items} key={(item) => item.id}>
                {(item) => <ChannelTile s={s} item={item()} />}
              </Each>
            </View>
          </View>
        )}
      </Each>
    </View>
  );
}

function ChannelField(props: { s: SettingsStore; channel: string; field: Field }) {
  const s = props.s;
  const channel = props.channel;
  const f = props.field;
  const draft = () => (s.state as any)[channel] as Record<string, any>;
  const busy = () => s.consoleLoading() || s.consoleSaving();
  const set = (field: string, value: unknown) => s.updateChannelField(channel as any, field, value);
  switch (f.kind) {
    case "secret":
      return (
        <SettingField label={t(`${f.key}_label`)} note={f.note ? t(`${f.key}_note`) : undefined}>
          <SecretInput
            envName={s.consoleFieldManagedHeadline(channel, f.field)}
            value={draft()[f.field]}
            status={s.consoleSecretField(channel, f.field)}
            revealPath={s.consoleSecretRevealPath(channel, f.field)}
            placeholder={t(`${f.key}_placeholder`)}
            disabled={busy()}
            onChange={(value) => set(f.field, value)}
            testID={`settings-${channel}-${f.field}`}
          />
        </SettingField>
      );
    case "text":
      return (
        <SettingField label={t(`${f.key}_label`)} note={f.note ? t(`${f.key}_note`) : undefined}>
          <TextField
            value={draft()[f.field]}
            clearable={Boolean(draft()[f.field])}
            onChange={(value) => set(f.field, value)}
            placeholder={t(`${f.key}_placeholder`)}
            accessibilityLabel={t(`${f.key}_label`)}
            disabled={busy()}
            testID={`settings-${channel}-${f.field}`}
          />
        </SettingField>
      );
    case "envText":
      return (
        <SettingField label={t(`${f.key}_label`)} note={f.note ? t(`${f.key}_note`) : undefined}>
          <If
            when={s.consoleFieldEnvManaged(channel, f.field)}
            else={
              <TextField
                value={draft()[f.field]}
                clearable={Boolean(draft()[f.field])}
                onChange={(value) => set(f.field, value)}
                placeholder={t(`${f.key}_placeholder`)}
                accessibilityLabel={t(`${f.key}_label`)}
                disabled={busy()}
                testID={`settings-${channel}-${f.field}`}
              />
            }
          >
            <EnvManagedField name={s.consoleFieldManagedHeadline(channel, f.field)} />
          </If>
        </SettingField>
      );
    case "list":
      return (
        <SettingField label={t(`${f.key}_label`)} note={t(`${f.key}_note`)}>
          <TextField
            value={draft()[f.field]}
            onChange={(value) => set(f.field, value)}
            multiline
            rows={f.rows}
            placeholder={t(f.placeholderKey || `${f.key}_placeholder`)}
            accessibilityLabel={t(`${f.key}_label`)}
            disabled={busy()}
            testID={`settings-${channel}-${f.field}`}
          />
        </SettingField>
      );
    case "trigger": {
      const fallback = channel === "discord" ? "strict" : "talkative";
      return (
        <SettingField label={t("settings_console_group_trigger_label")} note={t(`settings_console_${channel}_group_trigger_note`)}>
          <SelectField
            items={s.groupTriggerItems().map((item) => ({ value: item.value, label: item.title }))}
            value={s.groupTriggerItems().some((item) => item.value === draft().group_trigger_mode) ? draft().group_trigger_mode : fallback}
            onChange={(value) => s.updateGroupTrigger(channel as any, value)}
            testID={`settings-${channel}-group-trigger`}
          />
        </SettingField>
      );
    }
    case "wecom":
      return <WeComPanel s={s} />;
    case "wechat":
      return (
        <SettingField label={t("settings_console_wechat_account_label")}>
          <If
            when={s.consoleFieldEnvManaged("wechat", "bot_token")}
            else={
              <WeChatLoginPanel
                request={endpointApiFetch as any}
                endpointRef={s.settingsEndpointRef()}
                configured={s.consoleSecretField("wechat", "bot_token")?.configured === true}
                botId={s.state.wechat.bot_id}
                disabled={busy()}
                onChanged={() => void s.reloadConsoleSettingsAfterLogin()}
              />
            }
          >
            <EnvManagedField name={s.consoleFieldManagedHeadline("wechat", "bot_token")} />
          </If>
        </SettingField>
      );
    case "xlogin":
      return (
        <SettingField label={t("settings_console_x_account_label")} note={t("settings_console_x_account_note")}>
          <If
            when={s.consoleFieldEnvManaged("x", "refresh_token")}
            else={
              <XLoginPanel
                request={endpointApiFetch as any}
                endpointRef={s.settingsEndpointRef()}
                loggedIn={s.state.x.login?.logged_in === true}
                username={s.state.x.login?.username || ""}
                ready={s.xLoginReady()}
                disabled={busy()}
                onChanged={() => void s.reloadConsoleSettingsAfterLogin()}
              />
            }
          >
            <EnvManagedField name={s.consoleFieldManagedHeadline("x", "refresh_token")} />
          </If>
        </SettingField>
      );
  }
}

type WeComCandidate = { id: string; bot: string; organization: string; user: string };
type WeComStatus = {
  connection: string;
  candidate?: WeComCandidate;
  persistent_console?: { enabled: boolean; revision: string; paused?: boolean };
  memory?: { bot: string; organization: string; user: string; enabled: boolean; revision: string };
  freshness_verified?: boolean;
  confirmed_chat?: boolean;
  confirmed_owner?: boolean;
  hands_free?: boolean;
  web_shortcuts?: boolean;
  hands_free_mac?: boolean;
  hands_free_files?: boolean;
  delayed_delivery?: boolean;
  owner_access?: { workspace: string; commands: boolean; peers: string[] };
  job_target?: string;
  bound?: boolean;
  approvals?: { id: string; tool: string; summary: string }[];
  tasks?: { id: string; state: string; delivery?: string; duplicate_risk?: boolean;
    resend?: { final: string; part: number; destination: string } }[];
};

// An old server, partial response or unresolved policy is not an all-off policy.
function ownerAccess(view: WeComStatus) {
  const a = view.owner_access;
  if (!view.confirmed_owner || !a || typeof view.delayed_delivery !== "boolean" ||
      typeof a.workspace !== "string" || typeof a.commands !== "boolean" ||
      !Array.isArray(a.peers) || !a.peers.every((name) => typeof name === "string" && name.length > 0) ||
      (view.hands_free !== undefined && typeof view.hands_free !== "boolean") ||
      (view.hands_free_files !== undefined && typeof view.hands_free_files !== "boolean") ||
      (view.web_shortcuts !== undefined && typeof view.web_shortcuts !== "boolean") ||
      (view.web_shortcuts && !view.hands_free) ||
      (view.hands_free_mac !== undefined && typeof view.hands_free_mac !== "boolean") ||
      (view.hands_free_mac && !view.hands_free) || (view.hands_free_files && !view.hands_free_mac) ||
      (view.hands_free && (typeof view.hands_free_mac !== "boolean" || typeof view.hands_free_files !== "boolean" ||
        view.delayed_delivery || view.confirmed_chat ||
        view.freshness_verified || !!a.workspace || a.commands || a.peers.length)) ||
      (a.commands && !a.workspace) || (!view.delayed_delivery && (a.commands || a.peers.length))) return undefined;
  return a;
}

function WeComPanel(props: { s: SettingsStore }) {
  const s = props.s;
  const status = signal<WeComStatus>({ connection: "disabled" });
  const direct = () => status().persistent_console?.enabled === true;
  const grantsKnown = () => status().confirmed_owner ? !!ownerAccess(status()) :
    !status().web_shortcuts && !status().hands_free && !status().hands_free_mac && !status().hands_free_files;
  const statusFailed = signal(false);
  const code = signal("");
  const busy = signal(false);
  const failed = signal(false);
  const job = signal("");
  const confirmResend = signal("");
  // Remount the form (including its unchecked switches) whenever a grant,
  // candidate or endpoint changes. Never derive web consent from chat consent.
  const pairingKey = () => {
    const view = status();
    const c = view.candidate;
    if (view.connection !== "awaiting_confirmation" || !c?.id || !grantsKnown() || statusFailed()) return "";
    return JSON.stringify([s.settingsEndpointRef(), c.id, c.bot, c.organization, c.user,
      view.confirmed_owner, view.confirmed_chat, view.hands_free, view.hands_free_mac, view.hands_free_files, view.web_shortcuts]);
  };
  function PairingForm(props: { identity: string }) {
    const identity = untracked(() => props.identity);
    const view = untracked(status);
    const candidate = view.candidate!;
    const chat = signal(false);
    const web = signal(false);
    const current = () => !busy() && identity === pairingKey();
    const canConfirm = () => current() && (!view.hands_free || chat()) && (!view.web_shortcuts || web());
    function confirm() {
      if (!canConfirm()) return;
      const fields: Record<string, unknown> = { candidate };
      if (view.hands_free && chat()) fields.accept_undated_chat = true;
      if (view.web_shortcuts && web()) fields.accept_web_shortcuts = true;
      chat.set(false);
      web.set(false);
      void control("confirm", fields);
    }
    return (
      <View class="gap-2">
        <Text>{t("settings_wecom_bot_id") + " · " + candidate.bot}</Text>
        <Text>{t("settings_wecom_organization") + " · " + (candidate.organization || t("settings_wecom_bot_scope"))}</Text>
        <Text>{t("settings_wecom_user") + " · " + candidate.user}</Text>
        <If when={view.hands_free}>
          <SettingToggleRow
            testID="settings-wecom-accept-undated"
            title={t("settings_wecom_accept_undated")}
            note={t("settings_wecom_undated_warning")}
            checked={chat()}
            disabled={!current()}
            onChange={(checked) => { if (current()) chat.set(checked); }}
          />
        </If>
        <If when={view.web_shortcuts}>
          <SettingToggleRow
            testID="settings-wecom-accept-web"
            title={t("settings_wecom_accept_web")}
            note={t("settings_wecom_web_warning")}
            checked={web()}
            disabled={!current()}
            onChange={(checked) => { if (current()) web.set(checked); }}
          />
        </If>
        <Button testID="settings-wecom-confirm" label={t("settings_wecom_confirm")} wrap disabled={!canConfirm()} onPress={confirm} />
      </View>
    );
  }
  // A refreshed or replaced binding must not inherit a click on a stale row.
  const memoryKey = () => {
    const view = status();
    const m = view.memory;
    // An incomplete owner policy must never permit an enable. The signed-in
    // owner can still turn off an existing, paused permission.
    const paused = view.persistent_console?.paused === true && view.persistent_console.enabled === true && m?.enabled === true;
    if (statusFailed() || !view.bound || !view.hands_free || (!paused && !ownerAccess(view)) ||
        !m || typeof m.enabled !== "boolean" || !m.revision || !m.bot || !m.user ||
        typeof m.organization !== "string" || (!m.enabled && view.connection !== "ready")) return "";
    return JSON.stringify([s.settingsEndpointRef(), m, view.persistent_console]);
  };
  function MemoryForm(props: { identity: string }) {
    const identity = untracked(() => props.identity);
    const m = untracked(status).memory!;
    const session = untracked(status).persistent_console;
    const full = session?.enabled === true;
    return (
      <View class="gap-2">
        <Text>{t("settings_wecom_bot_id") + " · " + m.bot}</Text>
        <Text>{t("settings_wecom_organization") + " · " + (m.organization || t("settings_wecom_bot_scope"))}</Text>
        <Text>{t("settings_wecom_user") + " · " + m.user}</Text>
        <SettingToggleRow testID="settings-wecom-memory" title={t("settings_wecom_memory")}
          note={t(full && session?.paused ? "settings_wecom_console_paused" : full ? "settings_wecom_console_active" : "settings_wecom_memory_note")} checked={m.enabled} disabled={full || busy() || identity !== memoryKey()}
          onChange={(checked) => {
            if (!full && identity === memoryKey() && checked !== m.enabled) {
              void control(checked ? "enable_memory" : "disable_memory", { memory_revision: m.revision });
            }
          }} />
        <If when={m.enabled && !!session && typeof session.enabled === "boolean" && !!session.revision}>
          <SettingToggleRow testID="settings-wecom-console" title={t("settings_wecom_console")}
            note={t("settings_wecom_console_note")} checked={full} disabled={busy() || identity !== memoryKey() || (!full && status().connection !== "ready")}
            onChange={(checked) => {
              if (session && identity === memoryKey() && checked !== full && (!checked || status().connection === "ready")) {
                void control(checked ? "enable_persistent_console" : "disable_console", { console_revision: session.revision });
              }
            }} />
        </If>
      </View>
    );
  }
  let refreshVersion = 0;

  async function refresh() {
    const version = ++refreshVersion;
    try {
      const result = await endpointApiFetch(s.settingsEndpointRef(), "/settings/wecom");
      if (version !== refreshVersion) return;
      const view = result as WeComStatus;
      if (!view || typeof view.connection !== "string") throw new Error("missing WeCom status");
      status.set(view);
      statusFailed.set(false);
      if (view.connection !== "unpaired" || !grantsKnown()) code.set("");
    } catch {
      if (version !== refreshVersion) return;
      statusFailed.set(true);
      status.set({ connection: "disabled" });
      code.set("");
    }
  }

  async function control(action: string, fields: Record<string, unknown> = {}) {
    if (busy()) return;
    if ((statusFailed() || !grantsKnown()) && ["pair", "confirm", "approve", "enable_persistent_console"].includes(action)) return;
    busy.set(true);
    code.set("");
    failed.set(false);
    try {
      const result: any = await endpointApiFetch(s.settingsEndpointRef(), "/settings/wecom", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action, ...fields }),
      });
      if (action === "pair") code.set(result.code || "");
      await refresh();
    } catch {
      failed.set(true);
    } finally {
      busy.set(false);
    }
  }

  effect(() => {
    void refresh();
    const timer = setInterval(() => void refresh(), 2500);
    cleanup(() => {
      clearInterval(timer);
      refreshVersion++;
    });
  });

  return (
    <View class="gap-3">
      <ConfigSettingsPanel
        groups={[{ id: "wecom", fields: [
          { path: "wecom.confirmed_chat", type: "bool", label: t("settings_wecom_confirmed_chat"), note: t("settings_wecom_confirmed_note") },
          { path: "wecom.confirmed_owner", type: "bool", label: t("settings_wecom_owner"), note: t("settings_wecom_owner_note") },
          { path: "wecom.hands_free", type: "bool", label: t("settings_wecom_shortcuts"), note: t("settings_wecom_shortcuts_note") + " " + t("settings_wecom_shortcut_scope") },
          { path: "wecom.web_shortcuts", type: "bool", dependsOn: "wecom.hands_free", label: t("settings_wecom_web"), note: t("settings_wecom_shortcut_prefix") + " " + t("settings_wecom_web_note") },
          { path: "wecom.hands_free_files", type: "bool", label: t("settings_wecom_previews"), note: t("settings_wecom_shortcut_prefix") + " " + t("settings_wecom_previews_note") },
          { path: "wecom.bot_id", type: "string", label: t("settings_wecom_bot_id"), placeholder: "BOT_ID" },
          { path: "wecom.bot_secret", type: "string", label: t("settings_wecom_bot_secret"), secret: true, writeOnly: true },
        ] }]}
        values={s.consoleConfigValues()}
        fieldStates={s.consoleFieldStates()}
        loading={s.consoleLoading()}
        embedded
        hideSingleGroupHeading
        saveScope="console"
        onSave={(update) => void s.saveConfigSettings("console", update)}
      />
      <If when={!statusFailed()}><Text>{t("settings_wecom_state_" + status().connection)}</Text></If>
      <If when={status().connection === "unpaired" && !status().freshness_verified && !status().confirmed_chat && !status().confirmed_owner}>
        <Text>{t("settings_wecom_pilot_gate")}</Text>
      </If>
      <If when={status().confirmed_chat}><Text testID="settings-wecom-chat-active">{t("settings_wecom_confirmed_active")}</Text></If>
      <If when={status().confirmed_owner && !direct()}>
        <Text testID="settings-wecom-owner-active">{t(status().hands_free ? "settings_wecom_shortcuts_active" : "settings_wecom_owner_active")}</Text>
        <If when={ownerAccess(status())} else={
          <Text testID="settings-wecom-access-unknown">{t("settings_wecom_access_unknown")}</Text>
        }>
          {(access) => (
            <View class="gap-1">
              <If when={status().hands_free} else={
                <View class="gap-1">
                  <If when={status().delayed_delivery} else={
                    <Text testID="settings-wecom-owner-passive">{t("settings_wecom_owner_passive")}</Text>
                  }>
                    <Text testID="settings-wecom-owner-delayed">{t("settings_wecom_owner_delayed")}</Text>
                  </If>
                  <Text testID="settings-wecom-files">{access().workspace
                    ? t("settings_wecom_files_on") + " · " + access().workspace : t("settings_wecom_files_off")}</Text>
                  <Text testID="settings-wecom-commands">{t(access().commands ? "settings_wecom_commands_on" : "settings_wecom_commands_off")}</Text>
                  <Text testID="settings-wecom-peers">{access().peers.length
                    ? t("settings_wecom_peers_on") + " · " + access().peers.map((name) => "@" + name).join(", ") : t("settings_wecom_peers_off")}</Text>
                </View>
              }>
                <View class="gap-1">
                  <If when={status().hands_free_mac} else={
                    <If when={!status().web_shortcuts}><Text testID="settings-wecom-shortcuts-chat-only">{t("settings_wecom_shortcuts_chat_only")}</Text></If>
                  }>
                    <Text testID="settings-wecom-shortcuts-mac">{t("settings_wecom_shortcuts_mac")}</Text>
                  </If>
                  <If when={status().web_shortcuts}><Text testID="settings-wecom-web-active">{t("settings_wecom_web_note")}</Text></If>
                  <Text testID="settings-wecom-shortcuts-files">{t(status().hands_free_files ? "settings_wecom_previews_note" : "settings_wecom_files_off")}</Text>
                </View>
              </If>
            </View>
          )}
        </If>
      </If>
      <If when={statusFailed() || failed()}><Text testID="settings-wecom-error">{t("settings_wecom_control_error")}</Text></If>
      <If when={status().connection === "unpaired" && !status().bound && grantsKnown() && (status().freshness_verified || status().confirmed_chat || status().confirmed_owner)}>
        <Button testID="settings-wecom-pair" label={t("settings_wecom_pair")} wrap disabled={busy()} onPress={() => void control("pair")} />
      </If>
      <If when={code() && grantsKnown() && status().connection === "unpaired"}>
        <Text>{t("settings_wecom_pair_instruction")}</Text>
        <TextField value={"/pair " + code()} readonly accessibilityLabel={t("settings_wecom_pair")} />
      </If>
      <Each of={pairingKey() ? [pairingKey()] : []} key={(identity) => identity}>
        {(identity) => <PairingForm identity={identity()} />}
      </Each>
      <If when={status().connection === "credentials_rejected" || status().connection === "displaced"}>
        <Button label={t("settings_wecom_reconnect")} wrap disabled={busy()} onPress={() => void control("reconnect")} />
      </If>
      <Each of={status().approvals || []} key={(approval) => approval.id}>
        {(approval) => (
          <View class="gap-2">
            <Text>{t("settings_wecom_approval") + " · " + approval().tool}</Text>
            <Text>{approval().summary}</Text>
            <Button label={t("settings_wecom_approve")} wrap
              disabled={busy() || !grantsKnown()} onPress={() => void control("approve", { approval: approval().id })} />
            <Button label={t("settings_wecom_deny")} wrap
              disabled={busy()} onPress={() => void control("deny", { approval: approval().id })} />
          </View>
        )}
      </Each>
      <If when={status().job_target}>
        <SettingField label={t("settings_wecom_reminder_job")} note={t("settings_wecom_reminder_note")}>
          <Text>{status().job_target}</Text>
          <Text>{"wecom_user:" + status().job_target?.slice("wecom:".length)}</Text>
          <TextField value={job()} onChange={(value) => job.set(value)} />
          <Button label={t("settings_wecom_reminder_use")} wrap
            disabled={busy() || !job().trim()} onPress={() => void control("target_job", { job: job().trim(), target: status().job_target })} />
        </SettingField>
      </If>
      <Each of={memoryKey() ? [memoryKey()] : []} key={(identity) => identity}>
        {(identity) => <MemoryForm identity={identity()} />}
      </Each>
      <If when={status().bound}>
        <Button variant="outlined-danger" label={t("settings_wecom_clear")} wrap
          disabled={busy()} onPress={() => void control("clear")} />
        <Button variant="outlined-danger" label={t("settings_wecom_unpair")} wrap
          disabled={busy()} onPress={() => void control("unpair")} />
      </If>
      <Each of={status().tasks || []} key={(task) => task.id}>
        {(task) => (
          <View class="gap-1">
            <Text>{task().id + " · " + t("settings_wecom_task_" + task().state)}</Text>
            <If when={task().delivery}><Text>{t("settings_wecom_delivery_" + task().delivery)}</Text></If>
            <If when={task().duplicate_risk}><Text>{t("settings_wecom_duplicate_risk")}</Text></If>
            <If when={task().resend}>
              {(retry) => (
                <View class="gap-1">
                  <If when={confirmResend() === retry().final} else={
                    <Button label={t("settings_wecom_resend")} wrap disabled={busy()} onPress={() => confirmResend.set(retry().final)} />
                  }>
                    <Text>{t("settings_wecom_resend_warning") + " · " + retry().destination + " · " + retry().part}</Text>
                    <Button label={t("settings_wecom_resend_confirm")} wrap disabled={busy()} onPress={() => {
                      const { final, part } = retry();
                      confirmResend.set("");
                      void control("resend", { task: task().id, final, part });
                    }} />
                    <Button label={t("settings_wecom_cancel")} wrap disabled={busy()} onPress={() => confirmResend.set("")} />
                  </If>
                </View>
              )}
            </If>
            <If when={["pending", "running", "peer_wait", "approval_wait", "approval_ready"].includes(task().state) || ["pending", "unknown", "attempting"].includes(task().delivery || "")}>
              <Button label={t("settings_wecom_stop")} wrap disabled={busy()} onPress={() => void control("stop", { task: task().id })} />
            </If>
          </View>
        )}
      </Each>
    </View>
  );
}

function ChannelPaneBody(props: { s: SettingsStore }) {
  const s = props.s;
  const managed = () => s.channelManagedItem(s.openChannel());
  // The pane's forms take one field per row; the provider is here because the body is built
  // before the frame around it.
  return (
    <InSidePane.Provider value={true}>
    <View class="gap-4">
      <Each of={s.openChannel() ? [s.openChannel()] : []} key={(id) => id}>
        {(id) => (
          <View class="gap-4">
            <Each of={CHANNEL_FIELDS[id()]?.fields || []}>{(field) => <ChannelField s={s} channel={untracked(id)} field={field()} />}</Each>
          </View>
        )}
      </Each>
      {/* Kept mounted while another channel (or none) is open, so a draft here is not lost. */}
      <Each of={CHANNEL_TRIGGER_CONFIG_GROUPS as ConfigGroup[]} key={(group) => group.id}>
        {(group) => (
          <View class={s.openChannel() === group().id ? "min-w-0" : "hidden opacity-0"} testID={`settings-channel-trigger-${group().id}`}>
            <ConfigSettingsPanel
              groups={[group()]}
              values={s.consoleConfigValues()}
              fieldStates={s.consoleFieldStates()}
              loading={s.consoleLoading()}
              saving={s.consoleSaving() && s.consoleSavingTarget() === "config"}
              hiddenPaths={s.channelTriggerHiddenPaths(group().id)}
              embedded
              hideSingleGroupHeading
              saveScope="console"
              onSave={(update) => void s.saveConfigSettings("console", update)}
            />
          </View>
        )}
      </Each>
      <If when={managed()}>
        {(item) => (
          <View class="border-t border-line-soft">
            <SettingToggleRow
              first
              title={t("settings_channel_run_in_console")}
              note={t(item().noteKey)}
              checked={!!s.state.managedRuntimes[s.openChannel()]}
              disabled={s.consoleLoading() || s.consoleSaving()}
              onChange={(checked) => s.setManagedRuntimeEnabled(untracked(s.openChannel), checked)}
              testID="settings-channel-run-in-console"
            />
          </View>
        )}
      </If>
    </View>
    </InSidePane.Provider>
  );
}

function ChannelPaneHeader(props: { s: SettingsStore }) {
  const s = props.s;
  const id = () => s.openChannel();
  return (
    <PaneHead
      actions={
        <>
          <DropdownMenu
            disabled={s.consoleLoading() || s.consoleSaving()}
            trigger={<MenuIconTrigger label={t("todo_action_more")} testID="settings-channel-menu" />}
            items={s.channelActionMenuItems(id())}
            testID="settings-channel-menu"
          />
          <Button variant="plain" size="xs" iconOnly icon="PhX" title={t("settings_channel_close")} onPress={() => s.closeChannelPane()} testID="settings-channel-close" />
        </>
      }
    />
  );
}

/** The open channel's pane: a drawer from the right, on wide windows as on phones. */
export function ChannelPane(props: { s: SettingsStore }) {
  const s = props.s;
  const open = () => Boolean(s.openChannel());
  const frame = (body: JSX.Element) => (
    <InSidePane.Provider value={true}>
    <View class="flex-1" testID="settings-channel-pane" accessibilityLabel={t(s.openChannelTitleKey())}>
      <ChannelPaneHeader s={s} />
      <Scroll class="flex-1" contentClass={`gap-4 px-4 pt-4 ${s.saveBarVisible() ? "pb-[88px]" : "pb-6"}`} scrollbar={SCROLLBAR}>
        {body}
      </Scroll>
    </View>
    </InSidePane.Provider>
  );
  return (
    <SidePane open={open()} onClose={() => s.closeChannelPane()} label={t(s.openChannelTitleKey())}>
      {frame(<ChannelPaneBody s={s} />)}
    </SidePane>
  );
}
