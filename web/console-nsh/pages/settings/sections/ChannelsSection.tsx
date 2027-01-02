// Channels: a tile per channel (configured first), and the channel's settings in a pane at the
// right (a sheet on phones). Closing the pane keeps the draft: it stays in the save bar, and the
// tile shows it is unsaved.
import type { JSX } from "nsh";
import { batch, Image, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { endpointApiFetch } from "../../../lib/core/context.js";
import { CHANNEL_TRIGGER_CONFIG_GROUPS } from "../../../lib/core/config-field-groups.js";
import { DropdownMenu, Icon, Kicker, MenuIconTrigger, SelectField, SidePane, SidePaneClose, TextField } from "../../../components/ui";
import { SCROLLBAR } from "../../../components/motion";
import { ConfigSettingsPanel, type ConfigGroup } from "../../../components/settings/ConfigSettingsPanel";
import { EnvManagedField } from "../../../components/settings/EnvManagedField";
import { PluginConfigSection } from "../../../components/settings/PluginConfigSection";
import { PluginLoginPanel } from "../../../components/settings/PluginLoginPanel";
import { InSidePane } from "../../../components/settings/SettingFields";
import { SecretInput } from "../../../components/settings/SecretInput";
import { WorkspaceDirPickerDialog } from "../../../components/shared/WorkspaceDirPickerDialog";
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
  | { kind: "trigger" };

const CHANNEL_FIELDS: Record<string, { metaKey: string; fields: Field[] }> = {};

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
    <View class="min-h-4 gap-[22px]" testID="settings-channels">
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
  }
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

function ChannelPaneBody(props: { s: SettingsStore }) {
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
      {frame(<ChannelPaneBody s={s} />)}
    </SidePane>
  );
}
