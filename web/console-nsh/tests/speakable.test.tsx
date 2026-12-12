// What of a reply a voice conversation reads aloud, and in which pieces (components/chat/speakable.ts).
import { expect, test } from "nsh/test";
import { nextSpeech, PIECE_TARGET, speakable } from "../components/chat/speakable";

/** Every piece of a reply that arrives all at once. */
function pieces(reply: string, least = 0): string[] {
  const out: string[] = [];
  let taken = 0;
  for (let piece = nextSpeech(reply, taken, true, least); piece; piece = nextSpeech(reply, taken, true, least)) {
    if (piece.text) out.push(piece.text);
    taken = piece.taken;
  }
  return out;
}

test("Markdown is read as its words", () => {
  expect(speakable("## Plan\n\n- **First**, open the [docs](https://example.com/a).\n- Then run `go test`.")).toBe("Plan First, open the docs. Then run go test.");
  expect(speakable("See https://example.com/x for more.")).toBe("See for more.");
  expect(speakable("Before.\n\n```go\nfmt.Println(1)\n```\n\nAfter.")).toBe("Before. After.");
  expect(speakable("> a *quoted* line\n\n---\n\n| A | B |\n|---|---|\n| 1 | 2 |")).toBe("a quoted line A, B 1, 2");
  expect(speakable("2 * 3 is 6, and snake_case stays.")).toBe("2 * 3 is 6, and snake_case stays.");
});

test("while a reply is written, only whole sentences are taken", () => {
  expect(nextSpeech("Hello there", 0, false)).toBe(null);
  // The mark at the very end may still grow.
  expect(nextSpeech("It costs 3.", 0, false)).toBe(null);
  expect(nextSpeech("It costs 3.5 dollars. And", 0, false)).toEqual({ text: "It costs 3.5 dollars.", taken: 21 });
  expect(nextSpeech("First line\nSecond", 0, false)).toEqual({ text: "First line", taken: 11 });
  expect(nextSpeech("你好。我是", 0, false)).toEqual({ text: "你好。", taken: 3 });
  // A finished reply gives what is left.
  expect(nextSpeech("Hello there", 0, true)).toEqual({ text: "Hello there", taken: 11 });
  expect(nextSpeech("Done.", 5, true)).toBe(null);
});

test("list numbers and abbreviations do not end a sentence", () => {
  expect(pieces("1. Open the door. 2. Walk in.")).toEqual(["1. Open the door.", "2. Walk in."]);
});

test("the first piece is one sentence, later ones gather a few", () => {
  const reply = "One. Two is a little longer. " + "Three goes on and on for a while so that the piece fills up. ".repeat(4) + "Last.";
  const first = nextSpeech(reply, 0, false)!;
  expect(first.text).toBe("One.");
  const second = nextSpeech(reply, first.taken, false, PIECE_TARGET)!;
  expect(second.text.startsWith("Two is a little longer. Three goes on")).toBe(true);
  expect(second.text.length >= PIECE_TARGET).toBe(true);
  expect(second.text.length < PIECE_TARGET + 80).toBe(true);
  // Short of a piece, it waits for more; a finished reply gives it.
  expect(nextSpeech("One. Two.", 5, false, PIECE_TARGET)).toBe(null);
  expect(nextSpeech("One. Two.", 5, true, PIECE_TARGET)).toEqual({ text: "Two.", taken: 9 });
});

test("a code block is left out, and what stands before an open one is not kept waiting", () => {
  const open = "Here is the fix\n\n```go\nfunc main() {}";
  expect(nextSpeech(open, 0, false, PIECE_TARGET)).toEqual({ text: "Here is the fix", taken: 17 });
  // Inside the open block nothing is ready.
  expect(nextSpeech(open, 17, false)).toBe(null);
  const closed = open + "\n```\nRun it. Then";
  const after = nextSpeech(closed, 17, false)!;
  expect(after.text).toBe("Run it.");
  expect(closed.slice(after.taken)).toBe(" Then");
  expect(pieces("```\nonly code\n```")).toEqual([]);
});

test("a long run without a sentence end is cut at a space", () => {
  const run = "word ".repeat(200);
  const piece = nextSpeech(run, 0, false)!;
  expect(piece.text.length <= 600).toBe(true);
  expect(piece.text.endsWith("word")).toBe(true);
});
