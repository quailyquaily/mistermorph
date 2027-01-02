import type { JSX, Theme } from "nsh";
import {
  host as __morphHost,
  setColorScheme as __morphSetScheme,
  setTheme as __morphSetTheme,
  signal as __morphSignal,
  Text as __MorphText,
  View as __MorphView,
} from "nsh";
import type { InputProps } from "nsh/base";
import { Button as __MorphPress, Input as __MorphInput } from "nsh/base";

interface __MorphAppearance {
  id: string;
  scheme: "light" | "dark";
  fontLevel: number;
  fontScale: number;
  cssVars: Theme["cssVars"];
}

interface __MorphControl {
  class?: string;
  testID?: string;
}

const __morphAppearance = __morphSignal<__MorphAppearance | null>(null);
__morphHost.on("canvas.message", (raw) => {
  if (typeof raw !== "string") return;
  let message: any;
  try {
    message = JSON.parse(raw);
  } catch {
    return;
  }
  if (message.type !== "init" && message.type !== "appearance") return;
  const next = message.appearance as __MorphAppearance | undefined;
  if (!next) return;
  __morphSetTheme({ cssVars: next.cssVars });
  __morphSetScheme(next.scheme);
  __morphAppearance.set(next);
});

const __morphButtons: Record<string, [string, string]> = {
  primary: ["bg-primary hover:bg-primary-hover active:bg-primary-press", "text-primary-foreground"],
  outlined: ["bg-outline-bg border border-line hover:bg-outline-bg-hover", "text-foreground"],
  plain: ["hover:bg-hover active:bg-press", "text-subtle"],
  danger: ["bg-danger hover:bg-danger-hover active:bg-danger-press", "text-on-accent"],
};

function Button(
  props: __MorphControl & {
    label: string;
    variant?: "primary" | "outlined" | "plain" | "danger";
    disabled?: boolean;
    onPress: () => void;
  },
): JSX.Element {
  const look = () => __morphButtons[props.variant ?? "primary"] ?? __morphButtons.primary;
  return (
    <__MorphPress
      class={`min-h-11 px-4 py-2 rounded-(--radius-control) items-center justify-center disabled:opacity-50 ${look()[0]} ${props.class ?? ""}`}
      disabled={props.disabled}
      onPress={props.onPress}
      testID={props.testID}
      accessibilityLabel={props.label}
    >
      <__MorphText class={`text-(--text-sm) font-medium ${look()[1]}`}>{props.label}</__MorphText>
    </__MorphPress>
  );
}

function Card(props: __MorphControl & { children?: JSX.Element }): JSX.Element {
  return (
    <__MorphView
      class={`rounded-(--radius-card) border border-line-faint bg-card ${props.class ?? ""}`}
      testID={props.testID}
    >
      {props.children}
    </__MorphView>
  );
}

function Input(
  props: __MorphControl &
    Pick<
      InputProps,
      | "value"
      | "placeholder"
      | "readonly"
      | "maxLength"
      | "accessibilityLabel"
      | "onChange"
      | "onSubmit"
      | "submitBehavior"
    >,
): JSX.Element {
  return (
    <__MorphView class={`flex-row items-center min-h-11 rounded-(--radius-control) border border-input bg-field ${props.class ?? ""}`}>
      <__MorphInput
        class="min-w-0 flex-1 self-stretch px-3 py-2 text-(--text-sm) text-foreground placeholder:text-placeholder caret-blue"
        value={props.value}
        placeholder={props.placeholder}
        readonly={props.readonly}
        maxLength={props.maxLength}
        accessibilityLabel={props.accessibilityLabel ?? props.placeholder}
        testID={props.testID}
        onChange={props.onChange}
        onSubmit={props.onSubmit}
        submitBehavior={props.submitBehavior}
      />
    </__MorphView>
  );
}

function Tabs(
  props: __MorphControl & {
    items: { id: string; label: string }[];
    value: string;
    onChange: (id: string) => void;
  },
): JSX.Element {
  return (
    <__MorphView class={`flex-row items-center rounded-(--radius-control) bg-muted p-1 ${props.class ?? ""}`} testID={props.testID}>
      <Each of={props.items} key={(item) => item.id}>
        {(item) => (
          <__MorphPress
            selected={props.value === item().id}
            accessibilityLabel={item().label}
            class="flex-1 min-h-9 items-center justify-center rounded-(--radius-control) selected:bg-card"
            onPress={() => props.onChange(item().id)}
          >
            <__MorphText class={`text-(--text-sm) font-medium ${props.value === item().id ? "text-foreground" : "text-muted-foreground"}`}>
              {item().label}
            </__MorphText>
          </__MorphPress>
        )}
      </Each>
    </__MorphView>
  );
}

function Progress(props: __MorphControl & { value: number }): JSX.Element {
  return (
    <__MorphView class={`h-1 rounded-full overflow-hidden bg-muted ${props.class ?? ""}`} testID={props.testID}>
      <__MorphView class="h-full rounded-full bg-primary" style={{ width: `${100 * Math.min(1, Math.max(0, props.value || 0))}%` }} />
    </__MorphView>
  );
}

function Empty(props: __MorphControl & { title: string }): JSX.Element {
  return (
    <__MorphText class={`text-center p-6 text-(--text-sm) text-muted-foreground ${props.class ?? ""}`} testID={props.testID}>
      {props.title}
    </__MorphText>
  );
}

// --- BEGIN Page.tsx ---
import { batch, computed, effect, host, Image, locale, mount, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as Pressable, Collapsible } from "nsh/base";

interface RouteStatus {
  configured?: boolean;
  profile?: string;
  provider?: string;
  model?: string;
  error?: string;
}

interface GalleryItem {
  id: string;
  path: string;
  mime_type: string;
  bytes: number;
  width?: number;
  height?: number;
  missing?: boolean;
  thumbnail_data_url?: string;
  preview_data_url?: string;
  source: string;
  parent_ids?: string[];
  prompt?: string;
  revised_prompt?: string;
  provider?: string;
  model?: string;
  session_id?: string;
  created_at: string;
}

interface StudioState {
  status?: RouteStatus;
  items?: GalleryItem[];
  preview_id?: string;
  selected_id?: string;
  refreshed_at?: string;
}

const zh = locale().startsWith("zh");
const tr = (en: string, cn: string) => (zh ? cn : en);
const MONO = "font-mono tabular-nums";
const LABEL = "font-mono text-(--text-11) uppercase leading-normal tracking-[0.6px] text-muted-foreground";

function formatBytes(bytes: number): string {
  const n = Number(bytes) || 0;
  if (n >= 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(2)} MB`;
  if (n >= 1024) return `${Math.round(n / 1024)} KB`;
  return `${n} B`;
}

function formatTime(iso: string): string {
  const s = String(iso || "").trim();
  const m = s.match(/^(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2})/);
  return m ? `${m[1]} ${m[2]}` : s;
}

function formatFormatLabel(mimeType: string): string {
  const norm = String(mimeType || "").trim().toLowerCase();
  if (norm === "image/png") return "PNG";
  if (norm === "image/jpeg" || norm === "image/jpg") return "JPEG";
  if (norm === "image/webp") return "WEBP";
  const slash = norm.indexOf("/");
  return slash >= 0 ? norm.slice(slash + 1).toUpperCase() : norm.toUpperCase() || "IMAGE";
}

function snippet(text: string | undefined, max = 56): string {
  const clean = String(text || "").replace(/\s+/g, " ").trim();
  if (!clean) return "";
  return clean.length > max ? `${clean.slice(0, max - 1)}…` : clean;
}

function needsInitialRefresh(next: StudioState): boolean {
  if (next.status === undefined) return true;
  const list = Array.isArray(next.items) ? next.items : [];
  const nonMissing = list.filter((item) => !item.missing);
  if (nonMissing.length === 0) return false;
  // Pre-upgrade state.json records contain raw gallery metadata without projected thumbnails or dimensions.
  return !nonMissing.some(
    (item) =>
      Boolean(item.thumbnail_data_url) ||
      Boolean(item.preview_data_url) ||
      Boolean(item.width) ||
      Boolean(item.height),
  );
}

function ImageStudioCanvas() {
  const state = signal<StudioState>({});
  const declaredActions = signal<string[]>([]);
  const refreshing = signal(false);
  const clearing = signal(false);
  const submitting = signal<"" | "generate" | "edit">("");
  const error = signal("");
  const autoLoaded = signal(false);

  const filter = signal<"all" | "generate" | "edit">("all");
  const query = signal("");
  const selectedId = signal("");
  const editSourceId = signal("");
  const promptDraft = signal("");
  const revisedOpen = signal(false);
  const pathOpen = signal(false);

  let selectNewestOnState = false;
  let awaitingRefreshState = false;
  let lastAppliedStateSelection = "";
  let inFlightPreviewTargetId = "";
  const previewSettled = signal(0);
  const unpreviewableIds = new Set<string>();

  const post = (msg: Record<string, unknown>) => host.post("canvas.message", JSON.stringify(msg));

  function refresh() {
    if (refreshing() || submitting()) return;
    unpreviewableIds.clear();
    inFlightPreviewTargetId = "";
    awaitingRefreshState = true;
    batch(() => {
      refreshing.set(true);
      error.set("");
      previewSettled.set(untracked(previewSettled) + 1);
    });
    const currentSel = untracked(selectedId);
    post({
      action: "refresh",
      args: currentSel ? { selected_id: currentSel } : {},
    });
  }

  function applyState(next: StudioState) {
    awaitingRefreshState = false;
    const nextItems = Array.isArray(next.items) ? next.items : [];
    for (const item of nextItems) {
      if (item.preview_data_url) {
        unpreviewableIds.delete(item.id);
      }
    }
    let settledPreview = false;
    if (inFlightPreviewTargetId) {
      const targetId = inFlightPreviewTargetId;
      const expectedTargetId =
        next.preview_id === "first" && nextItems.length > 0 ? nextItems[0].id : String(next.preview_id || "");
      if (!expectedTargetId || expectedTargetId === targetId) {
        const target = nextItems.find((item) => item.id === targetId);
        if (target && !target.missing && !target.preview_data_url) {
          unpreviewableIds.add(targetId);
        }
        inFlightPreviewTargetId = "";
        settledPreview = true;
      }
    }
    batch(() => {
      state.set(next);
      if (settledPreview) {
        previewSettled.set(untracked(previewSettled) + 1);
      }
      const currentEditId = untracked(editSourceId);
      if (currentEditId && !nextItems.some((item) => item.id === currentEditId)) {
        editSourceId.set("");
      }
      if (next.selected_id && next.selected_id !== lastAppliedStateSelection) {
        lastAppliedStateSelection = next.selected_id;
        if (nextItems.some((item) => item.id === next.selected_id)) {
          selectedId.set(next.selected_id);
          selectNewestOnState = false;
        }
      } else if (selectNewestOnState && nextItems.length > 0) {
        selectedId.set(nextItems[0].id);
        selectNewestOnState = false;
      }
    });
  }

  host.on("canvas.message", (raw) => {
    if (typeof raw !== "string") return;
    let msg: any;
    try {
      msg = JSON.parse(raw);
    } catch {
      return;
    }
    if (msg.type === "init" || msg.type === "state") {
      if (msg.type === "init" && Array.isArray(msg.actions)) {
        declaredActions.set(msg.actions.map((a: unknown) => String(a)));
      }
      const next = (msg.state && typeof msg.state === "object" ? msg.state : {}) as StudioState;
      const shouldAutoRefresh = !untracked(autoLoaded) && needsInitialRefresh(next);
      if (msg.type === "init" || shouldAutoRefresh) {
        autoLoaded.set(true);
      }
      if (shouldAutoRefresh) {
        batch(() => {
          applyState(next);
          refresh();
        });
      } else {
        applyState(next);
      }
    } else if (msg.type === "action") {
      const act = String(msg.action || "");
      if (act === "refresh") {
        if (!msg.ok) {
          awaitingRefreshState = false;
        }
        refreshing.set(false);
      } else if (act === "preview") {
        if (!msg.ok && inFlightPreviewTargetId) {
          if (msg.code !== "busy") {
            unpreviewableIds.add(inFlightPreviewTargetId);
          }
          inFlightPreviewTargetId = "";
          previewSettled.set(untracked(previewSettled) + 1);
        }
      } else if (act === "clear_history") {
        clearing.set(false);
        if (msg.ok) {
          unpreviewableIds.clear();
          inFlightPreviewTargetId = "";
          batch(() => {
            selectedId.set("");
            editSourceId.set("");
            previewSettled.set(untracked(previewSettled) + 1);
          });
        }
      } else if (act === "generate" || act === "edit") {
        submitting.set("");
        if (msg.ok) {
          selectNewestOnState = true;
          batch(() => {
            promptDraft.set("");
            editSourceId.set("");
            error.set("");
            revisedOpen.set(false);
            pathOpen.set(false);
            if (untracked(filter) !== "all") filter.set("all");
            if (untracked(query)) query.set("");
          });
        }
      }
      if (!msg.ok && msg.code !== "cancelled" && act !== "preview") {
        selectNewestOnState = false;
        error.set(String(msg.error || msg.code || tr("Image operation failed.", "图像操作失败。")));
      }
    }
  });
  post({ type: "ready" });

  const items = computed<GalleryItem[]>(() => (Array.isArray(state().items) ? state().items! : []));
  const routeStatus = computed<RouteStatus>(() => state().status ?? {});
  const routeError = computed<string>(() => String(routeStatus().error || "").trim());
  const configured = computed<boolean>(() => routeStatus().configured === true);
  const busy = computed<boolean>(() => !!submitting() || refreshing() || clearing());

  const generatedCount = computed(() => items().filter((i) => i.source === "image_generate").length);
  const editedCount = computed(() => items().filter((i) => i.source === "image_edit").length);

  const visible = computed(() => {
    const q = query().trim().toLowerCase();
    return items().filter((item) => {
      if (filter() === "generate" && item.source !== "image_generate") return false;
      if (filter() === "edit" && item.source !== "image_edit") return false;
      if (!q) return true;
      return (
        String(item.prompt || "").toLowerCase().includes(q) ||
        String(item.revised_prompt || "").toLowerCase().includes(q) ||
        String(item.model || "").toLowerCase().includes(q) ||
        String(item.provider || "").toLowerCase().includes(q) ||
        String(item.path || "").toLowerCase().includes(q) ||
        String(item.id || "").toLowerCase().includes(q)
      );
    });
  });

  const selected = computed<GalleryItem | undefined>(() => {
    const id = selectedId();
    if (id) {
      const inVisible = visible().find((item) => item.id === id);
      if (inVisible) return inVisible;
      const inAll = items().find((item) => item.id === id);
      if (inAll && !query().trim() && filter() === "all") return inAll;
    }
    return visible()[0];
  });

  // Explicit Edit mode source: only set when the user chooses "Edit this image", never implicitly defaulted.
  const editSource = computed<GalleryItem | undefined>(() => {
    const id = editSourceId();
    if (!id) return undefined;
    return items().find((item) => item.id === id);
  });

  const isEditMode = computed<boolean>(() => !!editSource());

  const parentItem = computed<GalleryItem | undefined>(() => {
    const sel = selected();
    const pid = sel?.parent_ids?.[0];
    if (!pid) return undefined;
    return items().find((item) => item.id === pid);
  });

  const hasDistinctRevisedPrompt = computed<boolean>(() => {
    const sel = selected();
    if (!sel) return false;
    const rev = String(sel.revised_prompt || "").trim();
    if (!rev) return false;
    return rev !== String(sel.prompt || "").trim();
  });

  const canSubmit = computed<boolean>(() => {
    if (!configured() || !!submitting()) return false;
    if (!promptDraft().trim()) return false;
    const src = editSource();
    if (src && src.missing) return false;
    return true;
  });

  // Upgrade the selected gallery item to a crisp on-demand 1024px preview when needed
  // (including items past the thumbnail budget or re-selected after another preview replaced theirs).
  effect(() => {
    void previewSettled();
    const sel = selected();
    const currentSubmitting = submitting();
    const currentRefreshing = refreshing();
    const currentClearing = clearing();
    const actions = declaredActions();
    if (!sel || currentSubmitting || currentRefreshing || currentClearing) return;
    if (awaitingRefreshState || selectNewestOnState || inFlightPreviewTargetId) return;
    if (sel.missing || sel.preview_data_url) return;
    if (actions.length > 0 && !actions.includes("preview")) return;
    if (unpreviewableIds.has(sel.id)) return;
    inFlightPreviewTargetId = sel.id;
    post({ action: "preview", args: { id: sel.id } });
  });

  const wide = () => windowSize().width > 860;

  function selectItem(id: string) {
    batch(() => {
      selectedId.set(id);
      revisedOpen.set(false);
      pathOpen.set(false);
    });
  }

  function startEditingItem(item: GalleryItem) {
    if (item.missing || submitting()) return;
    batch(() => {
      selectedId.set(item.id);
      editSourceId.set(item.id);
      error.set("");
    });
  }

  function clearEditSource() {
    if (submitting()) return;
    batch(() => {
      editSourceId.set("");
      error.set("");
    });
  }

  function reusePrompt(item: GalleryItem) {
    if (!item.prompt || submitting()) return;
    batch(() => {
      promptDraft.set(item.prompt!);
      error.set("");
    });
  }

  function jumpToParent(parent: GalleryItem) {
    batch(() => {
      if (filter() !== "all") filter.set("all");
      if (query().trim()) query.set("");
      selectedId.set(parent.id);
      revisedOpen.set(false);
      pathOpen.set(false);
    });
  }

  function submitComposer() {
    const text = promptDraft().trim();
    if (!text || submitting()) return;
    if (!configured()) {
      error.set(
        routeError() ||
          tr(
            "No image model configured — set the Image route in Settings › Models.",
            "尚未配置图像模型 — 请在 设置 › 模型 中配置 Image 路由。",
          ),
      );
      return;
    }
    const source = editSource();
    if (source) {
      if (source.missing) {
        error.set(
          tr(
            "The selected source image file was removed from disk.",
            "所选原图文件已从磁盘移除，无法继续编辑。",
          ),
        );
        return;
      }
      batch(() => {
        submitting.set("edit");
        error.set("");
      });
      selectNewestOnState = true;
      post({ action: "edit", args: { prompt: text, input_path: source.path } });
      return;
    }
    batch(() => {
      submitting.set("generate");
      error.set("");
    });
    selectNewestOnState = true;
    post({ action: "generate", args: { prompt: text } });
  }

  const submitLabel = computed(() => {
    if (submitting() === "edit") return tr("Editing…", "正在改图…");
    if (submitting() === "generate") return tr("Generating…", "正在生成…");
    if (isEditMode()) return tr("Edit Image", "生成改图");
    return tr("Generate", "生成图片");
  });

  const routeSummary = computed(() => {
    const st = routeStatus();
    if (!st.configured) {
      return (
        routeError() ||
        tr(
          "No image model configured — set the Image route in Settings › Models",
          "尚未配置图像模型 — 请在 设置 › 模型 中配置 Image 路由",
        )
      );
    }
    const base = [st.provider || "llm", st.model || ""].filter(Boolean).join(" / ");
    return st.profile ? `${base} (${tr("profile", "配置")}: ${st.profile})` : base;
  });

  return (
    <Scroll class="flex-1 bg-background" contentClass="items-center p-4 pb-8" testID="image-studio-page">
      <View class="w-full max-w-[1160px] gap-4">
        {/* Header & Route Status */}
        <View class="flex-row flex-wrap items-center justify-between gap-3">
          <View class="min-w-0 flex-1 gap-0.5">
            <Text class="text-(--text-lg) font-semibold text-foreground">{tr("Image Studio", "图像工作室")}</Text>
            <Text class="text-(--text-xs) text-muted-foreground" testID="image-studio-route">
              {routeSummary()}
            </Text>
          </View>
          <View class="flex-row items-center gap-2">
            <Button
              variant="outlined"
              label={refreshing() ? tr("Refreshing…", "刷新中…") : tr("Refresh", "刷新")}
              disabled={busy()}
              onPress={refresh}
              testID="image-studio-refresh"
            />
            <If when={items().length > 0}>
              <Button
                variant="plain"
                label={tr("Clear List", "清空画廊")}
                disabled={busy()}
                onPress={() => {
                  clearing.set(true);
                  error.set("");
                  post({ action: "clear_history", args: {} });
                }}
                testID="image-studio-clear"
              />
            </If>
          </View>
        </View>

        {/* Always-available Studio Composer */}
        <Card class="gap-3 p-4" testID="image-studio-composer">
          <View class="flex-row flex-wrap items-center justify-between gap-2">
            <View class="flex-row items-center gap-2">
              <View
                class={`rounded-full px-2.5 py-0.5 ${
                  isEditMode() ? "bg-warn-soft" : "bg-primary/14"
                }`}
                testID="image-studio-mode"
              >
                <Text
                  class={`font-mono text-(--text-11) font-medium ${
                    isEditMode() ? "text-warn" : "text-primary"
                  }`}
                >
                  {isEditMode() ? tr("Edit Image", "编辑图片") : tr("New Image", "生成新图")}
                </Text>
              </View>
              <Text class="text-(--text-xs) text-muted-foreground">
                {isEditMode()
                  ? tr("Describe changes to apply to the chosen source image", "描述要对下方所选原图进行的修改")
                  : tr("Create a new image directly in your studio gallery", "输入画面描述，直接生成新图片到画廊")}
              </Text>
            </View>
          </View>

          {/* Source Image Chip when in Edit mode */}
          <If when={editSource()}>
            {(source) => (
              <View
                class="flex-row items-center justify-between gap-2.5 rounded-xl border border-line bg-selection p-2"
                testID="image-studio-edit-source"
              >
                <View class="min-w-0 flex-1 flex-row items-center gap-2.5">
                  <View class="size-9 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-line-faint bg-muted">
                    <If
                      when={!source().missing && !!source().thumbnail_data_url}
                      else={
                        <Text class="font-mono text-(--text-11) text-muted-foreground">
                          {source().missing ? "!" : formatFormatLabel(source().mime_type)}
                        </Text>
                      }
                    >
                      <Image
                        class="size-9 overflow-hidden"
                        style={{ objectFit: "cover" }}
                        src={source().thumbnail_data_url!}
                        accessibilityLabel={source().prompt || source().id}
                        testID="image-studio-edit-source-thumb"
                      />
                    </If>
                  </View>
                  <View class="min-w-0 flex-1 gap-0.5">
                    <Text class={LABEL}>{tr("Editing Source", "正在基于此图编辑")}</Text>
                    <Text class="truncate text-(--text-xs) font-medium text-foreground">
                      {snippet(source().prompt, 72) || source().id}
                    </Text>
                  </View>
                </View>
                <Pressable
                  onPress={clearEditSource}
                  disabled={!!submitting()}
                  accessibilityLabel={tr("Clear source image and return to New Image", "取消原图并切回生成新图")}
                  testID="image-studio-edit-source-clear"
                  class="size-7 shrink-0 items-center justify-center rounded-full border border-line-soft bg-card hover:bg-hover disabled:opacity-50"
                >
                  <Text class="text-(--text-sm) font-medium text-muted-foreground">×</Text>
                </Pressable>
              </View>
            )}
          </If>

          {/* Prompt Input + Primary Submit */}
          <View class="flex-row flex-wrap items-center gap-2">
            <Input
              class="min-w-[220px] flex-1"
              value={promptDraft()}
              placeholder={
                isEditMode()
                  ? tr("Describe how to edit this image (e.g. add warm sunset light)…", "输入修改指令（例如：将天空改为温暖的日落晚霞）…")
                  : tr("Describe an image to generate (e.g. minimalist watercolor mountain cabin)…", "描述你想生成的画面（例如：水彩风格的雪山木屋与晨雾）…")
              }
              readonly={!!submitting()}
              onChange={({ value }: { value: string }) => promptDraft.set(value)}
              onSubmit={submitComposer}
              submitBehavior="submit"
              testID="image-studio-prompt"
            />
            <Button
              variant="primary"
              label={submitLabel()}
              disabled={!canSubmit()}
              onPress={submitComposer}
              testID="image-studio-submit"
            />
          </View>

          {/* Unconfigured Route Guidance */}
          <If when={!configured() && !refreshing()}>
            <View
              class={`rounded-lg border px-3 py-2 ${
                routeError() ? "border-danger/40 bg-close" : "border-line-soft bg-muted"
              }`}
              testID="image-studio-unconfigured"
            >
              <Text class={`text-(--text-xs) ${routeError() ? "text-danger" : "text-muted-foreground"}`}>
                {routeError() ||
                  tr(
                    "Set the Image route in Settings › Models to enable image generation and editing.",
                    "请先前往 设置 › 模型 配置 Image 图像路由，即可启用生成与改图。",
                  )}
              </Text>
            </View>
          </If>

          {/* Progress Feedback */}
          <If when={!!submitting()}>
            <View class="gap-1.5" testID="image-studio-progress">
              <Text class="text-(--text-xs) text-muted-foreground">
                {submitting() === "edit"
                  ? tr("Applying edit and updating studio gallery…", "正在执行改图并更新画廊…")
                  : tr("Generating image and updating studio gallery…", "正在生成新图片并更新画廊…")}
              </Text>
              <Progress value={0.65} />
            </View>
          </If>

          {/* Inline Composer Error */}
          <If when={!!error()}>
            <View class="flex-row items-center justify-between gap-2 rounded-lg border border-danger/40 bg-close px-3 py-2">
              <Text class="min-w-0 flex-1 text-(--text-xs) text-danger" testID="image-studio-error">
                {error()}
              </Text>
              <Pressable
                onPress={() => error.set("")}
                accessibilityLabel={tr("Dismiss error", "关闭错误提示")}
                class="px-1.5 py-0.5 rounded-(--radius-control) hover:bg-hover"
              >
                <Text class="text-(--text-xs) text-danger">×</Text>
              </Pressable>
            </View>
          </If>
        </Card>

        {/* Filter & Search Bar */}
        <View class="flex-row flex-wrap items-center gap-3">
          <Tabs
            items={[
              { id: "all", label: `${tr("All", "全部")} · ${items().length}` },
              { id: "generate", label: `${tr("Generated", "生成")} · ${generatedCount()}` },
              { id: "edit", label: `${tr("Edited", "改图")} · ${editedCount()}` },
            ]}
            value={filter()}
            onChange={(id: string) => filter.set(id as "all" | "generate" | "edit")}
            testID="image-studio-filter"
          />
          <Input
            class="min-w-[200px] flex-1"
            value={query()}
            placeholder={tr("Search prompts or models…", "搜索提示词或模型…")}
            onChange={({ value }: { value: string }) => query.set(value)}
            testID="image-studio-search"
          />
        </View>

        {/* Main Visual Gallery + Detail Preview Stage */}
        <If
          when={visible().length > 0}
          else={
            <Card class="items-center justify-center gap-2 p-10">
              <If
                when={items().length === 0}
                else={
                  <Empty
                    title={tr("No images match your filter", "没有符合筛选条件的图片记录")}
                    testID="image-studio-empty"
                  />
                }
              >
                <View class="max-w-[520px] items-center gap-1.5" testID="image-studio-empty">
                  <Text class="text-center text-(--text-base) font-semibold text-foreground">
                    {tr("Your studio gallery is empty", "工作室画廊暂无图片")}
                  </Text>
                  <Text class="text-center text-(--text-sm) text-muted-foreground">
                    {tr(
                      "Enter a prompt in the box above to generate your first image, or ask the agent in chat — everything appears in this gallery.",
                      "在上方提示词框直接生成第一张图片，或在对话中让助手画图与改图 —— 所有图片都会展示在此画廊中。",
                    )}
                  </Text>
                </View>
              </If>
            </Card>
          }
        >
          <View class={wide() ? "flex-row items-start gap-4" : "gap-4"}>
            {/* Responsive Visual Thumbnail Grid */}
            <View class="min-w-0 flex-1 flex-row flex-wrap gap-3" testID="image-studio-list">
              <Each of={visible()} key={(item) => item.id}>
                {(item) => {
                  const active = () => item().id === selected()?.id;
                  const isEdited = () =>
                    item().source === "image_edit" ||
                    (Array.isArray(item().parent_ids) && item().parent_ids!.length > 0);
                  const thumbSrc = () => item().thumbnail_data_url || item().preview_data_url || "";
                  return (
                    <Pressable
                      onPress={() => selectItem(item().id)}
                      testID={`image-studio-item-${item().id}`}
                      style={{ flexBasis: 220 }}
                      class={`min-w-[210px] flex-1 gap-2.5 overflow-hidden rounded-xl border p-2.5 ${
                        active() ? "border-primary bg-selection" : "border-line-faint bg-card hover:bg-hover-soft"
                      }`}
                    >
                      {/* Thumbnail Stage */}
                      <View class="h-40 w-full items-center justify-center overflow-hidden rounded-lg border border-line-faint bg-muted">
                        <If
                          when={!item().missing}
                          else={
                            <View
                              class="items-center justify-center gap-1 p-3"
                              testID={`image-studio-thumb-missing-${item().id}`}
                            >
                              <Text class="text-center text-(--text-xs) font-medium text-muted-foreground">
                                {tr("File removed from disk", "文件已从磁盘移除")}
                              </Text>
                            </View>
                          }
                        >
                          <If
                            when={!!thumbSrc()}
                            else={
                              <Text class="font-mono text-(--text-xs) text-muted-foreground">
                                {formatFormatLabel(item().mime_type)}
                              </Text>
                            }
                          >
                            <Image
                              class="h-40 w-full overflow-hidden"
                              style={{ objectFit: "cover" }}
                              src={thumbSrc()}
                              accessibilityLabel={item().prompt || tr("Generated image thumbnail", "图片缩略图")}
                              testID={`image-studio-thumb-${item().id}`}
                            />
                          </If>
                        </If>
                      </View>

                      {/* Concise Prompt & Subtle Edited Indicator */}
                      <View class="gap-1.5 px-0.5">
                        <Text class="line-clamp-2 text-(--text-sm) font-medium text-foreground">
                          {item().prompt || tr("Untitled image", "未命名图片")}
                        </Text>
                        <View class="flex-row flex-wrap items-center justify-between gap-2">
                          <View class="flex-row items-center gap-1.5">
                            <If when={isEdited()}>
                              <View class="rounded-full bg-warn-soft px-2 py-0.5">
                                <Text class="text-(--text-11) font-medium text-warn">
                                  {tr("Edited", "已改图")}
                                </Text>
                              </View>
                            </If>
                            <Text class="text-(--text-11) text-muted-foreground">
                              {item().model || formatFormatLabel(item().mime_type)}
                            </Text>
                          </View>
                          <Pressable
                            onPress={() => startEditingItem(item())}
                            disabled={!!item().missing || !!submitting()}
                            accessibilityLabel={tr("Edit this image", "编辑此图")}
                            testID={`image-studio-item-edit-${item().id}`}
                            class="rounded-(--radius-control) border border-line-soft bg-outline-bg px-2 py-0.5 hover:bg-outline-bg-hover disabled:opacity-50"
                          >
                            <Text class="text-(--text-11) font-medium text-foreground">
                              {tr("Edit", "改图")}
                            </Text>
                          </Pressable>
                        </View>
                      </View>
                    </Pressable>
                  );
                }}
              </Each>
            </View>

            {/* Selected Image Preview Stage */}
            <If when={selected()}>
              {(sel) => {
                const previewSrc = () => sel().preview_data_url || sel().thumbnail_data_url || "";
                const isEdited = () =>
                  sel().source === "image_edit" ||
                  (Array.isArray(sel().parent_ids) && sel().parent_ids!.length > 0);
                return (
                  <Card
                    class={wide() ? "w-[420px] shrink-0 gap-3.5 p-4" : "w-full gap-3.5 p-4"}
                    testID="image-studio-detail"
                  >
                    {/* Prominent Visual Preview */}
                    <View class="min-h-[220px] w-full items-center justify-center overflow-hidden rounded-xl border border-line-faint bg-muted">
                      <If
                        when={!sel().missing}
                        else={
                          <View
                            class="items-center justify-center gap-1 p-6"
                            testID="image-studio-missing-placeholder"
                          >
                            <Text class="text-center text-(--text-sm) font-medium text-foreground">
                              {tr("File removed from disk", "文件已从磁盘移除")}
                            </Text>
                            <Text class="text-center text-(--text-xs) text-muted-foreground">
                              {tr(
                                "The local file is no longer at its saved path.",
                                "该图片对应的本地文件已不存在。",
                              )}
                            </Text>
                          </View>
                        }
                      >
                        <If
                          when={!!previewSrc()}
                          else={
                            <View class="items-center justify-center p-6" testID="image-studio-preview-unavailable">
                              <Text class="font-mono text-(--text-xs) text-muted-foreground">
                                {`${formatFormatLabel(sel().mime_type)} · ${tr("Preview unavailable", "暂无图像预览")}`}
                              </Text>
                            </View>
                          }
                        >
                          <Image
                            class="w-full overflow-hidden"
                            style={{ height: 280, objectFit: "contain" }}
                            src={previewSrc()}
                            accessibilityLabel={sel().prompt || tr("Selected image preview", "选中图片大图预览")}
                            testID="image-studio-preview-image"
                          />
                        </If>
                      </If>
                    </View>

                    {/* Primary Studio Actions */}
                    <View class="flex-row flex-wrap items-center gap-2">
                      <Button
                        variant="primary"
                        class="flex-1"
                        label={tr("Edit this image", "编辑此图")}
                        disabled={!!sel().missing || !!submitting()}
                        onPress={() => startEditingItem(sel())}
                        testID="image-studio-edit-this"
                      />
                      <Button
                        variant="outlined"
                        class="flex-1"
                        label={tr("Reuse prompt", "复用提示词")}
                        disabled={!sel().prompt || !!submitting()}
                        onPress={() => reusePrompt(sel())}
                        testID="image-studio-reuse-prompt"
                      />
                    </View>

                    {/* Prompt */}
                    <If when={!!sel().prompt}>
                      <View class="gap-1">
                        <View class="flex-row items-center justify-between gap-2">
                          <Text class={LABEL}>{tr("Prompt", "提示词")}</Text>
                          <If when={isEdited()}>
                            <Text class="text-(--text-11) font-medium text-warn">{tr("Edited", "已改图")}</Text>
                          </If>
                        </View>
                        <View selectable>
                          <Text class="text-(--text-sm) text-foreground" testID="image-studio-detail-prompt">
                            {sel().prompt!}
                          </Text>
                        </View>
                      </View>
                    </If>

                    {/* Secondary / Collapsible Model-Revised Prompt (only when different) */}
                    <If when={hasDistinctRevisedPrompt()}>
                      <Collapsible
                        open={revisedOpen()}
                        reveal
                        class="gap-1.5"
                        content={
                          <View selectable class="rounded-lg border border-line-faint bg-muted p-2.5">
                            <Text class="text-(--text-xs) text-muted-foreground" testID="image-studio-detail-revised">
                              {sel().revised_prompt!}
                            </Text>
                          </View>
                        }
                      >
                        <Pressable
                          onPress={() => revisedOpen.set(!revisedOpen())}
                          accessibilityState={{ expanded: revisedOpen() }}
                          testID="image-studio-revised-toggle"
                          class="flex-row items-center justify-between gap-2 py-0.5"
                        >
                          <Text class={LABEL}>{tr("Model-revised prompt", "模型改写提示词")}</Text>
                          <Text class="font-mono text-(--text-11) text-muted-foreground">
                            {revisedOpen() ? tr("Hide", "收起") : tr("Show", "展开")}
                          </Text>
                        </Pressable>
                      </Collapsible>
                    </If>

                    {/* Clickable Parent Lineage */}
                    <If when={Array.isArray(sel().parent_ids) && sel().parent_ids!.length > 0}>
                      <If
                        when={parentItem()}
                        else={
                          <View class="flex-row items-center gap-1.5" testID="image-studio-detail-parent">
                            <Text class="text-(--text-xs) text-muted-foreground">
                              {tr("Edited from an earlier image", "改自更早的图片记录")}
                            </Text>
                          </View>
                        }
                      >
                        {(parent) => (
                          <Pressable
                            onPress={() => jumpToParent(parent())}
                            testID="image-studio-detail-parent"
                            class="flex-row items-center justify-between gap-2 rounded-lg border border-line-soft bg-outline-bg px-3 py-2 hover:bg-outline-bg-hover"
                          >
                            <View class="min-w-0 flex-1 gap-0.5">
                              <Text class={LABEL}>{tr("Edited From", "改自原图")}</Text>
                              <Text class="truncate text-(--text-xs) font-medium text-foreground">
                                {snippet(parent().prompt, 48) || tr("View parent image", "查看父级原图")}
                              </Text>
                            </View>
                            <Text class="text-(--text-xs) font-medium text-primary">
                              {tr("View →", "查看 →")}
                            </Text>
                          </Pressable>
                        )}
                      </If>
                    </If>

                    {/* Compact Metadata */}
                    <View class="gap-1 border-t border-line-soft pt-3" testID="image-studio-detail-meta">
                      <View class="flex-row flex-wrap items-center justify-between gap-2">
                        <Text class={`${MONO} text-(--text-xs) text-foreground`}>
                          {sel().model
                            ? [sel().provider, sel().model].filter(Boolean).join("/")
                            : formatFormatLabel(sel().mime_type)}
                        </Text>
                        <Text class={`${MONO} text-(--text-11) text-muted-foreground`}>
                          {[
                            formatFormatLabel(sel().mime_type),
                            sel().width && sel().height ? `${sel().width}×${sel().height}` : "",
                            formatBytes(sel().bytes),
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </Text>
                      </View>
                      <If when={!!sel().created_at}>
                        <Text class={`${MONO} text-(--text-11) text-muted-foreground`}>
                          {formatTime(sel().created_at)}
                        </Text>
                      </If>
                    </View>

                    {/* Subtle Collapsible / Copyable Local Path */}
                    <Collapsible
                      open={pathOpen()}
                      reveal
                      class="gap-1.5 border-t border-line-faint pt-2.5"
                      content={
                        <View selectable class="rounded-lg border border-line-soft bg-segment p-2">
                          <Text class={`${MONO} text-(--text-xs) text-muted-foreground`} testID="image-studio-detail-path">
                            {sel().path}
                          </Text>
                        </View>
                      }
                    >
                      <Pressable
                        onPress={() => pathOpen.set(!pathOpen())}
                        accessibilityState={{ expanded: pathOpen() }}
                        testID="image-studio-path-toggle"
                        class="flex-row items-center justify-between gap-2 py-0.5"
                      >
                        <Text class={LABEL}>{tr("File path", "本地文件路径")}</Text>
                        <Text class="font-mono text-(--text-11) text-muted-foreground">
                          {pathOpen() ? tr("Hide", "收起") : tr("Show", "展开")}
                        </Text>
                      </Pressable>
                    </Collapsible>
                  </Card>
                );
              }}
            </If>
          </View>
        </If>
      </View>
    </Scroll>
  );
}

mount(ImageStudioCanvas);
