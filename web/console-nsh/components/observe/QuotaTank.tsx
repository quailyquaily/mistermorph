// One quota window as a tank of water (the Coding agents page): the water is the share of the
// window left. It pours in when it first shows (after `delay`), glides to a new level when the
// quota is read again, drains while `drained` holds, and sloshes when it is pressed. A used-up
// tank is dry, and a couple of "z"s drift up from its floor.
//
// The water is drawn as water looks in a glass seen from the side, without a colour of its own:
// - its surface is a long wave and a short one added up, so it is never an even ripple;
// - the far edge of the surface shows a little above the near one, moving on its own: a thin
//   band, the top of the water seen from just above;
// - a bright line runs just under the surface;
// - it is clearer at the top and a little denser down below, with faint bands of light drifting
//   through it, and the dashed lines behind it are shifted where the water bends them;
// - a slosh tilts the surface one way and the other until it settles, and stirs up a few bubbles
//   that rise and fade (a pour stirs them too).
// How near a window is to its limit is said by its number, under the tank (CodersPage).
//
// Drawn on a Canvas with animated values, so it runs natively without JS per frame. The surface's
// shape is a fixed path (plain numbers) that slides along; the level, the tilt and the swell move
// it through the canvas's transform. A path whose every point is an animated node (a sine per
// point, read through `interpolate`) looked the same and froze the web page: some 7,000 nodes.
import type { AnimatedNode, AnimatedValue, CanvasRenderingContext2D } from "nsh";
import { Canvas, cleanup, createAnimatedValue, Easing, effect, reduceMotion, token, untracked, View } from "nsh";
import { withAlpha } from "../motion/color";

/** The surface's shape over one length (a share of the tank's width, 34pt at least): a long wave
 *  and one of a third of its length, a little out of step, in points up from the level. */
const WAVE_LENGTH = 0.62;
const shape = (u: number) => 1.9 * Math.sin(u * Math.PI * 2) + 0.9 * Math.sin(u * Math.PI * 6 + 1.3);
/** How long the near edge and the far one take to travel one length (they go opposite ways). */
const NEAR_MS = 4200;
const FAR_MS = 6400;
/** How far a full tilt lifts the water at a wall (points). */
const TILT = 9;
/** The room kept over a full tank (points): full is a little below the rim, so its waves are never cut off. */
const HEADROOM = 12;
/** sin(2π·p) for p in 0..1, for a bubble's sway: a table `interpolate` reads. */
const SINE_IN = Array.from({ length: 13 }, (_, i) => i / 12);
const SINE_OUT = SINE_IN.map((p) => Math.sin(p * Math.PI * 2));
/** The pour: a short overshoot, as water poured in sways before it settles. */
const POUR = Easing.bezier(0.34, 1.25, 0.64, 1);
const DRAIN = Easing.bezier(0.55, 0, 0.9, 0.45);
/** The bubbles a stir raises: where across the tank, how big, how long each takes to rise, and when it starts. */
const BUBBLES = [
  { at: 0.28, r: 1.6, rise: 1700, after: 0 },
  { at: 0.62, r: 1.1, rise: 1300, after: 260 },
  { at: 0.45, r: 2, rise: 2100, after: 520 },
  { at: 0.78, r: 1.3, rise: 1500, after: 820 },
];

export function QuotaTank(props: {
  /** The share of the window left, 0..1; null when not known (no water). */
  level: number | null;
  /** Held empty (the quota is being read again). */
  drained?: boolean;
  /** Used up: the "z"s. */
  napping?: boolean;
  /** Before the first pour, ms (the tanks fill one after another). */
  delay?: number;
  height: number;
  label: string;
  testID?: string;
}) {
  const still = untracked(reduceMotion);
  const level = createAnimatedValue(0);
  const near = createAnimatedValue(0);
  const far = createAnimatedValue(0);
  const drift = createAnimatedValue(0);
  // How rough the surface is (1 at rest), how far it tilts (-1..1), and how stirred it is (0..1).
  const swell = createAnimatedValue(1);
  const tilt = createAnimatedValue(0);
  const stir = createAnimatedValue(0);
  const rises = BUBBLES.map(() => createAnimatedValue(0));
  const doze = createAnimatedValue(0);
  let poured = false;

  const loop = (value: AnimatedValue, duration: number) =>
    void value.keyframes([0, 1], { duration, easing: Easing.linear, iterations: "infinite" });
  if (!still) {
    loop(near, NEAR_MS);
    loop(far, FAR_MS);
    loop(drift, 9000);
    loop(doze, 2800);
  }

  /** Stirs the water: bubbles rise, then the stir fades. */
  const stirUp = (delay = 0) => {
    void stir.keyframes([1, 1, 0], { duration: 2600, delay, easing: Easing.out(Easing.ease) });
    rises.forEach((rise, i) => {
      rise.set(0);
      void rise.timing(1, { duration: BUBBLES[i].rise, delay: delay + BUBBLES[i].after, easing: Easing.in(Easing.ease) });
    });
  };

  effect(() => {
    const to = props.drained ? 0 : Math.max(0, Math.min(1, props.level ?? 0));
    const draining = !!props.drained;
    untracked(() => {
      if (still) {
        level.set(to);
        return;
      }
      if (draining) {
        void level.timing(0, { duration: 460, easing: DRAIN });
        void swell.timing(1.8, { duration: 300 });
        return;
      }
      // The first pour waits its turn; later ones (a read again) go at once.
      const delay = poured ? 0 : (props.delay ?? 0);
      poured = true;
      void level.timing(to, { duration: 1300, easing: POUR, delay });
      // Rough while it runs in, tipping a little as it lands, calm after.
      void swell.keyframes([2.2, 2.2, 1.4, 1], { duration: 2000 + delay, easing: Easing.out(Easing.ease) });
      void tilt.keyframes([0, 0, 0.35, -0.22, 0.1, 0], { duration: 2400 + delay });
      if (to > 0) stirUp(delay + 300);
    });
  });

  cleanup(() => {
    for (const value of [level, near, far, drift, swell, tilt, stir, doze, ...rises]) void value.stop();
  });

  // A press sloshes the water: it tips one way and the other, swells, and settles.
  const slosh = () => {
    if (still) return;
    void tilt.keyframes([0, 1, -0.75, 0.48, -0.26, 0.11, 0], { duration: 2200 });
    void swell.keyframes([1, 2.4, 1.6, 1.2, 1], { duration: 2200 });
    stirUp(80);
  };

  const draw = (cx: CanvasRenderingContext2D, size: { width: number; height: number }) => {
    const { width, height } = size;
    if (width <= 0 || height <= 0) return;
    const ink = String(token("foreground"));
    const light = String(token("card"));

    // Where a level stands: from the floor up to HEADROOM under the rim. A pour's overshoot may
    // go past a level below full; at full it stops there.
    const full = Math.min(HEADROOM, height / 4);
    const at = (share: number) => height - share * (height - full);
    const surface = level.interpolate({ inputRange: [0, 1], outputRange: [height, full], extrapolateLeft: "extend", extrapolateRight: "clamp" });
    const length = Math.max(34, width * WAVE_LENGTH);
    const roomToTip = level.interpolate({ inputRange: [0.8, 1], outputRange: [1, 0.4], extrapolate: "clamp" });
    // The shape from a length left of the tank to a length right of it, every 3 points: it slides
    // left by up to a length, and the tilt shears its ends.
    const points: [number, number][] = [];
    for (let x = -length; x <= width + length; x += 3) points.push([x, -shape(x / length)]);
    const deep = height * 3;
    /** Puts the origin on the level at the tank's middle, tilted and swollen, and slid along by `travel` (0..1 of a length; `back` slides the other way). */
    const place = (travel: AnimatedNode, back: boolean, lift = 0) => {
      cx.translate(width / 2, surface);
      // A full tank tips and swells less: its slosh stays under the rim.
      cx.transform(1, tilt.mul(TILT / (width / 2)).mul(roomToTip), 0, 1, 0, 0);
      cx.scale(1, swell.sub(1).mul(roomToTip).add(1));
      cx.translate(travel.interpolate({ inputRange: [0, 1], outputRange: back ? [-length, 0] : [0, -length] }).add(-width / 2), -lift);
    };
    const trace = () => points.forEach(([x, y], i) => (i === 0 ? cx.moveTo(x, y) : cx.lineTo(x, y)));
    const last = points[points.length - 1][0];
    /** The water under the near edge (with `place` done). */
    const body = () => {
      cx.beginPath();
      trace();
      cx.lineTo(last, deep);
      cx.lineTo(-length, deep);
      cx.closePath();
    };
    /** The air over it. */
    const air = () => {
      cx.beginPath();
      trace();
      cx.lineTo(last, -deep);
      cx.lineTo(-length, -deep);
      cx.closePath();
    };
    /** Clips to the water (or the air) under the current transform, which it leaves as it was. */
    const clipTo = (water: boolean) => {
      cx.save();
      place(near, false);
      if (water) body();
      else air();
      cx.restore();
      cx.clip();
    };
    const grid = (offset: number, alpha: number) => {
      cx.save();
      cx.setLineDash([3, 3]);
      cx.lineWidth = 1;
      cx.strokeStyle = withAlpha(String(token("line-soft")), alpha);
      for (const share of [0.25, 0.5, 0.75]) {
        const y = Math.round(at(share)) + 0.5 + offset;
        cx.beginPath();
        cx.moveTo(0, y);
        cx.lineTo(width, y);
        cx.stroke();
      }
      cx.restore();
    };
    // Water seen at all: none while the tank is dry, and it dries as a drain reaches the floor.
    const wet = level.interpolate({ inputRange: [0, 0.012], outputRange: [0, 1] });

    // The dashed lines: as they are in the air, and bent a little lower behind the water.
    cx.save();
    clipTo(false);
    grid(0, 1);
    cx.restore();
    cx.save();
    clipTo(true);
    grid(2, 0.8);
    cx.restore();

    cx.save();
    cx.globalAlpha = wet;

    // The body: clearer at the top, denser down below.
    const depth = cx.createLinearGradient(0, 0, 0, height);
    depth.addColorStop(0, withAlpha(ink, 0.07));
    depth.addColorStop(1, withAlpha(ink, 0.15));
    clipTo(true);
    cx.fillStyle = depth;
    cx.fillRect(0, -height, width, height * 3);

    // Light through the water: soft slanting bands drifting across, inside it only.
    cx.save();
    const band = width * 0.9;
    const rays = cx.createLinearGradient(0, 0, band, 0);
    for (const [at, alpha] of [[0, 0], [0.18, 0.55], [0.32, 0], [0.62, 0], [0.74, 0.35], [0.86, 0], [1, 0]] as const) {
      rays.addColorStop(at, withAlpha(light, alpha * 0.5));
    }
    cx.translate(drift.interpolate({ inputRange: [0, 1], outputRange: [-band, 0] }), 0);
    cx.transform(1, 0, -0.35, 1, 0, 0);
    cx.fillStyle = rays;
    for (let x = -band; x < width + height + band; x += band) cx.fillRect(x, 0, band, height);
    cx.restore();
    cx.restore();

    cx.save();
    cx.globalAlpha = wet;
    // The top of the water seen from just above: the far edge, a little higher and moving on its
    // own, with a faint band down to the near edge (in the air only).
    cx.save();
    clipTo(false);
    cx.save();
    place(far, true, 3);
    body();
    cx.restore();
    cx.fillStyle = withAlpha(ink, 0.05);
    cx.fill();
    cx.save();
    place(far, true, 3);
    cx.beginPath();
    trace();
    cx.restore();
    cx.lineWidth = 1;
    cx.strokeStyle = withAlpha(ink, 0.16);
    cx.stroke();
    cx.restore();

    // The near edge of the surface, and the bright line just under it.
    cx.save();
    place(near, false);
    cx.beginPath();
    trace();
    cx.restore();
    cx.lineWidth = 1.25;
    cx.strokeStyle = withAlpha(ink, 0.42);
    cx.stroke();
    cx.save();
    place(near, false, -1.6);
    cx.beginPath();
    trace();
    cx.restore();
    cx.lineWidth = 1;
    cx.strokeStyle = withAlpha(light, 0.75);
    cx.stroke();

    // Bubbles a stir raised: from the floor up to the surface, swaying, gone as they reach it.
    cx.save();
    clipTo(true);
    BUBBLES.forEach((bubble, i) => {
      const rise = rises[i];
      const y = rise.mul(surface.sub(height - 6)).add(height - 4);
      const x = rise.mul(2.2).mod(1).interpolate({ inputRange: SINE_IN, outputRange: SINE_OUT }).mul(2.5).add(width * bubble.at);
      cx.save();
      cx.globalAlpha = stir.mul(rise.interpolate({ inputRange: [0, 0.08, 0.85, 1], outputRange: [0, 1, 0.8, 0] }));
      cx.beginPath();
      cx.arc(x, y, bubble.r, 0, Math.PI * 2);
      cx.fillStyle = withAlpha(light, 0.5);
      cx.fill();
      cx.lineWidth = 0.75;
      cx.strokeStyle = withAlpha(ink, 0.35);
      cx.stroke();
      cx.restore();
    });
    cx.restore();
    cx.restore();

    // Asleep: two "z"s drifting up from the floor, half a cycle apart.
    if (props.napping) {
      cx.font = "500 13px monospace";
      cx.fillStyle = withAlpha(String(token("muted-foreground")));
      for (const [phase, dx] of [[0, 0], [0.5, 10]] as const) {
        const t = phase ? doze.add(phase).mod(1) : doze;
        cx.save();
        cx.globalAlpha = still ? 0.6 : t.interpolate({ inputRange: [0, 0.2, 1], outputRange: [0, 0.8, 0] });
        cx.fillText(
          "z",
          t.interpolate({ inputRange: [0, 1], outputRange: [width * 0.46 + dx, width * 0.46 + 10 + dx] }),
          t.interpolate({ inputRange: [0, 1], outputRange: [height - 18 - dx / 2, height - 44 - dx / 2] }),
        );
        cx.restore();
      }
    }
  };

  return (
    <View
      role="group"
      accessibilityLabel={props.label}
      onPress={slosh}
      class="relative overflow-hidden rounded-(--radius) border border-line bg-paper"
      style={{ height: props.height }}
      testID={props.testID}
    >
      <Canvas accessibilityElementsHidden class="absolute inset-0" style={{ pointerEvents: "none" }} draw={draw} />
    </View>
  );
}
