// The page's side of morph.history (host.js `writeHistoryEntry`): the entries the app writes keep the
// place nsh's player notes in their state, which it goes by when the browser's Back leaves an open
// dialog's entry. Without it (FT207) Back from Solo's Threads list left the list open, and the next
// Back left the page. A stand-in for the tab's history, since headless runs have none.
import { expect, test } from "nsh/test";
import { writeHistoryEntry } from "../host.js";

function tab(state: unknown) {
  const entries = [{ state, url: "/console/" }];
  return {
    entries,
    get state() {
      return entries.at(-1)!.state;
    },
    pushState(next: unknown, _title: string, url: string) {
      entries.push({ state: next, url });
    },
    replaceState(next: unknown, _title: string, url: string) {
      entries[entries.length - 1] = { state: next, url };
    },
  };
}

test("an entry the app rewrites keeps the player's place in it, an open dialog's too", () => {
  for (const nsh of [0, 1]) {
    const history = tab({ nsh, nshSession: "s", nshIndex: nsh });
    writeHistoryEntry("replace", "/console/e/default/chat/_solo", history as any);
    expect(history.entries).toEqual([{ state: { nsh, nshSession: "s", nshIndex: nsh }, url: "/console/e/default/chat/_solo" }]);
  }
});

test("a new entry takes the place of the one it follows, with no dialog open over it", () => {
  const history = tab({ nsh: 1, nshSession: "s", nshIndex: 1 });
  writeHistoryEntry("push", "/console/e/default/chat/thread-1", history as any);
  expect(history.entries.length).toBe(2);
  expect(history.entries[1]).toEqual({ state: { nsh: 0, nshSession: "s", nshIndex: 1 }, url: "/console/e/default/chat/thread-1" });
});

test("an entry that is not the player's gets no place from here", () => {
  for (const state of [null, undefined, "other", {}]) {
    const history = tab(state);
    writeHistoryEntry("push", "/a", history as any);
    writeHistoryEntry("replace", "/b", history as any);
    expect(history.entries.at(-1)).toEqual({ state: {}, url: "/b" });
  }
});
