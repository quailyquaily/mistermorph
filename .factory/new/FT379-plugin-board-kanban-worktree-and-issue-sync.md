# Plugin (`plugins/board`): 4-column Kanban task scheduler with CoW worktrees, `.mistermorph/boards.json` Git sharing, and zero-token `gh`/`tea` Issue sync

## lyric · 2026-12-28 01:05

Depends on Wave-1 upgrades: `FT373`, `FT374`, `FT375`, `FT376`, and `FT377`. Keep in `backlog/` until Wave 1 merges into `master`, then move to `new/`.

### Goal

Build an official installable plugin at `plugins/board/` providing a full-featured 4-column Kanban task board (`todo` → `doing` → `review` → `done`) completely outside `agent.Engine`, powered by `moejs` `service.js` + `tools.js`, `"capabilities": ["workspace", "orchestration"]`, managed CoW Git worktrees (`worktree: "new"`), and a workbench Canvas (`surface: "both"`, `start_expanded: true`).

### Required behaviour

1. **4-Column Kanban State Machine (`service.js`)**:
   - Fixed columns: `todo`, `doing`, `review`, `done`.
   - When a card moves into `doing` with no bound topic, `service.js` calls `host.topics.create` with the card/board's workspace, `worktree: "new"` (optional per-board toggle, default `true` for Git repos), configured `coder` or `model_profile`, and appends a folded `\n\n---\n[Board context]` footer naming the board, card ID, sibling active cards, and `plugin_board__*` tools. If creation fails, the card returns to `todo` with `error`.
   - **Auto-run concurrency slots**: per-board `parallel` (`0` = manual, default `3`, max `12`) and optional local `pause` hours (`"09:00-18:00"`). Whenever `doing` count `< parallel` outside `pause` hours, `service.js` starts the top `todo` card automatically.
   - **Turn settlement & 4-second debounce**: listening to `TurnEnd` + periodic `host.topics.status`, a `doing` card whose session enters `waiting` stays in `doing` with `needsYou: true` (and `ask_summary`); a session that settles in `done` and holds idle for **4 seconds** moves automatically to `review` with `lastReply`; `done` and `todo` are set only by the user or an explicit board tool call.
2. **Git-shared `.mistermorph/boards.json` vs machine-local state**:
   - When `"Share in project"` (`project_sync: true`) is enabled on a workspace board, write deterministic sorted JSON containing **only team-shared fields** (`id`, `name`, `cards[]: { id, title, body, column, order, coder, model_profile, created_at, updated_at }`) to `<workspace>/.mistermorph/boards.json` via atomic rename (leaving malformed merge-conflict JSON untouched).
   - Keep **machine-local fields** (`workspace_dir`, `parallel`—so `git pull` never auto-spawns processes on a teammate's machine!—`topic_id`, `worktree_dir`, `last_reply`, `error`, `history`) exclusively in `<MORPH_PLUGIN_DATA>/boards.json`.
3. **Optional zero-token GitHub / Gitea Issue sync**:
   - Optional action/background sync invoking local `gh issue list/close` or `tea issues` CLI (via plugin command action / helper) to import open issues (filtered by optional label) as `todo` cards and close linked issues when moved to `done`, consuming zero LLM tokens.
4. **Canvas Workbench UI (`canvas/index.html`) & Plugin Tools (`tools.js`)**:
   - Responsive narrow-friendly & wide 4-column board with card creation/editing, column drag/move buttons (using concurrent `req_id` Canvas actions!), `parallel` toggle + stepper, `Needs you` highlight badge, one-click `open_session` jump into the card's live Topic, follow-up message sender (`review → doing`), and worktree cleanup button on `done` cards.
   - `tools.js` (`on_demand: true`): `board_list`, `board_show`, `board_add_card`, `board_move_card`, `board_send_followup` so the personal agent can also manage cards conversationally.
   - Validate with `morph plugins validate ./plugins/board` and comprehensive Go/JS tests.
