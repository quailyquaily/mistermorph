// A test entry for tests/chat-solo-thread.test.tsx and tests/web/chat-solo-thread.test.tsx: a work
// thread's live card and its summary (a link, inline code, a code block, and artifacts, whose
// full-screen buttons are disabled), what each press opened, a button for every state, one for
// every theme, and one that gives the thread its avatar.
import { mount, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import { ChatRichContent } from "../../components/chat/ChatRichContent";
import { ChatSoloThread, type SoloThreadView } from "../../components/chat/ChatSoloThread";
import { themeState } from "../../lib/stores/index.js";
import { THEMES } from "../../lib/core/themes.js";

const STATES: SoloThreadView["state"][] = ["running", "waiting", "done", "failed", "canceled"];
const SUMMARY = [
  "Report ready with plain words.",
  "[the source](https://example.com/report)",
  "`make report`",
  "```sh\nmake all\n```",
  "```artifact\npath=report.html\ndir_name=file_cache_dir\n```",
  "```artifact\npath=report.bin\ndir_name=file_cache_dir\n```",
].join("\n\n");

const state = signal<SoloThreadView["state"]>("running");
const ended = signal<SoloThreadView["state"]>("done");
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
    summary: kind === "summary" ? SUMMARY : "",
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
      <ChatRichContent source={SUMMARY} ownerKey="summary" endpointRef="ep" previews={previews} inPressable />
    </ChatSoloThread>
  </View>
));
