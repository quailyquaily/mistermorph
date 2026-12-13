// A test entry for tests/voice-conversation-composer.test.tsx: the real ChatComposer with a voice
// conversation whose states the test steps through (`next`), and what its controls heard as text.
// `toggle-*` set the rest of what its last button goes by: an attached file, a message being sent, the
// mic recording, the composer disabled, and whether the agent has voice conversations at all.
import { mount, signal, Text, View } from "nsh";
import { ChatComposer } from "../../components/chat/ChatComposer";

const STATES = ["off", "listening", "hearing", "thinking", "speaking"] as const;
const at = signal(0);
const draft = signal("");
const file = signal(false);
const sending = signal(false);
const recording = signal(false);
const disabled = signal(false);
const available = signal(true);
const heard = signal<string[]>([]);
const hear = (what: string) => heard.update((all) => [...all, what]);

function Toggle(props: { name: string; of: { update: (next: (on: boolean) => boolean) => void } }) {
  return (
    <View class="px-2 py-1" testID={`toggle-${props.name}`} onPress={() => props.of.update((on) => !on)}>
      <Text>{props.name}</Text>
    </View>
  );
}

mount(() => (
  <View class="flex-1 justify-between bg-paper p-4">
    <View class="gap-2">
      <Text>{`heard=${heard().join(",")}`}</Text>
      <View class="px-2 py-1" testID="next" onPress={() => at.update((n) => (n + 1) % STATES.length)}>
        <Text>next</Text>
      </View>
      <View class="flex-row">
        <Toggle name="file" of={file} />
        <Toggle name="sending" of={sending} />
        <Toggle name="recording" of={recording} />
        <Toggle name="disabled" of={disabled} />
        <Toggle name="available" of={available} />
      </View>
    </View>
    <ChatComposer
      testID="composer"
      landing
      value={draft()}
      onChange={(value) => draft.set(value)}
      disabled={disabled()}
      sending={sending()}
      // As the chat page's: a file without words is not sent.
      sendDisabled={disabled() || sending() || draft().trim() === ""}
      sendLabel="Send Task"
      fileItems={file() ? [{ id: "f1", name: "notes.txt", status: "ready" }] : []}
      placeholder="Message"
      addLabel="Add"
      voiceAvailable
      voiceLabel="Voice input"
      voiceState={recording() ? "recording" : "idle"}
      talkAvailable={available()}
      talkState={STATES[at()]}
      talkLevel={0.5}
      talkLabels={{
        start: "Voice conversation",
        end: "End voice conversation",
        status: { listening: "Listening...", hearing: "Hearing you...", thinking: "Thinking...", speaking: "Speaking..." },
        tap: { hearing: "Tap to send", thinking: "Tap to interrupt", speaking: "Tap to interrupt" },
      }}
      onTalk={() => hear("talk")}
      onTalkInterrupt={() => hear("interrupt")}
      onVoice={() => hear("voice")}
      onSubmit={() => hear("send")}
    />
  </View>
));
