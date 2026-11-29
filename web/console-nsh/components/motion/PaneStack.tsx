// A page's own levels on phones: a list (level 0) and one of its items (level 1, and further in),
// shown one at a time by the same page instance (Chat's topics and a conversation, Settings'
// sections and a section, Memories, Audit, Skills, TODO, Contacts, the context inspector's steps).
// The page host (components/frame/PageStack.tsx) sees no new page there, so the page moves its
// panes itself with the same slides: further in slides in from the right over the list, back
// slides the item out to the right, revealing the list.
//
//   const panes = createPaneStack(() => (isMobile() ? (detailVisible() ? 1 : 0) : null));
//   <If when={panes.shown(0, showIndex())}>
//     <View
//       class={`flex-1 ${panes.paper(0)}`}
//       style={panes.style(0)}
//       accessibilityElementsHidden={panes.hidden(0) || undefined}
//       importantForAccessibility={panes.hidden(0) ? "no-hide-descendants" : undefined}
//     >…</View>
//   </If>
//
// `level` is null where the panes stand side by side (wide windows): nothing moves and `style`
// adds nothing. The pane going out stays mounted until its slide ends (`shown`), laid over the
// panes' box, inert and hidden from assistive tech; what it shows is the page's: a page whose item
// clears as it goes back shows it through `held`, or lets it go once the pane has gone
// (`settled`). A change during a slide turns it round from where the panes are; a resize, a
// rotation or reduced motion ends it at once.
//
// Only the pane going out changes its `zIndex` (under the item sliding in, over the list it
// reveals); the pane that stays keeps 0 from the slide's start to its end. nsh orders siblings by
// moving their native views, and a view moved takes the focus off a text field inside it (Android
// keeps the keyboard up, with no field to type in): a new topic's composer, focused as its pane
// slid in, lost the focus where the slide ended.
//
// A pane is a page of its own while it moves: it draws on the page's paper (`paper`), opaque, so
// the pane underneath shows only where the moving one is not. A pane with no fill of its own is
// see-through between its parts: the topic list showed through a new topic as it slid in. A glass
// bar inside the pane then blurs the pane's own content, not the list under it.
import type { Motion } from "nsh";
import { batch, createMotion, effect, Keyboard, reduceMotion, signal, untracked, windowSize } from "nsh";
import { currentX, FILL, nativeSlide, pageSlideMs, slideFrames, type SlideDriver } from "./pageSlide";

const LEVELS = 4;

/** The fill of a pane that slides: the frame's paper (App.tsx), opaque in every theme. */
export const PANE_PAPER = "bg-paper";

export interface PaneStack {
  /** Whether the pane of `level` is drawn: `wanted` (the page's own condition), or while it goes out. */
  shown(level: number, wanted: boolean): boolean;
  /** The pane's motion, its place above or below the other and, while it goes out, its box over the panes. */
  style(level: number): Record<string, unknown> | undefined;
  /**
   * The pane's fill, a class for its root view: the page's paper where the panes slide over each
   * other (`PANE_PAPER`), nothing where they stand side by side.
   */
  paper(level: number): string;
  /** Whether the pane of `level` is going out (inert, hidden from assistive tech). */
  hidden(level: number): boolean;
  /** The level going out, null when none. */
  exiting(): number | null;
  /** The slide running now: `"push"` (further in) or `"pop"` (back), else null. */
  sliding(): "push" | "pop" | null;
  /**
   * Whether the pane wanted is in place and nothing slides (reactive): false from the very change of
   * level that starts a slide, before its effects have started it, to the slide's end.
   */
  still(): boolean;
  /** Resolves once no pane is going out. */
  settled(): Promise<void>;
  /**
   * `read` as the pane of `level` shows it: its value, except while that pane goes out (from the
   * moment another level is wanted until its slide has ended), when it keeps the last one (the pane
   * going out keeps its title, its item).
   */
  held<T>(level: number, read: () => T): () => T;
}

/**
 * How long after the page appears a change of level is still part of its arrival (an address that
 * names a section or an item, opened as the page mounts or its data comes): it switches at once,
 * so a page never slides twice as it arrives (the page host slides it in).
 */
export const PANE_ARRIVAL_MS = 500;

export function createPaneStack(
  level: () => number | null,
  options: {
    driver?: SlideDriver;
    arrivalMs?: number;
    /** Which way a change of level slides, for levels that are not one further in than the other (default: to a higher level is further in). */
    kind?: (prev: number, next: number) => "push" | "pop";
    /**
     * The panes are mounted in the order of their levels. A pane going out is then restacked only
     * where that order is not the slide's: a browser puts the scrollers of a view it restacks back
     * at their top.
     */
    inOrder?: boolean;
  } = {},
): PaneStack {
  const bornAt = Date.now();
  const motions: Motion[] = Array.from({ length: LEVELS }, () => createMotion());
  const exiting = signal<number | null>(null);
  const sliding = signal<"push" | "pop" | null>(null);
  // Whether the pane going out has to leave its place in the order to be under or over the other.
  let restacks = true;
  // The level fully shown: the one before while a slide runs, the new one once it has ended.
  const shownLevel = signal<number | null>(untracked(level));
  let generation = 0;
  let waiting: (() => void)[] = [];

  function release() {
    const list = waiting;
    waiting = [];
    for (const resolve of list) resolve();
  }

  /** Stops the running slide's motions where they end (no state change). */
  function stopMotions() {
    generation += 1;
    for (const motion of motions) {
      motion.stop();
      motion.reset();
    }
  }

  /** Ends the running slide at once: the pane going out goes, the level wanted is the one shown. */
  function settle() {
    const wasRunning = untracked(exiting) !== null;
    // The pane going out goes first, then the motions come back to rest (never a frame of it back in place).
    batch(() => {
      exiting.set(null);
      sliding.set(null);
      shownLevel.set(untracked(level));
    });
    stopMotions();
    if (wasRunning) release();
  }

  let previous = untracked(level);
  effect(() => {
    const next = level();
    untracked(() => {
      const prev = previous;
      previous = next;
      if (prev === next) return;
      const arriving = Date.now() - bornAt < (options.arrivalMs ?? PANE_ARRIVAL_MS);
      const slides =
        !arriving && prev !== null && next !== null && prev >= 0 && next >= 0 && prev < LEVELS && next < LEVELS && !reduceMotion() && pageSlideMs() > 0;
      if (!slides) {
        settle();
        return;
      }
      // One change of state for the whole start, so `held` values never see a step between. A
      // slide still running turns round: its panes go on from where they are, the others rest.
      const running = untracked(exiting);
      const moving = running === null ? [] : [running, prev];
      generation += 1;
      motions.forEach((motion, at) => {
        if (!moving.includes(at)) {
          motion.stop();
          motion.reset();
        }
      });
      const kind = options.kind?.(prev, next) ?? (next > prev ? "push" : "pop");
      const frames = slideFrames(kind, windowSize().width);
      restacks = !options.inOrder || (kind === "push") !== next > prev;
      // A text field of the pane going out keeps neither the focus nor the keyboard.
      Keyboard.dismiss();
      if (!moving.includes(next)) motions[next].translateX.set(frames.incoming[0]);
      batch(() => {
        exiting.set(prev);
        sliding.set(kind);
        shownLevel.set(prev);
      });
      const gen = generation;
      const driver = options.driver ?? nativeSlide;
      const duration = pageSlideMs();
      const from = (at: number, start: number) => (moving.includes(at) ? currentX(motions[at]) : Promise.resolve(start));
      void Promise.all([from(next, frames.incoming[0]), from(prev, frames.outgoing[0])])
        .then(([inFrom, outFrom]) =>
          gen !== generation
            ? null
            : Promise.all([
                driver.play(motions[next], inFrom, frames.incoming[1], duration),
                driver.play(motions[prev], outFrom, frames.outgoing[1], duration),
              ]),
        )
        .then(() => {
          if (gen === generation) settle();
        });
    });
  });

  // A resize, a rotation or reduced motion turned on ends the slide where it ends.
  effect(() => {
    void windowSize().width;
    void windowSize().height;
    void reduceMotion();
    untracked(() => {
      if (exiting() !== null) settle();
    });
  });

  return {
    // The level shown until now stays drawn from the moment another is wanted: the slide starts in
    // the effects of that change, and a pane dropped in between would come back as a new one.
    shown: (at, wanted) => wanted || exiting() === at || (shownLevel() === at && level() !== null),
    style(at) {
      if (level() === null || at >= LEVELS) return undefined;
      const out = exiting() === at;
      return {
        ...motions[at].style,
        ...(out ? FILL : {}),
        // The pane that stays is never restacked (above).
        zIndex: out && restacks ? (sliding() === "push" ? -1 : 1) : 0,
        pointerEvents: out ? "none" : "auto",
      };
    },
    paper: (at) => (level() === null || at >= LEVELS ? "" : PANE_PAPER),
    hidden: (at) => exiting() === at,
    exiting: () => exiting(),
    sliding: () => sliding(),
    held<T>(at: number, read: () => T) {
      // A plain accessor, not a memo: it reads nothing until it is read (a page may hold what it
      // defines further down), and whoever reads it tracks `read` and the slide's state.
      let last: T;
      let has = false;
      return () => {
        const value = read();
        const now = level();
        const leaving = now !== null && now !== at && (exiting() === at || shownLevel() === at);
        if (!leaving || !has) {
          last = value;
          has = true;
        }
        return last;
      };
    },
    still: () => exiting() === null && shownLevel() === level(),
    settled: () =>
      untracked(exiting) === null
        ? Promise.resolve()
        : new Promise<void>((resolve) => {
            waiting.push(resolve);
          }),
  };
}

