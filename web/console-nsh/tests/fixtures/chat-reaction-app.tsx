// A test entry for tests/chat-reaction.test.tsx: real sent messages (ChatHistoryItem) with and
// without the agent's reaction, each in a region of its own (`v-<name>`): the same text twice (one
// reacted to), a two-letter message, a message of a file alone, a reply that carries a reaction
// (which is never shown), and a `late` row whose reaction a button brings and takes away, as a
// reaction arrives on a message already on the page. The frames of each row's parts
// (`onPartLayout`) are read out as `<region>:<part>`.
import { mount, signal, Text, View } from "nsh";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import { ChatHistoryItem, type ChatRowContext, type HistoryItem } from "../../components/chat/ChatHistoryItem";
import { createReceivedFiles } from "../../components/chat/ReceivedFile";
import { keyedState } from "../../components/chat/rowState";
import type { PartFrame } from "../../components/shared/partProbe";

const TEXT = "A message the agent may react to.";
const PLAIN: HistoryItem = { id: "m0", role: "user", text: TEXT, timeText: "10:00" };
const REACTED: HistoryItem = { id: "m1", role: "user", text: TEXT, timeText: "10:00", reaction: "👍" };
const SHORT: HistoryItem = { id: "m2", role: "user", text: "ok", timeText: "10:01", reaction: "🎉" };
const FILE_ONLY: HistoryItem = {
  id: "m3",
  role: "user",
  text: "",
  timeText: "10:02",
  reaction: "👀",
  files: [{ id: "f1", name: "diagram.png", mime: "image/png", size: 1234 }],
};
const REPLY: HistoryItem = { id: "m4", role: "agent", text: "A reply is not reacted to.", status: "done", reaction: "👍" };
const LATE: HistoryItem = { id: "m5", role: "user", text: TEXT, timeText: "10:03" };

const REGIONS: [string, HistoryItem][] = [
  ["plain", PLAIN],
  ["reacted", REACTED],
  ["short", SHORT],
  ["file-only", FILE_ONLY],
  ["reply", REPLY],
];

const frames = signal<Record<string, PartFrame>>({});
const late = signal(false);
const record = (region: string) => (name: string, frame: PartFrame) => frames.update((all) => ({ ...all, [`${region}:${name}`]: frame }));

// The late row's reaction comes or goes; a reaction's old frame goes with it.
function toggle() {
  frames.update((all) => Object.fromEntries(Object.entries(all).filter(([key]) => key !== "late:reaction")));
  late.update((on) => !on);
}

const ctx: ChatRowContext = {
  endpointRef: () => "ep_console_local",
  topicID: () => "topic",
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
  onCopy: () => {},
  canEdit: () => false,
  editingItemID: () => "",
  replacedByEdit: () => false,
  onEdit: () => {},
  onPreviewFile: () => {},
  onOpenDetail: () => {},
  onTimeClick: () => {},
  onApprove: () => {},
  onDeny: () => {},
  onQuestionAnswer: () => {},
  onElevationAnswer: () => {},
  onOpenTopic: () => {},
};

function App() {
  return (
    <View class="flex-1 bg-paper">
      <View class="h-8 flex-row gap-1">
        <View testID="toggle" onPress={toggle} class="h-8 w-16 bg-muted">
          <Text class="text-[10px]">react</Text>
        </View>
      </View>
      <View class="h-4 overflow-hidden">
        <Text testID="frames" class="text-xs">
          {`frames:${JSON.stringify(frames())}`}
        </Text>
      </View>
      <View class="flex-1 gap-4">
        {REGIONS.map(([name, item]) => (
          <View testID={`v-${name}`}>
            <ChatHistoryItem item={item} ctx={ctx} onPartLayout={record(name)} />
          </View>
        ))}
        <View testID="v-late">
          <ChatHistoryItem item={late() ? { ...LATE, reaction: "❤️" } : LATE} ctx={ctx} onPartLayout={record("late")} />
        </View>
      </View>
    </View>
  );
}

mount(() => <App />);
