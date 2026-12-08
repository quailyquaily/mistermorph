// The Plugins section of Settings: the agent's installed plugins (Claude Code-format, docs/plugins.md)
// with an on/off switch each, and a side pane that installs one or shows one's skills and hooks with
// Update and Remove. Built as the MCP servers list is (MCPSettingsPanel.tsx); unlike it, each change
// is its own request to the agent (/settings/plugins…), which answers with the new list.
import { batch, effect, signal, Text, untracked, View } from "nsh";
import { endpointApiFetch } from "../../lib/core/context.js";
import { Button, Icon, Skeleton, TextField } from "../ui";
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
  const entry = signal("");
  const paneError = signal("");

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
      if (name === ADD) {
        source.set("");
        entry.set("");
      }
    });
  }

  async function install() {
    const from = untracked(source).trim();
    if (!from) {
      paneError.set(t("settings_plugins_error_source_required"));
      return;
    }
    const before = new Set(untracked(items).map((item) => item.name));
    if (!(await change("install", "/settings/plugins/install", { source: from, plugin: untracked(entry).trim() }))) return;
    // The pane goes on to the plugin just installed.
    paneFor.set(untracked(items).find((item) => !before.has(item.name))?.name ?? "");
  }

  async function remove(name: string) {
    if (await change("remove", "/settings/plugins/remove", { name })) paneFor.set("");
  }

  const inTarget = () => !!props.paneTarget && !props.mobile;

  const pane = () => (
    <SettingsPane
      literal
      open={paneOpen()}
      sheet={props.mobile}
      title={paneFor() === ADD ? t("settings_plugins_add") : paneFor()}
      meta={opened()?.version ?? ""}
      closeLabel={t("settings_channel_close")}
      onClose={() => open(untracked(paneFor))}
      testID="plugins-pane"
      foot={
        paneFor() === ADD || paneError() ? (
          <>
            <Text class="flex-1 text-xs text-(--text-xs) text-danger" testID="plugins-pane-error">
              {paneError()}
            </Text>
            <If when={paneFor() === ADD}>
              <Button
                variant="primary"
                label={t("settings_plugins_install")}
                loading={working() === "install"}
                disabled={busy()}
                onPress={() => void install()}
                testID="plugins-install"
              />
            </If>
          </>
        ) : undefined
      }
    >
      <If
        when={paneFor() !== ADD}
        else={
          <>
            <TextField
              label={t("settings_plugins_source")}
              hint={t("settings_plugins_source_note")}
              value={source()}
              clearable={Boolean(source())}
              placeholder="owner/repo"
              disabled={busy()}
              mono
              onChange={(value) => {
                source.set(value);
                paneError.set("");
              }}
              testID="plugins-source"
            />
            <TextField
              label={t("settings_plugins_entry")}
              hint={t("settings_plugins_entry_note")}
              value={entry()}
              clearable={Boolean(entry())}
              disabled={busy()}
              mono
              onChange={(value) => {
                entry.set(value);
                paneError.set("");
              }}
              testID="plugins-entry"
            />
            <View class={`${CARD_CORNERS} border border-warn bg-card px-3 py-2.5`}>
              <Text class="text-xs text-(--text-xs) text-foreground">{t("settings_plugins_trust_note")}</Text>
            </View>
          </>
        }
      >
        <If when={opened()?.error}>
          <View class={`${CARD_CORNERS} border border-danger bg-card px-3 py-2.5`}>
            <Text class="text-xs text-(--text-xs) text-danger">{opened()?.error ?? ""}</Text>
          </View>
        </If>
        <If when={opened()?.description}>
          <Text class="text-sm text-(--text-sm) text-foreground">{opened()?.description ?? ""}</Text>
        </If>
        <View class="gap-1">
          <Label text={t("settings_plugins_source")} />
          <View selectable>
            <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">{sourceText(opened())}</Text>
          </View>
        </View>
        <If when={opened()?.skills.length}>
          <View class="gap-2" testID="plugins-skills">
            <Label text={t("settings_plugins_skills")} />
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
        {/* A linked folder is read in place and a built-in plugin comes with the program: there is
            nothing to fetch. */}
        <If when={!opened()?.linked && !opened()?.builtin}>
          <Button
            icon="PhArrowClockwise"
            label={t("settings_plugins_update")}
            loading={working() === "update"}
            disabled={busy()}
            onPress={() => void change("update", "/settings/plugins/update", { name: untracked(paneFor) })}
            testID="plugins-update"
          />
        </If>
        <If when={!opened()?.builtin}>
          <Button
            variant="danger"
            icon="PhTrash"
            label={t("settings_plugins_remove")}
            loading={working() === "remove"}
            disabled={busy()}
            onPress={() => void remove(untracked(paneFor))}
            testID="plugins-remove"
          />
        </If>
      </If>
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
