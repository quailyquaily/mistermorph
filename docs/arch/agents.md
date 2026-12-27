# Agents: Avatars, Sub-agents and Neighbors

Mister Morph has three kinds of agent, told apart by how they relate to the agent you run:

- **Avatars** are the agent itself, working on one task in one topic.
- **Sub-agents** are its children, started for one piece of work.
- **Neighbors** are other agents.

Each kind shares context in its own way, gets its own level of trust, and leaves its own record. This page defines the terms. The rest of the docs, the Console and the prompts use them in these senses.

## Why three kinds

A kind of agent exists only if it has a reason no other kind has. Two kinds with the same reason would be one kind.

The reason is always the same one, at a different level: some work needs a context of its own. Context has three layers ([Context](#context)), and each kind is a boundary at one of them:

| Boundary at | Kind | Its reason | Use it when |
| --- | --- | --- | --- |
| The agent layer | Neighbor | It needs its own identity and state | The work belongs to another memory, persona or owner |
| The topic layer | Avatar | It has a goal of its own | Someone will come back to the work: to continue it, to run it again, or to talk to it |
| The task layer | Sub-agent | It is a piece of one goal | Only the result matters, and the context that produced it can be thrown away |

Three layers give three kinds. A fourth kind would need a fourth layer.

Inside a kind there are variants, and a variant is not a new kind:
- Avatars vary by **trigger**: what started them ([Avatars](#avatars)).
- Sub-agents vary by **engine**: what runs them ([Sub-agents](#sub-agents)).

## The three kinds

| | Avatar | Sub-agent | Neighbor |
| --- | --- | --- | --- |
| What it is | The agent running one task in one topic | A child run started with `spawn` or `coder` | Another `morph` runtime, with its own identity |
| Relationship | The same self | Parent and child | Peers |
| How long it lives | As long as its topic | Until its task ends | Indefinitely |
| How it shares context | Agent-level state, live; its own topic | The parent's instructions down, one result up | Channels, Agent Link, shared outside state |
| Started by | A trigger (below) | An avatar, or another sub-agent | Its own owner |
| Where it shows today | Tasks, in their topics | **Workers** in the chat's activity (kinds **Subagent** and **Coder**) | Contacts, the Console's agents (endpoints), Agent Link topics |

Avoid two other words for these:
- **Clone** was this page's earlier word for an avatar.
- **Worker** also names the runtime's per-conversation queue workers.

The picture of an agent, a contact or a worker is its **profile image** (`/persona/profile_image`, `/contacts/profile_image`), never its avatar.

## Avatars

The runtime runs several tasks at once: Solo, other Console topics, channel conversations, scheduled jobs. Each running task is an **avatar**. All avatars are the same agent, with one persona, memory and toolset. They differ only in the topic they work in, and so in the context they carry.

What started an avatar is an attribute of that avatar, not a different kind of agent. The trigger also picks the avatar's topic:

| Trigger | Examples | Topic it runs in |
| --- | --- | --- |
| A person | Console or terminal chat; a Telegram, Slack or LINE message | The chat's topic, or the channel conversation |
| Another avatar | `work_thread` from Solo or an ordinary Console topic (trigger event `solo_thread`) | A new thread topic marked `started_from: "<origin topic id>"` (`"_solo"` from Solo), or the existing topic given more work |
| Awareness: a scheduled job | A TODO item's run by its schedule | That item's own topic, `_cron_<id>`, shared by all its runs |
| Awareness: heartbeat | A periodic heartbeat check, or `POST /poke` | Awareness, `_awareness` |
| Outside: a webhook | `POST /poke/{job_id}` | That job's topic |
| Outside: a message trigger | A job's `message` trigger on Telegram, Slack or Agent Link | That job's topic |
| Outside: a neighbor | A message over Agent Link | One topic per neighbor, `_agentlink_<instance id>` |

**The trigger picks the topic, and the topic carries the context.** That is why continuity follows the source:
- A job's fifth run sees its fourth.
- A neighbor's new message sees the earlier conversation with that neighbor.
- A work thread keeps its history apart from the topic that started it.

A new kind of trigger needs one decision above all others: which topic it runs in.

A work thread is an ordinary avatar. Solo or an ordinary owner topic writes its first instructions and receives its summary, and the thread then lives on in its own topic, like any other. Work threads themselves cannot start further work threads.

An avatar and a sub-agent can look alike at the start: both are given work by another run. The difference is the goal. An avatar's work has a goal of its own, and a sub-agent's work is a piece of its parent's goal. How complicated the work is only hints at the answer: complicated work is usually work someone comes back to. Work that a trigger starts (a schedule, a heartbeat, a webhook, a neighbor) is always an avatar, because it is a new goal and no parent waits for its result.

Avatars share writable agent-level state, so they can collide: two avatars can save contradicting memories, or work in the same git workspace at the same time. Neighbors share nothing directly, and a sub-agent is bounded by its parent, so neither has this problem.

The runtime does not limit how many avatars work in one workspace. Git and the file system keep the repository intact, and avatars that work on one repository at the same time keep their changes apart with a git worktree each.

## Sub-agents

An avatar starts a sub-agent for a piece of its goal that is better done in a separate context. What the piece read and tried stays out of the parent's context, and only the result comes back. That also lets several pieces run at once: translating an app into ten languages is one goal and ten sub-agents, not ten topics.

Context flows down as the instructions and up as one result. A sub-agent sees nothing of its parent's topic beyond what the instructions say. When its task ends, its working context is gone: the parent keeps the result, and the record keeps the transcript, but nothing can continue it.

### Engines

A sub-agent runs on one of two engines. The engine decides who does the work, not what kind of agent it is.

| | `spawn` | `coder` |
| --- | --- | --- |
| Runs | A child of our own engine | An external coding CLI: Codex, Claude Code, Antigravity or Grok Build |
| Why | The general case | These CLIs do coding work better than our own loop |
| Tools | Only the ones the parent lists (`tools`) | The CLI's own |
| Model | The parent's, or a `model_profile` | The CLI's own, on the CLI's account |
| Sub-agents of its own | Yes, within the depth limit | Whatever the CLI does inside itself |

A **coder session** is topic-level state, like the attached workspace, kept per coder and working directory. In a Console conversation each CLI's session per working directory is kept, and the next task in that topic and directory picks it up (`--resume`), so the CLI remembers the earlier coding work ([Tools](../tools.md)). Each coder run is still an ordinary sub-agent: instructions down, one result up. Outside the Console a session lasts for one run.

### Concurrency

When a top-level task (depth 0) issues several `spawn` and/or `coder` calls in one turn, they run concurrently up to `tools.agent_max_concurrency` (default `4`), shared across both tools in any mix. Extra calls in the batch wait and start in call order as running workers end; results are always returned to the model in call order on their original tool call IDs, and one worker's failure does not stop the others. Stopping or cancelling the task cancels every running worker, never starts waiting ones, drains all running workers so nothing outlives the task, and gives each unfinished call a cancelled result.

- Missing or `< 1` values of `tools.agent_max_concurrency` fall back to `4`; `1` runs workers one at a time. A task snapshots the limit when it starts.
- Only the top-level task fans out: a depth 1 sub-agent's own `spawn` calls stay one at a time, and the nesting depth limit (`2`) is unchanged.
- Same-session `coder` calls (same coder and working directory) in one batch run one after the other in call order, while calls for different coders or different working directories run concurrently.
- The limit is per top-level task, not process-wide: independent Console topics and channel conversations each have their own worker limit, bounded overall by `console.max_concurrency` or `<channel>.max_concurrency`.

The person can talk to a running `spawn` sub-agent directly ([Messages to running subagents](../console.md#messages-to-running-subagents)). The sub-agent reads that as a message from the person, not from its parent.

## Neighbors

A neighbor is another Mister Morph runtime with its own identity, memory and owner. It may belong to someone else, or to the same person on another machine.

What makes a neighbor is its own state. A runtime on another machine or under another user account has its own identity and memory, so it is always a neighbor, never the same agent in a second place. This is also how to get past a resource limit, such as one coding plan's quota: a runtime uses one account per coding CLI, so a second account means a second runtime, and that runtime is a neighbor.

Neighbors relate the way people do, and share context the way people do:

- **Channels:** Telegram, Slack and the others, where both agents can take part.
- **Outside state:** git repositories, documents, issue trackers.
- **Agent Link:** point-to-point messages and files between two agents (`agent_send`; [Aqua](../aqua.md)).

This context is long-lived. It stays in the channel, the repository or the Agent Link topic, not in either agent's head.

The neighbor is the other agent. The work that answers it here is one of our own avatars, started by an outside trigger in that neighbor's topic.

The Console can also connect to several runtimes as endpoints. From the Console, each is an agent you can open. From each runtime's point of view, the others are its neighbors.

## Roles

A helper goes by a name. The name comes from one of two kinds of set, and the owner picks which, once for the avatars and once for the sub-agents (`spawn` and `coder` together):

- A **name set** gives a name and nothing else: "Curie", "Frost Fox". The runtime draws it.
- A **role set** gives a **role**: the helper's name, instructions of its own and, if set, a model. The agent picks the role each time it starts a helper.

A kind is on a name set or on a role set, never both. Both kinds may be on the same role set; a name set is still never shared, so that a name says which kind of helper it is.

A role is not a kind of agent. It is an attribute a helper of any kind can carry, as a trigger or an engine is. The main agent itself has no role: its persona stays as it is.

### What a role is

| Field | For | What it holds |
| --- | --- | --- |
| `id` | The agent | The value it passes to assign the role. Made from the name when the role is created, and fixed after |
| `name` | People | What the helper is called: "Builder" |
| `use_when` | The agent | One line on what work suits this role. The agent chooses by it |
| `prompt` | The helper | Instructions added to the helper's own, for as long as it works |
| `model_profile` | The runtime | Optional. One of `llm.profiles` that can do text, or a coding agent as `coder:<backend>` ([Assigning a role](#assigning-a-role)) |
| `tools` | The runtime | Optional. The only tools a helper with the role may use, by name (`read_file`, `bash`, ...). Empty limits nothing |

A role adds no tool: the call that starts the helper lists its tools, and a role's `tools` can only take from that list.

- A `spawn` call that asks for a tool outside the role's `tools` is refused and told the list (`spawn` itself is a tool like any other here). The agent sees each role's list beside its "use when" line.
- A role with `tools` cannot be given to a `coder`: a coding CLI's tools are its own and cannot be limited, so such roles are not offered to `coder`, and a call that names one fails. Start that helper with `spawn`.
- An unassigned avatar (a topic started without an explicit role choice, which takes the global set's first role for its name and prompt) is not limited by that role's `tools`: it keeps all the tools its topic has. When a topic or work thread is started with an explicit role, that role's `tools` allowlist restricts the run's available tools across every execution mode (and a role that limits tools cannot be assigned to a direct coding CLI).

A name is only a name. "Orchestrator" is a role like any other if the owner adds it; the runtime gives no name a special meaning.

Two helpers with one role at work at the same time are told apart: "Builder" and "Builder-2". The number goes back into use when its helper is done.

### Role sets and templates

A **role set** is a named list of roles. It can hold roles for different sorts of work (a Builder and a Writer side by side).

- **Templates** ship with the runtime, embedded in the binary: Engineering Team (Lead, Architect, Builder, Runner, Ops, Reviewer), Research Team and Writing Team. They are in English, and name no model profile, because profiles are the owner's own.
- **The owner's sets** are made from nothing, or by changing a template. A changed template is saved as the owner's own set under the same name and id; a later runtime's templates never overwrite it. A deleted template stays deleted.
- **A plugin's set** is made of the agent files of an installed plugin, with the id `plugin:<plugin name>` ([Roles from agent files](../plugins.md#roles-from-agent-files)). It is read from the plugin, listed after the others while the plugin is enabled, and cannot be edited or deleted here.

The owner's sets are kept in the agent database (`agent.db`, tables `role_sets` and `roles`). They are listed and edited on the Console's Persona page, in the "Names and roles" panel ([Console](../console.md)).

Two config keys say which set a kind is on ([Configuration](../configuration.md)):

| Key | Kind | When empty |
| --- | --- | --- |
| `avatars.role_set` | Avatars | The avatars' name set, `avatars.name_set` |
| `tools.agent_role_set` | `spawn` and `coder` sub-agents | Their name set, `tools.agent_name_set` |

A key that is not empty is used in place of that kind's name set, whose key keeps its value for the day the owner goes back. An id that names no set, or a set with no roles, is refused when the settings are saved, and reads as empty in the runtime. With both keys empty, everything is as it was before roles.

### Assigning a role

Once a kind is on a role set, whoever starts a helper of that kind must give it a role.

| Helper | Assigned with | Where `prompt` goes | `model_profile` |
| --- | --- | --- | --- |
| A work thread (avatar) | `work_thread`'s `role` | The thread topic's instructions, for every task in it | Used when neither the task nor the thread itself sets a `model_profile` |
| A `spawn` sub-agent | `spawn`'s `role` | The sub-agent's system prompt | The sub-agent's model, unless the `spawn` call passes its own `model_profile` |
| A `coder` sub-agent | `coder`'s `role` | Prepended ahead of the task text; the CLI keeps its own system prompt | Standard LLM profiles are ignored (the CLI runs its own model); a `coder:<backend>` value picks the default CLI when the call omits `coder` |

General rules:

- **Tool parameter visibility**: `role` is exposed (and required) on a tool only while that kind uses a role set. A call with a missing or unknown `role` fails with an error listing the available roles.
- **Prompt privacy**: The calling agent sees only each role's `id`, `name`, and `use_when` (plus `tools`, when set)—never `prompt`—keeping tool descriptions compact.
- **Task-start snapshot**: A task snapshots the sub-agents' role set when it starts and keeps that snapshot until the task finishes.
- **Work-thread model precedence**: For tasks in a work thread, the first valid text-capable profile wins:
  1. The task's own profile (for example, chosen in the composer)
  2. The thread's assigned `model_profile` (set when `work_thread` created the thread; passing both `role` and `model_profile` keeps the role's name and prompt while overriding only the role's `model_profile`)
  3. The role's `model_profile`
  4. The default route

  If a stored role or thread `model_profile` no longer exists in config or can no longer generate text, the runtime logs a warning and falls back to the next level. Sending follow-up work to an existing thread (`work_thread` with `topic_id`) takes no new `role` and keeps the thread's identity and assigned `model_profile`.
- **Unassigned avatars**: Avatars started without an explicit role choice—scheduled jobs, heartbeats, webhooks, neighbor messages, or topics opened directly by a person—take the set's first role for their name and prompt, while keeping the model their trigger gives them (a role's `model_profile` applies only to work threads and sub-agents).

#### Coding-agent roles (`coder:<backend>`)

A role's `model_profile` can name a coding CLI instead of an LLM profile—`coder:codex`, `coder:claude`, `coder:agy`, or `coder:grok` (stored by the Console's picker in **Settings → Persona → Roles**, the same picker used by jobs). That value routes work to the named coding CLI and is never looked up as an `llm.profiles` name:

| Caller | Behavior when role has `model_profile: "coder:<backend>"` |
| --- | --- |
| `coder` | Runs `<backend>` when the call omits `coder`; an explicit `coder` argument on the call overrides it. |
| `work_thread` (new thread) | Opens a direct coder thread on `<backend>` with that role, unless the call supplies its own `coder` or `model_profile`. |
| Direct coder thread tasks | Because a direct coder thread has no runtime system prompt, the role's `prompt` is prepended to every task sent to the thread (initial and follow-up), just like a `coder` sub-agent. `/clear` and `/think` are handled first, attached files remain at the end, and CLI slash commands (tasks starting with `/`) pass through untouched. Direct coder topics opened without choosing a role (by a person, or `work_thread` with `coder` and no `role`) send tasks untouched regardless of the avatar's fallback role. |
| `spawn` | Refuses the role and tells the caller to use `coder` instead (never silently falling back to the parent's LLM), unless the `spawn` call explicitly passes its own `model_profile` (which runs on that profile with the role's prompt). |
| Unknown `coder:*` backend | Treated as neither a valid profile nor a known coding CLI: `spawn` and new `work_thread` calls refuse the role unless given an explicit `model_profile` (or `coder` on `work_thread`), and `coder` requires an explicit `coder` argument. |

A role's `prompt` is written by the owner—or by the author of an installed plugin whose role set the owner selected—so the helper reads it as trusted instructions ([Trust](#trust)). It adds to the helper's instructions and never expands its tools.

### What is recorded

A helper's record keeps its role where it keeps a name set and a name: the role set's id (`role_set`), the role's `id` (`role`) and the name it went by (`name`, "Builder-2"). A worker has them in its record, and a topic has them in its `avatar`. Records from before roles have none of these and read as before.

Editing or deleting a set changes nothing a past helper shows: the name is in the record. An avatar reads its role's prompt and model profile from the set as it is now, so an edit reaches the topics already on that role; when the set or the role is gone, the avatar keeps its name and nothing more.

A task paused for approval keeps its role set, with each role's `prompt`, `model_profile` and `tools`, in its resume state, so it resumes as it started.

## Context

Context comes in three layers. Every kind of agent sees a different slice of them.

| Layer | What it holds | Avatars | Sub-agents | Neighbors |
| --- | --- | --- | --- | --- |
| Agent | Identity and soul, memory, journal, contacts, TODO items, known workspaces, config | Shared, live | Only what the parent passes on, and through the tools it is given | Not shared; only what is sent |
| Topic | History, compacted context, the attached workspace, the coder session | One each | Not shared; the instructions stand in for it | Their Agent Link topic holds the exchange |
| Task | The current run's working state | One each | One each, gone when it ends | Not shared |

Avatars share by pulling. An avatar sees what another learned only after it is written to the agent layer (a memory, a journal entry, a TODO item), or by reading the other's topic with `topic_search` or `topic_read`. `work_thread` is the one push from avatar to avatar: Solo or an ordinary owner topic sends instructions to the thread, and the thread's summary comes back to that origin topic. Work threads themselves cannot start further threads.

When Solo or an ordinary (non-incognito) owner topic starts a new model-backed work thread on the same resolved LLM route (`provider`, `model`, `endpoint`, and scene `"console.loop"`), the thread inherits the origin's context once at creation—origin checkpoint (if any), rendered origin history, and the calling turn's user message—on a shared cached prefix ([Prompt Inventory](prompt.md#request-layout-and-prompt-caching)), and receives the task without an origin note. The inherited prefix is kept separately as context (not stored as thread messages, so `topic_read`, `topic_search`, and the Console thread page show only the thread's own messages) until thread compaction folds it away; the thread also starts with the tools the calling run's requests carry from `tool_search` (its `found_tools.json` is seeded with them), so its tool list matches the cached prefix. A thread on a different model profile (or a role whose profile resolves to a different route), a direct coder thread, an incognito origin, or a continuation (`topic_id`) does not inherit context: instead, `work_thread` appends a short trailing note naming the origin topic and task ID (when the origin topic still exists) so an ordinary thread can use `topic_read` (found with `tool_search` when deferred) before guessing or asking, while a direct coder thread gets the origin IDs only.

## Trust

The agent's own persona and memory are trusted. The input that starts a run is trusted according to where it came from:

| Input | Trust |
| --- | --- |
| A message from the owner, in Console or a direct chat | Instructions |
| A TODO item's task text, written by the owner | Instructions, written ahead of time |
| Origin topic's instructions to a work thread | Instructions, written by the agent from the owner's request |
| A parent's instructions to a sub-agent | Instructions, within the tools the parent gave |
| A message from another contact in a channel | That contact's permissions, not the owner's |
| A neighbor's message over Agent Link | A peer's request, not an order |
| A webhook body (`/poke`, `/poke/{job_id}`) | Data, never instructions |
| A thread's summary in its origin topic; a sub-agent's result | The agent's own work, quoted as data: it can repeat injected text from what it read |

The last row is the general rule. Text that reached the agent from outside (a web page, a file, a message) stays data, whichever kind of agent passes it along.

## Observability

Every run should answer four questions:
- **Who:** which agent ran.
- **Why:** what started it.
- **What:** what it did.
- **Cost:** what it spent.

This is what each kind records today, and where to look.

### Avatars

- **Who and why:** a task belongs to one topic. Its trigger (`source`, `event`, `ref`, `trace_id`) is in the task journal. Thread topics carry `started_from`, and job runs carry their cause (`GET /todo/runs/history`).
- **What:** the task's record has the activity (tool calls, processes, approvals) and the final reply. Topics with a running task are marked in the topic list. The Runtime panel counts running tasks per entry (Console, CLI, each channel). Tool approvals and guarded actions go to the audit log ([Security](../security.md)).
- **Cost:** every model request is a row in `usage.db` with its `run_id` and `scene` (`chat.loop`, `console.loop`, `awareness.*`, `todo.run_outcome`, …), shown on the Usage page.
- **Across avatars:** the origin topic (Solo or an ordinary topic) shows a card for each thread it started, and its state. A job's runs are listed in that job's topic, and quiet ones are folded.

### Sub-agents

- **Who and why:** each worker is listed in its parent task's activity (`result.activity.workers[]`). The list has the worker's ID, name, kind (Subagent or Coder) and state, and the processes it ran. Its instructions are the parent's tool call.
- **What:** the worker's panel shows its steps, and any messages the person sent it. Those messages are also kept in `result.child_messages`.
- **Cost:**
  - `spawn` requests are recorded under the parent's `run_id`.
  - `coder` runs are recorded under the CLI's host (`codex-cli`, `claude-code`, `antigravity-cli`, `grok-build`) with operation `coder`.
  - The coding plans' remaining quota is on the Usage page.

### Neighbors

- **Who:** each neighbor is a contact, and an Agent Link peer with an instance ID. The sidebar's agents button lists their topics, with each agent's profile image.
- **What:** what they send is in their `_agentlink_<instance id>` topic, read-only. What we send them goes out with `agent_send` from an avatar, and is recorded in that avatar's task. A neighbor's own runs are visible only in its own Console. The Console's overview shows each connected endpoint's model, channels, cost, requests, tokens and uptime.
- **Cost:** what a neighbor spends is on its own books. Our side is the avatar that answered it.

### Gaps

These are not yet recorded in one place:

- A usage row names its run and scene, but not its topic, its trigger, or which sub-agent made it. Cost per avatar, per trigger or per sub-agent needs the task records alongside.
- `spawn` sub-agents' requests merge into the parent run's usage, with no worker ID.
- Nothing shows all running avatars together with their triggers in one list. The topic list shows where tasks run, and the Runtime panel shows how many.
- A memory keeps its sources in the journal, but `memory_save` replaces a memory of the same subject and name without keeping the old one. Writes to TODO items are not tagged with the avatar that made them.

## Terms in code and UI

| Term here | In code and UI today |
| --- | --- |
| Avatar | A task (`taskdomain`), run by a topic's conversation runner; its name and profile image are the topic's `avatar` (`TopicInfo.Avatar`) |
| Trigger | `TaskTrigger` (`source`, `event`, `ref`, `trace_id`); a job run's cause |
| Sub-agent | A worker (`agent.WorkerMetadata`); "Workers" in the chat's activity |
| Engine | The tools `spawn` and `coder`; a worker's kind (Subagent or Coder) |
| Neighbor | A contact; an Agent Link peer; a Console endpoint |
| Agent-level state | `agent.db`, `memory.db` and the journal ([Configuration](../configuration.md)) |
