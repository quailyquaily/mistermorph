# Console: dedicated direct-coder topics without outer LLM turns

## factory · 2026-12-15 00:48
Follow-up to FT307 and GitHub issue #101 (stage into `new/` after FT307 ships to `master`).

Allow creating or binding a Console topic as a direct coding-CLI session (`codex`, `claude`, `agy`, or `grok` + workspace directory) so every message in that topic goes straight to the topic's `codersessions` session without paying outer `agent.Engine` LLM latency or tokens:

- **Backend & persistence (`cmd/mistermorph/consolecmd`, `internal/daemonruntime`):**
  - Store the topic's bound coder backend, workspace `cwd`, approval policy, and persisted `coder_session_id` on the topic metadata in `journal.db` so sessions resume cleanly across `mistermorph console serve` / desktop restarts.
  - Route turns in a direct-coder topic directly through `codersessions` (with `CanAsk: true` wired to the Console's existing approval/question cards), streaming live text deltas, thinking deltas, and tool call activity over `/api/stream/ws`, and recording turn usage/quota to `usage.db`.
  - Wire `/clear` and message stop/cancel to reset or interrupt the topic's coder session cleanly.
- **Console UI (`web/console-nsh`):**
  - Let the user start a direct coder topic (choosing among installed/enabled coding CLIs and a workspace directory) and clearly indicate the bound coder CLI in the topic header/composer (hiding irrelevant outer-LLM profile selectors while keeping approval cards, file/path paste, workspace indicator, and streaming smooth reveal).

## factory · 2026-12-16 14:04
Done: implemented directly on `master` in `aa329fa3` — direct-coder Console topics, Solo work threads (`work_thread` tool + Solo dashboard `+`), unattended direct-coder Jobs (`jobs.coder` + `job_manage` + `awareness` runner), `Tabs`-grouped Models / Coding agents pickers, and bottom-right corner coder logo badges on Topic and Solo rows.
