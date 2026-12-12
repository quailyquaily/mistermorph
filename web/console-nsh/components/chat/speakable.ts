// What of a reply is read aloud in a voice conversation, and in which pieces.
//
// A reply is Markdown that arrives while it is written. `nextSpeech` takes the text so far and how
// much of it was already taken, and returns the next piece that is ready: whole sentences, with
// the marks of Markdown taken out and code blocks left out. The first piece is one sentence, so
// the voice starts early; later ones hold a few, so the voice is not cut at every full stop.

/** A piece that need not be heard at once is closed at the first sentence end past this many characters. */
export const PIECE_TARGET = 160;
/** A run without a sentence end is cut at a space once it is this long (the server reads 1200 at most). */
const PIECE_MAX = 600;

// The end of a sentence: Latin marks before a space or the end, CJK marks anywhere, a line break.
const SENTENCE_END = /[.!?…]+["')\]]*(?=\s|$)|[。！？]+[」』”’）]*|\n+/g;
const FENCE = /^[ \t]*(```|~~~)/gm;

export interface Speech {
  /** The words to read; "" when the taken text has none (a code block, a rule). */
  text: string;
  /** How much of the reply is taken once this piece is. */
  taken: number;
}

/**
 * The next piece of `reply` after `taken` characters, or null while none is ready. `done` says the
 * reply is finished, so what is left is taken whole. `least` is how long a piece should be: 0 takes
 * the first whole sentence (nothing is being said, so the voice should start), PIECE_TARGET
 * gathers a few sentences while an earlier piece is still heard.
 */
export function nextSpeech(reply: string, taken: number, done: boolean, least = 0): Speech | null {
  const rest = reply.slice(taken);
  if (!rest) return null;
  // An open code block is not read, and nothing after it is ready until it closes. What stands
  // before it is: the block may take long to write.
  const fences = [...rest.matchAll(FENCE)].map((match) => match.index);
  const open = fences.length % 2 === 1 && !done;
  const ready = open ? rest.slice(0, fences.at(-1)) : rest;
  // Long enough to be a piece, and with words at all: a code block alone is not one.
  const long = (end: number) => {
    const words = speakable(ready.slice(0, end)).length;
    return words > 0 && words >= least;
  };
  let end = -1;
  SENTENCE_END.lastIndex = 0;
  for (let match = SENTENCE_END.exec(ready); match; match = SENTENCE_END.exec(ready)) {
    const at = match.index + match[0].length;
    const lineBreak = match[0].startsWith("\n");
    if (fences.filter((fence) => fence < at).length % 2 === 1) continue;
    // "1." of a numbered list and "e.g." read on.
    if (match[0] === "." && /(^|\s)(\d+|[A-Za-z])\.$/.test(ready.slice(0, at))) continue;
    // While the reply is written, a mark at its very end may still grow ("3." then "3.5").
    if (at === rest.length && !done && !lineBreak) break;
    end = at;
    if (long(at)) break;
  }
  if (end < 0 || !long(end)) {
    if (done || open) end = ready.length;
    else if (end < 0 && ready.length >= PIECE_MAX) end = Math.max(ready.lastIndexOf(" ", PIECE_MAX), 1);
    else return null;
  }
  if (end <= 0) return null;
  return { text: speakable(ready.slice(0, end)), taken: taken + end };
}

/** The words of a piece of Markdown, as they are read aloud. */
export function speakable(markdown: string): string {
  return (
    markdown
      // Code blocks are not read.
      .replace(/^[ \t]*(```|~~~)[\s\S]*?(^[ \t]*\1[ \t]*$|$(?![\s\S]))/gm, " ")
      // Images go; links keep their words; bare addresses go.
      .replace(/!\[[^\]]*\]\([^)]*\)/g, " ")
      .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
      .replace(/<?https?:\/\/[^\s>)]+>?/g, " ")
      .replace(/<[^>\n]+>/g, " ")
      // Table rules and cell bars, rules, quote marks, heading marks, list marks.
      .replace(/^[ \t]*\|?[ \t:|-]*-{3,}[ \t:|-]*$/gm, " ")
      .replace(/^[ \t]*\||\|[ \t]*$/gm, "")
      .replace(/[ \t]*\|[ \t]*/g, ", ")
      .replace(/^[ \t]*([-*_][ \t]*){3,}$/gm, " ")
      .replace(/^[ \t]*>+[ \t]?/gm, "")
      .replace(/^[ \t]*#{1,6}[ \t]+/gm, "")
      .replace(/^[ \t]*[-*+][ \t]+(\[[ xX]\][ \t]+)?/gm, "")
      // Emphasis and code marks.
      .replace(/(\*\*|__|~~|`)/g, "")
      .replace(/(^|[\s(])[*_]([^\s*_])/g, "$1$2")
      .replace(/([^\s*_])[*_](?=[\s).,!?:;]|$)/g, "$1")
      .replace(/\s+/g, " ")
      .replace(/^[\s,]+|[\s,]+$/g, "")
  );
}
