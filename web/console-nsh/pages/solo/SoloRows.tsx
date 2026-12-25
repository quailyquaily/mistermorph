// The rows of Solo's dashboard and of its two overview pages (a work thread's, a pinned topic's, a job's), the groups
// they are in, and what a list shows in their place: that it is loading (with placeholder rows on the
// pages), empty, or could not be refreshed. One row for both: who works there (the topic's avatar: its logo, and its name
// opening the quiet line; a row without one has the topic's icon), the title (its whole text in the tooltip), one quiet line
// that says its state or when it changed last, and the topic list's status mark. On the dashboard the
// row of the topic that is open is the selected one (the topic list's soft fill, its words in a
// stronger ink), and Solo has a row of its own in the head, the way back to its conversation (FT255).
import type { JSX } from "nsh";
import { cleanup, effect, signal, Text, untracked, View } from "nsh";
import { CONTROL_CORNERS } from "../../components/corners";
import { WorkerProfileImage } from "../../components/chat/ChatWorkerRoster";
import { LogoMark } from "../../components/shared/LogoMark";
import { coderMeta, coderMetaByTitleOrBackend, topicCoder, type CoderMeta } from "../../lib/coderTopics";
import { t } from "../../components/chat/i18n";
import { ChatLoadError } from "../../components/chat/ChatLoadError";
import { FadeText } from "../../components/motion/FadeText";
import type { AccordionFocus } from "../../components/shared/Accordion";
import { FadeIcon, Icon, Spinner, Tip } from "../../components/ui";
import { avatarDisplayName, avatarProfileImageStyle, topicAvatar } from "../../lib/core/avatar-identity.js";
import { isCronTopicID } from "../../lib/core/chat-cron-topics.js";
import { localeState } from "../../lib/core/context.js";
import { normalizeTopicID } from "../../lib/core/chat-task-history.js";
import { SOLO_JOB_GROUPS, SOLO_THREAD_GROUPS, soloCount } from "../../lib/core/solo-overview.js";
import { topicIcon, topicIconFill } from "../../lib/core/topic-metadata.js";
import { topicTimeLabel } from "../chat/chatController";
import { StatusDot, topicTitleClass } from "../chat/TopicSidebar";
import {
  loadOlderSolo,
  soloJobEnded,
  soloJobs,
  soloJobsError,
  soloJobsPlaced,
  soloJobsStatus,
  soloJobTitle,
  soloJobTopicPending,
  soloLoadingOlder,
  soloOlderError,
  soloPinned,
  soloPinnedError,
  soloPinnedStatus,
  soloThreads,
  soloThreadsError,
  soloThreadsPlaced,
  soloThreadsStatus,
  type SoloJobGroup,
  type SoloJobRow,
  type SoloOlderKind,
  type SoloThreadGroup,
  type SoloThreadRow,
  type SoloWorkStatus,
} from "./soloWork";

/** A topic's title as the topic list has it. */
function titleOf(topic: any) {
  const title = String(topic?.title || "").trim();
  if (title) return title;
  return t(isCronTopicID(normalizeTopicID(topic?.id)) ? "chat_topic_cron_untitled" : "chat_topic_untitled");
}

/** A thread's second line: what it asks of the reader or does now, else when it changed last. */
export function soloThreadNote(row: SoloThreadRow) {
  switch (row.state) {
    case "approval":
      return t("solo_state_approval");
    case "answer":
      return t("solo_state_answer");
    case "running":
      return t("solo_state_running");
    case "done":
      return t("solo_state_done");
    case "queued":
      return t("solo_state_queued");
    default:
      return topicTimeLabel(row.topic);
  }
}

/** The topic list's mark for a thread's state ("" for none: queued work is neither running nor waiting). */
function threadDot(state: SoloThreadRow["state"]) {
  if (state === "approval" || state === "answer") return "waiting";
  return state === "running" || state === "done" ? state : "";
}

/** A job's second line. */
export function soloJobNote(row: SoloJobRow) {
  if (row.waiting) return t(row.waiting === "approval" ? "solo_state_approval" : "solo_state_answer");
  if (row.state === "running") {
    const state = row.stopping ? t("solo_state_stopping") : row.running > 1 ? t("solo_state_runs", { n: row.running }) : t("solo_state_running");
    if (row.topic) return state;
    // Live, with nowhere to go yet.
    return t("solo_job_no_topic", { state, topic: t(soloJobTopicPending(row.jobID) ? "solo_job_topic_loading" : "solo_job_topic_unavailable") });
  }
  if (row.state === "queued") return t("solo_state_queued");
  const ended = soloJobEnded(row.jobID);
  const time = topicTimeLabel(row.topic);
  return ended ? [t(`chat_solo_thread_state_${ended}`), time].filter(Boolean).join(" · ") : time;
}

function jobDot(row: SoloJobRow) {
  if (row.waiting) return "waiting";
  if (row.state === "running") return "running";
  return row.unread ? "done" : "";
}

function dotLabel(status: string, note: string) {
  return status === "done" ? t("chat_topic_status_done") : status === "running" ? t("chat_topic_status_running") : note;
}

/** Who works in the topic, as a row shows it: its avatar's name and logo style, or null. */
interface RowAvatar {
  name: string;
  style: string;
}

function avatarOf(topic: unknown): RowAvatar | null {
  const avatar = topicAvatar(topic);
  return avatar ? { name: avatarDisplayName(avatar, localeState.lang), style: avatarProfileImageStyle(avatar) } : null;
}

/** The selected row's fill: the topic list's (pages/chat/TopicSidebar.tsx), kept under the pointer and the keyboard's focus. */
const SELECTED_ROW = "bg-selection focus-visible:bg-selection-strong";

/** A row. Without `onPress` it is words only: nothing to open. */
function Row(props: {
  title: string;
  note: string;
  dot: string;
  icon: JSX.Element;
  /** Who works in the topic: its logo leads the row in place of `icon`, its name opens the note. */
  avatar?: RowAvatar | null;
  /** Direct coding CLI bound to the topic or job: shown as a small badge at the icon's bottom-right corner. */
  coder?: CoderMeta | null;
  mobile: boolean;
  /** Its topic is the one open beside the list. */
  selected?: boolean;
  onPress?: () => void;
  /** Hears that the row has the keyboard's focus, and that it has not any more (gone with it, too). */
  focus?: AccordionFocus;
  testID: string;
}) {
  cleanup(() => props.focus?.onBlur());
  const box = () => `${props.mobile ? "min-h-12 px-3" : "min-h-11 px-3"} flex-row items-center gap-2.5 ${CONTROL_CORNERS} border border-transparent py-1.5`;
  const note = () => [props.avatar?.name, props.note].filter(Boolean).join(" · ");
  const name = () => [props.title, note()].filter(Boolean).join(", ");
  const content = () => (
    <>
      <View class="relative size-5 items-center justify-center" accessibilityElementsHidden>
        <View class="size-5 items-center justify-center overflow-hidden">
          <If when={props.avatar} else={props.icon}>
            <WorkerProfileImage
              profileImageStyle={props.avatar?.style ?? ""}
              coder={props.coder?.backend}
              size={20}
              testID={`${props.testID}-avatar`}
            />
          </If>
        </View>
        <If when={props.avatar ? null : props.coder}>
          {(meta) => (
            <View class="absolute -bottom-0.5 -right-1">
              <LogoMark src={meta().logo} shape="circle" size={12} testID={`${props.testID}-coder-logo`} />
            </View>
          )}
        </If>
      </View>
      <View class="min-w-0 flex-1 gap-px">
        <FadeText text={props.title} class={`${topicTitleClass(props.mobile)} ${props.selected ? "font-medium" : ""}`} noTooltip />
        <FadeText
          text={note()}
          class={`text-xs text-(--text-xs) leading-(--leading-16) ${props.selected ? "text-subtle" : "text-muted-foreground"}`}
          noTooltip
          testID={`${props.testID}-note`}
        />
      </View>
      <If when={props.dot}>
        <StatusDot status={props.dot} label={dotLabel(props.dot, props.note)} testID={`${props.testID}-${props.dot}`} />
      </If>
    </>
  );
  return (
    // A plain view at the root: on the web a component whose root switches is made anew with its neighbours.
    <View>
      <If
        when={props.onPress}
        else={
          <View class={`${box()} opacity-70`} accessible accessibilityLabel={name()} tooltip={<Tip text={props.title} />} testID={props.testID}>
            {content()}
          </View>
        }
      >
        <View
          role="button"
          onPress={() => props.onPress?.()}
          onFocus={() => props.focus?.onFocus()}
          onBlur={() => props.focus?.onBlur()}
          accessibilityLabel={name()}
          accessibilityState={{ selected: Boolean(props.selected) }}
          tooltip={<Tip text={props.title} />}
          testID={props.testID}
          class={`${box()} transition-colors duration-[180ms] ${props.selected ? SELECTED_ROW : "hover:bg-hover-soft focus-visible:bg-hover"}`}
        >
          {content()}
        </View>
      </If>
    </View>
  );
}

function coderOfTopic(topic: any): CoderMeta | null {
  const coder = topicCoder(topic);
  if (coder) return coderMeta(coder.backend);
  if (!topic?.llm_provider && topic?.llm_model) return coderMetaByTitleOrBackend(topic.llm_model);
  return null;
}

/** A row's topic icon; the selected row's is filled, in its title's ink (as the topic list's is). */
function RowTopicIcon(props: { topic: any; selected?: boolean; testID?: string }): JSX.Element {
  return (
    <FadeIcon
      outline={topicIcon(props.topic)}
      fill={topicIconFill(props.topic)}
      filled={!!props.selected}
      size={20}
      color={props.selected ? "foreground" : "subtle"}
      testID={props.testID}
    />
  );
}

export function SoloThreadRowView(props: { row: SoloThreadRow; mobile: boolean; selected?: boolean; onOpen: (row: SoloThreadRow) => void; focus?: AccordionFocus }) {
  return (
    <Row
      title={titleOf(props.row.topic)}
      note={soloThreadNote(props.row)}
      dot={threadDot(props.row.state)}
      mobile={props.mobile}
      selected={props.selected}
      icon={<RowTopicIcon topic={props.row.topic} selected={props.selected} testID={`solo-thread-${props.row.id}-icon`} />}
      avatar={avatarOf(props.row.topic)}
      coder={coderOfTopic(props.row.topic)}
      onPress={() => props.onOpen(props.row)}
      focus={props.focus}
      testID={`solo-thread-${props.row.id}`}
    />
  );
}

/** A pinned topic's: the same as a thread's, whoever began the topic. (It may be listed as a thread too.) */
export function SoloPinnedRowView(props: { row: SoloThreadRow; mobile: boolean; selected?: boolean; onOpen: (row: SoloThreadRow) => void }) {
  return (
    <Row
      title={titleOf(props.row.topic)}
      note={soloThreadNote(props.row)}
      dot={threadDot(props.row.state)}
      mobile={props.mobile}
      selected={props.selected}
      icon={<RowTopicIcon topic={props.row.topic} selected={props.selected} />}
      avatar={avatarOf(props.row.topic)}
      coder={coderOfTopic(props.row.topic)}
      onPress={() => props.onOpen(props.row)}
      testID={`solo-pinned-${props.row.id}`}
    />
  );
}

export function SoloJobRowView(props: { row: SoloJobRow; mobile: boolean; selected?: boolean; onOpen: (row: SoloJobRow) => void }) {
  return (
    <Row
      title={props.row.topic ? titleOf(props.row.topic) : soloJobTitle(props.row.jobID) || t("chat_topic_cron_untitled")}
      note={soloJobNote(props.row)}
      dot={jobDot(props.row)}
      mobile={props.mobile}
      selected={props.selected}
      icon={
        <If
          when={props.row.topic?.icon}
          else={<Icon name="PhAlarm" size={20} filled={!!props.selected} color={props.selected ? "foreground" : "subtle"} />}
        >
          <RowTopicIcon topic={props.row.topic} selected={props.selected} />
        </If>
      }
      avatar={avatarOf(props.row.topic)}
      coder={coderOfTopic(props.row.topic)}
      onPress={props.row.topicID ? () => props.onOpen(props.row) : undefined}
      testID={`solo-job-${props.row.jobID}`}
    />
  );
}

/** How many placeholder rows a group shows while nothing of it is known. */
const SKELETON_ROWS = 5;

/** A row's place while it loads: its icon, and bars for its title and its quiet line. Said by the words under it, not by itself. */
export function SoloSkeletonRow(props: { kind: "threads" | "jobs"; index: number; mobile: boolean }) {
  return (
    <View
      class={`${props.mobile ? "min-h-12" : "min-h-11"} flex-row items-center gap-2.5 border border-transparent px-3 py-1.5`}
      accessibilityElementsHidden
      testID={`skeleton-${props.kind}-${props.index}`}
    >
      <View class="size-5 animate-pulse rounded-full bg-muted" />
      <View class="min-w-0 flex-1 gap-2">
        <View class="h-3 w-[60%] animate-pulse rounded-full bg-muted" />
        <View class="h-2.5 w-[40%] animate-pulse rounded-full bg-muted" />
      </View>
    </View>
  );
}

/**
 * Placeholder rows over a group's "Loading...", until it is known once. Later looks that find it empty
 * still (a topic asked for by its ID) do not bring them back, which would move the page under the reader.
 */
export function SoloGroupSkeleton(props: { rows: number; status: SoloWorkStatus; error: string; kind: "threads" | "jobs"; mobile: boolean }) {
  const settled = signal(false);
  effect(() => {
    if (props.rows > 0 || props.status === "ready" || soloFailed(props.status, props.error)) settled.set(true);
  });
  return (
    <View>
      <If when={!settled() && props.rows === 0 && props.status === "loading"}>
        <Each of={Array.from({ length: SKELETON_ROWS }, (_, index) => index)}>
          {(index) => <SoloSkeletonRow kind={props.kind} index={index()} mobile={props.mobile} />}
        </Each>
      </If>
    </View>
  );
}

/** What could not be refreshed: the rows known stay, and it is tried again at the next look. */
export function SoloLoadError(props: { status: SoloWorkStatus; error: string; testID: string }) {
  return (
    <View>
      <If when={soloFailed(props.status, props.error)}>
        <ChatLoadError
          compact
          title={t("solo_load_failed")}
          message={props.error === "-" ? "" : props.error}
          busy={false}
          testID={`${props.testID}-error`}
        />
      </If>
    </View>
  );
}

/** Whether the last look failed, for a list that may be read at all. */
export const soloFailed = (status: SoloWorkStatus, error: string) => status !== "unavailable" && error !== "";

const NOTE = "px-3 py-2.5 text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground";

/** The agent lists no topics: in place of every list. */
export function SoloUnavailable(props: { testID: string }) {
  return (
    <Text class={NOTE} testID={`${props.testID}-unavailable`}>
      {t("solo_unavailable")}
    </Text>
  );
}

/** Over a list's rows, or in their place: that a look failed, that nothing is known yet, none so far, or that there is nothing. */
export function SoloListState(props: { rows: number; status: SoloWorkStatus; error: string; empty: string; testID: string }) {
  const failed = () => soloFailed(props.status, props.error);
  return (
    <View>
      <SoloLoadError status={props.status} error={props.error} testID={props.testID} />
      <If when={props.rows === 0 && !failed() && props.status === "loading"}>
        <View testID={`${props.testID}-loading`} accessibilityLabel={t("solo_loading")}>
          <Spinner class="items-center py-3" />
        </View>
      </If>
      <If when={props.rows === 0 && props.status === "unavailable"}>
        <SoloUnavailable testID={props.testID} />
      </If>
      <If when={props.rows === 0 && !failed() && props.status === "ready"}>
        <Text class={NOTE} testID={`${props.testID}-empty`}>
          {props.empty}
        </Text>
      </If>
      <If when={props.rows === 0 && !failed() && props.status === "partial"}>
        <Text class={NOTE} testID={`${props.testID}-partial`}>
          {t("solo_group_partial")}
        </Text>
      </If>
    </View>
  );
}

/** The last row of a list of what was read, while the agent has older topics. */
export function SoloOlderRow(props: { kind: SoloOlderKind; testID: string }) {
  const loading = () => soloLoadingOlder();
  const failed = () => !loading() && soloOlderError() !== "";
  return (
    <View
      role="button"
      onPress={() => {
        if (!untracked(loading)) void loadOlderSolo(props.kind);
      }}
      accessibilityLabel={loading() ? t("chat_topics_loading_older") : failed() ? t("chat_topics_load_older_failed") : t("chat_topics_load_older")}
      accessibilityDescription={failed() ? soloOlderError() : undefined}
      // Busy, not disabled: the keyboard's focus stays on it.
      accessibilityState={{ busy: loading() }}
      class={`min-h-12 flex-row items-center gap-2.5 ${CONTROL_CORNERS} px-3 py-2 transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover`}
      testID={props.testID}
    >
      <View class="size-5 items-center justify-center overflow-hidden" accessibilityElementsHidden>
        <If when={loading()} else={<Icon name={failed() ? "PhWarningCircle" : "PhClockCounterClockwise"} size={18} color={failed() ? "danger" : "muted-foreground"} />}>
          <Spinner size={16} />
        </If>
      </View>
      <Text class={`flex-1 text-sm text-(--text-sm) leading-(--leading-20) ${failed() ? "text-danger" : "text-muted-foreground"}`}>
        {failed() ? t("chat_topics_load_older_retry") : t("chat_topics_load_older")}
      </Text>
    </View>
  );
}

/** A group's few words in place of its rows: not known, on its way, none so far, or none at all. */
export function SoloGroupState(props: {
  rows: number;
  status: SoloWorkStatus;
  error: string;
  empty: string;
  /** How far in the words begin, in points: where the group's title does (else as far as the rows). */
  indent?: number;
  testID: string;
}) {
  const state = () => {
    if (props.rows > 0 || props.status === "unavailable") return "";
    if (soloFailed(props.status, props.error)) return "unknown";
    return props.status === "ready" ? "empty" : props.status;
  };
  const words = () => (state() === "empty" ? props.empty : t(state() === "loading" ? "solo_loading" : `solo_group_${state()}`));
  return (
    <View>
      <If when={state()}>
        <Text class={NOTE} style={props.indent === undefined ? undefined : { paddingLeft: props.indent }} testID={`${props.testID}-${state()}`}>
          {words()}
        </Text>
      </If>
    </View>
  );
}

/* ---------- the groups ---------- */

export interface SoloGroup<Row, ID extends string> {
  id: ID;
  title: string;
  rows: () => Row[];
  status: () => SoloWorkStatus;
  /** Why it may not be as it is now. */
  error: () => string;
  empty: () => string;
  /** How many, as shown ("" while it is not known), and as it is said. */
  count: () => string;
  countLabel: () => string;
}

/** `placed`: whether it is known which topics are in it. */
function group<Row, ID extends string>(of: Omit<SoloGroup<Row, ID>, "count" | "countLabel">, placed: () => boolean): SoloGroup<Row, ID> {
  // ("-": some of the topics could not be read, so there may be more.)
  const complete = () => of.status() === "ready" && of.error() !== "-";
  const count = () => (placed() ? (soloCount(of.rows().length, { complete: complete(), failed: soloFailed(of.status(), of.error()) }) as string) : "");
  return { ...of, count, countLabel: () => (count().endsWith("+") ? t("solo_count_more", { n: of.rows().length }) : count()) };
}

/** The pinned topics, as the dashboard lists them. */
export const soloPinnedGroup = () =>
  group<SoloThreadRow, "pinned">(
    { id: "pinned", title: t("solo_pinned_section"), rows: soloPinned, status: soloPinnedStatus, error: soloPinnedError, empty: () => t("solo_pinned_empty") },
    () => soloPinned().length > 0 || soloPinnedStatus() !== "loading",
  );

/** The threads by what they ask of the reader, as the dashboard and their page list them. */
export const soloThreadGroups = () =>
  (SOLO_THREAD_GROUPS as SoloThreadGroup[]).map((id) =>
    group<SoloThreadRow, SoloThreadGroup>(
      {
        id,
        title: t(id === "other" ? "solo_threads_group_other" : `solo_group_${id}`),
        rows: () => soloThreads(id),
        status: () => soloThreadsStatus(id),
        error: () => soloThreadsError() || (id === "other" ? soloOlderError() : ""),
        empty: () => t(`solo_threads_empty_${id === "other" && soloThreads("all").length === 0 ? "all" : id}`),
      },
      soloThreadsPlaced,
    ),
  );

/** The job topics by whether a run of theirs is running, as their page lists them. */
export const soloJobGroups = () =>
  (SOLO_JOB_GROUPS as SoloJobGroup[]).map((id) =>
    group<SoloJobRow, SoloJobGroup>(
      {
        id,
        title: t(id === "other" ? "solo_jobs_group_other" : `solo_group_${id}`),
        rows: () => soloJobs(id),
        status: () => soloJobsStatus(id),
        error: () => soloJobsError() || (id === "other" ? soloOlderError() : ""),
        empty: () => t(`solo_jobs_empty_${id === "other" && soloJobs("all").length === 0 ? "all" : id}`),
      },
      soloJobsPlaced,
    ),
  );
