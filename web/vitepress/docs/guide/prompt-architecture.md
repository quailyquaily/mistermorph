---
title: Prompt Architecture
description: How Mister Morph composes system prompts, cache boundaries, memories, and decision-route evaluations.
---

# Prompt Architecture

Mister Morph assembles each LLM request in deterministic layers so conversation prefixes stay cache-friendly while dynamic per-turn state (memories, clock metadata, found tools) stays fresh.

## Main Loop Prompt Composition

### 1. System Prompt Skeleton (`agent/prompts/system.md`)

`BuildSystemPrompt(...)` renders the base template around:

```md
## Persona
{{ identity and soul }}

## Available Skills
{{ skill frontmatter summaries }}

## Conversation Context / Agent Handoff
{{ channel, avatar role, or sub-agent handoff context }}

## Reference Format
{{ contact and job reference conventions }}

## Additional Policies
{{ channel blocks, tool_search, codemode, plan_create, todo workflow }}

## Response Format & Rules
{{ structured output schema and behavioral rules }}
```

Runtime inputs feeding the system prompt:
- **Persona (`agent.db`)**: `ApplyPersonaIdentity(...)` reads the identity (`[identity.yaml]`) and soul (`[soul.md]`) stored in `<file_state_dir>/agent.db` (legacy `persona/identity.yaml` and `persona/soul.md` files are imported once on upgrade). If the topic's avatar or sub-agent carries a role (`avatars.role_set` / `tools.agent_role_set`), the role's prompt is appended as trusted instructions.
- **Skills**: only frontmatter metadata (`name`, `file_path`, `description`, optional `auth_profiles`) is injected; full `SKILL.md` bodies are read on demand via `read_file`.
- **Runtime blocks (`internal/promptprofile/`)**: channel policies (`Telegram`, `Console`, social/account DMs, and plugin channels), `[[ Tool Search ]]` (when `tools.tool_search.enabled`), and `[[ Code Mode ]]` (when `tools.codemode.enabled`).

### 2. Request Message Stack & Cache Boundaries

Outside the system prompt, the engine arranges the message sequence so static and historical turns form a stable prefix ahead of per-run metadata:

```text
[tools]            visible tool schemas (grows as tool_search discovers deferred/MCP tools)
[system]           final system prompt                                          [*] cache marker
[user]             compaction checkpoint summary (if context was compacted)
[user / assistant] individual conversation history turns                        [*] cache marker
[user]             {"mister_morph_meta": {...}} (run_id, clock, host_os, trigger)
[user]             after-history notes: [[ Saved Memories ]], job refs, and (in Console owner
                   runs) workspace, artifact preview, file refs, Solo status, and avatar role
[user]             current user message or task
```

Key design properties:
- **Two cache markers at most**: placed on a request copy at the end of the system prompt and on the last message before `mister_morph_meta`. Everything after `mister_morph_meta` changes every run and is never marked.
- **Shared prefix for Console work threads**: in Console owner runs, per-topic/per-run blocks (`workspace`, artifact preview, file references, Solo recent threads, and avatar role) sit after `mister_morph_meta` rather than inside `system`, and Solo, ordinary topics, and work threads share the exact same initial visible tool set (`workspace_list`, `topic_search`, and `work_thread` listed directly with one unified schema; `workspace_use` and `topic_read` deferred; `work_thread` refused at execution time inside a work thread). When Solo or a non-incognito ordinary topic starts a new work thread on the same LLM route, the thread inherits the origin's checkpoint, rendered history, and calling turn on a byte-identical cached prefix across turns.
- **Provider cache support**: Anthropic, Claude on Bedrock (history marker), OpenAI (`openai` / `openai_resp`) on GPT-5.6, GPT-6 Astra/Sol/Luna, and GPT-6.1 Sol, and `openai_codex` session cache keys preserve prompt caching automatically; unsupported markers are stripped cleanly for other providers.
- **Audience-scoped memories out of the system prompt**: keeping `[[ Saved Memories ]]` (from `<file_state_dir>/memory.db`) right before the current turn means saving a new memory never invalidates the conversation's cached prefix.
- **Compaction**: at `context_compaction.trigger_ratio` (default `0.80` of the model's context window), and at `context_compaction.max_trigger_tokens` input tokens at the latest (default `320000`), older turns are summarized into a checkpoint while preserving `mister_morph_meta` in place. When tools, system prompt and checkpoint alone are near the trigger, a run that already has a checkpoint compacts again only once about `4096` estimated tokens were added since it, not before every request.

## Independent Calls Outside the Main Loop

Not every model call builds the full main-loop prompt or exposes the tool registry:

- **Decision-route evaluations (`llm.Evaluate` on `llm.routes.decision`)**: structured closed-choice evaluations used for group-chat addressing (`strict` / `smart` / `talkative`), lightweight emoji pre-checks (`grouptrigger.DecideLightweight`), and quiet scheduled-job folding (`todo.run_outcome`). Supports `decision`-only profiles (including native OpenAI Decisions and `typesafe`).
- **Narrow helper calls (`llm.Chat`)**: `plan_create` step generation, background topic title/icon generation, remote skill install safety review, and job reference / semantic deletion matching.

For deeper implementation details, see [`docs/arch/prompt.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/prompt.md).

[Customize the prompt in Go](/developers/agent/hooks)
