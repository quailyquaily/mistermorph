// Role sets on the Persona page (the runtime's internal/rolesets): the sets a kind of helper can
// be put on in place of a name set, as drafts the page's save bar saves with the name sets.
//
// A draft set or role has a `key` the page tells it by; `id` is the runtime's, empty for one made
// here and not saved yet. A new set's id is made from its name when it is saved (the runtime makes
// a new role's id the same way), and neither changes after.
import { batch, computed, signal, untracked } from "nsh";
import { WORKER_NAME_SETS } from "../../lib/core/worker-identity.js";

export interface RoleDraft {
  key: string;
  id: string;
  name: string;
  use_when: string;
  prompt: string;
  model_profile: string;
  /** The tools the role's helper is limited to, as typed: names with commas between; "" for any. */
  tools: string;
}

export interface RoleSetDraft {
  key: string;
  id: string;
  name: string;
  /** The installed plugin whose agent files make the set; "" for the owner's own. Such a set is read-only. */
  plugin: string;
  roles: RoleDraft[];
}

/** The value of a select's option for a role set: never a name set's. */
export const ROLE_SET_OPTION_PREFIX = "role:";

const MAX_ID_LENGTH = 48;

const text = (value: unknown) => (typeof value === "string" ? value.trim() : "");

/** The tool names of a typed list: split at commas and spaces, each once. */
export function roleToolNames(typed: string) {
  const out: string[] = [];
  for (const name of String(typed ?? "").split(/[\s,]+/)) {
    if (name && !out.includes(name)) out.push(name);
  }
  return out;
}

/** An id from a name, as the runtime's rolesets.Slug: ASCII letters and digits, joined by "-". */
export function roleSlug(name: string, fallback: string) {
  let out = "";
  let dash = false;
  for (const ch of String(name ?? "").toLowerCase()) {
    if ((ch >= "a" && ch <= "z") || (ch >= "0" && ch <= "9")) {
      if (dash && out) out += "-";
      dash = false;
      out += ch;
    } else {
      dash = true;
    }
    if (out.length >= MAX_ID_LENGTH - 4) break;
  }
  return out || fallback;
}

function uniqueID(base: string, taken: Set<string>) {
  let id = base;
  for (let n = 2; taken.has(id); n += 1) id = `${base}-${n}`;
  return id;
}

/** The sets of a /settings/agent payload, as drafts. */
export function roleSetsFromPayload(raw: unknown): RoleSetDraft[] {
  if (!Array.isArray(raw)) return [];
  const out: RoleSetDraft[] = [];
  for (const entry of raw) {
    const id = text(entry?.id);
    if (!id || out.some((set) => set.id === id)) continue;
    const roles: RoleDraft[] = [];
    for (const role of Array.isArray(entry?.roles) ? entry.roles : []) {
      const roleID = text(role?.id);
      if (!roleID || roles.some((item) => item.id === roleID)) continue;
      roles.push({
        key: roleID,
        id: roleID,
        name: text(role?.name),
        use_when: text(role?.use_when),
        prompt: typeof role?.prompt === "string" ? role.prompt : "",
        model_profile: text(role?.model_profile),
        tools: Array.isArray(role?.tools) ? role.tools.filter((name: unknown) => typeof name === "string").join(", ") : "",
      });
    }
    out.push({ key: id, id, name: text(entry?.name), plugin: text(entry?.plugin), roles });
  }
  return out;
}

// A plugin's sets are not the owner's to change: they are in no comparison and no save.
const own = (sets: RoleSetDraft[]) => sets.filter((set) => !set.plugin);

const content = (sets: RoleSetDraft[]) =>
  own(sets).map((set) => ({
    key: set.key,
    name: set.name,
    roles: set.roles.map((role) => ({
      key: role.key,
      name: role.name,
      use_when: role.use_when,
      prompt: role.prompt,
      model_profile: role.model_profile,
      tools: roleToolNames(role.tools),
    })),
  }));

export function createRoleSets(deps: { readOnly: () => boolean; newSetName: () => string; newRoleName: () => string }) {
  const sets = signal<RoleSetDraft[]>([]);
  /** False for a runtime that reports no role sets: the page keeps to the name sets. */
  const supported = signal(false);
  // The picks, by key; "" while the kind is on its name set.
  const agentPick = signal("");
  const avatarPick = signal("");
  const openKey = signal("");
  /** The role folded open in the pane. */
  const openRoleKey = signal("");
  // The sets as the runtime last gave them: a save sends the list only when it differs.
  const loadedSets = signal("");
  let serial = 0;
  const newKey = (kind: string) => `new-${kind}-${(serial += 1)}`;

  const find = (key: string) => sets().find((set) => set.key === key) || null;
  const opened = computed(() => (openKey() ? find(openKey()) : null));
  /** The sets a select offers: one without roles cannot be assigned from. */
  const pickable = computed(() => sets().filter((set) => set.roles.length > 0));

  function apply(data: any) {
    const list = roleSetsFromPayload(data?.role_sets);
    const pick = (id: unknown) => (list.some((set) => set.id === text(id) && set.roles.length > 0) ? text(id) : "");
    batch(() => {
      supported.set(Array.isArray(data?.role_sets));
      sets.set(list);
      loadedSets.set(JSON.stringify(content(list)));
      agentPick.set(pick(data?.tools?.agent_role_set));
      avatarPick.set(pick(data?.avatars?.role_set));
      if (!list.some((set) => set.key === untracked(openKey))) {
        openKey.set("");
        openRoleKey.set("");
      }
    });
  }

  function reset() {
    batch(() => {
      supported.set(false);
      sets.set([]);
      loadedSets.set("");
      agentPick.set("");
      avatarPick.set("");
      openKey.set("");
      openRoleKey.set("");
    });
  }

  /** What is compared to tell an unsaved change. */
  const snapshot = () => JSON.stringify({ agent: agentPick(), avatar: avatarPick(), sets: content(sets()) });
  const setsDirty = () => JSON.stringify(content(sets())) !== loadedSets();

  /** The drafts as they are, to put back after a save of something else reads the settings again. */
  function capture() {
    const kept = untracked(() => ({
      sets: sets(),
      supported: supported(),
      agent: agentPick(),
      avatar: avatarPick(),
      open: openKey(),
      role: openRoleKey(),
      loaded: loadedSets(),
    }));
    return () =>
      batch(() => {
        sets.set(kept.sets);
        supported.set(kept.supported);
        agentPick.set(kept.agent);
        avatarPick.set(kept.avatar);
        openKey.set(kept.open);
        openRoleKey.set(kept.role);
        loadedSets.set(kept.loaded);
      });
  }

  /**
   * What a save sends: the picks by id and, when `withSets`, the whole list. `keys` maps each
   * draft's key to the id it is saved under, for the page to follow a new set across the save.
   */
  function payload(withSets: boolean) {
    const list = untracked(sets);
    const taken = new Set<string>([...(WORKER_NAME_SETS as readonly string[]), ...list.map((set) => set.id).filter(Boolean)]);
    const keys = new Map<string, string>();
    for (const set of list) {
      let id = set.id;
      if (!id) {
        id = uniqueID(roleSlug(set.name, "role-set"), taken);
        taken.add(id);
      }
      keys.set(set.key, id);
    }
    const out: { agent_role_set: string; avatar_role_set: string; role_sets?: unknown[]; keys: Map<string, string> } = {
      agent_role_set: keys.get(untracked(agentPick)) || "",
      avatar_role_set: keys.get(untracked(avatarPick)) || "",
      keys,
    };
    if (withSets) {
      out.role_sets = own(list).map((set) => ({
        id: keys.get(set.key),
        name: set.name,
        roles: set.roles.map((role) => ({
          id: role.id,
          name: role.name,
          use_when: role.use_when,
          prompt: role.prompt,
          model_profile: role.model_profile,
          tools: roleToolNames(role.tools),
        })),
      }));
    }
    return out;
  }

  /** After a save: the runtime's list, with the open set and role followed to their saved ids. */
  function applySaved(data: any, keys: Map<string, string>) {
    if (!Array.isArray(data?.role_sets)) return;
    const before = untracked(sets);
    const wasOpen = before.find((set) => set.key === untracked(openKey)) || null;
    const roleIndex = wasOpen ? wasOpen.roles.findIndex((role) => role.key === untracked(openRoleKey)) : -1;
    batch(() => {
      apply(data);
      const next = wasOpen ? untracked(sets).find((set) => set.id === keys.get(wasOpen.key)) || null : null;
      openKey.set(next ? next.key : "");
      openRoleKey.set(next && roleIndex >= 0 && next.roles.length === wasOpen!.roles.length ? next.roles[roleIndex].key : "");
    });
  }

  const locked = () => untracked(deps.readOnly);
  const change = (key: string, edit: (set: RoleSetDraft) => RoleSetDraft) => {
    if (locked()) return;
    sets.update((list) => list.map((set) => (set.key === key && !set.plugin ? edit(set) : set)));
  };
  /** A plugin's set is read from the plugin: nothing of it is changed here. */
  const fromPlugin = (key: string) => !!untracked(() => find(key))?.plugin;

  function open(key: string) {
    batch(() => {
      openKey.update((current) => (current === key ? "" : key));
      openRoleKey.set("");
    });
  }
  function close() {
    batch(() => {
      openKey.set("");
      openRoleKey.set("");
    });
  }
  function toggleRole(key: string) {
    openRoleKey.update((current) => (current === key ? "" : key));
  }

  const blankRole = (): RoleDraft => ({ key: newKey("role"), id: "", name: deps.newRoleName(), use_when: "", prompt: "", model_profile: "", tools: "" });

  /** A new set with one role to fill in, opened in the pane. */
  function addSet() {
    if (locked()) return;
    const role = blankRole();
    const set: RoleSetDraft = { key: newKey("set"), id: "", name: deps.newSetName(), plugin: "", roles: [role] };
    batch(() => {
      sets.update((list) => [...list, set]);
      openKey.set(set.key);
      openRoleKey.set(role.key);
    });
  }
  function removeSet(key: string) {
    if (locked() || fromPlugin(key)) return;
    batch(() => {
      sets.update((list) => list.filter((set) => set.key !== key));
      if (untracked(agentPick) === key) agentPick.set("");
      if (untracked(avatarPick) === key) avatarPick.set("");
      if (untracked(openKey) === key) close();
    });
  }
  function renameSet(key: string, name: string) {
    change(key, (set) => ({ ...set, name }));
  }
  function addRole(key: string) {
    if (locked() || fromPlugin(key)) return;
    const role = blankRole();
    batch(() => {
      change(key, (set) => ({ ...set, roles: [...set.roles, role] }));
      openRoleKey.set(role.key);
    });
  }
  function updateRole(key: string, roleKey: string, field: "name" | "use_when" | "prompt" | "model_profile" | "tools", value: string) {
    change(key, (set) => ({ ...set, roles: set.roles.map((role) => (role.key === roleKey ? { ...role, [field]: value } : role)) }));
  }
  /** A set a kind is on keeps one role at least: with none it could assign nothing. */
  const canRemoveRole = (key: string) => {
    const set = find(key);
    return !!set && !set.plugin && (set.roles.length > 1 || (agentPick() !== key && avatarPick() !== key));
  };
  function removeRole(key: string, roleKey: string) {
    if (!untracked(() => canRemoveRole(key))) return;
    batch(() => {
      change(key, (set) => ({ ...set, roles: set.roles.filter((role) => role.key !== roleKey) }));
      if (untracked(openRoleKey) === roleKey) openRoleKey.set("");
    });
  }

  return {
    sets,
    supported,
    agentPick,
    avatarPick,
    openKey,
    openRoleKey,
    opened,
    pickable,
    find,
    apply,
    applySaved,
    reset,
    snapshot,
    setsDirty,
    capture,
    payload,
    open,
    close,
    toggleRole,
    addSet,
    removeSet,
    renameSet,
    addRole,
    updateRole,
    canRemoveRole,
    removeRole,
  };
}
