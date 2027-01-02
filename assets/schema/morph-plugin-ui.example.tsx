// A native TSX Canvas page to start from (morph-plugin-ui.d.ts).
// Copy it to your plugin as canvas/Page.tsx and declare:
//   "schema_version": 2,
//   "canvas": { "type": "native", "entry": "canvas/Page.tsx", "surface": "both" }
//
// A native page may use:
//   1. `nsh` and `nsh/base` alone (no Morph theme or morph/ui controls),
//   2. `import "morph/ui"` (or `theme` / `token`) to sync the Console theme onto custom nsh controls, or
//   3. `morph/ui` themed controls mixed freely with `nsh` and `nsh/base` primitives, as shown below.

import { computed, host, mount, Scroll, signal, Text, View } from "nsh";
import { Switch } from "nsh/base";
import { Button, Card, Empty, Input, Select, Tabs, theme, token } from "morph/ui";

interface Note {
  id: string;
  text: string;
  tag: string;
}

const TAG_ITEMS = [
  { value: "general", label: "General" },
  { value: "idea", label: "Idea" },
  { value: "todo", label: "To-do" },
];

function StarterCanvas() {
  const state = signal<{ note?: string; notes?: Note[] }>({});
  const draft = signal("");
  const tag = signal("general");
  const tab = signal("all");
  const query = signal("");
  const compact = signal(false);
  const pending = signal(false);

  const appearance = computed(() => {
    const current = theme();
    return current ? `${current.id} · ${current.scheme} · L${current.fontLevel}` : "syncing";
  });

  const notes = computed<Note[]>(() => (Array.isArray(state().notes) ? state().notes! : []));
  const filtered = computed(() => {
    const q = query().trim().toLowerCase();
    return notes().filter((item) => {
      if (tab() !== "all" && item.tag !== tab()) return false;
      return !q || item.text.toLowerCase().includes(q);
    });
  });

  const post = (message: Record<string, unknown>) => host.post("canvas.message", JSON.stringify(message));

  host.on("canvas.message", (raw) => {
    if (typeof raw !== "string") return;
    const msg = JSON.parse(raw);
    if (msg.type === "init" || msg.type === "state") {
      state.set(msg.state ?? {});
      if (msg.type === "init" && typeof msg.ui_state?.compact === "boolean") {
        compact.set(msg.ui_state.compact);
      }
    } else if (msg.type === "action") {
      pending.set(false);
      if (msg.ok) draft.set("");
    }
  });
  post({ type: "ready" });

  function save() {
    const text = draft().trim();
    if (!text || pending()) return;
    pending.set(true);
    post({ action: "save_note", args: { text, tag: tag() } });
  }

  return (
    <Scroll class="flex-1 bg-background" contentClass="items-center p-4">
      <Card class={`w-full max-w-[560px] gap-3 ${compact() ? "p-3" : "p-4"}`}>
        <View class="flex-row items-center justify-between gap-2">
          <Text class="min-w-0 flex-1 font-semibold text-foreground text-(--text-base)">
            {state().note || "Starter Canvas"}
          </Text>
          <Text class="font-mono text-(--text-xs) text-muted-foreground">
            {appearance()} · {String(token("primary") ?? "")}
          </Text>
        </View>

        <View class="flex-row flex-wrap items-center gap-2">
          <Select
            size="sm"
            class="w-32"
            accessibilityLabel="Note tag"
            items={TAG_ITEMS}
            value={tag()}
            disabled={pending()}
            onChange={(next) => tag.set(next)}
            testID="starter-tag"
          />
          <Input
            size="sm"
            class="flex-1 min-w-[180px]"
            value={draft()}
            placeholder="Write a note…"
            readonly={pending()}
            onChange={({ value }) => draft.set(value)}
            onSubmit={save}
            submitBehavior="submit"
            testID="starter-draft"
          />
          <Button size="sm" label="Save" disabled={!draft().trim() || pending()} onPress={save} testID="starter-save" />
        </View>

        <View class="flex-row flex-wrap items-center justify-between gap-2">
          <Tabs
            items={[
              { id: "all", label: "All", count: notes().length },
              ...TAG_ITEMS.map((item) => ({
                id: item.value,
                label: item.label,
                count: notes().filter((n) => n.tag === item.value).length,
              })),
            ]}
            value={tab()}
            onChange={(id) => tab.set(id)}
            testID="starter-tabs"
          />
          <Input
            type="search"
            size="sm"
            class="min-w-[160px] flex-1"
            value={query()}
            placeholder="Filter notes…"
            onChange={({ value }) => query.set(value)}
            testID="starter-search"
          />
        </View>

        <If when={filtered().length > 0} else={<Empty title="No matching notes yet" testID="starter-empty" />}>
          <View class="gap-1.5">
            <Each of={filtered()} key={(item) => item.id}>
              {(item) => (
                <View class="flex-row items-center justify-between gap-2 rounded-(--radius-control) border border-line-faint bg-muted px-3 py-2">
                  <Text class="min-w-0 flex-1 text-(--text-sm) text-foreground">{item().text}</Text>
                  <Text class="font-mono text-(--text-xs) text-muted-foreground">{item().tag}</Text>
                </View>
              )}
            </Each>
          </View>
        </If>

        <Switch
          checked={compact()}
          accessibilityLabel="Compact padding"
          onChange={({ checked }) => {
            compact.set(checked);
            post({ type: "ui_state", value: { compact: checked } });
          }}
          class="flex-row items-center gap-2.5"
          trackClass="h-[22px] w-[38px] rounded-full border border-line-soft bg-segment p-[2px] checked:bg-primary"
          thumbClass="size-4 rounded-full bg-card checked:translate-x-4 checked:bg-primary-foreground"
        >
          <Text class="text-(--text-xs) text-muted-foreground">Compact layout (nsh/base Switch)</Text>
        </Switch>
      </Card>
    </Scroll>
  );
}

mount(StarterCanvas);
