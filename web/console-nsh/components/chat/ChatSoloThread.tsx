// A work thread in Solo (FT186): the card Solo shows when it starts a thread, following the
// thread's state (running, waiting for the person, done, failed, stopped), and the summary it gets
// when the thread ends. Both name the thread and its workspace and open the thread when pressed
// anywhere; the summary's text (the thread's own reply, or why it failed) comes as children.
// The whole card opens (FT203), in two parts, so that no control is nested in another: a link drawn
// as large as the card, under its content and beside it in the tree, which is the one Tab stop, is
// named after the thread and its state, and shows the focus; and the card's own press, for the
// content drawn over that link. The card itself is a group, not a control, and the innermost press
// wins, so the summary's links and buttons keep theirs and a press opens the thread once.
// While the thread runs, the border beam travels the card and no state is drawn in its heading; its
// state is in the link's and the group's name. Every other state keeps its mark and words.
// Both also show who worked on the thread's task (FT189): its newest subagents and coders, each
// with its profile image, name and state, and how many more there were. They are the task's workers, not
// the agent that runs the thread, and they only show: the thread itself opens from the card.
import type { JSX } from "nsh";
import { platform, signal, Text, token, View } from "nsh";
import { Icon, Tip } from "../ui";
import type { IconName } from "../icons";
import { CARD_CORNERS, RADIUS } from "../corners";
import { BorderBeam } from "../motion/BorderBeam";
import { withAlpha } from "../motion/color";
import { platformDrawsMasks } from "../motion/glyphFade";
import { avatarDisplayName, avatarProfileImageStyle } from "../../lib/core/avatar-identity.js";
import { localeState } from "../../lib/core/context.js";
import { soloParticipantRoster } from "../../lib/core/solo.js";
import { textPoints } from "../../lib/stores/index.js";
import { compactChatMarkdownClasses } from "./ChatMarkdown";
import { WorkerProfileImage, WorkerStateDot, workerKindLabel, workerStateLabel } from "./ChatWorkerRoster";
import { t } from "./i18n";

/** Card title font size token, shared with the summary body so both render at the same text size. */
export const SOLO_THREAD_TITLE_TEXT_CLASS = "text-sm text-(--text-sm)";

/** Summary body line height at standard scale (1.5× the 14pt title size), matching `--leading-21`. */
export const SOLO_THREAD_SUMMARY_LINE_HEIGHT = 21;
export const SOLO_THREAD_SUMMARY_LINE_CLASS = "leading-(--leading-21)";

/** Maximum lines of summary body shown on the card before clipping with a bottom fade. */
export const SOLO_THREAD_SUMMARY_MAX_LINES = 6;

/** Markdown part classes for a Solo thread summary card, derived directly from the title size token. */
export const SOLO_THREAD_SUMMARY_MARKDOWN_CLASSES = compactChatMarkdownClasses(
  SOLO_THREAD_TITLE_TEXT_CLASS,
  SOLO_THREAD_SUMMARY_LINE_CLASS,
);

/** A subagent or coder of a thread's task, as its record lists it. */
export interface SoloParticipant {
  id: string;
  name: string;
  nameSet?: string;
  nameIndex?: number;
  /** The role the worker took and its set, when the subagents and coders are on a role set. */
  role?: string;
  roleSet?: string;
  coder?: string;
  profileImageIndex?: number;
  kind: "subagent" | "coder";
  status: string;
}

/** A participant as a card or a chip shows it (lib/core/solo.js `soloParticipantRoster`). */
export interface SoloParticipantShown extends SoloParticipant {
  displayName: string;
  profileImageStyle: string;
  state: string;
}

export interface SoloRoster {
  shown: SoloParticipantShown[];
  /** The workers there are beyond the ones shown. */
  more: number;
}

/** Who a thread record shows, named in the Console's language. */
export function soloThreadRoster(thread: SoloThreadView | null | undefined): SoloRoster {
  return soloParticipantRoster(thread, localeState.lang) as SoloRoster;
}

/** A participant in words: its name, what it is and how it is doing. */
export function soloParticipantLabel(worker: SoloParticipantShown) {
  return t("chat_solo_participant_label", { name: worker.displayName, kind: workerKindLabel(worker), state: workerStateLabel(worker.state) });
}

/** The task's workers on its card: profile image, name and state for the newest few, then how many more. */
function SoloParticipants(props: { roster: SoloRoster }) {
  return (
    <View class="flex-row flex-wrap items-center gap-1.5" accessibilityLabel={t("chat_solo_participants_label")} testID="chat-solo-participants">
      <Each of={props.roster.shown} key={(worker) => worker.id}>
        {(worker) => (
          <View
            class="max-w-full flex-row items-center gap-1.5 rounded-full border border-line-faint py-0.5 pl-0.5 pr-2"
            accessibilityLabel={soloParticipantLabel(worker())}
            testID={`chat-solo-participant.${worker().kind}.${worker().state}`}
          >
            <WorkerProfileImage
              profileImageStyle={worker().profileImageStyle}
              coder={worker().coder}
              testID={`chat-solo-participant-profile-image.${worker().profileImageStyle}`}
            />
            <Text class="min-w-0 shrink text-xs text-(--text-xs) text-foreground line-clamp-1" testID="chat-solo-participant-name">
              {worker().displayName}
            </Text>
            <WorkerStateDot state={worker().state} />
          </View>
        )}
      </Each>
      <If when={props.roster.more > 0}>
        <Text
          class="text-xs text-(--text-xs) text-muted-foreground"
          accessibilityLabel={t("chat_solo_participants_more_label", { count: props.roster.more })}
          testID="chat-solo-participants-more"
        >
          {t("chat_solo_participants_more", { count: props.roster.more })}
        </Text>
      </If>
    </View>
  );
}

/** A topic's avatar as the runtime records it, read (lib/core/avatar-identity.js `topicAvatar`): its
 *  name set and the name's index there, or the role it took, its set and the name it goes by; and
 *  its logo's colourway. */
export interface TopicAvatar {
  nameSet?: string;
  nameIndex?: number;
  role?: string;
  roleSet?: string;
  name?: string;
  profileImageIndex: number;
}

export interface SoloThreadView {
  kind: "card" | "summary";
  topicID: string;
  taskID: string;
  title: string;
  workspace: string;
  /** The model profile the thread runs on when one applies; empty or omitted for the default route. */
  modelProfile?: string;
  /** The direct coding CLI backend ("codex", "claude", "agy", "grok") when the thread runs via coding agent passthrough. */
  coder?: string;
  state: "running" | "waiting" | "done" | "failed" | "canceled";
  summary: string;
  continued: boolean;
  /** The subagents and coders of the thread's task, in the order they started; none in an older record. */
  participants?: SoloParticipant[];
  /** How many earlier ones the record no longer lists. */
  participantsOmitted?: number;
  /** Who works in the thread: its topic's avatar (lib/core/avatar-identity.js); none in an older record. */
  avatar?: TopicAvatar | null;
}

type TokenName = Parameters<typeof token>[0];

/** The icon of a state the heading names in words already ("Frost Fox is done"), in the state
 *  mark's colour; a running thread has none (the beam says it). */
function stateIcon(state: SoloThreadView["state"]): { name: IconName; color: TokenName } {
  switch (state) {
    case "waiting":
      return { name: "PhQuestion", color: "status-pending" };
    case "done":
      return { name: "PhCheckCircle", color: "ok" };
    case "failed":
      return { name: "PhXCircle", color: "danger" };
    default:
      return { name: "PhStop", color: "status-off" };
  }
}

/** What the card's heading says: a thread started (or given more work), or how it ended; by its
 *  avatar's name when the record has one. */
export function soloThreadKicker(thread: SoloThreadView) {
  const name = thread.avatar ? avatarDisplayName(thread.avatar, localeState.lang) : "";
  const kind = name ? "avatar" : "thread";
  if (thread.kind === "summary") return t(`chat_solo_${kind}_ended_${thread.state === "done" || thread.state === "canceled" ? thread.state : "failed"}`, { name });
  return t(thread.continued ? `chat_solo_${kind}_continued` : `chat_solo_${kind}_started`, { name });
}

/**
 * Summary body slot on an ended thread card: caps visible height to `SOLO_THREAD_SUMMARY_MAX_LINES`
 * lines of `SOLO_THREAD_SUMMARY_LINE_HEIGHT` (scaled with the device font size setting) and fades
 * the bottom edge only when the rendered content actually overflows, so short summaries stay sharp
 * and multi-block Markdown never leaves a hard-chopped half line at the foot.
 */
function SoloSummaryBody(props: { children?: JSX.Element }) {
  const contentHeight = signal(0);
  const line = () => textPoints(SOLO_THREAD_SUMMARY_LINE_HEIGHT);
  const maxHeight = () => Math.ceil(line() * SOLO_THREAD_SUMMARY_MAX_LINES);
  const overflow = () => contentHeight() > maxHeight() + 0.5;
  const fadeHeight = () => Math.round(line() * 1.5);
  const maskImage = () => {
    if (!overflow() || !platformDrawsMasks(platform.os)) return undefined;
    const height = maxHeight();
    const solid = Math.max(0, height - fadeHeight());
    return `linear-gradient(to bottom, #000 0px, #000 ${solid}px, transparent ${height}px)`;
  };
  const fallbackFade = () => {
    const card = String(token("card"));
    return `linear-gradient(to bottom, ${withAlpha(card, 0)}, ${card})`;
  };
  return (
    <View
      class="relative overflow-hidden"
      style={{ maxHeight: maxHeight(), ...(maskImage() ? { maskImage: maskImage() } : {}) }}
      testID={overflow() ? "chat-solo-thread-summary-body.clamped" : "chat-solo-thread-summary-body"}
    >
      <View class="shrink-0" onLayout={(event) => contentHeight.set(event.bounds.size.height)}>
        {props.children}
      </View>
      <If when={overflow() && !platformDrawsMasks(platform.os)}>
        <View
          accessibilityElementsHidden
          class="absolute inset-x-0 bottom-0"
          style={{ height: fadeHeight(), pointerEvents: "none", backgroundImage: fallbackFade() }}
          testID="chat-solo-thread-summary-fade"
        />
      </If>
    </View>
  );
}

export function ChatSoloThread(props: { thread: SoloThreadView; onOpen: () => void; children?: JSX.Element }) {
  const thread = () => props.thread;
  const stateLabel = () => t(`chat_solo_thread_state_${thread().state}`);
  const title = () => thread().title || t("chat_topic_untitled");
  const roster = () => soloThreadRoster(thread());
  // A summary comes when the thread has ended: it never runs.
  const running = () => thread().kind === "card" && thread().state === "running";
  return (
    <View
      class={`group relative gap-2 ${CARD_CORNERS} cursor-pointer border bg-card p-3 ${thread().state === "waiting" ? "border-warn" : "border-line-faint"}`}
      // Takes the presses on the content, but is not a control of its own: the link below is
      // (pressables are buttons by default).
      role="group"
      focusable={false}
      accessible={false}
      accessibilityLabel={`${soloThreadKicker(thread())}: ${title()}, ${stateLabel()}`}
      onPress={() => props.onOpen()}
      testID={`chat-solo-thread.${thread().kind}.${thread().state}`}
    >
      {/* Under the content, as large as the card with its border: the focus ring is round the card, clear of the beam on its border. */}
      <View
        role="link"
        accessibilityLabel={`${t("chat_solo_thread_open")}: ${title()}, ${stateLabel()}`}
        onPress={() => props.onOpen()}
        class={`absolute -inset-px ${CARD_CORNERS} cursor-pointer transition-colors duration-150 group-hover:bg-hover-soft focus:bg-hover-soft focus:ring-2 focus:ring-blue active:bg-hover`}
        testID="chat-solo-thread-link"
      />
      <View class="flex-row items-center gap-2">
        <If when={thread().avatar || thread().coder} else={<Icon name="PhArrowsSplit" size={15} color="muted-foreground" />}>
          <WorkerProfileImage
            profileImageStyle={avatarProfileImageStyle(thread().avatar)}
            coder={thread().coder}
            size={16}
            testID="chat-solo-thread-avatar"
          />
        </If>
        <Text class="min-w-0 shrink text-xs text-(--text-xs) text-muted-foreground line-clamp-1">{soloThreadKicker(thread())}</Text>
        <View class="flex-1" />
        <If when={!running()}>
          <View accessible accessibilityLabel={stateLabel()} tooltip={<Tip text={stateLabel()} />} testID={`chat-solo-thread-state.${thread().state}`}>
            <Icon name={stateIcon(thread().state).name} size={15} color={stateIcon(thread().state).color} />
          </View>
        </If>
      </View>
      <Text class={`${SOLO_THREAD_TITLE_TEXT_CLASS} font-medium text-foreground`} testID="chat-solo-thread-title">
        {title()}
      </Text>
      <If when={thread().workspace || thread().modelProfile}>
        <View class="flex-row flex-wrap items-center gap-x-3 gap-y-1">
          <If when={thread().workspace}>
            <View class="min-w-0 max-w-full flex-row items-center gap-1.5" accessibilityLabel={t("chat_solo_source_workspace", { name: thread().workspace })}>
              <Icon name="PhFolder" size={13} color="muted-foreground" />
              <Text class="min-w-0 shrink font-mono text-xs text-(--text-xs) text-subtle line-clamp-1" testID="chat-solo-thread-workspace">
                {thread().workspace}
              </Text>
            </View>
          </If>
          <If when={thread().modelProfile}>
            <View class="min-w-0 max-w-full flex-row items-center gap-1.5" accessibilityLabel={t("chat_solo_thread_model_profile", { name: thread().modelProfile })}>
              <Icon name="PhCpu" size={13} color="muted-foreground" />
              <Text class="min-w-0 shrink font-mono text-xs text-(--text-xs) text-subtle line-clamp-1" testID="chat-solo-thread-model-profile">
                {thread().modelProfile}
              </Text>
            </View>
          </If>
        </View>
      </If>
      <If when={roster().shown.length > 0}>
        <SoloParticipants roster={roster()} />
      </If>
      <If when={thread().kind === "summary" && thread().summary && props.children}>
        <SoloSummaryBody>{props.children}</SoloSummaryBody>
      </If>
      <If when={running()}>
        <BorderBeam length={96} radius={RADIUS.card} continuous testID="chat-solo-thread-beam" />
      </If>
    </View>
  );
}
