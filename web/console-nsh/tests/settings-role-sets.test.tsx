// Role sets on the Persona page's "Names and roles" panel: each select lists the name sets and
// then the role sets with their role counts, a role set either kind may take; the list of role
// sets under them, a row opening the set in the side pane; a role's fields in its fold; and every
// edit saved by the page's save bar, with the picks and the name sets, through /settings/agent.
import { expect, test } from "nsh/test";
import { type ApiHandler, openConsole } from "./harness";

const ENGINEERING = {
  id: "engineering",
  name: "Engineering Team",
  template: "engineering",
  builtin: true,
  roles: [
    { id: "lead", name: "Lead", use_when: "Coordinating work across several helpers.", prompt: "Coordinate work cleanly." },
    { id: "architect", name: "Architect", use_when: "System design, specs and architecture reviews.", prompt: "Own system design and trade-offs." },
    { id: "builder", name: "Builder", use_when: "Structured changes across many files.", prompt: "Execute multi-file implementations." },
  ],
};
const RESEARCH = {
  id: "research",
  name: "Research Team",
  template: "research",
  builtin: true,
  roles: [{ id: "scout", name: "Scout", use_when: "Finding sources.", prompt: "Find primary sources." }],
};

interface World {
  workers: string;
  avatars: string;
  workerRoles: string;
  avatarRoles: string;
  sets: any[];
}

function world(over: Partial<World> = {}): World {
  return { workers: "scientists", avatars: "rare", workerRoles: "", avatarRoles: "", sets: [ENGINEERING, RESEARCH], ...over };
}

function settings(w: World) {
  return {
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    llm: {
      inference_provider: "openai",
      model: "gpt-5.2",
      current_profile: "",
      profiles: [{ name: "reasoning", provider: "openai", model: "gpt-5.2-pro" }],
      fallback_profiles: [],
    },
    tools: { write_file: { enabled: true }, agent_name_set: w.workers, agent_role_set: w.workerRoles },
    avatars: { name_set: w.avatars, role_set: w.avatarRoles },
    role_sets: w.sets,
    mcp: { servers: [] },
    config_values: {},
    field_states: {},
  };
}

/** A runtime that keeps what a save sends, as the real one does: a new set and role get ids. */
function runtime(w: World) {
  const bodies: any[] = [];
  const api: Record<string, ApiHandler> = {
    "GET /settings/agent": () => ({ body: settings(w) }),
    "PUT /settings/agent": (request) => {
      const body = request.json;
      bodies.push(body);
      if (body.tools?.agent_name_set !== undefined) w.workers = body.tools.agent_name_set;
      if (body.tools?.agent_role_set !== undefined) w.workerRoles = body.tools.agent_role_set;
      if (body.avatars?.name_set !== undefined) w.avatars = body.avatars.name_set;
      if (body.avatars?.role_set !== undefined) w.avatarRoles = body.avatars.role_set;
      if (Array.isArray(body.role_sets)) {
        w.sets = body.role_sets.map((set: any) => ({
          ...set,
          roles: set.roles.map((role: any, index: number) => ({ ...role, id: role.id || `made-${index}` })),
        }));
      }
      return { body: settings(w) };
    },
  };
  return { api, bodies };
}

function open(api: Record<string, ApiHandler>, size: { width?: number; height?: number } = {}) {
  return openConsole({ location: "/e/default/settings/persona", api, ...size });
}

test("with no role set picked the panel shows the name sets and lists the role sets", async () => {
  const { api } = runtime(world());
  const { app } = await open(api);
  await app.waitFor("id:settings-role-sets");
  expect(app.shows("text:NAMES AND ROLES")).toBe(true);
  expect(app.shows("id:settings-agent-name-set >> text:Rare names")).toBe(true);
  expect(app.shows("id:settings-agent-name-set >> text:Great scientists")).toBe(true);
  // The list: each set with how many roles it has; no kind is on either.
  expect(app.shows("id:settings-role-sets >> text:Role sets")).toBe(true);
  expect(app.shows("id:settings-role-set-engineering >> text:Engineering Team")).toBe(true);
  expect(app.shows("id:settings-role-set-engineering >> text:3 roles")).toBe(true);
  expect(app.shows("id:settings-role-set-research >> text:1 role")).toBe(true);
  expect(app.shows("id:settings-role-set-add")).toBe(true);
  expect(app.shows("id:settings-role-set-pane")).toBe(false);
  expect(app.shows("id:settings-save-bar")).toBe(false);
});

test("a select lists the name sets, then the role sets; both kinds may take one role set", async () => {
  const w = world();
  const { api, bodies } = runtime(w);
  const { app } = await open(api);
  await app.waitFor("id:settings-role-sets");

  await app.press("label:Subagents and coders");
  const titles = app.texts().filter((text) => /^(Great |Rare names|Engineering Team|Research Team)/.test(text));
  // The options, in order, after what the two boxes and the list's rows show.
  const menu = titles.slice(titles.lastIndexOf("Great scientists"));
  expect(menu).toEqual(["Great scientists", "Great musicians", "Great artists", "Rare names", "Engineering Team", "Research Team"]);
  // The avatars' name set is greyed; a role set never is.
  expect(app.enabled("role:option[Rare names]")).toBe(false);
  expect(app.enabled("role:option[Engineering Team]")).toBe(true);
  await app.press("role:option[Engineering Team]");
  await app.waitFor("id:settings-save-bar");
  expect(app.shows("id:settings-role-set-engineering >> text:3 roles · Subagents and coders")).toBe(true);

  // The avatars may take the same role set, and every name set but none: the subagents are on a
  // role set, so their name set is free.
  await app.press("label:Avatars");
  expect(app.enabled("role:option[Engineering Team]")).toBe(true);
  expect(app.enabled("role:option[Great scientists]")).toBe(true);
  await app.press("role:option[Engineering Team]");
  expect(app.shows("id:settings-role-set-engineering >> text:3 roles · Avatars · Subagents and coders")).toBe(true);

  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => bodies.length === 1);
  // The picks beside the name sets, which keep their values; the sets were not edited and are not sent.
  expect(bodies[0].tools).toEqual({ agent_name_set: "scientists", agent_role_set: "engineering" });
  expect(bodies[0].avatars).toEqual({ name_set: "rare", role_set: "engineering" });
  expect(bodies[0].role_sets).toBeUndefined();
  await app.waitFor("id:settings-save-bar", { state: "gone" });

  // A reload shows the picks; going back to a name set clears the pick.
  const { app: reloaded } = await open(api);
  await reloaded.waitFor("id:settings-role-sets");
  expect(reloaded.count("id:settings-agent-name-set >> text:Engineering Team")).toBe(3);
  await reloaded.press("label:Avatars");
  await reloaded.press("role:option[Great artists]");
  await reloaded.press("id:settings-save-bar-save");
  await reloaded.waitUntil(() => bodies.length === 2);
  expect(bodies[1].avatars).toEqual({ name_set: "artists", role_set: "" });
  expect(bodies[1].tools).toEqual({ agent_name_set: "scientists", agent_role_set: "engineering" });
});

test("a row opens the set in the side pane; a role's edits and a removed role join the save bar", async () => {
  const w = world({ workerRoles: "engineering" });
  const { api, bodies } = runtime(w);
  const { app } = await open(api);
  await app.waitFor("id:settings-role-sets");
  await app.press("id:settings-role-set-engineering");
  await app.waitFor("id:settings-role-set-pane");
  // The pane has no title (its row says which kind is on the set): the name, and the roles as folds, all shut.
  expect(app.value("id:settings-role-set-name")).toBe("Engineering Team");
  expect(app.shows("id:settings-role-set-pane >> text:Roles")).toBe(true);
  for (const name of ["Lead", "Architect", "Builder"]) expect(app.shows(`id:settings-role-list >> text:${name}`)).toBe(true);
  expect(app.shows("id:settings-role-1 >> text:System design, specs and architecture reviews.")).toBe(true);
  expect(app.shows("id:settings-role-1-name")).toBe(false);
  expect(app.shows("id:settings-save-bar")).toBe(false);

  // An open role: its four fields, then "Remove role". Its "use when" line shows once, in its field.
  await app.press("id:settings-role-1");
  await app.waitFor("id:settings-role-1-name");
  expect(app.value("id:settings-role-1-name")).toBe("Architect");
  expect(app.value("id:settings-role-1-use-when")).toBe("System design, specs and architecture reviews.");
  expect(app.shows("id:settings-role-1 >> text:System design, specs and architecture reviews.")).toBe(false);
  expect(app.shows("id:settings-role-list >> text:Own system design and trade-offs.")).toBe(true);
  expect(app.shows("id:settings-role-list >> text:Use when")).toBe(true);
  expect(app.shows("id:settings-role-list >> text:Model profile")).toBe(true);
  expect(app.shows("id:settings-role-1-remove")).toBe(true);
  // One role open at a time.
  await app.press("id:settings-role-0");
  await app.waitFor("id:settings-role-0-name");
  await app.waitFor("id:settings-role-1-name", { state: "gone" });
  await app.press("id:settings-role-1");
  await app.waitFor("id:settings-role-1-name");

  // Edit the role: the line, the prompt (in its dialog) and the model profile.
  await app.clear("id:settings-role-1-use-when");
  await app.type("id:settings-role-1-use-when", "Designing systems.");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-role-1-prompt-edit");
  await app.waitFor("id:settings-role-1-prompt-input");
  await app.clear("id:settings-role-1-prompt-input");
  await app.type("id:settings-role-1-prompt-input", "Favor simple, durable designs.");
  await app.press("role:button[Apply]");
  await app.waitFor("id:settings-role-list >> text:Favor simple, durable designs.");
  await app.press("id:settings-role-1-model-profile");
  expect(app.shows("role:option[Default]")).toBe(true);
  await app.press("role:option[reasoning]");

  // Remove another role, and add one.
  await app.press("id:settings-role-2");
  await app.waitFor("id:settings-role-2-remove");
  await app.press("id:settings-role-2-remove");
  await app.waitFor("id:settings-role-list >> text:Builder", { state: "gone" });
  await app.press("id:settings-role-add");
  await app.waitFor("id:settings-role-2-name");
  expect(app.value("id:settings-role-2-name")).toBe("New role");
  await app.clear("id:settings-role-2-name");
  await app.type("id:settings-role-2-name", "Tester");

  // One unit in the save bar; the save sends the whole list with the picks.
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => bodies.length === 1);
  const sent = bodies[0];
  expect(sent.tools).toEqual({ agent_name_set: "scientists", agent_role_set: "engineering" });
  expect(sent.llm).toBeUndefined();
  expect(sent.role_sets.map((set: any) => set.id)).toEqual(["engineering", "research"]);
  expect(sent.role_sets[0].roles).toEqual([
    { id: "lead", name: "Lead", use_when: "Coordinating work across several helpers.", prompt: "Coordinate work cleanly.", model_profile: "", tools: [] },
    { id: "architect", name: "Architect", use_when: "Designing systems.", prompt: "Favor simple, durable designs.", model_profile: "reasoning", tools: [] },
    // A new role has no id: the runtime makes it from the name.
    { id: "", name: "Tester", use_when: "", prompt: "", model_profile: "", tools: [] },
  ]);
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  // The pane stays on the set, with what the runtime now has.
  expect(app.shows("id:settings-role-set-pane")).toBe(true);
  expect(app.shows("id:settings-role-set-engineering >> text:3 roles · Subagents and coders")).toBe(true);
  expect(app.value("id:settings-role-2-name")).toBe("Tester");
});

test("a set a kind is on keeps its last role; a new set saves under an id made from its name", async () => {
  const w = world({ avatarRoles: "research" });
  const { api, bodies } = runtime(w);
  const { app } = await open(api);
  await app.waitFor("id:settings-role-sets");
  await app.press("id:settings-role-set-research");
  await app.waitFor("id:settings-role-set-pane");
  await app.press("id:settings-role-0");
  await app.waitFor("id:settings-role-0-remove");
  expect(app.enabled("id:settings-role-0-remove")).toBe(false);

  // A new set opens in the pane with one role to fill in.
  await app.press("id:settings-role-set-add");
  await app.waitFor("id:settings-role-0-name");
  expect(app.value("id:settings-role-set-name")).toBe("New role set");
  await app.clear("id:settings-role-set-name");
  await app.type("id:settings-role-set-name", "Ops Crew 2");
  await app.clear("id:settings-role-0-name");
  await app.type("id:settings-role-0-name", "Pager");
  await app.waitFor("id:settings-save-bar");
  // It is offered at once, and can be picked before it is saved. (The pane is a drawer over the
  // page: it is shut to reach the page's selects.)
  await app.press("id:settings-role-set-pane-close");
  await app.waitFor("id:settings-role-set-pane", { state: "gone" });
  await app.press("label:Subagents and coders");
  await app.press("role:option[Ops Crew 2]");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => bodies.length === 1);
  expect(bodies[0].role_sets.map((set: any) => [set.id, set.name])).toEqual([
    ["engineering", "Engineering Team"],
    ["research", "Research Team"],
    ["ops-crew-2", "Ops Crew 2"],
  ]);
  expect(bodies[0].tools.agent_role_set).toBe("ops-crew-2");
  expect(bodies[0].avatars.role_set).toBe("research");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  await app.waitFor("id:settings-role-set-ops-crew-2");
  expect(app.shows("id:settings-role-set-ops-crew-2 >> text:1 role · Subagents and coders")).toBe(true);
  await app.press("id:settings-role-set-ops-crew-2");
  await app.waitFor("id:settings-role-set-name");
  expect(app.value("id:settings-role-set-name")).toBe("Ops Crew 2");
});

test("deleting a role set puts its kind back on a name set the other does not have", async () => {
  // The subagents are on the scientists; the avatars, on a role set, kept the scientists too.
  const w = world({ avatars: "scientists", avatarRoles: "research" });
  const { api, bodies } = runtime(w);
  const { app } = await open(api);
  await app.waitFor("id:settings-role-sets");
  await app.press("id:settings-role-set-research");
  await app.press("id:settings-role-set-pane-menu");
  await app.press("role:menuitem[Delete role set]");
  await app.waitFor("id:settings-role-set-pane", { state: "gone" });
  expect(app.shows("id:settings-role-set-research")).toBe(false);
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => bodies.length === 1);
  expect(bodies[0].role_sets.map((set: any) => set.id)).toEqual(["engineering"]);
  expect(bodies[0].avatars).toEqual({ name_set: "musicians", role_set: "" });
  expect(bodies[0].tools).toEqual({ agent_name_set: "scientists", agent_role_set: "" });
});

test("a failed save keeps the drafts and says why", async () => {
  const w = world();
  const { app } = await open({
    "GET /settings/agent": () => ({ body: settings(w) }),
    "PUT /settings/agent": { status: 400, body: { error: "every role in \"Engineering Team\" needs a name" } },
  });
  await app.waitFor("id:settings-role-sets");
  await app.press("id:settings-role-set-engineering");
  await app.press("id:settings-role-0");
  await app.waitFor("id:settings-role-0-name");
  await app.clear("id:settings-role-0-name");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("id:settings-save-bar-failed");
  expect(app.shows("text:/needs a name/")).toBe(true);
  expect(app.value("id:settings-role-0-name")).toBe("");
});

test("on a phone the set opens as a sheet, and the save bar stays in reach over it", async () => {
  const { api } = runtime(world());
  const { app } = await open(api, { width: 390, height: 844 });
  await app.waitFor("id:settings-role-sets");
  await app.press("id:settings-role-set-engineering");
  await app.waitFor("id:settings-role-set-pane");
  await app.press("id:settings-role-0");
  await app.waitFor("id:settings-role-0-name");
  await app.type("id:settings-role-0-name", "Chief");
  await app.waitFor("id:settings-save-bar");
  expect(app.shows("id:settings-save-bar-save")).toBe(true);
});

// A role's tools are a line of names; a plugin's set (its agent files) can be picked and read,
// and nothing of it is edited or sent.
test("a role's tools are saved as a list; a plugin's role set is read-only and never sent", async () => {
  const LEGION = {
    id: "plugin:legion-13",
    name: "legion-13",
    plugin: "legion-13",
    roles: [
      { id: "octavian", name: "octavian", use_when: "Design forks. Read-only.", prompt: "Decide.", tools: ["read_file"] },
      { id: "vorenus", name: "vorenus", use_when: "Features and refactors.", prompt: "Build." },
    ],
  };
  const w = world({ sets: [ENGINEERING, RESEARCH, LEGION] });
  const { api, bodies } = runtime(w);
  // The real runtime lists a plugin's set whatever a save sends.
  const put = api["PUT /settings/agent"];
  api["PUT /settings/agent"] = (request) => {
    if (typeof put === "function") put(request);
    w.sets = [...w.sets, LEGION];
    return { body: settings(w) };
  };
  const { app } = await open(api);
  await app.waitFor("id:settings-role-sets");
  expect(app.shows("id:settings-role-set-plugin:legion-13 >> text:2 roles · From the plugin legion-13")).toBe(true);

  // The plugin's set opens to read: every control is off, and no edit reaches the save bar.
  await app.press("id:settings-role-set-plugin:legion-13");
  await app.waitFor("id:settings-role-set-pane");
  expect(app.enabled("id:settings-role-set-name")).toBe(false);
  expect(app.enabled("id:settings-role-add")).toBe(false);
  await app.press("id:settings-role-set-pane-menu");
  await app.waitFor("role:menuitem[Delete role set]");
  expect(app.enabled("role:menuitem[Delete role set]")).toBe(false);
  await app.press("id:settings-role-set-pane-menu");
  await app.waitFor("role:menuitem", { state: "gone" });
  await app.press("id:settings-role-0");
  await app.waitFor("id:settings-role-0-tools");
  expect(app.value("id:settings-role-0-tools")).toBe("read_file");
  expect(app.enabled("id:settings-role-0-tools")).toBe(false);
  expect(app.enabled("id:settings-role-0-remove")).toBe(false);
  expect(app.shows("id:settings-save-bar")).toBe(false);

  // One of the owner's sets: a role's tools are typed as a line.
  await app.press("id:settings-role-set-engineering");
  await app.waitFor("id:settings-role-set-name");
  await app.press("id:settings-role-1");
  await app.waitFor("id:settings-role-1-tools");
  expect(app.value("id:settings-role-1-tools")).toBe("");
  await app.type("id:settings-role-1-tools", "read_file,  web_search read_file");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => bodies.length === 1);
  expect(bodies[0].role_sets.map((set: any) => set.id)).toEqual(["engineering", "research"]);
  expect(bodies[0].role_sets[0].roles[1].tools).toEqual(["read_file", "web_search"]);
  expect(bodies[0].role_sets[0].roles[0].tools).toEqual([]);
  await app.waitFor("id:settings-save-bar", { state: "gone" });
  expect(app.shows("id:settings-role-set-plugin:legion-13")).toBe(true);
});
