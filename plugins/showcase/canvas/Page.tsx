import { computed, host, locale, mount, Scroll, signal, Text, View } from "nsh";
import { Button, Card, Checkbox, Empty, Input, Progress, Tabs, playMedia, stopMedia } from "morph/ui";

type Item = { id: string; title: string; done: boolean };

const copy = {
  en: {
    title: "Checklist", all: "All", open: "Open", done: "Done", add: "Add",
    prompt: "Add a task", clear: "Clear completed", empty: "No tasks yet", none: "Nothing completed yet",
    caughtUp: "All caught up",
    error: "Could not save changes",
  },
  zh: {
    title: "任务清单", all: "全部", open: "待办", done: "已完成", add: "添加",
    prompt: "添加一项任务", clear: "清除已完成", empty: "还没有任务", none: "还没有完成的任务",
    caughtUp: "全部完成了",
    error: "保存失败",
  },
};

type Row = Record<string, any>;
const zh = locale().startsWith("zh");
const tr = (en: string, cn: string) => zh ? cn : en;
const pages = [
  { id: "tasks", label: tr("Tasks", "清单") },
  { id: "actions", label: tr("Actions", "动作") },
  { id: "chat", label: tr("Chat", "对话") },
  { id: "activity", label: tr("Activity", "记录") },
];

function Panel(props: { title: string; children?: import("nsh").JSX.Element }) {
  return <Card class="gap-3 p-4">
    <Text class="font-semibold text-foreground text-(--text-base)">{props.title}</Text>
    {props.children}
  </Card>;
}

function Details(props: { data?: Row }) {
  const entries = computed(() => Object.entries(props.data ?? {}).filter(([, value]) => !Array.isArray(value)));
  return <View class="gap-2">
    <Each of={entries()} key={(pair) => pair[0]}>
      {(pair) => <View class="gap-1">
        <Text class="text-(--text-xs) font-mono text-muted-foreground">{pair()[0]}</Text>
        <Text class="text-(--text-sm) text-foreground">{typeof pair()[1] === "object" ? JSON.stringify(pair()[1]) : String(pair()[1])}</Text>
      </View>}
    </Each>
  </View>;
}

function Feed(props: { rows?: Row[] }) {
  return <View class="gap-3">
    <Each of={props.rows ?? []}>
      {(row) => <View class="border-t border-line-soft pt-2 gap-1">
        <Text class="text-(--text-xs) text-muted-foreground">{[row().kind, row().category, row().tool, row().scope, row().session, row().ts].filter(Boolean).join(" · ")}</Text>
        <Text class="text-foreground text-(--text-sm)">{row().title || row().text || row().preview || row().detail || JSON.stringify(row())}</Text>
      </View>}
    </Each>
    <If when={!props.rows?.length}><Empty title={tr("No entries yet", "暂无记录")} /></If>
  </View>;
}

function Choices(props: { values: string[]; value: string; onChange: (id: string) => void }) {
  return <View class="flex-row flex-wrap gap-2">
    <Each of={props.values} key={(value) => value}>
      {(value) => <Button variant={value() === props.value ? "primary" : "outlined"} label={value()} onPress={() => props.onChange(value())} />}
    </Each>
  </View>;
}

function chime() {
  const sampleRate = 22050;
  const duration = 0.45;
  const samples = Math.floor(sampleRate * duration);
  const buf = new ArrayBuffer(44 + samples * 2);
  const view = new DataView(buf);
  const writeStr = (off: number, s: string) => { for (let i = 0; i < s.length; i++) view.setUint8(off + i, s.charCodeAt(i)); };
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
  const origins = signal<string[]>([]);
  const mediaURL = signal("");
  function play(kind: "audio" | "video", source: string | Blob) {
    error.set("");
    void playMedia(kind, source).catch((e) => error.set(String(e)));
  }
  const state = signal<Row>({});
  const page = signal("tasks");
  const chat = signal(false);
  const canOpen = signal(false);
  const workspace = signal<Row | null>(null);
  const sessions = signal<string[]>([]);
  const statuses = signal<Record<string, string>>({});
  const voice = signal<Row>({});
  const transcript = signal("");
  const speech = signal("");
  const category = signal("idea");
  const note = signal("");
  const focus = signal("workspace");
  const question = signal("");
  const notification = signal("");
  const target = signal("");
  const delay = signal("2");
  const keepNotes = signal(true);
  const feedback = signal("");
  const post = (message: Row) => host.post("canvas.message", JSON.stringify(message));
  function watch(keys: string[]) {
    const next = [...new Set(keys.filter(Boolean))].slice(0, 32);
    if (JSON.stringify(next) === JSON.stringify(sessions())) return;
    sessions.set(next);
    post({ type: "watch", sessions: next });
  }

  const labels = locale().startsWith("zh") ? copy.zh : copy.en;
  const items = signal<Item[]>([]);
  const filter = signal("all");
  const draft = signal("");
  const pending = signal("");
  const error = signal("");
  const completed = computed(() => items().filter((item) => item.done).length);
  const visible = computed(() => items().filter((item) => filter() === "all" || item.done === (filter() === "done")));
  host.on("canvas.message", (raw) => {
    if (typeof raw !== "string") return;
    const msg = JSON.parse(raw);
    switch (msg.type) {
      case "init":
        origins.set(msg.media_origins ?? []);
        chat.set(!!msg.chat);
        canOpen.set(!!msg.can_open_session);
        workspace.set(msg.context_error ?? msg.context?.workspace ?? null);
        voice.set(msg.voice ?? {});
        const saved = msg.ui_state?.tab;
        if (pages.some((p) => p.id === saved)) page.set(saved);
        else if (["workspace", "voice"].includes(saved)) page.set("chat");
        else if (["hooks", "memory", "channel"].includes(saved)) page.set("activity");
        // The first snapshot and all later revisions use the same state.
      case "state": {
        const next = msg.state ?? {};
        state.set(next);
        items.set(Array.isArray(next.items) ? next.items : []);
        watch([...(next.sessions ?? []), ...sessions()]);
        break;
      }
      case "sessions": statuses.set(msg.sessions ?? {}); break;
      case "context_changed": workspace.set(msg.context?.workspace ?? null); break;
      case "context_error": workspace.set({ error: msg.error ?? msg.code }); break;
      case "voice":
        voice.set({ ...voice(), ...msg });
        if (msg.user_text || msg.agent_text || msg.empty) {
          transcript.set([msg.user_text, msg.agent_text].filter(Boolean).join("\n") || "—");
        }
        break;
      case "media_error":
      case "voice_error": error.set(msg.error || msg.code); break;
      case "action":
        pending.set("");
        if (!msg.ok) {
          if (msg.code !== "cancelled") error.set(msg.error || msg.code || labels.error);
          break;
        }
        if (msg.session) watch([msg.session, ...sessions()]);
        if (msg.action === "add") {
          draft.set("");
          if (filter() === "done") filter.set("all");
        }
        if (msg.action === "record_note") note.set("");
        if (page() !== "tasks") feedback.set([msg.action, msg.task_id || "✓"].join(" · "));
        break;
    }
  });
  post({ type: "ready" });

  function switchPage(id: string) {
    page.set(id);
    feedback.set("");
    error.set("");
    post({ type: "ui_state", value: { tab: id } });
  }

  function act(action: string, args: Record<string, unknown>) {
    if (pending()) return;
    error.set("");
    feedback.set("");
    pending.set(action);
    post({ action, args });
  }

  function add() {
    const title = draft().trim();
    if (title) act("add", { title });
  }

  const tabs = [
    { id: "all", label: labels.all },
    { id: "open", label: labels.open },
    { id: "done", label: labels.done },
  ];
  return (
    <Scroll class="flex-1 bg-background" contentClass="items-center p-4" testID="showcase">
      <View selectable class="w-full max-w-[640px] gap-4 py-3">
        <View class="flex-row items-center justify-between gap-2">
          <Text class="flex-1 text-(--text-xs) font-mono text-subtle">{state().badge_label ?? "SHOWCASE"} · {chat() ? tr("Chat", "对话") : tr("Standalone", "独立页面")}</Text>
          <Button label={tr("Refresh", "刷新")} variant="plain" onPress={() => post({ type: "refresh" })} />
          <Button label={tr("Sync", "同步")} variant="outlined" disabled={!!pending()} onPress={() => act("sync_state", {})} />
        </View>
        <Tabs items={pages} value={page()} onChange={switchPage} />
        <If when={!!error() || !!feedback() || !!pending()}>
          <Text role="alert" class={`text-(--text-sm) ${error() ? "text-danger" : "text-muted-foreground"}`}>{error() || feedback() || pending()}</Text>
        </If>
        <If when={page() === "tasks"}>
          <View class="flex-row items-center justify-between">
            <Text class="text-(--text-xl) font-semibold text-foreground">{labels.title}</Text>
            <Text class="font-mono text-(--text-sm) text-muted-foreground">{completed()} / {items().length}</Text>
          </View>
          <Progress value={completed() / Math.max(1, items().length)} />
          <View class="flex-row items-center gap-2">
            <Input class="flex-1 min-w-0" value={draft()} placeholder={labels.prompt} maxLength={120} testID="showcase-title"
              readonly={pending() === "add"} onChange={({value}) => draft.set(value)} onSubmit={add} submitBehavior="submit" />
            <Button label={labels.add} disabled={!draft().trim() || !!pending()} onPress={add} testID="showcase-add" />
          </View>
          <Tabs items={tabs} value={filter()} onChange={(id) => filter.set(id)} />
          <Card class="overflow-hidden">
            <Each of={visible()} key={(row) => row.id}>
              {(row, index) => (
                <Checkbox class={`p-4 ${index() ? "border-t border-line-soft" : ""}`}
                  label={row().title} checked={row().done} disabled={!!pending()}
                  testID={`showcase-task-${row().id}`}
                  onChange={(done) => act("set_done", { id: row().id, done })} />
              )}
            </Each>
            <If when={!visible().length}>
              <Empty title={!items().length ? labels.empty : filter() === "open" ? labels.caughtUp : labels.none} />
            </If>
          </Card>
          <If when={completed() > 0}>
            <Button class="self-end" variant="plain" label={labels.clear} disabled={!!pending()}
              onPress={() => act("clear_done", {})} testID="showcase-clear" />
          </If>
        </If>
        <If when={page() === "actions"}>
          <Panel title={tr("Hooks", "钩子")}>
            <Text class="text-(--text-sm) text-muted-foreground">{tr("Armed mode", "当前模式")} · {state().armed_mode ?? "none"}</Text>
            <View class="flex-row flex-wrap gap-2">
              <Each of={["rewrite_once", "block_once", "stop_once", "clear"]}>
                {(mode) => <Button label={mode()} variant="outlined" onPress={() => act("arm_demo", { mode: mode() })} />}
              </Each>
            </View>
          </Panel>
          <Panel title={tr("Notes", "笔记")}>
            <Input placeholder={tr("Write a note", "填写笔记")} value={note()} maxLength={200} onChange={({ value }) => note.set(value)} />
            <Choices values={["idea", "hook", "memory", "mcp", "canvas", "channel"]} value={category()} onChange={(id) => category.set(id)} />
            <Button label={tr("Save note", "保存笔记")} disabled={!note().trim() || !!pending()}
              onPress={() => act("record_note", { title: note().trim(), category: category() })} />
            <Button variant="plain" label={tr("Test invalid arguments", "测试参数校验")} onPress={() => act("record_note", {})} />
            <Feed rows={state().notes} />
          </Panel>
          <Panel title={tr("Delayed notification", "延迟通知")}>
            <Input value={notification()} maxLength={240} placeholder={tr("Message", "消息")} onChange={({ value }) => notification.set(value)} />
            <Input value={delay()} maxLength={2} placeholder={tr("Delay in seconds (1–30)", "延迟秒数 (1–30)")} onChange={({ value }) => delay.set(value)} />
            <Input value={target()} maxLength={160} placeholder={tr("Session (optional)", "会话（可选）")} onChange={({ value }) => target.set(value)} />
            <Button label={tr("Send delayed notification", "发送延迟通知")} disabled={!notification().trim() || !Number.isInteger(+delay()) || +delay() < 1 || +delay() > 30}
              onPress={() => act("fire_notify", { message: notification().trim(), delay_seconds: +delay(), session: target().trim() })} />
            <Text class="text-(--text-sm) text-muted-foreground">{state().last_notify}</Text>
          </Panel>
        </If>
        <If when={page() === "chat"}>
          <Panel title={tr("Media", "媒体")}>
            <Text class="text-(--text-xs) text-muted-foreground">{origins().join("\n")}</Text>
            <Input value={mediaURL()} placeholder={tr("Media URL", "媒体地址")} onChange={({ value }) => mediaURL.set(value)} />
            <View class="flex-row flex-wrap gap-2">
              <Button label={tr("Chime", "提示音")} onPress={() => play("audio", chime())} />
              <Button label={tr("Audio", "音频")} disabled={!mediaURL()} onPress={() => play("audio", mediaURL())} />
              <Button label={tr("Video", "视频")} disabled={!mediaURL()} onPress={() => play("video", mediaURL())} />
              <Button label={tr("Stop", "停止")} variant="outlined" onPress={stopMedia} />
            </View>
          </Panel>
          <Panel title={tr("Workspace", "工作区")}>
            <If when={!chat()}><Text class="text-(--text-sm) text-muted-foreground">{tr("Open this page beside a chat to use Inspector and voice.", "在对话侧栏打开此页面，即可使用检查和语音功能。")}</Text></If>
            <Details data={workspace() ?? { workspace: "—" }} />
            <Choices values={["workspace", "hooks", "memory", "mcp", "config", "channel"]} value={focus()} onChange={(id) => focus.set(id)} />
            <Input value={question()} placeholder={tr("Question (optional)", "问题（可选）")} maxLength={240} onChange={({ value }) => question.set(value)} />
            <Button disabled={!chat() || !!pending()} label={tr("Ask Inspector", "请求检查")} onPress={() => act("ask_inspector", { focus: focus(), note: question() })} />
            <Text class="text-(--text-sm) text-foreground">{state().inspector_report}</Text>
          </Panel>
          <Panel title={tr("Sessions", "会话")}>
            <Each of={sessions()} key={(id) => id}>
              {(id) => <View class="gap-1">
                <Text class="text-(--text-sm) text-foreground">{id()} · {statuses()[id()] ?? "idle"}</Text>
                <View class="flex-row flex-wrap gap-2">
                  <Button label={tr("Open", "打开")} variant="outlined" disabled={!canOpen()} onPress={() => post({ type: "open_session", session: id() })} />
                  <If when={id().startsWith("console:")}><Button label={tr("Notify", "通知")} variant="plain" onPress={() => { target.set(id()); switchPage("actions"); }} /></If>
                </View>
              </View>}
            </Each>
            <If when={!sessions().length}><Empty title={tr("No sessions yet", "暂无会话")} /></If>
          </Panel>
          <Panel title={tr("Voice", "语音")}>
            <Text class="text-(--text-sm) text-muted-foreground">{voice().state ?? "idle"} · {Math.round(voice().pitch ?? 0)} Hz</Text>
            <Progress value={voice().level ?? 0} />
            <View class="flex-row flex-wrap gap-2">
              <Button label={tr("Meter", "电平")} variant="outlined" disabled={!voice().can_meter} onPress={() => post({ type: "voice_start", meter: true })} />
              <Button label={tr("Record", "录音")} disabled={!voice().can_record} onPress={() => post({ type: "voice_start" })} />
              <Button label={tr("Stop and send", "停止并发送")} disabled={voice().state !== "recording"} onPress={() => post({ type: "voice_stop", send: true })} />
              <Button label={tr("Cancel", "取消")} variant="plain" disabled={!chat()} onPress={() => post({ type: "voice_cancel" })} />
            </View>
            <Text class="text-(--text-sm) text-foreground">{transcript()}</Text>
            <Input value={speech()} placeholder={tr("Text to speak", "朗读文本")} onChange={({ value }) => speech.set(value)} />
            <Button label={tr("Speak", "朗读")} disabled={!voice().can_speak || !speech().trim()} onPress={() => post({ type: "voice_speak", text: speech() })} />
            <Button label={tr("Silence", "停止朗读")} variant="plain" disabled={!voice().can_speak} onPress={() => post({ type: "voice_shush" })} />
          </Panel>
        </If>
        <If when={page() === "activity"}>
          <Panel title={tr("Events", "事件")}>
            <Details data={state().totals} />
            <Checkbox label={tr("Keep notes", "保留笔记")} checked={keepNotes()} onChange={(v) => keepNotes.set(v)} />
            <Button variant="danger" label={tr("Clear events", "清除事件")} onPress={() => act("clear_events", { reason: "Showcase reset", keep_notes: keepNotes() })} />
            <Feed rows={state().events} />
          </Panel>
          <Panel title={tr("Memory", "记忆")}>
            <Details data={state().memory} />
            <Feed rows={state().memory?.items} />
            <Feed rows={state().memory?.ingested} />
          </Panel>
          <Panel title="MCP"><Feed rows={state().mcp?.calls} /></Panel>
          <Panel title={tr("Channel", "频道")}><Details data={state().channel} /><Feed rows={state().channel?.outbox} /></Panel>
          <Panel title={tr("Scheduled jobs", "定时任务")}>
            <Text class="font-mono text-(--text-sm) text-foreground">morph plugins jobs add showcase daily-pulse</Text>
            <Text class="font-mono text-(--text-sm) text-foreground">morph plugins jobs add showcase channel-digest</Text>
          </Panel>
          <Panel title={tr("Settings", "配置")}><Details data={state().config_view} /></Panel>
        </If>
      </View>
    </Scroll>
  );
}

mount(Showcase);
