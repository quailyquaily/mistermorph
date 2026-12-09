// The canvases of a conversation (docs/plugins.md): which plugins' pages its canvas sidebar offers,
// a tab each, and which one it shows. A conversation has a canvas once it used a plugin that has
// one: a reply opened it with a `canvas` block, or a message named one of the plugin's skills
// (`$plugin:skill`). The latest one used is shown, until the person or a reply chooses another.
import { cleanup, computed, effect, signal, untracked } from "nsh";
import { endpointApiFetch } from "../../lib/core/context.js";
import { canvasBlockPlugins, canvasIntent, pluginReferences } from "../../lib/pluginCanvas";

export interface CanvasPlugin {
  /** The plugin's name. */
  name: string;
  /** The title its manifest gives the page. */
  title: string;
}

export function createTopicCanvas(options: {
  endpointRef: () => string;
  /** The conversation a canvas can stand beside, "" when there is none. */
  topicID: () => string;
  items: () => any[];
  /** Whether an item is a reply that has ended well, and whether it is still being written. */
  replyDone: (item: any) => boolean;
  replyRunning: (item: any) => boolean;
  /** Shows the canvas sidebar. */
  show: () => void;
}) {
  // The agent's switched-on plugins that have a page, by endpoint.
  const catalog = signal<{ endpointRef: string; plugins: CanvasPlugin[] }>({ endpointRef: "", plugins: [] });
  let catalogSeq = 0;
  async function loadCatalog(endpointRef: string) {
    const seq = ++catalogSeq;
    // An agent that lists no plugins has no canvases to offer; a reply's block still opens one.
    const listed = await endpointApiFetch(endpointRef, "/settings/plugins").catch(() => null);
    if (seq !== catalogSeq) return;
    const plugins: CanvasPlugin[] = [];
    for (const item of listed?.active !== false && Array.isArray(listed?.items) ? listed.items : []) {
      const name = String(item?.name || "").trim();
      if (name && item?.enabled === true && item?.canvas) plugins.push({ name, title: String(item.canvas.title || "").trim() || name });
    }
    catalog.set({ endpointRef, plugins });
  }
  effect(() => {
    const endpointRef = String(options.endpointRef() || "").trim();
    untracked(() => {
      if (endpointRef) void loadCatalog(endpointRef);
      else catalog.set({ endpointRef: "", plugins: [] });
    });
  });
  const known = () => (catalog().endpointRef === String(options.endpointRef() || "").trim() ? catalog().plugins : []);

  // The canvases the conversation used, the latest last.
  const used = computed(() => {
    const byName = new Map<string, string>();
    for (const plugin of known()) byName.set(plugin.name.toLowerCase(), plugin.name);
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
          const name = byName.get(reference);
          if (name) add(name);
        }
      }
    }
    return out;
  });

  // What the person or a reply chose, by conversation.
  const chosen = signal<Record<string, string>>({});
  const key = () => `${String(options.endpointRef() || "").trim()}\n${options.topicID()}`;
  const plugin = computed(() => {
    if (!options.topicID()) return "";
    const list = used();
    return chosen()[key()] || list[list.length - 1] || "";
  });
  const titleOf = (name: string) => known().find((item) => item.name === name)?.title || name;
  const title = () => titleOf(plugin());
  /** The conversation's canvases, by name. */
  const plugins = computed(() => {
    const names = [...used()].sort();
    const current = plugin();
    if (current && !names.includes(current)) names.push(current);
    return names.map((name) => ({ name, title: titleOf(name) }));
  });
  function choose(name: string) {
    const next = String(name || "").trim();
    if (next && untracked(options.topicID)) chosen.set({ ...untracked(chosen), [untracked(key)]: next });
  }

  function open(name: string) {
    const next = String(name || "").trim();
    if (!next || !untracked(options.topicID)) return;
    choose(next);
    options.show();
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
          watched.add(id);
          continue;
        }
        if (!watched.has(id) || opened.has(id) || !options.replyDone(item)) continue;
        const names = canvasBlockPlugins(String(item?.text || ""));
        if (!names.length) continue;
        opened.add(id);
        open(names[names.length - 1]);
      }
    });
  });

  // Sent here from the Plugins page ("Open in chat"): the canvas opens beside the conversation the
  // page shows.
  effect(() => {
    const intent = canvasIntent();
    const endpointRef = String(options.endpointRef() || "").trim();
    const topicID = options.topicID();
    if (!intent || intent.endpointRef !== endpointRef || !topicID) return;
    untracked(() => {
      canvasIntent.set(null);
      open(intent.plugin);
    });
  });
  cleanup(() => {
    // An intent the page never spent does not wait for a later visit.
    const intent = untracked(canvasIntent);
    if (intent && intent.endpointRef === String(untracked(options.endpointRef) || "").trim()) canvasIntent.set(null);
  });

  return {
    /** The plugin whose canvas the conversation shows, "" when it has none. */
    plugin,
    title,
    plugins,
    /** Shows another of the conversation's canvases (a tab of the sidebar). */
    choose,
    available: () => Boolean(plugin()),
    open,
  };
}

export type TopicCanvas = ReturnType<typeof createTopicCanvas>;
