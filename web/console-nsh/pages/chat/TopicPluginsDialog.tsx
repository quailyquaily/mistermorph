// The composer's Plugins entry: the agent's plugins that have a page, each with a switch that loads
// it in the conversation (its page then opens beside it, in a tab) or takes it out. Each change is
// kept with the topic at once, as the Plugins settings' switches send theirs.
import { Text, View } from "nsh";
import { PluginLogo } from "../../components/plugins/PluginLogo";
import { Modal } from "../../components/ui";
import { SettingSwitch } from "../../components/settings-page/parts";
import { t } from "../../components/chat/i18n";
import type { ChatController } from "./chatController";

export function TopicPluginsDialog(props: { c: ChatController }) {
  const c = props.c;
  return (
    <Modal open={c.topicPluginsOpen()} onClose={() => c.closeTopicPlugins()} title={t("settings_plugins_title")} size="sm" testID="chat-topic-plugins">
      <View>
        <Each of={c.canvas.catalog()} key={(plugin) => plugin.name}>
          {(plugin, index) => (
            <View class={`flex-row items-center gap-3 py-3 ${index() > 0 ? "border-t border-line-faint" : ""}`} testID={`chat-topic-plugin-${plugin().name}`}>
              <PluginLogo
                endpointRef={c.submitEndpointRef()}
                name={plugin().name}
                logoHash={plugin().logoHash}
                size={32}
                testID={`chat-topic-plugin-logo-${plugin().name}`}
              />
              <View class="min-w-0 flex-1 gap-0.5">
                <Text class="text-sm text-(--text-sm) font-medium text-foreground line-clamp-1">{plugin().title}</Text>
                <If when={plugin().title !== plugin().name}>
                  <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground line-clamp-1">{plugin().name}</Text>
                </If>
              </View>
              <SettingSwitch
                checked={c.canvas.loaded(plugin().name)}
                accessibilityLabel={plugin().title}
                onChange={(on) => c.setTopicPlugin(plugin().name, on)}
                testID={`chat-topic-plugin-switch-${plugin().name}`}
              />
            </View>
          )}
        </Each>
      </View>
    </Modal>
  );
}
