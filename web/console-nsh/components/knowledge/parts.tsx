// The parts Skills, the Skill Store, Memories and Contacts share: the workspace index column (the
// Vue console's workspace-sidebar-section), its rows and group dividers, the boxed section a page
// shows its picked item in (AppSection variant="boxed"), its property list (ui-property-list), the
// inline notice (AppNotice), the phone bar with its back button, the search field, and the index
// search that Topics and Contacts share.
//
// Metrics are the Vue console's (views/common.css, components/AppSection.css, the pages' CSS):
// CSS px are points here. The index column sits on the page paper with no frame of its own, a
// 57pt head with the page's title in the 20pt title face, then a list padded 16pt whose rows are
// padded 12/13/11/14. The selected row is a soft fill that glides between rows (one highlight,
// components/motion's sliding selection); a row's hover fill comes in after 60 ms and goes at once,
// so sweeping the pointer down a list does not flash every row it passes.
import type { InputRef, JSX, ScrollRef, ViewRef } from "nsh";
import { cleanup, effect, keymap, Scroll, signal, Text, token, untracked, View, windowSize } from "nsh";
import { textEnlarged } from "../../lib/stores/index.js";
import { withAlpha } from "../motion/color";
import { Button as BaseButton, Switch } from "nsh/base";
import { translate } from "../../lib/core/context.js";
import type { ScrollMemory } from "../../lib/scrollMemory";
import { isMobile } from "../../lib/shell";
import { onSystemBack } from "../../lib/systemBack";
import { createScrollEdges, FadeText, MOTION_EASE_CSS, MOTION_NORMAL, motionMs, SCROLLBAR } from "../motion";
import { BackButton, BAR_ICON_SIZE, CircleButton, filterFieldSize, Icon, SWITCH_THUMB_CLASS, SWITCH_TRACK_CLASS, switchThumbStyle, TextField, type IconName } from "../ui";
import { CARD_CORNERS, CONTROL_CORNERS } from "../corners";
import { createPartProbe, type PartLayoutListener } from "../shared/partProbe";
import { sagHalf, SagRule } from "../motion/Sag";
import { BarRoom, glassBarClass, glassBarStyle, underBar } from "../frame/glassBar";
import { PHONE_BAR_ISLAND, PhoneBar } from "../frame/phoneBar";
import { ToolbarPill, ToolbarPillButton } from "../shared/ToolbarPill";
import { MobileBarSpacer } from "../frame/mobileBar";
import { headMetaClass, headRowClass, headRowHeight } from "../shared/headRow";
import { CHROME_BAR_HEIGHT, listTitleSize } from "../frame/metrics";

/** translate with its variables typed (the JS default `vars = null` reads as `null` only). */
export const t = translate as unknown as (key: string, vars?: Record<string, unknown>) => string;

/** The page's side gutter (the Vue console's --content-gutter-x: clamp(16px, 2vw, 28px), 14 on
 * tablets, 12 on phones). */
export function gutterX() {
  const width = windowSize().width;
  if (width <= 620) return 12;
  if (width <= 980) return 14;
  return Math.min(28, Math.max(16, width * 0.02));
}

/** The page's vertical gutter (--content-gutter-y: clamp(12px, 1.4vw, 20px), 12 / 10 below). */
export function gutterY() {
  const width = windowSize().width;
  if (width <= 620) return 10;
  if (width <= 980) return 12;
  return Math.min(20, Math.max(12, width * 0.014));
}

// A row's fill eases in and out (Vue: background-color 180ms ease). The hover state adds a 60 ms
// delay, so the fill comes in only once the pointer rests; leaving takes the base style's timing,
// with no delay.
export const ROW_TRANSITION = { transitionProperty: "colors", transitionDuration: 180, transitionTimingFunction: "ease" } as const;
export const ROW_HOVER = { transitionDelay: 60 } as const;

/** An inline notice in the page (the Vue console's AppNotice): an error, a warning or a note. */
export function InlineNotice(props: { type?: "error" | "warning" | "info"; text: string; testID?: string; class?: string }) {
  const tone = () => props.type ?? "error";
  return (
    <View
      testID={props.testID}
      role="alert"
      class={`flex-row items-start gap-2 ${CONTROL_CORNERS} border-l-2 bg-card px-3 py-2 ${
        tone() === "error" ? "border-danger" : tone() === "warning" ? "border-warn" : "border-blue"
      } ${props.class ?? ""}`}
    >
      <Icon
        name={tone() === "error" ? "PhWarningCircle" : tone() === "warning" ? "PhWarning" : "PhInfo"}
        size={16}
        color={tone() === "error" ? "danger" : tone() === "warning" ? "warn-dark" : "blue"}
      />
      <View class="flex-1" selectable>
        <Text class="text-sm text-(--text-sm) text-foreground">{props.text}</Text>
      </View>
    </View>
  );
}

/** A quiet line of text: an empty list, a hint (12pt, text-2, as the pages' *-note classes). */
export function Note(props: { text: string; class?: string; testID?: string }) {
  return (
    <Text testID={props.testID} class={`text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground ${props.class ?? ""}`}>
      {props.text}
    </Text>
  );
}

/**
 * The search field at the top of an index or a grid (Memories, Skills, and the store): a capsule
 * filter input with magnifier and clear button, 38pt on desktop (`sm`) and 44pt on mobile (`md`),
 * matching `IndexSearch` and every page filter bar.
 */
export function SearchField(props: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  onSubmit?: () => void;
  /** The magnifier before the text (default true). */
  icon?: boolean;
  /** 16pt text (the store's) instead of 14pt. */
  large?: boolean;
  testID?: string;
  class?: string;
}) {
  return (
    <TextField
      value={props.value}
      onChange={(value) => props.onChange(value)}
      onSubmit={() => props.onSubmit?.()}
      placeholder={props.placeholder}
      accessibilityLabel={props.placeholder}
      leadingIcon={props.icon === false ? undefined : "PhMagnifyingGlass"}
      size={filterFieldSize(isMobile())}
      pill
      clearable
      inputClass={props.large ? "text-base text-(--text-base)" : undefined}
      testID={props.testID}
      class={props.class}
    />
  );
}

/** The index search's box: its gutters, the room above and below the field, and the field's size. */
export function indexSearchMetrics(mobile: boolean) {
  // The list's 16pt gutter on a desktop, the page's phone gutter on a phone, where rows run edge to
  // edge with their content that far in. 6pt above the field, under the 57pt head, and 2pt below
  // it, then the list's own 8pt before its first row: 8pt of room in all, more of it above, so the
  // field stands off the head and stays close to the rows it filters.
  const gutter = mobile ? gutterX() : 16;
  return { gutter, top: 6, bottom: 2, size: filterFieldSize(mobile) };
}

/**
 * The search at the top of the Topics, Contacts and Settings lists, one field for all: a 14pt text field
 * with the magnifier and a clear button, 38pt tall on a desktop and 44pt (a touch target) on a
 * phone, as wide as the column less its gutters. Escape empties it while it has the focus and holds
 * text. It owns its spacing and gutters: make it the list's first view (outside any gutter of the
 * rows), on a phone and a desktop alike, never part of the head; or `IndexColumn`'s `search`.
 */
export function IndexSearch(props: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  /** The phone layout (default: the console's mobile breakpoint). */
  mobile?: boolean;
  testID: string;
  /** The field, to focus it (a keyboard shortcut). */
  inputRef?: (node: InputRef) => void;
  /** Enter in the field (Settings opens its first result). */
  onSubmit?: (text: string) => void;
  /** Called after the clear button emptied the field. */
  onClear?: () => void;
  /** The clear button's accessible name (default "Clear"). */
  clearLabel?: string;
}) {
  const metrics = () => indexSearchMetrics(props.mobile ?? isMobile());
  const focused = signal(false);
  effect(() => {
    if (!focused() || !props.value) return;
    cleanup(keymap.bind("escape", () => props.onChange(""), { when: "always" }));
  });
  return (
    <View
      testID={`${props.testID}-box`}
      style={{
        paddingLeft: metrics().gutter,
        paddingRight: metrics().gutter,
        paddingTop: metrics().top,
        paddingBottom: metrics().bottom,
      }}
    >
      <TextField
        value={props.value}
        onChange={(value) => props.onChange(value)}
        onSubmit={(text) => props.onSubmit?.(text)}
        onFocus={() => focused.set(true)}
        onBlur={() => focused.set(false)}
        placeholder={props.placeholder}
        accessibilityLabel={props.placeholder}
        leadingIcon="PhMagnifyingGlass"
        size={metrics().size}
        pill
        clearable
        onClear={() => props.onClear?.()}
        clearLabel={props.clearLabel}
        testID={props.testID}
        inputRef={(node) => props.inputRef?.(node)}
      />
    </View>
  );
}

/** The title of an index column or a page bar: the 20pt title face, regular, tight. */
export function WorkspaceTitle(props: { text: string; class?: string }) {
  return (
    <Text role="header" class={`text-xl text-(--text-xl) font-normal leading-(--leading-24) tracking-[-0.03em] text-foreground ${props.class ?? ""}`} style={{ numberOfLines: 1 }}>
      {props.text}
    </Text>
  );
}

/**
 * An icon button of an index column's head: the standard round one (CircleButton, 38pt) with a
 * regular icon button's 16pt icon (BAR_ICON_SIZE), as the Topics and TODO heads' buttons are; its
 * title is its tooltip.
 */
export function HeadButton(props: { icon: IconName; title: string; disabled?: boolean; onPress: () => void; testID?: string; glass?: boolean }) {
  const floating = () => props.glass ?? isMobile();
  return (
    <ToolbarPill glass={floating()}>
      <ToolbarPillButton
        icon={props.icon}
        plain={floating()}
        label={props.title}
        disabled={props.disabled}
        onPress={() => props.onPress()}
        testID={props.testID}
      />
    </ToolbarPill>
  );
}

/**
 * Where the middle of the head's hairline lies down its 7pt canvas, which starts 1pt above the
 * head's bottom edge: the 1pt line fills the head's last point, so its bottom edge is the head's.
 */
export const INDEX_HEAD_RULE_LINE = 0.5;

/**
 * The index column of a workspace page: its head (the page title and actions, 57pt), an optional
 * search under it, then the list, which scrolls on its own and fades at an edge that hides rows.
 * Once rows have gone under the head, the head's hairline shows. On a phone it fills the page
 * (`fill`) and its rows run edge to edge.
 */
export function IndexColumn(props: {
  title: string;
  actions?: JSX.Element;
  /** Above the scrolling list (a search field), in a box padded 16pt (14 above). */
  top?: JSX.Element;
  /** Above the scrolling list as it is, with no box of its own: an `IndexSearch`. */
  search?: JSX.Element;
  fill?: boolean;
  label?: string;
  testID?: string;
  children?: JSX.Element;
  /** Draw the body yourself (a List that scrolls on its own). It is pulled up under the head where
   * the head is glass: start the list's content with `BarRoom` (components/frame/glassBar.tsx). */
  scroll?: boolean;
  /** The head's right padding: the gutter (default) or none (a row of buttons to the edge). */
  headRight?: "gutter" | "none";
  /** Classes of the list's content (default: 16pt all round, 2pt between rows). */
  listClass?: string;
  /** Its motion as a phone's pane (components/motion/PaneStack.tsx), and whether it is going out. */
  style?: Record<string, unknown>;
  hidden?: boolean;
  /** Remembers where the list is scrolled across visits of the page (lib/scrollMemory.ts). */
  memory?: ScrollMemory;
  /**
   * The head's bottom hairline sags under one of the `actions` (tabs in the head), as the Topics
   * head's does under its view toggle that is on (pages/chat/TopicSidebar.tsx): the x of that
   * action's centre in the actions' box, or null for a straight line. The head then draws this
   * line in place of its bottom border.
   */
  sag?: () => number | null;
  /**
   * Whether the list is scrolled from its top, for a body drawn yourself (`scroll={false}`, a List
   * of its own): the head's hairline follows it in place of the column's own scroller. Contacts
   * passes its library List's offset being above 0.
   */
  scrolled?: () => boolean;
  /** Hears where the head's parts lie in the column (tests): `head` (the whole bar), `head-row`, `head-title`, `head-actions` and `head-rule` (the sag's canvas). */
  onPartLayout?: PartLayoutListener;
}) {
  const edges = createScrollEdges({ start: false });
  // Whether rows have gone under the head: the body's own word, else the column's scroller's.
  const scrolled = () => (props.scrolled ? props.scrolled() : edges.scrolled());
  const parts = createPartProbe(() => props.onPartLayout);
  // Where the actions' box starts along the head, for the sag.
  const actionsX = signal<number | null>(null);
  const sagCenter = () => {
    const at = props.sag?.() ?? null;
    const x = actionsX();
    return at === null || x === null ? null : x + at;
  };
  // The slots, drawn once: reading a slot again draws it again, and a second search field takes
  // the first one's ref and keys.
  const top = untracked(() => props.top);
  const search = untracked(() => props.search);
  const hasTop = () => Boolean(top || search);
  const listPad = () => (props.fill ? (hasTop() ? "pt-2" : "pt-4") : hasTop() ? "px-4 pt-2" : "px-4 pt-4");
  // The head and what is fixed under it (a search) are one glass bar over the list
  // (components/frame/glassBar.tsx): the list runs on under all of it. Its height is measured (the
  // head's own until then).
  const headHeight = signal(0);
  const headRoom = () => headHeight() || CHROME_BAR_HEIGHT;
  let headNode: ViewRef | undefined;
  let actionsNode: ViewRef | undefined;
  return (
    <View
      testID={props.testID}
      accessibilityLabel={props.label ?? props.title}
      class={props.fill ? "flex-1" : "w-[310px] min-w-55"}
      style={props.style}
      accessibilityElementsHidden={props.hidden || undefined}
      importantForAccessibility={props.hidden ? "no-hide-descendants" : undefined}
    >
      <View
        class={`${props.sag ? "relative z-10" : ""} ${glassBarClass()}`}
        style={glassBarStyle()}
        ref={(node: ViewRef) => {
          headNode = node;
        }}
        onLayout={({ bounds }) => {
          headHeight.set(bounds.size.height);
          parts.report("head", headNode);
        }}
      >
        <View
          class={`h-[57px] flex-row items-center justify-between gap-3 ${props.sag ? "" : "border-b"}`}
          {...parts.probe(() => "head-row")}
          style={{
            paddingLeft: gutterX(),
            paddingRight: props.headRight === "none" && !props.fill ? 0 : gutterX(),
            borderColor: scrolled() ? withAlpha(String(token("line")), 0.35) : withAlpha(String(token("line")), 0),
            transitionProperty: "colors",
            transitionDuration: motionMs(MOTION_NORMAL),
            transitionTimingFunction: MOTION_EASE_CSS,
          }}
        >
          <View class="flex-1" {...parts.probe(() => "head-title")}>
            <WorkspaceTitle text={props.title} />
          </View>
          <If when={props.actions}>
            <View
              class="flex-row items-center gap-0.5"
              ref={(node: ViewRef) => {
                actionsNode = node;
              }}
              onLayout={({ bounds }) => {
                actionsX.set(bounds.origin.x);
                parts.report("head-actions", actionsNode);
              }}
            >
              {props.actions}
            </View>
          </If>
        </View>
        {/* The hairline on the head's bottom edge, as under the Topics head (its colour and weight):
            shown once the list has scrolled beneath, and dipping (in blue) under the action that is
            on. Its straight line fills the head's last point (INDEX_HEAD_RULE_LINE), so it ends
            exactly where the head does. The test id tells whether it shows. */}
        <If when={props.sag}>
          <View
            class="absolute bottom-0 left-0 right-0 h-px"
            style={{ backgroundColor: scrolled() ? String(token("line-faint")) : "rgba(0, 0, 0, 0)", pointerEvents: "none" }}
            testID={`${props.testID ?? "index-column"}-rule-${scrolled() ? "shown" : "hidden"}`}
            {...parts.probe(() => "head-rule")}
          />
        </If>
        <If when={top}>
          <View class="px-4 pb-2 pt-3.5">{top}</View>
        </If>
        <If when={search}>{search}</If>
      </View>
      <If when={props.scroll !== false} else={<View class="flex-1" style={underBar(headRoom())}>{props.children}</View>}>
        <Scroll
          class="flex-1"
          scrollbar={SCROLLBAR}
          contentClass="grow"
          ref={(node: ScrollRef) => props.memory?.ref(node)}
          onScroll={(event) => {
            edges.handlers.onScroll(event);
            props.memory?.onScroll(event);
          }}
          onLayout={edges.handlers.onLayout}
          scrollEventThrottle={edges.handlers.scrollEventThrottle}
          style={{ ...edges.style(), ...underBar(headRoom()) }}
        >
          <BarRoom height={headRoom()} />
          <View class={`grow gap-0.5 ${props.listClass ?? listPad()}`} style={{ paddingBottom: 16 + gutterY() }} onLayout={edges.onContentLayout}>
            {props.children}
          </View>
          <MobileBarSpacer />
        </Scroll>
      </If>
    </View>
  );
}

/** A group heading in an index: a small mono label, then a rule that runs out to the edge, fading. */
export function IndexDivider(props: { label: string; class?: string }) {
  return (
    <View class={`flex-row items-center gap-2.5 px-3.5 pb-1 pt-2.5 ${props.class ?? ""}`}>
      <Text role="header" class="font-mono text-(--text-11) font-medium uppercase leading-(--leading-15-4) tracking-[0.12em] text-muted-foreground" style={{ numberOfLines: 1 }}>
        {props.label}
      </Text>
      <View class="h-px flex-1" style={{ backgroundImage: `linear-gradient(to right, ${token("line-soft")}, ${withAlpha(String(token("line-soft")), 0)})` }} />
    </View>
  );
}

/**
 * One row of an index: a title (14pt, 16 on mobile; two lines at most) and a meta line (12pt),
 * something before (a 20pt icon, a profile image) and after (a count, a 16pt marker). `sliding`: the
 * list draws the selected fill as one gliding highlight, so the row keeps none of its own.
 */
export function IndexRow(props: {
  title: string;
  meta?: string;
  /** Lines of the meta (default 1; the skills list shows 2). */
  metaLines?: number;
  /** The meta fades when cut instead of ending in "…" (Contacts). */
  metaFade?: boolean;
  active?: boolean;
  sliding?: boolean;
  leading?: JSX.Element;
  trailing?: JSX.Element;
  icon?: IconName;
  onPress: () => void;
  onLayout?: (event: { bounds: { origin: { x: number; y: number }; size: { width: number; height: number } } }) => void;
  testID?: string;
  accessibilityLabel?: string;
}) {
  const phone = () => isMobile() && windowSize().width <= 620;
  const pad = () =>
    props.meta
      ? phone()
        ? "px-3 py-[11px]"
        : "pt-3 pr-[13px] pb-[11px] pl-3.5"
      : phone()
        ? "min-h-11 px-3 py-2.5"
        : "min-h-10 py-2 pr-[13px] pl-3.5";
  // The title's line: 15.1pt over a meta and 18.2 alone at 14pt, as much more at mobile's 16pt.
  const titleLeading = () =>
    isMobile() ? (props.meta ? "leading-(--leading-17-3)" : "leading-(--leading-20-8)") : props.meta ? "leading-(--leading-15-1)" : "leading-(--leading-18-2)";
  // The selected row hovered deepens its fill to 13 %: over the gliding highlight a 3 % layer, on
  // a row that draws its own fill the stronger fill itself.
  const hover = () => (props.active ? (props.sliding ? "hover:bg-hover-soft" : "hover:bg-selection-strong") : "hover:bg-hover-soft");
  return (
    <BaseButton
      testID={props.testID}
      onPress={() => props.onPress()}
      onLayout={props.onLayout}
      selected={props.active === true}
      accessibilityLabel={props.accessibilityLabel ?? props.title}
      class={`flex-row items-center gap-2.5 ${CONTROL_CORNERS} border border-transparent ${pad()} ${hover()} ${
        props.active && !props.sliding ? "bg-selection" : ""
      }`}
      style={ROW_TRANSITION}
      hoverStyle={ROW_HOVER}
    >
      <If when={props.icon}>
        <View class="size-5 items-center justify-center">
          {/* The row shown: its icon filled, in its title's ink. */}
          <Icon name={props.icon!} size={15} filled={!!props.active} color={props.active ? "foreground" : "muted-foreground"} />
        </View>
      </If>
      {props.leading}
      <View class="flex-1 gap-1">
        <Text class={`${listTitleSize(isMobile())} tracking-[-0.025em] text-foreground ${titleLeading()}`} style={{ numberOfLines: 2 }}>
          {props.title}
        </Text>
        <If when={props.meta}>
          <If
            when={props.metaFade}
            else={
              <Text class={`text-xs text-(--text-xs) leading-(--leading-16-8) ${props.active ? "text-subtle" : "text-muted-foreground"}`} style={{ numberOfLines: props.metaLines ?? 1 }}>
                {props.meta}
              </Text>
            }
          >
            <FadeText text={props.meta!} class={`text-xs text-(--text-xs) leading-(--leading-16-8) ${props.active ? "text-subtle" : "text-muted-foreground"}`} fade={29} />
          </If>
        </If>
      </View>
      {props.trailing}
    </BaseButton>
  );
}

/** The count at the end of an index row: mono 11pt, tabular. */
export function RowCount(props: { value: number | string }) {
  return <Text class="font-mono text-(--text-11) tabular-nums text-muted-foreground">{String(props.value)}</Text>;
}

/** A loading placeholder of `count` blocks. */
export function Blocks(props: { count?: number; height?: number; class?: string; label?: string }) {
  const rows = () => Array.from({ length: Math.max(1, props.count ?? 3) }, (_, index) => index);
  return (
    <View class={`gap-2 ${props.class ?? ""}`} accessibilityLabel={props.label}>
      <Each of={rows()}>{() => <View class={`${CONTROL_CORNERS} bg-muted`} style={{ height: props.height ?? 52 }} />}</Each>
    </View>
  );
}

/**
 * A boxed section (AppSection variant="boxed"): a hairline frame on the paper whose top strip is
 * the head, 48pt with a hairline under it: the title as a mono label (a name keeps its case,
 * `literal`; a section name is caps), the meta on the same line after it, cut to one line, and the
 * actions at the far end, one control high. The body is padded 16pt (`bodyClass` replaces it: a
 * list of rows carries its own inset).
 */
export function DetailCard(props: {
  title: string;
  meta?: JSX.Element | string;
  actions?: JSX.Element;
  children?: JSX.Element;
  /** The title is a name the user gave: its own case (default true). */
  literal?: boolean;
  bodyClass?: string;
  testID?: string;
  class?: string;
}) {
  const literal = () => props.literal !== false;
  return (
    <View testID={props.testID} class={`${CARD_CORNERS} border border-line-soft bg-paper/70 ${props.class ?? ""}`}>
      <View class={`flex-row items-center gap-2.5 ${headRowClass()} border-b border-line-soft px-4`} style={headRowHeight(48)}>
        <View selectable class="shrink" style={{ minWidth: 0 }}>
          <FadeText
            role="header"
            text={props.title}
            fade={26}
            class={`font-mono text-(--text-11) font-semibold leading-(--leading-15-4) text-subtle ${literal() ? "tracking-[0.02em]" : "uppercase tracking-[0.1em]"}`}
          />
        </View>
        <View class={headMetaClass()} style={{ minWidth: 0 }}>
          <If when={typeof props.meta === "string"} else={props.meta as JSX.Element}>
            <FadeText text={props.meta as string} fade={29} class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground" />
          </If>
        </View>
        <If when={props.actions}>
          <View class="-mr-1.5 h-8 flex-row items-center gap-1">{props.actions}</View>
        </If>
      </View>
      <View class={props.bodyClass ?? "gap-4 p-4"}>{props.children}</View>
    </View>
  );
}

/** A "⋯" button of a section head's action area: 32pt square, 16pt icon. */
export function MoreTrigger(props: { label: string; testID?: string }) {
  return (
    <View
      role="button"
      accessibilityLabel={props.label}
      testID={props.testID}
      class={`size-8 items-center justify-center ${CONTROL_CORNERS} hover:bg-hover active:bg-press`}
      style={ROW_TRANSITION}
    >
      <Icon name="PhDotsThree" size={16} color="subtle" />
    </View>
  );
}

/** Label-and-value rows between hairlines (ui-property-list). */
export function PropertyList(props: { children?: JSX.Element; testID?: string }) {
  return (
    <View testID={props.testID} class="border-t border-line-soft/80">
      {props.children}
    </View>
  );
}

/**
 * A label and its value: 12pt caps label in a 112pt column (88 on phones), 12pt value. Enlarged, a
 * phone's row has no room for both beside each other: the value lies under its label.
 */
export function PropertyRow(props: { label: string; children?: JSX.Element; center?: boolean; testID?: string }) {
  const stacked = () => textEnlarged() && isMobile();
  return (
    <View
      testID={props.testID}
      class={`border-b border-line-soft/80 py-[11px] ${stacked() ? "gap-1.5" : `flex-row ${props.center ? "items-center" : "items-start"} ${isMobile() ? "gap-3" : "gap-4"}`}`}
    >
      <Text
        class={`text-xs text-(--text-xs) uppercase leading-(--leading-15-6) tracking-[0.04em] text-muted-foreground ${stacked() ? "" : isMobile() ? "w-(--col-88)" : "w-(--col-112)"} ${props.center ? "" : "pt-[1.2px]"}`}
      >
        {props.label}
      </Text>
      <View class={stacked() ? "gap-2" : "flex-1 gap-2"} style={{ minWidth: 0 }}>
        {props.children}
      </View>
    </View>
  );
}

/** A value of a property row, as text that can be selected; `mono` (a path, an id) stays on one
 * line and fades where it is cut, with the whole text as its tooltip. */
export function PropertyText(props: { text: string; mono?: boolean; class?: string }) {
  return (
    <View selectable>
      <If when={props.mono} else={<Text class={`text-xs text-(--text-xs) leading-normal text-subtle ${props.class ?? ""}`}>{props.text}</Text>}>
        <FadeText text={props.text} fade={29} class={`font-mono text-xs text-(--text-xs) leading-normal text-foreground ${props.class ?? ""}`} />
      </If>
    </View>
  );
}

/** A link inside a property: blue, underlined on hover; opens outside the app. */
export function LinkText(props: { text: string; onPress: () => void; testID?: string }) {
  return (
    <Text testID={props.testID} role="link" onPress={() => props.onPress()} class="text-xs text-(--text-xs) leading-normal text-blue hover:underline">
      {props.text}
    </Text>
  );
}

/**
 * The phone's page bar while one item is open: back (the shared BackButton, as big as Todo's
 * view tabs), then its title (the workspace title face). Android's Back does what its back
 * arrow does while it shows.
 */
export function MobileBar(props: {
  title: string;
  backLabel: string;
  onBack?: () => void;
  actions?: JSX.Element;
  phoneActions?: JSX.Element;
  /** The scroller under it runs on behind it (components/frame/phoneBar.tsx: `underPageBar()` on
   * that scroller, `PageBarRoom` at the start of its content). */
  glass?: boolean;
  /** Hears where the back arrow lies on the page as `back` (tests). */
  onPartLayout?: PartLayoutListener;
}) {
  onSystemBack(
    () => Boolean(props.onBack),
    () => props.onBack?.(),
  );
  const back = () => (
    <If when={props.onBack}>
      <BackButton title={props.backLabel} onPress={() => props.onBack?.()} testID="mobile-back" onPartLayout={props.onPartLayout} />
    </If>
  );
  return (
    // On a phone, the floating row (components/frame/phoneBar.tsx): the back circle and the title,
    // plain and centred. The slot keeps the back circle's room while the pane goes out without it.
    <If
      when={isMobile()}
      else={
        <View
          class={`h-[57px] flex-row items-center gap-2 border-b border-line-soft ${props.glass ? glassBarClass() : ""}`}
          style={{ paddingLeft: gutterX(), paddingRight: gutterX(), ...(props.glass ? glassBarStyle() : {}) }}
        >
          {back()}
          <View class="flex-1">
            <WorkspaceTitle text={props.title} />
          </View>
          {props.actions}
        </View>
      }
    >
      <PhoneBar back={<View style={{ minWidth: PHONE_BAR_ISLAND, minHeight: PHONE_BAR_ISLAND }}>{back()}</View>} title={props.title} actions={props.phoneActions ?? props.actions} />
    </If>
  );
}

/** A section title inside a card (Contacts: Connections, Memories, Activity): 14pt semibold. */
export function SubHeading(props: { text: string; right?: JSX.Element }) {
  return (
    <View class="flex-row items-center justify-between gap-2">
      <Text role="header" class="text-sm text-(--text-sm) font-semibold leading-(--leading-18-9) text-foreground">
        {props.text}
      </Text>
      {props.right}
    </View>
  );
}

/** A small mono caps label (SKILL.md's head, the store's doc label). */
export function MonoLabel(props: { text: string; class?: string }) {
  return (
    <Text class={`font-mono text-(--text-11) font-medium uppercase leading-none tracking-[0.12em] text-muted-foreground ${props.class ?? ""}`}>
      {props.text}
    </Text>
  );
}

/**
 * A switch with no visible label; `label` is what screen readers say (AppSwitch with aria-label).
 * The same look as ui.tsx's Toggle: a 34x20 square track, ink when on, and a 14pt thumb that
 * springs across.
 */
export function SwitchOnly(props: {
  checked: boolean;
  onChange?: (checked: boolean) => void;
  label: string;
  disabled?: boolean;
  testID?: string;
}) {
  return (
    <Switch
      checked={props.checked}
      disabled={props.disabled}
      onChange={({ checked }) => props.onChange?.(checked)}
      accessibilityLabel={props.label}
      testID={props.testID}
      hitSlop={6}
      class="group flex-row items-center disabled:opacity-50"
      trackClass={SWITCH_TRACK_CLASS}
      thumbClass={SWITCH_THUMB_CLASS}
      thumbStyle={switchThumbStyle()}
    />
  );
}

/** A caret that turns (0 → `turn` degrees) as its section opens, instead of swapping icons. */
export function TurnCaret(props: { open: boolean; turn?: number; size?: number; duration?: number; icon?: IconName; class?: string }) {
  return (
    <View
      accessibilityElementsHidden
      class={props.class}
      style={{
        rotate: props.open ? `${props.turn ?? 180}deg` : "0deg",
        transitionProperty: "transform",
        transitionDuration: motionMs(props.duration ?? 160),
        transitionTimingFunction: props.duration ? MOTION_EASE_CSS : "ease",
      }}
    >
      <Icon name={props.icon ?? "PhCaretDown"} size={props.size ?? 12} color="muted-foreground" />
    </View>
  );
}

