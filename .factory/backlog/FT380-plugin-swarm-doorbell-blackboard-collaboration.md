# Plugin (`plugins/swarm`): zero-polling Doorbell & Park blackboard (`board.jsonl`), `@mention` wakeup, and 3-minute stall monitor

## lyric · 2026-12-28 01:05

Depends on Wave-1 upgrades: `FT373`, `FT374`, `FT375`, `FT376`, and `FT377`. Keep in `backlog/` until Wave 1 merges into `master`, then move to `new/`.

### Goal

Build an official installable plugin at `plugins/swarm/` implementing flat, zero-polling multi-agent collaboration over an append-only blackboard (`board.jsonl`) using the **Doorbell & Park** pattern—entirely as a `.morph-plugin` (`"capabilities": ["workspace", "orchestration"]`, `moejs` `service.js` + `tools.js`, `skills/swarm/SKILL.md`, and `canvas/index.html`).

### Required behaviour

1. **Swarm State & Append-Only Blackboard (`<MORPH_PLUGIN_DATA>/swarms/<id>/`)**:
   - `swarm.json`: `{ id, title, workspace_dir, channels, members: { name, role: "coordinator"|"worker", session_id, coder, model_profile, parent, group, worktree_dir, brief_seq, last_read_seq, woke_at, nudged_at, done, killed }, monitor, done, next_seq }`.
   - `board.jsonl`: append-only post log (`max 20,000` posts) `{ seq, agent, text (<=16000 chars), time, to[], all, channel, kind: "brief"|"done"|"stall"|"nudge"|"post" }`.
   - `plan.json`: structured threads/tasks overview updated by the coordinator.
   - Reserved names: `coordinator`, `you` (the human posting from Canvas), `monitor`, `all`, `everyone`.
2. **Mention Parsing & Zero-Polling Doorbell Wakeup (`service.js`)**:
   - Parse `@name`, numbered group prefix `@web` (expanding to `web-1`, `web-2`, ...), `@#channel` (subscribed members), `@all` / `@everyone`, `#<seq>` post references, and leading `[done]` markers (`IsDonePost`: marks worker `done = true`; coordinator `[done]` settles the swarm unless reopened by new `@you` or coordinator work).
   - **Zero-polling Doorbell**: Workers finish their turn and park completely idle (zero token burn while waiting, preserving each session's prompt cache). Whenever a member has unread mentions (`post.seq > member.last_read_seq`), `service.js` delivers up to the 8 newest unread posts in a single wake message via **`host.topics.send({ session_id, text, only_if_idle_ms: 4000 })`**. If `delivered == false` (`running`, `waiting`, or `settling`), `last_read_seq` stays untouched and retries on the next 3s sweep or `TurnEnd` event!
   - **Single silent-turn nudge**: If an active worker's turn settles in `done` (`TurnEnd`) without posting `[done]` or any new post on `board.jsonl` during that turn, nudge it **at most once** per wake cycle (`nudged_at`) reminding it to post its findings or `[done]`.
3. **3-Minute Global Stall Monitor**:
   - When the swarm is unfinished, **no** member is `running` or `waiting` on the user, and no unread doorbell post is pending delivery for **3 continuous minutes**, `monitor` posts a `kind: "stall"` alert `@coordinator` listing idle/unfinished members (10-minute cooldown between alerts, max 3 consecutive alerts, reset to 0 on any non-monitor post).
4. **Plugin Tools (`tools.js`), Skill (`skills/swarm/SKILL.md`), and Canvas (`canvas/index.html`)**:
   - `tools.js`: `swarm_add` (spawns worker or `<name>-1..k` sharded workers via `host.topics.create` with `worktree: "inherit" | "new"`, `coder` or `model_profile`), `swarm_post`, `swarm_read` (`--since`), `swarm_status`, `swarm_plan`, `swarm_channel`, `swarm_kill` (`host.topics.stop`).
   - `canvas/index.html` (`surface: "both"`): live status strip, **Overview** (goal & plan), **Board** (channel filter + post composer as `@you`), **Members** (tree, live `running`/`waiting`/`done` dots, one-click `open_session` jump, kill button), and **Graph** (SVG mention graph showing who collaborates with whom).
   - Validate with `morph plugins validate ./plugins/swarm` and thorough tests for mention routing, 4s doorbell deferral, silent nudge, and 3m stall detection.
