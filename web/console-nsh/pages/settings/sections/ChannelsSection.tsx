// Channels: a tile per channel (configured first), and the channel's settings in a pane at the
// right (a sheet on phones). Closing the pane keeps the draft: it stays in the save bar, and the
// tile shows it is unsaved.
import type { JSX } from "nsh";
import { batch, cleanup, computed, effect, Image, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { endpointApiFetch } from "../../../lib/core/context.js";
import { buildConfigUpdate, createConfigDraft } from "../../../lib/core/config-fields.js";
import { CHANNEL_TRIGGER_CONFIG_GROUPS } from "../../../lib/core/config-field-groups.js";
import { Button, DropdownMenu, Icon, Kicker, MenuIconTrigger, SelectField, SidePane, SidePaneClose, TextField } from "../../../components/ui";
import { SCROLLBAR } from "../../../components/motion";
import {
  ConfigSettingsPanel,
  SettingsSaveRegistryContext,
  type ConfigGroup,
  type ConfigPanelState,
  type ConfigUpdate,
} from "../../../components/settings/ConfigSettingsPanel";
import { EnvManagedField } from "../../../components/settings/EnvManagedField";
import { PluginConfigSection } from "../../../components/settings/PluginConfigSection";
import { PluginLoginPanel } from "../../../components/settings/PluginLoginPanel";
import { InSidePane } from "../../../components/settings/SettingFields";
import { SecretInput } from "../../../components/settings/SecretInput";
import { WorkspaceDirPickerDialog } from "../../../components/shared/WorkspaceDirPickerDialog";
import { DirtyDot, PaneHead, SettingField, SettingsCard, SettingToggleRow } from "../../../components/settings-page/parts";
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
  | { kind: "wecom" };

// Each channel's fields, in the Vue page's order. `key` is the i18n stem: `<stem>_label`,
// `<stem>_placeholder`, `<stem>_note`.
const CHANNEL_FIELDS: Record<string, { metaKey: string; fields: Field[] }> = {
  wecom: { metaKey: "settings_wecom_note", fields: [{ kind: "wecom" }] },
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
function ChannelTile(props: {
  s: SettingsStore;
  item: {
    id: string;
    titleKey: string;
    title?: string;
    iconDataUrl?: string;
    isPlugin?: boolean;
    configured: boolean;
    running: boolean;
    dirty: boolean;
  };
}) {
  const s = props.s;
  const hovered = signal(false);
  const active = () => s.openChannel() === props.item.id;
  const lit = () => props.item.configured || hovered();
  const phone = () => isMobile();
  const label = () => props.item.title || t(props.item.titleKey);
  const imageSrc = () => (props.item.iconDataUrl ? props.item.iconDataUrl : CHANNEL_LOGOS[props.item.id.replace(/^plugin:/, "")]);
  return (
    <View class={phone() ? "min-w-0" : ""} onMouseEnter={() => hovered.set(true)} onMouseLeave={() => hovered.set(false)}>
      <BaseButton
        onPress={() => s.openChannelPane(props.item.id)}
        selected={active()}
        accessibilityLabel={label()}
        testID={`settings-channel-${props.item.id}`}
        class={`${phone() ? "w-full gap-1.5 p-2" : "size-36 gap-2.5 p-3"} items-center justify-center overflow-hidden ${CARD_CORNERS} border bg-card transition-colors duration-120 focus:outline-2 focus:outline-blue ${
          active() || hovered() ? "border-blue/45" : "border-line"
        }`}
        style={phone() ? { aspectRatio: 1 } : undefined}
      >
        <If
          when={Boolean(imageSrc())}
          else={
            <View
              accessibilityElementsHidden
              testID={`settings-channel-${props.item.id}-logo`}
              class="items-center justify-center overflow-hidden"
              style={{
                ...(phone() ? { width: "44%", maxWidth: 44, maxHeight: 44, aspectRatio: 1 } : { width: 44, height: 44 }),
                opacity: props.item.configured ? 1 : hovered() ? 0.8 : 0.45,
              }}
            >
              <Icon name="PhPuzzlePiece" size={28} class={lit() ? "text-foreground" : "text-subtle"} />
            </View>
          }
        >
          <Image
            src={imageSrc()}
            accessibilityElementsHidden
            testID={`settings-channel-${props.item.id}-logo`}
            class={`overflow-hidden ${lit() ? "" : "grayscale"}`}
            style={{
              ...(phone() ? { width: "44%", maxWidth: 44, maxHeight: 44, aspectRatio: 1 } : { width: 44, height: 44 }),
              opacity: props.item.configured ? 1 : hovered() ? 0.8 : 0.45,
            }}
          />
        </If>
        <Text
          testID={`settings-channel-${props.item.id}-name`}
          class="max-w-full text-center text-xs text-(--text-xs) leading-(--leading-16-2) text-subtle"
          style={phone() ? { numberOfLines: 2 } : undefined}
        >
          {label()}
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
      return (
        <SettingField label={t("settings_console_group_trigger_label")} note={t(`settings_console_${channel}_group_trigger_note`)}>
          <SelectField
            items={s.groupTriggerItems().map((item) => ({ value: item.value, label: item.title }))}
            value={s.groupTriggerItems().some((item) => item.value === draft().group_trigger_mode) ? draft().group_trigger_mode : "talkative"}
            onChange={(value) => s.updateGroupTrigger(channel as any, value)}
            testID={`settings-${channel}-group-trigger`}
          />
        </SettingField>
      );
    }
    case "wecom":
      return <WeComPanel s={s} />;
  }
}

type WeComCandidate = { id: string; bot: string; organization: string; user: string };
type WeComStatus = {
  connection: string;
  candidate?: WeComCandidate;
  confirmed_chat?: boolean;
  delayed_delivery?: boolean;
  job_target?: string;
  bound?: boolean;
  owner?: { bot: string; organization: string; user: string };
  approvals?: { id: string; tool: string; summary: string }[];
  tasks?: {
    id: string;
    state: string;
    delivery?: string;
    duplicate_risk?: boolean;
    resend?: { final: string; part: number; destination: string };
  }[];
};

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
  const statusFailed = signal(false);
  // The one-time code the bot sent to the user's own WeCom chat, as typed here. The Console never
  // creates or shows a code: it only checks one, and binding is a separate, explicit step.
  const pairCode = signal("");
  const busy = signal(false);
  const errorText = signal("");
  const job = signal("");
  const confirmResend = signal("");

  const accessNote = () => t(status().confirmed_chat ? "settings_wecom_pair_access_chat" : "settings_wecom_pair_access");

  // Remount the form whenever a candidate, mode, or endpoint changes.
  const pairingKey = () => {
    const view = status();
    const c = view.candidate;
    if (view.connection !== "awaiting_confirmation" || !c?.id || statusFailed()) return "";
    return JSON.stringify([s.settingsEndpointRef(), c.id, c.bot, c.organization, c.user, view.confirmed_chat]);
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
          <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="settings-wecom-confirm-access">
            {accessNote()}
          </Text>
          <Text class="text-xs text-(--text-xs) text-danger">{t("settings_wecom_pair_warning")}</Text>
          <View class="flex-row flex-wrap items-center gap-2 pt-1">
            <Button
              variant="primary"
              size="sm"
              testID="settings-wecom-confirm"
              label={t("settings_wecom_confirm")}
              disabled={!current()}
              onPress={confirm}
            />
            <Button
              variant="plain"
              size="sm"
              testID="settings-wecom-pair-cancel"
              label={t("settings_wecom_pair_cancel")}
              disabled={busy()}
              onPress={() => void control("pair_cancel")}
            />
          </View>
        </View>
      </SettingsCard>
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
      if (view.connection !== "unpaired") pairCode.set("");
    } catch (err) {
      console.warn("failed to refresh WeCom status:", (err as Error)?.message || err);
      if (version !== refreshVersion) return;
      statusFailed.set(true);
      status.set({ connection: "disabled" });
      pairCode.set("");
    }
  }

  async function control(action: string, fields: Record<string, unknown> = {}) {
    if (busy()) return;
    if (statusFailed() && ["pair_code", "confirm", "approve"].includes(action)) return;
    busy.set(true);
    errorText.set("");
    try {
      await endpointApiFetch(s.settingsEndpointRef(), "/settings/wecom", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action, ...fields }),
      });
      if (action === "pair_code") pairCode.set("");
      await refresh();
    } catch (err) {
      console.warn("WeCom control failed:", action, (err as Error)?.message || err);
      // The server gives no reason for a refused code, so that a guess learns nothing.
      errorText.set(action === "pair_code" ? t("settings_wecom_pair_code_error") : (err as Error)?.message || t("settings_wecom_control_error"));
    } finally {
      busy.set(false);
    }
  }

  function checkPairCode() {
    const code = untracked(pairCode).trim();
    if (!code || !untracked(canPair)) return;
    void control("pair_code", { code });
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

  const canPair = () => status().connection === "unpaired" && !status().bound && !statusFailed();
  // The states in which nothing dials until the owner asks: the service refused the bot or gave
  // its place away, or the built-in plugin that holds the socket is off or did not start.
  const canReconnect = () => ["credentials_rejected", "displaced", "transport_unavailable"].includes(status().connection);
  const showError = () => statusFailed() || Boolean(errorText());

  return (
    <View class="gap-4">
      <SettingsCard
        title={t("uig_colors_status")}
        actions={
          <If when={canReconnect()}>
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
          <If when={status().bound && status().owner}>
            <View class="gap-2.5 border-t border-line-soft pt-3" testID="settings-wecom-owner">
              <Text class="text-xs text-(--text-xs) font-medium text-subtle">{t("settings_wecom_owner")}</Text>
              <WeComDetailRow label={t("settings_wecom_bot_id")} value={status().owner?.bot || ""} mono />
              <WeComDetailRow
                label={t("settings_wecom_organization")}
                value={status().owner?.organization || t("settings_wecom_bot_scope")}
                mono={Boolean(status().owner?.organization)}
              />
              <WeComDetailRow label={t("settings_wecom_user")} value={status().owner?.user || ""} mono testID="settings-wecom-owner-user" />
            </View>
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

      <If when={canPair()}>
        <SettingsCard title={t("settings_wecom_pair_title")} testID="settings-wecom-pair">
          <View class="gap-2.5">
            <View class="gap-1">
              <Text class="text-xs text-(--text-xs) text-foreground">{t("settings_wecom_pair_step_send")}</Text>
              <Text class="text-xs text-(--text-xs) text-foreground">{t("settings_wecom_pair_step_code")}</Text>
              <Text class="text-xs text-(--text-xs) text-foreground">{t("settings_wecom_pair_step_enter")}</Text>
            </View>
            <View class="flex-row items-center gap-2">
              <TextField
                class="min-w-0 flex-1"
                value={pairCode()}
                onChange={(value) => pairCode.set(value)}
                onSubmit={checkPairCode}
                placeholder="XXXX-XXXX"
                disabled={busy()}
                accessibilityLabel={t("settings_wecom_pair_code")}
                testID="settings-wecom-pair-code"
              />
              <Button
                variant="primary"
                size="sm"
                label={t("settings_wecom_pair_check")}
                loading={busy()}
                disabled={busy() || !pairCode().trim()}
                onPress={checkPairCode}
                testID="settings-wecom-pair-check"
              />
            </View>
            <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="settings-wecom-pair-access">
              {accessNote()}
            </Text>
            <Text class="text-xs text-(--text-xs) text-danger" testID="settings-wecom-pair-warning">
              {t("settings_wecom_pair_warning")}
            </Text>
          </View>
        </SettingsCard>
      </If>

      <Each of={pairingKey() ? [pairingKey()] : []} key={(identity) => identity}>
        {(identity) => <PairingForm identity={identity()} />}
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
                  disabled={busy()}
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

/**
 * Where the service a plugin channel talks to sends its webhook requests: the path under the
 * Console's address, for a channel that takes any (its `webhook` capability); "" otherwise.
 */
export function pluginWebhookPath(plugin: any): string {
  const channel = plugin?.channel;
  const id = String(channel?.id || "").trim();
  const capabilities = Array.isArray(channel?.capabilities) ? channel.capabilities : [];
  return id && capabilities.includes("webhook") ? `/webhooks/channel/${id}` : "";
}

function ChannelPaneBody(props: { s: SettingsStore; wecomConfig: WeComConfigState }) {
  const s = props.s;
  const managed = () => s.channelManagedItem(s.openChannel());
  const pluginItem = () => s.openPluginChannel();
  const dirPickerOpen = signal(false);
  const dirPickerTarget = signal<{ initial: string; apply: (dir: string) => void } | null>(null);
  // The pane's forms take one field per row; the provider is here because the body is built
  // before the frame around it.
  return (
    <InSidePane.Provider value={true}>
    <View class="gap-4">
      <If when={pluginItem()}>
        {(plugin) => (
          <View class="gap-4" testID={`settings-channel-plugin-${plugin().channel?.id || plugin().name}`}>
            <If when={plugin().channel?.login}>
              {(login) => (
                <PluginLoginPanel
                  request={endpointApiFetch as any}
                  endpointRef={s.settingsEndpointRef()}
                  pluginName={plugin().name}
                  login={login()}
                  values={plugin().config}
                  secrets={plugin().config_secrets}
                  disabled={s.pluginChannelWorking() || s.consoleLoading() || s.consoleSaving()}
                  onChanged={() => void s.loadChannelPlugins()}
                />
              )}
            </If>
            <If when={pluginWebhookPath(plugin())}>
              {(path) => (
                <View class={`gap-1.5 ${CARD_CORNERS} border border-line-faint bg-card p-3`} testID="settings-channel-webhook">
                  <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("settings_channel_webhook_label")}</Text>
                  <View selectable>
                    <Text class="font-mono text-sm text-(--text-sm) text-foreground" testID="settings-channel-webhook-path">
                      {path()}
                    </Text>
                  </View>
                  <Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground">{t("settings_channel_webhook_note")}</Text>
                </View>
              )}
            </If>
            <If when={(plugin().config_fields?.length || 0) > 0}>
              <PluginConfigSection
                pluginName={plugin().name}
                fields={plugin().config_fields || []}
                values={plugin().config}
                secrets={plugin().config_secrets}
                disabled={s.pluginChannelWorking() || s.consoleLoading() || s.consoleSaving()}
                error={s.pluginChannelConfigError()}
                onBrowsePath={(_key, current, apply) => {
                  dirPickerTarget.set({ initial: current, apply });
                  dirPickerOpen.set(true);
                }}
                onSave={(name, payload) => s.savePluginChannelConfig(name, payload)}
              />
            </If>
          </View>
        )}
      </If>
      <If when={s.openChannel() === "wecom"}>
        <View class="min-w-0" testID="settings-channel-wecom-config">
          <WeComConfigPanel s={s} state={props.wecomConfig} />
        </View>
      </If>
      <Each of={s.openChannel() && !pluginItem() ? [s.openChannel()] : []} key={(id) => id}>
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
              note={item().noteKey ? t(item().noteKey) : undefined}
              checked={s.isManagedRuntimeEnabled(s.openChannel())}
              disabled={s.consoleLoading() || s.consoleSaving()}
              onChange={(checked) => s.setManagedRuntimeEnabled(untracked(s.openChannel), checked)}
              testID="settings-channel-run-in-console"
            />
          </View>
        )}
      </If>
      <WorkspaceDirPickerDialog
        open={dirPickerOpen()}
        endpointRef={s.settingsEndpointRef()}
        initialDir={dirPickerTarget()?.initial || ""}
        onClose={() => {
          batch(() => {
            dirPickerOpen.set(false);
            dirPickerTarget.set(null);
          });
        }}
        onConfirm={(dir) => {
          const target = untracked(dirPickerTarget);
          batch(() => {
            dirPickerOpen.set(false);
            dirPickerTarget.set(null);
          });
          target?.apply(dir);
        }}
      />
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
          <SidePaneClose title={t("settings_channel_close")} onPress={() => s.closeChannelPane()} testID="settings-channel-close" />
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
    <View class="flex-1" testID="settings-channel-pane" accessibilityLabel={s.openChannelLabel()}>
      <ChannelPaneHeader s={s} />
      <Scroll class="flex-1" contentClass={`gap-4 px-4 pt-4 ${s.saveBarVisible() ? "pb-[88px]" : "pb-6"}`} scrollbar={SCROLLBAR}>
        {body}
      </Scroll>
    </View>
    </InSidePane.Provider>
  );
  return (
    <SidePane open={open()} onClose={() => s.closeChannelPane()} label={s.openChannelLabel()}>
      {frame(<ChannelPaneBody s={s} wecomConfig={wecomConfig} />)}
    </SidePane>
  );
}
