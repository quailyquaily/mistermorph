import { computed, host, locale, mount, Scroll, signal, Text, View } from "nsh";
import { Collapsible, Slider, Switch, TextView, Toggle, ToggleGroup } from "nsh/base";
import { Button, Card, Checkbox, Empty, Input, Progress, Select, Tabs, playMedia, stopMedia, theme, token } from "morph/ui";

type Item = { id: string; title: string; done: boolean };
type Row = Record<string, any>;

const zh = locale().startsWith("zh");
const tr = (en: string, cn: string) => (zh ? cn : en);

const copy = {
  en: {
    title: "Checklist",
    all: "All",
    open: "Open",
    done: "Done",
    add: "Add",
    prompt: "Add a task…",
    clear: "Clear completed",
    empty: "No tasks yet",
    none: "Nothing completed yet",
    caughtUp: "All caught up",
    error: "Could not save changes",
  },
  zh: {
    title: "任务清单",
    all: "全部",
    open: "待办",
    done: "已完成",
    add: "添加",
    prompt: "添加一项任务…",
    clear: "清除已完成",
    empty: "还没有任务",
    none: "还没有完成的任务",
    caughtUp: "全部完成了",
    error: "保存失败",
  },
};

const PAGES = [
  { id: "tasks", label: tr("Tasks & UI", "清单与组件") },
  { id: "actions", label: tr("Actions", "动作") },
  { id: "chat", label: tr("Chat", "对话") },
  { id: "activity", label: tr("Activity", "记录") },
];

const HOOK_MODES = [
  { id: "rewrite_once", label: tr("Rewrite ×1", "改写 ×1"), hint: "#showcase-rewrite · PreToolUse updatedInput" },
  { id: "block_once", label: tr("Block ×1", "拦截 ×1"), hint: "#showcase-block · PreToolUse exit 2" },
  { id: "stop_once", label: tr("Stop ×1", "续写 ×1"), hint: "#showcase-stop · Stop exit 2" },
];

const NOTE_CATEGORIES = ["idea", "hook", "memory", "mcp", "canvas", "channel"];
const INSPECT_FOCUSES = ["workspace", "hooks", "memory", "mcp", "config", "channel"];

const SWITCH_TRACK =
  "h-[22px] w-[38px] rounded-full border border-line-soft bg-segment p-[2px] " +
  "group-hover:border-line checked:border-primary-line checked:bg-primary";
const SWITCH_THUMB =
  "size-4 rounded-full bg-card shadow-xs checked:translate-x-4 checked:bg-primary-foreground";

function shortTime(value: unknown): string {
  if (typeof value !== "string" || !value) return "";
  const match = value.match(/T(\d{2}:\d{2}:\d{2})/);
  return match ? match[1] : value;
}

function isOpenableConsoleSession(id: string): boolean {
  return id.startsWith("console:") && id !== "console:_solo" && !id.startsWith("console:_cron_");
}

function sessionKindLabel(id: string): string {
  if (id === "console:_solo") return "Solo";
  if (id.startsWith("console:_cron_")) return "Cron";
  if (id.startsWith("console:")) return "Console";
  if (id.startsWith("run:")) return "CLI";
  return "Session";
}

function statusTone(status: string): string {
  switch (status) {
    case "running":
      return "bg-selection text-primary border-line";
    case "waiting":
      return "bg-warn-soft text-warn border-line-soft";
    case "done":
      return "bg-muted text-ok border-line-faint";
    case "error":
      return "bg-close text-danger border-line-soft";
    default:
      return "bg-muted text-muted-foreground border-line-faint";
  }
}

function Pill(props: { label: string; tone?: "neutral" | "accent" | "ok" | "warn" | "danger"; mono?: boolean }) {
  const look = () => {
    switch (props.tone) {
      case "accent":
        return "bg-selection text-primary border-line";
      case "ok":
        return "bg-muted text-ok border-line-faint";
      case "warn":
        return "bg-warn-soft text-warn border-line-soft";
      case "danger":
        return "bg-close text-danger border-line-soft";
      default:
        return "bg-muted text-muted-foreground border-line-faint";
    }
  };
  return (
    <View class={`px-2 py-0.5 rounded-full border ${look()}`}>
      <Text class={`text-(--text-xs) ${props.mono ? "font-mono" : "font-medium"}`}>{props.label}</Text>
    </View>
  );
}

function Panel(props: { title: string; tag?: string; hint?: string; testID?: string; children?: import("nsh").JSX.Element }) {
  return (
    <Card class="gap-3 p-4" testID={props.testID}>
      <View class="flex-row items-center justify-between gap-2">
        <Text class="min-w-0 flex-1 font-semibold text-foreground text-(--text-base)">{props.title}</Text>
        <If when={!!props.tag}>
          <Pill label={props.tag ?? ""} mono />
        </If>
      </View>
      <If when={!!props.hint}>
        <Text class="text-(--text-xs) text-muted-foreground">{props.hint}</Text>
      </If>
      {props.children}
    </Card>
  );
}

function NativeSwitch(props: {
  label: string;
  hint?: string;
  checked: boolean;
  disabled?: boolean;
  testID?: string;
  onChange: (checked: boolean) => void;
}) {
  return (
    <Switch
      checked={props.checked}
      disabled={props.disabled}
      accessibilityLabel={props.label}
      testID={props.testID}
      onChange={({ checked }) => props.onChange(checked)}
      class="group flex-row items-center gap-3 min-h-9 disabled:opacity-50"
      trackClass={SWITCH_TRACK}
      thumbClass={SWITCH_THUMB}
    >
      <View class="min-w-0 flex-1 gap-0.5">
        <Text class="text-(--text-sm) text-foreground">{props.label}</Text>
        <If when={!!props.hint}>
          <Text class="text-(--text-xs) text-muted-foreground">{props.hint}</Text>
        </If>
      </View>
    </Switch>
  );
}

function NativeSlider(props: {
  label: string;
  valueText: string;
  value: number;
  min: number;
  max: number;
  step?: number;
  disabled?: boolean;
  testID?: string;
  onChange: (value: number) => void;
}) {
  return (
    <View class="gap-1.5">
      <View class="flex-row items-center justify-between gap-2">
        <Text class="min-w-0 flex-1 text-(--text-xs) text-muted-foreground">{props.label}</Text>
        <Text class="font-mono text-(--text-xs) text-foreground">{props.valueText}</Text>
      </View>
      <Slider
        value={props.value}
        min={props.min}
        max={props.max}
        step={props.step ?? 1}
        disabled={props.disabled}
        accessibilityLabel={props.label}
        testID={props.testID}
        onChange={({ value }) => props.onChange(Array.isArray(value) ? value[0] : value)}
        class="py-1 disabled:opacity-50"
        trackClass="h-6 justify-center"
        indicatorClass="h-1.5 rounded-full bg-muted"
        rangeClass="h-1.5 rounded-full bg-primary"
        thumbClass="size-4 rounded-full border border-primary bg-card shadow-xs"
      />
    </View>
  );
}

function ChipChoices(props: {
  label?: string;
  values: { id: string; label: string }[];
  value: string;
  disabled?: boolean;
  testID?: string;
  onChange: (id: string) => void;
}) {
  return (
    <ToggleGroup
      axis="horizontal"
      disabled={props.disabled}
      accessibilityLabel={props.label}
      testID={props.testID}
      class="flex-row flex-wrap gap-1.5"
    >
      <Each of={props.values} key={(item) => item.id}>
        {(item) => (
          <Toggle
            pressed={props.value === item().id}
            disabled={props.disabled}
            accessibilityLabel={item().label}
            onChange={() => props.onChange(item().id)}
            class={`min-h-8 px-3 py-1 rounded-(--radius-control) border items-center justify-center disabled:opacity-50 ${
              props.value === item().id
                ? "bg-primary border-primary"
                : "bg-outline-bg border-line hover:bg-outline-bg-hover"
            }`}
          >
            <Text
              class={`text-(--text-xs) font-medium ${
                props.value === item().id ? "text-primary-foreground" : "text-foreground"
              }`}
            >
              {item().label}
            </Text>
          </Toggle>
        )}
      </Each>
    </ToggleGroup>
  );
}

function KeyValues(props: { rows: [string, string][] }) {
  return (
    <View class="gap-1.5">
      <Each of={props.rows} key={(pair) => pair[0]}>
        {(pair, index) => (
          <View class={`flex-row items-start justify-between gap-3 ${index() ? "border-t border-line-faint pt-1.5" : ""}`}>
            <Text class="font-mono text-(--text-xs) text-muted-foreground">{pair()[0]}</Text>
            <Text class="min-w-0 flex-1 text-right font-mono text-(--text-xs) text-foreground">{pair()[1]}</Text>
          </View>
        )}
      </Each>
    </View>
  );
}

function StatGrid(props: { items: { label: string; value: string | number }[] }) {
  return (
    <View class="flex-row flex-wrap gap-2">
      <Each of={props.items} key={(item) => item.label}>
        {(item) => (
          <View class="min-w-[96px] flex-1 rounded-(--radius-control) border border-line-faint bg-muted px-3 py-2 gap-0.5">
            <Text class="font-mono text-(--text-base) font-semibold text-foreground">{String(item().value)}</Text>
            <Text class="text-(--text-xs) text-muted-foreground">{item().label}</Text>
          </View>
        )}
      </Each>
    </View>
  );
}

function chime(): Blob {
  const sampleRate = 22050;
  const duration = 0.45;
  const samples = Math.floor(sampleRate * duration);
  const buf = new ArrayBuffer(44 + samples * 2);
  const view = new DataView(buf);
  const writeStr = (off: number, s: string) => {
    for (let i = 0; i < s.length; i++) view.setUint8(off + i, s.charCodeAt(i));
  };
  writeStr(0, "RIFF");
  view.setUint32(4, 36 + samples * 2, true);
  writeStr(8, "WAVEfmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, sampleRate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  writeStr(36, "data");
  view.setUint32(40, samples * 2, true);
  for (let i = 0; i < samples; i++) {
    const t = i / sampleRate;
    const freq = t < 0.2 ? 523.25 : 659.25;
    const env = Math.exp(-4.5 * t);
    const val = Math.max(-1, Math.min(1, Math.sin(2 * Math.PI * freq * t) * env * 0.45));
    view.setInt16(44 + i * 2, val * 32767, true);
  }
  return new Blob([buf], { type: "audio/wav" });
}

function Showcase() {
  const labels = zh ? copy.zh : copy.en;
  const state = signal<Row>({});
  const page = signal("tasks");
  const chat = signal(false);
  const canOpen = signal(false);
  const workspace = signal<Row | null>(null);
  const workspaceErr = signal("");
  const origins = signal<string[]>([]);
  const mediaURL = signal("");
  const sessions = signal<string[]>([]);
  const statuses = signal<Record<string, string>>({});
  const voice = signal<Row>({});
  const transcript = signal("");
  const speech = signal(tr("Showcase native Canvas voice bridge ready.", "Showcase 原生画布语音桥接已就绪。"));

  const items = signal<Item[]>([]);
  const filter = signal("all");
  const taskQuery = signal("");
  const draft = signal("");
  const uiKitOpen = signal(true);
  const compactTasks = signal(false);
  const previewScale = signal(60);
  const previewTabStyle = signal<"line" | "segmented">("line");

  const category = signal("idea");
  const note = signal("");
  const focus = signal("workspace");
  const question = signal("");
  const notification = signal(tr("Ping from detached Showcase notify worker!", "来自 Showcase 后台延迟通知的唤醒消息！"));
  const target = signal("");
  const delaySec = signal(3);
  const keepNotes = signal(true);
  const clearReason = signal("Showcase reset");
  const ingestsOpen = signal(false);

  const pending = signal("");
  const feedback = signal("");
  const error = signal("");

  const post = (message: Row) => host.post("canvas.message", JSON.stringify(message));

  function saveUIState(nextTab = page(), nextCompact = compactTasks(), nextKit = uiKitOpen()) {
    post({ type: "ui_state", value: { tab: nextTab, compact: nextCompact, kit: nextKit } });
  }

  function watch(keys: string[]) {
    const next = [...new Set(keys.filter(Boolean))].slice(0, 32);
    if (JSON.stringify(next) === JSON.stringify(sessions())) return;
    sessions.set(next);
    post({ type: "watch", sessions: next });
  }

  function play(kind: "audio" | "video", source: string | Blob) {
    error.set("");
    feedback.set("");
    void playMedia(kind, source).catch((e) => error.set(String(e)));
  }

  const completed = computed(() => items().filter((item) => item.done).length);
  const openCount = computed(() => items().length - completed());
  const visible = computed(() => {
    const q = taskQuery().trim().toLowerCase();
    return items().filter(
      (item) =>
        (filter() === "all" || item.done === (filter() === "done")) &&
        (!q || item.title.toLowerCase().includes(q)),
    );
  });
  const consoleSessions = computed(() => sessions().filter(isOpenableConsoleSession));

  const appearanceSummary = computed(() => {
    const current = theme();
    if (!current) return tr("Theme pending", "主题同步中");
    return `${current.id} · ${current.scheme} · L${current.fontLevel}`;
  });

  const paletteTokens = computed(() =>
    (["primary", "ok", "warn", "danger", "card", "muted"] as const).map((name) => {
      const raw = token(name);
      const color = typeof raw === "string" && raw ? raw : "";
      return { name, color, value: color || "—" };
    }),
  );

  const workspaceRows = computed((): [string, string][] => {
    const ws = workspace();
    if (!ws) return [];
    const rows: [string, string][] = [
      ["name", String(ws.name ?? "—")],
      ["source", String(ws.source ?? "—")],
      ["dir", String(ws.dir ?? "—")],
    ];
    if (ws.git && typeof ws.git === "object") {
      rows.push(["git.repo", [ws.git.host, ws.git.repo].filter(Boolean).join("/") || "—"]);
      rows.push(["git.branch", String(ws.git.branch || "(detached)")]);
    }
    return rows;
  });

  const totalStats = computed(() => {
    const t = state().totals ?? {};
    return [
      { label: tr("Sessions", "会话"), value: t.sessions ?? 0 },
      { label: tr("Prompts", "提问"), value: t.prompts ?? 0 },
      { label: tr("Tools", "工具"), value: t.tool_calls ?? 0 },
      { label: tr("Rewrites", "改写"), value: t.rewrites ?? 0 },
      { label: tr("Blocks", "拦截"), value: t.blocks ?? 0 },
      { label: tr("Stops", "续写"), value: t.stops ?? 0 },
      { label: tr("Turns", "轮次"), value: t.turns ?? 0 },
      { label: tr("Actions", "动作"), value: t.actions ?? 0 },
    ];
  });

  const memoryStats = computed(() => {
    const m = state().memory ?? {};
    return [
      { label: tr("Memories", "记忆"), value: m.total_items ?? 0 },
      { label: tr("Scopes", "作用域"), value: m.scope_count ?? 0 },
      { label: tr("Searches", "检索"), value: m.searches ?? 0 },
      { label: tr("Saves", "保存"), value: m.adds ?? 0 },
      { label: tr("Forgets", "遗忘"), value: m.forgets ?? 0 },
      { label: tr("Ingests", "摄取"), value: m.ingests ?? 0 },
    ];
  });

  const configRows = computed((): [string, string][] => {
    const cfg = state().config_view ?? {};
    return [
      ["badge_label", String(cfg.badge_label ?? "SHOWCASE")],
      ["memory", `recall=${Boolean(cfg.recall)}, capture=${Boolean(cfg.capture)}, top_k=${cfg.top_k ?? 5}`],
      ["inject_context", String(Boolean(cfg.inject_context))],
      ["verbosity", String(cfg.verbosity ?? "compact")],
      ["max_events", String(cfg.max_events ?? 30)],
      ["scratch_dir", String(cfg.scratch_dir ?? "~/showcase-scratch")],
      ["media_origin", String(cfg.media_origin || tr("(empty)", "（未设置）"))],
      ["api_secret", cfg.secret_configured ? tr("configured (redacted)", "已配置（已脱敏）") : tr("not set", "未配置")],
    ];
  });

  host.on("canvas.message", (raw) => {
    if (typeof raw !== "string") return;
    let msg: Row;
    try {
      msg = JSON.parse(raw);
    } catch {
      return;
    }
    switch (msg.type) {
      case "init": {
        origins.set(Array.isArray(msg.media_origins) ? msg.media_origins : []);
        chat.set(!!msg.chat);
        canOpen.set(!!msg.can_open_session);
        if (msg.context_error) {
          workspace.set(null);
          workspaceErr.set(String(msg.context_error.error || msg.context_error.code || "workspace_unavailable"));
        } else {
          workspace.set(msg.context?.workspace ?? null);
          workspaceErr.set("");
        }
        voice.set(msg.voice ?? {});
        const ui = msg.ui_state;
        if (ui && typeof ui === "object") {
          const saved = ui.tab;
          if (PAGES.some((p) => p.id === saved)) page.set(saved);
          else if (["workspace", "voice"].includes(saved)) page.set("chat");
          else if (["hooks", "memory", "channel"].includes(saved)) page.set("activity");
          if (typeof ui.compact === "boolean") compactTasks.set(ui.compact);
          if (typeof ui.kit === "boolean") uiKitOpen.set(ui.kit);
        }
        const next = msg.state ?? {};
        state.set(next);
        items.set(Array.isArray(next.items) ? next.items : []);
        watch([...(next.sessions ?? []), ...sessions()]);
        break;
      }
      case "state": {
        const next = msg.state ?? {};
        state.set(next);
        items.set(Array.isArray(next.items) ? next.items : []);
        watch([...(next.sessions ?? []), ...sessions()]);
        break;
      }
      case "sessions":
        statuses.set(msg.sessions ?? {});
        break;
      case "context_changed":
        workspace.set(msg.context?.workspace ?? null);
        workspaceErr.set("");
        break;
      case "context_error":
        workspace.set(null);
        workspaceErr.set(String(msg.error || msg.code || "workspace_unavailable"));
        break;
      case "voice":
        voice.set({ ...voice(), ...msg });
        if (msg.user_text || msg.agent_text || msg.empty) {
          const lines: string[] = [];
          if (msg.turn) lines.push(`#${msg.turn}${msg.task_id ? ` (${msg.task_id})` : ""}`);
          if (msg.empty) lines.push(tr("(empty speech)", "（未检测到语音内容）"));
          if (msg.user_text) lines.push(`${tr("You", "你")}: ${msg.user_text}`);
          if (msg.agent_text) lines.push(`${tr("Agent", "助手")}: ${msg.agent_text}`);
          transcript.set(lines.join("\n"));
        }
        break;
      case "media_error":
      case "voice_error":
        error.set(String(msg.error || msg.code || labels.error));
        break;
      case "action":
        pending.set("");
        if (!msg.ok) {
          if (msg.code !== "cancelled") {
            error.set(`[${msg.action}] ${msg.error || msg.code || labels.error}`);
          }
          break;
        }
        if (msg.session) watch([msg.session, ...sessions()]);
        if (msg.action === "add") {
          draft.set("");
          if (filter() === "done") filter.set("all");
        }
        if (msg.action === "record_note") note.set("");
        if (msg.action === "ask_inspector") question.set("");
        if (page() !== "tasks") {
          feedback.set(msg.task_id ? `${msg.action} · ${tr("queued", "已排队")} (${msg.task_id})` : `${msg.action} · ✓`);
        }
        break;
    }
  });
  post({ type: "ready" });

  function switchPage(id: string) {
    page.set(id);
    feedback.set("");
    error.set("");
    saveUIState(id, compactTasks(), uiKitOpen());
  }

  function act(action: string, args: Record<string, unknown>) {
    if (pending()) return;
    error.set("");
    feedback.set("");
    pending.set(action);
    post({ action, args });
  }

  function syncAll() {
    post({ type: "refresh" });
    act("sync_state", {});
  }

  function add() {
    const title = draft().trim();
    if (title) act("add", { title });
  }

  function saveNote() {
    const title = note().trim();
    if (title) act("record_note", { title, category: category() });
  }

  function askInspector() {
    if (!chat() || pending()) return;
    act("ask_inspector", { focus: focus(), note: question().trim() });
  }

  function fireNotify() {
    const msg = notification().trim();
    if (!msg || pending()) return;
    const args: Record<string, unknown> = { message: msg, delay_seconds: delaySec() };
    if (target().trim()) args.session = target().trim();
    act("fire_notify", args);
  }

  function speakLine() {
    const text = speech().trim();
    if (!chat() || !voice().can_speak || !text) return;
    post({ type: "voice_speak", text });
  }

  const filterTabs = computed(() => [
    { id: "all", label: labels.all, count: items().length },
    { id: "open", label: labels.open, count: openCount() },
    { id: "done", label: labels.done, count: completed() },
  ]);

  const armed = () => String(state().armed_mode || "none");
  const voiceState = () => String(voice().state || "idle");

  return (
    <Scroll class="flex-1 bg-background" contentClass="items-center p-4" testID="showcase">
      <View selectable class="w-full max-w-[680px] gap-4 py-2">
        {/* Top bar: plugin badge, chat/standalone mode, live theme summary, and Sync */}
        <View class="flex-row flex-wrap items-center justify-between gap-2">
          <View class="min-w-0 flex-1 flex-row flex-wrap items-center gap-1.5">
            <Pill label={String(state().badge_label || "SHOWCASE")} tone="accent" mono />
            <Pill label={chat() ? tr("Chat", "对话侧栏") : tr("Standalone", "独立页面")} tone={chat() ? "ok" : "neutral"} />
            <Pill label={appearanceSummary()} mono />
          </View>
          <Button
            label={pending() === "sync_state" ? tr("Syncing…", "同步中…") : tr("Sync", "同步")}
            variant="outlined"
            disabled={!!pending()}
            testID="showcase-sync"
            onPress={syncAll}
          />
        </View>

        <Tabs items={PAGES} value={page()} onChange={switchPage} testID="showcase-pages" />

        <If when={!!error() || !!feedback()}>
          <View
            role="alert"
            class={`flex-row items-center justify-between gap-2 rounded-(--radius-control) border px-3 py-2 ${
              error() ? "border-line-soft bg-close" : "border-line-faint bg-card"
            }`}
          >
            <Text class={`min-w-0 flex-1 text-(--text-xs) ${error() ? "text-danger" : "text-muted-foreground"}`}>
              {error() || feedback()}
            </Text>
            <Button
              variant="plain"
              label={tr("Dismiss", "关闭")}
              class="min-h-7 px-2 py-0.5"
              onPress={() => {
                error.set("");
                feedback.set("");
              }}
            />
          </View>
        </If>

        {/* TAB 1: TASKS & UI KIT (morph/ui + nsh/base) */}
        <If when={page() === "tasks"}>
          <Card class="gap-3 p-4">
            <View class="flex-row items-center justify-between gap-2">
              <Text class="min-w-0 flex-1 text-(--text-lg) font-semibold text-foreground">{labels.title}</Text>
              <Text class="font-mono text-(--text-sm) text-muted-foreground">
                {completed()} / {items().length}
              </Text>
            </View>
            <Progress value={completed() / Math.max(1, items().length)} />
            <View class="flex-row items-center gap-2">
              <Input
                class="flex-1 min-w-0"
                value={draft()}
                placeholder={labels.prompt}
                maxLength={120}
                testID="showcase-title"
                readonly={pending() === "add"}
                onChange={({ value }) => draft.set(value)}
                onSubmit={add}
                submitBehavior="submit"
              />
              <Button
                label={labels.add}
                disabled={!draft().trim() || !!pending()}
                onPress={add}
                testID="showcase-add"
              />
            </View>
            <View class="flex-row flex-wrap items-center justify-between gap-2">
              <Tabs
                variant={previewTabStyle()}
                items={filterTabs()}
                value={filter()}
                onChange={(id) => filter.set(id)}
                testID="showcase-filter"
              />
              <Input
                type="search"
                size="sm"
                class="min-w-[180px] flex-1"
                value={taskQuery()}
                placeholder={tr("Filter tasks…", "筛选任务…")}
                onChange={({ value }) => taskQuery.set(value)}
                testID="showcase-task-search"
              />
            </View>
            <View class="rounded-(--radius-control) border border-line-faint overflow-hidden">
              <Each of={visible()} key={(row) => row.id}>
                {(row, index) => (
                  <Checkbox
                    class={`${compactTasks() ? "px-3 py-2" : "p-3.5"} ${index() ? "border-t border-line-soft" : ""}`}
                    label={row().title}
                    checked={row().done}
                    disabled={!!pending()}
                    testID={`showcase-task-${row().id}`}
                    onChange={(done) => act("set_done", { id: row().id, done })}
                  />
                )}
              </Each>
              <If when={!visible().length}>
                <Empty title={!items().length ? labels.empty : filter() === "open" ? labels.caughtUp : labels.none} />
              </If>
            </View>
            <If when={completed() > 0}>
              <Button
                class="self-end"
                variant="plain"
                label={labels.clear}
                disabled={!!pending()}
                onPress={() => act("clear_done", {})}
                testID="showcase-clear"
              />
            </If>
          </Card>

          {/* Native (nsh/base) + Morph (morph/ui) UI Kit Showcase */}
          <Card class="p-4">
            <Collapsible
              open={uiKitOpen()}
              reveal
              class="gap-3"
              content={
                <View class="gap-3 border-t border-line-faint pt-3" testID="showcase-uikit-body">
                  <Text class="text-(--text-xs) text-muted-foreground">
                    {tr(
                      "Combines themed morph/ui controls (Card, Tabs, Select, Input, Button, Checkbox, Progress, theme, token) with native nsh/base primitives (Switch, Slider, ToggleGroup, Collapsible, TextView).",
                      "同时展示 morph/ui 主题组件（Card、Tabs、Select、Input、Button、Checkbox、Progress、theme、token）与 nsh/base 原生组件（Switch、Slider、ToggleGroup、Collapsible、TextView）。",
                    )}
                  </Text>

                  <Select
                    size="sm"
                    label={tr("Checklist filter Tabs style (morph/ui Select)", "清单筛选标签样式（morph/ui Select）")}
                    items={[
                      { value: "line", label: tr("Line (SagRule dipping hairline)", "下沉细线（默认 line）") },
                      { value: "segmented", label: tr("Segmented (muted capsule)", "分段胶囊（segmented）") },
                    ]}
                    value={previewTabStyle()}
                    onChange={(next) => previewTabStyle.set(next === "segmented" ? "segmented" : "line")}
                    testID="showcase-tab-style"
                  />

                  <NativeSwitch
                    label={tr("Compact task rows (nsh/base Switch)", "紧凑任务行距（nsh/base Switch）")}
                    hint={tr("Persists locally via Canvas ui_state", "通过 Canvas ui_state 保存在当前设备")}
                    checked={compactTasks()}
                    testID="showcase-compact-switch"
                    onChange={(next) => {
                      compactTasks.set(next);
                      saveUIState(page(), next, uiKitOpen());
                    }}
                  />

                  <NativeSlider
                    label={tr("Interactive preview gauge (nsh/base Slider)", "交互式滑杆预览（nsh/base Slider）")}
                    valueText={`${previewScale()}%`}
                    value={previewScale()}
                    min={0}
                    max={100}
                    step={5}
                    testID="showcase-preview-slider"
                    onChange={(v) => previewScale.set(v)}
                  />
                  <Progress value={previewScale() / 100} />

                  <View class="gap-1.5">
                    <Text class="text-(--text-xs) font-mono text-muted-foreground">
                      {tr("Live morph/ui theme() & token() palette", "实时 morph/ui theme() 与 token() 调色板")} ·{" "}
                      {`text-sm=${String(token("text-sm") ?? "14px")}`}
                    </Text>
                    <View class="flex-row flex-wrap gap-2">
                      <Each of={paletteTokens()} key={(entry) => entry.name}>
                        {(entry) => (
                          <View class="flex-row items-center gap-1.5 rounded-(--radius-control) border border-line-faint bg-muted px-2.5 py-1">
                            <View
                              class="size-3 rounded-full border border-line"
                              style={entry().color ? { backgroundColor: entry().color } : undefined}
                            />
                            <Text class="font-mono text-(--text-xs) text-foreground">
                              {entry().name}: {entry().value}
                            </Text>
                          </View>
                        )}
                      </Each>
                    </View>
                  </View>
                </View>
              }
            >
              <View
                role="button"
                accessibilityState={{ expanded: uiKitOpen() }}
                testID="showcase-uikit-toggle"
                class="flex-row items-center justify-between gap-2"
                onPress={() => {
                  const next = !uiKitOpen();
                  uiKitOpen.set(next);
                  saveUIState(page(), compactTasks(), next);
                }}
              >
                <View class="min-w-0 flex-1 flex-row items-center gap-2">
                  <Text class="font-semibold text-foreground text-(--text-base)">
                    {tr("Native & Morph UI Kit", "Native 与 Morph 组件库")}
                  </Text>
                  <Pill label="morph/ui + nsh/base" mono />
                </View>
                <Text class="font-mono text-(--text-xs) text-muted-foreground">
                  {uiKitOpen() ? tr("Hide", "收起") : tr("Show", "展开")}
                </Text>
              </View>
            </Collapsible>
          </Card>
        </If>

        {/* TAB 2: ACTIONS (Hooks, Notes, Async Notify) */}
        <If when={page() === "actions"}>
          <Panel
            title={tr("One-Shot Hook Arming", "单次钩子触发器")}
            tag="arm_demo"
            hint={tr(
              "Arms the next chat turn or bash tool call without needing markers (#showcase-rewrite, #showcase-block, #showcase-stop).",
              "为下一轮对话或 bash 工具调用预设单次钩子演示，也可直接在消息中附带 #showcase-rewrite / #showcase-block / #showcase-stop。",
            )}
          >
            <View class="flex-row items-center justify-between gap-2">
              <Text class="text-(--text-xs) text-muted-foreground">{tr("Armed mode", "当前武装模式")}</Text>
              <Pill label={armed()} tone={armed() === "none" ? "neutral" : "warn"} mono />
            </View>
            <View class="flex-row flex-wrap gap-2">
              <Each of={HOOK_MODES} key={(item) => item.id}>
                {(item) => (
                  <Button
                    label={item().label}
                    variant={armed() === item().id ? "primary" : "outlined"}
                    disabled={!!pending()}
                    testID={`showcase-arm-${item().id}`}
                    onPress={() => act("arm_demo", { mode: armed() === item().id ? "clear" : item().id })}
                  />
                )}
              </Each>
              <Button
                label={tr("Disarm", "解除")}
                variant="plain"
                disabled={armed() === "none" || !!pending()}
                testID="showcase-arm-clear"
                onPress={() => act("arm_demo", { mode: "clear" })}
              />
            </View>
            <If when={armed() !== "none"}>
              <Text class="font-mono text-(--text-xs) text-warn">
                {HOOK_MODES.find((m) => m.id === armed())?.hint ?? armed()}
              </Text>
            </If>
          </Panel>

          <Panel
            title={tr("Command Action & JSON Schema", "命令动作与参数校验")}
            tag="record_note"
            hint={tr(
              "Runs synchronously via bash without an LLM turn; Schema rejects malformed payloads before execution.",
              "通过 bash 同步执行且不消耗模型轮次；JSON Schema 会在执行前拦截非法参数。",
            )}
          >
            <Select
              size="sm"
              label={tr("Note category", "笔记分类")}
              items={NOTE_CATEGORIES.map((id) => ({ value: id, label: id }))}
              value={category()}
              disabled={!!pending()}
              onChange={(id) => category.set(id)}
              testID="showcase-note-category"
            />
            <View class="flex-row items-center gap-2">
              <Input
                class="flex-1 min-w-0"
                placeholder={tr("Write a note…", "输入一条笔记…")}
                value={note()}
                maxLength={200}
                readonly={pending() === "record_note"}
                onChange={({ value }) => note.set(value)}
                onSubmit={saveNote}
                submitBehavior="submit"
              />
              <Button
                label={tr("Save", "保存")}
                disabled={!note().trim() || !!pending()}
                onPress={saveNote}
              />
            </View>
            <Button
              class="self-start"
              variant="outlined"
              label={tr("Send invalid {} payload (test Schema)", "发送非法空参数 {}（测试 Schema 校验）")}
              disabled={!!pending()}
              onPress={() => act("record_note", {})}
            />
            <View class="gap-2">
              <Each of={Array.isArray(state().notes) ? state().notes : []}>
                {(row, index) => (
                  <View class={`gap-1 ${index() ? "border-t border-line-soft pt-2" : ""}`}>
                    <View class="flex-row items-center justify-between gap-2">
                      <Pill label={String(row().category || "note")} mono />
                      <Text class="font-mono text-(--text-xs) text-muted-foreground">{shortTime(row().ts)}</Text>
                    </View>
                    <Text class="text-(--text-sm) text-foreground">{String(row().title || "")}</Text>
                  </View>
                )}
              </Each>
              <If when={!state().notes?.length}>
                <Empty title={tr("No notes recorded", "暂无笔记")} />
              </If>
            </View>
          </Panel>

          <Panel
            title={tr("Detached Async Wakeup", "后台延迟异步唤醒")}
            tag="plugins notify"
            hint={tr(
              "Spawns a detached worker that sleeps and wakes a Console conversation via morph plugins notify.",
              "启动独立后台进程等待指定秒数后，通过 morph plugins notify 唤醒目标 Console 会话。",
            )}
          >
            <NativeSlider
              label={tr("Wakeup delay", "延迟唤醒时间")}
              valueText={`${delaySec()}s`}
              value={delaySec()}
              min={1}
              max={30}
              step={1}
              disabled={!!pending()}
              testID="showcase-notify-delay"
              onChange={(v) => delaySec.set(v)}
            />
            <If when={consoleSessions().length > 0}>
              <ChipChoices
                label={tr("Target Console session", "目标 Console 会话")}
                values={[
                  { id: "", label: tr("Latest Console chat", "最近活跃对话") },
                  ...consoleSessions().slice(0, 4).map((id) => ({ id, label: id.replace(/^console:/, "").slice(0, 12) })),
                ]}
                value={target()}
                disabled={!!pending()}
                onChange={(id) => target.set(id)}
              />
            </If>
            <Input
              value={target()}
              maxLength={160}
              placeholder={tr("Target console:<topic_id> (blank = latest recorded)", "目标 console:<topic_id>（留空则唤醒最近记录会话）")}
              onChange={({ value }) => target.set(value)}
            />
            <View class="flex-row items-center gap-2">
              <Input
                class="flex-1 min-w-0"
                value={notification()}
                maxLength={240}
                placeholder={tr("Wakeup message…", "唤醒通知内容…")}
                onChange={({ value }) => notification.set(value)}
                onSubmit={fireNotify}
                submitBehavior="submit"
              />
              <Button
                label={tr("Schedule", "发送")}
                disabled={!notification().trim() || !!pending()}
                onPress={fireNotify}
              />
            </View>
            <If when={!!state().last_notify}>
              <View class="rounded-(--radius-control) border border-line-faint bg-muted px-3 py-2">
                <Text class="font-mono text-(--text-xs) text-muted-foreground">{String(state().last_notify)}</Text>
              </View>
            </If>
          </Panel>
        </If>

        {/* TAB 3: CHAT (Workspace, Sessions, Voice, Media) */}
        <If when={page() === "chat"}>
          <If when={!chat()}>
            <Card class="border-line-soft bg-warn-soft p-3">
              <Text class="text-(--text-xs) text-warn">
                {tr(
                  "Opened standalone. Open Plugin Showcase beside a Console chat (+ › Plugins or $showcase:tour) to enable live workspace tracking, Ask Inspector, and Voice turns.",
                  "当前为独立页面模式。在对话侧栏打开 Plugin Showcase（输入框 + › Plugins 或发送 $showcase:tour）即可启用实时工作区上下文、Ask Inspector 与语音对话。",
                )}
              </Text>
            </Card>
          </If>

          <Panel
            title={tr("Workspace & Task Action", "工作区与对话任务动作")}
            tag="workspace · ask_inspector"
            hint={tr(
              "Reads live conversation workspace + Git remote metadata, and queues an agent inspection turn.",
              "实时读取当前对话绑定的工作区与 Git 分支信息，并可在相邻对话中派发检查任务。",
            )}
          >
            <If
              when={!!workspaceErr()}
              else={
                <If
                  when={workspaceRows().length > 0}
                  else={
                    <Text class="text-(--text-xs) text-muted-foreground">
                      {chat()
                        ? tr("No workspace attached to this conversation.", "当前对话未绑定工作区目录。")
                        : tr("No adjacent conversation workspace in standalone view.", "独立视图下无相邻对话工作区。")}
                    </Text>
                  }
                >
                  <KeyValues rows={workspaceRows()} />
                </If>
              }
            >
              <Text class="text-(--text-xs) text-danger">{workspaceErr()}</Text>
            </If>

            <ChipChoices
              label={tr("Inspection focus", "检查重点")}
              values={INSPECT_FOCUSES.map((id) => ({ id, label: id }))}
              value={focus()}
              disabled={!chat() || !!pending()}
              onChange={(id) => focus.set(id)}
            />
            <View class="flex-row items-center gap-2">
              <Input
                class="flex-1 min-w-0"
                value={question()}
                placeholder={tr("Optional focus question…", "可选补充问题…")}
                maxLength={240}
                readonly={!chat() || pending() === "ask_inspector"}
                onChange={({ value }) => question.set(value)}
                onSubmit={askInspector}
                submitBehavior="submit"
              />
              <Button
                disabled={!chat() || !!pending()}
                label={tr("Ask Inspector", "请求检查")}
                onPress={askInspector}
              />
            </View>
            <If when={!!state().inspector_report}>
              <View class="rounded-(--radius-control) border border-line-faint bg-muted px-3 py-2">
                <TextView selectable markdown={String(state().inspector_report || "")} />
              </View>
            </If>
          </Panel>

          <Panel
            title={tr("Watched Sessions", "实时会话监听")}
            tag="watch · open_session"
            hint={tr(
              "Subscribes to live running/waiting/done states; console:<topic> conversations can be opened directly.",
              "订阅会话的 running / waiting / done 实时状态；console:<topic> 会话可直接跳转打开。",
            )}
          >
            <View class="gap-2">
              <Each of={sessions()} key={(id) => id}>
                {(id, index) => {
                  const status = () => statuses()[id()] ?? "idle";
                  const openable = () => canOpen() && isOpenableConsoleSession(id());
                  return (
                    <View class={`gap-1.5 ${index() ? "border-t border-line-soft pt-2" : ""}`}>
                      <View class="flex-row items-center justify-between gap-2">
                        <View class="min-w-0 flex-1 flex-row items-center gap-1.5">
                          <Pill label={sessionKindLabel(id())} />
                          <Text class="min-w-0 flex-1 font-mono text-(--text-xs) text-foreground">{id()}</Text>
                        </View>
                        <View class={`px-2 py-0.5 rounded-full border ${statusTone(status())}`}>
                          <Text class="font-mono text-(--text-xs)">{status()}</Text>
                        </View>
                      </View>
                      <If when={isOpenableConsoleSession(id())}>
                        <View class="flex-row flex-wrap gap-2">
                          <Button
                            label={tr("Open chat", "打开对话")}
                            variant="outlined"
                            class="min-h-8 px-3 py-1"
                            disabled={!openable()}
                            onPress={() => post({ type: "open_session", session: id() })}
                          />
                          <Button
                            label={tr("Notify…", "延迟通知…")}
                            variant="plain"
                            class="min-h-8 px-3 py-1"
                            onPress={() => {
                              target.set(id());
                              switchPage("actions");
                            }}
                          />
                        </View>
                      </If>
                    </View>
                  );
                }}
              </Each>
              <If when={!sessions().length}>
                <Empty title={tr("No sessions recorded yet", "暂无已记录会话")} />
              </If>
            </View>
          </Panel>

          <Panel
            title={tr("Voice Bridge", "语音桥接")}
            tag="voice"
            hint={tr(
              "Host-proxied microphone metering, pitch estimation, transcription, and speech playback.",
              "由宿主代理麦克风电平、基频检测、语音识别与语音朗读，密钥与原始音频不进入插件。",
            )}
          >
            <View class="flex-row flex-wrap items-center justify-between gap-2">
              <View class="flex-row items-center gap-1.5">
                <Pill label={voiceState()} tone={voiceState() === "idle" ? "neutral" : "accent"} mono />
                <If when={!!voice().meter && voiceState() === "recording"}>
                  <Pill label={tr("meter only", "仅测电平")} mono />
                </If>
              </View>
              <Text class="font-mono text-(--text-xs) text-muted-foreground">
                {`${Math.round((Number(voice().level) || 0) * 100)}% · ${
                  voice().pitch && Number(voice().pitch) > 0 ? `${Number(voice().pitch).toFixed(1)} Hz` : "— Hz"
                }`}
              </Text>
            </View>
            <Progress value={Number(voice().level) || 0} />
            <View class="flex-row flex-wrap gap-2">
              <Button
                label={tr("Meter", "测电平")}
                variant="outlined"
                disabled={!chat() || !voice().can_meter || voiceState() !== "idle"}
                onPress={() => post({ type: "voice_start", meter: true })}
              />
              <Button
                label={tr("Record", "录音提问")}
                disabled={!chat() || !voice().can_record || voiceState() !== "idle"}
                onPress={() => post({ type: "voice_start" })}
              />
              <If
                when={voiceState() === "recording" && !!voice().meter}
                else={
                  <Button
                    label={tr("Stop & send", "停止并发送")}
                    disabled={!chat() || voiceState() !== "recording"}
                    onPress={() => post({ type: "voice_stop", send: true })}
                  />
                }
              >
                <Button
                  label={tr("Stop meter", "停止测电平")}
                  variant="outlined"
                  onPress={() => post({ type: "voice_stop", send: false })}
                />
              </If>
              <Button
                label={tr("Cancel", "取消")}
                variant="plain"
                disabled={!chat() || (voiceState() !== "recording" && voiceState() !== "transcribing")}
                onPress={() => post({ type: "voice_cancel" })}
              />
            </View>
            <If when={!!transcript()}>
              <View class="rounded-(--radius-control) border border-line-faint bg-muted px-3 py-2">
                <Text class="text-(--text-xs) text-foreground">{transcript()}</Text>
              </View>
            </If>
            <View class="flex-row items-center gap-2">
              <Input
                class="flex-1 min-w-0"
                value={speech()}
                maxLength={600}
                placeholder={tr("Text to speak via host TTS…", "输入通过宿主朗读的文本…")}
                readonly={!chat() || !voice().can_speak}
                onChange={({ value }) => speech.set(value)}
                onSubmit={speakLine}
                submitBehavior="submit"
              />
              <Button
                label={tr("Speak", "朗读")}
                disabled={!chat() || !voice().can_speak || !speech().trim()}
                onPress={speakLine}
              />
              <Button
                label={tr("Silence", "静音")}
                variant="plain"
                disabled={!chat() || !voice().can_speak || voiceState() !== "speaking"}
                onPress={() => post({ type: "voice_shush" })}
              />
            </View>
          </Panel>

          <Panel
            title={tr("Host Media Player", "宿主媒体播放器")}
            tag="playMedia · canvas.media"
            hint={tr(
              "Plays synthesized WAV Blobs or streams audio/video from approved canvas.media origins.",
              "播放本地合成 WAV 音频或来自 canvas.media 白名单源的音视频流。",
            )}
          >
            <If when={origins().length > 0}>
              <View class="flex-row flex-wrap items-center gap-1.5">
                <Text class="text-(--text-xs) text-muted-foreground">{tr("Allowed origins:", "允许源：")}</Text>
                <Each of={origins()} key={(origin) => origin}>
                  {(origin) => <Pill label={origin()} mono />}
                </Each>
              </View>
            </If>
            <Input
              value={mediaURL()}
              placeholder={tr("https://… approved audio or video URL", "输入白名单源的音频或视频 URL")}
              onChange={({ value }) => mediaURL.set(value)}
              onSubmit={() => {
                if (mediaURL().trim()) play("audio", mediaURL().trim());
              }}
              submitBehavior="submit"
            />
            <View class="flex-row flex-wrap gap-2">
              <Button label={tr("Chime (WAV)", "提示音 (WAV)")} testID="showcase-chime" onPress={() => play("audio", chime())} />
              <Button label={tr("Play Audio", "播放音频")} variant="outlined" disabled={!mediaURL().trim()} onPress={() => play("audio", mediaURL().trim())} />
              <Button label={tr("Play Video", "播放视频")} variant="outlined" disabled={!mediaURL().trim()} onPress={() => play("video", mediaURL().trim())} />
              <Button label={tr("Stop", "停止")} variant="plain" onPress={stopMedia} />
            </View>
          </Panel>
        </If>

        {/* TAB 4: ACTIVITY (Telemetry, Memory, MCP, Channel, Jobs, Config) */}
        <If when={page() === "activity"}>
          <Panel title={tr("Lifecycle Hook Telemetry", "生命周期钩子统计")} tag="7 hooks">
            <StatGrid items={totalStats()} />
            <View class="gap-2 border-t border-line-faint pt-3">
              <NativeSwitch
                label={tr("Keep saved notes when clearing events", "清理事件时保留已存笔记")}
                checked={keepNotes()}
                disabled={!!pending()}
                onChange={(v) => keepNotes.set(v)}
              />
              <View class="flex-row items-center gap-2">
                <Input
                  class="flex-1 min-w-0"
                  value={clearReason()}
                  maxLength={120}
                  placeholder={tr("Reset reason (shown in confirmation dialog)…", "清理原因（将在确认弹窗中展示）…")}
                  onChange={({ value }) => clearReason.set(value)}
                />
                <Button
                  variant="danger"
                  label={tr("Clear events", "清除事件")}
                  disabled={!clearReason().trim() || !!pending()}
                  onPress={() => act("clear_events", { reason: clearReason().trim(), keep_notes: keepNotes() })}
                />
              </View>
            </View>
            <View class="gap-2 border-t border-line-faint pt-2">
              <Each of={Array.isArray(state().events) ? state().events : []}>
                {(ev, index) => (
                  <View class={`gap-1 ${index() ? "border-t border-line-soft pt-2" : ""}`}>
                    <View class="flex-row flex-wrap items-center justify-between gap-2">
                      <Pill
                        label={String(ev().kind || "Event")}
                        tone={
                          String(ev().kind || "").includes("BLOCK") || String(ev().kind || "").includes("Failure")
                            ? "danger"
                            : String(ev().kind || "").includes("REWRITE") || String(ev().kind || "").includes("CONTINUE")
                              ? "warn"
                              : "neutral"
                        }
                        mono
                      />
                      <Text class="min-w-0 font-mono text-(--text-xs) text-muted-foreground">
                        {[ev().session, shortTime(ev().ts)].filter(Boolean).join(" · ")}
                      </Text>
                    </View>
                    <Text class="text-(--text-sm) text-foreground">{String(ev().detail || "")}</Text>
                  </View>
                )}
              </Each>
              <If when={!state().events?.length}>
                <Empty title={tr("No events recorded yet", "暂无事件记录")} />
              </If>
            </View>
          </Panel>

          <Panel
            title={tr("Embedded Memory Module", "内嵌 moejs 记忆模块")}
            tag="memory/memory.js"
            hint={tr(
              "Scope-isolated search, add, forget, and post-turn ingest (auto-distills “Remember: …” / “记住：…”).",
              "按作用域隔离的 search / add / forget 与对话后自动摄取（自动提取“Remember: …”或“记住：…”）。",
            )}
          >
            <StatGrid items={memoryStats()} />
            <Text class="font-mono text-(--text-xs) text-muted-foreground">
              {state().memory?.last_query
                ? `${tr("Last search", "最近检索")} (${state().memory?.last_scope || "owner"}): “${state().memory.last_query}”`
                : tr("Last search: — (use memory_save or send “Remember: …”, then Sync)", "最近检索：—（调用 memory_save 或发送“记住：…”后点击同步）")}
            </Text>

            <View class="gap-2 border-t border-line-faint pt-2">
              <Text class="text-(--text-xs) font-semibold text-subtle">{tr("Stored Memories", "已存记忆条目")}</Text>
              <Each of={Array.isArray(state().memory?.items) ? state().memory.items : []}>
                {(item, index) => (
                  <View class={`gap-1 ${index() ? "border-t border-line-soft pt-2" : ""}`}>
                    <View class="flex-row flex-wrap items-center justify-between gap-2">
                      <Pill label={`[${item().scope || "owner"}] ${item().id || ""}`} mono />
                      <Text class="font-mono text-(--text-xs) text-muted-foreground">
                        {[item().via, shortTime(item().ts)].filter(Boolean).join(" · ")}
                      </Text>
                    </View>
                    <Text class="text-(--text-sm) text-foreground">{String(item().text || "")}</Text>
                  </View>
                )}
              </Each>
              <If when={!state().memory?.items?.length}>
                <Empty title={tr("No stored memories yet", "暂无已存记忆")} />
              </If>
            </View>

            <Collapsible
              open={ingestsOpen()}
              reveal
              class="gap-2 border-t border-line-faint pt-2"
              content={
                <View class="gap-2 pt-1">
                  <Each of={Array.isArray(state().memory?.ingested) ? state().memory.ingested : []}>
                    {(ex, index) => (
                      <View class={`gap-1 ${index() ? "border-t border-line-soft pt-2" : ""}`}>
                        <View class="flex-row flex-wrap items-center justify-between gap-2">
                          <Pill
                            label={`[${ex().scope || "owner"}] ${ex().turns ?? 0} msgs (+${ex().distilled ?? 0})`}
                            mono
                          />
                          <Text class="font-mono text-(--text-xs) text-muted-foreground">{shortTime(ex().ts)}</Text>
                        </View>
                        <Text class="text-(--text-sm) text-foreground">{String(ex().preview || "—")}</Text>
                      </View>
                    )}
                  </Each>
                  <If when={!state().memory?.ingested?.length}>
                    <Empty title={tr("No background ingests recorded yet", "暂无后台摄取记录")} />
                  </If>
                </View>
              }
            >
              <View
                role="button"
                accessibilityState={{ expanded: ingestsOpen() }}
                class="flex-row items-center justify-between gap-2 py-1"
                onPress={() => ingestsOpen.set(!ingestsOpen())}
              >
                <Text class="text-(--text-xs) font-semibold text-subtle">
                  {tr("Background Ingest Log", "后台对话摄取日志")} ({Array.isArray(state().memory?.ingested) ? state().memory.ingested.length : 0})
                </Text>
                <Text class="font-mono text-(--text-xs) text-muted-foreground">
                  {ingestsOpen() ? tr("Hide", "收起") : tr("Show", "展开")}
                </Text>
              </View>
            </Collapsible>
          </Panel>

          <Panel
            title={tr("On-Demand stdio MCP Server", "按需 stdio MCP 服务")}
            tag="$mcp_showcase"
            hint={tr(
              "Exposes echo_fact and record_audit (also invoked automatically by the async TurnEnd mcp_tool hook).",
              "提供 echo_fact 与 record_audit 工具（TurnEnd 的异步 mcp_tool 钩子也会自动调用）。",
            )}
          >
            <View class="gap-2">
              <Each of={Array.isArray(state().mcp?.calls) ? state().mcp.calls : []}>
                {(call, index) => (
                  <View class={`gap-1 ${index() ? "border-t border-line-soft pt-2" : ""}`}>
                    <View class="flex-row items-center justify-between gap-2">
                      <Pill label={String(call().tool || "tool")} tone="accent" mono />
                      <Text class="font-mono text-(--text-xs) text-muted-foreground">{shortTime(call().ts)}</Text>
                    </View>
                    <Text class="font-mono text-(--text-xs) text-foreground">{String(call().detail || "")}</Text>
                  </View>
                )}
              </Each>
              <If when={!state().mcp?.calls?.length}>
                <Empty title={tr("No MCP calls yet — finish a chat turn or invoke $mcp_showcase", "暂无 MCP 调用记录")} />
              </If>
            </View>
          </Panel>

          <Panel
            title={tr("Loopback JS Channel", "本地回环 JS 频道")}
            tag="channel: showcase"
            hint={tr(
              "Zero-token loopback channel supporting contacts_send (showcase:demo) and channel_post (showcase:timeline).",
              "零 Token 本地回环频道，支持 contacts_send (showcase:demo) 与 channel_post (showcase:timeline)。",
            )}
          >
            <KeyValues
              rows={[
                ["account", String(state().channel?.account || "showcase")],
                ["status", String(state().channel?.status || "idle")],
              ]}
            />
            <View class="gap-2 border-t border-line-faint pt-2">
              <Each of={Array.isArray(state().channel?.outbox) ? state().channel.outbox : []}>
                {(msg, index) => (
                  <View class={`gap-1 ${index() ? "border-t border-line-soft pt-2" : ""}`}>
                    <View class="flex-row flex-wrap items-center justify-between gap-2">
                      <Pill label={`${msg().kind || "msg"} → ${msg().target || "showcase:demo"}`} mono />
                      <Text class="font-mono text-(--text-xs) text-muted-foreground">{shortTime(msg().ts)}</Text>
                    </View>
                    <Text class="text-(--text-sm) text-foreground">{String(msg().text || "")}</Text>
                  </View>
                )}
              </Each>
              <If when={!state().channel?.outbox?.length}>
                <Empty title={tr("Channel outbox empty", "频道发件箱为空")} />
              </If>
            </View>
          </Panel>

          <Panel title={tr("Offered Cron Jobs & Config", "预设任务模板与插件配置")} tag="jobs · config">
            <TextView
              selectable
              markdown={"```bash\nmorph plugins jobs showcase\nmorph plugins jobs add showcase daily-pulse\nmorph plugins jobs add showcase channel-digest\n```"}
            />
            <View class="border-t border-line-faint pt-2">
              <KeyValues rows={configRows()} />
            </View>
          </Panel>
        </If>
      </View>
    </Scroll>
  );
}

mount(Showcase);
