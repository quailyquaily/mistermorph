// An object of functions as one place on screen sees it: the object itself while that place is the
// one shown (`live`), and what it last said there once it is not. Two conversations are on screen
// while one slides past the other (ChatPage), and the chat has one controller, whose values are the
// conversation's coming in: the one going out keeps reading what it showed, and follows nothing.
//
// What is read while live is read through (and tracked) and noted; after that the noted value is
// given, and the function is not called. A function that does something (`actions`) does nothing
// then. Objects of functions inside it are seen the same way where they are named (`parts`); other
// values are given as they are.
type Key<T> = Extract<keyof T, string>;

export interface Held<T> {
  /** Functions called for what they do. */
  actions?: Key<T>[];
  /** Objects of functions inside it, seen the same way. */
  parts?: { [K in Key<T>]?: Held<NonNullable<T[K]>> & { shared?: Key<NonNullable<T[K]>>[] } };
  /** What is given as it is, whatever it is. */
  shared?: Key<T>[];
}

type AnyFunction = (...args: any[]) => any;

export function heldView<T extends object>(source: T, live: () => boolean, options: Held<T>): T {
  const actions = new Set<string>(options.actions);
  const shared = new Set<string>(options.shared);
  const made = new Map<string, unknown>();

  function read(run: AnyFunction): AnyFunction {
    let has = false;
    let last: unknown;
    // Asked about something (a message, a chip): its answer for each thing.
    const answers = new WeakMap<object, unknown>();
    return (...args) => {
      const now = live();
      const about = args[0];
      if (args.length === 0) {
        if (now || !has) {
          last = run();
          has = true;
        }
        return last;
      }
      if (typeof about !== "object" || about === null) return run(...args);
      if (now || !answers.has(about)) answers.set(about, run(...args));
      return answers.get(about);
    };
  }

  const act = (run: AnyFunction): AnyFunction => (...args) => (live() ? run(...args) : undefined);

  return new Proxy(source, {
    get(target, key) {
      const value = (target as Record<string | symbol, unknown>)[key];
      if (typeof key !== "string" || shared.has(key)) return value;
      if (made.has(key)) return made.get(key);
      const part = (options.parts as Record<string, Held<object>> | undefined)?.[key];
      let seen: unknown = value;
      if (part && value) seen = heldView(value as object, live, part);
      else if (typeof value === "function") seen = actions.has(key) ? act(value as AnyFunction) : read(value as AnyFunction);
      else return value;
      made.set(key, seen);
      return seen;
    },
  });
}
