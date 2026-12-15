// Channels: a tile per channel (configured first), and the channel's settings in a pane at the
// right (a sheet on phones). Closing the pane keeps the draft: it stays in the save bar, and the
// tile shows it is unsaved.
import type { JSX } from "nsh";
import { batch, cleanup, computed, effect, Image, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { endpointApiFetch } from "../../../lib/core/context.js";
import { buildConfigUpdate, createConfigDraft } from "../../../lib/core/config-fields.js";
import { CHANNEL_TRIGGER_CONFIG_GROUPS } from "../../../lib/core/config-field-groups.js";
import { Button, DropdownMenu, Kicker, MenuIconTrigger, SelectField, SidePane, TextField } from "../../../components/ui";
import { SCROLLBAR } from "../../../components/motion";
import {
  ConfigSettingsPanel,
  SettingsSaveRegistryContext,
  type ConfigGroup,
  type ConfigPanelState,
  type ConfigUpdate,
} from "../../../components/settings/ConfigSettingsPanel";
import { EnvManagedField } from "../../../components/settings/EnvManagedField";
import { InSidePane } from "../../../components/settings/SettingFields";
import { SecretInput } from "../../../components/settings/SecretInput";
import { WeChatLoginPanel, XLoginPanel } from "../../../components/settings/ChannelLoginPanels";
import { DirtyDot, PaneHead, SettingField, SettingsCard, SettingToggleRow } from "../../../components/settings-page/parts";
import { copyText } from "../../../lib/platform";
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
  confirmed_chat?: boolean;
  confirmed_owner?: boolean;
  delayed_delivery?: boolean;
  owner_access?: { workspace: string; commands: boolean };
  job_target?: string;
  bound?: boolean;
  approvals?: { id: string; tool: string; summary: string }[];
  tasks?: {
    id: string;
    state: string;
    delivery?: string;
    duplicate_risk?: boolean;
    resend?: { final: string; part: number; destination: string };
  }[];
};

// An old server, partial response or unresolved policy is not an all-off policy.
function ownerAccess(view: WeComStatus) {
  const a = view.owner_access;
  if (
    !view.confirmed_owner ||
    !a ||
    typeof view.delayed_delivery !== "boolean" ||
    typeof a.workspace !== "string" ||
    typeof a.commands !== "boolean" ||
    (a.commands && !a.workspace) ||
    (!view.delayed_delivery && a.commands)
  ) {
    return undefined;
  }
  return a;
}

function WeComDetailRow(props: { label: string; value: string; mono?: boolean; testID?: string }) {
  return (
    <View class="gap-0.5" testID={props.testID}>
      <Text class="text-xs text-(--text-xs) text-muted-foreground">{props.label}</Text>
      <View selectable>
        <Text class={`${props.mono ? "font-mono " : ""}text-xs text-(--text-xs) text-foreground`}>{props.value}</Text>
      </View>
    </View>
  );
}

type WeComConfigState = ConfigPanelState & { groups: ConfigGroup[] };

// Kept at ChannelPane scope (outside SidePane, which unmounts on close) so WeCom's wecom.*
// draft and save-bar registration survive closing the pane until save or discard.
function createWeComConfigState(s: SettingsStore): WeComConfigState {
  const groups: ConfigGroup[] = [
    {
      id: "wecom",
      title: t("settings_wecom_title"),
      fields: [
        { path: "wecom.confirmed_chat", type: "bool", label: t("settings_wecom_confirmed_chat"), note: t("settings_wecom_confirmed_note") },
        { path: "wecom.confirmed_owner", type: "bool", label: t("settings_wecom_owner"), note: t("settings_wecom_owner_note") },
        { path: "wecom.bot_id", type: "string", label: t("settings_wecom_bot_id"), placeholder: "BOT_ID" },
        { path: "wecom.bot_secret", type: "string", label: t("settings_wecom_bot_secret"), secret: true, writeOnly: true },
      ],
    },
  ];
  const fields = groups[0].fields;
  const draft = signal<Record<string, any>>({});
  const original = signal<Record<string, any>>({});
  const reset = signal<Record<string, boolean>>({});
  const validationError = signal("");

  const replaceDraft = () => {
    const next = createConfigDraft({ ...(s.consoleConfigValues() || {}) }, fields);
    batch(() => {
      draft.set(next);
      original.set({ ...next });
      reset.set({});
      validationError.set("");
    });
  };

  effect(() => {
    void s.consoleConfigValues();
    untracked(replaceDraft);
  });

  const dirty = computed(() => {
    if (Object.values(reset()).some(Boolean)) return true;
    const current = draft();
    const saved = original();
    return fields.some((field) => !Object.is(current[field.path], saved[field.path]));
  });

  const collectUpdate = (): ConfigUpdate | null => {
    if (!untracked(dirty)) return null;
    try {
      const update = buildConfigUpdate(
        untracked(draft),
        untracked(original),
        Object.keys(untracked(reset)).filter((path) => untracked(reset)[path]),
        fields,
      ) as ConfigUpdate;
      validationError.set("");
      return update;
    } catch (error: any) {
      validationError.set(error?.message || "Invalid setting");
      throw error;
    }
  };

  const registry = SettingsSaveRegistryContext();
  if (registry) {
    const key = "config-panel-wecom";
    registry.register({
      key,
      scope: "console",
      label: () => groups[0].title || "Settings",
      dirty: () => dirty(),
      collectUpdate,
      discard: replaceDraft,
    });
    cleanup(() => registry.unregister(key));
  }

  return { groups, draft, original, reset, validationError };
}

function WeComConfigPanel(props: { s: SettingsStore; state: WeComConfigState }) {
  const s = props.s;
  return (
    <ConfigSettingsPanel
      groups={props.state.groups}
      state={props.state}
      values={s.consoleConfigValues()}
      fieldStates={s.consoleFieldStates()}
      loading={s.consoleLoading()}
      saving={s.consoleSaving() && (s.consoleSavingTarget() === "config" || s.consoleSavingTarget() === "multiple")}
      embedded
      hideSingleGroupHeading
      saveScope="console"
      onSave={(update) => void s.saveConfigSettings("console", update)}
    />
  );
}

function WeComPanel(props: { s: SettingsStore }) {
  const s = props.s;
  const status = signal<WeComStatus>({ connection: "disabled" });
  const direct = () => status().persistent_console?.enabled === true;
  const grantsKnown = () => (!status().confirmed_owner ? true : !!ownerAccess(status()));
  const statusFailed = signal(false);
  const code = signal("");
  const copied = signal(false);
  const busy = signal(false);
  const errorText = signal("");
  const job = signal("");
  const confirmResend = signal("");

  let copyTimer: ReturnType<typeof setTimeout> | null = null;
  cleanup(() => {
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = null;
  });

  function copyPairingCommand() {
    const command = "/pair " + untracked(code);
    if (!untracked(code)) return;
    void Promise.resolve(copyText(command))
      .then(() => {
        copied.set(true);
        if (copyTimer) clearTimeout(copyTimer);
        copyTimer = setTimeout(() => copied.set(false), 2000);
      })
      .catch((err) => {
        console.warn("failed to copy WeCom pairing code:", (err as Error)?.message || err);
      });
  }

  // Remount the form whenever a candidate, grant, or endpoint changes.
  const pairingKey = () => {
    const view = status();
    const c = view.candidate;
    if (view.connection !== "awaiting_confirmation" || !c?.id || !grantsKnown() || statusFailed()) return "";
    return JSON.stringify([s.settingsEndpointRef(), c.id, c.bot, c.organization, c.user, view.confirmed_owner, view.confirmed_chat]);
  };

  function PairingForm(props: { identity: string }) {
    const identity = untracked(() => props.identity);
    const view = untracked(status);
    const candidate = view.candidate!;
    const current = () => !busy() && identity === pairingKey();
    function confirm() {
      if (!current()) return;
      void control("confirm", { candidate });
    }
    return (
      <SettingsCard title={t("settings_wecom_state_awaiting_confirmation")}>
        <View class="gap-2.5">
          <WeComDetailRow label={t("settings_wecom_bot_id")} value={candidate.bot} mono />
          <WeComDetailRow
            label={t("settings_wecom_organization")}
            value={candidate.organization || t("settings_wecom_bot_scope")}
            mono={Boolean(candidate.organization)}
          />
          <WeComDetailRow label={t("settings_wecom_user")} value={candidate.user} mono />
          <View class="flex-row flex-wrap items-center gap-2 pt-1">
            <Button
              variant="primary"
              size="sm"
              testID="settings-wecom-confirm"
              label={t("settings_wecom_confirm")}
              disabled={!current()}
              onPress={confirm}
            />
          </View>
        </View>
      </SettingsCard>
    );
  }

  // A refreshed or replaced binding must not inherit a click on a stale row.
  const consoleKey = () => {
    const view = status();
    const session = view.persistent_console;
    const paused = session?.paused === true && session.enabled === true;
    if (
      statusFailed() ||
      !view.bound ||
      !view.confirmed_owner ||
      (!paused && !ownerAccess(view)) ||
      !session ||
      typeof session.enabled !== "boolean" ||
      !session.revision ||
      (!session.enabled && view.connection !== "ready")
    ) {
      return "";
    }
    return JSON.stringify([s.settingsEndpointRef(), session]);
  };

  function ConsoleAccessForm(props: { identity: string }) {
    const identity = untracked(() => props.identity);
    const session = untracked(status).persistent_console!;
    const full = session.enabled === true;
    return (
      <SettingToggleRow
        first
        testID="settings-wecom-console"
        title={t("settings_wecom_console")}
        note={t(full && session.paused ? "settings_wecom_console_paused" : "settings_wecom_console_note")}
        checked={full}
        disabled={busy() || identity !== consoleKey() || (!full && status().connection !== "ready")}
        onChange={(checked) => {
          if (identity === consoleKey() && checked !== full && (!checked || status().connection === "ready")) {
            void control(checked ? "enable_persistent_console" : "disable_console", { console_revision: session.revision });
          }
        }}
      />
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
      if (view.connection !== "unpaired" || !grantsKnown()) {
        code.set("");
        copied.set(false);
      }
    } catch (err) {
      console.warn("failed to refresh WeCom status:", (err as Error)?.message || err);
      if (version !== refreshVersion) return;
      statusFailed.set(true);
      status.set({ connection: "disabled" });
      code.set("");
      copied.set(false);
    }
  }

  async function control(action: string, fields: Record<string, unknown> = {}) {
    if (busy()) return;
    if ((statusFailed() || !grantsKnown()) && ["pair", "confirm", "approve", "enable_persistent_console"].includes(action)) return;
    busy.set(true);
    code.set("");
    copied.set(false);
    errorText.set("");
    try {
      const result: any = await endpointApiFetch(s.settingsEndpointRef(), "/settings/wecom", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action, ...fields }),
      });
      if (action === "pair") code.set(result.code || "");
      await refresh();
    } catch (err) {
      console.warn("WeCom control failed:", action, (err as Error)?.message || err);
      errorText.set((err as Error)?.message || t("settings_wecom_control_error"));
    } finally {
      busy.set(false);
    }
  }

  effect(() => {
    if (s.openChannel() !== "wecom") return;
    void refresh();
    const timer = setInterval(() => void refresh(), 2500);
    cleanup(() => {
      clearInterval(timer);
      refreshVersion++;
    });
  });

  const canPair = () => status().connection === "unpaired" && !status().bound && grantsKnown() && !statusFailed();
  const showError = () => statusFailed() || Boolean(errorText());

  return (
    <View class="gap-4">
      <SettingsCard
        title={t("uig_colors_status")}
        actions={
          <If when={status().connection === "credentials_rejected" || status().connection === "displaced"}>
            <Button
              variant="plain"
              size="xs"
              label={t("settings_wecom_reconnect")}
              disabled={busy()}
              onPress={() => void control("reconnect")}
            />
          </If>
        }
      >
        <View class="gap-2.5">
          <If when={!statusFailed()}>
            <Text class="text-sm text-(--text-sm) font-medium text-foreground" testID="settings-wecom-status">
              {t("settings_wecom_state_" + status().connection)}
            </Text>
          </If>
          <If when={showError()}>
            <Text class="text-xs text-(--text-xs) text-danger" role="alert" testID="settings-wecom-error">
              {errorText() || t("settings_wecom_control_error")}
            </Text>
          </If>
          <If when={status().confirmed_chat}>
            <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="settings-wecom-chat-active">
              {t("settings_wecom_confirmed_active")}
            </Text>
          </If>
          <If when={status().confirmed_owner && !direct()}>
            <View class="gap-1.5">
              <Text class="text-xs text-(--text-xs) text-subtle" testID="settings-wecom-owner-active">
                {t("settings_wecom_owner_active")}
              </Text>
              <If
                when={ownerAccess(status())}
                else={
                  <Text class="text-xs text-(--text-xs) text-danger" role="alert" testID="settings-wecom-access-unknown">
                    {t("settings_wecom_access_unknown")}
                  </Text>
                }
              >
                {(access) => (
                  <View class="gap-1">
                    <If
                      when={status().delayed_delivery}
                      else={
                        <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="settings-wecom-owner-passive">
                          {t("settings_wecom_owner_passive")}
                        </Text>
                      }
                    >
                      <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="settings-wecom-owner-delayed">
                        {t("settings_wecom_owner_delayed")}
                      </Text>
                    </If>
                    <Text class="text-xs text-(--text-xs) text-subtle" testID="settings-wecom-files">
                      {access().workspace ? t("settings_wecom_files_on") + " · " + access().workspace : t("settings_wecom_files_off")}
                    </Text>
                    <Text class="text-xs text-(--text-xs) text-subtle" testID="settings-wecom-commands">
                      {t(access().commands ? "settings_wecom_commands_on" : "settings_wecom_commands_off")}
                    </Text>
                  </View>
                )}
              </If>
            </View>
          </If>
          <If when={canPair()}>
            <View class="flex-row flex-wrap items-center gap-2 pt-1">
              <Button
                variant="primary"
                size="sm"
                testID="settings-wecom-pair"
                label={t("settings_wecom_pair")}
                loading={busy()}
                disabled={busy()}
                onPress={() => void control("pair")}
              />
            </View>
          </If>
          <If when={code() && grantsKnown() && status().connection === "unpaired"}>
            <SettingField label={t("settings_wecom_pair")} note={t("settings_wecom_pair_instruction")}>
              <View class="flex-row items-center gap-2">
                <TextField
                  class="min-w-0 flex-1"
                  value={"/pair " + code()}
                  readonly
                  accessibilityLabel={t("settings_wecom_pair")}
                  testID="settings-wecom-pair-code"
                />
                <Button
                  variant="outlined"
                  size="sm"
                  label={copied() ? t("settings_env_managed_copied") : t("action_copy")}
                  onPress={copyPairingCommand}
                  testID="settings-wecom-pair-copy"
                />
              </View>
            </SettingField>
          </If>
          <If when={status().bound}>
            <View class="flex-row flex-wrap items-center gap-2 border-t border-line-soft pt-3">
              <Button
                variant="plain"
                size="xs"
                label={t("settings_wecom_clear")}
                disabled={busy()}
                onPress={() => void control("clear")}
                testID="settings-wecom-clear"
              />
              <Button
                variant="outlined-danger"
                size="xs"
                label={t("settings_wecom_unpair")}
                disabled={busy()}
                onPress={() => void control("unpair")}
                testID="settings-wecom-unpair"
              />
            </View>
          </If>
        </View>
      </SettingsCard>

      <Each of={pairingKey() ? [pairingKey()] : []} key={(identity) => identity}>
        {(identity) => <PairingForm identity={identity()} />}
      </Each>

      <Each of={consoleKey() ? [consoleKey()] : []} key={(identity) => identity}>
        {(identity) => (
          <SettingsCard list>
            <ConsoleAccessForm identity={identity()} />
          </SettingsCard>
        )}
      </Each>

      <Each of={status().approvals || []} key={(approval) => approval.id}>
        {(approval) => (
          <SettingsCard title={t("settings_wecom_approval") + " · " + approval().tool}>
            <View class="gap-2.5">
              <View selectable>
                <Text class="font-mono text-xs text-(--text-xs) text-foreground">{approval().summary}</Text>
              </View>
              <View class="flex-row flex-wrap items-center gap-2">
                <Button
                  variant="primary"
                  size="xs"
                  label={t("settings_wecom_approve")}
                  disabled={busy() || !grantsKnown()}
                  onPress={() => void control("approve", { approval: approval().id })}
                />
                <Button
                  variant="outlined-danger"
                  size="xs"
                  label={t("settings_wecom_deny")}
                  disabled={busy()}
                  onPress={() => void control("deny", { approval: approval().id })}
                />
              </View>
            </View>
          </SettingsCard>
        )}
      </Each>

      <If when={status().job_target}>
        <SettingField label={t("settings_wecom_reminder_job")} note={t("settings_wecom_reminder_note")}>
          <View class="gap-2">
            <View selectable class="gap-0.5">
              <Text class="font-mono text-xs text-(--text-xs) text-foreground">{status().job_target}</Text>
              <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">
                {"wecom_user:" + status().job_target?.slice("wecom:".length)}
              </Text>
            </View>
            <View class="flex-row flex-wrap items-center gap-2">
              <TextField
                class="min-w-0 flex-1"
                value={job()}
                onChange={(value) => job.set(value)}
                accessibilityLabel={t("settings_wecom_reminder_job")}
              />
              <Button
                variant="outlined"
                size="sm"
                label={t("settings_wecom_reminder_use")}
                disabled={busy() || !job().trim()}
                onPress={() => void control("target_job", { job: job().trim(), target: status().job_target })}
              />
            </View>
          </View>
        </SettingField>
      </If>

      <Each of={status().tasks || []} key={(task) => task.id}>
        {(task) => (
          <View class={`gap-2 ${CARD_CORNERS} border border-line-faint bg-card p-3`}>
            <View class="flex-row flex-wrap items-center justify-between gap-2">
              <View selectable class="min-w-0 shrink">
                <Text class="font-mono text-xs text-(--text-xs) text-foreground">{task().id}</Text>
              </View>
              <Text class="text-xs text-(--text-xs) text-subtle">{t("settings_wecom_task_" + task().state)}</Text>
            </View>
            <If when={task().delivery}>
              <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("settings_wecom_delivery_" + task().delivery)}</Text>
            </If>
            <If when={task().duplicate_risk}>
              <Text class="text-xs text-(--text-xs) text-danger">{t("settings_wecom_duplicate_risk")}</Text>
            </If>
            <View class="flex-row flex-wrap items-center gap-2">
              <If when={task().resend}>
                {(retry) => (
                  <View class="gap-1.5">
                    <If
                      when={confirmResend() === retry().final}
                      else={
                        <Button
                          variant="plain"
                          size="xs"
                          label={t("settings_wecom_resend")}
                          disabled={busy()}
                          onPress={() => confirmResend.set(retry().final)}
                        />
                      }
                    >
                      <Text class="text-xs text-(--text-xs) text-muted-foreground">
                        {t("settings_wecom_resend_warning") + " · " + retry().destination + " · " + retry().part}
                      </Text>
                      <View class="flex-row flex-wrap items-center gap-2">
                        <Button
                          variant="primary"
                          size="xs"
                          label={t("settings_wecom_resend_confirm")}
                          disabled={busy()}
                          onPress={() => {
                            const { final, part } = retry();
                            confirmResend.set("");
                            void control("resend", { task: task().id, final, part });
                          }}
                        />
                        <Button
                          variant="plain"
                          size="xs"
                          label={t("settings_wecom_cancel")}
                          disabled={busy()}
                          onPress={() => confirmResend.set("")}
                        />
                      </View>
                    </If>
                  </View>
                )}
              </If>
              <If
                when={
                  ["pending", "running", "approval_wait", "approval_ready"].includes(task().state) ||
                  ["pending", "unknown", "attempting"].includes(task().delivery || "")
                }
              >
                <Button
                  variant="outlined-danger"
                  size="xs"
                  label={t("settings_wecom_stop")}
                  disabled={busy()}
                  onPress={() => void control("stop", { task: task().id })}
                />
              </If>
            </View>
          </View>
        )}
      </Each>
    </View>
  );
}

function ChannelPaneBody(props: { s: SettingsStore; wecomConfig: WeComConfigState }) {
  const s = props.s;
  const managed = () => s.channelManagedItem(s.openChannel());
  // The pane's forms take one field per row; the provider is here because the body is built
  // before the frame around it.
  return (
    <InSidePane.Provider value={true}>
    <View class="gap-4">
      <If when={s.openChannel() === "wecom"}>
        <View class="min-w-0" testID="settings-channel-wecom-config">
          <WeComConfigPanel s={s} state={props.wecomConfig} />
        </View>
      </If>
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
  const wecomConfig = createWeComConfigState(s);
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
      {frame(<ChannelPaneBody s={s} wecomConfig={wecomConfig} />)}
    </SidePane>
  );
}
