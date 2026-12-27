// The temporary detail panel: a reply's progress, reasoning, processes or plan (switched via
// single-row header tabs when 2+ sections exist), or one of its workers' output, opened from the
// reply's compact entry points (ChatStatusCard's DETAILS trigger, ChatWorkerRoster's chips)
// instead of unfolding inside the conversation. On wide windows it is in the frame's workbench,
// docked under the window (components/frame/Workbench.tsx), and the topic and workspace panel stays;
// on phones the same sheet slides up from the bottom.
//
// A plan, progress, reasoning and a worker's output are drawn on one dark terminal (ChatTerminal);
// reasoning as plain mono text, as written (no markdown). Processes are there only while one runs:
// once the last has gone, the page falls back to the first remaining tab (or closes the panel if
// Processes was the sole tab).
//
// It reads the reply from the live history by id (activityDetail.ts), so a plan, progress,
// reasoning or output still streaming keeps growing here; its scroller follows the end of what
// grows at the end (progress, output, reasoning being written) unless the reader scrolled up.
//
// Its head is a single 46pt bar: for reply details, its status mark and dynamic header tabs
// (or clean title when only 1 section exists); for a worker, its avatar and name (plus context
// line for non-coder subagents) and close. Escape closes it, and on phones Android's Back does.
//
// A running subagent's panel has a message field at its foot (WorkerMessageComposer): what is sent
// there goes to that worker alone, and its record shows it queued, then applied. A running coder's
// foot says why it has none; a finished worker's panel has no foot.
import { effect, Image, Text, View } from "nsh";
import { bindPaneEscape, Icon, StatusMark, Tabs, Tip, TipButton, type TabItem } from "../../components/ui";
import { CHROME_BAR_HEIGHT } from "../../components/frame/metrics";
import { ICONS } from "../../components/icons";
import {
  activityDetailKey,
  availableReplyDetailKinds,
  isReplyDetailKind,
  replyActivityEntries,
  type ActivityDetailRef,
  type ReplyDetailKind,
} from "../../components/chat/activityDetail";
import type { ArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import type { HistoryItem } from "../../components/chat/ChatHistoryItem";
import { ChatActivityEntries, ChatPlanSteps, planProgress } from "../../components/chat/ChatStatusCard";
import { ChatCompactionDetail, compactionFigure } from "../../components/chat/ChatCompactionDetail";
import { ChatTerminal, TERMINAL_BG, TERMINAL_FG, TERMINAL_MUTED, TERMINAL_NOTE } from "../../components/chat/ChatTerminal";
import { ChatWorkerOutput, replyWorkers, WorkerProfileImage } from "../../components/chat/ChatWorkerRoster";
import { ChatProcessTree } from "../../components/chat/ChatProcessTree";
import { watchTaskProcesses } from "../../components/chat/taskProcesses";
import { OverflowWraps } from "../../components/chat/OverflowLine";
import { t } from "../../components/chat/i18n";
import { PinnedScroll } from "../../components/chat/PinnedScroll";
import { taskWaitingForAnswer } from "../../lib/core/chat-task-history.js";
import { workerAsk, workerMessageList, workerMessageMode } from "../../lib/core/chat-workers.js";
import {
  pendingWorkerMessages,
  settlePendingWorkerMessages,
  WorkerMessageComposer,
  workerMessageKey,
  WorkerMessageUnavailable,
  type ParentSend,
  type WorkerSend,
} from "../../components/chat/WorkerMessageComposer";
import type { PartLayoutListener } from "../../components/shared/partProbe";

function taskStatus(item: HistoryItem | null) {
  const value = String(item?.status || "").trim().toLowerCase();
  return ["queued", "running", "pending", "done", "failed", "canceled"].includes(value) ? value : "queued";
}

function terminal(status: string) {
  return status === "done" || status === "failed" || status === "canceled";
}

/**
 * The panel's close: a 38pt square at the head's end (32pt on phones); in the workbench a 30pt
 * square (32pt on phones) in its top right corner, as far from the top as from the right.
 */
const CORNER = 8;
const cornerClose = (phone?: boolean) => (phone ? 32 : 30);
function CloseButton(props: { phone?: boolean; dark?: boolean; onPress: () => void }) {
  return (
    <TipButton
      accessibilityLabel={t("action_close")}
      tooltip={<Tip text={t("action_close")} />}
      onPress={props.onPress}
      testID="chat-detail-close"
      class={`${props.phone ? "size-8" : props.dark ? "size-[30px]" : "size-[38px]"} items-center justify-center rounded-full ${props.dark ? "bg-white/8 hover:bg-white/16" : "hover:bg-hover-soft"} transition-colors duration-[180ms]`}
    >
      {/* On the dark panel the terminal's light ink (no theme token is light on it). */}
      <If when={props.dark} else={<Icon name="PhX" size={props.phone ? 16 : 14} color="subtle" />}>
        <Image class="overflow-hidden"
          src={ICONS.PhX}
          accessibilityElementsHidden
          style={{ width: props.phone ? 16 : 14, height: props.phone ? 16 : 14, tintColor: "#e8eef5d1" }}
        />
      </If>
    </TipButton>
  );
}

export function ActivityDetailPanel(props: {
  detail: ActivityDetailRef;
  /** The reply, looked up live; null once it is gone. */
  item: HistoryItem | null;
  /** What the reply answers (the message before it), "" if unknown. */
  context: string;
  endpointRef: string;
  topicID: string;
  previews: ArtifactPreviews;
  phone?: boolean;
  /** The agent's name, for a worker's conversation ("Agent" when unknown). */
  agentName?: string;
  /**
   * Drawn on the terminal's dark ink with no frame padding (the workbench): the plan, progress,
   * reasoning and output run edge to edge on the panel itself.
   */
  dark?: boolean;
  /** Whether Escape closes it (false while a dialog is over the page). */
  escape?: boolean;
  class?: string;
  onClose: () => void;
  /** Switches between available reply detail tabs (`activity`, `reasoning`, `processes`, `plan`). */
  onSelectKind?: (kind: ReplyDetailKind) => void;
  /**
   * The Processes panel's task has no process running any more (ChatProcessTree's `onEnded`):
   * `byStop` when a Stop pressed in it ended the last one.
   */
  onProcessesEnded?: (byStop: boolean) => void;
  /**
   * Sends a running subagent of the reply's task a message (WorkerMessageComposer); without it a
   * worker's panel has no field.
   */
  onWorkerMessage?: WorkerSend;
  /** Sends a message a worker could not take to the main agent instead, when the person asks. */
  onSendToParent?: ParentSend;
  /** Where the worker's message field and button lie (tests). */
  onPartLayout?: PartLayoutListener;
}) {
  // Beside the conversation, Escape closes it, also from the composer (where Escape types nothing).
  // A dialog of the page (`escape` false) or any popup over it (a dialog, a menu, a select, the
  // composer's suggestions: `popupOpen`, whether it opened before the panel or after) gets Escape
  // instead: the binding is dropped meanwhile, since a binding that fires takes the key. The phone's
  // sheet takes Escape and Back itself.
  bindPaneEscape(
    () => props.onClose(),
    () => !props.phone && props.escape !== false,
    { when: "always" },
  );

  const kind = () => props.detail.kind;
  const item = () => props.item;
  const status = () => taskStatus(item());
  const streaming = () => Boolean(item()) && String(item()?.taskId || "").trim() !== "" && !terminal(status());
  const worker = () => (kind() === "worker" ? (replyWorkers(item()?.activity, item()?.status ?? "").find((entry) => entry.id === props.detail.workerID) ?? null) : null);
  const steps = (): any[] => (Array.isArray(item()?.plan?.steps) ? item()!.plan.steps : []);
  const entries = () => replyActivityEntries(item()?.activity);
  const reasoning = () => String(item()?.reasoning ?? "").trim();
  const compaction = () => String(item()?.contextCheckpoint ?? "").trim();
  const taskID = () => String(item()?.taskId || props.detail.taskID || "").trim();
  const processEndpointRef = () => String(item()?.endpointRef || props.endpointRef || "").trim();
  // Subscribe to task processes here too so the Processes tab stays live even if the message row
  // scrolls off-screen (shares the single reading in taskProcesses.ts).
  const processes = watchTaskProcesses(
    () => (kind() === "worker" ? "" : processEndpointRef()),
    () => (kind() === "worker" ? "" : taskID()),
    { fast: () => kind() === "processes" || streaming() },
  );
  const processesLive = () => processes().live;
  const availableKinds = () =>
    kind() === "worker"
      ? []
      : availableReplyDetailKinds(item(), {
          processesLive: processesLive() || (kind() === "processes" && Boolean(processes().error)),
        });
  const replyTabs = (): TabItem[] =>
    availableKinds().map((id) => {
      switch (id) {
        case "activity":
          return { id, label: t("chat_activity_title"), testID: "chat-detail-tab-activity" };
        case "reasoning":
          return { id, label: t("chat_reasoning_title"), testID: "chat-detail-tab-reasoning" };
        case "processes":
          return { id, label: t("chat_processes_title"), testID: "chat-detail-tab-processes" };
        case "plan":
          return { id, label: t("chat_plan_title"), count: planProgress(item()?.plan), testID: "chat-detail-tab-plan" };
        case "compaction":
          return { id, label: t("chat_compaction_title"), count: compactionFigure(item()?.contextCompaction) || undefined, testID: "chat-detail-tab-compaction" };
      }
    });
  const showTabs = () => kind() !== "worker" && replyTabs().length >= 2;
  // A running subagent takes messages from its panel's foot; a running coder's says why it cannot.
  const messageMode = () => (kind() === "worker" && worker() && props.onWorkerMessage ? workerMessageMode(worker()) : "closed");
  const messageKey = () => workerMessageKey(taskID() || props.detail.itemID, String(props.detail.workerID || ""));
  const messages = () => workerMessageList(worker()?.messages, kind() === "worker" ? pendingWorkerMessages(messageKey()) : []);
  // Sent messages the runtime has reported are no longer this client's to show.
  effect(() => settlePendingWorkerMessages(messageKey(), messages().settled));

  const title = () => {
    switch (kind()) {
      case "plan":
        return t("chat_plan_title");
      case "activity":
        return t("chat_activity_title");
      case "reasoning":
        return t("chat_reasoning_title");
      case "processes":
        return t("chat_processes_title");
      case "compaction":
        return t("chat_compaction_title");
      default:
        return worker()?.displayName || t("chat_workers_title");
    }
  };
  const figure = () => {
    if (kind() === "plan" && steps().length > 0) return planProgress(item()?.plan);
    if (kind() === "compaction") return compactionFigure(item()?.contextCompaction);
    return "";
  };
  const markState = () => {
    if (kind() === "worker") {
      const state = String(worker()?.state || "");
      return state === "failed" || state === "canceled" ? "error" : state === "done" ? "on" : "running";
    }
    if (item() && taskWaitingForAnswer(item())) return "pending";
    return status() === "failed" || status() === "canceled" ? "error" : terminal(status()) ? "on" : "running";
  };
  const has = () => {
    switch (kind()) {
      case "plan":
        return steps().length > 0;
      case "activity":
        return entries().length > 0;
      case "reasoning":
        return reasoning() !== "";
      case "processes":
        return taskID() !== "";
      case "compaction":
        return compaction() !== "";
      default:
        return worker() !== null;
    }
  };
  // Progress and output grow at their end, and reasoning and a plan while their task runs: the
  // scroller starts there and follows until the reader scrolls up (PinnedScroll). A finished plan
  // reads from its first step.
  const startPinned = () => kind() === "activity" || kind() === "worker" || ((kind() === "reasoning" || kind() === "plan") && streaming());
  // Reply detail tabs omit the context line so switching tabs never shifts the terminal body
  // vertically; only non-coder workers keep the message they answer in their header.
  const showContext = () => {
    if (!props.context) return false;
    if (kind() !== "worker") return false;
    if (worker()?.kind === "coder") return false;
    return true;
  };

  return (
    <View class={`relative ${props.dark ? TERMINAL_BG : ""} ${props.class ?? ""}`} accessibilityLabel={title()} testID="chat-detail-panel">
      <View
        class={props.dark || props.phone ? "flex-row items-center gap-2 pl-4 pr-3" : "min-h-[46px] flex-row items-center gap-2 pl-4 pr-3 pt-2"}
        style={
          // In the workbench the head's middle is the close button's (it sits CORNER from the top
          // and the right), and the head keeps the button's room at its end.
          props.dark
            ? { height: CORNER * 2 + cornerClose(props.phone), paddingRight: CORNER * 2 + cornerClose(props.phone) }
            : props.phone
              ? { height: CHROME_BAR_HEIGHT }
              : undefined
        }
      >
        <If when={item() && (has() || showTabs())}>
          <If when={kind() === "worker" && worker()} else={<StatusMark state={markState()} testID={`chat-detail-mark-${markState()}`} />}>
            <WorkerProfileImage profileImageStyle={worker()?.profileImageStyle ?? ""} coder={worker()?.coder} testID="chat-detail-worker-avatar" />
          </If>
        </If>
        <If
          when={showTabs()}
          else={
            <View class="min-w-0 flex-1 flex-row items-center gap-2">
              <Text class={`min-w-0 flex-1 text-(--text-15) font-semibold leading-(--leading-22) line-clamp-1 ${props.dark ? TERMINAL_FG : "text-foreground"}`} role="header" testID="chat-detail-title">
                {title()}
              </Text>
              <If when={figure()}>
                <Text class={`font-mono text-xs text-(--text-xs) ${props.dark ? TERMINAL_MUTED : "text-muted-foreground"}`} testID="chat-detail-figure">
                  {figure()}
                </Text>
              </If>
            </View>
          }
        >
          <View class="min-w-0 flex-1">
            <Tabs
              dark={props.dark}
              narrow={props.phone}
              items={replyTabs()}
              value={kind()}
              onChange={(next) => {
                if (isReplyDetailKind(next)) props.onSelectKind?.(next);
              }}
              accessibilityLabel={t("chat_details_title")}
              testID="chat-detail-tabs"
            />
          </View>
        </If>
        <If when={!props.dark}>
          <CloseButton phone={props.phone} onPress={() => props.onClose()} />
        </If>
      </View>
      <If when={showContext()}>
        <Text class={`px-4 pb-2 text-xs text-(--text-xs) leading-(--leading-18) line-clamp-2 ${props.dark ? TERMINAL_MUTED : "text-muted-foreground"}`} testID="chat-detail-context">
          {props.context}
        </Text>
      </If>
      <If
        when={item() && has()}
        else={
          <View class="px-4 py-3" testID="chat-detail-empty">
            <Text class={`text-sm text-(--text-sm) ${props.dark ? TERMINAL_MUTED : "text-muted-foreground"}`}>
              {kind() === "worker" && item() ? t("chat_worker_no_output") : t("chat_detail_empty")}
            </Text>
          </View>
        }
      >
        {/* In the workbench its scroller is the only one: long runs and code wrap (OverflowWraps). */}
        <OverflowWraps.Provider value={Boolean(props.dark)}>
          <PinnedScroll
            resetKey={activityDetailKey(props.detail)}
            startPinned={startPinned()}
            class="flex-1"
            contentClass={props.dark ? "" : "px-3 pb-4 pt-1"}
            testID={`chat-detail-${kind()}`}
          >
            <If when={kind() === "plan"}>
              <ChatTerminal flush={props.dark}>
                <ChatPlanSteps itemID={props.detail.itemID} plan={item()?.plan} />
              </ChatTerminal>
            </If>
            <If when={kind() === "activity"}>
              <ChatTerminal flush={props.dark}>
                <ChatActivityEntries itemID={props.detail.itemID} activity={{ ...(item()?.activity ?? {}), history: entries(), current: null }} />
              </ChatTerminal>
            </If>
            <If when={kind() === "reasoning"}>
              {/* As written, in the terminal's mono note style (no markdown), as progress is. */}
              <ChatTerminal flush={props.dark}>
                <View selectable>
                  <Text class={`font-mono text-xs text-(--text-xs) leading-(--leading-19) ${TERMINAL_NOTE}`} testID="chat-detail-reasoning-text">
                    {reasoning()}
                  </Text>
                </View>
              </ChatTerminal>
            </If>
            <If when={kind() === "processes"}>
              <ChatTerminal flush={props.dark}>
                <ChatProcessTree
                  endpointRef={String(item()?.endpointRef || props.endpointRef || "")}
                  taskID={taskID()}
                  onEnded={(byStop) => props.onProcessesEnded?.(byStop)}
                />
              </ChatTerminal>
            </If>
            <If when={kind() === "compaction"}>
              <ChatTerminal flush={props.dark}>
                <ChatCompactionDetail text={compaction()} meta={item()?.contextCompaction} />
              </ChatTerminal>
            </If>
            <If when={kind() === "worker" && worker()}>
              {(entry) => (
                <ChatTerminal flush={props.dark}>
                  <ChatWorkerOutput
                    worker={entry()}
                    ask={workerAsk(item()?.activity, entry())}
                    agentName={props.agentName}
                    itemID={props.detail.itemID}
                    messages={messages().list}
                    onSendToParent={props.onSendToParent ? (text) => void props.onSendToParent?.(text) : undefined}
                  />
                </ChatTerminal>
              )}
            </If>
          </PinnedScroll>
        </OverflowWraps.Provider>
      </If>
      <If when={item() && messageMode() === "open"}>
        <WorkerMessageComposer
          messageKey={messageKey()}
          workerID={String(props.detail.workerID || "")}
          name={worker()?.displayName || worker()?.name || ""}
          dark={props.dark}
          onSend={(workerID, text) => props.onWorkerMessage!(workerID, text)}
          onSendToParent={props.onSendToParent}
          onPartLayout={props.onPartLayout}
        />
      </If>
      <If when={item() && messageMode() === "coder"}>
        <WorkerMessageUnavailable name={worker()?.displayName || worker()?.name || ""} dark={props.dark} />
      </If>
      <If when={props.dark}>
        <View class="absolute" style={{ top: CORNER, right: CORNER }}>
          <CloseButton phone={props.phone} dark onPress={() => props.onClose()} />
        </View>
      </If>
    </View>
  );
}

