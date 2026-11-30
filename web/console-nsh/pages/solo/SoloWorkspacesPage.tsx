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
import { BackButton, Badge, Button, confirm, EmptyState, Icon, Page, PageTitle, Spinner, Tip } from "../../components/ui";
import { runtimeEndpointByRef } from "../../lib/core/context.js";
import { endpointRefFromRouteParam, endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { pushNotice } from "../../lib/core/notices.js";
import { SOLO_TOPIC_ID } from "../../lib/core/solo.js";
import { currentRoute, goBackTo } from "../../lib/router";
import { useScrollMemory } from "../../lib/scrollMemory";
import { isMobile } from "../../lib/shell";
import { onSystemBack } from "../../lib/systemBack";
import { createKnownWorkspaces, workspaceName, type KnownWorkspace } from "./knownWorkspaces";

/** Where an entry is known from, and whether its folder is there. */
function sourcesOf(item: KnownWorkspace) {
  const sources: { id: string; label: string; tone: "info" | "neutral" | "warn" }[] = [];
  if (item.isDefault) sources.push({ id: "default", label: t("solo_workspaces_source_default"), tone: "info" });
  if (item.attached) sources.push({ id: "attached", label: t("solo_workspaces_source_attached"), tone: "neutral" });
  if (item.recent) sources.push({ id: "recent", label: t("solo_workspaces_source_recent"), tone: "neutral" });
  if (!item.exists) sources.push({ id: "missing", label: t("solo_workspaces_missing"), tone: "warn" });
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

function WorkspaceRow(props: { item: KnownWorkspace; busy: boolean; forgetting: boolean; onForget: () => void }) {
  const name = () => workspaceName(props.item.display);
  return (
    <View
      class="flex-row items-start gap-3 border-b border-line-faint px-1 py-3"
      testID={`solo-workspace-${props.item.path}`}
    >
      <View class="pt-0.5" accessibilityElementsHidden>
        <Icon name="PhCube" size={18} color={props.item.exists ? "subtle" : "muted-foreground"} />
      </View>
      <View class="min-w-0 flex-1 gap-1">
        <View class="flex-row flex-wrap items-center gap-x-2 gap-y-1">
          <Text class={`min-w-0 shrink text-sm text-(--text-sm) leading-(--leading-20) ${props.item.exists ? "text-foreground" : "text-muted-foreground"}`}>
            {name()}
          </Text>
          <Each of={sourcesOf(props.item)} key={(source) => source.id}>
            {(source) => <Badge label={source().label} tone={source().tone} />}
          </Each>
        </View>
        {/* The whole path, on as many lines as it takes: it tells two workspaces of one name apart. */}
        <View selectable tooltip={<Tip text={props.item.path} />}>
          <Text class="font-mono text-xs text-(--text-xs) leading-(--leading-16-8) text-muted-foreground" testID="solo-workspace-path">
            {props.item.display}
          </Text>
        </View>
        <If when={topicsOf(props.item)}>
          <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">{topicsOf(props.item)}</Text>
        </If>
      </View>
      <If when={props.item.recent}>
        <Button
          variant="plain"
          size="xs"
          label={t("solo_workspaces_forget")}
          title={t("solo_workspaces_forget_label", { path: props.item.display })}
          accessibilityLabel={t("solo_workspaces_forget_label", { path: props.item.display })}
          loading={props.forgetting}
          disabled={props.busy}
          onPress={props.onForget}
          testID={`solo-workspace-forget-${props.item.path}`}
        />
      </If>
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
          <View onLayout={edges.onContentLayout} class="w-full max-w-[832px] self-center pb-6 pt-3" style={{ paddingHorizontal: gutterX() }}>
            <Text class="pb-2 text-sm text-(--text-sm) leading-(--leading-20-3) text-muted-foreground">{t("solo_workspaces_note")}</Text>
            <If when={known.status() === "failed" || known.status() === "unsupported"}>
              <View class="gap-2 py-2">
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
              <View class="flex-row items-center justify-center gap-2 py-8" accessibilityLabel={t("solo_workspaces_loading")} testID="solo-workspaces-loading">
                <Spinner size={16} />
                <Text class="text-sm text-(--text-sm) text-muted-foreground">{t("solo_workspaces_loading")}</Text>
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
                  {(item) => (
                    <WorkspaceRow
                      item={item()}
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
