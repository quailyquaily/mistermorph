// The head of a card: one row of a fixed height (a title, its meta, actions) at the console's own
// text sizes. Enlarged (docs/console/font-size.md), what does not fit the row goes on to the next
// and the head grows with it.
import { textEnlarged } from "../../lib/stores/index.js";

/**
 * The head row's classes beside its own. Its lines are centred in the row as a whole
 * (`content-center`): a wrapping row packs its lines at the top otherwise, so a title alone, which
 * is shorter than the row's least height, would sit above the middle.
 */
export const headRowClass = () => (textEnlarged() ? "flex-wrap content-center gap-y-1 py-2" : "");
/** The head row's height. */
export const headRowHeight = (height: number) => (textEnlarged() ? { minHeight: height } : { height });
/** The meta's: the room left of the row, or a row of its own where it does not fit. */
export const headMetaClass = () => (textEnlarged() ? "shrink grow" : "flex-1");
