import { DEFAULT_FONT_LEVEL, clampFontLevel, fontLevelScale, scalePoints, storedFontLevel } from "../core/typography.js";
import { localStore } from "../platform";
import { showFontLevel } from "./appearance.js";
import { reactiveRecord } from "./reactive-record.js";

// Under the "mistermorph" prefix: the web host reads back only the keys it knows the prefix of (host.js).
const FONT_SIZE_STORAGE_KEY = "mistermorph.fontSize";

/** The interface's font size, kept on this device: a level of 1 to 5, 2 unless the device chose another. */
const fontSizeState = reactiveRecord(
  { level: DEFAULT_FONT_LEVEL },
  {
    /** Shows the interface at `level` at once and keeps the choice on this device. */
    setLevel(level) {
      const next = clampFontLevel(level);
      if (next === this.level && localStore.getItem(FONT_SIZE_STORAGE_KEY) === String(next)) return;
      this.level = next;
      showFontLevel(next);
      localStore.setItem(FONT_SIZE_STORAGE_KEY, String(next));
    },
    /** The stored level, applied before the first page mounts; nothing stored, or nothing known, is the default one. */
    hydrateFontSize() {
      this.level = storedFontLevel(localStore.getItem(FONT_SIZE_STORAGE_KEY));
      showFontLevel(this.level);
    },
  },
);

/** The multiple text is drawn at (tracked), for the sizes a class cannot say. */
export const textScale = () => fontLevelScale(fontSizeState.level);
/** Whether text is larger than the console's own sizes (tracked): rows cut to one line wrap then. */
export const textEnlarged = () => textScale() > 1;
/** A size or a line height in points at the current level (tracked). */
export const textPoints = (points) => scalePoints(points, fontSizeState.level);

export { fontSizeState, FONT_SIZE_STORAGE_KEY };
