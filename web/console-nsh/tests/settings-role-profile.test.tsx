// What a role runs on, on the Persona page's role set pane: the Jobs page's profile picker, over
// the role's one `model_profile`. The rows, tabs, chosen row and what a choice stores are the
// Jobs page's own (components/todo/todo-model.js), compared here side by side; a model profile and
// a coding agent are each chosen, saved through /settings/agent, read back, changed and cleared;
// and a profile or a coding agent that is gone stays the role's, with its other fields.
import { expect, test } from "nsh/test";
import * as model from "../components/todo/todo-model.js";
import { modelVendorMeta } from "../lib/core/model-vendor.js";
import {
  availableCodersOf,
  roleProfileAfterChoice,
  roleProfileIsCoder,
  roleProfileItem,
  roleProfileItems,
  roleProfileTabs,
  roleProfileTask,
} from "../pages/settings/roleProfile";
import { type ApiHandler, openConsole } from "./harness";

const PROFILES = [
  { name: "reasoning", model: "gpt-5.2-pro" },
  { name: "fast", model: "claude-haiku-4-5" },
];
const CODERS = { claude: true, codex: true, agy: false, grok: false };

test("the rows, tabs and chosen row are the Jobs picker's", () => {
  const jobs = model.llmProfileMenuItems("gpt-5.2", model.normalizeLLMProfiles(PROFILES), modelVendorMeta, CODERS) as any[];
  const roles = roleProfileItems("gpt-5.2", PROFILES, CODERS);
  // Row for row the same: ids, values, groups, second lines, marks. "Default" is the role's word.
  expect(roles.map((item) => item.title)).toEqual(["Default", "fast", "reasoning", "Codex", "Claude Code"]);
  expect(roles).toEqual(jobs.map((item) => (item.value === "" ? { ...item, title: "Default" } : item)));
  expect(roles.map((item) => item.value)).toEqual(["", "fast", "reasoning", "coder:codex", "coder:claude"]);
  expect(roles.map((item) => item.group)).toEqual(["models", "models", "models", "coders", "coders"]);
  expect(roles[0].subtitle).toBe("gpt-5.2");
  expect(roles[2].subtitle).toBe("gpt-5.2-pro");
  expect(roleProfileTabs(roles)).toEqual(model.llmProfileTabs(jobs));
  expect(roleProfileTabs(roles)).toEqual([
    { id: "models", label: "Models" },
    { id: "coders", label: "Coding agents" },
  ]);
  // A machine without a coding agent: the models alone, and no tabs.
  const modelsOnly = roleProfileItems("gpt-5.2", PROFILES, {});
  expect(modelsOnly.map((item) => item.value)).toEqual(["", "fast", "reasoning"]);
  expect(roleProfileTabs(modelsOnly)).toBeUndefined();

  // The chosen row, for each kind of stored value, is the one a job with that choice shows.
  const cases: [string, { llm_profile: string; coder: string }][] = [
    ["", { llm_profile: "", coder: "" }],
    ["reasoning", { llm_profile: "reasoning", coder: "" }],
    ["coder:codex", { llm_profile: "", coder: "codex" }],
    [" Coder:Claude ", { llm_profile: "", coder: "claude" }],
    // Gone from the config, and from the machine.
    ["retired", { llm_profile: "retired", coder: "" }],
    ["coder:grok", { llm_profile: "", coder: "grok" }],
    // Not a coding agent anybody knows: an unavailable profile, never a coder.
    ["coder:cobol", { llm_profile: "coder:cobol", coder: "" }],
  ];
  for (const [stored, task] of cases) {
    expect(roleProfileTask(stored)).toEqual(task);
    expect(roleProfileItem(roles, stored)).toEqual(model.llmProfileItem(jobs.map((item) => (item.value === "" ? { ...item, title: "Default" } : item)), task));
    expect(roleProfileIsCoder(stored)).toBe(task.coder !== "");
  }
  expect(roleProfileItem(roles, "").value).toBe("");
  expect(roleProfileItem(roles, "retired")).toEqual({
    id: "llm-profile-unavailable-retired",
    title: "retired (Unavailable)",
    value: "retired",
    llmProfile: true,
    icon: "PhCpu",
  });
  expect(roleProfileItem(roles, "coder:grok").title).toBe("Grok Build");
  expect(roleProfileItem(roles, "coder:grok").value).toBe("coder:grok");
  expect(roleProfileItem(roles, "coder:cobol").title).toBe("coder:cobol (Unavailable)");
});

test("a choice stores a profile's name, a coding agent as coder:<backend>, or nothing", () => {
  // From each kind of value to each kind of choice: what the Jobs page's edit makes of it.
  for (const from of ["", "reasoning", "coder:codex", "retired", "coder:cobol"]) {
    expect(roleProfileAfterChoice(from, "fast")).toBe("fast");
    expect(roleProfileAfterChoice(from, "coder:claude")).toBe("coder:claude");
    expect(roleProfileAfterChoice(from, "")).toBe("");
    const task: any = roleProfileTask(from);
    model.updateTaskModelOrCoder(task, "coder:claude");
    expect(task).toEqual({ llm_profile: "", coder: "claude" });
  }
  // Choosing what is chosen changes nothing.
  expect(roleProfileAfterChoice("reasoning", "reasoning")).toBe("reasoning");
  expect(roleProfileAfterChoice("coder:codex", "coder:codex")).toBe("coder:codex");
  expect(availableCodersOf({ Claude: true, codex: false, grok: "yes" })).toEqual({ claude: true });
  expect(availableCodersOf(null)).toEqual({});
});

/* ---------- on the page ---------- */

const role = (id: string, name: string, model_profile = "", tools: string[] = []) => ({
  id,
  name,
  use_when: `${name} work.`,
  prompt: `${name} prompt.`,
  model_profile,
  tools,
});

interface World {
  sets: any[];
  profiles: any[];
  coders: Record<string, boolean> | null;
}

function settings(w: World) {
  return {
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    llm: { inference_provider: "openai", model: "gpt-5.2", current_profile: "", profiles: w.profiles, fallback_profiles: [] },
    tools: { write_file: { enabled: true }, agent_name_set: "scientists", agent_role_set: "" },
    avatars: { name_set: "rare", role_set: "" },
    role_sets: w.sets,
    mcp: { servers: [] },
    config_values: {},
    field_states: {},
  };
}

function runtime(over: Partial<World> = {}) {
  const w: World = {
    sets: [{ id: "crew", name: "Crew", roles: [role("lead", "Lead"), role("builder", "Builder"), role("reviewer", "Reviewer", "", ["read_file"])] }],
    profiles: [
      { name: "reasoning", provider: "openai", model: "gpt-5.2-pro" },
      { name: "fast", provider: "anthropic", model: "claude-haiku-4-5" },
    ],
    coders: { claude: true, codex: true, agy: false, grok: false },
    ...over,
  };
  const bodies: any[] = [];
  const api: Record<string, ApiHandler> = {
    "GET /settings/agent": () => ({ body: settings(w) }),
    "PUT /settings/agent": (request) => {
      bodies.push(request.json);
      if (Array.isArray(request.json.role_sets)) w.sets = request.json.role_sets;
      return { body: settings(w) };
    },
    "GET /proxy:/stats/coder/quota": () => (w.coders ? { body: { quotas: [], available: w.coders } } : { status: 404, body: { error: "not found" } }),
  };
  return { api, bodies, w };
}

async function openRole(api: Record<string, ApiHandler>, index: number, size: { width?: number; height?: number } = {}) {
  const opened = await openConsole({ location: "/e/default/settings/persona", api, ...size });
  const { app } = opened;
  await app.waitFor("id:settings-role-set-crew");
  await app.press("id:settings-role-set-crew");
  await app.waitFor("id:settings-role-set-pane");
  await app.press(`id:settings-role-${index}`);
  await app.waitFor(`id:settings-role-${index}-name`);
  return opened;
}

const PICKER = "id:settings-role-1-model-profile";

async function save(app: any, bodies: any[], count: number) {
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => bodies.length === count);
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  return bodies[count - 1].role_sets[0].roles;
}

test("a role picks a coding agent or a model profile in the Jobs picker, and saves, reloads and clears it", async () => {
  const { api, bodies } = runtime();
  const { app } = await openRole(api, 1);
  // The field keeps its name above it, and shows the default: no explicit choice.
  expect(app.shows("id:settings-role-list >> text:Model profile")).toBe(true);
  expect(app.shows(`${PICKER} >> text:Default`)).toBe(true);
  expect(app.enabled(PICKER)).toBe(true);

  // The Jobs picker: two tabs, the models first with each profile's model under its name.
  await app.press(PICKER);
  await app.waitFor(`${PICKER}-tabs`);
  expect(app.shows(`${PICKER}-tabs >> text:Models`)).toBe(true);
  expect(app.shows(`${PICKER}-tabs >> text:Coding agents`)).toBe(true);
  expect(app.shows("text:reasoning")).toBe(true);
  expect(app.shows("text:gpt-5.2-pro")).toBe(true);
  expect(app.shows("text:fast")).toBe(true);
  expect(app.shows("text:claude-haiku-4-5")).toBe(true);
  expect(app.shows("text:Claude Code")).toBe(false);
  // The coding agents the machine has, and no other.
  await app.press("text:Coding agents");
  await app.waitFor("text:Claude Code");
  expect(app.shows("text:Codex")).toBe(true);
  expect(app.shows("text:Antigravity CLI")).toBe(false);
  expect(app.shows("text:Grok Build")).toBe(false);
  expect(app.shows("text:reasoning")).toBe(false);

  // A coding agent: stored in the role's one field, as the picker's own value for it.
  await app.press("text:Claude Code");
  await app.waitFor(`${PICKER} >> text:Claude Code`);
  expect(app.shows("id:todo-profile-logo-coder:claude.circle")).toBe(true);
  let roles = await save(app, bodies, 1);
  expect(roles).toEqual([role("lead", "Lead"), role("builder", "Builder", "coder:claude"), role("reviewer", "Reviewer", "", ["read_file"])]);
  expect(bodies[0].llm).toBeUndefined();

  // Read again from the runtime: the role is on the coding agent, and the picker opens on its tab.
  const { app: reloaded } = await openRole(api, 1);
  await reloaded.waitFor(`${PICKER} >> text:Claude Code`);
  expect(reloaded.shows("id:settings-save-bar")).toBe(false);
  await reloaded.press(PICKER);
  await reloaded.waitFor("text:Codex");
  // Changed to a model profile.
  await reloaded.press(`${PICKER}-tabs >> text:Models`);
  await reloaded.waitFor("text:reasoning");
  await reloaded.press("text:reasoning");
  await reloaded.waitFor(`${PICKER} >> text:reasoning`);
  roles = await save(reloaded, bodies, 2);
  expect(roles[1]).toEqual(role("builder", "Builder", "reasoning"));

  // Cleared: back to the default, an empty field.
  await reloaded.press(PICKER);
  await reloaded.waitFor(`${PICKER}-tabs`);
  await reloaded.press("role:option[Default]");
  await reloaded.waitFor(`${PICKER} >> text:Default`);
  roles = await save(reloaded, bodies, 3);
  expect(roles).toEqual([role("lead", "Lead"), role("builder", "Builder"), role("reviewer", "Reviewer", "", ["read_file"])]);
  const { app: cleared } = await openRole(api, 1);
  await cleared.waitFor(`${PICKER} >> text:Default`);
});

test("a profile or a coding agent that is gone stays the role's until another is chosen", async () => {
  const { api, bodies } = runtime({
    sets: [
      {
        id: "crew",
        name: "Crew",
        roles: [role("lead", "Lead", "retired"), role("builder", "Builder", "coder:grok"), role("reviewer", "Reviewer", "coder:codex", ["read_file"])],
      },
    ],
  });
  const { app } = await openRole(api, 0);
  // A profile the config no longer has, as a job shows one.
  expect(app.shows("id:settings-role-0-model-profile >> text:retired (Unavailable)")).toBe(true);
  await app.press("id:settings-role-1");
  await app.waitFor("id:settings-role-1-name");
  // A coding agent the machine no longer has: by its name, and not among the rows.
  expect(app.shows(`${PICKER} >> text:Grok Build`)).toBe(true);
  await app.press(PICKER);
  await app.waitFor(`${PICKER}-tabs`);
  await app.press("text:Coding agents");
  await app.waitFor("text:Codex");
  expect(app.shows("role:option[Grok Build]")).toBe(false);
  expect(app.shows("role:option[Claude Code]")).toBe(true);
  await app.press("text:Codex");
  await app.waitFor(`${PICKER} >> text:Codex`);
  // Another field of another role edited: the save keeps what nobody chose again.
  await app.press("id:settings-role-2");
  await app.waitFor("id:settings-role-2-use-when");
  await app.clear("id:settings-role-2-use-when");
  await app.type("id:settings-role-2-use-when", "Reading a change.");
  const roles = await save(app, bodies, 1);
  expect(roles).toEqual([
    role("lead", "Lead", "retired"),
    role("builder", "Builder", "coder:codex"),
    { ...role("reviewer", "Reviewer", "coder:codex", ["read_file"]), use_when: "Reading a change." },
  ]);
});

test("without a coding agent the picker lists the models alone, and a role keeps the one it has", async () => {
  // An endpoint that does not say what coding agents it has.
  const { api, bodies } = runtime({
    coders: null,
    sets: [{ id: "crew", name: "Crew", roles: [role("lead", "Lead"), role("builder", "Builder", "coder:codex")] }],
  });
  const { app } = await openRole(api, 1);
  expect(app.shows(`${PICKER} >> text:Codex`)).toBe(true);
  await app.press(PICKER);
  await app.waitFor("role:option[reasoning]");
  expect(app.shows(`${PICKER}-tabs`)).toBe(false);
  expect(app.shows("text:Coding agents")).toBe(false);
  expect(app.shows("role:option[Default]")).toBe(true);
  await app.press("role:option[fast]");
  await app.waitFor(`${PICKER} >> text:fast`);
  const roles = await save(app, bodies, 1);
  expect(roles[1]).toEqual(role("builder", "Builder", "fast"));
});

test("a plugin's role shows what it runs on and cannot be changed", async () => {
  const { api } = runtime({
    sets: [{ id: "plugin:team", name: "team", plugin: "team", roles: [role("lead", "Lead"), role("builder", "Builder", "coder:claude")] }],
  });
  const { app } = await openConsole({ location: "/e/default/settings/persona", api });
  await app.waitFor("id:settings-role-set-plugin:team");
  await app.press("id:settings-role-set-plugin:team");
  await app.waitFor("id:settings-role-set-pane");
  await app.press("id:settings-role-1");
  await app.waitFor("id:settings-role-1-name");
  expect(app.shows(`${PICKER} >> text:Claude Code`)).toBe(true);
  expect(app.enabled(PICKER)).toBe(false);
  expect(app.shows(`${PICKER}-tabs`)).toBe(false);
});

test("on a phone the picker is the popup sheet, with the same tabs and rows", async () => {
  const { api, bodies } = runtime();
  const { app } = await openRole(api, 1, { width: 390, height: 844 });
  await app.press(PICKER);
  await app.waitFor(`${PICKER}-popup`);
  expect(app.shows(`${PICKER}-popup >> text:Models`)).toBe(true);
  expect(app.shows(`${PICKER}-popup >> text:Coding agents`)).toBe(true);
  await app.press(`${PICKER}-popup >> text:Coding agents`);
  await app.waitFor(`${PICKER}-popup >> text:Codex`);
  await app.press(`${PICKER}-popup >> text:Codex`);
  await app.waitFor(`${PICKER} >> text:Codex`);
  const roles = await save(app, bodies, 1);
  expect(roles[1]).toEqual(role("builder", "Builder", "coder:codex"));
});
