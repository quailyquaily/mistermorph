# Sprint

An adversarial build harness for long tasks: **Planner → Sprint Contract → Generator ⇄ blind Evaluator**.

A model that grades its own work is generous with it. Sprint separates the two: one conversation builds, and another, started fresh for every round and told nothing of how the work was done, runs the real build, tests and program and grades each acceptance criterion from 0 to 100. A sprint passes only when every criterion reaches its threshold; otherwise the Generator gets the failed criteria with the Evaluator's evidence and tries again, up to a limit of rounds and of money.

It runs entirely as a plugin: role prompts (`agents/`), a background service and tools in embedded JavaScript (`service.js`, `tools.js`, `lib/sprint.js`), and a Console page (`canvas/`). Nothing in the agent's engine is changed.

```bash
morph plugins install ./plugins/sprint
```

Then ask the agent, in the Console, in a project's workspace:

> Use $plugin_sprint to build a CLI that converts CSV to JSON, with tests. It must handle quoted fields.

## What happens

| Phase | Who | What |
| --- | --- | --- |
| **Planning** | Planner (`plugin:sprint/planner`, read-only; `plugin:sprint/planner-cli` in a coding CLI) | Reads the workspace, writes the specification, and splits the goal into at most 12 sprints, each with up to 16 criteria `{ id, description, threshold, weight, source }`. |
| **Contract** | the harness | Locks the sprint's criteria (`contract_status: "agreed"`). With **Confirm each contract** on, the mission waits (`waiting_user`) until you confirm on the page or with `sprint_resume`. |
| **Generating** | Generator (`plugin:sprint/generator`) | Builds and tests in a fresh Git worktree of the mission's workspace (its first conversation is given the worktree, and told to build there and not in the original), or in the workspace itself when no worktree is asked for. From round 2 on it gets the failed criteria of the round before, with their scores and evidence. |
| **Evaluating** | Evaluator (`plugin:sprint/evaluator`, cannot write files; `plugin:sprint/evaluator-cli` in a coding CLI) | A new conversation every round, given the specification, the contract and the workspace, and nothing the Generator said. Runs real commands and records `grades[] { criterion_id, score, passed, evidence }`, `overall_passed` and `feedback_summary`. |

Generating and evaluating repeat for a sprint for at most **Rounds per sprint** (default 5). Then the next sprint's contract is locked, and so on until every sprint has passed (`done`) or one runs out of rounds (`failed`; `sprint_resume` with a higher `max_iterations` goes on).

Rules the harness keeps, whatever the models say:

- **Thresholds decide, not verdicts.** A criterion passes when its score is at or over its threshold (70 unless set). A criterion the Evaluator did not grade scores 0. `overall_passed` is recomputed: true only when every criterion passes. The weighted score is shown for reading and decides nothing.
- **Your criteria stand.** Criteria you pass to `sprint_start` (`criteria`, or inside `sprints`) are kept as you wrote them, marked `source: "user"`. A plan cannot lower their threshold or drop them (a dropped one is put back), and a criterion that only claims to be yours is marked `planner`.
- **Only the round's Evaluator grades.** Before an Evaluator is started, whatever evaluation sits in that round's slot is deleted. An evaluation is accepted only from the conversation that was started to grade that sprint and that round: not from the Generator, not from an earlier round's Evaluator, not from your own conversation.
- **Passed needs proof.** Every sweep, and on `sprint_resume`, a sprint marked passed must have a stored evaluation with `overall_passed: true` whose grades cover every criterion at or over its threshold. Otherwise it is put back to pending and built again; a mission that had been called done is paused first (`reason: "evidence"`), so that nothing is spent before you have seen it.
- **The budget is a ceiling.** The cost of a mission is the sum of `usage.cost_usd` over every conversation it started. Once that reaches **Budget (USD)** the mission is paused (`reason: "budget"`) and nothing new is started; the turn that is running finishes. Resume with a higher `budget_usd`.
- **Never wedged, never spinning.** A Planner that produces no readable plan falls back to the sprints you proposed, else to one sprint made from the goal; what went wrong is shown. A conversation that cannot be started is tried again after 5, 10, 20 and 40 seconds, then the mission pauses. An Evaluator that ends without an evaluation is replaced once, then the mission pauses. At most one conversation of a mission is in flight.

## Tools

On demand (`$plugin_sprint`):

| Tool | For |
| --- | --- |
| `sprint_start` | A new mission: `goal`, and optionally `title`, `workspace_dir` (default: the conversation's workspace), `criteria`, `sprints`, `worktree` (`inherit` \| `new`), `max_iterations`, `budget_usd`, `confirm_contract`, and `<role>_coder` / `<role>_model_profile` for `planner`, `generator`, `evaluator`. Returns at once with the mission id. |
| `sprint_status` | The mission (the one named, else the caller's, else the newest): phase, sprint, round, every criterion's scores and evidence, cost, conversations. With no mission: `{ "missions": [], "note": … }`. |
| `sprint_pause` | Nothing new is started. `stop: true` also stops the running conversation. |
| `sprint_resume` | Resumes, confirms a contract that waits, and takes a new `budget_usd` or `max_iterations`, or a new `<role>_coder` / `<role>_model_profile` for the conversations still to come. |
| `sprint_write_artifact` | For the mission's own conversations: `kind: "spec"` and `"sprints"` from the Planner, `kind: "evaluation"` (with `sprint` and `iteration`) from the round's Evaluator. JSON is given as text; code fences, trailing commas, comments, unquoted keys and a cut-off ending are repaired. |

**Who may call.** Starting, reading, pausing and resuming missions is the owner's: a call made for the owner, or one with no audience (a scheduled job, the Console's own run). In a contact's conversation or a group conversation these tools refuse, and say nothing about missions. `sprint_write_artifact` is also accepted from a mission's own Planner or Evaluator conversation, told by the session of the call, whatever its audience.

## Settings

| Setting | Default | |
| --- | --- | --- |
| `generator_coder`, `evaluator_coder`, `planner_coder` | empty | Run the role in an external coding CLI (`codex`, `claude`, …) instead of the agent's engine. |
| `generator_model_profile`, `evaluator_model_profile`, `planner_model_profile` | empty | LLM profile for the role on the agent's engine (ignored when the role's coder is set). |
| `max_iterations` | `5` | Rounds per sprint. |
| `budget_usd` | `0` | Ceiling in USD; `0` is no limit. |
| `confirm_contract` | off | Wait for your confirmation of each sprint's criteria. |
| `worktree_new` | on | Build in a fresh Git worktree of the workspace. In a folder that is no Git repository the Generator builds in the workspace itself, and the page says so. That is the only fallback: when the workspace is a Git repository and its worktree cannot be made, the start is tried again and the mission then pauses with the error, and nothing is built in the original. |

Give the Generator and the Evaluator **different** backends or models, so that they do not share blind spots.

On the agent's engine, the Planner and the Evaluator are tool-limited roles (`agents/planner.md`, `agents/evaluator.md`): they can read and run commands, have no tool that writes a file, and record their work with `sprint_write_artifact`. A coding CLI runs its own tools, which the runtime cannot limit, and so it refuses a tool-limited role for one. With `planner_coder` or `evaluator_coder` set, that role therefore runs as its `-cli` variant (`agents/planner-cli.md`, `agents/evaluator-cli.md`): the same instructions with no tool list. For that variant "read only" and "fix nothing" are instructions to the CLI, not something the runtime enforces, and the CLI has no plugin tools: its plan or evaluation is read from the JSON at the end of its final reply. The Generator's role limits no tool and is the same on every backend.

## The page

**Sprint** in the Console's navigation, and as a tab beside a conversation: the phase timeline, a card for each sprint with its contract and a score matrix (criterion × round, score over threshold, a `user` or `planner` badge; press a score for the Evaluator's evidence), what the mission has spent against its budget, links that open the Planner's, each Generator's and each Evaluator's conversation, and Pause, Resume, Confirm contract and Forget.

## Where things are kept

Everything is in the plugin's Canvas state, `<MORPH_PLUGIN_DATA>/state.json` (`missions.<id>`: the specification, the sprints with their criteria and contract status, `evaluations.<round>` for each sprint, the conversations and their cost, a short activity log). An embedded JavaScript module has no file access, and the Canvas state is the one store that the service, the tools and the page all read and write, so there are no separate `spec.md`, `contract.json` or `evaluation-<n>.json` files: the specification, the contract and the failed evaluation are given to each conversation in its task, and written back with `sprint_write_artifact`. The state is kept under 1 MB: the oldest finished missions are dropped first (at most 20 missions are kept).

The background service is the only part that starts conversations (`host.topics`), and it needs the Console runtime (`morph console serve`, the desktop app): without it a mission stays where it is and the page shows why.

## Tests

- `plugins/sprint/tests/sprint_test.js`: the model's rules (lenient JSON, grading, the loop, stale evaluations, budget, evidence, who may call), run in the plugin's own JavaScript runtime by `go test ./internal/plugins -run Sprint`.
- `internal/plugins/sprint_test.go`: the manifest, and the service, the tools and the page's actions together on one state against a stand-in for the runtime's conversations.
