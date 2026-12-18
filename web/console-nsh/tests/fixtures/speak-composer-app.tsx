// A test entry for tests/chat-composer-speak.test.tsx and tests/web/chat-composer-speak.test.tsx:
// the real ChatComposer in Voice mode, with a voice input the test steps through. `toggle-*` set
// what decides which surface shows and how it looks (`voiceFirst`, an edit, a voice conversation,
// the composer disabled, a live preview); `voice-*` are the voice input's states as the page gives
// them, and `words` are the transcript arriving (as the page puts it in: with the focus on a
// desktop, without on a touch screen: `words-quiet`). `focus` and `focus-typing` are the page's two
// ways to focus the composer, `blur` takes the focus off its field, `send` is what a send does to the draft, and `scope` another
// conversation. What the composer's controls heard, the height of its box each time it changed
// and whether its field has the focus are read out as text.
import { Keyboard, mount, signal, Text, View } from "nsh";
import { ChatComposer, type ComposerHandle } from "../../components/chat/ChatComposer";

const draft = signal("");
const voiceFirst = signal(true);
const state = signal<"idle" | "recording" | "transcribing">("idle");
const preview = signal("");
const edit = signal(false);
const talk = signal(false);
const disabled = signal(false);
const scope = signal(0);
const heights = signal<number[]>([]);
const heard = signal<string[]>([]);
const fieldFocused = signal(false);
const hear = (what: string) => heard.update((all) => [...all, what]);
let composer: ComposerHandle | null = null;

function Do(props: { name: string; run: () => void }) {
  return (
    <View class="px-2 py-1" testID={props.name} onPress={() => props.run()} focusable={false}>
      <Text>{props.name}</Text>
    </View>
  );
}

mount(() => (
  <View class="flex-1 justify-between bg-paper p-4">
    <View class="gap-2">
      <Text>{`heights=${JSON.stringify(heights())}`}</Text>
      <Text>{`heard=${heard().join(",")}`}</Text>
      <Text>{`field=${fieldFocused() ? "focused" : "unfocused"}`}</Text>
      <View class="flex-row flex-wrap">
        <Do name="toggle-voice-first" run={() => voiceFirst.update((on) => !on)} />
        <Do name="toggle-edit" run={() => edit.update((on) => !on)} />
        <Do name="toggle-talk" run={() => talk.update((on) => !on)} />
        <Do name="toggle-disabled" run={() => disabled.update((on) => !on)} />
        <Do name="voice-idle" run={() => (state.set("idle"), preview.set(""))} />
        <Do name="voice-recording" run={() => state.set("recording")} />
        <Do name="voice-transcribing" run={() => state.set("transcribing")} />
        <Do name="preview" run={() => preview.set("book a table")} />
        <Do name="words" run={() => (composer?.insertText("book a table"), state.set("idle"))} />
        <Do name="words-quiet" run={() => (composer?.insertText("book a table", { focus: false }), state.set("idle"))} />
        <Do name="focus" run={() => composer?.focus()} />
        <Do name="focus-typing" run={() => composer?.focus({ typing: true })} />
        <Do name="blur" run={() => Keyboard.dismiss()} />
        <Do name="send" run={() => draft.set("")} />
        <Do name="scope" run={() => scope.update((n) => n + 1)} />
        <Do name="probe" run={() => fieldFocused.set(composer?.focused() ?? false)} />
      </View>
    </View>
    <View onLayout={({ bounds }) => heights.update((all) => [...all, bounds.size.height])}>
      <ChatComposer
        testID="composer"
        landing
        value={draft()}
        onChange={(value) => draft.set(value)}
        disabled={disabled()}
        placeholder="Message"
        addLabel="Add"
        attachLabel="Attach Workspace"
        uploadLabel="Upload Files"
        sendLabel="Send Task"
        voiceFirst={voiceFirst()}
        draftScope={String(scope())}
        voiceAvailable
        voiceLabel={state() === "recording" ? "Stop and transcribe" : "Voice input"}
        voiceState={state()}
        voiceElapsed={7}
        voicePreview={preview()}
        voicePreviewEnabled
        editQuote={edit() ? "a sent message" : undefined}
        talkAvailable
        talkState={talk() ? "listening" : "off"}
        talkLabels={{ start: "Voice conversation", end: "End voice conversation", status: { listening: "Listening..." } }}
        llmProfileItems={[
          { id: "a", title: "First", value: "a" },
          { id: "b", title: "Second", value: "b" },
        ]}
        llmProfileValue="a"
        llmProfileLabel="Model"
        onVoice={() => {
          hear("voice");
          // As the page's voice input: a press starts a recording, the next one transcribes it.
          state.update((now) => (now === "idle" ? "recording" : now === "recording" ? "transcribing" : now));
        }}
        onVoiceCancel={() => {
          hear("cancel");
          state.set("idle");
        }}
        onTalk={() => hear("talk")}
        onSubmit={() => hear("send")}
        onReady={(handle) => {
          composer = handle;
        }}
      />
    </View>
  </View>
));
