// A test entry for tests/voice-conversation-composer.test.tsx: the real ChatComposer with a voice
// conversation whose states the test steps through (`next`), and what its controls heard as text.
import { mount, signal, Text, View } from "nsh";
import { ChatComposer } from "../../components/chat/ChatComposer";

const STATES = ["off", "listening", "hearing", "thinking", "speaking"] as const;
const at = signal(0);
const heard = signal<string[]>([]);
const hear = (what: string) => heard.update((all) => [...all, what]);

mount(() => (
  <View class="flex-1 justify-between bg-paper p-4">
    <View class="gap-2">
      <Text>{`heard=${heard().join(",")}`}</Text>
      <View class="px-2 py-1" testID="next" onPress={() => at.update((n) => (n + 1) % STATES.length)}>
        <Text>next</Text>
      </View>
    </View>
    <ChatComposer
      testID="composer"
      landing
      value=""
      onChange={() => {}}
      placeholder="Message"
      addLabel="Add"
      voiceAvailable
      voiceLabel="Voice input"
      talkAvailable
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
