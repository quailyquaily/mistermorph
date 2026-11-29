// Where on the font size slider's track a point is: the track is five equal columns, one a level.
import { FONT_LEVELS } from "../../lib/core/typography.js";

/** The level at `x` points along a track `width` wide, the ends' for a point past them; null before it is laid out. */
export function fontSizeAt(x: number, width: number): number | null {
  if (!(width > 0) || !Number.isFinite(x)) return null;
  const index = Math.floor((x / width) * FONT_LEVELS.length);
  return FONT_LEVELS[Math.min(FONT_LEVELS.length - 1, Math.max(0, index))].level;
}
