# Tell a work thread where it came from

## lyric · 2026-12-23 09:10

A work thread does not see the conversation that started it: it gets only the `task` text Solo wrote. When Solo leaves something out, the thread has no way to know where the missing context is, so it guesses. It could already read it: a thread's run is an owner chat run, so it has `topic_search` and `topic_read` (deferred), and `topic_read` accepts the Solo topic. Nothing tells it to.

Tell the thread, once, where it came from and how to look there.

### Expected behavior

- The first task of a new work thread carries a short note with its instructions: which topic started it and which task in that topic (the store already has the origin task id, `ThreadRequest.OriginTaskID`), and that when the instructions leave out something it needs, it can read that conversation with `topic_read` (found with `tool_search` when it is not listed) before it guesses or asks.
- The note is part of the thread's first task message, not a system prompt block: it is said once and stays in the thread's history. The thread's system prompt does not change.
- The note names the origin by topic id, not as "Solo" in fixed text, so it is right for a thread started from any topic (see the item "Let ordinary topics start work threads").
- More work given to an existing topic (`work_thread` with `topic_id`) carries the same note for that task, since the new instructions come from the origin's conversation too.
- What the owner sees as the thread's first message in the Console is the task Solo wrote; decide in the plan whether the note is shown, folded or hidden, and keep `topic_read` and `topic_search` results over the thread readable.
- The tools stay deferred. `topic_read` keeps its limits (page size, truncated messages and replies).
- `work_thread`'s `task` description still asks for complete instructions: the note is a fallback, not a reason to write less.

### Acceptance criteria

- A new thread's first request contains the origin topic id, the origin task id and the pointer to `topic_read`; a test checks the text the model receives.
- With `tools.tool_search.enabled` off, the note still makes sense (the tools are listed, or the note does not promise a tool the run does not have).
- A thread whose origin topic is gone gets no broken pointer.
- A run in a topic that is not a work thread gets no note.
- `docs/agents.md` ("Avatars share by pulling") and `docs/tools.md` (`work_thread`) say that a thread is told its origin and can read it.

### Boundaries

- In this item the thread does not inherit the origin's conversation, and none of it is copied into the thread. The item "Work threads inherit the origin's context on a shared cached prefix" later lets a thread on the origin's LLM profile inherit it; the note then stays for the threads that do not inherit (another LLM profile, a direct coder thread, more work for an existing topic). Keep the note's code where that item can switch it per thread.
- No change to which runs get `topic_search` and `topic_read`, and none to their output.
