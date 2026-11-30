// A test entry for tests/chat-jump-latest.test.tsx: the real conversation list with the real jump
// button over it (historyJump.ts, JumpToLatest.tsx), wired as ChatPage wires them: a footer floats
// over the list's foot with a field in it. The buttons stage what is not the reader's scrolling
// (content growing and shrinking, pages, restores, the app's own scrolls, the footer and the height
// changing, another topic); the report text says what the button does, how far the list last
// reported it is from its end, and where the rows on screen are.
import type { ListRef, ViewRef } from "nsh";
import { batch, mount, signal, Text, View } from "nsh";
import { Input } from "nsh/base";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import { ChatHistoryList } from "../../components/chat/ChatHistoryList";
import type { ChatRowContext, HistoryItem } from "../../components/chat/ChatHistoryItem";
import { createHistoryJump } from "../../components/chat/historyJump";
import { JumpToLatest } from "../../components/chat/JumpToLatest";
import { createReceivedFiles } from "../../components/chat/ReceivedFile";
import { keyedState } from "../../components/chat/rowState";

const LINE = "The quick brown fox jumps over the lazy dog while the reply keeps arriving in pieces.";
const paragraphs = (tag: string, count: number) => Array.from({ length: count }, (_, i) => `${tag} ${i + 1}. ${LINE} ${LINE}`).join("\n\n");
// A table wider than a phone: its own sideways scroller in the history.
const TABLE = `| ${Array.from({ length: 12 }, (_, i) => `Column ${i}`).join(" | ")} |\n|${" --- |".repeat(12)}\n| ${Array.from({ length: 12 }, (_, i) => `cell${i}`).join(" | ")} |`;

function conversation(topic: string, turns: number, first = 1): HistoryItem[] {
  return Array.from({ length: turns }, (_, i): HistoryItem[] => [
    { id: `${topic}-u${i + first}`, role: "user", text: `${topic} question ${i + first}`, status: "", timeText: "10:00", taskId: `${topic}-t${i}` },
    {
      id: `${topic}-a${i + first}`,
      role: "agent",
      text: `${paragraphs(`${topic} reply ${i + first}`, 3)}${i === turns - 4 ? `\n\n${TABLE}` : ""}`,
      status: "done",
      timeText: "10:01",
      durationText: "4s",
      taskId: `${topic}-t${i}`,
    },
  ]).flat();
}

const topic = signal("a");
const items = signal<HistoryItem[]>(conversation("a", 24));
const loading = signal(false);
const enabled = signal(true);
const footer = signal(80);
const top = signal(0);
const below = signal(0);
const draft = signal("");
const focused = signal(false);
const report = signal("");
let jumps = 0;
let seq = 0;
let distance = -1;
let viewport = -1;
let list: ListRef | null = null;
const rows: { ref: ViewRef; id: () => string }[] = [];

const jump = createHistoryJump({
  enabled: () => enabled() && !loading() && items().length > 0,
  scope: () => topic(),
  cover: () => ({ top: top(), bottom: footer() }),
  onJump: () => {
    jumps += 1;
    setTimeout(() => {
      jump.programmatic();
      list?.scrollToEnd({ animated: false });
    }, 0);
  },
});

const patchLast = (extra: number) =>
  items.update((all) => all.map((item, i) => (i === all.length - 1 ? { ...item, text: `${item.text}\n\n${paragraphs("streamed", extra)}` } : item)));

const actions: Record<string, () => void> = {
  // A streamed snapshot, and one much longer than the view.
  stream: () => patchLast(2),
  flood: () => patchLast(40),
  // The newest messages go (a message edited and sent again).
  cut: () => items.update((all) => all.slice(0, all.length - 10)),
  // A new message arrives.
  arrive: () => items.update((all) => [...all, { id: `${topic()}-n${all.length}`, role: "agent", text: paragraphs("news", 3), status: "done", timeText: "10:09", taskId: "n" }]),
  // An earlier reply changes height.
  expand: () => items.update((all) => all.map((item) => (item.id === `${topic()}-a3` ? { ...item, text: `${item.text}\n\n${paragraphs("expanded", 12)}` } : item))),
  older: () => items.update((all) => [...conversation("old", 4), ...all]),
  reload: () => items.update((all) => all.map((item) => ({ ...item }))),
  // The app's own scrolls.
  down: () => {
    jump.programmatic();
    list?.scrollToIndex({ index: 20, animated: false });
  },
  up: () => {
    jump.programmatic();
    list?.scrollToIndex({ index: 4, animated: false });
  },
  // A command the page did not announce (a focused row brought into view).
  quiet: () => list?.scrollToIndex({ index: 24, animated: false }),
  topic: () =>
    batch(() => {
      topic.set("b");
      items.set(conversation("b", 24));
    }),
  load: () => loading.update((on) => !on),
  mode: () => enabled.update((on) => !on),
  foot: () => footer.update((height) => (height === 80 ? 200 : 80)),
  bar: () => top.update((height) => (height === 0 ? 57 : 0)),
  keyboard: () => below.update((height) => (height === 0 ? 300 : 0)),
  focus: () => field?.focus(),
  probe: () => void probe(),
};
let field: { focus: () => void } | undefined;

async function probe() {
  const frame = list ? await list.measure() : null;
  const y = frame?.pagePosition.y ?? 0;
  const height = frame?.bounds.size.height ?? 0;
  const out: Record<string, { y: number; h: number }> = {};
  for (const row of rows) {
    const m = await row.ref.measure();
    if (!m || m.pagePosition.y + m.bounds.size.height <= y || m.pagePosition.y >= y + height) continue;
    out[row.id()] = { y: Math.round(m.pagePosition.y * 10) / 10, h: Math.round(m.bounds.size.height * 10) / 10 };
  }
  seq += 1;
  report.set(JSON.stringify({ seq, distance: Math.round(distance * 10) / 10, viewport, list: { y, h: height }, footer: footer(), rows: out, jumps, focused: focused(), draft: draft() }));
}

const none = () => {};
const ctx: ChatRowContext = {
  endpointRef: () => "ep_console_local",
  topicID: () => topic(),
  copiedItemID: () => "",
  copySeq: () => 0,
  detail: () => null,
  focusReturn: () => "",
  autoPreviewItemID: () => "",
  previews: createArtifactPreviews(),
  receivedFiles: createReceivedFiles(),
  questions: keyedState(),
  elevations: keyedState(),
  folds: keyedState(),
  onCopy: none,
  canEdit: () => false,
  editingItemID: () => "",
  replacedByEdit: () => false,
  onEdit: none,
  onPreviewFile: none,
  onOpenDetail: none,
  onTimeClick: none,
  onApprove: none,
  onDeny: none,
  onQuestionAnswer: none,
  onElevationAnswer: none,
  onOpenTopic: none,
};

mount(() => (
  <View class="flex-1 bg-paper">
    <View class="h-8 flex-row flex-wrap gap-1 overflow-hidden">
      {Object.keys(actions).map((name) => (
        <View testID={`do-${name}`} focusable={false} onPress={actions[name]} class="h-8 w-4 bg-muted" />
      ))}
    </View>
    <View class="h-4 overflow-hidden">
      <Text testID="report" class="text-xs">
        {report()}
      </Text>
    </View>
    <View class="relative flex-1">
      <ChatHistoryList
        items={items()}
        loading={loading()}
        loadingText="Loading"
        emptyText="Nothing yet"
        hasOlder={false}
        loadingOlder={false}
        olderLabel="Load older"
        olderLoadingLabel="Loading older"
        onLoadOlder={none}
        ctx={ctx}
        topInset={20 + top()}
        endInset={footer()}
        onListRef={(ref) => {
          list = ref;
        }}
        onScrollFromEnd={(d, v) => {
          distance = d;
          viewport = v;
        }}
        onRowRef={(ref, id) => rows.push({ ref, id })}
        jump={jump}
      />
      <View class="absolute bottom-0 left-0 right-0 bg-card" style={{ height: footer() }} testID="footer">
        <Input
          ref={(node: { focus: () => void }) => (field = node)}
          value={draft()}
          onChange={(event) => draft.set(event.value)}
          onFocus={() => focused.set(true)}
          onBlur={() => focused.set(false)}
          placeholder="Message"
          testID="field"
        />
      </View>
      <JumpToLatest shown={jump.shown()} bottom={footer()} label="Jump to latest" onPress={(byKeyboard) => jump.press(byKeyboard)} />
    </View>
    <View style={{ height: below() }} />
  </View>
));
