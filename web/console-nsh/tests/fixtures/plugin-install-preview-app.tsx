// A test entry for tests/chat-plugin-install-preview.test.tsx: a reply's plugin_install approval card
// (the real ChatHistoryItem around ChatPluginInstallPreview). The buttons switch the case
// (`case-<name>`): `ready`, `installed`, `mismatch`, `expired`.
import { mount, signal, Text, View } from "nsh";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import { ChatHistoryItem, type ChatRowContext, type HistoryItem } from "../../components/chat/ChatHistoryItem";
import { createReceivedFiles } from "../../components/chat/ReceivedFile";
import { keyedState } from "../../components/chat/rowState";

const COMMIT = "279b4970c1f6a4a0b2f8e9d3c5a7b1e4f6d8c0a2";
const PREVIEW = {
  preview_id: "pp_1",
  name: "adeck",
  version: "1.136.1",
  description: "Artideck skills for coding agents, plus the artifacts workbench they design in.",
  source: { url: "https://github.com/Innei/artideck.git", commit: COMMIT },
  skills: [{ name: "adeck:artifacts" }, { name: "adeck:route" }],
  hooks: [
    { event: "SessionStart", matcher: "startup", command: '"${MORPH_PLUGIN_ROOT}/hooks/run-hook.cmd" session-start' },
    { event: "Stop", command: '"${MORPH_PLUGIN_ROOT}/hooks/run-hook.cmd" stop' },
  ],
  mcp_servers: [{ name: "notes", type: "stdio", command: "uvx", args: ["notes-mcp-server"] }],
  memory: { entry: "memory/notes.js" },
  tools: { entry: "tools/notes.js" },
  service: { entry: "service/worker.js" },
  env: { RYUGI_HOSTS_CONFIG: "${MORPH_PLUGIN_ROOT}/.morph-plugin/hosts.json" },
  skipped: ["monitors"],
};

const CASES: Record<string, { preview: Record<string, unknown> | null; commit?: string; replace?: boolean }> = {
  ready: { preview: PREVIEW },
  service_error: { preview: { ...PREVIEW, service: undefined, service_problem: 'service.entry "service/worker.js" does not exist' } },
  replace: { preview: { ...PREVIEW, installed: true, installed_source: "https://github.com/Innei/artideck.git", installed_version: "1.135.0" }, replace: true },
  installed: { preview: { ...PREVIEW, installed: true } },
  builtin: { preview: { ...PREVIEW, installed: true, builtin: true }, replace: true },
  mismatch: { preview: PREVIEW, commit: "0000" },
  expired: { preview: null },
};

function item(name: string): HistoryItem {
  const raw = CASES[name];
  return {
    id: `r-${name}`,
    role: "agent",
    status: "pending",
    text: "",
    timeText: "10:00",
    approval: {
      approvalRequestID: `ap-${name}`,
      status: "pending",
      toolName: "plugin_install",
      toolParams: {
        preview_id: "pp_1",
        name: "adeck",
        source: PREVIEW.source.url,
        commit: raw.commit ?? COMMIT,
        ...(raw.replace ? { replace: true } : {}),
      },
      pluginPreview: raw.preview,
    },
  } as HistoryItem;
}

const current = signal("ready");
const approved = signal(0);
const folds = keyedState<boolean>();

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
  folds,
  onCopy: () => {},
  canEdit: () => false,
  editingItemID: () => "",
  replacedByEdit: () => false,
  onEdit: () => {},
  onPreviewFile: () => {},
  onOpenDetail: () => {},
  onTimeClick: () => {},
  onApprove: () => approved.update((n) => n + 1),
  onDeny: () => {},
  onQuestionAnswer: () => {},
  onElevationAnswer: () => {},
  onOpenTopic: () => {},
};

function App() {
  return (
    <View class="flex-1 bg-paper">
      <View class="h-8 flex-row gap-1">
        {Object.keys(CASES).map((name) => (
          <View testID={`case-${name}`} onPress={() => current.set(name)} class="h-8 w-12 bg-muted">
            <Text class="text-[8px]">{name}</Text>
          </View>
        ))}
        <Text class="text-xs">{`approved:${approved()}`}</Text>
      </View>
      <View class="flex-1 p-4">
        <Each of={[current()]} key={(name) => name}>
          {(name) => <ChatHistoryItem item={item(name())} ctx={ctx} />}
        </Each>
      </View>
    </View>
  );
}

mount(() => <App />);
