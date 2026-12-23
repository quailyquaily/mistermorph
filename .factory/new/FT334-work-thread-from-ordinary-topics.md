# Let ordinary topics start work threads

## lyric · 2026-12-23 09:10

Today only Solo can start an avatar: `work_thread` is registered for the owner's runs in Solo alone, and every other run is refused. Open it to the owner's ordinary Console topics, so that a topic that finds work with a goal of its own can hand it to a thread the same way Solo does. Threads themselves still cannot start threads.

### Who gets `work_thread`

- The owner's chat runs in Solo: as today, always listed.
- The owner's chat runs in an ordinary topic that is not itself a work thread (no `started_from`): new. Here it is a deferred tool, found with `tool_search`, like `topic_search` and `workspace_use`; the owner tools prompt block (`ownerToolsPromptBlock`) says it exists and when to use it.
- Still refused, with a clear error: a run in a work thread (no chains of threads), TODO, Awareness and Agent Link runs, channel runtimes, other audiences, subtasks, codemode scripts.

### Expected behavior

- A thread started from an ordinary topic is the same thing as one started from Solo: a new topic with its workspace attached, its task on the normal queue in the background, the calling run returning at once. Parameters, workspace checks, `role` handling and the coder-thread path stay as they are.
- `started_from` records the topic that started the thread, not only `_solo`. Everything that today asks "was this topic started from Solo" to mean "is this a work thread" (role prompt and model profile for the thread, the mark in the topic list, the thread's name and profile image, participant feed) applies to a thread from any origin.
- The origin topic gets what Solo gets: the thread's card with its state, and the thread's summary when its task ends, including the catch-up for threads that ended while the runtime was down. Reuse Solo's machinery rather than building a second one; say in the plan how the summary reaches a topic that is idle and one that is mid-run.
- `work_thread` with `topic_id` (more work for an existing topic) keeps its refusals and also refuses the caller's own topic.
- Solo's behavior does not change, and records written before this change read as before.

### Where it is fixed to Solo today (`origin/master` at `12640ace3`)

- Registration: `NewWorkThread` is added only under `soloRun` in `cmd/mistermorph/consolecmd/local_runtime.go`; the tool itself refuses non-Solo runs (`internal/ownertools/threads.go`, `TestWorkThreadIsTheOwnersSoloRunsAlone`).
- Origin: a `started_from` other than Solo is rejected in `local_runtime.go` (`IsSoloTopicID(reqStartedFrom)`); the store's `TopicStartedFromSolo` is what `roles.go` and the Solo sources read.
- Cards and summaries: `startSoloThread` and the rest of `cmd/mistermorph/consolecmd/solo.go`, `internal/solo/`, the Solo records in `internal/daemonruntime/console_store.go`, and the Console's Solo card UI in `web/console-nsh`.

### Acceptance criteria

- From an ordinary owner topic, the agent can find `work_thread` with `tool_search` and start a thread; the thread runs in its own topic and workspace, and its card and summary show up in the topic that started it.
- A run inside a work thread cannot find or call `work_thread`.
- A thread started from an ordinary topic takes a role the same way a Solo thread does while `avatars.role_set` is set.
- Solo's existing tests pass unchanged in meaning; new tests cover registration per kind of run, the recorded origin, the card and summary in an ordinary origin topic, and the refusals.
- `docs/agents.md` (the trigger table's "Another avatar" row, and "`work_thread` is the one push from avatar to avatar"), `docs/tools.md` (`work_thread`, the tool list) and `docs/console.md` say that ordinary topics can start threads.

### Boundaries

- Do not make `work_thread` deferred in Solo, and do not move prompt blocks around for prompt caching: that is the item "Work threads inherit the origin's context on a shared cached prefix", built after this one.
- No new config key unless the plan shows one is needed.
- In this item the thread still does not see the origin topic's conversation. Telling it where it came from is the item "Tell a work thread where it came from"; whichever is built second must fit the first.
