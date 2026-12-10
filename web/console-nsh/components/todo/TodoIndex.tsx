// The Jobs list, written as a notebook page (docs/feat/feat_20261210_jobs_list_rework.html):
// Heartbeat first, then the jobs in groups by status: Running (running or waiting for their turn),
// Failed (switched on, the last run failed), On, and Off, which is folded until it is opened or a
// search is typed. Inside a group the jobs are in name order. Each is a line on a hairline: its
// marker in the left margin, its name, when it runs, and two buttons: Start (Stop while it runs
// or waits) and Open topic, which do what the open job's toolbar does. The rest of the row opens
// the job in the list's place (TodoPage), so the list has no selection. The search in the head (a
// row of its own on a phone) filters by a job's name and by its instruction; a job found only by
// its instruction shows that text. It is configuration the user writes, tens of jobs at most, so
// it is an Each in a Scroll rather than a virtualized List.
//
// Craft:
// - an item's hover fill comes in after 60ms and goes at once, so sweeping the pointer down the
//   list does not flash every row;
// - an item that just arrived or changed holds a blue tint, then fades back (createArrivalTint);
// - a running item's marker turns into the running ring (StatusMark), and no word repeats it;
// - the head sits flush with the list at rest and draws its hairline only once something has
//   scrolled under it; the list's hidden end fades (createScrollEdges);
// - every marker lies on one edge of the margin and every name starts on one line (TODO_MARGIN).
import type { JSX } from "nsh";
import { cleanup, computed, effect, keymap, Scroll, signal, Text, token, untracked, View } from "nsh";
import { Button as BaseButton, Input } from "nsh/base";
import { translate } from "../../lib/core/context.js";
import { useScrollMemory } from "../../lib/scrollMemory";
import { touchSlop } from "../../lib/touchTarget";
import { TODO_RUN_RUNNING } from "../../lib/core/todo-runs.js";
import { BarRoom, glassBarClass, glassBarStyle, underBar } from "../frame/glassBar";
import { gutterX, gutterY } from "../frame/metrics";
import { createArrivalTint, createScrollEdges, SCROLLBAR } from "../motion";
import { withAlpha } from "../motion/color";
import { solidBox, solidStateStyles } from "../solidLook";
import { BAR_ICON_SIZE, DISABLED_OPACITY, Icon, type IconName, StatusMark, Tip, TipButton } from "../ui";
import { createPartProbe, type PartLayoutListener } from "../shared/partProbe";
import type { TodoRun, TodoState, TodoTask } from "./todo-state";
import { TodoViewRule, todoViewRuleColor, todoViewSagCenter, TodoViewTabs } from "./TodoViewTabs";
import { CARD_CORNERS, CONTROL_CORNERS } from "../corners";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

/** The Vue page's index width (`--todo-sidebar-width`). */
export const TODO_INDEX_WIDTH = 310;
/** `--workspace-head-height`: the index head, as tall as the page bar. */
export const TODO_HEAD_HEIGHT = 57;

// The calendar's head (TodoCalendar) still lays its buttons out over the old 310pt index column,
// from these: the 38pt round buttons, and the inset that put the last one's icon over the old
// list's markers. They go when the calendar's head is rebuilt over the page's column.
/** The head's buttons: the standard round icon button (CircleButton, 38pt) with a regular icon button's 16pt icon (BAR_ICON_SIZE). */
export const TODO_HEAD_BUTTON = 38;
/** The marker's slot at an item's end (RunMarker), the mark in its middle. */
export const TODO_MARKER_SLOT = 16;
const ROW_BORDER = 1;
const DESKTOP_LIST_GUTTER_RIGHT = 16;
const DESKTOP_ROW_PADDING_RIGHT = 10;

/** How far the axis the head's last icon and the items' markers are centred on lies in from the index's right edge. */
export function todoMarkerAxisInset(mobile: boolean): number {
  return mobile
    ? gutterX() + TODO_HEAD_BUTTON / 2
    : DESKTOP_LIST_GUTTER_RIGHT + ROW_BORDER + DESKTOP_ROW_PADDING_RIGHT + TODO_MARKER_SLOT / 2;
}

/** The head's right padding, so its last button's icon is centred on the axis. */
export function todoHeadPaddingRight(mobile: boolean): number {
  return mobile ? gutterX() : todoMarkerAxisInset(false) - TODO_HEAD_BUTTON / 2;
}

// Hover: the row's soft fill (accent 6 %) fades in after a short pause and out at once.
export const ROW_HOVER = { transitionDelay: 60 };
export const ROW_TRANSITION = { transitionProperty: "colors", transitionDuration: 180, transitionTimingFunction: "ease" } as const;

/**
 * The item's marker, a 7pt status square: waiting (orange), else hollow when switched off, red
 * when its last run failed and blue otherwise; the turning ring while it runs.
 */
export function RunMarker(props: { run: TodoRun | null; enabled: boolean; failed?: boolean; probe?: Probe }) {
  const state = () =>
    props.run ? (props.run.state === TODO_RUN_RUNNING ? "running" : "pending") : !props.enabled ? "off" : props.failed ? "error" : "on";
  return (
    <View class="items-start justify-center" style={{ width: TODO_MARKER_SLOT }} accessibilityElementsHidden {...props.probe}>
      <StatusMark state={state()} size={7} corner={2} />
    </View>
  );
}

/** A part's layout probe (createPartProbe's `probe`), spread on the view. */
type Probe = ReturnType<ReturnType<typeof createPartProbe>["probe"]>;

/** The list's column on a desktop: a page of text, centred. */
export const TODO_LIST_MAX_WIDTH = 760;
/** The margin at each row's left, where its marker sits (a bullet in a notebook's margin). */
export const TODO_MARGIN = 28;


/** A row's least height: one line on a desktop, the name over its schedule on a phone. */
export const TODO_ROW_HEIGHT = 44;
/** The search field in a desktop's head, and its row of its own on a phone. */
export const TODO_SEARCH_WIDTH = 260;
export const TODO_SEARCH_HEIGHT = 34;
export const TODO_SEARCH_PHONE_HEIGHT = 44;
/** Add in a desktop's head: a primary circle as tall as the search field. */
export const TODO_ADD_SIZE = 34;
/** A row's buttons: a 32pt circle with a 16pt glyph on a desktop, a 44pt target with an 18pt one on a phone. */
export const todoRowButton = (mobile: boolean) => (mobile ? { side: 44, icon: 18 } : { side: 32, icon: 16 });
/** The room of a desktop row's two buttons (each 32pt, 4pt before, between and after them), kept by Heartbeat's row, which has none. */
const DESKTOP_ACTIONS_ROOM = 76;

/** How far into an instruction a match may lie and the row still show the instruction from its start. */
const SNIPPET_LEAD = 60;
/** How much of the text before the match a later one keeps. */
const SNIPPET_BEFORE = 24;

/**
 * What of a job's instruction shows under its name when the search found it there and not in the
 * name: the text on one line (the row cuts it at its end), from a little before the match when the
 * match lies far in, so the row shows what was found. "" when the instruction does not hold `query`
 * (lower case).
 */
export function instructionSnippet(content: string, query: string): string {
  const text = String(content || "").replace(/\s+/g, " ").trim();
  const at = text.toLowerCase().indexOf(query);
  if (at < 0) return "";
  if (at <= SNIPPET_LEAD) return text;
  // From the start of a word.
  const space = text.lastIndexOf(" ", at - SNIPPET_BEFORE);
  return `…${text.slice(space < 0 ? at - SNIPPET_BEFORE : space + 1)}`;
}

/** One of a row's two icon buttons: quiet, its name its tooltip. */
function RowButton(props: { icon: IconName; label: string; name: string; disabled?: boolean; mobile?: boolean; testID: string; onPress: () => void }) {
  const size = () => todoRowButton(!!props.mobile);
  return (
    <TipButton
      onPress={() => props.onPress()}
      disabled={props.disabled}
      // Read out with its job's name: every row has the same two.
      accessibilityLabel={`${props.label}, ${props.name}`}
      tooltip={<Tip text={props.label} />}
      hitSlop={touchSlop(size().side, size().side, 4)}
      testID={props.testID}
      class={`items-center justify-center rounded-full transition-colors duration-[180ms] hover:bg-hover active:bg-press ${props.disabled ? DISABLED_OPACITY : ""}`}
      style={{ width: size().side, height: size().side }}
    >
      {/* The glyph's test id names what it draws (headless tests have no image query). */}
      <Icon name={props.icon} size={size().icon} color="subtle" testID={`${props.testID}-icon.${props.icon}`} />
    </TipButton>
  );
}

/**
 * One job, as a line of a notebook page: its marker in the left margin, its name, when it runs,
 * and its buttons. The row says nothing its marker already shows (a running item has the turning
 * ring and no "Running"): the state is in the row's accessibility label. Pressing it anywhere but
 * on a button opens the job; the buttons stand beside that press target, not in it, so a button
 * that is off takes the press nowhere.
 */
function IndexItem(props: {
  title: string;
  meta: string;
  runLabel: string;
  run: TodoRun | null;
  enabled: boolean;
  /** Its last run failed: the red marker. */
  failed?: boolean;
  /** Its instruction, where the search found it there and not in its name. */
  snippet?: string;
  arrived?: boolean;
  mobile?: boolean;
  testID?: string;
  onPress: () => void;
  /** The row's buttons; a row without them (Heartbeat) keeps their room on a desktop. */
  actions?: JSX.Element;
  /** Probes for the title column and the marker slot (TodoIndex's `onPartLayout`). */
  titleProbe?: Probe;
  markerProbe?: Probe;
}) {
  const tint = createArrivalTint();
  let wasArrived = false;
  effect(() => {
    const arrived = !!props.arrived;
    untracked(() => {
      if (arrived && !wasArrived) tint.play();
      wasArrived = arrived;
    });
  });
  // A waiting item says so before its schedule (its orange mark alone is not a known sign); a running one has the ring.
  const when = () => (props.run && props.run.state !== TODO_RUN_RUNNING ? `${props.runLabel} · ${props.meta}` : props.meta);
  return (
    <View class="relative flex-row rounded-(--radius) hover:bg-hover-soft" style={ROW_TRANSITION} hoverStyle={ROW_HOVER} testID={props.testID ? `${props.testID}-row` : undefined}>
      <View class="absolute inset-0 rounded-(--radius)" style={{ backgroundColor: tint.color, pointerEvents: "none" }} />
      {/* The row's hairline, from the names' line to the column's end, under the buttons too. */}
      <View
        class="absolute bottom-0 right-0 top-0 border-b border-line-soft/60"
        style={{ left: TODO_MARGIN, pointerEvents: "none" }}
        accessibilityElementsHidden
        {...props.titleProbe}
      />
      <BaseButton
        onPress={() => props.onPress()}
        accessibilityLabel={props.run ? `${props.title}, ${props.runLabel}` : props.title}
        testID={props.testID}
        class="min-w-0 flex-1 flex-row items-center"
        style={{ minHeight: TODO_ROW_HEIGHT }}
      >
        {/* The marker, centred on a one-line row: beside the name's line of a taller one. */}
        <View class="self-start justify-center" style={{ width: TODO_MARGIN, height: TODO_ROW_HEIGHT }}>
          <RunMarker run={props.run} enabled={props.enabled} failed={props.failed} probe={props.markerProbe} />
        </View>
        <View class={`min-w-0 flex-1 gap-px ${props.mobile ? "py-2.5" : "py-[9px]"}`}>
          <Text
            class={`${props.mobile ? "text-base text-(--text-base) leading-(--leading-24)" : "text-(--text-15) leading-(--leading-22)"} font-normal tracking-[-0.2px] line-clamp-1 ${props.enabled ? "text-foreground" : "text-muted-foreground"}`}
          >
            {props.title}
          </Text>
          {/* Found by its instruction: that text, so the row says why it is there. On a phone it takes the schedule's place. */}
          <If
            when={props.snippet}
            else={
              <If when={props.mobile}>
                <Text class="text-(--text-13) leading-(--leading-20) text-muted-foreground line-clamp-1">{when()}</Text>
              </If>
            }
          >
            <Text class={`text-(--text-13) ${props.mobile ? "leading-(--leading-20)" : "leading-(--leading-18)"} text-muted-foreground line-clamp-1`} testID={props.testID ? `${props.testID}-snippet` : undefined}>
              {props.snippet}
            </Text>
          </If>
        </View>
        <If when={!props.mobile}>
          <Text class="ml-3 mr-2 max-w-[50%] shrink-0 text-(--text-13) leading-(--leading-18) text-muted-foreground line-clamp-1">{when()}</Text>
        </If>
      </BaseButton>
      <If
        when={props.actions}
        else={
          <If when={!props.mobile}>
            <View style={{ width: DESKTOP_ACTIONS_ROOM }} />
          </If>
        }
      >
        <View class={`flex-row items-center ${props.mobile ? "" : "mx-1 gap-1"}`}>{props.actions}</View>
      </If>
    </View>
  );
}

const DIVIDER_TEXT = "font-mono text-(--text-11) font-medium uppercase leading-(--leading-15-4) tracking-[1.32px] text-muted-foreground line-clamp-1";
/** The room above and below a group's heading. */
const dividerRoom = (mobile: boolean) => ({ paddingLeft: TODO_MARGIN, paddingTop: mobile ? 18 : 22, paddingBottom: mobile ? 4 : 6 });

/** A group heading in the page's margin style: a small mono label over the rows it names. */
function Divider(props: { label: string; mobile?: boolean; testID?: string }) {
  return (
    <View style={dividerRoom(!!props.mobile)} role="header" testID={props.testID}>
      <Text class={DIVIDER_TEXT}>{props.label}</Text>
    </View>
  );
}

/** The Off group's heading: it opens and folds the group, and counts its jobs while it is folded. */
function FoldDivider(props: { label: string; count: number; open: boolean; mobile?: boolean; testID: string; onPress: () => void }) {
  return (
    <View class="items-start" style={dividerRoom(!!props.mobile)}>
      <BaseButton
        onPress={() => props.onPress()}
        accessibilityLabel={`${props.label}, ${props.count}`}
        hitSlop={{ top: 12, bottom: 12, left: 12, right: 12 }}
        testID={props.testID}
        class="flex-row items-center gap-2 rounded-(--radius)"
      >
        <Text class={DIVIDER_TEXT}>{props.open ? props.label : `${props.label}  ${props.count}`}</Text>
        <View class="transition-transform duration-160" style={{ transform: [{ rotate: props.open ? "90deg" : "0deg" }] }} testID={`${props.testID}-${props.open ? "open" : "folded"}`}>
          <Icon name="PhCaretRight" size={10} color="muted-foreground" />
        </View>
      </BaseButton>
    </View>
  );
}

/** The list's search: the console's field at the head's size, a magnifier before the text. Escape empties it while it has the focus. */
function JobSearch(props: { value: string; onChange: (value: string) => void; mobile?: boolean }) {
  const focused = signal(false);
  effect(() => {
    if (!focused() || !props.value) return;
    cleanup(keymap.bind("escape", () => props.onChange(""), { when: "always" }));
  });
  return (
    <View
      class={`flex-row items-center gap-2 ${CONTROL_CORNERS} border border-input bg-field ${props.mobile ? "px-3" : "shrink px-2.5"}`}
      style={{
        minHeight: props.mobile ? TODO_SEARCH_PHONE_HEIGHT : TODO_SEARCH_HEIGHT,
        width: props.mobile ? undefined : TODO_SEARCH_WIDTH,
        minWidth: props.mobile ? undefined : 120,
        transitionProperty: "colors, box-shadow",
        transitionDuration: 200,
        transitionTimingFunction: "ease-in-out",
      }}
      // The fields' focus look (ui.tsx TextField), read as it takes the focus so it follows the theme.
      focusWithinStyle={{
        get borderColor() {
          return String(token("ring"));
        },
        get boxShadow() {
          return `0 0 0 1px ${withAlpha(String(token("blue")), 0.16)}`;
        },
      }}
      testID="todo-search-box"
    >
      <Icon name="PhMagnifyingGlass" size={16} color="muted-foreground" />
      <Input
        value={props.value}
        onChange={({ value }) => props.onChange(value)}
        onFocus={() => focused.set(true)}
        onBlur={() => focused.set(false)}
        placeholder={t("todo_search_placeholder")}
        accessibilityLabel={t("todo_search_placeholder")}
        autoCapitalize="none"
        autoCorrect={false}
        testID="todo-search"
        class={`min-w-0 flex-1 self-stretch py-1.5 ${props.mobile ? "text-base text-(--text-base)" : "text-sm text-(--text-sm)"} text-foreground placeholder:text-placeholder caret-blue selection:bg-blue/22`}
      />
    </View>
  );
}

/** A job of the list as a row shows it: `snippet` is its instruction where the search found it only there. */
interface Shown {
  task: TodoTask;
  snippet: string;
}

export function TodoIndex(props: {
  state: TodoState;
  mobile?: boolean;
  /** Hears where parts lie on the page (tests): `index`, `head-title`, `head-action` (the head's last button),
   * `marker-<item>` and `title-<item>` (`heartbeat`, else the task's id; the title is the row's line, from the names' edge to the column's end), `empty-add`,
   * `empty-text` and `empty-marker` (the empty list's add row, its text column and its icon
   * slot), `view-toggle` and `view-toggle-icon` (the calendar toggle and its
   * icon). */
  onPartLayout?: PartLayoutListener;
}) {
  const state = props.state;
  const parts = createPartProbe(() => props.onPartLayout);
  const display = (task: TodoTask) => state.taskListDisplayTask(task) as TodoTask;
  const on = (task: TodoTask) => display(task).enabled !== false;
  const query = computed(() => state.listQuery().trim().toLowerCase());
  const heartbeatShown = () => !query() || t("todo_heartbeat_title").toLowerCase().includes(query());
  // The jobs the search keeps, by status, each group in name order (letter case aside). A job that
  // runs or waits is in Running whatever else it is; one that is switched off is in Off; of the
  // rest, the ones whose last run failed are in Failed.
  const groups = computed(() => {
    const q = query();
    const out = { running: [] as Shown[], failed: [] as Shown[], on: [] as Shown[], off: [] as Shown[] };
    for (const task of state.tasks()) {
      const shown = display(task);
      const byName = !q || state.taskTitle(shown).toLowerCase().includes(q);
      const snippet = byName ? "" : instructionSnippet(shown.content, q);
      if (!byName && !snippet) continue;
      const group = state.taskRun(task) ? out.running : !on(task) ? out.off : state.lastRunFailed(task) ? out.failed : out.on;
      group.push({ task, snippet });
    }
    const name = (item: Shown) => state.taskTitle(display(item.task));
    const byNameOrder = (left: Shown, right: Shown) =>
      name(left).toLowerCase().localeCompare(name(right).toLowerCase()) || name(left).localeCompare(name(right)) || left.task._key.localeCompare(right.task._key);
    for (const list of Object.values(out)) list.sort(byNameOrder);
    return out;
  });
  // While a search is typed the Off group is open: what it found there shows.
  const offOpen = () => state.listOffOpen() || query() !== "";
  const noMatch = () =>
    query() !== "" && !heartbeatShown() && groups().running.length + groups().failed.length + groups().on.length + groups().off.length === 0;
  const edges = createScrollEdges({ start: false });
  const headWidth = signal(0);
  // The flow has something to draw: the runtime knows which job uses which.
  const flow = () => state.tasks().some((task) => Array.isArray(task.triggers));
  const memory = useScrollMemory({ column: 2, area: "index", ready: () => !props.state.tasksPending() });
  // The page's column: the pages' gutter at each side, and on a desktop no wider than a page of text.
  const column = () => ({ width: "100%" as const, maxWidth: props.mobile ? undefined : TODO_LIST_MAX_WIDTH, alignSelf: "center" as const });
  const starting = (task: TodoTask) => state.runningTaskKey() === task._key;
  const row = (item: () => Shown) => {
    const task = () => item().task;
    const title = () => state.taskTitle(display(task()));
    return (
      <IndexItem
        title={title()}
        meta={state.whenLabel(display(task()))}
        runLabel={state.runStateLabel(state.taskRun(task()))}
        run={state.taskRun(task())}
        enabled={on(task())}
        failed={state.lastRunFailed(task())}
        snippet={item().snippet}
        arrived={state.isArrived(task())}
        mobile={props.mobile}
        testID={`todo-item-${task().id}`}
        onPress={() => state.selectTask(task())}
        titleProbe={parts.probe(() => `title-${task().id}`)}
        markerProbe={parts.probe(() => `marker-${task().id}`)}
        actions={
          <>
            {/* Start; Stop while the job runs or waits for its turn (the open job's toolbar: TodoJobToolbar). */}
            <If
              when={state.taskRunStop(task())}
              else={
                <RowButton
                  icon="PhPlay"
                  label={t("chat_todo_job_start")}
                  name={title()}
                  disabled={starting(task()) || !state.canRunTask(task())}
                  mobile={props.mobile}
                  testID={`todo-row-start-${task().id}`}
                  onPress={() => void state.runTaskNow(task())}
                />
              }
            >
              {(stop) => (
                <RowButton
                  icon="PhStop"
                  label={stop().pending ? t("todo_action_stopping") : t("chat_todo_job_stop")}
                  name={title()}
                  disabled={stop().pending}
                  mobile={props.mobile}
                  testID={`todo-row-stop-${task().id}`}
                  onPress={() => void state.stopTaskRun(task())}
                />
              )}
            </If>
            {/* Off until the job has a topic: looking at the list never makes one. */}
            <RowButton
              icon="PhChat"
              label={t("todo_action_open_topic")}
              name={title()}
              disabled={!state.taskTopicID(task())}
              mobile={props.mobile}
              testID={`todo-row-topic-${task().id}`}
              onPress={() => state.openTaskTopic(state.taskTopicID(task()))}
            />
          </>
        }
      />
    );
  };
  const group = (name: "running" | "failed" | "on", label: () => string) => (
    <If when={groups()[name].length > 0}>
      <Divider label={label()} mobile={props.mobile} testID={`todo-index-${name}-heading`} />
      <View role="list" testID={`todo-index-${name}`}>
        <Each of={groups()[name]} key={(item) => item.task._key}>
          {(item) => row(item)}
        </Each>
      </View>
    </If>
  );
  const search = () => <JobSearch value={state.listQuery()} onChange={(value) => state.listQuery.set(value)} mobile={props.mobile} />;
  return (
    <View class="flex-1" accessibilityLabel={t("todo_nav_title")} testID="todo-index" {...parts.probe(() => "index")}>
      <View
        // Its bottom hairline is drawn (TodoViewRule): shown once rows have gone under the head,
        // and dipping under the current view's tab. The head draws over the list for the dip.
        class={`relative z-10 border-b border-transparent ${glassBarClass()}`}
        style={{ ...glassBarStyle(), height: TODO_HEAD_HEIGHT, paddingHorizontal: gutterX() }}
        onLayout={(event) => headWidth.set(event.bounds.size.width)}
      >
        {/* The head spans the pane, as the calendar's and the flow's do: the title at the pane's
            left gutter, the views' tabs at its right one (beside the Today column where there is
            one), so both keep their place whichever view shows. */}
        <View class="flex-1 flex-row items-center" style={{ gap: props.mobile ? 0 : 12 }}>
          <Text
            class="min-w-16 flex-1 text-xl text-(--text-xl) font-normal leading-(--leading-24) tracking-[-0.6px] text-foreground line-clamp-1"
            role="header"
            {...parts.probe(() => "head-title")}
          >
            {t("todo_title")}
          </Text>
          {/* A desktop: the search, then Add (an empty form), between the title and the views'
              tabs. A phone has the search under the head and the floating Add. */}
          <If when={!props.mobile}>
            <View class="min-w-0 shrink flex-row items-center gap-3">
              {search()}
              <TipButton
                onPress={() => state.addTask()}
                disabled={state.loading()}
                accessibilityLabel={t("todo_action_add")}
                tooltip={<Tip text={t("todo_action_add")} />}
                hitSlop={touchSlop(TODO_ADD_SIZE, TODO_ADD_SIZE, 12)}
                testID="todo-add"
                class={`relative shrink-0 items-center justify-center rounded-full transition-colors duration-[180ms] ${solidBox("primary")} ${state.loading() ? DISABLED_OPACITY : ""}`}
                style={{ width: TODO_ADD_SIZE, height: TODO_ADD_SIZE, boxShadow: solidStateStyles("primary").style?.boxShadow }}
                hoverStyle={solidStateStyles("primary").hoverStyle}
                focusVisibleStyle={solidStateStyles("primary").focusVisibleStyle}
                activeStyle={solidStateStyles("primary").activeStyle}
                disabledStyle={solidStateStyles("primary").disabledStyle}
              >
                <Icon name="PhPlus" size={BAR_ICON_SIZE} color="primary-foreground" />
              </TipButton>
            </View>
          </If>
          {/* The page's views, as tabs (the flow only where the runtime knows which job uses which). */}
          <TodoViewTabs
            value="list"
            flow={flow()}
            mobile={props.mobile}
            onChange={(view) => state.setTodoView(view)}
            onPartLayout={props.onPartLayout}
          />
        </View>
        <TodoViewRule
          center={() => todoViewSagCenter("list", flow(), !!props.mobile, headWidth(), gutterX())}
          color={edges.scrolled() ? todoViewRuleColor("line-faint") : undefined}
        />
      </View>

      <Scroll
        class="flex-1"
        scrollbar={SCROLLBAR}
        {...edges.handlers}
        ref={memory.ref}
        onScroll={(event) => {
          edges.handlers.onScroll(event);
          memory.onScroll(event);
        }}
        style={{ ...edges.style(), ...underBar(TODO_HEAD_HEIGHT) }}
      >
        <BarRoom height={TODO_HEAD_HEIGHT} />
        <View onLayout={edges.onContentLayout} style={{ paddingHorizontal: gutterX(), paddingBottom: props.mobile ? 84 : gutterY() * 2 }}>
          {/* A phone: the search is a row of its own under the head, the list's first. */}
          <If when={props.mobile}>
            <View style={{ paddingTop: 4 }}>{search()}</View>
          </If>
          <View style={{ ...column(), paddingTop: 8 }}>
            <If when={state.placeholderRows()}>
              <View class="gap-2 pt-2" accessibilityLabel={t("todo_heartbeat_loading")} style={{ paddingLeft: TODO_MARGIN }}>
                <Each of={[0, 1, 2]}>{() => <View class="h-13 animate-pulse rounded-(--radius) bg-muted" />}</Each>
              </View>
            </If>

            {/* Heartbeat stays the first row, above the groups: it is not started by hand, so it has no buttons. */}
            <If when={heartbeatShown()}>
              <IndexItem
                title={t("todo_heartbeat_title")}
                meta={state.heartbeatIndexMeta()}
                runLabel={state.runStateLabel(state.heartbeatRun())}
                run={state.heartbeatRun()}
                enabled={!state.heartbeatDisabled()}
                mobile={props.mobile}
                testID="todo-heartbeat-item"
                onPress={state.selectHeartbeat}
                titleProbe={parts.probe(() => "title-heartbeat")}
                markerProbe={parts.probe(() => "marker-heartbeat")}
              />
            </If>

            <If
              when={state.tasks().length > 0}
              else={
                <If when={!state.loading() && query() === ""}>
                  {/* The button takes no ref: this view, exactly as large, reports its frame. */}
                  <View class="pt-3" style={{ paddingLeft: TODO_MARGIN }}>
                    <View {...parts.probe(() => "empty-add")}>
                      <BaseButton
                        onPress={state.addTask}
                        accessibilityLabel={t("todo_action_add")}
                        testID="todo-empty-add"
                        class={`flex-row items-center gap-2.5 ${CARD_CORNERS} border border-dashed border-line-soft px-3.5 pb-[11px] pt-3 hover:bg-hover-soft`}
                        style={ROW_TRANSITION}
                        hoverStyle={ROW_HOVER}
                      >
                        <View class="flex-1 gap-1" {...parts.probe(() => "empty-text")}>
                          <Text class="text-sm text-(--text-sm) leading-(--leading-15-1) tracking-[-0.35px] text-subtle">{t("todo_empty_list")}</Text>
                          <Text class="text-xs text-(--text-xs) leading-(--leading-16-8) text-muted-foreground">{t("todo_empty_list_hint")}</Text>
                        </View>
                        <View class="items-center" style={{ width: TODO_MARKER_SLOT }} {...parts.probe(() => "empty-marker")}>
                          <Icon name="PhPlus" size={14} color="muted-foreground" />
                        </View>
                      </BaseButton>
                    </View>
                  </View>
                </If>
              }
            >
              {group("running", () => t("todo_index_running"))}
              {group("failed", () => t("todo_index_failed"))}
              {group("on", () => t("todo_index_on"))}
              <If when={groups().off.length > 0}>
                <FoldDivider
                  label={t("todo_index_off")}
                  count={groups().off.length}
                  open={offOpen()}
                  mobile={props.mobile}
                  testID="todo-index-off-toggle"
                  onPress={() => state.listOffOpen.set(!state.listOffOpen())}
                />
                <If when={offOpen()}>
                  <View role="list" testID="todo-index-off">
                    <Each of={groups().off} key={(item) => item.task._key}>
                      {(item) => row(item)}
                    </Each>
                  </View>
                </If>
              </If>
            </If>

            <If when={noMatch()}>
              <Text class="pt-7 text-sm text-(--text-sm) text-muted-foreground" style={{ paddingLeft: TODO_MARGIN }} testID="todo-search-none">
                {t("todo_search_none")}
              </Text>
            </If>
          </View>
        </View>
      </Scroll>
    </View>
  );
}
