// What a page shows above an open side pane (ui.tsx `SidePane`), and above its scrim: the Settings
// page's save bar, so that what is edited in the pane can be saved without closing it.
//
// A side pane is a sheet, and a sheet is drawn over the whole surface with everything of the page
// under its scrim, whatever `zIndex` the page gives a view: a press on a bar of the page reaches
// the scrim, which closes the pane. What is put here is drawn by the pane itself, in an overlay of
// the sheet, so it is above the scrim and takes its own presses.
import type { JSX } from "nsh";
import { signal } from "nsh";

/** Draws what goes above the open pane; null when nothing does. One page at a time sets it. */
export const sidePaneOver = signal<(() => JSX.Element) | null>(null);

/** How many side panes are open: a page's bar goes above them (`sidePaneOver`) while any is. */
export const openSidePanes = signal(0);
