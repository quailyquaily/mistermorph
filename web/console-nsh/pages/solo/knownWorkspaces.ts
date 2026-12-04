// The workspaces one agent knows, for the page that manages them (SoloWorkspacesPage.tsx): the list its
// runtime gives (`/workspace/known`: attached to topics, the default, used recently), read when the page
// opens, and the two changes to it, adding one and forgetting a recent one. Every change answers with the
// list as it then is, which is the one shown; a change that failed leaves the list as it was.
//
// One change at a time; an answer is for the agent it was asked of and for as long as the page is there,
// and a list asked for before a change was answered does not come back over it.
import { batch, signal, untracked } from "nsh";
import { currentLocale, runtimeApiFetchForEndpoint } from "../../lib/core/context.js";

export interface KnownWorkspace {
  path: string;
  /** The path with the host's home as `~`. */
  display: string;
  exists: boolean;
  attached: boolean;
  recent: boolean;
  isDefault: boolean;
  topics: { id: string; title: string }[];
  topicsMore: number;
}

/** How the list stands: `unsupported` is a runtime that has none (a channel's, or an earlier version's). */
export type KnownWorkspacesStatus = "loading" | "ready" | "failed" | "unsupported";

export type ChangeResult = { ok: true; changed: boolean; path: string } | { ok: false; message: string } | null;

const text = (value: unknown) => String(value ?? "").trim();

/**
 * The list the runtime sends, without what names no path, by name: the name a row shows, as the
 * Console's language orders it and whatever its case; two of one name by their paths.
 */
export function normalizeKnownWorkspaces(raw: unknown): KnownWorkspace[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: KnownWorkspace[] = [];
  for (const item of raw) {
    const path = text(item?.path);
    if (!path || seen.has(path)) continue;
    seen.add(path);
    const kinds: string[] = Array.isArray(item?.kinds) ? item.kinds.map(text) : [];
    out.push({
      path,
      display: text(item?.display) || path,
      exists: item?.exists !== false,
      attached: kinds.includes("attached"),
      recent: kinds.includes("recent"),
      isDefault: kinds.includes("default"),
      topics: (Array.isArray(item?.topics) ? item.topics : []).map((topic: any) => ({ id: text(topic?.id), title: text(topic?.title) })).filter((topic: { id: string }) => topic.id),
      topicsMore: Math.max(0, Number(item?.topics_more) || 0),
    });
  }
  const byName = nameOrder();
  const names = new Map(out.map((item) => [item, workspaceName(item.display)]));
  return out.sort((a, b) => byName(names.get(a)!, names.get(b)!) || plainOrder(a.path, b.path));
}

const plainOrder = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

/**
 * How two names stand, for one sorting: as the Console's language orders them, whatever their case.
 * The native apps' engine has no `Intl.Collator` (and its `localeCompare` goes by code units): there,
 * the names without their case and accents, by code points.
 */
function nameOrder(): (a: string, b: string) => number {
  if (typeof Intl !== "undefined" && typeof Intl.Collator === "function") {
    try {
      return new Intl.Collator(currentLocale(), { sensitivity: "base" }).compare;
    } catch {
      // A language the engine does not know: the plain way.
    }
  }
  const folded = new Map<string, string>();
  const fold = (name: string) => {
    let value = folded.get(name);
    if (value === undefined) {
      value = name.normalize("NFKD").replace(/\p{M}+/gu, "").toLowerCase();
      folded.set(name, value);
    }
    return value;
  };
  return (a, b) => plainOrder(fold(a), fold(b));
}

/** A path's last part, which names the workspace; a root (or home) names itself. */
export function workspaceName(display: string) {
  const value = text(display);
  const parts = value.replace(/[\\/]+$/u, "").split(/[\\/]/u);
  return parts[parts.length - 1] || value;
}

/** The known workspaces of `endpointRef`, as one page has them; `close` when it goes. */
export function createKnownWorkspaces(endpointRef: () => string) {
  const items = signal<KnownWorkspace[]>([]);
  const status = signal<KnownWorkspacesStatus>("loading");
  const error = signal("");
  const change = signal<{ kind: "add" | "forget"; path: string } | null>(null);
  // The agent the state is of, and what was asked of it: an older question's answer is nothing.
  let boundRef = "";
  let asked = 0;
  let open = true;

  const here = (ref: string) => open && ref === boundRef && ref === untracked(endpointRef);

  function take(data: any) {
    if (!Array.isArray(data?.workspaces)) throw new Error("");
    const list = normalizeKnownWorkspaces(data.workspaces);
    batch(() => {
      items.set(list);
      status.set("ready");
      error.set("");
    });
  }

  /** Reads the list: of the agent chosen now, which another one's state gives way to. */
  async function load() {
    const ref = text(untracked(endpointRef));
    if (ref !== boundRef) {
      boundRef = ref;
      batch(() => {
        items.set([]);
        change.set(null);
      });
    }
    const request = ++asked;
    batch(() => {
      status.set("loading");
      error.set("");
    });
    if (!ref) return;
    try {
      const data = await runtimeApiFetchForEndpoint(ref, "/workspace/known");
      if (!here(ref) || request !== asked) return;
      take(data);
    } catch (e) {
      if (!here(ref) || request !== asked) return;
      const failure = e as { status?: number; message?: string };
      batch(() => {
        status.set(failure?.status === 404 || (failure?.status === 503 && /workspace list is unavailable/i.test(text(failure.message))) ? "unsupported" : "failed");
        error.set(text(failure?.message));
      });
    }
  }

  /** null: nothing was asked for (another change runs), or nobody is there for the answer any more. */
  async function apply(kind: "add" | "forget", ref: string, path: string): Promise<ChangeResult> {
    const dir = text(path);
    if (!dir || !here(ref) || untracked(change)) return null;
    change.set({ kind, path: dir });
    try {
      const data =
        kind === "add"
          ? await runtimeApiFetchForEndpoint(ref, "/workspace/known", { method: "POST", body: { path: dir } })
          : await runtimeApiFetchForEndpoint(ref, `/workspace/known?${new URLSearchParams({ path: dir })}`, { method: "DELETE" });
      if (!here(ref)) return null;
      // A list still on its way was asked for before this.
      asked += 1;
      take(data);
      return { ok: true, changed: Boolean(data?.changed), path: text(data?.path) || dir };
    } catch (e) {
      if (!here(ref)) return null;
      return { ok: false, message: text((e as Error)?.message) };
    } finally {
      if (here(ref)) change.set(null);
    }
  }

  return {
    items: () => items(),
    status: () => status(),
    error: () => error(),
    /** The change under way, or null: no other one starts meanwhile. */
    change: () => change(),
    load,
    add: (ref: string, path: string) => apply("add", ref, path),
    forget: (ref: string, path: string) => apply("forget", ref, path),
    close() {
      open = false;
    },
  };
}
