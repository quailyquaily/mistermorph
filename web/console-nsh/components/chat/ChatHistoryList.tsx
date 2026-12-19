// The conversation: a virtualized list that opens at the newest message, at the bottom, and stays
// there while new messages and streamed words arrive; scrolled up, the messages on screen keep their
// place whatever changes above or below them. While another topic's history loads, a placeholder
// thread shows instead of the old messages. Ported from web/console/src/components/ChatHistoryList.js.
import type { Bounds, KeyEvent, ListRef, ScrollEvent, ViewRef, WheelEvent } from "nsh";
import { cleanup, computed, createMotion, effect, List, signal, Text, token, untracked, View, windowSize } from "nsh";
import { createArrivalTracker } from "../../lib/core/arrivals.js";
import { foldQuietRuns } from "../../lib/core/chat-quiet-runs.js";
import { isMobile } from "../../lib/shell";
import { SystemBackScope } from "../../lib/systemBack";
import { forgetScroll, hasSavedScroll, onPageSettled, recallScroll, rememberScroll, reportScrollArea } from "../../lib/scrollMemory";
import { SCROLLBAR } from "../motion/ScrollEdges";
import { Button } from "../ui";
import { type HistoryJump, scrollKeyWay } from "./historyJump";
import { ChatHistoryItem, type ChatRowContext, type HistoryItem } from "./ChatHistoryItem";

const ARRIVAL_WINDOW_MS = 700;

/** How often the list's reports are acted on (following, the remembered place), in milliseconds. */
const REPORT_MS = 100;

/** Between two turns, in points. */
const HISTORY_GAP = 20;

/** The room under the newest message, in points: the gap to the list's end mark (its footer). */
export const HISTORY_END_PADDING = HISTORY_GAP;

/** Within this many points of the newest message's end the list follows it as it grows. */
export const HISTORY_FOLLOW_THRESHOLD = 32;

/** The conversation's side gutter: the Vue console's clamp(12px, 2vw, 20px). */
export function chatGutter() {
  // Vue --chat-history-gutter-x: clamp(12px, 2vw, 20px), and the usual 16px phone gutter at
  // 620px and under (the composer and the empty state share it, so they stay aligned).
  const width = windowSize().width;
  if (width <= 620) return 16;
  return Math.min(20, Math.max(12, width * 0.02));
}

// A question and a reply of a few lines, three times; fixed widths, so it reads as a conversation
// (the Vue console's `.chat-history-skeleton`: bubbles 38pt tall at the right, lines 10pt tall).
const SKELETON_TURNS = [
  { ask: 34, reply: [92, 86, 58] },
  { ask: 52, reply: [88, 94, 76, 40] },
  { ask: 26, reply: [84, 62] },
];

// It fades in after a beat, so a quick load shows nothing at all, and breathes while it waits.
function Skeleton(props: { label: string }) {
  const motion = createMotion({ enter: { duration: 240, keyframes: { opacity: [0, 1] } }, delay: 160 });
  return (
    <View
      class="w-full max-w-[832px] flex-1 gap-7 self-center px-5 py-5"
      style={motion.style}
      role="progressbar"
      accessibilityLabel={props.label}
      testID="chat-history-skeleton"
    >
      <Each of={SKELETON_TURNS}>
        {(turn) => (
          <View class="gap-2.5">
            <View class="mb-2 h-[38px] min-w-24 self-end rounded-lg bg-segment animate-pulse" style={{ width: `${turn().ask}%` }} />
            <Each of={turn().reply}>
              {(width) => <View class="h-2.5 rounded-[3px] bg-muted animate-pulse" style={{ width: `${width()}%` }} />}
            </Each>
          </View>
        )}
      </Each>
    </View>
  );
}

/** The height of the row above the oldest loaded message while older ones remain: a touch target's (a label that wraps makes it taller). */
export const HISTORY_OLDER_ROW_HEIGHT = 44;

// Where the loaded conversation begins while the runtime holds older messages: a quiet button
// between two faint rules, in the conversation's column (its width and gutters), under the
// messages and the composer in weight. The button is the shared plain one at the sizes the
// console's other commands take: on a phone the 44pt one, so the whole height of the row is the
// button itself (its press and focus fills too, not room lent to a smaller one); on wider
// screens the 38pt one. It keeps its size whether idle or loading (the button turns busy in
// place, its presses blocked, and says so to assistive tech), so nothing on screen moves while a
// page loads; with no older page left the row goes
// (ChatHistoryList's `hasOlder`). A label too long for the column wraps between rules that keep
// a stub each, and the row grows with it: never cut off, never pushed out of the column.
export function OlderBoundary(props: {
  label: string;
  loadingLabel: string;
  loading: boolean;
  onPress: () => void;
  /** Where the row and its parts are in their parents. For tests. */
  onPartLayout?: (part: "row" | "rule-start" | "button" | "rule-end", bounds: Bounds) => void;
}) {
  const report = (part: "row" | "rule-start" | "button" | "rule-end") =>
    props.onPartLayout ? (event: { bounds: Bounds }) => props.onPartLayout?.(part, event.bounds) : undefined;
  return (
    <View
      class="w-full max-w-[832px] flex-row items-center gap-2 self-center"
      style={{ minHeight: HISTORY_OLDER_ROW_HEIGHT }}
      testID="chat-history-older"
      onLayout={report("row")}
    >
      <View accessibilityElementsHidden class={OLDER_RULE} onLayout={report("rule-start")} />
      <Button
        variant="plain"
        size={isMobile() ? "md" : "sm"}
        align="center"
        // The keyboard's focus shows as the hover fill (as on the console's tabs).
        class="min-w-0 shrink focus-visible:bg-hover"
        wrap
        label={props.label}
        accessibilityLabel={props.loading ? props.loadingLabel : props.label}
        loading={props.loading}
        onPress={props.onPress}
        testID="chat-history-load-older"
        onLayout={report("button")}
      />
      <View accessibilityElementsHidden class={OLDER_RULE} onLayout={report("rule-end")} />
    </View>
  );
}

// A rule beside the button: the room the label leaves, never less than a stub.
const OLDER_RULE = "h-px min-w-4 flex-1 bg-line-faint";

function historyID(item: HistoryItem) {
  return String(item?.id ?? "");
}

function sameIDs(a: string[], b: string[]) {
  return a.length === b.length && a.every((id, i) => id === b[i]);
}

export function ChatHistoryList(props: {
  items: HistoryItem[];
  loading: boolean;
  loadingText: string;
  emptyText: string;
  hasOlder: boolean;
  loadingOlder: boolean;
  olderLabel: string;
  /** The older-messages button's accessible name while a page loads. */
  olderLoadingLabel: string;
  onLoadOlder: () => void;
  ctx: ChatRowContext;
  onListRef?: (ref: ListRef) => void;
  /** How far the list is scrolled up from the newest message, and its height (throttled). */
  onScrollFromEnd?: (distance: number, viewport: number) => void;
  /** Room above the oldest message, for a control floating over the top corner (default 20). */
  topInset?: number;
  /** Room under the newest message for what floats over the list's foot (the composer). */
  endInset?: number;
  /** Each row's view as its cell is made, and the id it shows now (cells are recycled). For tests. */
  onRowRef?: (ref: ViewRef, id: () => string) => void;
  /**
   * The conversation's area in the page's scroll memory (lib/scrollMemory.ts `scrollAreaKey`): a
   * reader who left the page scrolled up finds the same message there when they come back to the
   * same topic. Fixed when the list is made.
   */
  memoryKey?: string;
  /** The phone's "Jump to latest" over the conversation (historyJump.ts): told what the reader does. Fixed when the list is made. */
  jump?: HistoryJump;
}) {
  const jump = untracked(() => props.jump);
  // nsh's List (0.4.0) tells its items apart by identity (`===`), not by `keyExtractor`. Every
  // update gives a message a new object (a streamed word, a status, a finished task's reload gives
  // them all new ones), and an item the List sees replaced loses its measured height for the
  // estimate, and with it the place the list keeps on screen: scrolled up, the view jumped. So the
  // List gets the ids (equal strings while a message only changes) and each row looks its message
  // up: a message changes in place and its row is measured again. Only new, removed or reordered
  // messages change the ids.
  //
  // A TODO item's runs that found nothing to do are one row per group of consecutive ones
  // (lib/core/chat-quiet-runs.js), named by the group's first run: it keeps its id, and so its
  // cell and whether it is open, as new quiet runs join it.
  const shown = computed(() => foldQuietRuns(props.items) as HistoryItem[]);
  const rows = computed(() => shown().map(historyID), { equals: sameIDs });
  const byID = computed(() => new Map(shown().map((item) => [historyID(item), item])));
  // Messages that just joined the thread animate in; history loads and topic switches do not (the
  // Vue console's arrival tracker). An id stays "arriving" for a moment longer than its motion, so
  // a row bound again by streaming text in that time does not start over.
  const arrivals = createArrivalTracker({ edge: "end" });
  let arrivingUntil = new Map<string, number>();
  effect(() => {
    if (props.loading) return;
    const ids = shown().map((item) => String(item?.id ?? ""));
    const scope = props.ctx.topicID();
    untracked(() => {
      const now = Date.now();
      const next = new Map([...arrivingUntil].filter(([, until]) => until > now));
      for (const id of arrivals.update(ids, scope)) next.set(id, now + ARRIVAL_WINDOW_MS);
      arrivingUntil = next;
    });
  });
  const arriving = (id: string) => (arrivingUntil.get(id) ?? 0) > Date.now();
  // Whether the list follows the newest message. The list follows the end only then: nsh 0.4's
  // `maintainVisibleContentPosition` compares its old end with an offset already moved for rows
  // that changed above the viewport, so with it on, a reader scrolled up by less than an older
  // page's height (or a row above that grew) was sent to the bottom. Off, the list keeps what is on
  // screen in place; turned on again, it starts over.
  //
  // Only the reader lets go of the end: following stops when the view moves up (a wheel, a drag, a
  // scroll bar; growing content and the list's own scrolls only ever move it down), unless the old
  // offset no longer fits (the content shrank or the view grew, and the offset was clamped). It
  // starts again within the threshold of the end. A scroll report that lands as a reply grows by
  // more than the threshold (the view a moment short of the new end), or the view changing size
  // (the composer growing, a panel docking under the page), is not the reader: the list stays on
  // and goes to the end again.
  const following = signal(true);
  let list: ListRef | undefined;
  let last = { offset: 0, view: 0, content: 0 };

  // The place a reader scrolled up to, remembered across visits of the page (lib/scrollMemory.ts)
  // for the topic it was left in: the message at the top of the view and how far into it, since
  // the rows above are laid out from estimates again in a list made anew, and an offset alone would
  // name another message. At the newest message nothing is remembered: the conversation opens at
  // its end and follows it, as it always did. Another topic forgets the place.
  const memoryKey = untracked(() => props.memoryKey) || "";
  const topic = () => String(props.ctx.topicID() ?? "");
  /** Whether the page around is the one shown: a page sliding out saves nothing. */
  const pageShown = SystemBackScope();
  /** A remembered place waits to be put back: nothing is saved over it until it was, or cannot be. */
  let awaiting = Boolean(memoryKey) && hasSavedScroll(memoryKey);
  /** The place is being put back (the list's opening scroll to its end and the page's own after a load come first). */
  let restoring = false;
  let restoreTimers: ReturnType<typeof setTimeout>[] = [];
  /** Puts the restored place back again, until the reader scrolls (a page's slide ending moves the list's view). */
  let reapply: (() => void) | null = null;
  const stopRestore = () => {
    for (const timer of restoreTimers) clearTimeout(timer);
    restoreTimers = [];
    restoring = false;
  };
  function restorePlace() {
    if (!awaiting || !list) return;
    const now = untracked(topic);
    if (!now) return;
    const anchor = recallScroll(memoryKey, now)?.anchor;
    const ids = untracked(rows);
    if (!anchor || untracked(() => props.loading) || ids.length === 0) {
      if (!anchor) awaiting = false;
      return;
    }
    awaiting = false;
    if (!ids.includes(anchor.id)) {
      // The message is not among those loaded any more: the conversation stays at its end.
      forgetScroll(memoryKey);
      return;
    }
    const node = list;
    const apply = () => {
      const index = untracked(rows).indexOf(anchor.id);
      if (list !== node || index < 0) return;
      following.set(false);
      jump?.programmatic();
      node.scrollToIndex({ index, viewOffset: -anchor.offset, animated: false });
    };
    restoring = true;
    reapply = apply;
    apply();
    // Again once the opening scrolls are over (the list's to its end before the first frame, the
    // page's after a load, on a timer) and the rows around the place are measured.
    restoreTimers = [0, 60, 200].map((ms, i, all) =>
      setTimeout(() => {
        apply();
        if (i === all.length - 1) stopRestore();
      }, ms),
    );
  }
  if (memoryKey) {
    let previous = untracked(topic);
    effect(() => {
      const now = topic();
      void rows();
      void props.loading;
      untracked(() => {
        if (now !== previous) {
          // Another topic (or none): its conversation opens at its end; the old place is not kept.
          const changed = Boolean(previous) || (Boolean(now) && hasSavedScroll(memoryKey) && !recallScroll(memoryKey, now));
          previous = now;
          if (changed) {
            stopRestore();
            awaiting = false;
            forgetScroll(memoryKey);
            return;
          }
        }
        restorePlace();
      });
    });
    onPageSettled(() => reapply?.());
    cleanup(stopRestore);
  }
  /** Remembers where the reader is: nothing at the newest message, else the message at the view's top. */
  function savePlace(node: ListRef, y: number, pulledToEnd: boolean) {
    if (!memoryKey) return;
    reportScrollArea(memoryKey, y);
    const now = untracked(topic);
    // Pulled to a shorter content's end (rows going with the page as it leaves): not the reader's doing.
    if (awaiting || restoring || !now || pulledToEnd || (pageShown && !untracked(pageShown))) return;
    reapply = null;
    if (untracked(following)) {
      forgetScroll(memoryKey);
      return;
    }
    void node.measureScrollPosition().then((place) => {
      if (!place || list !== node || awaiting || restoring || untracked(following) || untracked(topic) !== now || (pageShown && !untracked(pageShown))) return;
      const id = untracked(rows)[place.index];
      if (id) rememberScroll(memoryKey, { y, selection: now, anchor: { id, offset: place.offset } });
    });
  }
  // What the list's reports mean for following and the remembered place.
  function reported(event: ScrollEvent) {
    const distance = Math.max(0, event.contentSize.height - event.offset.y - event.size.height);
    const known = last.view > 0;
    const resized = Math.abs(event.size.height - last.view) > 0.5 || Math.abs(event.contentSize.height - last.content) > 0.5;
    // Pulled up by a content now too short for where the list was: it rests at the new end. A
    // list further up than that was moved by the reader, whatever the content did meanwhile (a
    // jump of several screens has rows measured on its way, and the content a little shorter).
    const end = event.contentSize.height - event.size.height;
    const clamped = last.offset > end + 0.5 && event.offset.y >= end - 0.5;
    const movedUp = known && !clamped && event.offset.y < last.offset - 0.5;
    const pulledToEnd = known && !untracked(following) && clamped && event.contentSize.height < last.content - 0.5;
    if (distance <= HISTORY_FOLLOW_THRESHOLD) following.set(true);
    else if (movedUp) following.set(false);
    else if (known && resized && untracked(following)) {
      jump?.programmatic();
      list?.scrollToEnd({ animated: false });
    }
    last = { offset: event.offset.y, view: event.size.height, content: event.contentSize.height };
    props.onScrollFromEnd?.(distance, event.size.height);
    if (list) savePlace(list, event.offset.y, pulledToEnd);
  }
  // With the jump button the list reports each frame, for the button to hide the moment it must.
  // Everything else hears it as before, at most every REPORT_MS and where it came to rest, as the
  // list's own `scrollEventThrottle` would: the first at once, then the latest when it is due.
  let reportedAt = 0;
  let due: ScrollEvent | null = null;
  let dueTimer: ReturnType<typeof setTimeout> | undefined;
  const dropDue = () => {
    if (dueTimer) clearTimeout(dueTimer);
    dueTimer = undefined;
    due = null;
  };
  const reportDue = () => {
    const event = due;
    dropDue();
    if (!event) return;
    reportedAt = Date.now();
    reported(event);
  };
  function report(event: ScrollEvent) {
    due = event;
    const wait = reportedAt + REPORT_MS - Date.now();
    if (wait <= 0 || wait > REPORT_MS) reportDue();
    else dueTimer ??= setTimeout(reportDue, wait);
  }
  let endMark: ViewRef | undefined;
  /** Where the list's end is below its own (the end mark's place, and the footer's room under it). */
  async function measureEnd() {
    const node = list;
    const mark = endMark;
    if (!node || !mark) return null;
    const [view, end] = await Promise.all([node.measure(), mark.measure()]);
    if (!view || !end || list !== node) return null;
    const viewport = view.bounds.size.height;
    const foot = end.pagePosition.y + end.bounds.size.height + untracked(() => props.endInset ?? 0);
    return { distance: Math.max(0, foot - view.pagePosition.y - viewport), viewport };
  }
  /** The list holds the keyboard's focus, after the button did (no stop of Tab otherwise). */
  const holdsFocus = signal(false);
  if (jump) {
    // Messages coming and going, and the older-messages row.
    effect(() => {
      void shown();
      void props.hasOlder;
      untracked(jump.changed);
    });
    effect(() => {
      if (!props.loading) return;
      untracked(() => {
        dropDue();
        jump.detach();
      });
    });
    cleanup(() => {
      dropDue();
      jump.detach();
    });
  }
  /** The reader's input on this list (not on a scroller inside it, which reports its own drags). */
  const readerInput = jump && {
    onScrollDragStart: (event: { offset: { y: number } }) => jump.input({ type: "drag-start", offset: event.offset.y }),
    onScrollDragEnd: (event: { offset: { y: number } }) => jump.input({ type: "drag-end", offset: event.offset.y }),
    onMomentumStart: () => jump.input({ type: "momentum-start" }),
    onMomentumEnd: (event: { offset: { y: number } }) => jump.input({ type: "momentum-end", offset: event.offset.y }),
    onScrollEnd: (event: { offset: { y: number } }) => jump.input({ type: "scroll-end", offset: event.offset.y }),
  };
  // Only observed: a scroll view that listens to the wheel still scrolls.
  const onWheel = (event: WheelEvent) => {
    const { x, y } = event.delta;
    if (!y || Math.abs(x) > Math.abs(y) || event.modifiers.control || event.modifiers.shift) return;
    jump?.input({ type: "pulse", way: y > 0 ? 1 : -1, now: Date.now() });
  };
  // Of the focus in the list: a text field has its keys to itself.
  const onKeyDown = (event: KeyEvent) => {
    const { control, alt, platform, shift } = event.modifiers;
    if (event.defaultPrevented || control || alt || platform) return;
    const way = scrollKeyWay(event.key, Boolean(shift));
    if (way) jump?.input({ type: "pulse", way, now: Date.now() });
  };
  return (
    <If when={!props.loading} else={<Skeleton label={props.loadingText} />}>
      <List
        {...(readerInput ?? {})}
        ref={(node: ListRef) => {
          // Before the first frame: the conversation opens at its newest message, its end shown.
          node.scrollToEnd({ animated: false });
          following.set(true);
          list = node;
          last = { offset: 0, view: 0, content: 0 };
          dropDue();
          holdsFocus.set(false);
          jump?.attach({
            measure: measureEnd,
            following: () => untracked(following),
            follow() {
              // The reader chose the newest message: no remembered place comes back over it.
              stopRestore();
              awaiting = false;
              reapply = null;
              dropDue();
              following.set(true);
            },
            focus() {
              holdsFocus.set(true);
              node.focus();
            },
          });
          props.onListRef?.(node);
          restorePlace();
        }}
        each={rows()}
        keyExtractor={(id) => id}
        // Not `inverted`: an inverted list keeps its distance from the bottom, so a reply growing
        // below the viewport (the running one, read from its start) pushed what was on screen up.
        // This list follows the end only while it is at it (or within the threshold, where a
        // return to the newest message resumes following); scrolled further up, what is on screen
        // stays where it is, whether rows above it, below it or across its bottom edge change.
        // `following` turns the following off while scrolled up (see above).
        maintainVisibleContentPosition={following() ? { autoscrollToBottomThreshold: HISTORY_FOLLOW_THRESHOLD } : undefined}
        // Close to a typical turn (a sent message is ~110pt, a reply 150 to 600), so the scroll bar
        // and jumps are right before rows are measured.
        estimatedItemSize={180}
        keyboardDismissMode="on-drag"
        scrollbar={SCROLLBAR}
        scrollEventThrottle={jump?.enabled() ? 0 : REPORT_MS}
        onScroll={(event) => {
          if (!jump || !untracked(jump.enabled)) {
            dropDue();
            reported(event);
            return;
          }
          jump.scrolled({ offset: event.offset.y, viewport: event.size.height, content: event.contentSize.height });
          report(event);
        }}
        onWheel={jump?.enabled() ? onWheel : undefined}
        onKeyDown={jump?.enabled() ? onKeyDown : undefined}
        focusable={holdsFocus() || undefined}
        focusVisibleStyle={jump ? { boxShadow: `inset 0 0 0 2px ${String(token("blue"))}` } : undefined}
        onBlur={jump ? () => holdsFocus.set(false) : undefined}
        onLayout={jump ? ({ bounds }) => jump.resized(bounds.size.height) : undefined}
        class="flex-1"
        // The Vue history: 20pt around the conversation and between turns; above the oldest
        // message, room for the panel toggle.
        contentStyle={{ paddingTop: props.topInset ?? 20, paddingBottom: props.endInset ?? 0, paddingLeft: chatGutter(), paddingRight: chatGutter(), gap: HISTORY_GAP }}
        testID="chat-history"
        header={() => (
          <If when={props.hasOlder}>
            <OlderBoundary
              label={props.olderLabel}
              loadingLabel={props.olderLoadingLabel}
              loading={props.loadingOlder}
              onPress={props.onLoadOlder}
            />
          </If>
        )}
        // The end mark: nothing to see, one gap under the newest message (its room), where the list
        // ends but for what covers its foot.
        footer={() => <View accessibilityElementsHidden class="h-0" ref={(ref: ViewRef) => (endMark = ref)} />}
        empty={() => (
          <View class="w-full max-w-[832px] self-center py-6">
            <Text class="text-base text-(--text-base) text-muted-foreground">{props.emptyText}</Text>
          </View>
        )}
      >
        {(id) => {
          // A cell still bound to a message just removed keeps showing it until it is bound again.
          const item = computed<HistoryItem | undefined>((previous) => byID().get(id()) ?? previous);
          return (
            <ChatHistoryItem
              item={item() as HistoryItem}
              ctx={props.ctx}
              arriving={arriving}
              onRowLayout={jump?.changed}
              rowRef={props.onRowRef ? (ref) => props.onRowRef?.(ref, id) : undefined}
            />
          );
        }}
      </List>
    </If>
  );
}
