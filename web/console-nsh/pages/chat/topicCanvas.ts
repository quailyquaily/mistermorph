// The canvases of a conversation (docs/plugins.md): which plugins' pages its canvas sidebar offers,
// a tab each, and which one it shows. They are the plugins loaded in the topic, which the runtime
// keeps with the topic as it keeps its tags. A plugin is loaded by the person (the composer's
// Plugins entry), by a reply that opens its page with a `canvas` block, and by a message that names
// one of its skills (`$plugin:skill`); it stays until the person unloads it. A topic the runtime
// keeps no list for yet shows what its loaded messages used, as before.
import { computed, effect, signal, untracked } from "nsh";
import { endpointApiFetch } from "../../lib/core/context.js";
import { canvasBlockPlugins, pluginReferences } from "../../lib/pluginCanvas";

export interface CanvasPlugin {
  /** The plugin's name. */
  name: string;
  /** The title its manifest gives the page. */
  title: string;
  /** Its manifest asks for the page to open expanded (`canvas.start_expanded`). */
  startExpanded: boolean;
  /** Content hash of its validated square logo (`logo_hash`), empty when absent. */
  logoHash?: string;
}

const DRAFT_SCOPE = "\u0001new";

export function createTopicCanvas(options: {
  endpointRef: () => string;
  /** The conversation a canvas can stand beside, "" when there is none yet. */
  topicID: () => string;
  /** Whether a new draft conversation (before its first message creates a topic) may hold canvases. */
  draftAllowed?: () => boolean;
  /** Called when a canvas opens beside a new draft conversation so mobile views show the chat pane. */
  onOpenDraft?: () => void;
  items: () => any[];
  /**
   * The plugins the runtime keeps as loaded in the conversation's topic; null when it keeps no list
   * for it yet (a topic from before the list, or one the topic list does not hold).
   */
  stored: () => string[] | null;
  /** Keeps `names` as the plugins loaded in topic `topicID`; `asked` when the person asked for the change. */
  save: (topicID: string, names: string[], asked: boolean) => void;
  /** Whether an item is a reply that has ended well, and whether it is still being written. */
  replyDone: (item: any) => boolean;
  replyRunning: (item: any) => boolean;
  /** Whether the canvas sidebar is on screen now. */
  shown: () => boolean;
  /** Shows the canvas sidebar; `expand` when the page that opens asks to start expanded. */
  show: (expand: boolean) => void;
}) {
  // The agent's switched-on plugins that have a page, by endpoint.
  // `listed`: the agent answered with its list, so a plugin that is not in it has no page to show.
  const catalog = signal<{ endpointRef: string; plugins: CanvasPlugin[]; listed: boolean }>({ endpointRef: "", plugins: [], listed: false });
  let catalogSeq = 0;
  async function loadCatalog(endpointRef: string) {
    const seq = ++catalogSeq;
    // An agent that lists no plugins has no canvases to offer; a reply's block still opens one.
    const listed = await endpointApiFetch(endpointRef, "/settings/plugins").catch(() => null);
    if (seq !== catalogSeq) return;
    const plugins: CanvasPlugin[] = [];
    for (const item of listed?.active !== false && Array.isArray(listed?.items) ? listed.items : []) {
      const name = String(item?.name || "").trim();
      if (name && item?.enabled === true && item?.canvas && item.canvas.surface !== "nav") {
        const logoHash = String(item.logo_hash || "").trim() || undefined;
        plugins.push({ name, title: String(item.canvas.title || "").trim() || name, startExpanded: item.canvas.start_expanded === true, logoHash });
      }
    }
    catalog.set({ endpointRef, plugins, listed: listed?.active !== false && Array.isArray(listed?.items) });
  }
  effect(() => {
    const endpointRef = String(options.endpointRef() || "").trim();
    untracked(() => {
      if (endpointRef) void loadCatalog(endpointRef);
      else catalog.set({ endpointRef: "", plugins: [], listed: false });
    });
  });
  const known = () => (catalog().endpointRef === String(options.endpointRef() || "").trim() ? catalog().plugins : []);

  const scopeID = () => options.topicID() || (options.draftAllowed?.() ? DRAFT_SCOPE : "");
  const keyOf = (scope: string) => `${String(options.endpointRef() || "").trim()}\n${scope}`;
  const key = () => keyOf(scopeID());
  const clean = (names: readonly unknown[]) => {
    const out: string[] = [];
    for (const item of names) {
      const name = String(item || "").trim();
      if (name && !out.some((other) => other.toLowerCase() === name.toLowerCase())) out.push(name);
    }
    return out;
  };
  // What this page changed, by conversation: it stands over what the topic list last said, which
  // may be older (and has nothing of a topic that is not on its pages).
  const changed = signal<Record<string, string[]>>({});
  // A topic with no list yet has the canvases its messages used, the latest last: a reply's
  // `canvas` block, a message naming a skill. They become its list with the first change.
  const mentioned = computed(() => {
    const out: string[] = [];
    const add = (name: string) => {
      const at = out.indexOf(name);
      if (at >= 0) out.splice(at, 1);
      out.push(name);
    };
    for (const item of options.items()) {
      const text = String(item?.text || "");
      if (!text) continue;
      if (String(item?.role || "").trim().toLowerCase() === "agent") {
        if (text.includes("canvas")) for (const name of canvasBlockPlugins(text)) add(name);
      } else if (text.includes("$")) {
        for (const reference of pluginReferences(text)) {
          const named = known().find((plugin) => plugin.name.toLowerCase() === reference);
          if (named) add(named.name);
        }
      }
    }
    return out;
  });
  /** The plugins loaded in the conversation, in the order they were loaded. */
  const loaded = computed(() => {
    const scope = scopeID();
    if (!scope) return [];
    const mine = changed()[keyOf(scope)];
    if (mine) return mine;
    if (scope === DRAFT_SCOPE) return [];
    const stored = options.stored();
    return stored ? clean(stored) : mentioned();
  });
  // The loaded ones that have a page to show: all of them until the agent has listed its plugins.
  const used = computed(() => {
    const list = loaded();
    const state = catalog();
    if (!state.listed || state.endpointRef !== String(options.endpointRef() || "").trim()) return list;
    return list.filter((name) => state.plugins.some((plugin) => plugin.name.toLowerCase() === name.toLowerCase()));
  });
  const has = (name: string) => untracked(loaded).some((item) => item.toLowerCase() === name.toLowerCase());
  function setLoaded(names: string[], asked: boolean) {
    const scope = untracked(scopeID);
    if (!scope) return;
    changed.set({ ...untracked(changed), [untracked(() => keyOf(scope))]: names });
    const topicID = untracked(options.topicID);
    if (topicID) options.save(topicID, names, asked);
  }
  /** Loads plugin `name` in the conversation: its page gets a tab. */
  function load(name: string, asked = true) {
    const next = String(name || "").trim();
    if (next && !has(next)) setLoaded([...untracked(loaded), next], asked);
  }
  /** Takes plugin `name` out of the conversation: its tab goes. */
  function unload(name: string) {
    const gone = String(name || "").trim().toLowerCase();
    if (!gone || !has(gone)) return;
    if ((untracked(chosen)[untracked(key)] || "").toLowerCase() === gone) {
      const rest = { ...untracked(chosen) };
      delete rest[untracked(key)];
      chosen.set(rest);
    }
    setLoaded(untracked(loaded).filter((item) => item.toLowerCase() !== gone), true);
  }

  // What the person or a reply chose, by conversation.
  const chosen = signal<Record<string, string>>({});
  const plugin = computed(() => {
    if (!scopeID()) return "";
    const list = used();
    const picked = chosen()[key()] || "";
    return list.find((name) => name === picked) || list[list.length - 1] || "";
  });
  const titleOf = (name: string) => known().find((item) => item.name.toLowerCase() === name.toLowerCase())?.title || name;
  const logoHashOf = (name: string) => known().find((item) => item.name.toLowerCase() === name.toLowerCase())?.logoHash || "";
  const title = () => titleOf(plugin());
  /** The conversation's canvases, in the order they were loaded. */
  const plugins = computed(() => used().map((name) => ({ name, title: titleOf(name), logoHash: logoHashOf(name) })));
  function choose(name: string) {
    const next = String(name || "").trim();
    if (next && untracked(scopeID)) chosen.set({ ...untracked(chosen), [untracked(key)]: next });
  }

  /** Whether the plugin whose canvas shows asks to start expanded. */
  const startExpanded = () => known().find((item) => item.name.toLowerCase() === plugin().toLowerCase())?.startExpanded === true;

  /** `expand: false` opens the page beside the conversation, whatever its manifest asks for. */
  function open(name: string, asked = true, { expand = true }: { expand?: boolean } = {}) {
    const next = String(name || "").trim();
    const scope = untracked(scopeID);
    if (!next || !scope) return;
    if (scope === DRAFT_SCOPE) options.onOpenDraft?.();
    // Read before the plugin is loaded, which may itself bring its page to the sidebar. The page
    // that is already there keeps the layout the person gave it, and a plugin that cannot show does
    // not expand another one in its place.
    const before = untracked(options.shown) ? untracked(plugin) : "";
    load(next, asked);
    choose(untracked(loaded).find((item) => item.toLowerCase() === next.toLowerCase()) || next);
    const after = untracked(plugin);
    options.show(expand && after.toLowerCase() === next.toLowerCase() && before.toLowerCase() !== after.toLowerCase() && untracked(startExpanded));
  }

  /** Transfers plugins loaded in a draft conversation to `topicID` once its first task creates the topic. */
  function adoptDraft(topicID: string) {
    const target = String(topicID || "").trim();
    if (!target) return;
    const draftKey = untracked(() => keyOf(DRAFT_SCOPE));
    const targetKey = untracked(() => keyOf(target));
    const draftLoaded = untracked(changed)[draftKey];
    if (!draftLoaded) return;
    const nextChanged = { ...untracked(changed) };
    delete nextChanged[draftKey];
    if (draftLoaded.length > 0) {
      const merged = clean([...(nextChanged[targetKey] || []), ...draftLoaded]);
      nextChanged[targetKey] = merged;
      changed.set(nextChanged);
      const draftChosen = untracked(chosen)[draftKey];
      if (draftChosen) {
        const nextChosen = { ...untracked(chosen), [targetKey]: draftChosen };
        delete nextChosen[draftKey];
        chosen.set(nextChosen);
      }
      options.save(target, merged, false);
    } else {
      changed.set(nextChanged);
    }
  }

  /** Clears any plugins loaded on the unsaved draft conversation when starting a fresh chat. */
  function clearDraft() {
    const draftKey = untracked(() => keyOf(DRAFT_SCOPE));
    if (draftKey in untracked(changed)) {
      const nextChanged = { ...untracked(changed) };
      delete nextChanged[draftKey];
      changed.set(nextChanged);
    }
    if (draftKey in untracked(chosen)) {
      const nextChosen = { ...untracked(chosen) };
      delete nextChosen[draftKey];
      chosen.set(nextChosen);
    }
  }

  // A reply written while the page watched opens its canvas as it ends; one read from the history
  // does not (the tab is there to open it).
  const watched = new Set<string>();
  const opened = new Set<string>();
  effect(() => {
    const items = options.items();
    untracked(() => {
      for (const item of items) {
        const id = String(item?.id || "").trim();
        if (!id) continue;
        if (options.replyRunning(item)) {
          if (!watched.has(id)) {
            watched.add(id);
            // The message it answers named one of a plugin's skills: the plugin is loaded, shut.
            const asked = items[items.indexOf(item) - 1];
            const text = asked && String(asked?.role || "").trim().toLowerCase() !== "agent" ? String(asked?.text || "") : "";
            if (text.includes("$")) {
              for (const reference of pluginReferences(text)) {
                const named = untracked(known).find((plugin) => plugin.name.toLowerCase() === reference);
                if (named) load(named.name, false);
              }
            }
          }
          continue;
        }
        if (!watched.has(id) || opened.has(id) || !options.replyDone(item)) continue;
        const names = canvasBlockPlugins(String(item?.text || ""));
        if (!names.length) continue;
        opened.add(id);
        open(names[names.length - 1], false);
      }
    });
  });

  return {
    /** The plugin whose canvas the conversation shows, "" when it has none. */
    plugin,
    title,
    plugins,
    /** Shows another of the conversation's canvases (a tab of the sidebar). */
    choose,
    available: () => Boolean(plugin()),
    startExpanded,
    open,
    /** The agent's switched-on plugins that have a page: what can be loaded. */
    catalog: known,
    /** Asks the agent for its plugins again (one may have been installed or switched since). */
    refresh: () => {
      const endpointRef = String(untracked(options.endpointRef) || "").trim();
      if (endpointRef) void loadCatalog(endpointRef);
    },
    /** Whether plugin `name` is loaded in the conversation. */
    loaded: (name: string) => loaded().some((item) => item.toLowerCase() === String(name || "").trim().toLowerCase()),
    load,
    unload,
    adoptDraft,
    clearDraft,
  };
}
