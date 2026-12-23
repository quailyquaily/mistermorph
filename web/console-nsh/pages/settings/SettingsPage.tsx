// Settings (the Vue console's SettingsView): a list of sections beside the section's content on wide
// windows; on phones the list, then the section with a back button. Search across settings sits
// above the list. One save bar for the whole page; leaving a section with unsaved changes asks
// first. The sections are in ./sections, the state and requests in ./store.ts.
import type { InputRef, JSX, ScrollRef } from "nsh";
import { batch, cleanup, effect, Scroll, signal, Text, untracked, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { endpointState } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { buildSettingsSearchIndex, searchSettings } from "../../lib/core/settings-search.js";
import { hasFeature, isBrowser, previousLocation } from "../../lib/platform";
import { currentRoute, navigate, setLeaveGuard } from "../../lib/router";
import { useScrollMemory } from "../../lib/scrollMemory";
import { isMobile, markMobileDetail } from "../../lib/shell";
import { onSystemBack } from "../../lib/systemBack";
import { createPaneStack } from "../../components/motion/PaneStack";
import { BackButton, confirm, Icon, type IconName, MessageDialog, Page, PageBar } from "../../components/ui";
import { IndexColumn, IndexDivider, IndexSearch } from "../../components/knowledge/parts";
import { createScrollEdges, createSlidingSelection, SCROLLBAR } from "../../components/motion";
import { CARD_CORNERS } from "../../components/corners";
import { SettingsSaveRegistryContext } from "../../components/settings/ConfigSettingsPanel";
import { SettingsCanBrowsePaths } from "../../components/settings/SettingFields";
import { SecretPicker } from "../../components/settings/SecretInput";
import { createPaneTarget, PaneOutlet, PaneSavesContext } from "../../components/settings/PaneTarget";
import { openSidePanes } from "../../components/shared/sidePaneOver";
import { SettingsSaveBar, SettingsRestartBanner } from "../../components/settings-page/SaveBar";
import { createRevealRegistry, findRow, RevealContext } from "../../components/settings-page/reveal";
import {
  SETTINGS_DEFAULT_SECTION_ID,
  SETTINGS_SECTION_ALIASES,
  SETTINGS_SECTION_GROUPS,
  SETTINGS_SECTION_IDS,
  type SettingsSection,
  TOOL_CHANNEL_ITEMS,
  TOOL_CONSOLE_ITEMS,
  TOOL_ITEMS,
} from "./constants";
import { t } from "./i18n";
import { createSettingsStore, type SettingsStore } from "./store";
import { SettingsDialogs } from "./SettingsDialogs";
import { PersonaSection, RoleSetPane } from "./sections/PersonaSection";
import { AgentSection, ProfilePane } from "./sections/AgentSection";
import { ToolsSection } from "./sections/ToolsSection";
import { McpSection } from "./sections/McpSection";
import { SkillsSection } from "./sections/SkillsSection";
import { PluginsSection } from "./sections/PluginsSection";
import { ChannelPane, ChannelsSection } from "./sections/ChannelsSection";
import { SecuritySection } from "./sections/SecuritySection";
import { AutomationSection } from "./sections/AutomationSection";
import { SystemSection } from "./sections/SystemSection";
import { GeneralSection } from "./sections/GeneralSection";
import { ConsoleSection } from "./sections/ConsoleSection";
import { UnsupportedSection } from "./sections/UnsupportedSection";
import { RuntimePanel } from "./RuntimePanel";
import { AuditPage } from "../audit/AuditPage";
import { ShortcutsPanel } from "../../components/settings/ShortcutsPanel";
import { SettingsCreditsPanel } from "../../components/settings/SettingsCreditsPanel";
import {
  closeCoPerson,
  closeCoWall,
  coAddressFix,
  CoContributorBody,
  CoContributorPanel,
  CoContributorWall,
  coPerson,
  coPersonID,
  coWallOpen,
  ensureCoContributors,
  resetCoContributors,
} from "../../components/settings/CoContributors";
import { listTitleSize } from "../../components/frame/metrics";
import { PageBarRoom, pageBarRoom, underPageBar } from "../../components/frame/phoneBar";
import { MobileBarSpacer } from "../../components/frame/mobileBar";

function routeSection() {
  const value = currentRoute()?.params?.section as unknown;
  const text = Array.isArray(value) ? value[0] : value;
  return String(text || "").trim();
}

export function normalizeSettingsSectionID(value: unknown) {
  const text = String(value || "").trim();
  const id = SETTINGS_SECTION_ALIASES[text] || text;
  return SETTINGS_SECTION_IDS.has(id) ? id : SETTINGS_DEFAULT_SECTION_ID;
}

function settingsSectionPath(endpointRef: string, id: string) {
  const sectionID = normalizeSettingsSectionID(id);
  const pagePath = sectionID === SETTINGS_DEFAULT_SECTION_ID ? "/settings" : `/settings/${sectionID}`;
  return endpointRoutePath(endpointRef, pagePath);
}

const pathOf = (location: string) => String(location || "").split(/[?#]/)[0];
const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

type PaneTargetValue = ReturnType<typeof createPaneTarget>;
const SECTIONS: Record<string, (s: SettingsStore, pane: PaneTargetValue) => JSX.Element> = {
  persona: (s) => <PersonaSection s={s} />,
  agent: (s) => <AgentSection s={s} />,
  tools: (s) => <ToolsSection s={s} />,
  skills: (s, pane) => <SkillsSection s={s} pane={pane} />,
  mcp: (s, pane) => <McpSection s={s} pane={pane} />,
  plugins: (s, pane) => <PluginsSection s={s} pane={pane} />,
  channels: (s) => <ChannelsSection s={s} />,
  security: (s) => <SecuritySection s={s} />,
  automation: (s) => <AutomationSection s={s} />,
  system: (s) => <SystemSection s={s} />,
  console: (s, pane) => <ConsoleSection s={s} pane={pane} />,
  general: (s) => <GeneralSection s={s} />,
  shortcuts: () => <ShortcutsPanel />,
  usage: () => <RuntimePanel />,
  credits: () => <SettingsCreditsPanel />,
};

/** The section list's rows under their groups' headings; a group with no sections has no heading. */
function groupedSections(items: SettingsSection[]) {
  const rows: ({ kind: "group"; id: string; title: string } | { kind: "section"; id: string; item: SettingsSection })[] = [];
  for (const group of SETTINGS_SECTION_GROUPS) {
    const members = items.filter((item) => item.group === group.id);
    if (!members.length) continue;
    rows.push({ kind: "group", id: `group:${group.id}`, title: t(group.titleKey) });
    for (const item of members) rows.push({ kind: "section", id: item.id, item });
  }
  return rows;
}

/** A row of the section list: icon and title; the list's sliding highlight marks the selected one. */
function SectionItem(props: {
  item: { id: string; icon: IconName; title: string };
  selected: boolean;
  mobile: boolean;
  onPress: () => void;
  onLayout: (event: { bounds: { origin: { x: number; y: number }; size: { width: number; height: number } } }) => void;
}) {
  const hovered = signal(false);
  return (
    <View onLayout={props.onLayout} onMouseEnter={() => hovered.set(true)} onMouseLeave={() => hovered.set(false)}>
    <BaseButton
      onPress={() => props.onPress()}
      accessibilityLabel={props.item.title}
      selected={props.selected}
      testID={`settings-section-${props.item.id}`}
      class={`flex-row items-center gap-2.5 rounded-(--radius) border border-transparent transition-colors duration-180 ${
        props.mobile ? "min-h-11 px-3 py-2.5" : "min-h-10 py-2 pl-3.5 pr-[13px]"
      } ${
        props.selected ? "hover:bg-blue/4" : "hover:bg-hover-soft"
      }`}
    >
      {/* The section shown: its icon filled, in its title's ink (as the sidebar's page is). */}
      <Icon
        name={props.item.icon}
        size={18}
        filled={props.selected}
        color={props.selected ? "foreground" : hovered() ? "subtle" : "muted-foreground"}
      />
      <Text class={`flex-1 ${listTitleSize(props.mobile)} ${props.mobile ? "leading-(--leading-20-8)" : "leading-(--leading-18-2)"} tracking-tight text-foreground line-clamp-2`}>{props.item.title}</Text>
    </BaseButton>
    </View>
  );
}

export function SettingsPage() {
  const s = createSettingsStore();
  const pane = createPaneTarget();
  const reveal = createRevealRegistry();
  let disposed = false;
  cleanup(() => {
    disposed = true;
    s.dispose();
    resetCoContributors();
  });

  const mobile = () => isMobile();
  // An address that names a section opens on it (the route effect below), from the first frame.
  const mobilePanelVisible = signal(untracked(mobile) && Boolean(untracked(routeSection)));
  const showIndexPane = () => !mobile() || !mobilePanelVisible();
  const showPanelPane = () => !mobile() || mobilePanelVisible();
  const mobileShowBack = () => mobile() && mobilePanelVisible();
  // A section is not the navigation's page (its address may stay after Back shows the sections):
  // the bottom navigation steps aside while one is open.
  markMobileDetail(mobileShowBack);
  // On phones the sections (0) and a section (1) are levels of the page that slide (PaneStack).
  // Credits goes further in: its co-contributors' wall (2) and one of them (3).
  const sectionLevel = () => (coPersonID() ? 3 : coWallOpen() ? 2 : 1);
  const mobileLevel = () => (mobilePanelVisible() ? sectionLevel() : 0);
  const panes = createPaneStack(() => (mobile() ? mobileLevel() : null));
  // On a phone the wall and the person have no Credits section under them to load their people.
  effect(() => {
    if (mobile() && sectionLevel() > 1) untracked(ensureCoContributors);
  });
  // An address under Credits that names nothing (another page, a person no one is) opens what it can.
  effect(() => {
    const to = coAddressFix();
    if (to) untracked(() => void navigate(to, { replace: true }));
  });
  // Android's Back from a section goes to the sections, as the bar's back arrow does. A section
  // opened from the sections also goes back to their address, so the next Back leaves Settings
  // instead of only changing the address under the same screen.
  // Set while that Back replaces the address with the sections': the route effect hides the
  // section in the same change that selects the address's own (Persona), so the section going
  // out keeps what it showed (panelKey) instead of turning into Persona as it slides.
  let backToIndex = false;
  onSystemBack(mobileShowBack, async () => {
    // From a co-contributor to the wall, from the wall to Credits.
    if (untracked(sectionLevel) === 3) return void closeCoPerson();
    if (untracked(sectionLevel) === 2) return void closeCoWall();
    const indexPath = endpointRoutePath(endpointState.selectedRef, "/settings");
    if (previousLocation() === indexPath) {
      // Replacing with the previous entry removes this section from mobile history. Wait for
      // the leave guard and route to finish before hiding the editor; cancellation keeps it.
      backToIndex = true;
      try {
        await navigate(indexPath, { replace: true });
      } finally {
        backToIndex = false;
      }
      if (disposed || untracked(() => currentRoute().path) !== indexPath) return;
    }
    mobilePanelVisible.set(false);
  });
  const sectionID = () => s.selectedSection()?.id || "";

  /* --- the route decides the section --- */
  let previousRouteSection: string | undefined;
  effect(() => {
    const section = routeSection();
    untracked(() => {
      const id = normalizeSettingsSectionID(section);
      if (previousRouteSection !== undefined && normalizeSettingsSectionID(previousRouteSection) !== id) {
        s.discardSettingsDrafts();
      }
      previousRouteSection = section;
      batch(() => {
        s.selectedSectionID.set(id);
        if (backToIndex && !section) mobilePanelVisible.set(false);
      });
      s.ensureSettingsSectionData(id);
      if (section && section !== id) {
        void navigate(settingsSectionPath(endpointState.selectedRef, id), { replace: true });
      }
      if (mobile() && section) mobilePanelVisible.set(true);
    });
  });

  // A section the endpoint does not have (a remote agent has no Channels): the first one instead.
  // So with Keyboard shortcuts where application shortcuts are off (lib/shortcutPolicy.ts): its
  // address opens Settings without it, and it closes when they go off while it is open (a browser
  // window made narrow, a tablet's keyboard taken away). On phones that shows the sections.
  effect(() => {
    const items = s.settingsSections();
    untracked(() => {
      const gone = s.selectedSectionID();
      if (items.some((item) => item.id === gone)) return;
      const id = items[0]?.id || SETTINGS_DEFAULT_SECTION_ID;
      if (gone === "shortcuts") mobilePanelVisible.set(false);
      s.selectedSectionID.set(id);
      const nextPath = settingsSectionPath(endpointState.selectedRef, id);
      if (currentRoute().path !== nextPath) void navigate(nextPath, { replace: true });
      s.ensureSettingsSectionData(id);
    });
  });

  // A remote endpoint that turns out to be a console: load what its sections show.
  effect(() => {
    if (s.selectedEndpointIsConsole()) untracked(() => s.ensureSettingsSectionData(s.selectedSectionID()));
  });

  /* --- leaving with unsaved changes --- */
  async function guard(to: string) {
    if (disposed) return true;
    const units = untracked(s.sectionSaveUnits);
    if (units.length === 0 || untracked(s.sectionSaving) || pathOf(to) === untracked(() => currentRoute().path)) return true;
    return await confirm({
      title: t("settings_unsaved_title"),
      text: t("settings_unsaved_text", { items: units.map((unit) => unit.label).join(", ") }),
      confirmLabel: t("settings_unsaved_discard"),
      cancelLabel: t("settings_unsaved_stay"),
      danger: true,
    });
  }
  // A navigation that passes the guard removes it; put it back for the next one.
  effect(() => {
    currentRoute();
    untracked(() => setLeaveGuard(guard));
  });

  async function selectSection(id: string) {
    const sectionID = normalizeSettingsSectionID(id);
    const nextPath = settingsSectionPath(endpointState.selectedRef, sectionID);
    if (untracked(() => currentRoute().path) === nextPath) {
      batch(() => {
        s.selectedSectionID.set(sectionID);
        if (untracked(mobile)) mobilePanelVisible.set(true);
      });
      return;
    }
    // The route effect selects the section once navigation succeeds; the guard may cancel it, and
    // then the current section stays on screen.
    await navigate(nextPath);
    if (untracked(mobile) && untracked(() => currentRoute().path) === nextPath) mobilePanelVisible.set(true);
  }

  /* --- search --- */
  const query = signal("");
  const searchIndex = () =>
    (buildSettingsSearchIndex as any)(t, {
      sections: s.settingsSections(),
      channels: s.channelTiles(),
      tools: [...TOOL_ITEMS, ...TOOL_CHANNEL_ITEMS, ...TOOL_CONSOLE_ITEMS],
      app: isBrowser(),
      networkProxy: hasFeature("networkProxy"),
    });
  const results = () => searchSettings(searchIndex(), query()) as any[];
  const searching = () => query().trim() !== "";
  const activeResultID = signal("");
  let scrollRef: ScrollRef | undefined;
  let scrollOffset = 0;
  // Where the section list and the open section are scrolled, across visits of the page.
  const indexMemory = useScrollMemory({ column: 2, area: "index" });
  // The wide wall takes the section's place in the same scroller: it has a place of its own.
  const sectionMemory = useScrollMemory({ column: 3, area: "section", selection: () => `${sectionID()}${!mobile() && coWallOpen() ? "/wall" : ""}` });
  let revealSeq = 0;

  function openSearchDialog(dialog: string) {
    if (dialog === "llm-advanced") s.openDefaultLLMAdvancedSettings();
    else if (dialog === "llm-context") s.openContextAdvancedSettings();
    else if (dialog.startsWith("tool:")) s.openToolAdvancedSettings(TOOL_ITEMS.find((item) => item.id === dialog.slice(5)));
    else if (dialog.startsWith("channel:")) s.openChannelAdvancedSettings(dialog.slice(8));
  }

  // A section's data loads after it opens, so its rows can appear a moment later.
  async function revealSetting(target: { text?: string; path?: string }) {
    const seq = ++revealSeq;
    const texts = [target.text, target.path].filter(Boolean) as string[];
    for (let attempt = 0; attempt < 40 && seq === revealSeq && !disposed; attempt += 1) {
      for (const text of texts) {
        const found = await findRow(reveal, text);
        if (!found || seq !== revealSeq) continue;
        const scroll = scrollRef ? await scrollRef.measure() : null;
        if (scrollRef && scroll) {
          const top = found.measured.pagePosition.y - scroll.pagePosition.y;
          const y = Math.max(0, scrollOffset + top - scroll.bounds.size.height / 2 + found.measured.bounds.size.height / 2);
          scrollRef.scrollTo({ y, animated: true });
        }
        reveal.mark(text);
        return;
      }
      await sleep(50);
    }
  }

  async function goToSetting(entry: any) {
    const target = entry?.target;
    if (!target) return;
    activeResultID.set(entry.id);
    if (untracked(s.selectedSectionID) !== target.section || (untracked(mobile) && !untracked(mobilePanelVisible))) {
      await selectSection(target.section);
    }
    // The unsaved-changes guard may have kept the current section.
    if (untracked(s.selectedSectionID) !== normalizeSettingsSectionID(target.section)) return;
    if (target.channel && untracked(s.openChannel) !== target.channel) s.openChannel.set(target.channel);
    if (target.dialog) openSearchDialog(target.dialog);
    if (target.path || target.text) await revealSetting(target);
  }

  function searchWhere(entry: any) {
    const parts = [...(entry.where || [])];
    if (entry.path) parts.push(entry.path);
    return parts.join(" › ");
  }

  /* --- the frame --- */
  // The section list (SettingsView.css `.settings-index`, common.css `.workspace-sidebar-item`):
  // 40pt rows, an 18pt icon that turns blue on the selected row, and one soft highlight that
  // glides from row to row (the Vue list's v-sliding-selection) instead of each row lighting up.
  // The selected row is marked by the highlight alone: Vue's list keeps a dot for it but hides it.
  const sectionSelected = (id: string) => !mobile() && sectionID() === id;
  const selection = createSlidingSelection(() => (mobile() ? null : sectionID()));
  let searchInput: InputRef | undefined;
  // The section list is an index column as Todo's, Contacts' and Skills' are: the page's title in
  // its head (there is no bar over both columns), the shared index search under it (Topics' and
  // Contacts' field), then the sections.
  const index = () => (
    <IndexColumn
      title={t("settings_title")}
      fill={mobile()}
      style={panes.style(0)}
      hidden={panes.hidden(0)}
      testID="settings-index"
      memory={indexMemory}
      search={
        <IndexSearch
          value={query()}
          onChange={(value) => query.set(value)}
          onSubmit={() => {
            const first = untracked(results)[0];
            if (first) void goToSetting(first);
          }}
          onClear={() => searchInput?.focus()}
          clearLabel={t("audit_clear_filter")}
          placeholder={t("settings_search_placeholder")}
          testID="settings-search"
          inputRef={(node) => {
            searchInput = node;
          }}
        />
      }
    >
      <If
        when={searching()}
        else={
          <View class="relative gap-0.5">
            <selection.Highlight class="rounded-(--radius) bg-selection" />
            <Each of={groupedSections(s.settingsSections())} key={(row) => row.id}>
              {(row) => {
                // A row's kind never changes (the key says which), only its title on a language change.
                if (untracked(row).kind === "group") return <IndexDivider label={(row() as { title: string }).title} />;
                const id = untracked(row).id;
                return (
                  <SectionItem
                    item={(row() as { item: SettingsSection }).item}
                    selected={sectionSelected(id)}
                    mobile={mobile()}
                    onLayout={selection.track(id)}
                    onPress={() => void selectSection(id)}
                  />
                );
              }}
            </Each>
          </View>
        }
      >
        <View role="listbox" accessibilityLabel={t("settings_search_placeholder")} class="gap-0.5" testID="settings-search-results">
          <If when={results().length === 0}>
            <Text class="my-1 text-xs text-(--text-xs) text-muted-foreground">{t("settings_search_empty")}</Text>
          </If>
          <Each of={results()} key={(entry) => entry.id}>
            {(entry) => (
              <BaseButton
                role="option"
                selected={activeResultID() === entry().id}
                onPress={() => void goToSetting(entry())}
                accessibilityLabel={entry().title}
                class={`gap-1 rounded-(--radius) border border-transparent py-2 pl-3.5 pr-[13px] transition-colors duration-180 hover:bg-hover-soft ${
                  activeResultID() === entry().id ? "bg-selection" : ""
                }`}
              >
                <Text class={`${listTitleSize(mobile())} ${mobile() ? "leading-(--leading-17-3)" : "leading-(--leading-15-1)"} tracking-tight text-foreground line-clamp-2`}>{entry().title}</Text>
                <If when={searchWhere(entry())}>
                  <Text class={`text-xs text-(--text-xs) leading-(--leading-16-8) ${activeResultID() === entry().id ? "text-subtle" : "text-muted-foreground"}`}>
                    {searchWhere(entry())}
                  </Text>
                </If>
              </BaseButton>
            )}
          </Each>
        </View>
      </If>
    </IndexColumn>
  );

  const contentKey = () =>
    `${sectionID()}${s.agentSettingsUnsupported() && ["agent", "tools", "mcp"].includes(sectionID()) ? ":unsupported" : ""}`;
  // The section pane keeps its section while it slides out (Back may select another as it goes).
  const panelKey = panes.held(1, contentKey);
  // Its bar's title, kept the same way while the section slides out.
  const heldBarTitle = panes.held(1, () => s.selectedSection()?.title || t("settings_title"));

  // The section's own scroll (`.settings-panel-scroll`). On a desktop its cards are framed as a
  // detail card beside an index is (Contacts, Skills): 8pt from the top, the right and the bottom,
  // none at the left, where they meet the section list's column, whose rows then sit its 16pt
  // gutter from them as from the sidebar. On phones, 12pt both sides under the section's bar.
  // Hidden content at an edge fades out (v-scroll-edges).
  const panelEdges = createScrollEdges();
  const content = () => (
    <Scroll
      ref={(node: ScrollRef) => {
        scrollRef = node;
        sectionMemory.ref(node);
      }}
      onScroll={(event) => {
        scrollOffset = event.offset.y;
        panelEdges.handlers.onScroll(event);
        sectionMemory.onScroll(event);
      }}
      onLayout={panelEdges.handlers.onLayout}
      scrollEventThrottle={panelEdges.handlers.scrollEventThrottle}
      // On a phone the section runs on under its floating bar.
      style={mobile() ? { ...panelEdges.style(), ...underPageBar() } : panelEdges.style()}
      class="flex-1"
      contentClass="grow"
      scrollbar={SCROLLBAR}
      testID="settings-panel"
    >
      <If when={mobile()}>
        <PageBarRoom />
      </If>
      <View
        onLayout={panelEdges.onContentLayout}
        class={`grow gap-4 ${mobile() ? "px-3 pt-4" : "pl-0 pr-2 pt-2"} ${s.saveBarVisible() ? "pb-[88px]" : mobile() ? "pb-4" : "pb-2"}`}
      >
        <SettingsRestartBanner
          pending={s.restartState.pending}
          busy={s.restartState.busy}
          restarting={s.restartState.restarting}
          tasksRunning={s.restartState.tasksRunning}
          error={s.restartState.error}
          onRestart={(force) => void s.restartProcess(force)}
          onCancelForce={() => {
            s.restartState.tasksRunning = false;
          }}
          topInset={mobile() ? pageBarRoom() : 0}
        />
        <Each of={[panelKey()]} key={(id) => id}>
          {(key) =>
            untracked(() => {
              const [id, unsupported] = key().split(":");
              if (unsupported) return <UnsupportedSection s={s} />;
              return SECTIONS[id]?.(s, pane) ?? <View />;
            })
          }
        </Each>
      </View>
      <MobileBarSpacer />
    </Scroll>
  );

  // The person a phone's pane shows, kept while it slides out (the address has left it already).
  const heldPerson = panes.held(3, coPerson);
  const heldPersonName = () => heldPerson()?.name || t("settings_credits_co_title");
  // A level of Credits further in on phones: a bar with Back to the level before, and its own scroll.
  const deeperPane = (level: number, title: string, backTitle: string, onBack: () => void, testID: string, body: () => JSX.Element) => (
    <View
      class={`flex-1 ${panes.paper(level)}`}
      style={panes.style(level)}
      accessibilityElementsHidden={panes.hidden(level) || undefined}
      importantForAccessibility={panes.hidden(level) ? "no-hide-descendants" : undefined}
      testID={testID}
    >
      <PageBar glass title={title} back={<BackButton title={backTitle} onPress={() => !panes.hidden(level) && onBack()} testID={`${testID}-back`} />} />
      <Scroll class="flex-1" contentClass="grow" scrollbar={SCROLLBAR} style={underPageBar()}>
        <PageBarRoom />
        <View class="grow gap-4 px-3 pb-4 pt-4">{body()}</View>
        <MobileBarSpacer />
      </Scroll>
    </View>
  );

  return (
    <SettingsSaveRegistryContext.Provider value={s.saveRegistry}>
    <PaneSavesContext.Provider value={s.paneSaves}>
      <SettingsCanBrowsePaths.Provider value={() => s.canBrowsePaths()}>
        <SecretPicker.Provider value={{ enabled: () => s.secretRevealLocal() }}>
          <RevealContext.Provider value={reveal}>
            {/* No bar over both columns: the list's column has the page's title in its head, and on
                phones the section has a bar of its own, with Back (it slides with the section). */}
            <Page hideBar scroll={false} testID="settings-page">
              <View class="flex-1">
                <View class={`flex-1 flex-row ${mobile() ? "" : "gap-1"}`}>
                  {/* The list and the section meet with no gap (the section's cards are the list's
                      right edge); the side panes keep the workbench's 4pt gap. */}
                  <View class="relative flex-1 flex-row">
                    <If when={panes.shown(0, showIndexPane())}>{index()}</If>
                    <If when={panes.shown(1, mobile() ? mobileLevel() === 1 : true)}>
                      {/* On a phone the section slides over the list on the page's paper, opaque: with no
                          fill of its own the list and its scrollbar showed through it on the way. */}
                      <View
                        class={`flex-1 ${panes.paper(1)}`}
                        style={panes.style(1)}
                        accessibilityElementsHidden={panes.hidden(1) || undefined}
                        importantForAccessibility={panes.hidden(1) ? "no-hide-descendants" : undefined}
                        testID="settings-pane"
                      >
                        <If when={mobile()}>
                          <PageBar
                            glass
                            title={heldBarTitle()}
                            back={<BackButton title={t("settings_title")} onPress={() => mobilePanelVisible.set(false)} testID="settings-back" />}
                          />
                        </If>
                        {/* Audit is a workbench of its own (an index, a ledger, a side pane) with its own
                            scrollers: it takes the section's place whole, under the section's bar on a phone. */}
                        <If when={panelKey() === "audit"} else={content()}>
                          <View class="flex-1" testID="settings-audit">
                            <AuditPage />
                          </View>
                        </If>
                      </View>
                    </If>
                    <If when={panes.shown(2, mobile() && mobileLevel() === 2)}>
                      {deeperPane(2, t("settings_credits_co_title"), t("settings_credits_title"), () => void closeCoWall(), "settings-co-wall-pane", () => (
                        <CoContributorWall />
                      ))}
                    </If>
                    <If when={panes.shown(3, mobile() && mobileLevel() === 3)}>
                      {deeperPane(3, heldPersonName(), t("settings_credits_co_title"), () => void closeCoPerson(), "settings-co-person-pane", () => (
                        <If when={heldPerson()}>
                          {(person) => (
                            <View class={`${CARD_CORNERS} border border-line-soft bg-card`}>
                              <CoContributorBody person={person()} />
                            </View>
                          )}
                        </If>
                      ))}
                    </If>
                  </View>
                  <If when={!mobile() && sectionID() === "credits"}>
                    <CoContributorPanel />
                  </If>
                  <If when={showPanelPane() && !mobile()}>
                    <PaneOutlet target={pane} />
                  </If>
                  <If when={showPanelPane() && sectionID() === "agent"}>
                    <ProfilePane s={s} />
                  </If>
                  <If when={showPanelPane() && sectionID() === "persona"}>
                    <RoleSetPane s={s} />
                  </If>
                  <If when={showPanelPane() && sectionID() === "channels"}>
                    <ChannelPane s={s} />
                  </If>
                </View>
                <SettingsSaveBar
                  visible={s.saveBarVisible()}
                  items={s.sectionSaveUnits().map((unit) => unit.label)}
                  failed={s.sectionSaveFailed()}
                  saving={s.sectionSaving()}
                  busy={s.sectionSaveBusy()}
                  onSave={() => void s.saveSection()}
                  overSheet={openSidePanes() > 0}
                />
              </View>
              <SettingsDialogs s={s} />
              <MessageDialog
                open={s.consoleEndpointErrorOpen()}
                onClose={() => s.consoleEndpointErrorOpen.set(false)}
                icon="PhXCircle"
                tone="danger"
                title={s.consoleEndpointErrorTitle()}
                text={s.consoleEndpointError()}
                actions={[{ id: "close", label: t("action_close"), variant: "primary", onPress: () => s.consoleEndpointErrorOpen.set(false) }]}
              />
            </Page>
          </RevealContext.Provider>
        </SecretPicker.Provider>
      </SettingsCanBrowsePaths.Provider>
    </PaneSavesContext.Provider>
    </SettingsSaveRegistryContext.Provider>
  );
}
