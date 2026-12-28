# Plugin (`plugins/lead`): physical write-blocked Lead coordinator, heterogeneous Legion squads, USD budget circuit-breaker, human-only `Needs you` inbox, and 3-round PR CI auto-fix

## lyric · 2026-12-28 01:05

Depends on Wave-1 upgrades: `FT373`, `FT374`, `FT375`, `FT376`, and `FT377`. Keep in `backlog/` until Wave 1 merges into `master`, then move to `new/`.

### Goal

Build an official installable plugin at `plugins/lead/` unifying **Lead** ("one brain, many hands" write-blocked coordinator) and **Legion** (engineering-first heterogeneous squads—skipping gamified ranks/hex-maps while keeping 100% of the engineering core: 30-day Git churn area scanning, heterogeneous Engineer/Reviewer pairing, Standing Orders, 30s real-time USD budget circuit-breaker, unified human-only `Needs you` cards, objective test debriefs, and 3-round PR CI auto-fix).

### Required behaviour

1. **Physical Write-Blocking Gate for Lead Topics (`hooks.js`)**:
   - When a conversation enters Lead mode (`lead_start` tool or Canvas toggle):
     - `SessionStart` returns `disabledTools: ["write_file", "edit_file"]` so write tools vanish from the Lead's schema.
     - `PreToolUse` enforces a strict physical gate on `bash`/`powershell`: when `$MISTERMORPH_SESSION_ID` is an active Lead, reject (`decision: "block"`) any shell command with file-output redirection, `sed -i`, subshells/script blocks, or non-read-only commands (allowing only read/inspection filters and `morph plugins topic` queries), forcing the Lead to delegate all code mutations to child worker topics!
2. **Context-by-Reference, 8-Second Batched Child Reports & Human-Only `Needs you` (`service.js` + `tools.js`)**:
   - Lead spawns child worker topics (`#1`, `#2`, ...) via `lead_spawn` (`host.topics.create` with `worktree: "new"` by default, supporting native roles and `coder:claude|codex|agy|grok|copilot`), holding lightweight references rather than copying full transcripts (`lead_read` fetches bounded excerpts on demand).
   - **8-second batched settlement digest**: `service.js` watches child `TurnEnd` / `status` transitions; child stops (`done`, `waiting`, `error`) occurring within an 8-second window are coalesced into **one** head+tail clipped report (`<= 3000` chars) delivered to the Lead via `host.topics.send({ only_if_idle_ms: 2000 })`.
   - **Human-only `Needs you` aggregation**: child sessions with `state == "waiting"` (`waiting_kind`, `ask_summary`) surface in a unified **Needs you** banner in the Lead Canvas (with one-click `open_session` to answer directly). **Deliberately provide NO `lead_answer` tool to the Lead model**, so the coordinator can never auto-approve permissions on the human's behalf!
3. **Engineering Core of Legion Squads (`scaffold`, Standing Orders, 30s Budget Breaker, Objective Debrief)**:
   - **One-click `scaffold` action**: scans the attached Git repository's top-level packages/directories, test commands (`go test`, `npm test`, `pytest`, `cargo test`), and **last 30 days of Git file churn (`git log --since='30 days ago' --name-only`)** to propose conflict-aware worker areas + objective verification commands (`objectives[]: { cmd, dir }`), automatically pairing **Reviewer** on a different `coder` / `model_profile` from **Engineer #1** when multiple backends/profiles are available, and supporting formations (`pincer` parallel by area, `relay` sequential, `race` N worktrees on same brief).
   - **Standing Orders & 30s USD Budget Circuit-Breaker**: enforces `budget_usd` (default `$20`), `worktrees: true`, `no_push_main: true`, and `confirm_brief: true` (blocking engineer spawns during `briefing` until the user clicks **Confirm Plan** in Canvas). Every 30s, `service.js` sums `usage.cost_usd` across the Lead and all child topics via `host.topics.status`; exceeding `budget_usd` calls `host.topics.stop` on running children, pauses the operation, and raises a budget decision card (`Raise budget` / `End`).
   - **Objective `debrief` & 3-round PR CI auto-return**:
     - `debrief` runs all `objectives` test commands in their relative directories (rejecting `..` traversal) to verify objective pass/fail before marking an operation `won`.
     - Optional PR CI watcher (`fix_ci: true`): checks child PR status via local `gh pr checks`; if checks finish with a fresh (<24h) failure, automatically sends the failed check summary + 150-line log tail back to that child topic to fix—**at most 3 tries** (stopping immediately if the child stops without creating a new commit SHA), escalating to `ci_failed` (`Needs you`) thereafter.
4. **Validation & Tests**:
   - Validate with `morph plugins validate ./plugins/lead` and add thorough tests covering the `PreToolUse` shell write-gate, 8s report coalescing, 30s budget circuit-breaker, 30-day churn scaffold, and 3-round PR CI retry cap.
