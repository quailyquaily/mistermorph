// The voice mode: a voice conversation (components/chat/voiceConversation.ts) takes the whole
// window. It shows the brand's mark at work (design/DESIGN.md §3 and §6): a field of pixel rows
// that something invisible bends. The ghost is never drawn; each state is a way it disturbs the
// field:
//
//   listening   the bend holds still, shallow
//   hearing     the person's voice runs along the pixel rows, in toward the ghost
//   thinking    the bend deepens and relaxes (0.2 ↔ 0.6 every 3.2 s: Kangae)
//   speaking    the ghost swells with the agent's voice and its rows pulse from the middle outward
//   (ending)    the rows straighten as the ghost leaves
//
// Under the field stand what the conversation does now and the words: what the person said, then
// the reply as it is said. A press on the field ends the person's turn or cuts the agent off; the
// cross ends the conversation.
//
// The field is one Canvas drawing whose coordinates are animated values, so it moves natively,
// without JS per frame; the conversation only sets where those values go, about ten times a
// second. The chat page says when a conversation runs (pages/chat/chatController.ts), as it does
// for the incognito bar; the layer lies over the frame (components/Shell.tsx).
import type { AnimatedNode, CanvasRenderingContext2D } from "nsh";
import { Canvas, cleanup, createAnimatedValue, Easing, effect, reduceMotion, safeArea, signal, Text, token, untracked, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { MOTION_SLOW, motionMs } from "../motion/tokens";
import { CircleButton, Icon, StatusMark } from "../ui";

export interface VoiceModeModel {
  /** The conversation's state: "starting", "listening", "hearing", "transcribing", "thinking" or "speaking". */
  state: () => string;
  /** How loud the conversation is, 0 to 1: the person while they are heard, the agent while it speaks. */
  level: () => number;
  /** Who is talked with. */
  name: () => string;
  /** What the conversation does now, in words. */
  status: () => string;
  /** What a press on the field does now, in words; "" when it does nothing. */
  hint: () => string;
  /** The words on screen: what the person said, or the reply. */
  words: () => string;
  endLabel: () => string;
  interrupt: () => void;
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

/* ---------- the field ---------- */

// The ghost's centre, as a share of the height, and its radius: the smaller of these shares of
// the width and the height.
const CENTRE_Y = 0.39;
const RADIUS_OF_WIDTH = 0.3;
const RADIUS_OF_HEIGHT = 0.2;
// Rows stand a twelfth of the radius apart (10 points at least) and reach this far past it.
const ROWS_IN_RADIUS = 12;
const ROWS_REACH = 1.32;
// A pixel run and the room to the next (DESIGN.md's raster), and a smooth line's width.
const RUN = 5;
const PITCH = 10;
const RUN_HEIGHT = 1.5;
const LINE_WIDTH = 1.6;
// How the bend falls off from the ghost's middle to its rim (DESIGN.md's `power`).
const POWER = 1.3;
// The bend at rest, and how much the voice heard or spoken adds to it.
const PULL_IDLE = 0.22;
const PULL_HEARING = 0.16;
const PULL_SPEAKING = 0.12;
const PULL_SPOKEN = 0.3;
const BREATH = [0.2, 0.6, 0.2];
const BREATH_MS = 3200;
// A voice heard: waves along the rows within this of the ghost's rim, this high at most, this long.
const WAVE_REACH = 230;
const WAVE_HEIGHT = 6;
const WAVE_LENGTH = 125;
const WAVE_MS = 630;
// The agent's voice: the ghost's pull reaches this much further (`SWELL` of the radius), and its
// rows pulse one after another from the middle, each this far behind the one before.
const SWELL = 1.28;
const SWELL_PULL = 0.5;
const PULSE = 0.16;
const PULSE_MS = 900;
const PULSE_LAG = 0.55;
// How fast the field follows the voice: a level stands for a tenth of a second.
const FOLLOW_MS = 120;

const TURN = Math.PI * 2;
/** A sine and a cosine of a value that runs 0..1 once a period. */
function waveOf(phase: AnimatedNode) {
  const at = Array.from({ length: 33 }, (_, i) => i / 32);
  return {
    sin: phase.interpolate({ inputRange: at, outputRange: at.map((x) => Math.sin(x * TURN)) }),
    cos: phase.interpolate({ inputRange: at, outputRange: at.map((x) => Math.cos(x * TURN)) }),
  };
}

const smooth = (value: number) => {
  const x = Math.max(0, Math.min(1, value));
  return x * x * (3 - 2 * x);
};

/** A colour with its alpha times `share`. */
function faded(color: string, share: number) {
  const hex = color.trim();
  if (!/^#[0-9a-f]{6}([0-9a-f]{2})?$/i.test(hex)) return color;
  const alpha = Math.round((hex.length === 9 ? parseInt(hex.slice(7), 16) : 255) * Math.max(0, Math.min(1, share)));
  return `${hex.slice(0, 7)}${alpha.toString(16).padStart(2, "0")}`;
}

function Field(props: { state: () => string; level: () => number }) {
  const still = untracked(reduceMotion);
  // How deep the ghost bends the rows; how far its pull reaches beyond its rim (0..1); how high
  // the waves of a voice heard are (0..1); how much its rows pulse (0..1).
  const pull = createAnimatedValue(0);
  const swell = createAnimatedValue(0);
  const wave = createAnimatedValue(0);
  const pulse = createAnimatedValue(0);
  const wavePhase = createAnimatedValue(0);
  const pulsePhase = createAnimatedValue(0);
  if (!still) {
    void wavePhase.keyframes([0, 1], { duration: WAVE_MS, easing: Easing.linear, iterations: "infinite" });
    void pulsePhase.keyframes([0, 1], { duration: PULSE_MS, easing: Easing.linear, iterations: "infinite" });
  }
  const waves = waveOf(wavePhase);
  const pulses = waveOf(pulsePhase);
  const waveSin = wave.mul(waves.sin);
  const waveCos = wave.mul(waves.cos);
  const pulseSin = pulse.mul(pulses.sin);
  const pulseCos = pulse.mul(pulses.cos);

  const go = (value: typeof pull, to: number, duration = FOLLOW_MS) => {
    if (still || duration <= 0) value.set(to);
    else void value.timing(to, { duration, easing: Easing.out(Easing.ease) });
  };
  // The state last drawn for: breathing starts once, and a change of state moves slowly.
  let was = "";
  effect(() => {
    const state = props.state();
    const level = Math.max(0, Math.min(1, props.level()));
    untracked(() => {
      const changed = state !== was;
      was = state;
      const pace = changed ? motionMs(MOTION_SLOW) : FOLLOW_MS;
      const thinking = state === "thinking" || state === "transcribing";
      if (thinking) {
        if (changed) {
          // It breathes from the shallow end, once it has got there.
          if (still) pull.set(0.4);
          else
            void pull.timing(BREATH[0], { duration: pace, easing: Easing.out(Easing.ease) }).then((done) => {
              if (done.finished && was === state) void pull.keyframes(BREATH, { duration: BREATH_MS, iterations: "infinite" });
            });
        }
      } else if (state === "hearing") go(pull, PULL_IDLE + PULL_HEARING * level, pace);
      else if (state === "speaking") go(pull, PULL_IDLE + PULL_SPEAKING + PULL_SPOKEN * level, pace);
      else go(pull, PULL_IDLE, pace);
      go(wave, state === "hearing" ? level : 0, pace);
      go(swell, state === "speaking" ? level : 0, pace);
      go(pulse, state === "speaking" ? 0.4 + 0.6 * level : 0, pace);
    });
  });
  // The ghost arrives as the mode opens; it leaves with the layer's fade (below).
  cleanup(() => {
    for (const value of [pull, swell, wave, pulse, wavePhase, pulsePhase]) void value.stop();
  });

  const draw = (cx: CanvasRenderingContext2D, size: { width: number; height: number }) => {
    const { width, height } = size;
    if (width <= 0 || height <= 0) return;
    const ink = String(token("primary"));
    const raster = String(token("blue-lighter"));
    const mx = width / 2;
    const my = Math.round(height * CENTRE_Y);
    const radius = Math.min(width * RADIUS_OF_WIDTH, height * RADIUS_OF_HEIGHT);
    const wide = radius * SWELL;
    const gap = Math.max(10, radius / ROWS_IN_RADIUS);
    const rows = Math.floor((radius * ROWS_REACH) / gap);
    cx.lineCap = "round";
    cx.lineJoin = "round";
    cx.lineWidth = LINE_WIDTH;
    for (let i = -rows; i <= rows; i += 1) {
      const dy = i * gap;
      const y = my + dy;
      // Rows fade toward the field's top and bottom, and each toward the window's sides.
      const fade = 1 - Math.pow(Math.abs(i) / (rows + 1), 2.2);
      const half = Math.abs(dy) < radius ? Math.sqrt(radius * radius - dy * dy) : 0;
      // How far the wider pull of a speaking ghost moves a point of this row, per unit of swell.
      const swollen = (x: number) => {
        const q = Math.max(0, 1 - ((x - mx) * (x - mx) + dy * dy) / (wide * wide));
        return -dy * SWELL_PULL * Math.pow(q, POWER);
      };
      // Rows nearer the middle carry more of a voice heard.
      const near = Math.exp((-(dy * dy) / (radius * radius)) * 0.9);

      // Outside the ghost: pixel runs.
      for (let x = i & 1 ? 0 : RUN; x < width; x += PITCH) {
        const mid = x + RUN / 2;
        const d = Math.abs(mid - mx);
        if (half > 0 && d < half + RUN) continue;
        cx.fillStyle = faded(raster, fade * smooth((width / 2 - d) / (width * 0.14)));
        const out = d - half;
        if (i === 0 || out > WAVE_REACH) {
          cx.fillRect(x, y - RUN_HEIGHT / 2, RUN, RUN_HEIGHT);
          continue;
        }
        // Near the ghost a run rides the voice heard (a wave travelling inward, still at the
        // rim), and is drawn in by a speaking ghost's wider pull.
        const rim = smooth((Math.hypot(mid - mx, dy) - radius) / 90);
        const high = WAVE_HEIGHT * near * rim;
        const angle = (d / WAVE_LENGTH) * TURN + i * 0.6;
        const moved = swollen(mid);
        let at: AnimatedNode | number = y - RUN_HEIGHT / 2;
        if (high > 0.05) at = waveSin.mul(high * Math.cos(angle)).add(waveCos.mul(high * Math.sin(angle))).add(at);
        if (Math.abs(moved) > 0.05) at = swell.mul(moved).add(at);
        cx.fillRect(x, at, RUN, RUN_HEIGHT);
      }
      if (half < 2) continue;

      // Inside: one smooth line, drawn in toward the middle row, which never bends. A speaking
      // ghost's rows pulse one after another from the middle outward.
      const lag = Math.abs(i) * PULSE_LAG;
      const bend = i === 0 ? null : pull.add(pulseCos.mul(PULSE * Math.sin(lag))).sub(pulseSin.mul(PULSE * Math.cos(lag)));
      cx.strokeStyle = faded(ink, Math.max(0.35, fade));
      cx.beginPath();
      const steps = Math.max(2, Math.ceil((half * 2) / 6));
      for (let step = 0; step <= steps; step += 1) {
        const x = mx - half + (half * 2 * step) / steps;
        const q = Math.max(0, 1 - ((x - mx) * (x - mx) + dy * dy) / (radius * radius));
        const drawn = -dy * Math.pow(q, POWER);
        const moved = swollen(x);
        let at: AnimatedNode | number = y;
        if (bend && Math.abs(drawn) > 0.02) at = bend.mul(drawn).add(at);
        if (Math.abs(moved) > 0.05) at = typeof at === "number" ? swell.mul(moved).add(at) : at.add(swell.mul(moved));
        if (step === 0) cx.moveTo(x, at);
        else cx.lineTo(x, at);
      }
      cx.stroke();
    }
  };

  return <Canvas accessibilityElementsHidden class="absolute inset-0" style={{ pointerEvents: "none" }} draw={draw} testID="voice-mode-field" />;
}

/* ---------- the layer ---------- */

/** The status mark by state: filled while the conversation hears or speaks, waiting while it thinks. */
function markState(state: string) {
  if (state === "thinking" || state === "transcribing" || state === "starting") return "pending";
  return "on";
}

export function VoiceMode() {
  return (
    <If when={shown() !== null}>
      <View class="absolute inset-0 bg-paper" testID="voice-mode">
        <Field state={() => shown()?.state() ?? ""} level={() => shown()?.level() ?? 0} />
        {/* The field takes the press: it ends the person's turn, or cuts the agent off. */}
        <BaseButton
          onPress={() => untracked(shown)?.interrupt()}
          accessibilityLabel={shown()?.hint() || shown()?.status() || ""}
          class="absolute inset-x-0 top-[10%] h-[60%]"
          testID={`voice-mode-mark.${shown()?.state() ?? ""}`}
        />
        <View class="absolute inset-x-0 top-0 items-center px-6" style={{ paddingTop: safeArea().top + 24, pointerEvents: "none" }}>
          <Text class="font-mono text-(--text-10-5) font-medium uppercase tracking-[0.16em] text-muted-foreground" style={{ numberOfLines: 1 }}>
            {shown()?.name() ?? ""}
          </Text>
        </View>
        <View class="absolute inset-x-0 bottom-0 items-center gap-3.5 px-6" style={{ paddingBottom: safeArea().bottom + 28 }}>
          <View class="flex-row items-center gap-2">
            <StatusMark state={markState(shown()?.state() ?? "")} size={7} />
            <Text class="font-mono text-xs text-(--text-xs) font-medium uppercase tracking-[0.12em] text-foreground" testID="voice-mode-status">
              {`[${(shown()?.status() ?? "").replace(/[.…。]+$/, "")}]`}
            </Text>
          </View>
          <Text class="h-4 text-xs text-(--text-xs) text-muted-foreground">{shown()?.hint() || " "}</Text>
          {/* The words: three lines at most, the newest kept in view by the page that gives them. */}
          <View class="h-[78px] max-w-[560px]">
            <Text class="text-center text-(--text-15) leading-(--leading-26) text-foreground" style={{ numberOfLines: 3 }} testID="voice-mode-words">
              {shown()?.words() ?? ""}
            </Text>
          </View>
          <CircleButton variant="danger" size="lg" title={shown()?.endLabel() ?? ""} onPress={() => untracked(shown)?.end()} testID="voice-mode-end">
            <View>
              <Icon name="PhX" size={18} color="on-accent" />
            </View>
          </CircleButton>
        </View>
      </View>
    </If>
  );
}
