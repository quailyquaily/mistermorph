// The speak bar: what an empty composer shows in the field's place in Voice mode (Settings ›
// General's Composer mode; docs/feat/feat_20261218_console_composer_voice_mode.md). A tap records, a
// second tap transcribes, and the words land in the draft, where the field takes the bar's place:
// nothing is sent from here. Presentation only: ChatComposer decides when it shows, which presses
// count (none for half a second after it came or was focused by itself) and what they do (the
// composer's own `onVoice` and `onVoiceCancel`: the recording is components/chat/voice.ts's).
//
// One line in every state, as tall as the composer's controls (38pt):
//
// - idle: a mic and "Tap to speak";
// - recording: a pulsing red dot (still under reduced motion), the time, and "Stop and transcribe"
//   ("Stop" on a narrow screen; the words heard so far where there is a live preview), with a cross
//   beside it that discards;
// - transcribing: busy; it takes no tap.
//
// The bar is one button, the same element through every state, so it keeps the keyboard focus: its
// name says what a press does, it is `selected` while it records and busy while the recording is
// transcribed, as the mic is. The cross is a button of its own beside it (a button in a button is
// none for a screen reader). The testID of what it draws names the state, for tests.
import type { ViewRef } from "nsh";
import { cleanup, reduceMotion, signal, Text, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { Button, Icon } from "../ui";
import { COMPOSER_CONTROL_SIZE } from "./composerField";

export type SpeakBarState = "idle" | "recording" | "transcribing";

export interface SpeakBarLabels {
  /** Idle: "Tap to speak". */
  idle: string;
  /** Recording: what a tap does ("Stop and transcribe"), and its short form for a narrow screen. */
  stop: string;
  stopShort: string;
  /** Transcribing. */
  transcribing: string;
  /** The cross. */
  discard: string;
}

/** The bar's accessible name in each state: what a press does, in full whatever the screen's width. */
export function speakBarName(state: SpeakBarState, labels: SpeakBarLabels): string {
  if (state === "recording") return labels.stop;
  return state === "transcribing" ? labels.transcribing : labels.idle;
}

/** What the bar says in each state: the words heard so far while it records, where there are some. */
export function speakBarText(state: SpeakBarState, labels: SpeakBarLabels, options: { narrow?: boolean; preview?: string } = {}): string {
  if (state === "transcribing") return labels.transcribing;
  if (state !== "recording") return labels.idle;
  return String(options.preview || "").trim() || (options.narrow ? labels.stopShort : labels.stop);
}

export function ComposerSpeakBar(props: {
  state: SpeakBarState;
  /** The recording's time, as shown ("0:07"). */
  elapsed: string;
  /** The words heard so far (a live preview that is on), else "". */
  preview?: string;
  labels: SpeakBarLabels;
  /** A narrow screen: the short "Stop". */
  narrow?: boolean;
  /** It takes no press and starts nothing (the composer is read-only, or a voice conversation runs). */
  disabled?: boolean;
  onPress: () => void;
  onCancel: () => void;
  /** The bar's button, for the composer to focus. */
  onButton?: (button: ViewRef | undefined) => void;
}) {
  let button: ViewRef | undefined;
  cleanup(() => {
    button = undefined;
    props.onButton?.(undefined);
  });
  // The keyboard focus is in the bar (its button, or the cross): a mark for tests, which cannot ask.
  const focused = signal(false);
  const recording = () => props.state === "recording";
  const transcribing = () => props.state === "transcribing";
  const previewed = () => recording() && String(props.preview || "").trim() !== "";
  return (
    <View
      class="min-w-0 flex-1 flex-row items-center gap-1"
      style={{ height: COMPOSER_CONTROL_SIZE }}
      onFocusIn={() => focused.set(true)}
      onFocusOut={() => focused.set(false)}
      testID="chat-composer-speak-bar"
    >
      <BaseButton
        ref={(node: ViewRef | undefined) => {
          button = node;
          props.onButton?.(button);
        }}
        // Transcribing, it stays a button that can be focused and says it is busy: a disabled one
        // would drop the focus it has. The composer takes no press from it then.
        disabled={!!props.disabled && !recording() && !transcribing()}
        selected={recording()}
        busy={transcribing()}
        accessibilityLabel={speakBarName(props.state, props.labels)}
        onPress={() => props.onPress()}
        testID="chat-composer-speak"
        class={`min-w-0 flex-1 flex-row items-center gap-2 rounded-full px-3 transition-colors duration-[180ms] hover:bg-hover active:bg-press focus-visible:bg-hover disabled:opacity-50 ${
          recording() ? "bg-paper" : ""
        }`}
        style={{ height: COMPOSER_CONTROL_SIZE }}
      >
        <View class="size-4 shrink-0 items-center justify-center" testID={`chat-composer-speak-state.${props.state}`}>
          <If
            when={props.state === "idle"}
            else={
              <View
                class={`size-2 rounded-full ${recording() ? "bg-danger" : "bg-status-pending"} ${recording() && !reduceMotion() ? "animate-pulse" : ""}`}
                testID={`chat-composer-speak-dot.${recording() && !reduceMotion() ? "pulsing" : "still"}`}
              />
            }
          >
            <Icon name="PhMicrophone" size={14} color="subtle" />
          </If>
        </View>
        <If when={recording()}>
          <Text class="shrink-0 font-mono text-xs text-(--text-xs) text-subtle" testID="chat-composer-speak-elapsed">
            {props.elapsed}
          </Text>
        </If>
        <Text
          class={`min-w-0 flex-1 text-sm text-(--text-sm) ${previewed() ? "text-foreground" : "text-muted-foreground"} line-clamp-1`}
          testID="chat-composer-speak-text"
        >
          {speakBarText(props.state, props.labels, { narrow: props.narrow, preview: props.preview })}
        </Text>
      </BaseButton>
      <If when={focused()}>
        <View accessibilityElementsHidden class="absolute size-px" style={{ pointerEvents: "none" }} testID="chat-composer-speak-focused" />
      </If>
      <If when={recording()}>
        <Button variant="plain" size="xxs" iconOnly icon="PhX" title={props.labels.discard} onPress={() => props.onCancel()} class="shrink-0 rounded-full" testID="chat-composer-speak-discard" />
      </If>
    </View>
  );
}
