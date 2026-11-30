// Solo's two overview pages (FT215), from its dashboard's See all: every work thread Solo started, in
// the dashboard's groups, and the topics of the jobs, those at work and the others. Every group shows
// at once, under its heading, and a topic is in one of them; together they are all there is. Pages of
// their own under the agent's address, so a link, a reload and the browser's history find them again.
// A topic opened here comes back here (lib/topicOrigin.ts), to the same place; Back goes to Solo.
//
// The rows are the dashboard's, of the same answers (./soloWork.ts). The last group reads older topics
// as far as asked for, a press at a time, as the topic list does; the others are whole as they are.
import type { JSX, ScrollRef, ViewRef } from "nsh";
import { computed, effect, Scroll, Text, untracked, View } from "nsh";
import { t } from "../../components/chat/i18n";
import { MobileBarSpacer } from "../../components/frame/mobileBar";
import { createScrollEdges, SCROLLBAR } from "../../components/motion/ScrollEdges";
import { gutterX } from "../../components/knowledge/parts";
import { BackButton, Icon, Page, PageTitle, Spinner } from "../../components/ui";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { endpointState } from "../../lib/core/context.js";
import { soloShownGroup } from "../../lib/core/solo-overview.js";
import { SOLO_TOPIC_ID } from "../../lib/core/solo.js";
import { currentRoute, goBackTo, navigate, navigation } from "../../lib/router";
import { isMobile } from "../../lib/shell";
import { forgetScroll, scrollAreaKey, useScrollMemory } from "../../lib/scrollMemory";
import { onSystemBack } from "../../lib/systemBack";
import { SoloGroupState, SoloJobRowView, SoloLoadError, soloJobGroups, soloThreadGroups, SoloThreadRowView, SoloUnavailable, type SoloGroup } from "./SoloRows";
import {
  loadOlderSolo,
  soloHasOlder,
  soloJobs,
  soloJobsError,
  soloLoadingOlder,
  soloOlderError,
  soloThreads,
  soloThreadsError,
  useSoloWork,
} from "./soloWork";

/** A page starts with at least so many rows, of all its groups together (or all there are). */
const FIRST_ROWS = 20;

/** The page was opened from Solo: there again, by the history's own step where it leads there. */
function backToSolo() {
  const path = endpointRoutePath(untracked(() => endpointState.selectedRef), `/chat/${SOLO_TOPIC_ID}`);
  if (path) void goBackTo(path);
}

function openTopic(id: string) {
  const path = id ? endpointRoutePath(untracked(() => endpointState.selectedRef), `/chat/${encodeURIComponent(id)}`) : "";
  if (path) void navigate(path, { motion: "forward" });
}

/** The group the address begins at (`?show=`, which chose a selection before the pages had sections). */
function shownGroup(groups: { id: string }[]) {
  return soloShownGroup(untracked(currentRoute).query.show, groups.map((group) => group.id)) as string;
}

/** The last row of a list of all of them, while the agent has older topics. */
function OlderRow(props: { kind: "threads" | "jobs" }) {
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
      class="min-h-12 flex-row items-center gap-2.5 rounded-(--radius) px-3 py-2 transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover"
      testID="solo-load-older"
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

/** One group: its heading, then its rows or the few words in their place. */
function Section<Row, ID extends string>(props: { group: SoloGroup<Row, ID>; row: (row: () => Row) => JSX.Element; rowKey: (row: Row) => string; testID: string; onNode: (node: ViewRef) => void }) {
  return (
    <View ref={(node: ViewRef) => props.onNode(node)} class="pb-3" testID={`${props.testID}-${props.group.id}`}>
      <View
        class="flex-row items-center gap-2 px-3 pb-1 pt-2"
        role="header"
        accessibilityLevel={2}
        accessibilityLabel={[props.group.title, props.group.countLabel()].filter(Boolean).join(", ")}
        testID={`${props.testID}-${props.group.id}-heading`}
      >
        <Text class="min-w-0 shrink text-sm text-(--text-sm) font-medium leading-(--leading-20) text-foreground">{props.group.title}</Text>
        <If when={props.group.count()}>
          <Text class="font-mono text-(--text-11) leading-(--leading-20) text-muted-foreground" testID={`${props.testID}-${props.group.id}-count`}>
            {props.group.count()}
          </Text>
        </If>
        <View class="h-px min-w-2 flex-1 bg-linear-to-r from-line-soft to-transparent" />
      </View>
      <Each of={props.group.rows()} key={(row) => props.rowKey(row)}>
        {(row) => props.row(row)}
      </Each>
      <SoloGroupState
        rows={props.group.rows().length}
        status={props.group.status()}
        error={props.group.error()}
        empty={props.group.empty()}
        testID={`${props.testID}-${props.group.id}`}
      />
    </View>
  );
}

/**
 * A page of every group, one under another in one scroller whose place is kept. `show` of the address
 * says which group to begin at: once, for an address that was opened, never for a place come back to,
 * and not over the reader's own scroll.
 */
function Sections<Row, ID extends string>(props: {
  title: string;
  groups: SoloGroup<Row, ID>[];
  error: string;
  kind: "threads" | "jobs";
  row: (row: () => Row) => JSX.Element;
  rowKey: (row: Row) => string;
  testID: string;
}) {
  // Android's Back and iOS's swipe do what the arrow does; a browser's own Back is the history's.
  onSystemBack(() => true, backToSolo);
  const edges = createScrollEdges({ start: false });
  const area = "sections";
  const any = () => props.groups.some((group) => group.rows().length > 0);
  // The last group has the most of the page's length: its place waits for that one.
  const known = () => {
    const last = props.groups[props.groups.length - 1];
    return last.rows().length > 0 || last.status() !== "loading" || props.error !== "";
  };
  const opened = untracked(navigation);
  const startAt = opened && opened.kind !== "pop" && opened.motion !== "back" ? shownGroup(untracked(() => props.groups)) : "";
  // An address that says where to begin begins there, not where an earlier visit was left.
  if (startAt) forgetScroll(scrollAreaKey(2, area));
  const memory = useScrollMemory({ column: 2, area, ready: known });
  const nodes = new Map<string, ViewRef>();
  let scroller: ScrollRef | undefined;
  let looking = startAt;
  // What is over the group is whole: it is where it will stay.
  const reachable = () => {
    const at = props.groups.findIndex((group) => group.id === startAt);
    return props.groups.slice(0, at).every((group) => group.status() === "ready" && group.error() === "");
  };
  const reach = async () => {
    const node = nodes.get(looking);
    looking = "";
    if (!node || !scroller) return;
    const [section, page] = await Promise.all([node.measure(), scroller.measure()]);
    if (section && page) memory.place(section.pagePosition.y - page.pagePosition.y);
  };
  effect(() => {
    if (!startAt || !reachable()) return;
    untracked(() => {
      if (looking) void reach();
    });
  });
  const unavailable = () => props.groups[0].status() === "unavailable";
  return (
    <Page
      scroll={false}
      leading={
        <View class="flex-1 flex-row items-center gap-2">
          <BackButton title={t("chat_back_to_solo")} onPress={backToSolo} testID="solo-overview-back" />
          <PageTitle text={props.title} />
        </View>
      }
      testID={props.testID}
    >
      <Scroll
        class="flex-1"
        testID={`${props.testID}-list`}
        ref={(node) => {
          scroller = node;
          memory.ref(node);
        }}
        onScroll={(event) => {
          edges.handlers.onScroll(event);
          memory.onScroll(event);
        }}
        onLayout={edges.handlers.onLayout}
        scrollEventThrottle={edges.handlers.scrollEventThrottle}
        style={edges.style()}
        scrollbar={SCROLLBAR}
      >
        <View onLayout={edges.onContentLayout} class="w-full max-w-[832px] self-center pb-4 pt-2" style={{ paddingHorizontal: isMobile() ? 0 : gutterX() }}>
          <SoloLoadError status={props.groups[0].status()} error={props.error} testID={props.testID} />
          <If when={!unavailable()} else={<SoloUnavailable testID={props.testID} />}>
            <Each of={props.groups} key={(group) => group.id}>
              {(group) => (
                <Section
                  group={group()}
                  row={props.row}
                  rowKey={props.rowKey}
                  testID={props.testID}
                  onNode={(node) => nodes.set(untracked(() => group().id), node)}
                />
              )}
            </Each>
          </If>
          <If when={soloHasOlder() && any()}>
            <OlderRow kind={props.kind} />
          </If>
        </View>
        <MobileBarSpacer />
      </Scroll>
    </Page>
  );
}

export function SoloThreadsPage() {
  useSoloWork(() => ({ kind: "threads", rows: FIRST_ROWS }));
  const groups = computed(soloThreadGroups);
  return (
    <Sections
      title={t("solo_threads_title")}
      groups={groups()}
      error={soloThreadsError() || (soloThreads("all").length === 0 ? soloOlderError() : "")}
      kind="threads"
      rowKey={(row) => row.id}
      row={(row) => <SoloThreadRowView row={row()} mobile={isMobile()} onOpen={(open) => openTopic(open.id)} />}
      testID="solo-threads-page"
    />
  );
}

export function SoloJobsPage() {
  useSoloWork(() => ({ kind: "jobs", rows: FIRST_ROWS }));
  const groups = computed(soloJobGroups);
  return (
    <Sections
      title={t("solo_jobs_title")}
      groups={groups()}
      error={soloJobsError() || (soloJobs("all").length === 0 ? soloOlderError() : "")}
      kind="jobs"
      rowKey={(row) => row.key}
      row={(row) => <SoloJobRowView row={row()} mobile={isMobile()} onOpen={(open) => openTopic(open.topicID)} />}
      testID="solo-jobs-page"
    />
  );
}
