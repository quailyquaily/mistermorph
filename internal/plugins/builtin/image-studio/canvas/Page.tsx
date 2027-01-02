import { batch, computed, host, locale, mount, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as Pressable } from "nsh/base";
import { Button, Card, Empty, Input, Tabs, theme } from "morph/ui";

interface RouteStatus {
  configured?: boolean;
  profile?: string;
  provider?: string;
  model?: string;
}

interface GalleryItem {
  id: string;
  path: string;
  mime_type: string;
  bytes: number;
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

function ImageStudioCanvas() {
  const state = signal<StudioState>({});
  const inChat = signal(false);
  const busy = signal(false);
  const error = signal("");
  const autoLoaded = signal(false);

  const filter = signal<"all" | "generate" | "edit">("all");
  const query = signal("");
  const selectedId = signal("");
  const promptDraft = signal("");

  const post = (msg: Record<string, unknown>) => host.post("canvas.message", JSON.stringify(msg));

  function refresh() {
    if (busy()) return;
    batch(() => {
      busy.set(true);
      error.set("");
    });
    post({ action: "refresh", args: {} });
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
      if (typeof msg.in_chat === "boolean") inChat.set(msg.in_chat);
      const next = (msg.state && typeof msg.state === "object" ? msg.state : {}) as StudioState;
      state.set(next);
      if (!untracked(autoLoaded) && next.status === undefined) {
        autoLoaded.set(true);
        refresh();
      }
    } else if (msg.type === "context") {
      if (typeof msg.in_chat === "boolean") inChat.set(msg.in_chat);
    } else if (msg.type === "action") {
      busy.set(false);
      if (!msg.ok && msg.error) {
        error.set(String(msg.error));
      } else if (msg.ok && msg.action && (msg.action === "generate_in_chat" || msg.action === "edit_in_chat")) {
        promptDraft.set("");
      }
    }
  });
  post({ type: "ready" });

  const items = computed<GalleryItem[]>(() => (Array.isArray(state().items) ? state().items! : []));
  const routeStatus = computed<RouteStatus>(() => state().status ?? {});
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
        String(item.path || "").toLowerCase().includes(q) ||
        String(item.model || "").toLowerCase().includes(q) ||
        String(item.id || "").toLowerCase().includes(q)
      );
    });
  });

  const selected = computed<GalleryItem | undefined>(
    () => items().find((item) => item.id === selectedId()) ?? visible()[0],
  );

  const wide = () => windowSize().width > 860;

  function submitChatTask(mode: "generate" | "edit") {
    const text = promptDraft().trim();
    if (!text || busy()) return;
    if (mode === "edit") {
      const target = selected();
      if (!target) return;
      busy.set(true);
      error.set("");
      post({ action: "edit_in_chat", args: { prompt: text, input_path: target.path } });
      return;
    }
    busy.set(true);
    error.set("");
    post({ action: "generate_in_chat", args: { prompt: text } });
  }

  return (
    <Scroll
      class="flex-1 bg-background"
      contentClass="items-center px-4 pt-4"
      contentStyle={{ paddingBottom: 32 + (theme()?.bottomInset ?? 0) }}
      testID="image-studio-page"
    >
      <View class="w-full max-w-[1120px] gap-4">
        {/* Header & Route Status */}
        <View class="flex-row flex-wrap items-center justify-between gap-3">
          <View class="min-w-0 flex-1 gap-0.5">
            <Text class="text-(--text-lg) font-semibold text-foreground">{tr("Image Studio", "图像工作室")}</Text>
            <Text class="text-(--text-xs) text-muted-foreground" testID="image-studio-route">
              {routeStatus().configured
                ? `${routeStatus().provider || "llm"} / ${routeStatus().model || ""}${
                    routeStatus().profile ? ` (${tr("profile", "配置")}: ${routeStatus().profile})` : ""
                  }`
                : tr(
                    "No image model configured — set the Image route in Settings › Models",
                    "尚未配置图像模型 — 请在 设置 › 模型路由 中指定 Image 路由",
                  )}
            </Text>
          </View>
          <View class="flex-row items-center gap-2">
            <Button
              variant="outlined"
              label={busy() ? tr("Refreshing…", "刷新中…") : tr("Refresh", "刷新")}
              disabled={busy()}
              onPress={refresh}
              testID="image-studio-refresh"
            />
            <If when={items().length > 0}>
              <Button
                variant="plain"
                label={tr("Clear List", "清空记录")}
                disabled={busy()}
                onPress={() => {
                  busy.set(true);
                  post({ action: "clear_history", args: {} });
                }}
                testID="image-studio-clear"
              />
            </If>
          </View>
        </View>

        <If when={!!error()}>
          <Card class="border-danger/40 bg-close p-3">
            <Text class="text-(--text-xs) text-danger" testID="image-studio-error">{error()}</Text>
          </Card>
        </If>

        {/* Quick Compose when open beside a chat */}
        <If when={inChat()}>
          <Card class="gap-3 p-4" testID="image-studio-composer">
            <Text class={LABEL}>{tr("Quick Studio Prompt", "在当前对话发起生成 / 改图")}</Text>
            <View class="flex-row flex-wrap items-center gap-2">
              <Input
                class="min-w-[220px] flex-1"
                value={promptDraft()}
                placeholder={tr("Describe an image to generate or an edit to apply…", "输入画面描述或针对选中图片的修改指令…")}
                readonly={busy()}
                onChange={({ value }) => promptDraft.set(value)}
                testID="image-studio-prompt"
              />
              <Button
                variant="primary"
                label={tr("Generate", "生成新图")}
                disabled={!promptDraft().trim() || busy()}
                onPress={() => submitChatTask("generate")}
                testID="image-studio-generate-btn"
              />
              <If when={!!selected()}>
                <Button
                  variant="outlined"
                  label={tr("Edit Selected", "基于选中改图")}
                  disabled={!promptDraft().trim() || busy()}
                  onPress={() => submitChatTask("edit")}
                  testID="image-studio-edit-btn"
                />
              </If>
            </View>
          </Card>
        </If>

        {/* Filter & Search Bar */}
        <View class="flex-row flex-wrap items-center gap-3">
          <Tabs
            items={[
              { id: "all", label: `${tr("All", "全部")} · ${items().length}` },
              { id: "generate", label: `${tr("Generated", "生成")} · ${generatedCount()}` },
              { id: "edit", label: `${tr("Edited", "改图")} · ${editedCount()}` },
            ]}
            value={filter()}
            onChange={(id) => filter.set(id as "all" | "generate" | "edit")}
            testID="image-studio-filter"
          />
          <Input
            class="min-w-[200px] flex-1"
            value={query()}
            placeholder={tr("Search prompt, path, or model…", "搜索提示词、文件路径或模型…")}
            onChange={({ value }) => query.set(value)}
            testID="image-studio-search"
          />
        </View>

        {/* Main Gallery + Inspector */}
        <If
          when={visible().length > 0}
          else={
            <Card class="items-center justify-center p-10">
              <Empty
                title={
                  items().length === 0
                    ? tr("No generated or edited images yet", "暂无生成或改图记录")
                    : tr("No images match your filter", "没有符合筛选条件的图片记录")
                }
                testID="image-studio-empty"
              />
            </Card>
          }
        >
          <View class={wide() ? "flex-row items-start gap-4" : "gap-4"}>
            {/* List of image records */}
            <View class="min-w-0 flex-1 gap-2.5" testID="image-studio-list">
              <Each of={visible()} key={(item) => item.id}>
                {(item) => {
                  const active = () => item().id === selected()?.id;
                  const isEdit = () => item().source === "image_edit";
                  return (
                    <Pressable
                      onPress={() => selectedId.set(item().id)}
                      testID={`image-studio-item-${item().id}`}
                      class={`gap-2 rounded-xl border p-3.5 ${
                        active() ? "border-line bg-selection" : "border-line-faint bg-card hover:bg-hover-soft"
                      }`}
                    >
                      <View class="flex-row flex-wrap items-center justify-between gap-2">
                        <View class="flex-row items-center gap-2">
                          <View
                            class={`rounded-full px-2 py-0.5 ${
                              isEdit() ? "bg-warn-soft" : "bg-primary/14"
                            }`}
                          >
                            <Text
                              class={`font-mono text-(--text-11) font-medium ${
                                isEdit() ? "text-warn" : "text-primary"
                              }`}
                            >
                              {isEdit() ? tr("EDIT", "改图") : tr("GEN", "生成")}
                            </Text>
                          </View>
                          <Text class={`${MONO} text-(--text-xs) text-muted-foreground`}>{item().id}</Text>
                        </View>
                        <Text class={`${MONO} text-(--text-11) text-muted-foreground`}>
                          {formatTime(item().created_at)}
                        </Text>
                      </View>

                      <If when={!!item().prompt}>
                        <Text class="text-(--text-sm) font-medium text-foreground">{item().prompt!}</Text>
                      </If>

                      <View class="flex-row flex-wrap items-center gap-x-3 gap-y-1">
                        <Text class={`${MONO} truncate text-(--text-xs) text-subtle`}>{item().path}</Text>
                        <Text class={`${MONO} text-(--text-11) text-muted-foreground`}>
                          {`${formatBytes(item().bytes)} · ${item().model || item().mime_type}`}
                        </Text>
                      </View>
                    </Pressable>
                  );
                }}
              </Each>
            </View>

            {/* Detail Inspector */}
            <If when={!!selected()}>
              <Card
                class="gap-3.5 p-4"
                style={wide() ? { width: 360 } : undefined}
                testID="image-studio-detail"
              >
                <View class="gap-1">
                  <Text class={LABEL}>{tr("Selected Image", "图片详情与谱系")}</Text>
                  <View selectable>
                    <Text class={`${MONO} text-(--text-sm) font-semibold text-foreground`} testID="image-studio-detail-id">
                      {selected()!.id}
                    </Text>
                  </View>
                </View>

                <View class="gap-1">
                  <Text class={LABEL}>{tr("Local Path", "保存路径")}</Text>
                  <View selectable class="rounded-lg border border-line-soft bg-segment p-2">
                    <Text class={`${MONO} text-(--text-xs) text-foreground`} testID="image-studio-detail-path">
                      {selected()!.path}
                    </Text>
                  </View>
                </View>

                <If when={Array.isArray(selected()!.parent_ids) && selected()!.parent_ids!.length > 0}>
                  <View class="gap-1">
                    <Text class={LABEL}>{tr("Edited From (Parent)", "父级原图 ID")}</Text>
                    <Text class={`${MONO} text-(--text-xs) text-foreground`} testID="image-studio-detail-parent">
                      {selected()!.parent_ids!.join(", ")}
                    </Text>
                  </View>
                </If>

                <If when={!!selected()!.prompt}>
                  <View class="gap-1">
                    <Text class={LABEL}>{tr("Prompt", "输入提示词")}</Text>
                    <View selectable>
                      <Text class="text-(--text-xs) text-foreground">{selected()!.prompt!}</Text>
                    </View>
                  </View>
                </If>

                <If when={!!selected()!.revised_prompt}>
                  <View class="gap-1">
                    <Text class={LABEL}>{tr("Model Revised Prompt", "模型改写提示词")}</Text>
                    <View selectable>
                      <Text class="text-(--text-xs) text-muted-foreground">{selected()!.revised_prompt!}</Text>
                    </View>
                  </View>
                </If>

                <View class="flex-row flex-wrap gap-4 border-t border-line-soft pt-3">
                  <View class="flex-1 gap-0.5">
                    <Text class={LABEL}>{tr("Model", "模型")}</Text>
                    <Text class={`${MONO} text-(--text-xs) text-foreground`}>
                      {selected()!.model ? `${selected()!.provider || ""}/${selected()!.model}` : "—"}
                    </Text>
                  </View>
                  <View class="flex-1 gap-0.5">
                    <Text class={LABEL}>{tr("Format & Size", "格式与大小")}</Text>
                    <Text class={`${MONO} text-(--text-xs) text-foreground`}>
                      {`${selected()!.mime_type} · ${formatBytes(selected()!.bytes)}`}
                    </Text>
                  </View>
                </View>
              </Card>
            </If>
          </View>
        </If>
      </View>
    </Scroll>
  );
}

mount(ImageStudioCanvas);
