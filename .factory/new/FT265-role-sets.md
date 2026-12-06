# Role sets: helpers that take a role in place of a name

## lyric · 2026-12-06 14:04

Build the role sets designed in `docs/feat/feat_20261206_roles_system.html` (on master, with the Persona panel drawn). That file is the spec: read it whole first. This note says what to build, settles its open choices, and lists what to check.

### What it is

The agent's helpers (the avatars in its topics, its `spawn` subagents and its coders) are named from name sets today (`internal/namesets`, `avatars.name_set`, `tools.agent_name_set`). Add role sets beside them.

- Avatars take one set, and subagents and coders take one set. A set is a name set or a role set, never both for one kind. Both kinds may use the same role set (a name set is still never shared).
- A role has an `id` (made from the name when created, then fixed), a `name`, a `use_when` line, a `prompt` and an optional `model_profile` (one of `llm.profiles` with the text ability). No tool list, no coder choice.
- Once a kind is on a role set, a role is required each time the agent starts one: `role` on `spawn`, `coder` and `work_thread`. A call with no role or an unknown one fails, and the error lists the roles. The parameter is offered only while that kind is on a role set.
- The agent sees each role's `id`, `name` and `use_when`, never the prompt.
- The helper goes by its role's name. Two of one role at once are "Builder" and "Builder-2".
- The prompt goes to a subagent's system prompt, ahead of the task text for a coder, and into the thread topic's instructions for a work thread. It never adds tools.
- The model profile sets a subagent's model unless the `spawn` call gives its own `model_profile`; a coder ignores it. A profile the config no longer has means the model the helper would have had anyway.
- With no role set picked, everything behaves as today.

### Open choices, settled

- Config: two new keys, `avatars.role_set` and `tools.agent_role_set`. A key that is not empty is used in place of that kind's name set, whose key keeps its value. An id that names no set is refused by the settings call and reads as empty in the runtime.
- An avatar a trigger starts (a schedule, a heartbeat, a webhook, a neighbor) takes the set's first role when avatars are on a role set.
- A thread's model: check whether a Solo work thread can run on its own model profile today. If it can, a role's profile sets it. If it cannot, keep the role's profile recorded, apply it to subagents only, and say so in the report and in the doc.
- Templates are English only for now: Engineering Team (the six roles in the spec's drawing), Research Team and Writing Team. They name no model profile. A changed template is saved as the owner's own set under the same name.

### Storage and records

- Templates: YAML embedded in the binary.
- The owner's sets: `agent.db`, tables `role_sets` and `roles`, with a migration through `internal/sqlitedb`. No new database file.
- A worker's record keeps the role set, the role's `id` and its name where it keeps `name_set` and `name`; a thread's topic keeps the same beside its avatar. Old records read as before. Editing or deleting a set changes nothing a past helper shows.
- A task paused for approval keeps the role's prompt and model profile in its resume state.

### Console

The Persona page's names card becomes "Names and roles", as drawn in the spec. Use the existing parts only (the settings card and `SettingSelect`, the Models page's rows and `PlaceholderButton`, `SettingsPane`, `SettingText`'s pencil and dialog): no new kinds of element.

- Each of the two selects lists the name sets, then the role sets with their role counts as the hint. A name set the other select has is disabled; a role set never is.
- Under them, the list of role sets, with an add button. A row opens the set in the side pane (a sheet on phones).
- The pane: the set's Name, then its roles as folds with an add button on the "Roles" heading's row. An open role shows Name, Use when, Prompt and Model profile, then "Remove role". "Delete role set" is in the foot. Padding and nesting as the spec's drawing and its five notes.
- Edits join the page's save bar with the persona and the name sets.
- A helper on a role shows its role's name wherever a worker's or an avatar's name shows today (worker panels, Solo thread cards, the reply's head).
- Strings in every language the Console has.

### Tests and checking

- Go: the role set store and its migration; settings validation (unknown set, both kinds on one role set allowed, name sets still never shared); `spawn`, `coder` and `work_thread` with a role, without one and with an unknown one; the prompt reaching each kind of helper; the model profile and the explicit `model_profile` winning; the "-2" suffix; a paused task resuming with its role; old records without a role.
- Console: the panel with and without a role set, the select's options, opening a set, editing and removing a role, the save bar.
- Take screenshots of the panel and the open pane at desktop and phone width, and compare them with the spec's drawings before reporting. Say what differs.

### Docs

- Rewrite the "Roles" section of `docs/agents.md` to match the spec: it still describes an earlier design (a role title beside a name, YAML files in the state directory, one team for the agent).
- Update `assets/config/config.example.yaml`, `docs/configuration.md`, `docs/console.md` and `docs/tools.md` for the new keys and the `role` parameter.
- `docs/feat/feat_20261111_agent_name_sets.md` says three name sets and a dropdown on the Tools page; correct it while there.
- Set the spec's status when done.
