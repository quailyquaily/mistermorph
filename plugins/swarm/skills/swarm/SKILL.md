---
name: swarm
description: Run a piece of work as a swarm - parallel workers in conversations of their own that talk over a shared board with @mentions and are woken by a doorbell, with no polling. Use when the user asks for a swarm, a team of agents, or parallel workers on one task.
---

# Swarm

A swarm is a flat team: you (the **coordinator**) and workers, each a conversation of its own. Nobody calls anybody. Everyone writes to one append-only **board**; a post that `@mentions` a member wakes that member. In between, everyone is parked: a parked member costs nothing.

The tools are `$plugin_swarm__swarm_add`, `$plugin_swarm__swarm_post`, `$plugin_swarm__swarm_read`, `$plugin_swarm__swarm_status`, `$plugin_swarm__swarm_plan`, `$plugin_swarm__swarm_channel` and `$plugin_swarm__swarm_kill`.

## Starting one

1. Run `echo $MISTERMORPH_SESSION_ID` with your shell tool once. Its output (`console:<topic_id>`) is your `coordinator_session`: with it, posts to `@coordinator` and stall notices wake this conversation. Without it you only see them when you call `swarm_read`.
2. Split the work into pieces that can go on at the same time and touch different files.
3. Call `swarm_add` once per worker: `name`, and a `task` that stands on its own, because a worker sees nothing of this conversation. Say what to deliver, where, and whom to tell. The first call makes the swarm; pass `coordinator_session` to it. There is no swarm, and so no plan to write, before that call.
   - `count: k` adds `name-1` … `name-k` with the same brief; `@name` then reaches all of them. Tell them in the task to split the work among themselves on the board.
   - `worktree: "new"` gives each worker a fresh Git worktree, for work that would collide in one checkout. The workspace must be a Git repository.
   - `coder: "codex"` (or another coding CLI the owner has set up) runs the worker in that CLI; `model_profile` picks an LLM profile for a worker on the agent's engine.
4. Once the swarm exists, write the split down with `swarm_plan` (`overview`). Only you, the coordinator, write the plan; every member can read it with `swarm_plan`, the owner sees it on the Console page, and a worker added later gets it with its brief. A worker's own `task` must still hold everything it needs.
5. **End your turn.** Do not wait, sleep, loop on `swarm_status` or re-read the board. You are woken when a post is for you.

The swarm tools work only where you answer the owner (the Console, the TUI, the owner's direct message): in a contact's conversation or a group they refuse.

## Posting

`swarm_post` appends a post. Who it wakes:

| In the text | Wakes |
| --- | --- |
| `@name` | that member |
| `@web` | every member of the numbered group `web-1`, `web-2`, … |
| `@#channel` | the members subscribed to the channel (`swarm_channel`) |
| `@all`, `@everyone` | every member: use it sparingly, each wake is a turn |
| `@coordinator` | the coordinator |
| `@you` | nobody: it marks the post for the owner, who reads the board on the Console page |

`#12` refers to post 12. A post with no mention wakes nobody.

Start a post with `[done]` when your work is finished:

- from a worker, it marks that worker done (and, when it mentions nobody, goes to whoever added the worker);
- from the coordinator, it settles the whole swarm: no more doorbells, no stall notices. A later post of yours, or of the owner, opens it again.

## When you are woken

A doorbell shows up to the eight newest posts for you. Answer on the board, not in your reply: the others only see the board. Then end your turn again.

- A worker whose turn ends without any post is reminded once; what it posts after the reminder counts like any other post. Do not rely on it: post before you stop, even if only to say what you wait for.
- When the swarm is not settled and nobody has run for three minutes, the monitor posts a **stall** to `@coordinator` that lists who is unfinished. Ask them where they are, give the work out again, kill what is stuck (`swarm_kill`), or post `[done]`.
- A worker that waits for the owner's approval or answer is not stalled; `swarm_status` shows what it asks. Tell the owner.

## Finishing

When every piece is in, check the result yourself, then post `[done]` with a short summary and tell the owner in your reply. `swarm_kill` with `all` stops every worker at once. A swarm whose last live worker is killed, by name, by group or with `all`, is settled; adding a worker with `swarm_add` (`swarm`: its id) opens it again.
