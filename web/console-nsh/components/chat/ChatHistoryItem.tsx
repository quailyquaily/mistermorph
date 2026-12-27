// One message of the conversation (the Vue console's ChatHistoryItem): a person's message with its
// files, or the agent's reply with what it did on the way (step messages,
// received files, questions, password requests, Agent Link messages), its reply text or the wait
// before it, an approval it asks for, the workers it started, and its status card and copy. A row can also stand for a TODO item's runs that
// found nothing to do, folded into one line (ChatQuietRuns). The plan, progress, reasoning and workers are
// compact entry points only: their details open in the temporary panel beside the conversation.
//
// It is a List row: it is made once per cell and shows whatever item the cell holds now, so every
// value is read from `props.item` in a binding and per-item state lives in ChatRowContext.
import type { JSX, ViewRef } from "nsh";
import {
  Canvas,
  cleanup,
  computed,
  createAnimatedValue,
  createMotion,
  Easing,
  effect,
  Image,
  platform,
  signal,
  Text,
  token,
  untracked,
  View,
  windowSize,
} from "nsh";
import { MOTION_EASE, MOTION_NORMAL, MOTION_SLOW, motionMs } from "../motion/tokens";
import { ICONS } from "../icons";
import { Button, Icon, StatusMark, Tip, TipButton } from "../ui";
import { approvalParameterEntries, pluginInstallApproval, skillInstallApproval } from "../../lib/core/chat-approvals.js";
import { AWAY_RECAP_ROLE } from "../../lib/core/chat-away-recaps.js";
import { agentLinkMessages, insightMessages, planStepMessages, taskWaitingForAnswer } from "../../lib/core/chat-task-history.js";
import { QUIET_RUNS_ROLE } from "../../lib/core/chat-quiet-runs.js";
import { ChatAwayRecapCard } from "./ChatAwayRecapCard";
import {
  activityDetailKey,
  activityDetailWorkerID,
  availableReplyDetailKinds,
  isReplyDetailKind,
  REPLY_DETAIL_KINDS,
  type ActivityDetailRef,
} from "./activityDetail";
import type { ArtifactPreviews } from "./ArtifactPreviewCard";
import { ChatAgentLinkExchange } from "./ChatAgentLinkExchange";
import { ChatNoticeLine } from "./ChatNoticeLine";
import { canvasActionArgs, parseCanvasActionMessage } from "../../lib/pluginCanvas";
import { ChatQuietRuns } from "./ChatQuietRuns";
import { ChatElevationCard, type ElevationAnswer, type ElevationState } from "./ChatElevationCard";
import { ChatQuestionCard, type QuestionAnswer, type QuestionState } from "./ChatQuestionCard";
import { ChatRichContent } from "./ChatRichContent";
import { ChatPluginInstallPreview } from "./ChatPluginInstallPreview";
import { ChatSkillInstallPreview } from "./ChatSkillInstallPreview";
import {
  ChatSkillSuggestionCard,
  type SkillSuggestionAcceptInput,
  type SkillSuggestionDismissInput,
  type SkillSuggestionItem,
  type SkillSuggestionViewState,
} from "./ChatSkillSuggestionCard";
import { ChatSoloSources, type SoloSource } from "./ChatSoloSources";
import {
  ChatSoloThread,
  SOLO_THREAD_SUMMARY_MARKDOWN_CLASSES,
  SOLO_THREAD_TITLE_TEXT_CLASS,
  type SoloRoster,
  type SoloThreadView,
  type TopicAvatar,
} from "./ChatSoloThread";
import { ChatStatusCard } from "./ChatStatusCard";
import { ChatStatusMark } from "./ChatStatusMark";
import { ChatSystemMessage } from "./ChatSystemMessage";
import { ChatWorkerRoster, WorkerProfileImage } from "./ChatWorkerRoster";
import { t } from "./i18n";
import { watchTaskProcesses } from "./taskProcesses";
import { BlinkCursor } from "../motion/BlinkCursor";
import { ReceivedFile, type ReceivedFiles } from "./ReceivedFile";
import { canOpenReceivedFile } from "../../lib/core/received-files.js";
import type { KeyedState } from "./rowState";
import { BUBBLE_CLASS, BUBBLE_EDITING_CLASS, FILES_CLASS, REACTION_CLASS } from "./userBubble";
import { fileIcon, SENT_FILE_PILL_CLASS } from "./filePill";
import { boundsFrame, createPartProbe, type LayoutBounds, type PartFrame, type PartLayoutListener } from "../shared/partProbe";
import { CHECK_CORNER_AT, CHECK_DRAW_MS, CHECK_SIZE, checkAction, checkDash, checkDashOffset, checkStroke } from "./copyCheck";
import { CARD_CORNERS, CONTROL_CORNERS } from "../corners";

export type HistoryItem = Record<string, any> & { id: string; role: string; text: string };

/** Who a reply is from when it is not the agent itself, as the line above it shows: in Solo mode the
 *  avatar at work in the topic, its name and its logo's colourway (avatar-identity.js). */
export interface ReplyAuthor {
  name: string;
  profileImageStyle: string;
  coder?: string;
}

/** What every row of the conversation shares: the page's state by item, and its handlers. */
export interface ChatRowContext {
  endpointRef: () => string;
  /** Who the replies in the conversation are from when it is not the agent itself (an avatar);
   *  null shows no line above them. */
  replyAuthor?: () => ReplyAuthor | null;
  topicID: () => string;
  copiedItemID: () => string;
  /** Counts successful copies, so a copy repeated while the check still shows plays again. */
  copySeq: () => number;
  /** What the temporary detail panel shows (activityDetail.ts), or null. */
  detail: () => ActivityDetailRef | null;
  /** The entry point (`activityDetailKey`) that takes the keyboard focus back now, "" otherwise. */
  focusReturn: () => string;
  autoPreviewItemID: () => string;
  /** Shows a plugin's canvas beside the conversation (a reply's `canvas` block). */
  onOpenCanvas?: (plugin: string) => void;
  previews: ArtifactPreviews;
  receivedFiles: ReceivedFiles;
  questions: KeyedState<QuestionState>;
  elevations: KeyedState<ElevationState>;
  skillSuggestions?: KeyedState<SkillSuggestionViewState>;
  folds: KeyedState<boolean>;
  skillSuggestionsForTask?: (taskID: string) => SkillSuggestionItem[];
  onAcceptSkillSuggestion?: (input: SkillSuggestionAcceptInput) => void;
  onDismissSkillSuggestion?: (input: SkillSuggestionDismissInput) => void;
  onCopy: (item: HistoryItem) => void;
  /** Whether a sent message can be edited now (FT140: an idle topic of the person's own). */
  canEdit: (item: HistoryItem) => boolean;
  /** The row of the message being edited, "" when none. */
  editingItemID: () => string;
  /** Whether a row goes once the edit is sent: every one after the edited message. */
  replacedByEdit: (item: HistoryItem) => boolean;
  onEdit: (item: HistoryItem) => void;
  onPreviewFile: (item: any) => void;
  /** Opens an entry in the detail panel, or closes it when it already shows that entry. */
  onOpenDetail: (detail: ActivityDetailRef) => void;
  onTimeClick: (item: HistoryItem) => void;
  /** Whether a decision on the row's approval is on its way: its buttons wait for the answer. */
  approvalBusy?: (item: HistoryItem) => boolean;
  onApprove: (item: HistoryItem) => void;
  onDeny: (item: HistoryItem) => void;
  onQuestionAnswer: (item: HistoryItem, answer: QuestionAnswer) => void;
  onElevationAnswer: (item: HistoryItem, answer: ElevationAnswer) => void;
  /** Opens a topic: a work thread from its card in Solo, or a topic a reply's chip names (FT186). */
  onOpenTopic: (topicID: string) => void;
  /** Opens the details of a workspace, memory or journal chip under a Solo reply, in a dialog (FT188). */
  onOpenSoloSource?: (source: SoloSource) => void;
  /** Who worked on the task a thread chip stands for, from that task's loaded card; null for none (FT189). */
  soloSourceParticipants?: (source: SoloSource) => SoloRoster | null;
  /** The avatar of a loaded topic, for a thread card recorded before cards kept their thread's; null for none. */
  topicAvatarOf?: (topicID: string) => TopicAvatar | null;
  /** The direct coding CLI backend of a loaded topic, for a thread card recorded before cards kept `coder`; "" for none. */
  topicCoderOf?: (topicID: string) => string;
}

function roleOf(item: HistoryItem | undefined) {
  return String(item?.role || "").trim().toLowerCase();
}

function normalizeTaskStatus(raw: unknown) {
  const value = String(raw || "").trim().toLowerCase();
  return ["queued", "running", "pending", "done", "failed", "canceled"].includes(value) ? value : "queued";
}

function isTerminalStatus(status: string) {
  return status === "done" || status === "failed" || status === "canceled";
}


// Arrivals already played (by id): a row bound again later does not replay its entrance.
const playedArrivals = new Set<string>();

// Where a pointer hovers (desktops, desktop browsers), a message's copy button shows while the
// pointer is over the message; touch screens have no hover, so there it always shows.
const HOVER = platform.desktop;

/** A sent message's bubble: white paper and a hairline edge, its corners 14pt round but the top
 * right, which stays 2pt where the tail was (design/ui-refresh.html §3). It is one frame around the
 * text and the files the message carried (userBubble.ts), so its edge and corners stay whole. A system
 * message's: a dashed box. */
function Bubble(props: { system?: boolean; editing?: boolean; probe?: Record<string, unknown>; children?: JSX.Element }) {
  return (
    <If
      when={!props.system}
      else={
        <View class={`w-full max-w-[612px] self-center ${CARD_CORNERS} border border-dashed border-line-faint px-3.5 pb-[11px] pt-2.5`}>
          {props.children}
        </View>
      }
    >
      <View class={props.editing ? BUBBLE_EDITING_CLASS : BUBBLE_CLASS} testID={props.editing ? "chat-user-bubble.editing" : "chat-user-bubble"} {...props.probe}>
        {props.children}
      </View>
    </If>
  );
}

/** The line above a reply: who it is from, its 16pt logo and its name, quiet. */
function ReplyAuthorLine(props: { author: ReplyAuthor }) {
  return (
    <View class="min-h-5 flex-row items-center gap-1.5 self-start" accessibilityLabel={props.author.name} testID="chat-reply-author">
      <WorkerProfileImage profileImageStyle={props.author.profileImageStyle} coder={props.author.coder} size={16} testID="chat-reply-author-logo" />
      <Text class="text-xs text-(--text-xs) font-medium leading-(--leading-16) text-muted-foreground">{props.author.name}</Text>
    </View>
  );
}

/**
 * Copy, under a message: a quiet 24pt square that shows on hover, and a check once copied. Each
 * successful copy draws the check as a pen would (copyCheck.ts): the short stroke down, then the
 * long one up, every time, including a copy repeated while the check still shows. The check keeps
 * the copy icon's 14pt box and nothing scales, so the bubble never shifts; with reduced motion the
 * whole check shows at once.
 */
const COPY_ICON_TINT = computed(() => token("muted-foreground") as string);
const COPY_CHECK_COLOR = computed(() => String(token("blue")));

function CopyButton(props: { copied: boolean; copySeq: number; label: string; onPress: () => void }) {
  const stroke = checkStroke(CHECK_SIZE);
  const dash = checkDash(stroke);
  const drawn = createAnimatedValue(0);
  const canvasMounted = signal(untracked(() => props.copied));
  cleanup(() => void drawn.stop());
  let seen = untracked(() => props.copySeq);
  effect(() => {
    const seq = props.copySeq;
    const copied = props.copied;
    untracked(() => {
      if (copied && !canvasMounted()) canvasMounted.set(true);
      const action = checkAction(seen, seq, copied, motionMs(1) === 0);
      seen = seq;
      if (action === "show") drawn.set(1);
      if (action !== "draw") return;
      drawn.set(0);
      void drawn.keyframes(
        [
          { offset: 0, value: 0, easing: Easing.bezier(0.45, 0, 0.55, 1) },
          { offset: CHECK_CORNER_AT, value: stroke.corner, easing: Easing.bezier(0.3, 0, 0.2, 1) },
          { offset: 1, value: 1 },
        ],
        { duration: CHECK_DRAW_MS },
      );
    });
  });
  return (
    <TipButton
      onPress={props.onPress}
      accessibilityLabel={props.label}
      tooltip={<Tip text={props.label} />}
      testID="chat-copy"
      class={`size-6 items-center justify-center rounded-(--radius) transition duration-150 hover:bg-press hover:opacity-100 focus:opacity-100 ${
        props.copied ? "opacity-70" : HOVER ? "opacity-0 group-hover:opacity-70" : "opacity-70"
      }`}
    >
      <Image
        src={ICONS.PhCopy}
        accessibilityElementsHidden
        class="overflow-hidden absolute transition duration-150"
        style={{ width: CHECK_SIZE, height: CHECK_SIZE, tintColor: COPY_ICON_TINT(), opacity: props.copied ? 0 : 1 }}
      />
      {/* The check appears at once (its stroke is what moves) and fades when it expires; its test id
          marks it only while it holds. Mounted lazily so idle rows carry no Canvas backing store. */}
      <If when={canvasMounted()}>
        <Canvas
          accessibilityElementsHidden
          testID={props.copied ? "chat-copy-check" : undefined}
          class="absolute"
          style={{
            width: CHECK_SIZE,
            height: CHECK_SIZE,
            opacity: props.copied ? 1 : 0,
            transitionProperty: "opacity",
            transitionDuration: props.copied ? 0 : motionMs(150),
            pointerEvents: "none",
          }}
          draw={(cx) => {
            const [a, b, c] = stroke.points;
            cx.strokeStyle = COPY_CHECK_COLOR();
            cx.lineWidth = stroke.width;
            cx.lineCap = "round";
            cx.lineJoin = "round";
            cx.setLineDash(dash.segments);
            cx.lineDashOffset = drawn.interpolate({ inputRange: [0, 1], outputRange: [checkDashOffset(stroke, 0), checkDashOffset(stroke, 1)] });
            cx.beginPath();
            cx.moveTo(a[0], a[1]);
            cx.lineTo(b[0], b[1]);
            cx.lineTo(c[0], c[1]);
            cx.stroke();
          }}
        />
      </If>
    </TipButton>
  );
}

/**
 * Edit, under a sent message just before Copy (FT140): the same quiet 24pt square, a pencil. It puts
 * the message in the composer to change and send again; while that message is being edited it
 * stays shown and selected.
 */
function EditButton(props: { editing: boolean; label: string; onPress: () => void }) {
  return (
    <TipButton
      onPress={props.onPress}
      selected={props.editing}
      accessibilityLabel={props.label}
      tooltip={<Tip text={props.label} />}
      testID={props.editing ? "chat-edit.editing" : "chat-edit"}
      class={`size-6 items-center justify-center rounded-(--radius) transition duration-150 hover:bg-press hover:opacity-100 focus:opacity-100 ${
        props.editing ? "bg-press opacity-100" : HOVER ? "opacity-0 group-hover:opacity-70" : "opacity-70"
      }`}
    >
      <Image class="overflow-hidden"
        src={ICONS.PhPencilSimple}
        accessibilityElementsHidden
        style={{ width: CHECK_SIZE, height: CHECK_SIZE, tintColor: token(props.editing ? "blue" : "muted-foreground") as string }}
      />
    </TipButton>
  );
}

/** Under the open question, while the run waits for its answer: the orange mark of a task waiting
 *  for the person and the words, mono 11 caps like the card's labels, in the place of the word the
 *  reply shows while it works. */
function WaitingForAnswer() {
  return (
    <View class="min-h-5 flex-row items-center gap-2" role="text" accessibilityLabel={t("chat_question_waiting")} testID="chat-waiting-answer">
      <StatusMark state="pending" size={7} />
      <Text class="font-mono text-(--text-11) leading-(--leading-16) uppercase tracking-[0.04em] text-muted-foreground">{t("chat_question_waiting")}</Text>
    </View>
  );
}

export function ChatHistoryItem(props: {
  item: HistoryItem;
  ctx: ChatRowContext;
  arriving?: (id: string) => boolean;
  /** The row's view, once (ChatHistoryList's `onRowRef`). */
  rowRef?: (ref: ViewRef) => void;
  /** The row was laid out in another frame (ChatHistoryList's jump button measures then). */
  onRowLayout?: () => void;
  /** Tests: where a sent message's parts lie (`bubble`, `text`, `files`, `file-<n>`). */
  onPartLayout?: PartLayoutListener;
}) {
  const item = () => props.item;
  const ctx = props.ctx;
  // A message that just joined the thread: a sent one rises from the composer (14pt), a reply
  // settles in place (4pt), fading in over the slow motion token. The cell is recycled, so the
  // motion plays once per arriving item and is put back at rest when the cell shows another one.
  const arrival = createMotion();
  let shownID = "";
  effect(() => {
    const id = String(item()?.id ?? "");
    const user = roleOf(item()) === "user";
    untracked(() => {
      if (id === shownID) return;
      shownID = id;
      if (props.arriving?.(id) && !playedArrivals.has(id)) {
        playedArrivals.add(id);
        void arrival.play({ duration: MOTION_SLOW, easing: MOTION_EASE, keyframes: { opacity: [0, 1], translateY: [user ? 14 : 4, 0] } });
      } else {
        arrival.reset();
      }
    });
  });
  const parts = createPartProbe(() => props.onPartLayout);
  let filesNode: ViewRef | undefined;
  const fileFrames = new Map<number, PartFrame>();
  const role = () => roleOf(item());
  const isAgent = () => role() === "agent";
  const awayRecap = () => role() === AWAY_RECAP_ROLE;
  const quietRuns = () => role() === QUIET_RUNS_ROLE;
  const contextCompact = () => String(item()?.presentation || "").trim().toLowerCase() === "context-compact";
  const status = () => normalizeTaskStatus(item()?.status);

  const stepMessages = () => (isAgent() ? [...insightMessages(item()?.insights), ...planStepMessages(item()?.plan)] : []);
  const questions = (): any[] => (isAgent() && Array.isArray(item()?.questions) ? item().questions : []);
  const elevations = (): any[] => (isAgent() && Array.isArray(item()?.elevations) ? item().elevations : []);
  // The run waits for the person's answer to its question (ask_user): it says so, not that it works.
  const waitingForAnswer = () => isAgent() && taskWaitingForAnswer(item());
  const questionOpen = () =>
    waitingForAnswer() ||
    questions().some((question) => question.status === "open") ||
    elevations().some((elevation) => elevation.status === "open");
  const activityEntries = (): any[] => {
    const activity = item()?.activity;
    const entries = Array.isArray(activity?.history) ? activity.history.filter(Boolean) : [];
    if (activity?.current && !entries.some((entry: any) => entry.id === activity.current.id)) return [...entries, activity.current];
    return entries;
  };
  const agentLink = () => (isAgent() ? agentLinkMessages({ history: activityEntries() }) : []);
  const retryNotices = () => (isAgent() ? activityEntries().filter((entry) => entry.kind === "retry") : []);
  const userFiles = (): any[] => (role() === "user" && Array.isArray(item()?.files) ? item().files : []);
  // The bubble's text block: always, but for a message of files alone.
  // A canvas action's task (lib/pluginCanvas.ts): its message is drawn as the action it is.
  const canvasAction = () => (role() === "user" ? parseCanvasActionMessage(item()?.text) : null);
  const textBlockVisible = () => String(item()?.text ?? "") !== "" || userFiles().length === 0;

  const approvalStatus = () => {
    const value = String(item()?.approval?.status || "").trim().toLowerCase();
    return value === "denied" || value === "expired" ? value : "pending";
  };
  const approvalVisible = () => isAgent() && String(item()?.approval?.approvalRequestID || "").trim() !== "";
  const approvalPending = () => approvalStatus() === "pending";
  const approvalMessage = () => String(item()?.approval?.message || item()?.text || "").trim();
  const approvalToolName = () => String(item()?.approval?.toolName || "").trim();
  const approvalReasons = (): string[] => (Array.isArray(item()?.approval?.reasons) ? item().approval.reasons : []);
  const approvalInputUpdatedBy = (): string[] => {
    const raw = item()?.approval?.inputUpdatedBy ?? item()?.approval?.input_updated_by;
    return Array.isArray(raw) ? raw.map((entry: unknown) => String(entry || "").trim()).filter(Boolean) : [];
  };
  const skillInstall = () => skillInstallApproval(item()?.approval);
  const pluginInstall = () => pluginInstallApproval(item()?.approval);
  // An install's card shows its preview in place of the call's reasons and parameters.
  const installPreview = () => skillInstall() || pluginInstall();
  const approvalParams = () => (installPreview() ? [] : approvalParameterEntries(item()?.approval?.toolParams));
  const approvalBusy = () => ctx.approvalBusy?.(item()) ?? false;
  const approveDisabled = () => approvalBusy() || Boolean(installPreview() && !installPreview()?.canApprove);
  const approvalMessageVisible = () =>
    approvalPending() && approvalMessage() !== "" && approvalReasons().length === 0 && approvalParams().length === 0;
  const approvalHeading = () => (approvalPending() ? t("chat_approval_title") : String(item()?.text || approvalMessage()).trim());

  // Solo (FT186): a work thread's card or summary stands in for the reply's text, and a reply's
  // chips say what its run used.
  // A card recorded before cards kept their thread's avatar takes it from the thread's topic.
  const soloThread = (): SoloThreadView | null => {
    const thread = isAgent() ? (item()?.soloThread as SoloThreadView | null) : null;
    if (!thread) return null;
    const avatar = thread.avatar ?? ctx.topicAvatarOf?.(thread.topicID) ?? null;
    const coder = thread.coder || ctx.topicCoderOf?.(thread.topicID) || "";
    if (avatar === (thread.avatar ?? null) && coder === (thread.coder ?? "")) return thread;
    return { ...thread, ...(avatar ? { avatar } : {}), ...(coder ? { coder } : {}) };
  };
  const sources = (): SoloSource[] => (isAgent() && Array.isArray(item()?.sources) ? item().sources : []);
  const bubbleVisible = () => !approvalVisible() && !soloThread() && String(item()?.text || "") !== "";
  // A reply on its way with nothing to show yet: a blinking cursor stands in for its text.
  const awaitingReply = () => isAgent() && item()?.awaiting === true && !questionOpen() && !isTerminalStatus(status());
  const copyAvailable = () =>
    !contextCompact() &&
    !approvalVisible() &&
    !soloThread() &&
    (isAgent() || role() === "user") &&
    String(item()?.text || "").trim() !== "" &&
    !awaitingReply() &&
    !(questionOpen() && item()?.awaiting === true);
  const streaming = () => isAgent() && String(item()?.taskId || "").trim() !== "" && !isTerminalStatus(status());
  // A reply's task processes (taskProcesses.ts): its Processes column shows only while one runs,
  // also after the task has finished (a server it kept running, what a command left behind).
  const processes = watchTaskProcesses(
    () => String(item()?.endpointRef || ctx.endpointRef() || ""),
    () => (isAgent() ? String(item()?.taskId || "") : ""),
    { fast: () => streaming() },
  );
  const processesLive = () => processes().live;
  const statusIsDuration = () => item()?.durationVisible === true && String(item()?.durationText || "").trim() !== "";
  const statusText = () => String(statusIsDuration() ? item()?.durationText : item()?.timeText || "").trim();
  const statusLabel = () => (statusIsDuration() ? t("chat_task_duration_thought", { duration: statusText() }) : statusText());
  const statusInteractive = () => isAgent() && String(item()?.durationText || item()?.rawJSON || "").trim() !== "";
  // This reply's entry the detail panel shows, and the one that takes the focus back as it closes.
  const shownDetail = () => {
    const detail = ctx.detail();
    return detail && detail.itemID === item()?.id ? detail : null;
  };
  const detailsSelected = () => shownDetail() !== null && isReplyDetailKind(shownDetail()?.kind);
  const selectedWorker = () => (shownDetail()?.kind === "worker" ? String(shownDetail()?.workerID || "") : "");
  const focusEntry = (kind: string, workerID = "") => {
    const key = ctx.focusReturn();
    return key !== "" && key === activityDetailKey({ itemID: item()?.id, kind: kind as ActivityDetailRef["kind"], workerID });
  };
  const focusDetails = () => REPLY_DETAIL_KINDS.some((kind) => focusEntry(kind));
  const focusWorker = () => activityDetailWorkerID(ctx.focusReturn(), item()?.id);
  const openDetail = (kind: ActivityDetailRef["kind"], workerID?: string) =>
    ctx.onOpenDetail({ itemID: item()?.id, taskID: String(item()?.taskId || "").trim() || undefined, kind, workerID });
  const detailKinds = () => availableReplyDetailKinds(item(), { processesLive: processesLive() });
  const autoPreview = () => item()?.id !== "" && item()?.id === ctx.autoPreviewItemID();
  const copied = () => item()?.id !== "" && item()?.id === ctx.copiedItemID();
  const editingThis = () => item()?.id !== "" && item()?.id === ctx.editingItemID();
  const editAvailable = () => role() === "user" && (editingThis() || ctx.canEdit(item()));
  // A row the edit replaces once sent fades, so what goes is plain before Send.
  const replaced = () => ctx.replacedByEdit(item());

  // The message's time, or for a reply the time it took (ChatStatusMark), alone or first on the
  // reply's summary line.
  const statusMark = (onSummaryLine = false) => (
    <If when={statusText()}>
      <ChatStatusMark
        text={statusText()}
        label={statusLabel()}
        duration={statusIsDuration()}
        onPress={statusInteractive() ? () => ctx.onTimeClick(item()) : undefined}
        placement={onSummaryLine ? "summary" : isAgent() ? "reply" : "sent"}
      />
    </If>
  );

  function previewUserFile(file: any) {
    const endpointRef = String(item()?.endpointRef || "").trim();
    const topicID = String(item()?.topicID || "").trim();
    const previewItems = userFiles().map((entry) => ({ ...entry, endpointRef, topicID, status: "ready" }));
    const index = Math.max(0, previewItems.findIndex((entry) => String(entry?.id || "") === String(file?.id || "")));
    ctx.onPreviewFile({ ...previewItems[index], previewItems });
  }

  /** Opens the file preview on a file the agent sent, among this reply's files that preview. */
  function previewReceivedFile(file: any) {
    const taskID = String(item()?.taskId || "").trim();
    const topicID = String(item()?.topicID || ctx.topicID() || "").trim();
    const files = (Array.isArray(item()?.attachments) ? item().attachments : []).filter(canOpenReceivedFile);
    const previewItems = files.map((entry: any) => ({ ...entry, received: true, taskID, topicID, status: "ready" }));
    const index = previewItems.findIndex((entry: any) => String(entry?.id || "") === String(file?.id || ""));
    if (!taskID || !topicID || index < 0) return;
    ctx.onPreviewFile({ ...previewItems[index], previewItems });
  }

  // A reply whose awaiting cursor just gave way to its first streamed words eases into place on
  // the compositor (`opacity` + a subtle 3pt settle), without animating history loads or switches.
  const replyReveal = createMotion();
  let revealID = "";
  let revealWasAwaiting = false;
  effect(() => {
    const id = String(item()?.id ?? "");
    const awaiting = awaitingReply();
    const visible = bubbleVisible() && !awaiting && !(questionOpen() && item()?.awaiting);
    untracked(() => {
      if (id !== revealID) {
        revealID = id;
        revealWasAwaiting = awaiting;
        replyReveal.reset();
        return;
      }
      if (revealWasAwaiting && visible) {
        revealWasAwaiting = false;
        void replyReveal.play({
          duration: MOTION_NORMAL,
          easing: MOTION_EASE,
          keyframes: { opacity: [0, 1], translateY: [3, 0] },
        });
      } else if (awaiting) {
        revealWasAwaiting = true;
        replyReveal.reset();
      }
    });
  });

  const author = () => ctx.replyAuthor?.() ?? null;
  const statusCardShown = () => detailKinds().length > 0;
  const agentBody = () => (
    <View class="max-w-[736px] gap-[7px]">
      <If when={author()?.name}>
        <ReplyAuthorLine author={author()!} />
      </If>
      <Each of={stepMessages()} key={(message) => message.key}>
        {(message) => (
          <ChatRichContent
            source={message().text}
            ownerKey={`${item()?.id}:${message().key}`}
            endpointRef={ctx.endpointRef()}
            fallbackTopicID={ctx.topicID()}
            previews={ctx.previews}
          />
        )}
      </Each>
      <Each of={(Array.isArray(item()?.attachments) ? item().attachments : []) as any[]} key={(file) => file.id}>
        {(file) => (
          <ReceivedFile
            file={file()}
            taskID={item()?.taskId}
            topicID={item()?.topicID || ctx.topicID()}
            files={ctx.receivedFiles}
            downloadLabel={t("chat_workspace_action_download")}
            errorLabel={t("artifact_preview_error")}
            onPreview={previewReceivedFile}
          />
        )}
      </Each>
      <Each of={questions()} key={(question) => question.id}>
        {(question) => (
          <ChatQuestionCard
            question={question()}
            live={streaming()}
            states={ctx.questions}
            onAnswer={(answer) => ctx.onQuestionAnswer(item(), answer)}
          />
        )}
      </Each>
      <If when={waitingForAnswer()}>
        <WaitingForAnswer />
      </If>
      <Each of={elevations()} key={(elevation) => elevation.id}>
        {(elevation) => (
          <ChatElevationCard
            elevation={elevation()}
            taskID={item()?.taskId}
            live={streaming()}
            states={ctx.elevations}
            onAnswer={(answer) => ctx.onElevationAnswer(item(), answer)}
          />
        )}
      </Each>
      <ChatAgentLinkExchange
        itemID={item()?.id}
        messages={agentLink()}
        endpointRef={ctx.endpointRef()}
        topicID={ctx.topicID()}
        folded={ctx.folds}
        previews={ctx.previews}
      />
      <If when={soloThread()}>
        {(thread) => (
          <ChatSoloThread thread={thread()} onOpen={() => ctx.onOpenTopic(thread().topicID)}>
            <If when={thread().kind === "summary" && thread().summary}>
              <ChatRichContent
                source={thread().summary}
                ownerKey={`${item()?.id}:solo-summary`}
                endpointRef={ctx.endpointRef()}
                fallbackTopicID={thread().topicID}
                previews={ctx.previews}
                markdownTextClass={SOLO_THREAD_TITLE_TEXT_CLASS}
                markdownClasses={SOLO_THREAD_SUMMARY_MARKDOWN_CLASSES}
                inPressable
              />
            </If>
          </ChatSoloThread>
        )}
      </If>
      <If when={bubbleVisible() && awaitingReply()}>
        <BlinkCursor label={item()?.text} testID="chat-awaiting" />
      </If>
      <If when={bubbleVisible() && !awaitingReply() && !(questionOpen() && item()?.awaiting)}>
        <View style={replyReveal.style}>
          <ChatRichContent
            source={String(item()?.text ?? "")}
            ownerKey={`${item()?.id}:reply`}
            endpointRef={ctx.endpointRef()}
            fallbackTopicID={ctx.topicID()}
            autoPreview={autoPreview()}
            streaming={streaming()}
            previews={ctx.previews}
            onOpenCanvas={ctx.onOpenCanvas}
            class={status() === "failed" ? "opacity-90" : ""}
          />
        </View>
      </If>
      <If when={sources().length && isTerminalStatus(status())}>
        <ChatSoloSources
          sources={sources()}
          onOpen={(topicID) => ctx.onOpenTopic(topicID)}
          onDetails={ctx.onOpenSoloSource}
          participants={ctx.soloSourceParticipants}
        />
      </If>
      <If when={approvalVisible()}>
        <View
          class={`gap-2 ${CARD_CORNERS} border bg-card p-3 ${approvalPending() ? "border-warn" : "border-line-faint"}`}
          accessibilityLabel={approvalHeading()}
          testID="chat-approval"
        >
          <View class="flex-row items-center gap-2">
            <Icon name="PhShieldCheck" size={16} color={approvalPending() ? "warn-dark" : "muted-foreground"} />
            <Text class="flex-1 text-sm text-(--text-sm) font-medium text-foreground">{approvalHeading()}</Text>
            <If when={approvalToolName()}>
              <Text class="rounded-(--radius) bg-muted px-1.5 font-mono text-xs text-(--text-xs) text-subtle">{approvalToolName()}</Text>
            </If>
          </View>
          <If when={approvalMessageVisible()}>
            <Text class="text-sm text-(--text-sm) text-subtle">{approvalMessage()}</Text>
          </If>
          <If when={skillInstall()}>
            {(preview) => <ChatSkillInstallPreview preview={preview()} foldKey={`${item()?.id}:skill`} folds={ctx.folds} />}
          </If>
          <If when={pluginInstall()}>{(preview) => <ChatPluginInstallPreview preview={preview()} endpointRef={ctx.endpointRef()} />}</If>
          <If when={approvalReasons().length && !installPreview()}>
            <View class="gap-1">
              <Each of={approvalReasons()} key={(reason, index) => `${reason}:${index}`}>
                {(reason) => <Text class="text-sm text-(--text-sm) text-foreground">• {reason()}</Text>}
              </Each>
            </View>
          </If>
          <If when={approvalInputUpdatedBy().length > 0}>
            <Text class="font-mono text-xs text-(--text-xs) text-subtle" testID="chat-approval-input-updated-by">
              {t("chat_approval_input_updated_by", { plugins: approvalInputUpdatedBy().join(", ") })}
            </Text>
          </If>
          <If when={approvalParams().length}>
            <View class="gap-1.5">
              <Each of={approvalParams()} key={(param) => param.name}>
                {(param) => (
                  <View class={param().command || param().multiline ? "gap-1" : "flex-row gap-2"}>
                    <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">{param().name}</Text>
                    <View selectable class={param().command || param().multiline ? `${CONTROL_CORNERS} bg-paper p-2` : "flex-1"}>
                      <Text class="font-mono text-xs text-(--text-xs) text-foreground">{param().value}</Text>
                    </View>
                  </View>
                )}
              </Each>
            </View>
          </If>
          <If when={item()?.approvalError}>
            <View role="alert" class="flex-row items-center gap-1.5">
              <Icon name="PhInfo" size={14} color="danger" />
              <Text class="flex-1 text-xs text-(--text-xs) text-danger">{String(item()?.approvalError ?? "")}</Text>
            </View>
          </If>
          <If when={approvalPending()}>
            <View class="flex-row justify-end gap-2">
              <Button variant="plain" size="xs" label={t("chat_approval_deny")} disabled={approvalBusy()} onPress={() => ctx.onDeny(item())} />
              <Button variant="primary" size="xs" label={t("chat_approval_approve")} disabled={approveDisabled()} onPress={() => ctx.onApprove(item())} />
            </View>
          </If>
        </View>
      </If>
      {/* The workers the reply started, under all it said and above its status row. */}
      <If when={item()?.activity?.workers?.length}>
        <ChatWorkerRoster
          itemID={item()?.id}
          activity={item()?.activity}
          status={item()?.status}
          selectedID={selectedWorker()}
          focusID={focusWorker()}
          onSelect={(workerID) => openDetail("worker", workerID)}
        />
      </If>
      {/* Under the reply: how it went (the time it took, and DETAILS when it has progress,
          reasoning, live processes or a plan to open in the workbench), and Copy after it. */}
      <If when={statusCardShown() || statusText() || copyAvailable()}>
        <View class="flex-row items-center gap-2" testID="chat-reply-footer">
          <If when={statusCardShown()} else={statusMark(true)}>
            <ChatStatusCard
              selected={detailsSelected()}
              focus={focusDetails()}
              onOpen={() => {
                const first = detailKinds()[0];
                if (first) openDetail(first);
              }}
              summaryPrefix={statusMark(true)}
            />
          </If>
          <If when={copyAvailable()}>
            <CopyButton copied={copied()} copySeq={ctx.copySeq()} label={t("action_copy")} onPress={() => ctx.onCopy(item())} />
          </If>
        </View>
      </If>
      <If when={status() === "done" && ctx.skillSuggestions && (ctx.skillSuggestionsForTask?.(String(item()?.taskId ?? ""))?.length ?? 0) > 0}>
        <Each of={ctx.skillSuggestionsForTask?.(String(item()?.taskId ?? "")) ?? []} key={(suggestion) => suggestion.id}>
          {(suggestion) => (
            <ChatSkillSuggestionCard
              suggestion={suggestion()}
              states={ctx.skillSuggestions!}
              onAccept={(input) => ctx.onAcceptSkillSuggestion?.(input)}
              onDismiss={(input) => ctx.onDismissSkillSuggestion?.(input)}
            />
          )}
        </Each>
      </If>
    </View>
  );

  // A sent message (the Vue console's `.chat-history-user`): its time above the bubble at the
  // right, the bubble with its tail around its text and the files it carried, and copy.
  const messageBody = () => (
    <View class={`gap-[7px] ${role() === "system" ? "items-center" : "items-end pr-2"}`}>
      <View class={role() === "system" ? "w-full" : "relative max-w-full"}>
        <Bubble system={role() === "system"} editing={editingThis()} probe={parts.probe(() => "bubble")}>
          {/* A message of files alone has no text block: no blank slab above them. */}
          <If when={textBlockVisible()}>
            <If
              when={canvasAction()}
              else={
                <View selectable class={role() === "system" ? "" : "px-3.5 pb-[11px] pt-2.5"} testID="chat-message-text" {...parts.probe(() => "text")}>
                  <Text class="text-base text-(--text-base) leading-(--leading-28-5) text-foreground">{String(item()?.text ?? "")}</Text>
                </View>
              }
            >
              {/* A canvas's action, not typed by the person: laid out as a call is in the
                  workbench (its name, then a row per parameter, the keys in a column), in the
                  bubble's own light colours and small type. */}
              {(sent) => (
                <View selectable class="gap-1 px-3.5 py-2.5" testID="chat-canvas-action" {...parts.probe(() => "text")}>
                  <View class="flex-row items-center gap-1.5">
                    <Icon name="PhPuzzlePiece" size={13} color="muted-foreground" />
                    <Text class="min-w-0 shrink font-mono text-xs text-(--text-xs) font-medium leading-(--leading-18) text-foreground">
                      {`${sent().plugin} · ${sent().action}`}
                    </Text>
                  </View>
                  <If when={canvasActionArgs(sent().args).length}>
                    {/* Under the title's text: past the 13pt icon and its 6pt gap. */}
                    <View class="gap-0.5 pl-[19px]">
                      <Each of={canvasActionArgs(sent().args)} key={(arg) => arg.name}>
                        {(arg) => (
                          <View class="flex-row items-start gap-2" testID="chat-canvas-action-arg">
                            <Text class="w-(--col-64) shrink-0 font-mono text-(--text-11) leading-(--leading-18) text-muted-foreground line-clamp-1">{arg().name}</Text>
                            <Text class="min-w-0 flex-1 font-mono text-(--text-11) leading-(--leading-18) text-subtle line-clamp-6">{arg().value}</Text>
                          </View>
                        )}
                      </Each>
                    </View>
                  </If>
                </View>
              )}
            </If>
          </If>
          <If when={userFiles().length}>
            <View
              class={FILES_CLASS}
              testID="chat-user-files"
              ref={(node: ViewRef) => {
                // A new block (the cell shows another message): the old rows' frames go.
                filesNode = node;
                fileFrames.clear();
              }}
              onLayout={() => {
                parts.report("files", filesNode);
                for (const [index, frame] of fileFrames) parts.report(`file-${index}`, filesNode, () => frame);
              }}
            >
              <Each of={userFiles()} key={(file) => file.id}>
                {(file) => (
                  <TipButton
                    onPress={() => previewUserFile(file())}
                    accessibilityLabel={`${t("chat_composer_file_preview")}: ${file().name}`}
                    tooltip={<Tip text={`${t("chat_composer_file_preview")}: ${file().name}`} />}
                    testID="chat-user-file"
                    onLayout={(event: LayoutBounds) => {
                      if (!props.onPartLayout) return;
                      const index = userFiles().indexOf(file());
                      fileFrames.set(index, boundsFrame(event));
                      parts.report(`file-${index}`, filesNode, () => fileFrames.get(index));
                    }}
                    class={SENT_FILE_PILL_CLASS}
                  >
                    <Icon name={fileIcon(file().name)} size={13} color="muted-foreground" />
                    {/* The name with its extension says the type: no type label at the right. */}
                    <Text class="min-w-0 flex-1 font-mono text-xs text-(--text-xs) text-subtle line-clamp-1 group-hover/file:text-blue">{file().name}</Text>
                  </TipButton>
                )}
              </Each>
            </View>
          </If>
        </Bubble>
        {/* The agent's reaction to the message: a plain emoji hung on the bubble's bottom left
            corner, half over it. It is out of the flow (absolute on the bubble's own box), so
            neither the bubble nor the row under it moves when one comes, and it hangs 6pt below
            the bubble, short of that row 7pt down. */}
        <If when={role() === "user" && item()?.reaction}>
          <View class={REACTION_CLASS} style={{ pointerEvents: "none" }} testID="chat-message-reaction" {...parts.probe(() => "reaction")}>
            <Text class="text-base text-(--text-base) leading-(--leading-20)" accessibilityLabel="Agent reaction">
              {String(item()?.reaction ?? "")}
            </Text>
          </View>
        </If>
      </View>
      {/* Its time, then Edit and Copy, at the bubble's right edge (FT140). */}
      <If when={statusText() || copyAvailable() || editAvailable()}>
        <View class="flex-row items-center gap-1" testID="chat-message-actions" {...parts.probe(() => "actions")}>
          <If when={statusText()}>
            <View class="mr-1" {...parts.probe(() => "time")}>
              {statusMark(true)}
            </View>
          </If>
          <If when={editAvailable()}>
            <EditButton editing={editingThis()} label={t("chat_message_edit")} onPress={() => ctx.onEdit(item())} />
          </If>
          <If when={copyAvailable()}>
            <CopyButton copied={copied()} copySeq={ctx.copySeq()} label={t("action_copy")} onPress={() => ctx.onCopy(item())} />
          </If>
        </View>
      </If>
    </View>
  );

  // The room a sent message leaves on its left, and a reply on its right (the Vue console's
  // clamp(48px, 10vw, 144px) and clamp(10px, 2vw, 36px)).
  const sideRoom = computed(() => {
    const width = windowSize().width;
    return isAgent() ? Math.min(36, Math.max(10, width * 0.02)) : Math.min(144, Math.max(48, width * 0.1));
  });

  return (
    <View
      class="group w-full max-w-[832px] gap-[7px] self-center transition-opacity duration-150"
      style={{
        ...arrival.style,
        paddingLeft: role() === "user" ? sideRoom() : 0,
        paddingRight: isAgent() ? sideRoom() : 0,
        ...(replaced() ? { opacity: 0.45 } : {}),
      }}
      accessibilityHint={replaced() ? t("chat_message_edit_dropped") : undefined}
      testID={replaced() ? `chat-item-${role() || "system"}.replaced` : `chat-item-${role() || "system"}`}
      ref={(ref: ViewRef) => props.rowRef?.(ref)}
      onLayout={props.onRowLayout ? () => props.onRowLayout?.() : undefined}
    >
      <If when={retryNotices().length}>
        <View class="gap-1.5" accessibilityLabel="Retry updates">
          <Each of={retryNotices()} key={(notice) => notice.id}>
            {(notice) => <ChatSystemMessage text={notice().summary} at={notice().at} />}
          </Each>
        </View>
      </If>
      <If
        when={awayRecap()}
        else={
          <If
            when={quietRuns()}
            else={
              <If
                when={contextCompact()}
                else={<If when={isAgent()} else={messageBody()}>{agentBody()}</If>}
              >
                <ChatNoticeLine
                  state={status() === "failed" ? "error" : isTerminalStatus(status()) ? "on" : "running"}
                  text={String(item()?.text ?? "")}
                  caret="detail"
                  open={detailsSelected()}
                  focus={focusDetails()}
                  onPress={String(item()?.contextCheckpoint ?? "").trim() !== "" ? () => openDetail("compaction") : undefined}
                  testID="chat-context-notice"
                />
              </If>
            }
          >
            <ChatQuietRuns
              group={item()}
              folds={ctx.folds}
              renderMessage={(message) => <ChatHistoryItem item={message() as HistoryItem} ctx={ctx} />}
            />
          </If>
        }
      >
        <ChatAwayRecapCard item={item()} />
      </If>
    </View>
  );
}
