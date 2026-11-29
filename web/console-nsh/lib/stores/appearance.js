// What is shown of the two appearance choices, the theme and the font size: nsh takes both as one
// theme (`setTheme`), and each store changes its own half and leaves the other as it is.
import { setColorScheme, setTheme } from "nsh";
import { DEFAULT_THEME, nshTheme, themeOf } from "../core/themes.js";
import { DEFAULT_FONT_LEVEL } from "../core/typography.js";

let shownTheme = DEFAULT_THEME;
let shownLevel = DEFAULT_FONT_LEVEL;

function show() {
  const theme = themeOf(shownTheme);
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
