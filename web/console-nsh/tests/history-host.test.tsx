// The page's side of morph.history and morph.history.back (host.js `writeHistoryEntry` and
// `stepHistoryBack`): the entries the app writes keep the place nsh's player notes in their state
// (FT207), and each pushed entry bumps `morphDepth` so `stepHistoryBack` only steps when the
// Console wrote the entry before this one. A stand-in for the tab's history, since headless runs
// have none.
import { expect, test } from "nsh/test";
import { createHost, stepHistoryBack, writeHistoryEntry } from "../host.js";

function tab(state: unknown, before: Array<{ state: unknown; url: string }> = []) {
  const entries = [...before, { state, url: "/console/" }];
  let index = entries.length - 1;
  let backs = 0;
  return {
    entries,
    get index() {
      return index;
    },
    get backs() {
      return backs;
    },
    get state() {
      return entries[index].state;
    },
    get url() {
      return entries[index].url;
    },
    pushState(next: unknown, _title: string, url: string) {
      entries.splice(++index, entries.length, { state: next, url });
    },
    replaceState(next: unknown, _title: string, url: string) {
      entries[index] = { state: next, url };
    },
    back() {
      backs += 1;
      if (index > 0) index -= 1;
    },
  };
}

test("an entry the app rewrites keeps the player's place and depth in it, an open dialog's too", () => {
  for (const nsh of [0, 1]) {
    const history = tab({ nsh, nshSession: "s", nshIndex: nsh });
    writeHistoryEntry("replace", "/console/e/default/chat/_solo", history as any);
    expect(history.entries).toEqual([{ state: { nsh, nshSession: "s", nshIndex: nsh }, url: "/console/e/default/chat/_solo" }]);
  }
  const deep = tab({ nsh: 0, nshSession: "s", nshIndex: 0, morphDepth: 2 });
  writeHistoryEntry("replace", "/console/overview", deep as any);
  expect(deep.entries).toEqual([{ state: { nsh: 0, nshSession: "s", nshIndex: 0, morphDepth: 2 }, url: "/console/overview" }]);
});

test("a new entry takes the place of the one it follows, with no dialog open over it, and bumps depth", () => {
  const history = tab({ nsh: 1, nshSession: "s", nshIndex: 1 });
  writeHistoryEntry("push", "/console/e/default/chat/thread-1", history as any);
  expect(history.entries.length).toBe(2);
  expect(history.entries[1]).toEqual({
    state: { nsh: 0, nshSession: "s", nshIndex: 1, morphDepth: 1 },
    url: "/console/e/default/chat/thread-1",
  });
  writeHistoryEntry("push", "/console/overview", history as any);
  expect(history.entries[2]).toEqual({
    state: { nsh: 0, nshSession: "s", nshIndex: 1, morphDepth: 2 },
    url: "/console/overview",
  });
});

test("an entry that is not the player's gets no player place from here, only depth on push", () => {
  for (const state of [null, undefined, "other", {}]) {
    const history = tab(state);
    writeHistoryEntry("push", "/a", history as any);
    writeHistoryEntry("replace", "/b", history as any);
    expect(history.entries.at(-1)).toEqual({ state: { morphDepth: 1 }, url: "/b" });
  }
});

test("stepping back does nothing at depth 0 even when an earlier entry exists in the tab", () => {
  for (const state of [null, undefined, "other", {}, { nsh: 0, nshSession: "s", nshIndex: 0 }, { morphDepth: 0 }, { morphDepth: -1 }, { morphDepth: "1" }]) {
    const history = tab(state, [{ state: null, url: "https://example.com" }]);
    expect(stepHistoryBack(history as any)).toBe(false);
    expect(history.backs).toBe(0);
    expect(history.url).toBe("/console/");

    writeHistoryEntry("replace", "/console/overview", history as any);
    expect(stepHistoryBack(history as any)).toBe(false);
    expect(history.backs).toBe(0);
    expect(history.url).toBe("/console/overview");
  }
});

test("stepping back steps at depth 1 and deeper, and stops once back at depth 0", () => {
  const history = tab({ nsh: 0, nshSession: "s", nshIndex: 0 }, [{ state: null, url: "https://example.com" }]);
  writeHistoryEntry("push", "/console/e/default/todo", history as any);
  writeHistoryEntry("replace", "/console/e/default/todo?filter=open", history as any);
  writeHistoryEntry("push", "/console/overview", history as any);

  expect(stepHistoryBack(history as any)).toBe(true);
  expect(history.backs).toBe(1);
  expect(history.url).toBe("/console/e/default/todo?filter=open");

  expect(stepHistoryBack(history as any)).toBe(true);
  expect(history.backs).toBe(2);
  expect(history.url).toBe("/console/");

  // Depth is 0 again: must not step out of the Console to https://example.com.
  expect(stepHistoryBack(history as any)).toBe(false);
  expect(history.backs).toBe(2);
  expect(history.url).toBe("/console/");
});

function withBrowserGlobals<T>(overrides: Record<string, unknown>, run: () => Promise<T>): Promise<T> {
  const saved = Object.keys(overrides).map((key) => ({
    key,
    had: Object.prototype.hasOwnProperty.call(globalThis, key),
    descriptor: Object.getOwnPropertyDescriptor(globalThis, key),
  }));
  for (const [key, value] of Object.entries(overrides)) {
    Object.defineProperty(globalThis, key, { value, configurable: true, writable: true });
  }
  return run().finally(() => {
    for (const entry of saved) {
      if (entry.had && entry.descriptor) Object.defineProperty(globalThis, entry.key, entry.descriptor);
      else delete (globalThis as Record<string, unknown>)[entry.key];
    }
  });
}

test("createHost's morph.history.back handler steps only while morphDepth is above 0", async () => {
  const history = tab({ nsh: 0, nshSession: "s", nshIndex: 0 }, [{ state: null, url: "https://example.com" }]);
  const currentUrl = () => new URL(history.url, "https://console.example");
  const fakeLocation = {
    origin: "https://console.example",
    get pathname() {
      return currentUrl().pathname;
    },
    get search() {
      return currentUrl().search;
    },
    get hash() {
      return currentUrl().hash;
    },
  };
  const fakeDocument = {
    visibilityState: "visible",
    hasFocus: () => true,
    addEventListener: () => {},
    removeEventListener: () => {},
    querySelector: () => null,
  };
  const fakeWindow = {
    addEventListener: () => {},
    removeEventListener: () => {},
  };

  await withBrowserGlobals(
    {
      history,
      location: fakeLocation,
      document: fakeDocument,
      window: fakeWindow,
      addEventListener: () => {},
    },
    async () => {
      const events: Array<{ name: string; data: unknown }> = [];
      const host = createHost({ hostEvent: (name: string, data: unknown) => events.push({ name, data }) });

      // Direct open (depth 0) with an earlier external tab entry: must not call history.back().
      const atZero = host.call("morph.history.back");
      expect(history.backs).toBe(0);
      expect(history.url).toBe("/console/");
      expect(atZero).toBe(false);

      // A replace at depth 0 keeps depth 0: still must not step back.
      host.call("morph.history", { op: "replace", url: "/overview" });
      expect(history.url).toBe("/overview");
      const afterReplace = host.call("morph.history.back");
      expect(history.backs).toBe(0);
      expect(history.url).toBe("/overview");
      expect(afterReplace).toBe(false);

      // Pushing an entry bumps morphDepth to 1: morph.history.back steps back once and then stops.
      host.call("morph.history", { op: "push", url: "/e/default/todo" });
      expect(history.url).toBe("/e/default/todo");
      const atOne = host.call("morph.history.back");
      expect(history.backs).toBe(1);
      expect(history.url).toBe("/overview");
      expect(atOne).toBe(true);

      // Back at depth 0: must not leave the Console for https://example.com.
      const backAtZero = host.call("morph.history.back");
      expect(history.backs).toBe(1);
      expect(history.url).toBe("/overview");
      expect(backAtZero).toBe(false);

      // Let createHost's queued visibility microtask finish before restoring globals.
      await Promise.resolve();
      expect(events.some((event) => event.name === "morph.visibility")).toBe(true);
    },
  );
});
