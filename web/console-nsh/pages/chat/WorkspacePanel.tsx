// The panel beside the conversation (a sheet on phones): the open topic (its title, rename or, for a
// TODO item's topic, icon regeneration, delete, pin, tags, context window meter, dates) and its
// workspace (the attached directory, its files as a tree, and what to do with the selected one).
//
// One layout throughout: a 16pt gutter that the tabs' icons, the title, the rows and the tree all
// start on; properties as rows of a 12pt label in an 88pt column beside a value on one 20pt line;
// names at 15pt, values at 14pt, figures (dates, sizes, the window share) in mono at 12pt; icon
// actions as 32pt squares.
import { effect, Image, List, Scroll, signal, Text, token, untracked, View } from "nsh";
import { Sheet } from "nsh/base";
import { BAR_ICON_SIZE, Button, CIRCLE_BUTTON_ON_FILL, CircleButton, DropdownMenu, holdEscape, Icon, type IconName, Kicker, type MenuEntry, OverlayLayerProvider, Tip, TipButton, Toggle, trackOverlayLayer } from "../../components/ui";
import { CONTROL_CORNERS, WEB_SAFE_CARD_CORNERS } from "../../components/corners";
import { ToolbarPill, ToolbarPillButton, ToolbarPillToggle } from "../../components/shared/ToolbarPill";
import { PluginCanvasView } from "../../components/plugins/PluginCanvasView";
import { PluginLogo } from "../../components/plugins/PluginLogo";
import { topicFromCanvasSession, type CanvasSessionHost, type CanvasSessionStatus } from "../../lib/pluginCanvas";
import { canvasTopicSessionStatus, rawTopicActivity, refreshTopicActivity, topicsEndpointRef } from "../../lib/topicActivity";
import { HEAD_TAB_SIZE, HEAD_TAB_TOUCH, type HeadTab, HeadTabs, HeadTabsRule } from "../../components/shared/HeadTabs";
import type { PartLayoutListener } from "../../components/shared/partProbe";
import { CHROME_BAR_HEIGHT } from "../../components/frame/metrics";
import { TopicTagsEditor } from "../../components/chat/TopicTagsEditor";
import { WorkspacePathLine } from "../../components/chat/WorkspacePathLine";
import { LogoMark } from "../../components/shared/LogoMark";
import { t } from "../../components/chat/i18n";
import { coderMeta } from "../../lib/coderTopics";
import { formatBytes } from "../../lib/core/context.js";
import { copyText } from "../../lib/platform";
import { workspaceTreeIcon } from "../../lib/core/workspace-icons.js";
import { rightSheetPopupStyle } from "../../lib/shell";
import type { ChatController } from "./chatController";
import { TOPIC_TAB_ID, WORKSPACE_TAB_ID } from "./chatController";

function ErrorNote(props: { text: string }) {
  return (
    <View role="alert" class={`flex-row items-start gap-2 ${CONTROL_CORNERS} border-l-2 border-danger bg-card px-3 py-2`}>
      <Icon name="PhWarningCircle" size={14} color="danger" />
      <Text class="flex-1 text-xs text-(--text-xs) text-danger">{props.text}</Text>
    </View>
  );
}

/** A property: its label in the panel's label column, the value beside it on the same 20pt line. */
function PropertyRow(props: { label: string; children?: any; title?: string; testID?: string }) {
  return (
    <View class="min-h-9 flex-row items-start gap-3 py-2" tooltip={props.title ? <Text class="text-xs text-(--text-xs)">{props.title}</Text> : undefined} testID={props.testID}>
      <Text class="w-(--col-88) text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">{props.label}</Text>
      <View class="min-w-0 flex-1 gap-1.5">{props.children}</View>
    </View>
  );
}

/** A figure in a property's value: a date, a size, a share. */
function Figure(props: { children?: any; strong?: boolean; testID?: string }) {
  return (
    <Text class={`font-mono text-xs text-(--text-xs) leading-(--leading-20) tracking-[0.02em] ${props.strong ? "font-medium text-foreground" : "text-foreground"}`} testID={props.testID}>
      {props.children}
    </Text>
  );
}

function ContextMeter(props: { c: ChatController }) {
  const progress = () => props.c.topicContextProgress();
  const meterTone = () => {
    const state = progress()?.meter?.state;
    return state === "over" ? "bg-danger" : state === "near" ? "bg-warn" : "bg-blue";
  };
  return (
    <If when={progress()}>
      {(p) => (
        <PropertyRow label={t("chat_topic_context_ratio_label")} title={p().title}>
          <View class="min-h-5 flex-row items-center gap-1">
            <Figure strong testID="chat-topic-context-ratio">
              {p().label}
            </Figure>
            <Button
              variant="plain"
              size="xxs"
              iconOnly
              icon="PhMagnifyingGlass"
              title={t("context_inspector_open")}
              onPress={() => props.c.openContextInspector()}
              testID="chat-topic-context-inspect"
            />
          </View>
          <If when={!p().unknownWindow}>
            <View
              role="progressbar"
              accessibilityLabel={t("chat_topic_context_ratio_label")}
              accessibilityValue={{ min: 0, max: 100, now: Math.round(p().fill * 100), text: p().label }}
              class="relative h-1 overflow-hidden rounded-[1px] bg-line-faint"
            >
              <If
                when={p().meter}
                else={<View class={`absolute bottom-0 left-0 top-0 ${meterTone()}`} style={{ width: `${p().fill * 100}%` }} />}
              >
                {(meter) => (
                  <>
                    <View class="absolute bottom-0 left-0 top-0 bg-blue-lighter" style={{ width: `${meter().cachedShare * 100}%` }} />
                    <View
                      class={`absolute bottom-0 top-0 ${meterTone()}`}
                      style={{ left: `${meter().cachedShare * 100}%`, width: `${meter().freshShare * 100}%` }}
                    />
                    <If when={meter().triggerShare !== null}>
                      <View class="absolute bottom-0 top-0 w-px bg-foreground" style={{ left: `${(meter().triggerShare ?? 0) * 100}%` }} />
                    </If>
                  </>
                )}
              </If>
            </View>
          </If>
        </PropertyRow>
      )}
    </If>
  );
}

function TopicTab(props: { c: ChatController }) {
  const c = props.c;
  return (
    <View class="gap-2 px-4 pb-4 pt-3" testID="chat-topic-panel">
      <If when={c.topicDeleteError() || c.topicRegenerateError() || c.topicCoderError?.()}>
        <ErrorNote text={c.topicDeleteError() || c.topicRegenerateError() || c.topicCoderError?.() || ""} />
      </If>
      <View class="min-h-8 flex-row items-center gap-2">
        <Text class="flex-1 text-(--text-15) font-semibold leading-(--leading-22) text-foreground line-clamp-2" role="header" testID="chat-topic-panel-title">
          {c.deskTitle()}
        </Text>
        <If when={c.topicRenameAvailable() || c.topicRegenerateAvailable()}>
          <View class="-mr-2 flex-row items-center">
            <If when={c.topicRenameAvailable()}>
              <Button
                variant="plain"
                size="xs"
                iconOnly
                icon="PhPencilSimple"
                title={t("chat_topic_rename_action")}
                disabled={c.topicRenameDisabled()}
                onPress={() => c.openTopicRename()}
                testID="chat-topic-rename"
              />
            </If>
            <If when={c.topicRegenerateAvailable()}>
              <Button
                variant="plain"
                size="xs"
                iconOnly
                icon="PhMagicWand"
                title={c.topicRegenerateLabel()}
                loading={c.topicRegenerating()}
                disabled={c.topicRegenerateDisabled()}
                onPress={() => void c.regenerateTopicName()}
                testID="chat-topic-regenerate"
              />
            </If>
            <If when={c.topicDeleteAvailable()}>
              <Button
                variant="ghost-danger"
                size="xs"
                iconOnly
                icon="PhTrash"
                title={t("chat_topic_delete_action")}
                loading={c.topicDeleting()}
                disabled={c.topicDeleteDisabled()}
                onPress={() => c.confirmDeleteTopic()}
                testID="chat-topic-delete"
              />
            </If>
          </View>
        </If>
      </View>
      <View class="border-t border-line-faint pt-1">
        <If when={c.topicTagsAvailable()}>
          <PropertyRow label={t("chat_topic_pin_label")}>
            <Toggle
              checked={c.selectedTopicPinned()}
              disabled={c.topicTagsSaving()}
              onChange={(pinned) => void c.setSelectedTopicPinned(pinned)}
              testID="chat-topic-pin"
            />
          </PropertyRow>
          <PropertyRow label={t("chat_topic_tags_label")}>
            <TopicTagsEditor
              tags={c.selectedTopicOrdinaryTags()}
              known={c.knownTags()}
              saving={c.topicTagsSaving()}
              disabled={c.topicTagsSaving()}
              onChange={(tags) => void c.saveSelectedTopicTags(tags)}
            />
            <If when={c.topicTagsError()}>
              <Text role="alert" class="text-xs text-(--text-xs) text-danger">
                {c.topicTagsError()}
              </Text>
            </If>
          </PropertyRow>
        </If>
        <If when={c.selectedTopicCoder?.()}>
          {(coder) => (
            <>
              <PropertyRow label={t("chat_topic_coder_label")} testID="chat-topic-coder">
                <View class="min-h-5 flex-row items-center gap-1.5">
                  <LogoMark src={coderMeta(coder().backend)?.logo} shape="circle" size={18} testID="chat-topic-coder-logo" />
                  <Text class="text-sm text-(--text-sm) leading-(--leading-20) text-foreground" testID="chat-topic-coder-name">
                    {coderMeta(coder().backend)?.title || coder().backend}
                  </Text>
                </View>
              </PropertyRow>
              <PropertyRow label={t("chat_topic_coder_session_label")} title={coder().sessionID || undefined} testID="chat-topic-coder-session">
                <View class="min-h-5 flex-row items-center gap-1">
                  <If
                    when={Boolean(coder().sessionID)}
                    else={
                      <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground" testID="chat-topic-coder-session-empty">
                        {t("chat_topic_coder_session_none")}
                      </Text>
                    }
                  >
                    <Text
                      class="min-w-0 flex-1 font-mono text-xs text-(--text-xs) leading-(--leading-20) text-foreground line-clamp-1"
                      testID="chat-topic-coder-session-id"
                    >
                      {coder().sessionID}
                    </Text>
                    <Button
                      variant="plain"
                      size="xxs"
                      iconOnly
                      icon="PhCopy"
                      title={t("action_copy")}
                      onPress={() => void copyText(coder().sessionID)}
                      testID="chat-topic-coder-session-copy"
                    />
                  </If>
                  <Button
                    variant="plain"
                    size="xxs"
                    iconOnly
                    icon="PhArrowClockwise"
                    title={t("chat_topic_coder_reset_action")}
                    loading={c.topicCoderSaving()}
                    disabled={c.topicCoderSaving() || c.composerRunning() || !coder().sessionID}
                    onPress={() => void c.resetSelectedTopicCoderSession()}
                    testID="chat-topic-coder-reset"
                  />
                </View>
              </PropertyRow>
              <PropertyRow label={t("chat_topic_coder_bypass_label")} testID="chat-topic-coder-bypass-row">
                <Toggle
                  checked={coder().bypassApprovals}
                  disabled={c.topicCoderSaving() || c.composerRunning()}
                  onChange={(next) => void c.setSelectedTopicCoderBypass(next)}
                  testID="chat-topic-coder-bypass"
                />
              </PropertyRow>
            </>
          )}
        </If>
        <ContextMeter c={c} />
        <Each of={c.topicPropertyRows()} key={(row) => row.key}>
          {(row) => (
            <PropertyRow label={row().label} title={row().title}>
              <Figure>{row().value}</Figure>
            </PropertyRow>
          )}
        </Each>
      </View>
    </View>
  );
}

function WorkspaceTab(props: { c: ChatController }) {
  const c = props.c;
  const selected = () => c.workspaceSelectedTreeEntry();
  return (
    <If
      when={c.workspaceReady()}
      else={
        <View class="gap-1 px-4 pb-4 pt-3">
          <Text class="text-(--text-15) font-semibold leading-(--leading-22) text-foreground">{t("chat_workspace_unavailable_title")}</Text>
          <If when={c.workspaceHintText()}>
            <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">{c.workspaceHintText()}</Text>
          </If>
        </View>
      }
    >
      <If
        when={c.workspaceDir()}
        else={
          <View class="gap-3 px-4 pb-4 pt-3">
            <If when={c.workspaceError()}>
              <ErrorNote text={c.workspaceError()} />
            </If>
            <View class="min-h-8 justify-center">
              <Text class="text-(--text-15) font-semibold leading-(--leading-22) text-foreground">{t("chat_workspace_empty_title")}</Text>
            </View>
            <If when={!c.selectedTopicIsCron() && !c.selectedTopicCoder()}>
              <Button
                variant="outlined"
                size="xs"
                icon="PhPlus"
                label={t("chat_workspace_action_attach")}
                disabled={c.workspaceAttachDisabled()}
                onPress={() => c.openWorkspaceBrowser()}
                testID="chat-workspace-attach"
              />
            </If>
          </View>
        }
      >
        <View class="flex-1">
          <View class="flex-row items-start gap-2 px-4 pb-2 pt-3">
            <View class="min-w-0 flex-1 gap-1">
              <Kicker>{t("chat_workspace_label")}</Kicker>
              {/* One line: the host's home as `~`, the middle cut when the panel is too narrow. The
                  tooltip, screen readers and every action keep the raw path. */}
              <WorkspacePathLine
                path={c.workspaceDirDisplay().text}
                leafStart={c.workspaceDirDisplay().leafStart}
                textClass="font-mono text-xs text-(--text-xs) leading-(--leading-20)"
                accessibilityLabel={c.workspaceDir()}
                tooltip={<Tip text={c.workspaceDir()} />}
                testID="chat-workspace-path"
              />
              <If when={c.workspaceHintText()}>
                <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">{c.workspaceHintText()}</Text>
              </If>
            </View>
            <If when={!c.selectedTopicIsCron() && !c.selectedTopicCoder()}>
              <View class="-mr-2 flex-row items-center">
                <Button
                  variant="plain"
                  size="xs"
                  iconOnly
                  icon="PhPlus"
                  title={t("chat_workspace_action_attach")}
                  disabled={c.workspaceAttachDisabled()}
                  onPress={() => c.openWorkspaceBrowser()}
                />
                <If when={c.workspaceSource() === "attachment"}>
                  <Button
                    variant="plain"
                    size="xs"
                    iconOnly
                    icon="PhTrash"
                    title={t("chat_workspace_action_detach")}
                    disabled={c.workspaceDetachDisabled()}
                    loading={c.workspaceSaving()}
                    onPress={() => void c.detachWorkspace()}
                    testID="chat-workspace-detach"
                  />
                </If>
              </View>
            </If>
          </View>
          <View class="gap-2 px-4">
            <If when={c.workspaceError()}>
              <ErrorNote text={c.workspaceError()} />
            </If>
            <If when={c.workspaceTreeError()}>
              <ErrorNote text={c.workspaceTreeError()} />
            </If>
          </View>
          <If
            when={c.workspaceTreeRows().length > 0}
            else={
              <Text class="px-4 py-2 text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">
                {c.workspaceTreeLoading() ? t("chat_workspace_tree_loading") : t("chat_workspace_tree_empty")}
              </Text>
            }
          >
            <List each={c.workspaceTreeRows()} keyExtractor={(row: any) => `workspace:${row.key}`} estimatedItemSize={28} class="flex-1" testID="chat-workspace-tree">
              {(row) => (
                <TipButton
                  selected={String(row().entry?.path || "") === String(selected()?.path || "")}
                  onPress={() => void c.selectWorkspaceTreeNode(row())}
                  accessibilityLabel={row().entry?.name}
                  tooltip={<Tip text={row().entry?.path} />}
                  class={`mx-2 min-h-8 flex-row items-center gap-2 ${CONTROL_CORNERS} pr-2 hover:bg-hover-soft selected:bg-selection`}
                  style={{ paddingLeft: 8 + row().depth * 14 }}
                >
                  <Image class="overflow-hidden" src={workspaceTreeIcon(row().entry, row().expanded)} accessibilityElementsHidden style={{ width: 16, height: 16 }} />
                  <Text class="flex-1 text-sm text-(--text-sm) leading-(--leading-20) text-foreground line-clamp-1">{row().entry?.name}</Text>
                </TipButton>
              )}
            </List>
          </If>
          <If when={selected()}>
            {(entry) => (
              <View class="border-t border-line-faint px-4 pb-3 pt-2" testID="chat-workspace-selection">
                <View class="min-h-8 flex-row items-center gap-2">
                  <Text class="flex-1 text-(--text-15) font-semibold leading-(--leading-22) text-foreground line-clamp-1">{entry().name}</Text>
                  <Kicker>{entry().is_dir ? t("chat_workspace_kind_dir") : t("chat_workspace_kind_file")}</Kicker>
                </View>
                <PropertyRow label={t("audit_size")}>
                  <Figure>{formatBytes(entry().size_bytes)}</Figure>
                </PropertyRow>
                <View class="min-h-9 flex-row items-center gap-3">
                  <Text class="w-(--col-88) text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">{t("audit_action")}</Text>
                  <View class="-ml-2 flex-row items-center">
                    <If when={!c.selectedTopicIsCron()}>
                      <Button
                        variant="plain"
                        size="xs"
                        iconOnly
                        icon="PhPlus"
                        title={t("chat_workspace_action_insert")}
                        disabled={c.composerDisabled()}
                        onPress={() => c.addWorkspaceSelectionToComposer()}
                        testID="chat-workspace-insert"
                      />
                    </If>
                    <Button
                      variant="plain"
                      size="xs"
                      iconOnly
                      icon="PhArrowSquareOut"
                      title={t("chat_workspace_action_open")}
                      loading={c.workspaceOpening()}
                      onPress={() => void c.openWorkspaceSelection()}
                    />
                    <Button
                      variant="plain"
                      size="xs"
                      iconOnly
                      icon="PhCloudArrowDown"
                      title={t("chat_workspace_action_download")}
                      disabled={entry().is_dir}
                      loading={c.workspaceDownloading()}
                      onPress={() => void c.downloadWorkspaceSelection()}
                      testID="chat-workspace-download"
                    />
                  </View>
                </View>
              </View>
            )}
          </If>
        </View>
      </If>
    </If>
  );
}

/** A tab of the panel, as `ChatController.workspacePanelTabs` lists them. */
export interface WorkspacePanelTab {
  id: string;
  label: string;
  icon?: IconName;
  renderIcon?: HeadTab["renderIcon"];
  /** No tint or fill on the tab's circle (`HeadTab.ringOnly`): a Canvas tab, filled by its plugin's logo, which tells the selected tab itself. */
  ringOnly?: HeadTab["ringOnly"];
}

/** A Canvas tab's logo: what the tab's 38pt circle leaves inside its 2pt ring. */
export const CANVAS_TAB_LOGO_SIZE = 34;

/**
 * How a Canvas tab's logo tells the selected tab: the selected one in its own colours, the others
 * gray and faded (the image and the fallback glyph alike). Nothing else marks the selected tab.
 */
export function canvasTabLogoStyle(selected: boolean): { filter: string | undefined; opacity: number } {
  return selected ? { filter: undefined, opacity: 1 } : { filter: "grayscale(1)", opacity: 0.6 };
}

/** The tab row beside the conversation: as tall as a page's head, its 44pt circles 6pt down, centred on the toolbar pill's buttons' line (28pt down). */
const PANEL_TABS_HEIGHT = 57;
const PANEL_TABS_TOP = 6;
/**
 * Where the first tab's 44pt circle starts: in a wide window 2pt in, its glyph on the panel's 16pt
 * gutter; on a phone on that gutter itself, its left edge in line with the text below.
 */
const PANEL_TABS_LEFT = { wide: 12, phone: 16 };

/**
 * The panel's tab row: the shared head tabs (components/shared/HeadTabs.tsx) at their own size
 * (44pt round icon buttons), the current one a blue icon on a blue tint; their names are their
 * tooltips.
 *
 * - Beside the conversation (wide windows) the circles are centred on the pill's line (the pill is at the
 *   page's top right corner, over this row's end: `trailing` keeps its room), the first icon's
 *   glyph on the panel's 16pt gutter.
 * - In the phone's sheet (`phone`) the row is as tall as a page's bar (57pt), the tabs in its
 *   middle, the first one's circle starting on the panel's 16pt gutter, as the text below does, each
 *   a 44pt press target.
 *
 * The row ends in a hairline that dips, in blue, under the current tab and glides to the other
 * one when it changes (`HeadTabsRule`), as the Contacts and Jobs heads' tabs have.
 */
export function WorkspacePanelTabs(props: {
  tabs: WorkspacePanelTab[];
  value: string;
  onChange: (id: string) => void;
  phone?: boolean;
  trailing?: any;
  /** What the current tab is called, written after the tabs when their icons do not tell them apart. */
  title?: string;
  /** The tabs' test name (`chat-workspace-tab` unless given). */
  name?: string;
  /** The commands of a tab's menu (a right click on it, a long press on a touch screen); none without it. */
  menu?: (id: string) => MenuEntry[];
  /** Hears where the tabs lie (tests): `tab-<id>` (its press target), `tab-<id>-box` (its circle), `tab-<id>-icon`. */
  onPartLayout?: PartLayoutListener;
}) {
  const left = () => (props.phone ? PANEL_TABS_LEFT.phone : PANEL_TABS_LEFT.wide);
  const step = () => (props.phone ? HEAD_TAB_TOUCH : HEAD_TAB_SIZE);
  // The tab whose menu is open, "" for none; the menu hangs from under that tab.
  const menuFor = signal("");
  const menuItems = () => (menuFor() && props.menu ? props.menu(menuFor()) : []);
  const menuLeft = () => left() + Math.max(0, props.tabs.findIndex((tab) => tab.id === menuFor())) * step();
  // The x of the current tab's centre along the row, for the hairline's dip; none for no tab.
  const sagCenter = () => {
    const index = props.tabs.findIndex((tab) => tab.id === props.value);
    return index < 0 ? null : left() + index * step() + step() / 2;
  };
  return (
    <View
      // Over what follows it: the dip hangs below the row's edge.
      class={`relative z-10 ${props.phone ? "flex-row items-center pr-4" : "flex-row items-start pr-3"}`}
      style={props.phone ? { height: CHROME_BAR_HEIGHT, paddingLeft: left() } : { height: PANEL_TABS_HEIGHT, paddingTop: PANEL_TABS_TOP, paddingLeft: left() }}
      testID="chat-workspace-tabs"
    >
      <HeadTabs
        tabs={props.tabs.map((tab) => ({ id: tab.id, label: tab.label, icon: tab.icon ?? "PhInfo", renderIcon: tab.renderIcon, ringOnly: tab.ringOnly }))}
        value={props.value}
        onChange={(id) => props.onChange(id)}
        mobile={props.phone}
        name={props.name ?? "chat-workspace-tab"}
        onPartLayout={props.onPartLayout}
        onMenu={props.menu ? (id) => menuFor.set(id) : undefined}
        menuOf={menuFor()}
      />
      <If when={props.menu}>
        {/* The menu's anchor: nothing to see or press, under the tab the menu is of. */}
        <View class="absolute" style={{ left: menuLeft(), top: (props.phone ? CHROME_BAR_HEIGHT : PANEL_TABS_HEIGHT) - 4, pointerEvents: menuFor() ? "auto" : "none" }}>
          <DropdownMenu
            trigger={<View style={{ width: step(), height: 1 }} />}
            items={menuItems()}
            open={menuFor() !== ""}
            onOpenChange={(open) => {
              if (!open) menuFor.set("");
            }}
            align="start"
            label={props.tabs.find((tab) => tab.id === menuFor())?.label}
            testID={`${props.name ?? "chat-workspace-tab"}-menu`}
          />
        </View>
      </If>
      <If when={props.title} else={<View class="flex-1" />}>
        <View class="min-w-0 flex-1 justify-center pl-1.5" style={{ height: HEAD_TAB_SIZE }}>
          <Text class="text-sm text-(--text-sm) font-medium text-foreground line-clamp-1" testID="chat-canvas-title">
            {props.title}
          </Text>
        </View>
      </If>
      {props.trailing}
      <HeadTabsRule center={sagCenter} color={String(token("line-soft"))} testID="chat-workspace-tabs-rule" />
    </View>
  );
}

/**
 * The panel on phones: a sheet from the right over a scrim. Like the dialogs, it is a layer
 * over the whole surface, outside the app's frame, so on Android and iOS it runs under the status
 * bar (and the navigation bar) unless it keeps out from under them itself: its paper reaches the
 * edges and its padding takes the bars' insets (lib/shell.ts `rightSheetPopupStyle`), once.
 * Elsewhere there are none. What is put in it stands on that paper and has no ground of its own,
 * which would end below the status bar. The detail panel (ActivityDetailPanel) shares it, `wide`: as wide as a phone, up to
 * the same 448pt, so output and reasoning get the whole screen; the close in its head and Back
 * take it away (there is no scrim beside it on a phone to press).
 */
export function WorkspaceSheet(props: { open: boolean; onClose: () => void; wide?: boolean; children?: any }) {
  holdEscape(() => props.open);
  const overlayId = trackOverlayLayer(() => props.open);
  return (
    <Sheet
      open={props.open}
      side="right"
      onOpenChange={({ open }) => {
        // A dialog opened from the sheet (Rename) is a modal above it, which Back and Escape reach
        // first (DialogLayer): this is the sheet's own close.
        if (!open) props.onClose();
      }}
      backdropClass="bg-scrim"
      popupClass={props.wide ? "h-full w-full bg-card" : "h-full w-[88%] max-w-md border-l border-line bg-card"}
      popupStyle={rightSheetPopupStyle()}
    >
      <OverlayLayerProvider layerId={overlayId}>{props.children}</OverlayLayerProvider>
    </Sheet>
  );
}

/**
 * The panel's body: its tabs, then the topic or the workspace. `trailing` sits in the tab row;
 * `phone` lays the row out for the sheet (`WorkspacePanelTabs`).
 */
export function WorkspacePanel(props: { c: ChatController; trailing?: any; phone?: boolean; class?: string }) {
  const c = props.c;
  return (
    <View class={props.class ?? ""} accessibilityLabel={t("chat_workspace_label")} testID="chat-workspace-panel">
      <WorkspacePanelTabs
        tabs={c.workspacePanelTabs()}
        value={c.workspaceSidebarTabID()}
        onChange={(id) => c.onWorkspaceTabChange(id)}
        phone={props.phone}
        trailing={props.trailing}
      />
      <If when={c.workspaceSidebarTabID() === WORKSPACE_TAB_ID} else={<If when={c.workspaceSidebarTabID() === TOPIC_TAB_ID}>
            <Scroll class="flex-1">
              <TopicTab c={c} />
            </Scroll>
          </If>}>
        <WorkspaceTab c={c} />
      </If>
    </View>
  );
}

/**
 * The canvas sidebar's body: a tab for each plugin whose canvas the conversation used, then the
 * page of the current one, whose actions' tasks run in the conversation.
 */
export function CanvasPanel(props: { c: ChatController; trailing?: any; phone?: boolean; class?: string }) {
  const c = props.c;
  const listeners = new Set<() => void>();
  effect(() => {
    rawTopicActivity();
    topicsEndpointRef();
    c.submitEndpointRef();
    c.topics();
    untracked(() => {
      for (const notify of listeners) notify();
    });
  });
  const readStatus = (session: string): CanvasSessionStatus | "" => {
    const id = topicFromCanvasSession(session);
    if (!id || untracked(() => c.submitEndpointRef()) !== untracked(topicsEndpointRef)) return "";
    const listed = untracked(() => c.topics()).some((topic) => String(topic?.id || "").trim() === id);
    return canvasTopicSessionStatus(untracked(rawTopicActivity).get(id), listed);
  };
  const sessions: CanvasSessionHost = {
    status: readStatus,
    sessionOf: (topicId) => (topicId ? `console:${topicId}` : ""),
    onWatch: (watched) => {
      if (watched.some((key) => topicFromCanvasSession(key) && !readStatus(key))) void refreshTopicActivity();
    },
    subscribe: (notify) => {
      listeners.add(notify);
      return () => void listeners.delete(notify);
    },
    open: (session) => {
      const id = topicFromCanvasSession(session);
      if (!id) return;
      if (!c.topics().some((topic) => String(topic?.id || "").trim() === id) && !rawTopicActivity().has(id)) return;
      const activePlugin = c.canvas.plugin();
      c.selectTopic(id, { acknowledgeOpen: true });
      // The page asked for that conversation to be seen: it opens beside it, not over it.
      if (activePlugin && !c.mobileMode()) c.canvas.open(activePlugin, false, { expand: false });
    },
  };
  const framed = () => !props.phone && !c.desktopCanvasMaximized();
  const reloadSeq = signal(0);
  return (
    <View class={props.class ?? ""} accessibilityLabel={t("chat_canvas_label")} testID="chat-canvas-panel">
      <WorkspacePanelTabs
        tabs={c.canvas.plugins().map((plugin) => ({
          id: plugin.name,
          label: plugin.title,
          icon: "PhPuzzlePiece" as const,
          // The logo fills the tab's circle: a 34pt disc inside the 38pt circle's 2pt ring (drawn
          // under the pointer, pressed and under the keyboard only). The selected tab's logo keeps
          // its colours and the others are gray and faded. Without a logo, and until one decodes,
          // the same disc with a glyph, quieted the same way.
          ringOnly: true,
          renderIcon: ({ selected, onLayout }) => (
            <PluginLogo
              endpointRef={c.submitEndpointRef()}
              name={plugin.name}
              logoHash={plugin.logoHash}
              shape="circle"
              size={CANVAS_TAB_LOGO_SIZE}
              onLayout={onLayout}
              style={canvasTabLogoStyle(selected())}
              testID={`chat-canvas-tab-logo-${plugin.name}`}
              fallback={<Icon name="PhPuzzlePiece" size={BAR_ICON_SIZE} color="logo-foreground" />}
            />
          ),
        }))}
        value={c.canvas.plugin()}
        onChange={(id) => c.canvas.choose(id)}
        phone={props.phone}
        trailing={
          <View class="flex-row items-center" style={props.phone ? undefined : { height: HEAD_TAB_SIZE }}>
            <If
              when={props.phone}
              else={
                <View class="pr-2">
                  <ToolbarPill>
                    <ToolbarPillToggle
                      icon={c.canvasMaximized() ? "PhSidebarSimple" : "PhCornersOut"}
                      label={t(c.canvasMaximized() ? "chat_canvas_restore" : "chat_canvas_maximize")}
                      selected={c.canvasMaximized()}
                      onPress={() => c.toggleCanvasMaximized()}
                      testID="chat-canvas-maximize"
                    />
                  </ToolbarPill>
                </View>
              }
            >
              <ToolbarPill>
                <ToolbarPillButton
                  icon="PhX"
                  plain
                  label={t("chat_canvas_close", { name: c.canvas.title() })}
                  onPress={() => c.shutCanvasSidebar()}
                  testID="chat-canvas-close"
                />
              </ToolbarPill>
            </If>
            {untracked(() => props.trailing)}
          </View>
        }
        title={c.canvas.title()}
        name="chat-canvas-tab"
        menu={(id) => [
          {
            id: "reload",
            label: t("chat_canvas_reload"),
            icon: "PhArrowClockwise",
            onSelect: () => {
              if (c.canvas.plugin() !== id) c.canvas.choose(id);
              else reloadSeq.update((n) => n + 1);
            },
          },
          { id: "unload", label: t("chat_canvas_unload"), icon: "PhX", onSelect: () => c.canvas.unload(id) },
        ]}
      />
      {/* Beside the conversation a hairline frame sets the page apart; on phone or when expanded it runs flush. */}
      <PluginCanvasView
        endpointRef={c.submitEndpointRef()}
        plugin={c.canvas.plugin()}
        topicId={c.workspaceTopicID()}
        inChat
        workspaceKey={`${c.workspaceSource()}\n${c.workspaceDir()}`}
        workspaceSaving={c.workspaceSaving()}
        onTaskStarted={(_taskId, startedTopic) => {
          c.showCanvasTask(startedTopic);
          void refreshTopicActivity();
        }}
        sessions={sessions}
        voice={c.canvasVoice}
        reloadSeq={reloadSeq()}
        class={framed() ? `m-3 flex-1 overflow-hidden ${WEB_SAFE_CARD_CORNERS} border border-line-soft` : "flex-1 overflow-hidden"}
      />
    </View>
  );
}
