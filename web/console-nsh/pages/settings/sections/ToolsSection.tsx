// Tools: each configurable built-in tool with its switch, its Advanced settings and its schema, in
// groups; then cross-channel runtime tools with clickable channel badges, and Console-only owner &
// Solo tools.
import type { JSX } from "nsh";
import { Image, Text, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { TOOL_ADVANCED_CONFIG_GROUPS } from "../../../lib/core/config-field-groups.js";
import { Button, Icon } from "../../../components/ui";
import { InlineNotice } from "../../../components/settings/DialogShell";
import { GroupTitle, SettingToggleRow, SettingsCard } from "../../../components/settings-page/parts";
import { useRevealRow } from "../../../components/settings-page/reveal";
import { TOOL_CHANNEL_ITEMS, TOOL_CONSOLE_ITEMS, TOOL_GROUPS, type ReadonlyToolItem, type ToolChannel } from "../constants";
import type { SettingsStore } from "../store";
import { t } from "../i18n";
import { CONTROL_CORNERS } from "../../../components/corners";

function ChannelBadge(props: { channel: ToolChannel; toolId: string; onPress: () => void }) {
  const imageSrc = () => props.channel.logo || props.channel.logoSrc;
  return (
    <BaseButton
      onPress={props.onPress}
      accessibilityLabel={`${t("settings_tool_schema_preview")}: ${props.toolId} · ${props.channel.title}`}
      testID={`settings-tool-channel-${props.toolId}-${props.channel.id}`}
      class={`h-6 flex-row items-center gap-1.5 px-2 ${CONTROL_CORNERS} border border-line-soft bg-field/60 transition-colors duration-120 hover:border-line hover:bg-foreground/6`}
    >
      <If when={Boolean(imageSrc())} else={<Icon name={props.channel.icon || "PhPuzzlePiece"} size={13} color="subtle" />}>
        <Image class="overflow-hidden" src={imageSrc()!} accessibilityElementsHidden style={{ width: 13, height: 13 }} />
      </If>
      <Text class="text-xs text-(--text-xs) leading-(--leading-16) text-subtle" style={{ numberOfLines: 1 }}>
        {props.channel.title}
      </Text>
    </BaseButton>
  );
}

function ReadonlyToolRow(props: {
  item: ReadonlyToolItem;
  first?: boolean;
  extra?: JSX.Element;
  onPreviewSchema: () => void;
}) {
  const title = () => (props.item.titleKey ? t(props.item.titleKey) : props.item.id);
  const reveal = useRevealRow(title);
  return (
    <View
      ref={reveal.ref}
      style={reveal.style()}
      class={`flex-row items-center gap-4 rounded-(--radius) py-3 ${props.first ? "" : "border-t border-line-soft"} ${
        reveal.ringed() ? "ring-2 ring-blue" : ""
      }`}
      testID={`settings-tool-${props.item.id}`}
    >
      <View class="min-w-0 flex-1 flex-row items-start gap-2.5">
        <View class="mt-0.5">
          <Icon name={props.item.icon} size={16} color="subtle" />
        </View>
        <View class="min-w-0 flex-1 gap-1">
          <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{title()}</Text>
          <Text class="text-xs text-(--text-xs) leading-(--leading-20-3) text-muted-foreground">{t(props.item.noteKey)}</Text>
          {props.extra}
        </View>
      </View>
      <View class="flex-row items-center gap-2">
        <Button
          variant="plain"
          size="xs"
          iconOnly
          icon="PhBracketsCurly"
          title={t("settings_tool_schema_preview")}
          onPress={props.onPreviewSchema}
          testID={`settings-tool-${props.item.id}-schema`}
        />
      </View>
    </View>
  );
}

export function ToolsSection(props: { s: SettingsStore }) {
  const s = props.s;
  const busy = () => s.agentLoading() || s.agentSaving();
  const hasAdvanced = (id: string) => Boolean((TOOL_ADVANCED_CONFIG_GROUPS as Record<string, unknown>)[id]);
  const channelsForTool = (toolId: string) => s.toolChannels().filter((channel) => channel.tools.includes(toolId));
  return (
    <View class="gap-4" testID="settings-tools">
      <SettingsCard title={s.selectedSection()?.title}>
        <If when={s.activeSaveKind() === "agent" && s.agentValidationVisible() && s.agentValidationError()}>
          <InlineNotice type="error" text={s.agentValidationError()} />
        </If>
        <If when={s.activeSaveKind() === "agent" && s.agentSettingsReadOnly()}>
          <InlineNotice type="warning" text={s.agentSettingsReadOnlyMessage()} />
        </If>
        <View class="gap-6">
          <Each of={TOOL_GROUPS} key={(group) => group.id}>
            {(group) => (
              <View class="gap-2">
                <GroupTitle text={t(group().titleKey)} />
                <View class="border-t border-line-soft">
                  <Each of={group().tools} key={(item) => item.id}>
                    {(item, index) => (
                      <SettingToggleRow
                        first={index() === 0}
                        title={t(item().titleKey)}
                        note={t(item().noteKey)}
                        leading={
                          <View class="mt-0.5">
                            <Icon name={item().icon} size={16} color="subtle" />
                          </View>
                        }
                        checked={item().toggle === false ? true : !!s.state.tools[item().id]}
                        disabled={item().toggle === false || busy() || s.agentSettingsReadOnly()}
                        onChange={(checked) => s.setToolEnabled(item().id, checked)}
                        testID={`settings-tool-${item().id}`}
                        actions={
                          <>
                            <If when={hasAdvanced(item().id)}>
                              <Button
                                variant="plain"
                                size="xs"
                                iconOnly
                                icon="PhGearSix"
                                title={t("settings_advanced_action")}
                                disabled={busy()}
                                onPress={() => s.openToolAdvancedSettings(item())}
                                testID={`settings-tool-${item().id}-advanced`}
                              />
                            </If>
                            <Button
                              variant="plain"
                              size="xs"
                              iconOnly
                              icon="PhBracketsCurly"
                              title={t("settings_tool_schema_preview")}
                              onPress={() => void s.previewToolSchema(item())}
                              testID={`settings-tool-${item().id}-schema`}
                            />
                          </>
                        }
                      />
                    )}
                  </Each>
                </View>
              </View>
            )}
          </Each>

          <View class="gap-2" testID="settings-tool-channels">
            <View class="gap-0.5">
              <GroupTitle text={t("settings_tool_group_channels")} />
              <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground">{t("settings_tool_group_note_channels")}</Text>
            </View>
            <View class="border-t border-line-soft">
              <Each of={TOOL_CHANNEL_ITEMS} key={(item) => item.id}>
                {(item, index) => {
                  const supported = () => channelsForTool(item().id);
                  return (
                    <ReadonlyToolRow
                      item={item()}
                      first={index() === 0}
                      onPreviewSchema={() => {
                        const firstChannel = supported()[0];
                        if (firstChannel) void s.previewChannelToolSchema(firstChannel, item());
                      }}
                      extra={
                        <If when={supported().length > 0}>
                          <View class="flex-row flex-wrap items-center gap-1.5 pt-0.5">
                            <Each of={supported()} key={(channel) => channel.id}>
                              {(channel) => (
                                <ChannelBadge
                                  channel={channel()}
                                  toolId={item().id}
                                  onPress={() => void s.previewChannelToolSchema(channel(), item())}
                                />
                              )}
                            </Each>
                          </View>
                        </If>
                      }
                    />
                  );
                }}
              </Each>
            </View>
          </View>

          <View class="gap-2" testID="settings-tool-console">
            <View class="gap-0.5">
              <GroupTitle text={t("settings_tool_group_console")} />
              <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground">{t("settings_tool_group_note_console")}</Text>
            </View>
            <View class="border-t border-line-soft">
              <Each of={TOOL_CONSOLE_ITEMS} key={(item) => item.id}>
                {(item, index) => (
                  <ReadonlyToolRow
                    item={item()}
                    first={index() === 0}
                    onPreviewSchema={() => void s.previewConsoleToolSchema(item())}
                  />
                )}
              </Each>
            </View>
          </View>
        </View>
      </SettingsCard>
    </View>
  );
}
