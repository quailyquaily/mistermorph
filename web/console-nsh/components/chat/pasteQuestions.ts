// The questions pasted paths ask (filePaste.ts `choose`), one on screen at a time
// (PasteIntentDialog.tsx): the next waits until the dialog of the last has gone out, and a second
// press of the card that answered the last does not answer it.
import { signal, untracked } from "nsh";
import type { PasteAnswer, PasteChoice } from "./filePaste";
import type { PasteQuestion } from "./PasteIntentDialog";

/** A card pressed this soon after the last answer is that one's second press. */
const ANSWER_GAP_MS = 400;
/** A question's dialog has gone out by then, whatever was heard of it. */
const DIALOG_GONE_MS = 1000;

export function createPasteQuestions(options: {
  /** Why a directory cannot be the next message's workspace now, or "". Reactive. */
  unavailable: () => string;
  /** The dialog has gone and no other question waits. */
  onGone: () => void;
  now?: () => number;
}) {
  const now = options.now ?? Date.now;
  const question = signal<PasteQuestion | null>(null);
  let settle: ((answer: PasteAnswer) => void) | null = null;
  let openNext: (() => void) | null = null;
  let up = false;
  let answeredAt = Number.NEGATIVE_INFINITY;

  function close() {
    settle = null;
    openNext = null;
    question.set(null);
  }

  /** Asks; the returned function closes the question unanswered. */
  function choose(choice: PasteChoice, answered: (answer: PasteAnswer) => void): () => void {
    const open = () => {
      openNext = null;
      up = true;
      question.set({ choice, unavailable: options.unavailable });
    };
    settle = answered;
    if (up) {
      openNext = open;
      // A dialog that closed as it opened says nothing of having gone.
      setTimeout(() => openNext === open && open(), DIALOG_GONE_MS);
    } else open();
    return close;
  }

  /** A card was pressed, or the dialog dismissed. */
  function answer(value: PasteAnswer) {
    const answered = settle;
    const asked = untracked(question);
    if (!answered || !asked) return;
    if (value !== "cancel" && now() - answeredAt < ANSWER_GAP_MS) return;
    if (value === "take" && asked.choice.kind === "directory" && untracked(options.unavailable)) return;
    answeredAt = now();
    close();
    answered(value);
  }

  /** The dialog has gone out. */
  function gone() {
    up = false;
    if (openNext) openNext();
    else options.onGone();
  }

  return { question, choose, answer, gone };
}
