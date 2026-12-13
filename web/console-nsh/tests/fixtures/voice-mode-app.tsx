// A test entry for tests/voice-mode.test.tsx: the voice mode's layer over a page, with a
// conversation whose states the test steps through (`next`, or `to-<state>` for one), the visual it
// shows (`visual` takes the next one), and what its controls heard as text. Going to "thinking" the
// person said the next thing (USER), to "speaking" the agent answered (AGENT): `grow` writes on at
// that reply, `long` makes both sides' words longer than their lines, `largest` is the largest font
// size. `hold` keeps the layer on its way out until `release`, and `hold-words` words that fade out for good, so a test can look at them there.
import { mount, signal, Text, View } from "nsh";
import { showVoiceMode, VoiceMode, voiceModeLeave } from "../../components/frame/VoiceMode";
import { voiceWordsLeave, type VoiceModeWords } from "../../components/frame/VoiceWords";
import { fontSizeState } from "../../lib/stores/fontSizeStore.js";
import { VOICE_VISUALS, voiceVisualState } from "../../lib/stores/voiceVisualStore.js";

const STATES = ["off", "listening", "hearing", "transcribing", "thinking", "speaking"] as const;
const STATUS: Record<string, string> = { listening: "Listening...", hearing: "Hearing you...", transcribing: "Sending what you said...", thinking: "Thinking...", speaking: "Speaking..." };
const USER = ["What is on today?", "yes", "yes"];
const AGENT = ["It is ten past nine.", "Done.", "Done."];
const LONG = Array.from({ length: 12 }, (_, i) => `第${i + 1}句话说的是今天的安排，and sentence ${i + 1} is in English.`).join(" ");
const at = signal(1);
const state = signal<string>("listening");
const user = signal({ text: "", turn: 0 });
const agent = signal({ text: "", turn: 0, answers: 0 });
let said = 0;
let answered = 0;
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

const userWords = (): VoiceModeWords => ({ ...user(), past: state() === "hearing" || state() === "transcribing" });
const agentWords = (): VoiceModeWords => ({ text: agent().text, turn: agent().turn, past: agent().answers !== user().turn });

function go(next: string) {
  at.set(Math.max(0, STATES.indexOf(next as (typeof STATES)[number])));
  // A conversation begins with nothing said.
  if (state() === "off") {
    said = answered = 0;
    user.update((last) => ({ text: "", turn: last.turn + 1 }));
    agent.update((last) => ({ text: "", turn: last.turn + 1, answers: user().turn }));
  }
  if (next === "thinking") user.update((last) => ({ text: USER[said++ % USER.length], turn: last.turn + 1 }));
  if (next === "speaking") agent.update((last) => ({ text: AGENT[answered++ % AGENT.length], turn: last.turn + 1, answers: user().turn }));
  state.set(next);
  showVoiceMode(
    owner,
    next === "off"
      ? null
      : {
          state: () => state(),
          level: () => 0.5,
          status: () => STATUS[state()] ?? "",
          userWords,
          agentWords,
          endLabel: () => "End voice conversation",
          end: () => {
            hear("end");
            go("off");
          },
        },
  );
}
go("listening");

function lengthen() {
  user.update((last) => ({ ...last, text: LONG }));
  agent.update((last) => ({ ...last, text: LONG }));
}

mount(() => (
  <View class="flex-1 bg-paper">
    <Text>{`heard=${heard().join(",")}`}</Text>
    <Text>the page</Text>
    <VoiceMode />
    {/* Over the layer, so the test can step while the mode shows. */}
    <View class="absolute right-0 top-0 px-2 py-1" testID="next" onPress={() => go(STATES[(at() + 1) % STATES.length])}>
      <Text>next</Text>
    </View>
    <View class="absolute right-0 top-10 px-2 py-1" testID="hold" onPress={hold}>
      <Text>hold</Text>
    </View>
    <View class="absolute right-0 top-20 px-2 py-1" testID="release" onPress={release}>
      <Text>{`held=${held() ? "yes" : "no"}`}</Text>
    </View>
    <View class="absolute left-0 top-10">
      <Each of={["listening", "hearing", "transcribing", "thinking", "speaking"]}>
        {(name) => (
          <View class="px-2" testID={`to-${name()}`} onPress={() => go(name())}>
            <Text class="text-xs text-(--text-xs)">{name()}</Text>
          </View>
        )}
      </Each>
      <View class="px-2" testID="grow" onPress={() => agent.update((last) => ({ ...last, text: `${last.text} And on.` }))}>
        <Text class="text-xs text-(--text-xs)">grow</Text>
      </View>
      <View class="px-2" testID="long" onPress={lengthen}>
        <Text class="text-xs text-(--text-xs)">long</Text>
      </View>
      <View class="px-2" testID="hold-words" onPress={() => void (voiceWordsLeave.after = () => () => {})}>
        <Text class="text-xs text-(--text-xs)">hold words</Text>
      </View>
      <View class="px-2" testID="largest" onPress={() => fontSizeState.setLevel(5)}>
        <Text class="text-xs text-(--text-xs)">largest</Text>
      </View>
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
