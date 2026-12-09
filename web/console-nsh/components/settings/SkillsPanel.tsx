// The Skills section of Settings: whether skills load at all, then the agent's skills with an on/off
// switch each, and a side pane that adds one from a link or shows one (what it is, where it is, its
// files and SKILL.md, which can be edited there). Built as the Plugins list is (PluginsPanel.tsx):
// nothing is a draft, each change is its own request to the agent, which is then asked for the list
// again so the switches show its own view.
//
// Adding a skill starts a chat task: the agent reviews the skill there and the user approves the
// install. A file chosen in the Files tree shows as plain text in place of SKILL.md until SKILL.md
// is chosen again.
import { batch, computed, effect, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { endpointApiFetch, formatBytes, runtimeApiFetchForEndpoint } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { filterSkills, normalizeInstallLink, skillInstallTask, skillSourceInfo, stripFrontmatter } from "../../lib/core/skills-install.js";
import { skillToggleSettings } from "../../lib/core/skills-load.js";
import { SKILL_DOC_PATH, skillFileURL, useSkillFilePreview } from "../../lib/core/skill-files.js";
import { openExternal } from "../../lib/platform";
import { currentRoute, navigate } from "../../lib/router";
import { canvasIntent } from "../../lib/skillCanvas";
import { CARD_CORNERS } from "../corners";
import { Blocks, InlineNotice, LinkText, MonoLabel, Note, ROW_TRANSITION, SearchField, TurnCaret } from "../knowledge/parts";
import { SkillDocument } from "../knowledge/SkillDocument";
import { SkillFileTree } from "../knowledge/SkillFileTree";
import { FadeText, SCROLLBAR } from "../motion";
import { SettingSwitch, SettingsCard, SettingToggleRow } from "../settings-page/parts";
import { AppMarkdownEditor } from "../shared/MarkdownEditor";
import { Button, DropdownMenu, Icon, type MenuEntry, MenuIconTrigger, MessageDialog, Skeleton, TextField } from "../ui";
import { t } from "./DialogShell";
import { type PaneTarget, SettingsPane, usePaneTarget } from "./PaneTarget";

// Search appears once the list is long enough to need it.
const SEARCH_THRESHOLD = 8;

type SkillSource = ReturnType<typeof skillSourceInfo>;
/** A skill as GET /settings/agent/skills lists it. */
export interface Skill {
  id: string;
  name: string;
  description: string;
  dir: string;
  loaded: boolean;
  requirements: string[];
  authProfiles: string[];
  files: { path: string; size?: number }[];
  source: SkillSource;
  modified: string[];
  /** The skill declares a page the Console can show; `canvasProblem` says why a declared one does not read. */
  canvas: boolean;
  canvasProblem: string;
}
interface Catalog {
  enabled: boolean;
  /** The agent reports skills.enabled, so it takes it too. */
  enabledKnown: boolean;
  load: string[];
  roots: string[];
  readOnly: boolean;
  readOnlyReason: string;
  revision: string;
  skills: Skill[];
}
interface Detail {
  content: string;
  truncated: boolean;
  revision: string;
}
type PreviewData = { path: string; name: string; size: number; kind: string; content: string; limit: number };
type PreviewState =
  | null
  | { status: "loading"; path: string }
  | { status: "ready"; path: string; data: PreviewData }
  | { status: "error"; path: string; error: string; message: string };

export interface SkillsPanelProps {
  /** The agent whose skills these are. */
  endpointRef: string;
  /** Phones: the pane opens in a drawer. */
  mobile?: boolean;
  /** The page's pane column (see PaneTarget.tsx); without it the pane opens beside the list. */
  paneTarget?: PaneTarget;
  /**
   * The agent's config changed here (which skills load is part of it): its new revision, for a page
   * that saves other parts of that config.
   */
  onRevision?: (revision: string) => void;
}

const ADD = "+";
const EMPTY: Catalog = { enabled: true, enabledKnown: false, load: [], roots: [], readOnly: false, readOnlyReason: "", revision: "", skills: [] };

function normalizeSkill(item: any): Skill {
  return {
    id: String(item?.id || "").trim(),
    name: String(item?.name || item?.id || "").trim(),
    description: String(item?.description || "").trim(),
    dir: String(item?.dir || ""),
    loaded: item?.loaded === true,
    requirements: Array.isArray(item?.requirements) ? item.requirements : [],
    authProfiles: Array.isArray(item?.auth_profiles) ? item.auth_profiles : [],
    files: Array.isArray(item?.files) ? item.files : [],
    source: skillSourceInfo(item?.source),
    modified: Array.isArray(item?.modified) ? item.modified : [],
    canvas: item?.canvas === true,
    canvasProblem: String(item?.canvas_problem || "").trim(),
  };
}

function normalizeDetail(data: any): Detail {
  return {
    content: String(data?.content || ""),
    truncated: data?.content_truncated === true,
    revision: String(data?.revision || ""),
  };
}

// Only skills added from a link have a source worth showing.
function skillSourceText(skill: Skill | undefined) {
  const source = skill?.source;
  if (!source || source.kind === "local") return "";
  const where = source.repo || source.url;
  const at = source.commit ? ` @ ${source.commit.slice(0, 7)}` : "";
  const when = source.installedAt ? ` · ${source.installedAt.slice(0, 10)}` : "";
  return `${where}${at}${when}`;
}

const previewData = (state: PreviewState) => (state && state.status === "ready" ? state.data : null);

function Label(props: { text: string }) {
  return <Text class="text-xs text-(--text-xs) font-medium text-subtle">{props.text}</Text>;
}

export function SkillsPanel(props: SkillsPanelProps) {
  const catalog = signal<Catalog>(EMPTY);
  const loading = signal(true);
  const unsupported = signal(false);
  const listError = signal("");
  // A change is running: nothing else can start until the agent answers.
  const working = signal("");
  // The open pane: a skill's id, ADD for the link form, "" when closed.
  const paneFor = signal("");
  const paneError = signal("");
  const query = signal("");
  const link = signal("");

  const detail = signal<Detail | null>(null);
  const detailLoading = signal(false);
  const filesExpanded = signal(false);
  // Editing replaces the whole SKILL.md, frontmatter included.
  const editing = signal(false);
  const draft = signal("");
  // Closing the pane, or removing its skill, asked for over an edit not yet saved.
  const discardOpen = signal(false);
  const removeOpen = signal(false);

  // The file shown in place of SKILL.md ("" shows SKILL.md).
  const preview = useSkillFilePreview((id: string, path: string) => endpointApiFetch(props.endpointRef, skillFileURL(id, path)));
  const viewPath = () => preview.path() as string;
  const filePreview = () => preview.state() as PreviewState;

  const skills = () => catalog().skills;
  const showSearch = () => skills().length > SEARCH_THRESHOLD;
  const visibleSkills = () => (showSearch() ? (filterSkills(skills(), query()) as Skill[]) : skills());
  const busy = () => loading() || working() !== "";
  const locked = () => busy() || catalog().readOnly;
  const opened = () => skills().find((skill) => skill.id === paneFor());
  const paneOpen = () => paneFor() === ADD || !!opened();
  const isOn = (skill: Skill) => skill.loaded && catalog().enabled;
  const skillsRoot = () => catalog().roots[0] || "~/.morph/skills";

  const documentSource = () => stripFrontmatter(detail()?.content) as string;
  // A cut-off SKILL.md cannot be edited here: saving would drop its tail.
  const canEdit = () => Boolean(detail() && !detail()!.truncated && detail()!.revision && !locked());
  const draftChanged = () => editing() && draft() !== (detail()?.content || "");
  const filesSummary = () => {
    const files = opened()?.files || [];
    const bytes = files.reduce((sum, file) => sum + (Number(file.size) || 0), 0);
    return t(files.length === 1 ? "skills_files_summary_one" : "skills_files_summary", { count: files.length, size: formatBytes(bytes) });
  };
  const documentSize = () => {
    const file = (opened()?.files || []).find((item) => item.path === "SKILL.md");
    return file ? formatBytes(file.size) : "";
  };
  const filePreviewNote = () => {
    const state = filePreview();
    if (!state) return "";
    if (state.status === "error") {
      switch (state.error) {
        case "missing":
          return t("skills_file_missing");
        case "denied":
          return t("skills_file_denied");
        case "symlink":
          return t("skills_file_symlink");
        case "unsupported":
          return t("skills_files_unsupported");
        default:
          return state.message || t("skills_file_failed");
      }
    }
    const data = previewData(state);
    switch (data?.kind) {
      case "binary":
        return t("skills_file_binary");
      case "too_large":
        return t("skills_file_too_large", { size: formatBytes(data.size), limit: formatBytes(data.limit) });
      case "unsupported":
        return t("skills_file_unsupported");
      case "text":
        return data.content ? "" : t("skills_file_empty");
      default:
        return "";
    }
  };
  const previewMaxHeight = () => Math.min(900, Math.max(320, windowSize().height * 0.7));

  /** An error where it can be read: in the pane when one is open, else over the list. */
  function fail(message: string) {
    if (untracked(paneOpen)) paneError.set(message);
    else listError.set(message);
  }

  let listSeq = 0;
  // A skill the address names (`?skill=`) opens once, when the first list has come.
  let named = untracked(() => String(currentRoute()?.query?.skill || "").trim().toLowerCase());
  async function load() {
    const seq = ++listSeq;
    const ref = props.endpointRef;
    loading.set(true);
    try {
      const data = await endpointApiFetch(ref, "/settings/agent/skills");
      if (seq !== listSeq) return;
      const next: Catalog = {
        enabled: data?.enabled !== false,
        enabledKnown: typeof data?.enabled === "boolean",
        load: Array.isArray(data?.load) ? data.load : [],
        roots: Array.isArray(data?.roots) ? data.roots : [],
        readOnly: data?.read_only === true,
        readOnlyReason: String(data?.read_only_reason || ""),
        revision: String(data?.config_revision || ""),
        skills: (Array.isArray(data?.skills) ? data.skills : []).map(normalizeSkill).filter((skill: Skill) => skill.id),
      };
      batch(() => {
        unsupported.set(false);
        catalog.set(next);
        const first = next.skills.find((skill) => skill.id.toLowerCase() === named);
        if (first) paneFor.set(first.id);
      });
      named = "";
      if (next.revision) props.onRevision?.(next.revision);
    } catch (e: any) {
      if (seq !== listSeq) return;
      if (e?.status === 404) {
        batch(() => {
          unsupported.set(true);
          catalog.set(EMPTY);
        });
      } else {
        fail(e?.message || t("msg_load_failed"));
      }
    } finally {
      if (seq === listSeq) loading.set(false);
    }
  }

  let detailSeq = 0;
  async function loadDetail(id: string) {
    const seq = ++detailSeq;
    detail.set(null);
    if (!id) return;
    detailLoading.set(true);
    try {
      const data = await endpointApiFetch(props.endpointRef, `/settings/agent/skills/detail?id=${encodeURIComponent(id)}`);
      if (seq === detailSeq) detail.set(normalizeDetail(data));
    } catch (e: any) {
      if (seq === detailSeq) paneError.set(e?.message || t("msg_load_failed"));
    } finally {
      if (seq === detailSeq) detailLoading.set(false);
    }
  }

  // The agent: its list, with any pane of the last one shut.
  effect(() => {
    void props.endpointRef;
    untracked(() => {
      batch(() => {
        paneFor.set("");
        listError.set("");
        catalog.set(EMPTY);
      });
      void load();
    });
  });

  // Another skill in the pane: files fold, SKILL.md shows, an edit is dropped. Not when the list is
  // read again with the same skill open (a switch, a saved edit): its id is what counts.
  const openedID = computed(() => opened()?.id || "");
  effect(() => {
    const id = openedID();
    untracked(() => {
      batch(() => {
        filesExpanded.set(false);
        editing.set(false);
      });
      preview.clear();
      void loadDetail(id);
    });
  });

  // Which skills load, and whether any does, is the agent's config: saved at once, then the list is
  // read again.
  async function saveSkills(next: { enabled: boolean; load: string[] }) {
    if (untracked(locked)) return;
    batch(() => {
      working.set("load");
      listError.set("");
      paneError.set("");
    });
    try {
      const payload = await endpointApiFetch(props.endpointRef, "/settings/agent", {
        method: "PUT",
        body: { config_revision: untracked(catalog).revision, skills: { enabled: next.enabled, load: next.load } },
      });
      const revision = String(payload?.config_revision || "").trim();
      if (revision) props.onRevision?.(revision);
    } catch (e: any) {
      fail(e?.message || t("msg_save_failed"));
    }
    await load();
    working.set("");
  }

  function setLoaded(skill: Skill, value: boolean) {
    const now = untracked(catalog);
    void saveSkills(skillToggleSettings({ enabled: now.enabled, load: now.load }, now.skills, skill, value));
  }

  function show(name: string) {
    batch(() => {
      paneFor.set(name);
      paneError.set("");
      if (name === ADD) link.set("");
    });
  }
  /** A row, the add button or the pane's close button: over an edit not yet saved it asks first. */
  function open(name: string) {
    const next = untracked(paneFor) === name ? "" : name;
    if (untracked(draftChanged)) {
      pending = next;
      discardOpen.set(true);
      return;
    }
    show(next);
  }
  let pending = "";
  function discard() {
    batch(() => {
      discardOpen.set(false);
      editing.set(false);
    });
    show(pending);
  }

  function chatPath(topicID: string) {
    return endpointRoutePath(props.endpointRef, topicID ? `/chat/${encodeURIComponent(topicID)}` : "/chat");
  }

  // Adding is a task in a new topic: the agent previews the skill, explains it there, and
  // skill_install waits for the user's approval in that conversation.
  async function add() {
    if (!normalizeInstallLink(untracked(link))) {
      paneError.set(t("skills_install_link_invalid"));
      return;
    }
    const task = skillInstallTask(t, { link: untracked(link) });
    if (!task || untracked(busy)) return;
    const ref = props.endpointRef;
    batch(() => {
      working.set("add");
      paneError.set("");
    });
    try {
      const submitted = await runtimeApiFetchForEndpoint(ref, "/tasks", { method: "POST", body: { task } });
      await navigate(chatPath(String(submitted?.topic_id || "").trim()));
    } catch (e: any) {
      paneError.set(e?.message || t("skills_install_failed"));
    } finally {
      working.set("");
    }
  }

  // Removing deletes the skill's folder on the agent; the load list drops its id.
  async function remove() {
    const skill = untracked(opened);
    if (!skill || untracked(busy)) return;
    batch(() => {
      working.set("remove");
      paneError.set("");
    });
    try {
      await endpointApiFetch(props.endpointRef, "/settings/agent/skills/remove", { method: "POST", body: { id: skill.id } });
      batch(() => {
        removeOpen.set(false);
        editing.set(false);
        paneFor.set("");
      });
      await load();
    } catch (e: any) {
      batch(() => {
        removeOpen.set(false);
        paneError.set(e?.status === 404 ? t("skills_remove_unsupported") : e?.message || t("skills_remove_failed"));
      });
    } finally {
      working.set("");
    }
  }

  function startEdit() {
    if (!untracked(canEdit)) return;
    batch(() => {
      draft.set(untracked(detail)!.content);
      paneError.set("");
      editing.set(true);
    });
  }
  function cancelEdit() {
    batch(() => {
      editing.set(false);
      paneError.set("");
    });
  }
  async function saveEdit() {
    const skill = untracked(opened);
    if (!skill || !untracked(editing) || untracked(busy)) return;
    batch(() => {
      working.set("edit");
      paneError.set("");
    });
    try {
      const data = await endpointApiFetch(props.endpointRef, "/settings/agent/skills/update", {
        method: "POST",
        body: { id: skill.id, content: untracked(draft), revision: untracked(detail)?.revision || "" },
      });
      batch(() => {
        detail.set(normalizeDetail(data));
        editing.set(false);
      });
      // The name, description and file size may have changed.
      await load();
    } catch (e: any) {
      paneError.set(e?.status === 404 ? t("skills_edit_unsupported") : e?.message || t("msg_save_failed"));
    } finally {
      working.set("");
    }
  }

  // A skill's page stands beside a chat: both ways there leave for the chat page, which opens the
  // page, or takes the request to make one in its composer.
  function openCanvasInChat(skill: Skill) {
    canvasIntent.set({ endpointRef: props.endpointRef, skillId: skill.id });
    void navigate(endpointRoutePath(props.endpointRef, "/chat"));
  }
  function addCanvasInChat(skill: Skill) {
    canvasIntent.set({ endpointRef: props.endpointRef, draft: t("skills_canvas_add_draft", { id: skill.id }) });
    void navigate(endpointRoutePath(props.endpointRef, "/chat"));
  }

  const menuItems = (): MenuEntry[] =>
    opened() ? [{ id: "remove", label: t("skills_remove"), icon: "PhTrash", danger: true, disabled: catalog().readOnly, onSelect: () => removeOpen.set(true) }] : [];

  const inTarget = () => !!props.paneTarget && !props.mobile;

  /** SKILL.md, or its editor; the action row saves an edit. */
  const document = () => (
    <View class="gap-3">
      <View class="min-h-8 flex-row items-center gap-2.5">
        <MonoLabel text="SKILL.md" />
        <If when={documentSize()}>
          <Text class="text-xs text-(--text-xs) text-muted-foreground">{documentSize()}</Text>
        </If>
        <View class="flex-1" />
        <If when={detail() && !editing()}>
          <Button
            variant="plain"
            size="xs"
            icon="PhPencilSimple"
            label={t("action_edit")}
            disabled={!canEdit()}
            title={detail()?.truncated ? t("skills_edit_truncated") : undefined}
            onPress={startEdit}
            testID="skill-edit"
          />
        </If>
      </View>
      <If when={detail()?.truncated}>
        <InlineNotice type="warning" text={t("skills_content_truncated")} />
      </If>
      <If when={detailLoading() && !detail()}>
        <Blocks count={1} height={120} />
      </If>
      <If when={detail() && editing()}>
        <AppMarkdownEditor
          value={draft()}
          onChange={(value) => draft.set(value)}
          height="clamp(320px, 60vh, 760px)"
          disabled={working() === "edit"}
          accessibilityLabel="SKILL.md"
          testID="skill-editor"
        />
      </If>
      <If when={detail() && !editing() && documentSource()}>
        <SkillDocument source={documentSource()} onLinkPress={(url) => openExternal(url)} />
      </If>
    </View>
  );

  /** A file of the skill's folder, as plain text, in place of SKILL.md. */
  const file = () => (
    <View class="gap-3">
      <View class="min-h-8 flex-row items-center gap-2.5">
        <View class="shrink" selectable style={{ minWidth: 0 }}>
          <FadeText text={viewPath()} fade={26} class="font-mono text-(--text-11) font-medium leading-(--leading-15-4) text-muted-foreground" />
        </View>
        <If when={previewData(filePreview())}>
          {(data) => <Text class="text-xs text-(--text-xs) text-muted-foreground">{formatBytes(data().size)}</Text>}
        </If>
        <View class="flex-1" />
        <Button variant="plain" size="xs" icon="PhArrowLeft" label="SKILL.md" title={t("skills_file_back")} onPress={() => preview.clear()} testID="skill-file-back" />
      </View>
      <If when={filePreview()?.status === "loading"}>
        <Blocks count={1} height={120} label={t("skills_files_loading")} />
      </If>
      <If when={filePreview()?.status === "error"}>
        <InlineNotice type="error" text={filePreviewNote()} testID="skill-file-error" />
      </If>
      <If when={filePreview()?.status === "ready" && filePreviewNote()}>
        <Note text={filePreviewNote()} testID="skill-file-note" />
      </If>
      <If when={filePreview()?.status === "ready" && !filePreviewNote()}>
        {/* Plain text, never HTML or rendered Markdown: mono on the paper, scrolling past 70% of the window. */}
        <Scroll
          scrollbar={SCROLLBAR}
          class={`grow-0 ${CARD_CORNERS} border border-line-soft bg-paper`}
          style={{ maxHeight: previewMaxHeight(), flexGrow: 0 }}
          contentClass="px-3.5 py-3"
        >
          <View selectable accessibilityLabel={viewPath()} testID="skill-file-preview">
            <Text class="font-mono text-sm text-(--text-sm) leading-(--leading-21-7) text-foreground">{previewData(filePreview())?.content ?? ""}</Text>
          </View>
        </Scroll>
      </If>
    </View>
  );

  const pane = () => (
    <SettingsPane
      open={paneOpen()}
      title={paneFor() === ADD ? t("skills_add_title") : (opened()?.name ?? "")}
      closeLabel={t("settings_channel_close")}
      onClose={() => open(untracked(paneFor))}
      testID="skills-pane"
      // What is done to the skill itself is in the head's menu, as a plugin's is.
      actions={
        menuItems().length ? (
          <DropdownMenu disabled={busy()} trigger={<MenuIconTrigger label={t("skills_more")} testID="skill-actions" />} items={menuItems()} testID="skill-actions" />
        ) : undefined
      }
      // The action row: starting the review, in the pane that adds one; saving, over an edit.
      primary={
        paneFor() === ADD
          ? { label: t("skills_add_start"), loading: working() === "add", disabled: busy(), onPress: () => void add(), testID: "skills-add-start" }
          : editing()
            ? { label: t("action_save"), loading: working() === "edit", disabled: busy() || !draftChanged(), onPress: () => void saveEdit(), testID: "skill-edit-save" }
            : undefined
      }
      foot={
        paneError() || editing() || (paneFor() !== ADD && opened()?.canvas) ? (
          <>
            <If when={editing()}>
              <Button variant="outlined" label={t("action_cancel")} disabled={working() === "edit"} onPress={cancelEdit} testID="skill-edit-cancel" />
            </If>
            <If when={!editing() && paneFor() !== ADD && opened()?.canvas}>
              <Button variant="outlined" label={t("skills_canvas_open")} disabled={busy()} onPress={() => openCanvasInChat(untracked(opened)!)} testID="skill-canvas-open" />
            </If>
            <If when={paneError()}>
              <Text class="flex-1 text-xs text-(--text-xs) text-danger" testID="skills-pane-error">
                {paneError()}
              </Text>
            </If>
          </>
        ) : undefined
      }
    >
      <If
        when={paneFor() !== ADD}
        else={
          <TextField
            label={t("skills_add_title")}
            hint={t("skills_add_note")}
            value={link()}
            clearable={Boolean(link())}
            placeholder={t("skills_install_link_placeholder")}
            disabled={busy()}
            mono
            keyboardType="url"
            onChange={(value) => {
              link.set(value);
              paneError.set("");
            }}
            onSubmit={() => void add()}
            testID="skills-add-link"
          />
        }
      >
        {/* The pane's head has no title, so the body opens with the skill: its name, what it is for. */}
        <View class="gap-1" testID="skill-detail">
          <Text class="text-sm text-(--text-sm) font-semibold text-foreground">{opened()?.name ?? ""}</Text>
          <If when={opened()?.description}>
            <View selectable>
              <Text class="text-xs text-(--text-xs) text-subtle">{opened()?.description ?? ""}</Text>
            </View>
          </If>
        </View>
        <If when={opened()?.modified.length}>
          <View class="flex-row items-start gap-1.5">
            <View class="pt-px">
              <Icon name="PhWarning" size={14} color="danger" />
            </View>
            <Text class="flex-1 text-xs text-(--text-xs) leading-(--leading-17-4) text-danger">
              {t("skills_modified_since", { files: (opened()?.modified ?? []).join(", ") })}
            </Text>
          </View>
        </If>
        <If when={skillSourceText(opened())}>
          <View class="gap-1">
            <Label text={t("skills_fact_source")} />
            <If
              when={opened()?.source.url}
              else={<Text class="text-xs text-(--text-xs) text-muted-foreground">{skillSourceText(opened())}</Text>}
            >
              <LinkText text={skillSourceText(opened())} onPress={() => openExternal(untracked(opened)!.source.url)} testID="skill-source" />
            </If>
          </View>
        </If>
        <View class="gap-1">
          <Label text={t("skills_fact_location")} />
          <View selectable>
            <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">{opened()?.dir ?? ""}</Text>
          </View>
        </View>
        <If when={opened()?.requirements.length}>
          <View class="gap-1">
            <Label text={t("skills_fact_requires")} />
            <Text class="text-xs text-(--text-xs) text-foreground">{(opened()?.requirements ?? []).join(", ")}</Text>
          </View>
        </If>
        <If when={opened()?.authProfiles.length}>
          <View class="gap-1">
            <Label text={t("skills_fact_auth")} />
            <Text class="text-xs text-(--text-xs) text-foreground">{(opened()?.authProfiles ?? []).join(", ")}</Text>
          </View>
        </If>
        {/* A page it has opens from the action row; here, only the lack of one, or why it does not read. */}
        <If when={opened() && !opened()!.canvas}>
          <View class="gap-1">
            <Label text={t("skills_fact_canvas")} />
            <If
              when={opened()?.canvasProblem}
              else={<LinkText text={t("skills_canvas_add")} onPress={() => addCanvasInChat(untracked(opened)!)} testID="skill-canvas-add" />}
            >
              <Text class="text-xs text-(--text-xs) text-danger">{opened()?.canvasProblem ?? ""}</Text>
            </If>
          </View>
        </If>
        <View class="gap-1">
          <Label text={t("skills_fact_files")} />
          <BaseButton
            onPress={() => filesExpanded.update((value) => !value)}
            selected={filesExpanded()}
            accessibilityLabel={filesSummary()}
            testID="skill-files-toggle"
            class="group flex-row items-center gap-1.5 self-start"
          >
            <Text class="text-xs text-(--text-xs) leading-normal text-subtle group-hover:text-foreground" style={ROW_TRANSITION}>
              {filesSummary()}
            </Text>
            <TurnCaret open={filesExpanded()} />
          </BaseButton>
          <If when={filesExpanded()}>
            <SkillFileTree
              endpointRef={props.endpointRef}
              skillId={opened()?.id ?? ""}
              selectedPath={viewPath() || SKILL_DOC_PATH}
              disabled={editing()}
              fallbackFiles={opened()?.files ?? []}
              onSelect={(path) => {
                const skill = untracked(opened);
                if (skill && !untracked(editing)) void preview.open(skill.id, path);
              }}
            />
          </If>
        </View>
        <View class="border-t border-line-soft pt-3" testID="skill-doc">
          <If when={viewPath()} else={document()}>
            {file()}
          </If>
        </View>
      </If>
      {/* The pane's children, so they open over its drawer, not under it. */}
      <MessageDialog
        open={removeOpen()}
        onClose={() => {
          if (working() !== "remove") removeOpen.set(false);
        }}
        icon="PhTrash"
        tone="danger"
        title={t("skills_remove_title", { name: opened()?.name ?? "" })}
        text={opened()?.source.kind === "local" ? t("skills_remove_body_local") : t("skills_remove_body")}
        testID="skills-remove-dialog"
        actions={[
          { id: "cancel", label: t("action_cancel"), variant: "outlined", disabled: working() === "remove", onPress: () => removeOpen.set(false) },
          { id: "remove", label: t("skills_remove"), variant: "danger", loading: working() === "remove", onPress: () => void remove() },
        ]}
      />
      <MessageDialog
        open={discardOpen()}
        onClose={() => discardOpen.set(false)}
        title={t("settings_unsaved_title")}
        text={t("settings_unsaved_text", { items: "SKILL.md" })}
        testID="skills-discard-dialog"
        actions={[
          { id: "stay", label: t("settings_unsaved_stay"), variant: "outlined", onPress: () => discardOpen.set(false) },
          { id: "discard", label: t("settings_unsaved_discard"), variant: "danger", onPress: discard },
        ]}
      />
    </SettingsPane>
  );

  usePaneTarget(() => (inTarget() ? props.paneTarget : undefined), paneOpen, paneFor, pane);

  return (
    <View class="flex-row" testID="skills-settings">
      <View class="flex-1">
        <SettingsCard
          title={t("skills_title")}
          actions={
            <Button
              variant="plain"
              size="xs"
              iconOnly
              icon="PhPlus"
              title={t("skills_add")}
              disabled={busy() || unsupported()}
              onPress={() => open(ADD)}
              testID="skills-add"
            />
          }
        >
          <If when={catalog().readOnly && catalog().readOnlyReason}>
            <View class={`${CARD_CORNERS} border border-warn bg-card px-3 py-2.5`}>
              <Text class="text-xs text-(--text-xs) text-foreground">{catalog().readOnlyReason}</Text>
            </View>
          </If>
          <If when={listError()}>
            <View class={`${CARD_CORNERS} border border-danger bg-card px-3 py-2.5`}>
              <Text class="text-xs text-(--text-xs) text-danger" testID="skills-error">
                {listError()}
              </Text>
            </View>
          </If>
          <If when={unsupported()}>
            <Note text={t("skills_unsupported")} testID="skills-unsupported" />
          </If>
          <If when={showSearch()}>
            <SearchField value={query()} onChange={(value) => query.set(value)} placeholder={t("skills_search")} testID="skills-search" />
          </If>
          <If when={!unsupported()}>
            <If when={!(loading() && !skills().length)} else={<Skeleton rows={4} />}>
              <View>
                {/* Whether any skill loads; the switches under it say which. */}
                <If when={catalog().enabledKnown}>
                  <SettingToggleRow
                    first
                    title={t("skills_enabled")}
                    note={t("skills_enabled_note")}
                    checked={catalog().enabled}
                    disabled={locked()}
                    onChange={(value) => void saveSkills({ enabled: value, load: untracked(catalog).load })}
                    testID="settings-skills-enabled"
                  />
                </If>
                <If when={!skills().length}>
                  <View class={`min-h-45 items-center justify-center gap-2 ${catalog().enabledKnown ? "border-t border-line-soft" : ""}`} testID="skills-empty">
                    <View class="mb-1">
                      <Icon name="PhMagicWand" size={34} color="muted-foreground" />
                    </View>
                    <Text class="text-base text-(--text-base) font-semibold text-subtle">{t("skills_empty_title")}</Text>
                    <Text class="text-center text-base text-(--text-base) text-muted-foreground">{t("skills_empty_add_note", { path: skillsRoot() })}</Text>
                  </View>
                </If>
                <If when={skills().length > 0 && !visibleSkills().length}>
                  <View class={`py-3 ${catalog().enabledKnown ? "border-t border-line-soft" : ""}`}>
                    <Note text={t("skills_no_match")} />
                  </View>
                </If>
                <Each of={visibleSkills()} key={(skill) => skill.id}>
                  {(skill, index) => (
                    <View class={`flex-row items-center gap-4 ${index() > 0 || catalog().enabledKnown ? "border-t border-line-soft" : ""}`}>
                      <View
                        role="button"
                        accessibilityLabel={skill().name}
                        accessibilityState={{ selected: paneFor() === skill().id }}
                        onPress={() => open(skill().id)}
                        class="group min-w-0 flex-1 gap-1 py-3"
                        testID={`skill-row:${skill().id}`}
                      >
                        <Text
                          class={`text-sm text-(--text-sm) font-medium leading-(--leading-18-9) ${
                            paneFor() === skill().id ? "text-blue" : "text-foreground group-hover:text-blue"
                          }`}
                        >
                          {skill().name}
                        </Text>
                        <If when={skill().description}>
                          <Text class="text-xs text-(--text-xs) text-muted-foreground line-clamp-1">{skill().description}</Text>
                        </If>
                      </View>
                      <SettingSwitch
                        checked={isOn(skill())}
                        disabled={locked()}
                        accessibilityLabel={t("skills_load_toggle", { name: skill().name })}
                        testID={`skill-loaded:${skill().id}`}
                        onChange={(value) => setLoaded(skill(), value)}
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
