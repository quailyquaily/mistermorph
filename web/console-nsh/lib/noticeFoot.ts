// What the floating notices stand above on wide windows (NoticeHost in components/ui.tsx). The stack
// is at the window's bottom right, which is where an open conversation has its composer, with Send in
// that very corner: the notice saying a message was not sent lay over the button that sends it again,
// and a page's error stays until it is dismissed. So the page says how tall the controls at its foot
// are, and the stack stands on them. On phones the stack is under the top bar and none of this counts.
import { cleanup, computed, signal } from "nsh";

const rooms = signal<(() => number)[]>([]);

/**
 * While the calling component lives, `room` is how tall the controls at the foot of its page are, in
 * points up from the page's own foot (0 while there are none). What is docked under the page (the
 * workbench) is the frame's to add (components/Shell.tsx).
 */
export function markNoticeFoot(room: () => number) {
  rooms.update((list) => [...list, room]);
  cleanup(() => rooms.update((list) => list.filter((item) => item !== room)));
}

/** The room the notices leave at the foot of the page: the tallest one marked, 0 for none. */
export const noticeFoot = computed(() => Math.max(0, ...rooms().map((room) => room())));
