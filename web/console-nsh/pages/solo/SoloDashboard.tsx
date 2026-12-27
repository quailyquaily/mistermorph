// Solo's dashboard (FT215): Solo mode's column on a wide window, and on a phone a sheet from the
// right over Solo's conversation (pages/chat/ChatPage.tsx). On the wide window it stands at the right
// of Solo's own conversation and at the left of a topic opened from it: the same column there, with
// its groups and its place in the scroller as they were (FT255). So it has what a page's list has:
// Solo's own row as its head, the way back to its conversation, which stays while the rows scroll,
// and the open topic's row is the selected one, wherever its work moves it. Under the head, three
// sections, one under another in one scroller. The last two are a few rows each and a way to all of them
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
import type { JSX } from "nsh";
import { computed, Scroll, Text, View } from "nsh";
import { t } from "../../components/chat/i18n";
import { createScrollEdges, SCROLLBAR } from "../../components/motion/ScrollEdges";
import { Accordion, ACCORDION_TITLE_INSET, type AccordionFocus } from "../../components/shared/Accordion";
import { CARD_CORNERS, CONTROL_CORNERS } from "../../components/corners";
import { BackButton, Button, Icon, TipButton, Tip } from "../../components/ui";
import { SOLO_PREVIEW_ROWS } from "../../lib/core/solo-overview.js";
import { dismissSoloAwayDigest, useSoloAwayDigest, type SoloAwayDigest, type SoloAwayItem } from "./soloAwayDigest";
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
        class={`${props.mobile ? "h-11 px-3" : "h-6 px-2.5"} items-center justify-center rounded-full transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover`}
      >
        <Text class="text-xs text-(--text-xs) font-medium leading-(--leading-16) text-ink">{t("solo_see_all")}</Text>
      </TipButton>
    </View>
  );
}

const SOLO_AWAY_BANNER_MAX_LINKS = 4;

function AwayBanner(props: {
  digest: SoloAwayDigest;
  mobile: boolean;
  onOpenItem: (item: SoloAwayItem) => void;
  onSeeAll: (page: "threads" | "jobs") => void;
  onDismiss: () => void;
}) {
  const countText = () =>
    t(props.digest.total === 1 ? "solo_away_banner_count_one" : "solo_away_banner_count_many", {
      count: props.digest.total,
    });
  const preview = () => props.digest.items.slice(0, SOLO_AWAY_BANNER_MAX_LINKS);
  const morePage = (): "threads" | "jobs" => (props.digest.threads > 0 ? "threads" : "jobs");
  return (
    <View
      class={`mb-4 gap-2 ${CARD_CORNERS} border border-line-soft bg-float px-3 py-2.5`}
      role="region"
      accessibilityLabel={t("solo_away_banner_title")}
      testID="solo-away-banner"
    >
      <View class="min-h-6 flex-row items-center gap-2">
        <Icon name="PhClockCounterClockwise" size={14} color="muted-foreground" />
        <Text class="text-xs text-(--text-xs) font-medium leading-(--leading-16) text-foreground" testID="solo-away-banner-title">
          {t("solo_away_banner_title")}
        </Text>
        <Text class="min-w-0 flex-1 text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground line-clamp-1" testID="solo-away-banner-count">
          {countText()}
        </Text>
        <Button
          variant="plain"
          size="xs"
          icon="PhX"
          label={t("solo_away_banner_dismiss")}
          onPress={() => props.onDismiss()}
          testID="solo-away-banner-dismiss"
        />
      </View>
      <View class="gap-1">
        <Each of={preview()} key={(item) => item.key}>
          {(item) => (
            <View
              role="button"
              onPress={() => props.onOpenItem(item())}
              accessibilityLabel={`${item().title}, ${item().note}`}
              testID={`solo-away-link-${item().topicID || item().key}`}
              class={`${props.mobile ? "min-h-10" : "min-h-7"} flex-row items-center gap-2 ${CONTROL_CORNERS} px-2 py-1 transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover`}
            >
              <Text class="min-w-0 flex-1 text-xs text-(--text-xs) font-medium leading-(--leading-16) text-foreground line-clamp-1">
                {item().title}
              </Text>
              <Text class="shrink-0 text-(--text-11) leading-(--leading-16) text-muted-foreground">
                {item().note}
              </Text>
            </View>
          )}
        </Each>
        <If when={props.digest.items.length > SOLO_AWAY_BANNER_MAX_LINKS}>
          <View
            role="button"
            onPress={() => props.onSeeAll(morePage())}
            accessibilityLabel={t("solo_see_all")}
            testID="solo-away-see-all"
            class={`${props.mobile ? "min-h-10" : "min-h-6"} flex-row items-center px-2 py-0.5 ${CONTROL_CORNERS} transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover`}
          >
            <Text class="text-xs text-(--text-xs) font-medium leading-(--leading-16) text-ink">
              {t("solo_see_all")}
            </Text>
          </View>
        </If>
      </View>
    </View>
  );
}

/** The pinned topics, or the few words in their place. */
function PinnedSection(props: { mobile: boolean; selected: string; onOpenTopic: (id: string, topic: any) => void }) {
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
          {(row) => <SoloPinnedRowView row={row()} mobile={props.mobile} selected={row().id === props.selected} onOpen={(open) => props.onOpenTopic(open.id, open.topic)} />}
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
   * The wide window's column only. `selected`: the topic open beside it, whose rows are the selected
   * ones ("" for none); `home`: Solo's own row, the column's head over the scroller, selected while
   * its conversation is the one shown, and what a press on it does.
   */
  selected?: string;
  home?: { selected: boolean; onPress: () => void };
  /** In the head before Solo's row: the way back to an overview. */
  top?: JSX.Element;
  /** How much of the head's end the toolbar pill lies over, in points (the column at the page's right). */
  headEnd?: number;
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
  const away = useSoloAwayDigest();
  const edges = createScrollEdges({ start: false });
  const groups = computed(soloThreadGroups);
  const groupOf = (id: string) => groups().find((group) => group.id === id)!;
  const jobs = () => soloJobs("working");
  const selected = () => props.selected ?? "";
  const threadGroup = (id: string, focus: AccordionFocus) => {
    const rows = () => groupOf(id).rows();
    return (
      <View class="pb-1">
        <Each of={rows().slice(0, SOLO_PREVIEW_ROWS)} key={(row) => row.id}>
          {(row) => (
            <SoloThreadRowView
              row={row()}
              mobile={props.mobile}
              selected={row().id === selected()}
              onOpen={(open) => props.onOpenTopic(open.id, open.topic)}
              focus={focus}
            />
          )}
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
      {/* The head, as high as the topic list's: it does not scroll, so the way back is always there. */}
      <If when={props.home}>
        <View class="h-[57px] flex-row items-center gap-1 px-3" style={{ paddingRight: props.headEnd ? props.headEnd + 20 : 12 }} testID="chat-solo-dashboard-head">
          {props.top}
          {/* The way back from a thread: the regular back button. On Solo itself there is none, and the head keeps its height. */}
          <If when={!props.home?.selected}>
            <BackButton title={t("chat_back_to_solo")} onPress={() => props.home?.onPress()} testID="solo-home" />
          </If>
          <View class="flex-1" />
        </View>
      </If>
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
          {/* Without a head (the sheet has none), a little room; a column without one keeps the toolbar pill's. */}
          <View class={props.sheet || props.home ? "h-3" : "h-[57px]"} testID="chat-solo-dashboard-top" />
          <If when={away.digest()}>
            {(digest) => (
              <AwayBanner
                digest={digest()}
                mobile={props.mobile}
                onOpenItem={(item) => {
                  if (item.topicID) props.onOpenTopic(item.topicID, item.topic);
                  else props.onSeeAll(item.kind === "job" ? "jobs" : "threads");
                }}
                onSeeAll={(page) => props.onSeeAll(page)}
                onDismiss={() => dismissSoloAwayDigest()}
              />
            )}
          </If>
          <PinnedSection mobile={props.mobile} selected={selected()} onOpenTopic={(id, topic) => props.onOpenTopic(id, topic)} />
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
                {(row) => (
                  <SoloJobRowView
                    row={row()}
                    mobile={props.mobile}
                    selected={Boolean(selected()) && row().topicID === selected()}
                    onOpen={(open) => props.onOpenTopic(open.topicID, open.topic)}
                  />
                )}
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
