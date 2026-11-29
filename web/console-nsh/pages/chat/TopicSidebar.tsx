// The topic list beside the conversation (the whole screen on phones): its views (by date, by tag,
// the agents' topics, the TODO items' runs with their running count), a search on the loaded
// topics' titles, foldable groups, each topic with its icon, title and activity mark, and older
// topics on demand (the last row, `olderRow`). Metrics from the Vue
// console's ChatView.css / common.css (`.chat-topic-*`, `.workspace-sidebar-*`): a 57pt head, rows
// 40pt tall 2pt apart (44 on phones) with a 20pt icon and a 14pt title (15 on mobile) that fades
// where it is cut, group labels in mono caps with a hairline running out to the right, one
// selection highlight that glides between rows, and calm hover fills.
//
// The rows are an `Each` in a scroll view rather than a virtualized List: a sidebar holds dozens of
// topics (older ones load on demand), and the sliding highlight must share the rows' parent to
// measure them and move with them. A topic in the tag view can be dragged onto a tag group to add
// that tag (./topicDrag.ts), the groups it can go to outlined meanwhile: with a mouse straight away,
// on a touch screen once a finger has rested on it (a swipe stays the list's scroll).
import { cleanup, Image, Scroll, signal, Text, token, untracked, View, type InputRef, type ScrollRef, type ViewRef } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { BackButton, BAR_ICON_SIZE, CIRCLE_BUTTON_ON_FILL, circleButtonClass, Icon, Spinner, StatusMark, Tip, TipButton } from "../../components/ui";
import { ContactAvatar } from "../../components/shared/ContactAvatar";
import { gutterX, IndexSearch } from "../../components/knowledge/parts";
import { FadeText } from "../../components/motion/FadeText";
import { AdjustingClock, type ClockProbe } from "../../components/motion/AdjustingClock";
import { createScrollEdges, SCROLLBAR } from "../../components/motion/ScrollEdges";
import { createSlidingSelection } from "../../components/motion/SlidingSelection";
import { sagHalf, SagRule } from "../../components/motion/Sag";
import { t } from "../../components/chat/i18n";
import { ChatLoadError } from "../../components/chat/ChatLoadError";
import { normalizeTopicID } from "../../lib/core/chat-task-history.js";
import type { ChatController, SidebarView, TopicRow } from "./chatController";
import { BarRoom, glassBarClass, glassBarStyle, underBar } from "../../components/frame/glassBar";
import { MobileBarSpacer } from "../../components/frame/mobileBar";
import { listTitleSize } from "../../components/frame/metrics";
import { createPullSearch } from "../../components/shared/pullSearch";
import { createTopicDrag } from "./topicDrag";
import { provideShortcut, shortcutLabel } from "../../lib/shortcuts";
import { useScrollMemory } from "../../lib/scrollMemory";
import { ChatModeMenu } from "../../components/chat/ChatModeMenu";
import { boundsFrame, createPartProbe, type LayoutBounds, type PartFrame, type PartLayoutListener } from "../../components/shared/partProbe";

// A view toggle in the head: the standard round icon button (circleButtonClass, 38pt) with a 16pt
// icon (BAR_ICON_SIZE, a regular icon-only Button's), the buttons flush; on, a blue icon on a blue
// tint. While TODO runs are running, the
// TODO toggle's alarm clock has its hands turning, as a clock's do while it is being set
// (components/motion/AdjustingClock.tsx), in place of a loading look: no busy beam or hairline (the
// plain button's, FT61) and no ring off the icon's corner, so the square keeps its size, fill and
// icon. It stays enabled: running is a status, not a pending press (a press only switches the list,
// nothing is sent). The count is in its name and tooltip. Exported for
// tests/fixtures/cron-toggle-app.tsx.
export function ViewToggle(props: {
  icon: "PhRobot" | "PhAlarm" | "PhTag";
  label: string;
  title: string;
  active: boolean;
  running?: boolean;
  onPress: () => void;
  testID: string;
  /** Its centre along the head, for the head's sag. */
  onCenter?: (x: number) => void;
  /** Its frame in the head, and its icon's in it (the sidebar's `onPartLayout`). */
  onFrame?: (event: LayoutBounds) => void;
  onIconFrame?: (event: LayoutBounds) => void;
  /** Hears how to read the alarm clock's hands (tests). */
  clockProbe?: (read: ClockProbe) => void;
}) {
  const color = () => (props.active ? "blue" : "subtle");
  return (
    <TipButton
      selected={props.active}
      onPress={props.onPress}
      onLayout={(event) => {
        props.onCenter?.(event.bounds.origin.x + event.bounds.size.width / 2);
        props.onFrame?.(event);
      }}
      accessibilityLabel={props.label}
      testID={props.testID}
      tooltip={<Tip text={props.title} />}
      class={`${circleButtonClass()} selected:${CIRCLE_BUTTON_ON_FILL}`}
    >
      {props.icon === "PhAlarm" ? (
        <AdjustingClock
          adjusting={!!props.running}
          size={BAR_ICON_SIZE}
          color={color()}
          testID="chat-cron-clock"
          adjustingTestID="chat-cron-running"
          probe={props.clockProbe}
          onLayout={props.onIconFrame}
        />
      ) : (
        <Icon name={props.icon} size={BAR_ICON_SIZE} color={color()} onLayout={props.onIconFrame} />
      )}
    </TipButton>
  );
}

// The topic's status mark (7pt): filled blue once a task finished and until the topic is viewed,
// filled orange while a task waits for the person (an approval, or the answer to its question),
// the turning ring while one runs.
function StatusDot(props: {
  status: string;
  label: string;
  class?: string;
  testID?: string;
  ref?: (node: ViewRef) => void;
  onLayout?: () => void;
}) {
  return (
    <View
      // A callback, never `ref={props.ref}`: with no ref passed (no `onPartLayout`), the compiled
      // `ref={props.ref}` assigns the node to `props.ref`, which the web runtime refuses ("Cannot
      // redefine property: ref"): mounting a status mark threw and the list froze (the TODO view
      // opened while a run went on kept showing the date list). Headless tests (QuickJS) never threw.
      ref={(node: ViewRef) => props.ref?.(node)}
      onLayout={props.onLayout}
      role="image"
      accessibilityLabel={props.label}
      tooltip={<Tip text={props.label} />}
      class={`size-[7px] ${props.class ?? ""}`}
      testID={props.testID ?? `chat-topic-status-${props.status}`}
    >
      <StatusMark
        state={props.status === "running" ? "running" : props.status === "pending" || props.status === "waiting" ? "pending" : "on"}
        size={7}
      />
    </View>
  );
}

// A foldable group's heading, a toggle: its caret, icon, label, count and hairline sit in the
// middle of its hover fill, 7pt above and below (the static heading's 10 and 4 together, so the
// list keeps its rhythm). Exported for tests/topic-group-heading.test.tsx.
export const TOPIC_GROUP_TOGGLE_CLASS =
  "mt-1.5 flex-row items-center gap-2.5 rounded-(--radius) py-[7px] pl-3.5 pr-3.5 transition-colors duration-[180ms] hover:bg-hover-soft";

/** A topic row's title type: 14pt on a 20pt line, 15 on 22 on mobile. Exported for
 * tests/list-title-size.test.tsx. */
export const topicTitleClass = (mobile: boolean) =>
  `${listTitleSize(mobile)} ${mobile ? "leading-(--leading-22)" : "leading-(--leading-20)"} tracking-[-0.025em] text-foreground`;

// The head's last button (New, or the tag toggle where a phone's New floats over the list) ends the
// right inset in from the sidebar's right edge: on a phone the pages' phone gutter (`gutterX`), the
// head's own padding; on a desktop the list's 16pt gutter, so the button ends where the rows do.
// Its 14pt icon sits in the middle
// of its 38pt square, and every row's 7pt status mark is centred under that icon: the marks' axis
// lies the inset and half a button in from the edge. A row's right padding is that axis less half
// a mark, the row's 1pt border and, on a desktop, the list's 16pt gutter (phone rows run edge to
// edge). Centres, not edges: with the mark's and the button's right edges flush the mark sat 15.5pt
// right of the icon. A title ends 10pt before its mark (the row's gap), or where the mark would end.
export const TOPIC_ROW_BORDER = 1;
export const TOPIC_LIST_GUTTER = 16;
/** The head's buttons: 38pt squares, their icon in the middle. */
export const TOPIC_HEAD_BUTTON = 38;
/** A row's status mark (StatusDot). */
export const TOPIC_STATUS_SIZE = 7;
const DESKTOP_RIGHT_INSET = TOPIC_LIST_GUTTER;

/** How far the head's last button ends in from the sidebar's right edge. */
export function topicRightInset(mobile: boolean): number {
  return mobile ? gutterX() : DESKTOP_RIGHT_INSET;
}

/** How far the axis the last button's icon and the rows' status marks are centred on lies in from the sidebar's right edge. */
export function topicStatusAxisInset(mobile: boolean): number {
  return topicRightInset(mobile) + TOPIC_HEAD_BUTTON / 2;
}

/** A topic row's right padding, so its status mark is centred on `topicStatusAxisInset`. */
export function topicRowPaddingRight(mobile: boolean): number {
  return topicStatusAxisInset(mobile) - TOPIC_STATUS_SIZE / 2 - (mobile ? 0 : TOPIC_LIST_GUTTER) - TOPIC_ROW_BORDER;
}

/** The head's buttons, as `onPartLayout` names them (`head-<key>`, `head-<key>-icon`). */
type HeadKey = "agents" | "cron" | "tags" | "new";

/** A part's frame on the page, for `onPartLayout`. */
export type TopicPartFrame = PartFrame;

export function TopicSidebar(props: {
  c: ChatController;
  class?: string;
  /** Its motion as a phone's pane (ChatPage), and whether it is going out (inert, hidden from assistive tech). */
  style?: Record<string, unknown>;
  hidden?: boolean;
  /** Hears where parts lie on the page (tests): `sidebar`, `head-action` (the head's last button),
   * `head-icon` (its icon), `head-<agents|cron|tags|new>` and `head-<…>-icon` (each head button and
   * its icon), `status-<topic id>`, `title-<topic id>`, and `older`, `older-icon` and `older-label`
   * (the load-older row, its icon's box and its label). */
  onPartLayout?: PartLayoutListener;
  /** Solo's dashboard as a phone's right sheet (ChatPage): the dashboard's list, from the sheet's top. */
  sheet?: boolean;
  /** A thread's row pressed there: the page closes the sheet, then opens the thread. */
  onChooseTopic?: (id: string) => void;
}) {
  const c = props.c;
  // Solo's dashboard (the column at the right of Solo's own conversation) has no head, only the
  // head's room: the chat page's toolbar pill lies over its top right corner. Its
  // threads listed at an open thread's left have the way back to Solo only: no title, mode menu,
  // view toggle or New, which are the topic list's.
  const dashboard = () => Boolean(props.sheet) || c.soloThreadsAtRight();
  const view = () => c.topicSidebarView();
  const toggle = (next: SidebarView) => c.setTopicSidebarView(view() === next ? "date" : next);
  const edges = createScrollEdges({ start: false });
  // Where the list is scrolled, across visits of the page.
  const memory = useScrollMemory({ column: 2, area: "topics", ready: () => !(props.c.topicsLoading() && props.c.topicRows().length === 0) });
  // Where each view toggle sits along the head, for the sag under the one that is on.
  const toggleCenters = signal<Partial<Record<SidebarView, number>>>({});
  const placeToggle = (key: SidebarView) => (x: number) => {
    if (toggleCenters()[key] !== x) toggleCenters.set({ ...toggleCenters(), [key]: x });
  };
  const sagCenter = () => (view() === "date" ? null : toggleCenters()[view()] ?? null);
  const activeKey = () => {
    const active = c.topicRows().find((row) => row.kind === "topic" && c.topicIsActive(row.topic));
    return active ? active.key : null;
  };
  const selection = createSlidingSelection(activeKey);
  const rowsInset = signal(0);
  const drag = createTopicDrag({
    rows: () => c.topicRows(),
    contentInset: rowsInset,
    enabled: () => view() === "tags",
    canDrop: (topic, group) => c.topicCanDrop(topic, group),
    drop: (topic, group) => void c.dropTopicOnGroup(topic, group),
  });
  // Rows are 40pt (44 on phones, a touch target), 2pt apart.
  const rowHeight = () => (c.mobileMode() ? "min-h-11" : "min-h-10");
  // On a phone the topics are a page of their own and take the pages' phone gutter (Contacts, TODO):
  // the title at the page's 12pt, rows edge to edge with their content 12pt in, group labels at 14.
  // The desktop sidebar keeps its 16pt list gutter and 25.6pt title. The rows' right padding comes
  // from the shared axis (above), so their status marks are centred under the head's last icon.
  const rowPadding = () => (c.mobileMode() ? "pl-3" : "pl-3.5");
  const rightInset = () => topicRightInset(c.mobileMode());
  // The probe for `onPartLayout`: a view's frame on the page as it lays out. The head's buttons
  // take no ref: each one's frame in the head row, and its icon's in it, are placed from the row's.
  const parts = createPartProbe(() => props.onPartLayout);
  const probe = parts.probe;
  let headRow: ViewRef | undefined;
  const headParts: Partial<Record<HeadKey, { button?: PartFrame; icon?: PartFrame }>> = {};
  const headIcon = (key: HeadKey) => () => {
    const part = headParts[key];
    return part?.button && part.icon ? { ...part.icon, x: part.button.x + part.icon.x, y: part.button.y + part.icon.y } : undefined;
  };
  const reportHead = (key: HeadKey, last: () => boolean) => {
    parts.report(`head-${key}`, headRow, () => headParts[key]?.button);
    parts.report(`head-${key}-icon`, headRow, headIcon(key));
    if (!last()) return;
    parts.report("head-action", headRow, () => headParts[key]?.button);
    parts.report("head-icon", headRow, headIcon(key));
  };
  const headButtonLayout = (key: HeadKey, last: () => boolean) => (event: LayoutBounds) => {
    (headParts[key] ??= {}).button = boundsFrame(event);
    reportHead(key, last);
  };
  const headIconLayout = (key: HeadKey, last: () => boolean) => (event: LayoutBounds) => {
    (headParts[key] ??= {}).icon = boundsFrame(event);
    reportHead(key, last);
  };
  // Each row's view by its key, the list and its content: loading older topics keeps the reader's
  // place (`loadOlder`).
  const rowRefs = new Map<string, ViewRef>();
  const keepRowRef = (key: string) => (node: ViewRef) => {
    rowRefs.set(key, node);
    cleanup(() => {
      if (rowRefs.get(key) === node) rowRefs.delete(key);
    });
  };
  let listRef: ScrollRef | undefined;
  let contentRef: ViewRef | undefined;
  // Older topics come in where the load-older row was, under the last row. Some go higher up (an
  // old pinned topic joins the pinned group at the top, a tagged one its tag's group): the list
  // then scrolls by what grew above that last row, so the rows on screen stay where they were.
  const loadOlder = async () => {
    if (untracked(c.topicsLoadingOlder) || untracked(c.topicsLoading)) return;
    const rows = untracked(c.topicRows);
    const anchor = rows.length ? rows[rows.length - 1].key : "";
    // Where the row is in the list's content, and how far the list is scrolled (the content's top
    // above the viewport's: measured, as the throttled scroll events may not have told the last
    // offset). The row by its key each time: its view may be a new one once the page is in.
    const place = async () => {
      const [row, content, list] = await Promise.all([rowRefs.get(anchor)?.measure(), contentRef?.measure(), listRef?.measure()]);
      if (!row || !content || !list) return null;
      return { y: row.pagePosition.y - content.pagePosition.y, offset: list.pagePosition.y - content.pagePosition.y };
    };
    // Measured before the page is asked for: the commands go in order with the changes.
    const before = place();
    const landed = await c.loadOlderTopics();
    const was = await before;
    if (!landed || !was) return;
    const now = await place();
    if (!now || Math.abs(now.y - was.y) < 0.5) return;
    listRef?.scrollTo({ y: now.offset + now.y - was.y, animated: false });
  };

  // The search is the list's first view, scrolling with it, never the head's (the head keeps the
  // title and its buttons). On a touch phone it hides until the list is pulled down from its top;
  // on a desktop (and a desktop's window narrowed to the phone layout) it always shows.
  const pull = createPullSearch({
    query: () => c.topicSearch(),
    revealed: c.topicSearchRevealed,
    // In the sheet the search is there from the start, as in the wide window's dashboard: a pull
    // to find it would be a pull on a sheet.
    mobile: () => c.mobileMode() && !props.sheet,
    label: t("chat_topics_search"),
  });
  // The search: the loaded topics of this view whose title holds the text, as it is typed. The
  // index search Contacts has too (same field, gutters and room around it); it aligns with the
  // rows. Escape empties it.
  let searchField: InputRef | undefined;
  const search = () => (
    <IndexSearch
      value={c.topicSearch()}
      onChange={(value) => c.setTopicSearch(value)}
      placeholder={t("chat_topics_search")}
      mobile={c.mobileMode()}
      testID="chat-topics-search"
      inputRef={(node) => {
        searchField = node;
      }}
    />
  );
  // Its keyboard shortcut (lib/shortcuts.ts) shows the search (on a touch phone it may still be
  // hidden) and focuses it once it is there.
  provideShortcut(
    "chat.searchTopics",
    () => {
      pull.reveal();
      setTimeout(() => searchField?.focus(), 0);
    },
    () => c.consoleTopicsEnabled(),
  );

  // A topic's row. The view around it takes the drag and reports the frame the sliding selection
  // and the drop zones are placed from; while dragged it follows the pointer on a card of its own,
  // and while a dropped tag saves it is dimmed. Letting go of a topic a finger lifted opens nothing.
  const topicRow = (row: () => Extract<TopicRow, { kind: "topic" }>) => {
    const key = row().key;
    const placeSelection = selection.track(key);
    const placeDrop = drag.track(key);
    return (
      <View
        {...drag.handlers(row)}
        ref={keepRowRef(key)}
        onLayout={(event) => {
          placeSelection(event);
          placeDrop(event);
        }}
        class={`mt-0.5 rounded-(--radius) ${drag.lifted(key) ? "bg-card shadow-md" : ""} ${c.topicTagSaving(row().topic) ? "opacity-60" : ""}`}
        style={drag.liftStyle(key)}
        testID={`chat-topic-row-${normalizeTopicID(row().topic?.id)}`}
      >
        <TipButton
          selected={c.topicIsActive(row().topic)}
          onPress={() => {
            if (drag.pressTaken(key)) return;
            if (props.onChooseTopic) props.onChooseTopic(String(row().topic?.id || ""));
            else c.selectTopic(row().topic?.id);
          }}
          accessibilityLabel={c.topicTitle(row().topic)}
          testID={`chat-topic-${normalizeTopicID(row().topic?.id)}`}
          tooltip={c.topicTimeLabel(row().topic) && !drag.hidesTip(key) && !c.soloMode() ? <Tip text={c.topicTimeLabel(row().topic)} /> : undefined}
          class={`${rowHeight()} flex-row items-center gap-2.5 rounded-(--radius) border border-transparent py-2 ${rowPadding()} transition-colors duration-[180ms] hover:bg-hover-soft`}
          style={{ paddingRight: topicRowPaddingRight(c.mobileMode()) }}
        >
          <If
            when={view() === "agents"}
            else={
              <If
                when={c.isCronTopicID(row().topic?.id) && !row().topic?.icon}
                else={
                  <Image class="overflow-hidden"
                    src={c.topicIcon(row().topic)}
                    accessibilityElementsHidden
                    style={{ width: 20, height: 20, tintColor: token("subtle") as string }}
                  />
                }
              >
                <Icon name="PhAlarm" size={20} color="subtle" />
              </If>
            }
          >
            <ContactAvatar
              item={c.topicAgentContact(row().topic)}
              imageURL={c.topicAgentAvatar(row().topic)}
              name={c.topicTitle(row().topic)}
              endpointRef={c.submitEndpointRef()}
              class="size-6"
            />
          </If>
          <View class="flex-1 gap-px" {...probe(() => `title-${normalizeTopicID(row().topic?.id)}`)}>
            <FadeText text={c.topicTitle(row().topic)} class={topicTitleClass(c.mobileMode())} noTooltip />
            <If when={c.isCronTopicID(row().topic?.id)}>
              <FadeText text={c.cronTopicModel(row().topic)} class="font-mono text-xs text-(--text-xs) text-muted-foreground" noTooltip />
            </If>
            {/* Solo's list: a thread's state, or when it last changed, under its title. */}
            <If when={c.soloMode() && c.soloThreadNote(row().topic)}>
              <FadeText
                text={c.soloThreadNote(row().topic)}
                class="text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground"
                noTooltip
                testID={`chat-solo-thread-note-${normalizeTopicID(row().topic?.id)}`}
              />
            </If>
          </View>
          {/* A work thread Solo started is marked as such, where other topics are listed too. */}
          <If when={c.topicStartedFromSolo(row().topic) && !c.soloMode()}>
            <View role="image" accessibilityLabel={t("chat_topic_from_solo")} tooltip={<Tip text={t("chat_topic_from_solo")} />} testID={`chat-topic-from-solo-${normalizeTopicID(row().topic?.id)}`}>
              <Icon name="PhArrowsSplit" size={13} color="muted-foreground" />
            </View>
          </If>
          <If when={c.topicActivityState(row().topic)}>
            <StatusDot
              status={c.topicActivityState(row().topic)}
              label={c.topicActivityLabel(row().topic)}
              {...probe(() => `status-${normalizeTopicID(row().topic?.id)}`)}
            />
          </If>
        </TipButton>
      </View>
    );
  };

  // The last row while the agent has older topics: a press loads the next page (never on its own),
  // and its topics come in where it was. It is drawn as a topic row is (the rows' height, inset,
  // corners, 20pt icon box and title type, the same hover fill) in the quieter muted ink, so it
  // reads as the list's end rather than a form button under it; the keyboard's focus shows as a
  // fill. Loading, the clock gives way to the spinner and the label stays: busy for assistive tech
  // (keeping the focus), and a press (or a key) does nothing. Failed, it says so in the danger ink
  // with a warning mark, the reason in its tooltip and description, and a press tries the page
  // again. While the first page reloads it takes no press. With no older page left it goes, and
  // its room with it.
  const olderRow = () => {
    const loading = () => c.topicsLoadingOlder();
    const failed = () => !loading() && !!c.topicsOlderError();
    const refreshing = () => !loading() && c.topicsLoading();
    // Failed, the words are short enough for a narrow sidebar's one line (the row keeps its
    // height); its name says the whole of it.
    const label = () => (failed() ? t("chat_topics_load_older_retry") : t("chat_topics_load_older"));
    const name = () => (loading() ? t("chat_topics_loading_older") : failed() ? t("chat_topics_load_older_failed") : t("chat_topics_load_older"));
    return (
      <View
        role="button"
        onPress={() => {
          if (!loading() && !refreshing()) void loadOlder();
        }}
        accessibilityLabel={name()}
        accessibilityDescription={failed() ? c.topicsOlderError() : undefined}
        // Busy, not disabled: a disabled view lets go of the keyboard's focus (to the page), and a
        // keyboard user would start over from the top. Its presses are ignored instead.
        accessibilityState={{ busy: loading(), disabled: refreshing() }}
        android={{ accessibilityLiveRegion: "polite" }}
        tooltip={failed() ? <Tip text={c.topicsOlderError()} /> : undefined}
        class={`${rowHeight()} mt-0.5 flex-row items-center gap-2.5 rounded-(--radius) border border-transparent py-2 ${rowPadding()} transition-colors duration-[180ms] focus-visible:bg-hover ${
          loading() || refreshing() ? "" : "hover:bg-hover-soft active:bg-hover"
        } ${refreshing() ? "opacity-60" : ""}`}
        style={{ paddingRight: topicRowPaddingRight(c.mobileMode()) }}
        testID="chat-topics-load-older"
        {...probe(() => "older")}
      >
        {/* Clipped: an icon's 256pt SVG would count its natural size into the list's scroll extent,
            past its end (as the last row, the list then scrolled on into nothing, and shrank back
            the moment the spinner took the icon's place). */}
        <View class="size-5 items-center justify-center overflow-hidden" accessibilityElementsHidden {...probe(() => "older-icon")}>
          <If
            when={loading()}
            else={
              <If when={failed()} else={<Icon name="PhClockCounterClockwise" size={18} color="muted-foreground" testID="chat-topics-load-older-icon" />}>
                <Icon name="PhWarningCircle" size={18} color="danger" testID="chat-topics-load-older-failed" />
              </If>
            }
          >
            <View testID="chat-topics-load-older-loading">
              <Spinner size={16} />
            </View>
          </If>
        </View>
        <View class="flex-1" {...probe(() => "older-label")}>
          <Text class={`${listTitleSize(c.mobileMode())} ${c.mobileMode() ? "leading-(--leading-22)" : "leading-(--leading-20)"} tracking-[-0.025em] ${failed() ? "text-danger" : "text-muted-foreground"}`}>
            {label()}
          </Text>
        </View>
      </View>
    );
  };

  // A group's heading: a small mono label in caps, then a hairline that runs out to the list's
  // edge, fading (the Vue console's `.workspace-sidebar-divider`). A foldable group's is a toggle
  // with a caret, and its count while folded.
  const groupLabel = (row: () => Extract<TopicRow, { kind: "group" }>) => (
    <>
      <If when={row().collapsible}>
        <Icon name={row().collapsed ? "PhCaretRight" : "PhCaretDown"} size={11} color="muted-foreground" />
      </If>
      <If when={row().group.pinned} else={<If when={row().collapsible && !row().group.untagged}><Icon name="PhTag" size={12} color="muted-foreground" /></If>}>
        <Icon name="PhPushPin" size={12} color="muted-foreground" />
      </If>
      <Text
        class={`font-mono text-(--text-11) font-medium leading-(--leading-15-4) text-muted-foreground line-clamp-1 ${
          view() === "tags" ? "tracking-[0.02em]" : "uppercase tracking-[0.12em]"
        }`}
      >
        {row().group.label}
      </Text>
      <If when={(row().collapsible && row().collapsed) || row().group.count}>
        <Text class="font-mono text-(--text-11) leading-(--leading-15-4) text-muted-foreground">{String(row().group.topics.length)}</Text>
      </If>
      <View class="h-px flex-1 bg-linear-to-r from-line-soft to-transparent" />
    </>
  );

  // While a topic is dragged, the outline round a group it can be dropped on (dashed), filled while
  // it is over it (the Vue console's .is-drop-target and .is-drop-over): from the heading down to
  // the next group's, 3pt in at the top and the foot so neighbours' outlines stay apart.
  const DROP_OUTLINE = {
    none: "border-transparent",
    target: "border-dashed border-blue/45",
    over: "border-blue/45 bg-blue/10",
  } as const;
  const dropOutline = (row: () => Extract<TopicRow, { kind: "group" }>) => (
    <View
      accessibilityElementsHidden
      class={`absolute left-0 right-0 top-[3px] rounded-(--radius) border ${DROP_OUTLINE[drag.zoneState(row().group.key)]}`}
      style={{ height: Math.max(0, drag.zoneHeight(row().group.key) - 6), pointerEvents: "none" }}
      testID={
        drag.zoneState(row().group.key) === "none" ? `chat-topic-drop-zone-${row().group.key}` : `chat-topic-drop-${drag.zoneState(row().group.key)}-${row().group.key}`
      }
    />
  );

  const groupRow = (row: () => Extract<TopicRow, { kind: "group" }>) => (
    <View onLayout={drag.track(row().key)} ref={keepRowRef(row().key)}>
      {dropOutline(row)}
      {groupHeading(row)}
    </View>
  );

  const groupHeading = (row: () => Extract<TopicRow, { kind: "group" }>) => (
    <If
      when={row().collapsible}
      else={<View class="flex-row items-center gap-2.5 pb-1 pl-3.5 pr-3.5 pt-2.5">{groupLabel(row)}</View>}
    >
      <TipButton
        onPress={() => c.toggleTopicGroup(row().group)}
        accessibilityLabel={row().group.label}
        tooltip={<Tip text={row().collapsed ? t("chat_topics_group_expand") : t("chat_topics_group_collapse")} />}
        testID={`chat-topic-group-${row().group.key}`}
        class={TOPIC_GROUP_TOGGLE_CLASS}
      >
        {groupLabel(row)}
      </TipButton>
    </If>
  );

  return (
    <View
      class={`bg-sidebar ${props.class ?? ""}`}
      style={props.style}
      accessibilityElementsHidden={props.hidden || undefined}
      importantForAccessibility={props.hidden ? "no-hide-descendants" : undefined}
      testID="chat-topic-sidebar"
      {...probe(() => "sidebar")}
    >
      {/* The head: the title on the left, the view toggles and New at the right, the last button
          ending at the right inset, its icon centred over the rows' status marks. The search is
          the list's, on a phone and a desktop alike. The hairline under the head shows once topics
          have scrolled beneath, and sags softly under the view toggle that is on
          (design/ui-refresh.html §1). Where the window draws glass the head is glass, and the
          topics run on under it (components/frame/glassBar.tsx). */}
      <If when={!dashboard()}>
      <View class={`relative z-10 ${glassBarClass()}`} style={glassBarStyle()}>
        <View
          ref={(node: ViewRef) => {
            headRow = node;
          }}
          // Solo's list has the way back only, its button starting where the search field does.
          class={`h-[57px] flex-row items-center ${c.mobileMode() ? "" : c.soloMode() ? "pl-4" : "pl-[25.6px]"}`}
          style={c.mobileMode() ? { paddingLeft: gutterX(), paddingRight: rightInset() } : { paddingRight: rightInset() }}
        >
          <View class="mr-3 flex-1 flex-row items-center gap-1">
            {/* Solo mode with a thread open: the way back to Solo's conversation. */}
            <If when={c.soloMode() && !c.soloConversationShown() && !c.mobileMode()}>
              <BackButton title={t("chat_back_to_solo")} onPress={() => c.leaveConversation()} testID="chat-solo-back" />
            </If>
            <If when={!c.soloMode()}>
            <View class="min-h-6 justify-center" onPress={() => c.clickTopicSidebarTitle()} testID="chat-topics-title">
              <Text class="text-xl text-(--text-xl) leading-(--leading-24) tracking-[-0.03em] text-foreground" role="header">
                {c.soloMode() ? t("chat_solo_threads_title") : t("chat_topics_title")}
              </Text>
            </View>
            {/* Solo or Topics, where the runtime has Solo. */}
            <If when={c.soloTopic() !== null}>
              <ChatModeMenu testID="chat-mode-menu" />
            </If>
            </If>
          </View>
          <If when={(c.agentTopics().length > 0 || view() === "agents") && !c.soloMode()}>
            <ViewToggle
              icon="PhRobot"
              label={t("chat_topics_view_agents")}
              title={view() === "agents" ? t("chat_topics_view_date") : t("chat_topics_view_agents")}
              active={view() === "agents"}
              onPress={() => toggle("agents")}
              testID="chat-topics-view-agents"
              onCenter={placeToggle("agents")}
              onFrame={headButtonLayout("agents", () => false)}
              onIconFrame={headIconLayout("agents", () => false)}
            />
          </If>
          {/* Solo mode lists Solo's threads only: the scheduled topics and the tag view are Topics mode's. */}
          <If when={!c.soloMode()}>
            <ViewToggle
              icon="PhAlarm"
              label={c.cronToggleLabel()}
              title={c.cronToggleTitle()}
              active={view() === "cron"}
              running={c.cronRunning() > 0}
              onPress={() => toggle("cron")}
              testID="chat-topics-view-cron"
              onCenter={placeToggle("cron")}
              onFrame={headButtonLayout("cron", () => false)}
              onIconFrame={headIconLayout("cron", () => false)}
            />
            <ViewToggle
              icon="PhTag"
              label={t("chat_topics_view_tags")}
              title={view() === "tags" ? t("chat_topics_view_date") : t("chat_topics_view_tags")}
              active={view() === "tags"}
              onPress={() => toggle("tags")}
              testID="chat-topics-view-tags"
              onCenter={placeToggle("tags")}
              onFrame={headButtonLayout("tags", () => c.mobileTopicSplitEnabled())}
              onIconFrame={headIconLayout("tags", () => c.mobileTopicSplitEnabled())}
            />
          </If>
          <If when={!c.mobileTopicSplitEnabled() && !c.soloMode()}>
            <TipButton
              onPress={() => c.startNewTopic()}
              accessibilityLabel={t("chat_topic_new")}
              tooltip={<Tip text={t("chat_topic_new")} shortcut={shortcutLabel("chat.newTopic")} />}
              testID="chat-topic-new"
              onLayout={headButtonLayout("new", () => true)}
              class={circleButtonClass()}
            >
              <Icon name="PhPlus" size={BAR_ICON_SIZE} color="subtle" onLayout={headIconLayout("new", () => true)} />
            </TipButton>
          </If>
        </View>
        <SagRule
          center={sagCenter}
          half={sagHalf(38)}
          color={edges.scrolled() ? String(token("line-faint")) : "rgba(0, 0, 0, 0)"}
          class="absolute -bottom-[6px] left-0 right-0 h-[7px]"
        />
      </View>
      </If>
      <Scroll
        class={`flex-1 ${c.topicsLoading() && !c.topicsFromLastTime() ? "opacity-70" : ""}`}
        testID="chat-topic-list"
        ref={(node: ScrollRef) => {
          listRef = node;
          memory.ref(node);
        }}
        onScroll={(event) => {
          edges.handlers.onScroll(event);
          drag.onScroll(event);
          memory.onScroll(event);
        }}
        onLayout={(event) => {
          edges.handlers.onLayout(event);
          drag.onViewportLayout(event);
        }}
        scrollEventThrottle={edges.handlers.scrollEventThrottle}
        style={{ ...edges.style(), ...(dashboard() ? {} : underBar()) }}
        contentClass="grow"
        scrollbar={SCROLLBAR}
        refreshIndicator={pull.indicator}
        refreshing={pull.refreshing()}
        onRefresh={pull.onRefresh}
        onScrollDragStart={pull.onDragStart}
        accessibilityActions={pull.actions()}
        onAccessibilityAction={pull.onAction}
      >
        <View
          class="grow"
          onLayout={edges.onContentLayout}
          ref={(node: ViewRef) => {
            contentRef = node;
          }}
        >
          {/* The head's room, inside the content the rows are placed in (the drag's `contentInset`). */}
          <If when={!dashboard()} else={<View class={props.sheet ? "h-3" : "h-[57px]"} testID="chat-solo-dashboard-top" />}>
            <BarRoom />
          </If>
          {/* The search (on a touch phone once pulled down): the list's first view, scrolling with
              it, at the head's foot while the list is at its top. It has its own gutter, so it sits
              outside the rows' one below. It stays while the topics load, fail or are none. */}
          <If when={pull.shown()}>{search()}</If>
          <If when={c.topicsLoading() && c.topicRows().length === 0}>
            <View testID="chat-topics-loading">
              <Spinner class="items-center py-3" />
            </View>
          </If>
          {/* The list failed to load (or to refresh: the topics already listed stay below). */}
          <If when={c.topicsLoadErrorInSidebar()}>
            <ChatLoadError
              compact
              title={t("chat_topics_load_failed")}
              message={c.topicsLoadError()}
              busy={c.chatLoadBusy()}
              testID="chat-topics-load-error"
            />
          </If>
          {/* The list's gutter (16pt; none on a phone, where rows run edge to edge as Contacts' do) as
              views inside the content rather than its padding: the content is at least the viewport's
              height, and padding on top of that made a list that fits scroll by its padding. Phones
              keep room under the floating New button. */}
          <View class={`grow ${c.mobileMode() ? "" : "px-4"}`} ref={drag.contentRef} onLayout={(event) => rowsInset.set(event.bounds.origin.y)}>
            {/* 8pt before the first row, as under Contacts' search. */}
            <View class="h-2" />
            <selection.Highlight class="rounded-(--radius) bg-selection" testID="chat-topic-selection" />
            <Each of={c.topicRows()} key={(row) => row.key}>
              {(row) => (
                <If
                  when={row().kind === "topic"}
                  else={
                    <If
                      when={row().kind === "group"}
                      else={
                        <View class="px-3.5 pb-2.5 pt-1.5" ref={keepRowRef(row().key)}>
                          <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">{(row() as Extract<TopicRow, { kind: "note" }>).text}</Text>
                        </View>
                      }
                    >
                      {groupRow(row as () => Extract<TopicRow, { kind: "group" }>)}
                    </If>
                  }
                >
                  {topicRow(row as () => Extract<TopicRow, { kind: "topic" }>)}
                </If>
              )}
            </Each>
            <If when={c.topicsNextCursor()}>{olderRow()}</If>
            <View class={c.mobileTopicSplitEnabled() ? "h-21" : "h-4"} />
          </View>
        </View>
        <MobileBarSpacer />
      </Scroll>
    </View>
  );
}
