// Going on to another page from a list or a menu shown as a sheet. In a browser an open sheet has a
// history entry of its own, which it steps back over as it closes. A page opened before that step would
// be the entry stepped back from, and the reader would be where they were again: so the page opens once
// that step has come. Everywhere else it opens at once.
import { cleanup, untracked } from "nsh";
import { isBrowser, onHistoryPop } from "../../lib/platform";
import { currentRoute, historyLocation } from "../../lib/router";

/** Should the step never come, the page still opens: later than any sheet takes to slide out. */
const STEP_WAIT_MS = 900;

/** Made by the component the page belongs to: a listener made in a row's press goes with the row, before the step comes. */
export function createAfterSheet() {
  let waiting: { at: string; run: () => void } | null = null;
  const gone = (one: typeof waiting) => {
    if (!one || waiting !== one) return;
    waiting = null;
    one.run();
  };
  cleanup(
    onHistoryPop((location) => {
      const one = waiting;
      if (!one) return;
      if (historyLocation(location) === one.at) setTimeout(() => gone(one), 0);
      // A step elsewhere is the user's own: that is where they went.
      else waiting = null;
    }),
  );
  cleanup(() => {
    waiting = null;
  });
  /** Call it as the sheet is closed. */
  return (run: () => void) => {
    if (!isBrowser()) return run();
    const one = { at: untracked(currentRoute).fullPath, run };
    waiting = one;
    setTimeout(() => gone(one), STEP_WAIT_MS);
  };
}
