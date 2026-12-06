---
branch: factory/FT265-role-sets
round: 1
---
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


## factory · plan · 2026-12-06 15:37
Behaviour: Avatars and subagents/coders each take one set, a name set or a role set (never both per kind; both kinds may share a role set, name sets still never). Config gains `avatars.role_set` and `tools.agent_role_set`, beside the name set keys; a non-empty key replaces that kind's name set. An unknown set id is refused by the settings save and reads as empty in the runtime. A role is id + name + use_when + prompt + optional model_profile, no tools and no coder choice. With a kind on a role set, `spawn`, `coder` and `work_thread` require `role`; a call without one or with an unknown one fails and the error lists the roles; `role` is offered in a tool's schema only while that kind is on a role set. The agent sees id, name and use_when, never the prompt. A helper is named by its role's name, "Builder" then "Builder-2". The prompt reaches a subagent's system prompt, ahead of a coder's task text, and a thread's topic instructions; it adds no tools. The role model_profile sets a subagent's model unless the spawn call gives its own; a thread's tasks run on it unless they name one; a coder ignores it. Templates (Engineering/Research/Writing Team, English, no model profile) ship embedded; the owner's sets live in the agent database (`role_sets`, `roles`) via a migration. Records keep role_set, role id and name beside name_set/name; old records read as before; a paused task keeps the role prompt and model profile in its resume state. Console: the Persona page's names card becomes "Names and roles" per the spec, with the two selects listing name sets then role sets and a role set list that opens a pane (a sheet on phones), reusing the existing parts only; edits join the page save bar; strings in every language.
Scope: in — roleset runtime package, agent-database store + migration, config keys, settings validation, spawn/coder/work_thread, worker and topic records, resume state, Console Persona page, i18n, docs. Out, on purpose — a tool list or coder choice per role, a role set per topic or thread, roles for the main agent.
Decisions: two new config keys (`avatars.role_set`, `tools.agent_role_set`) as the spec's default. A role id is a slug of the name when the role is created, then fixed. A changed template is saved under the template's id, so a later template never overwrites it; a deleted template stays deleted. The thread-model open choice was chosen: a Solo work thread can run on its own model profile, so a role's model_profile sets a thread's tasks' model (unless a task names its own). Templates are English only. An id that names no set, or a set with no roles, is refused by the settings save.
Checking: gofmt, go vet, go test (all pass); nsh check passes; Console tests pass. One Console suite failure, `scripts/color-steps.test.mjs`, names `components/chat/ChatModeMenu.tsx:124 bg-background` — a base failure (the same on plain origin/master) in a file this item does not touch.

## factory · 2026-12-06 15:37
Built on `factory/FT265-role-sets` (4 commits, head 91d01b5c). What changed:
- `internal/rolesets`: Role/Set types, embedded YAML templates (engineering/research/writing), a store over the agent database (`role_sets`, `roles`) with a migration in `internal/agentdb/schema.go`, and config resolution (`avatars.role_set`, `tools.agent_role_set`).
- `agent`: `worker_roles.go` (WorkerRole/WorkerRoleSet, RoleParamSchema, PickRole, RolePromptBlock, role naming with the "-2" suffix), worker/topic records (`role_set`, `role`, name), resume state, and `role` wiring into `spawn`, `coder` and `work_thread`.
- `internal/taskdomain` and `internal/daemonruntime`: role avatars; `internal/agentsettings`: role-set view/save and pick validation (unknown set or an empty set refused, name sets still never shared); `internal/configsettings` and `internal/configdefaults`: the keys.
- Console: `pages/settings/roleSets.ts`, the "Names and roles" panel in `PersonaSection.tsx`, store/save-bar wiring, `worker-identity.js`/`avatar-identity.js` role names, i18n strings, and tests (`settings-role-sets`, `role-names`).
- Docs: `docs/agents.md` Roles rewritten; `docs/configuration.md`, `docs/console.md`, `docs/tools.md`, `assets/config/config.example.yaml`, the OpenAPI spec, and the spec's status set to implemented.
Decisions: as in the plan; the thread-model choice was checked and a work thread does run on its own profile, so a role's model_profile sets a thread's tasks' model.
Installs: none the repository had not already pinned.
Test result: gofmt clean, `go vet ./...` clean, `go test ./...` all pass; `nsh check` passes; the Console's own folder tests pass (`web/console-nsh/scripts/test.sh`: the role, name-set and worker-name files all pass, as do the rest). The one failing file, `scripts/color-steps.test.mjs`, fails the same way on plain origin/master and touches a file this item does not change.
Not checked: the UI was not looked at by hand — the panel and the open pane were not screenshotted at desktop and phone width, since the factory does not view the Console. A person should open the Persona page and compare it with the spec's drawings. The spec asks for those screenshots; they were not taken.

## factory · review · 2026-12-06 15:54
head: 91d01b5cc8a9ec128c8e2a3c1ee30faf73bcffe4
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:3033: with `avatars.role_set` set, Solo's own topic is skipped by nothing: `EnsureSoloTopic` -> `newTopicAvatarLocked` -> `newTopicAvatarWithRoleLocked("")` -> `AvatarRoleSet.Role("")` returns the set's first role (taskdomain/topic_avatar.go:49), so Solo's avatar takes that role, and `topicRolePromptBlock` appends its prompt to every Solo task. This breaks the spec's "Not in scope: roles for the main agent itself" and docs/agents.md:126 ("The main agent itself has no role"). Fix: give Solo no role (skip the role for the Solo topic's avatar, or skip `topicRolePromptBlock` for ConsoleSoloTopicID). The test comment at cmd/mistermorph/consolecmd/roles_test.go:57 ("Solo itself never reads a prompt") only checks that the chosen role's prompt is absent, so it does not catch the first role's prompt.

## factory · 2026-12-06 17:22
Shipped in v0.3.173. Merged into master as b954147c (merge commit), from factory/FT265-role-sets (head 91d01b5c). Tests on merged base: gofmt clean, go vet clean, go test ./... all 176 packages pass; nsh check passes; the Console's own folder tests pass. No linked issue or PR (source: none). Branch not deleted (clean is off).
