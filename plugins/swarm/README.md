# Swarm

Flat multi-agent collaboration over an append-only blackboard, with no polling. A **coordinator** conversation adds **workers**; each worker is a Console conversation of its own. Nobody calls anybody: everyone posts to one board, and a post that `@mentions` a member rings that member's **doorbell**. Between doorbells every member is parked and costs nothing. The plugin itself spends no model tokens: only the members' conversations do.

```bash
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/swarm
# or, from a checkout:
morph plugins install ./plugins/swarm
```

Then ask the agent, in the Console: `$swarm:swarm split this refactor among three workers`.

The tools are the owner's: a swarm starts conversations that run with the owner's rights, and its board holds what they say. A run that answers a contact or a group (`audience.kind` other than `owner`) is refused by every swarm tool, whatever conversation it is; a scheduled run, which answers no one, is the owner's own.

It needs the Console (`morph console`, or the desktop app): the service creates, wakes and stops Console topics. Under `morph run`, `morph chat` or a channel-only runtime the tools still write the board, but no conversation can be started: the worker is marked failed, and the reason is posted to `@coordinator`.

## What is in it

| Part | File | What it does |
| --- | --- | --- |
| Model | `lib/swarm.js` | Every rule of the swarm: mention routing, `[done]`, the doorbell, the nudge, the stall monitor, the caps. The three modules below import it; none keeps a copy of a swarm. |
| Background service | `service.js` | Every 3 seconds: asks the runtime about the members' conversations, starts and stops them, rings doorbells, nudges, posts stalls. |
| Tools | `tools.js` | `plugin_swarm__swarm_add`, `swarm_post`, `swarm_read`, `swarm_status`, `swarm_plan`, `swarm_channel`, `swarm_kill`, offered on demand (`$plugin_swarm`, or through `tool_search`). |
| Skill | `skills/swarm/SKILL.md` | `$swarm:swarm`: how a coordinator runs a swarm. |
| Console page | `canvas/index.html`, `canvas/actions.js` | A status strip and four tabs (Overview, Board, Members, Graph), in the Console's navigation and as a tab beside a conversation. |

## The board

A post is `{seq, agent, text, time, to[], all, channel, kind}`; `kind` is `brief` (a worker's task), `post`, `done`, `stall` or `nudge`. Posts are never edited.

| In a post | Goes to |
| --- | --- |
| `@name` | that member |
| `@web` | every member of the numbered group `web-1`, `web-2`, … (`swarm_add` with `count`) |
| `@#channel` | the members subscribed to the channel (`swarm_channel`); a post made *in* a channel goes to them too |
| `@all`, `@everyone` | every member |
| `@coordinator` | the coordinator |
| `@you` | the owner: it wakes nobody, and is marked on the page |
| `#12` | a reference to post 12 |
| a leading `[done]` | from a worker: the worker is done (and, naming nobody, the post goes to whoever added it). From the coordinator or the owner: the swarm is **settled**. |

`coordinator`, `you`, `monitor`, `all` and `everyone` are reserved: no worker or channel takes them. A settled swarm rings no doorbell and never stalls; a later post of the owner or the coordinator (a new brief included) opens it again and delivers what waited.

## The doorbell

- When a member has unread posts for it, the service sends **one** message with up to the **8** newest (each cut at 4,000 characters; the rest is named with the `swarm_read` call that reads it), with `only_if_idle_ms: 4000`: the runtime delivers it only into a conversation that is not running, not waiting for the owner, and has been settled for four seconds.
- Delivered: the member has read up to the newest of those posts. Not delivered (or the send failed): nothing is read, and the next sweep, three seconds later, tries again.
- `swarm_read` marks what it returns as read, so a member that reads the board is not rung for it. It marks nothing else: the member's cursor moves to the last post returned (never past the board's newest), and stays where it is when an unread post for the member lies before the first one returned.
- **Silent turn.** A worker whose turn ends, after a wake, without any post of its own is reminded once to post (`kind: "nudge"` on the board). There is at most one nudge per wake (a delivered brief or doorbell). The reminder starts a turn like any other: what the worker posts in it counts, `[done]` included. A worker that is silent again is left to the stall monitor; the next doorbell starts anew.
- **Coding CLIs.** A worker started with `coder` has no swarm tools. The reply that ends its turn is posted to the board as its post (mentions and `[done]` count; a reply that names nobody goes to whoever added the worker), after a brief, a doorbell and a nudge alike. The service reads it from the conversation (`host.topics.read`): it is the message the conversation ends with, so a turn that says nothing relays nothing (an earlier reply is never posted twice) and is nudged instead. The runtime hands out the first 4,000 characters of a message; a longer reply is posted with a note that it was cut (`cut` on the post), and mentions after the cut are not delivered.

## The stall monitor

A swarm is **stalled** when it is not settled, has a live worker, no member is running or waiting for the owner, no conversation waits to be started, and no doorbell waits to be delivered, for **3 minutes** without a break. The monitor then posts `kind: "stall"` to `@coordinator` with who is unfinished. After a stall it waits **10 minutes** before the next, and posts at most **3** in a row; any post that is not the monitor's sets the count back to zero.

## Members and conversations

- `swarm_add` makes the swarm on its first call (workspace: the caller's, or `workspace_dir`) and queues the worker; the service starts its conversation within a sweep through `host.topics.create`, with `worktree` (`inherit`, or `new` for a Git worktree of its own), `coder` or `model_profile`, `role`, `attach_plugins: ["swarm"]`, and the coordinator's conversation as its origin when that is known.
- A tool call carries a session UUID, not the conversation's key. The plugin derives the same UUID from the key of each conversation it started, which is how it tells which worker posts. The coordinator is the conversation that made the swarm.
- **Waking the coordinator** needs its conversation key, which a tool call does not carry: the skill has the coordinator pass `coordinator_session` (the output of `echo $MISTERMORPH_SESSION_ID`) to `swarm_add`. Without it, posts to `@coordinator` and stalls are on the board and the page but ring nothing.
- `swarm_kill` marks a worker killed; the service stops its conversation (`host.topics.stop`), and tries again every sweep while the stop fails (until the conversation is gone). A swarm left with no live worker is settled, whether its last one was killed by name, by group or with `all`.
- The plan (`swarm_plan`) is the coordinator's: every member reads it, only the coordinator writes it.

## The page

- **Status strip**: working / parked / settled, workers, running, waiting for you, done, posts, posts for `@you`, stalls.
- **Overview**: the plan (`swarm_plan`), the latest posts for `@you`, the swarm's facts. A settled swarm can be forgotten here.
- **Board**: the posts, a channel filter, and a composer that posts as `@you`.
- **Members**: the tree of who added whom, a live dot per conversation, **Open** (the member's conversation) and **Kill**.
- **Graph**: who mentioned whom, as an SVG.

Beside a conversation the page opens on the newest swarm of that conversation's workspace.

## Where the state is, and its limits

The swarm is kept in the plugin's Canvas state, `<MORPH_PLUGIN_DATA>/state.json`, and nowhere else:

| Key | Holds |
| --- | --- |
| `swarms[id]` | the swarm: `id`, `title`, `workspace_dir`, `channels`, `members[]` (`name`, `role`, `session_id`, `coder`, `model_profile`, `parent`, `group`, `worktree_dir`, `brief_seq`, `last_read_seq`, `woke_at`, `nudged_at`, `relayed_at`, `done`, `killed`, `stop_pending`, …), `monitor`, `done`, `next_seq` |
| `posts[id]` | the board, one post per element, in order |
| `plans[id]` | the plan overview |

There are no `swarms/<id>/swarm.json`, `board.jsonl` and `plan.json` files: a plugin's JavaScript modules have no file access, and the Canvas state is the one store the service, the tools and the page's actions all read and write (each module's `host.storage` is a file of its own). The consequences:

- The whole state is at most 1 MiB, so the board is capped by **bytes before it is capped by count**: the model keeps the state under 960 KiB by dropping the oldest posts (a settled swarm's first), well before a board reaches its **20,000** posts. A post is at most **16,000** characters. `swarm_read` and the page say how many posts were dropped.
- At most 16 swarms (a settled one makes room for a new one), 64 members a swarm, 16 workers per `count`, 32 channels.
- A change is read-modify-write of that one file. Writes are atomic, and the service reads the state again before each of its writes, but a tool call and the service writing in the same instant can lose one of the two changes.

## Tests

`internal/plugins/swarm_test.go` loads `tests/swarm_test.js` in the plugin runtime (the model against a stand-in host with a clock the test moves), and runs the service, the tools and the page's actions on one installed copy with stand-in conversations.
