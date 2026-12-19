# Let `work_thread` start a thread on a model profile the agent names

## lyric · 2026-12-19 20:50
A Solo run can start a work thread with `work_thread` (`internal/ownertools/threads.go`), but it cannot say which model the thread runs on. The tool takes `title`, `task`, `workspace`, `topic_id`, `role` and `coder`, and refuses any other parameter. A thread's model is today decided only indirectly: by its role's `model_profile` when the avatars are on a role set (`threadRoleModelProfile` in `cmd/mistermorph/consolecmd/roles.go`), or by the coding CLI when `coder` is set. With the avatars on a name set, every thread runs on the default main-loop model. `spawn` already lets the agent name a profile for a sub-agent (`model_profile`, with `list_model_profiles` to see them); give `work_thread` the same, so a Solo on a large model can hand long, simple work to a thread on a cheaper one, or the other way round.

This is not built yet. Read the code first; where this item gives a default, it is a default chosen from reading the source, not a description of existing behavior. If the code makes a default wrong or unsafe, stop and ask with the evidence instead of guessing.

### Expected behavior
- **The parameter.** `work_thread` takes an optional `model_profile`: the name of one of `llm.profiles`, as `spawn`'s `model_profile` is. Left out, a thread runs on what it runs on today. There is no `model` parameter: a call that gives one is refused as `spawn` refuses it, pointing at `model_profile`.
- **Knowing the names.** A Solo run that has `work_thread` can also call `list_model_profiles`, and that tool's description and the `[[ Subtasks ]]` prompt block (`agent/model_profiles_tool.go`) name `work_thread`'s `model_profile` beside `spawn`'s. If a Solo run does not have `list_model_profiles` today, give it one; do not write the profile names into `work_thread`'s schema.
- **A profile that cannot be used fails the call.** A name the config does not have, or a profile that cannot do text, fails the call before anything is created: no topic, no task, no thread card. The error lists the profile names that can be used. This differs on purpose from a role's unavailable `model_profile`, which falls back with a warning: a role is stored configuration that can go stale, while this is a choice made in the call.
- **It belongs to the thread.** The profile is stored with the thread's topic, and every later task in that topic that names no profile of its own runs on it: a follow-up the owner sends from the Console, and more work given with `topic_id`. It survives a restart of the runtime.
- **Order of precedence** for a task in a work thread, first that applies: the task's own profile (the composer's choice); the thread's assigned profile; its role's `model_profile`; the default route. Topics that are not work threads are unchanged.
- **With `role`.** Both may be given. The role still gives the thread its prompt and name; the assigned profile replaces only the role's `model_profile`.
- **With `coder`.** `model_profile` together with `coder` is refused: the CLI runs its own model.
- **With `topic_id` (default).** An existing thread keeps the profile it has. A call that continues a thread and gives a `model_profile` different from the thread's is refused with an error that names the thread's profile (as a `coder` that does not match is refused by `checkThreadTopic`); the same name, or none, is accepted. A thread that had no assigned profile cannot be given one this way.
- **A stored profile that later goes away.** When the config no longer has a thread's assigned profile, or it can no longer do text, the thread's tasks run on what they would have run on without it (the role's profile, else the default), and a warning is logged, as `threadRoleModelProfile` does for a role's.
- **What the owner sees.** The call's result names the profile the thread runs on. The thread's card in Solo shows it, in the way the card already shows such facts about a thread (its helper's name, its coder); add no new kind of element to the card for it. If the card has no fitting place, stop and ask with a screenshot instead of inventing one.
- **Approvals, guard, incognito and usage** work as for any task on a named profile: the admitted route is resolved from the assigned profile (`resolveConsoleAdmittedRoute`), and usage is recorded against the model that ran.
- **Out of scope:** changing a thread's profile after it started; a config key that limits which profiles threads may use; `spawn` and `coder`; heartbeat, job and webhook topics.

### Descriptions and docs
- `work_thread`'s description and schema say what `model_profile` is for (a different model for the whole thread, cheaper or stronger than Solo's), that it holds for the thread's later tasks, that it cannot be combined with `coder`, and that a continued thread keeps its own.
- `docs/agents.md`: the roles table's row for a Solo work thread, and the text around it, give the precedence above. `docs/tools.md` (or wherever `work_thread` is described): the new parameter. English only.

### Acceptance checks
- Table-driven tests of `work_thread`: a valid profile reaches the `ThreadRequest`; an unknown profile and one without the text ability fail with the usable names and start nothing; `model` is refused; `model_profile` with `coder` is refused; `topic_id` with the thread's own profile or none is accepted and with another is refused.
- Tests of the Console runtime: a new thread's first task and a later task with no profile both run on the assigned profile; a task that names its own profile runs on that one; the assigned profile wins over the role's `model_profile`, and the role's prompt is still used; a thread without one behaves as before; the assigned profile is still there after the store is reopened; a profile removed from the config falls back and warns.
- A test that a Solo run with `work_thread` is offered `list_model_profiles`.
- The thread card: a test of what it shows where such tests exist, the Console's checks and tests as the repository's rules say, and a screenshot of a card with a profile in the build note.
- The repository's configured tests pass.
