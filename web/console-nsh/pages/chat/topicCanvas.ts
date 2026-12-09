// The canvases of a conversation (docs/skills.md): which skills' pages its canvas sidebar offers,
// a tab each, and which one it shows. A conversation has a canvas once it used a skill that has
// one: a reply opened it with a `canvas` block, or a message named the skill (`$name`). The
// latest one used is shown, until the person or a reply chooses another.
import { cleanup, computed, effect, signal, untracked } from "nsh";
import { endpointApiFetch } from "../../lib/core/context.js";
import { canvasBlockSkills, canvasIntent, canvasLabel, PLUGIN_CANVAS, skillReferences } from "../../lib/skillCanvas";

export interface CanvasSkill {
  id: string;
  name: string;
  /** A plugin's canvas: the plugin's name, which a message names it by (`$name:skill`). */
  plugin?: string;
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
  /** Puts a text in the composer; `draftScope` changes when the composer turns to another conversation. */
  draft: (text: string) => void;
  draftScope: () => unknown;
}) {
  // The agent's skills that have a canvas, by endpoint.
  const catalog = signal<{ endpointRef: string; skills: CanvasSkill[] }>({ endpointRef: "", skills: [] });
  let catalogSeq = 0;
  async function loadCatalog(endpointRef: string) {
    const seq = ++catalogSeq;
    // An agent that lists no skills, or no plugins, has none of those canvases to offer; a
    // reply's block still opens one.
    const [own, plugins] = await Promise.all([
      endpointApiFetch(endpointRef, "/settings/agent/skills").catch(() => null),
      endpointApiFetch(endpointRef, "/settings/plugins").catch(() => null),
    ]);
    if (seq !== catalogSeq) return;
    const skills: CanvasSkill[] = [];
    for (const item of Array.isArray(own?.skills) ? own.skills : []) {
      const id = String(item?.id || "").trim();
      if (id && item?.canvas === true) skills.push({ id, name: String(item?.name || "").trim() || id });
    }
    // The pages of the plugins that are switched on (lib/skillCanvas.ts, `plugin:<name>`).
    for (const item of plugins?.active !== false && Array.isArray(plugins?.items) ? plugins.items : []) {
      const plugin = String(item?.name || "").trim();
      if (plugin && item?.enabled === true && item?.canvas) {
        skills.push({ id: PLUGIN_CANVAS + plugin, name: String(item.canvas.title || "").trim() || plugin, plugin });
      }
    }
    catalog.set({ endpointRef, skills });
  }
  effect(() => {
    const endpointRef = String(options.endpointRef() || "").trim();
    untracked(() => {
      if (endpointRef) void loadCatalog(endpointRef);
      else catalog.set({ endpointRef: "", skills: [] });
    });
  });
  const known = () => (catalog().endpointRef === String(options.endpointRef() || "").trim() ? catalog().skills : []);

  // The canvases the conversation used, the latest last.
  const used = computed(() => {
    const skills = known();
    const byName = new Map<string, string>();
    // A plugin's skills are named `<plugin>:<skill>`, so a reference to one reads as the plugin's
    // name. A skill of that very name is the one meant.
    for (const skill of skills) if (skill.plugin) byName.set(skill.plugin.toLowerCase(), skill.id);
    for (const skill of skills) {
      if (skill.plugin) continue;
      byName.set(skill.id.toLowerCase(), skill.id);
      byName.set(skill.name.toLowerCase(), skill.id);
    }
    const out: string[] = [];
    const add = (id: string) => {
      const at = out.indexOf(id);
      if (at >= 0) out.splice(at, 1);
      out.push(id);
    };
    for (const item of options.items()) {
      const text = String(item?.text || "");
      if (!text) continue;
      if (String(item?.role || "").trim().toLowerCase() === "agent") {
        if (text.includes("canvas")) for (const id of canvasBlockSkills(text)) add(id);
      } else if (text.includes("$")) {
        for (const name of skillReferences(text)) {
          const id = byName.get(name);
          if (id) add(id);
        }
      }
    }
    return out;
  });

  // What the person or a reply chose, by conversation.
  const chosen = signal<Record<string, string>>({});
  const key = () => `${String(options.endpointRef() || "").trim()}\n${options.topicID()}`;
  const skillID = computed(() => {
    if (!options.topicID()) return "";
    const list = used();
    return chosen()[key()] || list[list.length - 1] || "";
  });
  const nameOf = (id: string) => known().find((skill) => skill.id === id)?.name || canvasLabel(id);
  const skillName = () => nameOf(skillID());
  /** The conversation's canvases, by name. */
  const skills = computed(() => {
    const ids = [...used()].sort();
    const current = skillID();
    if (current && !ids.includes(current)) ids.push(current);
    return ids.map((id) => ({ id, name: nameOf(id) }));
  });
  function choose(id: string) {
    const skill = String(id || "").trim();
    if (skill && untracked(options.topicID)) chosen.set({ ...untracked(chosen), [untracked(key)]: skill });
  }

  function open(id: string) {
    const skill = String(id || "").trim();
    if (!skill || !untracked(options.topicID)) return;
    choose(skill);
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
        const skills = canvasBlockSkills(String(item?.text || ""));
        if (!skills.length) continue;
        opened.add(id);
        open(skills[skills.length - 1]);
      }
    });
  });

  // Sent here from the Skills page. A draft is put in the composer of the conversation the page
  // settles on: it is put again when that changes just after the page came (the last topic, or
  // Solo's, being chosen), and then the intent is spent.
  let draftTimer: ReturnType<typeof setTimeout> | null = null;
  effect(() => {
    const intent = canvasIntent();
    const endpointRef = String(options.endpointRef() || "").trim();
    const topicID = options.topicID();
    options.draftScope();
    if (!intent || intent.endpointRef !== endpointRef) return;
    untracked(() => {
      if (intent.draft) {
        options.draft(intent.draft);
        if (!draftTimer) {
          draftTimer = setTimeout(() => {
            draftTimer = null;
            if (untracked(canvasIntent) === intent) canvasIntent.set(null);
          }, 1500);
        }
      } else if (intent.skillId && topicID) {
        canvasIntent.set(null);
        open(intent.skillId);
      }
    });
  });
  cleanup(() => {
    if (draftTimer) clearTimeout(draftTimer);
    // An intent the page never spent does not wait for a later visit.
    const intent = untracked(canvasIntent);
    if (intent && intent.endpointRef === String(untracked(options.endpointRef) || "").trim()) canvasIntent.set(null);
  });

  return {
    /** The skill whose canvas the conversation shows, "" when it has none. */
    skillID,
    skillName,
    skills,
    /** Shows another of the conversation's canvases (a tab of the sidebar). */
    choose,
    available: () => Boolean(skillID()),
    open,
    /** The agent's canvases changed (one was made): read them again. */
    reload: () => {
      const endpointRef = String(untracked(options.endpointRef) || "").trim();
      if (endpointRef) void loadCatalog(endpointRef);
    },
  };
}

export type TopicCanvas = ReturnType<typeof createTopicCanvas>;
