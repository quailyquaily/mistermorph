// The composer field's box. On one row (nothing typed, the composer unfocused) the field sits between
// the add button and the actions, and its line of text shares their centre line. The box does not
// come from the field's measured height, because a multiline field draws its first line at the top of
// its content box. A field sized to its measured text plus even padding (as the composer used to be)
// is only centred when every platform measures the line as LINE_HEIGHT. Instead the field is as tall
// as the controls and the first line box starts where a LINE_HEIGHT line is centred in that height.
// The measured height still fixes the content box, so a line measured a little taller is not scrolled
// or clipped: the extra goes below the line.

import { glassFill } from "../../lib/glassPolicy";
import type { ComposerHold } from "./composerRows";

/** The field's line: the conversation's normal text's (16pt in 27.2pt lines, ChatMarkdown.tsx). The
 *  functions below take the line at the font size shown (`textPoints(COMPOSER_LINE_HEIGHT)`), this
 *  one unless they are given another. */
export const COMPOSER_LINE_HEIGHT = 27.2;
/** The add button and Send: 38pt squares (`size-[38px]` in ChatComposer). */
export const COMPOSER_CONTROL_SIZE = 38;
/** The field's text: its font and size (also the hidden copy's in ComposerMeasure.tsx). */
export const COMPOSER_FIELD_TEXT = "font-mono text-base text-(--text-base)";
const DEFAULT_MAX_ROWS = 20;
/** The field's place above the controls: across the row, with margins that make the text look as far
 *  from the frame's left edge as from its right. The hidden copy that measures the draft there takes
 *  the same class (ComposerMeasure.tsx), or the measured height is another width's. Stretched by the
 *  row rather than `w-full`: a full width plus the margins would run past the row's end. */
export const COMPOSER_TWO_ROW_FIELD = "self-stretch ml-3 mr-2";

/** One row: add, the field, actions. Two rows: the field above the controls, which stay the same
 *  views in the same order (composerLeadClass, composerActionsClass): a control taking the keyboard
 *  focus as the field lets go of it is never made again under it. */
export function composerRowClass(multi: boolean): string {
  return multi ? "gap-2 px-2.5 pb-2 pt-3" : "min-h-[54px] flex-row items-center gap-2.5 px-2.5 py-2";
}

/** The add button's view: before the field on one row; at the frame's foot, left, on two. */
export function composerLeadClass(multi: boolean): string {
  return `flex-row items-center ${multi ? "absolute bottom-2 left-2.5" : ""}`;
}

/** The actions' view: after the field on one row; under it, at the row's end, on two. Held, it is at
 *  the frame's foot without taking room, as the add button is: the frame is too low for both rows. */
export function composerActionsClass(multi: boolean, held: ComposerHold | null = null): string {
  return `shrink-0 flex-row items-center gap-2 ${held ? "absolute bottom-2 right-2.5" : multi ? "self-end" : ""}`;
}

/** The one row's height, its least (`min-h-[54px]`) and its padding (`py-2`), and where two rows'
 *  field is in theirs (`pt-3`; `px-2.5` and the slot's `ml-3`). */
const ONE_ROW_HEIGHT = 54;
const ONE_ROW_PADDING = 8;
const TWO_ROW_TOP = 12;
const TWO_ROW_LEFT = 22;
/** Where the one row's field starts past the view before it: the row's padding and its gap. */
const ONE_ROW_LEFT = 20;

/** What holds two rows in the shape of the one they were made of (composerRows.ts ComposerHold): the
 *  row's height, and how far the field's slot is from its own place, to the one row's. `lead` is the
 *  width of the view before the field there. */
export function composerHeldShape(held: ComposerHold, lead = COMPOSER_CONTROL_SIZE, line = COMPOSER_LINE_HEIGHT): { height: number; left: number; top: number } {
  const box = composerFieldBox(false, line, undefined, line);
  const height = Math.max(ONE_ROW_HEIGHT, box.height + 2 * ONE_ROW_PADDING);
  // A draft has no line on the one row to start from.
  if (held === "draft") return { height, left: 0, top: 0 };
  return { height, left: ONE_ROW_LEFT + lead - TWO_ROW_LEFT, top: (height - box.height) / 2 + box.paddingTop - TWO_ROW_TOP };
}

/** The field's box while two rows are held in the one row's shape: one line of an empty field, next to
 *  nothing of a draft (none at all would be no view to ease from on some platforms). */
export function composerHeldBox(held: ComposerHold, line = COMPOSER_LINE_HEIGHT): ComposerFieldBox {
  return { ...composerFieldBox(true, line, undefined, line), ...(held === "draft" ? { height: 1 } : {}) };
}

/** The text's height: what the field reports, at least one line, at most the maximum rows. */
export function composerContentHeight(measured: number, maxRows = DEFAULT_MAX_ROWS, line = COMPOSER_LINE_HEIGHT): number {
  const height = Number.isFinite(measured) ? measured : line;
  return Math.max(line, Math.min(height, maxRows * line));
}

export interface ComposerFieldBox {
  height: number;
  paddingTop: number;
  paddingBottom: number;
  lineHeight: number;
}

/** The field's height, vertical padding and line height for `measured` text height. */
export function composerFieldBox(multi: boolean, measured: number, maxRows = DEFAULT_MAX_ROWS, line = COMPOSER_LINE_HEIGHT): ComposerFieldBox {
  const content = composerContentHeight(measured, maxRows, line);
  if (multi) return { height: content, paddingTop: 0, paddingBottom: 0, lineHeight: line };
  const paddingTop = Math.max(0, (COMPOSER_CONTROL_SIZE - line) / 2);
  const height = Math.max(COMPOSER_CONTROL_SIZE, paddingTop + content);
  return { height, paddingTop, paddingBottom: height - paddingTop - content, lineHeight: line };
}

/** The colour of the composer's 1pt frame: on a phone, the design's composer border (`line`,
 *  design/ui-refresh.html's `.composer`); on a desktop, the fields' `input`, as before. On a
 *  phone `input` over the field's white is too pale to see where the composer begins. */
export function composerFrameBorder(mobile: boolean): "border-line" | "border-input" {
  return mobile ? "border-line" : "border-input";
}

/** The composer's frame. Only the border's colour differs between a phone and a desktop: its width
 *  and radius are the same, so switching never moves anything. The border is the same in every
 *  state: idle, focused, typing, sending, running (the beam rides it), after a send and with a kept
 *  draft. Focus shows as the shadow alone. A focus colour (it was `border-blue/45`) replaced the
 *  light border while the field had the focus, and the frame only got it back when it lost the
 *  focus. Only the shadow eases (`transition-shadow`), so the border never animates.
 *  `glass`: over a conversation, where the window draws glass (lib/glass.ts), the frame's fill is
 *  the glass tint and the conversation shows through it, blurred (the frame's style takes
 *  `glassStyle()`); else it is the field's own fill. */
export function composerFrameClass(mobile: boolean, glass = false): string {
  return `relative ${COMPOSER_RADIUS_CLASS} border ${composerFrameBorder(mobile)} ${glassFill("composer", glass)} transition-shadow duration-[260ms] focus-within:shadow-md`;
}

/** The frame's corner radius: half the one-row height, so one row is a pill; its round controls
 *  sit 8pt in, concentric with the corners (19 + 8). */
export const COMPOSER_RADIUS = 27;
/** The radius as the class the frame and the voice bar take (a literal, so the class is found). */
export const COMPOSER_RADIUS_CLASS = "rounded-[27px]";

/**
 * The voice bar (the strip above the field while it records or transcribes: the dot, the time, the
 * live words, its two buttons): rounded as the frame it lies in is (COMPOSER_RADIUS, so one line of
 * it is a pill, as one row of the composer is) and clipping what it holds to that shape. The same
 * on the landing composer, in a conversation and on a phone: the frame's radius is one everywhere.
 * Its ends are padded past the curve.
 */
export const COMPOSER_VOICE_BAR_CLASS = `mx-2.5 mt-2.5 flex-row items-center gap-2 overflow-hidden ${COMPOSER_RADIUS_CLASS} bg-paper py-1 pl-3 pr-1.5`;

/** The quote bar of a message being edited (FT140): the voice bar's shape, one line high. */
export const COMPOSER_QUOTE_BAR_CLASS = COMPOSER_VOICE_BAR_CLASS;
