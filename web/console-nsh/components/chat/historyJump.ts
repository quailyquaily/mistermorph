// Whether the phone's conversation shows its "Jump to latest" button (JumpToLatest.tsx): the reader
// is more than two screens above the newest message AND has begun to scroll towards it
// (docs/console/chat-jump-to-latest.md: the rules, the geometry and what each platform reports).
//
// The distance alone is not enough, and neither is an offset that grew: a reply streaming in, a row
// measured, an older page, a place put back and the list following its end all move offsets and
// distances too. So a movement counts only while nsh says the reader is scrolling this list: from
// its `onScrollDragStart` to the end of the drag and of the fling after it (`onMomentumStart`,
// `onMomentumEnd`), or after a wheel over it or a scrolling key in it, until the scrolling it began
// came to rest (`onScrollEnd`). A nested scroller's drag is reported by that scroller, not by this
// list. Within that, a report whose viewport, content or covered room changed since the last one,
// and one right after it (the list's correction of the offset may come a frame later), only moves
// the place the next movement is measured from.
import { computed, effect, signal, untracked } from "nsh";

/** How many usable screens above the newest message the reader must be past (strictly). */
export const JUMP_SCREENS = 2;
/** Points the reader must scroll, net, one way before it is a direction (noise and jitter are less). */
export const JUMP_DEADBAND = 8;
/** How long after a wheel or a key a movement may still be its own; a limit only (its end normally comes first). */
export const JUMP_PULSE_MS = 1000;
/** How long after changed content the list's own correction of the offset may still come, as the next report. */
export const JUMP_SETTLE_MS = 100;

/** The list's own report: logical points, the content with its padding at both ends. */
export interface JumpReport {
  offset: number;
  /** The list's whole height, what is covered included. */
  viewport: number;
  content: number;
}

/** What covers the list: the bar over its top, the footer (composer, toolbar, note) over its foot. */
export interface JumpCover {
  top: number;
  bottom: number;
}

/** The height of history the reader sees: what covers the list taken off once. 0 while it is unknown. */
export function usableHeight(viewport: number, cover: JumpCover) {
  const height = viewport - cover.top - cover.bottom;
  return Number.isFinite(height) && viewport > 0 ? Math.max(0, height) : 0;
}

/** How far the list still scrolls to its end (its end padding, which clears the footer, included). */
export function distanceToEnd(report: JumpReport) {
  const distance = report.content - report.offset - report.viewport;
  return Number.isFinite(distance) ? Math.max(0, distance) : 0;
}

/** Far enough from the newest message: more than two usable screens, not two exactly. */
export function farFromLatest(distance: number, usable: number) {
  return usable > 0 && distance > JUMP_SCREENS * usable;
}

interface Gesture {
  kind: "drag" | "momentum" | "pulse";
  /** A wheel's or a key's way; a drag goes both ways. */
  way?: 1 | -1;
  /** A pulse's last input. */
  at?: number;
  /** It ended here: the movement up to this offset may not have been reported yet. */
  end?: number;
  /** That movement was reported. A drag may still be followed by its fling. */
  spent?: boolean;
}

interface Base extends JumpReport, JumpCover {
  /** When it was reported. */
  at: number;
  /** The geometry did not change in that report. */
  steady: boolean;
}

export interface JumpState {
  shown: boolean;
  /** Net points the reader went towards what would change `shown`: down while hidden, up while shown. */
  run: number;
  gesture: Gesture | null;
  base: Base | null;
}

export const JUMP_START: JumpState = { shown: false, run: 0, gesture: null, base: null };

/** What nsh reports of the reader's input on the list (`offset`: the event's). */
export type JumpInput =
  | { type: "drag-start"; offset: number }
  | { type: "drag-end"; offset: number }
  | { type: "momentum-start" }
  | { type: "momentum-end"; offset: number }
  | { type: "scroll-end"; offset: number }
  | { type: "pulse"; way: 1 | -1; now: number };

/** The reader's input: which movement counts from here. It shows and hides nothing itself. */
export function stepJumpInput(state: JumpState, input: JumpInput): JumpState {
  const gesture = state.gesture;
  switch (input.type) {
    case "drag-start":
      // From where the finger took the list: what was not reported before it is not the reader's.
      return {
        ...state,
        gesture: { kind: "drag" },
        base: state.base ? { ...state.base, offset: within({ ...state.base, offset: input.offset }) } : null,
      };
    case "drag-end":
      return gesture?.kind === "drag" ? { ...state, gesture: { ...gesture, end: input.offset } } : state;
    case "momentum-start":
      // The fling of a drag that counts; a glide after anything else is not the reader's.
      return gesture?.kind === "drag" ? { ...state, gesture: { kind: "momentum" } } : state;
    case "momentum-end":
      return gesture?.kind === "momentum" ? { ...state, gesture: { ...gesture, end: input.offset } } : state;
    case "scroll-end":
      if (!gesture || (gesture.kind === "drag" && gesture.end === undefined)) return state;
      if (gesture.spent) return { ...state, gesture: null };
      return { ...state, gesture: { ...gesture, end: input.offset } };
    case "pulse":
      // A finger on the list counts on; a wheel takes over from a glide.
      if (gesture?.kind === "drag" && gesture.end === undefined) return state;
      return { ...state, gesture: { kind: "pulse", way: input.way, at: input.now } };
  }
}

/** The app moved the list, or is about to: whatever the reader was doing no longer counts. */
export function stepJumpProgrammatic(state: JumpState): JumpState {
  return { ...state, run: 0, gesture: null, base: null };
}

/** `offset` within what the content reaches (a rubber band past either end rests at that end). */
function within(report: JumpReport) {
  return Math.min(Math.max(report.offset, 0), Math.max(0, report.content - report.viewport));
}

const near = (a: number, b: number) => Math.abs(a - b) <= 0.5;

/** How far of the movement since `base` is the reader's, and the gesture after it. */
function credited(state: JumpState, to: number, now: number): { moved: number; gesture: Gesture | null } {
  const { gesture, base } = state;
  if (!gesture) return { moved: 0, gesture: null };
  if (gesture.kind === "pulse" && now - (gesture.at ?? now) > JUMP_PULSE_MS) return { moved: 0, gesture: null };
  const delta = base && !gesture.spent ? to - base.offset : 0;
  const after = gesture.end === undefined ? gesture : gesture.kind === "drag" ? { ...gesture, spent: true } : null;
  if (gesture.way && Math.sign(delta) !== gesture.way) return { moved: 0, gesture: after };
  if (gesture.end === undefined || !base) return { moved: delta, gesture: after };
  const want = gesture.end - base.offset;
  const moved = Math.sign(want) === Math.sign(delta) ? Math.sign(delta) * Math.min(Math.abs(want), Math.abs(delta)) : 0;
  return { moved, gesture: after };
}

/** The list reported where it is. `following`: it keeps to its end by itself, nothing to jump to. */
export function stepJumpScroll(state: JumpState, report: JumpReport, cover: JumpCover, options: { following?: boolean; now: number }): JumpState {
  const offset = within(report);
  const { base } = state;
  const sized = base !== null && near(base.viewport, report.viewport) && near(base.top, cover.top) && near(base.bottom, cover.bottom);
  const same = sized && near(base.content, report.content);
  const { moved, gesture } = credited(state, offset, options.now);
  const counts = same && (base.steady || options.now - base.at > JUMP_SETTLE_MS) ? moved : 0;
  const next: JumpState = { ...state, gesture, base: { ...report, offset, ...cover, at: options.now, steady: base === null || same } };
  if (options.following || !farFromLatest(distanceToEnd({ ...report, offset }), usableHeight(report.viewport, cover))) {
    return { ...next, shown: false, run: 0 };
  }
  // Another size of what the reader sees starts over; content changing (a reply streaming in) only
  // leaves its own reports out.
  const run = Math.max(0, (base && !sized ? 0 : state.run) + (state.shown ? -counts : counts));
  if (run < JUMP_DEADBAND) return { ...next, run };
  return { ...next, shown: !state.shown, run: 0 };
}

/** The geometry changed, or was measured, without a movement reported: hides at the cutoff, never shows. */
export function stepJumpGeometry(state: JumpState, distance: number, usable: number): JumpState {
  return farFromLatest(distance, usable) ? state : { ...state, shown: false, run: 0 };
}

/* ---------- on screen ---------- */

/** The list, as it lends itself to the button (ChatHistoryList). */
export interface JumpList {
  /** How far it is from its end now, and its height, as laid out (null: not laid out). */
  measure: () => Promise<{ distance: number; viewport: number } | null>;
  /** It keeps to its end by itself. */
  following: () => boolean;
  /** Going to the end: it follows it from now on, and puts no remembered place back. */
  follow: () => void;
  /** Takes the keyboard focus (no text field: no keyboard opens). */
  focus: () => void;
}

export interface HistoryJumpOptions {
  /** Where the button may show at all: a phone's current, loaded conversation. */
  enabled: () => boolean;
  /** The conversation shown: another one starts over. */
  scope: () => string;
  cover: () => JumpCover;
  /** Goes to the newest message. */
  onJump: () => void;
}

export interface HistoryJump {
  /** The button shows (and takes presses). */
  shown: () => boolean;
  /** May it show at all now: the list reports every frame. */
  enabled: () => boolean;
  press: (byKeyboard: boolean) => void;
  /** The app moves the list by itself. */
  programmatic: () => void;
  input: (input: JumpInput) => void;
  scrolled: (report: JumpReport) => void;
  /** The list's own height changed. */
  resized: (viewport: number) => void;
  /** Something in the list changed its size: it is measured if the button shows. */
  changed: () => void;
  attach: (list: JumpList) => void;
  detach: () => void;
}

/** The scrolling keys a focused list takes, and their way (nsh's own: arrows, pages, Space, Home, End). */
export function scrollKeyWay(key: string, shift: boolean): 1 | -1 | 0 {
  if (key === " " || key.toLowerCase() === "space") return shift ? -1 : 1;
  if (shift) return 0;
  const name = key.toLowerCase();
  if (name === "arrowdown" || name === "down" || name === "pagedown" || name === "end") return 1;
  if (name === "arrowup" || name === "up" || name === "pageup" || name === "home") return -1;
  return 0;
}

/** The button's state over a conversation. Call it in a component's body. */
export function createHistoryJump(options: HistoryJumpOptions): HistoryJump {
  const shown = signal(false);
  const enabled = computed(() => options.enabled());
  const scope = computed(() => options.scope());
  let state = JUMP_START;
  let list: JumpList | null = null;
  let measuring = false;
  let again = false;
  let last: JumpReport | null = null;
  const put = (next: JumpState) => {
    state = next;
    if (untracked(shown) !== next.shown) shown.set(next.shown);
  };
  const reset = () => {
    last = null;
    put(JUMP_START);
  };
  const usable = (viewport: number) => usableHeight(viewport, untracked(options.cover));
  // Asked again while an answer is on its way, once more after it.
  const measure = () => {
    if (!state.shown || !list) return;
    if (measuring) {
      again = true;
      return;
    }
    measuring = true;
    const of = list;
    void of
      .measure()
      .then((place) => {
        if (place && list === of && state.shown) put(stepJumpGeometry(state, place.distance, usable(place.viewport)));
      })
      .catch((error) => console.warn("[chat] measuring the conversation's end failed", error))
      .then(() => {
        measuring = false;
        if (again) {
          again = false;
          measure();
        }
      });
  };
  /** The last report's distance, with the room the footer takes at the end now and the height now. */
  const recheck = (viewport: number, room: number) => {
    if (!last) return;
    last = { ...last, viewport, content: last.content + room };
    put(stepJumpGeometry(state, distanceToEnd(last), usable(viewport)));
    measure();
  };
  effect(() => {
    void enabled();
    void scope();
    untracked(reset);
  });
  let covered = untracked(options.cover);
  effect(() => {
    const cover = options.cover();
    untracked(() => {
      const room = cover.bottom - covered.bottom;
      if (Math.abs(room) < 0.01 && Math.abs(cover.top - covered.top) < 0.01) return;
      covered = cover;
      if (last) recheck(last.viewport, room);
    });
  });
  const live = () => untracked(enabled);
  return {
    shown: () => shown() && enabled(),
    enabled: () => enabled(),
    press(byKeyboard) {
      // Once: it hides before the list moves.
      if (!state.shown || !live()) return;
      put(stepJumpProgrammatic({ ...state, shown: false }));
      list?.follow();
      if (byKeyboard) list?.focus();
      options.onJump();
    },
    programmatic: () => put(stepJumpProgrammatic(state)),
    input(input) {
      if (live()) put(stepJumpInput(state, input));
    },
    scrolled(report) {
      if (!live()) return;
      last = { ...report, offset: within(report) };
      put(stepJumpScroll(state, report, untracked(options.cover), { following: list?.following() ?? false, now: Date.now() }));
    },
    resized(viewport) {
      if (live() && last && Math.abs(viewport - last.viewport) > 0.5) recheck(viewport, 0);
    },
    changed: measure,
    attach(next) {
      list = next;
      // A list that went may never answer.
      measuring = false;
      again = false;
      reset();
    },
    detach() {
      list = null;
      reset();
    },
  };
}
