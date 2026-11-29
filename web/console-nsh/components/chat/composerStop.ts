// Stopping the conversation's running task from its message field (FT214): `chat.stopTask` of the
// Console's shortcuts (lib/shortcuts.ts), Escape unless the user gave it other keys. It is the
// field's own shortcut: provided only while this composer's field has the focus and the key is free,
// and bound then by the one dispatcher (components/frame/shortcutDispatch.ts), which follows
// lib/shortcutPolicy.ts. nsh fires it once per press (not on a held key's repeats), for exactly
// those keys, and never for a key an input method composes with.
//
// Everything else Escape is for comes first: a dialog, sheet, menu or list over the page, the
// composer's suggestions, an input method, a message being edited, a panel beside the conversation,
// a drag. A press that ends one of those never stops a task as well, wherever the focus is by then:
// the key is free a moment after the last of them went (the next task), never within the press.
import { cleanup, computed, effect, signal, untracked } from "nsh";
import { onKeyTaken } from "../../lib/platform";
import { provideShortcut, shortcutKeys, shortcutRecording, STOP_TASK } from "../../lib/shortcuts";
import { escapeHeld, popupOpen } from "../ui";

/** How long a press that was someone else's counts as it: past its own command, well short of the next press. */
const TAKEN_MS = 50;

/** The execution a press stops: one task of one agent, and never another. */
export interface StopTarget {
  endpointRef: string;
  taskID: string;
}

export interface ComposerStop {
  /** The one task of this conversation that can be stopped now, null for none or no single one (reactive). */
  target: () => StopTarget | null;
  run: (target: StopTarget) => void;
}

export const sameTarget = (a: StopTarget | null | undefined, b: StopTarget | null | undefined) =>
  a === b || (!!a && !!b && a.endpointRef === b.endpointRef && a.taskID === b.taskID);

/**
 * Call it in the composer's body. `free`: shortcuts are on (lib/shortcutPolicy.ts), and the field
 * has the focus, on the page shown, takes input, shows no suggestions and composes nothing.
 * `editing`: a sent message is being edited (Escape leaves the edit).
 */
export function provideComposerStop(options: { stop: () => ComposerStop | undefined; free: () => boolean; editing: () => boolean }) {
  const free = computed(() => {
    if (!options.stop() || shortcutRecording()) return false;
    if (!options.free() || popupOpen()) return false;
    const keys = shortcutKeys(STOP_TASK);
    return keys !== "" && !escapeHeld(keys) && !(keys === "escape" && options.editing());
  });
  // Free since an earlier press than the one under way.
  const settled = signal(false);
  effect(() => {
    if (!free()) return;
    const timer = setTimeout(() => settled.set(true), 0);
    cleanup(() => {
      clearTimeout(timer);
      settled.set(false);
    });
  });

  // The press under way is already someone else's (a browser page's, lib/platform.ts).
  let taken: ReturnType<typeof setTimeout> | null = null;
  cleanup(
    onKeyTaken(() => {
      if (taken) clearTimeout(taken);
      taken = setTimeout(() => {
        taken = null;
      }, TAKEN_MS);
    }),
  );

  const target = computed(() => (settled() && free() ? (options.stop()?.target() ?? null) : null), { equals: sameTarget });
  effect(() => {
    const bound = target();
    if (!bound) return;
    // The press comes to JS after the key was matched: what it was matched for must still be so.
    provideShortcut(STOP_TASK, () => {
      if (!taken && sameTarget(target(), bound)) options.stop()?.run(bound);
    });
  });
}
