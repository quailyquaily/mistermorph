// Text put into a draft from outside the keyboard (dictated words, a workspace path): a space
// stands between it and the words it lands beside, and none where there is a space already or the
// neighbour is CJK, which is written without them.

// From the CJK radicals up: kana, ideographs, hangul, full-width punctuation. The ideographic space
// (U+3000) is a space, not a letter.
function isCJK(char: string): boolean {
  return char >= "⺀" && char !== "　";
}

function needsSpace(neighbour: string, edge: string): boolean {
  return neighbour !== "" && !/\s/.test(neighbour) && !isCJK(neighbour) && !/\s/.test(edge);
}

/** `current` with `text` in place of `start`..`end` (UTF-16 units), and the caret right after the text. */
export function insertSpaced(current: string, start: number, end: number, text: string): { value: string; caret: number } {
  const before = current.slice(0, start);
  const after = current.slice(end);
  const lead = needsSpace(before.slice(-1), text.slice(0, 1)) ? " " : "";
  const trail = needsSpace(after.slice(0, 1), text.slice(-1)) ? " " : "";
  const head = `${before}${lead}${text}`;
  return { value: `${head}${trail}${after}`, caret: head.length };
}
