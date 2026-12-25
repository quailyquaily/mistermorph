// A test entry for tests/chat-solo-thread.test.tsx and tests/web/chat-solo-thread.test.tsx: a work
// thread's live card and its summary (controls, artifacts, short and long Markdown), what each
// press opened, a button for every state, one for every theme, font-size level toggles, and buttons
// for avatar, model profile, and summary variants.
import { mount, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import { ChatRichContent } from "../../components/chat/ChatRichContent";
import {
  ChatSoloThread,
  SOLO_THREAD_SUMMARY_MARKDOWN_CLASSES,
  SOLO_THREAD_TITLE_TEXT_CLASS,
  type SoloThreadView,
} from "../../components/chat/ChatSoloThread";
import { fontSizeState, themeState } from "../../lib/stores/index.js";
import { THEMES } from "../../lib/core/themes.js";

const STATES: SoloThreadView["state"][] = ["running", "waiting", "done", "failed", "canceled"];
const SUMMARIES = {
  controls: [
    "Report ready with plain words, [the source](https://example.com/report), `make report`.",
    "```sh\nmake all\n```",
  ].join("\n\n"),
  artifacts: [
    "```artifact\npath=report.html\ndir_name=file_cache_dir\n```",
    "```artifact\npath=report.bin\ndir_name=file_cache_dir\n```",
  ].join("\n\n"),
  short: "Short summary first line.\n\nShort summary second line.",
  long: [
    "## Summary heading",
    "Line one of the detailed thread report with enough copy to confirm layout.",
    "Line two covering verification results and follow-up details.",
    "Line three describing the migration steps completed in this run.",
    "Line four listing the remaining checks performed before wrap-up.",
    "Line five summarizing the metrics collected across platforms.",
    "Line six concluding the visible preview window cleanly.",
    "Line seven past the clamp boundary should be clipped.",
    "Line eight past the clamp boundary should stay hidden.",
    "Line nine at the very end of the long summary.",
  ].join("\n\n"),
} as const;
type SummaryMode = keyof typeof SUMMARIES;

const state = signal<SoloThreadView["state"]>("running");
const ended = signal<SoloThreadView["state"]>("done");
const summaryMode = signal<SummaryMode>("controls");
const opened = signal<string[]>([]);
const withAvatar = signal(false);
const withModelProfile = signal(false);
const tickets = signal(0);
const previews = createArtifactPreviews({
  createTicket: () => {
    tickets.update((n) => n + 1);
    return Promise.reject(new Error("no preview here"));
  },
  renewTicket: () => Promise.reject(new Error("no preview here")),
  resolveURL: (raw) => raw,
});

function thread(kind: "card" | "summary"): SoloThreadView {
  return {
    kind,
    topicID: "thread-1",
    taskID: "tt1",
    title: "Build report",
    workspace: "~/proj",
    modelProfile: withModelProfile() ? "cheap" : "",
    state: kind === "card" ? state() : ended(),
    summary: kind === "summary" ? SUMMARIES[summaryMode()] : "",
    continued: false,
    participants: [{ id: "worker-1", name: "Ada", kind: "subagent", status: "running" }],
    avatar: withAvatar() ? { nameSet: "rare", nameIndex: 9 * 24, profileImageIndex: 2 } : null,
  };
}

mount(() => (
  <View class="flex-1 gap-3 bg-background p-3">
    <View class="flex-row flex-wrap gap-2">
      <Each of={STATES} key={(item) => item}>
        {(item) => (
          <Button testID={`state-${item()}`} onPress={() => state.set(item())}>
            <Text class="text-foreground">{item()}</Text>
          </Button>
        )}
      </Each>
      <Each of={STATES.slice(2)} key={(item) => item}>
        {(item) => (
          <Button testID={`ended-${item()}`} onPress={() => ended.set(item())}>
            <Text class="text-foreground">{item()}</Text>
          </Button>
        )}
      </Each>
      <Each of={THEMES} key={(theme) => theme.id}>
        {(theme) => (
          <Button testID={`theme-${theme().id}`} onPress={() => themeState.setTheme(theme().id)}>
            <Text class="text-foreground">{theme().name}</Text>
          </Button>
        )}
      </Each>
      <Each of={Object.keys(SUMMARIES) as SummaryMode[]} key={(mode) => mode}>
        {(mode) => (
          <Button testID={`summary-${mode()}`} onPress={() => summaryMode.set(mode())}>
            <Text class="text-foreground">{`summary:${mode()}`}</Text>
          </Button>
        )}
      </Each>
      <Each of={[2, 4]} key={(level) => String(level)}>
        {(level) => (
          <Button testID={`font-level-${level()}`} onPress={() => fontSizeState.setLevel(level())}>
            <Text class="text-foreground">{`font:${level()}`}</Text>
          </Button>
        )}
      </Each>
    </View>
    <Text class="text-foreground">{`opened: ${opened().join(" ") || "none"}; tickets: ${tickets()}`}</Text>
    <Button testID="avatar" onPress={() => withAvatar.update((on) => !on)}>
      <Text class="text-foreground">avatar</Text>
    </Button>
    <Button testID="model-profile" onPress={() => withModelProfile.update((on) => !on)}>
      <Text class="text-foreground">model profile</Text>
    </Button>
    <Button testID="before" onPress={() => opened.set([])}>
      <Text class="text-foreground">clear</Text>
    </Button>
    <ChatSoloThread thread={thread("card")} onOpen={() => opened.update((all) => [...all, "card"])} />
    <ChatSoloThread thread={thread("summary")} onOpen={() => opened.update((all) => [...all, "summary"])}>
      <ChatRichContent
        source={SUMMARIES[summaryMode()]}
        ownerKey={`summary:${summaryMode()}`}
        endpointRef="ep"
        previews={previews}
        markdownTextClass={SOLO_THREAD_TITLE_TEXT_CLASS}
        markdownClasses={SOLO_THREAD_SUMMARY_MARKDOWN_CLASSES}
        inPressable
      />
    </ChatSoloThread>
  </View>
));
