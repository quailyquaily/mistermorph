// Whether the composer lays out in one row (add, field, actions) or two (the field above the
// controls). One row is the compact composer of nothing to say: an empty draft, and no one at it. It
// expands as soon as the field takes the focus (or one of its menus, the voice or an edit is under
// way: ChatComposer's `expanded`), and stays expanded while there is a draft, focused or not. So
// typing never changes the rows, and neither does what the draft measures: the field's width is the
// same for every draft (a layout decided from the field's own height fed back on itself).
//
// Two rows start at one line, as tall as the draft across the row past that, measured by a hidden
// copy of the field (ComposerMeasure.tsx).
//
// The copy reports after it has laid a new draft out. Until it has, its height belongs to an earlier
// draft, and a layout decided from it could move one way and straight back. So a draft not measured
// yet keeps the layout it has, except for what its text alone decides: a line break is two rows. (A
// draft restored in an unfocused composer is on one row for the moment it takes to measure it, and
// then moves once.)
import { batch, cleanup, effect, LayoutAnimation, reduceMotion, type Accessor, type Signal, untracked } from "nsh";
import { COMPOSER_LINE_HEIGHT } from "./composerField";

/** `one`: add, the field, actions. `two`: the field across the row, above the controls. */
export type ComposerRows = "one" | "two";

/** The draft's laid-out height across the row, the draft it was measured for (`null`: not measured
 *  yet), and whether the copy has surely laid that draft out (`settled`): what is reported in the
 *  frames right after an edit is the edit's, what comes later a new width's. */
export interface ComposerMeasures {
  height: number;
  text: string | null;
  settled: boolean;
}

/** The rows, and the height of the text at the width the field takes in them. */
export interface ComposerLayout {
  rows: ComposerRows;
  height: number;
}

export const ONE_ROW: ComposerLayout = { rows: "one", height: COMPOSER_LINE_HEIGHT };

/** Two rows just made of the one, still in its shape, before they ease to their own: the field is
 *  above the controls and as wide as it stays, in a frame as tall as the one row and over controls
 *  where they were. `line`: an empty field, its line where it was. `draft`: a field with a draft, from
 *  no height at all, as its lines would lie over the controls. (composerField.ts has the geometry.) */
export type ComposerHold = "line" | "draft";

/** How long a change of rows takes, and one of height: the console's motion family, 120 to 260 ms. */
export const COMPOSER_ROWS_MS = 200;
export const COMPOSER_HEIGHT_MS = 180;

/** The layout for `text`, given its measures, the layout shown now and whether the composer is
 *  `expanded` (focused, or otherwise in use). Only an empty draft in a composer not in use is one
 *  row. A line break is two rows at once, measured or not, and its draft a line taller for each
 *  break at least (headless engines measure a break as no break). */
export function composerLayout(
  text: string,
  measures: ComposerMeasures,
  current: ComposerLayout = ONE_ROW,
  line = COMPOSER_LINE_HEIGHT,
  expanded = false,
): ComposerLayout {
  // One line at least, and one more for each line break.
  const minimum = text.split("\n").length * line;
  // Reports are rounded up to whole points: a height reported as the minimum is the minimum, so that
  // the field does not grow by a fraction of a point as the report comes in.
  const fitted = (height: number) => (height <= Math.ceil(minimum) ? minimum : height);
  if (text === "") {
    if (!expanded) return ONE_ROW;
    // The empty field's line as the copy measures it, once it has: a platform that lays a line out
    // taller than `line` lays out the first character's so too, and the field keeps its height.
    return { rows: "two", height: measures.text === "" ? fitted(measures.height) : minimum };
  }
  if (measures.text !== text) {
    // Not measured yet: keep what shows, unless the text alone or the composer's use says two rows.
    if (current.rows === "one" && !expanded && !text.includes("\n")) return current;
    return { rows: "two", height: Math.max(current.rows === "two" ? current.height : 0, minimum) };
  }
  return { rows: "two", height: fitted(measures.height) };
}

export function sameComposerLayout(a: ComposerLayout, b: ComposerLayout): boolean {
  return a.rows === b.rows && Math.abs(a.height - b.height) < 0.5;
}

/** Keeps `layout` on composerLayout's answer for the draft and its measures, and eases the frame from
 *  one shape to the next (nsh animates the frames a commit moves; reduced motion: none of it). The
 *  rows and the height change together, at once; only what is drawn eases.
 *
 *  One row to two: eased as it is, the field would sweep from the one-row width to the full width and
 *  its text reflow on the way. So the rows change in two steps. The first snaps, and takes the field
 *  to its full width while `held` keeps the shape of the one row (ComposerHold): the frame's height,
 *  the controls and the field's line stay where they were. Once that has been drawn, `held` goes and
 *  the rest eases, with no width left to change.
 *
 *  Two rows to one: only an empty draft's, in a composer no longer in use. There is no text to reflow,
 *  so it eases in one step, the field's width along with the rest. A step that snaps would cut short
 *  the ease of the height that clearing the draft began (a phone's Send: cleared, and collapsed 100 ms
 *  later); this one goes on from where that is. So does an empty composer taken up again before such
 *  an ease has ended: eased in one step too.
 *
 *  Above the controls the width stays, so a change of height that an edit made there eases (the Vue
 *  composer's height transition). Two do not, as an eased commit eases every frame in it and would
 *  take other moves along (both seen in Chrome): a height that comes in before a change of rows has
 *  been drawn (a pasted draft's full-width height just after its rows: the field slid in from the
 *  one-row place), which is in the shape the held one eases to; and a height that a new width made (a
 *  resize: the controls' row eased to its new width), which snaps. `line` is a line's height at the
 *  font size shown; `expanded`: the composer is in use (composerLayout). Without `held` a change of
 *  one row to two snaps. */
export function followComposerLayout(
  layout: Signal<ComposerLayout>,
  text: Accessor<string>,
  measures: Accessor<ComposerMeasures>,
  line: Accessor<number> = () => COMPOSER_LINE_HEIGHT,
  expanded: Accessor<boolean> = () => false,
  held?: Signal<ComposerHold | null>,
): void {
  let rowsMoving = 0;
  // The draft the layout shown was decided for.
  let shownFor = "";
  // When the ease under way has ended, and whether the layout has been decided before (the first is
  // what the composer starts as: nothing is shown yet for it to ease from).
  let easedBy = 0;
  let started = false;
  const ease = (duration: number) => {
    if (reduceMotion()) return;
    LayoutAnimation.configureNext({ duration, update: { type: "easeInEaseOut" } });
    easedBy = Date.now() + duration;
  };
  const release = () => {
    if (!held || !untracked(held)) return;
    ease(COMPOSER_ROWS_MS);
    held.set(null);
  };
  effect(() => {
    const draft = text();
    const measured = measures();
    const lineHeight = line();
    const inUse = expanded();
    untracked(() => {
      const first = !started;
      started = true;
      const current = layout();
      const next = composerLayout(draft, measured, current, lineHeight, inUse);
      if (sameComposerLayout(current, next)) {
        // Unchanged once the copy has laid this draft out, the layout shown is this draft's: a
        // height that comes next is a new width's. Heights from an earlier draft leave it with that
        // draft.
        if (measured.text === draft && measured.settled) shownFor = draft;
        return;
      }
      let hold: ComposerHold | null = held?.() ?? null;
      if (next.rows !== current.rows) {
        // Two rows still held go back to the one row they look like: nothing to ease.
        const asHeld = hold !== null;
        hold = null;
        if (!first && !asHeld && !reduceMotion()) {
          if (draft === "" && (next.rows === "one" || Date.now() < easedBy)) ease(COMPOSER_ROWS_MS);
          else if (next.rows === "two" && held) hold = draft === "" ? "line" : "draft";
        }
        if (rowsMoving) cancelAnimationFrame(rowsMoving);
        // Two frames: the one that lays the new rows out, and the one that draws them.
        rowsMoving = requestAnimationFrame(() => {
          rowsMoving = requestAnimationFrame(() => {
            rowsMoving = 0;
            release();
          });
        });
      } else if (!rowsMoving && draft !== shownFor) {
        ease(COMPOSER_HEIGHT_MS);
      }
      shownFor = draft;
      batch(() => {
        held?.set(hold);
        layout.set(next);
      });
    });
  });
  // The composer gone, the frames it waits for ease nothing.
  effect(() => cleanup(() => cancelAnimationFrame(rowsMoving)));
}
