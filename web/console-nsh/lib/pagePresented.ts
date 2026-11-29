// Which page the page host has finished showing (components/frame/PageStack.tsx): the visual end of
// a page switch, as against the route, which changes as the switch begins. What waits for a switch
// to be over (the phone's navigation sinking under Solo, lib/shell.ts) compares it with the route's
// own page (`pageInstanceKey`), so it knows a switch has begun in the very change of the route,
// before the host has heard of it.
import { signal } from "nsh";

const presented = signal<string | null | undefined>(undefined);

/**
 * The page instance in place and still, by its key; null while pages move; undefined where no page
 * host is mounted (a fixture).
 */
export const presentedPage = () => presented();

/** The page host says which page is in place (null: pages are on their way; undefined: the host has gone). */
export function notePresentedPage(key: string | null | undefined) {
  presented.set(key);
}
