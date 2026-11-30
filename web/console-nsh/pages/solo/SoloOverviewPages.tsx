// Solo's two overview pages (FT215), from its dashboard's See all: every work thread Solo started, in
// the dashboard's three selections, and the topics of the jobs, those at work or all there are. Pages
// of their own under the agent's address, the selection in it (`/e/<agent>/solo/threads?show=working`),
// so a link, a reload and the browser's history find them again. A topic opened here comes back here
// (lib/topicOrigin.ts), to the same selection and place; Back goes to Solo.
//
// The rows are the dashboard's, of the same answers (./soloWork.ts). All reads older topics as far as
// asked for, a press at a time, as the topic list does; the other selections are whole as they are.
import { Scroll, Text, untracked, View } from "nsh";
import { t } from "../../components/chat/i18n";
import { MobileBarSpacer } from "../../components/frame/mobileBar";
import { createScrollEdges, SCROLLBAR } from "../../components/motion/ScrollEdges";
import { gutterX } from "../../components/knowledge/parts";
import { BackButton, Icon, Page, PageTitle, Spinner, Tabs, type TabItem } from "../../components/ui";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { endpointState } from "../../lib/core/context.js";
import { SOLO_JOB_FILTERS, soloJobFilter, soloThreadFilter } from "../../lib/core/solo-overview.js";
import { SOLO_TOPIC_ID } from "../../lib/core/solo.js";
import { currentRoute, locationOf, navigate } from "../../lib/router";
import { isMobile } from "../../lib/shell";
import { useScrollMemory } from "../../lib/scrollMemory";
import { onSystemBack } from "../../lib/systemBack";
import { soloThreadTabs } from "./SoloDashboard";
import { SoloJobRowView, SoloListState, soloJobsEmpty, SoloThreadRowView, soloThreadsEmpty } from "./SoloRows";
import {
  loadOlderSolo,
  soloHasOlder,
  soloJobs,
  soloJobsError,
  soloJobsStatus,
  soloLoadingOlder,
  soloOlderError,
  soloThreads,
  soloThreadsError,
  soloThreadsStatus,
  useSoloWork,
  type SoloJobFilter,
  type SoloThreadFilter,
} from "./soloWork";

/** A page of a list of all of them starts with at least so many rows (or all there are). */
const FIRST_ROWS = 20;

/** Solo's conversation takes the page's place in the history, as it does of a thread when Back goes there. */
function backToSolo() {
  const path = endpointRoutePath(untracked(() => endpointState.selectedRef), `/chat/${SOLO_TOPIC_ID}`);
  if (path) void navigate(path, { replace: true, motion: "back" });
}

function openTopic(id: string) {
  const path = id ? endpointRoutePath(untracked(() => endpointState.selectedRef), `/chat/${encodeURIComponent(id)}`) : "";
  if (path) void navigate(path, { motion: "forward" });
}

/** The selection is the address's: choosing one takes the address's place, not another history entry. */
function choose(filter: string) {
  const route = untracked(currentRoute);
  void navigate(locationOf(route.path, { ...route.query, show: filter }), { replace: true });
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

/** One selection's list: its own scroller, whose place is kept for it. */
function List(props: { filter: string; ready: boolean; rows: () => any; state: () => any; older: boolean; kind: "threads" | "jobs" }) {
  const edges = createScrollEdges({ start: false });
  const memory = useScrollMemory({ column: 2, area: `solo-${untracked(() => props.filter)}`, ready: () => props.ready });
  return (
    <Scroll
      class="flex-1"
      testID={`solo-list-${props.filter}`}
      ref={(node) => memory.ref(node)}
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
        {props.rows()}
        {props.state()}
        <If when={props.older}>
          <OlderRow kind={props.kind} />
        </If>
      </View>
      <MobileBarSpacer />
    </Scroll>
  );
}

function OverviewFrame(props: {
  title: string;
  tabs: TabItem[];
  tabsLabel: string;
  filter: string;
  children: any;
  testID: string;
}) {
  // Android's Back and iOS's swipe do what the arrow does; a browser's own Back is the history's.
  onSystemBack(() => true, backToSolo);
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
      <View class="flex-1">
        <View class="w-full max-w-[832px] self-center pt-2" style={{ paddingHorizontal: gutterX() }}>
          <Tabs items={props.tabs} value={props.filter} onChange={choose} accessibilityLabel={props.tabsLabel} testID={`${props.testID}-filter`} />
        </View>
        {props.children}
      </View>
    </Page>
  );
}

export function SoloThreadsPage() {
  const filter = () => soloThreadFilter(currentRoute().query.show) as SoloThreadFilter;
  useSoloWork(() => (filter() === "all" ? { kind: "threads", rows: FIRST_ROWS } : null));
  return (
    <OverviewFrame
      title={t("solo_threads_title")}
      tabs={soloThreadTabs("solo-threads-page-filter")}
      tabsLabel={t("solo_filter_label")}
      filter={filter()}
      testID="solo-threads-page"
    >
      <Each of={[filter()]} key={(id) => id}>
        {(id) => (
          <List
            filter={id()}
            kind="threads"
            ready={soloThreadsStatus(id()) === "ready" || soloThreads(id()).length > 0}
            older={id() === "all" && soloHasOlder() && soloThreads("all").length > 0}
            rows={() => (
              <Each of={soloThreads(id())} key={(row) => row.id}>
                {(row) => <SoloThreadRowView row={row()} mobile={isMobile()} onOpen={(open) => openTopic(open.id)} />}
              </Each>
            )}
            state={() => (
              <SoloListState
                rows={soloThreads(id()).length}
                status={soloThreadsStatus(id())}
                error={soloThreadsError() || (id() === "all" && soloThreads(id()).length === 0 ? soloOlderError() : "")}
                empty={soloThreadsEmpty(id())}
                testID="solo-threads-page"
              />
            )}
          />
        )}
      </Each>
    </OverviewFrame>
  );
}

export function SoloJobsPage() {
  const filter = () => soloJobFilter(currentRoute().query.show) as SoloJobFilter;
  useSoloWork(() => (filter() === "all" ? { kind: "jobs", rows: FIRST_ROWS } : null));
  const tabs = () =>
    (SOLO_JOB_FILTERS as SoloJobFilter[]).map((id) => {
      const count = id === "working" ? soloJobs("working").length : 0;
      return { id, label: t(`solo_filter_${id}`), count: count > 0 ? count : undefined, testID: `solo-jobs-page-filter-${id}` };
    });
  return (
    <OverviewFrame title={t("solo_jobs_title")} tabs={tabs()} tabsLabel={t("solo_jobs_filter_label")} filter={filter()} testID="solo-jobs-page">
      <Each of={[filter()]} key={(id) => id}>
        {(id) => (
          <List
            filter={id()}
            kind="jobs"
            ready={soloJobsStatus(id()) === "ready" || soloJobs(id()).length > 0}
            older={id() === "all" && soloHasOlder() && soloJobs("all").length > 0}
            rows={() => (
              <Each of={soloJobs(id())} key={(row) => row.key}>
                {(row) => <SoloJobRowView row={row()} mobile={isMobile()} onOpen={(open) => openTopic(open.topicID)} />}
              </Each>
            )}
            state={() => (
              <SoloListState
                rows={soloJobs(id()).length}
                status={soloJobsStatus(id())}
                error={soloJobsError() || (id() === "all" && soloJobs(id()).length === 0 ? soloOlderError() : "")}
                empty={soloJobsEmpty(id())}
                testID="solo-jobs-page"
              />
            )}
          />
        )}
      </Each>
    </OverviewFrame>
  );
}
