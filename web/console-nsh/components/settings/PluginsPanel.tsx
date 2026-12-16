// The Plugins section of Settings: the agent's installed plugins (Claude Code-format, docs/plugins.md)
// with an on/off switch each, and a side pane that installs one or shows one's skills and hooks with
// Update and Remove. Built as the MCP servers list is (MCPSettingsPanel.tsx); unlike it, each change
// is its own request to the agent (/settings/plugins…), which answers with the new list.
import { batch, effect, signal, Text, untracked, View, windowSize } from "nsh";
import { endpointApiFetch } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { navigate } from "../../lib/router";
import { canvasIntent } from "../../lib/pluginCanvas";
import { Button, DropdownMenu, Icon, type MenuEntry, MenuIconTrigger, MessageDialog, Modal, Skeleton, TextField } from "../ui";
import { PluginCanvasView } from "../plugins/PluginCanvasView";
import { ChatPluginInstallPreview } from "../chat/ChatPluginInstallPreview";
import { pluginInstallApproval } from "../../lib/core/chat-approvals.js";
import { WorkspaceDirPickerDialog } from "../shared/WorkspaceDirPickerDialog";
import { SettingSwitch, SettingsCard } from "../settings-page/parts";
import { t } from "./DialogShell";
import { type PaneTarget, SettingsPane, usePaneTarget } from "./PaneTarget";
import { CARD_CORNERS } from "../corners";

/** An installed plugin as GET /settings/plugins lists it (internal/plugins/http.go View). */
export interface PluginItem {
  name: string;
  source: string;
  linked?: boolean;
  // Comes inside the program: switched on and off, never updated or removed here.
  builtin?: boolean;
  enabled: boolean;
  version?: string;
  description?: string;
  skills: { name: string; description?: string }[];
  hooks: string[];
  skipped?: string[];
  /** The page the plugin's manifest claims; `canvas_problem` says why a claim does not read. */
  canvas?: { entry: string; title: string; capabilities?: string[]; actions?: { name: string; command?: string }[] };
  canvas_problem?: string;
  error?: string;
}

export interface PluginsPanelProps {
  /** The agent whose plugins these are. */
  endpointRef: string;
  /** Phones: the pane opens in a drawer. */
  mobile?: boolean;
  /** The page's pane column (see PaneTarget.tsx); without it the pane opens beside the list. */
  paneTarget?: PaneTarget;
}

const ADD = "+";

/** Where a plugin comes from, as the list and its pane say it. */
function sourceText(item: PluginItem | null | undefined): string {
  if (!item) return "";
  return item.builtin ? t("settings_plugins_builtin") : item.source;
}

function Label(props: { text: string }) {
  return <Text class="text-xs text-(--text-xs) font-medium text-subtle">{props.text}</Text>;
}

export function PluginsPanel(props: PluginsPanelProps) {
  const items = signal<PluginItem[]>([]);
  const active = signal(true);
  const loading = signal(true);
  const listError = signal("");
  // A change is running: nothing else can start until the agent answers.
  const working = signal("");
  // The open pane: a plugin's name, ADD for the install form, "" when closed.
  const paneFor = signal("");
  const source = signal("");
  // The plugin the agent fetched from the source and read, as it answered: what Install installs.
  // null while the pane still asks for the source.
  const preview = signal<any>(null);
  const paneError = signal("");
  // The plugin whose page is open in the dialog, "" when it is shut.
  const pageOf = signal("");
  const dirPickerOpen = signal(false);

  const busy = () => loading() || working() !== "";
  const opened = () => items().find((item) => item.name === paneFor());
  const paneOpen = () => paneFor() === ADD || !!opened();

  function apply(payload: any) {
    batch(() => {
      items.set(Array.isArray(payload?.items) ? payload.items : []);
      active.set(payload?.active !== false);
    });
  }

  let loadSeq = 0;
  async function load(ref: string) {
    const seq = ++loadSeq;
    batch(() => {
      loading.set(true);
      listError.set("");
      paneFor.set("");
    });
    try {
      const payload = await endpointApiFetch(ref, "/settings/plugins");
      if (seq === loadSeq) apply(payload);
    } catch (err: any) {
      if (seq !== loadSeq) return;
      batch(() => {
        items.set([]);
        listError.set(String(err?.message || err));
      });
    } finally {
      if (seq === loadSeq) loading.set(false);
    }
  }
  effect(() => {
    const ref = props.endpointRef;
    untracked(() => void load(ref));
  });

  /** One change; true when the agent took it. Its error shows in the pane when one is open. */
  async function change(kind: string, path: string, body: Record<string, unknown>) {
    if (untracked(busy)) return false;
    batch(() => {
      working.set(kind);
      paneError.set("");
      listError.set("");
    });
    try {
      apply(await endpointApiFetch(props.endpointRef, path, { method: "POST", body }));
      return true;
    } catch (err: any) {
      const message = String(err?.message || err);
      if (untracked(paneOpen)) paneError.set(message);
      else listError.set(message);
      return false;
    } finally {
      working.set("");
    }
  }

  function open(name: string) {
    batch(() => {
      paneFor.set(untracked(paneFor) === name ? "" : name);
      paneError.set("");
      preview.set(null);
      if (name === ADD) source.set("");
    });
  }

  // The preview as the install card shows one (ChatPluginInstallPreview).
  const previewCard = () => {
    const fetched = preview();
    if (!fetched) return null;
    const from = fetched.source || {};
    const replace = fetched.installed === true && fetched.builtin !== true;
    return pluginInstallApproval({
      toolName: "plugin_install",
      pluginPreview: fetched,
      toolParams: { name: fetched.name, source: from.url, commit: from.commit, replace },
    });
  };

  /** The first step: the agent fetches the plugin and reads it. Nothing is installed. */
  async function previewSource() {
    const from = untracked(source).trim();
    if (!from) {
      paneError.set(t("settings_plugins_error_source_required"));
      return;
    }
    if (untracked(busy)) return;
    const ref = props.endpointRef;
    batch(() => {
      working.set("preview");
      paneError.set("");
    });
    try {
      const payload = await endpointApiFetch(ref, "/settings/plugins/preview", { method: "POST", body: { source: from } });
      // Still the same form: not closed, and the source not changed, while the agent fetched.
      if (untracked(paneFor) === ADD && untracked(source).trim() === from) preview.set(payload?.preview ?? null);
    } catch (err: any) {
      if (untracked(paneFor) === ADD) paneError.set(String(err?.message || err));
    } finally {
      working.set("");
    }
  }

  /** Previews the latest commit of an installed git plugin before replacing it. */
  async function previewUpdate(name: string) {
    if (untracked(busy)) return;
    const ref = props.endpointRef;
    batch(() => {
      working.set("preview");
      paneError.set("");
    });
    try {
      const payload = await endpointApiFetch(ref, "/settings/plugins/preview", { method: "POST", body: { name } });
      if (untracked(paneFor) === name) preview.set(payload?.preview ?? null);
    } catch (err: any) {
      const message = String(err?.message || err);
      // An older agent whose /settings/plugins/preview expects `source` still has /settings/plugins/update.
      if (message.includes("no plugin source given")) {
        working.set("");
        await change("update", "/settings/plugins/update", { name });
        return;
      }
      if (untracked(paneFor) === name) paneError.set(message);
    } finally {
      working.set("");
    }
  }

  /** The second step: the person saw the plugin and said yes. */
  async function install(keepEnabled = false) {
    const fetched = untracked(preview);
    if (!fetched) return;
    const before = new Set(untracked(items).map((item) => item.name));
    const replace = fetched.installed === true && fetched.builtin !== true;
    const body: Record<string, unknown> = {
      preview_id: fetched.preview_id,
      name: fetched.name,
      source: fetched.source?.url,
      commit: fetched.source?.commit,
    };
    if (replace) body.replace = true;
    if (keepEnabled) body.keep_enabled = true;
    if (!(await change("install", "/settings/plugins/install", body))) return;
    // The pane goes on to the plugin just installed or updated.
    batch(() => {
      preview.set(null);
      paneFor.set(
        untracked(items).find((item) => item.name === fetched.name || !before.has(item.name))?.name ?? "",
      );
    });
  }

  // Removing asks first: an installed plugin's copy is deleted.
  const removeOpen = signal(false);
  async function remove(name: string) {
    const done = await change("remove", "/settings/plugins/remove", { name });
    removeOpen.set(false);
    if (done) paneFor.set("");
  }

  // A plugin's page opens here, in a dialog, or beside a chat: the chat page opens it there
  // (pages/chat/topicCanvas.ts). An action that runs as a task needs the chat.
  function openCanvasInChat(name: string) {
    canvasIntent.set({ endpointRef: props.endpointRef, plugin: name });
    void navigate(endpointRoutePath(props.endpointRef, "/chat"));
  }

  // The opened plugin has a page that is served: it claims one, it is on, and plugins are on.
  const hasPage = () => paneFor() !== ADD && Boolean(opened()?.canvas && opened()?.enabled && active());

  const menuItems = (): MenuEntry[] => {
    const item = opened();
    if (!item || item.builtin || preview()) return [];
    const name = item.name;
    const items: MenuEntry[] = [];
    if (!item.linked) {
      items.push({ id: "update", label: t("settings_plugins_update"), icon: "PhArrowClockwise", onSelect: () => void previewUpdate(name) });
    }
    return items;
  };
  // A plugin that was installed can be removed; one that comes inside the program cannot.
  const removable = () => paneFor() !== ADD && !preview() && Boolean(opened()) && !opened()?.builtin;

  const inTarget = () => !!props.paneTarget && !props.mobile;

  const pane = () => (
    <SettingsPane
      open={paneOpen()}
      title={paneFor() === ADD ? t("settings_plugins_add") : paneFor()}
      closeLabel={t("settings_channel_close")}
      onClose={() => open(untracked(paneFor))}
      testID="plugins-pane"
      // Update is in the head's menu. A linked folder is read in place, so it has none, and so
      // has a built-in plugin, which comes with the program: then there is no menu.
      actions={
        menuItems().length ? (
          <DropdownMenu
            disabled={busy()}
            trigger={<MenuIconTrigger label={t("todo_action_more")} testID="plugins-menu" />}
            items={menuItems()}
            testID="plugins-menu"
          />
        ) : undefined
      }
      // The action row: installing, in the pane that adds one; for a plugin with a page, opening
      // it, here in a dialog (the primary action) or beside a chat. Removing starts the row, as
      // it does in the MCP server's and the skill's pane.
      primary={
        preview()
          ? {
              label: preview()?.installed ? t("settings_plugins_update") : t("settings_plugins_install"),
              loading: working() === "install",
              disabled: busy() || !previewCard()?.canApprove,
              onPress: () => void install(untracked(paneFor) !== ADD),
              testID: "plugins-install",
            }
          : paneFor() === ADD
            ? { label: t("settings_plugins_preview"), loading: working() === "preview", disabled: busy(), onPress: () => void previewSource(), testID: "plugins-preview" }
            : hasPage()
              ? { label: t("chat_workspace_action_open"), disabled: busy(), onPress: () => pageOf.set(untracked(paneFor)), testID: "plugins-canvas-open" }
              : undefined
      }
      foot={
        paneError() || (!preview() && hasPage()) || removable() || preview() ? (
          <>
            {/* Back to the source or the installed plugin, from the preview it showed. */}
            <If when={preview()}>
              <Button variant="outlined" label={t("action_back")} disabled={busy()} onPress={() => preview.set(null)} testID="plugins-preview-back" />
            </If>
            <If when={removable()}>
              <Button
                variant="outlined-danger"
                label={t("action_remove")}
                disabled={busy()}
                onPress={() => removeOpen.set(true)}
                testID="plugins-remove"
              />
            </If>
            <If when={!preview() && hasPage()}>
              <Button
                variant="outlined"
                label={t("chat_canvas_open_in_chat")}
                disabled={busy()}
                onPress={() => openCanvasInChat(untracked(paneFor))}
                testID="plugins-canvas-open-chat"
              />
            </If>
            <If when={paneError()}>
              <Text class="flex-1 text-xs text-(--text-xs) text-danger" testID="plugins-pane-error">
                {paneError()}
              </Text>
            </If>
          </>
        ) : undefined
      }
    >
      <If
        when={paneFor() !== ADD && !previewCard()}
        else={
          <If
            when={previewCard()}
            else={
              <>
                <TextField
                  label={t("settings_plugins_source")}
                  hint={t("settings_plugins_source_note")}
                  value={source()}
                  clearable={Boolean(source())}
                  placeholder="https://github.com/owner/repo"
                  disabled={busy()}
                  mono
                  onChange={(value) => {
                    source.set(value);
                    paneError.set("");
                  }}
                  trailing={
                    <Button
                      variant="plain"
                      size="sm"
                      iconOnly
                      icon="PhFolderOpen"
                      title={t("todo_workspace_dir_browse")}
                      disabled={busy()}
                      testID="plugins-source-browse"
                      onPress={() => dirPickerOpen.set(true)}
                      class="mr-1"
                    />
                  }
                  testID="plugins-source"
                />
                <View class={`${CARD_CORNERS} border border-warn bg-card px-3 py-2.5`}>
                  <Text class="text-xs text-(--text-xs) text-foreground">{t("settings_plugins_trust_note")}</Text>
                </View>
              </>
            }
          >
            {/* The plugin the source names, as a conversation's install card shows it: Install
                installs exactly this. */}
            {(card) => <ChatPluginInstallPreview preview={card()} note={t("settings_plugins_trust_note")} />}
          </If>
        }
      >
        <If when={opened()?.error}>
          <View class={`${CARD_CORNERS} border border-danger bg-card px-3 py-2.5`}>
            <Text class="text-xs text-(--text-xs) text-danger">{opened()?.error ?? ""}</Text>
          </View>
        </If>
        {/* The pane's head has no title, so the body opens with the plugin, set as the install
            card sets it (ChatPluginInstallPreview): the name, its version beside it, what it is for. */}
        <View class="gap-1">
          <View class="flex-row flex-wrap items-baseline gap-1.5">
            <Text class="text-sm text-(--text-sm) font-semibold text-foreground">{opened()?.name ?? ""}</Text>
            <If when={opened()?.version}>
              <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground" testID="plugins-version">{opened()?.version ?? ""}</Text>
            </If>
          </View>
          <If when={opened()?.description}>
            <Text class="text-xs text-(--text-xs) text-subtle">{opened()?.description ?? ""}</Text>
          </If>
        </View>
        <If when={opened()?.canvas_problem}>
          <View class="gap-1" testID="plugins-canvas-problem">
            <Label text={t("chat_canvas_label")} />
            <Text class="text-xs text-(--text-xs) text-danger">{opened()?.canvas_problem ?? ""}</Text>
          </View>
        </If>
        <If when={opened()?.canvas?.capabilities?.length}>
          <View class="gap-1" testID="plugins-canvas-capabilities">
            <Label text={t("chat_canvas_label")} />
            <Text class="font-mono text-xs text-(--text-xs) text-foreground">{(opened()?.canvas?.capabilities ?? []).join(", ")}</Text>
          </View>
        </If>
        <If when={opened()?.skills.length}>
          <View class="gap-1" testID="plugins-skills">
            <Label text={t("settings_plugins_skills")} />
            {/* The label is as near its first skill as every other label is to its value. */}
            <View class="gap-2">
              <Each of={opened()?.skills ?? []} key={(skill) => skill.name}>
                {(skill) => (
                  <View class="gap-0.5">
                    <Text class="font-mono text-xs text-(--text-xs) text-foreground">{skill().name}</Text>
                    <If when={skill().description}>
                      <Text class="text-xs text-(--text-xs) text-muted-foreground line-clamp-2">{skill().description ?? ""}</Text>
                    </If>
                  </View>
                )}
              </Each>
            </View>
          </View>
        </If>
        <If when={opened()?.hooks.length}>
          <View class="gap-1" testID="plugins-hooks">
            <Label text={t("settings_plugins_hooks")} />
            <Text class="font-mono text-xs text-(--text-xs) text-foreground">{(opened()?.hooks ?? []).join("\n")}</Text>
          </View>
        </If>
        <If when={opened()?.skipped?.length}>
          <View class="gap-1" testID="plugins-skipped">
            <Label text={t("settings_plugins_skipped")} />
            <Text class="text-xs text-(--text-xs) text-muted-foreground">{(opened()?.skipped ?? []).join("\n")}</Text>
          </View>
        </If>
        {/* Where it came from, to read whole and copy: the list cuts a long address. A built-in
            plugin's row has already said all there is. */}
        <If when={!opened()?.builtin}>
          <View class="gap-1">
            <Label text={t("settings_plugins_source")} />
            <View selectable>
              <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">{sourceText(opened())}</Text>
            </View>
          </View>
        </If>
      </If>
        <MessageDialog
          open={removeOpen()}
          onClose={() => {
            if (working() !== "remove") removeOpen.set(false);
          }}
          icon="PhTrash"
          tone="danger"
          title={t("action_remove_title", { name: opened()?.name ?? "" })}
          text={opened()?.linked ? t("settings_plugins_remove_body_linked") : t("settings_plugins_remove_body")}
          testID="plugins-remove-dialog"
          actions={[
            { id: "cancel", label: t("action_cancel"), variant: "outlined", disabled: working() === "remove", onPress: () => removeOpen.set(false) },
            { id: "remove", label: t("action_remove"), variant: "danger", loading: working() === "remove", onPress: () => void remove(untracked(paneFor)) },
          ]}
        />
        {/* The page in a dialog of its own: beside no chat, so only its actions that run a command
            work. It is the pane's child, so it opens over the pane's drawer, not under it. */}
        <Modal
          open={Boolean(pageOf())}
          onClose={() => pageOf.set("")}
          title={items().find((item) => item.name === pageOf())?.canvas?.title || pageOf()}
          size="lg"
          scroll={false}
          flush
          closeLabel={t("settings_channel_close")}
          testID="plugins-canvas-dialog"
        >
          <PluginCanvasView
            endpointRef={props.endpointRef}
            plugin={pageOf()}
            topicId=""
            class="w-full"
            style={{ height: Math.min(windowSize().height * 0.72, 680) }}
          />
        </Modal>
        <WorkspaceDirPickerDialog
          open={dirPickerOpen()}
          endpointRef={props.endpointRef}
          initialDir={source().startsWith("/") || source().startsWith("~") ? source() : ""}
          title={t("settings_plugins_source")}
          confirmLabel={t("todo_workspace_dir_choose")}
          onClose={() => dirPickerOpen.set(false)}
          onConfirm={(dir) => {
            batch(() => {
              source.set(dir);
              paneError.set("");
              dirPickerOpen.set(false);
            });
          }}
        />
    </SettingsPane>
  );

  usePaneTarget(() => (inTarget() ? props.paneTarget : undefined), paneOpen, paneFor, pane);

  return (
    <View class="flex-row" testID="plugins-settings">
      <View class="flex-1">
        <SettingsCard
          title={t("settings_plugins_title")}
          actions={
            <Button
              variant="plain"
              size="xs"
              iconOnly
              icon="PhPlus"
              title={t("settings_plugins_add")}
              disabled={busy()}
              onPress={() => open(ADD)}
              testID="plugins-add"
            />
          }
        >
          <If when={!loading() && !active()}>
            <View class={`${CARD_CORNERS} border border-warn bg-card px-3 py-2.5`}>
              <Text class="text-xs text-(--text-xs) text-foreground" testID="plugins-inactive">
                {t("settings_plugins_inactive")}
              </Text>
            </View>
          </If>
          <If when={listError()}>
            <View class={`${CARD_CORNERS} border border-danger bg-card px-3 py-2.5`}>
              <Text class="text-xs text-(--text-xs) text-danger" testID="plugins-error">
                {listError()}
              </Text>
            </View>
          </If>
          <If when={!loading()} else={<Skeleton rows={4} />}>
            <If
              when={items().length}
              else={
                <View class="min-h-45 items-center justify-center gap-2" testID="plugins-empty">
                  <View class="mb-1">
                    <Icon name="PhCube" size={34} color="muted-foreground" />
                  </View>
                  <Text class="text-base text-(--text-base) font-semibold text-subtle">{t("settings_plugins_empty")}</Text>
                  <Text class="text-center text-base text-(--text-base) text-muted-foreground">{t("settings_plugins_empty_note")}</Text>
                </View>
              }
            >
              <View>
                <Each of={items()} key={(item) => item.name}>
                  {(item, index) => (
                    <View class={`flex-row items-center gap-4 ${index() > 0 ? "border-t border-line-soft" : ""}`}>
                      <View
                        role="button"
                        accessibilityLabel={item().name}
                        accessibilityState={{ selected: paneFor() === item().name }}
                        onPress={() => open(item().name)}
                        class="group flex-1 gap-1 py-3"
                      >
                        <Text
                          class={`text-sm text-(--text-sm) font-medium leading-(--leading-18-9) ${
                            paneFor() === item().name ? "text-blue" : "text-foreground group-hover:text-blue"
                          }`}
                        >
                          {item().name}
                        </Text>
                        <Text class={`font-mono text-xs text-(--text-xs) line-clamp-1 ${item().error ? "text-danger" : "text-muted-foreground"}`}>
                          {item().error || sourceText(item())}
                        </Text>
                      </View>
                      <SettingSwitch
                        checked={item().enabled}
                        disabled={busy()}
                        testID={`plugins-enable-${index()}`}
                        onChange={(value) => void change("enable", "/settings/plugins/enable", { name: item().name, enabled: value })}
                      />
                    </View>
                  )}
                </Each>
              </View>
            </If>
          </If>
        </SettingsCard>
      </View>
      <If when={!inTarget()}>{pane()}</If>
    </View>
  );
}
