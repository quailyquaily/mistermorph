// Solo's dashboard (FT215): the column at the right of Solo's own conversation on a wide window, and
// on a phone a sheet from the right over it (pages/chat/ChatPage.tsx). Three sections, one under another
// in one scroller. The last two are a few rows each and a way to all of them
// (pages/solo/SoloOverviewPages.tsx):
//
//   - the pinned topics, Solo's threads and the ordinary ones, all that were read of them (FT222): no
//     order or pin is changed here, and no older topics are asked for;
//   - the current work threads, in three groups that fold each on its own (Wait for you, Working, and
//     the other threads); a thread is in one of them, and moves by itself as its work does;
//   - the jobs at work: the topics whose runs are running now, whatever their schedules say.
//
// A group is shut until the reader opens it, but the one that waits for them is open while a thread is
// in it, unless they shut it (FT227, pages/chat/chatController.ts `soloGroupsDerived`). It only shows:
// what the rows are is decided in lib/core/solo-overview.js and read in ./soloWork.ts.
import { computed, Scroll, Text, View } from "nsh";
import { t } from "../../components/chat/i18n";
import { createScrollEdges, SCROLLBAR } from "../../components/motion/ScrollEdges";
import { Accordion, ACCORDION_TITLE_INSET, type AccordionFocus } from "../../components/shared/Accordion";
import { TipButton, Tip } from "../../components/ui";
import { SOLO_PREVIEW_ROWS } from "../../lib/core/solo-overview.js";
import { SoloGroupState, SoloJobRowView, SoloListState, SoloLoadError, soloPinnedGroup, SoloPinnedRowView, soloThreadGroups, SoloThreadRowView, SoloUnavailable } from "./SoloRows";
import { soloJobs, soloJobsError, soloJobsStatus, soloThreadsError, soloThreadsStatus, useSoloPinnedOrder, useSoloWork, type SoloThreadGroup } from "./soloWork";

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
        class={`${props.mobile ? "h-11 px-3" : "h-6 px-2.5"} items-center justify-center rounded-(--radius) transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover`}
      >
        <Text class="text-xs text-(--text-xs) font-medium leading-(--leading-16) text-ink">{t("solo_see_all")}</Text>
      </TipButton>
    </View>
  );
}

/** The pinned topics, or the few words in their place. */
function PinnedSection(props: { mobile: boolean; onOpenTopic: (id: string, topic: any) => void }) {
  useSoloPinnedOrder();
  const group = computed(soloPinnedGroup);
  const rows = () => group().rows();
  return (
    <View class="gap-1" testID="solo-pinned-section">
      <View
        class={`${props.mobile ? "min-h-11" : "min-h-6"} flex-row items-center gap-2 px-3`}
        role="header"
        accessibilityLabel={[group().title, group().countLabel()].filter(Boolean).join(", ")}
        testID="solo-pinned-heading"
      >
        <Text class="min-w-0 shrink text-sm text-(--text-sm) font-medium leading-(--leading-20) text-foreground">{group().title}</Text>
        <If when={group().count()}>
          <Text class="font-mono text-(--text-11) leading-(--leading-20) text-muted-foreground" testID="solo-pinned-count">
            {group().count()}
          </Text>
        </If>
      </View>
      <View>
        <Each of={rows()} key={(row) => row.id}>
          {(row) => <SoloPinnedRowView row={row()} mobile={props.mobile} onOpen={(open) => props.onOpenTopic(open.id, open.topic)} />}
        </Each>
        <SoloListState rows={rows().length} status={group().status()} error={group().error()} empty={group().empty()} testID="solo-pinned" />
      </View>
    </View>
  );
}

export function SoloDashboard(props: {
  /** The open groups of the threads. */
  open: readonly SoloThreadGroup[];
  onOpenChange: (open: SoloThreadGroup[]) => void;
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
  // The other threads are read off the topic list: as far as a few rows need it, while they are shown.
  useSoloWork(() => (props.open.includes("other") ? { kind: "threads", rows: SOLO_PREVIEW_ROWS } : null));
  const edges = createScrollEdges({ start: false });
  const groups = computed(soloThreadGroups);
  const groupOf = (id: string) => groups().find((group) => group.id === id)!;
  const jobs = () => soloJobs("working");
  const threadGroup = (id: string, focus: AccordionFocus) => {
    const rows = () => groupOf(id).rows();
    return (
      <View class="pb-1">
        <Each of={rows().slice(0, SOLO_PREVIEW_ROWS)} key={(row) => row.id}>
          {(row) => <SoloThreadRowView row={row()} mobile={props.mobile} onOpen={(open) => props.onOpenTopic(open.id, open.topic)} focus={focus} />}
        </Each>
        <SoloGroupState
          rows={rows().length}
          status={groupOf(id).status()}
          error={groupOf(id).error()}
          empty={groupOf(id).empty()}
          indent={ACCORDION_TITLE_INSET}
          testID={`solo-threads-${id}`}
        />
      </View>
    );
  };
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
          <PinnedSection mobile={props.mobile} onOpenTopic={(id, topic) => props.onOpenTopic(id, topic)} />
          <View class="h-5" />
          <View class="gap-1" testID="solo-threads-section">
            <SectionHead
              title={t("solo_threads_section")}
              seeAll={t("solo_threads_see_all")}
              mobile={props.mobile}
              onSeeAll={() => props.onSeeAll("threads")}
              testID="solo-threads-see-all"
            />
            <SoloLoadError status={soloThreadsStatus("waiting")} error={soloThreadsError()} testID="solo-threads" />
            <If when={soloThreadsStatus("waiting") !== "unavailable"} else={<SoloUnavailable testID="solo-threads" />}>
              <Accordion
                sections={groups().map((group) => ({ id: group.id, title: group.title, count: group.count(), countLabel: group.countLabel() }))}
                open={props.open}
                onChange={(open) => props.onOpenChange(open as SoloThreadGroup[])}
                content={threadGroup}
                mobile={props.mobile}
                testID="solo-group"
              />
            </If>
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
                empty={t("solo_jobs_empty_working")}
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
