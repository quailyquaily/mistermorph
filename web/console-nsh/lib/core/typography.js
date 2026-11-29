// The interface's font size: five levels, each a multiple of the text as the console was drawn. The
// classes name their sizes and line heights as theme tokens (theme.json's `text-*` and `leading-*`:
// docs/console/font-size.md), so a level is a theme whose size tokens are multiplied, on every
// platform alike. Nothing but text is scaled: not icons, not touch targets. What the system or the
// browser enlarges on its own is on top of it.
import builtin from "../../theme.json" with { type: "json" };

/** The levels in order, the smallest first. */
export const FONT_LEVELS = Object.freeze([
  Object.freeze({ level: 1, scale: 0.9, nameKey: "settings_font_size_small" }),
  Object.freeze({ level: 2, scale: 1, nameKey: "settings_font_size_standard" }),
  Object.freeze({ level: 3, scale: 1.15, nameKey: "settings_font_size_large" }),
  Object.freeze({ level: 4, scale: 1.3, nameKey: "settings_font_size_extra_large" }),
  Object.freeze({ level: 5, scale: 1.5, nameKey: "settings_font_size_largest" }),
]);

export const FONT_LEVEL_MIN = 1;
export const FONT_LEVEL_MAX = 5;
/** A device's level while it chose none: the console's own sizes. */
export const DEFAULT_FONT_LEVEL = 2;

/** The level a stored value says; the default one for none, and for anything that is not a level. */
export function storedFontLevel(value) {
  const text = typeof value === "number" || typeof value === "string" ? String(value).trim() : "";
  return /^[1-5]$/.test(text) ? Number(text) : DEFAULT_FONT_LEVEL;
}

/** The level nearest to `value` (a slider's position), within the bounds. */
export function clampFontLevel(value) {
  const number = Math.round(Number(value));
  if (!Number.isFinite(number)) return DEFAULT_FONT_LEVEL;
  return Math.min(FONT_LEVEL_MAX, Math.max(FONT_LEVEL_MIN, number));
}

/** A level's multiple. */
export const fontLevelScale = (level) => FONT_LEVELS[storedFontLevel(level) - 1].scale;

/** A size or a line height in points at a level, to a hundredth of a point. */
export function scalePoints(points, level) {
  const scale = fontLevelScale(level);
  return scale === 1 ? points : Math.round(points * scale * 100) / 100;
}

/**
 * theme.json's sizes (`text-*`), line heights (`leading-*`) and the widths of columns that hold
 * text (`col-*`: a clock, a share, a row's label), in points, by token.
 */
const SIZES = Object.entries(builtin.cssVars.theme)
  .filter(([name]) => /^(text|leading|col)-/.test(name))
  .map(([name, value]) => [name, parseFloat(value)]);

/** The size tokens at a level, as a theme has them. A column grows with its text and never narrows. */
export function sizeTokens(level) {
  return Object.fromEntries(
    SIZES.map(([name, points]) => {
      const size = scalePoints(points, level);
      return [name, `${name.startsWith("col-") ? Math.max(points, size) : size}px`];
    }),
  );
}
