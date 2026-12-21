// The Plugins section of Settings: the agent's installed plugins (Claude Code-format, docs/plugins.md)
// with an on/off switch each, and an editorial side drawer that installs one or inspects/configures one.
//
// Layout of the drawer:
// - An integrated header (no empty top bar void): the plugin's 17pt title and quiet version on the
//   first line, its description below, and the close button anchored at top-right.
// - Auto-saved configuration fields below the header's hairline, with symmetrical vertical rhythm.
// - One unified two-column specification sheet (88pt label spine + aligned value spine) for Skills,
//   Canvas, Hooks, Not used and Source so every metadata row shares a single vertical axis.
// - Standard bottom action row: secondary/destructive actions (Remove, Update, Back) on the left
//   and the primary action (Open, Preview, Install/Update) on the right.
import type { JSX } from "nsh";
import { batch, effect, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { API_BASE, authState, endpointApiFetch } from "../../lib/core/context.js";
import { CONSOLE_LOCAL_ENDPOINT_REF } from "../../lib/core/endpoints";
import { pickFiles, releaseFile, resolveDroppedFiles, uploadFile, type PickedFile } from "../../lib/platform";
import { proxyURL } from "../chat/files";
import { droppedNames, dropRefusalKey, fileDropAvailable, localDirectoryUsable } from "../chat/fileDrop";
import { Button, Icon, MessageDialog, Modal, SidePane, Skeleton, TextField } from "../ui";
import { SCROLLBAR } from "../motion";
import { PluginCanvasView } from "../plugins/PluginCanvasView";
import { ChatPluginInstallPreview } from "../chat/ChatPluginInstallPreview";
import { pluginInstallApproval } from "../../lib/core/chat-approvals.js";
import { WorkspaceDirPickerDialog } from "../shared/WorkspaceDirPickerDialog";
import { SettingSwitch, SettingsCard } from "../settings-page/parts";
import { InSidePane } from "./SettingFields";
import { PluginConfigSection, type PluginConfigField, type PluginConfigSavePayload } from "./PluginConfigSection";
import type { SecretStatus } from "./SecretInput";
import { t } from "./DialogShell";
import { type PaneTarget, usePaneTarget } from "./PaneTarget";
import { CARD_CORNERS } from "../corners";

/** An installed plugin as GET /settings/plugins lists it (internal/plugins/http.go View). */
export interface PluginItem {
  name: string;
  source: string;
  /** Transport kind: "" / "git", "zip", "manifest", or "archive" (uploaded one-shot ZIP). */
  kind?: string;
  linked?: boolean;
  // Comes inside the program: switched on and off, never updated or removed here.
  builtin?: boolean;
  enabled: boolean;
  version?: string;
  description?: string;
  capabilities?: string[];
  skills: { name: string; description?: string }[];
  hooks: string[];
  skipped?: string[];
  /** The roles its agent files make, and the scheduled jobs it offers (none added by installing). */
  roles?: string[];
  jobs?: (string | { name?: string; title?: string })[];
  /** A preview names the roles by their agent files. */
  agents?: { id?: string; name?: string }[];
  /** The page the plugin's manifest claims; `canvas_problem` says why a claim does not read. */
  canvas?: { entry: string; title: string; capabilities?: string[]; actions?: { name: string; command?: string }[] };
  canvas_problem?: string;
  config_fields?: PluginConfigField[];
  config?: Record<string, unknown>;
  config_secrets?: Record<string, SecretStatus>;
  config_missing?: string[];
  config_problem?: string;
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

/** One specification row on the drawer's unified 88pt label spine. */
function SpecRow(props: { label: string; children?: JSX.Element; testID?: string }) {
  return (
    <View class="flex-row items-start gap-3 py-1.5" testID={props.testID}>
      <Text class="w-(--col-88) shrink-0 text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">
        {props.label}
      </Text>
      <View class="min-w-0 flex-1">{props.children}</View>
    </View>
  );
}

/** What `onFileDrop` gives: `uris` in the desktop app, `files` with their contents in a browser. */
type DropEvent = {
  uris?: string[];
  mimeTypes?: string[];
  files?: { file: File | null; name: string }[];
} | null;

/**
 * The section or its pane while a file is dragged over it: a ring on its edge and one line saying
 * what a drop does. Put it last inside a `relative` box; it takes no pointer.
 */
function PluginDropMark() {
  return (
    <View
      accessibilityElementsHidden
      class={`absolute inset-0 items-center justify-center ${CARD_CORNERS} border-2 border-blue`}
      style={{ pointerEvents: "none" }}
      testID="plugins-drop-mark"
    >
      <View class="rounded-full border border-line-faint bg-card px-3 py-1">
        <Text class="text-sm text-(--text-sm) font-medium text-foreground">{t("settings_plugins_drop_hint")}</Text>
      </View>
    </View>
  );
}

export function PluginsPanel(props: PluginsPanelProps) {
  const items = signal<PluginItem[]>([]);
  const active = signal(true);
  const loading = signal(true);
  const listError = signal("");
  // A structural lifecycle change is running (preview, install, update, remove, enable).
  const working = signal("");
  const configError = signal("");
  // The open pane: a plugin's name, ADD for the install form, "" when closed.
  const paneFor = signal("");
  const source = signal("");
  // The plugin the agent fetched from the source and read, as it answered: what Install installs.
  const preview = signal<any>(null);
  const paneError = signal("");
  // The plugin whose page is open in the dialog, "" when it is shut.
  const pageOf = signal("");
  const dirPickerOpen = signal(false);
  const dirPickerTarget = signal<{ initial: string; apply: (dir: string) => void } | null>(null);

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

  /** One structural change; true when the agent took it. Its error shows in the pane when one is open. */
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

  // Serialized, non-blocking auto-save queue so typing / toggling config fields never disables inputs.
  let configChain: Promise<unknown> = Promise.resolve();
  function savePluginConfig(pluginName: string, payload: PluginConfigSavePayload): Promise<boolean> {
    if (Object.keys(payload.values).length === 0 && Object.keys(payload.secrets).length === 0) {
      return Promise.resolve(true);
    }
    const ref = props.endpointRef;
    configError.set("");

    const run = configChain.then(async () => {
      try {
        const res = await endpointApiFetch(ref, "/settings/plugins/config", {
          method: "POST",
          body: { name: pluginName, values: payload.values, secrets: payload.secrets },
        });
        apply(res);
        return true;
      } catch (err: any) {
        if (untracked(paneFor) === pluginName) {
          configError.set(String(err?.message || err));
        }
        return false;
      }
    });
    configChain = run.catch(() => false);
    return run;
  }

  function open(name: string) {
    batch(() => {
      paneFor.set(untracked(paneFor) === name ? "" : name);
      paneError.set("");
      configError.set("");
      preview.set(null);
      if (name === ADD) source.set("");
    });
  }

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

  async function previewSource(override?: string) {
    const from = (override ?? untracked(source)).trim();
    if (!from) {
      paneError.set(t("settings_plugins_error_source_required"));
      return;
    }
    if (untracked(busy)) return;
    const ref = props.endpointRef;
    batch(() => {
      working.set(override !== undefined ? "folder" : "preview");
      paneError.set("");
    });
    try {
      const payload = await endpointApiFetch(ref, "/settings/plugins/preview", { method: "POST", body: { source: from } });
      if (untracked(paneFor) === ADD && (override !== undefined || untracked(source).trim() === from)) {
        preview.set(payload?.preview ?? null);
      }
    } catch (err: any) {
      if (untracked(paneFor) === ADD) paneError.set(String(err?.message || err));
    } finally {
      working.set("");
    }
  }

  async function uploadZipArchive() {
    if (untracked(busy)) return;
    paneError.set("");
    let picked;
    try {
      picked = await pickFiles({ accept: ".zip,application/zip", multiple: false });
    } catch (err: any) {
      if (untracked(paneFor) === ADD) paneError.set(String(err?.message || err));
      return;
    }
    const file = picked[0];
    if (!file) return;
    await previewArchive((target) => uploadFile(file, { ...target, method: "POST", field: "file" }), () => releaseFile(file));
  }

  // Sends a ZIP to the agent, which stages it and answers with what it holds: `send` uploads it to
  // the address it is given, `done` runs after it whatever came of it.
  async function previewArchive(
    send: (target: { url: string; headers: Record<string, string> }) => Promise<{ ok: boolean; status: number; statusText: string; body: string }>,
    done?: () => void,
  ) {
    const ref = props.endpointRef;
    batch(() => {
      working.set("upload");
      paneError.set("");
    });
    try {
      const url =
        String(ref || "").trim() === CONSOLE_LOCAL_ENDPOINT_REF
          ? `${API_BASE}/settings/plugins/preview-archive`
          : proxyURL(ref, "/settings/plugins/preview-archive");
      const headers: Record<string, string> = authState.token ? { Authorization: `Bearer ${authState.token}` } : {};
      const result = await send({ url, headers });
      let parsed: any = {};
      try {
        parsed = result.body ? JSON.parse(result.body) : {};
      } catch {
        parsed = {};
      }
      if (!result.ok) {
        const message = String(parsed?.error || result.body?.trim() || result.statusText || `HTTP ${result.status}`);
        if (untracked(paneFor) === ADD) paneError.set(message);
        return;
      }
      if (untracked(paneFor) === ADD) preview.set(parsed?.preview ?? null);
    } catch (err: any) {
      if (untracked(paneFor) === ADD) paneError.set(String(err?.message || err));
    } finally {
      done?.();
      working.set("");
    }
  }

  // A ZIP file or a plugin's folder dragged in from the file manager, onto the section or its
  // pane: the Add pane opens on what the agent reads of it, as Upload ZIP file and Load from
  // folder do, and nothing is installed before Install is pressed. One item a drop; anything else
  // changes nothing and the pane says why.
  //
  // The desktop app hears where the dropped items are and its host says what they are. A browser
  // hears the dropped files themselves and never a folder: it cannot say where one is.
  // Which of the two targets a drag is over: "list", "pane" or neither.
  const dropOver = signal("");
  const isZip = (name: string) => /\.zip$/i.test(String(name || "").trim());

  async function dropped(event: DropEvent) {
    dropOver.set("");
    if (untracked(busy)) return;
    const uris = (Array.isArray(event?.uris) ? event.uris : []).map((uri) => String(uri ?? "").trim()).filter(Boolean);
    const sent = Array.isArray(event?.files) ? event.files : [];
    const offered = Math.max(uris.length, sent.length, Array.isArray(event?.mimeTypes) ? event.mimeTypes.length : 0);
    if (offered === 0) return;
    const ref = props.endpointRef;
    // The Add pane, empty, whatever was open: the drop is a new source.
    batch(() => {
      paneFor.set(ADD);
      source.set("");
      preview.set(null);
      paneError.set("");
      configError.set("");
    });
    const refuse = (text: string) => {
      if (untracked(paneFor) === ADD) paneError.set(text);
    };
    if (offered > 1) return refuse(t("settings_plugins_drop_one"));

    if (uris.length === 0) {
      // A browser: the file with its contents, or nothing for a folder.
      const entry = sent[0];
      if (!entry) return refuse(t("settings_plugins_drop_folder_browser"));
      if (!isZip(entry.name)) return refuse(t("settings_plugins_drop_not_zip", { name: entry.name }));
      const file = entry.file;
      if (!file) return refuse(t("settings_plugins_drop_too_large", { name: entry.name }));
      await previewArchive(async ({ url, headers }) => {
        const form = new FormData();
        form.append("file", file, entry.name);
        const response = await fetch(url, { method: "POST", headers, body: form });
        return { ok: response.ok, status: response.status, statusText: response.statusText, body: await response.text() };
      });
      return;
    }

    if (!fileDropAvailable()) return refuse(t("chat_composer_drop_failed"));
    working.set("drop");
    let answer;
    try {
      answer = await resolveDroppedFiles(uris);
    } catch {
      working.set("");
      return refuse(t("chat_composer_drop_failed"));
    }
    working.set("");
    if (!answer.ok) {
      return refuse(
        answer.reason === "multiple_directories"
          ? t("settings_plugins_drop_one")
          : t(dropRefusalKey(answer.reason), { names: droppedNames(answer.names) }),
      );
    }
    const giveBack = (files: PickedFile[]) => files.forEach((file) => releaseFile(file));
    // The pane was shut or another agent chosen while the host read the disk: the drop is not for it.
    if (untracked(paneFor) !== ADD || props.endpointRef !== ref) return giveBack(answer.files);
    if (answer.directory) {
      giveBack(answer.files);
      if (!localDirectoryUsable(ref)) return refuse(t("settings_plugins_drop_folder_remote"));
      await previewSource(answer.directory);
      return;
    }
    const file = answer.files[0];
    if (!file) return;
    if (!isZip(file.name)) {
      giveBack(answer.files);
      return refuse(t("settings_plugins_drop_not_zip", { name: file.name }));
    }
    await previewArchive((target) => uploadFile(file, { ...target, method: "POST", field: "file" }), () => giveBack(answer.files));
  }

  const dropTarget = (where: "list" | "pane") => ({
    onFileDragEnter: () => dropOver.set(untracked(busy) ? "" : where),
    onFileDragLeave: () => dropOver.update((over) => (over === where ? "" : over)),
    onFileDrop: (event: DropEvent) => void dropped(event),
  });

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
    batch(() => {
      preview.set(null);
      paneFor.set(
        untracked(items).find((item) => item.name === fetched.name || !before.has(item.name))?.name ?? "",
      );
    });
  }

  const removeOpen = signal(false);
  async function remove(name: string) {
    const done = await change("remove", "/settings/plugins/remove", { name });
    removeOpen.set(false);
    if (done) paneFor.set("");
  }

  const hasPage = () => paneFor() !== ADD && Boolean(opened()?.canvas && opened()?.enabled && active());
  const removable = () => paneFor() !== ADD && !preview() && Boolean(opened()) && !opened()?.builtin;
  const updatable = () => removable() && !opened()?.linked && opened()?.kind !== "archive";
  const openedCapabilities = () =>
    Array.from(new Set([...(opened()?.capabilities ?? []), ...(opened()?.canvas?.capabilities ?? [])].filter(Boolean)));
  // An installed plugin lists names; a preview lists the agent files and the job offers themselves.
  const openedRoles = () => [...(opened()?.roles ?? []), ...(opened()?.agents ?? []).map((agent) => agent?.name || agent?.id || "")].filter(Boolean);
  const openedJobs = () => (opened()?.jobs ?? []).map((job) => (typeof job === "string" ? job : job?.title || job?.name || "")).filter(Boolean);
  const hasSpecs = () =>
    Boolean(
      openedCapabilities().length ||
        opened()?.skills.length ||
        opened()?.canvas ||
        opened()?.hooks.length ||
        openedRoles().length ||
        openedJobs().length ||
        opened()?.skipped?.length ||
        !opened()?.builtin,
    );
  const hasProblems = () => Boolean(opened()?.error || opened()?.config_problem || opened()?.canvas_problem);

  const primaryAction = () => {
    if (preview()) {
      return {
        label: preview()?.installed ? t("settings_plugins_update") : t("settings_plugins_install"),
        loading: working() === "install",
        disabled: busy() || !previewCard()?.canApprove,
        onPress: () => void install(untracked(paneFor) !== ADD),
        testID: "plugins-install",
      };
    }
    if (paneFor() === ADD) {
      return {
        label: t("settings_plugins_preview"),
        loading: working() === "preview",
        disabled: busy(),
        onPress: () => void previewSource(),
        testID: "plugins-preview",
      };
    }
    if (hasPage()) {
      return {
        label: t("chat_workspace_action_open"),
        loading: false,
        disabled: busy(),
        onPress: () => pageOf.set(untracked(paneFor)),
        testID: "plugins-canvas-open",
      };
    }
    return undefined;
  };

  const hasFoot = () => Boolean(paneError() || removable() || updatable() || preview() || primaryAction());
  const inTarget = () => !!props.paneTarget && !props.mobile;

  const pane = () => (
    <SidePane
      open={paneOpen()}
      onClose={() => open(untracked(paneFor))}
      label={paneFor() === ADD ? t("settings_plugins_add") : paneFor()}
    >
      <InSidePane.Provider value={true}>
        <View class="relative flex-1" testID="plugins-pane" {...dropTarget("pane")}>
          {/* Integrated header: title, quiet version and description on the left, close button at top-right. */}
          <View class="flex-row items-start justify-between gap-3 border-b border-line-soft px-5 pb-4 pt-5">
            <If
              when={paneFor() !== ADD && !previewCard()}
              else={
                <View class="min-w-0 flex-1 gap-1">
                  <Text class="text-(--text-17) font-semibold leading-(--leading-22) tracking-[-0.01em] text-foreground">
                    {preview()
                      ? preview()?.installed
                        ? t("settings_plugins_update")
                        : t("settings_plugins_install")
                      : t("settings_plugins_add")}
                  </Text>
                  <If when={!preview()}>
                    <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">
                      {t("settings_plugins_source_note")}
                    </Text>
                  </If>
                </View>
              }
            >
              <View class="min-w-0 flex-1 gap-1.5">
                <View class="flex-row flex-wrap items-baseline gap-2">
                  <Text class="text-(--text-17) font-semibold leading-(--leading-22) tracking-[-0.01em] text-foreground">
                    {opened()?.name ?? ""}
                  </Text>
                  <If when={opened()?.version}>
                    <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="plugins-version">
                      {opened()?.version ?? ""}
                    </Text>
                  </If>
                </View>
                <If when={opened()?.description}>
                  <View selectable>
                    <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">
                      {opened()?.description ?? ""}
                    </Text>
                  </View>
                </If>
              </View>
            </If>

            <View class="-mr-2 -mt-1.5 shrink-0 flex-row items-center">
              <Button
                variant="plain"
                size="xs"
                iconOnly
                icon="PhX"
                title={t("settings_channel_close")}
                onPress={() => open(untracked(paneFor))}
                testID="plugins-pane-close"
              />
            </View>
          </View>

          {/* Scrolling body */}
          <Scroll class="flex-1" contentClass="px-5 pb-6" scrollbar={SCROLLBAR}>
            <If
              when={paneFor() !== ADD && !previewCard()}
              else={
                <View class="py-4">
                  <If
                    when={previewCard()}
                    else={
                      <View class="gap-3.5">
                        <TextField
                          label={t("settings_plugins_source_url")}
                          value={source()}
                          clearable={Boolean(source())}
                          placeholder="https://..."
                          disabled={busy()}
                          onChange={(value) => {
                            source.set(value);
                            paneError.set("");
                          }}
                          onSubmit={() => void previewSource()}
                          testID="plugins-source"
                        />
                        <View class="flex-row items-center gap-3 py-0.5">
                          <View class="flex-1 border-t border-line-faint" />
                          <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("settings_plugins_or")}</Text>
                          <View class="flex-1 border-t border-line-faint" />
                        </View>
                        <View class="flex-row gap-2.5">
                          <Button
                            variant="outlined"
                            label={t("settings_plugins_upload_zip")}
                            loading={working() === "upload"}
                            disabled={busy()}
                            onPress={() => void uploadZipArchive()}
                            class="flex-1 min-w-0"
                            testID="plugins-upload-zip"
                          />
                          <Button
                            variant="outlined"
                            label={t("settings_plugins_load_folder")}
                            loading={working() === "folder"}
                            disabled={busy()}
                            onPress={() => {
                              batch(() => {
                                dirPickerTarget.set({
                                  initial: "",
                                  apply: (dir) => {
                                    void previewSource(dir);
                                  },
                                });
                                dirPickerOpen.set(true);
                              });
                            }}
                            class="flex-1 min-w-0"
                            testID="plugins-load-folder"
                          />
                        </View>
                        <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">
                          {t("settings_plugins_trust_note")}
                        </Text>
                      </View>
                    }
                  >
                    {(card) => <ChatPluginInstallPreview preview={card()} note={t("settings_plugins_trust_note")} />}
                  </If>
                </View>
              }
            >
              <If when={hasProblems()}>
                <View class="gap-1.5 border-b border-line-faint py-3.5">
                  <If when={opened()?.error}>
                    <Text role="alert" class="text-xs text-(--text-xs) leading-(--leading-18) text-danger">
                      {opened()?.error ?? ""}
                    </Text>
                  </If>
                  <If when={opened()?.config_problem}>
                    <Text role="alert" class="text-xs text-(--text-xs) leading-(--leading-18) text-danger" testID="plugins-config-problem">
                      {opened()?.config_problem ?? ""}
                    </Text>
                  </If>
                  <If when={opened()?.canvas_problem}>
                    <Text role="alert" class="text-xs text-(--text-xs) leading-(--leading-18) text-danger" testID="plugins-canvas-problem">
                      {opened()?.canvas_problem ?? ""}
                    </Text>
                  </If>
                </View>
              </If>

              {/* Auto-saved configuration section */}
              <If when={opened()?.config_fields?.length}>
                <View class={`py-4 ${hasSpecs() ? "border-b border-line-faint" : ""}`}>
                  <PluginConfigSection
                    pluginName={opened()?.name ?? ""}
                    fields={opened()?.config_fields ?? []}
                    values={opened()?.config}
                    secrets={opened()?.config_secrets}
                    disabled={busy()}
                    error={configError()}
                    onBrowsePath={(_key, current, applyDir) => {
                      batch(() => {
                        dirPickerTarget.set({
                          initial: current.startsWith("/") || current.startsWith("~") ? current : "",
                          apply: applyDir,
                        });
                        dirPickerOpen.set(true);
                      });
                    }}
                    onSave={(pluginName, payload) => savePluginConfig(pluginName, payload)}
                  />
                </View>
              </If>

              {/* Unified two-column specification sheet: every label shares the 88pt left column,
                  every value aligns on a single vertical spine. */}
              <If when={hasSpecs()}>
                <View class="gap-1 py-3">
                  <If when={opened()?.skills.length}>
                    <SpecRow label={t("settings_plugins_skills")} testID="plugins-skills">
                      <View class="gap-2">
                        <Each of={opened()?.skills ?? []} key={(skill) => skill.name}>
                          {(skill) => (
                            <View class="gap-0.5">
                              <View selectable>
                                <Text class="text-xs text-(--text-xs) font-medium leading-(--leading-20) text-subtle">
                                  {skill().name}
                                </Text>
                              </View>
                              <If when={skill().description}>
                                <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground line-clamp-2">
                                  {skill().description ?? ""}
                                </Text>
                              </If>
                            </View>
                          )}
                        </Each>
                      </View>
                    </SpecRow>
                  </If>

                  <If when={openedCapabilities().length}>
                    <SpecRow label={t("settings_group_capabilities")} testID="plugins-capabilities">
                      <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">
                        {openedCapabilities().join(", ")}
                      </Text>
                    </SpecRow>
                  </If>

                  <If when={opened()?.canvas}>
                    <SpecRow label={t("chat_canvas_label")}>
                      <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-subtle">
                        {opened()?.canvas?.title || opened()?.canvas?.entry || ""}
                      </Text>
                    </SpecRow>
                  </If>

                  <If when={opened()?.hooks.length}>
                    <SpecRow label={t("settings_plugins_hooks")} testID="plugins-hooks">
                      <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">
                        {(opened()?.hooks ?? []).join(", ")}
                      </Text>
                    </SpecRow>
                  </If>

                  <If when={openedRoles().length}>
                    <SpecRow label={t("settings_plugins_roles")} testID="plugins-roles">
                      <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">
                        {openedRoles().join(", ")}
                      </Text>
                    </SpecRow>
                  </If>

                  <If when={openedJobs().length}>
                    <SpecRow label={t("settings_plugins_jobs")} testID="plugins-jobs">
                      <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">
                        {openedJobs().join(", ")}
                      </Text>
                    </SpecRow>
                  </If>

                  <If when={opened()?.skipped?.length}>
                    <SpecRow label={t("settings_plugins_skipped")} testID="plugins-skipped">
                      <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">
                        {(opened()?.skipped ?? []).join(", ")}
                      </Text>
                    </SpecRow>
                  </If>

                  <If when={!opened()?.builtin}>
                    <SpecRow label={t("settings_plugins_source")}>
                      <View selectable>
                        <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">
                          {sourceText(opened())}
                        </Text>
                      </View>
                    </SpecRow>
                  </If>
                </View>
              </If>
            </If>
          </Scroll>

          {/* Standard bottom action row: Remove / Update / Back on the left, primary action
              (Open / Preview / Install / Update) on the right. */}
          <If when={hasFoot()}>
            <View class="flex-row items-center gap-3 border-t border-line-soft px-5 pb-4 pt-3">
              <View class="min-w-0 flex-1 flex-row flex-wrap items-center justify-start gap-3">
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
                <If when={updatable()}>
                  <Button
                    variant="outlined"
                    label={t("settings_plugins_update")}
                    loading={working() === "preview" || working() === "update"}
                    disabled={busy()}
                    onPress={() => void previewUpdate(untracked(paneFor))}
                    testID="plugins-update"
                  />
                </If>
                <If when={paneError()}>
                  <Text class="flex-1 text-xs text-(--text-xs) text-danger" testID="plugins-pane-error">
                    {paneError()}
                  </Text>
                </If>
              </View>
              <If when={primaryAction()}>
                {(primary) => (
                  <Button
                    variant="primary"
                    label={primary().label}
                    loading={primary().loading}
                    disabled={primary().disabled}
                    onPress={() => primary().onPress()}
                    testID={primary().testID}
                  />
                )}
              </If>
            </View>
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
            initialDir={dirPickerTarget()?.initial ?? ""}
            title={t("settings_plugins_source")}
            confirmLabel={t("todo_workspace_dir_choose")}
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
          <If when={dropOver() === "pane"}>
            <PluginDropMark />
          </If>
        </View>
      </InSidePane.Provider>
    </SidePane>
  );

  usePaneTarget(() => (inTarget() ? props.paneTarget : undefined), paneOpen, paneFor, pane);

  return (
    <View class="flex-row" testID="plugins-settings">
      <View class="relative flex-1" testID="plugins-drop" {...dropTarget("list")}>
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
                    <Icon name="PhPuzzlePiece" size={34} color="muted-foreground" />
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
                        <View class="flex-row flex-wrap items-baseline gap-2">
                          <Text
                            class={`text-sm text-(--text-sm) font-medium leading-(--leading-18-9) ${
                              paneFor() === item().name ? "text-blue" : "text-foreground group-hover:text-blue"
                            }`}
                          >
                            {item().name}
                          </Text>
                          <If when={item().enabled && (item().config_missing?.length ?? 0) > 0}>
                            <Text class="text-xs text-(--text-xs) text-muted-foreground">
                              {t("settings_plugins_needs_setup")}
                            </Text>
                          </If>
                        </View>
                        <Text class={`text-xs text-(--text-xs) line-clamp-1 ${item().error ? "text-danger" : "text-muted-foreground"}`}>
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
        <If when={dropOver() === "list"}>
          <PluginDropMark />
        </If>
      </View>
      <If when={!inTarget()}>{pane()}</If>
    </View>
  );
}
