// What moves on the voice mode's screen (VoiceMode.tsx): one of three old visualizations, as this
// device chose (lib/stores/voiceVisualStore.js).
//
//   vector scope   a closed glowing line: a ring the voices shake out of round; while there is work
//                  and no sound, a Lissajous figure (2:3) that turns once every 3.2 s
//   oscilloscope   one glowing trace across a graticule: it waves with the voices; while there is
//                  work and no sound, a slow sine runs along it
//   ridgelines     stacked traces, as in a 1970s pulsar chart: every 160 ms a new line rises, as
//                  high as the sound is loud then, and the others move on and fade. The person's
//                  rise at the front and move up; the agent's rise at the back and move down
//
// The shape says whether there is sound or work, the colour whose turn it is: the person's while
// they are heard and while their words are made text, else the agent's. So what they said being
// made text and the agent thinking have one shape and two colours.
//
// None of them draws the sound's wave: a host reports how loud the sound is and nothing more, so
// the level only says how far the shapes go.
//
// Each is drawn again every frame from plain numbers (`createMotion`): where the waves are comes
// from the time, so a late frame moves nothing slower, and the level goes through two followers
// one after the other, so neither it nor its speed jumps. What does not move (a graticule) is a
// canvas of its own, drawn once.
//
// Not as Canvas paths whose points are animated values, which would move without JS: a visual
// needs a thousand of them and more, and the web runtime sends every living derived value along
// with each new one, so making them took as long as the square of their number: the mode opened
// after one to two seconds in which the page stood still (PORTING.md).
import type { CanvasRenderingContext2D } from "nsh";
import { Canvas, cleanup, reduceMotion, signal, token, untracked, View } from "nsh";
import { mix, withAlpha } from "../motion/color";

export interface VoiceVisualProps {
  /** The conversation's state: "starting", "listening", "hearing", "transcribing", "thinking" or "speaking". */
  state: () => string;
  /** How loud the conversation is, 0 to 1: the person while they are heard, the agent while it speaks. */
  level: () => number;
  /** Whether it is the person's turn, which is drawn in the other colour. */
  alt: () => boolean;
}

type Size = { width: number; height: number };

const TURN = Math.PI * 2;
/** Where a visual's middle stands, as a share of the page's height (the mode grows it about there). */
export const VISUAL_CENTRE_Y = 0.38;
const CENTRE_Y = VISUAL_CENTRE_Y;
// A trace's width, and its glow (a blur in points, at this strength).
const TRACE_WIDTH = 1.5;
const GLOW = 5;
const GLOW_STRENGTH = 0.55;
// The oscilloscope and the ridgelines fade out over this share of their width at either side.
const FADE = 0.26;
// The colours of a trace and its glow: the theme's accent, and the one of the person's turn.
const COLOR = "blue";
const ALT_COLOR = "chart-5";

const thinks = (state: string) => state === "thinking" || state === "transcribing";
const sounds = (state: string) => state === "listening" || state === "hearing" || state === "speaking";
/** The agent's turn: its ridgelines move down. */
const agents = (state: string) => state === "thinking" || state === "speaking";

/* ---------- the motion ---------- */

// The level is followed twice over: a first follower goes toward it, a second toward the first,
// each this fast (the time in which it covers 63% of the way), up and down. The level comes in
// steps about ten times a second; after two followers neither the value nor its speed jumps.
const RISE_MS = 70;
const FALL_MS = 150;
// A voice's peaks are small: the level's root is taken, times this.
const LOUDEST = 1.05;
// While nobody speaks yet, only this much of it shows: the room's noise is not speech.
const LISTENING_SHARE = 0.25;
// How long a visual takes to become its thinking shape and back, to change its colour, and for the
// ridgelines to turn round (ms).
const MORPH_MS = 480;
// Where the level stands with reduced motion while something sounds.
const STILL_SOUND = 0.5;
// A frame that comes late counts as this long at most: after the page was out of sight the motion
// goes on from where it was.
const FRAME_MOST_MS = 100;

const clock = () => (typeof performance !== "undefined" ? performance.now() : Date.now());
const share = (dt: number, ms: number) => 1 - Math.exp(-dt / ms);
const inOut = (x: number) => (x < 0.5 ? 2 * x * x : 1 - 2 * (1 - x) * (1 - x));
/** `x`, which goes between 0 and 1 in MORPH_MS, `dt` later on its way to 1 (`on`) or to 0. */
const toward = (x: number, on: boolean, dt: number) => (on ? Math.min(1, x + dt / MORPH_MS) : Math.max(0, x - dt / MORPH_MS));

/**
 * What a visual draws from. `now()` is the motion's time in ms: a draw reads it first, and so draws
 * again each frame. `loud()` is how loud it is (0..1, smoothed), `thought()` how much of the shape
 * is the one of work without sound (0..1, eased), `ink()` the trace's colour, which goes from one
 * turn's to the other's, and `travel()` how far the ridgelines have moved up, in ms of their full
 * speed: less again as they move down. With reduced motion nothing runs: the time stands at 0, the
 * others say the state's still shape and colour, and a draw runs again when the state changes.
 */
function createMotion(props: VoiceVisualProps) {
  const still = untracked(reduceMotion);
  const frame = signal(0);
  let time = 0;
  let near = 0;
  let loud = 0;
  let morph = 0;
  // Whose colour it is (0 the agent's, 1 the person's), which way the ridgelines move (0 up, 1 down)
  // and how far they have: as they stand when the visual comes on screen, then eased.
  let person = untracked(props.alt) ? 1 : 0;
  let down = agents(untracked(props.state)) ? 1 : 0;
  let travel = 0;
  if (!still) {
    let last = clock();
    let request = 0;
    const step = () => {
      const now = clock();
      const dt = Math.max(0, Math.min(FRAME_MOST_MS, now - last));
      last = now;
      time += dt;
      const state = untracked(props.state);
      const level = Math.max(0, Math.min(1, Number(untracked(props.level)) || 0));
      const raw = sounds(state) ? Math.min(1, LOUDEST * Math.sqrt(level)) * (state === "listening" ? LISTENING_SHARE : 1) : 0;
      near += (raw - near) * share(dt, raw > near ? RISE_MS : FALL_MS);
      loud += (near - loud) * share(dt, near > loud ? RISE_MS : FALL_MS);
      morph = toward(morph, thinks(state), dt);
      person = toward(person, untracked(props.alt), dt);
      down = toward(down, agents(state), dt);
      travel += dt * (1 - 2 * inOut(down));
      frame.set(time);
      request = requestAnimationFrame(step);
    };
    request = requestAnimationFrame(step);
    cleanup(() => cancelAnimationFrame(request));
  }
  return {
    still,
    now: () => (still ? 0 : frame()),
    loud: () => {
      if (!still) return loud;
      const state = props.state();
      return state === "hearing" || state === "speaking" ? STILL_SOUND : 0;
    },
    thought: () => (still ? (thinks(props.state()) ? 1 : 0) : inOut(morph)),
    ink: () => mix(String(token(COLOR)), String(token(ALT_COLOR)), still ? (props.alt() ? 1 : 0) : inOut(person)),
    travel: () => travel,
    /** The conversation's state, without drawing again for it. */
    state: () => untracked(props.state),
  };
}

/** `color`, fading to nothing at the left and the right of `from`..`to`. */
function sidesFaded(cx: CanvasRenderingContext2D, color: string, from: number, to: number) {
  const paint = cx.createLinearGradient(from, 0, to, 0);
  paint.addColorStop(0, withAlpha(color, 0));
  paint.addColorStop(FADE, color);
  paint.addColorStop(1 - FADE, color);
  paint.addColorStop(1, withAlpha(color, 0));
  return paint;
}

/* ---------- the vector scope ---------- */

// The graticule: a circle with a cross, its radius the smallest of these shares of the page's
// width and height and of `RADIUS_MOST`.
const RADIUS_OF_WIDTH = 0.3;
const RADIUS_OF_HEIGHT = 0.19;
const RADIUS_MOST = 150;
// The trace, in radii of the graticule. The ring at rest; how much the loudest sound widens it;
// and how far the waves then push it in and out.
const REST = 0.46;
const GROW = 0.075;
const SHAKE = 0.31;
// Three waves run round the ring, with 3, 5 and 8 crests. The first goes round in `ROUND_A` ms; the
// other two go the other way and on, 2 and 3 times in `ROUND_B` ms.
const ROUND_A = 1570;
const ROUND_B = 2090;
// The figure of a thought: x swings 2 times while y swings 3, this wide, and it turns once in
// `THOUGHT_MS`.
const FIGURE = 0.66;
const THOUGHT_MS = 3200;
const RING_POINTS = 120;
const RING = Array.from({ length: RING_POINTS }, (_, i) => {
  const a = (i / RING_POINTS) * TURN;
  return { a, cos: Math.cos(a), sin: Math.sin(a), figure: FIGURE * Math.sin(3 * a) };
});

function scopeFrame(size: Size) {
  return {
    radius: Math.round(Math.min(size.width * RADIUS_OF_WIDTH, size.height * RADIUS_OF_HEIGHT, RADIUS_MOST)),
    mx: Math.round(size.width / 2) + 0.5,
    my: Math.round(size.height * CENTRE_Y) + 0.5,
  };
}

function VectorScope(props: VoiceVisualProps) {
  const motion = createMotion(props);

  // The graticule, in the page's faintest line.
  const graticule = (cx: CanvasRenderingContext2D, size: Size) => {
    if (size.width <= 0 || size.height <= 0) return;
    const { radius, mx, my } = scopeFrame(size);
    cx.lineWidth = 1;
    cx.strokeStyle = String(token("line-soft"));
    cx.beginPath();
    cx.arc(mx, my, radius, 0, TURN);
    cx.moveTo(mx - radius, my);
    cx.lineTo(mx + radius, my);
    cx.moveTo(mx, my - radius);
    cx.lineTo(mx, my + radius);
    cx.stroke();
  };

  // The trace, in the colour of whose turn it is.
  const trace = (cx: CanvasRenderingContext2D, size: Size) => {
    const t = motion.now();
    if (size.width <= 0 || size.height <= 0) return;
    const { radius, mx, my } = scopeFrame(size);
    const loud = motion.loud();
    const thought = motion.thought();
    const ring = 1 - thought;
    const rest = REST + loud * GROW;
    const shake = loud * SHAKE;
    const roundA = (t / ROUND_A) * TURN;
    const roundB = (t / ROUND_B) * TURN;
    const turning = (t / THOUGHT_MS) * TURN;
    const ink = motion.ink();
    cx.translate(mx, my);
    cx.lineWidth = TRACE_WIDTH;
    cx.lineJoin = "round";
    cx.strokeStyle = ink;
    cx.shadowColor = withAlpha(ink, GLOW_STRENGTH);
    cx.shadowBlur = GLOW;
    cx.beginPath();
    for (let i = 0; i < RING_POINTS; i += 1) {
      const { a, cos, sin, figure } = RING[i];
      const waves = shake ? 0.5 * Math.sin(3 * a + roundA) + 0.3 * Math.sin(5 * a - 2 * roundB) + 0.2 * Math.sin(8 * a + 3 * roundB) : 0;
      const r = (shake * waves + rest) * ring;
      const x = radius * (r * cos + (thought ? thought * FIGURE * Math.sin(2 * a + turning) : 0));
      const y = radius * (r * sin + thought * figure);
      if (i === 0) cx.moveTo(x, y);
      else cx.lineTo(x, y);
    }
    cx.closePath();
    cx.stroke();
  };

  return (
    <>
      <Canvas accessibilityElementsHidden class="absolute inset-0" draw={graticule} />
      <Canvas accessibilityElementsHidden class="absolute inset-0" draw={trace} testID="voice-mode-visual.vector" />
    </>
  );
}

/* ---------- the oscilloscope ---------- */

// The screen: as wide as the smaller of this share of the page's width and `SCREEN_MOST`, with
// 8 divisions across and 4 up, each `DIVISION` high.
const SCREEN_OF_WIDTH = 0.86;
const SCREEN_MOST = 560;
const DIVISION = 34;
const TICKS = 40;
// The trace swings this far (points) for the loudest sound, and this far while the agent thinks.
const SWING = 58;
const THOUGHT_SWING = 20;
// A voice's trace: three waves run along it (about 5, 8 and 15 across the screen). The first
// passes in `WAVE_A` ms; the other two pass the other way and on, 2 and 3 times in `WAVE_B` ms.
// A slower beat (`BEAT` ms) swells and thins them as it runs along.
const WAVE_A = 700;
const WAVE_B = 930;
const BEAT = 3140;
const TRACE_POINTS = 144;

function screenFrame(size: Size) {
  const w = Math.round(Math.min(size.width * SCREEN_OF_WIDTH, SCREEN_MOST));
  return { w, left: Math.round((size.width - w) / 2), my: Math.round(size.height * CENTRE_Y) + 0.5 };
}

function Oscilloscope(props: VoiceVisualProps) {
  const motion = createMotion(props);

  // The graticule. Everything fades out to the left and the right: it, and the trace.
  const graticule = (cx: CanvasRenderingContext2D, size: Size) => {
    if (size.width <= 0 || size.height <= 0) return;
    const { w, left, my } = screenFrame(size);
    cx.translate(0, my);
    cx.lineWidth = 1;
    cx.strokeStyle = sidesFaded(cx, String(token("line-faint")), left, left + w);
    cx.beginPath();
    for (let row = -2; row <= 2; row += 1) {
      if (row === 0) continue;
      cx.moveTo(left, row * DIVISION);
      cx.lineTo(left + w, row * DIVISION);
    }
    for (let column = 1; column < 8; column += 1) {
      const x = Math.round(left + (w * column) / 8) + 0.5;
      cx.moveTo(x, -2 * DIVISION);
      cx.lineTo(x, 2 * DIVISION);
    }
    cx.stroke();
    cx.strokeStyle = sidesFaded(cx, String(token("line-soft")), left, left + w);
    cx.beginPath();
    cx.moveTo(left, 0);
    cx.lineTo(left + w, 0);
    for (let tick = 1; tick < TICKS; tick += 1) {
      const x = Math.round(left + (w * tick) / TICKS) + 0.5;
      cx.moveTo(x, -2.5);
      cx.lineTo(x, 2.5);
    }
    cx.stroke();
  };

  const trace = (cx: CanvasRenderingContext2D, size: Size) => {
    const t = motion.now();
    if (size.width <= 0 || size.height <= 0) return;
    const { w, left, my } = screenFrame(size);
    const loud = motion.loud();
    const thought = motion.thought();
    const waveA = (t / WAVE_A) * TURN;
    const waveB = (t / WAVE_B) * TURN;
    const beat = (t / BEAT) * TURN;
    const slow = (t / THOUGHT_MS) * TURN;
    const ink = motion.ink();
    cx.translate(0, my);
    cx.lineWidth = TRACE_WIDTH;
    cx.lineJoin = "round";
    cx.lineCap = "round";
    cx.strokeStyle = sidesFaded(cx, ink, left, left + w);
    cx.shadowColor = withAlpha(ink, GLOW_STRENGTH);
    cx.shadowBlur = GLOW;
    cx.beginPath();
    for (let i = 0; i < TRACE_POINTS; i += 1) {
      const u = i / (TRACE_POINTS - 1);
      // How far above (negative) or below the middle line the trace is here, in points.
      let y = 0;
      if (loud) {
        const waves = 0.6 * Math.sin(31 * u + waveA) + 0.3 * Math.sin(53 * u - 2 * waveB) + 0.1 * Math.sin(97 * u + 3 * waveB);
        y += loud * waves * -SWING * (0.6 + 0.4 * Math.sin(5 * u - beat));
      }
      if (thought) y += thought * -THOUGHT_SWING * Math.sin(9 * u - slow);
      const x = left + w * u;
      if (i === 0) cx.moveTo(x, y);
      else cx.lineTo(x, y);
    }
    cx.stroke();
  };

  return (
    <>
      <Canvas accessibilityElementsHidden class="absolute inset-0" draw={graticule} />
      <Canvas accessibilityElementsHidden class="absolute inset-0" draw={trace} testID="voice-mode-visual.oscilloscope" />
    </>
  );
}

/* ---------- the ridgelines ---------- */

// The chart: as wide as the smaller of this share of the page's width and `CHART_MOST`. The lines
// stand a step, a `GAP`, behind one another, and move that far in `EVERY_MS`: up, and one is born at
// the front each time, or down, and one is born at the back. `LINES` steps back they are gone.
const CHART_OF_WIDTH = 0.82;
const CHART_MOST = 400;
const LINES = 13;
const EVERY_MS = 160;
const GAP = 12;
// A line's ridge: this high (points) for the loudest sound, a bell this wide in the middle of the
// line, with a rough outline. A line mixes two outlines, differently each time.
const RIDGE = 78;
const BELL = 0.2;
const LINE_POINTS = 81;
const LINE_WIDTH = 1.25;
// A line fades over its first step at the front, and over the last steps of its way at the back. One
// born at the back shows within a step, as one does at the front: the agent's voice is seen at once.
const FADE_FRONT = 0.8;
const FADE_OUT_FROM = LINES - 4.5;
const BACK = LINES - 1.2;
const FADE_BORN_BACK = 0.8;
// A new line rises from flat over this many steps from where it is born; at the front a line that
// leaves sinks over as many.
const RISE_STEPS = 2;
// While there is work and no sound the lines are born between these heights, to and fro every `THOUGHT_MS`.
const THOUGHT_LOW = 0.18;
const THOUGHT_HIGH = 0.42;
// A line lower than this (of the ridge's height) is drawn straight.
const FLAT = 0.002;

/** An outline: how high a line is at each of its points, of the ridge's height. */
const outline = (seed: number) =>
  Array.from({ length: LINE_POINTS }, (_, i) => {
    const u = i / (LINE_POINTS - 1);
    return Math.exp(-Math.pow((u - 0.5) / BELL, 2)) * (0.55 + 0.45 * Math.abs(Math.sin(u * 23 + seed) * Math.sin(u * 41 + seed * 1.7)));
  });
// The outlines the lines take in turn, two each.
const OUTLINES = Array.from({ length: LINES }, (_, k) => [outline(k * 12.9898 + 1), outline(k * 7.233 + 40)] as const);

/** A line under way: `step` steps behind the front, `high` at most, mixing its two outlines by `mix`. */
export interface Ridgeline {
  step: number;
  high: number;
  mix: number;
  outlines: (typeof OUTLINES)[number];
  /** It was born at the back. */
  fromBack: boolean;
}

const outQuad = (x: number) => 1 - (1 - x) * (1 - x);
const within = (x: number) => Math.max(0, Math.min(1, x));

/** How high a line stands now, of the ridge's height. By its place alone, as its strength: it has no jump where the lines turn round. */
export const ridgeHeight = (line: Ridgeline) =>
  line.high * outQuad(within(line.step / RISE_STEPS)) * (line.fromBack ? outQuad(within((BACK - line.step) / RISE_STEPS)) : 1);
/** How strong a line is drawn now, 0 to 1. */
export const ridgeStrength = (line: Ridgeline) =>
  Math.min(within(line.step / FADE_FRONT), within((BACK - line.step) / (line.fromBack ? FADE_BORN_BACK : BACK - FADE_OUT_FROM)));

/** The ridgelines' lines, the furthest back first. At first a page of flat ones, as if nothing had sounded. */
export function createRidgelines() {
  let born = 0;
  const line = (step: number, high: number, fromBack: boolean): Ridgeline => ({
    step,
    high,
    mix: 0.25 + 0.5 * Math.random(),
    outlines: OUTLINES[born++ % LINES],
    fromBack,
  });
  let lines = Array.from({ length: LINES - 1 }, (_, k) => line(LINES - 2 - k, 0, false));
  return {
    lines: () => lines,
    /**
     * Moves the lines `by` steps, up (more than 0) or down. Those that are due are born, `high()` at
     * most, a step behind the last one; those past either end go.
     */
    move(by: number, high: () => number) {
      // After a long stop, only the lines that would still be on the page.
      const way = Math.max(-LINES, Math.min(LINES, by));
      for (const each of lines) each.step += way;
      if (way > 0) while (lines[lines.length - 1].step >= 1) lines.push(line(lines[lines.length - 1].step - 1, high(), false));
      else while (lines[0].step <= BACK - 1) lines.unshift(line(lines[0].step + 1, high(), true));
      lines = lines.filter((each) => each.step >= 0 && each.step < BACK);
    },
  };
}

function Ridgelines(props: VoiceVisualProps) {
  const motion = createMotion(props);
  const ridgelines = createRidgelines();
  // How far the lines had moved when they were last drawn.
  let travelled = motion.travel();

  /** Brings the lines to the motion's time `t`; one that is born is as high as the sound is loud now. */
  const tend = (t: number) => {
    const travel = motion.travel();
    const breath = 0.5 - 0.5 * Math.cos((t / THOUGHT_MS) * TURN);
    ridgelines.move((travel - travelled) / EVERY_MS, () =>
      thinks(motion.state()) ? THOUGHT_LOW + (THOUGHT_HIGH - THOUGHT_LOW) * breath : motion.loud(),
    );
    travelled = travel;
  };

  const draw = (cx: CanvasRenderingContext2D, size: Size) => {
    const t = motion.now();
    if (size.width <= 0 || size.height <= 0) return;
    const w = Math.round(Math.min(size.width * CHART_OF_WIDTH, CHART_MOST));
    const left = Math.round((size.width - w) / 2);
    // The front line's place: the lines that show, and some of the ridge, stand about the middle.
    const front = Math.round(size.height * CENTRE_Y + (BACK * GAP + RIDGE * 0.5) / 2) + 0.5;
    const paper = String(token("paper"));
    const stroke = sidesFaded(cx, motion.ink(), left, left + w);
    cx.lineWidth = LINE_WIDTH;
    cx.lineJoin = "round";
    cx.lineCap = "round";
    cx.translate(0, front);

    // With reduced motion the lines stand where they are, as high as the state says, lower toward the back.
    let all: Ridgeline[];
    if (motion.still) {
      const state = props.state();
      const high = state === "hearing" || state === "speaking" ? STILL_SOUND : thinks(state) ? THOUGHT_LOW : 0;
      all = Array.from({ length: LINES - 2 }, (_, k) => ({ step: LINES - 2 - k, high: high * ((k + 2) / LINES), mix: 0.5, outlines: OUTLINES[k], fromBack: false }));
    } else {
      tend(t);
      all = ridgelines.lines();
    }

    // The furthest back first: each hides what lies behind it.
    for (const each of all) {
      const y = -each.step * GAP;
      const high = motion.still ? each.high : ridgeHeight(each);
      const flat = high < FLAT;
      const [one, two] = each.outlines;
      const a = -RIDGE * high * each.mix;
      const b = -RIDGE * high * (1 - each.mix);
      const path = () => {
        cx.beginPath();
        cx.moveTo(left, y);
        if (!flat) for (let i = 1; i < LINE_POINTS - 1; i += 1) cx.lineTo(left + (w * i) / (LINE_POINTS - 1), y + a * one[i] + b * two[i]);
        cx.lineTo(left + w, y);
      };
      cx.globalAlpha = 1;
      cx.fillStyle = paper;
      path();
      cx.lineTo(left + w, y + GAP * 2);
      cx.lineTo(left, y + GAP * 2);
      cx.closePath();
      cx.fill();
      cx.globalAlpha = ridgeStrength(each);
      cx.strokeStyle = stroke;
      path();
      cx.stroke();
    }
  };

  return <Canvas accessibilityElementsHidden class="absolute inset-0" draw={draw} testID="voice-mode-visual.ridgelines" />;
}

/* ---------- the chosen one ---------- */

/** The visual `visual` names ("vector", "oscilloscope" or "ridgelines"), over the whole layer. */
export function VoiceVisual(props: VoiceVisualProps & { visual: () => string }) {
  return (
    <View class="absolute inset-0" style={{ pointerEvents: "none" }} testID="voice-mode-field">
      <If when={props.visual() === "oscilloscope"}>
        <Oscilloscope state={props.state} level={props.level} alt={props.alt} />
      </If>
      <If when={props.visual() === "ridgelines"}>
        <Ridgelines state={props.state} level={props.level} alt={props.alt} />
      </If>
      <If when={props.visual() !== "oscilloscope" && props.visual() !== "ridgelines"}>
        <VectorScope state={props.state} level={props.level} alt={props.alt} />
      </If>
    </View>
  );
}
