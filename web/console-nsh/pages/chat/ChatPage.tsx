// Chat: the agent's topics, the open conversation and its composer, the topic and workspace panel at
// its right (web/console/src/views/ChatView.js); a reply's plan, progress, reasoning or worker opens
// in the frame's workbench, docked under the window (components/frame/Workbench.tsx). On phones (≤ 980 points) the topic list and the
// conversation are separate views, and the workspace panel is the right sheet. The behaviour is in
// chatController.
import { computed, createAnimatedValue, effect, keyboardFrame, LayoutAnimation, type ListRef, reduceMotion, signal, Text, token, untracked, View } from "nsh";
import { BackButton, BAR_ICON_SIZE, CIRCLE_BUTTON_ON_FILL, circleButtonClass, Fab, holdEscape, Icon, Kicker, MessageDialog, Page, PageBar, Tip, TipButton } from "../../components/ui";
import { ChatModeMenu } from "../../components/chat/ChatModeMenu";
import { ToolbarPill, ToolbarPillToggle, toolbarPillWidth } from "../../components/shared/ToolbarPill";
import { MOTION_EASE, MOTION_NORMAL, MOTION_PAGE, MOTION_SLOW, motionMs } from "../../components/motion/tokens";
import { ChatComposer, type ComposerHandle } from "../../components/chat/ChatComposer";
import { editQuoteLine } from "../../lib/core/chat-message-edit.js";
import { ChatHistoryList, chatGutter } from "../../components/chat/ChatHistoryList";
import { createHistoryJump, type HistoryJump } from "../../components/chat/historyJump";
import { JumpToLatest } from "../../components/chat/JumpToLatest";
import { COMPOSER_RADIUS } from "../../components/chat/composerField";
import { barRoom } from "../../components/frame/glassBar";
import { ISLAND_IMAGE, PhoneBarIsland, phoneBarRoom } from "../../components/frame/phoneBar";
import { WorkerProfileImage } from "../../components/chat/ChatWorkerRoster";
import { barBelow, MobileBarSpacer, mobileFootRoom } from "../../components/frame/mobileBar";
import { glassEnabled } from "../../lib/glass";
import { ChatLoadError } from "../../components/chat/ChatLoadError";
import { TodoJobBar } from "../../components/chat/TodoJobBar";
import { t } from "../../components/chat/i18n";
import { RawJsonDialog } from "../../components/shared/RawJsonDialog";
import { LogoMark } from "../../components/shared/LogoMark";
import { WorkspaceDirPickerDialog } from "../../components/shared/WorkspaceDirPickerDialog";
import { onSystemBack, SystemBackScope } from "../../lib/systemBack";
import { dropHiddenFocus } from "../../lib/platform";
import { ChatSoloSourceDialog } from "../../components/chat/ChatSoloSourceDialog";
import { markNoticeFoot } from "../../lib/noticeFoot";
import { scrollAreaKey } from "../../lib/scrollMemory";
import { markMobileDetail, markMobileNavPeek, mobileBottomNavVisible } from "../../lib/shell";
import { provideShortcut } from "../../lib/shortcuts";
import { createChatController, type ChatController } from "./chatController";
import { createAfterSheet } from "./afterSheet";
import { heldView, type Held } from "./heldView";
import { FilePreviewDialog } from "./FilePreviewDialog";
import { PasteIntentDialog } from "../../components/chat/PasteIntentDialog";
import { TopicRenameDialog } from "./TopicRenameDialog";
import { TopicSidebar } from "./TopicSidebar";
import { SoloDashboard } from "../solo/SoloDashboard";
import { createPaneStack } from "../../components/motion/PaneStack";
import { ActivityDetailPanel } from "./ActivityDetailPanel";
import { CanvasPanel, WorkspacePanel, WorkspaceSheet } from "./WorkspacePanel";
import { CanvasPaneResizer, canvasPaneWidth } from "./canvasPaneWidth";
import { TopicPluginsDialog } from "./TopicPluginsDialog";
import { useWorkbench } from "../../components/frame/Workbench";
import { CARD_CORNERS } from "../../components/corners";

/**
 * The room under a conversation with no bottom navigation at its foot (a phone's open topic, a wide
 * window): the home indicator's, while the keyboard is down (the frame stands on it then). None where
 * something else takes it: Android's frame or page column (lib/systemInsets.ts), a phone's open
 * workbench.
 */
const bareFootRoom = () => (keyboardFrame().height > 0 ? 0 : barBelow());

/** `read` while the page is the one shown; on its way out, what it was then. */
function heldOnWayOut<T>(read: () => T): () => T {
  const shown = SystemBackScope();
  // The parameter and result are typed: with a generic T, nsh 0.10's async overloads of `computed`
  // would otherwise be tried for it.
  return computed<T>((before: T | undefined): T => (shown && !shown() && before !== undefined ? before : read()));
}

/**
 * A conversation's place in the page (ChatPage's panes 1 and 2) as its parts read it: the
 * controller while the conversation shown is here; once the other place has it, what it was then
 * (heldView.ts), so the pane going out keeps its topic, its messages and its draft, and does nothing.
 */
interface Conversation {
  c: ChatController;
  held: <T>(read: () => T) => () => T;
  /** The list and the composer mounted here: the controller's while this place is the one shown. */
  setList: (list: ListRef, beforeScroll: () => void) => void;
  setComposer: (handle: ComposerHandle) => void;
}

function Composer(props: { conversation: Conversation; landing?: boolean; onFootRoom?: (height: number) => void }) {
  const c = props.conversation.c;
  const afterMenuGone = createAfterSheet();
  function manageWorkspaces(menu: { sheet: boolean }) {
    const endpointRef = untracked(c.submitEndpointRef);
    const go = () => {
      // Not for a conversation, or an agent, chosen meanwhile.
      if (untracked(c.soloConversation) && untracked(c.submitEndpointRef) === endpointRef) c.openSoloWorkspaces();
    };
    if (menu.sheet) afterMenuGone(go);
    else go();
  }
  function openPlugins(menu: { sheet: boolean }) {
    if (menu.sheet) afterMenuGone(() => c.openTopicPlugins());
    else c.openTopicPlugins();
  }
  return (
    <ChatComposer
      testID="chat-composer"
      value={c.taskInput()}
      onChange={(value) => c.setTaskInput(value)}
      landing={props.landing}
      onFootRoom={(height) => props.onFootRoom?.(height)}
      disabled={c.composerDisabled()}
      placeholder={c.composerPlaceholder()}
      sendDisabled={c.sendDisabled()}
      sending={c.sending()}
      running={c.composerRunning()}
      attachActive={c.composerAttachActive()}
      attachDisabled={c.composerAddDisabled()}
      addLabel={t("chat_composer_add")}
      attachLabel={t("chat_composer_add_workspace")}
      // Solo starts its work in the workspaces it knows, so its menu leads to them instead.
      manageLabel={t("chat_composer_manage_workspaces")}
      onManage={c.soloConversation() ? manageWorkspaces : undefined}
      // The agent's plugins that have a page, to load in this conversation.
      pluginsLabel={t("settings_plugins_title")}
      onPlugins={c.topicPluginsAvailable() ? openPlugins : undefined}
      uploadLabel={t("chat_composer_upload_files")}
      // An edit sends text alone: the draft's files wait with the draft (chatController's MessageEdit).
      uploading={!c.messageEdit() && c.composerUploading()}
      fileItems={c.messageEdit() ? [] : c.composerFiles()}
      fileLabels={{
        files: t("chat_composer_files"),
        preview: t("chat_composer_file_preview"),
        remove: t("chat_composer_file_remove"),
        uploading: t("chat_composer_file_uploading"),
        failed: t("chat_composer_upload_failed"),
        retry: t("chat_composer_file_retry"),
      }}
      sendLabel={c.composerActionLabel()}
      inputHistory={c.composerInputHistory()}
      commands={c.composerCommands()}
      skills={c.directCoderActive() ? [] : c.composerSkills()}
      skillsLoading={!c.directCoderActive() && c.composerSkillsLoading()}
      skillsError={c.directCoderActive() ? "" : c.composerSkillsError()}
      suggestionLabels={{
        commands: t("chat_composer_suggestions_commands"),
        skills: t("chat_composer_suggestions_skills"),
        loading: t("chat_composer_suggestions_loading"),
        empty: t("chat_composer_suggestions_empty"),
      }}
      llmProfileItems={c.composerLLMProfileItems()}
      llmProfileValue={c.composerLLMProfile()}
      llmProfileLabel={t("chat_llm_profile_label")}
      onLLMProfileChange={(value) => c.setLLMProfile(value)}
      profileBadge={c.composerProfileBadge()}
      editQuote={c.messageEdit()?.text}
      editLabels={{
        title: t("chat_message_edit_title"),
        cancel: t("chat_message_edit_cancel"),
        quote: t("chat_message_edit_quote", { text: editQuoteLine(c.messageEdit()?.text) }),
      }}
      onEditCancel={() => c.cancelMessageEdit()}
      stop={{ target: () => c.stopTarget(), run: (target) => void c.stopTask(target) }}
      voiceAvailable={c.voice.available()}
      voiceState={c.voice.state()}
      voiceLabel={
        c.voice.unsupported()
          ? t(`chat_composer_voice_${c.voice.unsupported()}_label`)
          : c.voice.state() === "recording"
            ? t("chat_composer_voice_stop")
            : t("chat_composer_voice")
      }
      voiceFirst={c.voiceFirst()}
      speakLabels={{
        idle: t("chat_composer_speak"),
        stop: t("chat_composer_voice_stop"),
        stopShort: t("chat_composer_speak_stop_short"),
        keyboard: t("chat_composer_type_instead"),
      }}
      draftScope={`${c.composerDraftScope().endpointRef}\n${c.composerDraftScope().topicID}`}
      talkAvailable={c.directCoderActive() ? false : c.talk.available()}
      talkState={c.talk.state()}
      talkLevel={c.talk.level()}
      talkLabels={{
        start: t("chat_talk_start"),
        end: t("chat_talk_end"),
        status: {
          starting: t("chat_talk_starting"),
          listening: t("chat_talk_listening"),
          hearing: t("chat_talk_hearing"),
          transcribing: t("chat_talk_transcribing"),
          thinking: t("chat_talk_thinking"),
          speaking: t("chat_talk_speaking"),
        },
      }}
      voiceElapsed={c.voice.elapsed()}
      voicePreview={c.voice.preview()}
      voicePreviewEnabled={c.voice.previewable ? c.voice.previewEnabled() : null}
      voiceLabels={{
        recording: t("chat_composer_voice_recording"),
        transcribing: t("chat_composer_voice_transcribing"),
        discard: t("chat_composer_voice_discard"),
        previewOn: t("chat_composer_voice_preview_on"),
        previewOff: t("chat_composer_voice_preview_off"),
      }}
      onSubmit={(options) => void c.submitTask(options)}
      onAttach={c.selectedTopicCoder() ? undefined : () => c.openWorkspaceBrowser({ pending: true })}
      onUpload={() => void c.openComposerFilePicker()}
      onUploadFrom={(source) => void c.openComposerFilePicker(source)}
      uploadSourceLabels={{
        title: t("chat_composer_upload_files"),
        gallery: t("chat_composer_upload_gallery"),
        galleryHint: t("chat_composer_upload_gallery_hint"),
        files: t("chat_composer_upload_file"),
        filesHint: t("chat_composer_upload_file_hint"),
      }}
      // Pasted files, images, directories and paths (components/chat/filePaste.ts): checked, then
      // attached as picked files are, or the workspace; the desktop app's path as text is asked about.
      onPasteContent={(content, insertion) => void c.pasteOnComposer(content, insertion)}
      holdPasteText={c.composerPasteHeld}
      // Drops from the file manager, on the desktop app only (components/chat/fileDrop.ts).
      onDropFiles={c.composerFileDropEnabled ? (uris) => void c.dropOnComposer(uris) : undefined}
      dropLabel={t("chat_composer_drop_hint")}
      // The workspace chosen for the next message; an edit sends text alone, as with the files.
      workspaceItem={
        !c.messageEdit() && c.pendingWorkspaceDir()
          ? { path: c.pendingWorkspaceDisplay(), label: t("chat_composer_workspace_pending"), removeLabel: t("chat_composer_workspace_remove") }
          : null
      }
      onRemoveWorkspace={() => c.removePendingWorkspace()}
      onRetryFile={(item) => c.retryComposerFile(item)}
      onTalk={() => c.talk.toggle()}
      onVoice={() => c.voice.toggle()}
      onVoiceCancel={() => c.voice.cancel()}
      onVoicePreviewToggle={() => c.voice.togglePreview()}
      onPreviewFile={(item) => c.previewComposerFile(item)}
      onRemoveFile={(item) => c.removeComposerFile(item)}
      onRequestCommands={() => void c.ensureComposerCommandsLoaded()}
      onRequestSkills={() => void c.ensureComposerSkillsLoaded()}
      onReady={(handle) => props.conversation.setComposer(handle)}
    />
  );
}

// The panel toggle: a 38pt square with a 14pt icon, on the header line at the top right, in the
// same place whether the panel is shut (over the conversation) or open (at the end of the panel's
// tab row). Open, a blue icon on a blue tint. The drawn sidebar is mirrored: the panel opens on the
// right.
function WorkspaceToggle(props: { c: ChatController; bare?: boolean; pill?: boolean; /** No tooltip (a phone's bar). */ plain?: boolean }) {
  const open = () => props.c.workspaceSidebarOpen();
  // In the toolbar pill it is one of the pill's toggles.
  if (props.pill) {
    return (
      <ToolbarPillToggle
        icon="PhSidebarSimple"
        mirrored
        plain={props.plain}
        label={props.c.workspaceSidebarToggleLabel()}
        selected={open()}
        onPress={() => props.c.toggleWorkspaceSidebar()}
        testID="chat-workspace-toggle"
      />
    );
  }
  return (
    <TipButton
      selected={open()}
      accessibilityLabel={props.c.workspaceSidebarToggleLabel()}
      tooltip={<Tip text={props.c.workspaceSidebarToggleLabel()} />}
      onPress={() => props.c.toggleWorkspaceSidebar()}
      testID="chat-workspace-toggle"
      class={`${circleButtonClass({ size: props.bare ? "md" : "lg" })} selected:${CIRCLE_BUTTON_ON_FILL}`}
    >
      <View style={{ scale: [-1, 1] }}>
        <Icon name="PhSidebarSimple" size={BAR_ICON_SIZE} color={open() ? "blue" : "subtle"} />
      </View>
    </TipButton>
  );
}

/** How wide the chat page's toolbar pill is with `count` toggles. */
export const chatToolbarWidth = toolbarPillWidth;

// Solo's dashboard toggle, in the toolbar pill before the panel toggle. It shows and hides the
// dashboard at the right of Solo's own conversation; at the left of a topic the dashboard always
// stands and the pill has no toggle for it.
function SoloDashboardToggle(props: { c: ChatController }) {
  return (
    <ToolbarPillToggle
      icon="PhSquaresFour"
      label={props.c.soloDashboardToggleLabel()}
      selected={props.c.soloDashboardOpen()}
      onPress={() => props.c.toggleSoloDashboard()}
      testID="chat-solo-dashboard-toggle"
    />
  );
}

/** The detail panel of the reply entry the page has open, in the workbench (kept while it goes out). */
function DetailPanel(props: { c: ChatController; phone?: boolean; class?: string }) {
  const c = props.c;
  const shown = () => c.workbenchDetail();
  const item = () => c.workbenchDetailItem();
  return (
    <If when={shown()}>
      {(detail) => (
        <ActivityDetailPanel
          detail={detail()}
          item={item()}
          context={c.activityDetailContextOf(item())}
          endpointRef={c.submitEndpointRef()}
          topicID={c.selectedTopicID()}
          previews={c.rowContext.previews}
          phone={props.phone}
          dark
          agentName={c.activeAgentName()}
          // Not while it slides out (nothing is open to close).
          escape={!c.pageDialogOpen() && c.activityDetail() !== null}
          class={props.class}
          onClose={() => c.closeActivityDetail()}
          onSelectKind={(kind) => c.selectActivityDetailKind(kind)}
          onProcessesEnded={(byStop) => c.closeEndedProcesses(detail(), byStop)}
          onWorkerMessage={(workerID, text) => c.sendWorkerMessage(item(), workerID, text)}
          onSendToParent={(text) => c.sendToMainAgent(text)}
        />
      )}
    </If>
  );
}

function History(props: { conversation: Conversation; topInset: number; endInset: number; jump: HistoryJump }) {
  const c = props.conversation.c;
  // Where the conversation was left scrolled up, across visits of the page.
  const memoryKey = scrollAreaKey(3, "history");
  return (
    <ChatHistoryList
      items={c.chatHistoryItems()}
      loading={c.historySwitching()}
      loadingText={t("chat_history_loading")}
      emptyText={t("chat_empty")}
      hasOlder={Boolean(c.historyNextCursor())}
      loadingOlder={c.historyLoadingOlder()}
      olderLabel={t("chat_history_load_older")}
      olderLoadingLabel={t("chat_history_loading_older")}
      onLoadOlder={() => void c.loadOlderHistory()}
      ctx={c.rowContext}
      onListRef={(list) => props.conversation.setList(list, () => props.jump.programmatic())}
      jump={props.jump}
      memoryKey={memoryKey}
      onScrollFromEnd={(distance, viewport) => c.setHistoryScroll(distance, viewport)}
      // The same room at the top whether the panel is open or not, so opening it never moves the
      // conversation down or up.
      topInset={props.topInset}
      endInset={props.endInset}
    />
  );
}

/** The conversation (or the topic list) failed to load: the panel in its place, or the strip over the composer. */
function LoadError(props: { c: ChatController; compact?: boolean; testID: string }) {
  const c = props.c;
  return (
    <ChatLoadError
      compact={props.compact}
      title={c.chatLoadErrorTitle()}
      message={c.chatLoadErrorMessage()}
      busy={c.chatLoadBusy()}
      testID={props.testID}
    />
  );
}

/** `underBar`: the phone's bar lies directly over it; where the bar is glass the history runs on under it. */
/** A TODO item's topic's foot: the item's toolbar (Start or Stop, View Job) on the chat's job state. */
function TodoJobToolbar(props: { c: ChatController }) {
  const job = props.c.todoJob;
  const error = () => {
    const failure = job.error();
    if (!failure) return "";
    const detail = failure.message || t("msg_load_failed");
    if (failure.kind === "stop") return t("todo_stop_failed", { error: detail });
    if (failure.kind === "start") return t("chat_todo_job_start_failed", { error: detail });
    return t("chat_todo_job_load_failed", { error: detail });
  };
  return (
    <TodoJobBar
      running={job.running()}
      busy={job.pending() === "start" || job.stopping()}
      toggleEnabled={job.running() ? job.canStop() : job.canStart()}
      viewEnabled={job.canView()}
      note={job.status() === "missing" ? t("chat_todo_job_missing", { name: props.c.deskTitle() }) : ""}
      error={error()}
      onStart={() => void job.start()}
      onStop={() => void job.stop()}
      onView={props.c.viewTodoJob}
    />
  );
}

function ChatMain(props: { conversation: Conversation; underBar?: boolean }) {
  const c = props.conversation.c;
  // Under an open topic, whose bar's back arrow has the navigation step aside, the home indicator's
  // alone; Solo's is the sunk navigation's. The page's foot goes with the phone's navigation as it
  // sinks under Solo or comes back (mobileFootRoom); on its way out the page, like a pane, keeps the
  // room it had.
  const overNavigation = () => mobileBottomNavVisible() && !(c.mobileShowBack() && c.selectedTopicID() && !c.isSoloTopicID(c.selectedTopicID()));
  const room = heldOnWayOut(props.conversation.held(() => (overNavigation() ? mobileFootRoom() : bareFootRoom())));
  // Not a failed load's panel, which is centred in the room under the bar.
  const underGlassBar = () => Boolean(props.underBar) && !c.chatLoadErrorFull();
  // With topics the phone's bar is the conversation's floating row (its room is there with or
  // without glass); without, the page's own 57pt bar, glass or not.
  const barInset = () => (underGlassBar() ? (c.mobileTopicSplitEnabled() ? phoneBarRoom() : barRoom()) : 0);
  // A failed load with nothing to show takes the place of the landing (no topic) and the history.
  const placeholder = () => c.showChatPlaceholder() && !c.chatLoadErrorFull();
  const dockVisible = () =>
    c.consoleTopicsEnabled() && !placeholder() && c.workspaceSidebarAvailable() && !c.mobileMode() && c.showChatPane();
  // The composer floats over the conversation's foot: the history keeps its height (with the fade
  // over it) as room under the newest message, so that message scrolls clear of both, and the room
  // follows the composer as it grows.
  const composerRoom = signal(0);
  // Where the window draws glass the composer's frame is glass, and the conversation shows through
  // it: the fade to the page is then solid only under the frame and ends behind the frame's lower
  // corners, not across all of it.
  const footRoom = signal(0);
  // On a wide window the floating notices stand above the composer (or the line or toolbar in its
  // place), not on its Send; a new topic's is in the middle of the page, out of their way.
  const controlsHeight = signal(0);
  markNoticeFoot(() => (placeholder() ? 0 : controlsHeight() + room()));
  const readonlyTopic = () => c.selectedTopicIsAgent() || c.selectedTopicIsCron();
  const glassFloat = () => glassEnabled() && !readonlyTopic() && footRoom() > 0;
  // A TODO item's toolbar floats on the conversation as the bottom navigation floats on a page: where
  // the window draws glass the conversation runs on behind it, with no fade to the paper.
  const glassJobBar = () => glassEnabled() && c.selectedTopicIsCron() && !c.selectedTopicIsAgent();
  // The phone's "Jump to latest", over the foot (historyJump.ts). What covers the history: the glass
  // bar it runs on under, and the footer floating on it, as it measures (its fade included, which is
  // the room the list's end keeps clear too). The keyboard, the bars and the safe areas are outside
  // the list's box, so they are in its height already.
  const shownPage = SystemBackScope();
  const jump = createHistoryJump({
    enabled: () =>
      c.mobileMode() &&
      (shownPage ? shownPage() : true) &&
      c.showChatPane() &&
      !placeholder() &&
      !c.chatLoadErrorFull() &&
      !c.historySwitching() &&
      composerRoom() > 0 &&
      c.chatHistoryItems().length > 0,
    scope: () => `${c.submitEndpointRef()}\n${c.selectedTopicID()}`,
    cover: () => ({ top: barInset(), bottom: composerRoom() }),
    onJump: () => c.jumpToLatest(),
  });
  const floatFade = () => {
    const paper = String(token("paper"));
    const solid = Math.round(footRoom());
    return `linear-gradient(to top, ${paper} 0px, ${paper} ${solid}px, ${paper.slice(0, 7)}00 ${solid + COMPOSER_RADIUS}px)`;
  };
  return (
    <View class="flex-1" testID="chat-main">
      <If
        when={placeholder()}
        else={
          <View class="relative flex-1" style={barInset() > 0 ? { marginTop: -barInset() } : undefined}>
            <If when={c.chatLoadErrorFull()} else={<History conversation={props.conversation} topInset={(dockVisible() || c.soloDashboardAvailable() ? 64 : 20) + barInset()} endInset={composerRoom()} jump={jump} />}>
              <LoadError c={c} testID="chat-load-error" />
            </If>
            {/* Over the history's foot, fading from it to the page; presses on the fade reach the
                history. */}
            <View
              class={`absolute bottom-0 left-0 right-0 pt-6 ${glassFloat() || glassJobBar() ? "" : "bg-linear-to-b from-transparent to-paper"}`}
              style={{ pointerEvents: "box-none", ...(glassFloat() ? { backgroundImage: floatFade() } : {}) }}
              onLayout={({ bounds }) => composerRoom.set(bounds.size.height)}
              testID={glassFloat() || glassJobBar() ? "chat-composer-float.glass" : "chat-composer-float"}
            >
              <View
                class="w-full max-w-[832px] self-center"
                style={{ paddingLeft: chatGutter(), paddingRight: chatGutter() }}
                onLayout={({ bounds }) => controlsHeight.set(bounds.size.height)}
              >
                <If when={c.chatLoadErrorKind() !== "" && !c.chatLoadErrorFull()}>
                  <LoadError c={c} compact testID="chat-load-error-strip" />
                </If>
                <If
                  when={c.selectedTopicIsAgent()}
                  else={
                    <If when={c.selectedTopicIsCron()} else={<Composer conversation={props.conversation} onFootRoom={(height) => footRoom.set(height)} />}>
                      <TodoJobToolbar c={c} />
                    </If>
                  }
                >
                  <Text class="border-t border-line-soft px-3.5 py-3 text-center text-sm text-(--text-sm) text-muted-foreground" testID="chat-readonly-topic">
                    {t("chat_topic_agent_readonly", { name: c.deskTitle() })}
                  </Text>
                </If>
              </View>
            </View>
            <If when={c.mobileMode()}>
              <JumpToLatest shown={jump.shown()} bottom={composerRoom()} label={t("chat_jump_latest")} onPress={(byKeyboard) => jump.press(byKeyboard)} />
            </If>
          </View>
        }
      >
        <View class="w-full max-w-3xl flex-1 justify-center gap-5 self-center px-5" testID="chat-placeholder">
          <View class="gap-1.5">
            <Text class="text-xl text-(--text-xl) font-semibold text-foreground" role="header">
              {c.deskTitle()}
            </Text>
            <Text class="text-sm text-(--text-sm) text-muted-foreground" testID={c.incognitoShown() ? "chat-incognito-note" : undefined}>
              {c.incognitoShown() ? t("chat_incognito_note") : c.chatPlaceholderHint()}
            </Text>
          </View>
          <Composer conversation={props.conversation} landing />
        </View>
      </If>
      {/* On a phone the bottom navigation floats over the foot of a new topic (and of a chat without
          topics; an open topic hides it): the new-topic form, centred above it, and the composer of a
          first send in flight or failed end clear of the bar, the keyboard and the safe area. */}
      <MobileBarSpacer testID="chat-main-bar-room" room={room()} />
    </View>
  );
}

/** The conversation pane's test id: `.paper` where it draws the page's paper (the phone's pane over the topic list), `-out` while it makes room for the other one. */
export function conversationPaneTestID(paper: string, out = false) {
  return `chat-conversation-pane${out ? "-out" : ""}${paper ? ".paper" : ""}`;
}

// What a conversation's parts do with the controller, as against what they read of it: nothing once
// the conversation is another one (heldView.ts).
const CONVERSATION: Held<ChatController> = {
  actions: [
    "setTaskInput", "setComposerHandle", "setHistoryList", "setHistoryScroll", "jumpToLatest", "setLLMProfile", "submitTask", "mobileBack",
    "openWorkspaceBrowser", "openSoloWorkspaces", "openComposerFilePicker", "pasteOnComposer", "dropOnComposer", "removePendingWorkspace", "retryComposerFile",
    "cancelMessageEdit", "stopTask", "previewComposerFile", "removeComposerFile", "ensureComposerCommandsLoaded", "ensureComposerSkillsLoaded",
    "loadOlderHistory", "toggleWorkspaceSidebar", "viewTodoJob", "retryChatLoad",
  ],
  parts: {
    voice: { actions: ["toggle", "cancel", "togglePreview"] },
    todoJob: { actions: ["start", "stop"] },
    rowContext: {
      actions: [
        "onCopy", "onEdit", "onPreviewFile", "onOpenDetail", "onTimeClick", "onApprove", "onDeny", "onQuestionAnswer", "onElevationAnswer",
        "onOpenTopic", "onOpenSoloSource",
      ],
      // Their states are by message: they are the same ones wherever the message shows.
      shared: ["previews", "receivedFiles", "questions", "elevations", "folds"],
    },
  },
};

export function ChatPage() {
  const c = createChatController();
  // On phones the topic list (0) and a conversation are levels of the page: opening a topic
  // slides it in, going back slides it out over the list. The conversation keeps its bar and its
  // topic until it has gone. It is in one of two places (1 and 2) which take turns where Solo leads
  // into one of its topics and back (chatController's `turnConversation`): which way they slide is
  // the turn's, whichever place is the higher.
  const panes = createPaneStack(() => (c.mobileTopicSplitEnabled() ? (c.showChatPane() ? c.conversationSlot() : 0) : null), {
    inOrder: true,
    kind: (prev, next) => (prev > 0 && next > 0 ? c.conversationTurn() : next > prev ? "push" : "pop"),
  });
  // Back at the list, once the conversation has gone (its slide starts in the effects of the same
  // change, so look a microtask later).
  effect(() => {
    const atList = () => c.mobileTopicSplitEnabled() && !c.showChatPane();
    if (!atList() || panes.exiting() !== null) return;
    void Promise.resolve().then(() => {
      if (untracked(atList) && untracked(panes.exiting) === null) c.resetConversationSlot();
    });
  });
  // A conversation going out keeps no focus either (a text field's goes as its slide starts).
  effect(() => {
    if ((panes.exiting() ?? 0) > 0) untracked(dropHiddenFocus);
  });
  // Asked as the route lets the topic go: the slide has started by then (or starts as the effects
  // of this change run), so look a microtask later.
  c.setConversationExit(() => Promise.resolve().then(() => ((untracked(panes.exiting) ?? 0) > 0 ? panes.settled() : undefined)));
  // Asked a microtask after a new topic opens (the slide has started by then): while the
  // conversation slides in over the list, once it is in place; null when nothing slides.
  c.setConversationEntry(() => (untracked(panes.sliding) === "push" ? panes.settled() : null));
  // A reply's details open in the frame's workbench, under every column, on every screen.
  useWorkbench(
    () => c.activityDetailVisible(),
    () => c.detailSheetKey(),
    () => <DetailPanel c={c} phone={c.mobileMode()} class="flex-1" />,
  );
  // A conversation over the topic list (an open topic, a new one) is not the navigation's page:
  // the bottom navigation steps aside. Without topics the conversation is the page itself.
  markMobileDetail(() => c.mobileShowBack());
  // Solo's conversation is a place to stay in: the navigation does not leave it but sinks under
  // it, its panel's top left at the foot with its handle (components/frame/MobileBottomNav.tsx).
  markMobileNavPeek(
    // An open conversation in Topics mode; the page itself in Solo mode.
    () => c.mobileTopicSplitEnabled() && (c.mobileShowBack() || c.soloMode()) && c.isSoloTopicID(c.selectedTopicID()) && !c.creatingTopic(),
    // Over the topic list it slides in first (an address opens it a moment before the list moves).
    () => panes.still() && (!c.mobileTopicSplitEnabled() || c.showChatPane()),
  );
  // Android's Back from an open topic goes where the bar's back arrow does: to the topic list, or
  // to Solo from a topic opened there (FT188).
  onSystemBack(
    () => c.mobileShowBack(),
    () => c.leaveConversation(),
  );
  // Keyboard shortcuts (lib/shortcuts.ts): a new topic, and back to the message field.
  provideShortcut(
    "chat.newTopic",
    () => c.startNewTopic(),
    () => c.consoleTopicsEnabled() && !c.chatReadonly(),
  );
  provideShortcut(
    "chat.focusComposer",
    // The person asks for the field: in Voice mode it takes the speak bar's place.
    () => c.focusComposer({ typing: true }),
    () => c.showChatPane() && !c.chatReadonly(),
  );
  // Escape in the message field is for the details while they are open, on a phone too (where
  // Android makes it Back).
  holdEscape(() => c.activityDetailVisible(), "pane");
  // With the details open, Back closes them first (a newer registration goes first).
  onSystemBack(
    () => c.activityDetailVisible(),
    () => c.closeActivityDetail(),
  );

  /* --- Solo mode (lib/stores/chatModeStore.js) ---
     On a wide window Solo's dashboard stands at the right of its conversation. Opening a topic
     from it slides the view to the left: the dashboard itself crosses to the conversation's left,
     where it is the page's list (as the topics are in Topics mode), and the topic comes in from
     the right. Back at Solo, the same the other way. It is one view in both places (the row it is
     in is laid out the other way round, `soloRow`), so its groups and its scroller stay as they
     were; the slide is drawn over its new place, from where it stood. */
  const SIDE_WIDTH = 314;
  const SLIDE_IN = 56;
  const rowWidth = signal(0);
  // The whole row's width, and of it what the conversation and the canvas sidebar share: the list
  // (or Solo's dashboard) beside them has its own.
  const pageWidth = signal(0);
  const canvasRoom = () => Math.max(0, pageWidth() - (c.showTopicSidebar() ? SIDE_WIDTH : 0));
  const sideX = createAnimatedValue(0);
  const mainX = createAnimatedValue(0);
  const mainInk = createAnimatedValue(1);
  let sideAtRight: boolean | null = null;
  let listThere = false;
  effect(() => {
    const wide = c.soloMode() && !c.mobileTopicSplitEnabled() && c.hasSidebarTopics();
    const atRight = c.soloThreadsAtRight();
    const listed = c.showTopicSidebar();
    // Less motion asked for while one runs: it ends at once.
    const still = reduceMotion();
    untracked(() => {
      const before = sideAtRight;
      const listedBefore = listThere;
      sideAtRight = wide ? atRight : null;
      listThere = listed;
      // The list coming or going beside the same conversation moves nothing of this.
      if (wide && before === atRight && !still) return;
      // Not a change of sides on this layout (the mode just chosen, the first threads, a phone).
      if (!wide || before === null || before === atRight || motionMs(MOTION_SLOW) <= 0) {
        sideX.set(0);
        mainX.set(0);
        mainInk.set(1);
        return;
      }
      // With Solo's dashboard shut there is no column to cross over: the conversation alone moves.
      const across = listed && listedBefore ? Math.max(0, rowWidth() - SIDE_WIDTH) : 0;
      // To the left (a topic opened): the dashboard comes from the right edge, the topic from the right.
      sideX.set(atRight ? -across : across);
      mainX.set(atRight ? -SLIDE_IN : SLIDE_IN);
      mainInk.set(0);
      void sideX.timing(0, { duration: MOTION_SLOW, easing: MOTION_EASE });
      void mainX.timing(0, { duration: MOTION_SLOW, easing: MOTION_EASE });
      void mainInk.timing(1, { duration: MOTION_PAGE, easing: MOTION_EASE });
    });
  });
  const soloWide = () => c.soloMode() && !c.mobileTopicSplitEnabled();
  const soloAtLeft = () => soloWide() && !c.soloThreadsAtRight();
  // The panel toggle shows on a wide window beside an open conversation, and while the workspace panel is open.
  const workspaceToggleShown = () =>
    !c.mobileMode() &&
    c.workspaceSidebarAvailable() &&
    (c.desktopRightPanelVisible() ||
      (c.consoleTopicsEnabled() && c.showChatPane() && !(c.showChatPlaceholder() && !c.chatLoadErrorFull())));
  // The canvas toggle stands beside the panel toggle once the conversation (or draft) has a canvas.
  const canvasToggleShown = () =>
    !c.mobileMode() &&
    c.canvasSidebarAvailable() &&
    c.canvas.available() &&
    (c.desktopRightPanelVisible() ||
      (c.consoleTopicsEnabled() && c.showChatPane() && !(c.showChatPlaceholder() && !c.chatLoadErrorFull())));
  // The incognito button: on the new-topic page it turns the mode on for the topic to come; in an
  // incognito topic it is on, and a press leaves the topic (which erases it). On a phone it is in the bar.
  const incognitoToggleShown = () => !c.mobileMode() && c.incognitoButtonShown();
  const toolbarCount = () =>
    (c.soloDashboardAvailable() ? 1 : 0) + (incognitoToggleShown() ? 1 : 0) + (canvasToggleShown() ? 1 : 0) + (workspaceToggleShown() ? 1 : 0);
  // On a phone the dashboard is a sheet over Solo's conversation, opened from its bar.
  const threadsOpen = signal(false);
  const hasThreadsButton = (from: ChatController) => from.soloConversationShown() && from.mobileTopicSplitEnabled();
  const threadsButton = () => hasThreadsButton(c);
  // The sheet belongs to the conversation it was opened over: once there is nothing to open it from
  // (Topics mode, a thread, a wide window), or another agent's Solo is the one shown, it
  // is closed, and does not come back on its own when Solo does.
  const threadsScope = computed(() => (threadsButton() ? `agent ${c.submitEndpointRef()}` : ""));
  effect(() => {
    void threadsScope();
    untracked(() => threadsOpen.set(false));
  });
  const afterListGone = createAfterSheet();
  /** Goes on from the sheet: it closes, once, and then `run` opens what was chosen there. */
  const goFromSheet = (run: () => void) => {
    // A second press on a row while the list goes out is not another choice.
    if (!untracked(threadsOpen)) return;
    const endpointRef = untracked(c.submitEndpointRef);
    afterListGone(() => {
      // Nor if a mode or an agent was chosen meanwhile.
      if (untracked(c.soloConversationShown) && untracked(c.submitEndpointRef) === endpointRef) run();
    });
    threadsOpen.set(false);
  };

  // The phone's bar, over a conversation: `bar` is what its pane shows, `view` what it reads of the rest.
  const barOf = (view: ChatController, slot: number) => ({
    back: panes.held(slot, () => view.mobileShowBack()),
    backTitle: panes.held(slot, () => view.mobileBackTitle()),
    topicID: panes.held(slot, () => view.selectedTopicID()),
    title: panes.held(slot, () => (view.mobileTopicSplitEnabled() ? view.mobileBarTitle() : t("chat_title"))),
    workspace: panes.held(slot, () => view.mobileTopicSplitEnabled() && view.showChatPane() && view.workspaceSidebarAvailable()),
    canvas: panes.held(slot, () => view.mobileTopicSplitEnabled() && view.showChatPane() && view.canvasSidebarAvailable() && view.canvas.available()),
    avatar: panes.held(slot, () => view.mobileBarAvatar()),
    coder: panes.held(slot, () => view.mobileBarCoder()),
  });
  // The phone's floating bar (components/frame/phoneBar.tsx): the back circle, the middle, the pill.
  // Solo's own conversation has its name in an island that is the mode menu's trigger; a topic an
  // avatar works on has an island with its picture, its title and what the avatar does; any other
  // has its title, plain and centred.
  const soloIsland = (view: ChatController) => view.soloConversationShown() && view.mobileTopicSplitEnabled();
  const mobileIsland = (view: ChatController, bar: ReturnType<typeof barOf>) =>
    soloIsland(view) ? (
      <ChatModeMenu
        testID="chat-mode-menu"
        trigger={
          <PhoneBarIsland
            role="button"
            accessibilityLabel={t("chat_mode_label")}
            title={bar.title()}
            identity="_solo"
            large
            hug
            trailing={<Icon name="PhCaretDown" size={BAR_ICON_SIZE} color="subtle" />}
            testID="chat-mode-menu-trigger"
          />
        }
      />
    ) : bar.avatar() ? (
      <PhoneBarIsland
        title={bar.title()}
        identity={bar.topicID()}
        note={bar.avatar()?.note}
        image={<WorkerProfileImage profileImageStyle={bar.avatar()?.profileImageStyle ?? ""} size={ISLAND_IMAGE} testID={`chat-bar-avatar.${bar.avatar()?.profileImageStyle ?? ""}`} />}
        testID="chat-bar-island"
      />
    ) : bar.coder() ? (
      <PhoneBarIsland
        title={bar.title()}
        identity={bar.topicID()}
        note={bar.coder()?.note}
        image={<LogoMark src={bar.coder()?.logo} shape="circle" size={ISLAND_IMAGE} testID="chat-bar-coder" />}
        testID="chat-bar-island"
      />
    ) : undefined;
  const mobileBack = (view: ChatController, bar: ReturnType<typeof barOf>) =>
    bar.back() ? <BackButton title={bar.backTitle()} onPress={() => view.mobileBack()} testID="chat-back" /> : undefined;
  // The bar ends in the toolbar pill, as the wide window's top right corner does: in Solo mode
  // Solo's dashboard (a sheet here) and the workspace panel, else the workspace panel alone.
  const mobileActions = (view: ChatController, bar: ReturnType<typeof barOf>) =>
    (view.soloMode() && hasThreadsButton(view)) || bar.workspace() || bar.canvas() || view.incognitoButtonShown() ? (
      <ToolbarPill glass testID={view.soloMode() ? "chat-toolbar" : "chat-bar-pill"}>
        <If when={view.incognitoButtonShown()}>
          <ToolbarPillToggle
            icon="PhDetective"
            plain
            label={view.incognitoButtonLabel()}
            selected={view.incognitoShown()}
            onPress={() => view.toggleIncognito()}
            testID="chat-incognito-toggle"
          />
        </If>
        <If when={view.soloMode() && hasThreadsButton(view)}>
          <ToolbarPillToggle
            icon="PhSquaresFour"
            plain
            label={t("solo_dashboard_title")}
            selected={threadsOpen()}
            onPress={() => threadsOpen.set(true)}
            testID="chat-solo-threads-button"
          />
        </If>
        <If when={bar.canvas()}>
          <ToolbarPillToggle
            icon="PhPuzzlePiece"
            plain
            label={view.canvasToggleLabel()}
            selected={view.canvasSidebarOpen()}
            onPress={() => view.toggleCanvas()}
            testID="chat-canvas-toggle"
          />
        </If>
        <If when={bar.workspace()}>
          <WorkspaceToggle c={view} pill plain />
        </If>
      </ToolbarPill>
    ) : undefined;
  const pageBar = barOf(c, 1);

  // One of the two places of the conversation. Wide windows use one place, the one it was in.
  const conversationPane = (slot: 1 | 2) => {
    const current = () => c.conversationSlot() === slot;
    const view = heldView(c, current, CONVERSATION);
    const held: Conversation["held"] = (read) => heldView({ read }, current, {}).read as typeof read;
    const bar = barOf(view, slot);
    // Ease the phone bar's layout when an action (such as a plugin canvas button) joins or leaves
    // the right pill while the conversation is open, so the middle island yields room smoothly.
    const mobileActionCount = () =>
      (view.incognitoButtonShown() ? 1 : 0) +
      (view.soloMode() && hasThreadsButton(view) ? 1 : 0) +
      (bar.canvas() ? 1 : 0) +
      (bar.workspace() ? 1 : 0);
    let lastMobileActions: number | null = null;
    effect(() => {
      const count = view.mobileMode() && view.mobileTopicSplitEnabled() ? mobileActionCount() : -1;
      untracked(() => {
        if (lastMobileActions !== null && lastMobileActions > 0 && count > 0 && count !== lastMobileActions && current()) {
          const ms = motionMs(MOTION_NORMAL);
          if (ms > 0) LayoutAnimation.configureNext({ duration: ms, update: { type: "bezier", bezier: MOTION_EASE } });
        }
        lastMobileActions = count;
      });
    });
    let list: ListRef | undefined;
    let beforeScroll: (() => void) | undefined;
    let composer: ComposerHandle | undefined;
    const conversation: Conversation = {
      c: view,
      held,
      setList: (node, before) => {
        list = node;
        beforeScroll = before;
        view.setHistoryList(node, before);
      },
      setComposer: (handle) => {
        composer = handle;
        view.setComposerHandle(handle);
      },
    };
    const wanted = () => c.showChatPane() && current();
    // Turned round part-way, this place's list and composer are the controller's again.
    effect(() => {
      if (!wanted()) return;
      untracked(() => {
        if (list) c.setHistoryList(list, beforeScroll);
        if (composer) c.setComposerHandle(composer);
      });
    });
    // Another agent's conversation never stays to go out.
    const shown = () => panes.shown(slot, wanted()) && (current() || view.submitEndpointRef() === c.submitEndpointRef());
    // Its box as it was while it goes out: the navigation's room, which comes and goes with the
    // conversation shown, does not move its foot. A keyboard going down is not waited for.
    let height = 0;
    let heldHeight: number | undefined;
    const outHeight = () => {
      if (current()) heldHeight = undefined;
      else heldHeight ??= untracked(keyboardFrame).height > 0 ? 0 : height;
      return heldHeight;
    };
    const scope = SystemBackScope();
    return (
      <If when={shown()}>
        {/* The phone's conversation is a page over the topic list: on the page's paper, so the
            list does not show through it as it slides in or out (a new topic is mostly empty).
            The test id says so (`chat-conversation-pane.paper`). */}
        <View
          class={`${c.desktopCanvasMaximized() ? "hidden" : "flex-1"} ${panes.paper(slot)}`}
          style={
            soloWide()
              ? { transform: [{ translateX: mainX }], opacity: mainInk }
              : { ...panes.style(slot), ...(outHeight() ? { height: outHeight(), bottom: undefined } : {}) }
          }
          onLayout={({ bounds }) => {
            if (untracked(current)) height = bounds.size.height;
          }}
          accessibilityElementsHidden={panes.hidden(slot) || undefined}
          importantForAccessibility={panes.hidden(slot) ? "no-hide-descendants" : undefined}
          testID={conversationPaneTestID(panes.paper(slot), !current())}
        >
          {SystemBackScope.Provider({
            value: () => (scope ? scope() : true) && current(),
            get children() {
              return (
                <View class="flex-1">
                  <If when={view.mobileMode() && view.mobileTopicSplitEnabled()}>
                    <PageBar floating glass title={bar.title()} back={mobileBack(view, bar)} island={mobileIsland(view, bar)} actions={mobileActions(view, bar)} testID="chat-bar" />
                  </If>
                  <ChatMain conversation={conversation} underBar={view.mobileMode()} />
                </View>
              );
            },
          })}
        </View>
      </If>
    );
  };

  return (
    <Page
      // Without topics the phone's bar is the page's own, a top-level one: its title at the left.
      title={pageBar.title()}
      back={c.consoleTopicsEnabled() ? mobileBack(c, pageBar) : undefined}
      island={c.consoleTopicsEnabled() ? mobileIsland(c, pageBar) : undefined}
      actions={c.consoleTopicsEnabled() ? mobileActions(c, pageBar) : undefined}
      error={c.err()}
      scroll={false}
      // The conversation runs on under the phone's bar (ChatMain).
      glassBar
      // With topics, the phone's bar belongs to the conversation (it slides with it), below.
      hideBar={!c.mobileMode() || (c.chatReadonly() ? c.showTopicSidebar() : c.mobileTopicSplitEnabled())}
      testID="chat-page"
    >
      <If
        when={!c.chatReadonly()}
        else={
          <View class="flex-1 items-center justify-center p-6" testID="chat-readonly">
            <View class={`w-full max-w-md gap-2 ${CARD_CORNERS} border border-line-faint bg-card p-5`}>
              <Kicker right={<Text class="font-mono text-xs text-(--text-xs) uppercase text-muted-foreground">Read Only</Text>}>{c.readonlyKickerLeft()}</Kicker>
              <Text class="text-sm text-(--text-sm) text-subtle">{c.readonlyReason()}</Text>
            </View>
          </View>
        }
      >
        {/* focusable={false}: a press in the page's columns (an entry of a reply, a fold of Solo's
            dashboard, a topic) leaves the keyboard focus where it is, so typing goes on in the
            composer. Since nsh 0.7 a press elsewhere ends a field's editing on the desktops and
            the web; the views in the columns are still stops of Tab, each by its own `focusable`. */}
        <View class="flex-1 flex-row" focusable={false} onLayout={({ bounds }) => pageWidth.set(bounds.size.width)}>
          {/* The list and the conversation. In Solo mode on a wide window the list is Solo's
              dashboard, one view that stands after the conversation (at its right) while that is
              Solo's own, and before it (at its left) beside a topic: the row is then laid out from
              its end, which moves the dashboard without making it anew. */}
          <View
            class={`min-w-0 ${c.desktopCanvasMaximized() ? "" : "flex-1"} ${soloAtLeft() ? "flex-row-reverse" : "flex-row"}`}
            focusable={false}
            onLayout={({ bounds }) => rowWidth.set(bounds.size.width)}
            testID="chat-columns"
          >
            <If when={panes.shown(0, c.showTopicSidebar()) && !soloWide()}>
              <TopicSidebar c={c} class={c.mobileTopicSplitEnabled() ? "flex-1" : "w-[314px] pr-1"} style={panes.style(0)} hidden={panes.hidden(0)} />
            </If>
            {conversationPane(1)}
            {conversationPane(2)}
            {/* One column at a time at the conversation's right, with one motion as either comes
                or goes (the controller's `easeRightColumns`). */}
            <If when={soloWide() && c.showTopicSidebar()}>
              <SoloDashboard
                open={c.soloGroupsDerived()}
                onOpenChange={(open) => c.chooseSoloGroups(open)}
                onOpenTopic={(id, topic) => c.openTopicFromSolo(id, topic)}
                onSeeAll={(page) => c.openSoloOverview(page)}
                selected={c.soloOpenTopicID()}
                home={{ selected: c.soloConversationShown(), onPress: () => c.backToSolo() }}
                top={
                  // A topic opened from one of Solo's overviews: the way back there.
                  <If when={c.overviewOrigin() !== null}>
                    <BackButton title={c.mobileBackTitle()} onPress={() => c.leaveConversation()} testID="chat-solo-back" />
                  </If>
                }
                // At the right the toolbar pill lies over the head's end.
                headEnd={soloAtLeft() ? 0 : chatToolbarWidth(toolbarCount())}
                mobile={false}
                class={`w-[314px] ${soloAtLeft() ? "pr-1" : "pl-1"}`}
                style={{ transform: [{ translateX: sideX }] }}
              />
            </If>
          </View>
          <If when={c.desktopRightPanelVisible()}>
            {/* A canvas is a page of its own: the panel is wider while it shows one, and as wide
                as its edge was dragged to, up to the conversation's own width. */}
            <View
              class={`relative ${c.desktopCanvasMaximized() ? "flex-1" : "pl-1"}`}
              style={c.desktopCanvasMaximized() ? undefined : { width: c.desktopCanvasSidebarVisible() ? canvasPaneWidth(canvasRoom()) : SIDE_WIDTH }}
              testID="chat-right-panel"
            >
              {/* The toolbar pill lies over the tab row's end: its room is kept there. */}
              <If
                when={c.desktopCanvasSidebarVisible()}
                else={<WorkspacePanel c={c} class="flex-1" trailing={<View style={{ width: chatToolbarWidth(toolbarCount()) }} />} />}
              >
                <CanvasPanel c={c} class="flex-1" trailing={<View style={{ width: chatToolbarWidth(toolbarCount()) }} />} />
              </If>
              <If when={c.desktopCanvasSidebarVisible() && !c.desktopCanvasMaximized()}>
                <CanvasPaneResizer room={canvasRoom} offset={4} />
              </If>
            </View>
          </If>
          {/* The toolbar pill: the toggles of the page's columns, Solo's dashboard (while it is at
              the right) then the workspace panel. One pill, always at the page's top right corner,
              over whichever column is there (the conversation, the dashboard, the panel's tab row):
              it does not move as they come and go. */}
          {/* Solo's own conversation on a wide window: its name in an island at the page's top left
              corner, the mode menu's trigger, as in the phone's bar (`mobileIsland`). It is over
              the conversation, opposite the toolbar pill and as tall. Beside one of Solo's threads
              the dashboard is at the left, with Solo's row as the way back, and there is none. */}
          <If when={soloWide() && c.soloConversationShown() && !c.desktopCanvasMaximized()}>
            <View class="absolute left-3 top-[6px] flex-row" testID="chat-mode-island">
              <ChatModeMenu
                testID="chat-mode-menu"
                trigger={
                  <PhoneBarIsland
                    role="button"
                    accessibilityLabel={t("chat_mode_label")}
                    title={c.topicTitle(c.soloTopic())}
                    identity="_solo"
                    large
                    hug
                    trailing={<Icon name="PhCaretDown" size={BAR_ICON_SIZE} color="subtle" />}
                    testID="chat-mode-menu-trigger"
                  />
                }
              />
            </View>
          </If>
          <If when={toolbarCount() > 0}>
            <ToolbarPill class="absolute right-3 top-[6px]" testID="chat-toolbar">
              <If when={c.soloDashboardAvailable()}>
                <SoloDashboardToggle c={c} />
              </If>
              <If when={incognitoToggleShown()}>
                <ToolbarPillToggle
                  icon="PhDetective"
                  label={c.incognitoButtonLabel()}
                  selected={c.incognitoShown()}
                  onPress={() => c.toggleIncognito()}
                  testID="chat-incognito-toggle"
                />
              </If>
              <If when={canvasToggleShown()}>
                <ToolbarPillToggle
                  icon="PhPuzzlePiece"
                  label={c.canvasToggleLabel()}
                  selected={c.canvasSidebarOpen()}
                  onPress={() => c.toggleCanvas()}
                  testID="chat-canvas-toggle"
                />
              </If>
              <If when={workspaceToggleShown()}>
                <WorkspaceToggle c={c} pill />
              </If>
            </ToolbarPill>
          </If>
        </View>
        <If when={c.showTopicSidebar() && c.mobileTopicSplitEnabled()}>
          <Fab label={t("chat_topic_new")} onPress={() => c.startNewTopic()} testID="chat-topic-new-fab" />
        </If>
        {/* Solo mode on a phone: Solo's dashboard, the wide window's column, as a sheet from the
            right over Solo's conversation, as the workspace panel is. */}
        <WorkspaceSheet open={threadsOpen() && threadsButton()} onClose={() => threadsOpen.set(false)}>
          <View class="flex-1" accessibilityLabel={t("solo_dashboard_title")} testID="chat-solo-threads">
            <SoloDashboard
              open={c.soloGroupsDerived()}
              onOpenChange={(open) => c.chooseSoloGroups(open)}
              onOpenTopic={(id, topic) => goFromSheet(() => c.openTopicFromSolo(id, topic))}
              onSeeAll={(page) => goFromSheet(() => c.openSoloOverview(page))}
              mobile
              sheet
              class="flex-1"
            />
          </View>
        </WorkspaceSheet>
        <WorkspaceSheet open={c.mobileWorkspaceSidebarVisible()} onClose={() => c.closeMobileWorkspaceSidebar()}>
          <WorkspacePanel c={c} class="flex-1" phone />
        </WorkspaceSheet>
        <WorkspaceSheet open={c.mobileCanvasSidebarVisible()} onClose={() => c.shutCanvasSidebar()} wide>
          <CanvasPanel c={c} class="flex-1" phone />
        </WorkspaceSheet>
        <WorkspaceDirPickerDialog
          open={c.workspaceBrowserOpen()}
          endpointRef={c.submitEndpointRef()}
          initialDir={c.workspaceBrowserInitialDir()}
          confirming={c.workspaceSaving()}
          confirmDisabled={c.workspaceBrowserConfirmDisabled()}
          onClose={() => c.closeWorkspaceBrowser()}
          onConfirm={(dir) => void c.attachWorkspace(dir)}
        />
        <TopicPluginsDialog c={c} />
        <PasteIntentDialog question={c.pasteQuestions.question()} onAnswer={(answer) => c.pasteQuestions.answer(answer)} onClosed={() => c.pasteQuestions.gone()} />
        <FilePreviewDialog c={c} />
        <RawJsonDialog open={c.rawDialogOpen()} json={c.rawDialogJSON()} onClose={() => c.closeRawDialog()} testID="chat-raw-json" />
        <ChatSoloSourceDialog open={c.soloSourceDetailOpen()} source={c.soloSourceDetail()} onClose={() => c.closeSoloSource()} />
        <TopicRenameDialog rename={c.topicRename} regenerateDisabled={c.topicRenameRegenerateDisabled()} />
        {/* Files another app shared, when where they go has to be asked first (chatController `receiveShare`). */}
        <MessageDialog
          open={c.shareQuestion() !== null}
          onClose={() => c.answerShareQuestion(false)}
          icon="PhPaperclip"
          title={t("chat_share_question_title")}
          text={c.shareQuestionText()}
          testID="chat-share-question"
          actions={[
            { id: "discard", label: t("chat_share_discard"), variant: "outlined", onPress: () => c.answerShareQuestion(false) },
            { id: "attach", label: t("chat_share_attach"), variant: "primary", onPress: () => c.answerShareQuestion(true) },
          ]}
        />
        <MessageDialog
          open={c.topicDeleteDialogOpen()}
          onClose={() => c.closeTopicDeleteDialog()}
          icon="PhTrash"
          tone="danger"
          title={c.topicDeleteIncognito() ? t("chat_incognito_leave") : t("chat_topic_delete_action")}
          text={c.topicDeleteDialogText()}
          testID="chat-topic-delete-dialog"
          actions={[
            { id: "cancel", label: t("action_cancel"), variant: "outlined", onPress: () => c.closeTopicDeleteDialog() },
            {
              id: "delete",
              label: c.topicDeleteIncognito() ? t("chat_incognito_leave_action") : t("action_delete"),
              variant: "danger",
              onPress: () => void c.deleteSelectedTopic(),
            },
          ]}
        />
      </If>
    </Page>
  );
}
