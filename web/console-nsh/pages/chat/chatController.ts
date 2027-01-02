// The chat page's state and behaviour: the port of web/console/src/views/ChatView.js's setup().
// Topics (the list, its views and groups, tags, pins, activity marks), the open topic's history
// (loading, refresh, older pages, streaming replies over the task WebSocket with polling as the
// fallback), the composer (drafts per topic, files, suggestions, models, voice), approvals,
// questions and password requests, the topic and workspace panel, and the mobile split.
//
// It runs in the ChatPage component's body: its effects, timers and sockets go with the page.
import { avatarDisplayName, avatarProfileImageStyle, topicAvatar } from "../../lib/core/avatar-identity.js";
import { CODERS, normalizeCoderQuota } from "../../components/observe/coder-quota";
import { coderBackendOfProfileValue, coderMeta, coderMetaByTitleOrBackend, coderProfileValue, topicCoder } from "../../lib/coderTopics";
import { showIncognitoBar } from "../../components/frame/IncognitoBar";
import { showVoiceMode } from "../../components/frame/VoiceMode";
import type { VoiceModeWords } from "../../components/frame/VoiceWords";
import { batch, cleanup, computed, effect, LayoutAnimation, platform, reduceMotion, signal, untracked } from "nsh";
import { MOTION_SLOW, motionMs } from "../../components/motion/tokens";
import type { ListRef } from "nsh";
import { approvalDetailsByID, taskApprovalState } from "../../lib/core/chat-approvals.js";
import { formatDate, formatNumber } from "../../lib/core/intl-format.js";
import { buildComposerSubmission, composerFileDraftKey } from "../../lib/core/chat-composer-files.js";
import { chatDraft, clearChatDraft, rememberChatDraft } from "../../lib/core/chat-draft-memory.js";
import { normalizeComposerCommandItems, normalizeComposerSkillItems } from "../../lib/core/chat-composer-suggestions.js";
import {
  lastUsedChatLLMProfile,
  normalizeChatLLMProfileMetadata,
  normalizeChatLLMProfiles,
  resolveAvailableChatLLMProfile,
} from "../../lib/core/chat-llm-profiles.js";
import { placeSteeredAgentsAfterUsers } from "../../lib/core/chat-history-steering.js";
import { rememberLastTopicID } from "../../lib/core/chat-topic-memory.js";
import { editableMessage, editReplacedItemIDs, historyBeforeEdit, historyItemTaskID } from "../../lib/core/chat-message-edit.js";
import {
  agentDisplayName,
  applyUserReaction,
  buildPollingHint,
  chatApprovalReasonText,
  historyPendingSeed,
  historyTimeLabel as formatChatHistoryTime,
  isContextCompactCommand,
  isTerminalStatus,
  keepHistoryItemIDs,
  keepLiveTaskState,
  liveHistoryRows,
  liveHistorySnapshot,
  liveHistoryTasksGone,
  mergeLiveHistoryItems,
  withoutLiveHistoryTasks,
  mergeRefreshedHistoryItems,
  normalizeActivity,
  normalizeElevations,
  normalizeHistoryFileReferences,
  normalizeContextCheckpoint,
  normalizeContextCompaction,
  normalizeInsights,
  normalizePlan,
  normalizeQuestions,
  normalizeReasoning,
  normalizeTaskStatus,
  normalizeTopicID,
  taskActivity,
  taskAgentText,
  taskAwaitingReply,
  taskContextCheckpoint,
  taskContextCompaction,
  taskWaitingForAnswer,
  taskDurationLabel,
  taskElevations,
  taskInsights,
  taskListHistoryItems,
  taskOutcome,
  taskPlan,
  taskQuestions,
  taskRawJSON,
  taskReasoning,
} from "../../lib/core/chat-task-history.js";
import { isDesktopRuntime } from "../../lib/core/desktop-runtime.js";
import { endpointChannelLabel } from "../../lib/core/endpoints.js";
import { endpointRefFromRouteParam, endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { modelVendorMeta } from "../../lib/core/model-vendor.js";
import { SETUP_PROVIDER_OPTIONS } from "../../lib/core/setup-contract.js";
import { invalidateResource, loadResource, peekResource, readResource, resourceEpoch, resourceKey, writeResource } from "../../lib/core/resources.js";
import { rememberRecentWorkspaceDir } from "../../lib/core/recent-workspace-dirs.js";
import { nextStreamPrefix, STREAM_TICK_MS } from "../../lib/core/stream-smoother.js";
import { buildTreeRows, hasOwnTreePath, setTreeExpanded, setTreeItems } from "../../lib/core/workspace-tree.js";
import { TOPIC_PAGE_LIMIT, topicIcon, useTopicMetadata } from "../../lib/core/topic-metadata.js";
import { chatModeState, composerModeState } from "../../lib/stores/index.js";
import { discardShare, incomingShare, shareMeantFor, shareText, takeIncomingShare } from "../../lib/incomingShares";
import { firstTopicsPageWithSolo, isSoloTopicID, liveSoloThreads, SOLO_TOPIC_ID, soloSourcesOf, soloThreadOf, soloThreadOfSource, topicIsWorkThread, topicStartedFromSolo } from "../../lib/core/solo.js";
import { cronSidebarGroups, cronTopicModels, cronTopicModelText, cronTopicsOf, isCronTopicID, topicJobID, topicSidebarViewFor } from "../../lib/core/chat-cron-topics.js";
import {
  shownConversationTopic,
  cronRunningCount,
  TOPIC_ACTIVITY_DONE,
  TOPIC_ACTIVITY_PENDING,
  TOPIC_ACTIVITY_WAITING,
} from "../../lib/core/topic-activity.js";
import { contextMeter } from "../../lib/core/context-meter.js";
import {
  groupTopicsByTag,
  knownTopicTags,
  ordinaryTopicTags,
  sameTopicTags,
  splitPinnedTopics,
  tagsAfterDrop,
  topicPinned,
  topicTags,
  withPinned,
} from "../../lib/core/topic-tags.js";
import { arrangeTopicGroups, normalizeTopicLayout, orderGroupTopics } from "../../lib/core/topic-layout.js";
import {
  apiFetch,
  buildConsoleStreamURL,
  openConsoleWebSocket,
  noteUserActivity,
  createConsoleStreamTicket,
  currentLocale,
  endpointApiFetch,
  endpointState,
  formatShortTime,
  formatTime,
  runtimeApiFetchForEndpoint,
  runtimeEndpointByRef,
  safeJSON,
  supportsConsoleTaskStream,
} from "../../lib/core/context.js";
import {
  AWAY_RECAP_POST_THROTTLE_MS,
  classifyHistoryRecapState,
  normalizeTopicRecaps,
  spliceTopicRecaps,
} from "../../lib/core/chat-away-recaps.js";
import { awayRecapEnabled, noteAwayRecapResponseConfig } from "../../lib/awayRecapConfig";
import { onSkillSuggestionNotification } from "../../lib/core/system-notifications.js";
import {
  normalizeSkillSuggestion,
  type SkillSuggestionAcceptInput,
  type SkillSuggestionDismissInput,
  type SkillSuggestionItem,
  type SkillSuggestionViewState,
} from "../../components/chat/ChatSkillSuggestionCard";
import { agentLinkProfileImageURL, agentLinkInstanceID } from "../../lib/core/agent-link-profile-image.js";
import { pushNotice } from "../../lib/core/notices.js";
import { createTopicRename, type TopicRenameSession } from "./topicRename";
import {
  copyText,
  hasFocus,
  isVisible,
  localStore,
  onPasteMade,
  onPasteRefused,
  onVisibilityChange,
  pickFiles,
  releaseFile,
  resolveDroppedFiles,
  resolvePastedPaths,
  type IncomingShare,
  type PickedFile,
  type PickSource,
} from "../../lib/platform";

/** Why a file another app shared is not on the device (lib/platform.ts `PickedFile.refused`), in words. */
const SHARE_REFUSALS: Record<string, string> = {
  unreadable: "chat_share_file_unreadable",
  too_many: "chat_share_too_many",
  no_space: "chat_share_no_space",
};
import { createComposerDrop, fileDropAvailable, localDirectoryUsable } from "../../components/chat/fileDrop";
import { createComposerPaste, filePasteAvailable, pasteIntentAvailable, type PastedContent } from "../../components/chat/filePaste";
import type { PasteInsertion } from "../../components/chat/heldPaste";
import { createPasteQuestions } from "../../components/chat/pasteQuestions";
import { draftImageLimitMessage, modelImageNote } from "../../components/chat/imagePaste";
import { createUploadGate, formatLimit, missingReferenceIndexes, UPLOAD_MAX_FILE_BYTES, uploadFailure } from "../../components/chat/uploads";
import { currentRoute, goBackTo, locationOf, navigate, navigation, route as shownRoute, router, topicOrigin } from "../../lib/router";
import { dropComposerDrafts, keepComposerDrafts, takeComposerDrafts } from "../../lib/composerDrafts";
import { isMobile } from "../../lib/shell";
import { shortcutsEligible } from "../../lib/shortcutPolicy";
import { dismissSoftKeyboard } from "../../lib/softKeyboard";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import type { ComposerFileItem, ComposerHandle, ComposerProfileItem } from "../../components/chat/ChatComposer";
import { sameTarget, type StopTarget } from "../../components/chat/composerStop";
import type { WorkerSendOutcome } from "../../components/chat/WorkerMessageComposer";
import { popupOpen } from "../../components/ui";
import { claimStop, releaseStop, stopClaimed, taskStopKey } from "../../lib/stopRequests";
import { createEntryFocus } from "./entryFocus";
import { createOlderTopicPages } from "./olderTopics";
import type { ChatRowContext, HistoryItem } from "../../components/chat/ChatHistoryItem";
import type { SoloSource } from "../../components/chat/ChatSoloSources";
import { soloThreadRoster } from "../../components/chat/ChatSoloThread";
import type { ElevationAnswer, ElevationState } from "../../components/chat/ChatElevationCard";
import type { QuestionAnswer, QuestionState } from "../../components/chat/ChatQuestionCard";
import { hasArtifactBlock } from "../../components/chat/ChatRichContent";
import { createTopicCanvas } from "./topicCanvas";
import { parseCanvasActionMessage } from "../../lib/pluginCanvas";
import { createReceivedFiles, receivedFileKey } from "../../components/chat/ReceivedFile";
import { receivedFileTooLarge, receivedFileURL } from "../../lib/core/received-files.js";
import { keyedState } from "../../components/chat/rowState";
import { workspacePathDisplay } from "../../components/chat/workspacePath";
import {
  activityDetailKey,
  activityDetailSheetKey,
  createFocusReturn,
  findActivityDetailItem,
  firstReplyDetailKind,
  isReplyDetailKind,
  normalizeActivityDetail,
  type ActivityDetailRef,
  type ReplyDetailKind,
} from "../../components/chat/activityDetail";
import { fetchConsoleBlob, fetchEndpointBlob, saveEndpointFile, transcribeRecording, uploadPickedFile } from "../../components/chat/files";
import {
  createFilePreview,
  draftFilePreviewable,
  isBrowserFile,
  isPickedFile,
  localImageSource,
  previewFailure,
  type FilePreviewState,
  type PreviewFailure,
} from "../../components/chat/filePreview";
import { t } from "../../components/chat/i18n";
import { createVoiceInput, voiceErrorKey } from "../../components/chat/voice";
import { createVoiceConversation, followReply, NOTHING_REPLIED, type ConversationReply } from "../../components/chat/voiceConversation";
import { createCanvasVoiceController } from "../../lib/canvasVoice";
import { createTodoJobControl } from "../../components/chat/todoJob";
import { attentionWorks, isPinnedTopic, SOLO_THREAD_GROUPS, topicAttention } from "../../lib/core/solo-overview.js";
import { acknowledgeExplicitTopicView, acknowledgeViewedTopic, refreshTopicActivity, topicActivity, useTopicActivity } from "../../lib/topicActivity";
import { SystemBackScope } from "../../lib/systemBack";
import { beginTopicsPage, soloThreads as soloThreadsOfGroup, type SoloThreadGroup } from "../solo/soloWork";

const POLL_INTERVAL_MS = 1200;
const POLL_RETRY_MAX_MS = 15000;
/** How many tasks a page of a conversation asks for: opening a topic, its refreshes, and "Load older". */
const CHAT_HISTORY_LIMIT = 50;
export const DEFAULT_TOPIC_ID = "default";
export const AWARENESS_TOPIC_ID = "_awareness";
const AWARENESS_REFRESH_INTERVAL_MS = 5000;
// How often an open Solo looks again while one of its work threads runs (FT186): the thread's card
// follows its state, and its summary comes in when it ends.
const SOLO_THREADS_REFRESH_INTERVAL_MS = 3000;
// What another agent sends this one over Agent Link is kept in a topic per agent,
// "_agentlink_<instance_id>", listed apart from the person's own topics.
const AGENT_LINK_TOPIC_PREFIX = "_agentlink_";
const LOCAL_CONSOLE_ENDPOINT_REF = "ep_console_local";
/**
 * A sent message being edited (FT140): the message's row and task, where it was sent, its text (the
 * quote bar's), the files it carried (which go with the edit), and the draft the composer held
 * before, which comes back when the edit ends.
 */
interface MessageEdit {
  itemID: string;
  taskID: string;
  topicID: string;
  endpointRef: string;
  text: string;
  files: any[];
  draft: string;
}

// The trigger of a task sent from this chat. The runtime lets only such tasks ask questions.
const CONSOLE_CHAT_TRIGGER = Object.freeze({ source: "ui", event: "chat_submit", ref: "web/console/chat" });
const WORKSPACE_SIDEBAR_OPEN_STORAGE_KEY = "mistermorph_console_workspace_sidebar_open_v1";
const TOPIC_SIDEBAR_VIEW_STORAGE_KEY = "mistermorph.chat.topicSidebarView";
const TOPIC_GROUPS_COLLAPSED_STORAGE_KEY = "mistermorph.chat.topicGroupsCollapsed";
/** Whether Solo's dashboard (at the right of its conversation on a wide window) is shut. */
const SOLO_DASHBOARD_STORAGE_KEY = "mistermorph.chat.soloDashboard";
export const WORKSPACE_TAB_ID = "workspace";

/** The panel at the right of the conversation: none, or the topic and workspace panel. */
export type RightPanel = { kind: "none" } | { kind: "workspace" } | { kind: "canvas" };
const RIGHT_PANEL_NONE: RightPanel = { kind: "none" };
const RIGHT_PANEL_WORKSPACE: RightPanel = { kind: "workspace" };
const RIGHT_PANEL_CANVAS: RightPanel = { kind: "canvas" };
export const TOPIC_TAB_ID = "topic";
export type SidebarView = "date" | "tags" | "agents" | "cron";

export function agentLinkTopicContactID(topicID: unknown) {
  const id = String(topicID || "").trim();
  return id.startsWith(AGENT_LINK_TOPIC_PREFIX) ? `mm:${id.slice(AGENT_LINK_TOPIC_PREFIX.length)}` : "";
}

export function isAgentLinkTopicID(topicID: unknown) {
  return agentLinkTopicContactID(topicID) !== "";
}

function normalizeEndpointMode(raw: unknown) {
  return String(raw || "").trim().toLowerCase();
}

function rememberTopicSelection(endpointRef: string, topicID: string) {
  const id = normalizeTopicID(topicID);
  if (!id || id === AWARENESS_TOPIC_ID || isAgentLinkTopicID(id) || isCronTopicID(id)) return;
  rememberLastTopicID(endpointRef, id);
}

function composerDraftTopicID(enabled: boolean, creating: boolean, selected: string, routeTopic: string) {
  if (!enabled || creating) return "";
  return normalizeTopicID(selected) || normalizeTopicID(routeTopic);
}

function loadTopicSidebarView(): SidebarView {
  return localStore.getItem(TOPIC_SIDEBAR_VIEW_STORAGE_KEY) === "tags" ? "tags" : "date";
}

function loadCollapsedTopicGroups() {
  try {
    const raw = JSON.parse(localStore.getItem(TOPIC_GROUPS_COLLAPSED_STORAGE_KEY) || "[]");
    return new Set<string>(Array.isArray(raw) ? raw.map(String) : []);
  } catch {
    return new Set<string>();
  }
}

function workspaceDownloadFilename(entry: any) {
  return String(entry?.name || "").trim().replace(/[\\/]+/gu, "_") || "download";
}

function topicUpdatedAt(topic: any) {
  const value = Date.parse(String(topic?.updated_at || topic?.created_at || "").trim());
  return Number.isFinite(value) ? value : 0;
}

function compareTopicsNewestFirst(left: any, right: any) {
  const delta = topicUpdatedAt(right) - topicUpdatedAt(left);
  if (delta !== 0) return delta;
  const l = normalizeTopicID(left?.id);
  const r = normalizeTopicID(right?.id);
  if (l === r) return 0;
  return l < r ? 1 : -1;
}

function topicDate(topic: any) {
  const date = new Date(String(topic?.updated_at || topic?.created_at || "").trim());
  return Number.isNaN(date.getTime()) ? null : date;
}

function topicDayKey(topic: any) {
  const date = topicDate(topic);
  return date ? `${date.getFullYear()}-${date.getMonth() + 1}-${date.getDate()}` : "";
}

function topicDayLabel(topic: any) {
  const date = topicDate(topic);
  if (!date) return "";
  const today = new Date();
  const yesterday = new Date(today.getFullYear(), today.getMonth(), today.getDate() - 1);
  const sameDay = (a: Date, b: Date) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
  if (sameDay(date, today)) return t("chat_topics_today");
  if (sameDay(date, yesterday)) return t("chat_topics_yesterday");
  return formatDate(
    date,
    currentLocale(),
    date.getFullYear() === today.getFullYear() ? { month: "short", day: "numeric" } : { year: "numeric", month: "short", day: "numeric" },
  );
}

/** When a topic was last active, for the phone bar's island: today the time on a 24-hour clock (21:36), an earlier day as the lists say it. */
function lastActiveLabel(topic: any) {
  const date = topicDate(topic);
  if (!date) return "";
  const now = new Date();
  if (now.getFullYear() !== date.getFullYear() || now.getMonth() !== date.getMonth() || now.getDate() !== date.getDate()) return topicTimeLabel(topic);
  return `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
}

export function topicTimeLabel(topic: any) {
  const raw = String(topic?.updated_at || topic?.created_at || "").trim();
  if (!raw) return "";
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return raw;
  const now = new Date();
  const sameDay = now.getFullYear() === date.getFullYear() && now.getMonth() === date.getMonth() && now.getDate() === date.getDate();
  return sameDay
    ? formatDate(date, currentLocale(), { hour: "2-digit", minute: "2-digit" })
    : formatDate(date, currentLocale(), { month: "short", day: "numeric" });
}

function formatTokenCount(value: unknown) {
  const n = Number(value);
  return !Number.isFinite(n) || n <= 0 ? "-" : formatNumber(Math.round(n), currentLocale());
}

function formatUsageRatio(value: unknown) {
  const n = Number(value);
  return !Number.isFinite(n) || n < 0 ? "-" : `${(n * 100).toFixed(1)}%`;
}

function topicContextUsageRatio(context: any) {
  const used = Number(context?.used_input_tokens);
  const window = Number(context?.context_window_tokens);
  if (Number.isFinite(used) && used >= 0 && Number.isFinite(window) && window > 0) return used / window;
  const ratio = Number(context?.usage_ratio);
  return Number.isFinite(ratio) && ratio >= 0 ? ratio : null;
}

function applyDefaultHistoryDurationVisibility(items: HistoryItem[]) {
  let lastAgentIndex = -1;
  for (let i = items.length - 1; i >= 0; i -= 1) {
    if (String(items[i]?.role || "") === "agent" && String(items[i]?.durationText || "").trim()) {
      lastAgentIndex = i;
      break;
    }
  }
  let changed = false;
  const next = items.map((item, index) => {
    if (item?.durationVisibleManual === true) {
      if (item.durationVisible === (item?.durationVisible === true)) return item;
      changed = true;
      return { ...item, durationVisibleManual: true, durationVisible: item?.durationVisible === true };
    }
    const visible = index === lastAgentIndex;
    if (item.durationVisibleManual === false && item.durationVisible === visible) return item;
    changed = true;
    return { ...item, durationVisibleManual: false, durationVisible: visible };
  });
  return changed ? next : items;
}

function newHistoryID() {
  return `${Date.now()}_${Math.random().toString(16).slice(2, 10)}`;
}

export function kickerChannelLabel(mode: unknown) {
  switch (normalizeEndpointMode(mode)) {
    case "console":
      return "Console";
    case "serve":
      return "Serve";
    case "telegram":
      return "Telegram";
    case "slack":
      return "Slack";
    case "line":
      return "LINE";
    case "lark":
      return "Lark";
    case "mixin":
      return "Mixin";
    case "discord":
      return "Discord";
    case "wechat":
      return "WeChat";
    case "whatsapp":
      return "WhatsApp";
    case "bluesky":
      return "Bluesky";
    case "x":
      return "X";
    default:
      return "Endpoint";
  }
}

/** A `{ value }` view of a signal, for the tree helpers written for Vue refs. */
function refOf<T>(get: () => T, set: (value: T) => void) {
  return {
    get value() {
      return untracked(get);
    },
    set value(next: T) {
      set(next);
    },
  };
}

function errorMessage(error: unknown, fallback: string) {
  return (error as Error)?.message || fallback;
}

/** A row of the topic list: a group's heading, a topic, or a note. */
export type TopicRow =
  | { kind: "note"; key: string; text: string }
  | { kind: "group"; key: string; group: any; collapsible: boolean; collapsed: boolean }
  | { kind: "topic"; key: string; topic: any; group: any };

export type { FilePreviewState };

export function createChatController() {
  let viewActive = true;
  /** Whether the page is the one shown, not one on its way out. */
  const pageShown = SystemBackScope();

  /* ---------- the route, the endpoint ---------- */

  const mobileMode = () => isMobile();
  const routeTopicID = () => normalizeTopicID(currentRoute().params.topic_id);
  // The page's own agent, the one its address names (a page is made per agent, lib/router.ts
  // `pageInstanceKey`). Not the agent selected now: on its way out to another agent's page, that
  // is the next page's, and this one must not load it.
  const pageEndpointRef = () => endpointRefFromRouteParam(currentRoute().params.endpoint_ref);
  const selectedEndpoint = () => runtimeEndpointByRef(pageEndpointRef());
  const submitEndpointRef = computed(() => {
    const selected = selectedEndpoint();
    if (!selected) return "";
    const mapped = String(selected.submit_endpoint_ref || "").trim();
    if (mapped) return mapped;
    return selected.can_submit ? String(selected.endpoint_ref || "").trim() : "";
  });
  const submitEndpoint = () => runtimeEndpointByRef(submitEndpointRef());
  const consoleTopicsEnabled = computed(() => {
    if (!submitEndpointRef()) return false;
    const mode = submitEndpoint()?.mode || selectedEndpoint()?.mode;
    return normalizeEndpointMode(mode) === "console";
  });
  const activeAgentName = () => String(submitEndpoint()?.agent_name || "").trim() || String(selectedEndpoint()?.agent_name || "").trim();
  const displayAgentName = () => agentDisplayName(activeAgentName(), t);
  const submitBlockedMessage = () => {
    const selected = selectedEndpoint();
    if (!selected || !selected.connected || submitEndpointRef()) return "";
    return t("chat_submit_unsupported", { name: selected.name || selected.endpoint_ref || "-" });
  };
  const chatReadonly = () => Boolean(submitBlockedMessage());
  const readonlyKickerLeft = () => kickerChannelLabel(selectedEndpoint()?.mode);
  const readonlyReason = () => {
    const selected = selectedEndpoint();
    if (!selected) return "";
    return t("chat_readonly_reason", { name: selected.name || selected.endpoint_ref || "-", channel: endpointChannelLabel(selected.mode, t) });
  };

  /* ---------- state ---------- */

  const mobileTopicView = signal<"topics" | "chat">(untracked(mobileMode) && !untracked(routeTopicID) ? "topics" : "chat");
  const chatHistoryItems = signal<HistoryItem[]>([]);
  const copiedHistoryItemID = signal("");
  const copySeq = signal(0);
  const historyLoading = signal(false);
  const historyLoadingOlder = signal(false);
  const historyItemsScope = signal("");
  const historyNextCursor = signal("");
  const topics = signal<any[]>([]);
  const topicsLoading = signal(false);
  // The agent's topics, and so whether it has Solo, are known: its topic list was loaded, by the
  // page's first load or, when that failed, by whichever load brings the list after it (a retry or
  // any other: loadTopics), or it has no topics at all. Not after a load that failed: what a share
  // finds here decides where it goes (receiveShare).
  const chatLoaded = signal(false);
  const topicsNextCursor = signal("");
  // The older pages of the topic list, a press at a time (./olderTopics.ts). A page that fails says
  // so in the list's own control, which then tries it again: not in the notices.
  const olderTopics = createOlderTopicPages({
    cursor: () => untracked(topicsNextCursor),
    blocked: () => untracked(topicsLoading) || !untracked(consoleTopicsEnabled),
    fetch: async (cursor) => {
      const data = await runtimeApiFetchForEndpoint(
        untracked(submitEndpointRef),
        `/topics?limit=${encodeURIComponent(TOPIC_PAGE_LIMIT)}&cursor=${encodeURIComponent(cursor)}`,
      );
      return { items: Array.isArray(data?.items) ? data.items : [], nextCursor: String(data?.next_cursor || "").trim() };
    },
    land: (page) => {
      const known = new Set(untracked(topics).map((topic) => normalizeTopicID(topic?.id)).filter(Boolean));
      const older = page.items.filter((topic: any) => {
        const id = normalizeTopicID(topic?.id);
        if (!id || known.has(id)) return false;
        known.add(id);
        return true;
      });
      const items = [...untracked(topics), ...older];
      items.sort(compareTopicsNewestFirst);
      batch(() => {
        topics.set(items);
        topicsNextCursor.set(page.nextCursor);
      });
    },
    errorText: (error) => errorMessage(error, t("msg_load_failed")),
  });
  const topicsLoadingOlder = olderTopics.loading;
  /** Why the last older page of topics did not come ("" when it did): the list's control says so and tries again. */
  const topicsOlderError = olderTopics.error;
  // Why the conversation or the topic list could not be loaded, shown in the chat view with a
  // Refresh (ChatLoadError) rather than in the notice stack. A history failure belongs to the
  // conversation it was for (its history scope); a topic list failure to the agent.
  const historyLoadError = signal<{ scope: string; message: string } | null>(null);
  const topicsLoadError = signal("");
  // The conversation a Refresh is reloading (its history scope), while it does.
  const chatLoadRetryScope = signal<string | null>(null);
  let chatLoadRetrySeq = 0;
  // The topic the address names is selected at once, so returning to Chat shows it straight away;
  // loadTopics drops it if the agent has no such topic.
  const selectedTopicID = signal(untracked(routeTopicID));
  const creatingTopic = signal(false);
  const startedFromSoloDraft = signal(false);
  const availableCoders = signal<Record<string, boolean>>({});
  let availableCodersLoadSeq = 0;
  const topicCoderSaves = signal<Set<string>>(new Set());
  const topicCoderError = signal("");
  const showSystemTopics = signal(false);
  const topicDeleteDialogOpen = signal(false);
  const topicDeleteTarget = signal<any>(null);
  const topicDeleting = signal(false);
  const topicDeleteError = signal("");
  const topicSidebarView = signal<SidebarView>(topicSidebarViewFor(untracked(() => currentRoute().params.topic_id), loadTopicSidebarView()));
  const topicTagSaves = signal<Set<string>>(new Set());
  const topicTagsError = signal("");
  const topicNameRequests = signal<Set<string>>(new Set());
  const topicNameFailure = signal<{ key: string; message: string } | null>(null);
  const taskInput = signal("");
  // One message's request is under way (a send, an edit): the composer waits for the runtime's
  // answer to it, and no longer (claimSending).
  const sending = signal(false);
  let sendingClaim = 0;
  // Messages sent from this page, and how many had been sent when each history request under way
  // went out (requestHistory): a refresh answered by a request made before a send does not have
  // that message, and is dropped (refreshHistory).
  let historySends = 0;
  const historyAskedAt = new Map<string, number>();
  // The rows a send put on screen, and which send it was: a history answer asked for before that
  // send does not have its task, and the rows stay after it (loadHistory).
  const sentRows = new Map<string, number>();
  // The tasks the runtime took from this page, and how many messages had been sent with each: a
  // task list asked for before that cannot have the task, and says nothing about it (the live
  // snapshot keeps it, forgetLiveTasksNotIn). Kept by task, not by row as sentRows is: the rows
  // may be off screen by the time such a list answers. Until the task ends.
  const sentTasks = new Map<string, number>();
  const err = signal("");
  const workspaceDir = signal("");
  // The home directory of the host the workspaces are on (`home_dir`, from that runtime), and the
  // endpoint that reported it: a path shows `~` for it on that endpoint only.
  const workspaceHome = signal<{ endpointRef: string; dir: string } | null>(null);
  const workspaceSource = signal("none");
  const workspaceLoading = signal(false);
  const workspaceSaving = signal(false);
  const workspaceOpening = signal(false);
  const workspaceDownloading = signal(false);
  const workspaceError = signal("");
  const composerFiles = signal<ComposerFileItem[]>([]);
  const composerUploading = computed(() => composerFiles().some((item) => item.status === "uploading"));
  const composerFilesPending = computed(() => composerFiles().some((item) => item.status !== "ready"));
  const composerHasReadyAttachment = computed(() => composerFiles().some((item) => item.status === "ready") && !composerFilesPending());
  // The file preview dialog (components/chat/filePreview.ts): the composer's attachments preview
  // from the device first, sent files from the agent, and files the agent sent (`received`) from
  // the console's attachment route, saying why one cannot show.
  const preview = createFilePreview({
    fetchRemote: (item) => (item?.received ? fetchReceivedFile(item) : fetchUploadedFile(item)),
    unavailable: (reason, item) => (item?.received ? receivedPreviewError(reason) : t("chat_composer_file_preview_unavailable")),
  });
  const filePreview = preview.state;
  const topicContext = signal<any>(null);
  // The workspace panel's open state is remembered across visits (the toggles and the sheet's closing
  // change what is remembered, and a phone coming to Solo shuts it); the detail panel is never restored.
  const rightPanel = signal<RightPanel>(localStore.getItem(WORKSPACE_SIDEBAR_OPEN_STORAGE_KEY) === "true" ? RIGHT_PANEL_WORKSPACE : RIGHT_PANEL_NONE);
  const workspaceSidebarOpen = () => rightPanel().kind === "workspace";
  // The canvas sidebar takes the same place: one of the two stands there at a time.
  const canvasSidebarWanted = () => rightPanel().kind === "canvas";
  // The temporary detail panel: in the frame's workbench, docked under the window and sliding up
  // from its foot, on every screen; the workspace panel stays as it is beside it (the phone's right
  // sheet).
  const activityDetail = signal<ActivityDetailRef | null>(null, {
    equals: (a, b) => activityDetailKey(a) === activityDetailKey(b) && a?.taskID === b?.taskID,
  });
  // The entry point that takes the keyboard focus back as the detail panel closes (activityDetail.ts).
  const detailFocusReturn = createFocusReturn();
  const workspaceSidebarTabID = signal(TOPIC_TAB_ID);
  const workspaceTreeItems = signal<Record<string, any[]>>({});
  const workspaceTreeExpanded = signal<Record<string, boolean>>({ "": true });
  const workspaceTreeLoading = signal(false);
  const workspaceTreeLoadingPath = signal("");
  const workspaceTreeError = signal("");
  const workspaceTreeSelectionPath = signal("");
  const workspaceBrowserOpen = signal(false);
  const workspaceBrowserPendingMode = signal(false);
  // The drafts' files and the workspace chosen for the next message: this page's, or those kept while
  // the reader managed the workspaces (lib/composerDrafts.ts).
  const draftsEndpoint = untracked(() => endpointRefFromRouteParam(currentRoute().params.endpoint_ref));
  const drafts = takeComposerDrafts(draftsEndpoint);
  const pendingWorkspaceDir = drafts.workspaceDir;
  const composerFileDrafts = drafts.files;
  // Running tasks being followed: taskID -> { historyID, endpointRef, timer, failures }.
  const trackedTasks = new Map<string, { historyID: string; endpointRef: string; timer?: ReturnType<typeof setTimeout>; failures: number }>();
  let pollGeneration = 0;
  const streamSockets = new Map<
    string,
    {
      socket: WebSocket;
      historyID: string;
      endpointRef: string;
      closing: boolean;
      cancelFlush?: () => void;
      isDrainingDone?: () => boolean;
      isAwaitingSkillExtract?: () => boolean;
    }
  >();
  const approvalDetailAttempts = new Set<string>();
  // The approvals whose decision is on its way (by request ID): their buttons wait for the answer,
  // whatever the task's polls and reloads make of its row meanwhile.
  const approvalDecisions = signal<ReadonlySet<string>>(new Set());
  let composer: ComposerHandle | null = null;
  // Whether the empty composer is the speak bar (set with the voice input, below).
  let voiceFirst: () => boolean = () => false;
  // The focus a new topic's composer asks for as it opens (focusComposerOnEntry).
  const entryFocus = createEntryFocus(() => focusComposer());
  let historyList: ListRef | null = null;
  // Told before the page scrolls the history by itself (the list's jump button: not the reader's scrolling).
  let beforeHistoryScroll: (() => void) | null = null;
  const composerCommands = signal<any[]>([]);
  const composerCommandsLoading = signal(false);
  const composerDefaultLLMProfile = signal<any>(null);
  const composerLLMProfiles = signal<any[]>([]);
  const composerTopicLLMProfile = signal("");
  const composerLLMProfile = signal("");
  // The `privacy` route's model, while that route is set (the runtime's /llm/profiles).
  const composerPrivacyLLMProfile = signal<any>(null);
  const composerSkills = signal<any[]>([]);
  const composerSkillsLoading = signal(false);
  const composerSkillsError = signal("");
  let suppressDraftPersistence = false;
  // Editing a sent message: the composer holds the edit, its draft waits in the edit (MessageEdit).
  const messageEdit = signal<MessageEdit | null>(null);
  const rawDialogOpen = signal(false);
  const rawDialogJSON = signal("");
  let rawRevealItemID = "";
  let rawRevealCount = 0;
  let heartbeatRevealCount = 0;
  let rawRevealTimer: ReturnType<typeof setTimeout> | undefined;
  let heartbeatRevealTimer: ReturnType<typeof setTimeout> | undefined;
  let copiedHistoryTimer: ReturnType<typeof setTimeout> | undefined;
  let historyLoadVersion = 0;
  let composerCommandsLoadSeq = 0;
  let composerLLMProfilesLoadSeq = 0;
  let composerSkillsLoadSeq = 0;
  let composerFileSequence = 0;
  // The draft a drop from the file manager was made on: another conversation, and a send, begin a
  // new one, and what the host answers for a drop on an earlier one is given back (dropOnComposer).
  let composerDropGeneration = 0;
  // The topic's workspace was changed here: what was pasted for the one before is not for this one.
  let workspaceChanges = 0;
  let workspaceRequestSeq = 0;

  /* ---------- derived ---------- */

  const composerDraftScope = computed(
    () => ({
      endpointRef: String(submitEndpointRef() || "").trim(),
      topicID: composerDraftTopicID(consoleTopicsEnabled(), creatingTopic(), selectedTopicID(), routeTopicID()),
    }),
    { equals: (a, b) => a?.endpointRef === b?.endpointRef && a?.topicID === b?.topicID },
  );

  // A workspace chosen for one conversation's next message is not another's.
  if (untracked(pendingWorkspaceDir) && drafts.workspaceKey !== composerFileDraftKey(untracked(composerDraftScope))) pendingWorkspaceDir.set("");

  const activeTaskItem = computed(() => {
    const items = chatHistoryItems();
    for (let index = items.length - 1; index >= 0; index -= 1) {
      const item = items[index];
      if (
        String(item?.role || "").trim().toLowerCase() === "agent" &&
        String(item?.taskId || "").trim() !== "" &&
        !isTerminalStatus(normalizeTaskStatus(item?.status))
      ) {
        return item;
      }
    }
    return null;
  });
  const composerHasInput = computed(() => String(taskInput() || "").trim() !== "" || (!messageEdit() && composerHasReadyAttachment()));
  // A reply under way changes nothing about Send: a message sent meanwhile goes to the runtime as
  // any other, which steers the running task with it (or starts the next one once that finished).
  // The frame shows the reply runs (its border beam); Send stays Send.
  const composerRunning = computed(() => Boolean(activeTaskItem()));
  // `sending` covers one message's request only (submitTask), never the reply that follows.
  const composerDisabled = computed(() => Boolean(submitBlockedMessage()) || sending());
  // An edit sends text alone (its message's files go with it).
  const sendDisabled = computed(() => composerDisabled() || (!messageEdit() && composerFilesPending()) || !composerHasInput());
  const composerActionLabel = computed(() => {
    // Enter is named only where it sends (lib/shortcutPolicy.ts, as the composer decides it).
    const enter = shortcutsEligible() ? " (Enter)" : "";
    if (messageEdit()) return `${t("chat_message_edit_send")}${enter}`;
    return `${t("chat_action_send")}${enter}`;
  });
  const composerPlaceholder = computed(() => t("chat_input_placeholder", { name: displayAgentName() }));
  const composerAttachActive = computed(() => Boolean(pendingWorkspaceDir()));
  const composerInputHistory = computed(
    () => {
      const items = chatHistoryItems();
      const out: string[] = [];
      for (let i = items.length - 1; i >= 0; i -= 1) {
        if (String(items[i]?.role || "").trim().toLowerCase() !== "user") continue;
        const text = String(items[i]?.text || "").trim();
        if (text) out.push(text);
      }
      return out;
    },
    { equals: (a, b) => a.length === b.length && a.every((v, i) => v === b[i]) },
  );
  const mobileTopicSplitEnabled = () => consoleTopicsEnabled() && mobileMode();

  const visibleTopics = computed(() => {
    const selected = normalizeTopicID(selectedTopicID());
    const items: any[] = [];
    let awarenessTopic: any = null;
    const awarenessVisible = showSystemTopics() || selected === AWARENESS_TOPIC_ID;
    for (const topic of topics()) {
      const id = normalizeTopicID(topic?.id);
      if (!id) continue;
      if (id === AWARENESS_TOPIC_ID) {
        if (awarenessVisible) awarenessTopic = topic;
        continue;
      }
      // Solo is not in the list: the mode menu goes to it (components/chat/ChatModeMenu.tsx).
      if (isAgentLinkTopicID(id) || isCronTopicID(id) || isSoloTopicID(id)) continue;
      items.push(topic);
    }
    if (!awarenessTopic && awarenessVisible) {
      awarenessTopic = { id: AWARENESS_TOPIC_ID, title: t("chat_topic_awareness"), created_at: "", updated_at: "" };
    }
    return awarenessTopic ? [awarenessTopic, ...items] : items;
  });
  // Solo (FT186), the owner's one conversation. The runtime puts it first on the first topics page
  // however many topics are newer (consoleSoloTopics), and the Console keeps it there for the mode
  // menu, Solo mode and the way back from a thread, though no view of the topic list has a row for
  // it. A runtime from before Solo lists none, and there is no mode menu then.
  const soloTopic = computed(() => topics().find((topic) => isSoloTopicID(normalizeTopicID(topic?.id))) || null);
  // Solo counts though it has no row: with no topic beside it the list still shows, its head's mode
  // menu being the way to it.
  const hasVisibleTopics = () => visibleTopics().length > 0 || soloTopic() !== null;
  // Solo mode (lib/stores/chatModeStore.js): the chat page is Solo's conversation and the work
  // threads it started, and nothing else of the topic list; Topics mode is the list as it was. One
  // or the other. A runtime without Solo has no Solo mode, whatever this device chose.
  const soloMode = computed(() => chatModeState.mode === "solo" && consoleTopicsEnabled() && soloTopic() !== null);
  /** Whether Solo's own conversation is the one shown (not one of its threads, not a new topic). */
  const soloConversationShown = () => soloMode() && !creatingTopic() && isSoloTopicID(normalizeTopicID(selectedTopicID()));
  const cronTopics = computed(() => cronTopicsOf(topics()));
  const cronModels = signal<any>(null);
  let cronModelsLoadSeq = 0;

  async function loadCronTopicModels() {
    const seq = ++cronModelsLoadSeq;
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    if (!endpointRef) {
      cronModels.set(null);
      return;
    }
    // The TODO page's list (components/todo/todo-state.ts keeps the same answer): shown from last
    // time while it loads.
    const key = resourceKey("todo", "tasks", endpointRef);
    try {
      if (untracked(cronModels) === null) {
        const cached = peekResource(key) ?? (await readResource(key));
        if (cached !== undefined && seq === cronModelsLoadSeq && untracked(cronModels) === null) cronModels.set(cronTopicModels(cached));
      }
      const data = await runtimeApiFetchForEndpoint(endpointRef, "/todo/tasks");
      // Without its runs, as the TODO page keeps it: what ran then is not running at the next visit.
      if (data && typeof data === "object") writeResource(key, { ...data, runs: undefined }, { eager: true });
      if (seq === cronModelsLoadSeq) cronModels.set(cronTopicModels(data));
    } catch (error) {
      // The rows keep what they showed; a blank second row is better than a wrong one.
      console.warn("chat: TODO models", errorMessage(error, ""));
    }
  }

  // Loaded while the TODO list is shown: on opening it, for another agent, and when an item's topic
  // appears (a first run) or goes.
  let cronModelsEndpoint: string | undefined;
  effect(() => {
    const shown = topicSidebarView() === "cron";
    const endpointRef = String(submitEndpointRef() || "").trim();
    void cronTopics()
      .map((topic: any) => normalizeTopicID(topic?.id))
      .join("|");
    untracked(() => {
      if (endpointRef !== cronModelsEndpoint) cronModels.set(null);
      cronModelsEndpoint = endpointRef;
      if (shown) void loadCronTopicModels();
    });
  });

  function cronTopicModel(topic: any) {
    return cronTopicModelText(cronModels(), topic, {
      providerTitle: (id: string) => SETUP_PROVIDER_OPTIONS.find((item: any) => item.value === id)?.title || id,
      unscheduled: t("chat_topics_cron_item_unscheduled"),
    });
  }

  // Solo's dashboard: Solo mode's one column on a wide window (the pinned topics, the current
  // threads and the jobs at work, pages/solo/SoloDashboard.tsx). It stands at the right of Solo's
  // own conversation, and crosses to the left of a topic opened from it, where it is the page's
  // list as the topics are in Topics mode: the same column, as the reader left it (FT255). There
  // with or without any thread. At the right it is open unless the reader shut it, and the choice
  // is kept on this device. One column stands at the conversation's right at a time: the workspace
  // panel, while it is open, takes the dashboard's place there, and opening either closes the
  // other (the two toggles of the chat page's toolbar pill). At a topic's left it always stands,
  // whatever the reader chose at the right and whatever the panel does: it is the page's list and
  // holds the way back to Solo, so its toggle is not in the pill there.
  const soloDashboardWanted = signal(localStore.getItem(SOLO_DASHBOARD_STORAGE_KEY) !== "false");
  const soloDashboardAvailable = () => soloMode() && !mobileTopicSplitEnabled() && soloThreadsAtRight();
  const soloDashboardOpen = () => !soloThreadsAtRight() || (soloDashboardWanted() && !(workspaceSidebarAvailable() && (workspaceSidebarOpen() || canvasSidebarOpen())));
  const soloDashboardToggleLabel = () => (soloDashboardOpen() ? t("chat_solo_dashboard_close") : t("chat_solo_dashboard_open"));
  function setSoloDashboardWanted(open: boolean) {
    soloDashboardWanted.set(open);
    localStore.setItem(SOLO_DASHBOARD_STORAGE_KEY, open ? "true" : "false");
  }
  function toggleSoloDashboard() {
    const open = !untracked(soloDashboardOpen);
    easeRightColumns();
    batch(() => {
      // Opened at the conversation's right, it takes the workspace panel's place.
      if (open && untracked(soloThreadsAtRight) && untracked(workspaceSidebarOpen)) {
        rightPanel.set(RIGHT_PANEL_NONE);
        rememberWorkspaceSidebarOpen(false);
      } else if (open && untracked(soloThreadsAtRight) && untracked(canvasSidebarWanted)) {
        rightPanel.set(RIGHT_PANEL_NONE);
      }
      setSoloDashboardWanted(open);
    });
  }
  // Which groups of its threads the dashboard has open. `soloGroupsOpen`: those the reader opened
  // (true) or shut (false). On a wide window for as long as the page is Solo mode's, through the
  // topics opened from the dashboard and the way back; on a phone for as long as Solo's conversation
  // is the one shown, the sheet shut and opened meanwhile. Resizing the window at Solo keeps it. A
  // group not chosen about is shut, but the one that waits for the reader and the one at work are each
  // open while a thread is in it (FT227, FT371).
  const soloGroupsOpen = signal<Partial<Record<SoloThreadGroup, boolean>>>({});
  const soloGroupsDerived = computed(() =>
    (SOLO_THREAD_GROUPS as SoloThreadGroup[]).filter(
      (id) => soloGroupsOpen()[id] ?? ((id === "waiting" || id === "working") && soloThreadsOfGroup(id).length > 0),
    ),
  );
  /** The accordion's answer to a press: only what the press changed is the reader's choice. */
  function chooseSoloGroups(open: readonly SoloThreadGroup[]) {
    const now = untracked(soloGroupsDerived);
    const choice = { ...untracked(soloGroupsOpen) };
    for (const id of SOLO_THREAD_GROUPS as SoloThreadGroup[]) {
      if (open.includes(id) !== now.includes(id)) choice[id] = open.includes(id);
    }
    soloGroupsOpen.set(choice);
  }
  const soloGroupsScope = computed(() => ((mobileTopicSplitEnabled() ? soloConversationShown() : soloMode()) ? `agent ${submitEndpointRef()}` : ""));
  // Another agent, another mode, or on a phone another conversation: the choice is forgotten.
  effect(() => {
    void soloGroupsScope();
    untracked(() => soloGroupsOpen.set({}));
  });
  // Solo mode has Solo's own page whatever threads there are.
  const hasSidebarTopics = () => (soloMode() ? true : hasVisibleTopics() || cronTopics().length > 0);
  const cronRunning = () => cronRunningCount(topicActivity());
  const cronToggleLabel = () =>
    cronRunning() > 0 ? t("chat_topics_view_cron_running", { count: cronRunning() }) : t("chat_topics_view_cron");
  const cronToggleTitle = () => {
    if (topicSidebarView() !== "cron") return cronToggleLabel();
    return cronRunning() > 0 ? t("chat_topics_view_date_cron_running", { count: cronRunning() }) : t("chat_topics_view_date");
  };

  const selectedTopic = computed(() => {
    const id = normalizeTopicID(selectedTopicID());
    if (!id) return null;
    const matched = topics().find((topic) => normalizeTopicID(topic?.id) === id);
    if (matched) return matched;
    if (id === AWARENESS_TOPIC_ID) return { id: AWARENESS_TOPIC_ID, title: t("chat_topic_awareness"), created_at: "", updated_at: "" };
    return { id, title: "", created_at: "", updated_at: "" };
  });
  const hasSelectedTopic = () => normalizeTopicID(selectedTopicID()) !== "";
  /* ---------- incognito ----------
     A topic started with the incognito button on the new-topic page: the runtime keeps it in
     memory only (no journal, no memories written), runs it on the `privacy` route's model, and
     erases it when it is left. `incognitoDraft` is the button's state on the new-topic page;
     `incognitoStarted` holds the topics this view started so, until the topic list says it too. */
  const incognitoDraft = signal(false);
  const incognitoStarted = signal<Set<string>>(new Set());
  const selectedTopicIncognito = () => {
    const id = normalizeTopicID(selectedTopicID());
    return id !== "" && (selectedTopic()?.incognito === true || incognitoStarted().has(id));
  };
  // The new-topic page: no topic is open (the landing), whether New Topic was pressed or not.
  const newTopicPage = () => creatingTopic() || !hasSelectedTopic();
  const selectedTopicCoder = computed(() => (creatingTopic() ? null : topicCoder(selectedTopic())));
  /** The conversation on screen is an incognito one, or a new topic that will be. */
  const incognitoShown = computed(() => consoleTopicsEnabled() && (newTopicPage() ? incognitoDraft() : selectedTopicIncognito()));
  const draftCoderBackend = computed(() => (newTopicPage() && !incognitoShown() ? coderBackendOfProfileValue(composerLLMProfile()) : ""));
  const directCoderActive = computed(() => Boolean(selectedTopicCoder() || draftCoderBackend()));
  const composerProfileBadge = computed(() => {
    const coder = selectedTopicCoder();
    const meta = coder ? coderMeta(coder.backend) : null;
    return meta ? { title: meta.title, image: meta.logo, label: t("chat_topic_coder_label") } : null;
  });
  const topicCoderMeta = (topic: any) => {
    const coder = topicCoder(topic);
    if (coder) return coderMeta(coder.backend);
    const jobID = topicJobID(topic);
    if (jobID) {
      const entry = cronModels()?.get(jobID);
      if (entry?.coder) return coderMeta(entry.coder);
      if (!topic?.llm_provider && topic?.llm_model) return coderMetaByTitleOrBackend(topic.llm_model);
    }
    return null;
  };
  const composerVisibleCommands = computed(() => {
    const items = composerCommands();
    if (!directCoderActive()) return items;
    return items.filter((item: any) => {
      const cmd = String(item?.value || item?.insertText || item?.title || "")
        .trim()
        .split(/\s+/)[0]
        .toLowerCase();
      return cmd === "/clear" || cmd === "/stop" || cmd === "/think";
    });
  });
  const composerLLMProfileItems = computed((): ComposerProfileItem[] => {
    // An incognito conversation without a picked profile runs on the `privacy` route's model.
    const privacy = incognitoShown() ? composerPrivacyLLMProfile() : null;
    const defaults = privacy || composerDefaultLLMProfile() || {};
    const vendor = modelVendorMeta(defaults.modelName);
    const items: ComposerProfileItem[] = [
      {
        id: "chat-llm-profile-default-route",
        title: privacy ? t("chat_llm_profile_privacy") : t("chat_llm_profile_default"),
        subtitle: defaults.modelName,
        value: "",
        image: vendor.icon || undefined,
        icon: vendor.icon ? undefined : "PhCpu",
      },
      ...composerLLMProfiles().map((profile: any) => {
        const meta = modelVendorMeta(profile.modelName);
        return {
          id: `chat-llm-profile-${profile.name}`,
          title: profile.name,
          subtitle: profile.modelName,
          value: profile.name,
          image: meta.icon || undefined,
          icon: meta.icon ? undefined : "PhCpu",
        };
      }),
    ];
    if (consoleTopicsEnabled() && newTopicPage() && !incognitoShown()) {
      const installed = availableCoders();
      for (const coder of CODERS) {
        if (installed[coder.backend] !== true) continue;
        const meta = coderMeta(coder.backend);
        if (!meta) continue;
        items.push({
          id: `chat-coder-${coder.backend}`,
          title: meta.title,
          value: coderProfileValue(coder.backend),
          image: meta.logo,
        });
      }
    }
    return items;
  });
  /** The button stands on the new-topic page, where it turns the mode on, and in an incognito topic, where it leaves it. */
  const incognitoButtonShown = () =>
    consoleTopicsEnabled() && !chatReadonly() && showChatPane() && !startedFromSoloDraft() && !draftCoderBackend() && (newTopicPage() || selectedTopicIncognito());
  const incognitoButtonLabel = () => (newTopicPage() ? t("chat_incognito") : t("chat_incognito_leave"));
  function toggleIncognito() {
    if (untracked(newTopicPage)) {
      const next = !untracked(incognitoDraft);
      batch(() => {
        incognitoDraft.set(next);
        if (next && coderBackendOfProfileValue(untracked(composerLLMProfile))) {
          composerLLMProfile.set("");
        }
      });
      focusComposerOnDesktop();
      return;
    }
    // Leaving erases the conversation: asked first, in the dialog a topic is deleted with.
    if (untracked(selectedTopicIncognito)) confirmDeleteTopic();
  }
  // Who the conversation's replies are from (the line above each reply), when it is not the agent
  // itself: in Solo mode a topic's replies are its avatar's, the one at work there
  // (avatar-identity.js). Solo's own replies, and every reply outside Solo mode, are the agent's, and
  // say nothing of who wrote them.
  const replyAuthor = computed(() => {
    const topic = selectedTopic();
    const avatar = soloMode() && topic && !isSoloTopicID(normalizeTopicID(topic.id)) ? topicAvatar(topic) : null;
    if (!avatar) return null;
    const coder = topicCoder(topic)?.backend ?? "";
    return { name: avatarDisplayName(avatar, currentLocale()), profileImageStyle: avatarProfileImageStyle(avatar), ...(coder ? { coder } : {}) };
  });
  // The phone bar's island (design/floating-page-bar.md): who works in the open topic, with what
  // it does now. A topic's own avatar, in either mode; Solo's own conversation, a new topic and a
  // topic without an avatar have none (the bar's title is plain there).
  const mobileBarAvatar = computed(() => {
    const topic = creatingTopic() ? null : selectedTopic();
    const id = normalizeTopicID(topic?.id);
    const avatar = topic && id && !isSoloTopicID(id) ? topicAvatar(topic) : null;
    const name = avatar ? avatarDisplayName(avatar, currentLocale()) : "";
    if (!avatar || !name) return null;
    const coder = topicCoder(topic)?.backend ?? "";
    const working = composerRunning() || attentionWorks(topicAttention(topicActivity().get(id)));
    const time = working ? "" : lastActiveLabel(topic);
    const note = working ? t("chat_bar_avatar_working", { name }) : time ? t("chat_bar_avatar_last_active", { name, time }) : name;
    return { name, profileImageStyle: avatarProfileImageStyle(avatar), ...(coder ? { coder } : {}), note };
  });
  const mobileBarCoder = computed(() => {
    if (mobileBarAvatar()) return null;
    const topic = creatingTopic() ? null : selectedTopic();
    const id = normalizeTopicID(topic?.id);
    const coder = topic && id && !isSoloTopicID(id) ? topicCoder(topic) : null;
    const meta = coder ? coderMeta(coder.backend) : null;
    if (!meta) return null;
    const working = composerRunning() || attentionWorks(topicAttention(topicActivity().get(id)));
    const time = working ? "" : lastActiveLabel(topic);
    const note = working ? t("chat_bar_avatar_working", { name: meta.title }) : time ? t("chat_bar_avatar_last_active", { name: meta.title, time }) : meta.title;
    return { title: meta.title, logo: meta.logo, note };
  });
  const showChatPlaceholder = () => consoleTopicsEnabled() && !hasSelectedTopic() && chatHistoryItems().length === 0;
  const autoPreviewHistoryID = computed(() => {
    const items = chatHistoryItems();
    for (let i = items.length - 1; i >= 0; i -= 1) {
      const item = items[i];
      if (String(item?.role || "").trim().toLowerCase() === "agent" && normalizeTaskStatus(item?.status) === "done" && hasArtifactBlock(item?.text)) {
        return String(item?.id || "").trim();
      }
    }
    return "";
  });

  function topicTitle(topic: any) {
    const title = String(topic?.title || "").trim();
    if (title) return title;
    const id = normalizeTopicID(topic?.id);
    if (id === DEFAULT_TOPIC_ID) return t("chat_topic_default");
    if (id === AWARENESS_TOPIC_ID) return t("chat_topic_awareness");
    if (isSoloTopicID(id)) return t("chat_topic_solo");
    if (isCronTopicID(id)) return t("chat_topic_cron_untitled");
    if (isAgentLinkTopicID(id)) {
      const instanceID = agentLinkInstanceID(agentLinkTopicContactID(id));
      const endpoint = endpointState.items.find((item: any) => String(item?.instance_id || "").trim() === instanceID);
      return String(endpoint?.agent_name || endpoint?.name || "").trim() || t("chat_topic_agent_untitled");
    }
    return t("chat_topic_untitled");
  }

  const mobileBarTitle = () => {
    const newTitle = () => (startedFromSoloDraft() ? t("solo_thread_new") : t("chat_topic_new"));
    if (!mobileTopicSplitEnabled()) return t("chat_title");
    if (!hasSidebarTopics()) return creatingTopic() ? newTitle() : t("chat_title");
    if (mobileTopicView() === "topics" && !soloMode()) return t("chat_topics_title");
    if (creatingTopic()) return newTitle();
    return selectedTopic() ? topicTitle(selectedTopic()) : t("chat_title");
  };
  // In Solo mode a phone shows a conversation always: Solo's, which is the page itself (no way
  // back from it), or one of its threads over it; the threads are listed in a sheet, not a view.
  // With nothing chosen yet (the page has just come, or its topics have) it is Solo's, opened in
  // the same turn: no topic is over it, so the bottom navigation never steps aside in between.
  const soloComing = () => !creatingTopic() && !normalizeTopicID(selectedTopicID()) && !routeTopicID();
  const mobileShowBack = () =>
    soloMode()
      ? mobileTopicSplitEnabled() && !soloConversationShown() && !soloComing()
      : mobileTopicSplitEnabled() && hasSidebarTopics() && mobileTopicView() === "chat";
  const showTopicSidebar = () => {
    if (!consoleTopicsEnabled()) return false;
    // On a wide window the list; in Solo mode that is its dashboard, in either place, unless it is shut.
    if (!mobileTopicSplitEnabled()) return hasSidebarTopics() && !(soloMode() && !soloDashboardOpen());
    if (soloMode()) return false;
    return mobileTopicView() === "topics";
  };
  const showChatPane = () => !mobileTopicSplitEnabled() || soloMode() || mobileTopicView() === "chat";
  /** Solo mode on a wide window: the dashboard stands at the conversation's right while it is Solo's own, and is the list at its left once a topic is open. */
  const soloThreadsAtRight = () => soloConversationShown() && !mobileTopicSplitEnabled();

  const workspaceTopicID = computed(() => {
    if (!consoleTopicsEnabled() || creatingTopic()) return "";
    const id = normalizeTopicID(selectedTopicID());
    return !id || id === AWARENESS_TOPIC_ID ? "" : id;
  });
  const workspaceSidebarAvailable = () => Boolean(workspaceTopicID());
  const draftCanvasAvailable = () =>
    consoleTopicsEnabled() &&
    !workspaceTopicID() &&
    !directCoderActive() &&
    normalizeTopicID(selectedTopicID()) !== AWARENESS_TOPIC_ID;
  const canvasSidebarAvailable = () => (workspaceSidebarAvailable() && !selectedTopicCoder()) || draftCanvasAvailable();
  const desktopWorkspaceSidebarVisible = () => workspaceSidebarAvailable() && !mobileMode() && showChatPane() && workspaceSidebarOpen();
  const mobileWorkspaceSidebarVisible = () => workspaceSidebarAvailable() && mobileMode() && showChatPane() && workspaceSidebarOpen();
  /** Whether the details show (in the frame's workbench, on every screen). */
  const activityDetailVisible = () => activityDetail() !== null && showChatPane();
  /** Whether a column stands at the right of the conversation (wide windows). */
  const desktopCanvasSidebarVisible = () => !mobileMode() && showChatPane() && canvasSidebarOpen();
  const mobileCanvasSidebarVisible = () => mobileMode() && showChatPane() && canvasSidebarOpen();
  const desktopRightPanelVisible = () => desktopWorkspaceSidebarVisible() || desktopCanvasSidebarVisible();
  /** What the workbench shows of the details, as a key that stays stable across reply detail tabs. */
  const detailSheetKey = () => activityDetailSheetKey(activityDetail());
  /** Whether one of the page's dialogs is open (Escape is theirs then, not the detail panel's). */
  const pageDialogOpen = () =>
    rawDialogOpen() || filePreview().open || topicDeleteDialogOpen() || topicRename.open() || workspaceBrowserOpen();
  /** The reply the detail panel shows, read live from the history (null once it is gone). */
  const activityDetailItem = computed(() => findActivityDetailItem(chatHistoryItems(), activityDetail()));
  /** What a reply answers: the message before it, on one line. */
  const activityDetailContextOf = (item: HistoryItem | null) => {
    if (!item) return "";
    const items = chatHistoryItems();
    for (let index = items.indexOf(item) - 1; index >= 0; index -= 1) {
      if (String(items[index]?.role || "").trim().toLowerCase() === "user") return String(items[index]?.text || "").replace(/\s+/g, " ").trim();
    }
    return "";
  };
  /** What the detail panel's reply answers. */
  const activityDetailContext = () => activityDetailContextOf(activityDetailItem());
  // The workbench keeps the details it showed while it slides out: closing them leaves what it
  // showed until it has gone. Only opening it again changes what it shows.
  const workbenchDetail = signal<ActivityDetailRef | null>(null);
  effect(() => {
    const detail = activityDetailVisible() ? activityDetail() : null;
    if (detail) untracked(() => workbenchDetail.set(detail));
  });
  /** The reply the workbench shows, live (also while it goes out). */
  const workbenchDetailItem = computed(() => findActivityDetailItem(chatHistoryItems(), workbenchDetail()));
  // Consecutive topics of one local day share a date heading.
  const topicDayGroups = computed(() => {
    const groups: any[] = [];
    for (const topic of splitPinnedTopics(visibleTopics()).rest) {
      const dayKey = topicDayKey(topic);
      const last = groups[groups.length - 1];
      if (last && last.dayKey === dayKey) last.topics.push(topic);
      else groups.push({ key: `${dayKey}:${normalizeTopicID(topic?.id)}`, dayKey, label: topicDayLabel(topic), topics: [topic] });
    }
    return groups;
  });

  // How the tag view is arranged, kept by the runtime (GET/PUT /topics/layout). A runtime without it
  // shows the default order.
  const topicLayout = signal<any>(normalizeTopicLayout(null));
  const topicLayoutSupported = signal(false);
  let topicLayoutEndpoint: string | null = null;
  // The agent whose layout the runtime gave in this visit: its changes are kept as the last answer.
  let topicLayoutKept: string | null = null;
  const topicLayoutKey = (endpointRef: string) => resourceKey("chat", "topic-layout", endpointRef);

  async function loadTopicLayout() {
    const endpointRef = untracked(submitEndpointRef);
    topicLayoutEndpoint = endpointRef;
    topicLayoutKept = null;
    // Last time's layout while the runtime answers, so the tag view opens arranged.
    const cached = peekResource(topicLayoutKey(endpointRef)) ?? (await readResource(topicLayoutKey(endpointRef)));
    if (untracked(submitEndpointRef) !== endpointRef || topicLayoutEndpoint !== endpointRef) return;
    if (cached !== undefined) {
      batch(() => {
        topicLayout.set(normalizeTopicLayout(cached));
        topicLayoutSupported.set(true);
      });
    }
    try {
      const data = await runtimeApiFetchForEndpoint(endpointRef, "/topics/layout");
      if (untracked(submitEndpointRef) !== endpointRef) return;
      batch(() => {
        topicLayout.set(normalizeTopicLayout(data));
        topicLayoutSupported.set(true);
      });
      topicLayoutKept = endpointRef;
      writeResource(topicLayoutKey(endpointRef), untracked(topicLayout), { eager: true });
    } catch (error) {
      if (untracked(submitEndpointRef) !== endpointRef) return;
      // The network failing says nothing about the runtime: last time's layout stays.
      if (cached !== undefined && transientRequestError(error)) return;
      batch(() => {
        topicLayout.set(normalizeTopicLayout(null));
        topicLayoutSupported.set(false);
      });
    }
  }
  // A group or a topic the user moved: the layout as it is now is what the next visit opens with.
  effect(() => {
    const layout = topicLayout();
    untracked(() => {
      if (topicLayoutKept && topicLayoutKept === submitEndpointRef()) writeResource(topicLayoutKey(topicLayoutKept), layout, { eager: true });
    });
  });

  const topicTagGroups = computed(() =>
    arrangeTopicGroups(groupTopicsByTag(visibleTopics(), { pinned: t("chat_topics_pinned"), untagged: t("chat_topics_untagged") }), topicLayout()),
  );
  const pinnedTopicGroup = computed(() => {
    const { pinned } = splitPinnedTopics(visibleTopics());
    return pinned.length > 0
      ? { key: "pinned", label: t("chat_topics_pinned"), topics: orderGroupTopics(pinned, topicLayout().topic_order.pinned), pinned: true, drop: { kind: "pin" } }
      : null;
  });
  const agentTopics = computed(() =>
    topics()
      .filter((topic) => isAgentLinkTopicID(normalizeTopicID(topic?.id)))
      .sort((a, b) => String(b?.updated_at || "").localeCompare(String(a?.updated_at || ""))),
  );
  const topicSidebarGroups = computed((): any[] => {
    if (topicSidebarView() === "agents") return agentTopics().length > 0 ? [{ key: "agents", label: "", topics: agentTopics() }] : [];
    if (topicSidebarView() === "cron") return cronSidebarGroups(topics());
    if (topicSidebarView() === "tags") return topicTagGroups();
    return pinnedTopicGroup() ? [pinnedTopicGroup(), ...topicDayGroups()] : topicDayGroups();
  });
  const knownTags = computed(() => knownTopicTags(topics()));
  const selectedTopicOrdinaryTags = () => ordinaryTopicTags(selectedTopic());
  const selectedTopicPinned = () => topicPinned(selectedTopic());
  const topicTagsAvailable = () =>
    Boolean(workspaceTopicID()) &&
    !isAgentLinkTopicID(workspaceTopicID()) &&
    !isCronTopicID(workspaceTopicID()) &&
    !isSoloTopicID(workspaceTopicID()) &&
    topics().some((topic) => normalizeTopicID(topic?.id) === normalizeTopicID(workspaceTopicID()));
  const topicTagsSaving = () => topicTagSaves().has(normalizeTopicID(workspaceTopicID()));
  /** A save of this topic's tags is under way. */
  const topicTagSaving = (topic: any) => topicTagSaves().has(normalizeTopicID(topic?.id));

  // The agents' and TODO items' lists are a look aside, so the next visit opens on the date or tag
  // list again.
  function setTopicSidebarView(view: SidebarView) {
    const next: SidebarView = view === "tags" || view === "agents" || view === "cron" ? view : "date";
    topicSidebarView.set(next);
    if (next !== "agents" && next !== "cron") localStore.setItem(TOPIC_SIDEBAR_VIEW_STORAGE_KEY, next);
  }

  const topicAgentContact = (topic: any) => ({ contact_id: agentLinkTopicContactID(normalizeTopicID(topic?.id)) });
  const topicAgentProfileImage = (topic: any) => agentLinkProfileImageURL(topicAgentContact(topic), endpointState.items);
  const findTopic = (id: string) => untracked(topics).find((topic) => normalizeTopicID(topic?.id) === id) || null;

  // Saves a topic's whole tag list: shown at once, back if the save fails; one save per topic. With
  // `confirmed` the list changes only once the runtime has saved it, and a failure is a notice
  // whichever topic is open (a drop in the topic list, whose topic's panel may be closed).
  async function saveTopicTags(rawTopicID: string, nextTags: string[], options: { confirmed?: boolean } = {}) {
    const topicID = normalizeTopicID(rawTopicID);
    const endpointRef = untracked(submitEndpointRef);
    const topic = findTopic(topicID);
    if (!topic || untracked(topicTagSaves).has(topicID) || sameTopicTags(topicTags(topic), nextTags)) return false;
    const previous = topicTags(topic);
    const applyTags = (tags: string[]) =>
      topics.update((list) => list.map((item) => (normalizeTopicID(item?.id) === topicID ? { ...item, tags: [...tags] } : item)));
    if (!options.confirmed) applyTags(nextTags);
    topicTagSaves.update((saves) => new Set([...saves, topicID]));
    if (topicID === normalizeTopicID(untracked(workspaceTopicID))) topicTagsError.set("");
    try {
      const updated = await runtimeApiFetchForEndpoint(endpointRef, `/topics/${encodeURIComponent(topicID)}/tags`, {
        method: "PUT",
        body: { tags: nextTags },
      });
      // The runtime answers with the topic as saved; one without its tags saved what was sent.
      if (untracked(submitEndpointRef) === endpointRef) applyTags(Array.isArray(updated?.tags) ? topicTags(updated) : nextTags);
      return true;
    } catch (error) {
      if (untracked(submitEndpointRef) !== endpointRef) return false;
      if (!options.confirmed) applyTags(previous);
      const message = errorMessage(error, t("chat_topic_tags_failed"));
      if (!options.confirmed && topicID === normalizeTopicID(untracked(workspaceTopicID))) topicTagsError.set(message);
      else pushNotice({ type: "error", text: message });
      return false;
    } finally {
      topicTagSaves.update((saves) => {
        const next = new Set(saves);
        next.delete(topicID);
        return next;
      });
    }
  }

  // Dragging a topic onto a tag group in the tag view adds that group's tag to the topic's own
  // (pages/chat/topicDrag.ts). Only tag groups take a drop: not the pinned or untagged group, nor a
  // group whose tag the topic has already, nor any while the topic has its most tags, is saving, or
  // is an agent's or a TODO item's.
  function topicDropTags(topic: any, group: any): string[] | null {
    const id = normalizeTopicID(topic?.id);
    if (topicSidebarView() !== "tags" || group?.drop?.kind !== "tag") return null;
    if (!id || isAgentLinkTopicID(id) || isCronTopicID(id) || isSoloTopicID(id) || topicTagSaves().has(id)) return null;
    const current = topics().find((item) => normalizeTopicID(item?.id) === id);
    return current ? tagsAfterDrop(current, group.drop) : null;
  }
  const topicCanDrop = (topic: any, group: any) => topicDropTags(topic, group) !== null;
  /** Drops the topic on the group: saves the tags it then has, and lists them once saved. */
  function dropTopicOnGroup(topic: any, group: any) {
    const next = untracked(() => topicDropTags(topic, group));
    if (!next) return Promise.resolve(false);
    return saveTopicTags(topic.id, next, { confirmed: true });
  }

  const saveSelectedTopicTags = (tags: string[]) => saveTopicTags(untracked(workspaceTopicID), withPinned(tags, untracked(selectedTopicPinned)));
  function setSelectedTopicPinned(pinned: boolean) {
    const id = normalizeTopicID(untracked(workspaceTopicID));
    // Pinning from the open conversation is an interaction with its shown replies. Not so for
    // pinning by dragging an unattended topic in the list (saveTopicTags itself changes no read state).
    if (pinned && untracked(historyItemsScope) === historyScope()) {
      acknowledgeShownReplies(untracked(submitEndpointRef), id, untracked(chatHistoryItems));
    }
    return saveTopicTags(id, withPinned(untracked(selectedTopicOrdinaryTags), pinned));
  }

  // Tag groups, and the pinned group in either view, fold to their heading.
  const collapsedTopicGroups = signal(loadCollapsedTopicGroups());
  const topicGroupCollapsible = (group: any) => Boolean(group?.label) && (topicSidebarView() === "tags" || group.pinned);
  const topicGroupCollapsed = (group: any) => topicGroupCollapsible(group) && collapsedTopicGroups().has(group.key);

  function toggleTopicGroup(group: any) {
    // While a search lasts every matching group is open and its heading is no toggle.
    if (untracked(topicSearching) || !untracked(() => topicGroupCollapsible(group))) return;
    const keys = new Set(untracked(collapsedTopicGroups));
    if (keys.has(group.key)) keys.delete(group.key);
    else keys.add(group.key);
    collapsedTopicGroups.set(keys);
    localStore.setItem(TOPIC_GROUPS_COLLAPSED_STORAGE_KEY, JSON.stringify([...keys]));
  }

  // The sidebar's search: a filter on the titles (as the rows show them, fallbacks included) of
  // the loaded topics in the current view. It asks the runtime for nothing; older topics join it
  // once loaded. It lives as long as the page and is not saved.
  const topicSearch = signal("");
  const topicSearchQuery = computed(() => topicSearch().trim().toLowerCase());
  const topicSearching = () => topicSearchQuery() !== "";
  const setTopicSearch = (value: string) => topicSearch.set(String(value ?? ""));
  // On a touch phone the search hides until the topic list is pulled down from its top
  // (components/shared/pullSearch.ts); once shown it stays while the page lives, the sidebar
  // being rebuilt each time the phone comes back from a topic.
  const topicSearchRevealed = signal(false);
  const topicMatchesSearch = (topic: any, query: string) => !query || topicTitle(topic).toLowerCase().includes(query);

  // The current view's groups with only the matching topics, before they become rows: a group
  // without a match goes, and a folded group with one opens while the search lasts (its saved
  // fold stays as it was).
  const searchedTopicGroups = computed((): any[] => {
    const query = topicSearchQuery();
    const groups = topicSidebarGroups();
    if (!query) return groups;
    const out: any[] = [];
    for (const group of groups) {
      const matches = (group.topics || []).filter((topic: any) => topicMatchesSearch(topic, query));
      if (matches.length > 0) out.push({ ...group, topics: matches });
    }
    return out;
  });

  /** The topic list as rows for the virtualized list: notes, group headings, topics. */
  const topicRows = computed((): TopicRow[] => {
    const rows: TopicRow[] = [];
    const view = topicSidebarView();
    const searching = topicSearching();
    const groups = searchedTopicGroups();
    if (view === "agents" && agentTopics().length === 0) rows.push({ kind: "note", key: "note:agents", text: t("chat_topics_agents_empty") });
    if (view === "cron" && cronTopics().length === 0) rows.push({ kind: "note", key: "note:cron", text: t("chat_topics_cron_empty") });
    if (searching && groups.length === 0 && topicSidebarGroups().some((group) => (group.topics || []).length > 0)) {
      rows.push({ kind: "note", key: "note:search-empty", text: t("chat_topics_search_empty", { query: topicSearch().trim() }) });
      if (topicsNextCursor()) rows.push({ kind: "note", key: "note:search-older", text: t("chat_topics_search_older") });
    }
    for (const group of groups) {
      const collapsible = !searching && topicGroupCollapsible(group);
      const collapsed = collapsible && topicGroupCollapsed(group);
      if (group.label) rows.push({ kind: "group", key: `group:${group.key}`, group, collapsible, collapsed });
      if (collapsed) continue;
      for (const topic of group.topics) rows.push({ kind: "topic", key: `topic:${group.key}:${normalizeTopicID(topic?.id)}`, topic, group });
    }
    return rows;
  });

  const deskTitle = () =>
    creatingTopic() || !hasSelectedTopic() || !selectedTopic()
      ? startedFromSoloDraft()
        ? t("solo_thread_new")
        : t("chat_topic_new")
      : topicTitle(selectedTopic());
  const selectedTopicIsAgent = () => isAgentLinkTopicID(normalizeTopicID(selectedTopicID()));
  const selectedTopicIsCron = () => isCronTopicID(normalizeTopicID(selectedTopicID()));
  const selectedTopicIsReserved = () => {
    const id = normalizeTopicID(selectedTopicID());
    return id === DEFAULT_TOPIC_ID || id === AWARENESS_TOPIC_ID || isSoloTopicID(id) || selectedTopicIsAgent() || selectedTopicIsCron();
  };
  const topicDeleteAvailable = () => Boolean(workspaceTopicID()) && !selectedTopicIsReserved();
  const topicDeleteDisabled = () => !topicDeleteAvailable() || topicDeleting();
  // A person's own topic is renamed through the rename dialog, which also offers a generated name.
  // A TODO item's topic has no delete and no rename (its title is the item's), but its generated
  // icon can be redone.
  const topicRenameAvailable = () => topicDeleteAvailable();
  const topicRegenerateAvailable = () => Boolean(workspaceTopicID()) && selectedTopicIsCron();
  const topicRegenerateLabel = () => t("chat_topic_regenerate_icon_action");

  // A TODO item's topic ("_cron_<job id>") has the item's toolbar where a topic has its composer
  // (components/chat/TodoJobBar.tsx): Start or Stop a run, and View Job. The item is the job the
  // topic names (its job_id, or from an earlier agent the job ID in the topic's own ID), on the agent
  // the topic belongs to; the topic's activity changing (a run started or ended, from here or
  // anywhere) asks the runtime again at once.
  // Only while the conversation shows (on a phone the topic list can be up with the topic selected).
  const todoJobTaskID = () => (selectedTopicIsCron() && !creatingTopic() && showChatPane() ? topicJobID(selectedTopic()) : "");
  const todoJob = createTodoJobControl({
    endpointRef: () => (consoleTopicsEnabled() ? submitEndpointRef() : ""),
    taskID: todoJobTaskID,
    activity: () => {
      const item = topicActivity().get(normalizeTopicID(selectedTopicID()));
      return item ? `${item.status}:${item.running}:${item.cronRunning || 0}` : "";
    },
    fetch: (endpointRef, path, options) => runtimeApiFetchForEndpoint(endpointRef, path, options as never),
    visible: () => isVisible(),
  });

  // View Job: the item on the TODO page of the agent that runs it, by its ID (`/todo?task=<id>`).
  function viewTodoJob() {
    const id = untracked(todoJob.jobID);
    const endpointRef = untracked(todoJob.endpointRef);
    if (!id || !endpointRef || !untracked(todoJob.canView)) return;
    void router.push(endpointRoutePath(endpointRef, locationOf("/todo", { task: id })));
  }
  effect(() => {
    void workspaceTopicID();
    untracked(() => {
      topicTagsError.set("");
      topicCoderError.set("");
    });
  });
  const topicNameRequestKey = () => JSON.stringify([submitEndpointRef(), selectedTopicID()]);
  const topicRegenerating = () => topicNameRequests().has(topicNameRequestKey());
  const topicRegenerateError = () => (topicNameFailure()?.key === topicNameRequestKey() ? topicNameFailure()!.message : "");
  /** Whether the open topic has something to name it from: a message that is not a command. */
  const selectedTopicHasConversation = () =>
    !historyLoading() &&
    (Boolean(historyNextCursor()) ||
      chatHistoryItems().some(
        (item) =>
          item.role === "user" &&
          item.topicID === selectedTopicID() &&
          String(item.text || "").trim() &&
          !String(item.text || "").trim().startsWith("/"),
      ));
  const topicRegenerateDisabled = () => !topicRegenerateAvailable() || topicDeleting() || topicRegenerating() || !selectedTopicHasConversation();
  const topicRename = createTopicRename({
    suggest: (endpointRef, topicID) =>
      runtimeApiFetchForEndpoint(endpointRef, `/topics/${encodeURIComponent(topicID)}/title-suggestion`, { method: "POST" }),
    save: (endpointRef, topicID, title) =>
      runtimeApiFetchForEndpoint(endpointRef, `/topics/${encodeURIComponent(topicID)}/title`, { method: "PUT", body: { title } }),
    onSaved: (session, updated) => applyRenamedTopic(session, updated),
    messages: () => ({ empty: t("chat_topic_rename_empty"), saveFailed: t("chat_topic_rename_failed"), suggestFailed: t("chat_topic_regenerate_failed") }),
  });
  const topicRenameDisabled = () => !topicRenameAvailable() || topicDeleting() || topicRename.open();
  const topicRenameRegenerateDisabled = () =>
    selectedTopicCoder() !== null || !topicRename.open() || topicRename.suggesting() || topicRename.saving() || !selectedTopicHasConversation();
  // The dialog belongs to the topic and runtime it was opened for: it goes when either changes.
  effect(() => {
    const current = topicRename.session();
    if (!current) return;
    const endpointRef = submitEndpointRef();
    const topicID = workspaceTopicID();
    if (endpointRef !== current.endpointRef || topicID !== current.topicID || !topicRenameAvailable()) {
      untracked(() => topicRename.close({ force: true }));
    }
  });
  const topicPropertyRows = () => {
    const topic = selectedTopic();
    if (!topic) return [];
    return [
      { key: "created", label: t("chat_topic_created_label"), value: formatShortTime(topic.created_at), title: formatTime(topic.created_at) },
      { key: "updated", label: t("chat_topic_updated_label"), value: formatShortTime(topic.updated_at), title: formatTime(topic.updated_at) },
    ];
  };
  const topicContextProgress = computed(() => {
    if (selectedTopicCoder() !== null) return null;
    const context = topicContext() && typeof topicContext() === "object" ? topicContext() : null;
    if (!context?.available) return null;
    const ratio = topicContextUsageRatio(context);
    if (ratio === null) {
      // The window size is unknown: the tokens used, without a meter.
      const used = Number(context.used_input_tokens);
      if (!Number.isFinite(used) || used <= 0) return null;
      const label = formatTokenCount(used);
      return { label, title: `${label} · ${t("chat_topic_context_window_unknown")}`, meter: null as any, fill: 0, unknownWindow: true };
    }
    const label = formatUsageRatio(ratio);
    const meter = contextMeter(context);
    if (!meter) return { label, title: `${t("chat_topic_context_ratio_label")}: ${label}`, meter: null as any, fill: Math.min(ratio, 1), unknownWindow: false };
    const parts = [
      `${t("chat_topic_context_cached_label")}: ${formatTokenCount(meter.cached)}`,
      `${t("chat_topic_context_new_label")}: ${formatTokenCount(meter.fresh)}`,
      `${t("chat_topic_context_free_label")}: ${formatTokenCount(meter.free)}`,
    ];
    if (meter.trigger) parts.push(`${t("chat_topic_context_compacts_label")}: ${formatTokenCount(meter.trigger)}`);
    return {
      label,
      meter,
      fill: Math.min(meter.ratio, 1),
      unknownWindow: false,
      title: `${t("chat_topic_context_ratio_label")}: ${label} (${formatTokenCount(meter.used)} / ${formatTokenCount(meter.window)})\n${parts.join("\n")}`,
    };
  });

  function openContextInspector() {
    const id = normalizeTopicID(untracked(workspaceTopicID));
    if (id) void router.push(endpointRoutePath(endpointState.selectedRef, `/chat/${encodeURIComponent(id)}/context`));
  }

  const topicDeleteIncognito = () => {
    const id = normalizeTopicID(topicDeleteTarget()?.id || selectedTopicID());
    return id !== "" && (topics().some((topic) => normalizeTopicID(topic?.id) === id && topic?.incognito === true) || incognitoStarted().has(id));
  };
  const topicDeleteDialogText = () =>
    topicDeleteIncognito() ? t("chat_incognito_leave_confirm") : t("chat_topic_delete_confirm", { title: topicTitle(topicDeleteTarget() || selectedTopic() || {}) });
  const workspaceReady = () => Boolean(submitEndpointRef() && workspaceTopicID());
  const workspaceBusy = () => workspaceLoading() || workspaceSaving();
  const workspaceHintText = () => {
    if (workspaceTopicID()) {
      if (!String(workspaceDir() || "").trim()) return t("chat_workspace_hint_empty");
      if (workspaceSource() === "default") return t("chat_workspace_hint_default");
      if (workspaceSource() === "todo") return t("chat_workspace_hint_todo");
      return "";
    }
    if (creatingTopic()) return t("chat_workspace_hint_needs_topic");
    if (normalizeTopicID(selectedTopicID()) === AWARENESS_TOPIC_ID) return t("chat_workspace_hint_system_topic");
    return t("chat_workspace_hint_no_topic");
  };
  const workspaceAttachDisabled = () => !workspaceReady() || workspaceBusy();
  const composerWorkspaceAttachDisabled = () => !String(submitEndpointRef() || "").trim() || workspaceBusy();
  const composerAddDisabled = () => composerDisabled() || Boolean(messageEdit()) || !String(submitEndpointRef() || "").trim();
  const workspaceDetachDisabled = () =>
    !workspaceReady() || workspaceBusy() || workspaceSource() !== "attachment" || String(workspaceDir() || "").trim() === "";
  /** The home directory of the host the selected endpoint's workspaces are on; "" when it did not say. */
  const workspaceHomeDir = () => {
    const home = workspaceHome();
    return home && home.endpointRef === String(submitEndpointRef() || "").trim() ? home.dir : "";
  };
  /** The workspace path as the panel writes it: the host's home as `~`, and where its last part starts. */
  const workspaceDirDisplay = () => workspacePathDisplay(workspaceDir(), workspaceHomeDir());
  // A TODO item's topic shows the workspace its runs use, read-only, and only when there is one.
  const workspaceTabAvailable = () => !selectedTopicIsCron() || Boolean(String(workspaceDir() || "").trim());
  // The conversation's canvas (topicCanvas.ts): the page of a plugin it used, in a tab of the panel.
  const canvas = createTopicCanvas({
    endpointRef: () => submitEndpointRef(),
    topicID: () => (selectedTopicCoder() ? "" : workspaceTopicID()),
    draftAllowed: () => draftCanvasAvailable(),
    onOpenDraft: () => {
      if (!untracked(workspaceTopicID) && !untracked(creatingTopic)) {
        creatingTopic.set(true);
        syncMobileTopicView({ preferChat: true });
      }
    },
    items: () => chatHistoryItems(),
    stored: () => (Array.isArray((selectedTopic() as any)?.plugins) ? (selectedTopic() as any).plugins : null),
    save: (topicID, names, asked) => void saveTopicPlugins(topicID, names, asked),
    replyDone: (item) => String(item?.role || "").trim().toLowerCase() === "agent" && normalizeTaskStatus(item?.status) === "done",
    replyRunning: (item) => String(item?.role || "").trim().toLowerCase() === "agent" && !isTerminalStatus(normalizeTaskStatus(item?.status)),
    shown: () => canvasSidebarOpen(),
    show: (expand) => showCanvasSidebar(expand),
  });
  // Keeps the plugins loaded in a topic with the topic (PUT /topics/<id>/plugins), as its tags are
  // kept. The canvases show the new list at once and keep it while the page is open; a save that
  // fails is said only when the person asked for the change (a reply loading one says nothing).
  async function saveTopicPlugins(rawTopicID: string, names: string[], asked: boolean) {
    const topicID = normalizeTopicID(rawTopicID);
    const endpointRef = untracked(submitEndpointRef);
    if (!topicID || !endpointRef) return;
    try {
      const updated = await runtimeApiFetchForEndpoint(endpointRef, `/topics/${encodeURIComponent(topicID)}/plugins`, {
        method: "PUT",
        body: { plugins: names },
      });
      if (untracked(submitEndpointRef) !== endpointRef) return;
      const saved = Array.isArray(updated?.plugins) ? updated.plugins.map((name: unknown) => String(name || "").trim()).filter(Boolean) : names;
      topics.update((list) => list.map((item) => (normalizeTopicID(item?.id) === topicID ? { ...item, plugins: saved } : item)));
    } catch (error) {
      if (isSoloTopicID(topicID) && (error as { status?: number })?.status === 404) return;
      if (asked && untracked(submitEndpointRef) === endpointRef) pushNotice({ type: "error", text: errorMessage(error, t("chat_topic_plugins_failed")) });
    }
  }
  /** The composer's Plugins entry: the dialog that loads the agent's plugins in the conversation. */
  const topicPluginsOpen = signal(false);
  const topicPluginsAvailable = () => canvasSidebarAvailable() && canvas.catalog().length > 0;
  const topicCoderSaving = () => topicCoderSaves().has(normalizeTopicID(workspaceTopicID()));

  async function updateSelectedTopicCoder(body: { bypass_approvals?: boolean; reset_session?: boolean }) {
    const topicID = normalizeTopicID(untracked(workspaceTopicID));
    const endpointRef = untracked(submitEndpointRef);
    const topic = findTopic(topicID);
    if (!topicID || !endpointRef || !topic || !topicCoder(topic) || untracked(topicCoderSaves).has(topicID)) return false;
    topicCoderSaves.update((saves) => new Set([...saves, topicID]));
    topicCoderError.set("");
    try {
      const updated = await runtimeApiFetchForEndpoint(endpointRef, `/topics/${encodeURIComponent(topicID)}/coder`, {
        method: "PUT",
        body,
      });
      if (untracked(submitEndpointRef) === endpointRef && updated && typeof updated === "object") {
        topics.update((list) => list.map((item) => (normalizeTopicID(item?.id) === topicID ? { ...item, ...updated } : item)));
      }
      return true;
    } catch (error) {
      if (untracked(submitEndpointRef) === endpointRef) {
        topicCoderError.set(errorMessage(error, t("chat_topic_coder_update_failed")));
      }
      return false;
    } finally {
      topicCoderSaves.update((saves) => {
        const next = new Set(saves);
        next.delete(topicID);
        return next;
      });
    }
  }

  const setSelectedTopicCoderBypass = (bypass: boolean) => updateSelectedTopicCoder({ bypass_approvals: bypass });
  const resetSelectedTopicCoderSession = () => updateSelectedTopicCoder({ reset_session: true });
  function openTopicPlugins() {
    if (!untracked(canvasSidebarAvailable)) return;
    canvas.refresh();
    topicPluginsOpen.set(true);
  }
  /** The switch of a plugin in that dialog: loaded, its page opens beside the conversation. */
  function setTopicPlugin(name: string, on: boolean) {
    if (on) canvas.open(name);
    else canvas.unload(name);
  }
  /** The canvas sidebar is there: asked for, beside a conversation that has a canvas. */
  function canvasSidebarOpen() {
    return canvasSidebarWanted() && canvasSidebarAvailable() && canvas.available();
  }
  const canvasMaximized = signal(false);
  const desktopCanvasMaximized = () => desktopCanvasSidebarVisible() && canvasMaximized();
  function toggleCanvasMaximized() {
    if (!untracked(desktopCanvasSidebarVisible)) return;
    easeRightColumns();
    canvasMaximized.update((on) => !on);
  }
  effect(() => {
    if (!desktopCanvasSidebarVisible() && untracked(canvasMaximized)) {
      untracked(() => canvasMaximized.set(false));
    }
  });
  const canvasToggleLabel = () => t(canvasSidebarOpen() ? "chat_canvas_close" : "chat_canvas_open", { name: canvas.title() });
  /**
   * `expand`: the page asks to start expanded (`canvas.start_expanded`). Not followed in the phone
   * layout, whose sheet is full width already, nor where the page is in a window of its own (the
   * Linux desktop app): only its status card would grow, over the conversation.
   */
  function showCanvasSidebar(expand = false) {
    if (!untracked(canvasSidebarAvailable)) return;
    batch(() => {
      if (expand && !untracked(mobileMode) && !untracked(canvasMaximized)) {
        easeRightColumns();
        canvasMaximized.set(true);
      }
      if (!untracked(canvasSidebarWanted)) setRightPanel(RIGHT_PANEL_CANVAS);
      // Opened over Solo's dashboard, it takes its place, as the workspace panel does.
      if (untracked(soloThreadsAtRight) && untracked(soloDashboardWanted)) setSoloDashboardWanted(false);
    });
  }
  function shutCanvasSidebar() {
    if (untracked(canvasSidebarWanted)) setRightPanel(RIGHT_PANEL_NONE);
  }
  /**
   * A canvas action started a task in this conversation, from the agent's side: the history is
   * read again, which brings the action's message and follows its reply as it is written.
   */
  function showCanvasTask(startedTopicID = "") {
    const promoted = normalizeTopicID(startedTopicID);
    if (!untracked(workspaceTopicID) && promoted && untracked(consoleTopicsEnabled)) {
      const endpointRef = untracked(submitEndpointRef);
      batch(() => {
        canvas.adoptDraft(promoted);
        creatingTopic.set(false);
        selectedTopicID.set(promoted);
      });
      rememberTopicSelection(endpointRef, promoted);
      void loadTopics({ preferredTopicID: promoted, preserveSelection: true });
      void syncChatRoute(promoted, { replace: true });
    }
    void refreshHistory().then(() => {
      if (viewActive) scrollHistoryToBottom({ smooth: true });
    });
  }
  /** The toolbar's canvas toggle. */
  function toggleCanvas() {
    if (untracked(canvasSidebarOpen)) shutCanvasSidebar();
    else showCanvasSidebar(untracked(canvas.startExpanded));
  }
  const workspacePanelTabs = () => [
    { id: TOPIC_TAB_ID, label: t("chat_topic_kicker"), icon: "PhChats" as const },
    ...(workspaceTabAvailable() ? [{ id: WORKSPACE_TAB_ID, label: t("chat_workspace_label"), icon: "PhCube" as const }] : []),
  ];
  effect(() => {
    const available = workspaceTabAvailable();
    const loading = workspaceLoading();
    untracked(() => {
      if (!available && !loading && workspaceSidebarTabID() === WORKSPACE_TAB_ID) workspaceSidebarTabID.set(TOPIC_TAB_ID);
    });
  });
  const workspaceTreeRows = computed(() => buildTreeRows(workspaceTreeItems(), workspaceTreeExpanded()));
  const workspaceSelectedTreeEntry = () => {
    const path = String(workspaceTreeSelectionPath() || "").trim();
    if (!path) return null;
    return workspaceTreeRows().find((row: any) => String(row?.entry?.path || "").trim() === path)?.entry || null;
  };
  const workspaceBrowserInitialDir = () => String(workspaceBrowserPendingMode() ? pendingWorkspaceDir() : workspaceDir() || "").trim();
  const workspaceBrowserConfirmDisabled = () => (workspaceBrowserPendingMode() ? !String(submitEndpointRef() || "").trim() : !workspaceReady());
  const workspaceSidebarToggleLabel = () => (workspaceSidebarOpen() ? t("chat_workspace_sidebar_close") : t("chat_workspace_sidebar_open"));
  const chatPlaceholderHint = () => (visibleTopics().length > 0 ? t("chat_placeholder_choose_topic") : t("chat_intro"));

  const treeItemsRef = refOf(workspaceTreeItems, (value) => workspaceTreeItems.set(value));
  const treeExpandedRef = refOf(workspaceTreeExpanded, (value) => workspaceTreeExpanded.set(value));

  /* ---------- the mobile split ---------- */

  function syncMobileTopicView(options: { preferTopics?: boolean; preferChat?: boolean } = {}) {
    untracked(() => {
      if (!mobileTopicSplitEnabled() || !hasSidebarTopics()) {
        mobileTopicView.set("chat");
        return;
      }
      if (options.preferTopics) mobileTopicView.set("topics");
      else if (options.preferChat) mobileTopicView.set("chat");
      else if (!creatingTopic() && !normalizeTopicID(selectedTopicID())) mobileTopicView.set("topics");
    });
  }

  // Back to Solo on phones (FT188): a topic opened from Solo, by a thread or topic chip under a
  // reply or a thread's card, remembers that it came from there, and Back from it (the
  // bar's arrow, Android's Back, iOS's edge swipe) returns to Solo instead of the topic list. Only
  // that topic on that agent holds it, and only on the phone layout: opening any topic another way
  // (the list, a link, the route), a new topic, the topic list, another agent or the browser's own
  // history moving elsewhere lets it go. The browser's back needs none of this: opening the topic
  // pushed it after Solo, so the history already leads back there.
  const soloReturn = signal<{ endpointRef: string; topicID: string } | null>(null);
  const mobileReturnsToSolo = () => {
    const from = soloReturn();
    return (
      from !== null &&
      mobileShowBack() &&
      !creatingTopic() &&
      from.topicID === normalizeTopicID(selectedTopicID()) &&
      from.endpointRef === String(submitEndpointRef() || "").trim()
    );
  };
  // A topic opened from one of Solo's overview pages goes back there (lib/topicOrigin.ts).
  const overviewOrigin = () => {
    const from = topicOrigin();
    return from && !creatingTopic() && from.topicID === normalizeTopicID(selectedTopicID()) && from.endpointRef === endpointState.selectedRef ? from : null;
  };
  /** What the way back from the open topic says it goes to. */
  const mobileBackTitle = () => {
    const from = overviewOrigin();
    if (from) return t(from.page === "soloJobs" ? "solo_back_to_jobs" : "solo_back_to_threads");
    return soloMode() || mobileReturnsToSolo() ? t("chat_back_to_solo") : t("chat_topics_title");
  };

  /** The conversation on screen is Solo's own (not one of its threads, nor a new topic), whichever way it was reached. */
  const soloConversation = () => consoleTopicsEnabled() && !creatingTopic() && isSoloTopicID(normalizeTopicID(selectedTopicID()));

  /** Opens the page that manages the agent's known workspaces; this conversation and its draft stay as they are. */
  function openSoloWorkspaces() {
    const path = endpointRoutePath(endpointState.selectedRef, "/solo/workspaces");
    if (!path) return;
    cancelEntryFocus();
    void navigate(path, { motion: "forward" });
  }

  /** Opens one of Solo's overview pages from its dashboard. */
  function openSoloOverview(page: "threads" | "jobs") {
    const path = endpointRoutePath(endpointState.selectedRef, `/solo/${page}`);
    if (!path) return;
    cancelEntryFocus();
    void navigate(path, { motion: "forward" });
  }

  /**
   * Opens a topic on a press in Solo's chips, thread cards or dashboard; on a phone, Back from it returns to Solo.
   * `topic`: what is known of it, for one that is on no page of the topic list read so far.
   */
  function openTopicFromSolo(topicID: string, topic: any = null) {
    const id = normalizeTopicID(topicID);
    if (!id) return;
    if (normalizeTopicID(topic?.id) === id) {
      const listed = findTopic(id);
      if (!listed) topics.set([...untracked(topics), topic].sort(compareTopicsNewestFirst));
      // Pinned since the list here was read.
      else if (isPinnedTopic(topic) && !isPinnedTopic(listed)) topics.update((list) => list.map((item) => (item === listed ? { ...item, tags: topic.tags } : item)));
    }
    const fromSolo =
      untracked(mobileTopicSplitEnabled) && !untracked(creatingTopic) && isSoloTopicID(normalizeTopicID(untracked(selectedTopicID))) && !isSoloTopicID(id);
    // One change: the topic is never shown for a moment as one opened another way.
    batch(() => {
      selectTopic(id, { turn: fromSolo ? "push" : undefined, acknowledgeOpen: true });
      if (fromSolo) soloReturn.set({ endpointRef: String(untracked(submitEndpointRef) || "").trim(), topicID: id });
    });
  }

  // Solo mode opens on Solo: the chat page's own address (no topic named) shows its conversation,
  // as it shows the topic list in Topics mode. Choosing the mode while a topic outside Solo's
  // threads is open goes there too, since that topic is not on this page any more. A job's topic is
  // none of Solo's threads and is never marked as one, but opening it (from the dashboard, its
  // overview, the TODO page, its address) is opening it: it stays. So does a pinned topic, which the
  // dashboard lists whoever began it.
  let chosenMode = untracked(() => chatModeState.mode);
  let modeJustChosen = false;
  effect(() => {
    const mode = chatModeState.mode;
    if (mode !== chosenMode) modeJustChosen = mode === "solo";
    chosenMode = mode;
    if (!soloMode()) return;
    const at = routeTopicID();
    const making = creatingTopic();
    const selected = normalizeTopicID(selectedTopicID());
    untracked(() => {
      const justChosen = modeJustChosen;
      modeJustChosen = false;
      if (making) return;
      const shown = selected ? topics().find((topic) => normalizeTopicID(topic?.id) === selected) : null;
      const known = shown !== undefined && shown !== null;
      const jobTopic = known && !justChosen && topicJobID(shown) !== "";
      const pinned = known && !justChosen && isPinnedTopic(shown);
      const outside = Boolean(selected) && !isSoloTopicID(selected) && known && !topicStartedFromSolo(shown) && !jobTopic && !pinned;
      if ((!at && !selected) || outside) selectTopic(SOLO_TOPIC_ID, { replace: true });
    });
  });

  /** Leaves the open conversation as Back does: to Solo when it was opened from there, else to the topic list. */
  function leaveConversation() {
    const origin = untracked(overviewOrigin);
    if (origin) {
      void goBackTo(origin.location);
      return;
    }
    if (untracked(soloMode) || untracked(mobileReturnsToSolo)) {
      goToSolo();
      return;
    }
    showTopicsView();
  }
  /** Solo takes the open topic's place in the history, as the topic list does when Back goes there. */
  function goToSolo() {
    const topicID = normalizeTopicID(untracked(selectedTopicID));
    const fromThread = (Boolean(topicID) && !isSoloTopicID(topicID) && !untracked(creatingTopic)) || untracked(startedFromSoloDraft);
    selectTopic(SOLO_TOPIC_ID, { replace: true, ...(fromThread ? { turn: "pop" as const } : {}) });
  }

  /** Solo's row of its dashboard: to Solo's own conversation, wherever the open topic was opened from. */
  function backToSolo() {
    if (!untracked(soloConversationShown)) goToSolo();
  }
  /** The topic the dashboard marks as the open one ("" at Solo itself and in a new topic). */
  const soloOpenTopicID = () => {
    const id = creatingTopic() ? "" : normalizeTopicID(selectedTopicID());
    return isSoloTopicID(id) ? "" : id;
  };

  // The details of a workspace, memory or journal chip under a Solo reply (FT188), in a dialog
  // over the conversation. The source stays while the dialog closes, so its words do not empty on
  // the way out.
  const soloSourceDetail = signal<SoloSource | null>(null);
  const soloSourceDetailOpen = signal(false);
  function openSoloSource(source: SoloSource) {
    batch(() => {
      soloSourceDetail.set(source);
      soloSourceDetailOpen.set(true);
    });
  }
  function closeSoloSource() {
    soloSourceDetailOpen.set(false);
  }

  function showTopicsView() {
    if (!untracked(hasSidebarTopics)) return;
    cancelEntryFocus();
    soloReturn.set(null);
    syncMobileTopicView({ preferTopics: true });
    void syncChatRoute("", { replace: true });
  }

  // The phone bar's back arrow: with the software keyboard up its first tap only lowers it, and the
  // view, the topic and the draft stay as they were; the next tap goes to the list. Android's
  // system Back needs none of this: the system lowers the keyboard before the app hears it.
  function mobileBack() {
    if (dismissSoftKeyboard(composer?.focused() ?? false)) return;
    leaveConversation();
  }

  let lastMobile: boolean | undefined;
  effect(() => {
    const mobile = mobileMode();
    untracked(() => {
      if (lastMobile === undefined || lastMobile === mobile) {
        lastMobile = mobile;
        return;
      }
      lastMobile = mobile;
      syncMobileTopicView({ preferChat: Boolean(creatingTopic() || normalizeTopicID(selectedTopicID())) });
      focusComposerOnDesktop();
    });
  });

  /* ---------- the composer's data ---------- */

  async function ensureComposerSkillsLoaded() {
    if (untracked(directCoderActive)) return;
    if (untracked(composerSkills).length > 0 || untracked(composerSkillsLoading)) return;
    const seq = ++composerSkillsLoadSeq;
    batch(() => {
      composerSkillsLoading.set(true);
      composerSkillsError.set("");
    });
    try {
      const endpointRef = String(untracked(submitEndpointRef) || endpointState.selectedRef || "").trim();
      const data =
        endpointRef && endpointRef !== LOCAL_CONSOLE_ENDPOINT_REF
          ? await runtimeApiFetchForEndpoint(endpointRef, "/settings/agent")
          : await apiFetch("/settings/agent");
      if (seq !== composerSkillsLoadSeq) return;
      const skills = data?.skills && typeof data.skills === "object" ? data.skills : {};
      composerSkills.set(
        normalizeComposerSkillItems([...(Array.isArray(skills.loaded) ? skills.loaded : []), ...(Array.isArray(skills.available) ? skills.available : [])]),
      );
    } catch (error) {
      if (seq === composerSkillsLoadSeq) {
        batch(() => {
          composerSkillsError.set(errorMessage(error, t("chat_composer_suggestions_load_error")));
          composerSkills.set([]);
        });
      }
    } finally {
      if (seq === composerSkillsLoadSeq) composerSkillsLoading.set(false);
    }
  }

  async function ensureComposerCommandsLoaded() {
    if (untracked(composerCommands).length > 0 || untracked(composerCommandsLoading)) return;
    const seq = ++composerCommandsLoadSeq;
    composerCommandsLoading.set(true);
    try {
      const endpointRef = String(untracked(submitEndpointRef) || endpointState.selectedRef || "").trim();
      const data =
        endpointRef && endpointRef !== LOCAL_CONSOLE_ENDPOINT_REF ? await runtimeApiFetchForEndpoint(endpointRef, "/commands") : await apiFetch("/commands");
      if (seq !== composerCommandsLoadSeq) return;
      const raw = Array.isArray(data?.items) ? data.items : Array.isArray(data?.commands) ? data.commands : [];
      composerCommands.set(normalizeComposerCommandItems(raw));
    } catch (error) {
      if (seq === composerCommandsLoadSeq) composerCommands.set([]);
      console.warn("chat: commands", errorMessage(error, ""));
    } finally {
      if (seq === composerCommandsLoadSeq) composerCommandsLoading.set(false);
    }
  }

  function syncComposerLLMProfile() {
    if (untracked(newTopicPage) && !untracked(incognitoShown)) {
      const draftCoder = coderBackendOfProfileValue(untracked(composerLLMProfile));
      if (draftCoder && untracked(availableCoders)[draftCoder] === true) {
        composerLLMProfile.set(coderProfileValue(draftCoder));
        return;
      }
    }
    composerLLMProfile.set(resolveAvailableChatLLMProfile(untracked(composerTopicLLMProfile), untracked(composerLLMProfiles)));
  }

  function setLLMProfile(raw: string) {
    const value = String(raw || "").trim();
    const coder = coderBackendOfProfileValue(value);
    if (coder) {
      batch(() => {
        incognitoDraft.set(false);
        composerLLMProfile.set(coderProfileValue(coder));
      });
      return;
    }
    composerLLMProfile.set(value);
  }

  async function loadAvailableCoders() {
    const seq = ++availableCodersLoadSeq;
    const endpointRef = String(untracked(submitEndpointRef) || endpointState.selectedRef || "").trim();
    if (!endpointRef) {
      availableCoders.set({});
      return;
    }
    const key = resourceKey("chat", "coder-available", endpointRef);
    const apply = (data: any) => {
      batch(() => {
        availableCoders.set(normalizeCoderQuota(data).available);
        syncComposerLLMProfile();
      });
    };
    const cached = peekResource(key) ?? (await readResource(key));
    if (seq !== availableCodersLoadSeq) return;
    if (cached !== undefined) apply(cached);
    try {
      const data = await runtimeApiFetchForEndpoint(endpointRef, "/stats/coder/quota");
      writeResource(key, data, { eager: true });
      if (seq !== availableCodersLoadSeq) return;
      apply(data);
    } catch (error) {
      if (cached !== undefined && transientRequestError(error)) return;
      if (seq === availableCodersLoadSeq) {
        availableCoders.set({});
        syncComposerLLMProfile();
      }
      console.warn("chat: coder quota", errorMessage(error, ""));
    }
  }

  function applyComposerTopicLLMProfile(raw: string) {
    composerTopicLLMProfile.set(String(raw || "").trim());
    syncComposerLLMProfile();
  }

  async function loadComposerLLMProfiles() {
    const seq = ++composerLLMProfilesLoadSeq;
    const endpointRef = String(untracked(submitEndpointRef) || endpointState.selectedRef || "").trim();
    if (!endpointRef) {
      batch(() => {
        composerDefaultLLMProfile.set(null);
        composerLLMProfiles.set([]);
        applyComposerTopicLLMProfile("");
      });
      return;
    }
    const key = resourceKey("chat", "llm-profiles", endpointRef);
    const apply = (data: any) =>
      batch(() => {
        composerDefaultLLMProfile.set(normalizeChatLLMProfileMetadata(data?.default));
        composerPrivacyLLMProfile.set(data?.privacy ? normalizeChatLLMProfileMetadata(data.privacy) : null);
        composerLLMProfiles.set(normalizeChatLLMProfiles(data?.items));
        syncComposerLLMProfile();
      });
    // Last time's profiles while the runtime answers, so the composer's model does not pop in.
    const cached = peekResource(key) ?? (await readResource(key));
    if (seq !== composerLLMProfilesLoadSeq) return;
    if (cached !== undefined) apply(cached);
    try {
      const data = await runtimeApiFetchForEndpoint(endpointRef, "/llm/profiles");
      writeResource(key, data, { eager: true });
      if (seq !== composerLLMProfilesLoadSeq) return;
      apply(data);
    } catch (error) {
      if (cached !== undefined && transientRequestError(error)) return;
      if (seq === composerLLMProfilesLoadSeq) {
        batch(() => {
          composerDefaultLLMProfile.set(null);
          composerLLMProfiles.set([]);
          syncComposerLLMProfile();
        });
      }
    }
  }

  /* ---------- drafts ---------- */

  function persistComposerDraft(scope = untracked(composerDraftScope), text = untracked(taskInput)) {
    const endpointRef = String(scope?.endpointRef || "").trim();
    if (endpointRef) rememberChatDraft(endpointRef, normalizeTopicID(scope?.topicID), text);
  }

  function restoreComposerDraft(scope = untracked(composerDraftScope)) {
    const endpointRef = String(scope?.endpointRef || "").trim();
    suppressDraftPersistence = true;
    taskInput.set(endpointRef ? chatDraft(endpointRef, normalizeTopicID(scope?.topicID)) : "");
    suppressDraftPersistence = false;
  }

  /** What the composer's field reports: the draft, remembered for its topic. */
  function setTaskInput(text: string) {
    taskInput.set(text);
    // An edit's text is not the topic's draft: that waits in the edit.
    if (!suppressDraftPersistence && !untracked(messageEdit)) persistComposerDraft();
  }

  // Every change of a draft's attachments goes through here: a picked file the draft no longer
  // holds (removed, sent, uploaded and not kept for its preview or as a shared file) goes back to the host, which frees
  // its bytes and revokes its preview URL; a pasted browser File needs nothing.
  function setComposerFileDraft(scope: any, items: ComposerFileItem[]) {
    const key = composerFileDraftKey(scope);
    if (!key) return;
    const previous = composerFileDrafts.get(key) || [];
    const next = Array.isArray(items) ? [...items] : [];
    if (next.length > 0) composerFileDrafts.set(key, next);
    else composerFileDrafts.delete(key);
    const kept = new Set(next.map((item) => item.sourceFile));
    for (const item of previous) {
      if (isPickedFile(item.sourceFile) && !kept.has(item.sourceFile)) {
        kept.add(item.sourceFile);
        releaseFile(item.sourceFile);
      }
    }
    drafts.notify(key);
  }

  // Of this page's draft, whoever changed it: an upload begun before the workspaces were managed ends here.
  const releaseDrafts = drafts.hold((key) => {
    if (!viewActive || key !== composerFileDraftKey(untracked(composerDraftScope))) return;
    const items = [...(composerFileDrafts.get(key) || [])];
    composerFiles.set(items);
    preview.followDraft(items, draftFilePreviewable);
  });

  // Managing the workspaces is a step aside: the drafts wait for the way back.
  let draftsKept = false;
  function keepDraftsAside() {
    const to = shownRoute();
    if (draftsKept || to?.page !== "soloWorkspaces" || endpointRefFromRouteParam(to.params.endpoint_ref) !== draftsEndpoint) return;
    draftsKept = true;
    untracked(() => {
      drafts.workspaceKey = composerFileDraftKey(composerDraftScope());
      keepComposerDrafts(draftsEndpoint, drafts);
    });
  }
  effect(keepDraftsAside);

  function updateComposerFileDraft(scope: any, update: (items: ComposerFileItem[]) => ComposerFileItem[]) {
    const key = composerFileDraftKey(scope);
    if (!key) return;
    setComposerFileDraft(scope, update([...(composerFileDrafts.get(key) || [])]));
  }

  function restoreComposerFileDraft(scope = untracked(composerDraftScope)) {
    const key = composerFileDraftKey(scope);
    composerFiles.set(key ? [...(composerFileDrafts.get(key) || [])] : []);
  }

  const clearComposerFileDraft = (scope = untracked(composerDraftScope)) => setComposerFileDraft(scope, []);

  // `typing`: the person asked for the field (the page's shortcut): in Voice mode it takes the speak
  // bar's place. Without it the focus goes to whichever of the two shows, as the page's own focus
  // after a send or on opening a topic must (ComposerHandle.focus).
  function focusComposer(options: { typing?: boolean } = {}) {
    untracked(() => {
      if (chatReadonly() || (mobileTopicSplitEnabled() && !showChatPane())) return;
      composer?.focus(options.typing ? { typing: true } : undefined);
    });
  }

  // Entering a conversation or sending focuses the composer on desktops only: on a phone
  // focus raises the keyboard over the reply the user is about to read.
  function focusComposerOnDesktop() {
    if (!untracked(mobileMode)) focusComposer();
  }

  function insertComposerText(text: string) {
    if (text) composer?.insertText(text);
  }

  /* ---------- attachments ---------- */

  /**
   * Picks files for the composer and uploads them. `source`: the phone's Gallery (photos) or File
   * (any document) choice; without one, the host's usual picker (the desktops' open dialog). A
   * cancelled picker changes nothing.
   */
  async function openComposerFilePicker(source?: PickSource) {
    if (untracked(composerAddDisabled)) return;
    let picked: PickedFile[] = [];
    try {
      picked = await pickFiles(source ? { multiple: true, source } : { multiple: true });
    } catch (error) {
      err.set(errorMessage(error, t("chat_composer_upload_failed")));
      return;
    }
    if (Array.isArray(picked) && picked.length) await uploadComposerFileList(picked);
  }

  async function uploadOne(endpointRef: string, file: PickedFile | File, fields: Record<string, string>) {
    if (isBrowserFile(file)) {
      const form = new FormData();
      form.append("files", file, file.name);
      for (const [name, value] of Object.entries(fields)) form.append(name, value);
      return runtimeApiFetchForEndpoint(endpointRef, "/files/upload", { method: "POST", body: form });
    }
    return uploadPickedFile(endpointRef, file, fields);
  }

  /** A file another app shared: the host keeps it until it is released (lib/platform PickedFile.shared). */
  const isSharedFile = (file: unknown): file is PickedFile => isPickedFile(file) && file.shared === true;

  // At most two of the composer's uploads run at once (components/chat/uploads.ts).
  const composerUploadGate = createUploadGate();

  /** `recipient`: the agent the files were meant for, when they come later than they were asked for (a paste). */
  async function uploadComposerFileList(files: (PickedFile | File)[], retryID = "", recipient = "") {
    // Picked files that never reach a draft go back to the host at once.
    const dropPicked = () => {
      if (!retryID) for (const file of files) if (isPickedFile(file)) releaseFile(file);
    };
    if (files.length === 0) return;
    // A page that was left has no draft: the agent chosen now is not the one it uploaded to.
    if (!viewActive || untracked(composerDisabled)) return dropPicked();
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    if (!endpointRef) {
      err.set(t("msg_select_endpoint"));
      return dropPicked();
    }
    if (recipient && recipient !== endpointRef) return dropPicked();
    const scope = untracked(composerDraftScope);
    const uploadScope = { endpointRef: String(scope.endpointRef || "").trim(), topicID: normalizeTopicID(scope.topicID) };
    const retryItem = retryID
      ? untracked(composerFiles).find((item) => item.id === retryID && item.status === "failed" && item.sourceFile && item.retryable !== false)
      : null;
    if (retryID && !retryItem) return;
    const sources = retryItem ? [retryItem.sourceFile as PickedFile | File] : files;
    const uploadItems: ComposerFileItem[] = sources.map((file) => {
      const name = String((file as { name?: string })?.name || "").trim() || "file";
      // Its size as the device knows it, then as the agent saved it: the send checks images against
      // the model's limit (draftImageLimitMessage).
      const sizeBytes = Number((file as { size?: number })?.size) || 0;
      // Over the agent's budget for a file: refused here, with no upload, and no retry (the same
      // bytes would be refused again).
      const tooLarge = sizeBytes > UPLOAD_MAX_FILE_BYTES;
      // A file another app shared that the device could not keep: it is here by name, to say why.
      const refused = isPickedFile(file) ? String(file.refused || "") : "";
      const refusal = tooLarge || refused === "too_large"
        ? t("chat_composer_upload_file_too_large", { limit: formatLimit(UPLOAD_MAX_FILE_BYTES) })
        : refused
          ? t(SHARE_REFUSALS[refused] || "chat_share_file_unreadable")
          : "";
      return {
        id: retryItem?.id || `composer-file-${Date.now()}-${++composerFileSequence}`,
        name,
        status: refusal ? "failed" : "uploading",
        dirName: "",
        path: "",
        error: refusal,
        retryable: !refusal,
        sourceFile: file,
        sizeBytes,
        // The chosen, not yet sent workspace this upload goes into (removePendingWorkspace).
        pendingWorkspaceDir: String(untracked(pendingWorkspaceDir) || "").trim(),
      };
    });
    updateComposerFileDraft(uploadScope, (current) =>
      retryItem ? current.map((item) => (item.id === retryID ? uploadItems[0] : item)) : [...current, ...uploadItems],
    );
    const fields: Record<string, string> = {};
    const pendingDir = String(untracked(pendingWorkspaceDir) || "").trim();
    const attachedDir = String(untracked(workspaceDir) || "").trim();
    const topicID = String(untracked(workspaceTopicID) || "").trim();
    if (pendingDir) fields.workspace_dir = pendingDir;
    else if (topicID) fields.topic_id = topicID;
    else if (attachedDir) fields.workspace_dir = attachedDir;
    err.set("");
    const retryHint = t("chat_composer_file_retry_hint");
    let workspaceChanged = false;
    await Promise.all(
      uploadItems.map(async (upload, index) => {
        if (upload.status !== "uploading") return;
        try {
          // Its turn among the composer's uploads; one removed (or sent, or of a draft gone) while it
          // waited is not sent.
          const waiting = Symbol("skipped");
          const data = await composerUploadGate.run(async () => {
            const key = composerFileDraftKey(uploadScope);
            const still = (composerFileDrafts.get(key) || []).some((item) => item.id === upload.id && item.status === "uploading");
            return still ? uploadOne(endpointRef, sources[index], fields) : waiting;
          });
          if (data === waiting) return;
          const uploaded = Array.isArray(data?.files) ? data.files[0] : null;
          const dirName = String(uploaded?.dir_name || "").trim();
          const path = String(uploaded?.path || "").trim();
          if (!uploaded) throw new Error(t("chat_composer_upload_failed"));
          if (!path || (dirName !== "workspace_dir" && dirName !== "file_cache_dir")) {
            updateComposerFileDraft(uploadScope, (current) =>
              current.map((item) => (item.id === upload.id ? { ...item, status: "failed", error: `${t("chat_composer_upload_failed")} ${retryHint}` } : item)),
            );
            return;
          }
          if (dirName === "workspace_dir") workspaceChanged = true;
          // An image stays on the device for its preview until the draft lets it go
          // (setComposerFileDraft releases it), and so does a file another app shared, which the
          // host deletes when it is released: uploaded is not sent, and until it is sent, removed
          // or discarded the share must be there to attach again after a restart, or to upload
          // again when the agent no longer has the upload. Any other file goes back to the host now.
          updateComposerFileDraft(uploadScope, (current) =>
            current.map((item) =>
              item.id === upload.id
                ? {
                    ...item,
                    name: String(uploaded?.name || "").trim() || item.name,
                    status: "ready",
                    dirName,
                    path,
                    error: "",
                    sizeBytes: Number(uploaded?.size_bytes) > 0 ? Number(uploaded.size_bytes) : item.sizeBytes,
                    // Stored, and whether the model will be shown it (a large original is not).
                    note: modelImageNote(
                      String(uploaded?.name || "").trim() || item.name,
                      Number(uploaded?.size_bytes) > 0 ? Number(uploaded.size_bytes) : item.sizeBytes,
                      (key, values) => t(key, values),
                    ),
                    sourceFile: localImageSource(item) || isSharedFile(item.sourceFile) ? item.sourceFile : undefined,
                  }
                : item,
            ),
          );
        } catch (error) {
          // A refusal over a size is final; a network failure, a busy or slow agent may pass on a retry.
          const failure = uploadFailure(error, (key, values) => t(key, values), errorMessage(error, t("chat_composer_upload_failed")));
          const message = failure.retryable ? `${failure.message} ${retryHint}` : failure.message;
          updateComposerFileDraft(uploadScope, (current) =>
            current.map((item) => (item.id === upload.id ? { ...item, status: "failed", error: message, retryable: failure.retryable } : item)),
          );
        }
      }),
    );
    const same = viewActive && composerFileDraftKey(uploadScope) === composerFileDraftKey(untracked(composerDraftScope));
    if (
      workspaceChanged &&
      untracked(workspaceSidebarOpen) &&
      untracked(workspaceSidebarTabID) === WORKSPACE_TAB_ID &&
      same &&
      attachedDir
    ) {
      await loadWorkspaceTree("", { force: true });
    }
    if (same) composer?.focus({ preserveSelection: true });
  }

  /* ---------- files other apps shared (lib/incomingShares.ts) ---------- */

  // A share whose destination the user is asked about first: it came while the app talked to
  // another server (`server`), or Solo is this device's mode and this agent has none (`solo`).
  const shareQuestion = signal<{ share: IncomingShare; reason: "server" | "solo"; server: string } | null>(null);
  // A share is on its way into a composer. A signal, as the question above is read as one: the
  // share that waits behind this one is taken when it ends (the effect below runs again), with
  // nothing more from the user.
  const receivingShare = signal(false);

  /**
   * Takes the share that waits and puts its files and its words (a link, a caption, text alone)
   * in a composer: Solo's own conversation in Solo mode, whatever is open (a work thread too),
   * else a new topic. The chat mode decides, never the conversation on screen. The files upload
   * as picked ones do and nothing is sent: the user reviews, may write, and presses Send. A
   * new-topic draft that waits keeps its text and files. A share of words alone makes no topic
   * either: they wait in the draft as typed ones would.
   * One at a time, and none while another is asked about: the next one is taken after it.
   */
  async function receiveShare() {
    // Nothing is taken, and so nothing counts as given to the page, before all of these hold.
    if (untracked(receivingShare) || untracked(shareQuestion) || !viewActive) return;
    if (!untracked(incomingShare)) return;
    // No agent to send to: the share waits.
    if (!String(untracked(submitEndpointRef) || "").trim()) return;
    receivingShare.set(true);
    try {
      const share = takeIncomingShare();
      if (!share) return;
      if (share.files.length === 0 && !shareText(share)) {
        // Neither a file nor words: no topic, no message.
        discardShare(share);
        err.set(t("chat_share_files_only"));
        return;
      }
      const meantFor = shareMeantFor(share);
      const soloMissing = chatModeState.mode === "solo" && untracked(consoleTopicsEnabled) && !untracked(soloMode);
      if (meantFor || soloMissing) {
        shareQuestion.set({ share, reason: meantFor ? "server" : "solo", server: meantFor });
        return;
      }
      await attachShare(share);
    } finally {
      receivingShare.set(false);
    }
  }

  /**
   * A taken share's files and words into the composer the chat mode names. `receivingShare` is
   * held by the caller.
   *
   * The words: an empty draft becomes them; a draft that has text keeps it and gets them after
   * it, on a line of their own. They are text whatever they hold: a link is not fetched,
   * previewed or checked. A share without words leaves the draft as it is.
   *
   * What the host keeps of the share: its files stay there until each is sent or removed
   * (`PickedFile.shared`), and a caption with them, so a restart of the app before Send brings
   * both back. A share of words alone is let go as soon as they are in the draft: from then on
   * they live where typed words do, in the draft, which is not kept over a restart. Accepted: an
   * app that is ended after that and before Send loses them, as it loses typed words; one ended
   * between the two steps is offered the share again and starts from an empty draft, so nothing
   * is written twice.
   */
  async function attachShare(share: IncomingShare) {
    if (untracked(messageEdit)) cancelMessageEdit();
    if (untracked(soloMode)) {
      if (!untracked(soloConversationShown)) selectTopic(SOLO_TOPIC_ID, { replace: true });
    } else if (!untracked(creatingTopic) || untracked(startedFromSoloDraft) || untracked(incognitoDraft)) {
      startNewTopic();
    } else {
      syncMobileTopicView({ preferChat: true });
    }
    // The destination's own draft comes back first: shared words join it, and a file-only share leaves it as it is.
    await Promise.resolve();
    if (!viewActive) return;
    const words = shareText(share);
    const draft = String(untracked(taskInput) || "");
    if (!draft.trim() && words) setTaskInput(words);
    else if (words) setTaskInput(`${draft}${draft.endsWith("\n") ? "" : "\n"}${words}`);
    if (share.files.length === 0) {
      discardShare(share);
      return;
    }
    await uploadComposerFileList(share.files);
  }

  function answerShareQuestion(attach: boolean) {
    const asked = untracked(shareQuestion);
    if (!asked || untracked(receivingShare)) return;
    if (!attach) {
      // The question gone, the effect below takes the share that waited behind it.
      shareQuestion.set(null);
      discardShare(asked.share);
      return;
    }
    // Held before the question goes, in one step: the share behind it is not taken first.
    batch(() => {
      receivingShare.set(true);
      shareQuestion.set(null);
    });
    void attachShare(asked.share).finally(() => receivingShare.set(false));
  }
  const shareQuestionText = () => {
    const asked = shareQuestion();
    if (!asked) return "";
    return asked.reason === "server" ? t("chat_share_other_server", { server: asked.server }) : t("chat_share_no_solo");
  };

  // Once the page's topics are loaded (Solo is known then), and again for each share that comes:
  // also the one that came while another was received or asked about, once that one is done.
  effect(() => {
    const share = incomingShare();
    const busy = receivingShare() || shareQuestion() !== null;
    const ready = chatLoaded() && !topicsLoading() && !sending();
    if (!share || !ready || busy) return;
    untracked(() => void receiveShare());
  });

  /** The workspace chosen for the next message, as the composer writes it (the host's home as `~`). */
  const pendingWorkspaceDisplay = () => workspacePathDisplay(pendingWorkspaceDir(), workspaceHomeDir()).text;

  /**
   * Takes back the workspace chosen for the next message (Attach Workspace, a dropped directory):
   * the conversation keeps the one it has, or none. The draft's files that were uploaded into that
   * directory go with it: without it the message could not point at them.
   */
  function removePendingWorkspace() {
    const dir = String(untracked(pendingWorkspaceDir) || "").trim();
    if (!dir || untracked(composerDisabled)) return;
    pendingWorkspaceDir.set("");
    updateComposerFileDraft(untracked(composerDraftScope), (current) =>
      current.filter((item) => item.pendingWorkspaceDir !== dir || !(item.status === "uploading" || item.dirName === "workspace_dir")),
    );
    composer?.focus({ preserveSelection: true });
  }

  /* ---------- drops from the file manager (components/chat/fileDrop.ts) ---------- */

  const composerFileDropEnabled = fileDropAvailable();

  /**
   * Names the draft on screen now, for drops and pastes answered later: another conversation or
   * agent, a sent draft or a page left give another name.
   */
  const composerDraftName = () => `${viewActive ? "" : "gone:"}${composerDropGeneration}:${composerFileDraftKey(untracked(composerDraftScope))}`;

  /** Why the composer takes nothing now, or "": what closes its add button closes drops too. */
  function composerDropBlockedMessage(): string {
    if (untracked(messageEdit)) return t("chat_composer_drop_editing");
    if (untracked(sending)) return t("chat_composer_drop_busy");
    return untracked(submitBlockedMessage) || (String(untracked(submitEndpointRef) || "").trim() ? "" : t("msg_select_endpoint"));
  }

  /** Why a directory of this machine cannot be the next message's workspace here, or "". */
  function localWorkspaceRefusal(): { reason: "remote" | "unavailable" | "busy"; name: string } | null {
    const endpointRef = String(submitEndpointRef() || "").trim();
    if (!localDirectoryUsable(endpointRef)) {
      const endpoint = submitEndpoint() || selectedEndpoint();
      return { reason: "remote", name: String(endpoint?.name || "").trim() || displayAgentName() };
    }
    // Without topics a task takes no workspace (submitTask sends none).
    if (!consoleTopicsEnabled()) return { reason: "unavailable", name: "" };
    if (composerWorkspaceAttachDisabled()) return { reason: "busy", name: "" };
    return null;
  }
  function droppedWorkspaceRefusal(): string {
    const refusal = untracked(localWorkspaceRefusal);
    return refusal ? t(`chat_composer_drop_workspace_${refusal.reason}`, { name: refusal.name }) : "";
  }
  /** The same for a pasted one, in words that also stand on a card that cannot be chosen. */
  function pastedWorkspaceRefusal(): string {
    const refusal = localWorkspaceRefusal();
    return refusal ? t(`chat_paste_workspace_${refusal.reason}`, { name: refusal.name }) : "";
  }

  /** Makes a directory of this machine the workspace of the next message, as choosing one by hand does. */
  function takeLocalWorkspace(dir: string) {
    // Shown in the composer at once (its workspace pill), sent with the message.
    pendingWorkspaceDir.set(dir);
    rememberRecentWorkspaceDir(dir);
    composer?.focus({ preserveSelection: true });
  }

  /**
   * Files and directories dropped on the composer (createComposerDrop): the files become the
   * draft's attachments through the upload every picked file takes (progress, retry, removal,
   * sending); one directory becomes the workspace of the next message exactly as Attach Workspace
   * chooses one (`pendingWorkspaceDir`: bound, or replacing the topic's, when the message is sent).
   */
  const composerDrop = createComposerDrop({
    resolve: resolveDroppedFiles,
    release: releaseFile,
    draft: composerDraftName,
    blocked: composerDropBlockedMessage,
    workspaceRefusal: droppedWorkspaceRefusal,
    takeWorkspace: takeLocalWorkspace,
    takeFiles: (files) => uploadComposerFileList(files),
    refuse: (text, type) => pushNotice({ type, text }),
    refusalText: (key, names) => t(key, { names }),
    failedText: (error) => errorMessage(error, t("chat_composer_drop_failed")),
  });

  async function dropOnComposer(uris: string[]) {
    if (composerFileDropEnabled) await composerDrop(uris);
  }

  /* ---------- files pasted into the field (components/chat/filePaste.ts) ---------- */

  /** Why the composer takes no pasted file now, or "": the add button's rule, said for a paste. */
  function composerPasteBlockedMessage(): string {
    if (untracked(messageEdit)) return t("chat_composer_paste_editing");
    if (untracked(sending)) return t("chat_composer_paste_busy");
    return untracked(submitBlockedMessage) || (String(untracked(submitEndpointRef) || "").trim() ? "" : t("msg_select_endpoint"));
  }

  // What a pasted path is meant as, asked on screen (PasteIntentDialog.tsx). Once it is gone the field
  // has the focus back, with its selection, where it is still shown.
  const composerPasteHeld = pasteIntentAvailable();
  const pasteQuestions = createPasteQuestions({
    unavailable: pastedWorkspaceRefusal,
    onGone: () => {
      if (viewActive && (pageShown ? untracked(pageShown) : true) && !untracked(popupOpen)) composer?.focus({ preserveSelection: true });
    },
  });

  /**
   * Files pasted into the composer, or named by the paste on the desktop app: checked, then attached
   * in the order of the pastes through the upload every picked file takes. One copied directory
   * becomes the workspace of the next message, as a dropped one does; a path that is only text is
   * asked about. A paste the composer cannot take now, or a file it refuses, says why; the draft's
   * text and files stay as they are. A paste is the draft's it was made in, with its agent and the
   * workspace chosen for it then, which a browser says before it reads the files (`onPasteMade`).
   */
  const composerPaste = createComposerPaste({
    draft: () => (viewActive && (pageShown ? untracked(pageShown) : true) ? `${composerDraftName()}:${workspaceChanges}:${String(untracked(pendingWorkspaceDir) || "").trim()}` : ""),
    endpoint: () => String(untracked(submitEndpointRef) || "").trim(),
    blocked: composerPasteBlockedMessage,
    pathsAvailable: filePasteAvailable,
    resolve: resolvePastedPaths,
    release: releaseFile,
    takeFiles: (files, endpoint) => void uploadComposerFileList(files, "", endpoint),
    workspaceRefusal: () => untracked(pastedWorkspaceRefusal),
    takeWorkspace: takeLocalWorkspace,
    choose: pasteQuestions.choose,
    refuse: (text, type) => pushNotice({ type, text }),
    text: (key, values) => t(key, values),
  });

  cleanup(onPasteMade(composerPaste));

  // A question is the draft's it was asked in: another conversation, agent or workspace, a send, an
  // edit or a page left closes it, unanswered.
  effect(() => {
    void composerDraftScope();
    void submitEndpointRef();
    void pendingWorkspaceDir();
    void sending();
    void messageEdit();
    void submitBlockedMessage();
    const shown = pageShown ? pageShown() : true;
    untracked(() => {
      if (shown) composerPaste.recheck();
      else composerPaste.close();
    });
  });

  function pasteOnComposer(content: PastedContent, insertion?: PasteInsertion) {
    // Files the platform left unread as too large are said; the rest of the paste goes on.
    if (content.tooLarge) pushNotice({ type: "error", text: t("chat_composer_paste_native_too_large", { count: String(content.tooLarge) }) });
    return composerPaste(content, insertion);
  }

  // Images the phone app's runtime could not read, in a paste into a field (lib/platform's
  // onPasteRefused): said while the composer has the focus, as the paste was made there.
  cleanup(
    onPasteRefused(({ reason, count }) => {
      if (!composer?.focused()) return;
      const key =
        reason === "too_large" ? "chat_composer_paste_native_too_large" : reason === "batch_too_large" ? "chat_composer_paste_native_batch_too_large" : "chat_composer_paste_unreadable";
      pushNotice({ type: "error", text: t(key, { count: String(count) }) });
    }),
  );

  function retryComposerFile(item: ComposerFileItem) {
    if (item?.sourceFile) void uploadComposerFileList([item.sourceFile as PickedFile | File], item.id);
  }

  /** The bytes of a file uploaded to the agent, for its preview. */
  async function fetchUploadedFile(item: any): Promise<Blob> {
    const endpointRef = String(item?.endpointRef || untracked(submitEndpointRef) || "").trim();
    const dirName = String(item?.dirName || item?.dir_name || "").trim();
    const path = String(item?.path || "").trim();
    if (!endpointRef || !path || (dirName !== "workspace_dir" && dirName !== "file_cache_dir")) {
      throw new Error(t("chat_composer_file_preview_unavailable"));
    }
    const query = new URLSearchParams();
    query.set("dir_name", dirName);
    query.set("path", path);
    if (dirName === "workspace_dir") {
      const topicID = normalizeTopicID(item?.topicID || untracked(selectedTopicID));
      if (!topicID) throw new Error(t("chat_composer_file_preview_unavailable"));
      query.set("topic_id", topicID);
    }
    return fetchEndpointBlob(endpointRef, `/files/download?${query.toString()}`);
  }

  /** The preview's bytes of a file the agent sent: the console's attachment route, with the session's token. */
  async function fetchReceivedFile(item: any): Promise<Blob> {
    // The server previews text up to 2 MiB: a larger one is not fetched only to be refused.
    if (receivedFileTooLarge(item)) throw previewFailure("too_large");
    return fetchConsoleBlob(receivedFileURL(String(item?.topicID || ""), String(item?.taskID || ""), String(item?.id || ""), true));
  }

  function receivedPreviewError(reason: PreviewFailure | undefined) {
    if (reason === "too_large") return t("chat_file_preview_too_large");
    if (reason === "not_text") return t("chat_file_preview_not_text");
    return t("chat_file_preview_failed");
  }

  /** The file the agent sent that the preview shows, or null (a composer attachment, a sent file, closed). */
  function previewedReceivedFile(): any {
    const s = filePreview();
    const item = s.open ? s.items[s.index] : null;
    return item?.received ? item : null;
  }

  /** The download of the file the agent sent that the preview shows: its card's (busy, saved, failed). */
  function previewedReceivedFileState() {
    const item = previewedReceivedFile();
    return item ? receivedFiles.state(receivedFileKey(item.topicID, item.taskID, item.id)) : null;
  }

  /** Saves the file the agent sent that the preview shows, as its card's download does. */
  function downloadPreviewedFile() {
    const item = untracked(previewedReceivedFile);
    if (!item) return;
    void receivedFiles.download(receivedFileKey(item.topicID, item.taskID, item.id), item, item.topicID, item.taskID);
  }

  function closeComposerFilePreview() {
    preview.close();
  }

  /**
   * Opens the preview on a file: a sent message's (it brings its message's files as `previewItems`)
   * or one of the composer's attachments, among those that can be previewed now. Opening it
   * submits nothing and leaves the draft as it is.
   */
  function previewComposerFile(item: any) {
    if (Array.isArray(item?.previewItems)) {
      const items = item.previewItems.filter((candidate: any) => String(candidate?.status || "").trim() === "ready");
      preview.open(items, String(item?.id || ""), "sent");
      return;
    }
    const id = String(item?.id || "").trim();
    const items = untracked(composerFiles).filter(draftFilePreviewable);
    if (!items.some((candidate) => candidate.id === id)) return;
    preview.open(items, id, "draft");
  }

  function navigateComposerFilePreview(offset: number) {
    preview.navigate(offset);
  }

  function removeComposerFile(item: ComposerFileItem) {
    const id = String(item?.id || "").trim();
    if (!id || untracked(sending)) return;
    // Its picked file goes back to the host, and a preview showing it closes (setComposerFileDraft).
    updateComposerFileDraft(untracked(composerDraftScope), (current) => current.filter((entry) => entry.id !== id));
  }

  /* ---------- the workspace ---------- */

  function resetWorkspaceTreeState() {
    batch(() => {
      workspaceTreeItems.set({});
      workspaceTreeExpanded.set({ "": true });
      workspaceTreeLoading.set(false);
      workspaceTreeLoadingPath.set("");
      workspaceTreeError.set("");
      workspaceTreeSelectionPath.set("");
    });
  }

  function resetWorkspaceState() {
    workspaceRequestSeq += 1;
    batch(() => {
      workspaceDir.set("");
      workspaceSource.set("none");
      workspaceLoading.set(false);
      workspaceSaving.set(false);
      workspaceOpening.set(false);
      workspaceDownloading.set(false);
      workspaceError.set("");
      topicContext.set(null);
      workspaceBrowserOpen.set(false);
      workspaceBrowserPendingMode.set(false);
      pendingWorkspaceDir.set("");
      workspaceSidebarTabID.set(TOPIC_TAB_ID);
      resetWorkspaceTreeState();
    });
  }

  /**
   * A workspace as a runtime reports it. `endpointRef` names the runtime when the payload is its
   * own answer: its `home_dir` (the host's home, absent from runtimes that do not report it) is
   * kept for it. Without one (a payload made here) the home known for the endpoint stays.
   */
  function applyWorkspacePayload(data: any, endpointRef = "") {
    const dir = String(data?.workspace_dir || "").trim();
    const raw = String(data?.source || "").trim().toLowerCase();
    const source = ["attachment", "default", "none", "todo"].includes(raw) ? raw : dir ? "attachment" : "none";
    const ref = String(endpointRef || "").trim();
    batch(() => {
      if (ref) {
        const home = typeof data?.home_dir === "string" ? data.home_dir.trim() : "";
        const known = untracked(workspaceHome);
        if (home) workspaceHome.set({ endpointRef: ref, dir: home });
        else if (known?.endpointRef === ref) workspaceHome.set(null);
      }
      workspaceDir.set(dir);
      workspaceSource.set(source);
      workspaceError.set("");
      resetWorkspaceTreeState();
    });
  }

  function applyTopicMetadataPayload(data: any, endpointRef: string) {
    const workspace = data?.workspace && typeof data.workspace === "object" ? data.workspace : data;
    applyWorkspacePayload(workspace, endpointRef);
    const context = data?.context && typeof data.context === "object" ? data.context : null;
    topicContext.set(context && context.available ? context : null);
  }

  async function refreshWorkspaceState() {
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    const topicID = String(untracked(workspaceTopicID) || "").trim();
    const request = ++workspaceRequestSeq;
    if (!endpointRef || !topicID) {
      resetWorkspaceState();
      return true;
    }
    batch(() => {
      workspaceLoading.set(true);
      workspaceError.set("");
    });
    try {
      const data = await runtimeApiFetchForEndpoint(endpointRef, `/topic/${encodeURIComponent(topicID)}/metadata`);
      if (request !== workspaceRequestSeq) return false;
      applyTopicMetadataPayload(data, endpointRef);
      if (untracked(workspaceSidebarOpen) && untracked(workspaceSidebarTabID) === WORKSPACE_TAB_ID && String(untracked(workspaceDir) || "").trim()) {
        await loadWorkspaceTree("", { force: true });
      }
      return true;
    } catch (error) {
      if (request !== workspaceRequestSeq) return false;
      batch(() => {
        workspaceDir.set("");
        workspaceSource.set("none");
        resetWorkspaceTreeState();
        workspaceError.set(errorMessage(error, t("msg_load_failed")));
      });
      return false;
    } finally {
      if (request === workspaceRequestSeq) workspaceLoading.set(false);
    }
  }

  /**
   * Shows `next` at the right. On wide windows a column that comes or goes does so in one motion
   * (the Vue console animates its grid column over the slow token): the conversation narrows or
   * widens and the column fades in or out with it.
   */
  function setRightPanel(next: RightPanel) {
    const visible = (panel: RightPanel) =>
      !untracked(mobileMode) &&
      untracked(showChatPane) &&
      ((panel.kind === "workspace" && untracked(workspaceSidebarAvailable)) ||
        (panel.kind === "canvas" && untracked(canvasSidebarAvailable) && untracked(() => canvas.available())));
    if (visible(untracked(rightPanel)) !== visible(next)) easeRightColumns();
    rightPanel.set(next);
  }

  /** The motion of a column coming or going at the conversation's right (the workspace panel, Solo's
   * dashboard): it fades, and the columns beside it ease to their new widths. For the next commit. */
  function easeRightColumns() {
    LayoutAnimation.configureNext({
      duration: motionMs(MOTION_SLOW),
      create: { type: "easeInEaseOut", property: "opacity" },
      update: { type: "easeInEaseOut" },
      delete: { type: "easeInEaseOut", property: "opacity" },
    });
  }

  /** Shows `next` in the detail panel (on wide windows the workbench slides in and out itself). */
  function setActivityDetail(next: ActivityDetailRef | null) {
    activityDetail.set(next);
  }

  function rememberWorkspaceSidebarOpen(open: boolean) {
    localStore.setItem(WORKSPACE_SIDEBAR_OPEN_STORAGE_KEY, open ? "true" : "false");
  }

  function toggleWorkspaceSidebar() {
    if (!untracked(workspaceSidebarAvailable)) return;
    const open = !untracked(workspaceSidebarOpen);
    batch(() => {
      setRightPanel(open ? RIGHT_PANEL_WORKSPACE : RIGHT_PANEL_NONE);
      rememberWorkspaceSidebarOpen(open);
      // Opened over Solo's dashboard, it takes its place: the dashboard is shut, not waiting under it.
      if (open && untracked(soloThreadsAtRight) && untracked(soloDashboardWanted)) setSoloDashboardWanted(false);
    });
  }

  function shutWorkspaceSidebar() {
    setRightPanel(RIGHT_PANEL_NONE);
    rememberWorkspaceSidebarOpen(false);
  }

  function closeMobileWorkspaceSidebar() {
    if (untracked(workspaceSidebarOpen)) shutWorkspaceSidebar();
  }

  /**
   * Opens an entry of a reply (its DETAILS trigger or a worker chip) in the detail panel (the
   * frame's workbench); pressing the same sheet's entry again (DETAILS while any reply detail tab
   * of this reply is open, or the same worker chip) closes it. The workspace panel stays as it is.
   */
  function openActivityDetail(ref: ActivityDetailRef) {
    const next = normalizeActivityDetail(ref);
    if (!next) return;
    if (activityDetailSheetKey(untracked(activityDetail)) === activityDetailSheetKey(next)) {
      closeActivityDetail({ restoreFocus: false });
      return;
    }
    setActivityDetail(next);
  }

  /** Switches among the four reply detail tabs on the currently open reply without remounting. */
  function selectActivityDetailKind(kind: ReplyDetailKind) {
    const current = untracked(activityDetail);
    if (!current || current.kind === kind || !isReplyDetailKind(current.kind)) return;
    setActivityDetail({ itemID: current.itemID, taskID: current.taskID, kind });
  }

  /**
   * Closes the detail panel. The entry that opened it takes the keyboard focus back, unless the
   * composer has it: pressing an entry need not take the focus from the field (the desktops'
   * pointer), and typing then goes on where it was.
   */
  function closeActivityDetail(options: { restoreFocus?: boolean } = {}) {
    const current = untracked(activityDetail);
    if (!current) return;
    setActivityDetail(null);
    if (options.restoreFocus === false || composer?.focused()) return;
    detailFocusReturn.request(activityDetailKey(current));
  }

  /**
   * Resolves the Processes tab of `ref` once its task has no process running: falls back to the
   * first remaining reply detail tab (`activity → reasoning → plan`) when another exists, keeping
   * the workbench open, and closes the workbench only when `processes` was the sole tab. When a
   * Stop pressed in it ended the last process (and the composer is not focused), moves keyboard
   * focus cleanly to the reply's DETAILS trigger rather than stranding it on the unmounted Stop.
   */
  function closeEndedProcesses(ref: ActivityDetailRef, byStop: boolean) {
    const current = untracked(activityDetail);
    if (!current || current.kind !== "processes" || activityDetailKey(current) !== activityDetailKey(ref)) return;
    const item = findActivityDetailItem(untracked(chatHistoryItems), current);
    const fallback = firstReplyDetailKind(item, { processesLive: false });
    if (fallback) {
      setActivityDetail({ itemID: current.itemID, taskID: current.taskID, kind: fallback });
      if (byStop && !composer?.focused()) detailFocusReturn.request(activityDetailKey({ ...current, kind: fallback }));
      return;
    }
    setActivityDetail(null);
    if (!byStop || composer?.focused()) return;
    detailFocusReturn.request(activityDetailKey(current));
  }

  function onWorkspaceTabChange(id: string) {
    workspaceSidebarTabID.set(String(id || "").trim() || TOPIC_TAB_ID);
    if (id === WORKSPACE_TAB_ID && String(untracked(workspaceDir) || "").trim() && !hasOwnTreePath(untracked(workspaceTreeItems), "")) {
      void loadWorkspaceTree("", { force: true });
    }
  }

  async function loadWorkspaceTree(treePath = "", options: { force?: boolean } = {}) {
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    const topicID = String(untracked(workspaceTopicID) || "").trim();
    const currentDir = String(untracked(workspaceDir) || "").trim();
    const path = String(treePath || "").trim();
    if (!endpointRef || !topicID || !currentDir) {
      resetWorkspaceTreeState();
      return false;
    }
    if (!path && options.force === true) resetWorkspaceTreeState();
    batch(() => {
      workspaceTreeLoading.set(true);
      workspaceTreeLoadingPath.set(path);
    });
    try {
      const query = new URLSearchParams();
      query.set("topic_id", topicID);
      if (path) query.set("path", path);
      const data = await runtimeApiFetchForEndpoint(endpointRef, `/workspace/tree?${query.toString()}`);
      setTreeItems(treeItemsRef, path, data?.items);
      if (path) setTreeExpanded(treeExpandedRef, path, true);
      workspaceTreeError.set("");
      return true;
    } catch (error) {
      workspaceTreeError.set(errorMessage(error, t("msg_load_failed")));
      return false;
    } finally {
      if (untracked(workspaceTreeLoadingPath) === path) {
        batch(() => {
          workspaceTreeLoading.set(false);
          workspaceTreeLoadingPath.set("");
        });
      }
    }
  }

  async function toggleWorkspaceTreeNode(entry: any) {
    const path = String(entry?.path || "").trim();
    if (!entry?.is_dir || !path) return;
    if (untracked(workspaceTreeExpanded)[path]) {
      setTreeExpanded(treeExpandedRef, path, false);
      return;
    }
    if (!hasOwnTreePath(untracked(workspaceTreeItems), path)) {
      if (!(await loadWorkspaceTree(path))) return;
    }
    setTreeExpanded(treeExpandedRef, path, true);
  }

  async function selectWorkspaceTreeNode(row: any) {
    const entry = row?.entry || row;
    const path = String(entry?.path || "").trim();
    if (!path) return;
    workspaceTreeSelectionPath.set(path);
    if (row?.expandable) await toggleWorkspaceTreeNode(entry);
  }

  function addWorkspaceSelectionToComposer() {
    if (untracked(composerDisabled)) return;
    const path = String(untracked(workspaceSelectedTreeEntry)?.path || "").trim();
    if (path) insertComposerText(path);
  }

  async function openWorkspaceSelection() {
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    const topicID = String(untracked(workspaceTopicID) || "").trim();
    const path = String(untracked(workspaceSelectedTreeEntry)?.path || "").trim();
    if (!endpointRef || !topicID || !path || untracked(workspaceOpening)) return;
    batch(() => {
      workspaceOpening.set(true);
      workspaceError.set("");
    });
    try {
      await runtimeApiFetchForEndpoint(endpointRef, "/workspace/open", { method: "POST", body: { topic_id: topicID, path } });
    } catch (error) {
      workspaceError.set(errorMessage(error, t("msg_load_failed")));
    } finally {
      workspaceOpening.set(false);
    }
  }

  async function downloadWorkspaceSelection() {
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    const topicID = String(untracked(workspaceTopicID) || "").trim();
    const entry = untracked(workspaceSelectedTreeEntry);
    const path = String(entry?.path || "").trim();
    if (!endpointRef || !topicID || !path || entry?.is_dir || untracked(workspaceDownloading)) return;
    batch(() => {
      workspaceDownloading.set(true);
      workspaceError.set("");
    });
    try {
      const query = new URLSearchParams();
      query.set("dir_name", "workspace_dir");
      query.set("topic_id", topicID);
      query.set("path", path);
      await saveEndpointFile(endpointRef, `/files/download?${query.toString()}`, workspaceDownloadFilename(entry));
    } catch (error) {
      workspaceError.set(errorMessage(error, t("msg_load_failed")));
    } finally {
      workspaceDownloading.set(false);
    }
  }

  function openWorkspaceBrowser(options: { pending?: boolean } = {}) {
    const pending = Boolean(options.pending);
    if (pending ? untracked(composerWorkspaceAttachDisabled) : untracked(workspaceAttachDisabled)) return;
    batch(() => {
      workspaceBrowserPendingMode.set(pending);
      workspaceBrowserOpen.set(true);
    });
  }

  function closeWorkspaceBrowser() {
    batch(() => {
      workspaceBrowserOpen.set(false);
      workspaceBrowserPendingMode.set(false);
    });
  }

  async function attachWorkspace(dir: string) {
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    const topicID = String(untracked(workspaceTopicID) || "").trim();
    const next = String(dir || "").trim();
    if (!endpointRef || !next || untracked(workspaceSaving)) return;
    if (untracked(workspaceBrowserPendingMode) || !topicID) {
      batch(() => {
        pendingWorkspaceDir.set(next);
        workspaceBrowserOpen.set(false);
        workspaceBrowserPendingMode.set(false);
      });
      rememberRecentWorkspaceDir(next);
      return;
    }
    batch(() => {
      workspaceSaving.set(true);
      workspaceError.set("");
    });
    try {
      workspaceChanges += 1;
      composerPaste.recheck();
      const data = await runtimeApiFetchForEndpoint(endpointRef, "/workspace", { method: "PUT", body: { topic_id: topicID, workspace_dir: next } });
      rememberRecentWorkspaceDir(String(data?.workspace_dir || next || "").trim());
      applyWorkspacePayload(data, endpointRef);
      workspaceBrowserOpen.set(false);
      if (untracked(workspaceSidebarOpen)) await loadWorkspaceTree("", { force: true });
    } catch (error) {
      pushNotice({ type: "error", text: errorMessage(error, t("msg_save_failed")) });
    } finally {
      workspaceSaving.set(false);
    }
  }

  async function detachWorkspace() {
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    const topicID = String(untracked(workspaceTopicID) || "").trim();
    if (!endpointRef || !topicID || untracked(workspaceDetachDisabled)) return;
    batch(() => {
      workspaceSaving.set(true);
      workspaceError.set("");
    });
    try {
      workspaceChanges += 1;
      composerPaste.recheck();
      applyWorkspacePayload(await runtimeApiFetchForEndpoint(endpointRef, `/workspace?topic_id=${encodeURIComponent(topicID)}`, { method: "DELETE" }), endpointRef);
    } catch (error) {
      pushNotice({ type: "error", text: errorMessage(error, t("msg_save_failed")) });
    } finally {
      workspaceSaving.set(false);
    }
  }

  /* ---------- routes ---------- */

  function chatRoutePath(topicID = "") {
    const id = normalizeTopicID(topicID);
    return endpointRoutePath(endpointState.selectedRef, id ? `/chat/${encodeURIComponent(id)}` : "/chat");
  }

  function syncChatRoute(topicID: string, options: { replace?: boolean } = {}) {
    const next = chatRoutePath(topicID);
    const now = untracked(currentRoute);
    if (now.path === next) return Promise.resolve();
    const query = new URLSearchParams(now.query).toString();
    const target = query ? `${next}?${query}` : next;
    return options.replace ? router.replace(target) : router.push(target);
  }

  /* ---------- history ---------- */

  // The newest message is the last item, at the end of the list's content (its 20pt end padding
  // under it). Resolved natively, the scroll also follows the end while rows are measured.
  const stickToBottom = (animated = false) => {
    beforeHistoryScroll?.();
    historyList?.scrollToEnd({ animated });
  };
  // How far the history is scrolled up from the newest message, in points (ChatHistoryList keeps it).
  let historyDistanceFromEnd = 0;
  let historyViewport = 0;

  function scrollHistoryToBottom(options: { force?: boolean; smooth?: boolean } = {}) {
    // The list follows the newest message while it is at it (ChatHistoryList); a send or a load
    // moves back to it. A send glides there when it is near (within 1.5 screens), and jumps from
    // farther, so the view never trails the conversation (the Vue console's scrollHistoryToBottom).
    if (!options.force && !options.smooth) return;
    const near = historyDistanceFromEnd <= Math.max(1, historyViewport) * 1.5;
    const animated = Boolean(options.smooth) && near;
    setTimeout(() => stickToBottom(animated), 0);
  }

  // The phone's "Jump to latest": the reader goes back to the newest message, gliding when near and
  // not asking for less motion.
  function jumpToLatest() {
    scrollHistoryToBottom({ force: true, smooth: !untracked(reduceMotion) });
  }

  function replaceHistoryItems(items: HistoryItem[]) {
    chatHistoryItems.set(applyDefaultHistoryDurationVisibility(items));
    scheduleLiveHistorySave();
  }

  /* ---------- the runs under way, kept while the conversation is away ---------- */

  // A run's message, its status and what it has said so far are in this page's rows alone until
  // it ends (the kept history holds finished runs only, keepHistoryAnswer). A snapshot of those
  // rows (liveHistorySnapshot) is kept beside it, under a key of its own and in memory only, so
  // the conversation opened again in this session shows them in its first frame (loadHistory).
  // The runtime's answer and the stream then correct it. It is never written to disk.
  const LIVE_HISTORY_SAVE_MS = 250;
  let liveHistoryTimer: ReturnType<typeof setTimeout> | undefined;
  /** The rows last kept, and under which key: rows are replaced, never changed, so the same rows are the same snapshot. */
  let liveHistoryKept: { key: string; rows: HistoryItem[] } | null = null;
  // Every last answer was forgotten since (a logout, a rejected session, another account): the
  // rows on screen are the ended session's, and are not kept until the runtime answers again.
  let liveHistoryEpoch = resourceEpoch();

  const liveHistoryKey = (endpointRef: string, path: string) => resourceKey("chat", "live-history", endpointRef, path);

  // The conversation a history scope (currentHistoryScope) names: its agent, and its topic where
  // the console has topics. None for a topic not created yet.
  function conversationOfScope(scope: string): { endpointRef: string; topicID: string } | null {
    const at = scope.indexOf("\u0000");
    const endpointRef = (at < 0 ? scope : scope.slice(0, at)).trim();
    if (!endpointRef) return null;
    if (at < 0) return { endpointRef, topicID: "" };
    const topicID = scope.slice(at + 1);
    if (!topicID || topicID.startsWith("\u0001")) return null;
    return { endpointRef, topicID };
  }

  // The snapshot's key for a conversation: the endpoint and the path of its newest page, as the
  // kept history's key has them.
  function liveHistoryKeyOfConversation(conversation: { endpointRef: string; topicID: string } | null) {
    if (!conversation) return "";
    const path = `/tasks?limit=${CHAT_HISTORY_LIMIT}`;
    return liveHistoryKey(conversation.endpointRef, conversation.topicID ? `${path}&topic_id=${encodeURIComponent(conversation.topicID)}` : path);
  }

  const liveHistoryKeyOfScope = (scope: string) => liveHistoryKeyOfConversation(conversationOfScope(scope));

  function liveHistoryKeyOfTopic(endpointRef: string, topicID: string) {
    if (!untracked(consoleTopicsEnabled)) return liveHistoryKeyOfScope(endpointRef);
    return topicID ? liveHistoryKeyOfScope(`${endpointRef}\u0000${topicID}`) : "";
  }

  function peekLiveHistory(key: string): HistoryItem[] {
    const kept = key ? peekResource(key) : undefined;
    return Array.isArray(kept) ? (kept as HistoryItem[]) : [];
  }

  function writeLiveHistory(key: string, rows: HistoryItem[]) {
    // (An empty key would name every kept answer.)
    if (!key) return;
    if (rows.length > 0) writeResource(key, rows, { group: "live-history", persist: false });
    else if (peekResource(key) !== undefined) invalidateResource(key);
  }

  // Keeps, as the snapshot of the conversation `scope` names, the rows on screen that are its own:
  // each row says which agent and topic it is of, and a row of another conversation is never kept
  // under this one's key, whichever scope the caller passes (the list may hold two conversations'
  // rows for a moment: a message sent while a conversation still loads over the one before it).
  function saveLiveHistory(scope: string) {
    clearTimeout(liveHistoryTimer);
    liveHistoryTimer = undefined;
    const conversation = conversationOfScope(scope);
    const key = liveHistoryKeyOfConversation(conversation);
    if (!key || resourceEpoch() !== liveHistoryEpoch) return;
    const rows = liveHistoryRows(untracked(chatHistoryItems), conversation) as HistoryItem[];
    const kept = liveHistoryKept;
    if (kept && kept.key === key && kept.rows.length === rows.length && rows.every((row, i) => row === kept.rows[i]) && (rows.length > 0) === (peekResource(key) !== undefined)) return;
    liveHistoryKept = { key, rows };
    writeLiveHistory(key, liveHistorySnapshot(rows, conversation) as HistoryItem[]);
  }

  // The rows on screen are the selected conversation's: not while another one loads under them.
  function saveShownLiveHistory() {
    const scope = untracked(historyItemsScope);
    if (viewActive && scope === historyScope()) saveLiveHistory(scope);
  }

  // A stream changes the rows many times a second: the snapshot follows a few times a second, and
  // leaving the conversation writes the last one at once (loadHistory, cleanup).
  function scheduleLiveHistorySave() {
    if (liveHistoryTimer !== undefined || !viewActive) return;
    liveHistoryTimer = setTimeout(() => {
      liveHistoryTimer = undefined;
      saveShownLiveHistory();
    }, LIVE_HISTORY_SAVE_MS);
  }

  // A task ended, or is gone: no snapshot shows it under way again.
  function forgetLiveTasks(key: string, taskIDs: string[]) {
    for (const taskID of taskIDs) sentTasks.delete(taskID);
    if (!key || taskIDs.length === 0) return;
    const kept = peekLiveHistory(key);
    if (kept.length === 0) return;
    const left = withoutLiveHistoryTasks(kept, taskIDs) as HistoryItem[];
    if (left === kept) return;
    liveHistoryKept = null;
    writeLiveHistory(key, left);
  }

  async function copyHistoryItem(item: HistoryItem) {
    const text = String(item?.text || "");
    if (!text.trim()) return;
    try {
      await copyText(text);
      batch(() => {
        copiedHistoryItemID.set(String(item?.id || ""));
        copySeq.update((n) => n + 1);
      });
      clearTimeout(copiedHistoryTimer);
      copiedHistoryTimer = setTimeout(() => copiedHistoryItemID.set(""), 1200);
    } catch (error) {
      // Copy should not compete with task errors in the chat error surface.
      console.warn("chat: copy failed", errorMessage(error, ""));
    }
  }

  function clearPollTimers() {
    pollGeneration += 1;
    for (const tracked of trackedTasks.values()) clearTimeout(tracked.timer);
    trackedTasks.clear();
  }

  function closeTaskStream(taskID: string) {
    const key = String(taskID || "").trim();
    const active = key ? streamSockets.get(key) : undefined;
    if (!active) return;
    active.closing = true;
    active.cancelFlush?.();
    try {
      active.socket.close();
    } catch {
      // Already closed.
    }
    streamSockets.delete(key);
  }

  function clearStreamSockets() {
    for (const taskID of [...streamSockets.keys()]) closeTaskStream(taskID);
  }

  function applyHistoryPatch(items: HistoryItem[], id: string, patch: Record<string, unknown>): HistoryItem[] {
    const index = items.findIndex((item) => item.id === id);
    if (index < 0) return items;
    const current = items[index] as Record<string, unknown>;
    const keys = Object.keys(patch);
    if (keys.length === 0 || keys.every((k) => current[k] === patch[k])) return items;
    const next = items.slice();
    next[index] = { ...items[index], ...patch };
    return next;
  }

  function patchHistoryItem(id: string, patch: Record<string, unknown>) {
    const current = untracked(chatHistoryItems);
    const next = applyHistoryPatch(current, id, patch);
    if (next !== current) replaceHistoryItems(next);
  }

  function resolveAgentHistoryIDIn(items: HistoryItem[], taskID: string, preferred = "") {
    if (preferred && items.some((item) => item.id === preferred)) return preferred;
    const key = String(taskID || "").trim();
    if (!key) return "";
    return String(items.find((item) => String(item?.role || "") === "agent" && String(item?.taskId || "").trim() === key)?.id || "").trim();
  }

  function resolveAgentHistoryID(taskID: string, preferred = "") {
    return resolveAgentHistoryIDIn(untracked(chatHistoryItems), taskID, preferred);
  }

  function patchAgentHistoryItem(taskID: string, historyID: string, patch: Record<string, unknown>) {
    const id = resolveAgentHistoryID(taskID, historyID);
    if (id) patchHistoryItem(id, patch);
    return id;
  }

  async function startTaskStream(taskID: string, historyID: string, endpointRef: string) {
    void refreshTopicActivity();
    const key = String(taskID || "").trim();
    if (!key || !supportsConsoleTaskStream(endpointRef)) return;
    const existing = streamSockets.get(key);
    // A socket dropped while the page was in the background is replaced.
    if (
      existing &&
      existing.historyID === historyID &&
      existing.endpointRef === endpointRef &&
      (existing.socket.readyState <= WebSocket.OPEN || existing.isDrainingDone?.())
    ) {
      return;
    }
    closeTaskStream(key);
    // Followed from here on, as a poll's task is (pollTask): until it ends or the conversation is left.
    if (!trackedTasks.has(key)) trackedTasks.set(key, { historyID, endpointRef, failures: 0 });
    const generation = pollGeneration;
    let ticket = "";
    try {
      ticket = String((await createConsoleStreamTicket())?.ticket || "").trim();
    } catch {
      return;
    }
    // While the ticket was on its way: the conversation was left, the task ended, or another
    // request's socket came first.
    if (!viewActive || generation !== pollGeneration || !trackedTasks.has(key) || streamSockets.has(key)) return;
    const url = buildConsoleStreamURL(ticket, key, endpointRef);
    if (!url) return;
    let socket: WebSocket;
    try {
      socket = openConsoleWebSocket(url);
    } catch (error) {
      // Polling stays the fallback.
      console.warn("chat: task stream", errorMessage(error, ""));
      return;
    }
    // Coalesce metadata bursts with setTimeout (never requestAnimationFrame, which is 0 Hz inside
    // nsh's hidden <iframe> in Gecko/Firefox) and pace streamed reply text through `nextStreamPrefix`
    // at ~45 Hz (`STREAM_TICK_MS`) so bursty 40-150 ms snapshots flow smoothly instead of jumping.
    const STREAM_COALESCE_MS = 32;
    let pendingFrames: any[] = [];
    let flushTimer: ReturnType<typeof setTimeout> | undefined;
    let paceTimer: ReturnType<typeof setTimeout> | undefined;
    let lastFlushAt = -Infinity;
    let shownText: string | null = null;
    let targetText: string | null = null;
    let streamStarted = false;
    let terminalDone = false;
    let terminalStatus = "";
    let finishTicks = 0;
    let skillExtractWaiting = false;
    let skillExtractTimer: ReturnType<typeof setTimeout> | undefined;

    const clearSkillExtractTimer = () => {
      if (skillExtractTimer !== undefined) {
        clearTimeout(skillExtractTimer);
        skillExtractTimer = undefined;
      }
    };
    const clearPaceTimer = () => {
      if (paceTimer !== undefined) {
        clearTimeout(paceTimer);
        paceTimer = undefined;
      }
    };
    const cancelFlush = () => {
      if (flushTimer !== undefined) {
        clearTimeout(flushTimer);
        flushTimer = undefined;
      }
      clearPaceTimer();
      clearSkillExtractTimer();
      pendingFrames = [];
      targetText = null;
      terminalDone = false;
      skillExtractWaiting = false;
    };
    const isDrainingDone = () =>
      terminalDone && targetText !== null && shownText !== targetText;
    const isAwaitingSkillExtract = () => skillExtractWaiting;

    const entry = { socket, historyID, endpointRef, closing: false, cancelFlush, isDrainingDone, isAwaitingSkillExtract };
    streamSockets.set(key, entry);

    const armSkillExtractTimeout = () => {
      if (skillExtractTimer === undefined) {
        skillExtractTimer = setTimeout(() => {
          skillExtractTimer = undefined;
          skillExtractWaiting = false;
          if (streamSockets.get(key) === entry) closeTaskStream(key);
        }, 45000);
      }
    };

    const completeTerminalStream = () => {
      if (skillExtractWaiting) {
        armSkillExtractTimeout();
      } else {
        closeTaskStream(key);
      }
      if (viewActive && generation === pollGeneration && trackedTasks.has(key)) {
        scheduleTaskPoll(key, historyID, endpointRef, 0);
      }
    };

    const stepStreamText = () => {
      paceTimer = undefined;
      if (streamSockets.get(key) !== entry || targetText === null) return;
      const currentShown = shownText ?? "";
      if (currentShown === targetText) {
        if (terminalDone) {
          if (terminalStatus) patchAgentHistoryItem(key, historyID, { status: terminalStatus });
          completeTerminalStream();
        }
        return;
      }
      if (terminalDone) finishTicks += 1;
      const nextShown =
        untracked(reduceMotion) || (terminalDone && finishTicks >= 8)
          ? targetText
          : nextStreamPrefix(currentShown, targetText, { finishing: terminalDone });
      shownText = nextShown;
      const doneNow = terminalDone && nextShown === targetText;
      const patch: Record<string, unknown> = { text: nextShown, awaiting: false };
      if (doneNow && terminalStatus) patch.status = terminalStatus;
      patchAgentHistoryItem(key, historyID, patch);
      if (doneNow) {
        completeTerminalStream();
        return;
      }
      if (nextShown !== targetText) {
        paceTimer = setTimeout(stepStreamText, STREAM_TICK_MS);
      }
    };

    const scheduleTextPace = () => {
      if (paceTimer === undefined && targetText !== null && shownText !== targetText) {
        paceTimer = setTimeout(stepStreamText, STREAM_TICK_MS);
      }
    };

    const flushStreamFrames = () => {
      flushTimer = undefined;
      if (streamSockets.get(key) !== entry || pendingFrames.length === 0) return;
      lastFlushAt = Date.now();
      const batchFrames = pendingFrames;
      pendingFrames = [];
      let items = untracked(chatHistoryItems);
      const startItems = items;
      let refreshActivity = false;
      let closeNow = false;
      for (const frame of batchFrames) {
        if (frame.skill_suggestion && typeof frame.skill_suggestion === "object") {
          upsertTopicSkillSuggestion(frame.skill_suggestion);
        }
        if (frame.skill_extract_pending === true) {
          skillExtractWaiting = true;
        }
        if (frame.skill_extract_done === true) {
          skillExtractWaiting = false;
          clearSkillExtractTimer();
        }
        if (typeof frame.user_reaction === "string" && frame.user_reaction.trim() !== "") {
          items = applyUserReaction(items, key, frame.user_reaction, endpointRef);
        }
        const targetID = resolveAgentHistoryIDIn(items, key, historyID);
        const existingItem = (targetID ? items.find((item) => item.id === targetID) : null) || null;
        const isPreview = frame.preview === true;
        const patch: Record<string, unknown> = {};
        if (Array.isArray(frame.attachments)) patch.attachments = frame.attachments;
        if (frame.plan && typeof frame.plan === "object") patch.plan = normalizePlan(frame.plan);
        if (Array.isArray(frame.insights) && frame.insights.length > 0) patch.insights = normalizeInsights(frame.insights);
        if (Array.isArray(frame.questions) && frame.questions.length > 0) patch.questions = normalizeQuestions(frame.questions);
        if (Array.isArray(frame.elevations) && frame.elevations.length > 0) patch.elevations = normalizeElevations(frame.elevations);
        if (frame.activity && typeof frame.activity === "object") patch.activity = normalizeActivity(frame.activity);
        if (typeof frame.reasoning === "string" && frame.reasoning.trim() !== "") patch.reasoning = normalizeReasoning(frame.reasoning);

        const nextStatus = typeof frame.status === "string" && frame.status !== "" ? normalizeTaskStatus(frame.status) : "";

        if (frame.done && frame.user_reaction && !frame.text && !frame.error) {
          clearPaceTimer();
          shownText = "";
          targetText = null;
          terminalDone = false;
          patch.text = "";
          patch.awaiting = false;
          if (nextStatus) patch.status = nextStatus;
          closeNow = true;
        } else if (frame.clear_text === true) {
          // The text shown so far came from a response that called tools, not the reply.
          clearPaceTimer();
          shownText = "";
          targetText = null;
          streamStarted = false;
          terminalDone = false;
          finishTicks = 0;
          patch.text = buildPollingHint(untracked(activeAgentName), t, historyPendingSeed(existingItem, key));
          patch.awaiting = true;
          if (nextStatus) patch.status = nextStatus;
        } else if (!isPreview && typeof frame.error === "string" && frame.error !== "") {
          clearPaceTimer();
          shownText = frame.error;
          targetText = frame.error;
          terminalDone = false;
          patch.text = frame.error;
          patch.awaiting = false;
          if (nextStatus) patch.status = nextStatus;
          if (frame.done) closeNow = true;
        } else if (!isPreview && typeof frame.text === "string" && frame.text !== "") {
          if (shownText === null) {
            shownText = existingItem && existingItem.awaiting !== true ? String(existingItem.text || "") : "";
          }
          const canPace =
            !untracked(reduceMotion) &&
            (streamStarted || existingItem?.awaiting === true || !frame.done);
          streamStarted = true;
          targetText = frame.text;
          if (frame.done) {
            terminalDone = true;
            terminalStatus = nextStatus || "done";
          }
          if (!canPace) {
            clearPaceTimer();
            shownText = frame.text;
            patch.text = frame.text;
            patch.awaiting = false;
            if (nextStatus) patch.status = nextStatus;
            if (frame.done) closeNow = true;
          } else {
            if (shownText === "" || !frame.text.startsWith(shownText)) {
              shownText = nextStreamPrefix(shownText, frame.text, {
                first: shownText === "",
                finishing: Boolean(frame.done),
              });
              patch.text = shownText;
              patch.awaiting = false;
            }
            if (shownText === frame.text) {
              clearPaceTimer();
              patch.text = frame.text;
              patch.awaiting = false;
              if (frame.done) {
                patch.status = terminalStatus || nextStatus || "done";
                closeNow = true;
              } else if (nextStatus) {
                patch.status = nextStatus;
              }
            } else {
              // Keep status running while the tail glides to completion so Markdown streaming
              // options and the composer beam settle together with the final words.
              patch.status = frame.done ? "running" : nextStatus || "running";
            }
          }
        } else {
          if (frame.done) {
            if (targetText !== null && shownText !== targetText) {
              terminalDone = true;
              terminalStatus = nextStatus || "done";
            } else {
              if (nextStatus) patch.status = nextStatus;
              closeNow = true;
            }
          } else if (nextStatus) {
            patch.status = nextStatus;
          }
        }

        if (targetID && Object.keys(patch).length > 0) {
          items = applyHistoryPatch(items, targetID, patch);
        }
        if (patch.questions && taskWaitingForAnswer(existingItem) !== taskWaitingForAnswer({ ...existingItem, ...patch })) {
          refreshActivity = true;
        }
      }
      if (items !== startItems) replaceHistoryItems(items);
      if (refreshActivity) void refreshTopicActivity();
      if (closeNow) {
        // The run ended: its snapshot goes at once. Post-turn skill extraction (if armed) may
        // still push a non-blocking suggestion card before closing the socket.
        saveShownLiveHistory();
        if (skillExtractWaiting) {
          armSkillExtractTimeout();
        } else {
          closeTaskStream(key);
        }
      } else scheduleTextPace();
    };

    socket.onmessage = (event) => {
      if (streamSockets.get(key) !== entry) return;
      const frame = safeJSON(typeof event.data === "string" ? event.data : "", null);
      if (!frame || typeof frame !== "object") return;
      pendingFrames.push(frame);
      const immediate =
        Boolean(frame.done) ||
        frame.clear_text === true ||
        Boolean(frame.user_reaction) ||
        Boolean(frame.error) ||
        Boolean(frame.questions) ||
        Boolean(frame.elevations) ||
        Boolean(frame.attachments) ||
        Boolean(frame.skill_suggestion) ||
        frame.skill_extract_done === true;
      const elapsed = Date.now() - lastFlushAt;
      if (immediate || (flushTimer === undefined && elapsed >= STREAM_COALESCE_MS)) {
        if (flushTimer !== undefined) {
          clearTimeout(flushTimer);
          flushTimer = undefined;
        }
        flushStreamFrames();
      } else if (flushTimer === undefined) {
        flushTimer = setTimeout(flushStreamFrames, Math.max(1, STREAM_COALESCE_MS - elapsed));
      }
    };
    socket.onclose = () => {
      if (streamSockets.get(key) === entry) {
        if (!entry.closing && pendingFrames.length > 0) {
          if (flushTimer !== undefined) {
            clearTimeout(flushTimer);
            flushTimer = undefined;
          }
          flushStreamFrames();
        }
        // If `done: true` was already received and the short tail glide is finishing, keep the
        // entry alive for those last few ticks; `completeTerminalStream` will tear it down.
        if (!entry.closing && isDrainingDone()) {
          scheduleTextPace();
          return;
        }
        cancelFlush();
        streamSockets.delete(key);
      }
    };
    socket.onerror = () => {
      // Polling stays active as the fallback path.
    };
  }

  function staticHistoryItem(id: string, text: string): HistoryItem {
    return { id, role: "system", text, status: "", timeText: "", durationText: "", durationVisible: false, durationVisibleManual: false, taskId: "", rawJSON: "" };
  }

  function emptyHistoryItem() {
    if (untracked(consoleTopicsEnabled) && untracked(creatingTopic)) return staticHistoryItem("chat-new-topic", t("chat_new_topic_intro"));
    if (untracked(consoleTopicsEnabled) && normalizeTopicID(untracked(selectedTopicID))) return staticHistoryItem("chat-topic-empty", t("chat_topic_empty"));
    return staticHistoryItem("chat-intro", t("chat_intro"));
  }

  function topicActivityState(topic: any) {
    return topicActivity().get(normalizeTopicID(topic?.id))?.status || "";
  }

  function topicActivityLabel(topic: any) {
    const status = topicActivityState(topic);
    if (status === TOPIC_ACTIVITY_DONE) return t("chat_topic_status_done");
    if (status === TOPIC_ACTIVITY_WAITING) return t("chat_topic_status_waiting");
    return status === TOPIC_ACTIVITY_PENDING ? t("chat_topic_status_pending") : t("chat_topic_status_running");
  }

  function shownTopicID() {
    return untracked(() =>
      shownConversationTopic({
        topicID: normalizeTopicID(selectedTopicID()),
        viewActive: viewActive && (pageShown ? pageShown() : true),
        showChatPane: showChatPane(),
        creatingTopic: creatingTopic(),
      }),
    );
  }

  const topicIsActive = (topic: any) =>
    !mobileMode() && normalizeTopicID(topic?.id) === normalizeTopicID(selectedTopicID()) && !creatingTopic();

  function pushHistoryItem(partial: Record<string, any>) {
    const item: HistoryItem = {
      id: newHistoryID(),
      role: String(partial?.role || "system"),
      text: String(partial?.text || ""),
      files: normalizeHistoryFileReferences(partial?.files),
      endpointRef: String(partial?.endpointRef || "").trim(),
      topicID: normalizeTopicID(partial?.topicID),
      plan: normalizePlan(partial?.plan),
      insights: normalizeInsights(partial?.insights),
      questions: normalizeQuestions(partial?.questions),
      elevations: normalizeElevations(partial?.elevations),
      activity: normalizeActivity(partial?.activity),
      reasoning: normalizeReasoning(partial?.reasoning),
      approval: partial?.approval || null,
      approvalBusy: partial?.approvalBusy === true,
      approvalError: String(partial?.approvalError || ""),
      status: String(partial?.status || ""),
      timeText: String(partial?.timeText || ""),
      durationText: String(partial?.durationText || ""),
      durationVisible: partial?.durationVisible === true,
      durationVisibleManual: partial?.durationVisibleManual === true,
      taskId: String(partial?.taskId || ""),
      rawJSON: String(partial?.rawJSON || ""),
      pendingSeed: String(partial?.pendingSeed || ""),
      presentation: String(partial?.presentation || ""),
      awaiting: partial?.awaiting === true,
    };
    replaceHistoryItems([...untracked(chatHistoryItems), item]);
    return item.id;
  }

  // A steered message's reply shows in replyHistoryID, below the message; the steered task's own
  // reply moves below it. When this device has no bubble for the task yet, one is added there.
  function placeSteeredAgentAfterReply(replyHistoryID: string, targetTaskID: string, conversation: { endpointRef: string; topicID: string }) {
    const targetID = String(targetTaskID || "").trim();
    const items = untracked(chatHistoryItems);
    const target = items.find((item) => item.id !== replyHistoryID && String(item?.role || "") === "agent" && String(item?.taskId || "").trim() === targetID);
    if (!target) {
      const seed = newHistoryID();
      const historyID = pushHistoryItem({
        role: "agent",
        text: buildPollingHint(untracked(activeAgentName), t, seed),
        awaiting: true,
        status: "running",
        timeText: "",
        pendingSeed: seed,
        // The run the message went into is of the conversation the message is of.
        endpointRef: conversation.endpointRef,
        topicID: conversation.topicID,
      });
      patchHistoryItem(historyID, { taskId: targetID, status: "running", rawJSON: "" });
      return { historyID, needsTracking: true };
    }
    const next = items.filter((item) => item.id !== target.id);
    const replyIndex = next.findIndex((item) => item.id === replyHistoryID);
    if (replyIndex < 0) next.push(target);
    else next.splice(replyIndex + 1, 0, target);
    replaceHistoryItems(next);
    return { historyID: target.id, needsTracking: false };
  }

  async function loadApprovalDetails(endpointRef: string, expectedVersion = historyLoadVersion) {
    const unrequested = untracked(chatHistoryItems)
      .map((item) => ({
        approvalRequestID: String(item?.approval?.approvalRequestID || "").trim(),
        status: String(item?.approval?.status || "pending").trim().toLowerCase(),
      }))
      .filter((item) => item.approvalRequestID !== "" && !approvalDetailAttempts.has(`${item.status}:${item.approvalRequestID}`));
    if (!endpointRef || unrequested.length === 0) return;
    for (const item of unrequested) approvalDetailAttempts.add(`${item.status}:${item.approvalRequestID}`);
    const requests: Promise<any[]>[] = [];
    if (unrequested.some((item) => item.status === "pending")) {
      requests.push(
        loadResource(resourceKey("chat", "approval-details", endpointRef, expectedVersion), () =>
          runtimeApiFetchForEndpoint(endpointRef, "/approvals?status=pending&limit=200"),
        )
          .then((payload: any) => (Array.isArray(payload?.items) ? payload.items : []))
          .catch(() => []),
      );
    }
    for (const item of unrequested) {
      if (item.status === "pending") continue;
      requests.push(
        runtimeApiFetchForEndpoint(endpointRef, `/approvals/${encodeURIComponent(item.approvalRequestID)}`)
          .then((payload: any) => [payload])
          .catch(() => []),
      );
    }
    const responseItems = (await Promise.all(requests)).flat();
    if (!viewActive || expectedVersion !== historyLoadVersion) return;
    const details = approvalDetailsByID({ items: responseItems });
    let changed = false;
    const next = untracked(chatHistoryItems).map((item) => {
      const detail: any = details.get(String(item?.approval?.approvalRequestID || "").trim());
      if (!detail) return item;
      changed = true;
      const existingStatus = String(item?.approval?.status || "").trim().toLowerCase();
      return {
        ...item,
        approval: {
          ...item.approval,
          ...detail,
          status: existingStatus === "denied" || existingStatus === "expired" ? existingStatus : detail.status || existingStatus || "pending",
          reasons: detail.reasons.map((reason: string) => chatApprovalReasonText(reason, t)),
        },
      };
    });
    if (changed) replaceHistoryItems(next);
  }

  // Polls a task again after `delay`, replacing any poll already waiting for it.
  function scheduleTaskPoll(taskID: string, historyID: string, endpointRef: string, delay = POLL_INTERVAL_MS) {
    const key = String(taskID || "").trim();
    if (!key) return;
    const tracked = trackedTasks.get(key) || { historyID, endpointRef, failures: 0 };
    clearTimeout(tracked.timer);
    const generation = pollGeneration;
    tracked.historyID = historyID;
    tracked.endpointRef = endpointRef;
    tracked.timer = setTimeout(() => {
      if (generation === pollGeneration) void pollTask(key, historyID, endpointRef);
    }, delay);
    trackedTasks.set(key, tracked);
  }

  // Worth trying again: the network, or the server briefly unavailable.
  function transientRequestError(error: unknown) {
    const status = Number((error as { status?: number })?.status) || 0;
    return status === 0 || status === 408 || status === 429 || status >= 500;
  }

  // When the page is shown again, follow the running tasks again at once, and reload the history
  // for what another device added meanwhile.
  function resumeTrackedTasks() {
    if (!viewActive || !isVisible()) return;
    for (const [taskID, tracked] of trackedTasks) {
      tracked.failures = 0;
      void startTaskStream(taskID, tracked.historyID, tracked.endpointRef);
      scheduleTaskPoll(taskID, tracked.historyID, tracked.endpointRef, 0);
    }
    void refreshHistory();
  }

  async function pollTask(taskID: string, historyID: string, endpointRef: string) {
    const generation = pollGeneration;
    const key = String(taskID || "").trim();
    if (key && !trackedTasks.has(key)) trackedTasks.set(key, { historyID, endpointRef, failures: 0 });
    try {
      const detail = await runtimeApiFetchForEndpoint(endpointRef, `/tasks/${encodeURIComponent(taskID)}`);
      if (!viewActive) return;
      replaceHistoryItems(applyUserReaction(untracked(chatHistoryItems), key, detail?.user_reaction, endpointRef));
      const status = normalizeTaskStatus(detail?.status);
      if (isTerminalStatus(status) && streamSockets.get(key)?.isDrainingDone?.()) {
        if (generation === pollGeneration) scheduleTaskPoll(key, historyID, endpointRef, 60);
        return;
      }
      const resolvedID = resolveAgentHistoryID(taskID, historyID);
      const existing = untracked(chatHistoryItems).find((item) => item.id === resolvedID) || null;
      const pendingSeed = historyPendingSeed(existing, taskID);
      const preservePendingText = !isTerminalStatus(status) && String(existing?.approval?.approvalRequestID || "").trim() === "";
      const polledApproval = taskApprovalState(detail);
      const nextApproval =
        polledApproval && polledApproval.approvalRequestID === String(existing?.approval?.approvalRequestID || "").trim()
          ? { ...existing!.approval, ...polledApproval }
          : polledApproval;
      patchAgentHistoryItem(taskID, historyID, {
        plan: taskPlan(detail) || normalizePlan(existing?.plan),
        insights: taskInsights(detail) || normalizeInsights(existing?.insights),
        questions: taskQuestions(detail) || normalizeQuestions(existing?.questions),
        elevations: taskElevations(detail) || normalizeElevations(existing?.elevations),
        activity: taskActivity(detail) || normalizeActivity(existing?.activity),
        reasoning: taskReasoning(detail) || normalizeReasoning(existing?.reasoning),
        contextCheckpoint: taskContextCheckpoint(detail) || normalizeContextCheckpoint(existing?.contextCheckpoint),
        contextCompaction: taskContextCompaction(detail) || normalizeContextCompaction(existing?.contextCompaction),
        attachments: Array.isArray(detail?.attachments) ? detail.attachments : [],
        topicID: normalizeTopicID(detail?.topic_id),
        steeredInto: String(detail?.steer_target_task_id || existing?.steeredInto || "").trim(),
        approval: nextApproval,
        approvalError: "",
        status,
        outcome: taskOutcome(detail),
        text: taskAgentText(detail, t, { agentName: untracked(activeAgentName), pendingSeed, pendingText: preservePendingText ? existing?.text : "" }),
        // Still the polling hint, unless the stream has already shown words.
        awaiting: taskAwaitingReply(detail) && existing?.awaiting !== false,
        // The run waits on the answer to its question (while the stream's questions are unknown).
        awaitingAnswer: detail?.awaiting_answer === true,
        timeText: formatChatHistoryTime(detail?.finished_at || detail?.started_at || detail?.created_at, currentLocale()),
        durationText: taskDurationLabel(detail),
        rawJSON: taskRawJSON(detail),
        pendingSeed,
        soloThread: soloThreadOf(detail),
        sources: soloSourcesOf(detail),
      });
      if (nextApproval) void loadApprovalDetails(endpointRef);
      const tracked = trackedTasks.get(key);
      if (tracked) tracked.failures = 0;
      if (isTerminalStatus(status)) {
        trackedTasks.delete(key);
        releaseStop(taskStopKey(endpointRef, key));
        if (!streamSockets.get(key)?.isAwaitingSkillExtract?.()) {
          closeTaskStream(taskID);
        }
        // No snapshot shows it under way again: its own conversation's (the page may show
        // another one by now), and the one on screen.
        sentTasks.delete(key);
        forgetLiveTasks(liveHistoryKeyOfTopic(endpointRef, normalizeTopicID(detail?.topic_id)), [key]);
        saveShownLiveHistory();
        void refreshTopicActivity();
        if (untracked(consoleTopicsEnabled)) void refreshWorkspaceState();
        // `/clear` took the conversation out of the runtime: what stays on screen is the command,
        // its answer, and the runs still under way. (A refresh only merges, so it would keep the rest.)
        if (status === "done" && /^\/clear(\s|$)/i.test(String(detail?.task || "").trim())) {
          const kept = untracked(chatHistoryItems).filter((item) => {
            const id = String(item?.taskId || "").trim();
            return id === key || (id !== "" && trackedTasks.has(id));
          });
          if (untracked(activityDetail) && !kept.some((item) => item.id === String(untracked(activityDetail)?.itemID || ""))) closeActivityDetail();
          batch(() => {
            replaceHistoryItems(kept);
            historyNextCursor.set("");
          });
          clearTopicRecapState(endpointRef, normalizeTopicID(detail?.topic_id || untracked(selectedTopicID)));
          // The snapshot is what is left: no run the command cleared comes back from it.
          saveShownLiveHistory();
        }
        // Another device may have steered messages into this task while it ran.
        void refreshHistory();
      }
      if (!isTerminalStatus(status) && generation === pollGeneration) {
        saveShownLiveHistory();
        scheduleTaskPoll(key, historyID, endpointRef);
      }
    } catch (error) {
      if (generation !== pollGeneration || !viewActive) return;
      if (transientRequestError(error)) {
        // Keep the reply as it is and try again, waiting longer each time.
        const tracked = trackedTasks.get(key) || { historyID, endpointRef, failures: 0 };
        tracked.failures = (tracked.failures || 0) + 1;
        trackedTasks.set(key, tracked);
        scheduleTaskPoll(key, historyID, endpointRef, Math.min(POLL_INTERVAL_MS * 2 ** tracked.failures, POLL_RETRY_MAX_MS));
        return;
      }
      trackedTasks.delete(key);
      releaseStop(taskStopKey(endpointRef, key));
      patchAgentHistoryItem(taskID, historyID, {
        status: "failed",
        approvalError: "",
        text: errorMessage(error, t("msg_load_failed")),
        rawJSON: "",
      });
    }
  }

  /* ---------- topics ---------- */

  // The topic list's first page as the runtime gave it in this visit, for the agent it is of: what
  // the user then changes in the list (a title, tags, a pin, a deleted topic) is kept with it, so
  // the next visit opens with the list as it was left.
  let topicsKept: { endpointRef: string; cursor: string } | null = null;
  const topicsKey = (endpointRef: string) => resourceKey("chat", "topics", endpointRef);
  /** The list on screen is last time's, and the runtime has not answered yet. */
  const topicsFromLastTime = signal(false);
  effect(() => {
    const items = topics();
    untracked(() => {
      if (!topicsKept || topicsKept.endpointRef !== submitEndpointRef()) return;
      writeResource(topicsKey(topicsKept.endpointRef), { items: firstTopicsPageWithSolo(items, TOPIC_PAGE_LIMIT), next_cursor: topicsKept.cursor }, { eager: true });
    });
  });

  function resetTopicState() {
    topicsKept = null;
    batch(() => {
      soloReturn.set(null);
      topicsFromLastTime.set(false);
      topics.set([]);
      topicsLoading.set(false);
      olderTopics.reset();
      topicsNextCursor.set("");
      selectedTopicID.set("");
      applyComposerTopicLLMProfile("");
      creatingTopic.set(false);
      startedFromSoloDraft.set(false);
      showSystemTopics.set(false);
      topicDeleteDialogOpen.set(false);
      topicDeleteTarget.set(null);
      topicDeleting.set(false);
      topicDeleteError.set("");
      topicsLoadError.set("");
      resetWorkspaceState();
    });
    syncMobileTopicView({ preferTopics: true });
  }

  async function loadTopics(options: { preferredTopicID?: string; preserveDraft?: boolean; preserveSelection?: boolean } = {}) {
    if (!untracked(consoleTopicsEnabled)) {
      resetTopicState();
      return true;
    }
    if (topicLayoutEndpoint !== untracked(submitEndpointRef)) void loadTopicLayout();
    const preferredTopicID = normalizeTopicID(options.preferredTopicID);
    const preserveDraft = Boolean(options.preserveDraft);
    const preserveSelection = Boolean(options.preserveSelection);
    const currentID = normalizeTopicID(untracked(selectedTopicID));
    const endpointRef = untracked(submitEndpointRef);
    const draftKey = composerFileDraftKey(untracked(composerDraftScope));
    topicsLoading.set(true);
    try {
      if (topicsKept?.endpointRef !== endpointRef) topicsKept = null;
      if (untracked(topics).length === 0) {
        // Nothing listed yet: last time's list shows while the runtime answers.
        const cached: any = peekResource(topicsKey(endpointRef)) ?? (await readResource(topicsKey(endpointRef)));
        if (
          Array.isArray(cached?.items) &&
          cached.items.length > 0 &&
          untracked(topics).length === 0 &&
          endpointRef === untracked(submitEndpointRef) &&
          draftKey === composerFileDraftKey(untracked(composerDraftScope))
        ) {
          batch(() => {
            topics.set(cached.items);
            topicsNextCursor.set(String(cached.next_cursor || "").trim());
            topicsFromLastTime.set(true);
          });
        }
      }
      const shareWithSolo = beginTopicsPage(endpointRef);
      const data = await runtimeApiFetchForEndpoint(endpointRef, `/topics?limit=${encodeURIComponent(TOPIC_PAGE_LIMIT)}`);
      shareWithSolo(data);
      if (draftKey !== composerFileDraftKey(untracked(composerDraftScope))) return false;
      const items = Array.isArray(data?.items) ? [...data.items] : [];
      const targetTopicID = preferredTopicID || currentID;
      if (targetTopicID && !items.some((topic) => normalizeTopicID(topic?.id) === targetTopicID)) {
        try {
          const target = await runtimeApiFetchForEndpoint(endpointRef, `/topics/${encodeURIComponent(targetTopicID)}`);
          if (normalizeTopicID(target?.id) === targetTopicID) items.push(target);
        } catch (error) {
          if ((error as { status?: number })?.status !== 404) throw error;
        }
      }
      if (draftKey !== composerFileDraftKey(untracked(composerDraftScope))) return false;
      items.sort(compareTopicsNewestFirst);
      const prevTopics = untracked(topics);
      const prevByID = new Map(prevTopics.map((item) => [normalizeTopicID(item?.id), item]));
      const sameTopicEntry = (a: any, b: any) => {
        if (a === b) return true;
        if (!a || !b || typeof a !== "object" || typeof b !== "object") return false;
        const keysA = Object.keys(a);
        const keysB = Object.keys(b);
        if (keysA.length !== keysB.length) return false;
        for (const k of keysB) {
          if (k === "tags") {
            if (!sameTopicTags(a.tags || [], b.tags || [])) return false;
          } else if (Array.isArray(a[k]) && Array.isArray(b[k])) {
            if (a[k].length !== b[k].length || a[k].some((v: unknown, idx: number) => v !== b[k][idx])) return false;
          } else if (a[k] !== b[k]) {
            return false;
          }
        }
        return true;
      };
      for (let i = 0; i < items.length; i += 1) {
        const prev = prevByID.get(normalizeTopicID(items[i]?.id));
        if (prev && sameTopicEntry(prev, items[i])) items[i] = prev;
      }
      const sameTopicsList = items.length === prevTopics.length && items.every((item, idx) => item === prevTopics[idx]);
      topicsKept = endpointRef === untracked(submitEndpointRef) ? { endpointRef, cursor: String(data?.next_cursor || "").trim() } : null;
      batch(() => {
        if (!sameTopicsList) topics.set(items);
        topicsNextCursor.set(String(data?.next_cursor || "").trim());
        topicsLoadError.set("");
        topicsFromLastTime.set(false);
        // The list the page's first load did not bring (it failed, or its answer was dropped) is
        // here now, by a retry or any other load. The first load says so itself, when all of it ended.
        if (firstLoadEndedKey !== null && firstLoadEndedKey === loadedEndpointKey) chatLoaded.set(true);
        // A fresh first page and its cursor: an older page that failed before is not the one now.
        if (!untracked(topicsLoadingOlder)) olderTopics.clearError();
      });
      if (preferredTopicID && items.some((topic) => normalizeTopicID(topic?.id) === preferredTopicID)) {
        batch(() => {
          selectedTopicID.set(preferredTopicID);
          creatingTopic.set(false);
        });
        rememberTopicSelection(endpointRef, preferredTopicID);
        syncMobileTopicView({ preferChat: true });
        return true;
      }
      if (preserveDraft && untracked(creatingTopic)) {
        syncMobileTopicView({ preferChat: true });
        return true;
      }
      if (currentID && items.some((topic) => normalizeTopicID(topic?.id) === currentID)) {
        rememberTopicSelection(endpointRef, currentID);
        creatingTopic.set(false);
        syncMobileTopicView({ preferChat: true });
        return true;
      }
      if ((currentID === AWARENESS_TOPIC_ID && untracked(showSystemTopics)) || (isSoloTopicID(currentID) && untracked(soloMode))) {
        creatingTopic.set(false);
        syncMobileTopicView({ preferChat: true });
        return true;
      }
      // A topic selected from the address before the list came, which the agent does not have.
      if (preferredTopicID && currentID === preferredTopicID) {
        batch(() => {
          selectedTopicID.set("");
          creatingTopic.set(false);
        });
        syncMobileTopicView({ preferTopics: true });
        return true;
      }
      if (!preserveSelection) {
        batch(() => {
          selectedTopicID.set("");
          creatingTopic.set(false);
        });
        syncMobileTopicView({ preferTopics: true });
      }
      return true;
    } catch (error) {
      if (draftKey !== composerFileDraftKey(untracked(composerDraftScope))) return false;
      // The topics already listed stay; the chat view says the list failed and offers a Refresh.
      console.warn("chat: topics", errorMessage(error, ""));
      topicsLoadError.set(errorMessage(error, t("msg_load_failed")));
      if (!preserveSelection) {
        batch(() => {
          selectedTopicID.set("");
          creatingTopic.set(false);
        });
        syncMobileTopicView({ preferTopics: true });
      }
      return false;
    } finally {
      batch(() => {
        topicsLoading.set(false);
        topicsFromLastTime.set(false);
      });
    }
  }

  /** Loads the topic list's next older page (one at a time); true once it landed. */
  function loadOlderTopics() {
    return olderTopics.load();
  }

  const currentHistoryScope = () => {
    if (!consoleTopicsEnabled()) return String(submitEndpointRef() || "");
    const topic = creatingTopic() ? "\u0001new" : normalizeTopicID(selectedTopicID());
    return `${submitEndpointRef() || ""}\u0000${topic}`;
  };
  const historyScope = () => untracked(currentHistoryScope);
  // While another topic's history loads, the list shows a placeholder thread instead of the old
  // messages; a reload of the same topic keeps them.
  const historySwitching = () => historyLoading() && historyItemsScope() !== currentHistoryScope();

  function historyPath(cursor = "") {
    let path = `/tasks?limit=${CHAT_HISTORY_LIMIT}`;
    if (cursor) path += `&cursor=${encodeURIComponent(cursor)}`;
    if (untracked(consoleTopicsEnabled)) {
      const topicID = normalizeTopicID(untracked(selectedTopicID));
      if (untracked(creatingTopic) || !topicID) return "";
      path = cursor
        ? `${path}&topic_id=${encodeURIComponent(topicID)}`
        : `/tasks?limit=${CHAT_HISTORY_LIMIT}&topic_id=${encodeURIComponent(topicID)}`;
    }
    return path;
  }

  // Keeps a conversation's newest page as its last answer, without the runs still under way.
  function keepHistoryAnswer(key: string, data: any) {
    if (!Array.isArray(data?.items)) return;
    const items = data.items.filter((task: any) => isTerminalStatus(normalizeTaskStatus(task?.status)));
    writeResource(key, { ...data, items }, { group: "history" });
  }

  // The runtime's answer for a conversation's newest page (`data`, asked for when `asked`
  // messages had been sent) says which of its runs are under way: the ones it shows ended, and
  // the ones it no longer has at all (an empty list included), leave the conversation's snapshot,
  // on screen or not. A task sent since the answer was asked for is not in it yet, and stays.
  function forgetLiveTasksNotIn(liveKey: string, data: any, asked: number) {
    if (!Array.isArray(data?.items)) return;
    const kept = peekLiveHistory(liveKey);
    if (kept.length === 0) return;
    forgetLiveTasks(liveKey, liveHistoryTasksGone(kept, data.items, (taskID: string) => (sentTasks.get(taskID) ?? 0) > asked));
  }

  function followRunningTasks(endpointRef: string, onlyNew: boolean) {
    for (const item of untracked(chatHistoryItems)) {
      const taskID = String(item?.taskId || "").trim();
      if (item.role !== "agent" || !taskID || isTerminalStatus(item.status)) continue;
      if (onlyNew && trackedTasks.has(taskID)) continue;
      void startTaskStream(taskID, item.id, endpointRef);
      scheduleTaskPoll(taskID, item.id, endpointRef, onlyNew ? 0 : POLL_INTERVAL_MS);
    }
  }

  function acknowledgeShownReplies(endpointRef: string, topicID: string, items: HistoryItem[]) {
    const completed = items.filter((item) => item.role === "agent" && item.status === "done").map((item) => item.taskId);
    if (completed.length) acknowledgeExplicitTopicView(endpointRef, topicID, completed);
  }

  async function loadHistory(options: { preserveCurrent?: boolean; keepError?: boolean; openedTopicID?: string } = {}) {
    const scope = historyScope();
    // The conversation on screen is left (or loaded again): its runs under way are kept as they
    // are now, under its own key, before their streams close and its rows go.
    saveLiveHistory(untracked(historyItemsScope));
    clearPollTimers();
    clearStreamSockets();
    if (!options.keepError) err.set("");
    const version = ++historyLoadVersion;
    approvalDetailAttempts.clear();
    batch(() => {
      historyLoadingOlder.set(false);
      historyNextCursor.set("");
    });
    const endpointRef = untracked(submitEndpointRef);
    if (!endpointRef) {
      applyComposerTopicLLMProfile("");
      batch(() => {
        topicSkillSuggestions.set([]);
        replaceHistoryItems([]);
        historyItemsScope.set(scope);
        historyLoading.set(false);
        historyLoadError.set(null);
      });
      return true;
    }
    historyLoading.set(true);
    try {
      if (untracked(consoleTopicsEnabled) && (untracked(creatingTopic) || !normalizeTopicID(untracked(selectedTopicID)))) {
        applyComposerTopicLLMProfile("");
        batch(() => {
          topicSkillSuggestions.set([]);
          replaceHistoryItems([]);
          historyLoadError.set(null);
        });
        return true;
      }
      const path = historyPath();
      const key = resourceKey("chat", "history", endpointRef, path);
      const liveKey = liveHistoryKey(endpointRef, path);
      // `asked`: how many messages had been sent when `data` was asked for. `lastTime`: `data` is
      // the kept history (finished runs), shown with the snapshot of the runs under way after it;
      // the runtime's answer has those runs itself, and takes from the snapshot only what a
      // running task's stream has not replayed yet.
      const show = (data: any, asked: number, lastTime = false) => {
        const tasks = Array.isArray(data?.items) ? data.items : [];
        historyNextCursor.set(String(data?.next_cursor || "").trim());
        if (untracked(consoleTopicsEnabled)) applyComposerTopicLLMProfile(lastUsedChatLLMProfile(tasks));
        const current = untracked(chatHistoryItems);
        const live = peekLiveHistory(liveKey);
        const listed = taskListHistoryItems(tasks, t, { agentName: untracked(activeAgentName), endpointRef, locale: currentLocale() });
        const loaded = keepHistoryItemIDs(current, keepLiveTaskState(current, lastTime ? mergeLiveHistoryItems(listed, live) : listed, live));
        // A message sent since: the answer does not have it, and it stays on screen after it. So
        // do this conversation's rows of a task sent since, back on screen from its snapshot (the
        // conversation was left and opened again while the answer was on its way).
        const have = new Set(loaded.map((item) => item.id));
        const sentSince = new Set(
          (liveHistoryRows(current, conversationOfScope(scope)) as HistoryItem[])
            .filter((item) => (sentTasks.get(String(item?.taskId || "").trim()) ?? 0) > asked)
            .map((item) => item.id),
        );
        const next = [...loaded, ...current.filter((item) => ((sentRows.get(item.id) ?? 0) > asked || sentSince.has(item.id)) && !have.has(item.id))];
        const shown = new Set(next.map((item) => item.id));
        for (const id of [...sentRows.keys()]) if (!shown.has(id)) sentRows.delete(id);
        batch(() => {
          replaceHistoryItems(next.length > 0 ? next : [emptyHistoryItem()]);
          historyLoadError.set(null);
        });
        if (options.openedTopicID) acknowledgeShownReplies(endpointRef, options.openedTopicID, loaded);
      };
      const sendsAtStart = historySends;
      // Another conversation is on screen (or none): this one as it was last time shows while the
      // runtime answers. Its finished runs only (keepHistoryAnswer), so no reply is shown stopped
      // half way; the answer brings the running ones.
      let shownFromLastTime = false;
      if (!options.preserveCurrent && untracked(historyItemsScope) !== scope) {
        // The runs under way when the conversation was left (this session, memory only) come
        // with it, after the finished ones; alone when it has no finished run yet.
        const showLastTime = (cached: any) => {
          const finished = Array.isArray(cached?.items) && cached.items.length > 0;
          if (!finished && peekLiveHistory(liveKey).length === 0) return;
          batch(() => {
            show(finished ? cached : {}, sendsAtStart, true);
            historyItemsScope.set(scope);
          });
          scrollHistoryToBottom({ force: true });
          shownFromLastTime = true;
        };
        let cached: any = peekResource(key);
        if (cached === undefined) {
          // The kept history is not in memory: the runs under way do not wait for the disk.
          showLastTime(undefined);
          cached = await readResource(key);
          if (!viewActive || version !== historyLoadVersion) return true;
          if (Array.isArray(cached?.items) && cached.items.length > 0) showLastTime(cached);
        } else {
          showLastTime(cached);
        }
      }
      const data = await requestHistory(key, endpointRef, path);
      const asked = historyAskedAt.get(key) ?? historySends;
      keepHistoryAnswer(key, data);
      forgetLiveTasksNotIn(liveKey, data, asked);
      if (!viewActive || version !== historyLoadVersion) return true;
      show(data, asked);
      // The runtime's answer is the conversation now: the snapshot is the runs it still has under
      // way (and a message sent since), none when there is none.
      liveHistoryEpoch = resourceEpoch();
      saveLiveHistory(scope);
      // The list follows its end while it is there: moved away from it meanwhile, the user stays.
      if (!shownFromLastTime) scrollHistoryToBottom({ force: true });
      void loadApprovalDetails(endpointRef, version);
      void loadTopicSkillSuggestions(endpointRef, normalizeTopicID(untracked(selectedTopicID)), version);
      followRunningTasks(endpointRef, false);
      return true;
    } catch (error) {
      if (viewActive && version === historyLoadVersion) {
        // Another conversation's messages go; this one's, already on screen, stay (a reload that
        // failed), and the chat view says it failed with a Refresh (ChatLoadError).
        console.warn("chat: history", errorMessage(error, ""));
        batch(() => {
          if (!options.preserveCurrent && untracked(historyItemsScope) !== scope) replaceHistoryItems([]);
          historyLoadError.set({ scope, message: errorMessage(error, t("msg_load_failed")) });
        });
      }
      return false;
    } finally {
      if (viewActive && version === historyLoadVersion) {
        batch(() => {
          historyItemsScope.set(scope);
          historyLoading.set(false);
        });
      }
    }
  }

  // A topic's history from the runtime. Loads and refreshes asked for while one request is under
  // way share its answer (loadResource), so each request notes the sends made before it went out.
  function requestHistory(key: string, endpointRef: string, path: string) {
    return loadResource(key, () => {
      historyAskedAt.set(key, historySends);
      return runtimeApiFetchForEndpoint(endpointRef, path);
    });
  }

  // Reloads the topic's latest tasks in place, for what another device added meanwhile. Nothing is
  // cleared while it loads, and older loaded pages stay.
  async function refreshHistory() {
    if (!viewActive || untracked(sending) || untracked(historyLoading) || untracked(historyLoadingOlder)) return;
    const endpointRef = untracked(submitEndpointRef);
    if (!endpointRef) return;
    const path = historyPath();
    if (!path) return;
    const scope = historyScope();
    const version = historyLoadVersion;
    const key = resourceKey("chat", "history", endpointRef, path);
    let data: any;
    try {
      data = await requestHistory(key, endpointRef, path);
      keepHistoryAnswer(key, data);
      // (Before anything below returns: an answer with no task at all says so too.)
      forgetLiveTasksNotIn(liveHistoryKey(endpointRef, path), data, historyAskedAt.get(key) ?? historySends);
    } catch {
      // The tasks being followed keep their own polling; the next refresh tries again.
      return;
    }
    if (
      !viewActive ||
      untracked(sending) ||
      untracked(historyLoadingOlder) ||
      version !== historyLoadVersion ||
      scope !== historyScope() ||
      // A message sent since the request went out: the answer does not have it, and would take it
      // off the screen. The reply's own polling goes on; the next refresh has it.
      historyAskedAt.get(key) !== historySends
    ) {
      return;
    }
    const tasks = Array.isArray(data?.items) ? data.items : [];
    if (tasks.length === 0) return;
    const current = untracked(chatHistoryItems);
    const fresh = keepHistoryItemIDs(
      current,
      keepLiveTaskState(
        current,
        taskListHistoryItems(tasks, t, { agentName: untracked(activeAgentName), endpointRef, locale: currentLocale() }),
        peekLiveHistory(liveHistoryKey(endpointRef, path)),
      ),
    );
    const merged = mergeRefreshedHistoryItems(current, fresh);
    if (!merged.overlap) historyNextCursor.set(String(data?.next_cursor || "").trim());
    replaceHistoryItems(merged.items);
    saveShownLiveHistory();
    void loadApprovalDetails(endpointRef, version);
    followRunningTasks(endpointRef, true);
  }

  async function loadOlderHistory() {
    const cursor = String(untracked(historyNextCursor) || "").trim();
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    if (!cursor || !endpointRef || untracked(historyLoading) || untracked(historyLoadingOlder)) return;
    const version = historyLoadVersion;
    const path = historyPath(cursor);
    if (!path) return;
    batch(() => {
      historyLoadingOlder.set(true);
      err.set("");
    });
    try {
      const data = await runtimeApiFetchForEndpoint(endpointRef, path);
      if (!viewActive || version !== historyLoadVersion) return;
      const older = taskListHistoryItems(Array.isArray(data?.items) ? data.items : [], t, {
        agentName: untracked(activeAgentName),
        endpointRef,
        locale: currentLocale(),
      });
      // The list keeps the messages on screen in place as older ones arrive above them.
      batch(() => {
        historyNextCursor.set(String(data?.next_cursor || "").trim());
        replaceHistoryItems(placeSteeredAgentsAfterUsers([...older, ...untracked(chatHistoryItems)]));
      });
      void loadApprovalDetails(endpointRef, version);
    } catch (error) {
      if (viewActive && version === historyLoadVersion) err.set(errorMessage(error, t("msg_load_failed")));
    } finally {
      if (version === historyLoadVersion) historyLoadingOlder.set(false);
    }
  }

  // The agents the page is on (its own and the one it sends to), as its first load took them, and
  // those whose first load ended, with the topic list or without.
  let loadedEndpointKey: string | null = null;
  let firstLoadEndedKey: string | null = null;

  /** True when the agent's topic list was loaded, or it has no topics to load; false when that failed or its answer was dropped. */
  async function refreshChatData(options: { preferredTopicID?: string; preserveSelection?: boolean; preserveDraft?: boolean } = {}): Promise<boolean> {
    let topicsLoaded = true;
    const preferred = normalizeTopicID(options.preferredTopicID);
    if (untracked(consoleTopicsEnabled) && preferred && normalizeTopicID(untracked(selectedTopicID)) === preferred) {
      // The address's topic is already selected: its conversation loads beside the topic list,
      // and again only if the list shows the topic is not there.
      const early = loadHistory();
      topicsLoaded = await loadTopics(options);
      await early;
      if (normalizeTopicID(untracked(selectedTopicID)) !== preferred) await loadHistory({ keepError: !topicsLoaded });
      return topicsLoaded;
    }
    if (untracked(consoleTopicsEnabled)) topicsLoaded = await loadTopics(options);
    else resetTopicState();
    // The Vue page cleared a failed topic load's error here at once; it stays until the next load.
    await loadHistory({ keepError: !topicsLoaded });
    return topicsLoaded;
  }

  /* ---------- a failed load, and its Refresh ---------- */

  // What could not be loaded for the conversation on screen: its history, else the topic list.
  const chatLoadErrorKind = (): "" | "history" | "topics" => {
    const history = historyLoadError();
    if (history && history.scope === currentHistoryScope()) return "history";
    return consoleTopicsEnabled() && topicsLoadError() ? "topics" : "";
  };
  const chatLoadErrorMessage = () => {
    const kind = chatLoadErrorKind();
    if (kind === "history") return historyLoadError()?.message || "";
    return kind === "topics" ? topicsLoadError() : "";
  };
  const chatLoadErrorTitle = () => (chatLoadErrorKind() === "topics" ? t("chat_topics_load_failed") : t("chat_history_load_failed"));
  // Nothing of the conversation to show: the error panel takes its place. With messages on screen
  // (a reload failed, or a message sent since), they stay and a strip above the composer says so.
  const chatLoadErrorFull = () => chatLoadErrorKind() !== "" && chatHistoryItems().length === 0;
  // The phone's topic list (or a desktop's, while the conversation shows another failure) says
  // the list failed itself; otherwise the conversation's panel or strip does.
  const topicsLoadErrorInSidebar = () => topicsLoadError() !== "" && (mobileTopicSplitEnabled() || chatLoadErrorKind() !== "topics");
  const chatLoadRetrying = () => chatLoadRetryScope() === currentHistoryScope();
  // A load is under way (a retry, a topic switch, the first load): the next retry waits for it.
  const chatLoadBusy = () => chatLoadRetrying() || topicsLoading() || historyLoading();

  // A retry: the conversation on screen again, and the topic list too when that failed. One at a
  // time; what a load answers for a conversation no longer on screen is dropped (loadHistory's
  // version, loadTopics' draft scope).
  async function retryChatLoad() {
    if (!viewActive || untracked(chatLoadBusy)) return;
    const topicsFailed = untracked(consoleTopicsEnabled) && untracked(topicsLoadError) !== "";
    if (!topicsFailed && untracked(chatLoadErrorKind) === "") return;
    const seq = ++chatLoadRetrySeq;
    chatLoadRetryScope.set(historyScope());
    try {
      if (topicsFailed) {
        // As the first load: the selected topic stays (and opens), a new chat being written stays,
        // and with neither a phone goes to the topic list once it comes.
        const topicID = normalizeTopicID(untracked(selectedTopicID));
        // When the first load failed and this one brings the list, the topics are known (loadTopics).
        await refreshChatData({ preferredTopicID: topicID, preserveSelection: Boolean(topicID), preserveDraft: true });
      } else {
        await loadHistory();
      }
    } finally {
      if (seq === chatLoadRetrySeq) chatLoadRetryScope.set(null);
    }
  }

  // A load that failed is tried again without being asked (there is no Refresh to press): a
  // little later each time while it keeps failing, and at once when the window is shown again
  // (onPageVisibilityChange). A load that works, or a conversation with no failure, ends it.
  const CHAT_LOAD_RETRY_DELAYS_MS = [2000, 4000, 8000, 15000, 30000];
  let chatLoadRetryTimer: ReturnType<typeof setTimeout> | undefined;
  let chatLoadRetryAttempt = 0;
  const chatLoadFailed = () => chatLoadErrorKind() !== "" || (consoleTopicsEnabled() && topicsLoadError() !== "");
  effect(() => {
    const failed = chatLoadFailed();
    const busy = chatLoadBusy();
    untracked(() => {
      if (chatLoadRetryTimer) clearTimeout(chatLoadRetryTimer);
      chatLoadRetryTimer = undefined;
      if (!failed) {
        chatLoadRetryAttempt = 0;
        return;
      }
      if (busy) return;
      const delay = CHAT_LOAD_RETRY_DELAYS_MS[Math.min(chatLoadRetryAttempt, CHAT_LOAD_RETRY_DELAYS_MS.length - 1)];
      chatLoadRetryTimer = setTimeout(() => {
        chatLoadRetryTimer = undefined;
        // A hidden window waits: it tries as soon as it is shown again.
        if (!isVisible()) return;
        chatLoadRetryAttempt += 1;
        void retryChatLoad();
      }, delay);
    });
  });
  cleanup(() => {
    if (chatLoadRetryTimer) clearTimeout(chatLoadRetryTimer);
  });

  async function syncTopicFromRoute(options: { force?: boolean } = {}) {
    if (!untracked(consoleTopicsEnabled)) return;
    const topicID = untracked(routeTopicID);
    if (!topicID) {
      if (!options.force && !normalizeTopicID(untracked(selectedTopicID)) && !untracked(creatingTopic)) return;
      batch(() => {
        creatingTopic.set(false);
        startedFromSoloDraft.set(false);
        selectedTopicID.set("");
        applyComposerTopicLLMProfile("");
      });
      syncMobileTopicView({ preferTopics: true });
      await loadHistory();
      return;
    }
    if (topicID === AWARENESS_TOPIC_ID) {
      batch(() => {
        showSystemTopics.set(true);
        creatingTopic.set(false);
        startedFromSoloDraft.set(false);
        selectedTopicID.set(topicID);
        applyComposerTopicLLMProfile("");
      });
      syncMobileTopicView({ preferChat: true });
      await loadHistory();
      return;
    }
    if (!options.force && normalizeTopicID(untracked(selectedTopicID)) === topicID && !untracked(creatingTopic)) return;
    batch(() => {
      creatingTopic.set(false);
      startedFromSoloDraft.set(false);
      selectedTopicID.set(topicID);
      applyComposerTopicLLMProfile("");
    });
    // The address names the topic: its conversation loads beside the topic list (as in
    // refreshChatData), and again only if the list shows the topic is not there.
    const early = loadHistory();
    await loadTopics({ preferredTopicID: topicID, preserveSelection: true });
    syncMobileTopicView(normalizeTopicID(untracked(selectedTopicID)) ? { preferChat: true } : { preferTopics: true });
    await early;
    if (normalizeTopicID(untracked(selectedTopicID)) !== topicID) await loadHistory();
  }

  /* ---------- the raw JSON and the hidden topics ---------- */

  function openRawDialog(item: HistoryItem) {
    resetRawReveal();
    const json = String(item?.rawJSON || "").trim();
    batch(() => {
      rawDialogJSON.set(json);
      rawDialogOpen.set(Boolean(json));
    });
  }

  const closeRawDialog = () => rawDialogOpen.set(false);

  function resetRawReveal() {
    clearTimeout(rawRevealTimer);
    rawRevealItemID = "";
    rawRevealCount = 0;
  }

  // Pressing an answer's time shows or hides its duration; five presses in a row show its JSON.
  function clickHistoryTime(item: HistoryItem) {
    if (String(item?.role || "") !== "agent") return;
    const id = String(item?.id || "").trim();
    if (!id) return;
    if (String(item?.durationText || "").trim()) patchHistoryItem(id, { durationVisible: item?.durationVisible !== true, durationVisibleManual: true });
    if (!String(item?.rawJSON || "").trim()) return;
    if (rawRevealItemID !== id) {
      rawRevealItemID = id;
      rawRevealCount = 0;
    }
    rawRevealCount += 1;
    if (rawRevealCount >= 5) {
      openRawDialog(item);
      return;
    }
    clearTimeout(rawRevealTimer);
    rawRevealTimer = setTimeout(resetRawReveal, 1200);
  }

  function resetHeartbeatReveal() {
    clearTimeout(heartbeatRevealTimer);
    heartbeatRevealCount = 0;
  }

  // Five presses on the topic list's title show or hide the system topics.
  function clickTopicSidebarTitle() {
    heartbeatRevealCount += 1;
    if (heartbeatRevealCount >= 5) {
      showSystemTopics.update((shown) => !shown);
      resetHeartbeatReveal();
      return;
    }
    clearTimeout(heartbeatRevealTimer);
    heartbeatRevealTimer = setTimeout(resetHeartbeatReveal, 2000);
  }

  /* ---------- topic actions ---------- */

  function closeTopicDeleteDialog() {
    batch(() => {
      topicDeleteDialogOpen.set(false);
      topicDeleteTarget.set(null);
    });
  }

  async function regenerateTopicName() {
    if (untracked(topicRegenerateDisabled)) return;
    const endpointRef = untracked(submitEndpointRef);
    const topicID = untracked(selectedTopicID);
    const key = untracked(topicNameRequestKey);
    batch(() => {
      topicNameRequests.update((set) => new Set([...set, key]));
      topicNameFailure.set(null);
    });
    try {
      const updated = await runtimeApiFetchForEndpoint(endpointRef, `/topics/${encodeURIComponent(topicID)}/regenerate-title`, { method: "POST" });
      if (untracked(submitEndpointRef) !== endpointRef) return;
      topics.update((list) =>
        list.map((topic) =>
          topic.id !== topicID || Number(topic.title_revision || 0) > Number(updated?.title_revision || 0) ? topic : { ...topic, ...updated },
        ),
      );
    } catch (error) {
      topicNameFailure.set({
        key,
        message: errorMessage(error, t(isCronTopicID(topicID) ? "chat_topic_regenerate_icon_failed" : "chat_topic_regenerate_failed")),
      });
    } finally {
      topicNameRequests.update((set) => {
        const next = new Set(set);
        next.delete(key);
        return next;
      });
    }
  }

  function openTopicRename() {
    const topic = untracked(selectedTopic);
    if (untracked(topicRenameDisabled) || !topic) return;
    topicRename.start({ endpointRef: untracked(submitEndpointRef), topicID: untracked(workspaceTopicID), title: String(topic.title || "") });
  }

  function applyRenamedTopic(session: TopicRenameSession, updated: any) {
    if (untracked(submitEndpointRef) !== session.endpointRef || !updated) return;
    topics.update((list) =>
      list.map((topic) =>
        normalizeTopicID(topic.id) !== session.topicID || Number(topic.title_revision || 0) > Number(updated?.title_revision || 0)
          ? topic
          : { ...topic, ...updated },
      ),
    );
  }

  function confirmDeleteTopic() {
    const topic = untracked(selectedTopic);
    if (!untracked(topicDeleteAvailable) || !topic) return;
    batch(() => {
      topicDeleteTarget.set({ id: normalizeTopicID(topic.id), title: topicTitle(topic), created_at: topic.created_at, updated_at: topic.updated_at });
      topicDeleteDialogOpen.set(true);
    });
  }

  async function deleteSelectedTopic() {
    if (untracked(topicDeleting)) return;
    const endpointRef = String(untracked(submitEndpointRef) || "").trim();
    const topicID = normalizeTopicID(untracked(topicDeleteTarget)?.id || untracked(selectedTopicID));
    if (!endpointRef || !topicID || topicID === DEFAULT_TOPIC_ID || topicID === AWARENESS_TOPIC_ID) {
      closeTopicDeleteDialog();
      return;
    }
    batch(() => {
      topicDeleting.set(true);
      topicDeleteDialogOpen.set(false);
      topicDeleteError.set("");
      err.set("");
    });
    try {
      await runtimeApiFetchForEndpoint(endpointRef, `/topics/${encodeURIComponent(topicID)}`, { method: "DELETE" });
      clearChatDraft(endpointRef, topicID);
      clearTopicRecapState(endpointRef, topicID);
      // A deleted conversation is not kept for a next visit.
      invalidateResource(resourceKey("chat", "history", endpointRef, `/tasks?limit=${CHAT_HISTORY_LIMIT}&topic_id=${encodeURIComponent(topicID)}`));
      // Nor are its runs under way.
      const liveKey = liveHistoryKeyOfTopic(endpointRef, topicID);
      if (liveKey) invalidateResource(liveKey);
      if (normalizeTopicID(untracked(selectedTopicID)) === topicID) {
        batch(() => {
          selectedTopicID.set("");
          creatingTopic.set(false);
        });
        resetWorkspaceState();
        await syncChatRoute("", { replace: true });
      }
      await loadTopics();
      await loadHistory();
      // Leaving the topic kept its rows once more (loadHistory): they go with it.
      if (liveKey) invalidateResource(liveKey);
    } catch (error) {
      topicDeleteError.set(errorMessage(error, t("msg_delete_failed")));
    } finally {
      batch(() => {
        topicDeleting.set(false);
        topicDeleteTarget.set(null);
      });
    }
  }

  /* ---------- answers to the agent ---------- */

  // Answers a question a running task asked, with a choice or typed text; `done` tells the card
  // whether the answer was taken.
  async function answerHistoryQuestion(item: HistoryItem, answer: QuestionAnswer) {
    const taskID = String(item?.taskId || "").trim();
    const questionID = String(answer?.questionID || "").trim();
    if (!taskID || !questionID) {
      answer.done(false);
      return;
    }
    const body: Record<string, unknown> = { question_id: questionID };
    if (typeof answer.text === "string" && answer.text.trim()) body.text = answer.text.trim();
    else body.option = Number(answer.option);
    try {
      const result = await runtimeApiFetchForEndpoint(item?.endpointRef || untracked(submitEndpointRef), `/tasks/${encodeURIComponent(taskID)}/answer`, {
        method: "POST",
        body,
      });
      answer.done(result?.answered === true);
    } catch (error) {
      answer.done(false, errorMessage(error, t("msg_load_failed")));
    }
  }

  // Answers an elevated command's request for the sudo password: a decline, or the password as typed.
  async function answerHistoryElevation(item: HistoryItem, answer: ElevationAnswer) {
    const taskID = String(item?.taskId || "").trim();
    const elevationID = String(answer?.elevationID || "").trim();
    if (!taskID || !elevationID || (answer.decline !== true && typeof answer.password !== "string")) {
      answer.done(false);
      return;
    }
    const body: Record<string, unknown> = { elevation_id: elevationID, client: isDesktopRuntime() ? "desktop" : "web" };
    if (answer.decline === true) body.decline = true;
    else body.password = answer.password;
    try {
      const result = await runtimeApiFetchForEndpoint(item?.endpointRef || untracked(submitEndpointRef), `/tasks/${encodeURIComponent(taskID)}/elevation`, {
        method: "POST",
        body,
      });
      answer.done(result?.accepted === true);
    } catch (error) {
      answer.done(false, errorMessage(error, t("msg_load_failed")));
    }
  }

  const approvalBusy = (item: HistoryItem) => approvalDecisions().has(String(item?.approval?.approvalRequestID || "").trim());

  async function decideHistoryApproval(item: HistoryItem, decision: "approve" | "deny") {
    const approvalRequestID = String(item?.approval?.approvalRequestID || "").trim();
    const taskID = String(item?.taskId || "").trim();
    const itemID = String(item?.id || "").trim();
    if (!approvalRequestID || !taskID || !itemID) return;
    // One decision at a time: a second press while the first is on its way asks nothing.
    if (untracked(approvalDecisions).has(approvalRequestID)) return;
    const endpointRef = untracked(submitEndpointRef);
    approvalDecisions.update((set) => new Set([...set, approvalRequestID]));
    patchHistoryItem(itemID, { approvalError: "" });
    try {
      const result = await runtimeApiFetchForEndpoint(endpointRef, `/approvals/${encodeURIComponent(approvalRequestID)}/${decision}`, {
        method: "POST",
        body: { actor: "console:user" },
      });
      const decisionError = String(result?.error || "").trim();
      if (decision === "approve") {
        if (result?.resumed === false && decisionError) {
          patchHistoryItem(itemID, { approval: null, approvalError: "", status: "failed", text: decisionError });
          await pollTask(taskID, itemID, endpointRef);
          return;
        }
        patchHistoryItem(itemID, {
          approval: null,
          approvalError: "",
          status: "queued",
          text: buildPollingHint(untracked(activeAgentName), t, historyPendingSeed(item, taskID)),
          awaiting: true,
        });
      } else {
        patchHistoryItem(itemID, {
          approval: { ...item.approval, message: t("chat_approval_denied"), status: "denied" },
          approvalError: "",
          status: "canceled",
          text: t("chat_approval_denied"),
        });
      }
      await pollTask(taskID, itemID, endpointRef);
    } catch (error) {
      patchHistoryItem(itemID, { approvalError: errorMessage(error, t("msg_load_failed")) });
    } finally {
      approvalDecisions.update((set) => new Set([...set].filter((id) => id !== approvalRequestID)));
    }
  }

  /* ---------- selection, send ---------- */

  // Claims `sending` for one request and gives back its release, which clears it only while that
  // claim is the latest: a send whose own follow-up (the topic list, the route, the first poll)
  // ends after the next message was sent never clears that message's claim.
  function claimSending() {
    const claim = ++sendingClaim;
    sending.set(true);
    return () => {
      if (claim === sendingClaim) sending.set(false);
    };
  }

  // Solo ↔ one of its topics on a phone (FT208): both are the chat page's conversation, so the topic
  // in it changing moves nothing by itself. The page has two places for a conversation
  // (ChatPage's panes 1 and 2); a turn puts the next one in the other, in the same change as its
  // topic, and the two slide past each other: "push" into a topic opened from Solo, "pop" back to
  // Solo. Only those navigations turn it: any other change of topic stays where it is, as before.
  // Solo is in the first and its topics in the second, where nothing else decided it (a pane over
  // the other is then also the later of the two views, and no view has to be moved for it).
  const firstSlot = () => (untracked(routeTopicID) && !isSoloTopicID(untracked(routeTopicID)) ? 2 : 1);
  const conversationSlot = signal<1 | 2>(firstSlot());
  let turnKind: "push" | "pop" = "push";
  const conversationTurn = () => turnKind;
  function turnConversation(kind: "push" | "pop") {
    if (!untracked(mobileTopicSplitEnabled) || !untracked(showChatPane)) return;
    turnKind = kind;
    conversationSlot.set(untracked(conversationSlot) === 1 ? 2 : 1);
  }
  /** The topic list is there, with no conversation on screen: the next one opens where it would have at first. */
  function resetConversationSlot() {
    conversationSlot.set(firstSlot());
  }
  /** Which way the route's last step turns the conversation: a step of the history between Solo and another topic. */
  function turnOfHistoryStep(topicID: string): "push" | "pop" | null {
    const last = untracked(navigation);
    const from = normalizeTopicID(untracked(selectedTopicID));
    if (!last || last.kind !== "pop" || untracked(creatingTopic) || !from || !topicID || from === topicID) return null;
    if (from === AWARENESS_TOPIC_ID || topicID === AWARENESS_TOPIC_ID) return null;
    if (isSoloTopicID(topicID)) return last.step === "forward" ? null : "pop";
    return isSoloTopicID(from) && last.step === "forward" ? "push" : null;
  }

  function selectTopic(topicID: string, options: { replace?: boolean; turn?: "push" | "pop"; acknowledgeOpen?: boolean } = {}) {
    const id = normalizeTopicID(topicID);
    if (!id) return;
    cancelEntryFocus();
    const historyOptions = options.acknowledgeOpen ? { openedTopicID: id } : {};
    let loading: Promise<unknown> | null = null;
    batch(() => {
      soloReturn.set(null);
      topicDeleteError.set("");
      topicDeleteDialogOpen.set(false);
      topicDeleteTarget.set(null);
      incognitoDraft.set(false);
      creatingTopic.set(false);
      startedFromSoloDraft.set(false);
      pendingWorkspaceDir.set("");
      workspaceBrowserPendingMode.set(false);
      selectedTopicID.set(id);
      applyComposerTopicLLMProfile("");
      if (!options.turn) return;
      turnConversation(options.turn);
      // In the same change, so the conversation coming in never shows the other one's messages.
      loading = loadHistory(historyOptions);
    });
    rememberTopicSelection(untracked(submitEndpointRef), id);
    syncMobileTopicView({ preferChat: true });
    if (options.acknowledgeOpen) acknowledgeExplicitTopicView(untracked(submitEndpointRef), id);
    void (loading ?? loadHistory(historyOptions)).finally(focusComposerOnDesktop);
    void syncChatRoute(id, options);
  }

  function startNewTopic() {
    batch(() => {
      canvas.clearDraft();
      soloReturn.set(null);
      incognitoDraft.set(false);
      startedFromSoloDraft.set(false);
      creatingTopic.set(true);
      selectedTopicID.set("");
      applyComposerTopicLLMProfile("");
      err.set("");
      topicDeleteError.set("");
      pendingWorkspaceDir.set("");
      workspaceBrowserPendingMode.set(false);
      topicDeleteDialogOpen.set(false);
      topicDeleteTarget.set(null);
    });
    resetHeartbeatReveal();
    syncMobileTopicView({ preferChat: true });
    void loadHistory();
    focusComposerOnEntry();
    lastRouteTopic = "";
    void syncChatRoute("", { replace: true });
  }

  function startNewSoloThread() {
    const fromSoloMobile =
      untracked(mobileTopicSplitEnabled) && !untracked(creatingTopic) && isSoloTopicID(normalizeTopicID(untracked(selectedTopicID)));
    batch(() => {
      canvas.clearDraft();
      soloReturn.set(null);
      incognitoDraft.set(false);
      startedFromSoloDraft.set(true);
      creatingTopic.set(true);
      selectedTopicID.set("");
      applyComposerTopicLLMProfile("");
      err.set("");
      topicDeleteError.set("");
      pendingWorkspaceDir.set("");
      workspaceBrowserPendingMode.set(false);
      topicDeleteDialogOpen.set(false);
      topicDeleteTarget.set(null);
      if (fromSoloMobile) turnConversation("push");
    });
    resetHeartbeatReveal();
    syncMobileTopicView({ preferChat: true });
    void loadHistory();
    focusComposerOnEntry();
    lastRouteTopic = "";
    void syncChatRoute("", { replace: true });
  }

  // A new topic opens with its composer focused, on every screen. The focus goes to the composer
  // the new topic shows, which may not exist yet when it is asked for: the view renders as the
  // effects of this change run (on the web after this call returns, a new pane's composer or the
  // landing one in place of a topic's), so it is asked for a microtask later. On the phone apps
  // the conversation also slides in over the topic list (ChatPage's panes): the field is focused
  // once it is in place, and the keyboard comes up for the field the user sees, its draft and
  // caret as kept. The web does not wait for the slide, so the tap that asked is recent (a browser
  // raises its keyboard for a field focused right after the user's tap). One request per entry
  // (entryFocus.ts), dropped if the user went on meanwhile (back to the list, another topic, a new
  // topic again, a send, a sheet or dialog opened, the field already tapped): it never comes back
  // after the keyboard was lowered.
  let conversationEntry: (() => Promise<void> | null) | null = null;
  function setConversationEntry(next: (() => Promise<void> | null) | null) {
    conversationEntry = next;
  }
  function cancelEntryFocus() {
    entryFocus.cancel();
  }
  function focusComposerOnEntry() {
    // Voice mode on a touch screen: nothing there is to type in, and the keyboard must not rise by itself.
    if (!platform.desktop && untracked(voiceFirst)) return;
    const arrived = Promise.resolve().then(() => (platform.os === "web" ? null : conversationEntry?.()));
    entryFocus.request(arrived, () => viewActive && untracked(creatingTopic) && !untracked(popupOpen) && !composer?.focused());
  }

  // `keyboardDismissed`: Send lowered a touch keyboard, so the field is not focused again after the
  // send, even where the window is wide enough for the desktop layout.
  // `text`: send this text instead of the composer's draft (a message a worker could not take, sent
  // to the main agent from its panel): the composer's draft and files stay as they are. Resolves
  // whether the runtime took the message.
  async function submitTask(options: { keyboardDismissed?: boolean; text?: string } = {}): Promise<boolean> {
    cancelEntryFocus();
    const direct = typeof options.text === "string";
    if (!direct && untracked(messageEdit)) {
      await submitMessageEdit(options);
      return false;
    }
    const draftText = direct ? String(options.text) : String(untracked(taskInput) || "");
    const task = draftText.trim();
    const hasReadyAttachment = !direct && untracked(composerHasReadyAttachment);
    if ((!task && !hasReadyAttachment) || untracked(sending) || (!direct && untracked(composerFilesPending))) return false;
    // Images the model cannot take would fail the task (or not be shown): the draft stays to fix.
    const imageLimit = direct || untracked(messageEdit) ? "" : draftImageLimitMessage(untracked(composerFiles), (key, values) => t(key, values));
    if (imageLimit) {
      err.set(imageLimit);
      return false;
    }
    const submittedScope = untracked(composerDraftScope);
    const usesTopics = untracked(consoleTopicsEnabled);
    let accepted = false;
    let acceptedTopicID = "";
    const endpointRef = untracked(submitEndpointRef);
    if (!endpointRef) {
      err.set(untracked(submitBlockedMessage) || t("msg_select_endpoint"));
      return false;
    }
    const llmProfile = String(untracked(composerLLMProfile) || "").trim();
    const pendingWorkspace = String(untracked(pendingWorkspaceDir) || "").trim();
    const targetTopicID = usesTopics && !untracked(creatingTopic) ? normalizeTopicID(untracked(selectedTopicID)) : "";
    const selectedCoder = !direct && !targetTopicID ? coderBackendOfProfileValue(llmProfile) : "";
    const existingTopicCoder = targetTopicID ? untracked(selectedTopicCoder) : null;
    const startsFromSolo = usesTopics && !direct && !targetTopicID && untracked(startedFromSoloDraft);
    const { requestBody, submittedFiles, fileReferences } = buildComposerSubmission({
      task,
      llmProfile: selectedCoder || existingTopicCoder ? "" : llmProfile,
      files: direct ? [] : untracked(composerFiles),
      topicID: targetTopicID,
      workspaceDir: usesTopics ? pendingWorkspace : "",
    }) as { requestBody: Record<string, any>; submittedFiles: any[]; fileReferences: any[] };
    if (!task && fileReferences.length === 0) return false;
    // Marks a task the chat watches, so the agent may ask its questions here.
    requestBody.trigger = CONSOLE_CHAT_TRIGGER;
    if (selectedCoder) {
      requestBody.coder = selectedCoder;
    }
    if (startsFromSolo) {
      requestBody.started_from = SOLO_TOPIC_ID;
    }
    // The first message of a new topic with the incognito button on starts an incognito topic.
    const startsIncognito = usesTopics && !direct && !selectedCoder && !startsFromSolo && !String(requestBody.topic_id || "").trim() && untracked(incognitoDraft);
    if (startsIncognito) requestBody.incognito = true;

    // The draft goes with this send: a drop still being read was made on it, not on the next one.
    if (!direct) composerDropGeneration += 1;
    composerPaste.recheck();
    let releaseClaim = () => {};
    batch(() => {
      releaseClaim = claimSending();
      err.set("");
      suppressDraftPersistence = true;
      if (!direct) taskInput.set("");
      if (usesTopics && !normalizeTopicID(untracked(selectedTopicID))) creatingTopic.set(true);
    });
    // The composer is free again once the runtime has answered this message (taken or refused),
    // not when the reply ends: the next message, typed meanwhile, goes to the runtime as this one
    // did, which steers the running task with it.
    let released = false;
    const release = () => {
      if (released) return;
      released = true;
      suppressDraftPersistence = false;
      releaseClaim();
    };
    historySends += 1;
    const sendCount = historySends;

    const userHistoryID = pushHistoryItem({
      role: "user",
      text: task,
      // A picked file goes back to the host as the draft clears; a pasted File may stay with the message.
      files: submittedFiles.map((file) => (isBrowserFile(file?.sourceFile) ? file : { ...file, sourceFile: null })),
      endpointRef,
      topicID: requestBody.topic_id,
      timeText: formatChatHistoryTime(new Date().toISOString(), currentLocale()),
    });
    const pendingSeed = newHistoryID();
    const agentHistoryID = pushHistoryItem({
      role: "agent",
      text: buildPollingHint(untracked(activeAgentName), t, pendingSeed),
      awaiting: true,
      status: "queued",
      timeText: "",
      pendingSeed,
      presentation: isContextCompactCommand(task) ? "context-compact" : "",
      endpointRef,
      topicID: requestBody.topic_id,
    });
    sentRows.set(userHistoryID, historySends);
    sentRows.set(agentHistoryID, historySends);
    scrollHistoryToBottom({ smooth: true });

    try {
      noteUserActivity();
      const submitted = await runtimeApiFetchForEndpoint(endpointRef, "/tasks", { method: "POST", body: requestBody });
      const taskID = String(submitted?.id || "").trim();
      const status = normalizeTaskStatus(submitted?.status);
      const steerTargetTaskID = String(submitted?.steer_target_task_id || "").trim();
      if (!taskID) throw new Error(t("chat_missing_task_id"));
      const submittedTopicID = normalizeTopicID(submitted?.topic_id || requestBody.topic_id);
      if (usesTopics && !submittedTopicID) throw new Error(t("chat_missing_topic_id"));
      accepted = true;
      acceptedTopicID = submittedTopicID;
      sentTasks.set(taskID, sendCount);
      if (!direct) {
        clearChatDraft(submittedScope.endpointRef, submittedScope.topicID);
        clearComposerFileDraft(submittedScope);
      }
      // A response belongs to the composer that submitted it, even after navigation.
      if (composerFileDraftKey(submittedScope) !== composerFileDraftKey(untracked(composerDraftScope))) return true;
      release();
      if (!options.keyboardDismissed && !direct) focusComposerOnDesktop();
      if (!steerTargetTaskID) {
        applyComposerTopicLLMProfile(selectedCoder || existingTopicCoder ? "" : llmProfile);
      }
      patchHistoryItem(userHistoryID, { taskId: taskID, files: normalizeHistoryFileReferences(fileReferences), endpointRef, topicID: submittedTopicID });
      let targetHistoryID = "";
      let targetNeedsTracking = false;
      const existing = untracked(chatHistoryItems).find((item) => item.id === agentHistoryID) || null;
      // A steered message's own task holds the reply to it, written while the steered task runs.
      // The reply names its conversation as the message does: the snapshot of a conversation keeps
      // the rows that say they are its own (liveHistoryRows).
      patchHistoryItem(agentHistoryID, {
        taskId: taskID,
        status,
        steeredInto: steerTargetTaskID,
        pendingSeed: historyPendingSeed(existing, pendingSeed),
        rawJSON: "",
        endpointRef,
        topicID: submittedTopicID,
      });
      if (steerTargetTaskID) {
        const placement = placeSteeredAgentAfterReply(agentHistoryID, steerTargetTaskID, { endpointRef, topicID: submittedTopicID });
        targetHistoryID = placement.historyID;
        targetNeedsTracking = placement.needsTracking;
        if (targetNeedsTracking) void startTaskStream(steerTargetTaskID, targetHistoryID, endpointRef);
      } else {
        void startTaskStream(taskID, agentHistoryID, endpointRef);
      }
      // The runtime has the task: the message and its reply are kept from here on, should the
      // conversation be left (a message it has not taken yet is not: it may still be refused).
      if (!usesTopics) saveShownLiveHistory();
      if (usesTopics) {
        const topicID = submittedTopicID;
        const soloCreatedFirstTime =
          isSoloTopicID(topicID) && !untracked(topics).some((item) => normalizeTopicID(item?.id) === topicID);
        // The page may show this topic from here on without having loaded it (a new topic, or one
        // selected a moment ago): the conversation whose rows are still on screen is kept under
        // its own key first, without this exchange (its rows name this topic).
        saveLiveHistory(untracked(historyItemsScope));
        batch(() => {
          if (!targetTopicID) canvas.adoptDraft(topicID);
          if (startsIncognito) {
            incognitoStarted.set(new Set([...untracked(incognitoStarted), topicID]));
            incognitoDraft.set(false);
          }
          if (startsFromSolo) {
            startedFromSoloDraft.set(false);
          }
          creatingTopic.set(false);
          selectedTopicID.set(topicID);
          // The thread on screen is this topic's: its first exchange.
          historyItemsScope.set(historyScope());
        });
        // This topic's snapshot is this exchange (and its other runs under way): the rows of the
        // conversation before it, if any are still on screen, are not this topic's.
        saveShownLiveHistory();
        if (soloCreatedFirstTime) {
          const soloPlugins = untracked(() => canvas.plugins()).map((item) => item.name);
          if (soloPlugins.length > 0) void saveTopicPlugins(topicID, soloPlugins, false);
        }
        if (String(requestBody.workspace_dir || "").trim()) {
          pendingWorkspaceDir.set("");
          applyWorkspacePayload({ topic_id: topicID, workspace_dir: requestBody.workspace_dir, source: "attachment" });
          rememberRecentWorkspaceDir(requestBody.workspace_dir);
        }
        rememberTopicSelection(endpointRef, topicID);
        await loadTopics({ preferredTopicID: topicID, preserveSelection: true });
        // The page was left meanwhile (for Solo's workspaces): the address is that page's now.
        if (!viewActive || pageShown?.() === false) return true;
        if (endpointRef !== untracked(submitEndpointRef) || normalizeTopicID(untracked(selectedTopicID)) !== topicID) return true;
        await syncChatRoute(topicID, { replace: true });
      }
      if (steerTargetTaskID && targetNeedsTracking) void pollTask(steerTargetTaskID, targetHistoryID, endpointRef);
      await pollTask(taskID, agentHistoryID, endpointRef);
      return true;
    } catch (error) {
      let message = errorMessage(error, t("msg_load_failed"));
      if (!accepted) {
        // The agent no longer has an attachment (its file cache let it go): that pill says to upload
        // it again, the draft stays.
        const gone = direct ? [] : missingReferenceIndexes(error).map((index) => fileReferences[index]).filter(Boolean);
        if (gone.length) {
          const isGone = (item: ComposerFileItem) =>
            gone.some((ref: any) => ref.path === String(item.path || "") && ref.dir_name === String(item.dirName || ""));
          updateComposerFileDraft(submittedScope, (current) =>
            current.map((item) =>
              isGone(item)
                ? {
                    ...item,
                    status: "failed",
                    dirName: "",
                    path: "",
                    note: "",
                    error: t(item.sourceFile ? "chat_composer_file_evicted_retry" : "chat_composer_file_evicted"),
                    retryable: Boolean(item.sourceFile),
                  }
                : item,
            ),
          );
          message = t("chat_composer_files_evicted");
        }
        // A direct text was never the composer's: its sender keeps it.
        if (!direct) {
          rememberChatDraft(submittedScope.endpointRef, submittedScope.topicID, draftText);
          if (composerFileDraftKey(submittedScope) !== composerFileDraftKey(untracked(composerDraftScope))) return false;
          taskInput.set(draftText);
        }
      } else if (endpointRef !== untracked(submitEndpointRef) || (usesTopics && normalizeTopicID(untracked(selectedTopicID)) !== acceptedTopicID)) {
        return accepted;
      }
      err.set(message);
      patchHistoryItem(agentHistoryID, { status: "failed", text: message, rawJSON: "" });
      return accepted;
    } finally {
      release();
      // A new topic's conversation may have replaced the composer asked for the focus above.
      if (!options.keyboardDismissed && !direct && !composer?.focused()) focusComposerOnDesktop();
    }
  }

  // Sends a running subagent of the reply `item` (its task runs in the selected topic) a message
  // from its panel (WorkerMessageComposer): the runtime queues it for that worker alone, which takes
  // it at its next step. A worker that cannot take it is refused with the runtime's `code`
  // (child_finished, child_unsupported, ...): nothing was sent, and the panel keeps the draft.
  async function sendWorkerMessage(item: HistoryItem | null, workerID: string, text: string): Promise<WorkerSendOutcome> {
    const task = String(text || "").trim();
    const endpointRef = String(item?.endpointRef || untracked(submitEndpointRef) || "").trim();
    if (!task || !workerID) return { ok: false, code: "empty", message: "" };
    if (!endpointRef) return { ok: false, code: "", message: untracked(submitBlockedMessage) || t("msg_select_endpoint") };
    const topicID = untracked(consoleTopicsEnabled) ? normalizeTopicID(untracked(selectedTopicID)) : "";
    try {
      await runtimeApiFetchForEndpoint(endpointRef, "/tasks", {
        method: "POST",
        body: { task, topic_id: topicID, steer_target_child_id: workerID, trigger: CONSOLE_CHAT_TRIGGER },
      });
      return { ok: true };
    } catch (error: any) {
      return { ok: false, code: error?.status === 409 ? String(error?.code || "") : "", message: errorMessage(error, t("msg_load_failed")) };
    }
  }

  // Sends text a worker could not take to the main agent, as a message in the conversation (when the
  // person chose to from the worker's panel; never on its own).
  function sendToMainAgent(text: string): Promise<boolean> {
    return submitTask({ text, keyboardDismissed: true });
  }


  /* ---------- stopping the running task ---------- */

  // The task the message field's Escape stops (components/chat/composerStop.ts): the one this
  // conversation has running, as far as the runtime's answers say. Null where there is none, or no
  // single one: a conversation that is still loading, could not be, or is not one of a person's own;
  // an agent that is away or takes no messages; a message whose own request is under way; a stop
  // already asked for. A queued task and one waiting on an approval are not running (the runtime has
  // nothing to stop), and a steered message's reply is part of the run it went into. Never guessed
  // among several: it is a no-op then.
  const stopTarget = computed(
    (): StopTarget | null => {
      const endpointRef = String(submitEndpointRef() || "").trim();
      // Without topics the history is the whole runtime's, not one conversation's.
      if (!endpointRef || !consoleTopicsEnabled() || submitEndpoint()?.connected !== true) return null;
      if (chatReadonly() || sending() || creatingTopic() || !showChatPane()) return null;
      const topicID = normalizeTopicID(selectedTopicID());
      if (!topicID || topicID === AWARENESS_TOPIC_ID || isAgentLinkTopicID(topicID) || isCronTopicID(topicID)) return null;
      if (historyLoading() || historyItemsScope() !== currentHistoryScope() || chatLoadErrorKind() === "history") return null;
      const running = new Set<string>();
      for (const item of chatHistoryItems()) {
        const taskID = String(item?.taskId || "").trim();
        if (String(item?.role || "").trim().toLowerCase() !== "agent" || !taskID || normalizeTaskStatus(item?.status) !== "running") continue;
        if (String(item?.steeredInto || "").trim()) continue;
        const itemTopic = normalizeTopicID(item?.topicID);
        if (itemTopic && itemTopic !== topicID) continue;
        running.add(taskID);
      }
      if (running.size !== 1) return null;
      const [taskID] = running;
      return stopClaimed(taskStopKey(endpointRef, taskID)) ? null : { endpointRef, taskID };
    },
    { equals: sameTarget },
  );

  // Stops `target` (stopTarget as it was when the key was pressed) through the runtime's own stop
  // (POST /tasks/{id}/stop), and nothing else: the draft, its files, the caret, an edit and a voice
  // recording stay as they are, and the focus where it is. The request keeps its target, whatever
  // the page shows by the time it is answered. Once the runtime has taken it, the task is stopping
  // until it is seen to have ended (pollTask); refused or failed, it can be asked again.
  async function stopTask(target: StopTarget) {
    if (!viewActive || !sameTarget(untracked(stopTarget), target)) return;
    const { endpointRef, taskID } = target;
    const key = taskStopKey(endpointRef, taskID);
    if (!claimStop(key)) return;
    const scope = historyScope();
    err.set("");
    try {
      const data: any = await runtimeApiFetchForEndpoint(endpointRef, `/tasks/${encodeURIComponent(taskID)}/stop`, { method: "POST" });
      // The runtime holds no such run: it ended meanwhile, which the task itself says next.
      if (data?.found === false) releaseStop(key);
    } catch (error) {
      releaseStop(key);
      if (viewActive && scope === historyScope()) err.set(errorMessage(error, t("msg_load_failed")));
    }
    const tracked = trackedTasks.get(taskID);
    if (viewActive && tracked && tracked.endpointRef === endpointRef) scheduleTaskPoll(taskID, tracked.historyID, endpointRef, 0);
  }

  /* ---------- editing a sent message ---------- */

  // Editing one of the person's earlier messages in a topic (FT140). Edit (beside Copy under the
  // message) puts its text in the composer, the composer's draft waits in the edit, and the quote
  // bar above the field shows what is being edited with Cancel. Sending asks the runtime to replace
  // the message (POST /tasks/{id}/replace): the message and everything after it go, and the edited
  // text runs from the conversation before it. Until the runtime takes the edit, the conversation
  // on screen stays as it was; a refused edit keeps its text for another try.
  //
  // While a reply runs (or waits on an approval or a question) no message can be edited, and an
  // edit already open cannot be sent: the runtime refuses it too, rather than stopping the work.
  const messageEditBlocked = computed(
    () =>
      sending() ||
      Boolean(activeTaskItem()) ||
      chatReadonly() ||
      !consoleTopicsEnabled() ||
      creatingTopic() ||
      !hasSelectedTopic() ||
      selectedTopicIsCron() ||
      selectedTopicIsAgent(),
  );
  const canEditMessage = (item: HistoryItem) => {
    if (messageEditBlocked() || !editableMessage(item)) return false;
    // A canvas's action was not typed: there is nothing of the person's to edit in it.
    if (parseCanvasActionMessage(item?.text)) return false;
    const topicID = normalizeTopicID(item?.topicID);
    return !topicID || topicID === normalizeTopicID(selectedTopicID());
  };
  // The rows the edit replaces once sent: the edited message's and every one after it.
  const topicRecapsByScope = signal<Map<string, any[]>>(new Map());
  const recapFetchedScopes = new Set<string>();
  const recapGetInFlight = new Set<string>();
  const recapPostInFlight = new Set<string>();
  const recapLastPostAt = new Map<string, number>();
  const wantRecapOnSettle = new Set<string>();

  function topicRecapScopeKey(endpointRef: string, topicID: string) {
    const ref = String(endpointRef || "").trim();
    const id = normalizeTopicID(topicID);
    return ref && id ? `${ref}\u0000${id}` : "";
  }

  function setTopicRecapsForScope(scopeKey: string, recaps: any[]) {
    if (!scopeKey) return;
    const prev = untracked(topicRecapsByScope);
    const had = prev.get(scopeKey);
    if ((!had || had.length === 0) && recaps.length === 0) return;
    const next = new Map(prev);
    if (recaps.length === 0) next.delete(scopeKey);
    else next.set(scopeKey, recaps);
    topicRecapsByScope.set(next);
  }

  function clearTopicRecapState(endpointRef: string, topicID: string) {
    const scopeKey = topicRecapScopeKey(endpointRef, topicID);
    if (!scopeKey) return;
    clearDeferredRecapSettleTimer(scopeKey);
    recapFetchedScopes.delete(scopeKey);
    recapLastPostAt.delete(scopeKey);
    wantRecapOnSettle.delete(scopeKey);
    recapBusySettleSnap.delete(scopeKey);
    setTopicRecapsForScope(scopeKey, []);
  }

  function pruneTopicRecapTasks(endpointRef: string, topicID: string, removedTaskIDs: string[]) {
    const scopeKey = topicRecapScopeKey(endpointRef, topicID);
    if (!scopeKey) return;
    // Keep recapLastPostAt intact so editing/replacing a message cannot bypass the 60s POST throttle.
    const drop = new Set((Array.isArray(removedTaskIDs) ? removedTaskIDs : []).map((id) => String(id || "").trim()).filter(Boolean));
    if (drop.size === 0) return;
    const had = untracked(topicRecapsByScope).get(scopeKey);
    if (!had || had.length === 0) return;
    setTopicRecapsForScope(
      scopeKey,
      had.filter((recap) => !drop.has(String(recap?.after_task_id || "").trim())),
    );
  }

  const activeTopicRecaps = computed(() => {
    if (!awayRecapEnabled() || !consoleTopicsEnabled() || creatingTopic() || incognitoShown()) return [];
    const key = topicRecapScopeKey(submitEndpointRef(), selectedTopicID());
    return key ? topicRecapsByScope().get(key) || [] : [];
  });

  const timelineHistoryItems = computed(
    () => spliceTopicRecaps(chatHistoryItems(), activeTopicRecaps()) as HistoryItem[],
  );

  const recapEligibleScope = computed(() => {
    if (!consoleTopicsEnabled() || creatingTopic() || !showChatPane() || incognitoShown()) return null;
    if (pageShown && !pageShown()) return null;
    const endpointRef = String(submitEndpointRef() || "").trim();
    const topicID = normalizeTopicID(selectedTopicID());
    if (!endpointRef || !topicID || topicID === AWARENESS_TOPIC_ID || isAgentLinkTopicID(topicID)) return null;
    const topicObj = topics().find((item) => normalizeTopicID(item?.id) === topicID);
    if (topicObj?.incognito === true) return null;
    if (historyLoading() || historyItemsScope() !== currentHistoryScope() || chatLoadErrorKind() === "history") return null;
    const scopeKey = topicRecapScopeKey(endpointRef, topicID);
    return scopeKey ? { endpointRef, topicID, scopeKey } : null;
  });

  async function fetchTopicRecapsGet(endpointRef: string, topicID: string, scopeKey: string) {
    if (!scopeKey || recapGetInFlight.has(scopeKey) || recapPostInFlight.has(scopeKey)) return;
    recapGetInFlight.add(scopeKey);
    try {
      const data: any = await endpointApiFetch(endpointRef, `/topics/${encodeURIComponent(topicID)}/recaps`);
      if (!viewActive) return;
      noteAwayRecapResponseConfig(data);
      recapFetchedScopes.add(scopeKey);
      setTopicRecapsForScope(scopeKey, data?.enabled === false ? [] : normalizeTopicRecaps(data?.recaps));
    } catch {
      // Background away recap lookup never interrupts or blocks chat loading.
    } finally {
      recapGetInFlight.delete(scopeKey);
    }
  }

  const recapBusySettleSnap = new Map<string, string>();
  const recapDeferredSettleTimers = new Map<string, ReturnType<typeof setTimeout>>();
  function clearDeferredRecapSettleTimer(scopeKey: string) {
    const existing = recapDeferredSettleTimers.get(scopeKey);
    if (existing !== undefined) {
      clearTimeout(existing);
      recapDeferredSettleTimers.delete(scopeKey);
    }
  }
  cleanup(() => {
    for (const timer of recapDeferredSettleTimers.values()) {
      clearTimeout(timer);
    }
    recapDeferredSettleTimers.clear();
  });
  function recapHistoryBusySig(items: HistoryItem[]) {
    const tail = items.at(-1);
    return `${items.length}:${String(tail?.id || "")}:${String((tail as any)?.status || "")}`;
  }
  function isTopicBusyInActivity(topicID: string) {
    const item = untracked(topicActivity).get(normalizeTopicID(topicID));
    if (!item) return false;
    return Number(item.running) > 0 && Number(item.waiting || 0) === 0 && item.status !== "waiting";
  }

  async function requestTopicRecapsPost(
    endpointRef: string,
    topicID: string,
    scopeKey: string,
    retryAfterThrottle = false,
  ) {
    if (!scopeKey || recapPostInFlight.has(scopeKey)) return;
    const now = Date.now();
    const lastAt = recapLastPostAt.get(scopeKey);
    if (lastAt !== undefined && now - lastAt < AWAY_RECAP_POST_THROTTLE_MS) {
      if (!recapFetchedScopes.has(scopeKey)) {
        void fetchTopicRecapsGet(endpointRef, topicID, scopeKey);
      }
      if (retryAfterThrottle && !recapDeferredSettleTimers.has(scopeKey)) {
        const remaining = Math.max(1, AWAY_RECAP_POST_THROTTLE_MS - (now - lastAt));
        const timer = setTimeout(() => {
          recapDeferredSettleTimers.delete(scopeKey);
          if (!viewActive) return;
          evaluateTopicAwayRecap(false);
        }, remaining);
        recapDeferredSettleTimers.set(scopeKey, timer);
      }
      return;
    }
    clearDeferredRecapSettleTimer(scopeKey);
    recapLastPostAt.set(scopeKey, now);
    recapPostInFlight.add(scopeKey);
    try {
      const data: any = await endpointApiFetch(endpointRef, `/topics/${encodeURIComponent(topicID)}/recaps`, {
        method: "POST",
      });
      if (!viewActive) return;
      noteAwayRecapResponseConfig(data);
      recapFetchedScopes.add(scopeKey);
      if (String(data?.status || "").trim() === "skipped" && String(data?.reason || "").trim() === "busy") {
        wantRecapOnSettle.add(scopeKey);
        recapBusySettleSnap.set(scopeKey, recapHistoryBusySig(untracked(chatHistoryItems)));
      } else {
        recapBusySettleSnap.delete(scopeKey);
      }
      setTopicRecapsForScope(scopeKey, data?.enabled === false ? [] : normalizeTopicRecaps(data?.recaps));
    } catch {
      // Background away recap generation never interrupts or blocks chat loading.
    } finally {
      recapPostInFlight.delete(scopeKey);
    }
  }

  function evaluateTopicAwayRecap(retryAfterThrottle = false) {
    if (!viewActive || !(isVisible() && hasFocus()) || !untracked(awayRecapEnabled)) return;
    const target = untracked(recapEligibleScope);
    if (!target) return;
    const state = classifyHistoryRecapState(untracked(chatHistoryItems), {
      sending: untracked(sending),
      hasOlder: Boolean(untracked(historyNextCursor)),
    });
    if (state.streamingOrRunning || isTopicBusyInActivity(target.topicID)) {
      clearDeferredRecapSettleTimer(target.scopeKey);
      wantRecapOnSettle.add(target.scopeKey);
      if (!recapFetchedScopes.has(target.scopeKey)) {
        void fetchTopicRecapsGet(target.endpointRef, target.topicID, target.scopeKey);
      }
      return;
    }
    wantRecapOnSettle.delete(target.scopeKey);
    if (!state.hasTasks || state.allQuietCron || state.trivial) {
      if (!recapFetchedScopes.has(target.scopeKey)) {
        void fetchTopicRecapsGet(target.endpointRef, target.topicID, target.scopeKey);
      }
      return;
    }
    void requestTopicRecapsPost(target.endpointRef, target.topicID, target.scopeKey, retryAfterThrottle);
  }

  const messageEditReplaced = computed(() => editReplacedItemIDs(timelineHistoryItems(), messageEdit()), {
    equals: (a, b) => a.size === b.size && [...a].every((id) => b.has(id)),
  });

  function startMessageEdit(item: HistoryItem) {
    if (!untracked(() => canEditMessage(item))) return;
    const current = untracked(messageEdit);
    const scope = untracked(composerDraftScope);
    const text = String(item?.text ?? "");
    batch(() => {
      messageEdit.set({
        itemID: String(item.id),
        taskID: historyItemTaskID(item),
        topicID: normalizeTopicID(untracked(selectedTopicID)),
        endpointRef: String(scope?.endpointRef || "").trim(),
        text,
        files: Array.isArray(item?.files) ? item.files : [],
        // Another message's edit hands its draft on: the composer's own draft is that one.
        draft: current ? current.draft : String(untracked(taskInput) || ""),
      });
      err.set("");
      suppressDraftPersistence = true;
      taskInput.set(text);
      suppressDraftPersistence = false;
    });
    composer?.closeSuggestions();
    focusComposer();
  }

  // Ends the edit and gives the composer back its draft. The draft never left the topic's storage,
  // so nothing is written.
  function endMessageEdit() {
    const edit = untracked(messageEdit);
    if (!edit) return null;
    batch(() => {
      messageEdit.set(null);
      suppressDraftPersistence = true;
      taskInput.set(edit.draft);
      suppressDraftPersistence = false;
    });
    return edit;
  }

  /** Cancel (the quote bar's) or Escape: no request, nothing stored, the draft back. */
  function cancelMessageEdit() {
    if (untracked(sending) || !endMessageEdit()) return;
    focusComposerOnDesktop();
  }

  async function submitMessageEdit(options: { keyboardDismissed?: boolean } = {}) {
    const edit = untracked(messageEdit);
    if (!edit || untracked(sending)) return;
    const text = String(untracked(taskInput) || "").trim();
    if (!text) {
      err.set(t("chat_message_edit_empty"));
      return;
    }
    if (untracked(activeTaskItem)) {
      err.set(t("chat_message_edit_busy"));
      return;
    }
    const endpointRef = edit.endpointRef;
    const llmProfile = String(untracked(composerLLMProfile) || "").trim();
    // The edit still belongs to the conversation on screen (the user may leave while it is sent).
    const current = () => viewActive && untracked(messageEdit) === edit && untracked(submitEndpointRef) === endpointRef;
    let release = () => {};
    batch(() => {
      release = claimSending();
      err.set("");
    });
    historySends += 1;
    let submitted: any;
    try {
      noteUserActivity();
      const body: Record<string, any> = { task: text, topic_id: edit.topicID, trigger: { ...CONSOLE_CHAT_TRIGGER, event: "chat_edit" } };
      if (llmProfile) body.llm_profile = llmProfile;
      submitted = await runtimeApiFetchForEndpoint(endpointRef, `/tasks/${encodeURIComponent(edit.taskID)}/replace`, { method: "POST", body });
      if (!String(submitted?.id || "").trim()) throw new Error(t("chat_missing_task_id"));
    } catch (error) {
      release();
      if (!current()) return;
      err.set(errorMessage(error, t("msg_load_failed")));
      // What the runtime holds now: the conversation as it was after a refusal (the edit stays,
      // with its text, for another try), or, when it took the edit and only its run failed to
      // start, the edited conversation (the edit is over).
      await loadHistory({ preserveCurrent: true, keepError: true });
      if (current() && historyBeforeEdit(untracked(chatHistoryItems), edit) === null && !untracked(historyLoadError)) endMessageEdit();
      if (!options.keyboardDismissed) focusComposerOnDesktop();
      return;
    }
    const taskID = String(submitted.id).trim();
    try {
      if (!current()) return;
      endMessageEdit();
      applyComposerTopicLLMProfile(llmProfile);
      pruneTopicRecapTasks(endpointRef, edit.topicID, Array.isArray(submitted?.removed_task_ids) ? submitted.removed_task_ids : [edit.taskID]);
      // The conversation on screen: what came before the edited message, then the edit and its reply.
      const before = historyBeforeEdit(untracked(chatHistoryItems), edit);
      if (before === null) {
        await loadHistory({ keepError: true });
        return;
      }
      const kept = new Set(before.map((item) => item.id));
      if (untracked(activityDetail) && !kept.has(String(untracked(activityDetail)?.itemID || ""))) closeActivityDetail();
      replaceHistoryItems(before);
      pushHistoryItem({
        role: "user",
        text,
        files: edit.files,
        endpointRef,
        topicID: edit.topicID,
        taskId: taskID,
        timeText: formatChatHistoryTime(new Date().toISOString(), currentLocale()),
      });
      const pendingSeed = newHistoryID();
      const agentHistoryID = pushHistoryItem({
        role: "agent",
        text: buildPollingHint(untracked(activeAgentName), t, pendingSeed),
        awaiting: true,
        status: normalizeTaskStatus(submitted?.status),
        taskId: taskID,
        timeText: "",
        pendingSeed,
        endpointRef,
        topicID: edit.topicID,
      });
      sentTasks.set(taskID, historySends);
      scrollHistoryToBottom({ smooth: true });
      // The snapshot is the edit and its reply: no run the edit replaced comes back from it.
      saveShownLiveHistory();
      void startTaskStream(taskID, agentHistoryID, endpointRef);
      void loadTopics({ preferredTopicID: edit.topicID, preserveSelection: true });
      // The edit is on screen with its reply: a message sent now steers that reply, as any other.
      release();
      if (!options.keyboardDismissed) focusComposerOnDesktop();
      await pollTask(taskID, agentHistoryID, endpointRef);
    } finally {
      release();
      if (!options.keyboardDismissed && !composer?.focused()) focusComposerOnDesktop();
    }
  }

  /* ---------- voice ---------- */

  const voice = createVoiceInput({
    // In a browser, the desktop app and the Android app the host records and the agent transcribes
    // (components/chat/voice.ts).
    endpointRef: () => submitEndpointRef(),
    canTranscribe: async (endpointRef) => (await runtimeApiFetchForEndpoint(endpointRef, "/voice/transcribe"))?.available === true,
    transcribe: (endpointRef, file) => transcribeRecording(endpointRef, file),
    release: (file) => releaseFile(file),
    // The draft the words go into: switching topic or agent swaps it, and drops what is under way.
    scope: () => {
      const scope = composerDraftScope();
      return `${scope.endpointRef}\n${scope.topicID}`;
    },
    onText(text) {
      if (composer) {
        // Voice mode on a touch screen: the words wait in the draft to be read, and the keyboard
        // stays down. Elsewhere the field takes the focus with them, so Enter sends.
        composer.insertText(text, { focus: platform.desktop || !untracked(voiceFirst) });
        return;
      }
      const current = String(untracked(taskInput) || "").replace(/\s+$/, "");
      setTaskInput(current ? `${current} ${text}` : text);
    },
    onError(error) {
      pushNotice({ type: "error", text: t(voiceErrorKey(error), { message: String(error.message || "").trim() }) });
    },
  });

  // Voice mode's composer (Settings › General's Composer mode, kept on this device): an empty
  // composer shows the speak bar where the agent has a working transcription route and this device
  // can record or recognize speech. It does not wait for a voice conversation to be on offer
  // (`talk.available()`). Where either is missing the composer is the text one, and the stored
  // choice is left alone: the bar is back when the agent and the device allow it. A route that goes
  // away during a recording keeps `available()` until the recording has ended.
  voiceFirst = computed(() => composerModeState.mode === "voice" && voice.available() && voice.unsupported() === "");

  /* ---------- voice conversation ---------- */

  // The message the conversation last sent: which utterance it was, and its task, whose reply is
  // what is read aloud ("" until the runtime has taken it).
  const talkSent = signal({ utterance: 0, taskID: "" });
  const talkReply = (): ConversationReply | null => {
    const { taskID } = talkSent();
    if (!taskID) return null;
    const row = chatHistoryItems().findLast((item) => String(item?.role || "") === "agent" && String(item?.taskId || "").trim() === taskID);
    if (!row) return null;
    const status = String(row.status || "");
    const failed = status === "failed" || status === "canceled";
    // A run that waits on an answer has said what it asks: the person answers aloud.
    const done = failed || status === "done" || status === "pending";
    // While the row still shows the waiting hint, the reply has no words yet.
    return { text: row.awaiting ? "" : String(row.text || ""), done, failed };
  };
  const talk = createVoiceConversation({
    endpointRef: () => submitEndpointRef(),
    scope: () => {
      const scope = composerDraftScope();
      return `${scope.endpointRef}\n${scope.topicID}`;
    },
    // Both of the agent's routes: llm.routes.transcription hears, llm.routes.speech answers.
    canConverse: async (endpointRef) => {
      const [hears, speaks] = await Promise.all([
        runtimeApiFetchForEndpoint(endpointRef, "/voice/transcribe"),
        runtimeApiFetchForEndpoint(endpointRef, "/voice/speech"),
      ]);
      return hears?.available === true && speaks?.available === true;
    },
    transcribe: (endpointRef, file) => transcribeRecording(endpointRef, file),
    release: (file) => releaseFile(file),
    speak: async (endpointRef, text) => {
      const clip = await runtimeApiFetchForEndpoint(endpointRef, "/voice/speech", { method: "POST", body: { text } });
      return { data: String(clip?.audio || ""), type: String(clip?.mime_type || "audio/wav") };
    },
    async send(text) {
      const { utterance } = untracked(talk.heard);
      talkSent.set({ utterance, taskID: "" });
      const before = new Set(untracked(chatHistoryItems).map((item) => item.id));
      if (!(await submitTask({ text, keyboardDismissed: true }))) return false;
      // The reply's row is the agent's one the send added.
      const row = untracked(chatHistoryItems).findLast((item) => String(item?.role || "") === "agent" && !before.has(item.id));
      const taskID = String(row?.taskId || "").trim();
      // Cut off while this was being sent, the person may have said the next thing already.
      if (untracked(talkSent).utterance === utterance) talkSent.set({ utterance, taskID });
      return taskID !== "";
    },
    reply: talkReply,
    onError(error) {
      const message = String(error.message || "").trim();
      if (error.code === "speech" || error.code === "playback") {
        pushNotice({ type: "error", text: t("chat_talk_speech_failed", { message }) });
        return;
      }
      pushNotice({ type: "error", text: t(voiceErrorKey(error), { message }) });
    },
  });
  // The conversation takes the window (components/frame/VoiceMode.tsx), with both sides' last words:
  // what the person said, and the last reply that had words, as far as it is written. The reply is
  // held here, since the next message is sent before it has one; a conversation begins without.
  const talkOwner = {};
  const talkReplied = signal(NOTHING_REPLIED);
  effect(() => {
    if (talk.state() === "off") {
      talkReplied.update((last) => ({ ...NOTHING_REPLIED, turn: last.turn + 1 }));
      return;
    }
    const { utterance } = talk.heard();
    const reply = talkSent().utterance === utterance ? talkReply() : null;
    talkReplied.update((last) => followReply(last, reply, utterance));
  });
  const talkUserWords = (): VoiceModeWords => ({ text: talk.heard().words, turn: talk.heard().utterance, past: talk.heardPast() });
  // The words of an earlier reply are old once something new was said to the agent.
  const talkAgentWords = (): VoiceModeWords => ({ text: talkReplied().words, turn: talkReplied().turn, past: talkReplied().utterance !== talk.heard().utterance });
  effect(() => {
    const on = talk.state() !== "off" && (pageShown ? pageShown() : true);
    untracked(() =>
      showVoiceMode(
        talkOwner,
        on
          ? {
              state: () => talk.state(),
              level: () => talk.level(),
              status: () => t(`chat_talk_${talk.state()}`),
              userWords: talkUserWords,
              agentWords: talkAgentWords,
              endLabel: () => t("chat_talk_end"),
              end: () => talk.stop(),
            }
          : null,
      ),
    );
  });
  cleanup(() => showVoiceMode(talkOwner, null));
  // The microphone is one: a conversation ends a dictation under way.
  effect(() => {
    if (talk.state() !== "off") untracked(() => voice.cancel());
  });

  // Host-proxied voice turns for a plugin canvas declaring `"capabilities": ["voice"]`.
  const canvasVoice = createCanvasVoiceController({
    endpointRef: () => submitEndpointRef(),
    canTranscribe: async (endpointRef) => (await runtimeApiFetchForEndpoint(endpointRef, "/voice/transcribe"))?.available === true,
    canSpeak: async (endpointRef) => (await runtimeApiFetchForEndpoint(endpointRef, "/voice/speech"))?.available === true,
    transcribe: (endpointRef, file) => transcribeRecording(endpointRef, file),
    release: (file) => releaseFile(file),
    speak: async (endpointRef, text) => {
      const clip = await runtimeApiFetchForEndpoint(endpointRef, "/voice/speech", { method: "POST", body: { text } });
      return { data: String(clip?.audio || ""), type: String(clip?.mime_type || "audio/wav") };
    },
    async send(text) {
      const before = new Set(untracked(chatHistoryItems).map((item) => item.id));
      if (!(await submitTask({ text, keyboardDismissed: true }))) return "";
      const row = untracked(chatHistoryItems).findLast((item) => String(item?.role || "") === "agent" && !before.has(item.id));
      return String(row?.taskId || "").trim();
    },
    reply(taskID) {
      if (!taskID) return null;
      const row = untracked(chatHistoryItems).findLast((item) => String(item?.role || "") === "agent" && String(item?.taskId || "").trim() === taskID);
      if (!row) return null;
      const status = String(row.status || "");
      const failed = status === "failed" || status === "canceled";
      const done = failed || status === "done" || status === "pending";
      return { text: row.awaiting ? "" : String(row.text || ""), done, failed };
    },
    onBeforeRecord: () => {
      voice.cancel();
      if (talk.state() !== "off") talk.stop();
    },
  });
  effect(() => {
    chatHistoryItems();
    untracked(() => canvasVoice.notifyReply());
  });
  effect(() => {
    if (talk.state() !== "off" || voice.state() !== "idle") {
      untracked(() => canvasVoice.cancel());
    }
  });
  let lastCanvasVoiceTopic = "";
  let lastCanvasVoiceRest = "";
  effect(() => {
    const topic = workspaceTopicID();
    const rest = `${submitEndpointRef()}\n${canvas.plugin()}\n${canvasSidebarOpen() ? "1" : "0"}`;
    untracked(() => {
      const promotedFromDraft = lastCanvasVoiceTopic === "" && Boolean(topic) && rest === lastCanvasVoiceRest;
      if (topic === lastCanvasVoiceTopic && rest === lastCanvasVoiceRest) return;
      lastCanvasVoiceTopic = topic;
      lastCanvasVoiceRest = rest;
      if (promotedFromDraft) return;
      canvasVoice.cancel();
      canvasVoice.shush();
    });
  });
  cleanup(() => canvasVoice.dispose());

  /* ---------- post-turn skill suggestions ---------- */

  const topicSkillSuggestions = signal<SkillSuggestionItem[]>([]);

  function interactiveSkillSuggestionsEligibleTopic(topicID: string) {
    const id = normalizeTopicID(topicID);
    if (!id) return false;
    const lower = id.toLowerCase();
    if (
      lower === "_awareness" ||
      lower.startsWith("cron:") ||
      lower.startsWith("_cron_") ||
      lower.startsWith("_agentlink_") ||
      lower.startsWith("agentlink:")
    ) {
      return false;
    }
    const topic = untracked(topics).find((item) => normalizeTopicID(item?.id) === id);
    if (topic?.incognito === true) return false;
    return true;
  }

  function upsertTopicSkillSuggestion(raw: any) {
    const parsed = normalizeSkillSuggestion(raw);
    if (!parsed) return;
    const activeTopic = normalizeTopicID(untracked(selectedTopicID));
    if (parsed.topic_id && activeTopic && normalizeTopicID(parsed.topic_id) !== activeTopic) {
      return;
    }
    topicSkillSuggestions.update((list) => {
      const idx = list.findIndex((item) => item.id === parsed.id);
      if (parsed.status === "dismissed") {
        return idx < 0 ? list : list.filter((item) => item.id !== parsed.id);
      }
      if (idx < 0) return [...list, parsed];
      const copy = list.slice();
      copy[idx] = parsed;
      return copy;
    });
  }

  async function loadTopicSkillSuggestions(endpointRef: string, topicID: string, version: number) {
    const id = normalizeTopicID(topicID);
    if (!endpointRef || !interactiveSkillSuggestionsEligibleTopic(id)) {
      topicSkillSuggestions.set([]);
      return;
    }
    try {
      const data: any = await endpointApiFetch(
        endpointRef,
        `/topics/${encodeURIComponent(id)}/skill-suggestions`,
      );
      if (!viewActive || version !== historyLoadVersion || normalizeTopicID(untracked(selectedTopicID)) !== id) {
        return;
      }
      const list = (Array.isArray(data?.suggestions) ? data.suggestions : [])
        .map(normalizeSkillSuggestion)
        .filter((item: SkillSuggestionItem | null): item is SkillSuggestionItem => Boolean(item && item.status !== "dismissed"));
      topicSkillSuggestions.set(list);
    } catch {
      // Runtimes or stubbed test harnesses without skill-suggestions return 404; treat as none.
      if (viewActive && version === historyLoadVersion && normalizeTopicID(untracked(selectedTopicID)) === id) {
        topicSkillSuggestions.set([]);
      }
    }
  }

  async function acceptSkillSuggestion(input: SkillSuggestionAcceptInput) {
    const endpointRef = untracked(submitEndpointRef);
    if (!endpointRef) {
      input.done(false, t("msg_select_endpoint"));
      return;
    }
    const body: Record<string, string> = {};
    if (typeof input.content === "string") {
      body.content = input.content;
    }
    if (typeof input.skillID === "string") {
      body.skill_id = input.skillID.trim();
    }
    try {
      const res: any = await endpointApiFetch(
        endpointRef,
        `/skill-suggestions/${encodeURIComponent(input.suggestion.id)}/accept`,
        { method: "POST", body },
      );
      upsertTopicSkillSuggestion(res?.suggestion ?? { ...input.suggestion, ...body, status: "accepted" });
      input.done(true);
    } catch (error) {
      input.done(false, errorMessage(error, t("msg_save_failed")));
    }
  }

  async function dismissSkillSuggestion(input: SkillSuggestionDismissInput) {
    const endpointRef = untracked(submitEndpointRef);
    if (!endpointRef) {
      input.done(false, t("msg_select_endpoint"));
      return;
    }
    try {
      await endpointApiFetch(
        endpointRef,
        `/skill-suggestions/${encodeURIComponent(input.suggestion.id)}/dismiss`,
        { method: "POST", body: {} },
      );
      upsertTopicSkillSuggestion({ ...input.suggestion, status: "dismissed" });
      input.done(true);
    } catch (error) {
      input.done(false, errorMessage(error, t("msg_save_failed")));
    }
  }

  cleanup(
    onSkillSuggestionNotification((event: any) => {
      const activeTopic = normalizeTopicID(untracked(selectedTopicID));
      const eventTopic = normalizeTopicID(event?.topic_id);
      if (!viewActive || !activeTopic || eventTopic !== activeTopic) return;
      void loadTopicSkillSuggestions(untracked(submitEndpointRef), activeTopic, historyLoadVersion);
    }),
  );

  const skillSuggestionsByTask = computed(() => {
    const map = new Map<string, SkillSuggestionItem[]>();
    for (const item of topicSkillSuggestions()) {
      if (item.status === "dismissed") continue;
      const taskID = String(item.after_task_id || "").trim();
      if (!taskID) continue;
      const group = map.get(taskID);
      if (group) group.push(item);
      else map.set(taskID, [item]);
    }
    return map;
  });

  /* ---------- the rows' shared state ---------- */

  const previews = createArtifactPreviews();
  const receivedFiles = createReceivedFiles();
  const rowContext: ChatRowContext = {
    endpointRef: () => submitEndpointRef(),
    topicID: () => selectedTopicID(),
    copiedItemID: () => copiedHistoryItemID(),
    copySeq: () => copySeq(),
    detail: () => activityDetail(),
    focusReturn: () => detailFocusReturn.key(),
    autoPreviewItemID: () => autoPreviewHistoryID(),
    onOpenCanvas: (plugin) => canvas.open(plugin),
    previews,
    receivedFiles,
    questions: keyedState<QuestionState>(),
    elevations: keyedState<ElevationState>(),
    skillSuggestions: keyedState<SkillSuggestionViewState>(),
    folds: keyedState<boolean>(),
    skillSuggestionsForTask: (taskID) => skillSuggestionsByTask().get(String(taskID || "").trim()) ?? [],
    onAcceptSkillSuggestion: (input) => void acceptSkillSuggestion(input),
    onDismissSkillSuggestion: (input) => void dismissSkillSuggestion(input),
    onCopy: (item) => void copyHistoryItem(item),
    canEdit: canEditMessage,
    editingItemID: () => messageEdit()?.itemID ?? "",
    replacedByEdit: (item) => messageEditReplaced().has(item?.id) && messageEdit()?.itemID !== item?.id,
    onEdit: startMessageEdit,
    onPreviewFile: previewComposerFile,
    onOpenDetail: openActivityDetail,
    onTimeClick: clickHistoryTime,
    approvalBusy,
    onApprove: (item) => void decideHistoryApproval(item, "approve"),
    onDeny: (item) => void decideHistoryApproval(item, "deny"),
    onQuestionAnswer: (item, answer) => void answerHistoryQuestion(item, answer),
    onElevationAnswer: (item, answer) => void answerHistoryElevation(item, answer),
    onOpenTopic: (topicID) => openTopicFromSolo(topicID),
    onOpenSoloSource: (source) => openSoloSource(source),
    // A thread chip shows the workers of the task its reply started, from that task's own card
    // in the loaded history; without that card it shows none.
    soloSourceParticipants: (source) => {
      const thread = soloThreadOfSource(source, chatHistoryItems());
      return thread ? soloThreadRoster(thread) : null;
    },
    replyAuthor: () => replyAuthor(),
    topicAvatarOf: (topicID) => topicAvatar(topics().find((topic) => normalizeTopicID(topic?.id) === normalizeTopicID(topicID))),
    topicCoderOf: (topicID) => topicCoder(topics().find((topic) => normalizeTopicID(topic?.id) === normalizeTopicID(topicID)))?.backend ?? "",
  };

  /* ---------- lifetimes ---------- */

  // A TODO item's topic gets its runs while nobody chats in it, so the poll also brings the time of
  // its latest run, which orders the TODO list.
  useTopicMetadata(topics, () => submitEndpointRef(), ((topic: any) => isCronTopicID(topic?.id)) as never, beginTopicsPage as never);

  let wasOutOfFront = !(isVisible() && hasFocus());
  let lastEnteredRecapScope = "";

  function onPageVisibilityChange() {
    const inFront = isVisible() && hasFocus();
    if (!inFront) {
      wasOutOfFront = true;
    }
    if (isVisible()) {
      resumeTrackedTasks();
      // A load that failed is tried again at once, from the shortest wait.
      if (untracked(chatLoadFailed)) {
        chatLoadRetryAttempt = 0;
        void retryChatLoad();
      }
    }
    if (inFront && wasOutOfFront) {
      wasOutOfFront = false;
      evaluateTopicAwayRecap();
    }
  }
  cleanup(onVisibilityChange(onPageVisibilityChange));

  // Trigger away recap check on topic enter/switch once its history is loaded, and when a
  // streaming/running topic settles while wantRecapOnSettle is armed.
  effect(() => {
    const target = recapEligibleScope();
    const visibleChat = showChatPane() && (!pageShown || pageShown()) && !creatingTopic() && Boolean(normalizeTopicID(selectedTopicID()));
    void chatHistoryItems();
    void sending();
    void historyNextCursor();
    void topicActivity();
    untracked(() => {
      if (!visibleChat) {
        lastEnteredRecapScope = "";
        return;
      }
      if (!target) return;
      if (target.scopeKey !== lastEnteredRecapScope) {
        lastEnteredRecapScope = target.scopeKey;
        if (isVisible() && hasFocus()) {
          evaluateTopicAwayRecap();
        } else {
          wasOutOfFront = true;
        }
        return;
      }
      if (wantRecapOnSettle.has(target.scopeKey) && isVisible() && hasFocus()) {
        const items = chatHistoryItems();
        const state = classifyHistoryRecapState(items, {
          sending: sending(),
          hasOlder: Boolean(historyNextCursor()),
        });
        const activityBusy = isTopicBusyInActivity(target.topicID);
        if (state.streamingOrRunning || activityBusy) {
          // Once we actually observe the running task, clear any snapshot barrier so settling triggers immediately.
          if (recapBusySettleSnap.has(target.scopeKey)) {
            recapBusySettleSnap.set(target.scopeKey, "");
          }
          return;
        }
        const snap = recapBusySettleSnap.get(target.scopeKey);
        if (snap !== undefined) {
          if (snap !== "" && snap === recapHistoryBusySig(items)) {
            // Still waiting for history/activity to reflect the busy task or its completion.
            return;
          }
          recapBusySettleSnap.delete(target.scopeKey);
          evaluateTopicAwayRecap(true);
          return;
        }
        evaluateTopicAwayRecap(true);
      }
    });
  });

  // An open conversation follows the work threads it started while any runs (FT186, FT334): their
  // cards change state and their summaries come in. A thread the topic list does not have yet
  // joins it.
  const soloLiveThreads = computed(() =>
    Boolean(normalizeTopicID(selectedTopicID())) && !creatingTopic() ? liveSoloThreads(chatHistoryItems()).join("|") : "",
  );
  effect(() => {
    const live = soloLiveThreads();
    untracked(() => {
      if (live && live.split("|").some((id) => !topics().some((topic) => normalizeTopicID(topic?.id) === id))) {
        void loadTopics({ preserveSelection: true, preserveDraft: true });
      }
    });
    if (!live) return;
    const timer = setInterval(() => {
      if (isVisible()) void refreshHistory();
    }, SOLO_THREADS_REFRESH_INTERVAL_MS);
    cleanup(() => clearInterval(timer));
  });

  // Heartbeat and TODO runs start on their own, so the awareness topic and a TODO item's topic look
  // for new ones while open.
  effect(() => {
    const open = (normalizeTopicID(selectedTopicID()) === AWARENESS_TOPIC_ID || selectedTopicIsCron()) && !creatingTopic();
    if (!open) return;
    const timer = setInterval(() => {
      if (isVisible()) void refreshHistory();
    }, AWARENESS_REFRESH_INTERVAL_MS);
    cleanup(() => clearInterval(timer));
  });

  // The topic list's activity marks follow tasks in every topic, not only the open one; the one shown is
  // what is viewed. One poll and one tracker with Solo's overview pages (lib/topicActivity.ts).
  useTopicActivity(shownTopicID);

  // The mark of an incognito conversation: a bar across the window's top while one is on screen
  // (components/frame/IncognitoBar.tsx), gone again on any other page or topic.
  const incognitoBarOwner = {};
  effect(() => {
    const on = incognitoShown() && (pageShown ? pageShown() : true);
    untracked(() => showIncognitoBar(incognitoBarOwner, on ? { label: incognitoButtonLabel, leave: toggleIncognito } : null));
  });
  cleanup(() => showIncognitoBar(incognitoBarOwner, null));

  effect(() => {
    void selectedTopicID();
    void showChatPane();
    void creatingTopic();
    void pageShown?.();
    untracked(acknowledgeViewedTopic);
  });

  // Loading starts once the agent is known, and starts again for another agent.
  effect(() => {
    const key = `${pageEndpointRef()}\u0000${submitEndpointRef()}`;
    untracked(() => {
      const first = loadedEndpointKey === null;
      if (key === loadedEndpointKey) return;
      loadedEndpointKey = key;
      if (!first) {
        composerCommandsLoadSeq += 1;
        composerLLMProfilesLoadSeq += 1;
        composerSkillsLoadSeq += 1;
        availableCodersLoadSeq += 1;
        batch(() => {
          composerCommands.set([]);
          composerCommandsLoading.set(false);
          composerDefaultLLMProfile.set(null);
          composerLLMProfiles.set([]);
          availableCoders.set({});
          applyComposerTopicLLMProfile("");
          composerSkills.set([]);
          composerSkillsLoading.set(false);
          composerSkillsError.set("");
        });
        resetTopicState();
      }
      const topicID = routeTopicID();
      chatLoaded.set(false);
      void refreshChatData({ preferredTopicID: topicID, preserveSelection: Boolean(topicID) })
        .then((topicsLoaded) => {
          if (key !== loadedEndpointKey) return;
          firstLoadEndedKey = key;
          // Only what was loaded is known (an agent without topics has none to load). A load that
          // failed leaves it unknown until the list is loaded: by a retry (retryChatLoad, which the
          // page also tries by itself while the failure stays) or any other load, in loadTopics.
          if (topicsLoaded) {
            chatLoaded.set(true);
            return;
          }
          // Neither loaded nor failed: the answer was dropped, the conversation having changed
          // while it came. Nothing would ask again, so this does, for the conversation there is now.
          if (untracked(consoleTopicsEnabled) && untracked(topicsLoadError) === "") {
            void loadTopics({ preserveSelection: true, preserveDraft: true });
          }
        })
        .finally(() => focusComposerOnDesktop());
      void loadComposerLLMProfiles();
      void loadAvailableCoders();
    });
  });

  // On a phone Solo always comes without the workspace panel's sheet: each time its conversation
  // becomes the one shown, whichever way it was reached (Back from a thread, the history, its
  // address, the mode), the panel is shut and kept as shut. Only as Solo comes: the sheet opens over
  // it as over any conversation, and a window becoming narrow is not a way in.
  const soloEntry = computed(() => (soloConversation() && showChatPane() ? `agent ${submitEndpointRef()}` : ""));
  effect(() => {
    const entered = soloEntry() !== "";
    untracked(() => {
      if (!entered || !mobileMode()) return;
      // Not open, it is still kept as shut (once: not again when it is already so), and another
      // panel at the right (the canvas) stays as it is.
      if (workspaceSidebarOpen()) shutWorkspaceSidebar();
      else if (localStore.getItem(WORKSPACE_SIDEBAR_OPEN_STORAGE_KEY) !== "false") rememberWorkspaceSidebarOpen(false);
    });
  });

  effect(() => {
    void submitEndpointRef();
    void workspaceTopicID();
    void consoleTopicsEnabled();
    untracked(() => void refreshWorkspaceState());
  });

  effect(() => {
    const open = workspaceSidebarOpen();
    untracked(() => {
      if (open && String(workspaceDir() || "").trim() && !hasOwnTreePath(workspaceTreeItems(), "")) void loadWorkspaceTree("", { force: true });
    });
  });

  // The detail panel belongs to the conversation it was opened in: another topic, a new chat,
  // another agent, or the phone going back to the topic list closes it (without moving the focus).
  let detailScope: string | undefined;
  effect(() => {
    const scope = `${currentHistoryScope()}\u0000${showChatPane() ? "chat" : "topics"}`;
    untracked(() => {
      if (detailScope !== undefined && detailScope !== scope) {
        closeActivityDetail({ restoreFocus: false });
        closeSoloSource();
      }
      detailScope = scope;
    });
  });

  // Resolves once the phone's conversation has slid out to the topic list (ChatPage's panes).
  let conversationExit: (() => Promise<void>) | null = null;
  function setConversationExit(next: (() => Promise<void>) | null) {
    conversationExit = next;
  }

  // A step of the history between Solo and another topic: that conversation opens at once (the list
  // and its messages load into it), as it does when it is opened by a press.
  async function openHistoryStep(topicID: string, turn: "push" | "pop") {
    cancelEntryFocus();
    let loading: Promise<unknown> | null = null;
    batch(() => {
      // Opened another way than from Solo: it leads back to the list, as before.
      if (soloReturn()?.topicID !== topicID) soloReturn.set(null);
      topicSidebarView.set(topicSidebarViewFor(topicID, topicSidebarView()) as SidebarView);
      creatingTopic.set(false);
      selectedTopicID.set(topicID);
      applyComposerTopicLLMProfile("");
      turnConversation(turn);
      loading = loadHistory();
    });
    rememberTopicSelection(untracked(submitEndpointRef), topicID);
    syncMobileTopicView({ preferChat: true });
    focusComposerOnDesktop();
    await loading;
    if (!viewActive || normalizeTopicID(untracked(selectedTopicID)) !== topicID || untracked(routeTopicID) !== topicID) return;
    await loadTopics({ preferredTopicID: topicID, preserveSelection: true });
    // The agent has it no more: the list, as an address naming a topic that is gone.
    if (viewActive && untracked(routeTopicID) === topicID && !normalizeTopicID(untracked(selectedTopicID)) && !untracked(creatingTopic)) await loadHistory();
  }

  let lastRouteTopic: string | undefined;
  effect(() => {
    const topicID = routeTopicID();
    untracked(() => {
      if (lastRouteTopic === undefined) {
        lastRouteTopic = topicID;
        return;
      }
      if (lastRouteTopic === topicID) return;
      lastRouteTopic = topicID;
      const turn = turnOfHistoryStep(topicID);
      if (turn) {
        void openHistoryStep(topicID, turn);
        return;
      }
      // The route went somewhere other than the topic opened from Solo (the browser's back or
      // forward, a link): that topic no longer leads back to Solo.
      if (soloReturn() && soloReturn()!.topicID !== topicID) soloReturn.set(null);
      topicSidebarView.set(topicSidebarViewFor(topicID, topicSidebarView()) as SidebarView);
      // Back to the topic list on a phone (the bar's arrow, Android's Back, the browser's back): the
      // list comes back at once and the conversation slides out still showing its topic (ChatPage's
      // panes), which it lets go once it has gone.
      const leaving =
        !topicID &&
        mobileTopicSplitEnabled() &&
        hasSidebarTopics() &&
        Boolean(normalizeTopicID(selectedTopicID()) || creatingTopic()) &&
        conversationExit !== null;
      if (leaving) syncMobileTopicView({ preferTopics: true });
      const exit = leaving ? conversationExit?.() : null;
      if (!exit) {
        void syncTopicFromRoute().finally(focusComposerOnDesktop);
        return;
      }
      // Unless the user went on meanwhile (another topic, a new chat): that sync is theirs.
      const heldTopic = normalizeTopicID(selectedTopicID());
      const heldCreating = creatingTopic();
      void exit.then(() => {
        if (!viewActive || untracked(routeTopicID) !== topicID || untracked(mobileTopicView) !== "topics") return;
        if (normalizeTopicID(untracked(selectedTopicID)) !== heldTopic || untracked(creatingTopic) !== heldCreating) return;
        void syncTopicFromRoute().finally(focusComposerOnDesktop);
      });
    });
  });

  effect(() => {
    if (showChatPane()) untracked(focusComposerOnDesktop);
  });

  let previousScope: { endpointRef: string; topicID: string } | null = null;
  effect(() => {
    const scope = composerDraftScope();
    composerDropGeneration += 1;
    untracked(() => {
      // Leaving the conversation ends an edit: its text stays behind, the draft comes back first.
      endMessageEdit();
      if (previousScope?.endpointRef) persistComposerDraft(previousScope);
      previousScope = scope;
      restoreComposerDraft(scope);
      restoreComposerFileDraft(scope);
      // A preview of the last draft's attachments does not follow into another draft.
      if (untracked(filePreview).source === "draft") preview.close();
    });
  });

  cleanup(() => {
    // The page goes: the runs under way of the conversation on screen are kept as they are now.
    saveLiveHistory(untracked(historyItemsScope));
    viewActive = false;
    composerPaste.close();
    closeComposerFilePreview();
    // The drafts go with the controller (their picked files back to the host), unless they wait for it.
    untracked(keepDraftsAside);
    releaseDrafts();
    dropComposerDrafts(drafts);
    historyLoadVersion += 1;
    endMessageEdit();
    persistComposerDraft();
    clearPollTimers();
    clearStreamSockets();
    resetRawReveal();
    resetHeartbeatReveal();
    clearTimeout(copiedHistoryTimer);
    detailFocusReturn.dispose();
    previews.dispose();
    receivedFiles.dispose();
  });

  return {
    setConversationExit,
    setConversationEntry,
    // state
    mobileMode,
    chatHistoryItems,
    timelineHistoryItems,
    historyLoadingOlder,
    historyNextCursor,
    historySwitching,
    topics,
    topicsLoading,
    topicsFromLastTime,
    topicsLoadingOlder,
    topicsOlderError,
    topicsNextCursor,
    selectedTopicID,
    creatingTopic,
    taskInput,
    sending,
    err,
    workspaceDir,
    workspaceSource,
    workspaceLoading,
    workspaceSaving,
    workspaceOpening,
    workspaceDownloading,
    workspaceError,
    workspaceSidebarOpen,
    rightPanel,
    detailSheetKey,
    activityDetail,
    activityDetailItem,
    activityDetailContext,
    activityDetailContextOf,
    workbenchDetail,
    activeAgentName,
    workbenchDetailItem,
    pageDialogOpen,
    workspaceSidebarTabID,
    workspaceTreeLoading,
    workspaceTreeError,
    workspaceBrowserOpen,
    pendingWorkspaceDir,
    composerFiles,
    messageEdit,
    composerCommands: composerVisibleCommands,
    composerLLMProfile,
    composerProfileBadge,
    directCoderActive,
    selectedTopicCoder,
    topicCoderMeta,
    topicCoderSaving,
    topicCoderError,
    setSelectedTopicCoderBypass,
    resetSelectedTopicCoderSession,
    startedFromSoloDraft,
    composerSkills,
    composerSkillsLoading,
    composerSkillsError,
    filePreview,
    rawDialogOpen,
    rawDialogJSON,
    topicSidebarView,
    topicDeleteDialogOpen,
    topicDeleting,
    topicDeleteError,
    topicTagsError,
    voice,
    voiceFirst: () => voiceFirst(),
    composerDraftScope,
    talk,
    rowContext,
    // derived
    submitEndpointRef,
    consoleTopicsEnabled,
    chatReadonly,
    readonlyKickerLeft,
    readonlyReason,
    displayAgentName,
    composerUploading,
    composerRunning,
    composerDisabled,
    sendDisabled,
    composerActionLabel,
    composerPlaceholder,
    composerAttachActive,
    composerAddDisabled,
    soloConversation,
    openSoloWorkspaces,
    composerLLMProfileItems,
    composerInputHistory,
    mobileTopicSplitEnabled,
    mobileBarTitle,
    mobileBarAvatar,
    mobileBarCoder,
    mobileShowBack,
    soloMode,
    shareQuestion,
    shareQuestionText,
    answerShareQuestion,
    soloTopic,
    soloConversationShown,
    conversationSlot,
    conversationTurn,
    resetConversationSlot,
    soloThreadsAtRight,
    backToSolo,
    soloOpenTopicID,
    soloDashboardOpen,
    soloDashboardAvailable,
    soloDashboardToggleLabel,
    toggleSoloDashboard,
    soloGroupsDerived,
    chooseSoloGroups,
    openSoloOverview,
    showTopicSidebar,
    showChatPane,
    showChatPlaceholder,
    chatLoadErrorKind,
    chatLoadErrorMessage,
    chatLoadErrorTitle,
    chatLoadErrorFull,
    chatLoadBusy,
    topicsLoadError,
    topicsLoadErrorInSidebar,
    retryChatLoad,
    chatPlaceholderHint,
    deskTitle,
    hasSidebarTopics,
    agentTopics,
    cronTopics,
    cronRunning,
    cronToggleLabel,
    cronToggleTitle,
    topicRows,
    topicSearch,
    topicSearching,
    setTopicSearch,
    topicSearchRevealed,
    selectedTopicIsAgent,
    selectedTopicIsCron,
    todoJob,
    viewTodoJob,
    workspaceTopicID,
    workspaceSidebarAvailable,
    desktopWorkspaceSidebarVisible,
    activityDetailVisible,
    desktopRightPanelVisible,
    mobileWorkspaceSidebarVisible,
    workspaceSidebarToggleLabel,
    workspacePanelTabs,
    canvas,
    canvasVoice,
    topicPluginsOpen,
    topicPluginsAvailable,
    openTopicPlugins,
    closeTopicPlugins: () => topicPluginsOpen.set(false),
    setTopicPlugin,
    canvasSidebarAvailable,
    canvasSidebarOpen,
    desktopCanvasSidebarVisible,
    canvasMaximized,
    desktopCanvasMaximized,
    toggleCanvasMaximized,
    mobileCanvasSidebarVisible,
    canvasToggleLabel,
    toggleCanvas,
    shutCanvasSidebar,
    showCanvasTask,
    workspaceReady,
    workspaceHintText,
    workspaceAttachDisabled,
    workspaceDetachDisabled,
    workspaceDirDisplay,
    workspaceTreeRows,
    workspaceSelectedTreeEntry,
    workspaceBrowserInitialDir,
    workspaceBrowserConfirmDisabled,
    topicDeleteAvailable,
    topicDeleteDisabled,
    topicDeleteDialogText,
    topicDeleteIncognito,
    incognitoShown,
    incognitoButtonShown,
    incognitoButtonLabel,
    toggleIncognito,
    topicRenameAvailable,
    topicRenameDisabled,
    topicRenameRegenerateDisabled,
    topicRename,
    topicRegenerateAvailable,
    topicRegenerateLabel,
    topicRegenerating,
    topicRegenerateError,
    topicRegenerateDisabled,
    topicTagsAvailable,
    topicTagsSaving,
    topicTagSaving,
    selectedTopicOrdinaryTags,
    selectedTopicPinned,
    knownTags,
    topicPropertyRows,
    topicContextProgress,
    // helpers for rows
    topicTitle,
    topicIcon,
    topicTimeLabel,
    topicActivityState,
    topicActivityLabel,
    topicIsActive,
    topicAgentContact,
    topicAgentProfileImage,
    cronTopicModel,
    isCronTopicID,
    isSoloTopicID,
    topicIsWorkThread,
    topicStartedFromSolo,
    toggleTopicGroup,
    // actions
    setTaskInput,
    setComposerHandle: (handle: ComposerHandle) => {
      composer = handle;
    },
    setHistoryList: (list: ListRef, beforeScroll: (() => void) | null = null) => {
      historyList = list;
      beforeHistoryScroll = beforeScroll;
    },
    setHistoryScroll: (distanceFromEnd: number, viewport: number) => {
      historyDistanceFromEnd = distanceFromEnd;
      historyViewport = viewport;
    },
    jumpToLatest,
    stickToBottom,
    setLLMProfile,
    ensureComposerCommandsLoaded,
    ensureComposerSkillsLoaded,
    submitTask,
    sendWorkerMessage,
    sendToMainAgent,
    stopTarget,
    stopTask,
    cancelMessageEdit,
    selectTopic,
    startNewTopic,
    startNewSoloThread,
    focusComposer,
    showTopicsView,
    mobileBack,
    mobileBackTitle,
    overviewOrigin,
    mobileReturnsToSolo,
    leaveConversation,
    openTopicFromSolo,
    soloSourceDetail,
    soloSourceDetailOpen,
    openSoloSource,
    closeSoloSource,
    setTopicSidebarView,
    clickTopicSidebarTitle,
    loadOlderTopics,
    loadOlderHistory,
    openComposerFilePicker,
    uploadComposerFileList,
    composerFileDropEnabled,
    dropOnComposer,
    pasteOnComposer,
    composerPasteHeld,
    pasteQuestions,
    pendingWorkspaceDisplay,
    removePendingWorkspace,
    retryComposerFile,
    removeComposerFile,
    previewComposerFile,
    navigateComposerFilePreview,
    closeComposerFilePreview,
    previewedReceivedFile,
    previewedReceivedFileState,
    downloadPreviewedFile,
    openWorkspaceBrowser,
    closeWorkspaceBrowser,
    attachWorkspace,
    detachWorkspace,
    toggleWorkspaceSidebar,
    closeMobileWorkspaceSidebar,
    openActivityDetail,
    selectActivityDetailKind,
    closeActivityDetail,
    closeEndedProcesses,
    onWorkspaceTabChange,
    selectWorkspaceTreeNode,
    addWorkspaceSelectionToComposer,
    openWorkspaceSelection,
    downloadWorkspaceSelection,
    regenerateTopicName,
    openTopicRename,
    confirmDeleteTopic,
    closeTopicDeleteDialog,
    deleteSelectedTopic,
    saveSelectedTopicTags,
    topicCanDrop,
    dropTopicOnGroup,
    setSelectedTopicPinned,
    openContextInspector,
    closeRawDialog,
  };
}

export type ChatController = ReturnType<typeof createChatController>;
