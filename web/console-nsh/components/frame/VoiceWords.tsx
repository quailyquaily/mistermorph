// One side's last words on the voice mode's screen (VoiceMode.tsx): the person's, or the agent's. They
// stay until that side says something new, at WORDS_FADED once they are old.
//
// They stand in a box of a fixed number of lines, on its foot: words that need more lines are cut at
// the top, so the newest are always in view. (A clamped text keeps its first lines; a mask over the
// oldest line would not be drawn on Android.)
//
// New words fade in while the old ones fade out, in the same place. It goes by the turn, not by the
// text: "yes" said twice fades, and a reply that grows while it is written does not.
import { cleanup, createAnimatedValue, effect, signal, Text, untracked, View, type Signal } from "nsh";
import { textPoints } from "../../lib/stores/index.js";
import { MOTION_EASE, MOTION_SLOW, motionMs } from "../motion";

/** What one side said last. */
export interface VoiceModeWords {
  text: string;
  /** Another number each time they say something new; the same while that is still being written. */
  turn: number;
  /** It is old: something was said since, or is being said. */
  past: boolean;
}

export const NO_WORDS: VoiceModeWords = { text: "", turn: 0, past: false };

/** How strong old words are drawn. */
export const WORDS_FADED = 0.45;
/** A line's height at the standard font size, as the text's `leading` class says. */
const LINE = 26;
/** Words that faded out are taken away this long after. */
const OUT_SLACK_MS = 40;
/** When words that went out are taken away, as the mode's own layer is (VoiceMode.tsx's
 *  `voiceModeLeave`). `after` returns what calls it off. A test puts its own here to hold them. */
export const voiceWordsLeave = {
  after(ms: number, done: () => void): () => void {
    const timer = setTimeout(done, ms);
    return () => clearTimeout(timer);
  },
};

/** The words of one turn, drawn over those of the turn before while one fades into the other. */
interface Layer {
  key: number;
  turn: number;
  text: Signal<string>;
  leaving: Signal<boolean>;
  /** It comes in while the mode is on screen: from nothing. */
  enters: boolean;
}

let made = 0;
const layerOf = (words: VoiceModeWords, enters: boolean): Layer => ({ key: ++made, turn: words.turn, text: signal(words.text), leaving: signal(false), enters });

function WordsLayer(props: { layer: Layer; past: () => boolean; class: string; testID: string }) {
  const { layer } = props;
  const strength = () => (layer.leaving() ? 0 : props.past() ? WORDS_FADED : 1);
  let goal = layer.enters ? 0 : untracked(strength);
  const opacity = createAnimatedValue(goal);
  effect(() => {
    const next = strength();
    untracked(() => {
      if (next === goal) return;
      goal = next;
      const ms = motionMs(MOTION_SLOW);
      if (ms <= 0) opacity.set(next);
      else void opacity.timing(next, { duration: ms, easing: MOTION_EASE });
    });
  });
  return (
    <View
      class="absolute inset-x-0 bottom-0"
      style={{ opacity }}
      accessibilityElementsHidden={layer.leaving()}
      testID={layer.leaving() ? `${props.testID}-leaving` : props.testID}
    >
      {/* Its id names how it is drawn: a headless test reads no animated opacity. */}
      <Text
        class={`text-(--text-15) leading-(--leading-26) text-subtle ${props.class}`}
        testID={`${props.testID}.${layer.leaving() ? "leaving" : props.past() ? "faded" : "full"}`}
      >
        {layer.text()}
      </Text>
    </View>
  );
}

export function VoiceWords(props: {
  words: () => VoiceModeWords;
  /** How many lines of them show at most. */
  lines: number;
  /** The text's own classes: the side it stands on. */
  class: string;
  testID: string;
}) {
  // The last one is what they said last; those before it fade out.
  const layers = signal<Layer[]>([layerOf(untracked(props.words), false)]);
  // Calls off taking words away that still fade out.
  const stays = new Set<() => void>();
  cleanup(() => stays.forEach((stay) => stay()));
  effect(() => {
    const words = props.words();
    untracked(() => {
      const last = layers()[layers().length - 1];
      if (last.turn === words.turn) {
        last.text.set(words.text);
        return;
      }
      const ms = motionMs(MOTION_SLOW);
      if (ms <= 0) {
        layers.set([layerOf(words, false)]);
        return;
      }
      last.leaving.set(true);
      layers.update((all) => [...all, layerOf(words, true)]);
      const stay = voiceWordsLeave.after(ms + OUT_SLACK_MS, () => {
        stays.delete(stay);
        layers.update((all) => all.filter((layer) => layer !== last));
      });
      stays.add(stay);
    });
  });
  return (
    <View class="w-full overflow-hidden" style={{ height: textPoints(LINE) * props.lines }} testID={`${props.testID}-box`}>
      <Each of={layers()} key={(layer) => layer.key}>
        {(layer) => <WordsLayer layer={layer()} past={() => props.words().past} class={props.class} testID={props.testID} />}
      </Each>
    </View>
  );
}
