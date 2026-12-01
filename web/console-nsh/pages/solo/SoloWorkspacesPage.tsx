// The agent's known workspaces (FT221), from the composer's menu in Solo: the list its runtime has
// (./knownWorkspaces.ts), where each one is known from, adding one and forgetting a recent one. It is
// that list alone: no topic is attached to anything here, nothing is sent, and no folder is touched.
// A page under the agent's address, as Solo's overviews are; the conversation's draft waits for the way
// back (lib/composerDrafts.ts).
import { batch, cleanup, effect, Scroll, signal, Text, untracked, View } from "nsh";
import { t } from "../../components/chat/i18n";
import { MobileBarSpacer } from "../../components/frame/mobileBar";
import { gutterX, InlineNotice } from "../../components/knowledge/parts";
import { createScrollEdges, SCROLLBAR } from "../../components/motion/ScrollEdges";
import { WorkspaceDirPickerDialog } from "../../components/shared/WorkspaceDirPickerDialog";
import { BackButton, Button, confirm, EmptyState, Page, PageTitle, Spinner, Tip } from "../../components/ui";
import { runtimeEndpointByRef } from "../../lib/core/context.js";
import { endpointRefFromRouteParam, endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { pushNotice } from "../../lib/core/notices.js";
import { SOLO_TOPIC_ID } from "../../lib/core/solo.js";
import { currentRoute, goBackTo } from "../../lib/router";
import { useScrollMemory } from "../../lib/scrollMemory";
import { isMobile } from "../../lib/shell";
import { onSystemBack } from "../../lib/systemBack";
import { createKnownWorkspaces, workspaceName, type KnownWorkspace } from "./knownWorkspaces";

/** Where an entry is known from, the one that says most first: a row shows that one. */
function sourcesOf(item: KnownWorkspace) {
  const sources: string[] = [];
  if (item.isDefault) sources.push(t("solo_workspaces_source_default"));
  if (item.attached) sources.push(t("solo_workspaces_source_attached"));
  if (item.recent) sources.push(t("solo_workspaces_source_recent"));
  return sources;
}

/** The topics it is attached to, or "". */
function topicsOf(item: KnownWorkspace) {
  if (!item.attached || item.topics.length === 0) return "";
  const titles = item.topics.map((topic) => topic.title || t("chat_topic_untitled")).join(", ");
  return item.topicsMore > 0
    ? t("solo_workspaces_topics_more", { topics: titles, n: item.topicsMore })
    : t("solo_workspaces_topics", { topics: titles });
}

const QUIET = "text-xs text-(--text-xs) leading-(--leading-18)";

/**
 * A workspace: its name and, across from it, the one word for where it is known from (all of them in
 * the word's tooltip and accessible name); the path under them; under that, only where there is any,
 * that the folder is gone and the topics it is attached to. Forget, which only a recent use has, is at
 * the row's end.
 */
function WorkspaceRow(props: { item: KnownWorkspace; first: boolean; busy: boolean; forgetting: boolean; onForget: () => void }) {
  const sources = () => sourcesOf(props.item);
  const topics = () => topicsOf(props.item);
  const forgetLabel = () => t("solo_workspaces_forget_label", { path: props.item.display });
  return (
    <View
      class={`flex-row items-start gap-2 px-3 py-3 ${props.first ? "" : "border-t border-line-faint"}`}
      testID={`solo-workspace-${props.item.path}`}
    >
      <View class="min-w-0 flex-1 gap-0.5">
        <View class="flex-row items-start gap-3">
          <Text class={`min-w-0 flex-1 text-sm text-(--text-sm) leading-(--leading-20) ${props.item.exists ? "text-foreground" : "text-muted-foreground"}`}>
            {workspaceName(props.item.display)}
          </Text>
          <If when={sources().length > 0}>
            <View
              class="max-w-[45%] shrink-0"
              accessible
              accessibilityLabel={sources().join(", ")}
              tooltip={sources().length > 1 ? <Tip text={sources().join(", ")} /> : undefined}
              testID={`solo-workspace-source-${props.item.path}`}
            >
              <Text class="text-xs text-(--text-xs) leading-(--leading-20) text-muted-foreground">{sources()[0]}</Text>
            </View>
          </If>
        </View>
        {/* The whole path, on as many lines as it takes: it tells two workspaces of one name apart. */}
        <View selectable tooltip={<Tip text={props.item.path} />}>
          <Text class="font-mono text-xs text-(--text-xs) leading-(--leading-16-8) text-muted-foreground" testID="solo-workspace-path">
            {props.item.display}
          </Text>
        </View>
        <If when={!props.item.exists || topics()}>
          <View class="flex-row flex-wrap gap-x-2">
            <If when={!props.item.exists}>
              <Text class={`${QUIET} text-warn-dark`} testID={`solo-workspace-missing-${props.item.path}`}>
                {t("solo_workspaces_missing")}
              </Text>
            </If>
            <If when={topics()}>
              <Text class={`min-w-0 shrink ${QUIET} text-muted-foreground`} testID={`solo-workspace-topics-${props.item.path}`}>
                {topics()}
              </Text>
            </If>
          </View>
        </If>
      </View>
      {/* As wide without its button: the sources end in one line down the list. */}
      <View class="w-8 items-center">
        <If when={props.item.recent}>
          <Button
            variant="plain"
            size="xs"
            icon="PhX"
            class="-my-1.5"
            label={forgetLabel()}
            loading={props.forgetting}
            disabled={props.busy}
            onPress={props.onForget}
            testID={`solo-workspace-forget-${props.item.path}`}
          />
        </If>
      </View>
    </View>
  );
}

export function SoloWorkspacesPage() {
  // The page's own agent: what is asked for is asked of it, whichever one is chosen by the time.
  const pageRef = () => endpointRefFromRouteParam(currentRoute().params.endpoint_ref);
  /** The agent its topics are on, as the chat page has it. */
  const agentRef = () => {
    const ref = pageRef();
    return String(runtimeEndpointByRef(ref)?.submit_endpoint_ref || "").trim() || ref;
  };
  const known = createKnownWorkspaces(agentRef);
  const pickerOpen = signal(false);
  const pickerError = signal("");
  /** The agent whose folders the picker shows. */
  const pickerRef = signal("");

  effect(() => {
    void agentRef();
    untracked(() => {
      pickerOpen.set(false);
      void known.load();
    });
  });
  cleanup(known.close);

  function back() {
    const path = endpointRoutePath(untracked(pageRef), `/chat/${SOLO_TOPIC_ID}`);
    if (path) void goBackTo(path);
  }
  // Android's Back and iOS's swipe do what the arrow does; a browser's own Back is the history's.
  onSystemBack(() => true, back);

  function openPicker() {
    if (untracked(known.change)) return;
    batch(() => {
      pickerRef.set(untracked(agentRef));
      pickerError.set("");
      pickerOpen.set(true);
    });
  }

  async function add(dir: string) {
    if (untracked(known.change)) return;
    pickerError.set("");
    const result = await known.add(untracked(pickerRef), dir);
    if (!result) return;
    if (!result.ok) {
      const message = result.message || t("msg_save_failed");
      // Where the folder was chosen, to choose another; closed meanwhile, on the page.
      if (untracked(pickerOpen)) pickerError.set(t("solo_workspaces_add_failed", { message }));
      else pushNotice({ type: "error", text: t("solo_workspaces_add_failed", { message }) });
      return;
    }
    pickerOpen.set(false);
    const path = untracked(known.items).find((item) => item.path === result.path)?.display || result.path;
    pushNotice({ type: result.changed ? "success" : "info", text: t(result.changed ? "solo_workspaces_added" : "solo_workspaces_already", { path }) });
  }

  async function forget(item: KnownWorkspace) {
    const ref = untracked(agentRef);
    if (untracked(known.change)) return;
    const stays = item.isDefault || item.attached;
    const yes = await confirm({
      title: t("solo_workspaces_forget_title"),
      text: t(stays ? "solo_workspaces_forget_text_stays" : "solo_workspaces_forget_text", { path: item.display }),
      confirmLabel: t("solo_workspaces_forget"),
      cancelLabel: t("action_cancel"),
    });
    if (!yes) return;
    // Of the agent it was asked about: for another one by now, this does nothing.
    const result = await known.forget(ref, item.path);
    if (result && !result.ok) {
      pushNotice({ type: "error", text: t("solo_workspaces_forget_failed", { path: item.display, message: result.message || t("msg_save_failed") }) });
    }
  }

  const busy = () => known.change() !== null;
  const edges = createScrollEdges({ start: false });
  const memory = useScrollMemory({ column: 2, area: "solo-workspaces", ready: () => known.status() === "ready" });
  return (
    <Page
      scroll={false}
      leading={
        <View class="flex-1 flex-row items-center gap-2">
          <BackButton title={t("chat_back_to_solo")} onPress={back} testID="solo-workspaces-back" />
          <PageTitle text={t("solo_workspaces_title")} />
        </View>
      }
      actions={
        <Button
          variant="primary"
          size="sm"
          icon={isMobile() ? "PhPlus" : undefined}
          label={t("solo_workspaces_add")}
          loading={known.change()?.kind === "add"}
          disabled={busy()}
          onPress={openPicker}
          testID="solo-workspaces-add"
        />
      }
      testID="solo-workspaces-page"
    >
      <View class="flex-1">
        <Scroll
          class="flex-1"
          testID="solo-workspaces-list"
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
          <View onLayout={edges.onContentLayout} class="w-full max-w-[832px] self-center pb-6 pt-2" style={{ paddingHorizontal: isMobile() ? 0 : gutterX() }}>
            <If when={known.status() === "failed" || known.status() === "unsupported"}>
              <View class="gap-2 px-3 py-2">
                <InlineNotice
                  text={
                    known.status() === "unsupported"
                      ? t("solo_workspaces_unsupported")
                      : known.error()
                        ? t("solo_workspaces_load_failed_why", { message: known.error() })
                        : t("solo_workspaces_load_failed")
                  }
                  testID="solo-workspaces-error"
                />
                <Button variant="outlined" size="sm" label={t("solo_workspaces_retry")} onPress={() => void known.load()} testID="solo-workspaces-retry" />
              </View>
            </If>
            <If when={known.status() === "loading"}>
              <View class="items-center py-3" accessibilityLabel={t("solo_workspaces_loading")} testID="solo-workspaces-loading">
                <Spinner />
              </View>
            </If>
            <If when={known.status() === "ready" && known.items().length === 0}>
              <View testID="solo-workspaces-empty">
                <EmptyState
                  icon="PhCube"
                  title={t("solo_workspaces_empty")}
                  text={t("solo_workspaces_empty_text")}
                  action={
                    <Button variant="outlined" size="sm" align="center" label={t("solo_workspaces_add")} disabled={busy()} onPress={openPicker} testID="solo-workspaces-empty-add" />
                  }
                />
              </View>
            </If>
            <If when={known.items().length > 0}>
              <View role="list" accessibilityLabel={t("solo_workspaces_title")}>
                <Each of={known.items()} key={(item) => item.path}>
                  {(item, index) => (
                    <WorkspaceRow
                      item={item()}
                      first={index() === 0}
                      busy={busy()}
                      forgetting={known.change()?.kind === "forget" && known.change()?.path === item().path}
                      onForget={() => void forget(untracked(item))}
                    />
                  )}
                </Each>
              </View>
            </If>
          </View>
          <MobileBarSpacer />
        </Scroll>
        <WorkspaceDirPickerDialog
          open={pickerOpen()}
          endpointRef={pickerRef()}
          title={t("solo_workspaces_add")}
          confirmLabel={t("solo_workspaces_add_confirm")}
          confirming={known.change()?.kind === "add"}
          confirmError={pickerError()}
          onClose={() => pickerOpen.set(false)}
          onConfirm={(dir) => void add(dir)}
        />
      </View>
    </Page>
  );
}
