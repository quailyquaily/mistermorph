// A test entry for tests/voice-mode.test.tsx: the voice mode's layer over a page, with a
// conversation whose states the test steps through (`next`), the visual it shows (`visual` takes the
// next one), and what its controls heard as text. `hold` keeps the layer on its way out until
// `release`, so a test can look at it there.
import { mount, signal, Text, View } from "nsh";
import { showVoiceMode, VoiceMode, voiceModeLeave } from "../../components/frame/VoiceMode";
import { VOICE_VISUALS, voiceVisualState } from "../../lib/stores/voiceVisualStore.js";

const STATES = ["off", "listening", "hearing", "thinking", "speaking"] as const;
const STATUS: Record<string, string> = { listening: "Listening...", hearing: "Hearing you...", thinking: "Thinking...", speaking: "Speaking..." };
const HINT: Record<string, string> = { hearing: "Tap to send", thinking: "Tap to interrupt", speaking: "Tap to interrupt" };
const at = signal(1);
const heard = signal<string[]>([]);
const hear = (what: string) => heard.update((all) => [...all, what]);
const owner = {};
// What takes the held layer away, and whether one is held.
let takeAway: (() => void) | null = null;
const held = signal(false);
function hold() {
  voiceModeLeave.after = (_ms, done) => {
    takeAway = done;
    held.set(true);
    return () => {
      takeAway = null;
      held.set(false);
    };
  };
}
function release() {
  const done = takeAway;
  takeAway = null;
  held.set(false);
  done?.();
}

function show() {
  const state = () => STATES[at()];
  showVoiceMode(
    owner,
    state() === "off"
      ? null
      : {
          state,
          level: () => 0.5,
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
    <View class="absolute right-0 top-10 px-2 py-1" testID="hold" onPress={hold}>
      <Text>hold</Text>
    </View>
    <View class="absolute right-0 top-20 px-2 py-1" testID="release" onPress={release}>
      <Text>{`held=${held() ? "yes" : "no"}`}</Text>
    </View>
    {/* The next of the visuals, as Settings would choose it. */}
    <View
      class="absolute left-0 top-0 px-2 py-1"
      testID="visual"
      onPress={() => voiceVisualState.setVisual(VOICE_VISUALS[(VOICE_VISUALS.indexOf(voiceVisualState.visual) + 1) % VOICE_VISUALS.length])}
    >
      <Text>{`visual=${voiceVisualState.visual}`}</Text>
    </View>
  </View>
));
