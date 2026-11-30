// The text of a paste the composer holds (FT223): the field reports its pastes and puts nothing in
// (nsh's `pasteBehavior="report"`, where the platform can put text in later: the desktop app), and the
// text goes in, with the field's `insertText`, once it is known to be wanted, or never. It goes where
// the user pasted it: the selection of that moment follows what is edited meanwhile, and nothing
// typed or selected since is overwritten. Nothing is put in to be taken out again.

/** A selection, in UTF-16 units; a caret when its ends are equal. */
export interface TextRange {
  start: number;
  end: number;
}

/** A paste's text, held: one of the two, once; the rest does nothing. */
export interface PasteInsertion {
  /** Puts the text in, exactly as it was pasted. */
  insert: () => void;
  /** The text goes nowhere. */
  drop: () => void;
}

/**
 * Where `range` of `before` is in `after`, by the one stretch they differ in. An edit at a caret, or
 * after the range, leaves it; one before it moves it; one inside it, or over it (its text was replaced
 * or deleted), leaves a caret where the range began, so that nothing new is taken for it.
 */
export function movedRange(before: string, after: string, range: TextRange): TextRange {
  if (before === after) return range;
  const shortest = Math.min(before.length, after.length);
  let start = 0;
  while (start < shortest && before[start] === after[start]) start += 1;
  let same = 0;
  while (same < shortest - start && before[before.length - 1 - same] === after[after.length - 1 - same]) same += 1;
  const end = before.length - same;
  if (range.end <= start) return range;
  if (range.start >= end) {
    const by = after.length - before.length;
    return { start: range.start + by, end: range.end + by };
  }
  const caret = Math.min(range.start, start);
  return { start: caret, end: caret };
}

export interface HeldPasteField {
  /** The field's text, as last heard. */
  value: () => string;
  /** An input method is composing in the field: nothing can be put in until it ends (`composed`). */
  composing: () => boolean;
  /** Selects in the field. */
  select: (range: TextRange) => void;
  /** Puts text in place of the field's selection, as the user's edit. */
  insertText: (text: string) => void;
}

interface Held {
  order: number;
  range: TextRange;
  text: string;
  wanted: boolean;
}

/**
 * The pastes a field holds. `changed` hears each text of the field, `selected` each of its selections,
 * `composed` a composition's end. (Not every platform reports where what was put in leaves the caret:
 * that is known here.)
 */
export function createHeldPastes(field: HeldPasteField) {
  let held: Held[] = [];
  let known = field.value();
  let selection: TextRange = { start: known.length, end: known.length };
  let order = 0;

  const within = (range: TextRange, text: string): TextRange => {
    const start = Math.min(Math.max(0, range.start), text.length);
    return { start, end: Math.min(Math.max(start, range.end), text.length) };
  };

  function changed(text: string) {
    if (text === known) return;
    for (const paste of held) paste.range = movedRange(known, text, paste.range);
    known = text;
  }

  function write(paste: Held) {
    held = held.filter((other) => other !== paste);
    changed(field.value());
    const at = within(paste.range, known);
    const caret = within(selection, known);
    // The field breaks a line its own way: what it counts is what it holds.
    const length = paste.text.replace(/\r\n?/g, "\n").length;
    const by = length - (at.end - at.start);
    if (caret.start === at.start && caret.end === at.end) {
      field.insertText(paste.text);
      selection = { start: at.start + length, end: at.start + length };
    } else {
      field.select(at);
      field.insertText(paste.text);
      // The user is elsewhere by now, and stays there.
      if (caret.start >= at.end) selection = { start: caret.start + by, end: caret.end + by };
      else if (caret.end <= at.start) selection = caret;
      else selection = { start: at.start + length, end: at.start + length };
      field.select(selection);
    }
    known = known.slice(0, at.start) + paste.text.replace(/\r\n?/g, "\n") + known.slice(at.end);
    for (const other of held) {
      const { start, end } = other.range;
      if (start === end && at.start === at.end && start === at.start) {
        // At one caret, the earlier paste is before the later one.
        if (other.order > paste.order) other.range = { start: start + by, end: end + by };
      } else if (end <= at.start) {
        // Before it.
      } else if (start >= at.end) {
        other.range = { start: start + by, end: end + by };
      } else {
        // It was to replace some of the same text, which is this paste's now.
        const caret = at.start + (other.order < paste.order ? 0 : length);
        other.range = { start: caret, end: caret };
      }
    }
  }

  /** A paste made now, at the field's selection. */
  function hold(text: string): PasteInsertion {
    changed(field.value());
    const paste: Held = { order: ++order, range: within(selection, known), text, wanted: false };
    held.push(paste);
    return {
      insert() {
        if (paste.wanted || !held.includes(paste)) return;
        paste.wanted = true;
        if (text === "") held = held.filter((other) => other !== paste);
        else if (!field.composing()) write(paste);
      },
      drop() {
        if (!paste.wanted) held = held.filter((other) => other !== paste);
      },
    };
  }

  function selected(range: TextRange) {
    selection = range;
  }

  /** A composition ended, and its text is in the field: what waited for it goes in. */
  function composed() {
    for (const paste of held.filter((each) => each.wanted)) write(paste);
  }

  return { hold, changed, selected, composed };
}
