# Work threads inherit the origin's context on a shared cached prefix

## lyric · 2026-12-23 09:55

A work thread starts with only the `task` text its origin wrote. Make it start with the origin's conversation instead, and arrange the request so the thread's first request reuses the prompt cache the origin's run just used: same tool definitions, same system prompt, same leading history, same model. The thread then lacks no context, and the inherited part is read at the cached price.

This builds on "Let ordinary topics start work threads" and "Tell a work thread where it came from". Build it after them.

### Expected behavior

- A new work thread whose LLM profile resolves to the same provider and model as the run that called `work_thread` inherits: its request begins with the origin's checkpoint (if any) and history messages exactly as the calling run sent them, then the calling turn's user message as one more history record, then the thread's own task.
- A thread on a different LLM profile (its role's `model_profile`, or one the call names), and a direct coder thread, do not inherit. They start as today, with the task text and the origin note from "Tell a work thread where it came from", and can read the origin with `topic_read`.
- The rule is the same whatever the origin is: Solo or an ordinary topic.
- Inheritance happens once, when the thread is created. More work for an existing topic (`work_thread` with `topic_id`) inherits nothing; it gets the origin note.
- The inherited conversation is the thread's context, not its content: the thread's page in the Console shows the thread's own messages, and `topic_read` and `topic_search` over the thread do not return the origin's turns as the thread's. The thread's later runs keep the inherited prefix until the thread's own compaction folds it into its checkpoint.
- `work_thread`'s `task` text and the Solo prompt stop saying that the thread does not see the conversation when it will; the task still has to say what the thread is to do.

### What has to be identical, and is not today (`origin/master` at `12640ace3`)

The request layout is in `docs/prompt.md` (Request layout): tools, system `[*]`, checkpoint, history `[*]`, then meta and the current message, with cache markers only at the two `[*]`. A thread hits the origin's cache only if everything up to the history marker is byte-identical.

- **Tools.** Solo's runs have `work_thread` listed (`NewWorkThread` under `soloRun`). Make the listed set the same for Solo, ordinary owner topics and work threads: `work_thread` becomes a deferred tool everywhere it is offered, found with `tool_search`, and Solo's prompt says it exists; a thread's run refuses it when called. Check that no other tool is listed for one of the three kinds of run and not the others.
- **System prompt.** These blocks differ between an origin and its thread, or change during a conversation, and must leave the system prompt: the Solo block (`soloPromptBlock`; it also lists recent threads and their state, so Solo's system prompt changes whenever a thread starts or ends, which already breaks Solo's own cache), the role block (`topicRolePromptBlock`), the workspace block (`workspace.PromptBlock`: the thread's `workspace_dir` is usually not the origin's), and the artifact preview and file references blocks next to it. Give them to the model after the history marker, once per run (beside meta and the current message), so they are never part of the cached prefix and a compaction cannot drop them. The owner tools block is the same for all three kinds of run and can stay; it gains the sentence about `work_thread`.
- **Model.** Same provider and model, as above. On `openai`, `openai_resp` and `azure` the cache key is derived from model, scene, system and tools (`derivedPromptCacheKey`), so the scene must match too.
- **History.** The thread needs the origin's checkpoint and history window as the calling run rendered them, stored so that the thread's later runs render the same bytes.

### Acceptance criteria

- A test builds the calling run's request and the new thread's first request and finds the tools, the system message and every message up to the origin's history marker byte-identical, for a thread from Solo and for one from an ordinary topic.
- A thread on a different LLM profile and a direct coder thread get no inherited messages, and get the origin note.
- Solo's system prompt is the same before and after a thread starts and after it ends.
- A Solo run and an ordinary owner topic's run on the same profile send the same tools and the same system message; so do two topics with different workspaces.
- The model still learns, each run, the workspace, the role's prompt, Solo's guidance and recent threads, and the task's file references; existing tests for those are updated to where the text now is, not dropped.
- The thread's Console page and `topic_read` show no origin turns as the thread's own.
- `docs/prompt.md` (layout, what is in the system prompt and what follows meta), `docs/agents.md` (Context: what a thread inherits and when; "the thread does not see Solo's conversation"), `docs/tools.md` (`work_thread`, the tool list) and `docs/console.md` (Solo) are updated.

### Say in the plan

- Where the moved blocks go exactly (in meta, or a message of their own after it), and whether the move covers only the Console's owner runs or every run that uses these blocks.
- How the inherited prefix is stored for the thread and how its compaction treats it.
- What a thread started from an incognito topic inherits.
- What happens to the tools already found with `tool_search` in the calling run: they are part of that run's tool set but not of the cached prefix.

### Boundaries

- No inheritance for sub-agents (`spawn`, `coder`).
- Do not add cache markers or change the provider layer's cache rules; if the plan finds a provider where the shared prefix cannot hit, say so.
- Local tests check request structure, not real provider cache hits; say that in the build report rather than claiming a hit rate.
