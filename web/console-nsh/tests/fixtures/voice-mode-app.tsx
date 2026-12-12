// A test entry for tests/voice-mode.test.tsx: the voice mode's layer over a page, with a
// conversation whose states the test steps through (`next`), and what its controls heard as text.
import { mount, signal, Text, View } from "nsh";
import { showVoiceMode, VoiceMode } from "../../components/frame/VoiceMode";

const STATES = ["off", "listening", "hearing", "thinking", "speaking"] as const;
const STATUS: Record<string, string> = { listening: "Listening...", hearing: "Hearing you...", thinking: "Thinking...", speaking: "Speaking..." };
const HINT: Record<string, string> = { hearing: "Tap to send", thinking: "Tap to interrupt", speaking: "Tap to interrupt" };
const at = signal(1);
const heard = signal<string[]>([]);
const hear = (what: string) => heard.update((all) => [...all, what]);
const owner = {};

function show() {
  const state = () => STATES[at()];
  showVoiceMode(
    owner,
    state() === "off"
      ? null
      : {
          state,
          level: () => 0.5,
          name: () => "Morph",
          status: () => STATUS[state()] ?? "",
          hint: () => HINT[state()] ?? "",
          words: () => (state() === "thinking" ? "What is on today?" : state() === "speaking" ? "It is ten past nine." : ""),
          endLabel: () => "End voice conversation",
          interrupt: () => hear("interrupt"),
          end: () => {
            hear("end");
            at.set(0);
            show();
          },
        },
  );
}
show();

mount(() => (
  <View class="flex-1 bg-paper">
    <Text>{`heard=${heard().join(",")}`}</Text>
    <Text>the page</Text>
    <VoiceMode />
    {/* Over the layer, so the test can step while the mode shows. */}
    <View class="absolute right-0 top-0 px-2 py-1" testID="next" onPress={() => (at.update((n) => (n + 1) % STATES.length), show())}>
      <Text>next</Text>
    </View>
  </View>
));
