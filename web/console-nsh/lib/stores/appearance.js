// What is shown of the two appearance choices, the theme and the font size: nsh takes both as one
// theme (`setTheme`), and each store changes its own half and leaves the other as it is.
import { setColorScheme, setTheme } from "nsh";
import { DEFAULT_THEME, nshTheme, themeOf } from "../core/themes.js";
import { DEFAULT_FONT_LEVEL } from "../core/typography.js";

let shownTheme = DEFAULT_THEME;
let shownLevel = DEFAULT_FONT_LEVEL;

// A theme shown in place of the chosen one while something asks for it (an incognito
// conversation on screen): the choice is kept, and comes back when the override ends.
let override = "";

function show() {
  const theme = themeOf(override || shownTheme);
  setTheme(nshTheme(theme, shownLevel));
  setColorScheme(theme.scheme);
}

/** Shows `id`'s theme at once: its palette, and its own appearance (light or dark). */
export function showTheme(id) {
  shownTheme = id;
  show();
}

/** Shows the interface's text at `level` at once. */
export function showFontLevel(level) {
  shownLevel = level;
  show();
}

/**
 * While an incognito conversation is on screen the Console is dark, as a private window is: the
 * dark theme, or the other dark one for a device that is on it already. `on` false ends it.
 */
export function showIncognitoTheme(on) {
  const next = on ? (themeOf(shownTheme).id === "midnight" ? "bunko" : "midnight") : "";
  if (next === override) return;
  override = next;
  show();
}
