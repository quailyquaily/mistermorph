// A test entry for tests/chat-user-bubble-wrap.test.tsx (and tests/web/chat-user-bubble-wrap.test.tsx):
// real sent messages (ChatHistoryItem) inside the conversation's real side gutter (chatGutter), with
// long unbroken ASCII runs, URLs, base64 tokens, an editing bubble, a canvas action with long plugin
// and action names, a message carrying a file, a reacted bubble, a short message and a system message.
// Each region reports its part frames (`onPartLayout`) as `<region>:<part>`.
import { mount, signal, Text, View, windowSize } from "nsh";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import { ChatHistoryItem, type ChatRowContext, type HistoryItem } from "../../components/chat/ChatHistoryItem";
import { chatGutter } from "../../components/chat/ChatHistoryList";
import { createReceivedFiles } from "../../components/chat/ReceivedFile";
import { keyedState } from "../../components/chat/rowState";
import type { PartFrame } from "../../components/shared/partProbe";

const LONG_ASCII = "a".repeat(100);
const LONG_URL =
  "https://example.com/api/v2/workspaces/alpha_beta_gamma_delta_epsilon_zeta_eta_theta_iota_kappa/items/0123456789abcdef0123456789abcdef";
const LONG_BASE64 = `eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.${"QWxhZGRpbjpvcGVuIHNlc2FtZTEyMzQ1Njc4OTA".repeat(3)}`;
const LONG_EDIT = "b".repeat(110);
const LONG_PLUGIN = `plugin_${"p".repeat(55)}`;
const LONG_ACTION = `action_${"x".repeat(55)}`;
const CANVAS_ACTION_TEXT = `Canvas action \`${LONG_ACTION}\` of plugin \`${LONG_PLUGIN}\`\n\n\`\`\`json\n${JSON.stringify({
  payload: "c".repeat(100),
})}\n\`\`\``;
const CANVAS_ACTION_TITLE_ONLY = `Canvas action \`${LONG_ACTION}\` of plugin \`${LONG_PLUGIN}\`\n\n\`\`\`json\n{}\n\`\`\``;

const REGIONS: [string, HistoryItem][] = [
  ["short", { id: "m-short", role: "user", text: "ok", timeText: "10:00" }],
  ["ascii", { id: "m-ascii", role: "user", text: LONG_ASCII, timeText: "10:01" }],
  ["url", { id: "m-url", role: "user", text: LONG_URL, timeText: "10:02" }],
  ["base64", { id: "m-base64", role: "user", text: LONG_BASE64, timeText: "10:03" }],
  ["editing", { id: "m-edit", role: "user", text: LONG_EDIT, timeText: "10:04" }],
  ["canvas-action", { id: "m-canvas", role: "user", text: CANVAS_ACTION_TEXT, timeText: "10:05" }],
  ["canvas-action-title", { id: "m-canvas-title", role: "user", text: CANVAS_ACTION_TITLE_ONLY, timeText: "10:05" }],
  [
    "with-files",
    {
      id: "m-files",
      role: "user",
      text: "d".repeat(96),
      timeText: "10:06",
      files: [{ id: "f1", name: "report-2026-final-0123456789abcdefghijklmnopqrstuvwxyz.pdf", mime: "application/pdf", size: 2048 }],
    },
  ],
  ["reacted", { id: "m-reacted", role: "user", text: "e".repeat(96), timeText: "10:07", reaction: "👍" }],
  ["system", { id: "m-system", role: "system", text: "A system message stays centered in its dashed box.", timeText: "" }],
];

const frames = signal<Record<string, PartFrame>>({});
const record = (region: string) => (name: string, frame: PartFrame) => frames.update((all) => ({ ...all, [`${region}:${name}`]: frame }));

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
  canEdit: () => true,
  editingItemID: () => "m-edit",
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
      <View class="h-4 overflow-hidden">
        <Text testID="frames" class="text-xs">
          {`frames:${JSON.stringify(frames())}`}
        </Text>
      </View>
      <View class="h-4 overflow-hidden">
        <Text testID="meta" class="text-xs">
          {`meta:${JSON.stringify({ width: windowSize().width, gutter: chatGutter() })}`}
        </Text>
      </View>
      <View class="flex-1 gap-4" style={{ paddingLeft: chatGutter(), paddingRight: chatGutter() }}>
        {REGIONS.map(([name, item]) => (
          <View testID={`v-${name}`}>
            <ChatHistoryItem item={item} ctx={ctx} onPartLayout={record(name)} />
          </View>
        ))}
      </View>
    </View>
  );
}

mount(() => <App />);
