// The body of a plugin_install approval card: the plugin and where it comes from, then what
// approving lets it do: the shell commands its hooks run, what it sets in the environment, and
// its skills. Laid out as ChatSkillInstallPreview is; the hook commands are never folded, since
// they are what the person approves.
import type { JSX } from "nsh";
import { Text, View } from "nsh";
import { Icon } from "../ui";
import { PluginLogo } from "../plugins/PluginLogo";
import { openChatLink } from "./ChatMarkdown";
import { t } from "./i18n";
import { CONTROL_CORNERS } from "../corners";

function Param(props: { name: string; children?: JSX.Element }) {
  return (
    <View class="flex-row gap-2">
      <Text class="w-(--col-112) font-mono text-xs text-(--text-xs) text-muted-foreground">{props.name}</Text>
      <View class="min-w-0 flex-1 gap-1">{props.children}</View>
    </View>
  );
}

function ErrorLine(props: { text: string }) {
  return (
    <View role="alert" class="flex-row items-start gap-1.5">
      <Icon name="PhInfo" size={14} color="danger" />
      <Text class="min-w-0 flex-1 text-xs text-(--text-xs) text-danger">{props.text}</Text>
    </View>
  );
}

function Code(props: { text: string }) {
  return (
    <View selectable class={`${CONTROL_CORNERS} bg-paper p-2`}>
      <Text class="font-mono text-xs text-(--text-xs) text-foreground">{props.text}</Text>
    </View>
  );
}

/** `note` replaces the closing line, which speaks of the approval card's Approve button. */
export function ChatPluginInstallPreview(props: { preview: any; endpointRef?: string; note?: string }) {
  const p = () => props.preview;
  const replaceTarget = () => {
    const cur = p();
    let label = String(cur.name || "").trim();
    if (cur.installedVersion) label += ` ${cur.installedVersion}`;
    if (cur.installedSource) label += ` (${cur.installedSource})`;
    return label;
  };
  return (
    <View class="gap-3" testID="chat-plugin-preview">
      <If when={!p().expired} else={<ErrorLine text={t("chat_plugin_preview_expired")} />}>
        <If when={p().mismatch}>
          <ErrorLine text={t("chat_plugin_preview_mismatch")} />
        </If>
        <If when={p().builtin}>
          <ErrorLine text={t("chat_plugin_preview_builtin", { name: p().name })} />
        </If>
        <If when={p().installed && !p().builtin && !p().replace}>
          <ErrorLine text={t("chat_plugin_preview_installed", { name: p().name })} />
        </If>
        <View class="flex-row items-start gap-2.5">
          <PluginLogo
            endpointRef={props.endpointRef ?? ""}
            previewId={p().previewId}
            name={p().name}
            logoHash={p().logoHash}
            size={36}
            testID="chat-plugin-preview-logo"
          />
          <View class="min-w-0 flex-1 gap-0.5">
            <View class="flex-row flex-wrap items-baseline gap-1.5">
              <Text class="text-sm text-(--text-sm) font-semibold text-foreground">{p().title || p().name}</Text>
              <If when={p().version}>
                <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">{p().version}</Text>
              </If>
            </View>
            <If when={p().description}>
              <Text class="text-xs text-(--text-xs) text-subtle">{p().description}</Text>
            </If>
          </View>
        </View>
        <View class="gap-1.5">
          <Param name={t("chat_skill_preview_source")}>
            <View class="flex-row flex-wrap items-center gap-1">
              <Text role="link" class="min-w-0 shrink text-xs text-(--text-xs) text-blue underline" onPress={() => openChatLink(p().sourceURL)}>
                {p().sourceURL}
              </Text>
              {/* A folder on the agent's machine has no commit: it is read in place. */}
              <If when={p().commit}>
                <Text class="min-w-0 shrink font-mono text-xs text-(--text-xs) text-muted-foreground">@{p().commit}</Text>
              </If>
            </View>
            <If when={p().folder}>
              <Text class="font-mono text-xs text-(--text-xs) text-foreground">{p().folder}</Text>
            </If>
          </Param>
          <If when={p().installed && !p().builtin && p().replace}>
            <Param name={t("chat_skill_preview_replaces")}>
              <Text class="text-xs text-(--text-xs) text-foreground">{t("chat_plugin_preview_replaces_yes", { target: replaceTarget() })}</Text>
            </Param>
          </If>
          <If when={p().skills.length}>
            <Param name={t("settings_plugins_skills")}>
              <Text class="font-mono text-xs text-(--text-xs) text-foreground">{p().skills.map((skill: any) => skill.name).join("\n")}</Text>
            </Param>
          </If>
          <If when={p().env.length}>
            <Param name={t("chat_plugin_preview_env")}>
              <Text class="font-mono text-xs text-(--text-xs) text-foreground">
                {p().env.map((item: any) => `${item.name}=${item.value}`).join("\n")}
              </Text>
            </Param>
          </If>
          <If when={p().capabilities?.length}>
            <Param name={t("settings_group_capabilities")}>
              <Text class="font-mono text-xs text-(--text-xs) text-foreground">{p().capabilities.join(", ")}</Text>
            </Param>
          </If>
          <If when={p().canvas}>
            <Param name={t("chat_canvas_label")}>
              <Text class="font-mono text-xs text-(--text-xs) text-foreground">{p().canvas}</Text>
            </Param>
          </If>
          <If when={p().canvasMedia?.length}>
            <Param name={t("chat_plugin_preview_media")}>
              <Text class="font-mono text-xs text-(--text-xs) text-foreground">
                {p()
                  .canvasMedia.map((media: any) => media.origin || t("chat_plugin_preview_media_setting", { key: media.config }))
                  .join("\n")}
              </Text>
            </Param>
          </If>
          <If when={p().configFields?.length}>
            <Param name={t("settings_plugins_config")}>
              <Text class="text-xs text-(--text-xs) text-subtle">
                {p().configFields
                  .map((f: any) => {
                    const tags = [f.type, f.required ? "required" : "", f.env ? `env=${f.env}` : ""].filter(Boolean).join(", ");
                    return `${f.key} (${tags})`;
                  })
                  .join("\n")}
              </Text>
            </Param>
          </If>
          <If when={p().skipped.length}>
            <Param name={t("settings_plugins_skipped")}>
              <Text class="text-xs text-(--text-xs) text-subtle">{p().skipped.join(", ")}</Text>
            </Param>
          </If>
        </View>
        <View class="gap-1.5" testID="chat-plugin-preview-hooks">
          <Text class="font-mono text-xs text-(--text-xs) uppercase text-muted-foreground">{t("settings_plugins_hooks")}</Text>
          <If when={p().hooks.length} else={<Text class="text-xs text-(--text-xs) text-subtle">{t("chat_plugin_preview_no_hooks")}</Text>}>
            <Each of={p().hooks} key={(hook: any, index) => `${index}:${hook.event}`}>
              {(hook: () => any) => (
                <View class="gap-1">
                  <Text class="font-mono text-xs text-(--text-xs) text-subtle">{hook().matcher ? `${hook().event} (${hook().matcher})` : hook().event}</Text>
                  <Code text={hook().command} />
                </View>
              )}
            </Each>
          </If>
          {/* Its MCP servers are started, or called, while the plugin is on: listed with the hooks' commands. */}
          <Each of={p().mcpServers ?? []} key={(server: any) => server.name}>
            {(server: () => any) => (
              <View class="gap-1">
                <Text class="font-mono text-xs text-(--text-xs) text-subtle">{`MCP (${server().name})`}</Text>
                <Code text={server().command} />
              </View>
            )}
          </Each>
          {/* Its memory module is told what is said while the plugin is on: listed with what runs. */}
          <If when={p().memory}>
            <View class="gap-1">
              <Text class="font-mono text-xs text-(--text-xs) text-subtle">{t("nav_memories")}</Text>
              <Code text={p().memory} />
            </View>
          </If>
          {/* Its JS tools module runs in-process when its tools are called: listed with what runs. */}
          <If when={p().tools}>
            <View class="gap-1">
              <Text class="font-mono text-xs text-(--text-xs) text-subtle">{t("settings_role_tools")}</Text>
              <Code text={p().tools} />
            </View>
          </If>
          {/* Its background service module runs automatically while the plugin is on: listed with what runs. */}
          <If when={p().service}>
            <View class="gap-1">
              <Text class="font-mono text-xs text-(--text-xs) text-subtle">{t("settings_plugins_service")}</Text>
              <Code text={p().service} />
            </View>
          </If>
          {/* A button of the plugin's page runs these: commands like the hooks', listed with them. */}
          <Each of={p().canvasCommands} key={(action: any) => action.name}>
            {(action: () => any) => (
              <View class="gap-1">
                <Text class="font-mono text-xs text-(--text-xs) text-subtle">{`${t("chat_canvas_label")} (${action().name})`}</Text>
                <Code text={action().command} />
              </View>
            )}
          </Each>
        </View>
        <Text class="text-xs text-(--text-xs) text-muted-foreground">{props.note ?? t("chat_plugin_preview_note")}</Text>
      </If>
    </View>
  );
}
