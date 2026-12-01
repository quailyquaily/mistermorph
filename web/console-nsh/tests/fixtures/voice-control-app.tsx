// The real ChatComposer's voice button in each voice state, set by the buttons above it: idle,
// recording, transcribing, the composer disabled, a task running (which changes nothing of the
// mic or Send), voice input not available (`toggle-voice`), and the dark theme (`set-dark`: the
// console sets its own scheme, as themeStore does). `insert-world` and `insert-cjk` put
// words in through the composer's handle, as dictation does (tests/chat-voice.test.tsx). The report
// counts the button's presses and Send's (and whether Send lowered the keyboard), and gives the
// colour its glyph is drawn in, in the theme shown. tests/chat-voice-icon.test.tsx reads it.
import { mount, setColorScheme, signal, Text, token, View } from "nsh";
import { Button } from "nsh/base";
import { ChatComposer, voiceButtonLook, type ComposerHandle } from "../../components/chat/ChatComposer";

type VoiceState = "idle" | "recording" | "transcribing";

let composer: ComposerHandle | undefined;
const draft = signal("");
const state = signal<VoiceState>("idle");
const disabled = signal(false);
const running = signal(false);
const voice = signal(true);
const presses = signal(0);
const sends = signal<{ text: string; keyboardDismissed: boolean }[]>([]);

const label = () => (state() === "recording" ? "Stop and transcribe" : "Voice input");

function Set(props: { name: string; onPress: () => void }) {
  return (
    <Button testID={props.name} onPress={props.onPress}>
      <Text>{props.name}</Text>
    </Button>
  );
}

mount(() => (
  <View class="flex-1 bg-paper p-4 gap-2">
    <View class="flex-row gap-2">
      <Set name="set-idle" onPress={() => state.set("idle")} />
      <Set name="set-recording" onPress={() => state.set("recording")} />
      <Set name="set-transcribing" onPress={() => state.set("transcribing")} />
      <Set name="toggle-disabled" onPress={() => disabled.update((value) => !value)} />
      <Set name="toggle-running" onPress={() => running.update((value) => !value)} />
      <Set name="toggle-voice" onPress={() => voice.update((value) => !value)} />
      <Set name="set-dark" onPress={() => setColorScheme("dark")} />
      <Set name="insert-world" onPress={() => composer?.insertText("world")} />
      <Set name="insert-cjk" onPress={() => composer?.insertText("世界")} />
    </View>
    <ChatComposer
      value={draft()}
      onChange={(value) => draft.set(value)}
      onReady={(handle) => (composer = handle)}
      disabled={disabled()}
      voiceAvailable={voice()}
      running={running()}
      voiceState={state()}
      voiceLabel={label()}
      sendLabel="Send Task"
      sendDisabled={disabled() || draft().trim() === ""}
      onVoice={() => presses.update((count) => count + 1)}
      onSubmit={(options) => {
        sends.update((list) => [...list, { text: draft(), keyboardDismissed: !!options?.keyboardDismissed }]);
        draft.set("");
      }}
    />
    <Text>{JSON.stringify({ presses: presses(), sends: sends(), tint: String(token(voiceButtonLook(state()).tint)).toLowerCase() })}</Text>
  </View>
));
