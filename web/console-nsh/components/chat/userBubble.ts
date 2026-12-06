// The shape of a sent message's bubble (ChatHistoryItem): one frame around its text and the files
// it carried, whose pills (filePill.ts) sit inside it.

/** The sent bubble's frame. Its parts pad themselves: the text block, the file pills. */
export const BUBBLE_CLASS = "max-w-[557px] rounded-[14px] rounded-tr-[2px] border border-line-soft bg-card";

/** The bubble of the message being edited (FT140): the same frame, its edge blue, as the composer's
 *  quote bar points at it. */
export const BUBBLE_EDITING_CLASS = "max-w-[557px] rounded-[14px] rounded-tr-[2px] border border-blue bg-card";

/**
 * The file pills' block inside the bubble: 3pt above and below, 4pt in from the sides, 4pt between
 * pills. A pill's ends are round (half its height, 13pt or more), more than the 10pt concentric with
 * the bubble's 14pt corners 4pt out, so its border and its hover and pressed fill stay inside the
 * bubble's curve at every corner, the 2pt tail included.
 */
export const FILES_CLASS = "gap-1 px-1 py-[3px]";

/**
 * The agent's reaction emoji on a sent bubble: hung on the bubble's bottom left corner, 8pt out to
 * the left and 6pt below, the rest of it over the corner (inside the text block's padding, so it
 * covers no words). A 20pt box at least, the emoji centred in it, so it overlaps the corner however
 * wide the glyph is drawn. Absolute on the bubble's own box: it takes no part in the row's layout,
 * and its 6pt below the bubble stop short of the time and buttons 7pt down.
 */
export const REACTION_CLASS = "absolute -bottom-[6px] -left-2 h-5 min-w-5 items-center justify-center";
