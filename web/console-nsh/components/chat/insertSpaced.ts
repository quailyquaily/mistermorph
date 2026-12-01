// Text put into a draft from outside the keyboard (dictated words, a workspace path): a space
// stands between it and the words it lands beside. There is none where there is a space already,
// beside CJK (written without them), or on the side punctuation or a path is joined on.

// Characters the text follows without a space: opening brackets, the separators of a path, and the
// marks of a mention and a hashtag. Quotes and the dot open only in some places (joinsAfter).
const OPENING = "([{“‘/\\@#";
const QUOTES = "\"'`";
// Characters the text precedes without a space: closing brackets, quotes, the marks that end a
// sentence or a part of it, and the separators of a path.
const CLOSING = ".,!?:;)]}”’/\\" + QUOTES;

// Blocks written without spaces, first and last code point. Hangul syllables and emoji lie between
// and above them and are not in it: Korean has spaces between its words.
const CJK_RANGES: readonly (readonly [number, number])[] = [
  [0x2e80, 0x2fff], // Radicals, ideographic description characters
  [0x3001, 0x4dff], // Punctuation (not U+3000, a space), kana, bopomofo, compatibility, Extension A
  [0x4e00, 0xa4cf], // Unified ideographs, Yi
  [0xf900, 0xfaff], // Compatibility ideographs
  [0xfe10, 0xfe6f], // Vertical, compatibility and small forms
  [0xff00, 0xffef], // Full-width forms
  [0x20000, 0x2ffff], // Extension B and up, compatibility ideographs supplement
];

function isCJK(char: string): boolean {
  const code = char.codePointAt(0) ?? 0;
  return CJK_RANGES.some(([first, last]) => code >= first && code <= last);
}

const isSpace = (char: string) => /^\s/.test(char);
const isWord = (char: string) => /^[\p{L}\p{N}_]/u.test(char);

/** The text's first character, whole: one above U+FFFF is two UTF-16 units. */
function firstChar(text: string): string {
  return Array.from(text.slice(0, 2))[0] ?? "";
}

/** The text's last character, whole. */
function lastChar(text: string): string {
  return Array.from(text.slice(-2)).pop() ?? "";
}

/** Whether text goes right after `before`'s last character; `next` is what followed it in the draft. */
function joinsAfter(before: string, next: string): boolean {
  const char = lastChar(before);
  if (OPENING.includes(char)) return true;
  const previous = lastChar(before.slice(0, -char.length));
  // A name's dot (`README.md`) has its extension after it, and a dotfile's starts the name; the
  // others end a sentence, or an ellipsis.
  if (char === ".") return isWord(next) || "-/\\".includes(next || " ") || previous === "" || isSpace(previous) || "/\\".includes(previous);
  // A quote after a word or a sentence's end closes, unless it is an apostrophe (`it's`).
  if (QUOTES.includes(char)) return isWord(next) || !(isWord(previous) || ".,!?)]}".includes(previous || " "));
  return false;
}

function needsSpace(neighbour: string, edge: string): boolean {
  return neighbour !== "" && !isSpace(neighbour) && !isCJK(neighbour) && !isSpace(edge);
}

/** `current` with `text` in place of `start`..`end` (UTF-16 units), and the caret right after the text. */
export function insertSpaced(current: string, start: number, end: number, text: string): { value: string; caret: number } {
  const before = current.slice(0, start);
  const after = current.slice(end);
  const next = firstChar(after);
  const lead = needsSpace(lastChar(before), firstChar(text)) && !joinsAfter(before, firstChar(current.slice(start))) ? " " : "";
  const trail = needsSpace(next, lastChar(text)) && !CLOSING.includes(next) ? " " : "";
  const head = `${before}${lead}${text}`;
  return { value: `${head}${trail}${after}`, caret: head.length };
}
