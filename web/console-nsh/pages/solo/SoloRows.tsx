// The rows of Solo's dashboard and of its two overview pages (a work thread's, a job's) and what a
// list shows in their place: that it is loading, empty, or could not be refreshed. One row for both:
// an icon, the title (its whole text in the tooltip), one quiet line that says its state or when it
// changed last, and the topic list's status mark.
import type { JSX } from "nsh";
import { Image, Text, token, View } from "nsh";
import { t } from "../../components/chat/i18n";
import { ChatLoadError } from "../../components/chat/ChatLoadError";
import { FadeText } from "../../components/motion/FadeText";
import { Icon, Spinner, Tip, TipButton } from "../../components/ui";
import { isCronTopicID } from "../../lib/core/chat-cron-topics.js";
import { normalizeTopicID } from "../../lib/core/chat-task-history.js";
import { topicIcon } from "../../lib/core/topic-metadata.js";
import { topicTimeLabel } from "../chat/chatController";
import { StatusDot, topicTitleClass } from "../chat/TopicSidebar";
import { soloJobEnded, soloJobTitle, soloJobTopicPending, type SoloJobRow, type SoloThreadRow, type SoloWorkStatus } from "./soloWork";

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

/** A row. Without `onPress` it is words only: nothing to open. */
function Row(props: {
  title: string;
  note: string;
  dot: string;
  icon: JSX.Element;
  mobile: boolean;
  onPress?: () => void;
  testID: string;
}) {
  const box = () => `${props.mobile ? "min-h-12 px-3" : "min-h-11 px-3"} flex-row items-center gap-2.5 rounded-(--radius) border border-transparent py-1.5`;
  const name = () => [props.title, props.note].filter(Boolean).join(", ");
  const content = () => (
    <>
      <View class="size-5 items-center justify-center overflow-hidden" accessibilityElementsHidden>
        {props.icon}
      </View>
      <View class="min-w-0 flex-1 gap-px">
        <FadeText text={props.title} class={topicTitleClass(props.mobile)} noTooltip />
        <FadeText text={props.note} class="text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground" noTooltip testID={`${props.testID}-note`} />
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
        <TipButton
          onPress={() => props.onPress?.()}
          accessibilityLabel={name()}
          tooltip={<Tip text={props.title} />}
          testID={props.testID}
          class={`${box()} transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover`}
        >
          {content()}
        </TipButton>
      </If>
    </View>
  );
}

export function SoloThreadRowView(props: { row: SoloThreadRow; mobile: boolean; onOpen: (row: SoloThreadRow) => void }) {
  return (
    <Row
      title={titleOf(props.row.topic)}
      note={soloThreadNote(props.row)}
      dot={threadDot(props.row.state)}
      mobile={props.mobile}
      icon={<Image class="overflow-hidden" src={topicIcon(props.row.topic)} style={{ width: 20, height: 20, tintColor: token("subtle") as string }} />}
      onPress={() => props.onOpen(props.row)}
      testID={`solo-thread-${props.row.id}`}
    />
  );
}

export function SoloJobRowView(props: { row: SoloJobRow; mobile: boolean; onOpen: (row: SoloJobRow) => void }) {
  return (
    <Row
      title={props.row.topic ? titleOf(props.row.topic) : soloJobTitle(props.row.jobID) || t("chat_topic_cron_untitled")}
      note={soloJobNote(props.row)}
      dot={jobDot(props.row)}
      mobile={props.mobile}
      icon={
        <If when={props.row.topic?.icon} else={<Icon name="PhAlarm" size={20} color="subtle" />}>
          <Image class="overflow-hidden" src={topicIcon(props.row.topic)} style={{ width: 20, height: 20, tintColor: token("subtle") as string }} />
        </If>
      }
      onPress={props.row.topicID ? () => props.onOpen(props.row) : undefined}
      testID={`solo-job-${props.row.jobID}`}
    />
  );
}

/**
 * Over a list's rows, or in their place: what could not be refreshed (the rows known stay, and it is
 * tried again at the next look), that nothing is known yet, or that there is nothing.
 */
export function SoloListState(props: { rows: number; status: SoloWorkStatus; error: string; empty: string; testID: string }) {
  const failed = () => props.status !== "unavailable" && props.error !== "";
  return (
    <View>
      <If when={failed()}>
        <ChatLoadError
          compact
          title={t("solo_load_failed")}
          message={props.error === "-" ? "" : props.error}
          busy={false}
          testID={`${props.testID}-error`}
        />
      </If>
      <If when={props.rows === 0 && !failed() && props.status === "loading"}>
        <View testID={`${props.testID}-loading`} accessibilityLabel={t("solo_loading")}>
          <Spinner class="items-center py-3" />
        </View>
      </If>
      <If when={props.rows === 0 && props.status === "unavailable"}>
        <Text class="px-3 py-2.5 text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground" testID={`${props.testID}-unavailable`}>
          {t("solo_unavailable")}
        </Text>
      </If>
      <If when={props.rows === 0 && !failed() && props.status === "ready"}>
        <Text class="px-3 py-2.5 text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground" testID={`${props.testID}-empty`}>
          {props.empty}
        </Text>
      </If>
    </View>
  );
}

/** What a selection says when it has no row. */
export const soloThreadsEmpty = (filter: string) => t(`solo_threads_empty_${filter}`);
export const soloJobsEmpty = (filter: string) => t(`solo_jobs_empty_${filter}`);
