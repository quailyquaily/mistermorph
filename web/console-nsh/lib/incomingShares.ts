// What other apps shared to the phone app through the system's share sheet: files, a link or text
// alone, or files with a caption. The native part keeps it (android/src/.../ShareReceiveActivity.java)
// and knows nothing of where it goes: once the app runs and a session is there, the chat page
// takes the share and puts its files and its words in a composer, a new topic's in Topics mode and
// Solo's in Solo mode (pages/chat/chatController.ts `receiveShare`). Nothing is sent before the
// user presses Send, and a shared link is text: nothing fetches it.
//
// A share waits in the native part until its files are let go (sent, removed) or the share is
// discarded, also while the app is closed, with no server, or logged out; one of words alone is
// let go once they are in the composer (chatController `attachShare`). It is offered to the
// chat page once per run of the app: the app starting, coming back, or being told twice of the
// same share puts its files in a composer once.
//
// What waits is asked for when the app starts, when the host tells of a share
// (`morph.share.arrived`), and each time the app comes back to the front: a host that cannot
// bring the app forward after a share, or tell a running app of one, still has it taken when the
// user comes back, with no restart. All of it is only for a host that is a share target
// (`hasFeature("shareTarget")`): no other is ever asked.
import { effect, signal, untracked } from "nsh";
import { authValid, endpointState } from "./core/context.js";
import { CONSOLE_LOCAL_ENDPOINT_REF } from "./core/endpoints.js";
import { endpointRoutePath } from "./core/endpoint-routes.js";
import { hasFocus, type IncomingShare, isVisible, localStore, onShareArrived, onVisibilityChange, pendingShares, releaseShare, serverAddress } from "./platform";

const ORIGINS_KEY = "morph-console-share-origins";

/** The share that waits for the chat page, or null. */
export const incomingShare = signal<IncomingShare | null>(null);

// The shares the chat page was given in this run of the app.
const taken = new Set<string>();
let checking = false;
let again = false;

/** Which server each waiting share was first seen with ("" with none): kept over a restart. */
function origins(): Record<string, string> {
  try {
    const parsed = JSON.parse(localStore.getItem(ORIGINS_KEY) || "{}");
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : {};
  } catch {
    return {};
  }
}

function rememberOrigins(waiting: IncomingShare[]) {
  const known = origins();
  const next: Record<string, string> = {};
  for (const share of waiting) next[share.id] = share.id in known ? known[share.id] : serverAddress();
  const text = JSON.stringify(next);
  if (text !== JSON.stringify(known)) localStore.setItem(ORIGINS_KEY, text);
}

/**
 * The server a share was meant for, when that is not the one the app talks to now: the share came
 * while the app was on another server. "" when it is the same, or the share came before any server
 * was entered.
 */
export function shareMeantFor(share: IncomingShare): string {
  const origin = origins()[share.id] || "";
  return origin && origin !== serverAddress() ? origin : "";
}

/**
 * The words a share puts in the composer, "" when it has none: its text as it came, under its
 * subject or title on a line of its own when the text does not already say it (a shared page is
 * its title, then its address); the subject alone when there is no text. The subject is compared
 * and written without its outer white space; the text is never rewritten.
 */
export function shareText(share: IncomingShare): string {
  const text = typeof share.text === "string" && share.text.trim() ? share.text : "";
  const subject = typeof share.subject === "string" ? share.subject.trim() : "";
  if (!text) return subject;
  return subject && !text.includes(subject) ? `${subject}\n${text}` : text;
}

/** Asks the native part what waits, and offers the oldest share not yet given to the chat page. */
export async function checkIncomingShares(): Promise<void> {
  if (checking) {
    again = true;
    return;
  }
  checking = true;
  try {
    do {
      again = false;
      const waiting = await pendingShares();
      rememberOrigins(waiting);
      if (!untracked(incomingShare)) incomingShare.set(waiting.find((share) => !taken.has(share.id)) ?? null);
    } while (again);
  } catch (error) {
    console.warn("shared files:", (error as Error)?.message || error);
  } finally {
    checking = false;
  }
}

/** The chat page takes the waiting share: it is offered no second time in this run. */
export function takeIncomingShare(): IncomingShare | null {
  const share = untracked(incomingShare);
  if (!share) return null;
  taken.add(share.id);
  incomingShare.set(null);
  // Another share may wait behind it.
  void checkIncomingShares();
  return share;
}

/** Discards a share: nothing of it is kept on the device. */
export function discardShare(share: IncomingShare) {
  taken.add(share.id);
  if (untracked(incomingShare)?.id === share.id) incomingShare.set(null);
  releaseShare(share.id);
  void checkIncomingShares();
}

let installed = false;
let stopWatchingFront: (() => void) | null = null;

// Back in front, shown and taking input: a share made while the app was away may wait. Not while
// it is only shown (a system question over it), and not on its way to the background. Asking
// again gives nothing twice: a share the chat page took is in `taken`, and one still offered
// stays the one offered.
function checkWhenInFront() {
  if (isVisible() && hasFocus()) void checkIncomingShares();
}

/**
 * Starts taking shares. `router` is `{ push(path) }` and `page` the page shown: a share that waits brings the chat page of
 * the agent in use to the front, once a session is there (the login page comes first without one,
 * and the share waits behind it).
 */
export function installIncomingShares(router: { push(path: string): unknown }, page: () => string | undefined) {
  if (installed) return;
  installed = true;
  onShareArrived(() => void checkIncomingShares());
  stopWatchingFront = onVisibilityChange(checkWhenInFront);
  void checkIncomingShares();
  effect(() => {
    const share = incomingShare();
    const valid = authValid.value;
    // No page yet while the app opens: the place it opens at comes first.
    const at = page();
    untracked(() => {
      if (!share || !valid || !at || at === "chat") return;
      router.push(endpointRoutePath(endpointState.selectedRef.trim() || CONSOLE_LOCAL_ENDPOINT_REF, "/chat"));
    });
  });
}

/** For tests: as a fresh run of the app. */
export function resetIncomingShares() {
  taken.clear();
  incomingShare.set(null);
  stopWatchingFront?.();
  stopWatchingFront = null;
  installed = false;
}
