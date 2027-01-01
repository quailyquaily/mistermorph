import { computed, host, locale, mount, Scroll, signal, Text, View } from "nsh";
import { Input } from "nsh/base";

type Item = { id: string; title: string; done: boolean };

const copy = {
  en: {
    title: "Checklist", all: "All", open: "Open", done: "Done", add: "Add",
    prompt: "Add a task", clear: "Clear completed", empty: "No tasks yet", none: "Nothing completed yet",
    caughtUp: "All caught up", reopen: "Reopen", finish: "Complete",
    error: "Could not save changes", invalid: "Invalid checklist",
  },
  zh: {
    title: "任务清单", all: "全部", open: "待办", done: "已完成", add: "添加",
    prompt: "添加一项任务", clear: "清除已完成", empty: "还没有任务", none: "还没有完成的任务",
    caughtUp: "全部完成了", reopen: "重新打开", finish: "完成",
    error: "保存失败", invalid: "清单格式有误",
  },
};

function Checklist() {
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
    const message = JSON.parse(raw);
    if (message.type === "init" || message.type === "state") {
      const rows = message.state?.items;
      if (!Array.isArray(rows) || !rows.every((r) => typeof r?.id === "string" && typeof r.title === "string" && typeof r.done === "boolean")) {
        error.set(labels.invalid);
        return;
      }
      items.set(rows);
    } else if (message.type === "action") {
      pending.set("");
      if (message.ok && message.action === "add") {
        draft.set("");
        if (filter() === "done") filter.set("all");
      } else if (!message.ok && message.code !== "cancelled") {
        error.set(message.error || labels.error);
      }
    }
  });
  host.post("canvas.message", JSON.stringify({ type: "ready" }));

  function act(action: string, args: Record<string, unknown>) {
    if (pending()) return;
    error.set("");
    pending.set(action);
    host.post("canvas.message", JSON.stringify({ action, args }));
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
    <Scroll class="flex-1 bg-slate-50 dark:bg-slate-950" contentClass="items-center p-4" testID="showcase-v2">
      <View class="w-full max-w-[640px] gap-4 py-3">
        <Text class="text-xs font-mono text-blue-600 dark:text-blue-300">✓  SHOWCASE V2</Text>
        <View class="flex-row items-center justify-between">
          <Text class="text-xl font-semibold text-slate-900 dark:text-white">{labels.title}</Text>
          <Text class="font-mono text-sm text-slate-500">{completed()} / {items().length}</Text>
        </View>
        <View class="h-1 rounded-full bg-slate-200 dark:bg-slate-700">
          <View class="h-1 rounded-full bg-blue-600" style={{width: `${100 * completed() / Math.max(1, items().length)}%`}} />
        </View>
        <View class="flex-row items-center gap-2">
          <Input class="flex-1 min-w-0 h-11 rounded-lg border border-slate-300 bg-white px-3 text-slate-900 dark:bg-slate-800 dark:text-white"
            value={draft()} placeholder={labels.prompt} maxLength={120} testID="showcase-title"
            readonly={pending() === "add"} onChange={({value}) => draft.set(value)} onSubmit={add} submitBehavior="submit" />
          <View class={`h-11 px-4 justify-center rounded-lg bg-blue-600 ${!draft().trim() || pending() ? "opacity-50" : ""}`}
            role="button" onPress={add} testID="showcase-add">
            <Text class="text-white font-medium">{labels.add}</Text>
          </View>
        </View>
        <If when={error()}><Text role="alert" class="text-red-600">{error()}</Text></If>
        <View class="flex-row">
          <Each of={tabs} key={(tab) => tab.id}>
            {(tab) => (
              <View role="button" class={`flex-1 items-center py-3 border-b-2 ${filter() === tab().id ? "border-blue-600" : "border-slate-200"}`}
                onPress={() => filter.set(tab().id)}>
                <Text class="font-medium text-blue-700 dark:text-blue-300">{tab().label}</Text>
              </View>
            )}
          </Each>
        </View>
        <View class="rounded-xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 overflow-hidden">
          <Each of={visible()} key={(row) => row.id}>
            {(row, index) => (
              <View class={`flex-row items-center gap-3 p-4 ${index() ? "border-t border-slate-200 dark:border-slate-700" : ""}`}
                role="button" accessibilityLabel={`${row().done ? labels.reopen : labels.finish} ${row().title}`}
                testID={`showcase-task-${row().id}`}
                onPress={() => act("set_done", { id: row().id, done: !row().done })}>
                <View class={`size-5 items-center justify-center rounded-full border ${row().done ? "bg-blue-600 border-blue-600" : "border-slate-300"}`}>
                  <If when={row().done}><Text class="text-xs text-white">✓</Text></If>
                </View>
                <Text class={`flex-1 text-sm ${row().done ? "line-through text-slate-500" : "text-slate-900 dark:text-white"}`}>{row().title}</Text>
              </View>
            )}
          </Each>
          <If when={!visible().length}>
            <Text class="text-center p-6 text-slate-500">{!items().length ? labels.empty : filter() === "open" ? labels.caughtUp : labels.none}</Text>
          </If>
        </View>
        <If when={completed() > 0}>
          <View class="self-end p-2" role="button" testID="showcase-clear" onPress={() => act("clear_done", {})}>
            <Text class="text-sm text-blue-700 dark:text-blue-300">{labels.clear}</Text>
          </View>
        </If>
      </View>
    </Scroll>
  );
}

mount(Checklist);
