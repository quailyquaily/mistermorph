// The voice mode: a voice conversation (components/chat/voiceConversation.ts) takes the whole
// window. It is a quiet page with one old visualization in the middle of it (VoiceVisuals.tsx: a
// vector scope, an oscilloscope or ridgelines, as this device chose in Settings), which shows what
// the conversation does:
//
//   listening      it is almost still: the room barely stirs it
//   hearing        it moves with the person's voice
//   transcribing   no sound: it takes its slow thinking shape
//   thinking       the same, in the agent's colour
//   speaking       it moves with the agent's voice
//
// Its colour says whose turn it is. Under it stand what the conversation does now, as a section's
// kicker, and both sides' last words (VoiceWords.tsx): the person's at the right, the agent's at the
// left. Nothing here takes a press but the cross, an outlined button, which ends the conversation:
// the person cuts the agent off by speaking.
//
// The mode comes in and goes out as one motion (`inness`): the page fades in while the visual grows
// the last of its way into place and the words rise, and it all goes back out the same way,
// quicker. While it goes out the layer stays drawn with what it said last, and takes no press.
//
// The chat page says when a conversation runs (pages/chat/chatController.ts), as it does for the
// incognito bar; the layer lies over the frame (components/Shell.tsx).
import { cleanup, createAnimatedValue, effect, safeArea, signal, Text, untracked, View } from "nsh";
import { voiceVisualState } from "../../lib/stores/index.js";
import { MOTION_EASE, MOTION_EXIT_EASE, motionMs } from "../motion";
import { CircleButton } from "../ui";
import { VISUAL_CENTRE_Y, VoiceVisual } from "./VoiceVisuals";
import { NO_WORDS, VoiceWords, type VoiceModeWords } from "./VoiceWords";

export interface VoiceModeModel {
  /** The conversation's state: "starting", "listening", "hearing", "transcribing", "thinking" or "speaking"; "off" (or "") once it is over. */
  state: () => string;
  /** How loud the conversation is, 0 to 1: the person while they are heard, the agent while it speaks. */
  level: () => number;
  /** What the conversation does now, in words. */
  status: () => string;
  /** What the person said last, and the agent's last reply, as far as it is written. */
  userWords: () => VoiceModeWords;
  agentWords: () => VoiceModeWords;
  endLabel: () => string;
  end: () => void;
}

interface Shown extends VoiceModeModel {
  owner: object;
}

const shown = signal<Shown | null>(null);

/** Whether the voice mode is on screen. */
export const voiceModeShown = () => shown() !== null;

/** `owner`'s page is in a voice conversation (`model`), or no longer is. */
export function showVoiceMode(owner: object, model: VoiceModeModel | null) {
  const current = untracked(shown);
  const next = model ? (current?.owner === owner ? current : { owner, ...model }) : current?.owner === owner ? null : current;
  if (next !== current) shown.set(next);
}

/* ---------- the layer ---------- */

/** The mode coming in: a whole window changes, so longer than a dialog's settle. */
export const VOICE_MODE_IN_MS = 360;
/** The mode going out, on MOTION_EXIT_EASE: quicker, as what goes away is. */
export const VOICE_MODE_OUT_MS = 220;
/** The layer is taken away this long after its way out ends: its last frame is drawn first. */
const OUT_SLACK_MS = 40;
/** When the layer that went out is taken away: a timer (not the animation's end: an idle app may
 *  draw no frame, and the layer must go all the same). `after` returns what calls it off. A test
 *  puts its own here to hold the layer on its way out. */
export const voiceModeLeave = {
  after(ms: number, done: () => void): () => void {
    const timer = setTimeout(done, ms);
    return () => clearTimeout(timer);
  },
};
/** The visual's size while the mode is out: it grows the last of its way into place. */
const VISUAL_FROM = 0.94;
/** How far under their place the words wait, in points. */
const WORDS_FROM = 14;
/** How many lines of the person's words show, and of the agent's. */
const USER_LINES = 2;
const AGENT_LINES = 3;

/** The states of the person's turn; the others are the agent's, or nobody's yet. */
const personsTurn = (state: string) => state === "hearing" || state === "transcribing";

/** What the conversation's model says, kept as it was before the conversation was over: the page
 *  still reads the same while it goes out. */
function kept<T>(read: (model: Shown) => T, nothing: T) {
  let last = nothing;
  return () => {
    const model = shown();
    const state = model?.state() ?? "";
    if (model && state && state !== "off") last = read(model);
    return last;
  };
}

export function VoiceMode() {
  // The layer is drawn from the moment a conversation starts until it has gone out; `inness` is how
  // far in it is: 0 out, 1 in. A conversation that starts again on the way out turns it back from
  // where it is.
  const drawn = signal(untracked(shown) !== null);
  const leaving = signal(false);
  const inness = createAnimatedValue(untracked(shown) !== null ? 1 : 0);
  let was = untracked(shown) !== null;
  // Calls off taking the layer away (`voiceModeLeave`).
  let stay: (() => void) | undefined;
  cleanup(() => stay?.());
  effect(() => {
    const on = shown() !== null;
    untracked(() => {
      if (on === was) return;
      was = on;
      stay?.();
      stay = undefined;
      if (on) {
        leaving.set(false);
        drawn.set(true);
        const ms = motionMs(VOICE_MODE_IN_MS);
        if (ms <= 0) inness.set(1);
        else void inness.timing(1, { duration: ms, easing: MOTION_EASE });
        return;
      }
      const ms = motionMs(VOICE_MODE_OUT_MS);
      if (ms <= 0) {
        inness.set(0);
        drawn.set(false);
        return;
      }
      leaving.set(true);
      void inness.timing(0, { duration: ms, easing: MOTION_EXIT_EASE });
      stay = voiceModeLeave.after(ms + OUT_SLACK_MS, () => {
        leaving.set(false);
        drawn.set(false);
      });
    });
  });
  const state = kept((model) => model.state(), "");
  const status = kept((model) => model.status(), "");
  const userWords = kept((model) => model.userWords(), NO_WORDS);
  const agentWords = kept((model) => model.agentWords(), NO_WORDS);
  const endLabel = kept((model) => model.endLabel(), "");

  return (
    <If when={drawn()}>
      <View
        class="absolute inset-0 bg-paper"
        accessibilityElementsHidden={leaving()}
        style={{ opacity: inness, pointerEvents: leaving() ? "none" : "auto" }}
        testID={leaving() ? "voice-mode-leaving" : "voice-mode"}
      >
        {/* The visual grows about its own centre. It goes up by the system's bar at the foot as the
            words do, so it stands as far over them on a phone with one. */}
        <View
          class="absolute inset-x-0"
          style={{
            top: -safeArea().bottom,
            bottom: safeArea().bottom,
            pointerEvents: "none",
            transformOrigin: ["50%", `${VISUAL_CENTRE_Y * 100}%`],
            transform: [{ scale: inness.interpolate({ inputRange: [0, 1], outputRange: [VISUAL_FROM, 1] }) }],
          }}
        >
          <VoiceVisual visual={() => voiceVisualState.visual} state={state} level={() => shown()?.level() ?? 0} alt={() => personsTurn(state())} />
        </View>
        <View
          class="absolute inset-x-0 bottom-0 items-center gap-3 px-6"
          style={{
            paddingBottom: safeArea().bottom + 32,
            transform: [{ translateY: inness.interpolate({ inputRange: [0, 1], outputRange: [WORDS_FROM, 0] }) }],
          }}
        >
          {/* What the conversation does now, as a section's kicker, without the sentence's dots. */}
          <Text class="font-mono text-(--text-10-5) font-medium uppercase tracking-[0.16em] text-muted-foreground" testID="voice-mode-status">
            {status().replace(/[.…。]+$/, "")}
          </Text>
          {/* Both sides' last words, as a chat has them. */}
          <View class="w-full max-w-[520px] gap-2">
            <VoiceWords words={userWords} lines={USER_LINES} class="text-right" testID="voice-mode-user-words" />
            <VoiceWords words={agentWords} lines={AGENT_LINES} class="text-left" testID="voice-mode-agent-words" />
          </View>
          <CircleButton variant="outlined" size="lg" icon="PhX" iconSize={16} iconColor="muted-foreground" title={endLabel()} onPress={() => untracked(shown)?.end()} testID="voice-mode-end" />
        </View>
      </View>
    </If>
  );
}
