// The Morph Skill Store, under the Skills entry (web/console/src/views/SkillStoreView.js): a grid
// of the store's skills with search and tag filters. A card opens a side panel with the skill's
// details and SKILL.md (read from GitHub at the commit the store pins), and Install or Update, which
// start the same review in chat as Add skill. On a phone the panel slides in over the grid.
import { batch, computed, effect, LayoutAnimation, reduceMotion, signal, Text, untracked, View } from "nsh";
import { shadowColor } from "../../components/solidLook";
import { Button as BaseButton, Sheet } from "nsh/base";
import { CARD_CORNERS, CONTROL_CORNERS } from "../../components/corners";
import { Blocks, gutterX, gutterY, Note, ROW_TRANSITION, SearchField, t, WorkspaceTitle } from "../../components/knowledge/parts";
import { EdgeScroll, MOTION_SLOW } from "../../components/motion";
import { BackButton, bindPaneEscape, Button, circleButtonClass, Icon, Page } from "../../components/ui";
import { endpointApiFetch, endpointState, formatBytes, runtimeApiFetchForEndpoint } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import {
  filterSkills,
  normalizeStoreSkill,
  skillInstallTask,
  storeSkillLinks,
  storeTags,
  stripFrontmatter,
} from "../../lib/core/skills-install.js";
import { currentRoute, locationOf, navigate } from "../../lib/router";
import { isMobile, rightSheetPopupStyle } from "../../lib/shell";
import { onSystemBack, openParentPage } from "../../lib/systemBack";
import { StoreSkillDetail, type StoreDoc, type StoreSkill } from "./StoreSkillDetail";
import { BarRoom, underBar } from "../../components/frame/glassBar";
import { pageBarRoom } from "../../components/frame/phoneBar";
import { MobileBarSpacer } from "../../components/frame/mobileBar";

// How many tags a card shows; the panel shows them all.
const CARD_TAGS = 3;

function filesSummary(skill: StoreSkill) {
  return t(skill.fileCount === 1 ? "skills_files_summary_one" : "skills_files_summary", {
    count: skill.fileCount,
    size: formatBytes(skill.totalBytes),
  });
}

export function SkillStorePage() {
  const loading = signal(false);
  const error = signal("");
  const unsupported = signal(false);
  const loaded = signal(false);
  const skills = signal<StoreSkill[]>([]);
  const query = signal("");
  const tag = signal("");
  const doc = signal<StoreDoc>({ id: "", content: "", loading: false, failed: false });
  const installBusy = signal(false);
  const installErr = signal("");
  let seq = 0;
  let docSeq = 0;

  const tags = computed(() => storeTags(skills()) as string[]);
  const visible = () => {
    const byTag = tag() ? skills().filter((skill) => skill.tags.some((item) => item.toLowerCase() === tag())) : skills();
    return filterSkills(byTag, query()) as StoreSkill[];
  };
  const selectedID = () => String(currentRoute().query.skill || "").trim().toLowerCase();
  const selected = computed(() => skills().find((skill) => skill.id.toLowerCase() === selectedID()) || null);
  const selectedKey = computed(() => selected()?.id || "");
  const links = () => storeSkillLinks(selected()) as { folder: string; document: string };
  const documentSource = () => (doc().id === selected()?.id ? (stripFrontmatter(doc().content) as string) : "");

  // Opening or closing the panel narrows or widens the grid's column over 260 ms (Vue: the
  // grid-template-columns transition of .store-shell); switching skills changes nothing in size.
  function glidePanel(opening: boolean) {
    if (untracked(isMobile) || reduceMotion() || opening === Boolean(untracked(selected))) return;
    LayoutAnimation.configureNext({
      duration: MOTION_SLOW,
      create: { type: "easeOut", property: "opacity" },
      update: { type: "easeInEaseOut" },
      delete: { type: "easeOut", property: "opacity" },
    });
  }

  function open(skill: StoreSkill) {
    glidePanel(true);
    const route = untracked(() => currentRoute());
    void navigate(locationOf(route.path, { ...route.query, skill: skill.id }), { replace: true });
  }
  function close() {
    glidePanel(false);
    const route = untracked(() => currentRoute());
    void navigate(locationOf(route.path, { ...route.query, skill: undefined }), { replace: true });
  }
  const backToSkills = () => void openParentPage(endpointRoutePath(endpointState.selectedRef, "/skills"));
  // Android's Back does what the bar's back arrow does: the store is a page below Skills, also
  // when the app opened on it (no history then, and none is asked).
  onSystemBack(() => true, backToSkills);
  const toggleTag = (value: string) => tag.update((current) => (current === value ? "" : value));

  async function load() {
    const current = ++seq;
    batch(() => {
      loading.set(true);
      error.set("");
    });
    try {
      const data = await endpointApiFetch(endpointState.selectedRef, "/settings/agent/skills/store");
      if (current !== seq) return;
      const repo = String(data?.repo || "");
      batch(() => {
        skills.set(
          (Array.isArray(data?.skills) ? data.skills : []).map((item: any) => normalizeStoreSkill(item, repo)).filter((skill: StoreSkill) => skill.id),
        );
        unsupported.set(false);
      });
    } catch (e: any) {
      if (current !== seq) return;
      console.warn("skill store:", e?.message);
      batch(() => {
        skills.set([]);
        unsupported.set(e?.status === 404);
        error.set(e?.status === 404 ? "" : t("skills_store_unavailable"));
      });
    } finally {
      if (current === seq) {
        batch(() => {
          loading.set(false);
          loaded.set(true);
        });
      }
    }
  }

  async function loadDoc(skill: StoreSkill | null) {
    const current = ++docSeq;
    const url = (storeSkillLinks(skill) as { document: string }).document;
    if (!skill || !url) {
      doc.set({ id: skill?.id || "", content: "", loading: false, failed: Boolean(skill) });
      return;
    }
    doc.set({ id: skill.id, content: "", loading: true, failed: false });
    try {
      const response = await fetch(url);
      if (!response.ok) throw new Error(String(response.status));
      const content = await response.text();
      if (current === docSeq) doc.set({ id: skill.id, content, loading: false, failed: false });
    } catch (e: any) {
      console.warn("store SKILL.md:", url, e?.message);
      if (current === docSeq) doc.set({ id: skill.id, content: "", loading: false, failed: true });
    }
  }

  // Install and Update are a task in a new topic: the agent previews the store's pinned copy and
  // skill_install waits for the user's approval there.
  async function install(skill: StoreSkill | null, update = false) {
    const task = skillInstallTask(t, { storeID: skill?.id, name: skill?.name, update });
    if (!task || untracked(installBusy)) return;
    const endpointRef = endpointState.selectedRef;
    batch(() => {
      installBusy.set(true);
      installErr.set("");
    });
    try {
      const submitted = await runtimeApiFetchForEndpoint(endpointRef, "/tasks", { method: "POST", body: { task } });
      const topicID = String(submitted?.topic_id || "").trim();
      await navigate(endpointRoutePath(endpointRef, topicID ? `/chat/${encodeURIComponent(topicID)}` : "/chat"));
    } catch (e: any) {
      installErr.set(e?.message || t("skills_install_failed"));
    } finally {
      installBusy.set(false);
    }
  }

  // Installed skills open on the Skills page; a store install keeps the store id as its name.
  const openInstalled = (skill: StoreSkill) =>
    void navigate(locationOf(endpointRoutePath(endpointState.selectedRef, "/skills"), { skill: skill.id }));

  // Escape closes the panel: the page binds it beside the grid, and the sheet on a phone.

  effect(() => {
    void selectedKey();
    untracked(() => {
      installErr.set("");
      void loadDoc(selected());
    });
  });
  effect(() => {
    void endpointState.selectedRef;
    untracked(() => void load());
  });

  const detail = () => (
    <If when={selected()}>
      {(skill) => (
        <StoreSkillDetail
          skill={skill()}
          links={links()}
          doc={doc()}
          documentSource={documentSource()}
          filesSummary={filesSummary(skill())}
          installBusy={installBusy()}
          installErr={installErr()}
          onInstall={(update) => void install(skill(), update)}
          onOpenInstalled={() => openInstalled(skill())}
          onClose={close}
        />
      )}
    </If>
  );

  // The grid: as many 260pt columns as fit, 12pt apart, sharing the width (Vue: repeat(auto-fill,
  // minmax(260px, 1fr))); a flex wrap would stretch a lone last card across the row.
  const gridWidth = signal(0);
  const columns = () => Math.max(1, Math.floor((gridWidth() + 12) / (260 + 12)));
  // Floored to a whole point: a share that rounds up by a hair wraps the last card of a row.
  const cardWidth = () => (gridWidth() > 0 ? Math.floor((gridWidth() - 12 * (columns() - 1)) / columns()) : undefined);

  // The pane's Escape on wide windows; a dialog opened from it takes Escape first.
  bindPaneEscape(
    () => close(),
    () => !isMobile() && Boolean(selected()),
  );

  return (
    <Page
      scroll={false}
      // The grid runs on under the bar where the bar is glass.
      glassBar
      testID="store-page"
      // A phone's floating bar takes the shared back circle and the title, plain and centred; a
      // desktop's keeps its small 13pt arrow.
      title={t("skills_store_title")}
      back={isMobile() ? <BackButton title={t("skills_title")} onPress={backToSkills} testID="store-back" /> : undefined}
      leading={
        isMobile() ? undefined : (
          <View class="flex-row items-center gap-2">
            <BaseButton
              onPress={backToSkills}
              accessibilityLabel={t("skills_title")}
              testID="store-back"
              class={circleButtonClass({ size: "sm" })}
              style={ROW_TRANSITION}
            >
              <Icon name="PhArrowLeft" size={13} color="subtle" />
            </BaseButton>
            <WorkspaceTitle text={t("skills_store_title")} />
          </View>
        )
      }
    >
      <View class="flex-1 flex-row" style={{ paddingLeft: gutterX(), paddingTop: gutterY(), paddingRight: isMobile() ? gutterX() : selected() ? 0 : gutterX() }}>
        {/* On a phone the grid runs on under the floating bar, from the page's top (past this column's own top gutter). */}
        <EdgeScroll class="flex-1" contentClass="gap-4" style={{ maxWidth: 1120, ...(isMobile() ? { marginTop: -(pageBarRoom() + gutterY()) } : underBar()) }}>
          <If when={isMobile()} else={<BarRoom gap={16} />}>
            <BarRoom gap={16} room={pageBarRoom() + gutterY()} />
          </If>
          <If when={skills().length}>
            <View class="gap-2.5">
              <SearchField
                value={query()}
                onChange={(value) => query.set(value)}
                placeholder={t("skills_store_search")}
                large
                testID="store-search"
                class="max-w-[420px]"
              />
              <If when={tags().length}>
                <View class="flex-row flex-wrap gap-1.5" accessibilityLabel={t("skills_fact_tags")}>
                  <TagChip label={t("skills_store_all")} active={!tag()} onPress={() => tag.set("")} />
                  <Each of={tags()}>{(item) => <TagChip label={item()} active={tag() === item()} onPress={() => toggleTag(item())} />}</Each>
                </View>
              </If>
            </View>
          </If>

          <If when={loading() && !skills().length}>
            <Blocks count={6} height={148} />
          </If>
          <If when={!(loading() && !skills().length)}>
            <If when={unsupported()}>
              <Note text={t("skills_store_unsupported")} />
            </If>
            <If when={!unsupported() && error()}>
              <View class="flex-row items-center gap-2" testID="store-error">
                <Text class="text-xs text-(--text-xs) text-danger">{error()}</Text>
                <Button variant="plain" size="xs" label={t("skills_store_retry")} onPress={() => void load()} testID="store-retry" />
              </View>
            </If>
            <If when={!unsupported() && !error() && loaded() && !skills().length}>
              <Note text={t("skills_store_empty")} />
            </If>
            <If when={!unsupported() && !error() && loaded() && skills().length > 0 && !visible().length}>
              <Note text={t("skills_no_match")} />
            </If>
            <View testID="store-grid" class="flex-row flex-wrap gap-3 pb-6" onLayout={({ bounds }) => gridWidth.set(bounds.size.width)}>
              <Each of={unsupported() || error() ? [] : visible()} key={(skill) => skill.id}>
                {(skill) => (
                  <BaseButton
                    testID={`store-card:${skill().id}`}
                    accessibilityLabel={skill().name}
                    selected={selected()?.id === skill().id}
                    onPress={() => open(skill())}
                    class={`min-h-[148px] gap-2 ${CARD_CORNERS} border bg-card px-4 py-3.5 hover:border-blue-light/85 ${
                      selected()?.id === skill().id ? "border-blue-light/85" : "border-line"
                    }`}
                    style={{ width: cardWidth(), transitionProperty: "colors", transitionDuration: 120, transitionTimingFunction: "ease" }}
                  >
                    <View class="flex-row items-baseline justify-between gap-2">
                      <Text class="shrink text-base text-(--text-base) font-semibold text-foreground" style={{ numberOfLines: 1 }}>
                        {skill().name}
                      </Text>
                      <If when={skill().updateAvailable}>
                        <Text class="text-xs text-(--text-xs) text-blue">{t("skills_update_available")}</Text>
                      </If>
                      <If when={!skill().updateAvailable && skill().installed}>
                        <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("skills_store_installed")}</Text>
                      </If>
                    </View>
                    <Text class="flex-1 text-xs text-(--text-xs) leading-(--leading-23-2) text-subtle" style={{ numberOfLines: 3 }}>
                      {skill().description}
                    </Text>
                    <View class="flex-row items-center justify-between gap-2">
                      <View class="flex-1 flex-row gap-1 overflow-hidden">
                        <Each of={skill().tags.slice(0, CARD_TAGS)}>
                          {(item) => (
                            <View class="rounded-(--radius) bg-muted px-1.5 py-px">
                              <Text class="text-xs text-(--text-xs) text-muted-foreground" style={{ numberOfLines: 1 }}>
                                {item()}
                              </Text>
                            </View>
                          )}
                        </Each>
                      </View>
                      <Text class="text-xs text-(--text-xs) text-muted-foreground" style={{ numberOfLines: 1 }}>
                        {`${skill().version ? `v${skill().version}` : ""}${skill().author ? ` · ${skill().author}` : ""}`}
                      </Text>
                    </View>
                  </BaseButton>
                )}
              </Each>
            </View>
          </If>
          <MobileBarSpacer />
        </EdgeScroll>

        {/* The panel: a white sheet 440pt wide beside the grid, 4pt off it, fading in as the grid narrows. */}
        <If when={!isMobile() && selected()}>
          <View class="ml-1 w-[440px] pb-2 pl-2" accessibilityLabel={selected()?.name}>
            <View class={`flex-1 overflow-hidden ${CARD_CORNERS} bg-card`} style={{ boxShadow: `0 1px 4px ${shadowColor(0.07)}` }}>
              {detail()}
            </View>
          </View>
        </If>
      </View>

      <SkillStoreSheet open={isMobile() && Boolean(selected())} onClose={close}>
        {detail()}
      </SkillStoreSheet>
    </Page>
  );
}

/** The gaps between the phone panel's card and the sheet's top, right and bottom edges. */
const SHEET_GAPS = { top: 6, right: 4, bottom: 4 };

/**
 * Phones: the panel slides in from the right over a mask (Vue: .store-panel-mobile), a white card
 * a small gap in from the sheet's edges. The sheet is a layer over the whole surface, outside the
 * app's frame: its padding takes the system bars' and cutouts' insets, once, on top of those gaps
 * (lib/shell.ts `rightSheetPopupStyle`), so the card, its close button and its install button
 * stay clear of them while the mask covers the whole screen.
 */
export function SkillStoreSheet(props: { open: boolean; onClose: () => void; children?: any }) {
  return (
    <Sheet
      open={props.open}
      side="right"
      onOpenChange={({ open: next }) => {
        if (!next) props.onClose();
      }}
      backdropClass="bg-scrim"
      popupClass="h-full w-[92%] max-w-[440px]"
      popupStyle={rightSheetPopupStyle(SHEET_GAPS)}
    >
      <View class={`flex-1 overflow-hidden ${CARD_CORNERS} bg-card`} style={{ boxShadow: `0 1px 4px ${shadowColor(0.07)}` }}>
        {props.children}
      </View>
    </Sheet>
  );
}

/** A tag filter: 26pt, a hairline that darkens on hover; the active one blue on a blue tint. */
function TagChip(props: { label: string; active: boolean; onPress: () => void }) {
  return (
    <BaseButton
      onPress={() => props.onPress()}
      selected={props.active}
      accessibilityLabel={props.label}
      testID={`store-tag:${props.label}`}
      class={`h-[26px] justify-center ${CONTROL_CORNERS} border px-2.5 ${
        props.active ? "border-blue bg-blue/10" : "border-line hover:border-muted-foreground"
      }`}
      style={{ transitionProperty: "colors", transitionDuration: 120, transitionTimingFunction: "ease" }}
    >
      <Text class={`text-xs text-(--text-xs) ${props.active ? "text-blue" : "text-subtle"}`} style={{ transitionProperty: "colors", transitionDuration: 120 }}>
        {props.label}
      </Text>
    </BaseButton>
  );
}
