# Prompt Inventory

This document tracks where prompts are defined, how they are composed at runtime, how requests are laid out for prompt caching, and how `mister_morph_meta` is injected.

## Main System Prompt Composition

### 1. Base spec and rendering

- `DefaultPromptSpec()` constructs the base `PromptSpec`.
- `BuildSystemPrompt(...)` renders the final system prompt string.
- `PromptBlock` contains only `Content` (there is no `Title` field); write section headers directly inside block templates (for example, `[[ Telegram Policies ]]`).

### 2. Skill metadata

- `PromptSpecWithSkills(...)` discovers and loads skill frontmatter and populates `spec.Skills`.
- Skills render into the system prompt under `## Available Skills`.

### 3. Persona identity

- `ApplyPersonaIdentity(...)` reads the identity row from `<file_state_dir>/agent.db` on each run and populates `spec.Identity`:
  - Identity fields (`name`, `name_alts`, `creature`, `vibe`, `emoji`, and extra keys) render as the `[identity.yaml]` block.
  - The Markdown `soul` column of the same row renders as `[soul.md]` (omitted when empty).
  - Legacy `persona/identity.yaml` and `persona/soul.md` files are imported once (a soul with frontmatter `status: draft` imports as empty) and renamed to `*.imported`.
- The system prompt instructs the model to look up contacts via `contacts_list`.
- Heartbeat tasks are assembled from enabled `heartbeat_workflows` rows, rendered in order as `## <title>` followed by each workflow's instructions (when none are enabled, no heartbeat task runs).
- `persona/profile_image.webp` is a UI-only asset and is never injected into prompts.

### 4. Runtime prompt blocks

Runtime block appenders in `internal/promptprofile/`:

- `AppendPlanCreateGuidanceBlock(...)`
- `AppendTodoWorkflowBlock(...)`
- `AppendTelegramRuntimeBlocks(...)`
- `AppendSlackRuntimeBlocks(...)`
- `AppendLineRuntimeBlocks(...)`
- `AppendLarkRuntimeBlocks(...)`
- `AppendMixinRuntimeBlocks(...)`
- `AppendConsoleRuntimeBlocks(...)`
- Account and social channel blocks (`block_wechat.md`, `block_whatsapp.md` for the `whatsapp` plugin channel, `block_bluesky.md`, `block_social_post.md`)

These appenders run across the main task execution flows: awareness tasks (`internal/channelruntime/awareness`), `runTelegramTask(...)`, `runSlackTask(...)`, `taskruntime` (`runOneTask(...)`), and CLI `morph run` (`runcmd.New(...)`).

### 5. Tool search and Code Mode

- With `tools.tool_search.enabled`, the system prompt lists only visible tools and appends a `[[ Tool Search ]]` block; hidden MCP tools and deferred built-in tools (`plan_create`, `job_manage`, `agent_send`, `contacts_send`, `config_*`, `memory_search` / `memory_forget` / `journal_*`, Console owner & install tools, and channel `send_file` / `send_photo` / `send_voice` tools) stay out of initial schemas until discovered via `tool_search` (or explicitly `$`-referenced). Each LLM request's `Tools` slice carries the active visible set, expanding as `tool_search` discovers deferred tools.
- With `tools.codemode.enabled` (default `true`), the system prompt appends a `[[ Code Mode ]]` block describing the script API without repeating tool schemas. See [`codemode`](../tools.md#codemode).

## Group Trigger and Addressing

### Decision behavior

- `Decide(...)` (`internal/grouptrigger/`) is the shared group-trigger entry point.
- When `ExplicitMatched=true`, the message is accepted immediately without calling the addressing LLM.
- Otherwise, in `smart` and `talkative` modes, it evaluates the message via an addressing LLM call.

### Channel addressing hooks

- **Telegram**: `groupTriggerDecision(...)` -> `addressingDecisionViaLLM(...)` using templates rendered by `renderTelegramAddressingPrompts(...)`; lightweight reactions can call `message_react`.
- **Slack**: `decideSlackGroupTrigger(...)` -> `slackAddressingDecisionViaLLM(...)` (prompt assembled inline); lightweight reactions can call `message_react`.

### Lightweight rules in the main loop

When a `decision`-route pre-check has already chosen a text reply (`RunRequest.LightweightDecided`), `PromptSpec.LightweightDecided` is set on the run:

- The base system prompt omits the `reaction` / `is_lightweight` final fields and lightweight-acknowledgment rules.
- Channel blocks (`block_telegram.md`, `block_slack.md`, `block_lark.md`, `block_console.md`) omit their reaction-only rules.
- The output parser ignores any `is_lightweight` claim unless the run has already executed a reaction.

## Template Index

- Main system prompt templates: `agent/prompts/`
- Runtime block templates: `internal/promptprofile/prompts/`
- Telegram addressing templates: `internal/channelruntime/telegram/prompts/` (legacy `cmd/mistermorph/telegramcmd/prompts/*` paths are obsolete)

## Sub-Prompts (Independent `llm.Request` Calls)

LLM calls executed outside the main tool-using step loop:

- Plan generation: `Execute(...)` (`tools/builtin/plan_create.go`)
- Telegram addressing classification: `addressingDecisionViaLLM(...)`
- Slack addressing classification: `slackAddressingDecisionViaLLM(...)`
- Lightweight reply pre-check: `grouptrigger.DecideLightweight(...)` on the `decision` route, asking only "text or which emoji" for messages addressed to the agent, including `[identity.yaml]` without `[soul.md]` (runs only when the `decision` route uses a separate profile from the main loop)
- TODO reference resolution and semantic deletion matching: `ResolveAddContent(...)` / `job_manage`

## Request Layout and Prompt Caching

Below is a main-loop request in the order providers assemble the prompt. `tools` is a separate request field, placed ahead of the system prompt by providers so it sits at the start of the cached prefix. `[*]` marks explicit cache breakpoints added on a request copy (never mutated back into stored history) when `llm.cache_ttl` is enabled.

```text
   message, in prompt order                         role       changes when             cache scope
 +------------------------------------------------+
 | tools     tool definitions, by name            | (tools)    tool set changes         shared prefix:
 | system    final system prompt              [*] | system     persona, skills, blocks  reused across
 | - - - - - - - - - - - - - - - - - - - - - - -  |
 | checkpoint (if any)                            | user       a compaction             runs of one
 | (earlier conversation)  see note               | user       anthropic/bedrock only   conversation
 | history 1  {sent_at, sender, text}             | user       a compaction             (and inherited
 | history 2  {type: final, output}               | assistant                           work threads)
 | ...                                            |
 | history N  (last message before meta)      [*] | user|asst  a message arrives
 +------------------------------------------------+
 | {mister_morph_meta: {run_id, now_utc, ..}}     | user       every run                new every run
 | after-history notes (memories, job refs; in    | user       every run
 |   Console owner runs: workspace, artifact      |
 |   preview, file refs, Solo, avatar role)       |
 | current_message, or the raw task               | user       every run
 +------------------------------------------------+
 | assistant tool call(s)                         | assistant  each step                appended during
 | tool result(s)                                 | tool       each step                the run
 | steer notes / format-retry messages            | user       as needed
 +------------------------------------------------+
   -> the model produces the next assistant turn
```

- **At most two explicit markers**: one at the end of the system prompt, and one on the last text part before `mister_morph_meta` (the last history message, or the checkpoint if history is empty). Nothing from `mister_morph_meta` onward is marked because `run_id`, clock fields, and per-run notes change on every run. Tool definitions need no marker of their own because the system marker covers everything ahead of it.
- **After-history notes in Console owner runs**: per-topic and per-run blocks (`workspace`, Console artifact preview, task file references, the Solo prompt block with recent threads, and the topic avatar's role block) are sent as user-role messages immediately after `mister_morph_meta` (via `RunOptions.AfterHistoryNotes`, alongside `WithRunContext` notes such as memories and job references) rather than inside `system`. Because they sit after `mister_morph_meta`, compaction keeps them out of the summary and leaves them in place, and they are re-rendered on every run. What stays in `system` for Console owner runs—base instructions, persona, skills, static console policies (`AppendConsoleRuntimeBlocks`), and the uniform `## Other Topics and Workspaces` block—is identical across Solo, ordinary owner topics, and work threads, even across different workspaces or as Solo's recent-threads list changes. Channel runtimes keep their workspace block in `system` as before.
- **Work-thread prefix inheritance**: across Solo, ordinary owner topics, and work threads, `workspace_list`, `topic_search`, and `work_thread` (with one unified schema; refused at execution time inside a work thread) are directly visible while `workspace_use` and `topic_read` are deferred (`Deferred() == true`), so all three share the same initial visible tool set across turns even after Solo or an ordinary topic dispatches work threads. When Solo or an ordinary (non-incognito) owner topic starts a new model-backed work thread (`topic_id == ""`, not direct coder) whose resolved LLM route matches the calling run's (`provider`, `model`, `endpoint`, and scene `"console.loop"`), the thread captures the origin's checkpoint (if any), rendered origin history, and calling turn's user message as one more history record in `topics/<key>/work_thread_prefix.json` (seeding the thread's checkpoint store if the origin had one). When the calling run uses the shared base tool set, the thread's first request matches it byte-for-byte through the origin history marker. Because `tools` sit at the start of the prefix and `derivedPromptCacheKey` includes the actual tool list, the thread also starts with the calling run's found tools: its `found_tools.json` is seeded with what the calling run found or used through `tool_search` up to the step that called `work_thread`, ahead of what the origin's `found_tools.json` held when that run started (most recent first, at most `MaxFoundTools`), so the thread's first request carries the same tool list and derived cache key as the request that called `work_thread`, and its later turns keep them. A steer run runs on its task's prefix, so a thread it starts takes the origin's saved found tools and not what the steer run found itself. Remaining limitations: tools made visible for one run only (a `$mcp_<name>` reference, a triggered tool) that the run never called are not carried over, and a calling run whose found tools exceed `MaxFoundTools` hands over the most recent ones only; in those cases the thread still inherits the origin's history, but its tool list and derived cache key differ and the provider cache prefix is not shared. On later thread runs the prefix keeps prepending until thread compaction folds it into a new checkpoint (at which point the folded prefix messages stop prepending, and once compaction covers a thread-native boundary the prefix file is removed). If the thread's configured profile later changes after creation, the saved prefix still prepends as history until folded (correctness is unaffected, though the provider prefix cache will no longer hit). Note that `openai_codex` derives `prompt_cache_key` from per-conversation `SessionID`, so cross-topic prefix hits do not apply there.
- **Steer replies reuse the running task's prefix**: a message sent while a task runs is answered by a short *steer run* beside the task (`internal/channelruntime/taskruntime/steer_runner.go`, shared by the Console and every channel built on `taskruntime.Runtime`). Just before the task's first request is sent, the engine hands its cached prefix to the runtime (`RunOptions.OnPrefix` → `agent.RunPrefix`): the tool schemas of that first request, the system message, the checkpoint and the history up to the history marker, with the model, scene and session ID. It is the prefix that request really sends: a conversation that is compacted for the first request (before it, or because the provider refused it as too long and it is sent again) hands out the new checkpoint and the shortened history, not what the run was started with. The steer run starts from that prefix (`RunOptions.Prefix`, `Engine.RunSidecar`) on the task's own client, so its first request is byte-identical to the task's through the history marker and derives the same `prompt_cache_key`; it does not use a scene of its own. Everything else comes after `mister_morph_meta`, in this order: the steer engine's own `WithRunContext` notes—a `[[ Saved Memories ]]` block computed for the steered message (`MemoriesRunContext`; a prefix run has no `RunOptions.History`, so the engine passes `RunInput.History` from the prefix: its messages after the system message, without the checkpoint summary) and the task's job references, but not the reminder to save memories—then a copy of the task's own `RunRequest.AfterHistoryNotes` (in Console owner runs the workspace, artifact preview, file references, Solo block and avatar role block), then the steer notes: `[[ Main Task State ]]` (the task, its progress snapshot, how long it has run, earlier steer exchanges, and the open question when the message answers one) and `[[ Steer Reply ]]` (the steer role and the `[MAIN_TASK:CONTINUE]` / `[MAIN_TASK:APPLY]` header), then the steered message as the current message. The prefix is the one of the task's *first* request: a compaction or a `tool_search` find at a later step changes the task's later requests, not the steer runs'. Tool schemas are never trimmed for a steer run (that would change the prefix); what it may call is enforced by a default-deny `PreToolUse` hook instead, which checks a call before the plugins' hooks and again on the input they leave it (`agent.ToolHooks.Confine`) (see [Console → Composer, Steering, and Stopping](../console.md#composer-steering-and-stopping)). Before the task's first request, on a resumed run, and for a direct coder task, no prefix is bound and the reply is the plain one-call `runtime.steer_reply` request.

```text
   steer run request                                  same bytes as the task's first request?
 +------------------------------------------------+
 | tools, system [*], checkpoint, history ... [*] | yes: taken from the task's RunPrefix
 +------------------------------------------------+
 | {mister_morph_meta: {.., steer_reply: true}}   | no (after the marker)
 | [[ Saved Memories ]] for the steered message,  |
 |   job references                               |
 | the task's after-history notes (workspace, ..) |
 | [[ Main Task State ]]                          |
 | [[ Steer Reply ]]                              |
 | the steered message                            |
 +------------------------------------------------+
 | the steer run's own tool calls and results     | at most 5 steps, 45 s
 +------------------------------------------------+
```

- **History roles and shapes**: each history record is rendered independently with its own compaction boundary and is never rewritten, so arriving messages only append. Inbound records use `user` in `PromptMessageItem` JSON shape (`sent_at`, `sender`, `text`, ...); the agent's own outbound replies use `assistant` in response shape (`{"type": "final", "output": ...}`) so models do not mimic the inbound envelope on their next turn.
- **Append-only history**: the main loop's history is the whole conversation since its latest `/clear`, in every runtime (Console topics and work threads, `morph chat`, and the channels). A turn never leaves it because a newer one arrived, so `history 1` stays where it is from turn to turn and the cached prefix only grows. Older turns leave the prompt when compaction folds them into the checkpoint: at `context_compaction.trigger_ratio` of the usable input window, and at `context_compaction.max_trigger_tokens` input tokens at the latest (default `320000`, so a 1M-token model does not carry 800K tokens of conversation; `0` removes the cap). The check runs before a turn's first request too, on an estimate of its size, so a conversation of one-step turns compacts at the trigger as well. Each compaction aims at 60% of the limit the trigger is the ratio of (`240000` tokens with the defaults on a large window), which gives the context a sawtooth shape. Where the part that cannot be compacted (tools, system prompt, the checkpoint, the current message) is itself near or over the trigger, the input stays over it after a compaction; a run that already has a checkpoint then compacts again only once the turns and tool results added since it reach `4096` estimated tokens (an eighth of the trigger when that is less), instead of before every request. A conversation that outgrows a high ceiling anyway (compaction off, or group chatter the agent is never addressed in) loses its oldest part in chunks, never one message per turn: `600` turns in steps of `100` for Console and `morph chat` topics, `600` items in steps of `100` for channel conversations, whose in-memory history is also cut back to the message the checkpoint covers through once a compaction has happened. The short requests beside a run (the lightweight decision, group addressing, a steer's conversation) still read only the recent tail: the last `6` turns in the Console, the last `8` items (`16` in talkative groups) in channels.
- **Leading assistant turn**: without a checkpoint, a channel's history can begin with an `assistant` reply (after its oldest part was dropped at the ceiling, or when the agent spoke first). For `anthropic` and `bedrock` (which require a leading `user` turn), `providers/uniai` inserts a fixed `(earlier conversation)` user message ahead of it; other providers receive history unchanged.
- **Provider marker adaptation** (`providers/uniai`):
  - `anthropic`: preserves both markers.
  - `bedrock`: strips the system marker; keeps the history marker only for Claude model ARNs (other ARNs reject cache markers).
  - `openai` / `openai_resp`: preserves both markers on GPT-5.6 variants, GPT-6 Astra/Sol/Luna, and GPT-6.1 Sol (Chat Completions and Responses; relies on uniai v0.1.63 for [uniai #19](https://github.com/quailyquaily/uniai/issues/19) and v0.1.69 for GPT-6.1 Sol in [uniai #20](https://github.com/quailyquaily/uniai/issues/20)). Strips markers on other OpenAI models, where automatic prefix caching still applies—including across tool exchanges within a run.
  - Other providers: strips unsupported markers so requests remain valid.
- **Prefix invalidation**: replacing a checkpoint (a compaction), dropping a chunk of history at the ceiling, changing dynamic system blocks, or discovering tools via `tool_search` shortens the shared prefix (for inherited work threads, tools discovered in the calling run do not enter the inherited prefix). Local HTTP serialization tests verify marker placement and byte-identical request prefixes, not live provider cache hits.

### Compaction across `mister_morph_meta`

During compaction, the selected history and tool-exchange span collapses into a `checkpoint` while `mister_morph_meta` is excluded from the summary and kept in place for future compactions:

```text
 before:  system | history ... | meta | current | tool exchanges ... | recent tail
                 '---------------------- selected span -----------'
                                  meta is kept out of the summary

 after:   system | checkpoint [*] | meta | recent tail
```

## `mister_morph_meta`

### Purpose and injection

`mister_morph_meta` carries per-run runtime metadata rather than user instructions:

- Generated once per run in `Run(...)`, enriched with runtime clock fields via `WithRuntimeClockMeta(...)`, and placed immediately after history (before the current message or raw task).
- Wrapped by `buildInjectedMetaMessage(...)` as `{"mister_morph_meta": <Meta>}`, with oversized payloads truncated to a fallback envelope.
- Preserved in place across context compactions and tool-approval snapshots (older snapshots retain their original layout).

### Common meta producers

- CLI and channel awareness tasks: `BuildAwarenessMeta(...)`
- Scheduled cron jobs: `BuildCronMeta(...)`
- Heartbeat (`__heartbeat__` in the cron loop): heartbeat awareness meta via `BuildAwarenessMeta(...)`
- Channel task runtimes: `runTelegramTask(...)`, `runSlackTask(...)`, and channel `run*Task` wrappers
