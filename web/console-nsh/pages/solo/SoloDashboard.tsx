// Solo's dashboard (FT215): the column at the right of Solo's own conversation on a wide window, and
// on a phone a sheet from the right over it (pages/chat/ChatPage.tsx). Two sections, each a few rows
// and a way to all of them (pages/solo/SoloOverviewPages.tsx):
//
//   - the current work threads, in one of three selections (Wait for you, Working, All), which overlap;
//   - the jobs at work: the topics whose runs are running now, whatever their schedules say.
//
// It only shows: what the rows are is decided in lib/core/solo-overview.js and read in ./soloWork.ts.
import { Scroll, Text, View } from "nsh";
import { t } from "../../components/chat/i18n";
import { createScrollEdges, SCROLLBAR } from "../../components/motion/ScrollEdges";
import { Tabs, TipButton, Tip } from "../../components/ui";
import { SOLO_PREVIEW_ROWS, SOLO_THREAD_FILTERS } from "../../lib/core/solo-overview.js";
import { SoloJobRowView, SoloListState, soloJobsEmpty, SoloThreadRowView, soloThreadsEmpty } from "./SoloRows";
import {
  soloJobs,
  soloJobsError,
  soloJobsStatus,
  soloThreads,
  soloThreadsError,
  soloThreadsStatus,
  useSoloWork,
  type SoloThreadFilter,
} from "./soloWork";

/** The three selections, in their order; the first two say how many threads they hold. */
export function soloThreadTabs(prefix: string) {
  return (SOLO_THREAD_FILTERS as SoloThreadFilter[]).map((id) => {
    const count = id === "all" ? 0 : soloThreads(id).length;
    return { id, label: t(`solo_filter_${id}`), count: count > 0 ? count : undefined, testID: `${prefix}-${id}` };
  });
}

function SectionHead(props: { title: string; seeAll: string; mobile: boolean; onSeeAll: () => void; testID: string }) {
  return (
    <View class="flex-row items-center gap-2 pl-3">
      <Text class="min-w-0 flex-1 text-sm text-(--text-sm) font-medium leading-(--leading-20) text-foreground" role="header">
        {props.title}
      </Text>
      <TipButton
        onPress={() => props.onSeeAll()}
        accessibilityLabel={props.seeAll}
        tooltip={<Tip text={props.seeAll} />}
        testID={props.testID}
        class={`${props.mobile ? "h-11 px-3" : "h-8 px-2.5"} items-center justify-center rounded-(--radius) transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover`}
      >
        <Text class="text-xs text-(--text-xs) font-medium leading-(--leading-16) text-ink">{t("solo_see_all")}</Text>
      </TipButton>
    </View>
  );
}

export function SoloDashboard(props: {
  filter: SoloThreadFilter;
  onFilter: (filter: SoloThreadFilter) => void;
  onOpenTopic: (id: string, topic: any) => void;
  onSeeAll: (page: "threads" | "jobs") => void;
  mobile: boolean;
  /**
   * In the phone's sheet: from its top, with no toolbar pill over it, and on the sheet's own paper.
   * The sheet's paper runs under the system bars and pads what is in it out from under them
   * (pages/chat/WorkspacePanel.tsx `WorkspaceSheet`): a ground of the dashboard's own would end
   * below the status bar and leave the paper showing there as a strip of another colour.
   */
  sheet?: boolean;
  class?: string;
  style?: Record<string, unknown>;
}) {
  useSoloWork(() => (props.filter === "all" ? { kind: "threads", rows: SOLO_PREVIEW_ROWS } : null));
  const edges = createScrollEdges({ start: false });
  const threads = () => soloThreads(props.filter);
  const jobs = () => soloJobs("working");
  return (
    <View class={`${props.sheet ? "" : "bg-sidebar"} ${props.class ?? ""}`} style={props.style} accessibilityLabel={t("solo_dashboard_title")} testID="chat-solo-dashboard">
      <Scroll
        class="flex-1"
        testID="chat-solo-dashboard-scroll"
        onScroll={edges.handlers.onScroll}
        onLayout={edges.handlers.onLayout}
        scrollEventThrottle={edges.handlers.scrollEventThrottle}
        style={edges.style()}
        scrollbar={SCROLLBAR}
      >
        <View onLayout={edges.onContentLayout} class={props.mobile ? "px-1" : "px-3"}>
          {/* The toolbar pill lies over the column's top right corner. */}
          <View class={props.sheet ? "h-3" : "h-[57px]"} testID="chat-solo-dashboard-top" />
          <View class="gap-1" testID="solo-threads-section">
            <SectionHead
              title={t("solo_threads_section")}
              seeAll={t("solo_threads_see_all")}
              mobile={props.mobile}
              onSeeAll={() => props.onSeeAll("threads")}
              testID="solo-threads-see-all"
            />
            <View>
              <Tabs
                items={soloThreadTabs("solo-filter")}
                value={props.filter}
                onChange={(id) => props.onFilter(id as SoloThreadFilter)}
                equal
                narrow
                accessibilityLabel={t("solo_filter_label")}
                testID="solo-filter"
              />
            </View>
            <View class="pt-1">
              <Each of={threads().slice(0, SOLO_PREVIEW_ROWS)} key={(row) => row.id}>
                {(row) => <SoloThreadRowView row={row()} mobile={props.mobile} onOpen={(open) => props.onOpenTopic(open.id, open.topic)} />}
              </Each>
              <SoloListState
                rows={threads().length}
                status={soloThreadsStatus(props.filter)}
                error={soloThreadsError()}
                empty={soloThreadsEmpty(props.filter)}
                testID="solo-threads"
              />
            </View>
          </View>
          <View class="h-5" />
          <View class="gap-1" testID="solo-jobs-section">
            <SectionHead
              title={t("solo_jobs_section")}
              seeAll={t("solo_jobs_see_all")}
              mobile={props.mobile}
              onSeeAll={() => props.onSeeAll("jobs")}
              testID="solo-jobs-see-all"
            />
            <View>
              <Each of={jobs().slice(0, SOLO_PREVIEW_ROWS)} key={(row) => row.key}>
                {(row) => <SoloJobRowView row={row()} mobile={props.mobile} onOpen={(open) => props.onOpenTopic(open.topicID, open.topic)} />}
              </Each>
              <SoloListState
                rows={jobs().length}
                status={soloJobsStatus("working")}
                error={soloJobsError()}
                empty={soloJobsEmpty("working")}
                testID="solo-jobs"
              />
            </View>
          </View>
          <View class="h-6" />
        </View>
      </Scroll>
    </View>
  );
}
